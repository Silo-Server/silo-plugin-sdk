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

func TestResultNegotiationSurvivesEveryCall(t *testing.T) {
	m := &pluginv1.PluginManifest{Capabilities: []*pluginv1.CapabilityDescriptor{
		{Type: "request_router.v1", Id: "desk", RequestRouter: &pluginv1.RequestRouterDescriptor{Fulfillment: &pluginv1.RequestFulfillmentDescriptor{Revision: 1, Features: []string{"results.v1"}}}},
	}}
	servers := CapabilityServers{RequestRouter: pluginv1.UnimplementedRequestRouterServer{}}
	cfg, err := manifestServeConfig(m, servers, WithRequestFulfillment(pluginv1.UnimplementedRequestFulfillmentServer{}))
	if err != nil {
		t.Fatal(err)
	}
	c := serveConfigClient(t, cfg).RequestFulfillment()
	ctx := t.Context()
	a := &pluginv1.FulfillmentAction{Id: "a", VariantId: "v", ResultId: "dub", Attributes: &pluginv1.FulfillmentAttributes{AudioLanguage: "fr"}}
	for _, host := range []*pluginv1.FulfillmentHost{nil, {}} {
		// Missing negotiation or missing audio support must stop before invoking the provider.
		_, descErr := c.DescribeConnection(ctx, &pluginv1.DescribeConnectionRequest{CapabilityId: "desk", Action: a, Host: host})
		_, validateErr := c.ValidateDestination(ctx, &pluginv1.ValidateDestinationRequest{CapabilityId: "desk", Action: a, Host: host})
		_, planErr := c.Plan(ctx, &pluginv1.PlanRequest{CapabilityId: "desk", Actions: []*pluginv1.FulfillmentAction{a}, Host: host})
		for _, callErr := range []error{descErr, validateErr, planErr} {
			if status.Code(callErr) != codes.InvalidArgument {
				t.Errorf("unsupported action reached provider: %v", callErr)
			}
		}
	}
	// An older caller can forward a requirement it could not decode.
	attrs := new(pluginv1.FulfillmentAttributes)
	attrs.ProtoReflect().SetUnknown([]byte{0x78, 1})
	job := &pluginv1.FulfillmentJob{Attributes: attrs}
	_, err = c.Submit(ctx, &pluginv1.SubmitRequest{CapabilityId: "desk", Operations: []*pluginv1.FulfillmentOperation{{Job: job}}})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("unknown requirement reached provider: %v", err)
	}
}
