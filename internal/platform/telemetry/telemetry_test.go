package telemetry

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

func TestStartLeavesTracingOffWhenExporterIsNone(t *testing.T) {
	t.Setenv("OTEL_TRACES_EXPORTER", "none")
	before := otel.GetTracerProvider()

	shutdown, err := Start(context.Background(), "nano-test")
	if err != nil {
		t.Fatal(err)
	}
	if err := shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, isSDK := otel.GetTracerProvider().(*sdktrace.TracerProvider); isSDK || otel.GetTracerProvider() != before {
		t.Fatal("Start installed an exporting tracer provider with OTEL_TRACES_EXPORTER=none")
	}
}
