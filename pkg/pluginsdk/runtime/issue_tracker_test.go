package runtime

import (
	"context"
	"strings"
	"testing"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/capability"
)

type issueTracker struct {
	pluginv1.UnimplementedIssueTrackerServer
}

func (issueTracker) CreateIssue(_ context.Context, req *pluginv1.CreateTrackerIssueRequest) (*pluginv1.CreateTrackerIssueResponse, error) {
	return &pluginv1.CreateTrackerIssueResponse{Outcome: "created", ExternalId: "x-" + req.GetIssue().GetSiloIssueId(), Status: "open"}, nil
}

func issueTrackerManifest() *pluginv1.PluginManifest {
	return &pluginv1.PluginManifest{
		PluginId:     "silo.test",
		Capabilities: []*pluginv1.CapabilityDescriptor{{Type: capability.IssueTracker, Id: "tracker"}},
	}
}

func TestManifestServeConfigServesIssueTracker(t *testing.T) {
	cfg, err := manifestServeConfig(issueTrackerManifest(), CapabilityServers{}, WithIssueTracker(issueTracker{}))
	if err != nil {
		t.Fatalf("manifestServeConfig = %v", err)
	}
	resp, err := serveConfigClient(t, cfg).IssueTracker().CreateIssue(context.Background(),
		&pluginv1.CreateTrackerIssueRequest{Issue: &pluginv1.TrackerIssue{SiloIssueId: "42"}})
	if err != nil || resp.GetExternalId() != "x-42" {
		t.Fatalf("CreateIssue = %v, %v", resp, err)
	}
}

func TestManifestServeConfigRejectsIssueTrackerWithoutServer(t *testing.T) {
	for name, option := range map[string]ServeManifestOption{
		"no option": nil,
		"typed nil": WithIssueTracker((*issueTracker)(nil)),
	} {
		_, err := manifestServeConfig(issueTrackerManifest(), CapabilityServers{}, option)
		if err == nil || !strings.Contains(err.Error(), "WithIssueTracker") {
			t.Errorf("%s: manifestServeConfig = %v, want an error naming WithIssueTracker", name, err)
		}
	}
}
