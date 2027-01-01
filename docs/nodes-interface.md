# Node interface

[English](nodes-interface.md) | [Русский](nodes-interface.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Connect a node](#connect-a-node)
1. [Check the applied configuration](#check-the-applied-configuration)
1. [API fields and schema versions](#api-fields-and-schema-versions)
<!-- /contents -->

Use the **Nodes** page to connect a VPS, apply inbound templates and assign its connections
to clients. Select **Add node** to start SSH setup. Open an existing node from its card to
manage server access, recovery and configuration. See the [installer
reference](node-installer.md) for requirements and recovery details.

## Connect a node

1. In **Inbound templates**, create one of the supported client proxy inbounds
   listed in [nodes-model.md](nodes-model.md), using its protocol, Listen,
   Transport, Multiplex and TLS editors where applicable. Select a stable
   per-node port or an explicit port, and the node domain or a manual SNI.
   Certificates and REALITY keys belong to each node, not to the template.
2. Open a node. Configure a domain and certificate under **Server** when the
   selected protocol needs them, then select and apply inbound templates under
   **Inbounds**.
   Managed DNS uses a Cloudflare profile and zone; manual DNS can still use
   automatic HTTP-01. Uploaded PEM is write-only, and file paths refer to the
   node. Port 80 must be free for HTTP-01; existing web services are not stopped.
3. Configure node-specific fields with **Settings for this node**. Explicit
   overrides remain separate from the template. **Use template values** removes
   those overrides. Name, enabled state and client TLS are edited in the
   template. Changing the selection preserves the existing connection keys
   and individual values for entries that remain selected.
4. Assign groups under the node's **Clients** tab, or select manual **Nodes**
   in the client editor or bulk editor. Group rules apply to existing and future
   members. The client editor keeps inherited nodes selected; manual nodes can
   be added or removed separately. **Usage & Counts** shows unique assigned
   clients and saved groups. Local inbound selection is separate. All enabled
   confirmed connections appear automatically; changing a template does not
   require reassigning clients.
5. Open the client's QR dialog and choose the subscription supported by its
   application: the ordinary subscription, sing-box JSON or Clash/Mihomo YAML.
   Application import codes and individual connection links are also available.
   See [subscription formats](subscriptions.md).

## Check the applied configuration

Saved, resolved, installed and actively used states are distinct. The node page shows
template/configuration/access versions, resource errors and certificate observations. New
endpoints are withheld until confirmed. A stale editor save is rejected and retains the
draft; reopen it to load the latest version.

The node's JSON action opens the desired configuration and a separate read-only runtime
view. Desired JSON edits inbound settings, DNS, routes and outbounds; client users and
assignments remain managed by **Clients**. Editing an inherited inbound creates a
node-private definition while retaining its connection identity. Subsequent form edits and
JSON edits read the same saved source. Polling does not replace unsaved text, and a
concurrent configuration or resource change rejects a stale save. Runtime-only fallback
listeners, credentials and generated forwarding outbounds are not editable authoring state.

## API fields and schema versions

For API consumers, `GET node-workspace?id=<node-id>` is a read-only projection of the target
spec, explicit overrides, redacted prepared connections and task states. It does not
materialize or deploy anything. `POST node-dns-zones` accepts a form `data` JSON with `id`,
`auth_type`, optional `email`, and new `token` or `api_key`; omitted credentials reuse the
same stored profile identity. It lists available zones without persisting credentials. Both
cookie and token APIs authenticate these endpoints. Resource writes return the updated
redacted resource bundle; see [domain/certificate API](node-resources.md).

Schema-1 entries accept optional `client_tls` for public client settings such as uTLS
fingerprint. Private keys, client file paths and inline secret material are rejected.
Server-derived TLS identity remains authoritative; REALITY public keys are derived
separately for each node.
