# Owner-scoped subscription reads

Status: implementation candidate stacked on the explicit-binding candidate.
It has not been merged, installed or accepted against a running panel. It adds
the two proposed subscription reads, not entitlement commands or sales.

## Routes and authorization

The dedicated `<webPath>/apiv2/bot/v1` namespace now includes:

- `GET /customers/{customer_ref}/subscriptions?limit=20&cursor=...`
- `GET /subscriptions/{id}?customer_ref=...`

Both authenticate the current integration credential and its enabled/expiry
state. Revoked credentials and administrator tokens cannot use these routes.
Binding, owner, integration and current exact group grant filter the SQL query
before pagination or serialization. Unknown and inaccessible details have the
same unavailable response. A revoked/retired binding cannot become visible when
a native client ID is reused. A native group changed outside the binding is not
silently adopted. Responses are direct JSON with `Cache-Control: no-store`.

The directory sorts enrollment time descending, then opaque subscription ID
with binary collation. Its signed 30-minute cursor includes resource kind,
integration, credential, owner and position. A cursor cannot move between owners,
credentials, integrations or the group directory. Existing group cursors retain
their earlier wire representation. Page size is bounded to 1..100; ambiguous or
malformed queries are rejected before resource lookup.

Capabilities advertise the four implemented group/subscription reads. Commands
remain empty. The presence of these read routes does not authorize an old
administrator full save as a commercial write path.

## Display and access state

Enrollment accepts an optional public `-label`. It defaults to the exact group
name and is independent of the native client name used in secret URLs. Old
bindings without a label display that group name. The list includes no native
subscription secret, URL, VPN configuration or client description. Kind is the
explicit enrolled `paid`/`trial` classification, not a naming/quota inference.

Access state reflects native enable, expiry and delayed-start settings. An
enabled, unexpired client is active; a disabled client is disabled; elapsed expiry
is expired; delayed start is pending. Neither class infers the end of all access
from an individual traffic bucket. If native enforcement actually disables a
client, the read reflects that flag. It does not countermand native policy or
invent a global restriction result from per-IP enforcement. Complete trial and
paid quota enforcement remains a separate command/policy acceptance boundary.

Expiry/reset timestamps use explicit UTC. Zero denotes the native unset value.
Invalid active reset settings or nonrepresentable expiry fail with a controlled
projection error rather than emitting malformed JSON or fabricated values.

## Usage, reset and links

The current wire schema exposes native current-period `up`/`down` and `volume`,
not an assumed total across every location. These counters have no authoritative
measurement timestamp in the inspected native schema. They are returned as
`stale` with null `measured_at`; request time and last traffic activity are not
substitutes. Unknown/invalid counters are null with `unavailable`. Native zero
quota means unlimited. Reset interval/next time are returned only for enabled
native automatic reset. Lifetime totals, complete effective IP statistics and
bounded history still need coordinated read-model additions.

One explicit native `subURI` setting must contain a valid HTTPS public prefix
before links or link formats are advertised. Missing, ambiguous or invalid
configuration leaves links null. Neither HTTP Host nor the local listen address
is a public-base fallback. The builder encodes exactly one native client-name
path segment and uses the existing subscription handler's ordinary negotiated
URL, `format=clash` and `format=happ`. It does not render VPN credentials or fetch
an external subscription. These links appear only in owner-authorized detail;
their normal diagnostic string representations are redacted.

## Native revision history

Each explicit binding has a persistent positive signed-64-bit revision. Native
SQL advances it once when an update changes desired access: enable/expiry/quota,
reset/delayed-start policy, group, inbounds, credentials/links, native identity or
access generation. Binding label/revocation/retirement changes also advance it.
Traffic counters, cumulative usage and last activity alone do not. A change and
revert advances twice even if no API read happened between them; this is not an
observed fingerprint counter. Ordinary full saves cannot supply this revision.

The revision describes these client/binding fields, not every shared group or
IP-policy event. Future commands must validate current profile/policy evidence
as well as their applicable client revision and update only their typed fields.
This read implementation does not supply an atomic entitlement command.

Schema initialization and first backfill are one transaction. Existing bindings
receive revision 1 only when the table is first introduced. A missing row on a
later startup fails closed; it is not silently reset. Failed initialization rolls
back the table and backfill so a retry can safely introduce them together.
Native guards reject revision replacement, deletion, rewinding and overflow.

Native backups copy bindings and revisions before installing guards and validate
their relationship. They preserve actual revisions, including revoked/retired
history. Dependent authorization tables cannot be excluded independently to
produce an apparently valid restore. Compatible upstream export explicitly
reports the omitted integration extension.

## Verification boundary

Pure projection, cursor and URL tests precede Linux SQLite authorization,
revision/concurrency, upgrade/rollback, backup and actual HTTP namespace cases.
Full repository CI and Sonar must pass on the final candidate. None of those
checks constitutes an installed API, complete subscription screen, financial
application or production acceptance.
