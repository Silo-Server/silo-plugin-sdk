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

// trackerMessages answers PostMessage with the message it was sent, so a test
// can tell the request reached it.
type trackerMessages struct {
	pluginv1.UnimplementedIssueTrackerMessagesServer
}

func (trackerMessages) PostMessage(_ context.Context, req *pluginv1.PostTrackerMessageRequest) (*pluginv1.PostTrackerMessageResponse, error) {
	return &pluginv1.PostTrackerMessageResponse{Outcome: "posted", ExternalMessageId: "m-" + req.GetMessage().GetSiloMessageId()}, nil
}

func relayingTrackerManifest(relays bool) *pluginv1.PluginManifest {
	m := issueTrackerManifest()
	m.Capabilities[0].IssueTracker = &pluginv1.IssueTrackerDescriptor{RelaysMessages: relays}
	return m
}

func TestManifestServeConfigServesIssueTrackerMessages(t *testing.T) {
	cfg, err := manifestServeConfig(relayingTrackerManifest(true), CapabilityServers{},
		WithIssueTracker(issueTracker{}), WithIssueTrackerMessages(trackerMessages{}))
	if err != nil {
		t.Fatalf("manifestServeConfig = %v", err)
	}
	resp, err := serveConfigClient(t, cfg).IssueTrackerMessages().PostMessage(context.Background(),
		&pluginv1.PostTrackerMessageRequest{Message: &pluginv1.TrackerMessage{SiloMessageId: "7"}})
	if err != nil || resp.GetExternalMessageId() != "m-7" {
		t.Fatalf("PostMessage = %v, %v", resp, err)
	}
}

// Hosts call the service only for a capability that sets relays_messages: the
// flag without a server would fail every relayed comment, and a server
// without the flag is never called.
func TestManifestServeConfigRejectsMismatchedIssueTrackerMessages(t *testing.T) {
	for name, tc := range map[string]struct {
		relays bool
		option ServeManifestOption
		want   string
	}{
		"flag, no server": {true, nil, "WithIssueTrackerMessages"},
		"flag, typed nil": {true, WithIssueTrackerMessages((*trackerMessages)(nil)), "WithIssueTrackerMessages"},
		"server, no flag": {false, WithIssueTrackerMessages(trackerMessages{}), "relays_messages"},
	} {
		_, err := manifestServeConfig(relayingTrackerManifest(tc.relays), CapabilityServers{}, WithIssueTracker(issueTracker{}), tc.option)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: manifestServeConfig = %v, want an error naming %s", name, err, tc.want)
		}
	}
	if _, err := manifestServeConfig(relayingTrackerManifest(false), CapabilityServers{}, WithIssueTracker(issueTracker{})); err != nil {
		t.Fatalf("manifestServeConfig without the flag or a server = %v, want nil", err)
	}
}
