package runtime

import (
	"context"
	"errors"
	"fmt"
	"slices"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/capability"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/manifest"
)

// manifestRuntime is the default Runtime capability server installed by
// ServeManifest: it answers GetManifest with the embedded manifest, passes
// Configure to the WithConfigure callback (a no-op without one), and wires the
// host broker so runtime.Host() works.
//
// BindHostBroker is implemented inline (calling the same-package SetHostBrokerID)
// rather than by embedding runtimedefault.Server, which would create a
// runtime -> runtimedefault -> runtime import cycle.
type manifestRuntime struct {
	pluginv1.UnimplementedRuntimeServer
	manifest  *pluginv1.PluginManifest
	configure ConfigureFunc
}

// ConfigureFunc receives the plugin's saved configuration when the host calls
// Runtime.Configure. The host calls it once per process start, before it
// routes capability calls, and restarts the plugin when an operator saves new
// settings. Entries are keyed by manifest config key; secret fields carry
// plaintext.
//
// Configure must succeed when settings are empty or incomplete: a fresh
// install sends no entries, and the host must still be able to start the
// plugin to answer TestConnection or to report the problem at sign-in. Store
// whatever arrives and return an error only for input the plugin cannot store
// at all, such as a value it cannot decode. A returned error fails Configure,
// and the host abandons the start. Report missing or invalid settings, such as
// an empty issuer, as failed TestConnection steps and, at sign-in, as
// AUTH_DENIAL_PROVIDER_UNAVAILABLE or a gRPC error.
//
// The host bounds the call with a short control timeout, so parse and store
// settings here and leave network calls to the capability RPCs.
type ConfigureFunc func(ctx context.Context, entries []*pluginv1.ConfigEntry) error

type serveManifestOptions struct {
	watchSyncDeviceAuthorization pluginv1.WatchSyncDeviceAuthorizationServiceServer
	authProviderChecks           pluginv1.AuthProviderChecksServer
	networkIdentityAuth          pluginv1.NetworkIdentityAuthServer
	configurationChecks          pluginv1.ConfigurationChecksServer
	notificationChannel          pluginv1.NotificationChannelServer
	watchSyncCustomLists         pluginv1.WatchSyncCustomListServiceServer
	issueTracker                 pluginv1.IssueTrackerServer
	issueTrackerMessages         pluginv1.IssueTrackerMessagesServer
	episodeOrders                pluginv1.EpisodeOrdersServer
	requestFulfillment           pluginv1.RequestFulfillmentServer
	requestSystem                pluginv1.RequestSystemServer
	requestRules                 pluginv1.RequestRulesServer
	requestImport                pluginv1.RequestImportServer
	configure                    ConfigureFunc
}

// ServeManifestOption extends ServeManifestWithOptions, for example with an
// extra service or a Configure callback, without changing the released
// CapabilityServers or ServeConfig struct layouts.
type ServeManifestOption func(*serveManifestOptions)

// WithWatchSyncDeviceAuthorization registers the separate device-code service
// for a watch-sync provider that advertises DEVICE_CODE authentication.
func WithWatchSyncDeviceAuthorization(
	server pluginv1.WatchSyncDeviceAuthorizationServiceServer,
) ServeManifestOption {
	return func(options *serveManifestOptions) {
		options.watchSyncDeviceAuthorization = server
	}
}

// WithWatchSyncCustomLists registers the separate WatchSyncCustomListService
// for a watch-sync provider whose descriptor sets provides_custom_lists. One
// server answers for every such capability; each request names its
// capability_id in its context.
func WithWatchSyncCustomLists(server pluginv1.WatchSyncCustomListServiceServer) ServeManifestOption {
	return func(options *serveManifestOptions) {
		options.watchSyncCustomLists = server
	}
}

// WithAuthProviderChecks registers the separate AuthProviderChecks service
// (TestConnection, CheckAccount, EndSessionUrl) for an auth provider. Without
// it, the runtime registers the service only when the AuthProvider server
// itself implements AuthProviderChecksServer.
func WithAuthProviderChecks(server pluginv1.AuthProviderChecksServer) ServeManifestOption {
	return func(options *serveManifestOptions) {
		options.authProviderChecks = server
	}
}

// WithNetworkIdentityAuth registers the separate NetworkIdentityAuth service
// (AuthenticatePeer) for an auth provider that declares the "network" auth
// mode. Without it, the runtime registers the service only when the
// AuthProvider server itself implements NetworkIdentityAuthServer. The
// startup check sees only that a server exists: one that embeds
// UnimplementedNetworkIdentityAuthServer without overriding AuthenticatePeer
// passes it and refuses every sign-in.
func WithNetworkIdentityAuth(server pluginv1.NetworkIdentityAuthServer) ServeManifestOption {
	return func(options *serveManifestOptions) {
		options.networkIdentityAuth = server
	}
}

// WithConfigurationChecks registers the ConfigurationChecks service, which
// runs the plugin's own check when an operator presses Check Connection on
// its settings page. Declare it with the manifest metadata key
// "configuration_check": true; the host does not call the service otherwise.
func WithConfigurationChecks(server pluginv1.ConfigurationChecksServer) ServeManifestOption {
	return func(options *serveManifestOptions) {
		options.configurationChecks = server
	}
}

// WithNotificationChannel registers the NotificationChannel service for a
// plugin that declares notification_channel.v1 capabilities. One server
// answers for every such capability in the manifest; each request names its
// capability_id.
func WithNotificationChannel(server pluginv1.NotificationChannelServer) ServeManifestOption {
	return func(options *serveManifestOptions) {
		options.notificationChannel = server
	}
}

// WithIssueTracker registers the IssueTracker service for a plugin that
// declares issue_tracker.v1 capabilities. One server answers for every such
// capability in the manifest; each request names its capability_id.
func WithIssueTracker(server pluginv1.IssueTrackerServer) ServeManifestOption {
	return func(options *serveManifestOptions) {
		options.issueTracker = server
	}
}

// WithIssueTrackerMessages registers the separate IssueTrackerMessages
// service (PostMessage, GetMessages) for a plugin whose issue_tracker.v1
// capabilities set relays_messages. One server answers for every such
// capability; each request names its capability_id.
func WithIssueTrackerMessages(server pluginv1.IssueTrackerMessagesServer) ServeManifestOption {
	return func(options *serveManifestOptions) {
		options.issueTrackerMessages = server
	}
}

// WithRequestSystem registers the RequestSystem service for a plugin that
// declares a request_system.v1 capability. The host must support the
// capability; see docs/request-system.md.
func WithRequestSystem(server pluginv1.RequestSystemServer) ServeManifestOption {
	return func(options *serveManifestOptions) {
		options.requestSystem = server
	}
}

// WithRequestImport registers the planner named by import_from_router.
func WithRequestImport(server pluginv1.RequestImportServer) ServeManifestOption {
	return func(options *serveManifestOptions) { options.requestImport = server }
}

// WithRequestRules registers the RequestRules service, with which
// administrators make rules for a request system. Declare it with
// supports_rules on the request_system.v1 capability.
func WithRequestRules(server pluginv1.RequestRulesServer) ServeManifestOption {
	return func(options *serveManifestOptions) {
		options.requestRules = server
	}
}

// WithEpisodeOrders registers the EpisodeOrders service (v0.37.0), which lists
// the episode orders a metadata provider can serve for a series. Declare it with
// the metadata key "episode_orders": true on the metadata_provider.v1
// capability; the host does not call the service otherwise.
func WithEpisodeOrders(server pluginv1.EpisodeOrdersServer) ServeManifestOption {
	return func(options *serveManifestOptions) {
		options.episodeOrders = server
	}
}

// WithConfigure delivers Runtime.Configure entries to fn, so a plugin served by
// ServeManifestWithOptions can read its settings without writing its own
// Runtime server. See ConfigureFunc for what fn may reject.
func WithConfigure(fn ConfigureFunc) ServeManifestOption {
	return func(options *serveManifestOptions) {
		options.configure = fn
	}
}

func (s *manifestRuntime) GetManifest(context.Context, *pluginv1.GetManifestRequest) (*pluginv1.GetManifestResponse, error) {
	return &pluginv1.GetManifestResponse{Manifest: s.manifest}, nil
}

func (s *manifestRuntime) Configure(ctx context.Context, req *pluginv1.ConfigureRequest) (*pluginv1.ConfigureResponse, error) {
	if s.configure != nil {
		if err := s.configure(ctx, req.GetConfig()); err != nil {
			return nil, err
		}
	}
	return &pluginv1.ConfigureResponse{}, nil
}

func (s *manifestRuntime) BindHostBroker(_ context.Context, req *pluginv1.BindHostBrokerRequest) (*pluginv1.BindHostBrokerResponse, error) {
	SetHostBrokerID(req.GetBrokerId())
	return &pluginv1.BindHostBrokerResponse{}, nil
}

// ServeManifest loads + checksums the embedded manifest, installs the default
// manifestRuntime as the Runtime server, and serves the given capability
// servers (the caller supplies only the non-Runtime servers). It never returns;
// a fatal manifest error panics, matching a misbuilt plugin's old main().
func ServeManifest(manifestBytes []byte, version string, servers CapabilityServers) {
	ServeManifestWithOptions(manifestBytes, version, servers)
}

// ServeManifestWithOptions is ServeManifest plus options that add services or
// a Configure callback introduced after the released CapabilityServers shape.
// Besides manifest errors, it panics when an auth_provider.v1 capability
// declares "connection_test": true or "group_membership": true but no
// AuthProviderChecks server would be registered, or declares the "network" auth mode but no NetworkIdentityAuth
// or no AuthProviderChecks server would be registered, and when the manifest
// declares "configuration_check": true without WithConfigurationChecks. It
// also panics when a watch_sync_provider.v1 capability sets
// provides_custom_lists without WithWatchSyncCustomLists, when
// WithWatchSyncCustomLists passes a server but no capability sets the flag,
// when a metadata_provider.v1 capability declares "episode_orders": true
// without WithEpisodeOrders, when an issue_tracker.v1 capability's
// relays_messages and WithIssueTrackerMessages don't come together, and when
// a request_system.v1 capability and WithRequestSystem don't come together.
func ServeManifestWithOptions(
	manifestBytes []byte,
	version string,
	servers CapabilityServers,
	options ...ServeManifestOption,
) {
	m, err := manifest.LoadWithChecksum(manifestBytes, version)
	if err != nil {
		panic(err)
	}
	cfg, err := manifestServeConfig(m, servers, options...)
	if err != nil {
		panic(err)
	}
	Serve(cfg)
}

// manifestServeConfig resolves the options and builds what
// ServeManifestWithOptions serves. It is split out so tests can check the
// wiring without starting a plugin process.
func manifestServeConfig(
	m *pluginv1.PluginManifest,
	servers CapabilityServers,
	options ...ServeManifestOption,
) (ServeConfig, error) {
	var resolved serveManifestOptions
	for _, option := range options {
		if option != nil {
			option(&resolved)
		}
	}
	hasChecks := resolveAuthService(servers.AuthProvider, resolved.authProviderChecks) != nil
	hasNetwork := resolveAuthService(servers.AuthProvider, resolved.networkIdentityAuth) != nil
	networkMode := fmt.Sprintf("auth mode %q", manifest.AuthModeNetwork)
	// A network provider needs CheckAccount too: the host treats an
	// Unimplemented re-check as UNSUPPORTED, which would keep a person removed
	// from the overlay signed in until the absolute session age.
	for _, rule := range []struct {
		registered  bool
		declares    func(*pluginv1.CapabilityDescriptor) bool
		declaration string
		service     string
	}{
		{hasChecks, manifest.AuthProviderSupportsConnectionTest, fmt.Sprintf("%q", manifest.AuthProviderConnectionTestKey), "AuthProviderChecks"},
		{hasChecks, manifest.AuthProviderReportsGroupMembership, fmt.Sprintf("%q", manifest.AuthProviderGroupMembershipKey), "AuthProviderChecks"},
		{hasChecks, manifest.AuthProviderUsesNetworkIdentity, networkMode, "AuthProviderChecks"},
		{hasNetwork, manifest.AuthProviderUsesNetworkIdentity, networkMode, "NetworkIdentityAuth"},
	} {
		if rule.registered {
			continue
		}
		for _, descriptor := range m.GetCapabilities() {
			if rule.declares(descriptor) {
				return ServeConfig{}, fmt.Errorf("plugin capability %q declares %s but no %s server is registered; pass runtime.With%s",
					descriptor.GetId(), rule.declaration, rule.service, rule.service)
			}
		}
	}
	// A typed-nil server counts as none, so it is neither registered nor
	// accepted for the declaration.
	if isNilServer(resolved.configurationChecks) {
		resolved.configurationChecks = nil
	}
	if manifest.SupportsConfigurationCheck(m) && resolved.configurationChecks == nil {
		return ServeConfig{}, fmt.Errorf("plugin manifest declares %q but no ConfigurationChecks server is registered; pass runtime.WithConfigurationChecks",
			manifest.ConfigurationCheckKey)
	}
	if isNilServer(resolved.episodeOrders) {
		resolved.episodeOrders = nil
	}
	if resolved.episodeOrders == nil {
		for _, descriptor := range m.GetCapabilities() {
			if manifest.MetadataProviderSupportsEpisodeOrders(descriptor) {
				return ServeConfig{}, fmt.Errorf("plugin capability %q declares %q but no EpisodeOrders server is registered; pass runtime.WithEpisodeOrders",
					descriptor.GetId(), manifest.EpisodeOrdersKey)
			}
		}
	}
	if isNilServer(resolved.notificationChannel) {
		resolved.notificationChannel = nil
	}
	if resolved.notificationChannel == nil {
		for _, descriptor := range m.GetCapabilities() {
			if descriptor.GetType() == capability.NotificationChannel {
				return ServeConfig{}, fmt.Errorf("plugin capability %q is %s but no NotificationChannel server is registered; pass runtime.WithNotificationChannel",
					descriptor.GetId(), capability.NotificationChannel)
			}
		}
	}
	if isNilServer(resolved.watchSyncCustomLists) {
		resolved.watchSyncCustomLists = nil
	}
	if err := checkWatchSyncCustomLists(m, resolved.watchSyncCustomLists != nil); err != nil {
		return ServeConfig{}, err
	}
	if isNilServer(resolved.issueTracker) {
		resolved.issueTracker = nil
	}
	if resolved.issueTracker == nil {
		for _, descriptor := range m.GetCapabilities() {
			if descriptor.GetType() == capability.IssueTracker {
				return ServeConfig{}, fmt.Errorf("plugin capability %q is %s but no IssueTracker server is registered; pass runtime.WithIssueTracker",
					descriptor.GetId(), capability.IssueTracker)
			}
		}
	}
	if isNilServer(resolved.issueTrackerMessages) {
		resolved.issueTrackerMessages = nil
	}
	if err := checkIssueTrackerMessages(m, resolved.issueTrackerMessages != nil); err != nil {
		return ServeConfig{}, err
	}
	if isNilServer(resolved.requestSystem) {
		resolved.requestSystem = nil
	}
	if err := checkRequestSystem(m, resolved.requestSystem != nil); err != nil {
		return ServeConfig{}, err
	}
	if isNilServer(resolved.requestRules) {
		resolved.requestRules = nil
	}
	if err := checkRequestRules(m, resolved.requestRules != nil); err != nil {
		return ServeConfig{}, err
	}
	if isNilServer(resolved.requestImport) {
		resolved.requestImport = nil
	}
	imports := slices.ContainsFunc(m.GetCapabilities(), func(d *pluginv1.CapabilityDescriptor) bool {
		return d.GetRequestSystem().GetImportFromRouter() != ""
	})
	if imports != (resolved.requestImport != nil) {
		return ServeConfig{}, errors.New("request_system.import_from_router and runtime.WithRequestImport must be set together")
	}
	fulfillment, err := bindFulfillment(m, resolved.requestFulfillment)
	if err != nil {
		return ServeConfig{}, err
	}
	servers.Runtime = &manifestRuntime{manifest: m, configure: resolved.configure}
	return ServeConfig{
		Servers: servers,
		Plugins: pluginSetWithOptionalServices(servers, optionalServices{
			watchSyncDeviceAuthorization: resolved.watchSyncDeviceAuthorization,
			authProviderChecks:           resolved.authProviderChecks,
			networkIdentityAuth:          resolved.networkIdentityAuth,
			configurationChecks:          resolved.configurationChecks,
			notificationChannel:          resolved.notificationChannel,
			watchSyncCustomLists:         resolved.watchSyncCustomLists,
			issueTracker:                 resolved.issueTracker,
			issueTrackerMessages:         resolved.issueTrackerMessages,
			episodeOrders:                resolved.episodeOrders,
			requestFulfillment:           fulfillment,
			requestSystem:                resolved.requestSystem,
			requestRules:                 resolved.requestRules,
			requestImport:                resolved.requestImport,
		}),
	}, nil
}

// checkWatchSyncCustomLists requires the custom-list server and the
// descriptor flag to come together. Hosts call the service only for a
// capability that sets the flag, so a flag without the server fails every
// call, and a server without the flag is never called.
func checkWatchSyncCustomLists(m *pluginv1.PluginManifest, registered bool) error {
	declared := false
	for _, descriptor := range m.GetCapabilities() {
		if descriptor.GetType() != capability.WatchSyncProvider || !descriptor.GetWatchSyncProvider().GetProvidesCustomLists() {
			continue
		}
		if !registered {
			return fmt.Errorf("plugin capability %q sets provides_custom_lists but no WatchSyncCustomListService server is registered; pass runtime.WithWatchSyncCustomLists",
				descriptor.GetId())
		}
		declared = true
	}
	if registered && !declared {
		return fmt.Errorf("runtime.WithWatchSyncCustomLists registers WatchSyncCustomListService but no %s capability sets provides_custom_lists",
			capability.WatchSyncProvider)
	}
	return nil
}

// checkIssueTrackerMessages requires the message server and the descriptor
// flag to come together. Hosts call the service only for a capability that
// sets relays_messages, so a flag without the server fails every relayed
// comment, and a server without the flag is never called.
func checkIssueTrackerMessages(m *pluginv1.PluginManifest, registered bool) error {
	declared := false
	for _, descriptor := range m.GetCapabilities() {
		if descriptor.GetType() != capability.IssueTracker || !descriptor.GetIssueTracker().GetRelaysMessages() {
			continue
		}
		if !registered {
			return fmt.Errorf("plugin capability %q sets relays_messages but no IssueTrackerMessages server is registered; pass runtime.WithIssueTrackerMessages",
				descriptor.GetId())
		}
		declared = true
	}
	if registered && !declared {
		return fmt.Errorf("runtime.WithIssueTrackerMessages registers IssueTrackerMessages but no %s capability sets relays_messages",
			capability.IssueTracker)
	}
	return nil
}

// checkRequestRules requires supports_rules and its server to come together.
func checkRequestRules(m *pluginv1.PluginManifest, registered bool) error {
	declared := slices.ContainsFunc(m.GetCapabilities(), func(descriptor *pluginv1.CapabilityDescriptor) bool {
		return descriptor.GetRequestSystem().GetSupportsRules()
	})
	if declared && !registered {
		return errors.New("the request_system descriptor sets supports_rules but no RequestRules server is registered; pass runtime.WithRequestRules")
	}
	if registered && !declared {
		return errors.New("runtime.WithRequestRules registers RequestRules but the request_system descriptor does not set supports_rules")
	}
	return nil
}

// checkRequestSystem requires the request_system.v1 capability and its server
// to come together. A capability without the server fails every call, and a
// server without the capability is never called.
func checkRequestSystem(m *pluginv1.PluginManifest, registered bool) error {
	for _, descriptor := range m.GetCapabilities() {
		if descriptor.GetType() != capability.RequestSystem {
			continue
		}
		if !registered {
			return fmt.Errorf("plugin capability %q is %s but no RequestSystem server is registered; pass runtime.WithRequestSystem",
				descriptor.GetId(), capability.RequestSystem)
		}
		return nil
	}
	if registered {
		return fmt.Errorf("runtime.WithRequestSystem registers RequestSystem but the manifest declares no %s capability",
			capability.RequestSystem)
	}
	return nil
}
