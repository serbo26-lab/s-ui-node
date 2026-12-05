# s-ui-node

[English](README.md) | [Русский](README.ru.md)

An independent fork of [S-UI](https://github.com/alireza0/s-ui), a web panel built
on sing-box. This fork adds remote node management and optional IP limits while
retaining local inbounds, client management, subscriptions and the API.

## Differences from S-UI

- **Backup compatibility:** import original S-UI databases and export a compatible
  S-UI 1.6.10 database with a report of excluded data. See
  [backup compatibility](docs/backup-compatibility.md).

- **Remote nodes:** deploy an agent over SSH, confirm the server fingerprint,
  replace a server address and recover a node after an OS reinstall.
- **Inbound templates:** reuse protocol settings across nodes, with per-node
  addresses, ports, certificates and overrides. Assign nodes or individual node
  inbounds to clients separately from local inbounds.
- **Domains and TLS:** DNS profiles, automatic node subdomains, certificate
  issuance and renewal, and TLS/REALITY settings for supported protocols.
- **Client subscriptions and statistics:** node connections in subscriptions,
  combined local and node traffic quotas, and Last online from node activity.
- **Node maintenance:** agents retain their last applied configuration during a
  panel outage. Agent updates require an administrator command and support
  rollback; removal cleans up the managed installation.
- **IP control:** optional and disabled by default. Group rules and individual
  client overrides share one IP count across the local server and nodes. After
  the transition window, excess IPs are refused new connections; a freed slot
  allows them to connect again.

## Installation

## Updating

## Languages

The panel, Nodes and IP control support:

- English
- فارسی (Farsi)
- Tiếng Việt (Vietnamese)
- 简体中文 (Simplified Chinese)
- 繁體中文 (Traditional Chinese)
- Русский (Russian)

## Documentation

- [Nodes](docs/nodes.md)
- [IP control](docs/ip-control.md)
- [Contributing](CONTRIBUTING.md)
- [Frontend repository](https://github.com/serbo26-lab/s-ui-frontend-node)

## Planned

- Add Xray as an optional proxy core alongside sing-box.

## Original projects and license

S-UI and its frontend were created by [alireza0](https://github.com/alireza0),
with contributions from the community:

- [Original S-UI](https://github.com/alireza0/s-ui)
- [Original S-UI Frontend](https://github.com/alireza0/s-ui-frontend)

This fork is developed independently. Licensed under [GNU GPL v3](LICENSE).
- [Fork updates and identity](docs/fork-updates.md)
