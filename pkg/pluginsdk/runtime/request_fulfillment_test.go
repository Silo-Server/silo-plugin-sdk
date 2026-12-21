package runtime

import (
	"context"
	"testing"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/fulfillment"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type mixedReplyProvider struct {
	pluginv1.UnimplementedRequestFulfillmentServer
	reply *pluginv1.SubmitResponse
}

func (p mixedReplyProvider) Submit(_ context.Context, req *pluginv1.SubmitRequest) (*pluginv1.SubmitResponse, error) {
	if req.RequestId == "conflict" {
		return &pluginv1.SubmitResponse{Results: []*pluginv1.FulfillmentResult{
			{TargetId: "b", Outcome: pluginv1.FulfillmentOutcome_FULFILLMENT_OUTCOME_RETRYABLE, NoWrite: true},
			p.reply.Results[1],
		}}, nil
	}
	return p.reply, nil
}

func TestSubmitPreservesAcceptedSiblings(t *testing.T) {
	m := &pluginv1.PluginManifest{Capabilities: []*pluginv1.CapabilityDescriptor{
		{Type: "request_router.v1", Id: "desk", RequestRouter: &pluginv1.RequestRouterDescriptor{Fulfillment: &pluginv1.RequestFulfillmentDescriptor{Revision: 1, Features: []string{fulfillment.ResultsFeature}}}},
	}}
	provider := mixedReplyProvider{reply: &pluginv1.SubmitResponse{Results: []*pluginv1.FulfillmentResult{
		{TargetId: "a", Outcome: pluginv1.FulfillmentOutcome_FULFILLMENT_OUTCOME_RETRYABLE, NoWrite: true},
		{TargetId: "b", Outcome: pluginv1.FulfillmentOutcome_FULFILLMENT_OUTCOME_ACCEPTED, ExternalId: "order", OwnerBinding: []byte("owner-b")},
	}}}
	servers := CapabilityServers{RequestRouter: pluginv1.UnimplementedRequestRouterServer{}}
	cfg, err := manifestServeConfig(m, servers, WithRequestFulfillment(provider))
	if err != nil {
		t.Fatal(err)
	}
	client := serveConfigClient(t, cfg).RequestFulfillment()
	req := &pluginv1.SubmitRequest{
		CapabilityId: "desk", RequestId: "title", PlanRevision: 1, Host: &pluginv1.FulfillmentHost{},
		Request: &pluginv1.RequestDescriptor{MediaType: "movie"}, Connections: []*pluginv1.RouterConnection{{Id: "desk"}},
	}
	for _, id := range []string{"a", "b"} {
		job := &pluginv1.FulfillmentJob{Key: id, ActionIds: []string{id}, ConnectionId: "desk", VariantId: id, ResultId: id,
			Recovery: &pluginv1.FulfillmentRecovery{OwnerBinding: []byte("owner-" + id)}}
		req.Operations = append(req.Operations, &pluginv1.FulfillmentOperation{TargetId: id, OperationKey: id, Job: job})
	}
	// The same provider reply may be reused for a newer client.
	reply, err := client.Submit(t.Context(), req)
	if err != nil || len(reply.GetResults()) != 1 || reply.Results[0].ExternalId != "order" || fulfillment.ValidateResults(req.Operations, reply.Results) != nil {
		t.Fatalf("older client lost its accepted order: %v, %v", reply, err)
	}
	req.RequestId = "conflict"
	if _, err := client.Submit(t.Context(), req); status.Code(err) != codes.DataLoss {
		t.Fatalf("filtering hid a contradictory reply: %v", err)
	}
	req.RequestId = "title"
	req.AcceptsNoWrite = true
	reply, err = client.Submit(t.Context(), req)
	if err != nil || len(reply.GetResults()) != 2 || !reply.Results[0].NoWrite || fulfillment.ValidateSubmitResults(req.Operations, reply) != nil {
		t.Fatalf("client opted into both results: %v, %v", reply, err)
	}
	req.Host, req.Operations = nil, nil
	if _, err := client.Submit(t.Context(), req); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("no_write requires negotiation: %v", err)
	}
}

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
