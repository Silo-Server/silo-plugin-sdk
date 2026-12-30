// Package capability exposes stable Silo plugin capability type strings.
package capability

const (
	EventConsumer     = "event_consumer.v1"
	HTTPRoutes        = "http_routes.v1"
	ScheduledTask     = "scheduled_task.v1"
	RequestRouter     = "request_router.v1"
	MediaAnalyzer     = "media_analyzer.v1"
	AuthProvider      = "auth_provider.v1"
	MetadataProvider  = "metadata_provider.v1"
	ImageResolver     = "image_resolver.v1"
	MarkerProvider    = "marker_provider.v1"
	AudiobookBackend  = "audiobook_backend.v1"
	EbookBackend      = "ebook_backend.v1"
	ScanSource        = "scan_source.v1"
	WatchSyncProvider = "watch_sync_provider.v1"
	// NetworkAccessProvider marks a resident plugin that gives the deployment
	// an overlay-network identity (Tailscale, NetBird, ...). Added in v0.16.0.
	NetworkAccessProvider = "network_access_provider.v1"
	// NotificationChannel provides a kind of notification destination, such
	// as a push service, that users add in their notification settings.
	NotificationChannel = "notification_channel.v1"
	// IssueTracker mirrors the problem reports users file in Silo to an
	// outside issue tracker, such as Seerr. Added in v0.38.0.
	IssueTracker = "issue_tracker.v1"
	// RequestSystem is a whole request system: the plugin runs requests and
	// the host stores its records and enforces permissions.
	RequestSystem = "request_system.v1"
)

// KnownTypes lists every capability type recognized by this SDK version.
var KnownTypes = []string{
	EventConsumer,
	HTTPRoutes,
	ScheduledTask,
	RequestRouter,
	MediaAnalyzer,
	AuthProvider,
	MetadataProvider,
	ImageResolver,
	MarkerProvider,
	AudiobookBackend,
	EbookBackend,
	ScanSource,
	WatchSyncProvider,
	NetworkAccessProvider,
	NotificationChannel,
	IssueTracker,
	RequestSystem,
}
