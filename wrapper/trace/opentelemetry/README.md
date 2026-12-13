# OpenTelemetry wrappers

Use [service/governance](../../../service/governance) for a combined preset
with an optional OTLP/gRPC exporter, or apply the wrappers individually.

```go
import (
    "github.com/flylib/go-micro"
    tracing "github.com/flylib/go-micro/wrapper/trace/opentelemetry"
    "go.opentelemetry.io/otel/propagation"
)

opts := []tracing.Option{
    tracing.WithTraceProvider(provider),
    tracing.WithPropagator(propagation.TraceContext{}),
}
svc := micro.New("orders",
    micro.WrapClient(tracing.NewClientWrapper(opts...)),
    micro.WrapHandler(tracing.NewHandlerWrapper(opts...)),
    micro.WrapSubscriber(tracing.NewSubscriberWrapper(opts...)),
)
```

The caller owns the provider. Standalone wrappers use the global provider
and propagator when their options are omitted. A local active span stays
the parent of nested calls. When there is no active span, the wrapper
extracts the remote parent from metadata. It injects the new span into a
private metadata copy before handing control to the next wrapper.

Place tracing outside logging to log the current span ID. The client
wrapper traces logical calls, publishes and streams. A stream span remains
open across a successful half-close. Always close the stream, even if you
stop reading early. Use the call wrapper for individual attempts.

Message spans use `PRODUCER` for client publish and `CONSUMER` for subscriber
processing. Both carry `messaging.destination.name` and
`messaging.operation.type` (`send` or `process`). The publish span covers
the client call. Asynchronous brokers may acknowledge delivery later.
Use stable topic names without personal data.
