# IP control

[English](ip-control.md) | [Русский](ip-control.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Admission](#topic-1)
1. [HTTP source addresses](#topic-2)
1. [Storage and API](#topic-3)
<!-- /contents -->

IP control is optional and disabled by default. It covers authenticated clients on local
inbounds and assigned nodes, including panels with no nodes.

Open its icon after the filter on the Clients page. Enable control and set the default limit
or group rules. Activity windows and trusted HTTP proxies are under Advanced settings; the
window preset restores 60/120 seconds. An individual IP limit is available above Remark in
the client editor.

- Priority is individual override, then exact group rule, then the default limit.
  The default starts at zero (unlimited). An explicit zero at any level is
  unlimited and overrides a more general limit.
- The client editor shows the effective value and its source. Clear an individual
  value to restore inheritance. An ordinary save does not create an override.
- Group names match exactly. Removing the last client from a group does not
  remove its saved rule. Renaming a group does not move a rule to another name.
- One source address used across several inbounds or nodes occupies one slot.
  IPv4 addresses are counted individually; IPv4-mapped IPv6 is normalized;
  IPv6 addresses are grouped by /64.
- Active IPs is read-only. An unavailable count is shown as unknown, not zero.
  The count can exceed the limit during a transition.

<a id="topic-1"></a>

## Admission

The default activity window is 60 seconds and the transition window is 120 seconds. Useful
traffic in either direction refreshes activity. An idle tunnel does not retain a slot
indefinitely and is checked again when traffic resumes. Transport keepalive alone does not
prove excess use.

An extra address starts a bounded transition. Changing or retrying that address does not
restart the transition. Restriction requires fresh, complete evidence and a final
confirmation period. Existing active addresses are retained first. Only the excess address's
useful streams are refused or terminated. The client is not disabled. A refused address can
reconnect when a slot becomes free.

Priority follows the first useful transfer in a continuous period of activity for
an address. A short reconnect from the same IP can keep its slot. For example, if
B sent data 20 seconds before A started, B may still take priority even if its new
connection opens later. After a full activity window without useful traffic, B
has to qualify again. For a clean test, stop traffic from both addresses and wait
for a fresh, complete count of zero before opening the first connection.

A limit reduction starts a fresh transition and preserves the order of active
addresses when only the limit changes. Updated agents report the age of the first
useful transfer on request, so the panel can order two addresses first seen together.
The reported ages have millisecond resolution. Between nodes, polling delays limit
the accuracy of this comparison. With older agents the panel uses observation order.
The lower normalized address wins an otherwise unresolved tie. A gap in configuration
revisions can include a disable, so the agent starts fresh observations.

Access revisions are separate from IP settings revisions. Changing another
client’s access on the same node preserves the original activity times, admission
order and transition deadline for unchanged bindings. The agent rejects responses
to a previous revision. A grant change never extends an existing decision’s
15-second lifetime. Revoking or reassigning a login clears the affected client’s
local decision and activity. A node identity change or rollback requires a fresh
configuration.

During a failed poll the panel issues no restriction for clients relying on that
source. It can resume their transition only with a newer complete report from the
same process before the last successful observation reaches 15 seconds of age.
After that deadline, a process restart or an explicit report of incomplete
coverage, confirmation starts over.

A permission check or a denied retry alone cannot hold a slot beyond the
activity window. A fresh address can use the free slot. Read `denied` only
when `available` and `applied` are true. A stale or unapplied result clears
that field. If a configuration write interrupts a read, the controller
rebuilds the bindings on its next successful read, even when the effective
settings stayed the same.

Incomplete or stale observations suspend IP restrictions for the affected client. Nodes do
not make independent decisions while the panel is unavailable; previous decisions expire
within 15 seconds. Enable, traffic quota and expiry continue to apply independently.

Observation storage is bounded per source and per client. One client can use at most a
quarter of a source's entry budget. Overflow or an unverified source makes that client's
coverage incomplete for the activity window, including short connections that close before
the next report. It does not discard unrelated clients' observations.

The node's ordinary status advertises `ip_control_version`. An unsupported or unreachable
node produces incomplete coverage for its assigned clients.

Established flows keep their client identity when a login is reassigned. Ambiguous live
logins suspend restrictions for the affected accounts until the older flows close.

Client-managed HTTP, mixed, SOCKS and Naive inbounds remain authenticated when the last
enabled client is removed, including when IP control is off. Standalone core configurations
retain their native anonymous mode.

<a id="topic-2"></a>

## HTTP source addresses

Direct connections use the network peer. Client-supplied forwarding headers do not change
that address. This also applies to HTTP and mixed forward proxies.

On a live Naive HTTP/3 stream, QUIC may deliver the frame that changes the network
path before reporting the new peer address. That first transfer can still appear
under the previous address. To verify a switch, receive a reply on the new socket,
then send useful traffic over the same stream. The previous address ages out after
its activity window.

For HTTP server transports behind a reverse proxy, configure its network in Trusted HTTP
proxies (CIDR). This applies to HTTP, WebSocket, HTTPUpgrade, gRPC and Naive server
transports. The setting is delivered to nodes as well as the local server. Use only networks
belonging to proxies you control or trust.

The source is taken from X-Forwarded-For, walking from the physical peer towards the first
untrusted hop. The proxy must append the actual peer or replace the header with a verified
client address. X-Real-IP and other vendor-specific headers are not trusted implicitly.
Missing or malformed evidence from a trusted proxy makes that client's observations
incomplete; a shared proxy address is not counted as a verified client address. Catch-all
trusted networks are rejected. Changing the trust policy clears earlier source evidence and
starts fresh confirmation.

<a id="topic-3"></a>

## Storage and API

Settings, group rules, individual overrides and a bounded event journal are stored in the
panel's SQLite database. They use ordinary panel backup and restore. Live addresses,
observations and admission leases are memory-only; restoring a backup starts a new control
session.

Authenticated API routes, relative to the panel's configured base path:

| Method | Route | Content |
| --- | --- | --- |
| GET | `/api/antiabuse/settings` | Settings and revision |
| POST | `/api/antiabuse/settings` | Save settings with revision checking |
| GET | `/api/antiabuse/groups` | Client groups and saved IP or node group rules |
| GET | `/api/antiabuse/clients?ids=1` | Read-only count, effective limit, source and freshness |
| GET | `/api/antiabuse/events` | Recent configuration and admission events |

The client save API carries `ip_control: {"limit": null}` for inheritance or a non-negative
integer for an override. Omitting the extension preserves the existing setting. Client
status includes the control scope, requested and applied revisions, availability and update
time. Consumers must check these fields rather than treating an old count as a current
decision. After a disable and re-enable cycle the count stays unavailable until all
assigned sources report again. A complete report with no active addresses shows zero.

### Confirmed excess history

An applied restriction can exist during the engine's transition (confirmation)
window. A complete and applied rule with at least one denied source address
starts a confirmed excess episode, even if the transition is still in progress.
The temporarily permitted extra address by itself does not count. The journal
records a `limit_exceeded` event once at the first applied denial. Changes to
the denied set and release still use `admission_changed`; `checking` indicates
the transition window, not the absence of an applied restriction.
A new episode requires a subsequent applied rule with no denied addresses;
polls, ongoing changes and a controller restart do not advance its timestamp.
The denied count measures distinct denied IP prefixes, not the number of rejected
connections. No address list or per-connection log is added.

The last confirmed timestamp is retained in a bounded per-client record
(`client_id`, creation time, latest timestamp and active episode state), independently
of journal pruning. Deleting the client removes its record, and native backup
includes it. On upgrade, retained pre-existing admission events recover the
last known applied denial and whether it was released. Pruned history cannot
be reconstructed; the recovered date may not be the beginning of an episode.

The client status API exposes `client_created_at` and
`last_exceeded_at` (Unix seconds; zero means no recorded confirmed episode,
null means unavailable). The historical date is independent of live observation
freshness or whether IP control is enabled. Consumers must compare the client
identity and must not interpret an unavailable observation as zero active IPs.

In the journal, search for a client by name or ID, select its current identity,
toggle **Confirmed excesses only**, and load older events. That filter includes
legacy applied positive denials as historical evidence, not inferred episode starts. The API accepts
`client_id`, optional `client_created_at` (requires a client ID), and
`confirmed_only=true` along with its existing cursor. It returns the applied denied
count and, for newly recorded admission events, the observed active count, effective
limit and transition state. No automatic bot message is generated.

Settings include `default_limit` (a non-negative integer, initially zero). Client status
reports `limit_source` as `client`, `group`, or `default`; inherited limits are resolved
from current rules without copying overrides to clients.
