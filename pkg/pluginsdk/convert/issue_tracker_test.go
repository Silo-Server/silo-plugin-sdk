package convert_test

import (
	"testing"

	"google.golang.org/protobuf/proto"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/convert"
)

// The host reads a tracker's flags from stored capability records without
// starting the plugin, so the descriptor must survive the round trip.
func TestIssueTrackerDescriptorRoundTrip(t *testing.T) {
	descriptor := &pluginv1.IssueTrackerDescriptor{ApiKeyOptional: true, MatchesReportersByEmail: true}
	records, err := convert.CapabilityRecordsFromManifest(&pluginv1.PluginManifest{Capabilities: []*pluginv1.CapabilityDescriptor{{
		Type: "issue_tracker.v1", Id: "seerr", IssueTracker: descriptor,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := convert.DecodeCapability(records[0])
	if err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(decoded.GetIssueTracker(), descriptor) {
		t.Fatalf("decoded descriptor = %v, want %v", decoded.GetIssueTracker(), descriptor)
	}
}
