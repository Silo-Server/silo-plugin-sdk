# Planning request orders

A request router can describe what a connection offers before the host
orders anything. Run `go test ./examples/hello-request-router` to build a
plugin and exercise its two example capabilities through a real gRPC process.
The manual desk opens a ticket with no resolution, URL or key. The language
desk accepts two 1080p jobs with different audio requirements on one
connection. Both use an in-memory order store for tests.

## Registration

Add `"fulfillment": {"revision": 1}` under the capability's
`request_router` object. Register the server with
`runtime.WithRequestFulfillment` in `runtime.ServeManifestWithOptions`.
The SDK checks that at least one capability advertises the service if and
only if it has an implementation. Each RPC supplies a capability ID. The
runtime rejects calls for capabilities that did not opt in.

Keep connection setup on `RequestRouter` for `Validate`,
`TestConnection` and `ListConfigOptions`. Plugins supporting older hosts
also need their legacy `Fulfill` and `CheckStatus` implementations. The
example needs a plan-aware host for ordering. Legacy quality fields cannot
represent either the manual order or two copies at the same resolution.

## Descriptions and planning

1. Return the connection's eligible media types, required provider IDs,
   exact season support, variants and defaults from `DescribeConnection`.
   Use the capability's `connection` config schema for the admin form.
   Keep route fields separate from requester and approver choices. A
   suggested setting may fill a previously unset draft field. It must never
   contain credentials or silently replace a saved value.
2. Check the effective variant, connection and overrides with
   `ValidateDestination`. For an unavailable option, return a field error.
   Do not send raw upstream error text, personal data or credentials in
   diagnostics.
3. Return only work covered by `PlanRequest.actions`. Each job has a stable
   key, a destination, a variant ID and the IDs of all actions it covers.
   Use `fulfillment.SingleJob` for a single explicit destination. Keep
   credentials out of job settings. Omit an optional action only with an
   explanation. The host rejects required omissions and unaccounted actions.
   Use `fulfillment.ValidatePlanGroup` for one provider’s response. A
   provider with only optional work may explain why it omitted every
   action. The host still requires at least one job across all providers.
   Use `fulfillment.ValidatePlan` when the response itself must contain
   work. An explicit season request must never expand to a whole series.
4. Keep these operations read-only. Running
   `fulfillmenttest.CheckPlan(t, client, request)` against a fixed test
   upstream checks repeatability and coverage for a nonempty plan. Count calls at the upstream
   separately to detect writes during preview.

## Submission and recovery

The host persists each job with a target ID and operation key before calling
`Submit`. Return one result per target. The target ID identifies results
even when every job has the same resolution. The operation key stays stable
over acknowledgement loss, host restart and reconciliation. Pass it as the
upstream idempotency key where supported. Repeating a key for the same
operation must resolve to the original order.

An explicit rejection means the upstream refused the order. Use
`RETRYABLE` only when the attempt definitely did not reach acceptance. If a
write may have succeeded, use `UNCERTAIN`. A timeout after sending an order
is one example. Recover with `GetStatus` using the original destination and
provider reference or operation key. If acceptance is still unknown, hold
the operation for reconciliation. Never create an order during a lookup or
try the legacy submission protocol to resolve uncertainty.

Use `fulfillment.ValidateResults` to reject foreign IDs, duplicates and
invalid progress. Treat missing submission results as uncertain. Keep a
previous status when a poll omits that target. The upstream may finish
before the library scanner confirms the requested file. Declare a required
file attribute only if the service guarantees it and the host can verify it.
