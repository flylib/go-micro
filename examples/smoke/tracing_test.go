package smoke

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	micro "github.com/flylib/go-micro"
	"github.com/flylib/go-micro/broker"
	"github.com/flylib/go-micro/broker/kafka"
	"github.com/flylib/go-micro/broker/nats"
	"github.com/flylib/go-micro/client"
	"github.com/flylib/go-micro/gateway/proxy"
	"github.com/flylib/go-micro/registry"
	"github.com/flylib/go-micro/server"
	"github.com/flylib/go-micro/service/governance"
	"github.com/flylib/go-micro/service/governance/otlp"
	grpcservice "github.com/flylib/go-micro/service/grpc"
	tracing "github.com/flylib/go-micro/wrapper/trace/opentelemetry"
	kgo "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/trace"
	collector "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	pb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/grpc"
)

type TraceFront struct{ c client.Client }

func (h *TraceFront) Send(ctx context.Context, req *SmokeReq, rsp *SmokeRsp) error {
	r := h.c.NewRequest("publisher", "TracePublisher.Send", req, client.WithContentType("application/grpc+json"))
	return h.c.Call(ctx, r, rsp, client.WithRetries(0))
}

type TracePublisher struct {
	c     client.Client
	topic string
}

func (h *TracePublisher) Send(ctx context.Context, req *SmokeReq, rsp *SmokeRsp) error {
	rsp.Msg = req.Name
	msg := h.c.NewMessage(h.topic, req, client.WithMessageContentType("application/grpc+json"))
	return h.c.Publish(ctx, msg)
}

type exportedSpan struct {
	service string
	*pb.Span
}

type traceSink struct {
	collector.UnimplementedTraceServiceServer
	spans chan exportedSpan
}

func (s *traceSink) Export(ctx context.Context, req *collector.ExportTraceServiceRequest) (*collector.ExportTraceServiceResponse, error) {
	for _, res := range req.ResourceSpans {
		var service string
		for _, attr := range res.Resource.Attributes {
			if attr.Key == "service.name" {
				service = attr.Value.GetStringValue()
			}
		}
		for _, scope := range res.ScopeSpans {
			for _, span := range scope.Spans {
				select {
				case s.spans <- exportedSpan{service, span}:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
		}
	}
	return &collector.ExportTraceServiceResponse{}, nil
}

func TestTraceEndToEnd(t *testing.T) {
	t.Setenv("OTEL_BSP_SCHEDULE_DELAY", "50")
	t.Setenv("OTEL_TRACES_SAMPLER", "parentbased_always_on")
	t.Run("memory", func(t *testing.T) {
		b := broker.NewMemoryBroker()
		traceChain(t, b, b, "trace.memory")
	})
	t.Run("nats", func(t *testing.T) {
		addr := os.Getenv("NATS_ADDR")
		if addr == "" {
			t.Skip("set NATS_ADDR to an isolated test broker")
		}
		traceChain(t, nats.NewNatsBroker(broker.Addrs(addr)), nats.NewNatsBroker(broker.Addrs(addr)), "trace.nats")
	})
	t.Run("kafka", func(t *testing.T) {
		addr := os.Getenv("KAFKA_ADDR")
		if addr == "" {
			t.Skip("set KAFKA_ADDR to an isolated test broker")
		}
		topic := fmt.Sprintf("smoke.trace.%d", time.Now().UnixNano())
		ensureTopic(t, addr, topic)
		admin := &kgo.Client{Addr: kgo.TCP(addr), Timeout: 5 * time.Second}
		t.Cleanup(func() {
			res, err := admin.DeleteTopics(context.Background(), &kgo.DeleteTopicsRequest{Topics: []string{topic}})
			if err != nil {
				t.Error(err)
			} else if err := res.Errors[topic]; err != nil {
				t.Error(err)
			}
		})
		traceChain(t, kafka.NewBroker(broker.Addrs(addr)), kafka.NewBroker(broker.Addrs(addr)), topic)
		// A consumer span ends before auto-ack. Wait for the commit before
		// Stop cancels the reader and closes the consumer group.
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		for {
			res, err := admin.OffsetFetch(ctx, &kgo.OffsetFetchRequest{GroupID: topic, Topics: map[string][]int{topic: {0}}})
			if err != nil {
				t.Fatal(err)
			}
			if parts := res.Topics[topic]; len(parts) == 1 && parts[0].CommittedOffset == 1 {
				break
			}
			select {
			case <-ctx.Done():
				t.Fatalf("Kafka did not commit: %+v", res)
			case <-time.After(50 * time.Millisecond):
			}
		}
	})
}

func traceChain(t *testing.T, pub, sub broker.Broker, topic string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sink := &traceSink{spans: make(chan exportedSpan, 16)}
	srv := grpc.NewServer()
	collector.RegisterTraceServiceServer(srv, sink)
	go srv.Serve(ln)
	t.Cleanup(srv.Stop)
	provider := func(name string) *otlp.Provider {
		tp, err := otlp.New(ctx, name, otlptracegrpc.WithEndpoint(ln.Addr().String()), otlptracegrpc.WithInsecure())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := tp.Close(); err != nil {
				t.Error(err)
			}
		})
		return tp
	}
	reg := registry.NewMemoryRegistry()
	service := func(name string, b broker.Broker) micro.Service {
		return grpcservice.New(name, micro.Address("127.0.0.1:0"), micro.Registry(reg), micro.Broker(b),
			governance.WithDefaults(governance.WithTracing(tracing.WithTraceProvider(provider(name)))))
	}
	start := func(s micro.Service) {
		if err := s.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := s.Stop(); err != nil {
				t.Error(err)
			}
		})
	}
	received := make(chan trace.SpanContext, 1)
	consumer := service("consumer", sub)
	if err := micro.RegisterSubscriber(topic, consumer.Server(), func(ctx context.Context, msg *SmokeReq) error {
		if msg.Name == "hello" {
			select {
			case received <- trace.SpanContextFromContext(ctx):
			default:
			}
		}
		return nil
	}, server.SubscriberQueue(topic)); err != nil {
		t.Fatal(err)
	}
	start(consumer)
	publisher := service("publisher", pub)
	if err := publisher.Handle(&TracePublisher{publisher.Client(), topic}); err != nil {
		t.Fatal(err)
	}
	start(publisher)
	front := service("front", broker.NewMemoryBroker())
	if err := front.Handle(&TraceFront{front.Client()}); err != nil {
		t.Fatal(err)
	}
	start(front)

	gw, err := proxy.New(proxy.Registry(reg), proxy.WithTraceProvider(provider("edge")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gw.Stop)
	var ids [24]byte
	rand.Read(ids[:])
	traceID := hex.EncodeToString(ids[:16])
	parentID := hex.EncodeToString(ids[16:])
	httpServer := httptest.NewServer(gw.HTTPHandler())
	defer httpServer.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, httpServer.URL+"/api/front/TraceFront/Send", strings.NewReader(`{"name":"hello"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("traceparent", "00-"+traceID+"-"+parentID+"-01")
	req.Header.Set("tracestate", "test=abc")
	res, err := httpServer.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("gateway returned %s", res.Status)
	}
	var sc trace.SpanContext
	select {
	case sc = <-received:
	case <-ctx.Done():
		t.Fatal("no message delivered:", ctx.Err())
	}
	if sc.TraceID().String() != traceID || sc.TraceState().Get("test") != "abc" {
		t.Fatalf("subscriber context: %v", sc)
	}
	chain := []struct {
		name string
		kind pb.Span_SpanKind
	}{
		{"edge", pb.Span_SPAN_KIND_SERVER}, {"edge", pb.Span_SPAN_KIND_CLIENT},
		{"front", pb.Span_SPAN_KIND_SERVER}, {"front", pb.Span_SPAN_KIND_CLIENT},
		{"publisher", pb.Span_SPAN_KIND_SERVER}, {"publisher", pb.Span_SPAN_KIND_PRODUCER},
		{"consumer", pb.Span_SPAN_KIND_CONSUMER},
	}
	// Different services flush independently, so export order is arbitrary.
	spans := make(map[string]exportedSpan)
	for range chain {
		select {
		case span := <-sink.spans:
			spans[hex.EncodeToString(span.ParentSpanId)] = span
		case <-ctx.Done():
			t.Fatalf("collector got %d of %d spans", len(spans), len(chain))
		}
	}
	parent := parentID
	for _, want := range chain {
		span := spans[parent]
		if span.Span == nil || span.service != want.name || hex.EncodeToString(span.TraceId) != traceID || span.Kind != want.kind || span.TraceState != "test=abc" || span.GetStatus().GetCode() == pb.Status_STATUS_CODE_ERROR {
			t.Fatalf("want %s %s under %s, got %v", want.name, want.kind, parent, span)
		}
		parent = hex.EncodeToString(span.SpanId)
	}
	if parent != sc.SpanID().String() {
		t.Fatal("subscriber context does not match exported span")
	}
}
