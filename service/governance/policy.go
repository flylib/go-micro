package governance

import (
	"context"

	"github.com/flylib/go-micro/client"
	"github.com/flylib/go-micro/server"
)

// WithHandlerPolicy applies an inbound policy to one exact endpoint.
// Construct stateful wrappers (e.g. rate limiters) once per desired quota.
func WithHandlerPolicy(endpoint string, policy server.HandlerWrapper) Option {
	return WithHandlerWrappers(func(next server.HandlerFunc) server.HandlerFunc {
		guarded := policy(next)
		return func(ctx context.Context, req server.Request, rsp interface{}) error {
			if req.Endpoint() == endpoint {
				return guarded(ctx, req, rsp)
			}
			return next(ctx, req, rsp)
		}
	})
}

// WithClientPolicy applies a policy to unary calls to one service and
// endpoint. Streams, publishes and unrelated calls pass through unchanged.
func WithClientPolicy(service, endpoint string, policy client.Wrapper) Option {
	return WithClientWrappers(func(next client.Client) client.Client {
		return &policyClient{Client: next, guarded: policy(next), service: service, endpoint: endpoint}
	})
}

type policyClient struct {
	client.Client
	guarded           client.Client
	service, endpoint string
}

func (c *policyClient) Call(ctx context.Context, req client.Request, rsp interface{}, opts ...client.CallOption) error {
	if req.Service() == c.service && req.Endpoint() == c.endpoint {
		return c.guarded.Call(ctx, req, rsp, opts...)
	}
	return c.Client.Call(ctx, req, rsp, opts...)
}
