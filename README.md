# s-ui-node

[English](README.md) | [Русский](README.ru.md)

<!-- navigation -->
[All guides](docs/index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Quick start](#topic-1)
1. [Differences from S-UI](#topic-2)
1. [Subscriptions](#topic-3)
1. [Development status](#topic-4)
1. [Installation](#topic-5)
1. [Updating](#topic-6)
1. [Languages](#topic-7)
1. [Documentation](#topic-8)
1. [Original projects and license](#topic-9)
<!-- /contents -->

An independent fork of [S-UI](https://github.com/alireza0/s-ui), a web panel for sing-box.
It manages local inbounds, remote nodes, clients, subscriptions and optional IP limits
through one panel and API. The panel and node agents use standard sing-box; the current base
is S-UI 1.7.1 with sing-box 1.14.11.

[Full installation](docs/install.md) · [Administration](docs/administration.md) · [API](docs/api.md) · [Troubleshooting](docs/troubleshooting.md)

<a id="topic-1"></a>

## Quick start

1. Prepare separate Linux hosts for the panel and first node, private administrative access, DNS and TLS. The documented native route uses Debian 13 amd64 and systemd. The source build uses Go 1.27.5, Node.js 26 and the pinned [web interface](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/README.md).
2. Follow [clean installation](docs/install.md) from verified source or Preview. Confirm HTTPS login, create an administrator and inspect the core before exposing client listeners. See the [architecture](docs/architecture.md) and [illustrated walkthrough](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/interface.md).
3. Install a protocol v2 [agent](docs/node-agent.md), link a client and test a [subscription](docs/subscriptions.md). For sales and support, add the separately installed [Telegram bot](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/README.md) with its own API token. See the [subscriber guide](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/customer.md).
4. Before touching an existing installation use [backup, update and recovery](docs/operations.md).

<a id="topic-2"></a>

## Differences from S-UI

- Remote nodes: SSH installation with server fingerprint confirmation,
  address replacement, recovery after an OS reinstall, explicit agent updates
  with rollback, and removal of the managed installation.
- Inbound templates: reusable protocol settings with per-node addresses,
  ports, keys, certificates and overrides. Assign nodes directly to clients or
  through client groups, separately from local inbound assignments.
- Domains and TLS: DNS profiles, automatic node subdomains, certificate
  issuance and renewal, and TLS/REALITY for supported protocols.
- Node configuration: a JSON editor for inbound, DNS, route and outbound
  settings, with a separate read-only runtime view. Client credentials and
  assignments are managed in the **Clients** section.
- Node addresses and website: IPv4 pools, manual switching and automatic
  address rotation; an optional managed website for supported native fallback
  and web transports. See [addresses](docs/node-addresses.md) and
  [website](docs/nodes-website.md).
- Subscriptions and client activity: local and node connections in the
  client's supported subscription formats and individual links, combined traffic
  quotas, node traffic charts and Last online from node activity.
- IP control: disabled by default, with a global limit, group rules and
  per-client overrides. Each client's IP addresses are counted across the local
  server and all assigned nodes. After the transition window, new connections
  from excess IPs are refused; they can connect again when a slot becomes free.
- Backups: full fork backups with the node recovery key, original S-UI
  database import, and a separate compatibility export for S-UI 1.7.1 with a
  report of excluded data.
- Interface: the NODES theme with tile and table views for clients, six languages, and visual
  editors for Clash/Mihomo templates and Happ routing profiles.

Node agents retain their last applied configuration during a panel outage. Updating the
panel does not automatically update remote agents.

<a id="topic-3"></a>

## Subscriptions

Clients can use link subscriptions with optional Base64 encoding, sing-box JSON,
Clash/Mihomo YAML, or Happ-compatible links. Each output includes the client's eligible
local and node connections, subject to the format and application's protocol support.

The client QR dialog provides subscription URLs, application import codes and individual
connection links. The general subscription URL selects an output for recognized applications
using User-Agent; explicit format URLs are also available. Link subscriptions, sing-box JSON
and Clash/Mihomo YAML have separate settings. The visual constructor edits the Clash/Mihomo
YAML template. See [subscription formats](docs/subscriptions.md).

The [Happ routing profile](docs/subscriptions.md#happ-routing) is shared by all clients.
When you publish it, the Happ import page offers to install the rules or download the JSON file.
The subscription link still provides only the client’s connections.

Experimental [Shadowrocket publishing](docs/shadowrocket.md) is off by default. The YAML
server list and signed remote `.conf` rules are delivered separately; verify import and refresh
on the intended device.

<a id="topic-4"></a>

## Development status

No independent GitHub release has been published for this baseline. Preview artifacts can expire. Keep a verified package or rebuild from the recorded pair.

<a id="topic-5"></a>

## Installation

Use the [native installation guide](docs/native-operations.md) for a private Linux systemd rehearsal. It covers the installation layout, archive verification and migration from original S-UI. Public installer commands await the first independent release.

<a id="topic-6"></a>

## Updating

Read the [update policy](docs/fork-updates.md) and [recovery procedure](docs/native-operations.md#on-failure). Make a verified full backup before updating. A change to administrator credentials invalidates older sessions. Remote agents need a separate explicit update.

<a id="topic-7"></a>

## Languages

The panel and added modules support English, فارسی (Farsi), Tiếng Việt (Vietnamese), 简体中文
(Simplified Chinese), 繁體中文 (Traditional Chinese), and Русский (Russian).

<a id="topic-8"></a>

## Documentation

- [Conditional client saves (APIV2)](docs/conditional-client-api.md)
- [Subscriptions](docs/subscriptions.md)
- [Client WARP-AWG](docs/warp.md)
- [Nodes](docs/nodes.md)
- [Node setup](docs/nodes-quickstart.md)
- [IP control](docs/ip-control.md)
- [Backup compatibility](docs/backup-compatibility.md)
- [Fork updates](docs/fork-updates.md)
- [Contributing](CONTRIBUTING.md)
- [Frontend repository](https://github.com/serbo26-lab/s-ui-frontend-node)

<a id="topic-9"></a>

## Original projects and license

S-UI and its frontend were created by [alireza0](https://github.com/alireza0), with
contributions from the community:

- [S-UI guides](https://docs.alireza0.dev/docs/s-ui/)
- [Original S-UI](https://github.com/alireza0/s-ui)
- [Original S-UI Frontend](https://github.com/alireza0/s-ui-frontend)

This fork is developed independently. Licensed under [GNU GPL v3](LICENSE).
