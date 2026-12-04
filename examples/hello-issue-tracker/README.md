# Hello Issue Tracker

An `issue_tracker.v1` plugin that keeps Silo's issues on a board
stored in the plugin's own instance state on the Silo server, so it needs no
outside service. It shows:

- declaring the capability and its connection form in `manifest.json`
- making `CreateIssue` idempotent on `filing_ref` (on `silo_issue_id` for a
  host that sends none), and `FindIssue` a read that never files, settling a
  reference it answers `not_found` for
- applying only the newest status change by its generation
- relaying messages through `IssueTrackerMessages`, with an optional
  auto-reply to shared comments
- answering `missing` only on positive evidence
- naming a tracker namespace (the board) in `Validate` and `TestConnection`
- sharing state between API servers with `UpdateInstanceState`

## Build

```sh
go build -o hello-issue-tracker ./examples/hello-issue-tracker
./hello-issue-tracker manifest
```

## Use

Install the binary through **Admin > Plugins**, then add a Hello board
connection under the server's issue settings and pick it as the place issues
go. Set **Resolve issues after** to a few minutes to watch an issue you report
resolve itself and the reporter get notified.

## Limits

This is an example, not a tracker to keep issues in.

- The board lives in the plugin's instance state, which the host caps at
  256 KiB. Issues, relayed messages and the references of settled filings
  share that space, and the board never evicts any of them, so it can answer
  for each later. Once it is full, new issues, new messages and settling a
  create whose answer was lost all answer `retry`, and only status changes
  still fit. Turning comment sharing off doesn't give the space back, and
  pointing the connection at a new board detaches the old board's issues
  rather than settling them.
- An older build rewrites the whole board on its next write without the
  fields it doesn't know: filing and settled references, status generations
  and messages. Don't run an older build against a board this one wrote.

See [docs/issue-tracker.md](../../docs/issue-tracker.md).
