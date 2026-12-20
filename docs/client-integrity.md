# Client creation and traffic accounting

[English](client-integrity.md) | [Русский](client-integrity.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Creating and editing clients](#topic-1)
1. [Confirming deletion in the browser](#topic-2)
1. [Bulk outbound imports with automatic URLTest](#topic-3)
1. [Refreshing an open list](#topic-4)
1. [Tracking usage](#topic-5)
<!-- /contents -->

<a id="topic-1"></a>

## Creating and editing clients

For `object=clients` in `api/save` and `apiv2/save`, omit `id` or send the number
`0` on `new` and on each item of `addbulk`. SQLite allocates a fresh ID. Sending an
existing ID, a previously deleted ID, a string or `null` rejects the request.
One invalid item rejects the entire batch. When copying a client, also give the
copy a unique name. Database restoration keeps the IDs in the backup.

An omitted `links` field on a single edit preserves manual links. Supply an
array to replace them or `[]` to remove them. Saving the client card rebuilds
local links in `inbounds` order. A newly assigned listener follows the other
local links. Editing or renaming a listener replaces its addresses in place,
even if a manual link or subscription uses the same remark. To correct an
older list with the wrong order, review the inbound selection, save the
client card and refresh the subscription.

Consider a VLESS client on remote nodes A and B. Access can come from the
client card, the client's group, or both. When A loses its last assignment,
it disappears from new subscription responses immediately. Its agent closes
sessions and rejects saved profiles once it applies the change. Until then,
an agent disconnected from the panel can still serve the old profile. If you
grant A again before it syncs, its next update closes old sessions and allows
new ones. A returns to subscriptions after confirmation.

If only the assignments change, an unchanged node B stays in the subscription
and keeps its sessions. Client-wide changes such as disabling access or
changing credentials or expiry still affect every assigned node. Refresh an
open editor after changing assignments, even if you restored the previous set.

Existing empty or null link collections can be read. An explicit `null`
cannot erase an existing array. Every row must have nonempty string fields
`type` and `uri`. Fix an invalid row by submitting the complete corrected
array. Keep a copy of the old data until the edit succeeds.

A native listener, endpoint, service, outbound or TLS record cannot be
created over an existing ID. An edit requires an existing ID. See
[conditional client writes](conditional-client-api.md) for stale browser
edits and checked token API updates.

<a id="topic-2"></a>

## Confirming deletion in the browser

For `inbounds`, `outbounds`, `endpoints` and `services`, the browser sends
`action=deleteIfCurrent` to `api/save` with the selected ID and tag in
`data`, for example `{"id":7,"tag":"Paris"}`. The panel checks both values
in the deletion transaction. If the record is gone, was renamed or its tag
now belongs to a different ID, the panel returns HTTP 412 with
`msg=resource_conflict`. Refresh the list and select the record again.
This check does not detect edits that keep both the ID and tag.

The previous panel rejects the new action. The browser never retries with
the tag alone. Legacy clients and `apiv2/save` retain `action=del` with
the tag as a JSON string.

### Certificate providers

Providers live in `certificate_providers` in the base configuration. After
reloading a conflicting draft, select the provider again before deleting,
editing or copying it. A TLS profile can start using a provider without
changing the base configuration stamp. When saving the configuration the
panel checks removed tags against current TLS references in the same
transaction. Removing or renaming an in-use tag returns HTTP 412 with
`resource_conflict`. Refresh the TLS profiles and configuration, then move
the references before removing that provider. If removal commits first,
a TLS save that introduces the missing tag also fails with HTTP 412.
Select an existing provider instead. Unrelated edits to an older profile
can preserve its original reference.

<a id="topic-3"></a>

## Bulk outbound imports with automatic URLTest

The browser uses `api/save` with `object=outbounds` and `action=import`.
Each member is a separate creation and returns `obj.outboundRevision` after
commit. The group sends `memberRevisions` as a JSON array in the order of its
`outbounds` tags. The same transaction checks the stored IDs and settings
before creating the group, including in maintenance mode. A missing, changed
or replaced member prevents group creation. The earlier writes stay saved.
Review the list after a lost response. Unconfirmed rows must not be adopted
by tag. Older servers reject this action. Ordinary manual saves are unchanged.

<a id="topic-4"></a>

## Refreshing an open list

A full `GET api/load` or `GET apiv2/load` includes `obj.changeStamp`. Retain
that opaque value after accepting the complete response. Send it as the
`changeStamp` query parameter on the next poll. When only status data comes
back, keep the previous value. A changed value or server restart triggers
a full read. Two saves in the same second are visible independently of the
browser clock. Legacy callers can still use `lu` in seconds. A polling
cursor cannot authorise an edit.

<a id="topic-5"></a>

## Tracking usage

The panel resolves the protocol login on the selected inbound when a
connection opens. It charges the client ID and creation time even when the
login differs from the subscription name. SQLite is used to prepare the
index on configuration changes and to commit batches. Transferring bytes
uses in-memory counters. Existing chart rows keep their historical tags.

The agent binds each connection to its grant's traffic key. A proxy username
can match a generated name on a different protocol. Newly activated grants
cannot take over earlier connections' usage. Update the agent explicitly to
obtain this behaviour on each managed node. Installing a panel alone leaves
the running agent unchanged.

While a save is changing the owner of a login, new TCP and UDP connections
for that login on the affected inbound are closed. Retry after the save
succeeds or rolls back. Other logins remain available during this check.

Usage counters and quotas use signed 64-bit byte values. Client saves reject
negative values. Each usage counter stops at 9,223,372,036,854,775,807 bytes,
including when a reset transfers current usage into lifetime totals. A zero
quota remains unlimited.

If ownership is missing or ambiguous, the traffic
still contributes to inbound totals. The unassigned portion cannot be used
to enforce an individual quota. Give each client a unique login on each
inbound and reconnect after resolving a conflict. Removing a local listener,
disabling it or changing its tag closes its tracked connections.

Before an all-client, individual, bulk or scheduled reset, the panel
commits pending bytes from the local core. These bytes roll into lifetime
totals. Data transferred after the sample counts against the new quota
even on an open connection. A failed sample stops the reset. Check the
database before retrying.

For conditional writes, recording recent usage can change the client
revision. After HTTP 412, read the card again and check ownership, terms
and counters before confirming a new request. Never replay a stale edit
automatically. This boundary covers the local core. Remote agents report
their traffic separately.

A failed SQLite commit retains the pending local sample in memory for retry.
A clean stop attempts to flush final usage. A process crash or an unresolved
database write at exit can still lose uncommitted local bytes. A rejected
save that has already changed live users or listeners stops the affected
core and tries to restart it from committed data unless maintenance is on.
This can interrupt other connections on that core. Check its status and logs
if recovery fails.
