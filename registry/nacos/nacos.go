// Package nacos provides a nacos registry for go-micro.
package nacos

import (
	"errors"
	"net"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/nacos-group/nacos-sdk-go/v2/clients"
	"github.com/nacos-group/nacos-sdk-go/v2/clients/naming_client"
	"github.com/nacos-group/nacos-sdk-go/v2/common/constant"
	"github.com/nacos-group/nacos-sdk-go/v2/vo"

	"github.com/flylib/go-micro/registry"
)

func init() {
	// selectable by name: MICRO_REGISTRY=nacos
	registry.RegisterPlugin("nacos", NewRegistry)
}

const (
	metaVersionKey  = "micro.version"
	defaultPort     = 8848
	defaultPageSize = 100
)

type nacosRegistry struct {
	mu sync.RWMutex
	*namingConnection
	registryConfig
}

type registryConfig struct {
	opts      registry.Options
	group     string
	namespace string
}

type namingConfig struct {
	client  constant.ClientConfig
	servers []constant.ServerConfig
}

// A registry and each active watcher hold one reference. Injected clients
// have no config here and are always closed by their owner.
type namingConnection struct {
	client naming_client.INamingClient
	config *namingConfig
	refs   int
}

func (c *namingConnection) release() {
	c.refs--
	if c.refs == 0 && c.config != nil {
		c.client.CloseClient()
	}
}

// NewRegistry returns a nacos-backed registry.
func NewRegistry(opts ...registry.Option) registry.Registry {
	r := &nacosRegistry{}
	if err := r.Init(opts...); err != nil {
		panic(err)
	}
	return r
}

func (r *nacosRegistry) Init(opts ...registry.Option) error {
	return r.configure(clients.NewNamingClient, opts...)
}

func (r *nacosRegistry) configure(create func(vo.NacosClientParam) (naming_client.INamingClient, error), opts ...registry.Option) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	next := registryConfig{opts: r.opts, group: os.Getenv(EnvGroup), namespace: os.Getenv(EnvNamespace)}
	for _, o := range opts {
		o(&next.opts)
	}
	conn := &namingConnection{refs: 1}
	if ctx := next.opts.Context; ctx != nil {
		if g, ok := ctx.Value(groupNameKey{}).(string); ok {
			next.group = g
		}
		if ns, ok := ctx.Value(namespaceKey{}).(string); ok {
			next.namespace = ns
		}
		conn.client, _ = ctx.Value(namingClientKey{}).(naming_client.INamingClient)
	}

	old := r.namingConnection
	if conn.client == nil {
		cfg := &namingConfig{client: next.clientConfig(), servers: next.serverConfigs()}
		// Cmd.Init may supply the same registry address again via the
		// environment. Group is a per-request option, not a connection key.
		if old != nil && reflect.DeepEqual(old.config, cfg) {
			r.registryConfig = next
			return nil
		}
		// The SDK fills server defaults in place.
		cc := cfg.client
		client, err := create(vo.NacosClientParam{ClientConfig: &cc, ServerConfigs: slices.Clone(cfg.servers)})
		if err != nil {
			return err
		}
		conn.client, conn.config = client, cfg
	}
	r.registryConfig, r.namingConnection = next, conn
	if old != nil {
		old.release()
	}
	return nil
}

func (r *registryConfig) serverConfigs() []constant.ServerConfig {
	var grpcPort uint64
	var scs []constant.ServerConfig
	if ctx := r.opts.Context; ctx != nil {
		grpcPort, _ = ctx.Value(grpcPortKey{}).(uint64)
		if v, ok := ctx.Value(serverConfigsKey{}).([]constant.ServerConfig); ok {
			scs = slices.Clone(v)
		}
	}
	if len(scs) == 0 {
		addrs := r.opts.Addrs
		if len(addrs) == 0 {
			addrs = []string{"127.0.0.1:8848"}
		}
		for _, addr := range addrs {
			host, portStr, err := net.SplitHostPort(addr)
			port := uint64(defaultPort)
			if err != nil {
				host = addr
			} else if p, perr := strconv.ParseUint(portStr, 10, 64); perr == nil {
				port = p
			}
			scs = append(scs, constant.ServerConfig{IpAddr: host, Port: port, GrpcPort: grpcPort})
		}
	}
	for i := range scs {
		if scs[i].Port == 0 {
			scs[i].Port = defaultPort
		}
		if scs[i].GrpcPort == 0 {
			scs[i].GrpcPort = scs[i].Port + constant.RpcPortOffset
		}
	}
	return scs
}

func (r *nacosRegistry) Options() registry.Options {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.opts
}

func (r *nacosRegistry) Register(s *registry.Service, _ ...registry.RegisterOption) error {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if s == nil || len(s.Nodes) == 0 {
		return errors.New("require at least one node")
	}
	for _, node := range s.Nodes {
		host, port, err := splitAddress(node.Address)
		if err != nil {
			return err
		}
		meta := make(map[string]string, len(node.Metadata)+1)
		for k, v := range node.Metadata {
			meta[k] = v
		}
		meta[metaVersionKey] = s.Version
		if _, err := r.client.RegisterInstance(vo.RegisterInstanceParam{
			Ip:          host,
			Port:        port,
			ServiceName: s.Name,
			GroupName:   r.group,
			Weight:      10,
			Enable:      true,
			Healthy:     true,
			Ephemeral:   true,
			Metadata:    meta,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (r *nacosRegistry) Deregister(s *registry.Service, _ ...registry.DeregisterOption) error {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if s == nil || len(s.Nodes) == 0 {
		return errors.New("require at least one node")
	}
	var gerr error
	for _, node := range s.Nodes {
		host, port, err := splitAddress(node.Address)
		if err != nil {
			gerr = err
			continue
		}
		if _, err := r.client.DeregisterInstance(vo.DeregisterInstanceParam{
			Ip:          host,
			Port:        port,
			ServiceName: s.Name,
			GroupName:   r.group,
			Ephemeral:   true,
		}); err != nil {
			gerr = err
		}
	}
	return gerr
}

func (r *nacosRegistry) GetService(name string, _ ...registry.GetOption) ([]*registry.Service, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	instances, err := r.client.SelectInstances(vo.SelectInstancesParam{
		ServiceName: name,
		GroupName:   r.group,
		HealthyOnly: true,
	})
	if err != nil {
		// the SDK reports an empty instance list as an error; map it to
		// the framework's standard not-found semantics
		if strings.Contains(err.Error(), "instance list is empty") {
			return nil, registry.ErrNotFound
		}
		return nil, err
	}
	if len(instances) == 0 {
		return nil, registry.ErrNotFound
	}

	// group instances into one Service per version
	byVersion := map[string]*registry.Service{}
	var order []string
	for _, in := range instances {
		version := in.Metadata[metaVersionKey]
		svc, ok := byVersion[version]
		if !ok {
			svc = &registry.Service{Name: name, Version: version}
			byVersion[version] = svc
			order = append(order, version)
		}
		svc.Nodes = append(svc.Nodes, &registry.Node{
			Id:       in.InstanceId,
			Address:  net.JoinHostPort(in.Ip, strconv.FormatUint(in.Port, 10)),
			Metadata: in.Metadata,
		})
	}

	services := make([]*registry.Service, 0, len(order))
	for _, v := range order {
		services = append(services, byVersion[v])
	}
	return services, nil
}

func (r *nacosRegistry) ListServices(_ ...registry.ListOption) ([]*registry.Service, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var services []*registry.Service
	for page := uint32(1); ; page++ {
		list, err := r.client.GetAllServicesInfo(vo.GetAllServiceInfoParam{
			NameSpace: r.namespace,
			GroupName: r.group,
			PageNo:    page,
			PageSize:  defaultPageSize,
		})
		if err != nil {
			return nil, err
		}
		for _, name := range list.Doms {
			services = append(services, &registry.Service{Name: name})
		}
		if int64(len(services)) >= list.Count || len(list.Doms) == 0 {
			break
		}
	}
	return services, nil
}

func (r *nacosRegistry) Watch(opts ...registry.WatchOption) (registry.Watcher, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return newWatcher(r, opts...)
}

func (r *nacosRegistry) String() string {
	return "nacos"
}

// splitAddress parses "host:port" (or bare "host", defaulting the port).
func splitAddress(addr string) (string, uint64, error) {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return addr, defaultPort, nil
	}
	port, err := strconv.ParseUint(portStr, 10, 64)
	if err != nil {
		return "", 0, err
	}
	return host, port, nil
}

// clientConfig builds the SDK client config. For the namespace and the
// credentials an option wins over WithClientConfig, which wins over the
// environment.
func (r *registryConfig) clientConfig() constant.ClientConfig {
	cc := constant.ClientConfig{
		NotLoadCacheAtStart: true,
		// a registry must observe services going away; without this the
		// SDK refuses to update its cache when the instance list becomes
		// empty (nacos "empty push protection")
		UpdateCacheWhenEmpty: true,
		TimeoutMs:            5000,
		LogLevel:             "warn",
	}
	if r.opts.Context != nil {
		if v, ok := r.opts.Context.Value(clientConfigKey{}).(constant.ClientConfig); ok {
			cc = v
		}
	}
	if r.namespace != "" && cc.NamespaceId == "" {
		cc.NamespaceId = r.namespace
	}
	if u := os.Getenv(EnvUsername); u != "" && cc.Username == "" {
		cc.Username, cc.Password = u, os.Getenv(EnvPassword)
	}
	if r.opts.Context != nil {
		if c, ok := r.opts.Context.Value(authKey{}).(credentials); ok {
			cc.Username, cc.Password = c.username, c.password
		}
	}
	return cc
}
