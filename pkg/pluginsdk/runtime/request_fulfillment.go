package runtime

import (
	"context"
	"fmt"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/capability"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// WithRequestFulfillment registers the companion for all request routers
// whose manifest declares fulfillment. Keep the legacy RequestRouter server
// registered separately for hosts that predate planning.
func WithRequestFulfillment(server pluginv1.RequestFulfillmentServer) ServeManifestOption {
	return func(opts *serveManifestOptions) { opts.requestFulfillment = server }
}

// RequestFulfillment returns the planned-order client. Only use this for
// capabilities advertising a supported fulfillment revision.
func (c *Client) RequestFulfillment() pluginv1.RequestFulfillmentClient {
	return pluginv1.NewRequestFulfillmentClient(c.conn)
}

func bindFulfillment(m *pluginv1.PluginManifest, server pluginv1.RequestFulfillmentServer) (pluginv1.RequestFulfillmentServer, error) {
	ids := make(map[string]bool)
	for _, c := range m.GetCapabilities() {
		if c.GetType() == capability.RequestRouter && c.GetRequestRouter().GetFulfillment() != nil {
			ids[c.GetId()] = true
		}
	}
	if isNilServer(server) {
		if len(ids) > 0 {
			return nil, fmt.Errorf("request_router fulfillment requires runtime.WithRequestFulfillment")
		}
		return nil, nil
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("runtime.WithRequestFulfillment requires a request_router fulfillment declaration")
	}
	return &boundFulfillment{ids: ids, server: server}, nil
}

type boundFulfillment struct {
	ids    map[string]bool
	server pluginv1.RequestFulfillmentServer
}

func (s *boundFulfillment) DescribeConnection(ctx context.Context, req *pluginv1.DescribeConnectionRequest) (*pluginv1.DescribeConnectionResponse, error) {
	if !s.ids[req.GetCapabilityId()] {
		return nil, status.Error(codes.InvalidArgument, "capability does not declare request fulfillment")
	}
	return s.server.DescribeConnection(ctx, req)
}

func (s *boundFulfillment) ValidateDestination(ctx context.Context, req *pluginv1.ValidateDestinationRequest) (*pluginv1.ValidateDestinationResponse, error) {
	if !s.ids[req.GetCapabilityId()] {
		return nil, status.Error(codes.InvalidArgument, "capability does not declare request fulfillment")
	}
	return s.server.ValidateDestination(ctx, req)
}

func (s *boundFulfillment) Plan(ctx context.Context, req *pluginv1.PlanRequest) (*pluginv1.PlanResponse, error) {
	if !s.ids[req.GetCapabilityId()] {
		return nil, status.Error(codes.InvalidArgument, "capability does not declare request fulfillment")
	}
	return s.server.Plan(ctx, req)
}

func (s *boundFulfillment) Submit(ctx context.Context, req *pluginv1.SubmitRequest) (*pluginv1.SubmitResponse, error) {
	if !s.ids[req.GetCapabilityId()] {
		return nil, status.Error(codes.InvalidArgument, "capability does not declare request fulfillment")
	}
	return s.server.Submit(ctx, req)
}

func (s *boundFulfillment) GetStatus(ctx context.Context, req *pluginv1.GetStatusRequest) (*pluginv1.GetStatusResponse, error) {
	if !s.ids[req.GetCapabilityId()] {
		return nil, status.Error(codes.InvalidArgument, "capability does not declare request fulfillment")
	}
	return s.server.GetStatus(ctx, req)
}
