# Scoped group reads

Status: implementation candidate on `feat/bot-group-reads`, stacked on the
contract proposal branch. It has not been merged, installed or accepted against
the deployed panel. Keep both panel PRs open for the panel implementation owner.

## Explicit enrollment

The operator enrolls exact existing native groups through the root CLI. Reads
never discover an arbitrary client description and never create or grant a
group. A configured group is established by exact native client membership,
node-group membership or a native group IP rule. Enrollment creates only the
integration's allowed reference to that configuration. An absent native group
cannot be enrolled. The public bot offer title remains independent.

The proposed commands are:

```sh
s-ui bot-integration -group "Standard" -group "Family" -output /root/bot-read-credential.json
s-ui bot-integration -integration bi_example -output /root/rotated-bot-read-credential.json
s-ui bot-integration -revoke -integration bi_example -credential digest_example
s-ui bot-integration -revoke -integration bi_example
```

All example references are placeholders. Output must be a new private file; no
raw credential is printed to stdout or accepted as a command argument. The
credential file supplies `panel_id`, `integration_id`, `credential_id` and the
one-time raw `token`. The bot's configured token file must contain only that
token. Existing integrations can rotate credentials while retaining their ID
and grants. An operator can revoke one credential or the whole integration.
No usable credential is generated during startup or migration.

The raw token has 256 random bits and a reserved `bti_` prefix. Only its SHA-256
digest is stored. The bot namespace does not accept administrator tokens, and
the administrator token authenticator rejects the reserved integration prefix.
Expiry, revocation and integration enablement are read on every request.

## Namespace and advertised operations

The three implemented candidate routes are:

- `GET <webPath>/apiv2/bot/v1/capabilities`
- `GET <webPath>/apiv2/bot/v1/access-profiles`
- `GET <webPath>/apiv2/bot/v1/access-profiles/{id}`

Capabilities advertise only `access_profiles.list` and `access_profiles.get`.
Commands and link formats are empty. No customer subscription read or paid
command is implemented or advertised. The router is independent from legacy
administrator middleware and returns direct JSON with `Cache-Control: no-store`.
Underlying database diagnostics and raw credentials are not error messages.
Ambiguous token headers, duplicate query parameters and oversized pages/cursors
are rejected. There are no redirects to the panel login or legacy API fallbacks.

## Native facts and revision evidence

An explicitly enrolled exact group has one persistent opaque profile reference.
The read joins the integration's current grants before pagination or detail
lookup. Unknown and inaccessible profile references produce the same result.
The directory sorts exact names with binary collation and a reference tie
breaker. Its signed cursor binds that position to the integration and credential,
has a 30-minute lifetime and never expands current grants.

Facts are read inside one database transaction. Assigned locations are distinct
existing native node-group members, including disabled nodes; there is no health
check and no individual client's direct-assignment override. Zero is a valid
local-only count. Effective IP policy uses the exact group rule, otherwise the
global default. An explicit zero or globally disabled enforcement is unlimited.
Missing settings are explicitly unavailable. The projection calls the existing
`engine.EffectiveLimit` instead of maintaining a second inheritance algorithm.
An individual client rule cannot change this group projection. Native client
group lookup is indexed so the bounded selection does not require scanning all
client cards as the installation grows.

The profile record holds a fingerprint of native membership, existing assigned
node IDs and effective IP facts plus a positive signed-64-bit revision. A fresh
read recomputes the facts and atomically advances that evidence revision when
the observed fingerprint changes. It never writes a client, native group,
assignment, enforcement rule, audit payload or reconciliation task. Concurrent
reads of the same changed state advance the evidence once. A failed projection
transaction does not return a partial result.

This revision describes observed configuration snapshots, not a complete native
write-event history: a configuration changed and reverted between observations
can have the same fingerprint. Current catalog confirmation compares the full
fresh facts and does not rely on an audit of every intervening write. Future
entitlement writes need their own atomic revision/operation contract and cannot
reuse this read-evidence counter as a client entitlement revision.

## Persistence and verification

The installation identity, cursor key, integrations, credential digests, group
references/revisions and grants participate in the common schema and native
backup registry. Native restore retains them. Stock-compatible export explicitly
reports the omitted integration extension; it cannot silently imply that the
original upstream panel can restore this authorization state.

The candidate compiles with the pinned Go toolchain across the integration,
HTTP API, CLI and web packages. Local pure cursor/reference and HTTP tests passed,
covering signed context/expiry, ambiguous inputs, safe JSON failures, unsupported
operations and rejection of the integration prefix by administrator auth.

Real SQLite tests cover explicit enrollment, scoped pagination/detail, native
local-only counts and IP inheritance, changed/disappeared groups, durable
references/revisions, concurrent observation, revoked/expired/rotated credentials
and rollback after projection failure. Native-backup and stock-export cases
cover identity/grant/revision preservation and explicit omission reporting. They
still require execution with the Linux CGo SQLite driver and full CI/Sonar
success. Windows compile/pure-HTTP results do not prove those SQL cases passed.
No installed API, bot integration or production acceptance is claimed.

The focused Linux workflow runs the integration's real SQLite cases with the
race detector, followed by native backup/restore and explicit compatibility
omission cases. It supplies earlier feedback independently of the full protocol
suite; it does not replace the repository's full test, race, lint or Sonar gates.

Revision `da58d7f` passed all nine reported checks: full Linux test and race
suites, lint/vet, native checks, restricted SSH checks, workflow validation,
the 13 static contract cases, the focused SQLite/backup job and Sonar. Its
analysis had zero unresolved findings. The follow-up revision reuses the native
IP inheritance helper, indexes exact client-group lookup and adds an actual
HTTP/SQLite namespace-isolation test. Its own displayed PR checks must also
succeed before review completion. Neither checked code nor these tests constitute
deployment authorization.
