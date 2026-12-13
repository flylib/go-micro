package governance_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/flylib/go-micro"
	"github.com/flylib/go-micro/client"
	merr "github.com/flylib/go-micro/errors"
	"github.com/flylib/go-micro/logger"
	"github.com/flylib/go-micro/metadata"
	"github.com/flylib/go-micro/registry"
	"github.com/flylib/go-micro/server"
	"github.com/flylib/go-micro/service/governance"
	grpcservice "github.com/flylib/go-micro/service/grpc"
	"github.com/flylib/go-micro/transport/headers"
	"github.com/flylib/go-micro/wrapper/logging"
	metrics "github.com/flylib/go-micro/wrapper/monitoring/prometheus"
	tracing "github.com/flylib/go-micro/wrapper/trace/opentelemetry"
	"github.com/prometheus/client_golang/prometheus"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

type Probe struct{}
type Request struct{}
type Response struct{ Trace, Span, Budget string }

func (*Probe) Ping(ctx context.Context, _ *Request, rsp *Response) error {
	sc := trace.SpanContextFromContext(ctx)
	rsp.Trace, rsp.Span = sc.TraceID().String(), sc.SpanID().String()
	rsp.Budget, _ = metadata.Get(ctx, "micro-deadline")
	return nil
}

func startServer(t *testing.T, reg registry.Registry, option micro.Option) {
	t.Helper()
	s := grpcservice.New("probe", micro.Registry(reg), micro.Address("127.0.0.1:0"), option)
	if err := s.Handle(new(Probe)); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Stop(); err != nil {
			t.Error(err)
		}
	})
}

func ping(ctx context.Context, c client.Client) (Response, error) {
	req := c.NewRequest("probe", "Probe.Ping", &Request{}, client.WithContentType("application/grpc+json"))
	var rsp Response
	err := c.Call(ctx, req, &rsp, client.WithRetries(0))
	return rsp, err
}

func TestAcrossGRPC(t *testing.T) {
	reg := registry.NewMemoryRegistry()
	rec := tracetest.NewSpanRecorder()
	tp := sdk.NewTracerProvider(sdk.WithSpanProcessor(rec), sdk.WithSampler(sdk.AlwaysSample()))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	pr := prometheus.NewRegistry()
	var logs bytes.Buffer
	preset := governance.WithDefaults(
		governance.WithLogging(logging.WithLogger(logger.NewLogger(logger.WithOutput(&logs)))),
		governance.WithMetrics(metrics.Registerer(pr)),
		governance.WithTracing(tracing.WithTraceProvider(tp)),
	)
	startServer(t, reg, preset)
	c := grpcservice.New("caller", micro.Registry(reg), preset).Client()
	const traceID = "11111111111111111111111111111111"
	ctx := metadata.Set(context.Background(), "traceparent", "00-"+traceID+"-2222222222222222-01")
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	rsp, err := ping(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	spans := rec.Started()
	if len(spans) != 2 || spans[0].SpanKind() != trace.SpanKindClient || spans[1].SpanKind() != trace.SpanKindServer ||
		spans[1].Parent().SpanID() != spans[0].SpanContext().SpanID() || rsp.Trace != traceID || rsp.Span != spans[1].SpanContext().SpanID().String() || rsp.Budget == "" {
		t.Fatalf("invalid trace or deadline: %+v, spans: %d", rsp, len(spans))
	}
	for _, want := range []string{"trace_id=" + traceID, "span_id=" + rsp.Span, "span_id=" + spans[0].SpanContext().SpanID().String()} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("missing %q in %s", want, logs.String())
		}
	}
	families, err := pr.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, direction := range []string{"server", "client"} {
		var total float64
		for _, f := range families {
			if f.GetName() == direction+"_micro_request_total" {
				for _, m := range f.Metric {
					total += m.GetCounter().GetValue()
				}
			}
		}
		if total != 1 {
			t.Errorf("%s calls=%v, want 1", direction, total)
		}
	}
}

func TestRejectedRequestsAreObserved(t *testing.T) {
	reg := registry.NewMemoryRegistry()
	var logs bytes.Buffer
	reject := func(server.HandlerFunc) server.HandlerFunc {
		return func(context.Context, server.Request, interface{}) error {
			return merr.New("probe", "private detail", 429)
		}
	}
	startServer(t, reg, governance.WithDefaults(
		governance.WithHandlerPolicy("Probe.Ping", reject),
		governance.WithLogging(logging.WithLogger(logger.NewLogger(logger.WithOutput(&logs)))),
	))
	c := grpcservice.New("caller", micro.Registry(reg)).Client()
	// The plain client sends a mixed-case key that gRPC lowercases.
	for _, tc := range []struct {
		ctx  context.Context
		code string
	}{
		{metadata.Set(context.Background(), headers.Deadline, "0"), "408"},
		{context.Background(), "429"},
	} {
		if _, err := ping(tc.ctx, c); err == nil {
			t.Fatal("expected a rejection")
		}
		if !strings.Contains(logs.String(), "code="+tc.code) || strings.Contains(logs.String(), "private detail") {
			t.Fatalf("expected sanitized rejection %s, got %s", tc.code, logs.String())
		}
	}
}

type blockedClient struct{ client.Client }

func (c blockedClient) Call(context.Context, client.Request, interface{}, ...client.CallOption) error {
	return merr.New("probe", "open circuit", 503)
}

func TestEndpointPolicies(t *testing.T) {
	reg := registry.NewMemoryRegistry()
	reject := func(server.HandlerFunc) server.HandlerFunc {
		return func(context.Context, server.Request, interface{}) error {
			return merr.New("probe", "overloaded", 429)
		}
	}
	startServer(t, reg, governance.WithDefaults(governance.WithHandlerPolicy("Probe.Other", reject)))
	block := func(c client.Client) client.Client { return blockedClient{c} }
	c := grpcservice.New("caller", micro.Registry(reg), governance.WithDefaults(
		governance.WithClientPolicy("other", "Probe.Ping", block),
		governance.WithClientPolicy("probe", "Probe.Other", block),
	)).Client()
	if _, err := ping(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	targeted := grpcservice.New("caller", micro.Registry(reg), governance.WithDefaults(
		governance.WithClientPolicy("probe", "Probe.Ping", block),
	)).Client()
	if _, err := ping(context.Background(), targeted); err == nil || merr.FromError(err).Code != 503 {
		t.Fatalf("expected client policy rejection: %v", err)
	}
}
