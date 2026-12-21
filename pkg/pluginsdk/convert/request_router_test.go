package convert_test

import (
	"testing"

	"google.golang.org/protobuf/proto"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/convert"
)

func TestRequestRouterDescriptorRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name       string
		descriptor *pluginv1.RequestRouterDescriptor
	}{
		{name: "planned", descriptor: &pluginv1.RequestRouterDescriptor{Fulfillment: &pluginv1.RequestFulfillmentDescriptor{Revision: 1, Features: []string{"results.v1"}}}},
		{name: "seasons", descriptor: &pluginv1.RequestRouterDescriptor{SupportsSeasons: true}},
		{name: "download progress", descriptor: &pluginv1.RequestRouterDescriptor{ReportsDownloadProgress: true}},
		{name: "both", descriptor: &pluginv1.RequestRouterDescriptor{SupportsSeasons: true, ReportsDownloadProgress: true}},
		{name: "optional credentials", descriptor: &pluginv1.RequestRouterDescriptor{ApiKeyOptional: true, BaseUrlOptional: true}},
		{name: "optional api key", descriptor: &pluginv1.RequestRouterDescriptor{ApiKeyOptional: true}},
		{name: "optional base url", descriptor: &pluginv1.RequestRouterDescriptor{BaseUrlOptional: true}},
		{name: "wording", descriptor: &pluginv1.RequestRouterDescriptor{Wording: &pluginv1.RequestRouterWording{
			Step:        "Processing",
			Queued:      &pluginv1.RequestStatusWording{Label: "Sent to Seerr", Detail: "Seerr takes it from here."},
			Downloading: &pluginv1.RequestStatusWording{Label: "Processing"},
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := &pluginv1.PluginManifest{Capabilities: []*pluginv1.CapabilityDescriptor{{
				Type:          "request_router.v1",
				Id:            "arr",
				RequestRouter: tc.descriptor,
			}}}
			records, err := convert.CapabilityRecordsFromManifest(manifest)
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := convert.DecodeCapability(records[0])
			if err != nil {
				t.Fatal(err)
			}
			if !proto.Equal(decoded.GetRequestRouter(), tc.descriptor) {
				t.Fatalf("decoded descriptor = %v, want %v", decoded.GetRequestRouter(), tc.descriptor)
			}
		})
	}
}

// The host stores capability metadata as JSON and other nodes read it back,
// so the flag is stored under its proto field name.
func TestCapabilityRecordStoresDownloadProgressFlag(t *testing.T) {
	manifest := &pluginv1.PluginManifest{Capabilities: []*pluginv1.CapabilityDescriptor{{
		Type:          "request_router.v1",
		Id:            "arr",
		RequestRouter: &pluginv1.RequestRouterDescriptor{ReportsDownloadProgress: true},
	}}}
	records, err := convert.CapabilityRecordsFromManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := records[0].Metadata["request_router"].(map[string]any)
	if stored["reports_download_progress"] != true {
		t.Fatalf("stored request_router = %v, want reports_download_progress true", stored)
	}
}

// Other nodes read the wording back from the stored JSON, so it is stored
// under its proto field names.
func TestCapabilityRecordStoresWording(t *testing.T) {
	manifest := &pluginv1.PluginManifest{Capabilities: []*pluginv1.CapabilityDescriptor{{
		Type: "request_router.v1",
		Id:   "seerr",
		RequestRouter: &pluginv1.RequestRouterDescriptor{Wording: &pluginv1.RequestRouterWording{
			Step:   "Processing",
			Queued: &pluginv1.RequestStatusWording{Label: "Sent to Seerr"},
		}},
	}}}
	records, err := convert.CapabilityRecordsFromManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := records[0].Metadata["request_router"].(map[string]any)
	wording, _ := stored["wording"].(map[string]any)
	queued, _ := wording["queued"].(map[string]any)
	if wording["step"] != "Processing" || queued["label"] != "Sent to Seerr" {
		t.Fatalf("stored request_router = %v, want wording step and queued label", stored)
	}
}

// Other nodes read the flags back from the stored JSON, so they are stored
// under their proto field names.
func TestCapabilityRecordStoresOptionalCredentialFlags(t *testing.T) {
	manifest := &pluginv1.PluginManifest{Capabilities: []*pluginv1.CapabilityDescriptor{{
		Type:          "request_router.v1",
		Id:            "local",
		RequestRouter: &pluginv1.RequestRouterDescriptor{ApiKeyOptional: true, BaseUrlOptional: true},
	}}}
	records, err := convert.CapabilityRecordsFromManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := records[0].Metadata["request_router"].(map[string]any)
	if stored["api_key_optional"] != true || stored["base_url_optional"] != true {
		t.Fatalf("stored request_router = %v, want api_key_optional and base_url_optional true", stored)
	}
}

// A plugin that leaves the flags unset stores the same metadata as before they
// existed, so hosts on older SDKs read it unchanged.
func TestCapabilityRecordWithoutCredentialFlagsStoresNoNewKeys(t *testing.T) {
	manifest := &pluginv1.PluginManifest{Capabilities: []*pluginv1.CapabilityDescriptor{{
		Type:          "request_router.v1",
		Id:            "arr",
		RequestRouter: &pluginv1.RequestRouterDescriptor{SupportsSeasons: true},
	}}}
	records, err := convert.CapabilityRecordsFromManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := records[0].Metadata["request_router"].(map[string]any)
	if len(stored) != 1 || stored["supports_seasons"] != true {
		t.Fatalf("stored request_router = %v, want only supports_seasons", stored)
	}
}

// Metadata stored for a request router built on an SDK without the flags must
// decode as needing an API key and a base URL.
func TestDecodeCapabilityStoredWithoutCredentialFlagsRequiresBoth(t *testing.T) {
	record := convert.CapabilityRecord{
		Type: "request_router.v1",
		ID:   "arr",
		Metadata: map[string]any{
			"request_router": map[string]any{"supports_seasons": true, "reports_download_progress": true},
		},
	}
	decoded, err := convert.DecodeCapability(record)
	if err != nil {
		t.Fatal(err)
	}
	descriptor := decoded.GetRequestRouter()
	if descriptor.GetApiKeyOptional() || descriptor.GetBaseUrlOptional() {
		t.Fatalf("decoded descriptor = %v, want an API key and a base URL required", descriptor)
	}
}

// Metadata stored for a request router built on an SDK that knew only
// supports_seasons must decode as not reporting download progress.
func TestDecodeCapabilityWithOnlySeasonSupportReportsNoDownloadProgress(t *testing.T) {
	record := convert.CapabilityRecord{
		Type: "request_router.v1",
		ID:   "arr",
		Metadata: map[string]any{
			"request_router": map[string]any{"supports_seasons": true},
		},
	}
	decoded, err := convert.DecodeCapability(record)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.GetRequestRouter().GetReportsDownloadProgress() {
		t.Fatalf("decoded descriptor = %v, want reports_download_progress false", decoded.GetRequestRouter())
	}
}

// Metadata stored for a request router built on an older SDK has no
// request_router key; it must decode as declaring no season support.
func TestDecodeCapabilityWithoutRequestRouterDeclaresNoSeasonSupport(t *testing.T) {
	record := convert.CapabilityRecord{
		Type:     "request_router.v1",
		ID:       "arr",
		Metadata: map[string]any{"display_name": "Arr"},
	}
	decoded, err := convert.DecodeCapability(record)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.GetRequestRouter() != nil {
		t.Fatalf("decoded descriptor = %#v, want absent", decoded.GetRequestRouter())
	}
}

func TestDecodeCapabilityDiscardsUnknownRequestRouterData(t *testing.T) {
	record := convert.CapabilityRecord{
		Type: "request_router.v1",
		ID:   "arr",
		Metadata: map[string]any{
			"request_router": map[string]any{
				"supports_seasons":          true,
				"reports_download_progress": true,
				"supports_future_thing":     true,
			},
		},
	}
	decoded, err := convert.DecodeCapability(record)
	if err != nil {
		t.Fatalf("DecodeCapability() error = %v", err)
	}
	if !decoded.GetRequestRouter().GetSupportsSeasons() || !decoded.GetRequestRouter().GetReportsDownloadProgress() {
		t.Fatalf("decoded descriptor = %#v, want supports_seasons and reports_download_progress", decoded.GetRequestRouter())
	}
}
