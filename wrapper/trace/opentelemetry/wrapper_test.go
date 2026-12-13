package opentelemetry

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/flylib/go-micro/client"
	"github.com/flylib/go-micro/metadata"
	"github.com/flylib/go-micro/server"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

type request struct{ client.Request }

func (request) Service() string  { return "svc" }
func (request) Endpoint() string { return "Watch" }

type stream struct{ client.Stream }

func (stream) Recv(interface{}) error { return io.EOF }
func (stream) CloseSend() error       { return nil }
func (stream) Close() error           { return nil }

type testClient struct {
	client.Client
	wire metadata.Metadata
}

func (*testClient) Stream(context.Context, client.Request, ...client.CallOption) (client.Stream, error) {
	return stream{}, nil
}
func (c *testClient) Publish(ctx context.Context, _ client.Message, _ ...client.PublishOption) error {
	c.wire, _ = metadata.FromContext(ctx)
	return nil
}

func recorder(t *testing.T) (*tracetest.SpanRecorder, []Option) {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	tp := sdk.NewTracerProvider(sdk.WithSpanProcessor(rec), sdk.WithSampler(sdk.AlwaysSample()))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	return rec, []Option{WithTraceProvider(tp), WithPropagator(propagation.TraceContext{})}
}

func TestStreamLifetime(t *testing.T) {
	rec, opts := recorder(t)
	c := NewClientWrapper(opts...)(&testClient{})
	s, err := c.Stream(context.Background(), request{})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CloseSend(); err != nil || len(rec.Ended()) != 0 {
		t.Fatal("span ended before the response")
	}
	if err := s.Recv(nil); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if got := rec.Ended(); len(got) != 1 || got[0].Status().Code == codes.Error {
		t.Fatal("expected one successful span")
	}

	ctx, cancel := context.WithCancel(context.Background())
	s, err = c.Stream(ctx, request{})
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for len(rec.Ended()) < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := rec.Ended(); len(got) != 2 || got[1].Status().Code != codes.Error {
		t.Fatal("cancellation must finish span")
	}
	_ = s.Close()
}

type outgoing struct{ client.Message }
type incoming struct{ server.Message }

func (outgoing) Topic() string { return "events" }
func (incoming) Topic() string { return "events" }

func TestPublishSubscribeParent(t *testing.T) {
	rec, opts := recorder(t)
	transport := &testClient{}
	c := NewClientWrapper(opts...)(transport)
	if err := c.Publish(context.Background(), outgoing{}); err != nil {
		t.Fatal(err)
	}
	sub := NewSubscriberWrapper(opts...)(func(context.Context, server.Message) error { return nil })
	if err := sub(metadata.NewContext(context.Background(), transport.wire), incoming{}); err != nil {
		t.Fatal(err)
	}
	spans := rec.Ended()
	if len(spans) != 2 || !spans[1].Parent().IsRemote() || spans[1].Parent().SpanID() != spans[0].SpanContext().SpanID() ||
		spans[1].SpanContext().TraceID() != spans[0].SpanContext().TraceID() {
		t.Fatal("subscriber lost publish span")
	}
	if spans[0].SpanKind() != trace.SpanKindProducer || spans[1].SpanKind() != trace.SpanKindConsumer {
		t.Fatalf("unexpected messaging kinds: %s and %s", spans[0].SpanKind(), spans[1].SpanKind())
	}
	for i, operation := range []string{"send", "process"} {
		attrs := map[string]string{}
		for _, kv := range spans[i].Attributes() {
			attrs[string(kv.Key)] = kv.Value.AsString()
		}
		if attrs["messaging.destination.name"] != "events" || attrs["messaging.operation.type"] != operation {
			t.Fatalf("unexpected %s attributes: %v", operation, attrs)
		}
	}
}
