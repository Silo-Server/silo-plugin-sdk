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
		if cap.GetRequestRouter().GetFulfillment().GetRevision() != 1 {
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
		d, err := c.DescribeConnection(ctx, &v1.DescribeConnectionRequest{CapabilityId: cap.Id, Connection: conn})
		if err != nil {
			t.Fatal(err)
		}
		if err := fulfillment.ValidateDescription(d); err != nil {
			t.Fatal(err)
		}
		req := &v1.PlanRequest{CapabilityId: cap.Id, Request: &v1.RequestDescriptor{MediaType: "movie", Title: "Test"}, Connections: []*v1.RouterConnection{conn}}
		for _, v := range d.Variants {
			a := &v1.FulfillmentAction{Id: v.Id, ConnectionId: "films", VariantId: v.Id, Required: true}
			if _, err := c.ValidateDestination(ctx, &v1.ValidateDestinationRequest{CapabilityId: cap.Id, Connection: conn, Action: a}); err != nil {
				t.Fatal(err)
			}
			req.Actions = append(req.Actions, a)
		}
		plan := fulfillmenttest.CheckPlan(t, c, req)
		want := map[string]int{"manual": 1, "languages": 2}[cap.Id]
		if len(plan.Jobs) != want {
			t.Fatalf("%s: %v", cap.Id, plan)
		}
		var ops []*v1.FulfillmentOperation
		for _, job := range plan.Jobs {
			if (want == 1 && job.Attributes != nil) || (want == 2 && job.GetAttributes().GetHeight() != 1080) {
				t.Fatalf("wrong attributes: %v", job)
			}
			ops = append(ops, &v1.FulfillmentOperation{TargetId: job.Key, OperationKey: "op-" + job.Key, Job: job})
		}
		sent, err := c.Submit(ctx, &v1.SubmitRequest{CapabilityId: cap.Id, Operations: ops})
		if err != nil || len(sent.GetResults()) != want {
			t.Fatalf("submit: %v %v", sent, err)
		}
		observed, err := c.GetStatus(ctx, &v1.GetStatusRequest{CapabilityId: cap.Id, Operations: ops})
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
	}
}
