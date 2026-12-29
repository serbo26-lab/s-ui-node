# S-UI Nodes · Panel and node guides

[English](index.md) | [Русский](index.ru.md)

<!-- navigation -->
[Overview](../README.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Getting started](#topic-1)
1. [Installation](#topic-2)
1. [System administrator](#topic-3)
1. [Service administrator](#topic-4)
1. [Support operator](#topic-5)
1. [End user](#topic-6)
1. [Operations and maintenance](#topic-7)
1. [Diagnostics](#topic-8)
1. [API and integrations](#topic-9)
1. [Development](#topic-10)
1. [History and technical material](#topic-11)
<!-- /contents -->

For a clean installation, start with the architecture and follow the installation guide across all three components. For an existing service, capture a recovery point before changing anything.

<a id="topic-1"></a>

## Getting started

- [Choose components and understand data ownership](architecture.md)
- [Follow the first session with screenshots](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/interface.md)
- [Find the Telegram guides](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/index.md)

<a id="topic-2"></a>

## Installation

- [Clean Linux servers → panel with embedded interface → first node → client → bot](install.md)
- [Native package layout and release installer rehearsal](native-operations.md)
- [Install the bot, configure TOML and choose a launch mode](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/install.md)

<a id="topic-3"></a>

## System administrator

- [Accounts, settings, core, routes, certificates and maintenance](administration.md)
- [Node handbook](nodes.md)
- [Add a node, move a server or recover after an OS reinstall](nodes-quickstart.md)
- [Use node cards and inspect progress](nodes-interface.md)
- [Combine assignments and control template versions](nodes-model.md)
- [Choose DNS management and certificate delivery](node-resources.md)
- [Address pools and DNS rotation](node-addresses.md)
- [Manage a node website](nodes-website.md)

<a id="topic-4"></a>

## Service administrator

- [Create clients, import safely and account for usage](client-integrity.md)
- [Set individual and inherited IP limits](ip-control.md)
- [Manage WARP-AWG registrations and chains](warp.md)
- [Publish a Happ routing profile](subscriptions.md#happ-routing)
- [Configure Shadowrocket publishing and rules](shadowrocket.md)
- [Design Clash groups, rules and DNS](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/clash-visual.md)
- [Connect group names to plans and trial terms](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/offers.md)
- [Investigate charges, fulfilment and refunds](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/payments.md)

<a id="topic-5"></a>

## Support operator

- [Handle a conversation and check delivery](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/operator.md)
- [Check an account, restrictions and reminders](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/service-desk.md)

<a id="topic-6"></a>

## End user

- [Choose a subscription format and understand individual links](subscriptions.md)
- [Install or update Happ routing rules](subscriptions.md#happ-routing)
- [Shadowrocket server list and separate routing rules](shadowrocket.md)
- [Obtain, connect and renew access](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/customer.md)
- [Ask for help safely](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/customer-support.md)

<a id="topic-7"></a>

## Operations and maintenance

- [Back up, rehearse, update, restore and roll back](operations.md)
- [Check compatibility with original S-UI](backup-compatibility.md)
- [Service, upgrade or remove a managed agent](nodes-maintenance.md)
- [Coordinate the bot recovery point](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/operations.md)

<a id="topic-8"></a>

## Diagnostics

- [Check startup, access, accounting, nodes and WARP](troubleshooting.md)
- [Resolve browser and draft problems](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/troubleshooting.md)
- [Investigate missing subscriptions and payments](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/troubleshooting.md)

<a id="topic-9"></a>

## API and integrations

- [Authenticate, read and write through APIV2](api.md)
- [Guard client writes and deletion](conditional-client-api.md)
- [Provisioning operations and their limits](node-installer.md)
- [Agent protocol v2 and persistent state](node-agent.md)
- [Understand bot integration requirements](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/panel-contract.md)

<a id="topic-10"></a>

## Development

- [Build, test and contribute](../CONTRIBUTING.md)
- [Report a security issue privately](../SECURITY.md)
- [Work with the embedded interface](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/index.md)

<a id="topic-11"></a>

## History and technical material

- [Release source and update policy](fork-updates.md)
- [Review the sing-quic dependency](sing-quic.md)
- [Threat model](../.oss-scanner/threat_model.md)
- [Windows packaging notes](../windows/README.md)
