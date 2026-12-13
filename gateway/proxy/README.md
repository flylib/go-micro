# Go Gateway

The Go implementation of the go-micro edge gateway. It accepts calls from outside, applies the [rules](../rules.example.yaml), and forwards each call to a node of the target go-micro service. Calls arrive over gRPC, or over the optional HTTP/JSON and WebSocket entries. Its behaviour is defined by [SPEC.md](../SPEC.md), and it passes the full [conformance suite](../conformance) against etcd, Consul and Nacos.

## Run

Build from a checkout of this repository:

```bash
git clone https://github.com/flylib/go-micro && cd go-micro/gateway/proxy
go build -o micro-gateway ./cmd/micro-gateway

MICRO_REGISTRY=nacos \
MICRO_REGISTRY_ADDRESS=127.0.0.1:8848 \
MICRO_GATEWAY_RULES='nacos://127.0.0.1:8848/micro-gateway-rules?group=DEFAULT_GROUP' \
./micro-gateway
```

**Why not `go install`.** Go refuses `go install github.com/flylib/go-micro/gateway/proxy/cmd/micro-gateway@main`. This module keeps `replace` directives that point at the rest of the repository, so it builds inside the repository without `go.work`, and `go install pkg@version` does not accept modules with `replace` directives. Using the gateway as a library (`go get github.com/flylib/go-micro/gateway/proxy@main`) is unaffected.

It is configured by the bootstrap settings of [SPEC.md §11](../SPEC.md#11-bootstrap):

| Variable | Default | Meaning |
|---|---|---|
| `MICRO_GATEWAY_ADDRESS` | `:8080` | Listen address (h2c) |
| `MICRO_GATEWAY_HTTP_ADDRESS` | — | HTTP/JSON entry address; empty disables it |
| `MICRO_GATEWAY_HTTP_SERVER` | `nethttp` | `nethttp` (net/http + chi: HTTP/1.1 and h2c) or `fasthttp` (HTTP/1.1 only) |
| `MICRO_REGISTRY` | — | `etcd`, `consul` or `nacos` |
| `MICRO_REGISTRY_ADDRESS` | — | Comma-separated `host:port` list |
| `MICRO_REGISTRY_NAMESPACE`, `MICRO_REGISTRY_GROUP` | public, `DEFAULT_GROUP` | Nacos namespace and group |
| `MICRO_REGISTRY_USERNAME`, `MICRO_REGISTRY_PASSWORD` | — | Nacos credentials (auth is on by default since Nacos 3.0). A `nacos://` rules source without `user:pass@` uses them too. |
| `MICRO_GATEWAY_RULES` | — | Rules source: `file://`, `etcd://`, `consul://` or `nacos://`. `none` means convention routing with no plugins. |
| `MICRO_GATEWAY_TRUSTED_PROXIES` | — | CIDRs whose `x-forwarded-for` is trusted |
| `MICRO_GATEWAY_TRACING` | `false` | Set to `true` for OTLP/gRPC traces |
| `MICRO_GATEWAY_UPSTREAM_TLS` | `false` | Dial nodes with TLS |
| `MICRO_BROKER`, `MICRO_BROKER_ADDRESS` | — | `nats` and its addresses: the broker for WebSocket push and topics |

**Behaviour on bad rules.** If the rules document is missing or invalid at start-up, the gateway refuses to start. If a later update is invalid, the gateway logs the error and keeps the previous rules.

**Streams.** Services are reached at `/<service>.<Handler>/<Method>`, the path go-micro's own gRPC client uses. All four RPC types are forwarded.

## Distributed tracing

Set these variables on the Go gateway process alongside its registry and rules settings.

```bash
export MICRO_GATEWAY_TRACING=true
export OTEL_SERVICE_NAME=micro-gateway
export OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4317
export OTEL_TRACES_SAMPLER=parentbased_always_on
```

Use the same OTLP/gRPC collector for all [instrumented services](../../service/governance#traces-and-metrics).
Give each service a distinct name. The gateway defaults to `micro-gateway`.
Use TLS for remote collectors. An embedded gateway accepts
`proxy.WithTraceProvider(provider)`. Call `gw.Stop()` before shutting down the provider.

A gRPC, HTTP/JSON or WebSocket RPC starts a server span. A call that reaches
upstream selection also starts a client span across retries. Gateway access
logs include the entry span ID and trace ID. Search for that trace ID to
follow the RPCs and message deliveries. Supply a separate `traceparent`
in WebSocket call metadata to trace individual calls independently.

The gateway accepts one valid W3C version-00 parent. Missing, malformed or
duplicate parents start a new trace. Parent-based sampling honors the incoming
sample flag. At a public boundary, strip untrusted `traceparent` and `tracestate`
headers before the gateway if callers should have no control over sampling.
With tracing off, valid trace headers pass through as before.

## HTTP/JSON entry

With `MICRO_GATEWAY_HTTP_ADDRESS` set, the gateway also accepts plain HTTP calls ([SPEC.md §2.1](../SPEC.md#21-httpjson-entry-optional)). It is built on `net/http` and [chi](https://github.com/go-chi/chi), and serves HTTP/1.1 and h2c on one address.

```bash
curl -X POST localhost:8090/api/greeter/Greeter/Hello -d '{"name":"gopher"}'
```

- **Mapping.** `POST /api/<service>/<Handler>/<Method>` becomes the gRPC call `/<service>.<Handler>/<Method>`. It then follows the same routes, plugins, discovery and retries as a gRPC call.
- **Body.** The JSON body is forwarded as one `application/grpc+json` message. go-micro's gRPC server decodes it with `protojson`, so no `.proto` files are needed.
- **Errors.** Errors come back as go-micro JSON errors, with the HTTP status taken from the error's `code`.
- **Unary only.** The entry carries unary calls.
- **Embedding.** `gw.HTTPHandler()` returns the entry as an `http.Handler`, so it can be mounted in an existing server.
- **fasthttp.** `MICRO_GATEWAY_HTTP_SERVER=fasthttp` (`gw.ServeAPIFast`) serves the same entry on fasthttp, HTTP/1.1 only. In our benchmarks it was not faster than net/http: the gateway's cost is in the gRPC upstream call, access logging and scheduling, not in HTTP parsing. So net/http stays the default.

### REST transcoding

`http_rules` in the rules document map REST endpoints onto gRPC methods ([SPEC.md §2.2](../SPEC.md#22-http-rules-googleapihttp-transcoding)). They use the `google.api.http` model:

```yaml
http_rules:
  - {method: GET, path: "/v1/users/{id}", target: /users.Users/Get, params: {id: string, verbose: bool}}
  - {method: PATCH, path: "/v1/users/{id}", target: /users.Users/Update, body: user}
```

```bash
curl 'localhost:8090/v1/users/42?verbose=true'   # -> /users.Users/Get {"id":"42","verbose":true}
```

- **Matching.** Rules are matched before `/api/...`. The most specific template wins: more literal segments first, then fewer `**`. Path variables, the body (`*` or one field) and query parameters build the request message.
- **Calls.** The call then follows the target method's routes and plugins.
- **Responses.** `response_body` returns one field of the reply.
- **Errors.** A request the rule cannot build, such as a bad `bool` or an unexpected body, gets 400. Other errors come back as go-micro JSON errors with their HTTP status.
- **Generating rules.** [protoc-gen-micro-gateway](../../cmd/protoc-gen-micro-gateway) generates the rules from `google.api.http` annotations.
- **Caller identity.** Pair the rules with `jwt-auth` `forward_claims: {user-id: sub}` to give services the caller's id in metadata (§9.5). Clients cannot set those keys themselves.
- **Implementation.** [httprules.go](httprules.go) does the template parsing, matching and request building, shared by the net/http and fasthttp entries. Numbers in the body are kept exact (`json.Number`).

## WebSocket entry

The WebSocket entry ([SPEC.md §2.3](../SPEC.md#23-websocket-entry-optional)) runs on the HTTP entry's address, at `GET /ws`, when the rules have a `websocket` section. One connection carries:
- **calls** and **streams** to any service;
- **topic subscriptions**;
- **pushes** to the connection's account.

Every message is a JSON object:

```js
const ws = new WebSocket("wss://api.example.com/ws?access_token=" + token, "micro.v1")
ws.send(JSON.stringify({id: "1", type: "call", method: "/users.Users/Get", body: {id: "42"}}))
ws.send(JSON.stringify({id: "2", type: "subscribe", topic: "room.42"}))
// ← {"id":"1","type":"reply","body":{...}}
// ← {"id":"2","type":"subscribed","topic":"room.42"}
// ← {"type":"event","topic":"room.42","body":{...}}   published by a service
// ← {"type":"push","body":{...}}                      pushed to this account
```

```yaml
websocket:
  plugins:                       # run once, at the handshake
    - name: jwt-auth
      config: {public_key: "...", forward_claims: {user-id: sub}}
  topics: ["room.*", "user.{account}.>"]
```

- **Calls and streams.** `call` is unary. `stream` covers server, client and bidirectional streaming, with `send`, `close_send` and `cancel`. Each one goes through routes, plugins, discovery and retries like a gRPC call. It carries the handshake headers plus its own `metadata`. Errors are go-micro error objects, as on the HTTP entry.
- **Identity.** Browsers pass the token as `?access_token=`. `jwt-auth` in `websocket.plugins` makes the token's `sub` the connection's account. Its `forward_claims` reach every call, and clients cannot set those keys themselves.
- **Push.** Services publish with [`gateway/push`](../push):
  ```go
  push.New(svc.Options().Broker).ToUser(ctx, "user-42", msg)
  push.New(svc.Options().Broker).ToTopic(ctx, "room.42", msg)
  ```
  The gateway subscribes on the broker (`MICRO_BROKER=nats`) once per account or topic with an open connection. So every gateway instance delivers to its own connections, and a user with several devices gets the message on each.
- **Delivery is at most once.** Keep anything that must not be lost in a service, and let clients fetch it after reconnecting.
- **Limits.**
  - 4 MiB per message.
  - `max_calls` open calls and streams per connection (default 100).
  - Pings every 30 s, and connections that do not answer are closed.
  - A client that stops reading until its push queue is full is closed with 1008.
  - A slow client slows down its own calls instead of losing their messages.
- **Origins.** Any origin may connect, since clients authenticate with tokens, not cookies.
- **Server.** The fasthttp entry does not serve `/ws`. Use the default `nethttp` server.

## As a library

```go
src, _ := proxy.SourceFromURI("file:///etc/micro/gateway/rules.yaml")
gw, err := proxy.New(
	proxy.Registry(nacos.NewRegistry(registry.Addrs("127.0.0.1:8848"))),
	proxy.RulesFrom(src), // any go-micro config/source.Source works
	proxy.Broker(nats.NewNatsBroker(broker.Addrs("127.0.0.1:4222"))), // optional: WebSocket push
)
if err != nil {
	log.Fatal(err)
}
l, _ := net.Listen("tcp", ":8080")
go gw.Serve(l) // gRPC entry
hl, _ := net.Listen("tcp", ":8090")
gw.ServeAPI(hl) // optional HTTP/JSON entry (and /ws)
```

## Design

**Transport: a transparent grpc-go proxy.** Calls arrive through `grpc.UnknownServiceHandler` and are relayed as opaque frames. The gateway never decodes a payload and needs no `.proto` files.

It does not use go-micro's server `Router` and client. Those would decode upstream errors into go-micro errors and back, which loses gRPC statuses that go-micro does not map. They also drop response headers, and they retry after a request has already been sent. The spec forbids all three (§6, §8). Raw grpc-go keeps statuses, headers and trailers byte-for-byte, and it shows exactly whether a request reached a node.

**Everything else is go-micro:**
- `registry` and `registry/cache` for discovery. The cache watches changes and serves cached nodes while the registry is down (§4.4).
- `selector` strategies and filters: `RoundRobin` (kept per route across calls), `Random`, `weighted.Strategy`, `weighted.VersionWeights`, `p2c.Strategy` with `p2c.Track`, and `FilterVersion` / `FilterLabel` / `FilterEndpoint`.
- `config/source` (etcd, consul, nacos) to load and watch rules.
- `broker` (NATS) for WebSocket pushes and topics: one subscription per account or topic with open connections.
- `logger` for access and reload logs. Access lines use `wrapper/logging`'s field names, so gateway and service lines join on `trace_id`.

**Retries happen only before a request is sent (§6).** A node is skipped when its connection is not ready within `timeout.connect`, or when the stream fails to open with `Unavailable`. Once a stream is open, the call is never retried.

**File rules are polled once per second, not watched.** Polling survives atomic rename and the ConfigMap symlink swaps that silently drop an inotify or kqueue watch.

## Known limitations

- **Inbound TLS** (SPEC §2 SHOULD) is not implemented yet. Terminate TLS in front of the gateway.
- **The gateway does not open its own span.** It continues or starts the W3C trace, so service spans are children of the client's span, not of a gateway span.
- **`timeout.read` is idle time between upstream frames.** It therefore also limits how long a client-streaming upload may run before the service replies. It applies to WebSocket streams too, so give long-lived streams a route with a longer `timeout.read`.
- **Rate-limit buckets restart from full on every rules reload**, and they are local to each gateway instance (SPEC §13).
- **A data race inside nacos-sdk-go v2.3.5** (`RpcClient.reconnect` vs `notifyConnectionEvent`) shows up under `-race` when Nacos goes away. It is in the SDK, not the gateway.
