package main

import (
	"os/exec"
	"path/filepath"
	"testing"

	v1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/fulfillment"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/fulfillment/fulfillmenttest"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/runtime"
	"github.com/hashicorp/go-plugin"
	"google.golang.org/protobuf/proto"
)

func TestPluginProcess(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "example")
	if out, err := exec.Command("go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	p := plugin.NewClient(&plugin.ClientConfig{HandshakeConfig: runtime.HandshakeConfig(), Plugins: runtime.DefaultPluginSet(runtime.CapabilityServers{}), Cmd: exec.Command(binary), AllowedProtocols: []plugin.Protocol{plugin.ProtocolGRPC}})
	t.Cleanup(p.Kill)
	rpc, err := p.Client()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := rpc.Dispense(runtime.PluginSetName)
	if err != nil {
		t.Fatal(err)
	}
	client := raw.(*runtime.Client)
	ctx := t.Context()
	manifest, err := client.Runtime().GetManifest(ctx, &v1.GetManifestRequest{})
	if err != nil || len(manifest.GetManifest().GetCapabilities()) != 2 {
		t.Fatalf("manifest: %v, %v", manifest, err)
	}
	c := client.RequestFulfillment()
	for _, cap := range manifest.GetManifest().GetCapabilities() {
		descriptor := cap.GetRequestRouter().GetFulfillment()
		if !fulfillment.SupportsResults(descriptor) {
			t.Fatal("missing fulfillment declaration")
		}
		conn := &v1.RouterConnection{Id: "films"}
		legacy := client.RequestRouter()
		if validation, err := legacy.Validate(ctx, &v1.ValidateRequest{CapabilityId: cap.Id, Connection: conn}); err != nil || validation.GetFormError() != "" || len(validation.GetFieldErrors()) != 0 {
			t.Fatalf("validate: %v %v", validation, err)
		}
		if test, err := legacy.TestConnection(ctx, &v1.TestConnectionRequest{CapabilityId: cap.Id, Connection: conn}); err != nil || !test.GetOk() {
			t.Fatalf("test connection: %v %v", test, err)
		}
		if _, err := legacy.ListConfigOptions(ctx, &v1.ListConfigOptionsRequest{CapabilityId: cap.Id, Connection: conn}); err != nil {
			t.Fatal(err)
		}
		t.Run(cap.Id+"/legacy", func(t *testing.T) {
			checkDesk(t, c, cap.Id, conn, nil)
		})
		t.Run(cap.Id+"/results", func(t *testing.T) {
			host := &v1.FulfillmentHost{}
			if cap.Id == "languages" {
				host.Evidence = []string{fulfillment.EvidenceHeight, fulfillment.EvidenceAudioLanguage}
			}
			checkDesk(t, c, cap.Id, conn, host)
		})
	}
}

func checkDesk(t *testing.T, c v1.RequestFulfillmentClient, capability string, conn *v1.RouterConnection, host *v1.FulfillmentHost) {
	ctx := t.Context()
	d, err := c.DescribeConnection(ctx, &v1.DescribeConnectionRequest{CapabilityId: capability, Connection: conn, Host: host})
	if err != nil {
		t.Fatal(err)
	}
	if err := fulfillment.ValidateDescriptionForHost(host, d); err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"manual": 1, "languages": 2}[capability]
	if len(d.Variants) != want {
		t.Fatalf("unexpected offers: %v", d.Variants)
	}
	if host == nil && capability == "languages" {
		// Original revision 1 can express both height and audio language.
		for _, v := range d.Variants {
			lang := map[string]string{"original": "ja", "dub": "fr"}[v.Id]
			if lang == "" || v.Attributes.GetHeight() != 1080 || v.Attributes.GetAudioLanguage() != lang {
				t.Fatalf("legacy language offer lost its requirements: %v", v)
			}
		}
	}
	req := &v1.PlanRequest{
		CapabilityId: capability, Host: host, RequestId: "request",
		Request:     &v1.RequestDescriptor{MediaType: "movie", Title: "Test"},
		Connections: []*v1.RouterConnection{conn},
	}
	for _, v := range d.Variants {
		a := &v1.FulfillmentAction{Id: v.Id, ConnectionId: conn.Id, VariantId: v.Id, Required: true}
		if host != nil {
			if !v.Requestable || v.ResultId == "" {
				t.Fatalf("missing selection: %v", v)
			}
			if err := fulfillment.BindAction(a, v); err != nil {
				t.Fatal(err)
			}
		}
		check, err := c.ValidateDestination(ctx, &v1.ValidateDestinationRequest{CapabilityId: capability, Connection: conn, Action: a, MediaType: "movie", Host: host})
		if err != nil || len(check.GetFieldErrors()) != 0 {
			t.Fatalf("destination: %v %v", check, err)
		}
		req.Actions = append(req.Actions, a)
	}
	plan := fulfillmenttest.CheckPlan(t, c, req)
	if len(plan.Jobs) != want {
		t.Fatalf("jobs: %v", plan)
	}
	var ops []*v1.FulfillmentOperation
	for _, job := range plan.Jobs {
		if (want == 1 && job.Attributes != nil) || (want == 2 && job.GetAttributes().GetHeight() != 1080) {
			t.Fatalf("wrong attributes: %v", job)
		}
		op := &v1.FulfillmentOperation{TargetId: job.Key, OperationKey: "op-" + job.Key, Job: job}
		if host != nil {
			op.OperationKey = "bound-" + job.Key
			if job.Recovery == nil || fulfillment.ReplaySafe(op) {
				t.Fatalf("unexpected recovery policy: %v", job.Recovery)
			}
		}
		ops = append(ops, op)
	}
	submit := &v1.SubmitRequest{CapabilityId: capability, Operations: ops}
	if host != nil {
		submit.Host, submit.Request, submit.Connections = host, req.Request, req.Connections
		submit.RequestId, submit.PlanRevision = req.RequestId, 1
	}
	lookup := &v1.GetStatusRequest{CapabilityId: capability, Operations: ops, RequestId: submit.RequestId, Request: submit.Request}
	if host != nil && capability == "languages" {
		// Pick only the dub, even though the original is the default at the same height.
		req.Actions = req.Actions[1:]
		dub := fulfillmenttest.CheckPlan(t, c, req)
		if len(dub.Jobs) != 1 || dub.Jobs[0].ResultId == plan.Jobs[0].ResultId || dub.Jobs[0].Attributes.GetAudioLanguage() != "fr" {
			t.Fatalf("dub selection: %v", dub)
		}

		// A host that loses audio evidence cannot plan or send either order.
		req.Host = &v1.FulfillmentHost{Evidence: []string{fulfillment.EvidenceHeight}}
		if _, err := c.Plan(ctx, req); err == nil {
			t.Fatal("planned a dub without audio evidence")
		}
		submit.Host = req.Host
		if _, err := c.Submit(ctx, submit); err == nil {
			t.Fatal("submitted orders without audio evidence")
		}
		if got, err := c.GetStatus(ctx, lookup); err != nil || len(got.GetResults()) != 0 {
			t.Fatalf("failed submission left orders: %v %v", got, err)
		}
		submit.Host = host
	}
	sent, err := c.Submit(ctx, submit)
	if err != nil || len(sent.GetResults()) != want {
		t.Fatalf("submit: %v %v", sent, err)
	}
	if err := fulfillment.ValidateSubmitResults(ops, sent); err != nil {
		t.Fatal(err)
	}
	if host != nil && capability == "languages" {
		// A new ticket followed by a reused key for the wrong language must
		// leave the entire batch unwritten and both original tickets intact.
		conflict := proto.CloneOf(submit)
		first, second := conflict.Operations[0], conflict.Operations[1]
		first.Job, second.Job = second.Job, first.Job
		first.TargetId, first.OperationKey = "new", "new-key"
		if _, err := c.Submit(ctx, conflict); err == nil {
			t.Fatal("accepted a different job under an existing operation key")
		}
		mismatch := proto.CloneOf(lookup)
		mismatch.Operations = conflict.Operations
		if got, err := c.GetStatus(ctx, mismatch); err != nil || len(got.GetResults()) != 0 {
			t.Fatalf("conflicting submission recovered an unrelated ticket: %v %v", got, err)
		}
	}
	observed, err := c.GetStatus(ctx, lookup)
	if err != nil || len(observed.GetResults()) != want {
		t.Fatalf("status: %v %v", observed, err)
	}
	if err := fulfillment.ValidateResults(ops, observed.Results); err != nil {
		t.Fatal(err)
	}
	for i, res := range observed.Results {
		if res.ExternalId == "" || res.ExternalId != sent.Results[i].ExternalId {
			t.Fatal("recovery lost synthetic order")
		}
	}
	if host != nil {
		lookup.Operations = ops[:1]
		lookup.Operations[0].Job.Recovery.OwnerBinding = []byte("another-desk")
		stale, err := c.GetStatus(ctx, lookup)
		if err != nil || len(stale.GetResults()) != 0 {
			t.Fatalf("owner changed: %v %v", stale, err)
		}
	}
}
