# Planning request orders

No released Silo server supports the optional planned-order `RequestFulfillment` API, and plugins that want to own the whole request workflow should implement `request_system.v1`.

A request router can describe what a connection offers before the host
orders anything. Run `go test ./examples/hello-request-router` to build a
plugin and exercise its two example capabilities through a real gRPC process.
The manual desk opens a ticket with no resolution, URL or key. The language
desk accepts two 1080p jobs with different audio requirements on one
connection. Both use an in-memory order store for tests.

## Who decides what

| Decision | Owner |
| --- | --- |
| Which media kinds, IDs, seasons, variants and settings a connection supports | The plugin describes its connection. |
| Which offers a person may see, request or approve | The host applies its access, quota and routing rules. |
| How a season maps to an upstream catalog, which account places an order and how to authenticate | The plugin interprets its own connection settings and checks the exact scope. |
| Which file facts the catalog can prove and whether the requested result is available | The host advertises supported facts and checks the plugin's requirements against the current catalog. |

For example, a local library plugin can open a ticket using only a
connection ID. A plugin that calls a remote service can use the
[HTTP helpers](../README.md#api-key-and-base-url) or its own client.
The host should use the declared fields, roles and variants to build its
forms. Configuration keys, profile names and folder paths carry no routing
or quality rules in the SDK.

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

## Negotiating requestable results

A viewer might want the original audio, the French dub, or a manual order
that accepts any copy of a title. The host needs to know which of these
results the viewer can request separately and how to verify each delivery.

A plugin can opt in on each router capability independently.

```json
{
  "type": "request_router.v1",
  "id": "languages",
  "request_router": {
    "fulfillment": {"revision": 1, "features": ["results.v1"]}
  }
}
```

The host checks `fulfillment.SupportsResults` against the installed descriptor.
When both sides support the feature, pass a `FulfillmentHost` to
`DescribeConnection`, `ValidateDestination`, `Plan` and `Submit`. A present
empty host supports title and season presence alone. An absent host requests
the original revision 1 behavior. In that case, omit result IDs, requestable
flags, new constraints and recovery bindings. Only offer legacy work that
the host can represent safely. For example, the original protocol already
supports exact height and audio language. The language desk still offers
both 1080p jobs to those hosts. A present empty host explicitly lacks
those facts, so the desk refuses the same offers. Check the installed
feature declaration before sending bound work. Older plugins may ignore
unknown fields.

The plugin lists the variants a connection can deliver. Give each one a
stable `result_id`. Set `requestable` and a safe label when the host may
offer a variant for independent selection. `is_default` controls automatic
routing separately. The host applies access, approval, quota and route rules
to both. It can use the following identities throughout the request.

| Identity | Use |
| --- | --- |
| Plugin ID, capability ID and result ID | Identify a desired result across eligible connections and retries. Combine it with the title and season scope for matching, following and duplicate checks. |
| Connection ID and variant ID | Choose where and how to obtain the result. Two routes can supply the same result if their file requirements agree. |
| Job key | Identify a planned upstream operation within this capability and plan. |
| Target ID and operation key | Identify the host record and the specific upstream write through recovery. |
| External ID | Look up the accepted order on the original service. |

For example, the language desk declares `japanese-original` and
`french-dub` at the same height. Each is independently requestable, so
someone can ask for the dub while the original is pending. A second person
asking for that dub can follow it. Compare the requirements as well as the
scoped result ID. Matching labels or IDs from unrelated capabilities do
not establish equivalence. The host can configure cross-provider mappings.

### File requirements

The host lists only facts it can verify. The table uses protobuf field names.

| Desired result | Attributes | Required host evidence |
| --- | --- | --- |
| Any eligible file | Omitted or empty | None |
| A separate copy below 2160p | `max_height: 2159` | `height` |
| A 4320p file | `height: 4320` | `height` |
| A 1080p French dub | `height: 1080, audio_language: "fr"` | `height`, `audio_language` |
| An extended HDR edition | `edition: "extended", dynamic_range: "hdr"` | `edition`, `dynamic_range` |
| A property known to both sides | `properties: {"media.codec": "av1"}` | `media.codec` |

A ceiling is inclusive and needs a known positive height. Use either a
ceiling or an exact height. Reserve `is_4k` for the original protocol.
The plugin and host agree on normalized language tags, edition names and
property values. Properties use namespaced keys and exact string matches.
For example, a host that supports audiobook requests and can verify
`library.reading` could accept a plugin's `full-cast` result with
`properties: {"library.reading": "ensemble"}`. This needs no video
attributes. Silo currently requests movies and series. Once both sides
support `results.v1`, a plugin can offer new combinations of known facts
on its own. A new media kind or catalog fact also needs host support.

An unfamiliar advertised fact can be ignored. An unsupported requirement
must be withheld or rejected before ordering. Use `CheckEvidence` when
building offers and `ValidateDescriptionForHost` before presenting them.
Treat a response with diagnostics as a failed description. A plugin may
return a diagnostic alone when it cannot describe a connection.

A host can use `MatchesFile` with a `FileEvidence` value for each present
file within the eligible title or episode. All constraints on one job must
hold on the same file. Recheck all required results against the current
catalog before marking the request available or notifying followers. A
previously verified file may have disappeared. Apply the original season
scope and any distinct copy rules in the host.

### Binding a choice

After the host checks the current description and policy, it can freeze a
selection for planning. This example uses the generated Go types.

```go
host := &v1.FulfillmentHost{Evidence: []string{
    fulfillment.EvidenceHeight, fulfillment.EvidenceAudioLanguage,
}}
if err := fulfillment.ValidateDescriptionForHost(host, description); err != nil {
    return err
}
// selected is the authorized variant from this description.
action := &v1.FulfillmentAction{
    Id: "viewer-choice", ConnectionId: conn.Id, Required: true,
    DescriptionRevision: description.Revision,
}
if err := fulfillment.BindAction(action, selected); err != nil {
    return err
}
```

Pass the bound action when loading its choices and validating the
destination. A changed result or changed requirements need a fresh decision.
The plugin copies its offered result into each job with `SingleJob` or sets
the same fields itself. Validate the plan against the original actions.
Keep intent and required attributes even when approval defers submission.
For a new plan revision, supply prior operations so the plugin can account
for earlier work. Keep accepted and uncertain operations on their original
destination. Replanning cannot authorize a second order for either.

Use `DescribeConnectionResponse.field_roles` to declare the meaning of a
field across route, requester and approver forms. For example, a plugin
could assign `{"preset": "profile", "library": "folder"}`. The host can
then apply profile restrictions and hide private folder paths without
knowing the plugin’s keys. Roles name declared fields only. Treat unfamiliar
roles as generic controls and keep sensitive values private. Roles never
grant permission to view or edit a field.

Requester and approver choices are string selects. A default represents
the effective setting at that destination and must match an option value
exactly. For example, an option labeled `Main branch` with value `west`
accepts `west` as its default. A plugin may declare the field without
options during discovery. Leave its default unset until the choices are
available.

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
`Submit`. Include the request ID, plan revision, media descriptor, selected
connections and frozen operations. Use `ValidateSubmission` before the first
write. The runtime checks negotiated submissions as a batch, including
whether the host can still verify every requirement. The host must compare
the submission with its saved plan and recheck the original requester’s
permissions. Return one result per target when the outcome can be verified.
The target ID identifies results even when every job has the same
resolution. The operation key stays stable over acknowledgement loss,
host restart and reconciliation. Pass it as the upstream idempotency key
where supported.

### Owner and replay

If the upstream can accept orders under different accounts, populate
`FulfillmentJob.recovery.owner_binding` during planning. It is an opaque,
nonsecret reference of 1 to 512 bytes. Keep it private. Bind the actual
owner, including any fallback account. If the mapping can only be resolved
during submission, plan a stable journal reference. At submission, persist
the effective account under that reference and operation key **before**
writing the order. Do not create accounts or write a journal during preview.

During recovery, verify the original account and destination against the
service or the journal. A current email mapping may identify a different
account. Return the binding on a verified observation. If the binding is
unavailable or ownership cannot be established, omit the observation.
Echoing the caller’s bytes alone cannot verify an owner. A provider without
a binding must have an unambiguous order lookup or leave the order uncertain.

If account lookup fails before the provider can record the owner, it can
still report that it made no upstream write. A host that validates direct
replies with `ValidateSubmitResults` can set `SubmitRequest.accepts_no_write`
alongside a present `host`. This is a separate choice on each submission.
If the flag is absent or false, omit the unresolved target and return the
other results. The Go runtime checks the complete reply before it removes
any explicit `no_write` results for these callers. The host records each
accepted order and reconciles the missing targets. If the provider gives
contradictory results for a target, filtering fails with `DataLoss`. As
with a lost reply, use status lookup to reconcile unconfirmed orders.

When the host opts in and the job has a planned binding, set `no_write`
in the direct `Submit` reply only if the provider can rule out writes
for the entire operation key, including earlier and
concurrent attempts. Account creation counts as a write. A timeout during
account creation rules out this flag even if the order was never sent.
Use `RETRYABLE` for a temporary lookup outage and `REJECTED` for a
definitive refusal. Include the target ID and any safe diagnostic. Omit
the owner binding, external ID, status, progress and poll hint. Keep the
planned binding on the saved job.

Never set `no_write` in `GetStatus`. A failed lookup after a lost reply
cannot establish whether the operation reached the upstream. If a write
was possible and ownership remains unknown, omit the observation and
leave the operation uncertain.

By default a lost acknowledgement permits lookup only. Set `replay_safe`
only with a binding and durable deduplication of every side effect, including
search commands. The same operation key must resolve to the original order
through concurrent calls and restarts. Reject changes to its original job,
scope or owner. `ReplaySafe` reports this guarantee. It grants no permission
to send an order. The example stores tickets in memory and therefore leaves
the flag off.

Use `fulfillmenttest.CheckReplay` only against a controlled upstream for a
provider that declares replay support. Supply a fresh single operation and
a `ReplayFixture` that counts upstream writes. Set `WritesPerOrder` to the
expected number of writes for one order, including any search command.
Each call to `Restart` must start a fresh provider with the same persistent
storage. The helper sends two concurrent submissions and checks for one
order. It then restarts the provider for a lookup without the external ID
and restarts it again for a deliberate replay. Neither call may write.

### Outcomes

An explicit rejection ends that operation. If the requester corrects a
choice and the host authorizes a new order, issue a new operation key and
keep the rejection in the history. A failed initial read before any write
can be retried with the same key. Use `RETRYABLE` only when the attempt
definitely did not reach acceptance. If a write may have succeeded, use
`UNCERTAIN`. A timeout after sending an order is one example. Never
combine a rejection or retry instruction with an
existing external ID, transfer progress or a live order status. An order
accepted earlier that later fails reports `ACCEPTED` with status `failed`.
Recover with `GetStatus` using the original destination and
provider reference or operation key. If acceptance is still unknown, hold
the operation for reconciliation. Never create an order during a lookup or
try the legacy submission protocol to resolve uncertainty.

Use `fulfillment.ValidateSubmitResults(ops, reply)` for the direct response
to `Submit` and `fulfillment.ValidateResults(ops, reply.GetResults())` for
`GetStatus`. Both reject foreign IDs, duplicates and invalid progress.
Treat missing submission results as uncertain. Keep the previous status
when a poll omits that target. Apply observations only to
the target and operation that were polled. Discard stale replies. The host
can use `poll_after_seconds` and `retry_after_seconds` as scheduling hints.
Zero leaves timing to the host. Values above 86400 seconds are invalid.
Neither hint authorizes a write.

The upstream may finish before the library scanner confirms the requested
file. Declare a required file attribute only if the service guarantees it
and the host can verify it.
