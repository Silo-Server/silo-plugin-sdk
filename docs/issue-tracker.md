# Issue trackers (`issue_tracker.v1`)

Users report issues with a movie, series, season or episode in Silo: bad
video, audio out of sync, wrong subtitles, wrong metadata, the wrong version or
edition. Silo keeps every report itself, with its reporters, history,
notifications and an admin queue, and works with no tracker at all. An
`issue_tracker.v1` plugin lets an administrator mirror those issues to an
outside tracker, such as Seerr: the host files each issue there, reads its
status back, and changes its status there when an admin acts in Silo. A
tracker that declares `relays_messages` also exchanges comments through the
`IssueTrackerMessages` service: the host posts the comments an administrator
chose to share and reads the tracker's messages back onto the issue.

Silo stays the system of record. Status is mirrored as open or resolved.
Proto: `proto/silo/plugin/v1/issue_tracker.proto`.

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
  - `categories`: the issue categories the tracker takes (`video`, `audio`,
    `subtitles`, `metadata`, `version`, `other`). Empty takes every one. The
    host keeps an issue in any other category in Silo and never sends it. A
    tracker that fixes files, for example, leaves out `metadata`.
  - `relays_messages`: the plugin serves `IssueTrackerMessages`
    (`PostMessage` and `GetMessages`). Only then does the host offer the
    switches that share comments with the tracker and show its messages to
    reporters; both start off.
  - `reports_status_generations`: `GetIssues` reports `status_generation`
    for every issue it finds (see `SetIssueStatus`), 0 for one that took no
    status change from the host yet.
- `config_schema[0]` is the connection form: the settings an administrator
  fills in beside the base URL and API key, which the host always asks for
  itself. Its values reach the plugin as `TrackerConnection.config`.

Register the service with `runtime.WithIssueTracker`. `ServeManifest` refuses
to start a plugin that declares the capability without it. One server answers
for every `issue_tracker.v1` capability in the manifest; each request names its
`capability_id`. A plugin that sets `relays_messages` also registers the
`IssueTrackerMessages` service with `runtime.WithIssueTrackerMessages`:
`ServeManifest` refuses to start one whose flag and server don't come
together.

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

- **Idempotent on `filing_ref`.** A create can time out after the tracker
  filed the issue, and the host then sends the same create again, with the
  same `filing_ref`. When the tracker already holds an issue filed for it,
  return it with outcome `found`. The host keeps a `filing_ref` until the
  tracker confirms the attempt left no copy (`FindIssue` answers `not_found`,
  or `CreateIssue` answers `unsupported_target`), and only then starts a new
  one. Don't assume a `filing_ref` is random: a host may derive it, so an
  attempt restored from a backup is sent with the `filing_ref` it first had.
  A host that sends no `filing_ref` expects idempotency on `silo_issue_id`. A tracker with its own field for an outside reference
  should keep the `filing_ref` there. Otherwise, the host's `message` ends
  with the line `Silo issue <silo_issue_id>`, and the host removes any such
  line from the reporter's text, so a tracker that keeps the message can be
  searched for it: match the message's last line exactly, not a line anywhere
  in it.
- **Outcomes:** `created`, `found`, `unsupported_target`, `retry` and `held`. `created` and `found` carry `external_id`
  and `status`; `external_url` is optional and shown to administrators.
- **`unsupported_target`** means this tracker cannot take this title, for
  example because Seerr has no media row for it, and filed nothing. The host
  keeps the issue in Silo, shows your `message` to administrators, and asks
  again once a day for seven days, with a new `filing_ref`; an administrator
  can also send it again by hand.
- **`retry`** with `retry_after_seconds` when the tracker asked for a pause
  (a `Retry-After` header): the host waits at least that long. Set
  `nothing_filed` when the tracker certainly holds nothing from this attempt:
  it refused the request, or the request never reached it. Leave it unset
  when the request may have arrived, such as after a timeout. It never
  settles an earlier unconfirmed send.
- **`held`** when the tracker can't take the issue now and the host mustn't
  resend it on its own: a create that may already have filed, or one the
  tracker refuses while another of its issues on the title is open. The host
  fails the issue at once and shows your `message`; an administrator's Retry
  sends it again. Set `nothing_filed` as for `retry`.
- **`filing_unconfirmed`** is set on a create the host already sent with this
  `filing_ref` without a definite answer, so the tracker may hold the issue.
  A tracker that is idempotent on `filing_ref` can ignore it. One that isn't
  must not file again on its own: answer `found` when it can find the earlier
  copy, otherwise `held` with a message. The host fails the issue for an
  administrator; their Retry clears the flag and files again.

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
| `version` | the same version as fields, for a tracker that routes by quality: `resolution` (`4320p`, `2160p`, `1080p`, `720p`, `480p`), `width`, `height`, `dynamic_range` (`sdr`, `hdr10`, `hdr10_plus`, `hlg`, `dolby_vision`), `video_codec`, `edition`, `library_id` and `library_name`, the library the file is in, and `library_root`, the library folder that holds it, for a plugin that routes by library or folder. `library_root` is a server path: use it to decide, never send it to the tracker. Absent for all versions; a field is empty when unknown |
| `filing_ref` | the idempotency key of this filing attempt; see above |
| `message` | plain text for the tracker: the reporter's words, where in playback, the version, a short technical line. It already names the reporter and the target |
| `reporter` | the first reporter's display name, and an email only when the administrator turned matching on |

When your tracker's numbering might differ from `numbering`, check the episode
against the tracker's own data (by provider id, air date or title) before
filing it as one episode. When you can't confirm it, file the whole series and
let the message name the episode, unless filing the series makes the tracker
act on the whole series (an automated tracker that replaces files): answer
`unsupported_target` then.

### FindIssue

`FindIssue` takes the same `TrackerIssue` as `CreateIssue` and only reads: it
never files anything. The host calls it when a create's answer was lost and
the issue was closed in Silo since. A copy you find is then closed in the
tracker too, so the closed issue doesn't stay open there.

- **`found`** carries `external_id` and `status`, as `CreateIssue` answers
  them. Find the issue the same way a repeated create does.
- **`not_found`** means the tracker holds no issue filed for that
  `filing_ref`, including when it can't take the title at all. Answer it only
  on positive evidence: the host then forgets the create, and a copy you
  missed stays open in the tracker. That includes a create still in progress:
  the host gives up on a call after its deadline, so if your plugin can keep
  filing after that, settle that create before answering, or answer `retry`.
  A tracker can do that settling for you by recording the `filing_ref` as
  settled when it finds no copy, so a create that arrives late files nothing;
  the host never sends that `filing_ref` again.
- **`retry`** (or an error) when you can't tell; the host asks again later.

### GetIssues

The host asks about at most 100 external ids per call, taking issues in the
order it last asked about them, the longest unchecked first. It checks every
open issue it mirrors, and a closed one for 30 days after it closed, so a reopen in the
tracker within that time is seen. After that, a closed issue is checked again
only once it reopens in Silo.

Answer each id with outcome:

- `found` and `status` `open` or `resolved`, with `status_generation` when the
  tracker records status generations (see `SetIssueStatus`);
- `missing` only when you have confirmed the issue no longer exists. Never
  answer `missing` because a lookup failed: after two `missing` answers in a
  row, the host stops mirroring the issue for good. Some trackers answer every
  failure the same way (Seerr's `GET /issue/{id}` returns the same 500 for a
  missing issue and a database error), so confirm another way;
- `error` when you can't tell. An id you leave out counts as `error`.

`note` is optional: the tracker's current note on the issue for
administrators, such as what an automated worker did and the status it set.
The host adds it to the issue's administrator timeline when it changes;
reporters never see it. It suits a tracker whose own status the plugin reports
more cautiously, an automated worker that marks an issue resolved before the
fix is in place, say: report `open` and put the worker's word in `note`.

### SetIssueStatus

The host opens or resolves an issue when an administrator, or the reporter,
changes it in Silo. Silo's dismissed state is `resolved` in the tracker.
Answer `done` once the tracker has the status, `missing` under the same
evidence rule as `GetIssues`, or `retry` with `retry_after_seconds` for a
temporary refusal such as a rate limit.

Each request carries a `generation` that increases with every status change
Silo makes to the issue, and an `operation_id` that a retry of the same change
reuses. A tracker that can order operations should apply only the newest
generation, treat an older one as done without changing anything, and report
the newest it accepted as `TrackerIssueState.status_generation`, and declare
`reports_status_generations`. The host then settles a push whose answer was
lost by the generation alone, and takes a status reported with a generation
older than its last change as older than that change.

A tracker that keeps a finished issue as it is (an automated tracker's failed
repair, say) answers a close with `done` and the `status` it kept, such as
`open`. The host records that as what the tracker shows, so it doesn't read
the unchanged status later as the tracker reopening the issue, and Silo's
close stands. A tracker that reports generations still records the
generation it answered `done` to, as `status_generation`: the host takes a
status reported with an older generation as older than its change, so a
change the tracker makes itself afterwards would otherwise be ignored.
Without
generations, stop the change when the call's deadline passes: the host may
send a newer status after it gives up, and an older one that lands later
reads as a change made in the tracker. For ten minutes after a newer push
replaces one it couldn't confirm, the host takes the tracker showing the older
status as that late landing and sends its own status again.

### PostMessage

On `IssueTrackerMessages`, for a plugin that declares `relays_messages`, and only while the
administrator shares comments. The host posts, to an issue it filed:

- a reporter's comment written where the client told them comments are shared;
- the words of a report that joins an issue the tracker already has;
- an administrator's reply to every reporter.

Replies to one reporter and administrator-only notes stay in Silo. Each
`TrackerMessage` has `silo_message_id` (be idempotent on it: answer `found`
for one you already posted), `seq` (the order of the issue's relayed
comments; a message posted late after a retry belongs at its `seq`),
`author_role` (`reporter` or `admin`), `author_display_name`, `body` (at most
2000 characters) and `created_at`. Answer `posted`, `found`, `missing` under
the usual evidence rule, `rejected` when the tracker refuses this message for
good (the host stops sending it and shows it as failed), or `retry`. The host
sends an issue's comments in order and holds the rest while one is retried;
after eight tries it shows that one as unconfirmed and moves on.

### GetMessages

On `IssueTrackerMessages`, for a plugin that declares `relays_messages`. The host reads an issue's
messages after a `cursor` it keeps per issue (empty reads from the oldest), at
most `limit` (up to 100) a page, oldest first, and up to three pages per issue
a pass. Answer `ok` with `messages` and `next_cursor`; when there are no more,
`next_cursor` is the cursor to use next time. Each `TrackerInboundMessage` has
`external_message_id` (the host records each once), `body`, `created_at`,
`author_label` (shown to administrators only), `reporter_visible` (you wrote
it for the people who reported the issue) and `silo_message_id` when it is a
comment the host posted, so the host skips its own comments. Answer
`cursor_expired` with `resume_cursor` when you no longer have messages that far
back: the host resumes there and tells administrators some messages were
lost. `missing` and `retry` work as elsewhere.

The host cleans each message, masks the connection's secrets in it and keeps
at most 2000 characters, and writes at most 200 of a tracker's messages to an
issue. Administrators see every message. Reporters see one only when the
administrator turned on showing the tracker's messages and you marked it
`reporter_visible`, and they see it as a reply from the administrators.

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

Send only what the tracker needs. Comments reach the tracker only while an
administrator shares them, and a reporter's comment only when the client told
them where it goes. A comment queued for the tracker leaves Silo with its
words read when it is sent: one withdrawn before then never leaves. The host composes `message` without
credentials, IP addresses or device names. `reporter.email` is empty unless
the administrator shared it. Keep the API key and secret settings out of
`message` fields and `external_url`: the host masks them in what it stores and
shows, and doesn't keep a link that carries one. `external_url` must be an http or https URL; the host drops any other. A secret setting is sent only
to the address it was saved for.

## Compatibility

`issue_tracker.v1` needs a host built on an SDK that knows it; see "New
capability types" in [compatibility.md](compatibility.md). A plugin that adds
the capability beside capabilities it already has requires that host from the
release that adds it. Message relay is the separate `IssueTrackerMessages`
service, so a tracker built before it keeps compiling and is never called for
messages; see "Additive Services" in [compatibility.md](compatibility.md).

## Example

[`examples/hello-issue-tracker`](../examples/hello-issue-tracker) keeps issues
on a board in the plugin's instance state, with an optional auto-resolve and an
optional auto-reply to relayed comments, so you can watch Silo forward and sync
issues and messages without an outside service.
