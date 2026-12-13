package opentelemetry

import (
	"context"
	"strings"
	"testing"

	"github.com/flylib/go-micro/metadata"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

func TestTraceAcrossHops(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	tp := sdk.NewTracerProvider(sdk.WithSpanProcessor(rec))
	defer tp.Shutdown(context.Background())
	prev := otel.GetTextMapPropagator()
	otel.SetTextMapPropagator(propagation.TraceContext{})
	defer otel.SetTextMapPropagator(prev)

	const incoming = "00-11111111111111111111111111111111-2222222222222222-01"
	ctx := metadata.NewContext(context.Background(), metadata.Metadata{"traceparent": incoming, "Request-ID": "123"})
	server, first := StartSpanFromContext(ctx, tp, "server")
	defer first.End()
	md, _ := metadata.FromContext(server)
	value, _ := metadata.Get(server, "traceparent")
	if len(md) != 2 || md["Request-ID"] != "123" || !strings.Contains(value, first.SpanContext().SpanID().String()) {
		t.Fatalf("expected one current traceparent, got %v", md)
	}
	if original, _ := metadata.Get(ctx, "traceparent"); original != incoming {
		t.Fatal("incoming metadata changed")
	}
	// Application instrumentation can create a local span without rewriting metadata.
	local, middle := tp.Tracer("app").Start(server, "local")
	defer middle.End()
	out, last := StartSpanFromContext(local, tp, "client")
	defer last.End()
	started := rec.Started()
	if len(started) != 3 || !started[0].Parent().IsRemote() || started[0].Parent().SpanID().String() != "2222222222222222" ||
		started[2].Parent().IsRemote() || started[2].Parent().SpanID() != middle.SpanContext().SpanID() {
		t.Fatal("remote parent or local parent was lost")
	}
	wire, _ := metadata.FromContext(out)
	next, downstream := StartSpanFromContext(metadata.NewContext(context.Background(), wire), tp, "downstream")
	defer downstream.End()
	if trace.SpanContextFromContext(next).TraceID() != first.SpanContext().TraceID() || rec.Started()[3].Parent().SpanID() != last.SpanContext().SpanID() {
		t.Fatal("downstream did not receive the client span")
	}
}
