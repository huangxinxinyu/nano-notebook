package documentrender

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// documentTooLargeReason starts the renderer's 422 body for a document over
// the page budget; the HTTP Adapter maps it back to ErrPageBudgetExceeded.
const documentTooLargeReason = "document too large: "

var (
	ErrRequestInvalid  = errors.New("document renderer Request is invalid")
	ErrManifestInvalid = errors.New("document renderer Manifest is invalid")
	// ErrRendererUnavailable marks a render that did not run because the
	// renderer was overloaded or unreachable, not because the document is bad.
	// Callers should retry it later rather than fail the document.
	ErrRendererUnavailable = errors.New("document renderer is unavailable")
	// ErrPageBudgetExceeded marks a document with more pages than the
	// request allows. It is also ErrRequestInvalid; callers that tell a
	// too-large document from an unreadable one check this first.
	ErrPageBudgetExceeded = errors.New("document exceeds the page budget")
)

type Format string

const (
	FormatPDF  Format = "pdf"
	FormatPPTX Format = "pptx"
)

type Request struct {
	SchemaVersion    int    `json:"schema_version"`
	SourceID         string `json:"source_id"`
	Format           Format `json:"format"`
	InputSHA256      string `json:"input_sha256"`
	InputBytes       int64  `json:"input_bytes"`
	RenderConfigID   string `json:"render_config_id"`
	MaxPages         int    `json:"max_pages"`
	DPI              int    `json:"dpi"`
	MaxPixelsPerPage int64  `json:"max_pixels_per_page"`
	MaxOutputBytes   int64  `json:"max_output_bytes"`
}

func (r Request) Validate() error {
	if r.SchemaVersion != 1 || !boundedText(r.SourceID, 128) || !boundedText(r.RenderConfigID, 160) ||
		(r.Format != FormatPDF && r.Format != FormatPPTX) || !validSHA256(r.InputSHA256) || r.InputBytes < 1 ||
		r.MaxPages < 1 || r.MaxPages > 500 || r.DPI < 72 || r.DPI > 300 ||
		r.MaxPixelsPerPage < 1 || r.MaxPixelsPerPage > 100_000_000 || r.MaxOutputBytes < 1 || r.MaxOutputBytes > 2<<30 {
		return ErrRequestInvalid
	}
	return nil
}

type Manifest struct {
	SchemaVersion  int    `json:"schema_version"`
	SourceID       string `json:"source_id"`
	Format         Format `json:"format"`
	InputSHA256    string `json:"input_sha256"`
	RenderConfigID string `json:"render_config_id"`
	Pages          []Page `json:"pages"`
	// UnencryptedPDF describes a copy of an encrypted input saved without its
	// security handler, for text extraction the Go parser cannot decrypt.
	UnencryptedPDF *Document `json:"unencrypted_pdf,omitempty"`
}

// UnencryptedPDFFilename names the unencrypted copy inside a render archive.
const UnencryptedPDFFilename = "unencrypted.pdf"

type Document struct {
	Bytes    int64  `json:"bytes"`
	SHA256   string `json:"sha256"`
	Filename string `json:"filename"`
}

type Page struct {
	Ordinal   int    `json:"ordinal"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	MediaType string `json:"media_type"`
	Bytes     int64  `json:"bytes"`
	SHA256    string `json:"sha256"`
	Filename  string `json:"filename"`
}

type Result struct {
	Manifest Manifest
	Assets   []Asset
	// UnencryptedPDF is the payload Manifest.UnencryptedPDF describes.
	UnencryptedPDF []byte
}

type Asset struct {
	Page    Page
	Payload []byte
}

type Adapter interface {
	Render(context.Context, Request, []byte) (Result, error)
}

func Validate(request Request, manifest Manifest) error {
	if err := request.Validate(); err != nil {
		return err
	}
	if manifest.SchemaVersion != 1 || manifest.SourceID != request.SourceID || manifest.Format != request.Format ||
		manifest.InputSHA256 != request.InputSHA256 || manifest.RenderConfigID != request.RenderConfigID ||
		len(manifest.Pages) < 1 || len(manifest.Pages) > request.MaxPages {
		return ErrManifestInvalid
	}
	prefix := "page"
	if request.Format == FormatPPTX {
		prefix = "slide"
	}
	var totalBytes int64
	for index, page := range manifest.Pages {
		ordinal := index + 1
		expectedFilename := fmt.Sprintf("%s-%06d.png", prefix, ordinal)
		if page.Ordinal != ordinal || page.Width < 1 || page.Height < 1 || page.MediaType != "image/png" ||
			page.Bytes < 1 || !validSHA256(page.SHA256) || page.Filename != expectedFilename ||
			int64(page.Width) > request.MaxPixelsPerPage/int64(page.Height) {
			return ErrManifestInvalid
		}
		if totalBytes > request.MaxOutputBytes-page.Bytes {
			return ErrManifestInvalid
		}
		totalBytes += page.Bytes
	}
	if document := manifest.UnencryptedPDF; document != nil {
		if request.Format != FormatPDF || document.Filename != UnencryptedPDFFilename || document.Bytes < 1 ||
			document.Bytes > request.MaxOutputBytes || !validSHA256(document.SHA256) {
			return ErrManifestInvalid
		}
	}
	return nil
}

func validSHA256(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == 32 && value == strings.ToLower(value)
}

func boundedText(value string, maxRunes int) bool {
	return strings.TrimSpace(value) != "" && utf8.ValidString(value) && utf8.RuneCountInString(value) <= maxRunes
}
