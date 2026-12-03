# Issue trackers (`issue_tracker.v1`)

Users report issues with a movie, series, season or episode in Silo: bad
video, audio out of sync, wrong subtitles, wrong metadata, the wrong version or
edition. Silo keeps every report itself, with its reporters, history,
notifications and an admin queue, and works with no tracker at all. An
`issue_tracker.v1` plugin lets an administrator mirror those issues to an
outside tracker, such as Seerr: the host files each issue there, reads its
status back, and changes its status there when an admin acts in Silo.

Silo stays the system of record. Only status is mirrored, as open or resolved;
comments stay in Silo. Proto: `proto/silo/plugin/v1/issue_tracker.proto`.

## Declaring the capability

```json
{
  "type": "issue_tracker.v1",
  "id": "seerr",
  "display_name": "Seerr",
  "description": "Files Silo issues as Seerr issues.",
  "issue_tracker": { "matches_reporters_by_email": true },
  "config_schema": [{ "key": "connection", "title": "Seerr", "json_schema": "...", "admin_form": { "fields": [] } }]
}
```

- `id` is a lowercase, path-safe slug. The host keys connections by plugin id
  and capability id, so keep it stable across releases.
- `issue_tracker` is optional; leaving it out means every flag is false:
  - `api_key_optional`: the plugin works without an API key.
  - `base_url_optional`: the plugin works without a base URL.
  - `matches_reporters_by_email`: the plugin can file an issue as the
    tracker's own user for the reporter. Only then does the host offer the
    administrator a switch to share reporters' email addresses with this
    tracker.
- `config_schema[0]` is the connection form: the settings an administrator
  fills in beside the base URL and API key, which the host always asks for
  itself. Its values reach the plugin as `TrackerConnection.config`.

Register the service with `runtime.WithIssueTracker`. `ServeManifest` refuses
to start a plugin that declares the capability without it. One server answers
for every `issue_tracker.v1` capability in the manifest; each request names its
`capability_id`.

## Connections

The administrator creates a tracker connection in Silo and picks it as the
place issues go. At most one connection is active. The host stores the base
URL, API key and settings, encrypts the key and the settings, and passes the
connection on every call; the plugin stores no credentials. A setting the
connection form marks secret (a `secret` or password field, or a `writeOnly`
or password-format property) is never shown again after it is saved.

A plugin that also has a `request_router.v1` capability can let an
administrator reuse a request server's URL and key: the host offers it when the
request server belongs to the same plugin.

### Tracker namespace

`Validate` returns a `tracker_namespace`: a string naming
where the connection's external ids live. Two connections with the same
namespace address the same issues. Seerr uses its base URL; a GitHub tracker
would use `owner/repo`. Return it from fields alone, without a network call.

When a saved connection's namespace changes, the host stops mirroring the
issues it filed under the old one, so an old external id never reaches a
different tracker. A namespace that changes only because of formatting (a
trailing slash, letter case in a host name) therefore detaches issues for
nothing: normalise it.

## Calls

Every call is bounded by the host's deadline (30 seconds). An error returned
from any call is a temporary failure; the host tries again later.

### CreateIssue

The host files an issue when it is reported while a connection is active, and
retries until the tracker answers.

- **Idempotent on `silo_issue_id`.** A create can time out after the tracker
  filed the issue, and the host then sends the same create again. When the
  tracker already holds an issue filed for that id, return it with outcome
  `found`. The host's `message` ends with the line `Silo issue <silo_issue_id>`,
  and the host removes any such line from the reporter's text, so a tracker
  that keeps the message can be searched for it. Match the message's last
  line exactly, not a line anywhere in it; a tracker with its own field for an
  outside id is better still. Otherwise keep the id somewhere else you can
  search.
- **Outcomes:** `created`, `found`, `unsupported_target` and `retry`. `created` and `found` carry `external_id`
  and `status`; `external_url` is optional and shown to administrators.
- **`unsupported_target`** means this tracker cannot take this title, for
  example because Seerr has no media row for it. The host keeps the issue in
  Silo, shows your `message` to administrators, and asks again once a day for
  seven days; an administrator can also send it again by hand.

`TrackerIssue` describes the issue:

| Field | Meaning |
|---|---|
| `target_kind` | `movie`, `series`, `season` or `episode` |
| `title`, `year`, `ids` | the movie's, or the series' for every other kind; `ids` keyed by `tmdb`, `tvdb`, `imdb` |
| `season_number` | for seasons and episodes, in the order `numbering` names, and absent otherwise; 0 is Specials |
| `episode_number` | for episodes, in the same order, and absent otherwise |
| `episode_title`, `episode_ids`, `episode_air_date` | for episodes, so a tracker that numbers the series differently can find the same episode |
| `numbering` | the provider whose season order the numbers follow (`tmdb`, `tvdb`, ...), or empty when the host can't tell |
| `category` | `video`, `audio`, `subtitles`, `metadata`, `version` (wrong version or edition) or `other`; treat an unknown value as `other` |
| `version_label` | the version the issue is about, such as "Director's Cut · 2160p HDR · HEVC"; empty for all versions |
| `message` | plain text for the tracker: the reporter's words, where in playback, the version, a short technical line. It already names the reporter and the target |
| `reporter` | the first reporter's display name, and an email only when the administrator turned matching on |

When your tracker's numbering might differ from `numbering`, check the episode
against the tracker's own data (by provider id, air date or title) before
filing it as one episode. When you can't confirm it, file the whole series and
let the message name the episode.

### FindIssue

`FindIssue` takes the same `TrackerIssue` as `CreateIssue` and only reads: it
never files anything. The host calls it when a create's answer was lost and
the issue was closed in Silo since. A copy you find is then closed in the
tracker too, so the closed issue doesn't stay open there.

- **`found`** carries `external_id` and `status`, as `CreateIssue` answers
  them. Find the issue the same way a repeated create does.
- **`not_found`** means the tracker holds no issue filed for that id,
  including when it can't take the title at all. Answer it only on positive
  evidence: the host then forgets the create, and a copy you missed stays
  open in the tracker. That includes a create still in progress: the host
  gives up on a call after its deadline, so if your plugin can keep filing
  after that, settle that create before answering, or answer `retry`.
- **`retry`** (or an error) when you can't tell; the host asks again later.

### GetIssues

The host asks about at most 100 external ids per call, taking issues in the
order it last asked about them, the longest unchecked first. It checks every
open issue it mirrors, and a closed one for 30 days after it closed, so a reopen in the
tracker within that time is seen. After that, a closed issue is checked again
only once it reopens in Silo.

Answer each id with outcome:

- `found` and `status` `open` or `resolved`;
- `missing` only when you have confirmed the issue no longer exists. Never
  answer `missing` because a lookup failed: after two `missing` answers in a
  row, the host stops mirroring the issue for good. Some trackers answer every
  failure the same way (Seerr's `GET /issue/{id}` returns the same 500 for a
  missing issue and a database error), so confirm another way;
- `error` when you can't tell. An id you leave out counts as `error`.

### SetIssueStatus

The host opens or resolves an issue when an administrator, or the reporter,
changes it in Silo. Silo's dismissed state is `resolved` in the tracker.
Answer `done` once the tracker has the status, or `missing` under the same
evidence rule as `GetIssues`. Stop the change when the call's deadline passes:
the host may send a newer status after it gives up, and an older one that
lands later reads as a change made in the tracker. For ten minutes after a
newer push replaces one it couldn't confirm, the host takes the tracker
showing the older status as that late landing and sends its own status again.

### TestConnection and Validate

`TestConnection` contacts the tracker with the connection's address and
credentials and answers `ok` or a `message` for the administrator. `Validate`
checks the settings without contacting anything, returning `field_errors`
keyed by setting or a `form_error`, and the `tracker_namespace` when the
connection is valid.

## How the host mirrors status

- The host tries a create or a status change right after it happens in Silo,
  and again on a backstop pass every minute, backing off from 5 minutes to an
  hour after failures. A create that keeps failing shows to administrators as
  failed, with a Retry; a status change for a filed issue keeps retrying, at
  most hourly, with its error shown, until it lands.
- One host process works on a given issue at a time, so your calls for one
  issue never overlap.
- A status that differs from the last one the host saw or set is a change in
  the tracker. The host applies it in Silo and tells the reporters. A
  `resolved` answer for an issue dismissed in Silo leaves it dismissed.
- When the tracker changed an issue while a change made in Silo was waiting to
  be sent, the tracker's change wins, and Silo's history shows both.

## Privacy

Send only what the tracker needs. The host composes `message` without
credentials, IP addresses or device names. `reporter.email` is empty unless
the administrator shared it. Keep the API key and secret settings out of
`message` fields and `external_url`: the host masks them in what it stores and
shows, and doesn't keep a link that carries one. `external_url` must be an http or https URL; the host drops any other. A secret setting is sent only
to the address it was saved for.

## Compatibility

`issue_tracker.v1` needs a host built on an SDK that knows it; see "New
capability types" in [compatibility.md](compatibility.md). A plugin that adds
the capability beside capabilities it already has requires that host from the
release that adds it.

## Example

[`examples/hello-issue-tracker`](../examples/hello-issue-tracker) keeps issues
on a board in the plugin's instance state, with an optional auto-resolve, so
you can watch Silo forward and sync issues without an outside service.
