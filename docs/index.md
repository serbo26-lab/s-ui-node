# S-UI Nodes documentation

[English](index.md) | [Русский](index.ru.md)

<!-- navigation -->
[Overview](../README.md)
<!-- /navigation -->

<a id="topic-1"></a>

## Getting started

- [How the panel, local core and node agents work together](architecture.md)
- [Create a first client in the web interface](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/interface.md)

<a id="topic-2"></a>

## Installation

- [Install on Linux and verify the first subscription](install.md)
- [Check a package or switch from S-UI](native-operations.md)
- [Move a database between the fork and S-UI](backup-compatibility.md)

<a id="topic-3"></a>

## Panel and nodes

- [Accounts, listeners, DNS and routing](administration.md)
- [Set up HTTPS for the panel and subscriptions](certificates.md)
- [Node guides](nodes.md)
- [Add a node or reinstall its operating system](nodes-quickstart.md)
- [Read a node card and track installation](nodes-interface.md)
- [Assign nodes and manage template versions](nodes-model.md)
- [Manage node domains and certificates](node-resources.md)
- [Switch and rotate node IP addresses](node-addresses.md)
- [Set up a website on a node](nodes-website.md)

<a id="topic-4"></a>

## Clients and limits

- [Edit clients, import records and track traffic](client-integrity.md)
- [Set IP limits and investigate excess addresses](ip-control.md)
- [Manage WARP registrations, AWG settings and chains](warp.md)

<a id="topic-5"></a>

## Subscription settings

- [Compare formats and configure quick import](subscriptions.md)
- [Publish a Happ routing profile](subscriptions.md#happ-routing)
- [Publish Shadowrocket connections and rules](shadowrocket.md)
- [Edit Clash groups, rules and DNS](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/clash-visual.md)

<a id="topic-6"></a>

## Using a subscription

- [Import a link or QR code, refresh connections and update rules](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/import.md)

<a id="topic-7"></a>

## Maintenance

- [Back up, upgrade or roll back the panel](operations.md)
- [Update an agent and restore node access](nodes-maintenance.md)
- [Review version changes before an upgrade](fork-updates.md)

<a id="topic-8"></a>

## Troubleshooting

- [Check startup, access, accounting, nodes and WARP](troubleshooting.md)
- [Recover an unsaved edit or troubleshoot the interface](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/troubleshooting.md)

<a id="topic-9"></a>

## API and integrations

- [Authenticate and call APIV2](api.md)
- [Avoid conflicting client updates](conditional-client-api.md)
- [Provision a node](node-installer.md)
- [Agent protocol v2 and persistent state](node-agent.md)

<a id="topic-10"></a>

## Development

- [Build, test and contribute](../CONTRIBUTING.md)
- [Report a security issue privately](../SECURITY.md)
- [Web interface guides](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/index.md)

<a id="topic-11"></a>

## Technical reference

- [The sing-quic dependency](sing-quic.md)
- [Threat model](../.oss-scanner/threat_model.md)
- [Windows packaging](../windows/README.md)
