# s-ui-node

[English](README.md) | [Русский](README.ru.md)

An independent fork of [S-UI](https://github.com/alireza0/s-ui), a web panel for
sing-box. It manages local inbounds, remote nodes, clients, subscriptions and
optional IP limits through one panel and API. The panel and node agents use
ordinary sing-box; the current base is S-UI 1.6.10 with sing-box 1.14.7.

## Differences from S-UI

- **Remote nodes:** SSH installation with server fingerprint confirmation,
  address replacement, recovery after an OS reinstall, explicit agent updates
  with rollback, and removal of the managed installation.
- **Inbound templates:** reusable protocol settings with per-node addresses,
  ports, keys, certificates and overrides. Assign nodes directly to clients or
  through client groups, separately from local inbound assignments.
- **Domains and TLS:** DNS profiles, automatic node subdomains, certificate
  issuance and renewal, and TLS/REALITY for supported protocols.
- **Node configuration:** a JSON editor for inbound, DNS, route and outbound
  settings, with a separate runtime view. Clients remain managed in Clients.
- **Node addresses and website:** IPv4 pools, manual switching and automatic
  address rotation; an optional managed website for supported native fallback
  and web transports. See [addresses](docs/node-addresses.md) and
  [website](docs/nodes-website.md).
- **Subscriptions and client activity:** local and node connections in the
  client's supported subscription formats and individual links, combined traffic
  quotas, node traffic charts and Last online from node activity.
- **IP control:** disabled by default; a global default, group rules and client
  overrides share one IP count across the local server and nodes. After the
  transition window, excess IPs are refused new connections; a freed slot allows
  them to connect again.
- **Backups:** full fork backups with the node recovery key, original S-UI
  database import, and a separate compatibility export for S-UI 1.6.10 with a
  report of excluded data.
- **Interface:** the NODES theme with client tiles/rows, six languages, and a
  visual editor specifically for Clash/Mihomo subscription rules, groups and DNS.

Node agents retain their last applied configuration during a panel outage.
Updating the panel does not automatically update remote agents.

## Subscriptions

The panel supports ordinary link subscriptions with optional Base64 encoding,
sing-box JSON, Clash/Mihomo YAML, and Happ-compatible links. Local and assigned
node connections are generated for the chosen format, subject to that format's
and application's protocol support.

Use the client's subscription QR codes or individual connection links. The
ordinary subscription address can select a format from a recognized application's
User-Agent; explicit format URLs are also available. The Clash/Mihomo constructor
edits only its YAML template. Sing-box JSON and ordinary link subscriptions retain
their own settings and generation paths. See [subscription formats](docs/subscriptions.md).

## Development status

The first independent release is being prepared. Release naming and distribution
instructions remain to be agreed; development builds are not published releases.

## Installation

## Updating

## Languages

The panel and added modules support English, فارسی (Farsi), Tiếng Việt
(Vietnamese), 简体中文 (Simplified Chinese), 繁體中文 (Traditional Chinese),
and Русский (Russian).

## Documentation

- [Subscriptions](docs/subscriptions.md)
- [Nodes](docs/nodes.md)
- [IP control](docs/ip-control.md)
- [Backup compatibility](docs/backup-compatibility.md)
- [Fork updates](docs/fork-updates.md)
- [Contributing](CONTRIBUTING.md)
- [Frontend repository](https://github.com/serbo26-lab/s-ui-frontend-node)

## Original projects and license

S-UI and its frontend were created by [alireza0](https://github.com/alireza0),
with contributions from the community:

- [Original S-UI](https://github.com/alireza0/s-ui)
- [Original S-UI Frontend](https://github.com/alireza0/s-ui-frontend)

This fork is developed independently. Licensed under [GNU GPL v3](LICENSE).
