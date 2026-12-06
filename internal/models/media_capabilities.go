package models

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/huangxinxinyu/nano-notebook/internal/promptcatalog"
)

const ImageEvidenceNormalizerPromptVersion = "source-processing.image-evidence-normalizer@1"

var imageEvidenceNormalizerPrompt = func() promptcatalog.PromptVersion {
	prompt, ok := promptcatalog.MustLoadEmbedded().Resolve("source-processing.image-evidence-normalizer", 1)
	if !ok {
		panic("missing embedded image evidence normalizer prompt")
	}
	return prompt
}()

type TranscriptionRequest struct {
	Model     string
	Filename  string
	MediaType string
	Audio     []byte
}

type TranscriptSegment struct {
	StartMS int64
	EndMS   int64
	Text    string
}

type TranscriptionOutcome struct {
	Segments []TranscriptSegment
	Metadata CapabilityMetadata
}

type VisionRequest struct {
	Model         string
	MediaType     string
	Image         []byte
	Width         int
	Height        int
	PromptVersion string
}

type VisionRegion struct {
	Text                string `json:"text"`
	X, Y, Width, Height float64
}

type VisionOutcome struct {
	Regions  []VisionRegion
	Metadata CapabilityMetadata
}

func (c *BifrostClient) Transcribe(ctx context.Context, request TranscriptionRequest) (TranscriptionOutcome, error) {
	request.Model = strings.TrimSpace(request.Model)
	request.Filename = strings.TrimSpace(request.Filename)
	request.MediaType = strings.ToLower(strings.TrimSpace(request.MediaType))
	if request.Model == "" || request.Filename == "" || filepath.Base(request.Filename) != request.Filename ||
		!allowedAudioMediaType(request.MediaType) || len(request.Audio) == 0 || len(request.Audio) > 100<<20 {
		return TranscriptionOutcome{}, &ModelError{Kind: ErrorInvalidResponse, Err: errors.New("invalid transcription request")}
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	file, err := writer.CreateFormFile("file", request.Filename)
	if err != nil {
		return TranscriptionOutcome{}, err
	}
	if _, err := file.Write(request.Audio); err != nil {
		return TranscriptionOutcome{}, err
	}
	if err := writer.WriteField("model", request.Model); err != nil {
		return TranscriptionOutcome{}, err
	}
	if err := writer.WriteField("response_format", "verbose_json"); err != nil {
		return TranscriptionOutcome{}, err
	}
	if err := writer.Close(); err != nil {
		return TranscriptionOutcome{}, err
	}
	responseBody, latency, err := c.mediaCapabilityRequest(ctx, "/v1/audio/transcriptions", writer.FormDataContentType(), body.Bytes())
	if err != nil {
		return TranscriptionOutcome{}, err
	}
	var decoded struct {
		Segments []struct {
			Start float64 `json:"start"`
			End   float64 `json:"end"`
			Text  string  `json:"text"`
		} `json:"segments"`
		Usage struct {
			InputTokens *int64 `json:"input_tokens"`
			TotalTokens *int64 `json:"total_tokens"`
		} `json:"usage"`
		ExtraFields struct {
			Provider        string `json:"provider"`
			ModelDeployment string `json:"model_deployment"`
		} `json:"extra_fields"`
		Cost         *float64 `json:"cost"`
		CostCurrency string   `json:"cost_currency"`
		CostSource   string   `json:"cost_source"`
	}
	if json.Unmarshal(responseBody, &decoded) != nil || len(decoded.Segments) == 0 || len(decoded.Segments) > 10_000 {
		return TranscriptionOutcome{}, &ModelError{Kind: ErrorInvalidResponse, Err: errors.New("invalid transcription response")}
	}
	segments := make([]TranscriptSegment, 0, len(decoded.Segments))
	var previousEnd int64
	for _, segment := range decoded.Segments {
		text := strings.TrimSpace(segment.Text)
		if text == "" || !utf8.ValidString(text) || utf8.RuneCountInString(text) > 8_000 ||
			math.IsNaN(segment.Start) || math.IsInf(segment.Start, 0) || math.IsNaN(segment.End) || math.IsInf(segment.End, 0) ||
			segment.Start < 0 || segment.End <= segment.Start {
			return TranscriptionOutcome{}, &ModelError{Kind: ErrorInvalidResponse, Err: errors.New("invalid transcription segment")}
		}
		startMS := int64(math.Round(segment.Start * 1000))
		endMS := int64(math.Round(segment.End * 1000))
		if startMS < previousEnd || endMS <= startMS {
			return TranscriptionOutcome{}, &ModelError{Kind: ErrorInvalidResponse, Err: errors.New("overlapping transcription segments")}
		}
		segments = append(segments, TranscriptSegment{StartMS: startMS, EndMS: endMS, Text: text})
		previousEnd = endMS
	}
	metadata, err := capabilityMetadata(request.Model, decoded.ExtraFields.Provider, decoded.ExtraFields.ModelDeployment,
		decoded.Usage.InputTokens, decoded.Usage.TotalTokens, latency, decoded.Cost, decoded.CostCurrency, decoded.CostSource)
	if err != nil {
		return TranscriptionOutcome{}, &ModelError{Kind: ErrorInvalidResponse, Err: err}
	}
	return TranscriptionOutcome{Segments: segments, Metadata: metadata}, nil
}

func (c *BifrostClient) DescribeImage(ctx context.Context, request VisionRequest) (VisionOutcome, error) {
	request.Model = strings.TrimSpace(request.Model)
	request.MediaType = strings.ToLower(strings.TrimSpace(request.MediaType))
	request.PromptVersion = strings.TrimSpace(request.PromptVersion)
	if request.Model == "" || request.PromptVersion != ImageEvidenceNormalizerPromptVersion || !allowedImageMediaType(request.MediaType) || len(request.Image) == 0 || len(request.Image) > 20<<20 ||
		request.Width < 1 || request.Height < 1 || request.Width > 32_768 || request.Height > 32_768 ||
		int64(request.Width)*int64(request.Height) > 100_000_000 || request.PromptVersion == "" {
		return VisionOutcome{}, &ModelError{Kind: ErrorInvalidResponse, Err: errors.New("invalid vision request")}
	}
	type contentPart struct {
		Type     string `json:"type"`
		Text     string `json:"text,omitempty"`
		ImageURL *struct {
			URL string `json:"url"`
		} `json:"image_url,omitempty"`
	}
	systemPrompt := imageEvidenceNormalizerPrompt.Content
	imagePart := contentPart{Type: "image_url", ImageURL: &struct {
		URL string `json:"url"`
	}{URL: "data:" + request.MediaType + ";base64," + base64.StdEncoding.EncodeToString(request.Image)}}
	body, err := json.Marshal(struct {
		Model    string `json:"model"`
		Messages []struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		} `json:"messages"`
		Stream              bool            `json:"stream"`
		MaxCompletionTokens int             `json:"max_completion_tokens"`
		ResponseFormat      json.RawMessage `json:"response_format"`
	}{
		Model: request.Model,
		Messages: []struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		}{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: []contentPart{{Type: "text", Text: fmt.Sprintf("Image bounds: width=%d height=%d.", request.Width, request.Height)}, imagePart}},
		},
		Stream: false, MaxCompletionTokens: c.maxCompletionTokens, ResponseFormat: visionRegionsResponseFormat,
	})
	if err != nil {
		return VisionOutcome{}, err
	}
	responseBody, latency, err := c.mediaCapabilityRequest(ctx, "/v1/chat/completions", "application/json", body)
	if err != nil {
		return VisionOutcome{}, err
	}
	var decoded struct {
		Provider string `json:"provider"`
		Model    string `json:"model"`
		Choices  []struct {
			Message struct {
				Role    string  `json:"role"`
				Content *string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens *int64 `json:"prompt_tokens"`
			TotalTokens  *int64 `json:"total_tokens"`
		} `json:"usage"`
		Cost         *float64 `json:"cost"`
		CostCurrency string   `json:"cost_currency"`
		CostSource   string   `json:"cost_source"`
	}
	if json.Unmarshal(responseBody, &decoded) != nil || len(decoded.Choices) != 1 || decoded.Choices[0].Message.Role != "assistant" ||
		decoded.Choices[0].Message.Content == nil || decoded.Choices[0].FinishReason != "stop" {
		return VisionOutcome{}, &ModelError{Kind: ErrorInvalidResponse, Err: errors.New("invalid vision response")}
	}
	var providerResult struct {
		Regions []VisionRegion `json:"regions"`
	}
	decoder := json.NewDecoder(strings.NewReader(unfenceJSON(*decoded.Choices[0].Message.Content)))
	decoder.DisallowUnknownFields()
	// No regions is a valid answer for a page with nothing readable (a blank
	// or purely decorative page); gemini-3.5-flash-lite returns it that way.
	if decoder.Decode(&providerResult) != nil || providerResult.Regions == nil || len(providerResult.Regions) > 256 {
		return VisionOutcome{}, &ModelError{Kind: ErrorInvalidResponse, Err: errors.New("invalid vision regions")}
	}
	regions := make([]VisionRegion, 0, len(providerResult.Regions))
	for _, region := range providerResult.Regions {
		region.Text = strings.TrimSpace(region.Text)
		if region.Text == "" || !utf8.ValidString(region.Text) || utf8.RuneCountInString(region.Text) > 8_000 ||
			invalidVisionNumber(region.X) || invalidVisionNumber(region.Y) || invalidVisionNumber(region.Width) || invalidVisionNumber(region.Height) ||
			region.Width <= 0 || region.Height <= 0 {
			return VisionOutcome{}, &ModelError{Kind: ErrorInvalidResponse, Err: errors.New("unbounded vision region")}
		}
		// Coordinates only place the evidence on the page, and the model's
		// boxes overrun the image edge by a few percent; clip them to the
		// image instead of failing the page. A box wholly outside is dropped.
		region = clipVisionRegion(region, float64(request.Width), float64(request.Height))
		if region.Width > 0 && region.Height > 0 {
			regions = append(regions, region)
		}
	}
	providerResult.Regions = regions
	metadata, err := capabilityMetadata(request.Model, decoded.Provider, decoded.Model, decoded.Usage.PromptTokens,
		decoded.Usage.TotalTokens, latency, decoded.Cost, decoded.CostCurrency, decoded.CostSource)
	if err != nil {
		return VisionOutcome{}, &ModelError{Kind: ErrorInvalidResponse, Err: err}
	}
	return VisionOutcome{Regions: providerResult.Regions, Metadata: metadata}, nil
}

func (c *BifrostClient) mediaCapabilityRequest(ctx context.Context, path, contentType string, body []byte) ([]byte, time.Duration, error) {
	startedAt := time.Now()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, 0, &ModelError{Kind: ErrorInvalidResponse, Err: err}
	}
	request.Header.Set("Content-Type", contentType)
	request.Header.Set("X-Request-ID", uuid.NewString())
	response, err := c.httpClient.Do(request)
	latency := time.Since(startedAt)
	if err != nil {
		kind := ErrorUnavailable
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			kind = ErrorTimeout
		}
		return nil, latency, &ModelError{Kind: kind, Err: err}
	}
	defer response.Body.Close()
	const responseLimit = 8 << 20
	responseBody, err := io.ReadAll(io.LimitReader(response.Body, responseLimit+1))
	if err != nil {
		return nil, latency, &ModelError{Kind: ErrorInvalidResponse, Err: err}
	}
	if len(responseBody) > responseLimit {
		return nil, latency, &ModelError{Kind: ErrorInvalidResponse, Err: errors.New("Bifrost media response too large")}
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, latency, &ModelError{Kind: ErrorUnavailable, Err: fmt.Errorf("Bifrost status %d", response.StatusCode)}
	}
	return responseBody, latency, nil
}

func allowedAudioMediaType(mediaType string) bool {
	switch mediaType {
	case "audio/mpeg", "audio/wav", "audio/x-wav", "audio/mp4", "audio/x-m4a":
		return true
	default:
		return false
	}
}

func allowedImageMediaType(mediaType string) bool {
	switch mediaType {
	case "image/png", "image/jpeg", "image/webp":
		return true
	default:
		return false
	}
}

func invalidVisionNumber(value float64) bool {
	return math.IsNaN(value) || math.IsInf(value, 0)
}

// unfenceJSON removes one Markdown code fence around a JSON answer, which
// gemini-3.5-flash-lite adds even when told to return only JSON.
func unfenceJSON(content string) string {
	trimmed := strings.TrimSpace(content)
	if !strings.HasPrefix(trimmed, "```") || !strings.HasSuffix(trimmed, "```") || len(trimmed) < 6 {
		return content
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(trimmed, "```"), "```")
	if newline := strings.IndexByte(inner, '\n'); newline >= 0 && strings.TrimSpace(inner[:newline]) == "json" {
		inner = inner[newline+1:]
	}
	return strings.TrimSpace(inner)
}

// visionRegionsResponseFormat asks the provider for JSON that matches
// image_evidence_regions.v1, so the answer is neither fenced nor reshaped
// (x2/y2, nested boxes, missing sizes), which gemini-3.5-flash-lite did
// when the format was stated only in the prompt.
var visionRegionsResponseFormat = json.RawMessage(`{"type":"json_schema","json_schema":{"name":"image_evidence_regions","strict":true,"schema":{"type":"object","additionalProperties":false,"required":["regions"],"properties":{"regions":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["text","x","y","width","height"],"properties":{"text":{"type":"string"},"x":{"type":"number"},"y":{"type":"number"},"width":{"type":"number"},"height":{"type":"number"}}}}}}}}`)

// clipVisionRegion intersects a region with the image bounds.
func clipVisionRegion(region VisionRegion, width, height float64) VisionRegion {
	left, top := math.Max(region.X, 0), math.Max(region.Y, 0)
	right, bottom := math.Min(region.X+region.Width, width), math.Min(region.Y+region.Height, height)
	region.X, region.Y = left, top
	region.Width, region.Height = math.Max(right-left, 0), math.Max(bottom-top, 0)
	return region
}
