package runtime

import (
	"testing"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestFulfillmentRegistration(t *testing.T) {
	m := &pluginv1.PluginManifest{Capabilities: []*pluginv1.CapabilityDescriptor{
		{Type: "request_router.v1", Id: "legacy"},
		{Type: "request_router.v1", Id: "manual", RequestRouter: &pluginv1.RequestRouterDescriptor{Fulfillment: &pluginv1.RequestFulfillmentDescriptor{Revision: 1}}},
	}}
	servers := CapabilityServers{RequestRouter: pluginv1.UnimplementedRequestRouterServer{}}
	option := WithRequestFulfillment(pluginv1.UnimplementedRequestFulfillmentServer{})
	for _, opt := range []ServeManifestOption{nil, WithRequestFulfillment((*pluginv1.UnimplementedRequestFulfillmentServer)(nil))} {
		if _, err := manifestServeConfig(m, servers, opt); err == nil {
			t.Fatal("missing fulfillment implementation")
		}
	}
	if _, err := manifestServeConfig(&pluginv1.PluginManifest{}, servers, option); err == nil {
		t.Fatal("undeclared service")
	}
	cfg, err := manifestServeConfig(m, servers, option)
	if err != nil {
		t.Fatal(err)
	}
	c := serveConfigClient(t, cfg).RequestFulfillment()
	ctx := t.Context()
	_, err = c.DescribeConnection(ctx, &pluginv1.DescribeConnectionRequest{CapabilityId: "legacy"})
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("DescribeConnection: %v", err)
	}
	_, err = c.ValidateDestination(ctx, &pluginv1.ValidateDestinationRequest{CapabilityId: "legacy"})
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("ValidateDestination: %v", err)
	}
	_, err = c.Plan(ctx, &pluginv1.PlanRequest{CapabilityId: "legacy"})
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("Plan: %v", err)
	}
	_, err = c.Submit(ctx, &pluginv1.SubmitRequest{CapabilityId: "legacy"})
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("Submit: %v", err)
	}
	_, err = c.GetStatus(ctx, &pluginv1.GetStatusRequest{CapabilityId: "legacy"})
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("GetStatus: %v", err)
	}
}
