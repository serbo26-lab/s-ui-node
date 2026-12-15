# Scoped entitlement commands

This proposal adds `renew` and `access_control` to the owner-read proposal. It
does not enable checkout or payment collection in a bot and does not implement
provisioning, trial creation, plan changes, refunds or referral accounting.
Deployments must verify the installed capabilities before using any command.

## Permission boundary

Commands use the integration `Token` header, never an administrator token or
cookie. An issued or rotated credential has no write permission by default.
The operator can grant one command to one exact active credential:

```sh
s-ui bot-command-grant --integration integration-example \
  --credential-id aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa \
  --command renew --action allow
```

Use `--action deny` to withdraw that permission. The digest is a credential
reference, not the token. Each HTTP attempt authenticates the credential and
checks its current command grant inside the native transaction. The target must
have an explicit live binding for the integration and customer, and its exact
current native group must still match the enrolled profile and group grant.
The bot cannot enroll an arbitrary native client through this interface.

Only explicitly granted, implemented commands appear in `capabilities.commands`.
Read-only credentials retain the existing owner-read behavior. Command receipts
remain owner-scoped after native retirement; revoking the credential or its
command grant prevents their retrieval.

## Business identity and execution attempts

`POST <webPath>apiv2/bot/v1/commands` accepts an `application/json` object with
`command` and `execution`. Unknown fields, duplicate object keys, trailing JSON,
query parameters and bodies over 64 KiB are rejected.

The immutable `command` contains:

| Field | Meaning |
| --- | --- |
| `contract_version` | `"1"` |
| `panel_id` | Verified panel installation identity |
| `operation_id` | Stable business operation reference |
| `order_ref` | Stable order reference, required for renew and omitted for control |
| `customer_ref` | Opaque stable bot customer reference |
| `subscription_id` | Explicit panel-issued binding reference |
| `access_profile_id` | Enrolled access profile reference |
| `kind` | `renew` or `access_control` |
| `renew` / `access_control` | Exactly the typed arguments for the chosen kind |

The separate `execution` contains `attempt_id`, `expected_revision`, nullable
`profile_revision` (required positive integer for renew), and optional
`previous_attempt_id`. All references are bounded opaque identifiers. Native
client names, Telegram usernames and descriptions are not ownership evidence.

Renew arguments are `days`, nullable `quota_bytes`, `auto_reset`, nullable
`reset_days`, and `traffic_action`. The explicit combinations are:

| Traffic action | Quota/reset | Native effect |
| --- | --- | --- |
| `unlimited` | null quota; no periodic reset | Set volume to zero; retain traffic counters |
| `add_quota` | Positive quota; no periodic reset | Add to a finite volume, or start with the purchased finite quota; retain counters |
| `restart_cycle` | Positive quota; positive reset interval | Set the cycle quota, fold current counters into lifetime totals, zero current counters, and schedule the next reset in the future |

Renew credits `days` after the later of current expiry and server time. It does
not rename the client, regenerate credentials, replace links or subscriptions,
change inbound assignments or move the client to another group. Unknown/null
counters reject `restart_cycle`; they are not treated as measured zero. Invalid
native values, timestamp overflow and quota overflow reject application.
Renewing a trial binding is not supported by this command.

Control arguments are `blocked`, nullable `blocked_until`, `reason`, and
`restore_enabled`. A block reason is `operator`, `antiabuse` or `account`.
An indefinite block has a null deadline. Clearing requires an empty reason and
null deadline. `restore_enabled` is an explicit operator decision, not a way to
override an active block in the same request.

The canonical hash normalizes the typed defaults, sorts object keys, preserves
exact integer values and emits UTF-8 without HTML escaping. `command_hash`
identifies the business intent; `request_hash` also covers execution arguments.
Changing paid terms under an existing operation or order is forbidden.

## Commit and recovery rules

The native SQL transaction commits the desired access, immutable operation and
attempt decision, one immutable effect, and durable propagation work together.
It performs no remote I/O or local core mutation before commit. Storage errors
roll back all parts. A verified precondition conflict records a rejected attempt
without changing native access. HTTP 200 means a decision was recorded; inspect
`operation_state` and the selected attempt's `state` and `code`.

An exact known attempt replays its saved decision. A new reviewed attempt is
allowed only after the latest attempt was rejected, names that attempt in
`previous_attempt_id`, and preserves every business argument. A conflict is not
permission to silently reprice an order or ignore another access change. The bot
must verify the new execution basis before submitting a fresh revision.

After a timeout or lost reply, first use:

```text
GET <webPath>apiv2/bot/v1/commands/operation-example?customer_ref=customer-example
```

An optional `attempt_id` selects a historical attempt. A later successful retry
does not rewrite an earlier rejection: the aggregate can be `committed` while
the selected historical attempt remains `rejected`. A committed operation never
accepts another execution. Do not recover uncertainty by creating another order
or business operation. Conflict responses distinguish `operation_conflict`,
`attempt_conflict` and `operation_finished`, without returning private payloads.

The fresh, scoped execution context is available at:

```text
GET <webPath>apiv2/bot/v1/subscriptions/subscription-example/entitlement-context?customer_ref=customer-example
```

This requires renew permission. It returns `customer_ref`, the binding kind, current desired
revision, current profile revision and access-control state. It is not a price
quote. An absent review means unknown, not unrestricted; the bot must require an
explicit operator review before entering a new paid workflow for such access.

## Activation and physical delivery

A known unrestricted renewal enables ordinary disabled access. An active block
keeps it disabled while preserving the credited period and deferred activation.
Unreviewed disabled access stays disabled, with activation pending review.
Clearing a restriction or expiry of a finite restriction restores owed access
only while its native expiry is still active or unlimited.

Once an explicit access-control row exists, native enable updates cannot bypass
an active hold, or re-enable unknown disabled access. This also covers native
periodic/global traffic resets. Merely upgrading the panel or enrolling a
read-only binding does not create access-control rows or alter existing access.
Native bulk editing and periodic reset update existing clients explicitly. They
do not use an insert/upsert fallback that could replace a bound identity. The
replacement guard remains in effect, including for direct SQLite REPLACE.

The web server owns a cancellable worker. It applies current committed desired
users to already running local inbounds and queues the existing native remote
access mechanism. It starts no core and installs no infrastructure. Maintenance,
a stopped core, delivery errors and interrupted completion are retried with
bounded backoff. They do not change a committed grant into an application failure
or grant the purchased duration again. Core lifecycle acquisition is nonblocking
while the worker holds the database transaction, preserving restart lock order.

Receipts separate the immutable financial effect from current propagation.
Local delivery is pending until acknowledged; retired targets are unavailable.
Remote progress is read from native target assignments, access tasks and applied
access snapshots, with matching epoch, expiry and credentials. It does not
generate credentials or contact nodes from a receipt read. No remote targets is
`not_required`, not a fabricated success for an unobserved remote operation.

Native backup includes all permission, review, command, attempt, effect and work
tables. Restore retains revisions and integrity guards. Incomplete journal or
independent history exclusions fail closed. Stock-compatible export explicitly
reports these records as omitted extension data.
