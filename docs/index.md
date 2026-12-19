# S-UI Nodes · Panel and node guides

[English](index.md) | [Русский](index.ru.md)

<!-- navigation -->
[Overview](../README.md)
<!-- /navigation -->

For a clean installation, start with the architecture and follow the installation guide across all three components. For an existing service, capture a recovery point before changing anything.

## Getting started

- [Choose components and understand data ownership](architecture.md)
- [Follow the first session with screenshots](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/interface.md)
- [Find the Telegram guides](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/index.md)

## Installation

- [Clean Linux servers → panel with embedded interface → first node → client → bot](install.md)
- [Native package layout and release installer rehearsal](native-operations.md)
- [Install the bot, configure TOML and choose a launch mode](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/install.md)

## System administrator

- [Accounts, settings, core, routes, certificates and maintenance](administration.md)
- [Node handbook](nodes.md)
- [Add a node, move a server or recover after an OS reinstall](nodes-quickstart.md)
- [Use node cards and inspect progress](nodes-interface.md)
- [Combine assignments and control template versions](nodes-model.md)
- [Choose DNS management and certificate delivery](node-resources.md)
- [Address pools and DNS rotation](node-addresses.md)
- [Manage a node website](nodes-website.md)

## Service administrator

- [Create clients, import safely and account for usage](client-integrity.md)
- [Set individual and inherited IP limits](ip-control.md)
- [Manage WARP-AWG registrations and chains](warp.md)
- [Design Clash groups, rules and DNS](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/clash-visual.md)
- [Connect group names to plans and trial terms](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/offers.md)
- [Investigate charges, fulfilment and refunds](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/payments.md)

## Support operator

- [Handle a conversation and check delivery](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/operator.md)
- [Check an account, restrictions and reminders](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/service-desk.md)

## End user

- [Choose a subscription format and understand individual links](subscriptions.md)
- [Obtain, connect and renew access](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/customer.md)
- [Ask for help safely](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/customer-support.md)

## Operations and maintenance

- [Back up, rehearse, update, restore and roll back](operations.md)
- [Check compatibility with original S-UI](backup-compatibility.md)
- [Service, upgrade or remove a managed agent](nodes-maintenance.md)
- [Coordinate the bot recovery point](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/operations.md)

## Diagnostics

- [Check startup, access, accounting, nodes and WARP](troubleshooting.md)
- [Resolve browser and draft problems](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/troubleshooting.md)
- [Investigate missing subscriptions and payments](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/troubleshooting.md)

## API and integrations

- [Authenticate, read and write through APIV2](api.md)
- [Guard client writes and deletion](conditional-client-api.md)
- [Provisioning operations and their limits](node-installer.md)
- [Agent protocol v2 and persistent state](node-agent.md)
- [Understand bot integration requirements](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/panel-contract.md)

## Development

- [Build, test and contribute](../CONTRIBUTING.md)
- [Report a security issue privately](../SECURITY.md)
- [Work with the embedded interface](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/index.md)

## History and technical material

- [Release source and update policy](fork-updates.md)
- [Review the sing-quic dependency](sing-quic.md)
- [Threat model](../.oss-scanner/threat_model.md)
- [Windows packaging notes](../windows/README.md)
