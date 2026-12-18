# s-ui-node

[English](README.md) | [Русский](README.ru.md)

An independent fork of [S-UI](https://github.com/alireza0/s-ui), a web panel for sing-box.
It manages local inbounds, remote nodes, clients, subscriptions and optional IP limits
through one panel and API. The panel and node agents use standard sing-box; the current base
is S-UI 1.6.11 with sing-box 1.14.9.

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
  database import, and a separate compatibility export for S-UI 1.6.11 with a
  report of excluded data.
- Interface: the NODES theme with tile and table views for clients, six languages, and a
  visual editor specifically for Clash/Mihomo subscription rules, groups and DNS.

Node agents retain their last applied configuration during a panel outage. Updating the
panel does not automatically update remote agents.

## Subscriptions

Clients can use link subscriptions with optional Base64 encoding, sing-box JSON,
Clash/Mihomo YAML, or Happ-compatible links. Each output includes the client's eligible
local and node connections, subject to the format and application's protocol support.

The client QR dialog provides subscription URLs, application import codes and individual
connection links. The general subscription URL selects an output for recognized applications
using User-Agent; explicit format URLs are also available. Link subscriptions, sing-box JSON
and Clash/Mihomo YAML have separate settings. The visual constructor edits the Clash/Mihomo
YAML template. See [subscription formats](docs/subscriptions.md).

## Development status

The first independent release is in preparation. Its name, version and distribution
instructions have not been finalized. Development builds are not published releases.

## Installation

Use the [native installation guide](docs/native-operations.md) for a private Linux systemd rehearsal. It covers the installation layout, archive verification and migration from original S-UI. Public installer commands await the first independent release.

## Updating

Read the [update policy](docs/fork-updates.md) and [recovery procedure](docs/native-operations.md#on-failure). Make a verified full backup before updating. A change to administrator credentials invalidates older sessions. Remote agents need a separate explicit update.

## Languages

The panel and added modules support English, فارسی (Farsi), Tiếng Việt (Vietnamese), 简体中文
(Simplified Chinese), 繁體中文 (Traditional Chinese), and Русский (Russian).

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

## Original projects and license

S-UI and its frontend were created by [alireza0](https://github.com/alireza0), with
contributions from the community:

- [Original S-UI](https://github.com/alireza0/s-ui)
- [Original S-UI Frontend](https://github.com/alireza0/s-ui-frontend)

This fork is developed independently. Licensed under [GNU GPL v3](LICENSE).
