package manifest

import (
	"fmt"
	"slices"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/capability"
)

// validateRequestSystemCapability checks a request_system.v1 capability. Its
// descriptor is required and may only appear on that type. A revision newer
// than this SDK knows is accepted. The id becomes part of host-side keys, so
// it must be a path-safe slug.
func validateRequestSystemCapability(descriptor *pluginv1.CapabilityDescriptor) error {
	system := descriptor.GetRequestSystem()
	if descriptor.GetType() != capability.RequestSystem {
		if system != nil {
			return fmt.Errorf("plugin capability %q: request_system descriptor requires type %q", descriptor.GetId(), capability.RequestSystem)
		}
		return nil
	}
	if !watchSyncSlugPattern.MatchString(descriptor.GetId()) {
		return fmt.Errorf("plugin capability %q: request system capability id must be a path-safe lowercase slug", descriptor.GetId())
	}
	if system == nil {
		return fmt.Errorf("plugin capability %q: request_system descriptor is required", descriptor.GetId())
	}
	if system.GetRevision() < 1 {
		return fmt.Errorf("plugin capability %q: request_system revision must be at least 1", descriptor.GetId())
	}
	return nil
}

// validateSingleRequestSystem refuses a second request_system.v1 capability:
// one request system is active on a server at a time.
func validateSingleRequestSystem(manifest *pluginv1.PluginManifest) error {
	declared := false
	for _, descriptor := range manifest.GetCapabilities() {
		if descriptor.GetType() != capability.RequestSystem {
			continue
		}
		if declared {
			return fmt.Errorf("plugin capability %q: a manifest may declare only one %s capability", descriptor.GetId(), capability.RequestSystem)
		}
		declared = true
		if router := descriptor.GetRequestSystem().GetImportFromRouter(); router != "" && !slices.ContainsFunc(manifest.GetCapabilities(), func(candidate *pluginv1.CapabilityDescriptor) bool {
			return candidate.GetType() == capability.RequestRouter && candidate.GetId() == router
		}) {
			return fmt.Errorf("import_from_router must name a %s capability in this plugin", capability.RequestRouter)
		}
	}
	return nil
}
