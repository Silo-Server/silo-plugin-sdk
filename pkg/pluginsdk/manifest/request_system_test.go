package manifest_test

import (
	"strings"
	"testing"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"

	publicmanifest "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/manifest"
)

func TestLoadRequestSystem(t *testing.T) {
	manifest, err := publicmanifest.Load([]byte(`{
	  "plugin_id":"silo.requests", "version":"1.0.0", "silo_api_version":"v1",
	  "capabilities":[{"type":"request_system.v1", "id":"requests", "request_system":{"revision":1}}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := manifest.GetCapabilities()[0].GetRequestSystem().GetRevision(); got != 1 {
		t.Fatalf("revision = %d, want 1", got)
	}
}

func TestValidateRequestSystem(t *testing.T) {
	system := func(kind, id string, descriptor *pluginv1.RequestSystemDescriptor) *pluginv1.CapabilityDescriptor {
		return &pluginv1.CapabilityDescriptor{Type: kind, Id: id, RequestSystem: descriptor}
	}
	current := &pluginv1.RequestSystemDescriptor{Revision: 1}
	for _, tc := range []struct {
		name         string
		capabilities []*pluginv1.CapabilityDescriptor
		wantErr      string
	}{
		{name: "newer revision", capabilities: []*pluginv1.CapabilityDescriptor{
			system("request_system.v1", "requests", &pluginv1.RequestSystemDescriptor{Revision: 7})}},
		{name: "no descriptor", capabilities: []*pluginv1.CapabilityDescriptor{
			system("request_system.v1", "requests", nil)}, wantErr: "descriptor is required"},
		{name: "revision zero", capabilities: []*pluginv1.CapabilityDescriptor{
			system("request_system.v1", "requests", &pluginv1.RequestSystemDescriptor{})}, wantErr: "at least 1"},
		// Former IDs were opaque. Only the new capability's ID has to be a slug.
		{name: "import without a live router", capabilities: []*pluginv1.CapabilityDescriptor{
			system("request_system.v1", "requests", &pluginv1.RequestSystemDescriptor{Revision: 1, ImportFromRouter: "Legacy.Router"})}},
		{name: "unsafe id", capabilities: []*pluginv1.CapabilityDescriptor{
			system("request_system.v1", "My Requests", current)}, wantErr: "slug"},
		{name: "descriptor on another type", capabilities: []*pluginv1.CapabilityDescriptor{
			system("http_routes.v1", "http", current)}, wantErr: "request_system descriptor requires type"},
		{name: "two request systems", capabilities: []*pluginv1.CapabilityDescriptor{
			system("request_system.v1", "one", current), system("request_system.v1", "two", current)}, wantErr: "only one"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := publicmanifest.Validate(&pluginv1.PluginManifest{
				PluginId: "silo.requests", Version: "1.0.0", SiloApiVersion: "v1",
				Capabilities: tc.capabilities,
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
