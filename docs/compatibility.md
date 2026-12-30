# Compatibility and Versioning

## Scope

`silo-plugin-sdk` is the public build-time contract for Go plugin authors.

This repository is released as a semver-governed Go module. Third-party plugins and first-party consumers should depend on tagged releases, not on sibling repo checkouts or workspace-only overrides.

The compatibility boundary includes:

- protobuf messages and gRPC services under `pkg/pluginproto/silo/plugin/v1`
- runtime bootstrap behavior in `pkg/pluginsdk/runtime`
- manifest helpers in `pkg/pluginsdk/manifest`
- config validation helpers in `pkg/pluginsdk/config`
- generic capability metadata conversion helpers in `pkg/pluginsdk/convert`
- canonical image-variant strings in `pkg/pluginsdk/imagevariant`

## Versioning Rules

- Treat the SDK as a semver boundary.
- Publish semver tags from this repository and consume those tags from downstream repos.
- Prefer additive protobuf evolution.
- Avoid renaming or removing protobuf fields, services, or enum values in `v1`.
- Keep plugin capability expansion additive: new functionality should arrive as new capability families or additive fields, not breaking rewrites of existing ones.
- First-party consumers should not merge code that depends on new SDK packages or symbols until the required SDK tag exists.

## Consumer Rules

- `Silo`, `silo-plugin-tvdb`, and `silo-plugin-tmdb` should pin released SDK tags in `go.mod`.
- CI and release pipelines should build with `GOWORK=off` and without checking out this repo as a sibling source dependency.
- Local `go.work` files and temporary `replace` directives are acceptable for development, but they must not be committed as the release path.

## Open Vocabularies

Some contract fields carry an open string vocabulary rather than an enum, so
Silo can add values without a breaking protobuf change. Plugins must tolerate
values they do not recognize.

Image variants (`ResolveImageURLRequest.variant`,
`ResolveImageURLsRequest.variant`, `ResolveCatalogImageURLsRequest.variant`) are
the current example. The canonical values are exported from
`pkg/pluginsdk/imagevariant`: `card`, `featured`, `large`, `full`, `original`,
listed smallest to largest. `large` (~780px posters and stills, ~1280px logos
and backdrops) was added between `featured` and `full` once Silo gained
client-selectable image sizes; adding it is an additive change and does not
require a plugin update.

A plugin receiving an unknown variant MUST degrade gracefully to its nearest
supported size — or its default size — and MUST NOT return an error. Returning
an error turns a slightly-wrong image size into a missing image. Use a `switch`
with a `default` arm rather than an exhaustive match, and do not assume the
constants shipped in any given SDK tag are the complete set. The same rule
applies to any future open vocabulary added to `v1`.

Event subscriptions are open too. The manifest validator doesn't check them,
so manifests that predate the event catalog keep loading, and a plugin built
against a newer SDK loads on an older host, which ignores an event it doesn't
deliver. `manifest.SubscriptionProblems` reports names no host delivers, for a
plugin's own tests. The catalog and its payload types in `pkg/pluginsdk/events`
change additively: an event or a payload field is never renamed or removed
(see [events.md](events.md)).

`FetchMarkersRequest.episode_numbering` and `SubmitMarkerRequest.episode_numbering`
are open too. Hosts send an external ID key, today `tvdb` or `tmdb`, or leave the
field empty when they cannot tell. A marker provider treats a value it does not
recognize like an empty one.

`DownloadProgress.phase` runs the other way: plugins send it and the host reads
it. The current values are `queued`, `downloading`, `paused`, `stalled`,
`importing`, and `import_blocked`. Hosts treat a value they do not recognize as
`downloading`, so a phase added later degrades to a plain progress display
rather than an error. An empty `phase` is not a new value: plugins must always
set one, as the `TargetStatus.progress` rules below describe.

`CapabilityDescriptor.auth_modes` is open too. The known values are
`password`, `oauth2` and, since v0.23.0, `network`. Hosts ignore modes they do
not recognize, and `manifest.Validate` accepts any non-empty, non-duplicate
mode that is not a case variant of a known one, so a plugin built against a
newer SDK still loads on a host that validates with an older one. A plugin that
lists a newer mode should also list a mode older hosts understand. `network` is
the exception: `manifest.Validate` refuses it beside `password` or `oauth2`,
so a host that predates it sees no mode it knows and treats the capability as
a password provider, and the plugin refuses every password. Validate refuses
only those two beside `network`, so a mode a later SDK allows with it still
loads.

`CheckAccountResponse.status` is an enum that plugins send and hosts read.
Hosts treat `CHECK_ACCOUNT_STATUS_UNSPECIFIED`, a value they do not recognize,
and a gRPC error other than `Unimplemented` like
`CHECK_ACCOUNT_STATUS_UNAVAILABLE`: log, keep the account as it is, and retry
later. None of them counts as `ACTIVE`, so an empty response or a status added
later never keeps an account alive by accident. An `AuthManagedRole` value the
host does not recognize leaves the account's role unchanged. A refused refresh
token (OIDC `invalid_grant`) is `NOT_PERMITTED` only when the token is known to
be inside its lifetime, because the host revokes every session and deletes the
account's API keys on `NOT_PERMITTED`. A refused token that may have expired is
`UNSUPPORTED`.

## Additive Services

Adding an RPC to a released service adds a method to its Go server interface,
which breaks plugins that implement the interface directly rather than
embedding the generated `Unimplemented...Server`. New RPCs for a released
capability therefore go in a separate service, such as
`WatchSyncDeviceAuthorizationService`, `AuthProviderChecks` or
`NetworkIdentityAuth`. A plugin that
does not register the new service answers `Unimplemented`, and hosts treat that
as "not supported". A network provider cannot fall back that way: without
`AuthProviderChecks.CheckAccount`, a person removed from the overlay would stay
signed in until the session's absolute age limit, so `ServeManifestWithOptions`
refuses to start a plugin that declares the `network` mode without it.

`WatchSyncCustomListService` (v0.36.0) is declared by
`WatchSyncProviderDescriptor.provides_custom_lists`, a plain `bool`, so absent
and `false` both mean the plugin has no lists to offer. Hosts call the service
only for a capability that sets the flag, and `ServeManifestWithOptions`
refuses to start a plugin whose flag and server do not come together. A host
built on an older SDK installs and starts a plugin that sets the flag, drops
the field, and never calls the service, as long as it includes
Silo-Server/silo-server#2502; an older host refuses to install such a plugin
as a bare binary. Hosts read the flag from the capability metadata stored when
the plugin was installed or updated, so it takes effect after the plugin is
next updated on a host that reads it. A host on an SDK older than v0.13.1
decodes that stored metadata strictly, so it could reject metadata a newer
host stored with the flag; such a host must upgrade before plugins set it.

`IssueTrackerMessages` is declared by
`IssueTrackerDescriptor.relays_messages`, a plain `bool`. Hosts call it only
for an `issue_tracker.v1` capability that sets the flag, and
`ServeManifestWithOptions` refuses to start a plugin whose flag and
`runtime.WithIssueTrackerMessages` server do not come together. A tracker
built before the service never sets the flag and is never called for
messages. The flag, `categories` and `reports_status_generations` are new
fields of `IssueTrackerDescriptor`, which v0.38.0 introduced with
`issue_tracker.v1`. A host on v0.38.0 or v0.39.0 reads a manifest or stored
capability metadata that sets them and drops them: it never calls the service, files
every category, and settles lost status changes without generations. Hosts
older than v0.38.0 don't know the capability at all.

`ConfigurationChecks` (v0.32.0) is declared by the manifest metadata key
`"configuration_check": true`. Hosts call it only for plugins that declare the
key, so a host that predates the service ignores the key, and a plugin built
before it keeps the host's built-in probes.

`ConfigSchema.check_before_save` and `destination_fields`, and the
`edited_key`, `before_save`, `options_by_field` and `field_errors` of a
configuration check, are additions after v0.41.0. An older host ignores them: it
stores an entry without asking, offers no choices for a `dynamic_options` field
of global configuration, and shows only `message`. A plugin must therefore still
refuse unsuitable settings when it uses them.

`EpisodeOrders` (v0.37.0) is declared by the `metadata_provider.v1` capability metadata
key `"episode_orders": true`. Hosts call `ListEpisodeOrders`, and set
`GetSeasonsRequest.ordering` and `GetEpisodesRequest.ordering`, only for
capabilities that declare it: an older plugin ignores `ordering` and would
answer with its default order. The key lives in the capability's free-form
`metadata`, which `convert.CapabilityRecordsFromManifest` and
`convert.DecodeCapability` have carried whole since v0.4.0, so a host that
predates `EpisodeOrders` keeps it unchanged wherever it reads a manifest (a
binary's, an archive's, the startup comparison and stored capabilities) and
never acts on it. `ServeManifestWithOptions` refuses to start a
plugin that declares the key without `WithEpisodeOrders`. `EpisodeOrder.kind`
is an open vocabulary (`aired`, `dvd`, `absolute`, `digital`, `story_arc`,
`production`, `tv`, `alternate`); hosts treat a kind they do not recognize
like `alternate`. A plugin answers `NOT_FOUND` for an `ordering` it does not
recognize, so a host can fall back to the default order when a provider drops
an order. `EpisodeRecord.absolute_number`, `default_season_number` and
`default_episode_number` are `optional` because season 0 holds specials.

The [request fulfillment companion](request-fulfillment.md) uses
`RequestRouterDescriptor.fulfillment`. Hosts that understand revision 1
can select the new service for a new request. An absent descriptor or a host
that ignored it retains the legacy protocol. An operation that was already
submitted must keep the original service through status checks and retries.
A host that installed a plugin before it could store this descriptor needs
to refresh the installation before using the companion.

Revision 1 plugins can optionally advertise `results.v1` in the fulfillment
descriptor’s `features`. A supporting host sends a present `FulfillmentHost`
when describing, validating, planning and submitting. An empty message
advertises no file facts. Older hosts omit the message. The plugin must
preserve safe original behavior for those callers. An upgraded host checks
the installed feature declaration before using the extension, since an old
binary may ignore unknown fields. If support disappears while work is pending,
retain its result and recovery bindings and wait for a compatible provider.
Never downgrade a saved operation to get it through dispatch.

An earlier `results.v1` host using `ValidateResults` on a direct submission
rejects the entire batch if a `no_write` refusal lacks the planned owner
binding. Set `SubmitRequest.accepts_no_write` only on negotiated calls that
use `ValidateSubmitResults` for direct replies. Keep using `ValidateResults`
for status observations. A host using the original validator must leave
the flag off.

When the flag is absent or false, the provider omits only the unresolved
target. The Go runtime enforces this for plugins registered through
`WithRequestFulfillment`. This lets an older host save every other order
in the reply. A provider built before the flag existed may ignore it. If
the host cannot validate a reply, reconcile unconfirmed targets through
`GetStatus` on the original service. Losing an acknowledgement never
authorizes a second submission.

## Presence-Sensitive Optional Fields

Some contract fields use proto3 `optional` because absence and zero have
different meanings. Current examples are `WatchSyncEvent.list_position`,
`GetImagesRequest.season_number`, and `ImageRecord.season_number`.

Consumers must check presence (`nil` pointer in Go or `HasField` in reflective
APIs), never infer it from the numeric value. Calling
`GetSeasonNumber() != 0` silently conflates "no season scope" with "Specials
(season zero) requested."

`AuthenticateResponse.email_verified` (added in v0.22.0) is `optional bool`:
unset means the provider did not say, and an explicit `false` means the
provider reports the address unverified. Check presence before trusting an
email for account matching.

`AuthenticateResponse.refresh_state` is a message field. Unset keeps the state
the host stored for the account; an explicitly empty Struct clears it. The
same rule applies to `CheckAccountResponse.account.refresh_state`.

`AuthenticateResponse.group_membership` (added in v0.39.0) is a message field
because `repeated string groups` can't tell "in no group" from "groups not
read". Unset means the membership is unknown for this answer, including from
every plugin built before v0.39.0; a present message with no groups means the
plugin verified the person is in none. Check presence before acting on it, and
never fall back to `groups` for an access decision.
`CheckAccountRequest.group_membership_required` is a plain `bool`: hosts built
before v0.39.0 never send it, and plugins that predate it ignore it, so hosts
should rely on it only for plugins whose capability declares
`"group_membership": true`.

Watch-sync rating fields (`WatchSyncEvent.rating` and
`WatchSyncRemoteRatingState.rating`) are deliberately plain `int32`. Valid
ratings run from 1 to 10, so zero never carries a rating and no presence check
is needed.

`WatchSyncAuthenticatedContext.connection_settings` (added in v0.24.0) is a
map, so it has no presence: a host that predates it sends an empty map. A
plugin must treat a missing key as the setting's default rather than as an
error. A host skips a declared setting whose type it does not know, including
one an older SDK decoded as `UNSPECIFIED`, and sends no value for it.

`RequestDescriptor.seasons` is a repeated field, so it has no presence: an
empty list means the whole series, and season `0` in a non-empty list means
Specials. A plugin built before the field existed decodes it as an unknown
field and fulfils the whole series. Because the plugin cannot say so on the
wire, the host decides who may receive a season-only request from the
manifest's `RequestRouterDescriptor.supports_seasons` flag instead. An absent
descriptor means the flag is false.

`RequestDescriptor.season_details` (added in v0.34.0) is a repeated field, so
it has no presence: a host that predates it, a whole-series request, and a
request made before the host stored the details all send an empty list. A
plugin then matches `seasons` by number, as before. The list may leave out
seasons in `seasons`, so a plugin finds each detail by its `number`, not its
position. A season with no detail, a detail with an empty `first_air_date` or
an `episode_count` of 0, and a detail that matches no episode in the plugin's
service are matched by number too, and so is season `0` (Specials) whatever
its detail says. When fewer than `episode_count` episodes match, the season is
the ones that do. A plugin built before the field existed ignores it.

`TargetStatus.progress` is a message field, so its presence is the `nil` check.
Unset means the target has nothing in flight, and the host clears the progress
it stored for it. A set `progress` must carry a `phase`: the host counts one
with an empty `phase` and a `bytes_total` of 0 as unset. With a `phase`, a
`bytes_total` of 0 means at least one of the target's distinct downloads has no
known size yet. `bytes_left` is then 0 too, so the host shows no percentage
rather than an overstated one.
`estimated_completion` is unset when no download has an estimate. Plugins
built before the field existed never set it, so the host refreshes progress
every minute only when the manifest declares
`RequestRouterDescriptor.reports_download_progress`, and then only for a
`downloading` target whose last status carried `progress`. The host ignores
`progress` from a plugin that does not declare the flag. The regular reconcile
pass notices progress first, and a target
whose `progress` comes back unset returns to that cadence.

`RequestRouterDescriptor.wording` is a message field read from the manifest.
Hosts built before it existed ignore it: every SDK version drops unknown fields
when it loads a manifest, and from v0.13.1 also when it decodes stored
capability metadata, so only a host older than v0.13.1 that reads metadata a
newer host stored could reject it. An absent wording, or any empty value in it,
means the host's own neutral words. Plugins can therefore declare wording
without raising their minimum host version.

`RequestRouterDescriptor.api_key_optional` and `base_url_optional` (added in
v0.26.0) are plain booleans, so they have no presence: unset, or an absent
descriptor, keeps the behaviour hosts had before the flags existed. The host
skips a connection without an API key, and its admin form asks for a key and a
base URL. Hosts that predate the flags drop them as unknown fields when they
install a plugin archive, so a plugin that sets `api_key_optional` gets
requests without a key only from a host that reads it. Silo reads a bare
plugin binary's manifest strictly, so a Silo host that predates the flags
refuses to install a binary that declares them; install it from an archive
there (Silo-Server/silo-server#2436). Hosts read the flags from the capability
metadata stored when the plugin was installed or updated. A host built on an
older SDK stored that metadata without them, so they take effect after the
plugin is next updated on a host that reads them.

`RequestRouterDescriptor.requester_options` is a repeated message field read
from the manifest. Empty, or an absent descriptor, means requesters choose
nothing, which is the behaviour hosts had before the field existed. Hosts that
predate it drop it as an unknown field when they load a plugin archive's
manifest, which every SDK version does, and never offer the choice, so a
plugin can declare options without raising its minimum host version. Two
decoding paths are stricter. Silo reads a bare plugin binary's manifest
strictly, so a Silo host that predates the field refuses to install a binary
that declares it; install it from an archive there. And a host built on an SDK
older than v0.13.1 rejects stored capability metadata that carries a field it
does not know, so in a cluster that shares one database, upgrade such nodes
before a plugin that declares options is installed. The plugin's RPCs do not change: a host
that reads the field passes a requester's or approving admin's pick as a key of
`RouterConnection.config`, where the plugin already reads the admin's value.
Hosts read the field from the capability metadata stored when the plugin was
installed or updated, so it takes effect after the plugin is next updated on a
host that reads it.

`MetadataItem.overview_language` and the `title_language` and
`overview_language` fields on `SeasonRecord` and `EpisodeRecord` (added in
v0.29.0) are plain strings, like the older `MetadataItem.title_language`.
Empty means the text is in the requested language, or the plugin cannot tell;
hosts read every plugin built before the fields existed that way. A plugin
sets one when the provider had no text in the requested language and it
returned another language's text instead, such as a record's original-language
overview. Hosts rank that text below another provider's text in the requested
language and may replace it with text fetched in a fallback language. Hosts
that predate the fields ignore them.

`MetadataItem.localized_titles` (added in v0.43.0) lists a movie's or series'
title in every language the provider has one for, whatever language the host
requested. Empty means the provider has none or the plugin predates the field.
Hosts that predate it ignore it. Do not send these titles as `title_aliases`
instead: a host may use an alias in the requested language as the item's main
title, and it ignores region tags when matching languages.

`MetadataItem.localized_descriptions` (added in v0.44.0) lists a movie's or
series' overview and tagline in every language the provider has either for,
whatever language the host requested. Leave a missing one empty instead of
filling it with another language's text. Empty means the provider has none or
the plugin predates the field. Hosts that predate it ignore it, and a host may
keep only the languages it needs.

The marker fields added in v0.30.0 are plain scalars, so they have no
presence. A host that predates them sends an empty `file_hash`, a `file_size`
of 0, `accepts_absent` false, and submissions without `source`, `algorithm`,
`confidence`, or `absent`. A marker provider must not return a
`MarkerSegment` with `absent` set unless the request's `accepts_absent` is
true: an older host reads a segment without bounds as covering the whole
file. See [marker-provider.md](marker-provider.md).

`SeasonRecord.backdrop_path` (added in v0.31.0) is a plain string, like
`poster_path`. Empty means the provider has no landscape art for the season,
which is how hosts read every plugin built before the field existed. A host
that reads it may clear a season backdrop an earlier refresh stored when every
season provider answers without one, unless an admin locked the series'
artwork, so a plugin should leave it empty only when the provider really has
no season backdrop. Hosts that predate the field ignore it. The season-scoped
`GetImages` gallery is unchanged: an `ImageRecord` of type backdrop with
`season_number` set already offers a season backdrop for picking.

A season-scoped `GetImagesRequest` is a scope, not a guarantee. Plugins that
can filter by season should do so, and plugins should populate
`ImageRecord.season_number` whenever the season is known. Hosts must bucket and
verify images by the per-image field rather than assume a filtered response.

## Runtime Compatibility

- `silo_api_version` is the coarse runtime compatibility gate between Silo and a plugin binary.
- Host installs should reject incompatible API versions before runtime startup.
- A plugin binary should return the same manifest shape that Silo installs, except that binaries may compute their checksum dynamically at runtime.
- From this version, `convert.DecodeCapability` ignores fields and enum values it does not know, so a server node built on this SDK or later, in a mixed-version cluster sharing one database, still loads capability metadata written by a newer SDK; it only loses the parts added after its own SDK version. Nodes built on an earlier SDK decode strictly and reject such metadata, so upgrade every node past them before installing plugins that publish newer fields.

### Idle stops

`PluginManifest.stay_running` (v0.33.0) is a plain `bool`, so absent and
`false` both leave idle stops on, and protobuf leaves a `false` value off the
wire.

A plugin that sets it to `true` needs a Silo host that includes
Silo-Server/silo-server#2502. Before that change, Silo read a bare plugin
binary's manifest strictly and refused to install one with a field it did not
know. It installed such a plugin from an archive, but then stopped it at start:
the installed manifest had dropped the field, while the copy the plugin
reported over gRPC kept it, so the two did not match.

A host with #2502 but an SDK older than v0.33.0 installs and starts the plugin
and ignores the field, so it applies its usual idle-stop rule. The field takes
effect only on a host that both stops idle plugins and reads it; on a host that
never stops idle plugins, it changes nothing.

### New capability types

Manifest validation refuses a capability type its SDK doesn't know, and it
refuses the whole plugin, not only that capability: an older host fails to
install or load it with `plugin capability "<id>": unknown type "<type>"`.
A plugin that declares a newer type, such as `notification_channel.v1`,
`issue_tracker.v1` or `request_system.v1`, therefore needs a host built on an SDK that knows it. Ship
a new capability type in its own plugin rather than adding it to one that must
keep working on older hosts.

### Request systems

[`request_system.v1`](request-system.md) lets a plugin run requests. A host
must support the capability: it serves `RequestSystemHost`, stores the records
and enforces permissions. No released Silo version does yet. `RequestSystem`
and `RequestSystemHost` are new services, so existing plugins and hosts do not
change. A plugin on a host without `RequestSystemHost` gets
`runtimehost.ErrRequestSystemUnsupported`. The descriptor's `revision` may be
newer than the validating SDK knows.

### Watch-sync batch size

`WatchSyncProviderDescriptor.max_batch_size` accepts 1 to 1000 from v0.27.0;
earlier releases accept 1 to 100. The value bounds every `ApplyEvents` call
(watched history, watchlist, favorites, and ratings) and sets the page size a
host asks for in `ListRemoteState`, so a plugin that raises it should handle
batches and pages of that size for every flow it declares. Manifest validation runs in the host when it
installs or loads a plugin and in the catalog tooling when it publishes one, so
a plugin that declares more than 100 needs both built on v0.27.0 or later. An
older host refuses to install or load it.

## Go Support

The supported public authoring path today is Go-only.

The protobuf and gRPC contracts are the long-term compatibility source of truth, but non-Go authoring is not an official support target in this release.

## Self-Describing Binary Guidance

If a plugin should be installable by direct binary upload:

- embed a manifest template in the binary
- compute the executable checksum at runtime
- return that populated manifest from `Runtime.GetManifest`

This keeps the plugin installable without requiring external repo state at upload time.
