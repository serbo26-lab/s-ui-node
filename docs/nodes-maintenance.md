# Node maintenance

[English](nodes-maintenance.md) | [Русский](nodes-maintenance.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Host resources](#topic-1)
1. [Server reboot](#topic-2)
1. [Backup and restore](#topic-3)
1. [Control certificates](#topic-4)
1. [HTTP-01 firewall permissions](#topic-5)
1. [Interrupted installation](#topic-6)
1. [Runtime updates](#topic-7)
1. [Removing a node](#topic-8)
1. [Client Last online](#topic-9)
1. [Shared client quota](#topic-10)
<!-- /contents -->

<a id="topic-1"></a>

## Host resources

SSH installation and **Server access** setup configure a shared swap file and bounded
service logs. Refresh **Server access** once on existing installations to install the
updated privileged helper and service configuration. The agent process keeps its restricted
service account.

The host allocates one swap file using 10% of available filesystem space at first setup,
rounded down to MiB. Repeated setup reuses its size and contents; multiple nodes on one VPS
share the file. Existing swap devices are preserved. A dedicated systemd swap unit enables
the managed file after reboot. Ext4, XFS and Btrfs are supported, subject to the kernel's
swap-file requirements. SELinux hosts receive a persistent file-context rule. Setup errors
appear at the host maintenance stage.

Managed services use the `s-ui-nodes` journal namespace. Its persistent journal has a 64 MiB
limit, 8 MiB files and seven-day retention. Runtime journal storage is limited to 16 MiB.
Service rate limits bound repeated messages. Active journal files can temporarily add one
file to the storage limit. Other namespaces and administrator log settings are preserved.
Core dumps are disabled for the agent.

Host-wide swap and bounded journals remain when a single node is uninstalled. Removing a
node does not deactivate memory backing shared by the OS or other nodes.

<a id="topic-2"></a>

## Server reboot

Select **Reboot server** in the node's **Server** tab and confirm the operation. It reboots
the entire VPS, including any other services running there. The confirmation pins the
selected management generation. The restricted helper accepts a fixed reboot operation,
without arbitrary commands or arguments.

The authenticated `node-reboot` endpoint accepts form field `data` containing `node_id`,
`expected_generation` and `request_key`. Its response confirms that the host accepted the
request. Repeating the current request does not schedule another reboot. Commands expire
after five minutes and are not queued for later execution when an offline node reconnects.
Existing subscriptions and client credentials are retained.

<a id="topic-3"></a>

## Backup and restore

Download a new full backup after changing node settings or client access. Every download
uses a fresh coherent database snapshot, including pending node settings, template versions,
access, certificate resources and traffic cursors. The ZIP also carries the node recovery
key; do not publish it.

Import validates the database version and migrates a temporary copy before replacing the
running database. A newer or ambiguous schema version stops the import. The full ZIP carries
the recovery key for a fresh panel. An SQLite file with encrypted node data needs the
matching key on the destination. See [installer backup](node-installer.md#backup).

The archived node settings may have lower revisions than the current installation. The
panel checks each authenticated agent and saves the restored access policy at a higher
revision, consuming the one-time restore permission in the same transaction. The restored
node links stay hidden until a running agent confirms both the structure and applied access.
If delivery fails, the panel can retry the saved revision. An ordinary upgrade keeps
confirmed links available.

Keep one panel in control of the transferred nodes. Leave revision numbers and agent state
files intact.

<a id="topic-4"></a>

## Control certificates

For nodes managed by the SSH installer (model 2), the panel checks the control CA,
controller certificate and agent certificate every minute. It starts renewal when any
identity has less than 30 days remaining or fails validation. Failed attempts are retried at
most once per hour. Unfinished jobs resume after a panel restart using their encrypted
installation plan.

Renewal uses the pinned server key and the dedicated restricted SSH helper. It replaces only
the control CA, certificate and key, then restarts the owned service. It does not replace
the agent binary. Node and inbound identities, protocol keys, client credentials and
subscription URLs are preserved. The renewal checkpoint is saved before verification and
survives a panel restart.

Renewal does not replace a changed SSH host key or recover a reinstalled OS. Use explicit
node recovery with new SSH credentials for that case. Installation errors appear in the
node's existing job history. Manual control deployments require separate certificate
maintenance.

<a id="topic-5"></a>

## HTTP-01 firewall permissions

HTTP-01 requires incoming TCP port 80. The panel opens this permission through the
restricted host helper when UFW or firewalld is active, before requesting a certificate. The
agent does not receive firewall administration privileges. Provider firewalls must allow the
challenge traffic separately.

The HTTP-01 permission is tracked independently from VPN listener ports and remains
available for autonomous certificate renewal. Changing VPN protocols does not remove it. The
panel releases its permission when the node is disabled, deleted or retired, or after a
replacement certificate method is confirmed. Existing administrator rules and permissions
still used by other managed listeners are retained.

<a id="topic-6"></a>

## Interrupted installation

A new installation operation requires a fresh authenticated access snapshot. While that
bootstrap is pending, structural delivery waits and retries instead of permanently rejecting
the configuration. An expired worker lease can delay this retry; the installer continues
verification without recreating clients or their credentials.

<a id="topic-7"></a>

## Runtime updates

Linux releases and container images include verified amd64 and arm64 agents and host
helpers. A panel update does not update or restart remote agents. Failure to prepare the
optional bundle is reported without cancelling the panel update; the previous bundle is
retained. A bundle for another sing-box version cannot be used for a new installation or
update. `SUI_NODE_AGENT_DIR` selects an administrator-managed bundle directory.

Open the node's **Status** tab and select **Update agent** to request an update. The panel
saves the specific artifact digest, sing-box version and management generation before
upload. Duplicate pending requests do not create parallel updates. Restart resumes only
saved requests; a different bundle never silently replaces their target. A failed trial
restores the previous agent, and a permanent failure requires a new administrator request.
Offline nodes wait with backoff. Update confirmation checks runtime identity, configuration
and access.

The authenticated `node-agent-update` endpoint accepts form field `data` with `node_id`,
`request_key`, `expected_generation` and `target_digest`. The current values and task status
are returned in `agentupdates` by `nodes`. Both panel APIs require their normal
authentication. Existing backups remain importable; installations without a verified
restricted helper require explicit **Server access** setup before service commands can run.

Unchanged user lists do not invoke the protocol's hot-update interface. When an inbound
cannot update users in place, the agent rebuilds the runtime with the current access list.
Supported inbounds continue to use in-place updates.

A rejected certificate activation retains the active certificate. A successful retry clears
that activation error without hiding a newer resource error.

<a id="topic-8"></a>

## Removing a node

Disable the node first. Ordinary deletion uses its pinned SSH identity to stop and uninstall
the owned agent service, state, helper, credentials, operational key and sudo rule.
Unrelated services, authorized keys and firewall rules are preserved. Cleanup does not
require the agent's HTTP shutdown acknowledgement. A durable cleanup receipt allows database
deletion to be retried after a successful remote uninstall.

If the server was reinstalled or is already stopped and unreachable, use the separate
confirmation in the delete dialog. This detaches the panel record; it does not claim that
remote files or services were removed. The administrator remains responsible for any
unreachable instance. Adding the address again creates a fresh identity and does not inherit
the deleted assignments.

<a id="topic-9"></a>

## Client Last online

Node agents sample authenticated user traffic every second, including while the panel is
unreachable. The panel merges that activity into the existing client Last online timestamp
when communication resumes. Older observations cannot move the timestamp backwards. User
activity is recorded independently of traffic-chart settings. Remote user traffic also
contributes to the client's existing upload/download counters and quota.

The panel records each client's node traffic when it receives the report. If a node
was offline, the first interval after reconnection can contain traffic from the outage.
The panel cannot split old node totals by client. After a client rename, earlier points
remain under the old name, as they do for local traffic.

Each accepted increment is stored with the counters used to detect duplicate reports.
The panel adds these increments to the chart once a minute or when the interval changes.
Restarting the panel preserves pending increments. A backup that excludes statistics
keeps the counters for duplicate detection and omits the pending history.

<a id="topic-10"></a>

## Shared client quota

Each agent retains cumulative per-client byte counters in a private, atomically written
ledger. The ledger survives ordinary agent restarts. The panel commits each node's cursor
and the corresponding client usage in the same transaction. Repeated polls, delayed smaller
samples and a panel restart do not charge the same bytes twice. Different nodes add
independent deltas, including concurrent connections. Quota resets preserve cursors so old
samples are not charged again. The normal S-UI deplete job disables the client locally and
on all assigned nodes.

**Which period pays for delayed traffic?** The agent timestamps each metered TCP or
UDP transfer, including on an existing connection. The meter uses the client-facing
read for uploads and the start of the write for downloads. It counts only bytes
reported as successful. A write spanning a reset belongs to the earlier period,
even when the sender returns after its client has received the data. The panel
defers that client's split while such a write is unfinished.

The panel saves the reset instant
even when the current usage shown is zero. Usage before that instant goes into past
totals. Usage at or after it counts against the new quota. For example, 20 GiB offline
before a reset and 5 GiB afterwards yield 25 GiB overall and 5 GiB of current usage.
Last online reflects the most recent observed transfer, in seconds. Graph collection and
its retention period are independent of quota accounting.

Manual, bulk and global resets take effect at the panel's reset operation. For a client's
automatic reset the boundary is the scheduled time. If the job runs late, the panel
defers that client's remote report until the job commits and uses the latest elapsed boundary.
The next interval still runs from job execution. A status request already in flight
during a manual reset can be settled by a later poll. Use synchronized clocks on the
panel and every node. The timestamps use Unix nanoseconds. Clock skew, clock steps and
system clock resolution limit accuracy near the boundary.

Local listeners use the same transfer timestamps and period boundaries. When
local usage reaches the database before an overdue reset job, the current and
past counters can move to the new period first. The job still updates the next
reset and access. It keeps usage already recorded for that period. For example,
7 bytes after the scheduled time and 7 more after the job use 14 bytes of the
new allowance. A failed statistics transaction retains the local sample in
memory for retry. A process crash can lose uncommitted local samples. If a
bounded interval cannot be split, check `local traffic period uncertain` in
the log and compare current and lifetime counters.

**Upgrade and recovery.** Update the panel first, then agents using the usual panel
action. Until the panel is updated it still bills by arrival. A new panel can read
the old cumulative counters. At a reset the first unclassified increment from an
older agent counts only in past totals. This may waive some current usage. Subsequent
increments resume normal accounting. Previously unmetered traffic and the exact timing
of legacy bytes cannot be reconstructed. Earlier charges are not recalculated.
Keep the private ledger with the node during upgrades and restarts. A rollback can
retain cumulative counters but discard precision. After sudden power loss any traffic
since the last successful checkpoint (normally every second) can be lost.

**Storage and verification.** The agent checkpoints up to 8,192 transfer intervals per
client using compact time differences. The panel requests only the pre-reset counters
for affected clients in one batch when needed. A failed query leaves those deltas
pending. The next ordinary poll can acknowledge a committed sample, allowing the agent
to combine the confirmed intervals. Long or busy outages can force older intervals
to merge, starting with microsecond buckets aligned to UTC and progressively widening
them. A merged interval spanning the reset, or bytes without time data, counts in past
totals when it cannot be split. Look for `remote traffic period uncertain` in the
panel log. Check node versions, clock synchronization and checkpoint health, and compare
the sum of current and past usage before making billing adjustments.

Enforcement follows the panel's polling and depletion intervals. An offline node keeps
serving the last saved configuration and reports accumulated usage after reconnection.
Concurrent sessions and reporting delays can exceed the shared allowance. There is no
hard shared byte limit during an outage.
