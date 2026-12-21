# Request systems

A `request_system.v1` plugin is a whole request system. It decides what people
can request, what each request says and what happens to it. The host stores
the records, enforces permissions and draws the records in every client. One
request system is active on a server at a time.

The host must support this capability. No released Silo version does yet. A
host whose SDK predates the capability refuses to install the whole plugin (see
[compatibility](compatibility.md#new-capability-types)).

This differs from `request_router.v1`, where Silo runs requests and the plugin
only [fulfills them](request-fulfillment.md).

## Who decides what

| The plugin | The host |
| --- | --- |
| What can be requested, and the choices offered | Who is asking |
| Every write to a request record | Where records are stored, and their IDs, revisions and timestamps |
| Phase, label, detail, parts and actions | Which actions and options each person sees |
| Which permissions a record uses | Who holds them, their limits and approval |
| What happens at an outside service | Library contents and notification delivery |

A plugin can be stricter than the host's rules and never looser. A blocked
account or profile, or a title over the person's rating limit, never reaches
the plugin.

The host answers title badges and request lists from the stored records. It
does not call the plugin to draw a page, so records stay readable while the
plugin is down.

## Declaring and serving

```json
{
  "type": "request_system.v1",
  "id": "requests",
  "request_system": { "revision": 1 }
}
```

The descriptor is required. A manifest declares at most one such capability,
and its `id` is a lowercase slug.

```go
runtime.ServeManifestWithOptions(manifest, version, runtime.CapabilityServers{},
    runtime.WithRequestSystem(server))
```

The plugin does not start if the capability and `WithRequestSystem` do not come
together.

## Calls

The plugin serves `RequestSystem`:

| Call | Purpose |
| --- | --- |
| `Describe` | Media types, the permissions the plugin adds, and whether it is set up. Do not write or wait for an outside service here. |
| `Act` | One action by one person: create, approve, decline, cancel, retry or your own. |
| `Handle` | Up to 50 library, account and watchlist changes, and records that are due. |

Every Silo server runs its own copy of the plugin. `Configure` can therefore
come again while the plugin runs, with settings that a copy on another server
saved. Replace the settings you hold with the ones it brings.

The host serves `RequestSystemHost` to the same installation. Reach it with
`runtime.Host().RequestSystem()`, after checking `runtime.Host()` for nil:

| Method | Purpose |
| --- | --- |
| `GetRecords` | Up to 100 records by ID, with their private data. |
| `FindRecordsByTitle`, `FindRecordsByUniqueKey` | The two lookups. There is no general query. |
| `Commit` | Up to 50 creates, updates and deletes. All apply or none. |
| `LibraryFacts` | What the whole library holds for up to 50 titles: seasons, episodes, heights, audio languages and air dates. Use it to decide on work, never to show someone. |
| `LibraryFactsFor` | The same, limited to what one account and profile may see. |
| `Notify` | Tell the requester or the approvers about a record. |

On a host without the service every method returns an error matching
`runtimehost.ErrRequestSystemUnsupported` with `errors.Is`.

### Acting

`Act` returns one of five results:

- `form`: the action needs input. Write nothing.
- `done`: the change is committed. Name the records.
- `invalid`: a value in the form is wrong.
- `refused`: a code and a sentence the person can read. Use
  `requestsystem.RefusedRequested` and `RefusedAvailable` when they apply:
  clients that show no plugin text act on them.
- `stale`: the record changed since the person looked at it.

To create a request for a series, `title_seasons` lists its seasons. Offer them
as a `multiselect`; `seasons` holds those a client already chose.

With `preview` set, only return a form and write nothing. With `interactive`
false, as for a watchlist addition (`origin` is `watchlist`), nobody can answer
a form: use your default choice or refuse.

`act_token` is what ties your commit to this person and this action. Pass it to
`Commit` while you answer the call. It stops working when the call ends, so
never store, log or forward it. `idempotency_key` only marks a repeated action
and says nothing about who is acting. The host answers a repeated key with the
first result when that action committed; an action that never committed reaches
you again.

Keep `Act` short. Commit the decision and leave outside work to `Handle`, so a
closed app cannot strand an order.

### Forms and drawing

Clients draw what a plugin sends; a plugin ships no interface of its own. A
client can draw:

- a form with a title, a submit label and fields of type `select`,
  `multiselect`, `toggle`, `text` or `info`, with help, defaults and options.
  A field with `reloads` asks for a new form when it changes.
- a record with its title, phase, label, detail, reason, parts with progress,
  and action buttons with a `primary` or `danger` style and a confirmation.

`viewer.vocabulary` is the highest form vocabulary the client can draw,
currently 1. A client skips an optional field whose type it does not know and
sends the person to the web for a required one. It ignores an unknown style.
The host removes options and actions whose permission the person lacks.

## Records and phases

The plugin is the only writer of records. The host sets `id`, `revision`,
`account_id`, `profile_id`, `approval`, `created_at` and `updated_at`.

Only a commit that carries an `act_token` can add a record, and the record
belongs to the person acting. `title` and `seasons`
are fixed after that. An update names the record by ID and revision and
replaces all the plugin's fields, so change a record you have just read and
send it back whole.

`Commit` returns a problem, with no error, when the host refuses a batch:

| Problem | Meaning |
| --- | --- |
| `STALE` | A revision no longer matches. Read the record again. |
| `DUPLICATE` | An open record already holds a unique key. |
| `PERMISSION` | The person lacks a permission the record names, or it was never declared. |
| `LIMIT` | The person has no requests left in the window. |
| `APPROVAL` | The record still waits for approval. |

`phase` is the part every client understands. `label` carries your own words.

| Phase | Meaning | Open |
| --- | --- | --- |
| `WAITING` | For approval, votes or a release | yes |
| `WORKING` | Being fetched or processed | yes |
| `ATTENTION` | Someone has to step in | yes |
| `DONE` | Delivered | no |
| `ENDED` | Declined, cancelled or given up | no |
| `REMOVED` | Delivered earlier and deleted since | no |

At most one open record holds a unique key. Use unique keys to stop two people,
or two servers, from ordering the same thing. A record that leaves the open
phases releases its keys.

`data` is private to the plugin, up to 64 KiB, and the host stores it
encrypted. The other fields are shown to people or used by the host.

## Permissions

The shared keys are `request`, `request.4k` and `request.approve`. Their
settings stay when an administrator changes plugins. Your own keys are 1 to 64
lowercase letters, digits, dots, dashes or underscores, must not start with
`request.`, and belong to your plugin.

Declare permissions in `Describe` with a name, a description, media types and a
suggested level. Declaring one never grants it. An administrator confirms the
suggestions at first setup; a permission added in a later version starts off.

A person holds a permission as off, needs approval or allowed, with an optional
limit over a number of days, separately for movies and series. `viewer.grants`
lists what they hold for this call, so you can shape the form. The host checks
again in `Commit`.

A declined or failed request gives its slot of a limit back. A request the
person withdraws does not, or requesting and withdrawing could repeat without
limit.

Name every permission a record uses in `permissions`, and the permission of
each option and action. The host always applies `request` as well. It cannot
see what you order from another service, so a record that can fetch 4K has to
name `request.4k`; leaving it out breaks the administrator's rules. An action of kind `OTHER` must name one.

## Personal data

`viewer.email` is empty unless you set `uses_requester_email` in the capability's
`request_system` descriptor, an administrator allows it, and the address is
known. Declare it only to match people to accounts on another service, and keep
working without it.

## Approval

The host owns `approval`. If any permission on a record needs approval, it
starts as pending, and you cannot move the record to working or done. Offer
actions of kind `APPROVE` and `DECLINE`; the host shows them only to people who
may approve. Approval is granted in the commit that answers an `APPROVE`
action, through its `act_token`. Nothing you send from `Handle` can approve. The
host checks access again when a waiting record starts working.

## Events

`Handle` delivers these events. Deliveries repeat until you acknowledge the ID
in `handled_ids` and can arrive out of order, so read the current record before
changing it.

| Event | Do |
| --- | --- |
| `library_changed` | Read `LibraryFacts` and update the title's records. |
| `record_due` | Continue the work on that record. |
| `person_removed` | Stop outside work for them. Their records are already deleted. |
| `watchlist_removed` | Decide whether to cancel. |

## Deletion

The host reports a removal only after a title, season or file has been missing
for a while, so replacing a file with a better one is not a removal. Library
facts are live and already show such a file as missing. While `settling` is set,
leave delivered records as they are: `library_changed` follows if the loss is
real. Then move a delivered record from done to removed. It no longer holds its
unique keys, so someone can ask again. Do not request it again on your own.

## Crash recovery

A plugin can stop at any point. Before an outside write:

1. Commit your intent in the record: phase `WORKING`, what you need to find the
   order again in `data`, and a `due_at` later than the outside call can take.
   The host refuses `WORKING` while approval is pending, so nothing goes out
   for a request that has to be approved again. Send only after this commit
   succeeded.
2. Call the outside service.
3. Commit the outcome.

If the plugin stops between these steps, the host returns the record through
`Handle` after `due_at`. Look the order up at the outside service before sending
it again. Keep a `due_at` on any record that needs another look, and clear it
when the work is finished. Acknowledging a `record_due` event also clears a
`due_at` you left unchanged, so commit a new time to be asked again.

The host checks access and approval when a record goes to `WORKING`, not while
it stays there. Before another outside change that an administrator may have
forbidden meanwhile, take the record back to `WAITING` first and start again
from step 1.

## Checks

`pkg/pluginsdk/requestsystem` has the shared keys, the limits, `OpenPhase` and
the checks a plugin and a host can both run: `ValidateDescription`,
`ValidateActionResponse`, `ValidateRecordWrite` and `ValidateNotification`.
Run them in your tests. They check shape only, such as string lengths and
required fields. The host still checks declared permissions, limits, approval,
revisions and unique keys.

Names, labels and form titles hold up to 120 characters. Details, reasons,
messages, help and title names hold up to 500.
