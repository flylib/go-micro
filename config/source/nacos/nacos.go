// Package nacos provides a nacos config-center source: reads one dataId
// and hot-reloads on change via ListenConfig.
package nacos

import (
	"context"
	"errors"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/nacos-group/nacos-sdk-go/v2/clients"
	"github.com/nacos-group/nacos-sdk-go/v2/clients/config_client"
	"github.com/nacos-group/nacos-sdk-go/v2/common/constant"
	"github.com/nacos-group/nacos-sdk-go/v2/vo"

	"github.com/flylib/go-micro/config/source"
)

type nacosSource struct {
	client  config_client.IConfigClient
	initErr error
	dataId  string
	group   string
	format  string
}

// NewSource returns a nacos-backed config source.
//
//	src := nacos.NewSource(
//	    nacos.WithAddress("127.0.0.1:8848"),
//	    nacos.WithDataId("orders.yaml"), nacos.WithGroup("DEFAULT_GROUP"),
//	    nacos.WithNamespaceId("dev"),
//	)
func NewSource(opts ...source.Option) source.Source {
	options := source.NewOptions(opts...)
	s := &nacosSource{group: "DEFAULT_GROUP", format: "yaml"}
	if options.Context != nil {
		s.client, _ = options.Context.Value(configClientKey{}).(config_client.IConfigClient)
		if v, ok := options.Context.Value(dataIdKey{}).(string); ok {
			s.dataId = v
		}
		if v, ok := options.Context.Value(groupKey{}).(string); ok {
			s.group = v
		}
		if v, ok := options.Context.Value(formatKey{}).(string); ok {
			s.format = v
		}
	}
	if s.client == nil {
		s.client, s.initErr = newConfigClient(options)
	}
	return s
}

// NewConfigClient creates a client for use with WithConfigClient. Stop all
// watchers before calling CloseClient. Data ID, group and format belong to
// individual sources.
func NewConfigClient(opts ...source.Option) (config_client.IConfigClient, error) {
	return newConfigClient(source.NewOptions(opts...))
}

func newConfigClient(options source.Options) (config_client.IConfigClient, error) {
	var addrs []string
	var namespace string
	var creds credentials
	var grpcPort uint64
	if options.Context != nil {
		addrs, _ = options.Context.Value(addressKey{}).([]string)
		namespace, _ = options.Context.Value(namespaceKey{}).(string)
		creds, _ = options.Context.Value(authKey{}).(credentials)
		grpcPort, _ = options.Context.Value(grpcPortKey{}).(uint64)
	}
	if len(addrs) == 0 {
		addrs = []string{"127.0.0.1:8848"}
	}

	var scs []constant.ServerConfig
	for _, addr := range addrs {
		host, portStr, err := net.SplitHostPort(addr)
		port := uint64(8848)
		if err != nil {
			host = addr
		} else if p, perr := strconv.ParseUint(portStr, 10, 64); perr == nil {
			port = p
		}
		scs = append(scs, constant.ServerConfig{IpAddr: host, Port: port, GrpcPort: grpcPort})
	}
	cc := constant.ClientConfig{NamespaceId: namespace, TimeoutMs: 5000, NotLoadCacheAtStart: true, LogLevel: "warn",
		Username: creds.username, Password: creds.password}
	return clients.NewConfigClient(vo.NacosClientParam{ClientConfig: &cc, ServerConfigs: scs})
}

func (s *nacosSource) validate() error {
	if s.initErr != nil {
		return s.initErr
	}
	if s.dataId == "" {
		return errors.New("nacos source requires WithDataId")
	}
	return nil
}

func (s *nacosSource) Read() (*source.ChangeSet, error) {
	if err := s.validate(); err != nil {
		return nil, err
	}
	data, err := s.client.GetConfig(vo.ConfigParam{DataId: s.dataId, Group: s.group})
	if err != nil {
		return nil, err
	}
	cs := &source.ChangeSet{Data: []byte(data), Format: s.format, Source: s.String(), Timestamp: time.Now()}
	cs.Checksum = cs.Sum()
	return cs, nil
}

func (s *nacosSource) Write(*source.ChangeSet) error { return nil }

func (s *nacosSource) Watch() (source.Watcher, error) {
	if err := s.validate(); err != nil {
		return nil, err
	}
	w := &watcher{s: s, ch: make(chan *source.ChangeSet, 4), exit: make(chan struct{})}
	err := s.client.ListenConfig(vo.ConfigParam{
		DataId: s.dataId, Group: s.group,
		OnChange: func(_, _, _, data string) {
			cs := &source.ChangeSet{Data: []byte(data), Format: s.format, Source: s.String(), Timestamp: time.Now()}
			cs.Checksum = cs.Sum()
			w.push(cs)
		},
	})
	if err != nil {
		return nil, err
	}
	return w, nil
}

func (s *nacosSource) String() string { return "nacos" }

type watcher struct {
	s       *nacosSource
	ch      chan *source.ChangeSet
	pushMu  sync.Mutex
	exit    chan struct{}
	stop    sync.Once
	stopErr error
}

// Every change is a complete snapshot. On overflow, discard the oldest
// queued snapshot so a slow reader can still converge on the final value.
func (w *watcher) push(cs *source.ChangeSet) {
	w.pushMu.Lock()
	defer w.pushMu.Unlock()
	select {
	case <-w.exit:
		return
	default:
	}
	select {
	case w.ch <- cs:
		return
	default:
	}
	select {
	case <-w.ch:
	default: // Next already drained the queue.
	}
	w.ch <- cs // Only the producer can fill the slot, and producers are serialized.
}

func (w *watcher) Next() (*source.ChangeSet, error) {
	select {
	case cs := <-w.ch:
		return cs, nil
	case <-w.exit:
		return nil, errors.New("watcher stopped")
	}
}

func (w *watcher) Stop() error {
	w.stop.Do(func() {
		close(w.exit)
		w.stopErr = w.s.client.CancelListenConfig(vo.ConfigParam{DataId: w.s.dataId, Group: w.s.group})
	})
	return w.stopErr
}

type configClientKey struct{}
type addressKey struct{}
type dataIdKey struct{}
type groupKey struct{}
type namespaceKey struct{}
type formatKey struct{}
type authKey struct{}
type grpcPortKey struct{}

type credentials struct{ username, password string }

func set(k, v interface{}) source.Option {
	return func(o *source.Options) {
		if o.Context == nil {
			o.Context = context.Background()
		}
		o.Context = context.WithValue(o.Context, k, v)
	}
}

// WithConfigClient lets NewSource borrow a client, overriding connection
// options. The caller owns the client. Use only one active watcher per
// (group, data ID) on a given client, as required by the SDK.
func WithConfigClient(c config_client.IConfigClient) source.Option {
	return set(configClientKey{}, c)
}

// WithAddress sets nacos server addresses (host:port).
func WithAddress(addrs ...string) source.Option { return set(addressKey{}, addrs) }

// WithDataId sets the config dataId to read/watch (required).
func WithDataId(id string) source.Option { return set(dataIdKey{}, id) }

// WithGroup sets the config group (default DEFAULT_GROUP).
func WithGroup(g string) source.Option { return set(groupKey{}, g) }

// WithNamespaceId sets the nacos namespace.
func WithNamespaceId(ns string) source.Option { return set(namespaceKey{}, ns) }

// WithFormat sets the config format hint (default yaml).
func WithFormat(f string) source.Option { return set(formatKey{}, f) }

// WithAuth sets the username and password for a Nacos server with
// authentication on (the default since Nacos 3.0).
func WithAuth(username, password string) source.Option {
	return set(authKey{}, credentials{username, password})
}

// WithGRPCPort sets the Nacos gRPC port (default: the HTTP port + 1000).
func WithGRPCPort(port uint64) source.Option { return set(grpcPortKey{}, port) }
