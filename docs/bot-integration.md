# Bot integration API proposal

Status: proposed, not implemented. This PR adds the contract and its static
validation checks. It does not register routes, change existing tokens, migrate
storage or modify any running panel. Keep it open for review by the panel
implementation owner.

The separate `feat/bot-group-reads` candidate implements the group-only subset
with explicit operator enrollment, isolated hashed credentials and native
configuration projections. Its boundaries and outstanding verification are in
[bot-group-read-implementation.md](bot-group-read-implementation.md). This
contract PR by itself still does not install or activate an endpoint; neither
candidate is authorized for an implicit merge or deployment.

The separate subscription-binding candidate adds explicit local operator
enrollment of an existing native client to a confirmed integration/customer.
Its identity, deletion/reuse, revocation and backup rules are documented in
[bot-subscription-bindings.md](bot-subscription-bindings.md). It does not add
HTTP subscription reads, paid commands or capability advertisement for them.

The subsequent owner-read candidate implements the two proposed subscription
routes and native desired-access revision history. See
[bot-owner-reads.md](bot-owner-reads.md) for owner isolation, cursor context,
data freshness, public URL configuration and migration/backup rules. It remains
read-only and does not implement paid commands.

Baseline: panel `1104c5929694359a0c5997ab8b3b71536a4082e1`, bot
`d0e0d2bc4798119e2883bcc5315b164b7fa7b133`. The panel change since the original
`5aceb16` inspection is documentation-only; the inspected API code is unchanged.
The companion bot read adapter
already validates these projections against synthetic fixtures; it has not
been pointed at legacy endpoints or given a panel administrator token.

The bot owns customers, offers, prices, immutable order terms, payment
verification, referrals, support and Telegram delivery. The panel owns
technical client identity, credentials, subscription rendering, groups, nodes,
certificates, access enforcement and reconciliation. The bot must not regain
SSH, panel database access, remote configuration rendering or node management.

## Existing API gap

`api/apiV2Handler.go` authenticates a legacy token as an administrator and
shares full-client save operations. `service/client.go` exposes reduced lists
and complete cards with different fields. There is no bounded owner-scoped
read, client revision, caller operation key or durable per-order outcome.
Full-card save also participates in traffic-reset behavior. These endpoints
cannot safely serve the new paid application path.

Node desired/applied revisions and worker reconciliation are useful existing
mechanisms, but do not prove that one paid order affected a client exactly
once. Do not copy those responsibilities into the bot to compensate for the
missing API.

## Read contract

[OpenAPI read proposal](contracts/bot-v1/reads.openapi.json) describes
`<webPath>/apiv2/bot/v1`; [examples](contracts/bot-v1/read-examples.json) are
synthetic. It uses direct JSON success objects and non-2xx stable errors:

```json
{"error":{"code":"revision_conflict","retryable":false}}
```

The five proposed reads are capabilities, the group-profile directory, one
selected group profile, customer-owned summaries and one owner-checked detail. A
read-only release advertises an empty command list. It must not advertise
entitlement writes merely because legacy full saves exist.

Capabilities require `supported_reads`: bounded unique operation names. The
current names are `access_profiles.list`, `access_profiles.get`,
`subscriptions.list` and `subscriptions.get`. A group-only release must advertise
only the first two, not expose placeholder customer reads or imply their
availability from contract version 1. An empty list grants no resource reads.
Missing advertisement is a protocol failure. Authorization still checks each
request; discovery cached by a client cannot grant a revoked scope. Unknown
future names do not authorize any current operation. Bot PR #46 coordinates the
adapter checks; the read proposal is still undeployed.

Use dedicated integration credentials, independently revocable and rotatable.
They identify a stable integration, not a particular token version. Store
only a digest of a newly issued high-entropy secret, return that secret once
through an authenticated administrative setup path, and never accept it on
legacy administrator routes. Existing tokens retain their existing semantics;
do not silently turn one into a bot integration credential.

Ownership is `(integration_id, customer_ref)`. Resolve it server-side before
list pagination or detail serialization. An ID from another owner or
integration returns the same unavailable result as an unknown ID. URLs appear
only in an owner-authorized detail and responses use `Cache-Control: no-store`.
No error body or request log may contain token values, client credentials or
subscription URLs. HTTPS and bounded requests are required at the bot boundary.

Pagination uses deterministic opaque cursors with a documented tie breaker
and a maximum limit of 100. Cursor context must include the authenticated
integration and selected owner; invalid/cross-owner cursors cannot broaden a
query. A maximum page size below 100 must match capabilities.

Read `access_state` is authoritative for the whole access profile. Exhausting
a Double VPN quota does not by itself end paid access to other locations.
Trial quota semantics must follow the actual complete trial profile. Unknown
statistics are null with explicit availability, rather than zero. Current
period counters and lifetime totals are distinct facts.

The JSON proposal intentionally matches the coordinated bot adapter's
read fields. The complete subscription screen also needs lifetime totals,
effective IP limit/current active count and bounded traffic history. Add and
version those projections with bot adapter tests before claiming the complete
screen is supported. Do not add unexpected fields to the strict current v1
response without a coordinated model change.

### Existing groups and catalog facts

An access profile is the read projection of an existing configured panel group,
not a second commercial tariff catalog or an independent group-management
workflow. Its `name` preserves the group's exact spelling and case. The bot's
public offer title is independent. A stable opaque reference and a valid
configuration revision are supplied by the panel; the bot does not derive
identity from a displayed name or client description. `enabled` expresses
current eligibility of that configured selection for the integration, not
network reachability of its nodes. Do not invent a group-level enabled flag
that the actual native group model does not have.

Both list and `GET /access-profiles/{id}` return required `locations` and
`ip_limit` objects. The detail is a fresh bounded read for choosing or validating
one group without scanning every directory page. Unknown and inaccessible
references return the same unavailable result; list/detail use the same
integration permissions. Revisions must change when relevant group assignments
or effective policy change. Reading a group must not create one, infer a
publishable group from an arbitrary client row, or trigger node reconciliation.

`locations.count` is the distinct count of currently existing configured nodes
assigned through the panel's native group membership. It is not a health probe,
an active-connection count or a client's direct override. Zero is valid for a
local-only selection. `availability: "unavailable"` requires a null count;
`availability: "available"` requires a nonnegative integer count. A failed read
must not be converted to zero. This projection does not add a second node
assignment mechanism.

`ip_limit.mode` is `limited`, `unlimited` or `unavailable`. Only `limited` has a
positive native unsigned-32-bit `limit`; the other modes require null. Compute
the effective group/default policy in the panel without an individual client
override. Native explicit zero means unlimited and must not fall through to a
finite default. When native global enforcement is disabled, the effective limit
is unlimited even if a configured group rule remains stored. Missing policy
data is unavailable, rather than unlimited. Do not advertise one client's
override as the group's purchase condition.

Evidence is in `database/model/model.go`, `database/model/nodes.go`,
`database/node_access.go`, `antiabuse/model/model.go`,
`antiabuse/engine/policy.go` and `antiabuse/panel/plan.go`. Native groups currently
use exact strings; node membership and IP rules do not provide a complete
versioned bot projection by themselves. The implementation must define stable
reference/revision and authoritative local-only selection semantics before
claiming the endpoint is usable. These constraints remain implementation work;
this proposal does not add a profile registry or a runtime API.

## Customer binding and existing subscriptions

The bot issues random stable customer references. A new technical client is
bound to its integration and customer in the same transaction that creates
it. Existing subscriptions need an explicit administrative import that checks
TGID evidence and ambiguity, retains client IDs/names/credentials and URLs,
and records the binding. Descriptions can support that investigation but
remain neither runtime authorization nor permission to claim an arbitrary
client. Token rotation must preserve bindings.

Access profiles are panel-managed technical selections. They must support
local-only, node-only and mixed access without requiring a fake local inbound.
Do not infer a publishable profile from an arbitrary group string. An explicit
empty selection remains empty. Commercial prices and referral percentages
belong to the bot and do not belong in these profiles.

## Required entitlement boundary

Implement `POST /operations` and `GET /operations/{operation_id}` as a later
reviewed API change. Its command payload schemas must be agreed with the bot
before enabling the first command in capabilities. Each command includes a
stable operation ID, customer reference, command kind, immutable external
order reference and explicit arguments. Existing subscriptions also require
their displayed revision. Never call legacy full-card save with an incomplete
payload from this path.

Persist canonical command hash, owner, original effect and committed response
in the same SQLite transaction as the technical client change. Identical replay
returns the original result, including after process restart. Reuse with changed
arguments returns `operation_conflict` without mutation. Operation lookup is
owner/integration-scoped and is the recovery path after an HTTP timeout. A
network timeout is not evidence that the operation was unapplied.

Record technical propagation separately from the durable entitlement effect:
an operation can be committed while node access is pending or degraded.
Reconciliation stays in the panel. Lost notifications do not reverse access.
Preserve original client identity and links for every operation on an existing
subscription. Keep journal records bounded and avoid credential-bearing full
client payloads in integration events.

| Kind | Required semantics |
| --- | --- |
| `provision` | Generate credentials in the panel; bind owner and client atomically; apply the paid/trial term snapshot explicitly. |
| `convert_trial` | Verify existing trial ownership and revision; retain identity/URLs; apply the purchased paid terms. |
| `renew` | Add the purchased duration to `max(current_expiry, server_time)` under the transaction; serialize competing renewals; apply explicit reset rules. |
| `change_plan` | Preserve expiry; change the requested technical profile/quota/IP/reset terms explicitly; do not infer missing fields as reset requests. |
| `revoke_payment_effect` | Reference the original applied operation; reject ambiguous reversals requiring review rather than subtracting time bought by another payment. |

Payment renewal re-enables access when no active panel restriction forbids it.
Active Antiabuse restrictions remain authoritative. A change to a manually
disabled subscription must follow the explicit accepted business policy; do
not accidentally reactivate it through default serialization. Traffic reset
policy, nullable/unlimited quota and auto-reset interval are explicit command
values, independent from omitted/zero counters. The bot supplies the paid term
snapshot; a later tariff edit cannot silently replace it.

Subscription revisions must cover administrative and integration entitlement
changes, not just writes through the new endpoint. Concurrent traffic accounting
must not be lost when an entitlement is committed. Backup/restore must include
integration identities, token digests, bindings, profile revisions and operation
receipts; operation IDs cannot be forgotten while retries remain possible.

## Acceptance before paid use

- Prove dedicated tokens cannot reach legacy/admin APIs and revocation/rotation
  take effect without changing integration ownership.
- Prove owner isolation for list, detail, operation lookup, invalid IDs and
  cursor substitution; summaries contain no URLs or credentials.
- Exercise zero/local-only/node-only/mixed technical selections and unknown
  statistics, including paid access with exhausted Double VPN traffic.
- Prove concurrent duplicate commands create/apply once; changed-payload replay
  conflicts; competing revisions prevent lost updates.
- Inject failure before commit and response loss after commit; restart and
  recover through the operation record without extending twice.
- Cover disabled clients, trial conversion, quota/auto-reset readback, concurrent
  traffic writes, stable links and partial node outage.
- Restore a backup containing bindings and a committed operation, then repeat
  its original request and obtain the recorded result without mutation.
- Run the bot adapter against the pinned deployed test-panel revision before
  enabling real payment scenarios. Deployment and merge of this panel work
  require the panel owner's review; this proposal does not authorize either.

## Contract validation

The `bot read contract` CI job validates OpenAPI 3.1.1 and the four synthetic
responses with `openapi-spec-validator==0.7.2` and its JSON Schema validator.
Negative cases reject credential fields in summaries, incomplete available
usage, missing owner identity and nonpositive revisions. Unknown statistics
remain explicitly nullable. These checks do not prove endpoint implementation,
authorization behavior or entitlement idempotency.

Run the same check in an isolated Python environment:

```sh
python -m pip install --only-binary :all: --require-hashes -r docs/contracts/bot-v1/validation-requirements.txt
python .github/scripts/check_bot_read_contract.py
```

The structural read schemas were exported from the pinned bot models; available
usage additionally records the bot's cross-field validation rule. URL response
fields are read-only in this document even though the bot uses secret value
types for redacted Python representations. The native OpenAPI schema and bot
models must be updated together before extending the strict wire format.
