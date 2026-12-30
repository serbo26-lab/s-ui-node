# Client WARP-AWG

[English](warp.md) | [Русский](warp.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Create a profile](#topic-1)
1. [Assign devices](#topic-2)
1. [Link nodes](#topic-3)
1. [Backups and compatibility](#topic-4)
<!-- /contents -->

Use one Clash/Mihomo subscription to offer a client direct node connections, standalone
WARP and selected nodes reached through WARP. The panel prepares the subscription.
Mihomo runs the tunnels on the client device. Configure the matching backend and
frontend together.

<a id="topic-1"></a>

## Create a profile

Open **Endpoints → Add AWG**, enter a unique tag and save. Ordinary **Add** still creates
server endpoints. An AWG profile is a client template. Saving it neither registers a
device nor starts a server tunnel. It cannot be selected as a server route.

- The default is `engage.cloudflareclient.com:2408`. The form also accepts its Consumer
  address `162.159.192.1` on port 2408. Manual entry follows the same list. Cloudflare's
  [firewall documentation](https://developers.cloudflare.com/cloudflare-one/team-and-resources/devices/cloudflare-one-client/deployment/firewall/)
  distinguishes Consumer WARP from Cloudflare One. Other ranges and fallback ports
  have not been verified for Consumer WireGuard.
- IPv6 and UDP start enabled. The MTU defaults to 1280 and accepts 1280–9000 with IPv6
  or 576–9000 without it. Turning IPv6 off omits the IPv6 address, route and DNS entries
  while retaining the registration.
- New profiles enable Persistent Keepalive (25 seconds) and Refresh server IP
  (30 seconds). Each interval accepts 1–65535 seconds. Turning a switch off
  omits its WireGuard parameter. Existing profiles keep their settings.
- For a server hostname, Mihomo checks DNS on the next new connection after
  the interval expires. Only a changed address updates the endpoint. Fixed IP
  addresses omit `refresh-server-ip-interval`. This setting does not track the
  client’s IP or force a reconnect.
- Remote DNS resolution starts enabled with Google. Select Cloudflare, Quad9 or
  **Custom**. Enter comma-separated IP addresses, for example
  `192.0.2.53, 2001:db8::53`. Use a reachable resolver for your network. At least one
  usable address is required when remote resolution is enabled. These settings apply
  to each WireGuard proxy. Global Clash DNS policy remains independent.

All three presets use the standard 1250-byte I1 packet. In AWG 3.1,
`disable-cookies` is on and `random-trailers` is off.

| Preset | Jc / Jmin / Jmax | I2–I5 for Clash | AWG 3.0 |
| --- | --- | --- | --- |
| Default (new profiles) | 12 / 24 / 1250 | Four distinct 8-byte packets | Default ranges |
| Alternative | 6 / 10 / 50 | Empty | Default ranges |
| Minimal | 6 / 10 / 50 | Empty | Off |

Switching presets leaves both WireGuard intervals and the client registrations
unchanged. To apply a new interval to an existing profile, edit the profile
and save it, then refresh the subscription in the client.

| Set | Fields |
| --- | --- |
| AWG 1.0 | Set Jc, Jmin and Jmax manually or choose 6/10/50 or 16/40/70. Jmin must be at most Jmax. Large counts or sizes can exhaust client resources. |
| AWG 2.0 | Use the standard I1 or enter a DNS name such as `www.example.com` without a scheme, port or path. The panel generates a QUIC Initial in memory and stores it. The name sets the ClientHello SNI. It does not change the WARP server. |
| AWG 3.0 | Edit padding, rekey time, rekey timeout, rejection time, keepalive timeout and handshake attempts. Defaults in that order are 27-97, 116-131, 6-9, 171-196, 9-16 and 18-26. Enter nonnegative integer ranges in ascending order without spaces. |
| AWG 3.1 | Toggle `random-trailers` and `disable-cookies` independently. Turning both off disables this set. |

The last two sets use `version: 3`. With every set disabled the output is plain
WireGuard. A compatible core and peer are required. For example, an ordinary WireGuard
peer may discard a handshake with a random trailer. Profile edits apply on subscription
refresh and reuse the saved keys.

### Additional Clash packets

You can edit or clear each I2–I5 field under **AWG 2.0**. Selecting
**Default** fills all four fields again. **Alternative** and **Minimal**
clear them. To change only the number and size of noise packets, edit AWG 1.0.

Updating the panel leaves existing profiles intact. The editor shows **Custom**
for saved settings that no longer match a preset.

Enter one expression per field, from 1 to 1350 bytes. For example, `<b 0x00ff>`
sends two fixed bytes and `<r 8>` asks Mihomo to generate eight random bytes.
Fill I2–I5 in order. You can skip fields if AWG 3.0 or either AWG 3.1 option
is active (`version: 3`). Changing the I1 domain leaves I2–I5 intact.

Turning off AWG 2.0 keeps the fields in the profile and omits I1–I5 from
the subscription. Save the profile and refresh the same Clash URL. Each
published WireGuard entry for this profile gets the packets, including
entries used by chains. Shadowrocket does not receive I2–I5.

<a id="topic-2"></a>

## Assign devices

```mermaid
flowchart TD
  A[Client and assigned profile] --> B[Fixed count or effective IP limit]
  B --> C[Queue missing slots]
  C --> D{Provider result}
  D -->|Retry-After| E[Pause queue and recheck assignment]
  E --> C
  D -->|Saved ID and token| F[Retrieve missing device details]
  D -->|Uncertain| G[Check device and revision before manual retry]
  F --> H[Successful registrations by number]
  H --> I[First N or all at zero]
  I --> J[Clash subscription read]
```

In **Clients**, select one or more **Warp** profiles below **Nodes** and save.
Reopen the client and select **Warp** between Config and Links. The tab shows the
fixed count or the current IP limit and its source, along with the status of each registration.
Device details are sensitive. Open them only in a private administrator session.

Registrations use the generic device name `s-ui`. The provider receives the public key and registration metadata. The panel keeps its host name private and rejects redirects during registration, details lookup and license changes.

Open **Clients → WARP** to choose how many registrations the panel creates
for each client and each assigned profile.

- **Fixed count** accepts a whole number from 1 to 100. The default is 1.
  With a count of 2, a client with two profiles gets four registrations.
  Increasing the count queues only missing registrations. Reducing it hides
  surplus keys from the subscription and keeps them for later reuse.
- **Use the client’s IP limit** follows the client override, then the exact
  group rule, then the panel default. This works even with IP enforcement off.
  Switching to this mode preserves the previous fixed count.
- With a positive limit N, the panel creates missing registrations and publishes the
  first N successful ones by number. Reducing the limit keeps the surplus.
  After a provider pause, the panel checks the current limit before creating
  another device automatically. It still retrieves details for accepted devices.
  After a successful manual addition the panel rechecks the current limit
  against completed registrations. If more are needed it can revisit an earlier
  rejection. This does not authorize an automatic retry of an unanswered request.
- In IP mode, a limit of zero creates one if needed and publishes every successful registration.
  Clearing an override restores inheritance.
- In fixed mode, **Add WARP** restores a manually removed registration if there
  is room. In IP mode it can add one above the limit. **Retry** retries failed
  slots. The panel processes registrations one at a time across all clients,
  waiting at least 10 seconds between attempts. After a Cloudflare rate limit, the
  entire registration queue pauses until `Retry-After` expires (one minute when
  absent). The pause survives a panel restart. While active, the administrative
  status response includes the earliest retry time in `retry_after` (Unix
  milliseconds). A failed details request resumes the
  saved device registration. When a registration response contains a device ID
  and token but no account license, the panel saves the identity and key before
  fetching details. Retries use that device, including after a restart. Incomplete
  devices stay out of subscriptions. Reopening a subscription never registers a device.
- A lost registration response, server error or interrupted POST can leave a
  saved key without a confirmed device. The panel withholds that entry and
  skips automatic resubmission, including after a restart or reassignment.
  The administrative status marks that slot with `uncertain: true` without
  exposing the saved key. Check the provider's device list before using **Retry**. This command can
  send a new POST for each unconfirmed slot in the selected profile. If the
  previous result is unclear, leave the slot pending to avoid a duplicate.
- Reload open tabs after updating the panel. For **Retry**, the updated browser
  sends `manual: false` and a `retryPlan` array to `api/warp/register`. Each
  failed slot contributes its number, uncertainty flag and, when present,
  the opaque `revision` from status, in ascending slot order. For example,
  `[{"number":1,"uncertain":true,"revision":"example"}]`. Copy the value
  exactly. Older records can lack a revision until the next incomplete save.
  The panel stores a new revision before sending a registration and on
  each failed result, independently of the private key. A second lost reply
  invalidates the first confirmation even if the warning looks identical.
  The panel compares this list in the transaction that queues the retry.
  If it changed, the panel returns `warp_retry_changed` and queues nothing.
  Review the refreshed status before trying again. Old tabs and API callers
  that omit `retryPlan` retain the previous behavior without this check.
  **Add WARP** still uses `manual: true` without a plan.
- Detaching a profile cancels the rest of its queued work. A request already
  under way can still complete. The panel retains the result and existing keys
  for the client. Reassigning the profile checks the current registration target and does
  not carry over an earlier **Retry** command. A provider rejection of a retry
  leaves the original unanswered request unconfirmed. A retry paused by
  `Retry-After` can resume only while the same assignment remains in place.
- Copying a client does not copy keys. Deleting a profile removes assignments
  and chains but retains the registrations on each client.
  A newly created profile has a new identity. Deleting
  a client deletes its local registrations without starting new revocations for
  active devices. Already pending revocations (including expiry of disabled clients)
  with known provider identities survive deletion and retry until Cloudflare confirms
  removal. Previously downloaded keys remain valid until their device is revoked.

<a id="topic-3"></a>

## Link nodes

In **Settings → Clash Subscription → Constructor → Chains**, add a profile, select
the destination nodes and confirm the row. Apply the draft and save Settings. Edit
the node selection or remove the row to change the relationship. Chains are stored
separately from the YAML template. They do not grant client access.

Each eligible, confirmed ordinary node connection keeps its direct entry. Its additional
entry references the standalone tunnel by `dialer-proxy`. UDP-only transports such
as Hysteria2 require UDP on the intermediate profile. With five published registrations
and ten eligible connections the subscription adds five tunnels and fifty chains.
A WARP-only group omits the direct node entry, including in formats without chain support.

If several registrations are published, use a specific number
in a filter when you want the same tunnel in several groups. There is no automatic
device assignment or synchronized selection across groups. Anyone with the link can
read **all published private keys** for that client. Share it only with trusted users.

### Clash group composition

The panel-generated Auto group remains direct-only. An explicitly defined custom
group (including a custom Auto) can select WARP, chains, ordinary connections, or
any combination, in `select`, `url-test`, `fallback` and other supported group types.
Generated routes are not forcibly inserted into Rules or another custom selector.
The panel resolves generated names separately for each client, including WARP-only
node assignments. Hiding a direct connection keeps its chain name intact.

A node named `Poland` appears as `Poland`. With a single registration for the
`Russia` profile, its chain is `Poland via Russia`. The standalone tunnel keeps
the name `Russia #1`. If the policy allows multiple registrations, each chain
also includes its registration number, for example `Poland via Russia #2`.

When two protocols share a node, plain subscription links can use the same
name. In Clash and sing-box, repeated names become `Poland #1` and `Poland #2`.
With one WARP registration, the chains are `Poland via Russia #1` and
`Poland via Russia #2`. With several registrations, `Poland #1 via Russia #2`
means the first connection through the second registration.

An exact reference to `Poland` in a template still selects the first connection.
To select both, use a group filter such as `^Poland( #[0-9]+)?$`. Check any
filters that relied on protocol names. Saved templates stay unchanged.

The existing constructor supports `filter`, `exclude-filter`, `include-all-proxies`,
and `hidden`. The same bounded regexp2 syntax (including lookarounds and backtick
alternatives) applies to legacy filter-only groups and native include-all groups.
The legacy filter selects generated names; native include-all also considers
template proxies. When S-UI ALL expansion is enabled, a filter also restricts ALL.
Explicit members are retained unless excluded. Empty filtered groups without
providers use REJECT, unless a valid explicit `empty-fallback` is configured.
The default Auto still uses REJECT if no direct route exists.

To expose only your own selectors, disable the panel's default groups in Clash
subscription settings. For example (use the actual profile tag and names):

```yaml
proxy-groups:
  - name: Rules
    type: select
    proxies: [Russia Auto, Reserve Auto, Main Auto]
  - name: GLOBAL
    type: select
    proxies: [Main Auto, Reserve Auto, Russia Auto]
  - name: AI
    type: select
    proxies: [Main Auto, Reserve Auto]
  - name: YouTube
    type: select
    proxies: [Main Auto, Reserve Auto]
  - name: Russia Auto
    type: fallback
    hidden: true
    filter: '^Russia #[0-9]+(-[0-9]+)*$'
  - name: Reserve Auto
    type: url-test
    hidden: true
    filter: ' via Russia( #[0-9]+)?(-[0-9]+)*$'
  - name: Main Auto
    type: url-test
    hidden: true
    filter: '^(?!Russia #)(?!.* via Russia( |-|$)).*$'
rules:
  - MATCH,Rules
```

A broad filter intentionally includes every matching route; use a narrow filter
to keep other WARP profiles or their chains out. The example assumes only the
Russia WARP profile. For multiple profiles extend the exclusion pattern to cover
their tags too. Inspect the generated subscription via its normal Clash link
after saving the template and changing client group assignments.

<a id="topic-4"></a>

## Backups and compatibility

Use the fork's regular [backup](backup-compatibility.md) to preserve profiles,
assignments, device credentials and chains. Protect the file like the panel database.
Export for original S-UI omits these extensions. Device ID, access token and license
key stay out of subscriptions. See [client subscriptions](subscriptions.md) for
format selection and importing a link.
