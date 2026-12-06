package documentrender

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type ServiceConfig struct {
	ServiceToken     string
	RenderConfigID   string
	MaxInputBytes    int64
	MaxPages         int
	MaxPixelsPerPage int64
	MaxOutputBytes   int64
	MaxConcurrent    int
	// MaxQueued requests may wait up to MaxQueueWait for one of the
	// MaxConcurrent render slots; only a request beyond that is answered
	// "renderer busy". Zero MaxQueued rejects as soon as every slot is taken.
	MaxQueued    int
	MaxQueueWait time.Duration
}

type ServiceHandler struct {
	renderer  Adapter
	config    ServiceConfig
	admission chan struct{}
	waiting   atomic.Int64
}

func NewServiceHandler(renderer Adapter, config ServiceConfig) (*ServiceHandler, error) {
	config.ServiceToken = strings.TrimSpace(config.ServiceToken)
	config.RenderConfigID = strings.TrimSpace(config.RenderConfigID)
	if renderer == nil || config.ServiceToken == "" || config.RenderConfigID == "" || config.MaxInputBytes < 1 || config.MaxInputBytes > 100*1024*1024 ||
		config.MaxPages < 1 || config.MaxPages > 500 || config.MaxPixelsPerPage < 1 || config.MaxPixelsPerPage > 100_000_000 ||
		config.MaxOutputBytes < 1 || config.MaxOutputBytes > 2<<30 || config.MaxConcurrent < 1 || config.MaxConcurrent > 64 ||
		config.MaxQueued < 0 || config.MaxQueued > 1024 || (config.MaxQueued > 0 && (config.MaxQueueWait <= 0 || config.MaxQueueWait > 30*time.Minute)) {
		return nil, errors.New("document renderer Service configuration is invalid")
	}
	return &ServiceHandler{renderer: renderer, config: config, admission: make(chan struct{}, config.MaxConcurrent)}, nil
}

func (h *ServiceHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.renderer == nil {
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
		return
	}
	provided := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if subtle.ConstantTimeCompare([]byte(provided), []byte(h.config.ServiceToken)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodPost || r.URL.Path != "/v1/render" {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if r.ContentLength > h.config.MaxInputBytes {
		http.Error(w, "input too large", http.StatusRequestEntityTooLarge)
		return
	}
	// Admit before reading the body: a waiting request then holds no payload,
	// so memory stays bounded by MaxConcurrent inputs however many wait.
	sourceID := r.Header.Get("X-Nano-Source-ID")
	release, err := h.admit(r.Context(), sourceID)
	if err != nil {
		slog.Warn("document render rejected", "source_id", sourceID, "error", err)
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	defer release()
	payload, err := io.ReadAll(io.LimitReader(r.Body, h.config.MaxInputBytes+1))
	if err != nil {
		http.Error(w, "invalid input", http.StatusBadRequest)
		return
	}
	if int64(len(payload)) > h.config.MaxInputBytes {
		http.Error(w, "input too large", http.StatusRequestEntityTooLarge)
		return
	}
	request, err := h.requestFromHTTP(r, payload)
	if err != nil {
		http.Error(w, "invalid render request", http.StatusBadRequest)
		return
	}
	started := time.Now()
	result, err := h.renderer.Render(r.Context(), request, payload)
	if err != nil {
		slog.Warn("document render failed", "source_id", request.SourceID, "input_bytes", len(payload),
			"elapsed_ms", time.Since(started).Milliseconds(), "error", err)
		reason := "render failed"
		if errors.Is(err, ErrPageBudgetExceeded) {
			// Distinct from an unreadable document, so the worker can say the
			// Source is too large rather than broken.
			reason = documentTooLargeReason + strings.TrimPrefix(err.Error(), ErrRequestInvalid.Error()+": "+ErrPageBudgetExceeded.Error()+": ")
		} else if errors.Is(err, ErrRequestInvalid) {
			// The document itself was refused ("password required", "PDF has
			// 600 pages, limit 500"); the worker records this reason. Other
			// failures keep command output in the renderer log only.
			reason = "document rejected: " + strings.TrimPrefix(err.Error(), ErrRequestInvalid.Error()+": ")
		}
		http.Error(w, reason, http.StatusUnprocessableEntity)
		return
	}
	slog.Info("document rendered", "source_id", request.SourceID, "input_bytes", len(payload),
		"pages", len(result.Assets), "elapsed_ms", time.Since(started).Milliseconds())
	encoded, err := encodeArchive(request, result)
	if err != nil {
		slog.Warn("document render output invalid", "source_id", request.SourceID, "error", err)
		http.Error(w, "invalid render output", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(encoded)
}

// admit takes a render slot, waiting for one while the request is alive, for
// at most MaxQueueWait, and only if fewer than MaxQueued requests already wait.
// Its errors read as the 503 reason the caller sees. An HTTP/1.1 client that
// disconnects is noticed only once its body is read, so an abandoned waiter
// keeps its place until admitted; a render it then starts is cancelled with
// the request context, or wasted if the body was already buffered.
func (h *ServiceHandler) admit(ctx context.Context, sourceID string) (func(), error) {
	release := func() { <-h.admission }
	select {
	case h.admission <- struct{}{}:
		return release, nil
	default:
	}
	waiting := h.waiting.Add(1)
	defer h.waiting.Add(-1)
	if waiting > int64(h.config.MaxQueued) {
		return nil, fmt.Errorf("renderer busy: %d renders running and %d waiting", h.config.MaxConcurrent, waiting-1)
	}
	started := time.Now()
	timer := time.NewTimer(h.config.MaxQueueWait)
	defer timer.Stop()
	select {
	case h.admission <- struct{}{}:
		slog.Info("document render waited for a slot", "source_id", sourceID,
			"wait_ms", time.Since(started).Milliseconds(), "waiting", h.waiting.Load()-1)
		return release, nil
	case <-timer.C:
		return nil, fmt.Errorf("renderer busy: no render slot after waiting %s", h.config.MaxQueueWait)
	case <-ctx.Done():
		return nil, fmt.Errorf("render request ended after waiting %s for a slot: %w",
			time.Since(started).Round(time.Millisecond), context.Cause(ctx))
	}
}

func (h *ServiceHandler) requestFromHTTP(r *http.Request, payload []byte) (Request, error) {
	mediaType := strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0])
	format := Format("")
	switch mediaType {
	case "application/pdf":
		format = FormatPDF
	case "application/vnd.openxmlformats-officedocument.presentationml.presentation":
		format = FormatPPTX
	}
	maxPages, errPages := strconv.Atoi(r.Header.Get("X-Nano-Max-Pages"))
	dpi, errDPI := strconv.Atoi(r.Header.Get("X-Nano-Render-DPI"))
	maxPixels, errPixels := strconv.ParseInt(r.Header.Get("X-Nano-Max-Pixels-Per-Page"), 10, 64)
	maxOutput, errOutput := strconv.ParseInt(r.Header.Get("X-Nano-Max-Output-Bytes"), 10, 64)
	if errPages != nil || errDPI != nil || errPixels != nil || errOutput != nil || r.Header.Get("X-Nano-Render-Config-ID") != h.config.RenderConfigID ||
		maxPages > h.config.MaxPages || maxPixels > h.config.MaxPixelsPerPage || maxOutput > h.config.MaxOutputBytes {
		return Request{}, ErrRequestInvalid
	}
	request := Request{
		SchemaVersion: 1, SourceID: r.Header.Get("X-Nano-Source-ID"), Format: format,
		InputSHA256: r.Header.Get("X-Nano-Input-SHA256"), InputBytes: int64(len(payload)),
		RenderConfigID: h.config.RenderConfigID, MaxPages: maxPages, DPI: dpi,
		MaxPixelsPerPage: maxPixels, MaxOutputBytes: maxOutput,
	}
	if err := request.Validate(); err != nil {
		return Request{}, err
	}
	digest := sha256.Sum256(payload)
	if hex.EncodeToString(digest[:]) != request.InputSHA256 {
		return Request{}, ErrRequestInvalid
	}
	return request, nil
}

func encodeArchive(request Request, result Result) ([]byte, error) {
	if err := Validate(request, result.Manifest); err != nil || len(result.Assets) != len(result.Manifest.Pages) {
		return nil, ErrManifestInvalid
	}
	var output bytes.Buffer
	archive := zip.NewWriter(&output)
	manifestPayload, err := json.Marshal(result.Manifest)
	if err != nil {
		return nil, ErrManifestInvalid
	}
	if err := writeArchiveFile(archive, "manifest.json", manifestPayload); err != nil {
		return nil, err
	}
	for index, asset := range result.Assets {
		page := result.Manifest.Pages[index]
		if asset.Page != page || int64(len(asset.Payload)) != page.Bytes {
			return nil, ErrManifestInvalid
		}
		digest := sha256.Sum256(asset.Payload)
		configuration, err := png.DecodeConfig(bytes.NewReader(asset.Payload))
		if err != nil || hex.EncodeToString(digest[:]) != page.SHA256 || configuration.Width != page.Width || configuration.Height != page.Height {
			return nil, ErrManifestInvalid
		}
		if err := writeArchiveFile(archive, page.Filename, asset.Payload); err != nil {
			return nil, err
		}
	}
	if document := result.Manifest.UnencryptedPDF; document != nil {
		digest := sha256.Sum256(result.UnencryptedPDF)
		if int64(len(result.UnencryptedPDF)) != document.Bytes || hex.EncodeToString(digest[:]) != document.SHA256 {
			return nil, ErrManifestInvalid
		}
		if err := writeArchiveFile(archive, document.Filename, result.UnencryptedPDF); err != nil {
			return nil, err
		}
	} else if result.UnencryptedPDF != nil {
		return nil, ErrManifestInvalid
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

func writeArchiveFile(archive *zip.Writer, name string, payload []byte) error {
	entry, err := archive.Create(name)
	if err != nil {
		return err
	}
	_, err = entry.Write(payload)
	return err
}
