package nacos

import (
	"sync"
	"testing"

	"github.com/nacos-group/nacos-sdk-go/v2/clients/config_client"
	"github.com/nacos-group/nacos-sdk-go/v2/vo"
)

type fakeConfigClient struct {
	config_client.IConfigClient
	listeners map[string]vo.ConfigParam
	cancels   int
}

func (c *fakeConfigClient) GetConfig(p vo.ConfigParam) (string, error) {
	return p.Group + "/" + p.DataId, nil
}

func (c *fakeConfigClient) ListenConfig(p vo.ConfigParam) error {
	c.listeners[p.Group+"/"+p.DataId] = p
	return nil
}

func (c *fakeConfigClient) CancelListenConfig(p vo.ConfigParam) error {
	c.cancels++
	delete(c.listeners, p.Group+"/"+p.DataId)
	return nil
}

func TestSharedConfigClient(t *testing.T) {
	client := &fakeConfigClient{listeners: make(map[string]vo.ConfigParam)}
	shared := WithConfigClient(client)
	a := NewSource(shared, WithDataId("a.yml"))
	b := NewSource(shared, WithGroup("prod"), WithDataId("b.json"), WithFormat("json"))

	first, err := a.Read()
	if err != nil || string(first.Data) != "DEFAULT_GROUP/a.yml" || first.Format != "yaml" {
		t.Fatalf("a.Read: %v %v", first, err)
	}
	second, err := b.Read()
	if err != nil || string(second.Data) != "prod/b.json" || second.Format != "json" {
		t.Fatalf("b.Read: %v %v", second, err)
	}
	wa, err := a.Watch()
	if err != nil {
		t.Fatal(err)
	}
	wb, err := b.Watch()
	if err != nil {
		t.Fatal(err)
	}
	defer wb.Stop()
	if len(client.listeners) != 2 {
		t.Fatal("expected two listeners on the injected client")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := wa.Stop(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	p, ok := client.listeners["prod/b.json"]
	if !ok || client.cancels != 1 || len(client.listeners) != 1 {
		t.Fatal("stopping a must only cancel a, exactly once")
	}
	p.OnChange("", p.Group, p.DataId, "updated")
	cs, err := wb.Next()
	if err != nil || string(cs.Data) != "updated" || cs.Format != "json" {
		t.Fatalf("b.Next: %v %v", cs, err)
	}
	if _, err := wa.Next(); err == nil {
		t.Fatal("stopped watcher still active")
	}
}

func TestMissingDataID(t *testing.T) {
	s := NewSource(WithConfigClient(&fakeConfigClient{}))
	if _, err := s.Read(); err == nil {
		t.Fatal("Read accepted empty data ID")
	}
	if _, err := s.Watch(); err == nil {
		t.Fatal("Watch accepted empty data ID")
	}
}

func TestBurstKeepsLatestSnapshot(t *testing.T) {
	client := &fakeConfigClient{listeners: make(map[string]vo.ConfigParam)}
	s := NewSource(WithConfigClient(client), WithDataId("db.yml"))
	w, err := s.Watch()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Stop()
	p := client.listeners["DEFAULT_GROUP/db.yml"]
	for _, data := range []string{"a", "b", "c", "d", "e", "final"} {
		p.OnChange("", p.Group, p.DataId, data)
	}
	for _, want := range []string{"c", "d", "e", "final"} {
		cs, err := w.Next()
		if err != nil || string(cs.Data) != want || cs.Checksum != cs.Sum() {
			t.Fatalf("Next = %v, %v, want %s with matching checksum", cs, err, want)
		}
	}
}
