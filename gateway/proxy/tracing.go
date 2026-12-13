package proxy

import (
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	grpcCodes "google.golang.org/grpc/codes"
)

// WithTraceProvider records gateway calls and propagates their W3C span
// context upstream. The caller owns the provider and shuts it down after Stop.
func WithTraceProvider(tp trace.TracerProvider) Option {
	return func(o *Options) { o.TraceProvider = tp }
}

func (g *Gateway) startTrace(c *call) {
	if g.tracer == nil {
		return
	}
	p := propagation.TraceContext{}
	ctx := c.ctx
	if parents := c.md.Get(hdrTraceparent); len(parents) == 1 && validTraceparent(parents[0]) {
		ctx = p.Extract(ctx, propagation.MapCarrier{
			hdrTraceparent: parents[0],
			"tracestate":   strings.Join(c.md.Get("tracestate"), ","),
		})
	}
	c.ctx, c.span = g.tracer.Start(ctx, "gateway "+c.entry, trace.WithSpanKind(trace.SpanKindServer),
		trace.WithAttributes(attribute.String("gateway.entry", c.entry)))
}

// Each routed call has one client span across node selection and retries.
// Inject last, after plugin metadata, without modifying the caller's headers.
func (g *Gateway) traceUpstream(c *call, pc *prepared) {
	if g.tracer == nil {
		return
	}
	c.ctx, c.upstream = g.tracer.Start(c.ctx, "gateway upstream "+pc.service,
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.String("rpc.system", "grpc"), attribute.String("rpc.service", pc.service)))
	out := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(c.ctx, out)
	pc.out.Delete("tracestate")
	for k, v := range out {
		pc.out.Set(k, v)
	}
}

func (c *call) endTrace(rt *route, code grpcCodes.Code) {
	if c.span == nil {
		return
	}
	if c.upstream != nil {
		finishSpan(c.upstream, code)
	}
	// Only use configured route names. A raw path or error can contain
	// user input, including query parameters and credentials.
	if rt != nil && rt.name != "" {
		c.span.SetName("gateway " + c.entry + " " + rt.name)
		c.span.SetAttributes(attribute.String("gateway.route", rt.name))
	}
	finishSpan(c.span, code)
}

func finishSpan(span trace.Span, code grpcCodes.Code) {
	span.SetAttributes(attribute.Int("rpc.grpc.status_code", int(code)))
	if code != grpcCodes.OK {
		span.SetStatus(codes.Error, code.String())
	}
	span.End()
}
