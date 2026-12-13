# Nacos configuration source

A source reads and watches one data ID. For several data IDs on the same
servers, namespace and credentials, create one client per process and pass it
to each source. Group and format are per source.

```go
import "github.com/flylib/go-micro/config/source/nacos"

func watchConfigs() error {
    client, err := nacos.NewConfigClient(
        nacos.WithAddress("127.0.0.1:8848"),
        nacos.WithNamespaceId("dev"),
    )
    if err != nil {
        return err
    }
    defer client.CloseClient()

    shared := nacos.WithConfigClient(client)
    pg := nacos.NewSource(shared, nacos.WithDataId("postgresql.yml"))
    mongo := nacos.NewSource(shared, nacos.WithDataId("mongodb.yml"))

    pw, err := pg.Watch()
    if err != nil {
        return err
    }
    defer pw.Stop()
    mw, err := mongo.Watch()
    if err != nil {
        return err
    }
    defer mw.Stop()

    // Consume both watchers with Next until shutdown.
    return consume(pw, mw)
}
```

Use `Read()` on each source for its initial value. An injected SDK client
takes precedence over connection options on the source. Its owner must stop
all watchers before closing it. The SDK stores a single callback per group
and data ID on a client, so use one active watcher for each pair. Stopping a
watcher cancels only that subscription.

Existing calls to `NewSource` without `WithConfigClient` still create an
independent client.

Watchers deliver complete snapshots. If a consumer falls behind and the
buffer fills, each new snapshot displaces the oldest pending one. Use
Nacos history when you need every intermediate revision.
