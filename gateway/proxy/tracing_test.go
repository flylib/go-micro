package proxy

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/flylib/go-micro/registry"
	"github.com/valyala/fasthttp"
	"go.opentelemetry.io/otel/codes"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

const testParent = "00-0123456789abcdef0123456789abcdef-1234567890abcdef-01"

func traceRecorder(t *testing.T) (*tracetest.SpanRecorder, Option) {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	tp := sdk.NewTracerProvider(sdk.WithSpanProcessor(rec), sdk.WithSampler(sdk.ParentBased(sdk.AlwaysSample())))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	return rec, WithTraceProvider(tp)
}

func TestTracePropagation(t *testing.T) {
	for _, tc := range []struct {
		name            string
		parents         []string
		sampled, remote bool
	}{
		{"root", nil, true, false},
		{"malformed", []string{"bad"}, true, false},
		{"ambiguous", []string{testParent, testParent}, true, false},
		{"sampled", []string{testParent}, true, true},
		{"unsampled", []string{strings.TrimSuffix(testParent, "01") + "00"}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec, opt := traceRecorder(t)
			g, err := New(Registry(registry.NewMemoryRegistry()), opt)
			if err != nil {
				t.Fatal(err)
			}
			defer g.Stop()
			md := metadata.Pairs("tracestate", "test=abc")
			md.Set(hdrTraceparent, tc.parents...)
			c := &call{ctx: t.Context(), entry: "http", md: md}
			g.startTrace(c)
			pc := &prepared{service: "svc", out: outgoingMetadata(md, "127.0.0.1")}
			g.traceUpstream(c, pc)
			g.access(c, pc, "", time.Now(), nil)
			sc := c.upstream.SpanContext()
			wire := first(pc.out, hdrTraceparent)
			if !validTraceparent(wire) || strings.Split(wire, "-")[2] != sc.SpanID().String() ||
				sc.IsSampled() != tc.sampled || strings.HasSuffix(wire, "-01") != tc.sampled ||
				(first(pc.out, "tracestate") == "test=abc") != tc.remote || (sc.TraceID().String() == testParent[3:35]) != tc.remote {
				t.Fatalf("unexpected propagation: %v", pc.out)
			}
			spans := rec.Ended()
			if !tc.sampled {
				if len(spans) != 0 {
					t.Fatal("recorded an unsampled call")
				}
				return
			}
			if len(spans) != 2 || spans[0].Parent().SpanID() != spans[1].SpanContext().SpanID() || spans[1].Parent().IsRemote() != tc.remote {
				t.Fatalf("unexpected gateway parents: %v", spans)
			}
		})
	}
}

func TestTraceRejectedFastHTTP(t *testing.T) {
	rec, opt := traceRecorder(t)
	g, err := New(Registry(registry.NewMemoryRegistry()), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Stop()
	var ctx fasthttp.RequestCtx
	ctx.Request.Header.SetMethod("POST")
	ctx.Request.SetRequestURI("/api/unknown/Handler/Call")
	ctx.Request.Header.Set("traceparent", testParent)
	g.serveFast(&ctx)
	spans := rec.Ended()
	if len(spans) != 1 || spans[0].Status().Code != codes.Error || !spans[0].Parent().IsRemote() {
		t.Fatalf("expected just the failed entry span: %v", spans)
	}
}

func TestTraceGRPCFailure(t *testing.T) {
	rec, opt := traceRecorder(t)
	_, g := wsGateway(t, "", nil, opt)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go g.Serve(ln)
	cc, err := grpc.NewClient(ln.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer cc.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	ctx = metadata.NewOutgoingContext(ctx, metadata.Pairs("traceparent", testParent))
	if err := cc.Invoke(ctx, "/echo.Echo/Fail", &frame{data: []byte("{}")}, &frame{}, grpc.ForceCodec(rawCodec{name: "json"})); err == nil {
		t.Fatal("expected upstream failure")
	}
	spans := rec.Ended()
	if len(spans) != 2 || spans[0].SpanKind() != trace.SpanKindClient || spans[1].SpanKind() != trace.SpanKindServer || !spans[1].Parent().IsRemote() {
		t.Fatalf("unexpected gRPC spans: %v", spans)
	}
	for _, span := range spans {
		if span.Status().Code != codes.Error || strings.Contains(span.Status().Description, "bad input") {
			t.Fatalf("unexpected error status: %v", span.Status())
		}
	}
}

func TestTraceWebSocketCalls(t *testing.T) {
	rec, opt := traceRecorder(t)
	url, _ := wsGateway(t, "websocket: {}", nil, opt)
	ws := dialWS(t, url+"/ws", http.Header{"Traceparent": {testParent}, "Tracestate": {"test=abc"}})
	ws.send(`{"id":"a","type":"call","method":"/echo.Echo/Call","body":{}}`)
	ws.send(`{"id":"b","type":"call","method":"/echo.Echo/Call","body":{},"metadata":{"Traceparent":"00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01"}}`)
	for range 2 {
		if m := ws.recv(); m.Type != "reply" {
			t.Fatalf("unexpected response: %+v", m)
		}
	}
	// Replies may be queued before the deferred access log closes the spans.
	for start := time.Now(); len(rec.Ended()) < 5 && time.Since(start) < time.Second; {
		time.Sleep(time.Millisecond)
	}
	spans := rec.Ended()
	states := map[string]string{}
	for _, s := range spans {
		if s.SpanKind() == trace.SpanKindClient {
			states[s.SpanContext().TraceID().String()] = s.SpanContext().TraceState().String()
		}
	}
	if len(spans) != 5 || len(states) != 2 || states[testParent[3:35]] != "test=abc" || states["aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"] != "" {
		t.Fatalf("unexpected WebSocket call traces: %v", states)
	}
}
