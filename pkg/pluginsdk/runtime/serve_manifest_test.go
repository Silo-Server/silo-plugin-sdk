package runtime

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"

	"github.com/hashicorp/go-plugin"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/structpb"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/capability"
)

// Compile-time: manifestRuntime satisfies the Runtime server contract.
var _ pluginv1.RuntimeServer = (*manifestRuntime)(nil)

func TestManifestRuntimeServesManifestAndConfigure(t *testing.T) {
	m := &pluginv1.PluginManifest{PluginId: "silo.test", Version: "1.0.0"}
	rt := &manifestRuntime{manifest: m}

	resp, err := rt.GetManifest(context.Background(), &pluginv1.GetManifestRequest{})
	if err != nil || resp.GetManifest().GetPluginId() != "silo.test" {
		t.Fatalf("GetManifest: resp=%v err=%v", resp, err)
	}
	if _, err := rt.Configure(context.Background(), &pluginv1.ConfigureRequest{}); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	bresp, err := rt.BindHostBroker(context.Background(), &pluginv1.BindHostBrokerRequest{BrokerId: 7})
	if err != nil || bresp == nil {
		t.Fatalf("BindHostBroker: resp=%v err=%v", bresp, err)
	}
}

// serveConfigClient serves cfg's plugin set over an in-memory listener, the
// way ServeManifestWithOptions would, and returns the host-side client.
func serveConfigClient(t *testing.T, cfg ServeConfig) *Client {
	t.Helper()
	p, ok := cfg.Plugins[PluginSetName].(plugin.GRPCPlugin)
	if !ok {
		t.Fatalf("plugin set entry %T is not a GRPCPlugin", cfg.Plugins[PluginSetName])
	}
	listener := bufconn.Listen(1 << 20)
	srv := grpc.NewServer()
	if err := p.GRPCServer(nil, srv); err != nil {
		t.Fatalf("GRPCServer = %v", err)
	}
	go func() { _ = srv.Serve(listener) }()
	t.Cleanup(srv.Stop)

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("grpc.NewClient = %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return NewClient(conn)
}

// errUndecodable is what a plugin following ConfigureFunc's rule returns: the
// input could not be stored at all.
var errUndecodable = errors.New("cannot decode settings")

// oidcSettings stands in for a plugin's settings type. applyEntries follows
// the ConfigureFunc rule: missing keys are stored as empty, and only a value
// of the wrong type fails.
type oidcSettings struct {
	issuer string
}

func (s *oidcSettings) applyEntries(_ context.Context, entries []*pluginv1.ConfigEntry) error {
	for _, entry := range entries {
		if entry.GetKey() != "connection" {
			continue
		}
		issuer, ok := entry.GetValue().GetFields()["issuer"]
		if !ok {
			continue
		}
		value, isString := issuer.GetKind().(*structpb.Value_StringValue)
		if !isString {
			return fmt.Errorf("connection.issuer: %w", errUndecodable)
		}
		s.issuer = value.StringValue
	}
	return nil
}

func TestManifestServeConfigDeliversConfigure(t *testing.T) {
	settings := &oidcSettings{}
	cfg, err := manifestServeConfig(&pluginv1.PluginManifest{PluginId: "silo.test"},
		CapabilityServers{}, WithConfigure(settings.applyEntries))
	if err != nil {
		t.Fatalf("manifestServeConfig = %v", err)
	}
	client := serveConfigClient(t, cfg)
	ctx := context.Background()

	// A fresh install sends no entries; Configure must still succeed.
	if _, err := client.Runtime().Configure(ctx, &pluginv1.ConfigureRequest{}); err != nil {
		t.Fatalf("Configure with no entries = %v, want nil", err)
	}

	value, err := structpb.NewStruct(map[string]any{"issuer": "https://id.example"})
	if err != nil {
		t.Fatal(err)
	}
	req := &pluginv1.ConfigureRequest{Config: []*pluginv1.ConfigEntry{{Key: "connection", Value: value}}}
	if _, err := client.Runtime().Configure(ctx, req); err != nil {
		t.Fatalf("Configure = %v", err)
	}
	if settings.issuer != "https://id.example" {
		t.Fatalf("callback stored issuer %q, want the configured one", settings.issuer)
	}
}

func TestManifestServeConfigConfigureErrorFailsConfigure(t *testing.T) {
	settings := &oidcSettings{}
	cfg, err := manifestServeConfig(&pluginv1.PluginManifest{PluginId: "silo.test"},
		CapabilityServers{}, WithConfigure(settings.applyEntries))
	if err != nil {
		t.Fatalf("manifestServeConfig = %v", err)
	}
	value, err := structpb.NewStruct(map[string]any{"issuer": 42})
	if err != nil {
		t.Fatal(err)
	}
	req := &pluginv1.ConfigureRequest{Config: []*pluginv1.ConfigEntry{{Key: "connection", Value: value}}}
	_, err = cfg.Servers.Runtime.Configure(context.Background(), req)
	if !errors.Is(err, errUndecodable) {
		t.Fatalf("Configure error = %v, want %v", err, errUndecodable)
	}
}

func TestManifestServeConfigWithoutConfigureIsNoOp(t *testing.T) {
	cfg, err := manifestServeConfig(&pluginv1.PluginManifest{PluginId: "silo.test"}, CapabilityServers{})
	if err != nil {
		t.Fatalf("manifestServeConfig = %v", err)
	}
	if _, err := cfg.Servers.Runtime.Configure(context.Background(), &pluginv1.ConfigureRequest{}); err != nil {
		t.Fatalf("Configure = %v, want nil", err)
	}
}

type onlyAuthProvider struct {
	pluginv1.UnimplementedAuthProviderServer
}

// checksServer answers EndSessionUrl with its name, so tests can tell which
// registered server handled the call.
type checksServer struct {
	pluginv1.UnimplementedAuthProviderChecksServer
	name string
}

func (s checksServer) EndSessionUrl(context.Context, *pluginv1.AuthEndSessionUrlRequest) (*pluginv1.AuthEndSessionUrlResponse, error) {
	return &pluginv1.AuthEndSessionUrlResponse{Url: "https://id.example/logout?by=" + s.name}, nil
}

// providerWithChecks implements both services on one type.
type providerWithChecks struct {
	pluginv1.UnimplementedAuthProviderServer
	checksServer
}

func authManifest(connectionTest bool) *pluginv1.PluginManifest {
	metadata, err := structpb.NewStruct(map[string]any{"connection_test": connectionTest})
	if err != nil {
		panic(err)
	}
	return &pluginv1.PluginManifest{
		PluginId: "silo.test",
		Capabilities: []*pluginv1.CapabilityDescriptor{{
			Type:      capability.AuthProvider,
			Id:        "main",
			AuthModes: []string{"oauth2"},
			Metadata:  metadata,
		}},
	}
}

func TestManifestServeConfigRejectsConnectionTestWithoutChecks(t *testing.T) {
	_, err := manifestServeConfig(authManifest(true), CapabilityServers{AuthProvider: onlyAuthProvider{}})
	if err == nil || !strings.Contains(err.Error(), "WithAuthProviderChecks") {
		t.Fatalf("manifestServeConfig = %v, want an error naming WithAuthProviderChecks", err)
	}
}

// Silo's required re-checks of an account's groups go through CheckAccount.
func TestManifestServeConfigRejectsGroupMembershipWithoutChecks(t *testing.T) {
	m := authManifest(false)
	m.GetCapabilities()[0].GetMetadata().GetFields()["group_membership"] = structpb.NewBoolValue(true)
	_, err := manifestServeConfig(m, CapabilityServers{AuthProvider: onlyAuthProvider{}})
	if err == nil || !strings.Contains(err.Error(), "WithAuthProviderChecks") {
		t.Fatalf("manifestServeConfig = %v, want an error naming WithAuthProviderChecks", err)
	}
}

func TestManifestServeConfigAllowsMissingChecksWithoutConnectionTest(t *testing.T) {
	if _, err := manifestServeConfig(authManifest(false), CapabilityServers{AuthProvider: onlyAuthProvider{}}); err != nil {
		t.Fatalf("manifestServeConfig = %v, want nil", err)
	}
}

func TestManifestServeConfigRegistersExplicitChecks(t *testing.T) {
	cfg, err := manifestServeConfig(authManifest(true),
		CapabilityServers{AuthProvider: onlyAuthProvider{}},
		WithAuthProviderChecks(checksServer{name: "explicit"}))
	if err != nil {
		t.Fatalf("manifestServeConfig = %v", err)
	}
	resp, err := serveConfigClient(t, cfg).AuthProviderChecks().EndSessionUrl(context.Background(), &pluginv1.AuthEndSessionUrlRequest{})
	if err != nil {
		t.Fatalf("EndSessionUrl = %v", err)
	}
	if !strings.HasSuffix(resp.GetUrl(), "by=explicit") {
		t.Fatalf("EndSessionUrl url = %q, want the explicit server's", resp.GetUrl())
	}
}

// The explicit option wins over an AuthProvider that also implements the
// checks, and the service is registered once (a second registration panics).
func TestManifestServeConfigExplicitChecksWinOverAuthProvider(t *testing.T) {
	cfg, err := manifestServeConfig(authManifest(true),
		CapabilityServers{AuthProvider: providerWithChecks{checksServer: checksServer{name: "provider"}}},
		WithAuthProviderChecks(checksServer{name: "explicit"}))
	if err != nil {
		t.Fatalf("manifestServeConfig = %v", err)
	}
	resp, err := serveConfigClient(t, cfg).AuthProviderChecks().EndSessionUrl(context.Background(), &pluginv1.AuthEndSessionUrlRequest{})
	if err != nil {
		t.Fatalf("EndSessionUrl = %v", err)
	}
	if !strings.HasSuffix(resp.GetUrl(), "by=explicit") {
		t.Fatalf("EndSessionUrl url = %q, want the explicit server's", resp.GetUrl())
	}
}

func TestManifestServeConfigFallsBackToAuthProviderChecks(t *testing.T) {
	cfg, err := manifestServeConfig(authManifest(true),
		CapabilityServers{AuthProvider: providerWithChecks{checksServer: checksServer{name: "provider"}}})
	if err != nil {
		t.Fatalf("manifestServeConfig = %v", err)
	}
	resp, err := serveConfigClient(t, cfg).AuthProviderChecks().EndSessionUrl(context.Background(), &pluginv1.AuthEndSessionUrlRequest{})
	if err != nil {
		t.Fatalf("EndSessionUrl = %v", err)
	}
	if !strings.HasSuffix(resp.GetUrl(), "by=provider") {
		t.Fatalf("EndSessionUrl url = %q, want the AuthProvider server's", resp.GetUrl())
	}
}

// peerServer answers AuthenticatePeer with its name as the subject, so tests
// can tell which registered server handled the call.
type peerServer struct {
	pluginv1.UnimplementedNetworkIdentityAuthServer
	name string
}

func (s peerServer) AuthenticatePeer(_ context.Context, req *pluginv1.AuthenticatePeerRequest) (*pluginv1.AuthenticateResponse, error) {
	return &pluginv1.AuthenticateResponse{ExternalSubject: s.name + "|" + req.GetPeerAddress()}, nil
}

// providerWithPeer implements AuthProvider, AuthProviderChecks and
// NetworkIdentityAuth on one type, as a network provider must.
type providerWithPeer struct {
	pluginv1.UnimplementedAuthProviderServer
	checksServer
	peerServer
}

func networkAuthManifest() *pluginv1.PluginManifest {
	return &pluginv1.PluginManifest{
		PluginId: "silo.test",
		Capabilities: []*pluginv1.CapabilityDescriptor{
			{
				Type: capability.NetworkAccessProvider,
				Id:   "overlay",
				NetworkAccessProvider: &pluginv1.NetworkAccessProviderDescriptor{
					Provider: "tailscale", DisplayName: "Tailscale",
				},
			},
			{Type: capability.AuthProvider, Id: "tailscale", AuthModes: []string{"network"}},
		},
	}
}

func TestManifestServeConfigRejectsNetworkModeWithoutService(t *testing.T) {
	_, err := manifestServeConfig(networkAuthManifest(), CapabilityServers{AuthProvider: onlyAuthProvider{}},
		WithAuthProviderChecks(checksServer{name: "explicit"}))
	if err == nil || !strings.Contains(err.Error(), "WithNetworkIdentityAuth") {
		t.Fatalf("manifestServeConfig = %v, want an error naming WithNetworkIdentityAuth", err)
	}
}

// A network provider must answer CheckAccount: hosts treat an Unimplemented
// re-check as UNSUPPORTED, which keeps a person removed from the overlay
// signed in until the absolute session age.
func TestManifestServeConfigRejectsNetworkModeWithoutChecks(t *testing.T) {
	_, err := manifestServeConfig(networkAuthManifest(), CapabilityServers{AuthProvider: onlyAuthProvider{}},
		WithNetworkIdentityAuth(peerServer{name: "explicit"}))
	if err == nil || !strings.Contains(err.Error(), "WithAuthProviderChecks") ||
		!strings.Contains(err.Error(), `auth mode "network"`) {
		t.Fatalf("manifestServeConfig = %v, want an error naming the network mode and WithAuthProviderChecks", err)
	}
}

// A nil pointer passed to an option counts as no server, so startup fails
// instead of the first AuthenticatePeer panicking.
func TestManifestServeConfigRejectsNilNetworkIdentityAuth(t *testing.T) {
	_, err := manifestServeConfig(networkAuthManifest(), CapabilityServers{AuthProvider: onlyAuthProvider{}},
		WithAuthProviderChecks(checksServer{name: "explicit"}), WithNetworkIdentityAuth((*peerServer)(nil)))
	if err == nil || !strings.Contains(err.Error(), "WithNetworkIdentityAuth") {
		t.Fatalf("manifestServeConfig = %v, want an error naming WithNetworkIdentityAuth", err)
	}
}

func TestManifestServeConfigRegistersExplicitNetworkIdentityAuth(t *testing.T) {
	cfg, err := manifestServeConfig(networkAuthManifest(),
		CapabilityServers{AuthProvider: providerWithPeer{peerServer: peerServer{name: "provider"}}},
		WithNetworkIdentityAuth(peerServer{name: "explicit"}))
	if err != nil {
		t.Fatalf("manifestServeConfig = %v", err)
	}
	resp, err := serveConfigClient(t, cfg).NetworkIdentityAuth().AuthenticatePeer(context.Background(),
		&pluginv1.AuthenticatePeerRequest{PeerAddress: "100.64.0.7"})
	if err != nil {
		t.Fatalf("AuthenticatePeer = %v", err)
	}
	if got, want := resp.GetExternalSubject(), "explicit|100.64.0.7"; got != want {
		t.Fatalf("AuthenticatePeer subject = %q, want %q", got, want)
	}
}

func TestManifestServeConfigFallsBackToAuthProviderNetworkIdentity(t *testing.T) {
	cfg, err := manifestServeConfig(networkAuthManifest(),
		CapabilityServers{AuthProvider: providerWithPeer{peerServer: peerServer{name: "provider"}}})
	if err != nil {
		t.Fatalf("manifestServeConfig = %v", err)
	}
	resp, err := serveConfigClient(t, cfg).NetworkIdentityAuth().AuthenticatePeer(context.Background(),
		&pluginv1.AuthenticatePeerRequest{PeerAddress: "100.64.0.7"})
	if err != nil {
		t.Fatalf("AuthenticatePeer = %v", err)
	}
	if got, want := resp.GetExternalSubject(), "provider|100.64.0.7"; got != want {
		t.Fatalf("AuthenticatePeer subject = %q, want %q", got, want)
	}
}

// configurationChecker reports the staged client ID back, so a test can tell
// the staged configuration reached the plugin.
type configurationChecker struct {
	pluginv1.UnimplementedConfigurationChecksServer
}

func (configurationChecker) TestConfiguration(_ context.Context, req *pluginv1.TestConfigurationRequest) (*pluginv1.TestConfigurationResponse, error) {
	for _, entry := range req.GetConfig() {
		if entry.GetKey() == "app" {
			return &pluginv1.TestConfigurationResponse{Ok: true, Message: "client " + entry.GetValue().GetFields()["client_id"].GetStringValue()}, nil
		}
	}
	return &pluginv1.TestConfigurationResponse{Message: "app is not configured"}, nil
}

func configurationCheckManifest(declared bool) *pluginv1.PluginManifest {
	metadata, err := structpb.NewStruct(map[string]any{"configuration_check": declared})
	if err != nil {
		panic(err)
	}
	return &pluginv1.PluginManifest{
		PluginId: "silo.test",
		Metadata: metadata,
		Capabilities: []*pluginv1.CapabilityDescriptor{{
			Type: capability.WatchSyncProvider,
			Id:   "main",
		}},
	}
}

func TestManifestServeConfigServesConfigurationChecks(t *testing.T) {
	cfg, err := manifestServeConfig(configurationCheckManifest(true), CapabilityServers{},
		WithConfigurationChecks(configurationChecker{}))
	if err != nil {
		t.Fatalf("manifestServeConfig = %v", err)
	}
	app, err := structpb.NewStruct(map[string]any{"client_id": "staged"})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := serveConfigClient(t, cfg).ConfigurationChecks().TestConfiguration(context.Background(),
		&pluginv1.TestConfigurationRequest{Config: []*pluginv1.ConfigEntry{{Key: "app", Value: app}}})
	if err != nil {
		t.Fatalf("TestConfiguration = %v", err)
	}
	if !resp.GetOk() || resp.GetMessage() != "client staged" {
		t.Fatalf("TestConfiguration = %v, want ok with the staged client ID", resp)
	}
}

func TestManifestServeConfigRejectsConfigurationCheckWithoutServer(t *testing.T) {
	_, err := manifestServeConfig(configurationCheckManifest(true), CapabilityServers{})
	if err == nil || !strings.Contains(err.Error(), "WithConfigurationChecks") {
		t.Fatalf("manifestServeConfig = %v, want an error naming WithConfigurationChecks", err)
	}
	if _, err := manifestServeConfig(configurationCheckManifest(false), CapabilityServers{}); err != nil {
		t.Fatalf("manifestServeConfig without the declaration = %v, want nil", err)
	}
}

// A typed-nil server counts as no server: it is not registered, so a call
// answers Unimplemented instead of panicking on the nil receiver.
func TestManifestServeConfigSkipsTypedNilConfigurationChecks(t *testing.T) {
	cfg, err := manifestServeConfig(configurationCheckManifest(false), CapabilityServers{},
		WithConfigurationChecks((*configurationChecker)(nil)))
	if err != nil {
		t.Fatalf("manifestServeConfig = %v", err)
	}
	_, err = serveConfigClient(t, cfg).ConfigurationChecks().TestConfiguration(context.Background(), &pluginv1.TestConfigurationRequest{})
	if status.Code(err) != codes.Unimplemented {
		t.Fatalf("TestConfiguration error = %v, want Unimplemented", err)
	}
}

// episodeOrderLister answers with one order per series, so a test can tell
// the request reached the plugin.
type episodeOrderLister struct {
	pluginv1.UnimplementedEpisodeOrdersServer
}

func (episodeOrderLister) ListEpisodeOrders(_ context.Context, req *pluginv1.ListEpisodeOrdersRequest) (*pluginv1.ListEpisodeOrdersResponse, error) {
	return &pluginv1.ListEpisodeOrdersResponse{Orders: []*pluginv1.EpisodeOrder{{
		Id:           "absolute",
		Name:         "Absolute order for " + req.GetSeriesProviderId(),
		Kind:         "absolute",
		SeasonCount:  1,
		EpisodeCount: 366,
	}}}, nil
}

func episodeOrdersManifest(declared bool) *pluginv1.PluginManifest {
	metadata, err := structpb.NewStruct(map[string]any{"episode_orders": declared})
	if err != nil {
		panic(err)
	}
	return &pluginv1.PluginManifest{
		PluginId: "silo.test",
		Capabilities: []*pluginv1.CapabilityDescriptor{{
			Type:     capability.MetadataProvider,
			Id:       "series",
			Metadata: metadata,
		}},
	}
}

func TestManifestServeConfigServesEpisodeOrders(t *testing.T) {
	cfg, err := manifestServeConfig(episodeOrdersManifest(true), CapabilityServers{},
		WithEpisodeOrders(episodeOrderLister{}))
	if err != nil {
		t.Fatalf("manifestServeConfig = %v", err)
	}
	resp, err := serveConfigClient(t, cfg).EpisodeOrders().ListEpisodeOrders(context.Background(),
		&pluginv1.ListEpisodeOrdersRequest{SeriesProviderId: "74796"})
	if err != nil {
		t.Fatalf("ListEpisodeOrders = %v", err)
	}
	orders := resp.GetOrders()
	if len(orders) != 1 || orders[0].GetName() != "Absolute order for 74796" || orders[0].GetEpisodeCount() != 366 {
		t.Fatalf("ListEpisodeOrders = %v, want the plugin's absolute order for series 74796", orders)
	}
}

func TestManifestServeConfigRejectsEpisodeOrdersWithoutServer(t *testing.T) {
	_, err := manifestServeConfig(episodeOrdersManifest(true), CapabilityServers{},
		WithEpisodeOrders((*episodeOrderLister)(nil)))
	if err == nil || !strings.Contains(err.Error(), "WithEpisodeOrders") {
		t.Fatalf("manifestServeConfig = %v, want an error naming WithEpisodeOrders", err)
	}
	if _, err := manifestServeConfig(episodeOrdersManifest(false), CapabilityServers{}); err != nil {
		t.Fatalf("manifestServeConfig without the declaration = %v, want nil", err)
	}
}
