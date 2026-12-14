# Explicit subscription ownership bindings

Status: implementation candidate, stacked on the scoped group-read candidate.
Neither candidate has been merged or installed. This change adds local operator
enrollment and durable ownership evidence. It does not expose customer reads,
accept a paid command or advertise either capability.

This document describes the original enrollment boundary. The subsequent
[owner-read candidate](bot-owner-reads.md) adds subscription routes, native
revision history and an optional public enrollment label without making
enrollment available to an integration credential.

## Ownership decision

An operator confirms the customer's stable bot reference and exact existing
native client ID before enrollment. Names, descriptions, Telegram usernames and
client groups do not establish that ownership. The customer reference belongs to
one integration namespace. The native client must currently belong to an exact
group already granted to that integration.

```sh
s-ui bot-bind -integration bi_example -customer customer_example \
  -client-id 7 -kind paid -output /root/binding-receipt.json
s-ui bot-bind -integration bi_example -revoke bs_example \
  -output /root/revocation-receipt.json
```

These are synthetic references. The explicit `kind` is `paid` or `trial`; neither
classification is inferred from quota, expiry or a naming convention. An expired
or disabled client can be bound without enabling it. An unknown client, absent
group grant, disabled/expired integration, changed owner or changed classification
is rejected. The integration HTTP credential cannot enroll clients.

Enrollment runs in one native immediate SQLite transaction. One native client
has at most one binding, globally across integrations. Identical replay returns
the original opaque subscription ID, owner, classification and creation time.
The operator must resolve a conflicting prior binding; no takeover, reassignment
or automatic reactivation is provided. A new customer can own several distinct
clients. The receipt contains references and enrollment timestamps, never VPN
credentials, client descriptions, usernames or subscription URLs.

The CLI reserves a new owner-only output file before initializing storage or
executing the action. An existing output is preserved. If the action commits but
receipt delivery fails, repeat the identical request with a new output file.
Enrollment and revocation are idempotent, including this uncertain-delivery case.
A crash can leave an incomplete reserved output; use a different file for replay.

## Revocation, deletion and identity reuse

Revocation removes integration access to that binding without disabling the VPN
client or changing its settings. The original owner and reference remain in
history. Replaying enrollment does not clear revocation. An operator can revoke a
binding even after its integration or group grant has been revoked.

Deleting a native client atomically retires its binding and clears the native
client pointer. The historical subscription ID and owner remain. A later client
using the same numeric ID has no binding to the former owner; explicit new
enrollment produces a different opaque reference. Updating a bound native primary
key or using SQLite `REPLACE` on it is rejected. This also covers SQLite's default
nonrecursive delete-trigger behavior during replacement.

Native guards prevent identity edits, revocation reversal, history deletion and
reattachment of retired records. These guards are database integrity boundaries,
not protection against an administrator who can replace the database or schema.
They do not change native full-save behavior for ordinary client field updates.

## Lookup boundary

The internal scoped lookup authenticates the current credential and integration,
then filters both the customer and subscription reference. Unknown, revoked,
retired and inaccessible bindings share the same unavailable result. Rotated
credentials retain the integration namespace; revoked/expired credentials lose
access immediately. Current exact group grants are checked again on every call.

The enrolled technical profile is provenance, not a client entitlement revision.
An out-of-band native group change is not silently adopted: lookup becomes
unavailable until a future explicit profile-migration workflow resolves it.
Changing a display name, description, enable flag, counters or expiry does not
change the owner. The receipt does not assert that access is currently usable.

This lookup is not registered as a public route. The existing HTTP capabilities
continue to advertise only the two group reads, with no commands or link formats.
Owner summaries/details still need native access, restriction, usage freshness,
reset and authoritative URL projections. Atomic entitlement commands still need
per-client revision enforcement and a durable, idempotent operation ledger.
No legacy administrator endpoint is a fallback for either missing boundary.

## Backup and validation

The binding table participates in the common migration/native-backup registry.
Backup copies historical records before installing the integrity guards, so an
old revoked integration or removed grant cannot prevent backup. Native restore
retains active, revoked and retired identities and the deletion/replacement
guards. Stock-compatible export reports these records as omitted bot integration
state; it does not claim to preserve ownership in an upstream panel.

Local compilation and pure validation precede the candidate's Linux SQLite and
race runs. The tests cover identical/concurrent enrollment, owner/integration
isolation, exact native grants, changed presentation and technical profile,
revocation/rotation/expiry, native deletion and ID reuse, replacement statements,
rollback, output-file safety and native backup of revoked history. Passing those
tests is separate from deployment and live API acceptance. Full CI and Sonar are
required on the final candidate revision before it is ready for panel review.
