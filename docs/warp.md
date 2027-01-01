# Client WARP-AWG

[English](warp.md) | [Русский](warp.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Create a profile](#topic-1)
1. [Assign devices](#topic-2)
1. [Revoke or replace a registration](#revoke)
1. [Chain panel inbounds and nodes](#topic-3)
1. [Backups and compatibility](#topic-4)
<!-- /contents -->

The panel adds standalone WARP tunnels and chains to a client’s Clash subscription. Mihomo opens the tunnels on the client device. To use one, [create a profile](#topic-1), [assign it to a client](#topic-2) and refresh the subscription.

To reach a panel inbound or a node through WARP, [configure a chain](#topic-3). For Shadowrocket, use its [separate publishing settings](shadowrocket.md).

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
- New profiles start with remote DNS resolution enabled. **Custom** contains
  Google's IPv4 resolvers, `8.8.8.8, 8.8.4.4`. IPv6 stays enabled for the tunnel.
  To use Google's IPv6 resolvers as well, choose **Google**. You can also select
  Cloudflare or Quad9, or enter your own comma-separated addresses. Remote
  resolution requires at least one usable address. Changing I1 leaves the DNS
  list alone. These settings apply to each WireGuard proxy. Global Clash DNS
  policy remains independent.

New profiles start with standard QUIC. Switching presets preserves I1.
In AWG 3.1,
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
| AWG 1.0 | Enter Jc, Jmin and Jmax or choose **12 / 24 / 1250**, **6 / 10 / 50** or **16 / 40 / 70**. Jmin must be at most Jmax. Large counts or sizes can exhaust client resources. |
| AWG 2.0 | Choose I1 and optionally add I2–I5 for Clash. |
| AWG 3.0 | Edit padding, rekey time, rekey timeout, rejection time, keepalive timeout and handshake attempts. Defaults in that order are 27-97, 116-131, 6-9, 171-196, 9-16 and 18-26. Enter nonnegative integer ranges in ascending order without spaces. |
| AWG 3.1 | Toggle `random-trailers` and `disable-cookies` independently. Turning both off disables this set. |

After you change a range in AWG 3.0 or a switch in AWG 3.1, the restore button
beside the section name resets just that section. Turning AWG 3.0 off and back
on keeps your edits, including ranges you left blank.

The last two sets use `version: 3`. With every set disabled the output is plain
WireGuard. A compatible core and peer are required. For example, an ordinary WireGuard
peer may discard a handshake with a random trailer. Profile edits apply on subscription
refresh and reuse the saved keys.

### WARP recovery in Clash

If WARP stops responding after a network change, try **WARP recovery in Clash**
in the AWG profile. Save the profile and refresh the subscription in Mihomo.
This experimental option is off by default. It applies to every client assigned
the profile, including connections that use WARP as a hop.

Each published registration keeps its name. Mihomo gets two copies of the
same connection in a hidden `fallback` group. They use the same key, endpoint
and AWG settings. The panel does not register a second device. While the group
is active, Mihomo checks the primary through WARP every 3 seconds against
`https://1.1.1.1/cdn-cgi/trace` with a 2.4-second timeout. The reserve has
no periodic check. Probes use data and can increase battery use.

If both paths fail, Mihomo can check them again after two connection
failures within 15.5 seconds. This window counts failures. Recovery may
take longer, especially if the application retries infrequently or goes idle.

Only new connections can switch. Retry an interrupted transfer. Both paths
can fail if the endpoint itself is unreachable.

You can keep [shared proxy checks](subscriptions.md#shared-proxy-checks) on.
Compatible groups share the checks for ordinary proxies and chains through WARP.
The recovery pair keeps its own schedule. If you also list WARP directly in
several automatic groups, each group still checks that entry.

The panel applies `exclude-type` to each group before it wraps WARP in a
recovery pair. Excluding `WireGuard` hides the WARP entry in that group only.
Chains through it can still use both paths. Excluding `Fallback` hides the
template's fallback groups and leaves eligible WARP entries available.

A WARP entry used as `empty-fallback` stays a single proxy because Mihomo
requires an individual proxy for that field.

Turn the option off and refresh to restore the original layout. Shadowrocket,
other subscription formats and the panel's own WARP endpoint are unaffected.

### Initial packets for Clash

In a WARP-AWG profile, turn on **AWG 2.0** and choose **I1**. Mihomo sends
these packets to the WARP endpoint before the WireGuard handshake. Names
and ports inside the packets do not change the endpoint, DNS resolvers or
registrations. The client does not place a call or contact a separate SIP server.

A new profile starts with standard QUIC and four extra packets. The table
shows what the editor fills in when you switch I1 or change the STUN attribute.

| I1 selection | Initial values | I2–I5 |
| --- | --- | --- |
| Standard QUIC | 1250 bytes | Off when switching back to QUIC |
| DNS → EDNS0 | `example.com`, A, UDP payload size 1232 | Default |
| STUN → None | No attributes | Default |
| STUN → PRIORITY | `1862270975` | Off |
| STUN → FINGERPRINT | Transaction ID and checksum saved together | Off |
| SIP OPTIONS | `example.com`, Via `client.example.test:5060`, automatic IDs | Default |

Opening a profile preserves its saved settings. Switching formats leaves
custom I2–I5 expressions and pending previews intact. Each format keeps
your edits while the dialog is open. DNS starts with EDNS0 if the panel
supports it. You can still select plain DNS. QUIC with a custom domain
starts with `example.com` when no name is saved.

Choose **Additional packets → Default I2–I5** to fill all four fields with
the same packets as the Default preset. This leaves I1 and the other AWG
settings alone. **Undo** brings back the previous values until you edit a
packet. Alternative and Minimal still start with I2–I5 empty.

To generate your own packets, select fixed or random bytes and set the count
and size. **Preview** compares I2–I5 with their current values. Reducing the
count clears the remaining slots when you apply the change. **Cancel** drops
the preview. **Apply** updates the form and **Undo** restores the previous
values. Save the profile when ready. The next time you open it, you can
edit each expression directly. To remove all four packets, select **Disabled**
and confirm **Clear I2–I5**.

| I1 | What the client sends |
| --- | --- |
| Standard QUIC | The same 1250-byte QUIC Initial on every send. |
| QUIC with custom domain | Enter a host name for SNI. The panel creates the packet on save and keeps it until you change the domain or request a new packet. |
| Hybrid QUIC | A 1200-byte imitation with a QUIC header, random connection ID and random payload. It contains no TLS ClientHello. |
| DNS | Choose A or AAAA and enter the domain. The transaction ID changes on each send. EDNS0 adds an OPT record with the advertised UDP response size (512–65535 bytes). |
| STUN | A Binding Request with a fresh transaction ID. Choose no attribute, SOFTWARE (up to 127 characters) or PRIORITY (1–2147483647). |
| STUN with FINGERPRINT | The saved packet has a fixed transaction ID and checksum. **Generate again** replaces both on save. |
| SIP OPTIONS | Enter the destination domain, sender host and port. Use automatic IDs or enter 16 hex digits each for Branch ID, From tag and Call-ID. The saved IDs stay fixed across sends. **Generate again** replaces automatic IDs on save. |
| Random bytes | Set the length. Mihomo generates the bytes on each send. |
| Manual | Enter one line without YAML quotes. For example, `<b 0x00ff><r 8>` starts with two fixed bytes followed by eight random bytes. |

If you switch from custom QUIC to a Clash-only option such as DNS and save,
the panel remembers the QUIC domain and packet. Select **QUIC with custom
domain** again to reuse them. If you turn off AWG 2.0 with an invalid manual
expression, saving keeps the previous I1 and applies your other changes.

The DNS name and STUN SOFTWARE value are visible in the packet. Keep private
data out of these fields. In manual mode you can combine `<b 0x…>`, `<r N>`,
`<rc N>` and `<rd N>` with at most one timestamp `<t>`.

Each packet can contain 1–1350 bytes in total. With AWG 3.0 and both AWG 3.1
options off, each random block is limited to 1000 bytes and I2–I5 must follow
in order without gaps. Enable AWG 3.0 or either AWG 3.1 option (`version: 3`)
to allow gaps and random blocks up to 1350 bytes.

I2–I5 each accept one fixed or random block, such as `<b 0x00ff>` or `<r 8>`.
Leave a field empty to omit that packet. **Default** fills all four fields.
**Alternative** and **Minimal** clear them. Existing profiles keep their
values after an update. If no preset matches, the editor shows **Custom**.

Save the profile and refresh the existing Clash subscription. The settings
apply to all published WireGuard entries for this profile, including chains.
Turning AWG 2.0 off keeps the settings and omits I1–I5 from the subscription.
Shadowrocket gets the previous custom QUIC or standard QUIC when you choose
a Clash-only I1. It never receives I2–I5.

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

<a id="revoke"></a>

## Revoke or replace a registration

Open **Clients**, edit the client and select **WARP**. Check the profile and registration number before confirming either action.

- **Revoke** removes the key from future subscriptions and queues its removal at Cloudflare. The slot stays empty. Use **Add WARP** to request another registration.
- **Replace** also requests a new key. The client must be active and the profile assigned. Wait for the new registration to appear, then refresh the subscription in the app.

If you need to invalidate downloaded keys, revoke them before deleting the client. Deletion alone starts no new revocations. Pending requests with a known device ID can finish after deletion.

The panel queues automatic revocation when the client is **both disabled and expired**. Disabling an unexpired client or hitting a traffic quota alone leaves the keys in place. Once access is active again, check the assigned profiles. The panel requests missing registrations up to the current target.
<a id="topic-3"></a>

## Chain panel inbounds and nodes

In **Settings → Clash Subscription → Constructor → Chains**, choose a WARP profile and select panel inbounds, nodes or both. You can leave the node list empty for local inbounds. Clear both lists to remove the chains. Apply the draft and save settings.

The panel stores these choices separately from the YAML template. A chain only appears for a client with access to both parts.

Each eligible direct connection normally stays in the subscription. Its additional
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
