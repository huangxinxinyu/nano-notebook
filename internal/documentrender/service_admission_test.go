package documentrender_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/huangxinxinyu/nano-notebook/internal/documentrender"
)

// blockingRenderer holds every render until release is closed, so a test can
// keep the render slots taken.
type blockingRenderer struct {
	started chan struct{}
	release chan struct{}
	result  documentrender.Result
}

func (r *blockingRenderer) Render(ctx context.Context, _ documentrender.Request, _ []byte) (documentrender.Result, error) {
	r.started <- struct{}{}
	select {
	case <-r.release:
		return r.result, nil
	case <-ctx.Done():
		return documentrender.Result{}, ctx.Err()
	}
}

type admissionFixture struct {
	handler  *documentrender.ServiceHandler
	renderer *blockingRenderer
	adapter  *documentrender.HTTPAdapter
	request  documentrender.Request
	payload  []byte
}

func newAdmissionFixture(t *testing.T, maxQueued int, maxQueueWait time.Duration) admissionFixture {
	t.Helper()
	payload := []byte("%PDF admission fixture")
	inputDigest := sha256.Sum256(payload)
	page := encodedPage(t, 32, 20)
	pageDigest := sha256.Sum256(page)
	request := documentrender.Request{
		SchemaVersion: 1, SourceID: "src_admission", Format: documentrender.FormatPDF,
		InputSHA256: hex.EncodeToString(inputDigest[:]), InputBytes: int64(len(payload)), RenderConfigID: "pdfium-v1",
		MaxPages: 2, DPI: 144, MaxPixelsPerPage: 1_000_000, MaxOutputBytes: 1 << 20,
	}
	manifest := documentrender.Manifest{
		SchemaVersion: 1, SourceID: request.SourceID, Format: documentrender.FormatPDF,
		InputSHA256: request.InputSHA256, RenderConfigID: "pdfium-v1",
		Pages: []documentrender.Page{{Ordinal: 1, Width: 32, Height: 20, MediaType: "image/png", Bytes: int64(len(page)), SHA256: hex.EncodeToString(pageDigest[:]), Filename: "page-000001.png"}},
	}
	renderer := &blockingRenderer{
		started: make(chan struct{}, 8), release: make(chan struct{}),
		result: documentrender.Result{Manifest: manifest, Assets: []documentrender.Asset{{Page: manifest.Pages[0], Payload: page}}},
	}
	handler, err := documentrender.NewServiceHandler(renderer, documentrender.ServiceConfig{
		ServiceToken: "renderer-token", RenderConfigID: "pdfium-v1", MaxInputBytes: 1 << 20,
		MaxPages: 10, MaxPixelsPerPage: 2_000_000, MaxOutputBytes: 4 << 20, MaxConcurrent: 1,
		MaxQueued: maxQueued, MaxQueueWait: maxQueueWait,
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	adapter, err := documentrender.NewHTTPAdapter(documentrender.HTTPConfig{Endpoint: server.URL, ServiceToken: "renderer-token", HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return admissionFixture{handler: handler, renderer: renderer, adapter: adapter, request: request, payload: payload}
}

// render starts a render in the background and returns where its error lands.
func (f admissionFixture) render(ctx context.Context) <-chan error {
	done := make(chan error, 1)
	go func() {
		_, err := f.adapter.Render(ctx, f.request, f.payload)
		done <- err
	}()
	return done
}

func waitFor(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func receive(t *testing.T, what string, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		return nil
	}
}

func TestServiceQueuesRequestWhileEverySlotIsBusyThenRendersIt(t *testing.T) {
	fixture := newAdmissionFixture(t, 4, time.Minute)
	first := fixture.render(context.Background())
	<-fixture.renderer.started
	second := fixture.render(context.Background())
	waitFor(t, "second request to queue", func() bool { return fixture.handler.Waiting() == 1 })
	select {
	case <-fixture.renderer.started:
		t.Fatal("second render ran while the only slot was taken")
	case err := <-second:
		t.Fatalf("second request answered while queued: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	close(fixture.renderer.release)
	if err := receive(t, "first render", first); err != nil {
		t.Fatalf("first render: %v", err)
	}
	if err := receive(t, "queued render", second); err != nil {
		t.Fatalf("queued render: %v", err)
	}
	if fixture.handler.Waiting() != 0 {
		t.Fatalf("waiting=%d after both renders", fixture.handler.Waiting())
	}
}

func TestServiceAnswersBusyOnlyBeyondTheQueueBound(t *testing.T) {
	fixture := newAdmissionFixture(t, 1, time.Minute)
	first := fixture.render(context.Background())
	<-fixture.renderer.started
	second := fixture.render(context.Background())
	waitFor(t, "second request to queue", func() bool { return fixture.handler.Waiting() == 1 })

	_, err := fixture.adapter.Render(context.Background(), fixture.request, fixture.payload)
	if !errors.Is(err, documentrender.ErrRendererUnavailable) || !strings.Contains(err.Error(), "status 503") ||
		!strings.Contains(err.Error(), "renderer busy: 1 renders running and 1 waiting") {
		t.Fatalf("over-bound render error = %v", err)
	}

	close(fixture.renderer.release)
	if err := receive(t, "first render", first); err != nil {
		t.Fatalf("first render: %v", err)
	}
	if err := receive(t, "queued render", second); err != nil {
		t.Fatalf("queued render: %v", err)
	}
}

func TestServiceAnswersBusyWhenTheQueueWaitRunsOut(t *testing.T) {
	fixture := newAdmissionFixture(t, 4, 50*time.Millisecond)
	first := fixture.render(context.Background())
	<-fixture.renderer.started

	_, err := fixture.adapter.Render(context.Background(), fixture.request, fixture.payload)
	if !errors.Is(err, documentrender.ErrRendererUnavailable) || !strings.Contains(err.Error(), "no render slot after waiting 50ms") {
		t.Fatalf("timed-out wait error = %v", err)
	}
	close(fixture.renderer.release)
	if err := receive(t, "first render", first); err != nil {
		t.Fatalf("first render: %v", err)
	}
}

// The server notices a vanished HTTP/1.1 client only once it reads the body,
// which it does after admission. An abandoned waiter therefore keeps its
// place until a slot frees and then leaves; it must not wedge the queue.
func TestServiceQueueRecoversFromAnAbandonedWaiter(t *testing.T) {
	fixture := newAdmissionFixture(t, 2, time.Minute)
	first := fixture.render(context.Background())
	<-fixture.renderer.started
	ctx, cancel := context.WithCancel(context.Background())
	abandoned := fixture.render(ctx)
	waitFor(t, "request to queue", func() bool { return fixture.handler.Waiting() == 1 })
	cancel()
	if err := receive(t, "abandoned render", abandoned); !errors.Is(err, context.Canceled) || errors.Is(err, documentrender.ErrRendererUnavailable) {
		t.Fatalf("abandoned render error = %v", err)
	}
	close(fixture.renderer.release)
	if err := receive(t, "first render", first); err != nil {
		t.Fatalf("first render: %v", err)
	}
	waitFor(t, "abandoned waiter to leave", func() bool { return fixture.handler.Waiting() == 0 })
	if _, err := fixture.adapter.Render(context.Background(), fixture.request, fixture.payload); err != nil {
		t.Fatalf("render after abandoned waiter: %v", err)
	}
}

func TestServiceWithoutQueueRejectsAsSoonAsSlotsAreTaken(t *testing.T) {
	fixture := newAdmissionFixture(t, 0, 0)
	first := fixture.render(context.Background())
	<-fixture.renderer.started
	if _, err := fixture.adapter.Render(context.Background(), fixture.request, fixture.payload); !errors.Is(err, documentrender.ErrRendererUnavailable) {
		t.Fatalf("busy render error = %v", err)
	}
	close(fixture.renderer.release)
	if err := receive(t, "first render", first); err != nil {
		t.Fatalf("first render: %v", err)
	}
}

func TestServiceTellsTheWorkerWhyADocumentWasRejected(t *testing.T) {
	for name, testCase := range map[string]struct {
		err      error
		reason   string
		tooLarge bool
	}{
		"too many pages": {err: fmt.Errorf("%w: %w: exit status 6: PDF has 600 pages, limit 500", documentrender.ErrRequestInvalid, documentrender.ErrPageBudgetExceeded),
			reason: "status 422: document too large: exit status 6: PDF has 600 pages, limit 500", tooLarge: true},
		"refused document": {err: fmt.Errorf("%w: exit status 3: PDFium cannot open the document: password required", documentrender.ErrRequestInvalid),
			reason: "status 422: document rejected: exit status 3: PDFium cannot open the document: password required"},
		"renderer fault": {err: errors.New("PDF rasterization failed: exit status 5: internal detail"), reason: "status 422: render failed"},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newAdmissionFixture(t, 0, 0)
			handler, err := documentrender.NewServiceHandler(&recordingRenderer{err: testCase.err}, documentrender.ServiceConfig{
				ServiceToken: "renderer-token", RenderConfigID: "pdfium-v1", MaxInputBytes: 1 << 20,
				MaxPages: 10, MaxPixelsPerPage: 2_000_000, MaxOutputBytes: 4 << 20, MaxConcurrent: 1,
			})
			if err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(handler)
			defer server.Close()
			adapter, err := documentrender.NewHTTPAdapter(documentrender.HTTPConfig{Endpoint: server.URL, ServiceToken: "renderer-token", HTTPClient: server.Client()})
			if err != nil {
				t.Fatal(err)
			}
			_, err = adapter.Render(context.Background(), fixture.request, fixture.payload)
			if err == nil || errors.Is(err, documentrender.ErrRendererUnavailable) || !strings.HasSuffix(err.Error(), testCase.reason) ||
				errors.Is(err, documentrender.ErrPageBudgetExceeded) != testCase.tooLarge {
				t.Fatalf("Render error = %v, want suffix %q and page budget %v", err, testCase.reason, testCase.tooLarge)
			}
		})
	}
}

func TestHTTPAdapterMarksUnreachableRendererUnavailableButKeepsRenderFailures(t *testing.T) {
	payload := []byte("%PDF fixture")
	digest := sha256.Sum256(payload)
	request := documentrender.Request{
		SchemaVersion: 1, SourceID: "src_http_errors", Format: documentrender.FormatPDF,
		InputSHA256: hex.EncodeToString(digest[:]), InputBytes: int64(len(payload)), RenderConfigID: "pdfium-v1",
		MaxPages: 2, DPI: 144, MaxPixelsPerPage: 1_000_000, MaxOutputBytes: 1 << 20,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "render failed", http.StatusUnprocessableEntity)
	}))
	adapter, err := documentrender.NewHTTPAdapter(documentrender.HTTPConfig{Endpoint: server.URL, ServiceToken: "renderer-token", HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := adapter.Render(context.Background(), request, payload); err == nil || errors.Is(err, documentrender.ErrRendererUnavailable) ||
		!strings.Contains(err.Error(), "status 422: render failed") {
		t.Fatalf("render failure error = %v", err)
	}
	server.Close()
	if _, err := adapter.Render(context.Background(), request, payload); !errors.Is(err, documentrender.ErrRendererUnavailable) {
		t.Fatalf("unreachable renderer error = %v", err)
	}
}
