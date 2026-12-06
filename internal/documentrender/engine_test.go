package documentrender_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/huangxinxinyu/nano-notebook/internal/documentrender"
)

type commandCall struct {
	dir  string
	name string
	args []string
}

type fakeCommandRunner struct {
	calls []commandCall
	run   func(context.Context, string, string, ...string) error
}

func (r *fakeCommandRunner) Run(ctx context.Context, dir, name string, args ...string) error {
	r.calls = append(r.calls, commandCall{dir: dir, name: name, args: append([]string(nil), args...)})
	if r.run != nil {
		return r.run(ctx, dir, name, args...)
	}
	return nil
}

func TestEngineInvokesPinnedPDFiumWithoutShellAndReturnsOrderedPages(t *testing.T) {
	payload := rendererPDF("one", "two")
	pageOne := encodedPage(t, 612, 792)
	pageTwo := encodedPage(t, 300, 400)
	runner := &fakeCommandRunner{run: func(_ context.Context, dir, name string, args ...string) error {
		if name != "/opt/pdfium/pdfium_test" || len(args) != 5 || args[0] != "--png" || args[1] != "--scale=2" || args[2] != "--max-pixels=2000000" ||
			args[3] != "--max-pages=2" || args[4] != filepath.Join(dir, "input.pdf") {
			return fmt.Errorf("unexpected command %q %q", name, args)
		}
		if err := os.WriteFile(filepath.Join(dir, "input.pdf.1.png"), pageTwo, 0o600); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, "input.pdf.0.png"), pageOne, 0o600)
	}}
	engine, err := documentrender.NewEngine(documentrender.EngineConfig{
		RenderConfigID: "pdfium-v1", PDFiumBinary: "/opt/pdfium/pdfium_test", LibreOfficeBinary: "/usr/bin/soffice",
		ScratchRoot: t.TempDir(), MaxRuntime: time.Second, MaxConvertedPDFBytes: 8 << 20, Runner: runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := engine.Render(context.Background(), renderRequest(payload, documentrender.FormatPDF, "pdfium-v1", 2), payload)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if len(runner.calls) != 1 || len(result.Assets) != 2 || result.Assets[0].Page.Filename != "page-000001.png" ||
		result.Assets[1].Page.Filename != "page-000002.png" || !bytes.Equal(result.Assets[0].Payload, pageOne) || !bytes.Equal(result.Assets[1].Payload, pageTwo) {
		t.Fatalf("calls=%+v result=%+v", runner.calls, result)
	}
}

// exitError stands in for *exec.ExitError: a failed command with an exit
// code and the reason it printed.
type exitError struct {
	code   int
	reason string
}

func (e exitError) Error() string { return fmt.Sprintf("exit status %d: %s", e.code, e.reason) }
func (e exitError) ExitCode() int { return e.code }

func pdfiumEngine(t *testing.T, runner *fakeCommandRunner) *documentrender.Engine {
	t.Helper()
	engine, err := documentrender.NewEngine(documentrender.EngineConfig{
		RenderConfigID: "pdfium-v1", PDFiumBinary: "pdfium_render", LibreOfficeBinary: "soffice", ScratchRoot: t.TempDir(),
		MaxRuntime: time.Second, MaxConvertedPDFBytes: 8 << 20, Runner: runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	return engine
}

// An owner-password-only PDF (encrypted, empty user password; AES-256 in the
// Japanese government reports that failed) is no longer refused by a Go
// parser before PDFium: PDFium opens, counts and renders it.
func TestEngineRendersEncryptedPDFThatPDFiumOpensWithoutPassword(t *testing.T) {
	payload := rendererPDF("owner password only")
	payload = bytes.Replace(payload, []byte("/Root 1 0 R"), []byte("/Root 1 0 R /Encrypt << /Filter /Standard /V 5 /R 6 /Length 256 >>"), 1)
	page := encodedPage(t, 612, 792)
	unencrypted := rendererPDF("owner password only")
	runner := &fakeCommandRunner{run: func(_ context.Context, dir, _ string, _ ...string) error {
		if err := os.WriteFile(filepath.Join(dir, "input.pdf.unencrypted.pdf"), unencrypted, 0o600); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, "input.pdf.0.png"), page, 0o600)
	}}
	result, err := pdfiumEngine(t, runner).Render(context.Background(), renderRequest(payload, documentrender.FormatPDF, "pdfium-v1", 5), payload)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if len(runner.calls) != 1 || len(result.Assets) != 1 || !bytes.Equal(result.Assets[0].Payload, page) {
		t.Fatalf("calls=%+v result=%+v", runner.calls, result)
	}
	// PDFium's unencrypted copy travels with the pages for text extraction.
	digest := sha256.Sum256(unencrypted)
	if !bytes.Equal(result.UnencryptedPDF, unencrypted) || result.Manifest.UnencryptedPDF == nil ||
		*result.Manifest.UnencryptedPDF != (documentrender.Document{Bytes: int64(len(unencrypted)), SHA256: hex.EncodeToString(digest[:]), Filename: "unencrypted.pdf"}) {
		t.Fatalf("unencrypted copy=%d bytes manifest=%+v", len(result.UnencryptedPDF), result.Manifest.UnencryptedPDF)
	}
}

func TestEngineRejectsDocumentsPDFiumJudgesWithItsReason(t *testing.T) {
	for name, testCase := range map[string]struct {
		exit   exitError
		reason string
	}{
		"password required": {exit: exitError{code: 3, reason: "PDFium cannot open the document: password required (error 4)"}, reason: "password required"},
		"malformed":         {exit: exitError{code: 3, reason: "PDFium cannot open the document: not a PDF or corrupted (error 3)"}, reason: "not a PDF or corrupted"},
		"too many pages":    {exit: exitError{code: 6, reason: "PDF has 214 pages, limit 200"}, reason: "PDF has 214 pages, limit 200"},
	} {
		t.Run(name, func(t *testing.T) {
			payload := rendererPDF("one")
			runner := &fakeCommandRunner{run: func(context.Context, string, string, ...string) error { return testCase.exit }}
			_, err := pdfiumEngine(t, runner).Render(context.Background(), renderRequest(payload, documentrender.FormatPDF, "pdfium-v1", 1), payload)
			if !errors.Is(err, documentrender.ErrRequestInvalid) || !strings.Contains(err.Error(), testCase.reason) ||
				errors.Is(err, documentrender.ErrPageBudgetExceeded) != (testCase.exit.code == 6) {
				t.Fatalf("Render error = %v, want ErrRequestInvalid with %q", err, testCase.reason)
			}
		})
	}
}

func TestEngineKeepsRasterizationFaultsApartFromInvalidDocuments(t *testing.T) {
	payload := rendererPDF("one")
	runner := &fakeCommandRunner{run: func(context.Context, string, string, ...string) error {
		return exitError{code: 5, reason: "PNG write failed"}
	}}
	_, err := pdfiumEngine(t, runner).Render(context.Background(), renderRequest(payload, documentrender.FormatPDF, "pdfium-v1", 1), payload)
	if err == nil || errors.Is(err, documentrender.ErrRequestInvalid) || !strings.Contains(err.Error(), "PDF rasterization failed") ||
		!strings.Contains(err.Error(), "PNG write failed") {
		t.Fatalf("Render error = %v", err)
	}
}

func TestEngineRejectsPagesBeyondTheRequestedBudget(t *testing.T) {
	payload := rendererPDF("one", "two")
	page := encodedPage(t, 10, 10)
	runner := &fakeCommandRunner{run: func(_ context.Context, dir, _ string, _ ...string) error {
		for index := 0; index < 2; index++ {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("input.pdf.%d.png", index)), page, 0o600); err != nil {
				return err
			}
		}
		return nil
	}}
	if _, err := pdfiumEngine(t, runner).Render(context.Background(), renderRequest(payload, documentrender.FormatPDF, "pdfium-v1", 1), payload); err == nil {
		t.Fatal("accepted more rendered pages than the budget")
	}
}

func TestOSCommandRunnerKeepsTheFailedCommandsReasonAndExitCode(t *testing.T) {
	err := documentrender.OSCommandRunner{}.Run(context.Background(), t.TempDir(), "/bin/sh", "-c", "echo 'PDF has 9 pages, limit 2' >&2; exit 6")
	var exit interface{ ExitCode() int }
	if !errors.As(err, &exit) || exit.ExitCode() != 6 || !strings.Contains(err.Error(), "PDF has 9 pages, limit 2") {
		t.Fatalf("Run error = %v", err)
	}
}

func TestEngineConvertsPPTXWithJobScopedProfileThenRendersSlides(t *testing.T) {
	payload := []byte("pptx fixture")
	converted := rendererPDF("slide")
	page := encodedPage(t, 640, 360)
	runner := &fakeCommandRunner{run: func(_ context.Context, dir, name string, args ...string) error {
		switch name {
		case "/usr/bin/soffice":
			if !containsArgument(args, "--headless") || !containsArgument(args, "--convert-to") || !containsArgument(args, "pdf") ||
				!containsArgument(args, "--outdir") || !containsArgument(args, dir) || !containsArgumentPrefix(args, "-env:UserInstallation=file://") {
				return fmt.Errorf("unsafe LibreOffice args %q", args)
			}
			return os.WriteFile(filepath.Join(dir, "input.pdf"), converted, 0o600)
		case "/opt/pdfium/pdfium_test":
			return os.WriteFile(filepath.Join(dir, "input.pdf.0.png"), page, 0o600)
		default:
			return fmt.Errorf("unexpected command %q", name)
		}
	}}
	engine, err := documentrender.NewEngine(documentrender.EngineConfig{
		RenderConfigID: "office-pdfium-v1", PDFiumBinary: "/opt/pdfium/pdfium_test", LibreOfficeBinary: "/usr/bin/soffice",
		ScratchRoot: t.TempDir(), MaxRuntime: time.Second, MaxConvertedPDFBytes: 8 << 20, Runner: runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := engine.Render(context.Background(), renderRequest(payload, documentrender.FormatPPTX, "office-pdfium-v1", 1), payload)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if len(runner.calls) != 2 || len(result.Assets) != 1 || result.Assets[0].Page.Filename != "slide-000001.png" {
		t.Fatalf("calls=%+v result=%+v", runner.calls, result)
	}
}

func renderRequest(payload []byte, format documentrender.Format, configID string, maxPages int) documentrender.Request {
	digest := sha256.Sum256(payload)
	return documentrender.Request{
		SchemaVersion: 1, SourceID: "src_render", Format: format, InputSHA256: hex.EncodeToString(digest[:]), InputBytes: int64(len(payload)),
		RenderConfigID: configID, MaxPages: maxPages, DPI: 144, MaxPixelsPerPage: 2_000_000, MaxOutputBytes: 4 << 20,
	}
}

func containsArgument(values []string, expected string) bool {
	for _, value := range values {
		if value == expected {
			return true
		}
	}
	return false
}

func containsArgumentPrefix(values []string, prefix string) bool {
	for _, value := range values {
		if strings.HasPrefix(value, prefix) {
			return true
		}
	}
	return false
}

func rendererPDF(pageTexts ...string) []byte {
	objects := make([]string, 3+2*len(pageTexts))
	objects[0] = "<< /Type /Catalog /Pages 2 0 R >>"
	kids := make([]string, 0, len(pageTexts))
	for index := range pageTexts {
		kids = append(kids, fmt.Sprintf("%d 0 R", 4+index*2))
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(kids))
	objects[2] = "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"
	for index, value := range pageTexts {
		pageObject := 4 + index*2
		contentObject := pageObject + 1
		objects[pageObject-1] = fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 3 0 R >> >> /Contents %d 0 R >>", contentObject)
		content := "BT /F1 12 Tf 72 720 Td (" + value + ") Tj ET"
		objects[contentObject-1] = fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content)
	}
	var output bytes.Buffer
	output.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects)+1)
	for index, object := range objects {
		offsets[index+1] = output.Len()
		fmt.Fprintf(&output, "%d 0 obj\n%s\nendobj\n", index+1, object)
	}
	xref := output.Len()
	fmt.Fprintf(&output, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for index := 1; index < len(offsets); index++ {
		fmt.Fprintf(&output, "%010d 00000 n \n", offsets[index])
	}
	fmt.Fprintf(&output, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return output.Bytes()
}
