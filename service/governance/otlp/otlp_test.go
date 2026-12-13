package otlp

import (
	"context"
	"net"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	collector "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"
)

type receiver struct {
	collector.UnimplementedTraceServiceServer
	requests chan *collector.ExportTraceServiceRequest
}

func (r *receiver) Export(_ context.Context, req *collector.ExportTraceServiceRequest) (*collector.ExportTraceServiceResponse, error) {
	r.requests <- req
	return &collector.ExportTraceServiceResponse{}, nil
}

func TestCloseFlushesToCollector(t *testing.T) {
	t.Setenv("OTEL_TRACES_SAMPLER", "always_on")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_COMPRESSION", "none")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r := &receiver{requests: make(chan *collector.ExportTraceServiceRequest, 1)}
	srv := grpc.NewServer()
	collector.RegisterTraceServiceServer(srv, r)
	go srv.Serve(ln)
	defer srv.Stop()

	global := otel.GetTracerProvider()
	provider, err := New(ctx, "probe", otlptracegrpc.WithEndpoint(ln.Addr().String()), otlptracegrpc.WithInsecure())
	if err != nil {
		t.Fatal(err)
	}
	_, span := provider.Tracer("test").Start(ctx, "test-span")
	span.End()
	if err := provider.Close(); err != nil {
		t.Fatal(err)
	}
	if global != otel.GetTracerProvider() {
		t.Fatal("global provider changed")
	}
	select {
	case req := <-r.requests:
		resource := req.GetResourceSpans()[0]
		for _, attr := range resource.GetResource().GetAttributes() {
			if attr.Key == "service.name" && attr.GetValue().GetStringValue() == "probe" {
				return
			}
		}
		t.Fatal("service.name missing")
	default:
		t.Fatal("shutdown did not flush the span")
	}
}
