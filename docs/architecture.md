# How the panel and nodes work

[English](architecture.md) | [Русский](architecture.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Management and client traffic](#topic-1)
1. [What a client receives](#topic-2)
1. [How a node applies changes](#topic-3)
1. [During an outage](#topic-4)
<!-- /contents -->

You can run S-UI Nodes on one server. The panel manages a local sing-box instance. For a listener on another server, [add a node](nodes-quickstart.md) and assign it to a client or group.

<a id="topic-1"></a>

## Management and client traffic

```mermaid
flowchart LR
  A[Administrator] -->|HTTPS| F[Web interface]
  F -->|Session| P[Panel]
  X[Integration] -->|APIV2| P
  P <--> D[(SQLite)]
  P --> L[Local sing-box]
  P <-->|SSH + mTLS| N[Node agent]
  N --> R[Remote sing-box]
  U[Client app] -->|Subscription| P
  U --> L
  U --> R
```

The panel serves the [web interface](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/interface.md) embedded in its binary. A browser uses a session. An external program can use [APIV2](api.md) with an administrator token. Neither needs direct access to SQLite.

The app downloads the subscription from the panel, then connects to the selected address. The panel URL, subscription URL and listener can have different hosts, ports, TLS certificates and access rules. Keep the administrative interface private.

<a id="topic-2"></a>

## What a client receives

A client can have local inbounds, directly assigned nodes and nodes inherited from a group. The panel matches group names exactly and counts a node once even if both assignments apply. Changing groups preserves direct assignments.

A save records the assignment. The panel waits for the agent to confirm access before publishing a new remote connection. The [subscription format](subscriptions.md) determines which connections the app receives. Refresh the subscription after the node applies the change.

<a id="topic-3"></a>

## How a node applies changes

The panel initiates the [management connection](node-agent.md) over SSH with mutual TLS. Configuration and client access have separate revisions. The agent can receive either update first.

```mermaid
sequenceDiagram
  participant P as Panel
  participant A as Agent
  P->>A: GET /v2/status
  A-->>P: node_id, epoch, revisions, digests
  opt Configuration changed
    P->>A: PUT /v2/spec
  end
  opt Client access changed
    P->>A: PUT /v2/access
  end
  P->>A: GET /v2/status
  A-->>P: Applied revisions, digests and core status
```

Check the node ID, epoch, applied revisions and digests, then confirm that the core is running. An SSH login alone cannot confirm that a listener accepts traffic.

<a id="topic-4"></a>

## During an outage

An installed agent can serve the last applied configuration and enforce local expiry. It cannot receive new assignments while the panel is unavailable. If activity data is incomplete, [IP control](ip-control.md) suspends enforcement for affected clients. Quotas and expiry still apply.

After reconnecting, check the [node status](nodes-maintenance.md) and any pending [WARP registrations](warp.md). A [panel restore](operations.md) cannot undo changes already made on a node or at a provider.
