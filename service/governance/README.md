# Service governance

Use one `governance.WithDefaults()` option on each service that needs RPC access
logs and deadline propagation. It also logs subscriber deliveries. Existing
services keep their current behavior until they opt in.

```go
import (
    "github.com/flylib/go-micro/service/governance"
    grpcservice "github.com/flylib/go-micro/service/grpc"
)

svc := grpcservice.New("orders", governance.WithDefaults())
```

The [gRPC preset](../grpc) already serves `grpc.health.v1.Health`. Use
`liveness` for liveness and the service name or an empty string for readiness.
Register critical dependencies with [health](../../health). Checks are
process-wide. This preset opens no ports and registers no checks.

## Traces and metrics

```go
import (
    "context"
    "net/http"

    "github.com/flylib/go-micro/service/governance"
    "github.com/flylib/go-micro/service/governance/otlp"
    grpcservice "github.com/flylib/go-micro/service/grpc"
    "github.com/flylib/go-micro/wrapper/logging"
    metrics "github.com/flylib/go-micro/wrapper/monitoring/prometheus"
    tracing "github.com/flylib/go-micro/wrapper/trace/opentelemetry"
    "github.com/prometheus/client_golang/prometheus"
    "github.com/prometheus/client_golang/prometheus/promhttp"
)

func run(ctx context.Context, admin *http.ServeMux) error {
    provider, err := otlp.New(ctx, "orders")
    if err != nil {
        return err
    }
    defer provider.Close()

    reg := prometheus.NewRegistry()
    admin.Handle("/metrics", promhttp.HandlerFor(reg, promhttp.HandlerOpts{}))
    svc := grpcservice.New("orders", governance.WithDefaults(
        governance.WithTracing(tracing.WithTraceProvider(provider)),
        governance.WithMetrics(metrics.Registerer(reg)),
        governance.WithLogging(logging.WithErrorDetails(false)),
    ))
    // Register handlers here and serve the admin mux on a private listener.
    return svc.Run()
}
```

The optional `otlp` package uses the SDK batch processor and OTLP/gRPC
exporter. Configure a collector with `OTEL_EXPORTER_OTLP_ENDPOINT`, e.g.
`https://collector.example.org:4317`. For parent-based sampling of 10% of
new root traces, set `OTEL_TRACES_SAMPLER=parentbased_traceidratio` and
`OTEL_TRACES_SAMPLER_ARG=0.1`. An upstream sampling decision takes precedence.
Close the provider after its last service stops. `Close` allows five seconds
to flush. Use `Shutdown(ctx)` to control the timeout.

`WithTracing()` uses the global tracer provider if you omit the explicit
provider. Configure a recording provider to export spans. Propagation uses
W3C Trace Context by default, with a per-service override via
`tracing.WithPropagator`. Neither option changes OpenTelemetry globals.
Pass the handler context to outbound RPCs and publishes. Database drivers
and clients used directly need their own instrumentation.

Point the [Go gateway](../../gateway/proxy#distributed-tracing) and every
service at the same collector. Each process creates its own provider with
the service name. Use the wrapped service client for both calls and events.

```go
// Inside a handler, ctx carries the current server span.
c := svc.Client()
msg := c.NewMessage("orders.created", event)
return c.Publish(ctx, msg)
```

On the receiving service, use `micro.RegisterSubscriber` and pass its
handler context to downstream calls. Starting a new background context
here breaks the chain. Direct broker SDK calls bypass these wrappers.
The [end-to-end smoke test](../../examples/smoke#distributed-tracing)
checks the complete path through NATS and Kafka.

Logs include service, endpoint, duration and outcome, with trace and span
IDs when available. Raw error details are omitted by default in this preset.
The standalone logging wrapper still includes them. Tracing records errors
independently, so keep secrets out of error messages.

Metrics count logical calls once across retries and use separate client,
server and subscriber subsystems. A configured subsystem is used as a prefix.
Use a separate registry per service or distinguish services with const labels.
The application owns the admin listener and its shutdown.

## Traffic policies

Calls enter tracing, logging, metrics, deadline enforcement and then any
traffic policies, in that order. Rejected calls are observable. The client
counts a logical RPC once. Use `micro.WrapCall` separately for per-attempt
instrumentation, with a different metric name or subsystem.

```go
import (
    "github.com/flylib/go-micro/service/governance"
    "github.com/flylib/go-micro/wrapper/breaker/hystrix"
    "github.com/flylib/go-micro/wrapper/ratelimiter"
    "github.com/flylib/go-micro/wrapper/shedding"
)

policy := governance.WithDefaults(
    governance.WithHandlerPolicy("Orders.Create", ratelimiter.NewHandlerWrapper(100, 20, false)),
    governance.WithHandlerWrappers(shedding.NewHandlerWrapper()),
    governance.WithClientPolicy("stock", "Stock.Reserve", hystrix.NewClientWrapper()),
)
```

Policy options execute in the order supplied for each direction. Endpoint
names match exactly. `WithClientPolicy` selects unary calls only. Use
`WithClientWrappers` for service-wide outbound policies. Build stateful
wrappers separately for independent quotas. Tune limits and breaker timeouts
against measured capacity and RPC budgets. No limiter, breaker, shedding
policy or Sentinel rules are enabled automatically. If using Sentinel,
install its wrappers in the policy slots and avoid duplicating rules.

Do not also install the same wrappers with `micro.Wrap*` on that service.
The default deadline wrapper forwards the remaining unary call budget when
the caller has a deadline. It does not impose a new service-wide timeout.
