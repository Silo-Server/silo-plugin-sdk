package runtime

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/go-plugin"
	"google.golang.org/grpc"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/capability"
)

// requestSystem answers Act by committing a record to the host, the way a real
// plugin does.
type requestSystem struct {
	pluginv1.UnimplementedRequestSystemServer
}

func (requestSystem) Act(ctx context.Context, req *pluginv1.RequestActionRequest) (*pluginv1.RequestActionResponse, error) {
	records, _, err := Host().RequestSystem().Commit(ctx, []*pluginv1.RequestRecordWrite{{
		Write: &pluginv1.RequestRecordWrite_Create{Create: &pluginv1.RequestRecord{Title: req.GetTitle()}},
	}}, req.GetActToken())
	if err != nil {
		return nil, err
	}
	return &pluginv1.RequestActionResponse{Result: &pluginv1.RequestActionResponse_Done{
		Done: &pluginv1.RequestDone{RecordIds: []string{records[0].GetId()}},
	}}, nil
}

type requestRecords struct {
	pluginv1.UnimplementedRequestSystemHostServer
}

func (requestRecords) CommitRequestRecords(_ context.Context, req *pluginv1.CommitRequestRecordsRequest) (*pluginv1.CommitRequestRecordsResponse, error) {
	return &pluginv1.CommitRequestRecordsResponse{Records: []*pluginv1.RequestRecord{{
		Id: req.GetActToken() + "/" + req.GetWrites()[0].GetCreate().GetTitle().GetName(),
	}}}, nil
}

func requestSystemManifest() *pluginv1.PluginManifest {
	return &pluginv1.PluginManifest{
		PluginId: "silo.test",
		Capabilities: []*pluginv1.CapabilityDescriptor{{
			Type: capability.RequestSystem, Id: "requests",
			RequestSystem: &pluginv1.RequestSystemDescriptor{Revision: 1},
		}},
	}
}

// The host calls Act on the plugin, and the plugin commits back over the
// broker connection the host bound.
func TestRequestSystemRoundTrip(t *testing.T) {
	cfg, err := manifestServeConfig(requestSystemManifest(), CapabilityServers{}, WithRequestSystem(requestSystem{}))
	if err != nil {
		t.Fatalf("manifestServeConfig = %v", err)
	}
	rpc, _ := plugin.TestPluginGRPCConn(t, false, cfg.Plugins)
	// Closing the client shuts the server down; calling server.Stop as well
	// races inside go-plugin.
	t.Cleanup(func() {
		_ = rpc.Close()
		pluginHost.setBroker(nil)
	})
	dispensed, err := rpc.Dispense(PluginSetName)
	if err != nil {
		t.Fatalf("Dispense = %v", err)
	}
	client := dispensed.(*Client)

	const brokerID = 7
	go client.Broker().AcceptAndServe(brokerID, func(opts []grpc.ServerOption) *grpc.Server {
		host := grpc.NewServer(opts...)
		pluginv1.RegisterRequestSystemHostServer(host, requestRecords{})
		return host
	})
	ctx := context.Background()
	if _, err := client.Runtime().BindHostBroker(ctx, &pluginv1.BindHostBrokerRequest{BrokerId: brokerID}); err != nil {
		t.Fatalf("BindHostBroker = %v", err)
	}
	resp, err := client.RequestSystem().Act(ctx, &pluginv1.RequestActionRequest{
		Title: &pluginv1.RequestTitle{Name: "Film"}, IdempotencyKey: "key", ActToken: "token",
	})
	if err != nil {
		t.Fatalf("Act = %v", err)
	}
	if ids := resp.GetDone().GetRecordIds(); len(ids) != 1 || ids[0] != "token/Film" {
		t.Fatalf("record ids = %v, want [token/Film]", ids)
	}
}

func TestManifestServeConfigRejectsMismatchedRequestSystem(t *testing.T) {
	without := &pluginv1.PluginManifest{PluginId: "silo.test"}
	for name, tc := range map[string]struct {
		manifest *pluginv1.PluginManifest
		option   ServeManifestOption
		want     string
	}{
		"capability, no server":    {requestSystemManifest(), nil, "WithRequestSystem"},
		"capability, typed nil":    {requestSystemManifest(), WithRequestSystem((*requestSystem)(nil)), "WithRequestSystem"},
		"server, no capability":    {without, WithRequestSystem(requestSystem{}), "declares no request_system.v1"},
		"typed nil, no capability": {without, WithRequestSystem((*requestSystem)(nil)), ""},
	} {
		_, err := manifestServeConfig(tc.manifest, CapabilityServers{}, tc.option)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: manifestServeConfig = %v, want %q", name, err, tc.want)
		}
	}
}

type requestRules struct {
	pluginv1.UnimplementedRequestRulesServer
}

func (requestRules) DescribeRules(_ context.Context, req *pluginv1.DescribeRequestRulesRequest) (*pluginv1.DescribeRequestRulesResponse, error) {
	return &pluginv1.DescribeRequestRulesResponse{Rules: []*pluginv1.RequestRuleSummary{{Summary: req.GetRules()[0].GetName()}}}, nil
}

func TestRequestRulesNeedTheirDeclaration(t *testing.T) {
	declared := requestSystemManifest()
	declared.GetCapabilities()[0].GetRequestSystem().SupportsRules = true
	system := WithRequestSystem(requestSystem{})

	cfg, err := manifestServeConfig(declared, CapabilityServers{}, system, WithRequestRules(requestRules{}))
	if err != nil {
		t.Fatal(err)
	}
	got, err := serveConfigClient(t, cfg).RequestRules().DescribeRules(t.Context(),
		&pluginv1.DescribeRequestRulesRequest{Rules: []*pluginv1.RequestRule{{Name: "Anime"}}})
	if err != nil || got.GetRules()[0].GetSummary() != "Anime" {
		t.Fatalf("DescribeRules = %v, %v", got, err)
	}

	for name, options := range map[string][]ServeManifestOption{
		"no server":        {system},
		"typed nil server": {system, WithRequestRules((*requestRules)(nil))},
	} {
		if _, err := manifestServeConfig(declared, CapabilityServers{}, options...); err == nil || !strings.Contains(err.Error(), "WithRequestRules") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := manifestServeConfig(requestSystemManifest(), CapabilityServers{}, system, WithRequestRules(requestRules{})); err == nil || !strings.Contains(err.Error(), "supports_rules") {
		t.Errorf("a server without the declaration: %v", err)
	}
}

type requestImport struct {
	pluginv1.UnimplementedRequestImportServer
}

func (requestImport) PlanImport(_ context.Context, req *pluginv1.PlanRequestImportRequest) (*pluginv1.PlanRequestImportResponse, error) {
	return &pluginv1.PlanRequestImportResponse{Connections: []*pluginv1.ImportedConnection{{
		ConnectionId: req.GetConnections()[0].GetId(), Key: "main",
	}}}, nil
}

func TestRequestImport(t *testing.T) {
	m := requestSystemManifest()
	system := WithRequestSystem(requestSystem{})
	importer := WithRequestImport(requestImport{})
	if _, err := manifestServeConfig(m, CapabilityServers{}, system, importer); err == nil {
		t.Fatal("accepted an undeclared import service")
	}
	m.Capabilities[0].RequestSystem.ImportFromRouter = "old"
	m.Capabilities = append(m.Capabilities, &pluginv1.CapabilityDescriptor{Type: capability.RequestRouter, Id: "old"})
	servers := CapabilityServers{RequestRouter: &pluginv1.UnimplementedRequestRouterServer{}}
	if _, err := manifestServeConfig(m, servers, system); err == nil {
		t.Fatal("accepted a missing import service")
	}
	cfg, err := manifestServeConfig(m, servers, system, importer)
	if err != nil {
		t.Fatal(err)
	}
	got, err := serveConfigClient(t, cfg).RequestImport().PlanImport(t.Context(), &pluginv1.PlanRequestImportRequest{Connections: []*pluginv1.ImportConnection{{Id: "source"}}})
	if err != nil || len(got.GetConnections()) != 1 || got.GetConnections()[0].GetConnectionId() != "source" {
		t.Fatalf("PlanImport = %v, %v", got, err)
	}
}
