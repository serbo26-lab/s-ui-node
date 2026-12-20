# How S-UI Nodes fits together

[English](architecture.md) | [Русский](architecture.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Components and trust boundaries](#topic-1)
1. [From a client to a usable subscription](#topic-2)
1. [Applying changes on a node](#topic-3)
1. [Background work and failure domains](#topic-4)
<!-- /contents -->

Use the panel alone for local connections. Add agents when listeners belong on other servers. Add the bot when customers need a Telegram storefront, billing or support. The bot needs the panel. An installed node can keep serving its last applied configuration during an interruption, subject to local expiry. It cannot grant a new purchase on its own.

<a id="topic-1"></a>

## Components and trust boundaries

```mermaid
flowchart LR
  A[Administrator] -->|HTTPS| F[Embedded web interface]
  F -->|Session| P[Go panel]
  P <--> D[(Panel SQLite)]
  P --> L[Local sing-box]
  P <-->|SSH and mTLS v2| N[Node agent]
  N <--> S[(Private node state)]
  N --> R[Remote sing-box]
  T[Telegram] <--> B[Bot]
  B <--> E[(Bot SQLite)]
  B <-->|APIV2 over HTTPS| P
  B <-->|Invoice and status| G[Platega]
  U[Client application] -->|Subscription URL| P
  U --> L
  U --> R
```

| Owner | Persistent responsibility | Boundary |
| --- | --- | --- |
| [Panel](administration.md) | Administrators, tokens, settings, client identities and credentials, assignments, listeners, templates, node management, limits and traffic, WARP registrations | Serves the pinned [frontend](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/interface.md) embedded at build time through `web/web.go`. The browser edits through session handlers. A standalone web build cannot update that binary. |
| [Agent](node-agent.md) | Management identity, epoch, configuration and grant revisions, local recovery and usage state | No panel database or Telegram integration. Keep the management channel private. Configuration snapshots and state contain secrets. |
| [Bot](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/architecture.md) | Telegram actors, SQL copy, tariffs, marker mappings, trials, orders and execution attempts, payment evidence, support and background delivery | Separate process, credentials and database. Uses [APIV2](api.md) without SSH or panel database access. A panel client can exist without a bot order. |

Separate the administrative URL, subscription URL and public listener addresses. They can have different names, paths, TLS termination and firewall rules. A subscription fetch goes to the panel. Subsequent traffic goes to the selected listener, possibly through a client-side tunnel. The bot never forwards the user's network traffic. DNS, certificate authorities, trusted time and reachable provider APIs are external dependencies. Cloudflare registration applies only to [assigned WARP profiles](warp.md).

<a id="topic-2"></a>

## From a client to a usable subscription

```mermaid
flowchart TD
  A[Administrator or authorized bot operation] --> B[Panel client save]
  B --> C[Local inbounds]
  B --> D[Direct nodes plus exact group rules]
  D --> E[Unique whole nodes and credentials]
  E --> F[Access delivery]
  F --> G[Confirmed remote listeners]
  C --> H[Subscription renderer]
  G --> H
  H --> I[Refresh in client application]
```

A client is a technical account. Its **Name** identifies a subscription. A group is an exact name used by assignment and limit rules. Moving groups recomputes inheritance while direct assignments survive. A node is a whole remote server with its enabled connections. Adding a node through two sources does not double its grants. See [assignment semantics](nodes-model.md) and [subscription formats](subscriptions.md).

For managed commercial access the bot matches the Telegram identity and recognized description markers. A successful lookup does not prove a payment. A provider observation, settlement decision, panel write and verified readback are separate steps. Follow [payment recovery](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/payments.md) if any result is uncertain. There is no atomic transaction across both databases and a provider.

<a id="topic-3"></a>

## Applying changes on a node

```mermaid
sequenceDiagram
  participant P as Panel
  participant A as Agent
  participant C as Core
  P->>A: GET /v2/status
  A-->>P: node_id, epoch, revisions, digests
  opt Structure changed
    P->>A: PUT /v2/spec
    A->>C: Apply structure with durable grants
  end
  opt Access changed
    P->>A: PUT /v2/access
    A->>C: Apply saved access
  end
  P->>A: GET /v2/status
  A-->>P: Applied revisions and digests, running, error
```

The two streams advance independently. Either can change first. The panel initiates management over the restricted SSH channel with mutual TLS. Compare identity, epoch, revision **and** digest, then check running state and access. A saved edit, a reachable SSH server or a durable grant alone cannot establish application. See [recovery](nodes-maintenance.md).

<a id="topic-4"></a>

## Background work and failure domains

- Panel jobs collect statistics, check the core, process depletion and scheduled resets, remove old statistics and checkpoint SQLite. Node delivery, resource refresh and WARP registration can finish later than the initiating save. Monitor the effective state. [IP control](ip-control.md) depends on fresh, complete observations. Loss of that evidence suspends IP restrictions for affected clients. It does not cancel expiry or replenish quota.
- The [bot service](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/service.md) polls Telegram and runs enabled jobs such as payment reconciliation and reminder delivery. One polling owner per token. Returning from a payment page cannot replace provider evidence.
- Keep a coherent [panel recovery set](operations.md) and a separate [bot recovery set](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/operations.md). Record the same maintenance interval, pending external operations and applied node state. Restoring one database cannot reverse an invoice, a sent message or a device registration. Reconcile before resuming writers.

Continue to [installation](install.md) or inspect an [existing deployment](troubleshooting.md).
