package convert_test

import (
	"testing"

	"google.golang.org/protobuf/proto"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/convert"
)

// The host reads the revision from stored capability records without starting
// the plugin, so the descriptor must survive the round trip.
func TestRequestSystemDescriptorRoundTrip(t *testing.T) {
	descriptor := &pluginv1.RequestSystemDescriptor{Revision: 2, ImportFromRouter: "old", WholeSeriesOnly: true}
	records, err := convert.CapabilityRecordsFromManifest(&pluginv1.PluginManifest{Capabilities: []*pluginv1.CapabilityDescriptor{{
		Type: "request_system.v1", Id: "requests", RequestSystem: descriptor,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := convert.DecodeCapability(records[0])
	if err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(decoded.GetRequestSystem(), descriptor) {
		t.Fatalf("decoded descriptor = %v, want %v", decoded.GetRequestSystem(), descriptor)
	}
}
