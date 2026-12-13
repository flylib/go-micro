// Package otlp creates a service-scoped OTLP/gRPC tracing provider.
// Only programs importing this package link the SDK and exporter.
package otlp

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// Provider owns the batch processor and exporter.
type Provider struct {
	*sdktrace.TracerProvider
}

// New honors the standard OTEL exporter and sampler environment variables.
// Explicit exporter options take precedence. No global provider is installed.
func New(ctx context.Context, service string, opts ...otlptracegrpc.Option) (*Provider, error) {
	if strings.TrimSpace(service) == "" {
		return nil, errors.New("otlp: service name is required")
	}
	res, err := resource.Merge(resource.Default(), resource.NewSchemaless(attribute.String("service.name", service)))
	if err != nil {
		return nil, err
	}
	exporter, err := otlptracegrpc.New(ctx, opts...)
	if err != nil {
		return nil, err
	}
	return &Provider{sdktrace.NewTracerProvider(sdktrace.WithResource(res), sdktrace.WithBatcher(exporter))}, nil
}

// Close flushes pending spans and stops the exporter. It can be passed to
// micro.AfterStop. Use Shutdown directly for a different shutdown deadline.
func (p *Provider) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return p.Shutdown(ctx)
}
