package nacos

import (
	"errors"
	"testing"

	"github.com/nacos-group/nacos-sdk-go/v2/clients/naming_client"
	"github.com/nacos-group/nacos-sdk-go/v2/vo"

	"github.com/flylib/go-micro/registry"
)

type trackedNaming struct {
	naming_client.INamingClient
	closed, unsubscribed int
}

func (n *trackedNaming) CloseClient()                       { n.closed++ }
func (n *trackedNaming) Subscribe(*vo.SubscribeParam) error { return nil }
func (n *trackedNaming) Unsubscribe(*vo.SubscribeParam) error {
	n.unsubscribed++
	return nil
}

func TestRepeatedInit(t *testing.T) {
	r := &nacosRegistry{}
	var clients []*trackedNaming
	create := func(p vo.NacosClientParam) (naming_client.INamingClient, error) {
		c := &trackedNaming{}
		clients = append(clients, c)
		// The SDK can mutate its inputs.
		p.ServerConfigs[0].ContextPath = "/nacos"
		return c, nil
	}
	if err := r.configure(create, registry.Addrs("host"), WithAuth("user", "one")); err != nil {
		t.Fatal(err)
	}
	if err := r.configure(create, registry.Addrs("host:8848"), WithGRPCPort(9848), WithGroupName("new")); err != nil {
		t.Fatal(err)
	}
	if len(clients) != 1 || clients[0].closed != 0 || r.group != "new" || r.Options().Addrs[0] != "host:8848" {
		t.Fatal("equivalent Init should reuse the client but apply group and options")
	}
	fail := errors.New("cannot connect")
	err := r.configure(func(vo.NacosClientParam) (naming_client.INamingClient, error) {
		return nil, fail
	}, registry.Addrs("offline"), WithGroupName("bad"))
	if !errors.Is(err, fail) || r.client != clients[0] || r.Options().Addrs[0] != "host:8848" || r.group != "new" || clients[0].closed != 0 {
		t.Fatal("failed replacement modified registry")
	}
	for i, opt := range []registry.Option{WithAuth("user", "two"), WithNamespaceId("other"), registry.Addrs("new-host")} {
		if err := r.configure(create, opt); err != nil {
			t.Fatal(err)
		}
		if len(clients) != i+2 || clients[i].closed != 1 || clients[i+1].closed != 0 {
			t.Fatalf("replacement %d did not close the previous client exactly once", i)
		}
	}
}

func TestWatchPinsOriginalClient(t *testing.T) {
	r := &nacosRegistry{}
	owned := &trackedNaming{}
	if err := r.configure(func(vo.NacosClientParam) (naming_client.INamingClient, error) {
		return owned, nil
	}); err != nil {
		t.Fatal(err)
	}
	w, err := r.Watch(registry.WatchService("orders"))
	if err != nil {
		t.Fatal(err)
	}
	borrowed := &trackedNaming{}
	if err := r.Init(WithNamingClient(borrowed)); err != nil {
		t.Fatal(err)
	}
	if owned.closed != 0 {
		t.Fatal("active watcher lost its client")
	}
	w.Stop()
	w.Stop()
	if owned.unsubscribed != 1 || owned.closed != 1 {
		t.Fatal("watcher did not release original client exactly once")
	}
	if err := r.Init(WithNamingClient(&trackedNaming{})); err != nil {
		t.Fatal(err)
	}
	if borrowed.closed != 0 || borrowed.unsubscribed != 0 {
		t.Fatal("injected client was closed or unsubscribed by another watcher")
	}
}
