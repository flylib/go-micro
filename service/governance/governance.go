// Package governance assembles opt-in RPC and subscriber middleware.
// It never starts listeners or changes process-wide telemetry settings.
package governance

import (
	"github.com/flylib/go-micro"
	"github.com/flylib/go-micro/client"
	"github.com/flylib/go-micro/server"
	"github.com/flylib/go-micro/wrapper/deadline"
	"github.com/flylib/go-micro/wrapper/logging"
	metrics "github.com/flylib/go-micro/wrapper/monitoring/prometheus"
	tracing "github.com/flylib/go-micro/wrapper/trace/opentelemetry"
	"go.opentelemetry.io/otel/propagation"
)

type options struct {
	logs     []logging.Option
	traces   []tracing.Option
	metrics  []metrics.Option
	clients  []client.Wrapper
	handlers []server.HandlerWrapper
}

// Option configures a single governance preset.
type Option func(*options)

// WithDefaults logs inbound and outbound RPCs and subscriber deliveries,
// and propagates RPC deadlines. Apply once per service. The existing gRPC
// liveness and readiness probes operate independently of these wrappers.
func WithDefaults(opts ...Option) micro.Option {
	return func(s *micro.Options) {
		o := options{logs: []logging.Option{logging.WithErrorDetails(false)}}
		for _, opt := range opts {
			opt(&o)
		}
		var clients []client.Wrapper
		var handlers []server.HandlerWrapper
		var subscribers []server.SubscriberWrapper
		if o.traces != nil {
			clients = append(clients, tracing.NewClientWrapper(o.traces...))
			handlers = append(handlers, tracing.NewHandlerWrapper(o.traces...))
			subscribers = append(subscribers, tracing.NewSubscriberWrapper(o.traces...))
		}
		clients = append(clients, logging.NewClientWrapper(o.logs...))
		handlers = append(handlers, logging.NewHandlerWrapper(o.logs...))
		subscribers = append(subscribers, logging.NewSubscriberWrapper(o.logs...))
		if o.metrics != nil {
			clients = append(clients, metrics.NewClientWrapper(o.direction("client")...))
			handlers = append(handlers, metrics.NewHandlerWrapper(o.direction("server")...))
			subscribers = append(subscribers, metrics.NewSubscriberWrapper(o.direction("subscriber")...))
		}
		clients = append(clients, deadline.NewClientWrapper())
		handlers = append(handlers, deadline.NewHandlerWrapper())
		// Register each chain together. Client and server options compose
		// differently across multiple calls to WrapClient and WrapHandler.
		micro.WrapClient(append(clients, o.clients...)...)(s)
		micro.WrapHandler(append(handlers, o.handlers...)...)(s)
		micro.WrapSubscriber(subscribers...)(s)
	}
}

// WithLogging customizes the access log. Raw errors are omitted by default.
func WithLogging(opts ...logging.Option) Option {
	return func(o *options) { o.logs = append(o.logs, opts...) }
}

// WithTracing uses W3C Trace Context and the global provider unless overridden.
// The application owns the provider and its shutdown.
func WithTracing(opts ...tracing.Option) Option {
	return func(o *options) {
		if o.traces == nil {
			o.traces = []tracing.Option{tracing.WithPropagator(propagation.TraceContext{})}
		}
		o.traces = append(o.traces, opts...)
	}
}

// WithMetrics counts logical calls, not individual retry attempts. The
// subsystem gets a client, server or subscriber suffix.
func WithMetrics(opts ...metrics.Option) Option {
	return func(o *options) {
		if o.metrics == nil {
			o.metrics = []metrics.Option{}
		}
		o.metrics = append(o.metrics, opts...)
	}
}

func (o options) direction(name string) []metrics.Option {
	return append(o.metrics, func(m *metrics.Options) {
		if m.Subsystem != "" {
			m.Subsystem += "_"
		}
		m.Subsystem += name
	})
}

// WithClientWrappers adds policies such as a circuit breaker inside the
// tracing, logging, metrics and deadline wrappers, in the given order.
func WithClientWrappers(w ...client.Wrapper) Option {
	return func(o *options) { o.clients = append(o.clients, w...) }
}

// WithHandlerWrappers adds inbound policies inside the observed deadline.
func WithHandlerWrappers(w ...server.HandlerWrapper) Option {
	return func(o *options) { o.handlers = append(o.handlers, w...) }
}
