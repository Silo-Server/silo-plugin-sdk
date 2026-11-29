package manifest

import (
	"fmt"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/capability"
)

// validateIssueTrackerCapability checks an issue_tracker.v1 capability. Its
// descriptor is optional (absent means every flag is false), but it may only
// appear on that type. The id becomes part of host-side connection keys, so it
// must be a path-safe slug.
func validateIssueTrackerCapability(descriptor *pluginv1.CapabilityDescriptor) error {
	if descriptor.GetType() != capability.IssueTracker {
		if descriptor.GetIssueTracker() != nil {
			return fmt.Errorf("plugin capability %q: issue_tracker descriptor requires type %q", descriptor.GetId(), capability.IssueTracker)
		}
		return nil
	}
	if !watchSyncSlugPattern.MatchString(descriptor.GetId()) {
		return fmt.Errorf("plugin capability %q: issue tracker capability id must be a path-safe lowercase slug", descriptor.GetId())
	}
	return nil
}
