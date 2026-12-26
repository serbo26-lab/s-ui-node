# Whole-node assignment and versioned templates

[English](nodes-model.md) | [Русский](nodes-model.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Client assignments](#topic-1)
1. [Group assignments](#topic-2)
1. [Agent protocol v2](#topic-3)
1. [Template versions](#topic-4)
1. [Live template delivery](#topic-5)
1. [Persistence](#topic-6)
<!-- /contents -->

<a id="topic-1"></a>

## Client assignments

`inbounds` still contains local inbound IDs. `nodes` contains logical Node IDs:

```json
{"inbounds": [21], "nodes": [1]}
```


- Omitted `nodes` preserves manual assignments; `[]` removes manual assignments.
  Group assignments remain effective until their group rule or client group changes.
- Invalid, duplicate, unknown IDs or nodes outside active whole-node mode reject
  the transaction.
- A whole-node assignment includes all enabled connections of that node.
- New connections are published only from confirmed applied state.
- Credentials already stored for the client are preserved; missing credentials
  for the enabled agent capabilities are prepared when assigning a whole node.
- Removing/re-adding a node retains and increments its grant generation.
- Changes enqueue durable access intent. The v2 access worker runs independently
  of structural compilation and provisioning jobs.

`nodeinbounds` reports applied remote listener IDs. A matching unchanged echo is accepted
for reads followed by edits. Node selection is written through `nodes`; the panel's
`inbounds` still identifies local listeners.

<a id="topic-2"></a>

## Group assignments

Each node can be assigned to exact group names. Its rule applies to existing clients and
clients subsequently created or moved into those groups. Manual assignments and group
assignments are combined; a client assigned through both sources is counted once. Changing a
client's group preserves its manual nodes. An empty group can retain a node rule for future
clients. Renaming a group does not rename the saved rule.

Client reads return effective `nodes`, manual `direct_nodes`, and inherited `group_nodes`.
The latter is read-only. Set `direct_nodes` to edit the manual selection explicitly,
including `[]` to clear it. Saving an unchanged client does not convert inherited nodes into
manual assignments.

`POST /api/node-groups` accepts form `data` JSON with `node_id`, `expected_revision`, and
`groups` (an array of strings). The token API exposes the same route. A stale revision
rejects the whole change. The node bundle returns `group_revision`, `groups`, and `usage`
with unique assigned `clients` and saved `groups` counts. Counters include assigned disabled
or expired clients; normal access eligibility still applies.

The optional `warp_only_groups` array is a subset of `groups` (the complete
assignment list) and is returned in the node bundle. An omitted or null value
preserves the modes of retained groups; an explicit empty array restores ordinary
publication. Group names must be unique and the subset must contain only assigned groups.
Changing only this mode changes neither node access nor client credentials, quota,
expiry, or local inbounds.

Clients in a WARP-only group can receive the node's confirmed inbounds only through
a compatible WARP chain. Configure chains separately for [Clash](warp.md) and
[Shadowrocket](shadowrocket.md#warp-awg-relay). If no chain applies to the client,
the panel omits that node from the subscription. Plain links, Happ and sing-box JSON
always omit it for that group.

This setting controls what the panel publishes. It does not revoke credentials that
clients have already downloaded or block direct connections on the server.

<a id="topic-3"></a>

## Agent protocol v2

Control uses mTLS. Managed nodes share a persistent SSH connection and HTTP transport; each
channel invokes the restricted helper's fixed stdio control operation. This key cannot
request shell commands or TCP forwarding. The following endpoints are agent endpoints, not
public panel API:

- `GET /v2/status`: identity, registration epoch, structural revision/digest,
  durable access revision/digest, applied access revision/digest, running/error
  and certificate observations; no client credentials.
- `PUT /v2/access`: a complete client access snapshot, independent of a template
  or structural config. The agent persists intent before runtime application.
- `PUT /v2/spec`: a structural config without `users`. The agent combines it
  with its latest durable access, including during structural recovery.

Revisions are independent and monotonic inside a pinned epoch. A retry with the same
revision and digest is idempotent. The agent rejects stale revisions, different payloads at
the same revision and unexpected epochs. After an explicit database import, the panel
compares saved access and certificate intent with authenticated agent state and issues a new
revision when needed. See [backup and restore](nodes-maintenance.md#backup-and-restore).

Access updates can interrupt a blocked structural startup. A failed hot update rebuilds
last-good structure with current permissions. If that cannot start, the agent stops its own
core and retains the durable access intent. Reboot restoration applies current access and
known absolute expiry before serving. Agents continue serving saved access while the panel
is unavailable.

Subscriptions compose confirmed applied structure with confirmed applied access and current
client permissions. Pending grants and credentials are withheld. A confirmed stopped core is
hidden until running is confirmed again; a control timeout does not undo the last known
stop.

A finite quota ends when the current upload and download counters reach the limit.
Lifetime totals stay separate. All subscription formats and HEAD reject expired or
exhausted access as soon as the panel can see it. The panel checks for newly due
revocations once per second. Regular reset scans continue every minute. Traffic
collection, agent reporting and delivery of a new access revision take additional
time. An offline agent can enforce the stored expiry locally, but it cannot learn
about usage on other machines until it reconnects.

<a id="topic-4"></a>

## Template versions

`api/save` with object `nodetemplates` expects `kind: "inbound"`, `name`, and a `spec` with
one listener. An edit requires `id` and `expected_version`. Each saved configuration has an
immutable version. A spec contains:

- `schema_version: 1`, `config: {}` and an `entries` array;
- each entry's persistent `connection_key`, `name`, `protocol`, `enable`,
  `options` and optional `sources`;
- a numeric `listen_port`, or a source bound to `/listen_port`.

Supported client proxy inbounds are `vless`, `tuic`, `hysteria2`, `vmess`, `trojan`,
`anytls`, `shadowsocks`, `snell`, `shadowtls`, `hysteria`, `naive`, `http`, `socks` and
`mixed`, subject to the installed agent capabilities. Protocol-specific transport and TLS
options follow the pinned sing-box core. REALITY is available for VLESS, not QUIC protocols.
The protocol associated with a connection key cannot change, even if an intervening version
removed that entry. Server keys, certificates and client users are not inline template
literals.

Source kinds are `literal`, `node_parameter`, `node_generated`, `node_certificate` and
`profile`. Node parameters include `primary_domain`, `node_address`, `node_name` and
`node_id`. Generated material is keyed by the connection and purpose, not generated during
resolution. Explicit overrides replace inherited sources; arrays are atomic. Disabled
entries do not demand runtime resources. Unknown sources and overlapping overrides are
errors.

- `GET node-template-history?id=<template-id>` returns version metadata.
- `GET node-template-version?id=<template-id>&version=<version>` returns the
  schema 1 spec. Omit `version` for the latest version.

<a id="topic-5"></a>

## Live template delivery

Schema 1 templates are shared by default. A private template has `scope: "private"` and an
`owner_node_id`; other nodes cannot bind it. Template copies retain lineage and connection
keys, while runtime material belongs to each node. An origin template cannot be deleted
while copies reference it.

Use object `nodes`, action `selectinbounds`, and data containing `id`, `expected_version`
(the node settings version) and `inbound_template_ids`. An empty list removes every listener
after the agent acknowledges the change.

Saving a schema 1 version transactionally updates each linked node's target and queues
durable structural work. Binding a node reads the latest version inside its transaction.
Per-node `template_target_version`, `materialized_template_version` and
`applied_template_version` distinguish saved, resolved and acknowledged state. Runtime
revisions remain independent from template versions. The [installer](node-installer.md) uses
the same template catalog.

Materialization resolves node parameters and explicit overrides, allocates stable REALITY
material and optional ports, and persists it before delivery. Generated values use the
external panel state key and are bound to node/key/ purpose. TCP and UDP reservations are
separate and use the installation IP, or management hostname for manually managed nodes.
Aliases of the same host and ports occupied by unrelated services still require
installer-side inspection. Missing certificate/profile resources keep last-good. Independent
[resource workers](node-resources.md) prepare and confirm the requested material; resource
names are never treated as certificate contents.

Renaming/reordering a connection preserves its NodeInbound ID and server tag. Removed
entries become retired records; their overrides are archived, not silently applied again
when restoring history. Retired entries do not detach into working manual listeners. Old
public connections remain until a confirming ACK; newly added ones appear only after
confirmed structure/access/certificate readiness. Restoring history keeps surviving
keys/material and advances the template version monotonically.

Structural tasks use expiring leases, bounded retries with jitter and generation coalescing.
A rejected runtime spec waits for a new target or `nodes/retry`. Access delivery continues
independently. Immutable NodeDeployment snapshots recover a lost ACK from agent status; a
late ACK records the actual applied version without replacing the desired version or a newer
observation.

Additional `api/save` actions (same cookie/token authorization as ordinary save):

- Object `nodes`, action `setoverrides`: `id`, `expected_version` equal to the
  current node `settings_version`, and an `overrides` array. This replaces the
  active override set; `[]` resets it. Each item uses `connection_key`, `path`,
  `operation: "set" | "remove"`, and `source` for set. Explicit equal values
  remain overrides. Arrays are replaced as a whole. Removed-key overrides are
  archived; reactivating one requires an explicit new override write.
- Object `nodetemplates`, action `restoreversion`: `id`, historical `version`
  and current template `expected_version`. Creates a new current version from
  schema 1 history and automatically queues linked nodes.

Use template selection and overrides to change a node deployment. The ordinary node edit can
change its name or enabled state. Use the installer to replace its address or restore SSH
access.

<a id="topic-6"></a>

## Persistence

The shared database backup registry includes whole-node grants, template versions, explicit
overrides, encrypted generated-material storage, durable tasks, immutable deployments, port
reservations, and access snapshots. Access payloads contain client credentials and are
excluded from ordinary bundle JSON. Installation secrets still require the external panel
state key; a database download alone is not a full recovery. Deleting a disabled,
confirmed-revoked node removes its grants and control state; an unfinished installation or
old-host retirement blocks deletion.
