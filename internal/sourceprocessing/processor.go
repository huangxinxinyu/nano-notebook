package sourceprocessing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/huangxinxinyu/nano-notebook/internal/documentreading"
	"github.com/huangxinxinyu/nano-notebook/internal/documentrender"
	"github.com/huangxinxinyu/nano-notebook/internal/evidence"
	"github.com/huangxinxinyu/nano-notebook/internal/models"
	"github.com/huangxinxinyu/nano-notebook/internal/normalize"
	"github.com/huangxinxinyu/nano-notebook/internal/objectstore"
	"github.com/huangxinxinyu/nano-notebook/internal/source"
	"github.com/huangxinxinyu/nano-notebook/internal/sourceadmission"
	"github.com/huangxinxinyu/nano-notebook/internal/sourcejobs"
	"github.com/huangxinxinyu/nano-notebook/internal/sourcemap"
	"github.com/huangxinxinyu/nano-notebook/internal/webreader"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrProjectionInvalid    = errors.New("Source projection verification failed")
	ErrRetrievalUnavailable = errors.New("Source retrieval authority is unavailable")
)

type Config struct {
	ExtractionConfigID     string
	ExtractorAdapterID     string
	MaxSourceBytes         int64
	MaxNormalizedRunes     int
	RenderConfigID         string
	RenderMaxPages         int
	RenderDPI              int
	RenderMaxPixelsPerPage int64
	RenderMaxOutputBytes   int64
}

type ProjectionCommand struct {
	Lease      sourcejobs.Lease
	RevisionID string
	Artifact   normalize.Artifact
}

type Projection interface {
	Build(context.Context, ProjectionCommand) error
	Verify(context.Context, ProjectionCommand) error
}

type Extractor interface {
	Extract(context.Context, source.Source, []byte, string) (normalize.Artifact, error)
}

type RenderedExtractor interface {
	ExtractRendered(context.Context, source.Source, []byte, string, documentrender.Result) (normalize.Artifact, error)
}

type MediaModels interface {
	Transcribe(context.Context, models.TranscriptionRequest) (models.TranscriptionOutcome, error)
	DescribeImage(context.Context, models.VisionRequest) (models.VisionOutcome, error)
}

type NativeExtractorConfig struct {
	VisionModel         string
	TranscriptionModel  string
	VisionPromptVersion string
	MaxVisionPages      int
}

type queue interface {
	Advance(context.Context, string, string, source.State, source.State) error
	HoldForReview(context.Context, string, string) error
	CompleteEvidence(context.Context, string, string, string) error
	FailWithDetail(context.Context, string, string, string, string) error
	RecordAttemptError(context.Context, string, string, string) error
}

type publisher interface {
	Publish(context.Context, evidence.PublishCommand) (evidence.Revision, bool, error)
}

type objectReader interface {
	Get(context.Context, string, int64) ([]byte, error)
}

type Processor struct {
	pool       *pgxpool.Pool
	queue      queue
	publisher  publisher
	objects    objectReader
	projection Projection
	extractor  Extractor
	renderer   documentrender.Adapter
	traceSink  TraceSink
	admission  admissionService
	sourceMap  sourceMapMaterializer
	config     Config
}

type admissionService interface {
	Qualify(context.Context, sourcejobs.Lease, source.Source, string, normalize.Artifact) (sourceadmission.Qualification, error)
}

type sourceMapMaterializer interface {
	Materialize(context.Context, sourcemap.MaterializeRequest) (sourcemap.Record, error)
}

func NewProcessor(pool *pgxpool.Pool, queue queue, publisher publisher, objects objectReader, projection Projection, config Config) *Processor {
	if strings.TrimSpace(config.ExtractorAdapterID) == "" {
		config.ExtractorAdapterID = "native-in-process"
	}
	return NewProcessorWithExtractor(pool, queue, publisher, objects, projection, NewNativeExtractor(nil, NativeExtractorConfig{}), config)
}

func NewProcessorWithExtractor(pool *pgxpool.Pool, queue queue, publisher publisher, objects objectReader, projection Projection, extractor Extractor, config Config) *Processor {
	return NewProcessorWithExtractorAndTrace(pool, queue, publisher, objects, projection, extractor, nil, config)
}

func NewProcessorWithExtractorAndTrace(pool *pgxpool.Pool, queue queue, publisher publisher, objects objectReader, projection Projection, extractor Extractor, traceSink TraceSink, config Config) *Processor {
	return NewProcessorWithExtractorTraceAndRenderer(pool, queue, publisher, objects, projection, extractor, nil, traceSink, config)
}

func NewProcessorWithExtractorTraceAndRenderer(pool *pgxpool.Pool, queue queue, publisher publisher, objects objectReader, projection Projection, extractor Extractor, renderer documentrender.Adapter, traceSink TraceSink, config Config) *Processor {
	return &Processor{
		pool: pool, queue: queue, publisher: publisher, objects: objects, projection: projection, extractor: extractor,
		renderer: renderer, traceSink: traceSink, admission: sourceadmission.NewShadowServiceWithoutSearch(sourceadmission.NewStore(pool)), config: config,
	}
}

func (p *Processor) WithAdmission(service admissionService) *Processor {
	if p != nil {
		p.admission = service
	}
	return p
}

func (p *Processor) WithSourceMap(materializer sourceMapMaterializer) *Processor {
	if p != nil {
		p.sourceMap = materializer
	}
	return p
}

func (p *Processor) ProcessLease(ctx context.Context, lease sourcejobs.Lease) (resultErr error) {
	trace := newSourceProcessingTrace(p.traceSink, lease, p.config)
	stage := "source.validating"
	defer func() {
		var pgErr *pgconn.PgError
		if errors.As(resultErr, &pgErr) && strings.HasPrefix(pgErr.Code, "22") {
			// SQLSTATE class 22 (data exception, e.g. an invalid byte
			// sequence) rejects this Source's data on every attempt, so fail
			// now instead of after three lease-expiry retries.
			resultErr = p.failTraced(ctx, lease, trace, "extraction_invalid", stage, resultErr)
		}
		p.recordAttemptError(ctx, lease, stage, resultErr)
		trace.finish(ctx, resultErr)
	}()
	if err := p.validate(lease); err != nil {
		return err
	}
	item, err := p.loadSource(ctx, lease)
	if err != nil {
		return err
	}
	trace.setFormat(string(item.Format))
	payload, err := p.objects.Get(ctx, item.OriginalObjectKey, p.config.MaxSourceBytes)
	if errors.Is(err, objectstore.ErrObjectTooLarge) {
		return p.failTraced(ctx, lease, trace, "processing_budget_exceeded", stage+" original object", err)
	}
	if errors.Is(err, objectstore.ErrNotFound) {
		return p.failTraced(ctx, lease, trace, "source_object_missing", stage+" original object", err)
	}
	if err != nil {
		return err
	}
	digest := sha256.Sum256(payload)
	if int64(len(payload)) != item.ByteSize || hex.EncodeToString(digest[:]) != item.ContentSHA256 {
		return p.failTraced(ctx, lease, trace, "source_integrity_mismatch", stage+" original object",
			fmt.Errorf("stored %d bytes sha256 %s, Source records %d bytes sha256 %s", len(payload), hex.EncodeToString(digest[:]), item.ByteSize, item.ContentSHA256))
	}

	if item.State == source.StateUploaded {
		if err := p.queue.Advance(ctx, lease.ID, lease.LeaseToken, source.StateUploaded, source.StateValidating); err != nil {
			return err
		}
		item.State = source.StateValidating
	}
	if item.State == source.StateValidating {
		if err := p.queue.Advance(ctx, lease.ID, lease.LeaseToken, source.StateValidating, source.StateNormalizing); err != nil {
			return err
		}
		item.State = source.StateNormalizing
	}

	stage = "source.normalizing"
	trace.moveStage(stage)
	rendered, viewerArtifacts, err := p.renderViewerArtifacts(ctx, item, payload)
	if errors.Is(err, documentrender.ErrRendererUnavailable) {
		// The renderer was overloaded or unreachable, so the document was
		// never judged. Return without failing: the lease expires and the job
		// is retried, and recordAttemptError keeps this cause in case the
		// attempts run out (retry_exhausted).
		return fmt.Errorf("render: %w", err)
	}
	if errors.Is(err, documentrender.ErrPageBudgetExceeded) {
		// Too many pages is a size limit, not an unreadable document; the
		// Research model sees processing_budget_exceeded and can look for a
		// shorter version instead of another copy of the same file.
		return p.failTraced(ctx, lease, trace, "processing_budget_exceeded", stage+" render", err)
	}
	if err != nil {
		return p.failTraced(ctx, lease, trace, "extraction_invalid", stage+" render", err)
	}
	var artifact normalize.Artifact
	if extractor, ok := p.extractor.(RenderedExtractor); ok && (item.Format == source.FormatPDF || item.Format == source.FormatPPTX) {
		textPayload := payload
		if item.Format == source.FormatPDF && len(rendered.UnencryptedPDF) > 0 {
			// The renderer saved this encrypted PDF without its security
			// handler; the Go parser cannot decrypt AES-256 itself. The
			// original stays the Source's payload and identity.
			textPayload = rendered.UnencryptedPDF
		}
		artifact, err = extractor.ExtractRendered(ctx, item, textPayload, p.config.ExtractionConfigID, rendered)
	} else {
		artifact, err = p.extractor.Extract(ctx, item, payload, p.config.ExtractionConfigID)
	}
	if errors.Is(err, normalize.ErrProcessingBudget) {
		return p.failTraced(ctx, lease, trace, "processing_budget_exceeded", stage+" extract", err)
	}
	if err != nil {
		return p.failTraced(ctx, lease, trace, "extraction_invalid", stage+" extract", err)
	}
	if err := normalize.Validate(artifact); err != nil {
		return p.failTraced(ctx, lease, trace, "extraction_invalid", stage+" validate", err)
	}
	trace.setCoverage(artifact)
	if artifact.Coverage.TotalRunes > p.config.MaxNormalizedRunes {
		return p.failTraced(ctx, lease, trace, "processing_budget_exceeded", stage+" validate",
			fmt.Errorf("normalized text has %d runes, limit %d", artifact.Coverage.TotalRunes, p.config.MaxNormalizedRunes))
	}
	revisionID := stableRevisionID(item.ID, artifact.ExtractionConfigID)
	stage = "source.segmenting"
	trace.moveStage(stage)
	if item.State == source.StateNormalizing {
		if _, _, err := p.publisher.Publish(ctx, evidence.PublishCommand{
			RevisionID: revisionID, JobID: lease.ID, LeaseToken: lease.LeaseToken, Artifact: artifact, ViewerArtifacts: viewerArtifacts,
		}); err != nil {
			return err
		}
		item.State = source.StateSegmenting
	}
	if item.Format == source.FormatPDF && p.sourceMap != nil {
		if _, err := p.sourceMap.Materialize(ctx, sourcemap.MaterializeRequest{
			SourceID: item.ID, NotebookID: item.NotebookID, RevisionID: revisionID,
			OriginalSHA256: item.ContentSHA256, Payload: payload, Normalized: artifact,
		}); err != nil {
			return err
		}
	}
	command := ProjectionCommand{Lease: lease, RevisionID: revisionID, Artifact: artifact}
	if item.State == source.StateSegmenting {
		if err := p.queue.Advance(ctx, lease.ID, lease.LeaseToken, source.StateSegmenting, source.StateQualifying); err != nil {
			return err
		}
		item.State = source.StateQualifying
	}
	stage = "source.qualifying"
	trace.moveStage(stage)
	if item.State == source.StateQualifying {
		qualification, err := p.admission.Qualify(ctx, lease, item, revisionID, artifact)
		if err != nil {
			return err
		}
		if qualification.PauseBeforeProjection {
			return p.queue.HoldForReview(ctx, lease.ID, lease.LeaseToken)
		}
	}
	stage = "source.indexing"
	trace.moveStage(stage)
	if item.State == source.StateQualifying {
		if err := p.projection.Build(ctx, command); err != nil {
			if errors.Is(err, ErrRetrievalUnavailable) {
				return p.failTraced(ctx, lease, trace, "retrieval_unavailable", stage, err)
			}
			if errors.Is(err, ErrProjectionInvalid) {
				return p.failTraced(ctx, lease, trace, "projection_invalid", stage, err)
			}
			return err
		}
		if err := p.queue.Advance(ctx, lease.ID, lease.LeaseToken, source.StateQualifying, source.StateIndexing); err != nil {
			return err
		}
		item.State = source.StateIndexing
	}
	stage = "source.verifying"
	trace.moveStage(stage)
	if item.State == source.StateIndexing {
		if err := p.projection.Verify(ctx, command); err != nil {
			if errors.Is(err, ErrProjectionInvalid) {
				return p.failTraced(ctx, lease, trace, "projection_invalid", stage, err)
			}
			return err
		}
		if err := p.queue.Advance(ctx, lease.ID, lease.LeaseToken, source.StateIndexing, source.StateVerifying); err != nil {
			return err
		}
		item.State = source.StateVerifying
	}
	if item.State != source.StateVerifying {
		return fmt.Errorf("unsupported resumable Source state %q", item.State)
	}
	return p.queue.CompleteEvidence(ctx, lease.ID, lease.LeaseToken, revisionID)
}

func (p *Processor) renderViewerArtifacts(ctx context.Context, item source.Source, payload []byte) (documentrender.Result, []evidence.ViewerArtifact, error) {
	if item.Format != source.FormatPDF && item.Format != source.FormatPPTX {
		return documentrender.Result{}, nil, nil
	}
	if p.renderer == nil || strings.TrimSpace(p.config.RenderConfigID) == "" || p.config.RenderMaxPages < 1 || p.config.RenderDPI < 72 ||
		p.config.RenderMaxPixelsPerPage < 1 || p.config.RenderMaxOutputBytes < 1 {
		return documentrender.Result{}, nil, errors.New("document renderer is not configured")
	}
	format := documentrender.FormatPDF
	if item.Format == source.FormatPPTX {
		format = documentrender.FormatPPTX
	}
	result, err := p.renderer.Render(ctx, documentrender.Request{
		SchemaVersion: 1, SourceID: item.ID, Format: format, InputSHA256: item.ContentSHA256, InputBytes: item.ByteSize,
		RenderConfigID: p.config.RenderConfigID, MaxPages: p.config.RenderMaxPages, DPI: p.config.RenderDPI,
		MaxPixelsPerPage: p.config.RenderMaxPixelsPerPage, MaxOutputBytes: p.config.RenderMaxOutputBytes,
	}, payload)
	if err != nil {
		return documentrender.Result{}, nil, err
	}
	viewers := make([]evidence.ViewerArtifact, 0, len(result.Assets))
	for _, asset := range result.Assets {
		viewers = append(viewers, evidence.ViewerArtifact{
			Ordinal: asset.Page.Ordinal, Width: asset.Page.Width, Height: asset.Page.Height, MediaType: asset.Page.MediaType,
			Bytes: asset.Page.Bytes, SHA256: asset.Page.SHA256, Filename: asset.Page.Filename,
			RenderConfigID: result.Manifest.RenderConfigID, Payload: asset.Payload,
		})
	}
	return result, viewers, nil
}

func (p *Processor) validate(lease sourcejobs.Lease) error {
	if p == nil || p.pool == nil || p.queue == nil || p.publisher == nil || p.objects == nil || p.projection == nil || p.admission == nil ||
		p.extractor == nil ||
		strings.TrimSpace(p.config.ExtractionConfigID) == "" || p.config.MaxSourceBytes <= 0 || p.config.MaxNormalizedRunes <= 0 ||
		strings.TrimSpace(lease.ID) == "" || strings.TrimSpace(lease.SourceID) == "" || strings.TrimSpace(lease.NotebookID) == "" || strings.TrimSpace(lease.LeaseToken) == "" {
		return errors.New("invalid Source Processor")
	}
	return nil
}

func (p *Processor) loadSource(ctx context.Context, lease sourcejobs.Lease) (source.Source, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return source.Source{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `set local role nano_worker`); err != nil {
		return source.Source{}, err
	}
	var item source.Source
	err = tx.QueryRow(ctx, `
		select s.id, s.notebook_id, s.input_kind, s.title, s.format, s.media_type, s.byte_size,
			s.content_sha256, s.original_object_key, coalesce(s.origin_url,''), coalesce(s.final_url,''), s.state, s.created_at, s.updated_at
		from source_sources s join source_processing_jobs j on j.source_id=s.id
		where s.id=$1 and s.notebook_id=$2 and j.id=$3 and j.status='running'
			and j.lease_token=$4::uuid and j.lease_expires_at > now()
	`, lease.SourceID, lease.NotebookID, lease.ID, lease.LeaseToken).Scan(
		&item.ID, &item.NotebookID, &item.InputKind, &item.Title, &item.Format, &item.MediaType, &item.ByteSize,
		&item.ContentSHA256, &item.OriginalObjectKey, &item.OriginURL, &item.FinalURL, &item.State, &item.CreatedAt, &item.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return source.Source{}, sourcejobs.ErrLeaseLost
	}
	if err != nil {
		return source.Source{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return source.Source{}, err
	}
	return item, nil
}

type NativeExtractor struct {
	media     MediaModels
	webReader webreader.Adapter
	config    NativeExtractorConfig
	pdf       *documentreading.PDFExtractor
}

func NewNativeExtractor(media MediaModels, config NativeExtractorConfig) *NativeExtractor {
	return NewNativeExtractorWithWebReader(media, nil, config)
}

// NewNativeExtractorWithWebReader additionally wires the web-reader sidecar
// used as a fallback when deterministic HTML extraction fails the quality
// gate (JS-rendered shells, bot walls, thin server HTML). A nil reader keeps
// the legacy behavior: quality-gate failures stay failures.
func NewNativeExtractorWithWebReader(media MediaModels, webReader webreader.Adapter, config NativeExtractorConfig) *NativeExtractor {
	config.VisionModel = strings.TrimSpace(config.VisionModel)
	config.TranscriptionModel = strings.TrimSpace(config.TranscriptionModel)
	config.VisionPromptVersion = strings.TrimSpace(config.VisionPromptVersion)
	if config.MaxVisionPages == 0 {
		config.MaxVisionPages = 20
	}
	return &NativeExtractor{
		media: media, webReader: webReader, config: config,
		pdf: documentreading.NewPDFExtractor(media, documentreading.PDFExtractorConfig{
			VisionModel: config.VisionModel, VisionPromptVersion: config.VisionPromptVersion, MaxVisionPages: config.MaxVisionPages,
		}),
	}
}

func (e *NativeExtractor) ExtractRendered(ctx context.Context, item source.Source, payload []byte, extractionConfigID string, rendered documentrender.Result) (normalize.Artifact, error) {
	if item.Format == source.FormatPDF {
		return e.pdf.Extract(ctx, documentreading.PDFDocument{
			ID: item.ID, Payload: payload, ExtractionConfigID: extractionConfigID,
		}, rendered)
	}
	if item.Format != source.FormatPPTX {
		return e.Extract(ctx, item, payload, extractionConfigID)
	}
	missing, err := normalize.PPTXSlidesRequiringVision(payload)
	if err != nil {
		return normalize.Artifact{}, err
	}
	if len(missing) == 0 {
		return e.Extract(ctx, item, payload, extractionConfigID)
	}
	if e == nil || e.media == nil || e.config.VisionModel == "" || e.config.VisionPromptVersion == "" ||
		e.config.MaxVisionPages < 1 || len(missing) > e.config.MaxVisionPages {
		return normalize.Artifact{}, normalize.ErrProcessingBudget
	}
	assets := make(map[int]documentrender.Asset, len(rendered.Assets))
	for _, asset := range rendered.Assets {
		assets[asset.Page.Ordinal] = asset
	}
	visualPages := make([]normalize.VisualPage, 0, len(missing))
	for _, ordinal := range missing {
		asset, ok := assets[ordinal]
		if !ok {
			return normalize.Artifact{}, errors.New("rendered PDF page is missing")
		}
		outcome, err := e.media.DescribeImage(ctx, models.VisionRequest{
			Model: e.config.VisionModel, MediaType: "image/png", Image: asset.Payload,
			Width: asset.Page.Width, Height: asset.Page.Height, PromptVersion: e.config.VisionPromptVersion,
		})
		if err != nil {
			return normalize.Artifact{}, err
		}
		regions := make([]normalize.ImageRegion, 0, len(outcome.Regions))
		for _, region := range outcome.Regions {
			regions = append(regions, normalize.ImageRegion{Text: region.Text, X: region.X, Y: region.Y, Width: region.Width, Height: region.Height})
		}
		visualPages = append(visualPages, normalize.VisualPage{
			Ordinal: ordinal, Width: asset.Page.Width, Height: asset.Page.Height, Regions: regions,
		})
	}
	input := normalize.Input{
		SourceID: item.ID, ExtractionConfigID: extractionConfigID, Format: string(item.Format), Payload: payload,
	}
	return normalize.PPTXWithVisualSlides(input, visualPages)
}

func (e *NativeExtractor) Extract(ctx context.Context, item source.Source, payload []byte, extractionConfigID string) (normalize.Artifact, error) {
	input := normalize.Input{
		SourceID: item.ID, ExtractionConfigID: extractionConfigID,
		Format: string(item.Format), Payload: payload,
	}
	switch item.Format {
	case source.FormatTXT, source.FormatMarkdown:
		return normalize.Text(input)
	case source.FormatPDF:
		return normalize.PDF(input)
	case source.FormatDOCX, source.FormatPPTX:
		return normalize.OOXML(input)
	case source.FormatHTML:
		input.ExtractionConfigID = htmlPrimaryExtractionConfigID
		artifact, err := normalize.HTML(input)
		if err == nil {
			return artifact, nil
		}
		// Quality-gate rejections are exactly the cases a full web reader
		// (Readability + optional browser render) can plausibly rescue;
		// structural errors (budget, malformed DOM) are not retried.
		if !errors.Is(err, normalize.ErrHTMLQuality) {
			return normalize.Artifact{}, err
		}
		return e.readViaWebReader(ctx, item, err)
	case source.FormatPNG, source.FormatJPEG, source.FormatWebP:
		if e == nil || e.media == nil || e.config.VisionModel == "" || e.config.VisionPromptVersion == "" {
			return normalize.Artifact{}, errors.New("vision Extractor Adapter is not configured")
		}
		width, height, err := normalize.ImageDimensions(string(item.Format), payload)
		if err != nil {
			return normalize.Artifact{}, err
		}
		outcome, err := e.media.DescribeImage(ctx, models.VisionRequest{
			Model: e.config.VisionModel, MediaType: item.MediaType, Image: payload,
			Width: width, Height: height, PromptVersion: e.config.VisionPromptVersion,
		})
		if err != nil {
			return normalize.Artifact{}, err
		}
		regions := make([]normalize.ImageRegion, 0, len(outcome.Regions))
		for _, region := range outcome.Regions {
			regions = append(regions, normalize.ImageRegion{
				Text: region.Text, X: region.X, Y: region.Y, Width: region.Width, Height: region.Height,
			})
		}
		return normalize.Image(input, regions)
	case source.FormatMP3, source.FormatWAV, source.FormatM4A:
		if e == nil || e.media == nil || e.config.TranscriptionModel == "" {
			return normalize.Artifact{}, errors.New("transcription Extractor Adapter is not configured")
		}
		outcome, err := e.media.Transcribe(ctx, models.TranscriptionRequest{
			Model: e.config.TranscriptionModel, Filename: item.Title, MediaType: item.MediaType, Audio: payload,
		})
		if err != nil {
			return normalize.Artifact{}, err
		}
		segments := make([]normalize.TranscriptSegment, 0, len(outcome.Segments))
		for _, segment := range outcome.Segments {
			segments = append(segments, normalize.TranscriptSegment{StartMS: segment.StartMS, EndMS: segment.EndMS, Text: segment.Text})
		}
		return normalize.Transcript(input, segments)
	case source.FormatYouTube:
		return normalize.YouTube(input)
	default:
		return normalize.Artifact{}, errors.New("Extractor Adapter is not configured for Source format")
	}
}

// Extraction config used when the web-reader sidecar rescued a Source the
// deterministic html-primary-v2 gate rejected. The original HTML bytes and
// their SHA256 remain the stored evidence; this revision is derived content,
// which is why it publishes under its own extraction config (ADR-0021).
const (
	htmlPrimaryExtractionConfigID = "html-primary-v2"
	htmlReaderExtractionConfigID  = "html-reader-v1"
	// webReaderMaxChars bounds the sidecar request; the Processor's
	// MaxNormalizedRunes budget still applies to the resulting artifact.
	webReaderMaxChars = 250_000
	// minWebReaderRunes mirrors normalize's minimum useful HTML content; a
	// web-reader rescue below it is treated as a failed rescue.
	minWebReaderRunes = 60
)

func (e *NativeExtractor) readViaWebReader(ctx context.Context, item source.Source, cause error) (normalize.Artifact, error) {
	if e == nil || e.webReader == nil || strings.TrimSpace(item.FinalURL) == "" {
		return normalize.Artifact{}, cause
	}
	page, err := e.webReader.Parse(ctx, webreader.Request{
		URL: strings.TrimSpace(item.FinalURL), Format: webreader.FormatMarkdown, MaxChars: webReaderMaxChars,
	})
	if err != nil {
		return normalize.Artifact{}, fmt.Errorf("%w; web-reader fallback failed: %v", cause, err)
	}
	if utf8.RuneCountInString(strings.TrimSpace(page.Content)) < minWebReaderRunes {
		return normalize.Artifact{}, fmt.Errorf("%w; web-reader fallback content is too thin", cause)
	}
	input := normalize.Input{
		SourceID: item.ID, ExtractionConfigID: htmlReaderExtractionConfigID,
		Format: "markdown", Payload: []byte(page.Content),
	}
	artifact, err := normalize.Text(input)
	if err != nil {
		return normalize.Artifact{}, fmt.Errorf("%w; web-reader fallback artifact invalid: %v", cause, err)
	}
	return artifact, nil
}

// failTraced fails the job with code and keeps the error behind it: where it
// happened and what it said. One code covers several causes (a busy renderer,
// a render timeout, an unparsable PDF), so the code alone cannot be diagnosed.
func (p *Processor) failTraced(ctx context.Context, lease sourcejobs.Lease, trace *sourceProcessingTrace, code, where string, cause error) error {
	trace.markFailure(code)
	detail := where
	if cause != nil {
		detail += ": " + cause.Error()
	}
	slog.Warn("Source processing failed", "job_id", lease.ID, "source_id", lease.SourceID,
		"attempt_no", lease.AttemptNo, "error_code", code, "detail", detail)
	return p.queue.FailWithDetail(ctx, lease.ID, lease.LeaseToken, code, detail)
}

// recordAttemptError keeps the error of an attempt that will be retried, so
// a job that ends in retry_exhausted still says why.
func (p *Processor) recordAttemptError(ctx context.Context, lease sourcejobs.Lease, stage string, err error) {
	if err == nil || errors.Is(err, sourcejobs.ErrLeaseLost) || errors.Is(err, context.Canceled) {
		return
	}
	detail := stage + ": " + err.Error()
	slog.Warn("Source processing attempt failed", "job_id", lease.ID, "source_id", lease.SourceID,
		"attempt_no", lease.AttemptNo, "detail", detail)
	if p.queue == nil {
		return
	}
	if recordErr := p.queue.RecordAttemptError(context.WithoutCancel(ctx), lease.ID, lease.LeaseToken, detail); recordErr != nil {
		slog.Warn("Source processing attempt error not recorded", "job_id", lease.ID, "error", recordErr)
	}
}

func stableRevisionID(sourceID, extractionConfigID string) string {
	digest := sha256.Sum256([]byte(sourceID + "\x00" + extractionConfigID))
	return "evr_" + hex.EncodeToString(digest[:16])
}
