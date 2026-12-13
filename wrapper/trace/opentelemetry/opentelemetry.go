package opentelemetry

import (
	"context"
	"net/textproto"
	"strings"

	"github.com/flylib/go-micro/metadata"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

const instrumentationName = "github.com/micro/plugins/v5/wrapper/trace/opentelemetry"

// StartSpanFromContext starts a span under the active span, or extracts a
// remote parent from metadata when there is no active span.
func StartSpanFromContext(ctx context.Context, tp trace.TracerProvider, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	return Options{TraceProvider: tp}.start(ctx, name, opts...)
}

func (o Options) start(ctx context.Context, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	md, ok := metadata.FromContext(ctx)
	if !ok {
		md = make(metadata.Metadata)
	}
	p := o.Propagator
	if p == nil {
		p = otel.GetTextMapPropagator()
	}
	// Nested client calls may have a newer local parent than the wire
	// headers. Extracting again would turn it into a remote sibling.
	if !trace.SpanContextFromContext(ctx).IsValid() {
		in := make(propagation.MapCarrier)
		for _, field := range p.Fields() {
			if value, found := md.Get(field); found {
				in[field] = value
				continue
			}
			for k, v := range md {
				if strings.EqualFold(k, field) {
					in[field] = v
					break
				}
			}
		}
		ctx = p.Extract(ctx, in)
	}

	tp := o.TraceProvider
	if tp == nil {
		tp = otel.GetTracerProvider()
	}
	ctx, span := tp.Tracer(instrumentationName).Start(ctx, name, opts...)
	out := make(propagation.MapCarrier)
	p.Inject(ctx, out)
	// gRPC lowercases headers. Remove stale variants from the private
	// metadata copy before installing the new span's wire representation.
	for _, field := range p.Fields() {
		for k := range md {
			if strings.EqualFold(k, field) {
				delete(md, k)
			}
		}
	}
	for k, v := range out {
		md[textproto.CanonicalMIMEHeaderKey(k)] = v
	}
	return metadata.NewContext(ctx, md), span
}
