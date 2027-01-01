# Adding and recovering a node

[English](nodes-quickstart.md) | [Русский](nodes-quickstart.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Changing the server](#topic-1)
1. [After an OS reinstall](#topic-2)
1. [Panel backup](#topic-3)
1. [Requirements and limits](#topic-4)
1. [Agent updates](#topic-5)
<!-- /contents -->

Open **Nodes → Add node** to register a new server. To recover an existing node after reinstalling its OS, open its card and use **Server**. Create [DNS profiles](node-resources.md) on the separate tab.

| Field | Value |
| --- | --- |
| Name in subscriptions | The name clients will see |
| Server IP | The VPS address |
| SSH port and user | Usually port 22 and `root`. A different user needs noninteractive `sudo` for installation |
| SSH password | Used for the initial connection or access recovery |
| Inbound templates | Existing node connections; the selection can be empty |

Each template describes one inbound. Configure it under **Inbound templates**, then select
it during installation or later in the node's card.

For an existing node, select templates under **Inbounds** and choose **Apply**. Changes to a
shared template are delivered to linked nodes. Domains, certificates, keys and automatically
allocated ports are resolved per node. SSH, domains and recovery are under **Server**;
progress is under **Status**.

Configure a suitable certificate for TLS protocols. With **Automatic DNS**, choose a profile
and zone; a single configured profile is selected automatically. **Create random subdomain**
allocates a persistent name such as `n-<random-value>.example.com`. The DNS record must
point directly to the VPS. The panel issues the certificate through DNS-01 and delivers it
to the agent; the DNS token stays in the panel. Manual DNS, supplied certificates and
certificate files on the node are also supported.

Select **Install node**. The panel checks the server, required ports and login with a
dedicated restricted SSH key, then installs the agent service. Confirm the host-key
fingerprint through a trusted console before sending a password. The password is used only
for the current connection and is not stored. The card retains operation stages and errors;
closing it does not cancel the job. After a failure, use **Retry setup**.

Assign the whole node in the client card. Its enabled, confirmed connections appear in the
client's existing subscription. Creating a node does not assign it automatically, and local
inbounds remain independent. Choose the application's subscription format or an individual
link in the client QR dialog. Nodes are available through link subscriptions, sing-box JSON
and Clash/Mihomo YAML, subject to format support. See [subscriptions](subscriptions.md).

<a id="topic-1"></a>

## Changing the server

Open the node's **Server access** settings. For a new IP, provide access to the new VPS.
Reinstallation also requires an administrator password. The stored key allows only service
operations for its own installation, without shell or tunnels.

Before switching, the panel checks the new server and confirms that its agent has stopped on
the old address. An unreachable old server blocks the move; restore SSH access and retry.
There can be downtime after the old agent stops until the new installation and DNS are
ready.

Node and connection IDs, assignments, client keys and subscription URLs are preserved.
Managed DNS retains the domain. Clients may need a subscription refresh, DNS cache refresh
or reconnection.

<a id="topic-2"></a>

## After an OS reinstall

Open **Restore after reinstall** and enter current SSH access. If the SSH host key changed,
select the corresponding option and provide the password. An ordinary operation does not
accept an unexpected key automatically.

The panel installs an agent for the existing node. Until fresh access rules are confirmed,
the new installation does not start VPN service from an old saved client list. Recreating
the node or assigning it to clients again is unnecessary.

<a id="topic-3"></a>

## Panel backup

**Full backup with node recovery key** is enabled by default in the backup dialog.
The ZIP contains SQLite, the recovery key when present, and a checksum manifest.
It contains private data. Statistics and change history can be excluded.

Upload the ZIP in the same dialog to restore it. Incomplete archives and incompatible keys
are rejected before replacing the live database. A standalone SQLite file with encrypted
node data requires the matching `node-provision.key`. Higher revisions in the destination
database or agent do not block a valid import. After explicit restore, the panel sends the
archived access and certificate settings using revisions above the agent's acknowledged
state. Replay protection is retained; do not reset counters, revisions or registration.
Supported older database versions use the normal S-UI migration path, including on a fresh
panel.

Stop the previous panel before transferring control of the same nodes. A new backup includes
the latest saved settings and versions, even while application is pending. Download a new
full backup after changing access.

<a id="topic-4"></a>

## Requirements and limits

The agent installer supports Linux amd64 or arm64 with running systemd 247 or newer. The
initial SSH user must be `root` or allow installation through `sudo -n`. The installer uses
Python 3.7 or newer when present; otherwise it uses APT on Debian, Ubuntu and Armbian, or
DNF/YUM on AlmaLinux, Rocky Linux, CentOS, RHEL, Fedora and Oracle Linux.

VPN and HTTP-01 port permissions are managed for active UFW and firewalld. The panel changes
only its own permissions. Provider firewalls must be configured separately, and clients must
verify reachability from their networks.

The agent contains standard sing-box; a separate sing-box service is unnecessary. Configure
optional **Website** after the node domain and certificate. The panel installs nginx and
uses supported native fallback and web transports. See [node website](nodes-website.md).
Provider firewall settings remain separate. A ready status confirms configuration
application; verify connectivity with a client.

<a id="topic-5"></a>

## Agent updates

Open **Nodes → Status → Update agent**. A panel update does not update remote agents
automatically. The panel saves the selected build and resumes only an already requested
operation after restart. A failed trial restores the previous agent. If restricted SSH
access is not installed yet, configure **Server access**.
