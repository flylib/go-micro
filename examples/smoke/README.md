# Smoke Tests

End-to-end smoke tests for the framework, runnable as a standalone example module.

## Core (no external dependencies)

In-process tests on memory registry/broker covering the full chain —
RPC round-trip, register/deregister, pub/sub, KV store, and two services
calling each other in one process:

```bash
go test -run TestSmoke -v .
```

## Distributed tracing

From this module, run the memory case with no external infrastructure.
For real brokers, specify isolated test addresses. The Kafka test creates
a temporary topic, waits for its offset commit and deletes the topic.

```bash
go test -race -count=1 -run '^TestTraceEndToEnd$/memory$' -v .
NATS_ADDR=127.0.0.1:4222 KAFKA_ADDR=127.0.0.1:9092 \
  go test -race -count=1 -run '^TestTraceEndToEnd$' -v .
```

The test starts an HTTP gateway, gRPC services and a local OTLP/gRPC receiver.
It verifies a single trace ID, W3C state, service names and each parent ID
across seven spans. It uses no external tracing backend.

```text
edge SERVER
  edge CLIENT
    front SERVER
      front CLIENT
        publisher SERVER
          publisher PRODUCER
            consumer CONSUMER
```

## Nacos integration (podman)

`nacos_test.go` runs the nacos registry plugin against a real server:
register → GetService → ListServices → Watch → Deregister.
It skips automatically when no nacos is reachable.

Start a local nacos with podman (both ports required — 9848 is the gRPC
port used by nacos-sdk-go v2):

```bash
podman run -d --name nacos-smoke -e MODE=standalone -e NACOS_AUTH_ENABLE=false \
  -p 8848:8848 -p 9848:9848 docker.io/nacos/nacos-server:v2.5.1
```

Then:

```bash
go test -run TestSmokeNacos -v .
```

Point at another server with `NACOS_ADDR=host:8848`.
