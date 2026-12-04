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
	seen := make(map[string]struct{})
	for _, category := range descriptor.GetIssueTracker().GetCategories() {
		if _, ok := issueCategories[category]; !ok {
			return fmt.Errorf("plugin capability %q: unknown issue category %q", descriptor.GetId(), category)
		}
		if _, dup := seen[category]; dup {
			return fmt.Errorf("plugin capability %q: duplicate issue category %q", descriptor.GetId(), category)
		}
		seen[category] = struct{}{}
	}
	return nil
}

// issueCategories are the TrackerIssue.category values a tracker may list in
// IssueTrackerDescriptor.categories.
var issueCategories = map[string]struct{}{
	"video": {}, "audio": {}, "subtitles": {}, "metadata": {}, "version": {}, "other": {},
}

// validateIssueTrackerIDs refuses two issue_tracker.v1 capabilities with one
// id: the host keys connections and routes calls by plugin id and capability
// id, so two trackers sharing one would share a connection.
func validateIssueTrackerIDs(manifest *pluginv1.PluginManifest) error {
	seen := make(map[string]struct{})
	for _, descriptor := range manifest.GetCapabilities() {
		if descriptor.GetType() != capability.IssueTracker {
			continue
		}
		if _, dup := seen[descriptor.GetId()]; dup {
			return fmt.Errorf("plugin capability %q: duplicate issue tracker capability id", descriptor.GetId())
		}
		seen[descriptor.GetId()] = struct{}{}
	}
	return nil
}
