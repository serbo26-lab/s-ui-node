# Operating the panel

[English](administration.md) | [Русский](administration.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Sign in and delegate API access](#topic-1)
1. [Interface and subscriptions](#topic-2)
1. [Configure the local core](#topic-3)
1. [TLS, REALITY and providers](#topic-4)
1. [Routes and DNS](#topic-5)
1. [Clients, groups and bulk work](#topic-6)
1. [Expiry, quota and resets](#topic-7)
1. [Delivery, observation and maintenance](#topic-8)
<!-- /contents -->

Start with a [working installation](install.md) and a private HTTPS session. You can run local inbounds without nodes. For a remote server, follow [Connect a node](nodes-quickstart.md).

<a id="topic-1"></a>

## Sign in and delegate API access

1. Confirm the certificate, domain and complete base path, including the final slash. Log in with the administrator set during installation. A **Clients** record gives connection access. It cannot sign in to the panel.
2. In **Admins**, check the last login. Choose **Edit** on the account, supply the current password and the new credentials. Test a new session before leaving the console. Use **Changes** on a card to inspect that actor or on the page to inspect the wider log. Review the time, key, action and affected object. Keep records private.
3. For an integration, open **Admins → Token → Add**. Identify the owner in the description and enter the lifetime in whole days. Zero means no expiry. Save the token in a protected file and [test a read](api.md). To rotate it, verify the new token, delete the old one and check that the old one fails. Changing the password leaves API tokens valid.

<a id="topic-2"></a>

## Interface and subscriptions

Use [Settings → Certificates](certificates.md) to issue a certificate for the panel and subscriptions. If another service terminates HTTPS, check which files that service uses first.

Select the interface, subscriptions or both, then apply the paths and save Settings. Restart the panel after changing TLS paths. Set domains and public URLs separately. Automatic renewal starts when one third of the certificate lifetime remains. Back up the private `panel-certificates` directory beside the database separately from the database file.

Open **Settings**. Record the current values before saving. The table shows backend defaults for an empty database from `service/setting.go`. The installer and migrated data can override them.

| Fields | Meaning and safe use |
| --- | --- |
| `webListen`, `webPort`, `webDomain`, `webPath`, `webURI` | Bind address, port (2095), allowed host, base path (`/app/`) and advertised URI. Empty bind addresses can expose a service on multiple interfaces. A public URI alone does not establish routing. |
| `webCertFile`, `webKeyFile` | Local certificate chain and matching private key paths readable by the service. When TLS terminates upstream, protect the backend leg and verify forwarded scheme and host. |
| `sessionMaxAge`, `trustedProxies` | Zero gives a session cookie. A positive duration is in minutes. Limit trust to reverse proxies that set verified client addresses. This affects login logging and limiting. Configure [HTTP transport IP trust](ip-control.md) separately. |
| `timeLocation` | Defaults to `Asia/Tehran`. Set a valid time zone such as `Etc/UTC` before scheduling. Check the displayed clock and the next reset after saving. |
| `trafficAge` | Keep chart history for the panel and nodes for 30 days by default. **Saving zero days deletes existing history and stops recording it.** Back up first. Quota counters continue to work. Cancel the deletion warning to keep your draft. |
| `statsBucketSeconds`, `nodeStatsBucketSeconds` | The panel groups local traffic into 60-second intervals and node traffic into 600-second intervals by default. Set the node interval to a whole number from 1 to 86400 seconds. Shorter intervals store more rows. Save and restart the panel to apply new intervals. |
| `subListen`, `subPort`, `subDomain`, `subPath`, `subURI`, `subCertFile`, `subKeyFile` | Independent subscription listener, normally port 2096 and path `/sub/`. Check the generated URL against the public origin and the certificate for that name. In the corrected build an empty `subURI` omits only HTTP port 80 or HTTPS port 443. Other ports remain. IPv6 literals use brackets. An explicit URI is used verbatim, so include the intended scheme, path and final slash. |
| `subUpdates`, `subEncode`, `subShowInfo`, `subRemarkPrefix`, `subCustomHeaders` | Suggested update interval (12 hours), link encoding (on), client info (off), remark in names (on) and response headers. Use one `Name: value` per line. Lines starting with `#` are ignored. Never place secrets in shared headers or remarks. |

Save and follow the restart prompt. Check the new origin in a separate session, then test a private subscription from its intended network. If the result is uncertain, reread before repeating. For a failed listener change restore the recorded values through the trusted console using the [installation settings](install.md). Verify both listeners again.

<a id="topic-3"></a>

## Configure the local core

1. In **Basics** choose a log level, output and timestamps. Ensure the process can write to the destination and arrange retention. Use verbose logging only for a bounded investigation. The experimental external controller needs a private address, secret and narrowly allowed origins. Its UI and downloads introduce separate dependencies. The HTTP client settings govern requests that select that client.
2. Under **Outbounds → Add** start with a unique tag such as `lab-direct` and type `direct` if direct egress is intended. For a remote exit supply its host, port, authentication and matching TLS and transport. A `selector` chooses among existing tags. A `urltest` measures candidates against the configured URL. Use a target you control. A good delay does not prove that the intended route matched. Check imported tags before saving a [bulk import](client-integrity.md).
3. **Endpoints → Add** creates a server resource. Choose the supported type for the peer, for example `wireguard`, `tailscale`, `openconnect`, `openvpn-client` or `openvpn-server`. Set unique tags, peer identities, local addresses, permitted networks and routes where applicable. Check possible overlap with the administrative network. Keep key material private. **Add AWG** follows a [separate client workflow](warp.md).
4. **Services → Add** adds a core service. Choose the type first. `derp`, `resolved`, `ssm-api`, `api` and `hysteria-realm` expose type-specific settings. Review listen addresses, authentication, TLS and referenced endpoints or inbounds before enabling one. `oom-killer` uses a memory limit without a listener. The core `api` service does not issue panel APIV2 tokens.
5. Under **Inbounds → Add** select a listener type and tag, a free local address and port, transport and TLS. For a local VLESS test use an unused TCP port, a matching TLS profile and a reachable public name on the client side. Save and assign a test client. For UDP transports check UDP separately. System capture modes such as `tun`, `redirect` and `tproxy` require appropriate operating system permissions and routing. Do not direct the administrative connection back into the capture interface.
6. Reopen each object and check core state, logs and an authenticated connection. The editor can offer types absent from a given binary or client application. Check the build profile, for example Naive availability, before rollout. To undo, remove references first, restore previous routing, then remove the unused test objects in reverse dependency order.

<a id="topic-4"></a>

## TLS, REALITY and providers

Separate panel HTTPS, subscription HTTPS, node management mTLS and client-facing core TLS. A certificate renewed on one surface does not automatically replace independently configured files elsewhere.

1. For an ordinary core listener open **TLS Settings → Add**. Set a unique name. Use certificate and key paths readable on the host running that core or supply PEM text. Text becomes sensitive configuration and can enter backups. Verify the full chain, SAN, validity and key match. On the client side use the intended server name and trusted CA. Avoid **Allow Insecure**. Align ALPN, version range and transport with the client. A mutual TLS policy also needs the trusted client CA or pin and the client's certificate and key.
2. For automatic supply create a tagged **Certificate Provider** before choosing it in a TLS profile. A provider replaces the static material for that selection. Check every consumer before changing a shared provider. For `acme` choose the CA, domains and persistent data directory. Arrange public validation for HTTP or TLS challenges or supply a narrowly scoped DNS-01 account. Alternate local ports require matching forwarding. For `tailscale` confirm the local endpoint or chosen control endpoint and eligible name. A `cloudflare-origin-ca` certificate is for the origin behind the trusted proxy. Ordinary public clients may reject it.
3. For REALITY match the handshake destination and port, server name, server private key, corresponding client public key and short ID. Keep the private key on the server. Changing keys or accepted IDs can break existing imports. For ECH, a supplied configuration takes precedence over DNS lookup by the query name. Check client support before requiring these options.
4. Save, attach to the intended listener, reload the saved values and verify a new handshake from the client. For a node using a shared template, configure [node domains and certificate sources](node-resources.md) and review the applied certificate and renewal state on that node.

<a id="topic-5"></a>

## Routes and DNS

- In **DNS** add named servers. Specify the address and protocol, TLS name where needed and the route used to reach them. Avoid resolving a server through itself. Configure the final resolver and address strategy. Review cache capacity, expiration and reverse mapping before changing memory use or domain matching. Test a new lookup and a cached one.
- In **Rules** set the default outbound, domain resolver and interface policy. Add referenced rule sets before rules. For remote sets check format, download path and update interval. Use a simple rule for a single policy or a logical rule for grouped conditions. Inversion changes which traffic matches. Move specific matches above broad terminal actions. Save the list after reordering.
- For example, route one controlled test domain to `lab-direct` and keep the prior default for other traffic. Test the matching domain and a control domain through the same listener. Check destination, DNS answer and selected outbound in a private diagnostic log. Restore previous order if either check fails. Server DNS and routing do not edit the [Clash client constructor](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/clash-visual.md).

<a id="topic-6"></a>

## Clients, groups and bulk work

1. Open **Clients → Add**. Give the client a unique, hard-to-guess name. Use **Description** for internal notes. The client can see **Remark** as the profile title. Check **Client Remark in Node Names** in subscription settings before filling it in.
2. Choose local inbounds and direct nodes independently. A group such as `LabBasic` inherits every node with the exact matching group rule. Save those rules on **Nodes → Clients**. Changing group membership keeps direct assignments. A rename does not move saved rules. Inspect [effective assignments](nodes-model.md), then confirm delivery before issuing the URL.
3. Set **IP control** separately. Choose a default, then any exact group rule and an individual override only when justified. Zero overrides with unlimited access. Clear the override to inherit. In IP mode, [WARP registration counts](warp.md) follow this limit even with enforcement off. Read [source attribution and transition windows](ip-control.md) before acting on a high count.
4. For many accounts use **Tools → Add Bulk** with a distinct name pattern. Review count, initial terms and assignments. Test a small batch first. Use **Edit Bulk** for the selected clients, groups or all records in the dialog snapshot. Reopen after concurrent changes. Choose one operation, review the targets and verify a changed account and a control account after saving.
5. Adding days affects positive expiry timestamps only. Each day adds 86,400 seconds. Adding volume affects positive quotas only, in units of 1,073,741,824 bytes. Removing direct nodes can leave inherited access. Before deleting a client, [revoke any WARP keys](warp.md#revoke) that should stop working. Back up the database before [importing or replacing records](client-integrity.md).

<a id="bulk-selection"></a>

### Review the selection before a bulk edit

Open **Tools → Edit Bulk**. The editor takes a snapshot of the client list when it opens. The search box, filters and current page only change what you see.

| Scope | Affected clients |
| --- | --- |
| All | Everyone in that snapshot, including hidden clients and other pages |
| Groups | Members of the selected groups at that time |
| Clients | Only the selected IDs |

Leave activation off to preserve the current status when adding days or traffic. Enable it only if you intend to restore access and the new quota and expiry allow it. Changing assignments alone keeps the access state.

An update in another tab cannot add clients to the snapshot. If the list changes, reopen the editor and review the selection. If the save succeeds but the page fails to refresh, reload it before acting again. Check one client inside the selection and one outside it.

<a id="topic-7"></a>

## Expiry, quota and resets

| Decision | Behavior |
| --- | --- |
| Allow access now | Requires enabled state, a future or zero expiry and remaining quota. Current upload plus download reaching a finite quota stops access. A zero quota is unlimited. Lifetime totals do not consume the next period. |
| Delay Start | After usage is observed on an enabled client, Reset Days sets the interval from processing time to expiry or, with Auto Reset, to the next reset. Opening the QR dialog does not start traffic. |
| Auto Reset | Use a positive number of days. After the scheduled boundary, the job rolls current usage into totals, clears current counters and calculates the next interval from processing time. Verify Next Reset and expiry independently. |
| Reset All Traffic (cron) | Empty or `off` disables the schedule. For a monthly boundary use `0 0 1 * *` in the configured time zone. The worker polls every minute. A changed schedule arms the next boundary first. This operation is global. |

### Will a traffic reset restore access?

| Reason for suspension | After a reset |
| --- | --- |
| Quota exhausted | Access can resume while the term is valid. Leave the switch untouched when editing a note or an assignment. |
| Disabled by an administrator | Access stays off. Switching on and then off in the same card before saving also records a manual suspension. |
| Expired | The expiry date stays unchanged. If the client is also disabled, the panel queues [WARP revocations](warp.md#revoke). |
| Unknown after migration | Check the record before enabling it. A reset leaves it disabled. |

A reset moves current usage into lifetime totals and clears both counters. The client card and Auto Reset affect one account. Reset All Traffic and its scheduled run affect all clients present at execution, including hidden accounts. After restoring access, check node assignments and the status of WARP registrations.

<a id="topic-8"></a>

## Delivery, observation and maintenance

- Open the client's QR dialog. Choose **Subscription** for a refreshable address or **Links** for a single connection. Check the actual domain and [output format](subscriptions.md). Base64 offers no secrecy. Test a refresh after a controlled change. For JSON review DNS, routing, final outbound and package exclusions in **JSON Subscription**. For YAML apply the constructor draft and save **Clash Subscription**. Verify the rendered client result in both cases.
- The client chart combines local traffic and usage reported by nodes. A node chart covers all its inbounds. Local and node history have [separate sampling intervals](nodes-maintenance.md). A quota counter can change before the chart does.
- **Disconnect** interrupts active sessions. An eligible account can reconnect. To revoke access change the account and confirm enforcement at every source.
- In **Home → Logs** correlate core errors with **Admins → Changes** and the service journal. Keep subscription URLs, source addresses, credentials and message bodies out of tickets. See [incident checks](troubleshooting.md).
- **Settings → Interface → Maintenance** stops the local core, disconnects its clients and pauses the watchdog. The panel and remote agents can still write data. Follow the [restore procedure](operations.md) before replacing the database. After maintenance, turn the switch off and test a fresh connection.
