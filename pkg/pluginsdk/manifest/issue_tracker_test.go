package manifest_test

import (
	"strings"
	"testing"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"

	publicmanifest "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/manifest"
)

func TestLoadIssueTracker(t *testing.T) {
	manifest, err := publicmanifest.Load([]byte(`{
	  "plugin_id":"silo.tracker", "version":"1.0.0", "silo_api_version":"v1",
	  "capabilities":[{"type":"issue_tracker.v1", "id":"tracker", "issue_tracker":{"api_key_optional":true}}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if !manifest.GetCapabilities()[0].GetIssueTracker().GetApiKeyOptional() {
		t.Fatalf("issue tracker descriptor = %v", manifest.GetCapabilities()[0].GetIssueTracker())
	}
}

func TestValidateIssueTracker(t *testing.T) {
	for _, tc := range []struct {
		name       string
		capability *pluginv1.CapabilityDescriptor
		wantErr    string
	}{
		{name: "no descriptor", capability: &pluginv1.CapabilityDescriptor{Type: "issue_tracker.v1", Id: "tracker"}},
		{name: "unsafe id", capability: &pluginv1.CapabilityDescriptor{Type: "issue_tracker.v1", Id: "My Tracker"}, wantErr: "slug"},
		{name: "descriptor on another type", capability: &pluginv1.CapabilityDescriptor{Type: "request_router.v1", Id: "seerr",
			IssueTracker: &pluginv1.IssueTrackerDescriptor{}}, wantErr: "issue_tracker descriptor requires type"},
		{name: "known categories", capability: &pluginv1.CapabilityDescriptor{Type: "issue_tracker.v1", Id: "tracker",
			IssueTracker: &pluginv1.IssueTrackerDescriptor{Categories: []string{"video", "audio"}}}},
		{name: "unknown category", capability: &pluginv1.CapabilityDescriptor{Type: "issue_tracker.v1", Id: "tracker",
			IssueTracker: &pluginv1.IssueTrackerDescriptor{Categories: []string{"subtitle"}}}, wantErr: "unknown issue category"},
		{name: "duplicate category", capability: &pluginv1.CapabilityDescriptor{Type: "issue_tracker.v1", Id: "tracker",
			IssueTracker: &pluginv1.IssueTrackerDescriptor{Categories: []string{"audio", "audio"}}}, wantErr: "duplicate issue category"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := publicmanifest.Validate(&pluginv1.PluginManifest{
				PluginId: "silo.tracker", Version: "1.0.0", SiloApiVersion: "v1",
				Capabilities: []*pluginv1.CapabilityDescriptor{tc.capability},
			})
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Validate = %v, want an error containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestValidateIssueTrackerRefusesDuplicateIDs(t *testing.T) {
	tracker := &pluginv1.CapabilityDescriptor{Type: "issue_tracker.v1", Id: "tracker"}
	err := publicmanifest.Validate(&pluginv1.PluginManifest{
		PluginId: "silo.tracker", Version: "1.0.0", SiloApiVersion: "v1",
		Capabilities: []*pluginv1.CapabilityDescriptor{tracker, tracker},
	})
	if err == nil || !strings.Contains(err.Error(), "duplicate issue tracker capability id") {
		t.Fatalf("Validate() = %v, want a duplicate id error", err)
	}
}
