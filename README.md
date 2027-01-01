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
is S-UI 1.7.2 with sing-box 1.14.12.

[Full installation](docs/install.md) · [Administration](docs/administration.md) · [API](docs/api.md) · [Troubleshooting](docs/troubleshooting.md)

<a id="topic-1"></a>

## Quick start

1. [Install the panel](docs/install.md) with its embedded interface. If you already run S-UI, [back up your data](docs/operations.md) and check [migration compatibility](docs/backup-compatibility.md) first.
2. Sign in over HTTPS. Configure a [local inbound](docs/administration.md#topic-3) or [connect a remote node](docs/nodes-quickstart.md). A local installation works without nodes.
3. Create a client, assign the connection and [import the subscription](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/import.md) on a device. Check the connection and the client's traffic counters.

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
  database import, and a separate compatibility export for S-UI 1.7.2 with a
  report of excluded data.
- Interface: the NODES theme with tile and table views for clients, six languages, and visual
  editors for Clash/Mihomo templates and Happ routing profiles.

Node agents retain their last applied configuration during a panel outage. Updating the
panel does not automatically update remote agents.

<a id="topic-3"></a>

## Subscriptions

Choose the format the client app can read. The panel includes only the connections available to this client and supported by that format.

| Format | What the client receives |
| --- | --- |
| [Links](docs/subscriptions.md) | Individual connection URLs, optionally encoded together in Base64 |
| sing-box | A JSON configuration with its own DNS and routing settings |
| [Clash / Mihomo](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/clash-visual.md) | YAML with servers, groups and rules. You can include [WARP and chains](docs/warp.md) |
| [Happ](docs/subscriptions.md#happ-routing) | Compatible links and an optional shared routing profile, installed separately |
| [Shadowrocket](docs/shadowrocket.md) | A personal YAML server list and a separate link to a `.conf` file if rules are published. Experimental, off by default |

Open the client’s QR dialog to copy a subscription URL, [install a profile](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/import.md) or share one connection. The general link uses the app’s `User-Agent`. An explicit format takes precedence.

<a id="topic-4"></a>

## Development status

The fork has no published GitHub releases yet. Preview artifacts expire. Keep the verified archive and the panel and frontend commit IDs for reinstallation.

<a id="topic-5"></a>

## Installation

The [Linux installation guide](docs/install.md) covers a source build and a Preview package. For the package layout and migration from S-UI, see [native installation](docs/native-operations.md).

<a id="topic-6"></a>

## Updating

Read the [update policy](docs/fork-updates.md) and [recovery procedure](docs/native-operations.md#on-failure). Make a verified full backup before updating. A change to administrator credentials invalidates older sessions. Remote agents need a separate explicit update.

<a id="topic-7"></a>

## Languages

The panel and added modules support English, فارسی (Farsi), Tiếng Việt (Vietnamese), 简体中文
(Simplified Chinese), 繁體中文 (Traditional Chinese), and Русский (Russian).

<a id="topic-8"></a>

## Documentation

- [Panel and subscription certificates](docs/certificates.md)
- [APIV2](docs/api.md) and [conditional client updates](docs/conditional-client-api.md)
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
