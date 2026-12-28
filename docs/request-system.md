# Request systems

A `request_system.v1` plugin runs media requests end to end. The plugin decides what users can ask for, how each request is displayed, and how it is fulfilled. The host stores request records, enforces permissions and limits, and renders requests across all Silo clients. Only one request system is active on a server at a time.

Hosts must support `request_system.v1`, which no released Silo version includes yet. A host built on an older SDK refuses to install a plugin that declares it; see [compatibility](compatibility.md#new-capability-types).

## Who decides what

| The plugin | The host |
| --- | --- |
| What users can request and which options appear | Who is making the request |
| Every write to a request record | Record storage, IDs, revisions, and timestamps |
| Phase, label, detail, parts, and available actions | Which actions and options each user can see |
| Which permissions a record requires | Who holds permissions, their limits, and approval state |
| Calls to external services | Library state and notification delivery |

A plugin can enforce stricter rules than the host, never looser ones. Blocked accounts, blocked profiles, and titles above a profile's content-rating limit never reach the plugin.

The host serves title badges and request lists directly from stored records without calling the plugin. Requests remain visible even when the plugin is offline.

## Declaring and serving

Declare the capability in the manifest:

```json
{
  "type": "request_system.v1",
  "id": "requests",
  "request_system": { "revision": 1 }
}
```

The `request_system` descriptor is required. A manifest can declare at most one `request_system.v1` capability, and its `id` must be a path-safe lowercase slug.

Register the server with `runtime.WithRequestSystem`:

```go
runtime.ServeManifestWithOptions(manifest, version, runtime.CapabilityServers{},
    runtime.WithRequestSystem(server))
```

Startup fails if the manifest declares `request_system.v1` without `WithRequestSystem`, or if `WithRequestSystem` is passed without the capability.

Set `whole_series_only` on the `request_system` descriptor if every series request covers all regular seasons, so hosts and clients hide per-season request actions. Leaving it off keeps per-season choices enabled for plugins that handle series.

## Calls

The plugin implements `RequestSystem`:

| Call | Purpose |
| --- | --- |
| `Describe` | Reports supported media types, display headings for custom types (`media_type_names`), plugin permissions, and readiness. Must not write state or wait on external services. |
| `Act` | Handles one user action: create, approve, decline, cancel, retry, or a plugin-defined action. |
| `Handle` | Processes up to 50 events covering library, account, and watchlist changes, plus records whose `due_at` has passed. |
| `FindTitles` | Searches for titles of media types other than movies and series, or looks one up by external IDs. Must not write state. |

Each Silo server runs its own copy of the plugin. Because another server may save updated settings, the host can call `Configure` again while the plugin is running. Replace your in-memory settings with the ones delivered by `Configure`.

The host exposes `RequestSystemHost` to installations that declare `request_system.v1`. Access it through `runtime.Host().RequestSystem()` after checking that `runtime.Host()` is not nil:

| Method | Purpose |
| --- | --- |
| `GetRecords` | Reads up to 100 records by ID, including private `data`. |
| `FindRecordsByTitle`, `FindRecordsByUniqueKey` | Returns every matching record, newest first. |
| `ListRecords` | `ListRecords(ctx, openOnly, pageToken)` returns up to 100 of the plugin's own records per page, newest first, with private `data`. It never returns another plugin's records. |
| `Commit` | Applies up to 50 creates, updates, and deletes atomically. |
| `LibraryFacts` | Returns server-wide library holdings for up to 50 titles: seasons, episodes, quality, audio languages, and air dates, or `untracked` for types Silo does not find in its libraries. Use this for fulfillment decisions, never for user display. |
| `LibraryFactsFor` | Returns the same facts filtered to what a specific account and profile may see. |
| `Notify` | Sends a notification about a record to the requester or to approvers. |

Records can be listed or found by title or unique key, nothing else.

On a host that does not support `RequestSystemHost`, every method returns an error matching `runtimehost.ErrRequestSystemUnsupported` via `errors.Is`.

### Acting

`Act` returns one of five results:

- `form`: more input is needed. Write nothing.
- `done`: the change was committed. Return the affected record IDs.
- `invalid`: one or more submitted form values failed validation.
- `refused`: a machine code and a user-facing message. Use `requestsystem.RefusedRequested` and `requestsystem.RefusedAvailable` when they apply so clients that do not display plugin copy can handle them.
- `stale`: the record changed after the user loaded it.

For a `CREATE` call on a series, `title_seasons` lists the seasons the host knows about, which you can offer in a `multiselect` field. `seasons` contains any seasons the client already selected. For movies and series, `title_facts` provides title details from the host, such as genres, original language, whether the title is anime, and the status of a series. It is unset for other media types or when the host could not look up the title.

When `preview` is true, return only a form and write nothing. When `interactive` is false (such as a watchlist addition where `origin` is `watchlist`), no user is present to fill out a form, so apply your defaults or refuse.

`act_token` binds your `Commit` call to the acting user and action. Pass it to `Commit` while handling `Act`. The token expires as soon as the call finishes; never store, log, or forward it.

`idempotency_key` identifies a retried request and carries no identity information. When `Act` finishes with `done`, `refused`, or `stale` (or commits before failing), the host returns that saved result for retries using the same key. If `Act` returns `form` or `invalid`, or fails without committing, a retry reaches the plugin again.

Keep `Act` fast. Commit the user's decision and defer external service calls to `Handle` so a disconnected client cannot strand an order.

### Forms and display

Clients render forms and records from the data the plugin returns; plugins ship no UI for requests. Clients support:

- Forms with a title, a submit label, and fields of type `select`, `multiselect`, `toggle`, `text`, or `info`, including help text, default values, and options. Setting `reloads` on a field tells the client to fetch a fresh form when its value changes.
- Records with a title, phase, label, detail, reason, progress parts, and action buttons with an optional `primary` or `danger` style and confirmation text.

`viewer.vocabulary` reports the highest form vocabulary version the client supports (currently 1). Clients skip optional fields of unknown types, direct the user to the web app for unknown required fields, and ignore unknown button styles. Before returning a form or record to the client, the host strips any option or action whose permission the user lacks.

## Records and phases

Only the plugin writes request records. The host sets `id`, `revision`, `account_id`, `profile_id`, `approval`, `created_at`, `updated_at`, and `origin`. It sets `origin` from `Act` (`direct` or `watchlist`), or leaves it empty for older records with an unknown source. The plugin sets the `failed` boolean true only when a record enters `ENDED` on failure, clears it on retry, and leaves it false for cancellations and declines.

Creating a record requires an `act_token`, and the host assigns ownership to the acting user. Once created, `title` and `seasons` cannot change. Updates identify a record by `id` and `revision` and replace all plugin-owned fields, so read the current record, modify it, and send the full record back.

When the host rejects a `Commit` batch, it returns a `RequestCommitProblem` with a nil error and writes nothing:

| Problem | Meaning |
| --- | --- |
| `STALE` | A record's revision no longer matches. Read the record again. |
| `DUPLICATE` | An open record already holds one of the unique keys. |
| `PERMISSION` | The user lacks a named permission, or the permission was not declared. |
| `LIMIT` | The user has reached their request limit for the window. |
| `APPROVAL` | The record is still waiting for approval (or was declined). |

A write that violates the contract returns an `INVALID_ARGUMENT` error instead and cannot succeed on retry. Examples are changing a title or its seasons, moving a delivered record to anything but `DONE` or `REMOVED`, and reopening an `ENDED` record without a user acting on it. Each `act_token` allows one commit. Repeating that commit returns the same records; a different one returns `FAILED_PRECONDITION`.

`phase` is the standard state every client understands, while `label` holds custom text. Leave `label` empty when the phase and approval state already describe the status, such as waiting for approval, done, or removed, so each client uses its own translated label. Do the same for an action's `label`, so each client uses its own label for the action's kind. Only actions of kind `OTHER` require a `label`.

| Phase | Meaning | Open |
| --- | --- | --- |
| `WAITING` | Waiting for approval, votes, or a release | yes |
| `WORKING` | Fetching or processing | yes |
| `ATTENTION` | Needs manual intervention | yes |
| `DONE` | Delivered | no |
| `ENDED` | Declined, canceled, abandoned, or failed | no |
| `REMOVED` | Delivered earlier and later deleted | no |

At most one open record can hold a given unique key. Use unique keys to prevent duplicate orders across users or servers. Moving a record out of the open phases releases its keys.

`data` holds up to 64 KiB of plugin-private bytes, stored encrypted by the host. All other record fields are used by the host or shown to users.

## Other types of title

`media_types` in `Describe` can be `movie`, `series`, or any other lowercase word such as `audiobook` or `music` (1 to 64 lowercase letters, digits, dots, dashes, or underscores, excluding `all`). Every type other than `movie` and `series` needs a heading in `media_type_names`, such as `"Audiobooks"`. `seasons`, `title_seasons`, and `title_facts` stay for movies and series only.

Silo looks up movies and series itself. For every other type, it calls `FindTitles` with either a `query` a person typed or a `title` holding external IDs from an earlier answer. Return up to 50 matches: the `title` (external IDs by provider, name, and optional year and `creator`, such as the author or artist), and optional `description`, https `image_url` (clients load it directly from there), and `content_rating`. `FindTitles` must not write state. Silo looks the title up again by its IDs before every request instead of trusting the client, and stores the title the plugin returned. A title without a rating is hidden from profiles with a rating limit. Silo has no search screen for other types yet: the server API can search them, but no Silo client shows it.

Silo finds `movie`, `series`, `audiobook`, and `ebook` titles in its libraries by external ID. For any other type, `LibraryFacts` sets `untracked`: `present` then says nothing, no `library_changed` comes, and the plugin decides by its own service when the request is done. A book's removal is reported only after Silo has seen the book in the library.

## Permissions

Three permission keys are shared across request systems: `request`, `request.4k`, and `request.approve`. Their settings carry over if an administrator switches plugins. Plugin-specific keys must be 1 to 64 lowercase letters, digits, dots, dashes, or underscores, must not start with `request.`, and belong only to your plugin.

Declare permissions in `Describe` with a key, name, description, media types, and suggested level. Declaring a permission never grants it. An administrator can accept suggested levels once during initial setup; permissions added in later versions start off.

Users hold each permission as off, needs approval, or allowed, with an optional count limit over a day window tracked separately per media type. Administrators can also set access, approval, and limits for the basic `request` permission per media type. `viewer.grants` lists what the user holds for the title's media type in the current call, including any per-type `request` setting, so you can tailor forms. The host checks permissions again during `Commit`.

A declined or failed request frees its limit slot. A request withdrawn by the requester keeps its slot so users cannot bypass limits by requesting and canceling repeatedly.

List every permission a record requires in `permissions`, and set `permission` on gated form options and actions. The host always applies `request` automatically. Because the host cannot inspect what you order from an external service, any record that can fetch 4K must include `request.4k`; omitting it bypasses the administrator's rules. Every `OTHER` action must name a permission.

## Rules

Administrators can make rules such as "send anime to its own server" for any request plugin. Silo owns the rules: the list, its order, the conditions, the matching, and the editor. The plugin only says what a rule can set.

Set `supports_rules` in the `request_system` descriptor and register the `RequestRules` service with `runtime.WithRequestRules`:

| Call | Purpose |
| --- | --- |
| `RuleForm` | Returns the fields a rule for this media type can set, given the values entered so far, along with any field errors. Set `reloads` on any field that changes other fields, such as a server with its own folders. When `before_save` is true, also reject missing or unsuitable values. |
| `DescribeRules` | Returns a one-line summary for each rule in the list, plus a `problem` message for any rule that can no longer be followed (such as one naming a removed server). `outcomes` describes how a request would be handled if all of the given rules matched it; Silo displays this when an administrator tests a title. The rule list waits at most five seconds for this call. Answer from settings and cached data; if you call an external service (for example, to look up a quality profile name), set a short timeout and answer without that lookup if it fails or times out. |

Each `Act` call except `CANCEL` and `DECLINE` carries `rules`, listing every matching enabled rule in the administrator's order with the `values` saved from your form. The plugin decides how matching rules combine, whether the first rule that sets a field wins, an empty field defers to later rules, or dependent fields such as a folder and quality profile apply only with the server a rule selects. Explain how your plugin combines rules in each field's `help` text and reflect the result in the rule preview. In `outcomes`, set `rule_id` to the deciding rule, or leave it empty when no rule or several rules decided the outcome.

For `CREATE`, Silo matches the title and the requester. For an action on an existing record, it matches the record's title and the original requester, regardless of who performs the action, using the current rules. Silo matches against the title details from when the request was made, so a later approval or retry sees the same details even if the title's genres or rating have changed since. When Silo needs movie or series details and cannot look them up, it fails the action temporarily instead of skipping a rule.

`Handle` does not receive rules. Save what the order needs in the record's `data`, and read `rules` again when someone approves or retries. Saved rule values can outlive the settings they refer to, so if a rule names something that no longer exists, set the record's phase to `ATTENTION` instead of ordering from another service.

Movie and series rules can match on anime, genre, keyword, language, country, year, rating, and requester; movie rules also on studio, and series rules on network and series status. Rules for other media types can match on year, rating, and requester.

## Several services

The contract does not limit how many services a plugin orders from or how it chooses one:

- **Let administrators choose.** Support [rules](#rules).
- **Choose by title, user, or form.** `title_facts` describes the title, `viewer.group_ids` lists the user's access groups, and a form field can let the user choose. Save the result in the record's `data`, because `Handle` sees the record, not the user or `title_facts`.
- **Restrict choices.** Declare a permission for each version or service an administrator may want to restrict, and include it on both the form option and the record.
- **Add steps.** An `OTHER` action can do anything the plugin needs, such as its own second approval. Silo's approval still applies.
- **Settings.** `global_config_schema` declares settings that Silo renders, validates, and stores. For a list, such as one entry per server, set [`repeatable`](../README.md#settings-checks) on the entry. For settings Silo's forms cannot show, serve a page with `http_routes.v1` and save entries with `SetGlobalConfigEntry` under your own keys.

## Personal data

`viewer.email` is empty unless your `request_system` descriptor sets `uses_requester_email`, an administrator enables email sharing, and the account has an email address. Declare this flag only to match Silo users to accounts on an external service, and handle an empty value gracefully.

## Approval

The host owns `approval`. If any permission on a record requires approval, the record starts as pending and cannot move to `WORKING`, `DONE`, or `REMOVED` until approved (with one exception: a record using only `request` can move to `DONE` if the title is already in the library).

Expose `APPROVE` and `DECLINE` actions on records that need a decision; the host displays them only to users who may approve. Approval is granted only inside the `Commit` answering an `APPROVE` call through its `act_token`. Commits from `Handle` can never approve a record. The host rechecks access when a waiting record moves to `WORKING`.

## Events

`LibraryTitleFacts.episode_metadata_incomplete` signals a known episode list gap or an aired regular season with no episode rows. While it is true, wait before treating a whole-series request as complete, and check explicit season requests independently. Verify requester visibility with `LibraryFactsFor`, and re-evaluate when `library_changed` arrives.

`Handle` delivers events up to 50 at a time. The host retries unacknowledged events until their IDs appear in `handled_ids`, and events can arrive out of order. Always read the latest record before updating it. Acknowledge unknown event kinds, because newer hosts may add new ones. Do not acknowledge an event whose commit returned a problem, or the change is lost.

| Event | Action |
| --- | --- |
| `library_changed` | Call `LibraryFacts` and update affected records for that title. |
| `record_due` | Continue background work for the record. |
| `person_removed` | Stop external work for that user; the host deletes their records and private `data` before the event arrives. |
| `watchlist_removed` | Decide whether to cancel any open request. If you cancel one, acknowledge the event only after the commit that ends the request. The host counts a request as withdrawn, and keeps its place in the limit, when it ends while the event is still waiting. |

On `person_removed`, you can no longer read which external orders belonged to that person; orders already placed stay with the external service, so keep your own list outside the records if you must cancel them.

## Deletion

Deleting a record leaves minimal profile-scoped movie and series TMDB keys on the host to prevent automatic watchlist resubmission.

The host delays reporting a removal until a title, season, or file has stayed missing past its grace period, preventing file upgrades from looking like deletions. `LibraryFacts` reflects live library state, so a file being replaced can appear missing immediately. In `LibraryFacts`, `settling` is true on a title while a copy the plugin was told about is missing and may still return or be replaced. Leave delivered records unchanged while `settling` is true. The host sends `library_changed` once that is decided, even if nothing was lost. Once a removal is confirmed, move the delivered record from `DONE` to `REMOVED`. Users can then request the title again. Never re-request deleted titles automatically.

## Crash recovery

Assume the plugin process can exit at any point. Follow this sequence before writing to an external service:

1. Commit your intent first: set phase to `WORKING`, save which server or account you are ordering from and any lookup details in `data`, and set `due_at` later than the external call can take. The host rejects `WORKING` while approval is pending, preventing orders on records that need re-approval. Call the external service only after this commit succeeds.
2. Call the external service.
3. Commit the result.

If the plugin crashes between steps, the host delivers a `record_due` event to `Handle` once `due_at` passes. Check the server or account saved in `data` for an existing order, because settings may have changed. Finding no order does not prove there is none: the service may have accepted it and not show it yet. Send the order again only if the service itself refuses or merges duplicates. Otherwise keep the record, set phase to `ATTENTION`, and let a person decide. Keep `due_at` set on any record that still needs polling or follow-up, and clear it once work finishes. Acknowledging `record_due` clears `due_at` if you did not change it, so commit a new `due_at` when you want another callback.

The host checks access and approval when a record enters `WORKING`, and skips those checks while it stays in `WORKING`. Before making a later external change that an administrator might have disallowed in the meantime, move the record back to `WAITING` and restart from step 1.

## Validation helpers

`pkg/pluginsdk/requestsystem` exports the shared permission keys, contract limits, `OpenPhase`, and shape checks shared by plugins and hosts: `ValidateDescription`, `ValidateFoundTitles`, `ValidateRuleForm`, `ValidateRuleDescriptions`, `ValidateMediaType`, `ValidateActionResponse`, `ValidateRecordWrite`, and `ValidateNotification`. Run these in your tests. They validate message shape, field lengths, and required values; the host still enforces declared permissions, limits, approval, revisions, and unique keys.

String limits: names, labels, and form titles allow up to 120 characters; details, reasons, messages, help text, and title names allow up to 500 characters.

## Importing built-in settings

A plugin migrating saved settings from an earlier router release can offer one-time setup through the optional `RequestImport` service (`PlanImport`). Set `import_from_router` on `request_system` to the plugin's former router capability ID and register the service with `runtime.WithRequestImport`. Both must be set together, and the manifest must omit any live `request_router.v1` capability.

`PlanImport` only translates settings and must not save state, contact services, or place orders. Return one `ImportedConnection` per input connection and one `ImportedRule` per non-fallback route, folding any fallback route into the connection settings. The host supplies each connection's original `url` and `api_key` on the same server, so each target `global_config_schema` entry must set `check_before_save`, include `url` in `destination_fields`, and mark `api_key` as secret. The host refuses imports when existing settings or provisioned fields would mix ownership. If routes reference another router or conversion is ambiguous, return empty lists and a plain-English `problem` without credentials or addresses.

On `record_due` events, `RequestEvent.requester_email` carries the requester's email only when `uses_requester_email` is declared and an administrator allows sharing. Never store or log it.
