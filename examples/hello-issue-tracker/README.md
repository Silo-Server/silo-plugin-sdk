# Hello Issue Tracker

An `issue_tracker.v1` plugin that keeps Silo's issues on a board
stored in the plugin's own instance state on the Silo server, so it needs no
outside service. It shows:

- declaring the capability and its connection form in `manifest.json`
- making `CreateIssue` idempotent on `silo_issue_id`, and `FindIssue` a
  read that never files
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

See [docs/issue-tracker.md](../../docs/issue-tracker.md).
