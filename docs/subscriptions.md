# Client subscriptions

[English](subscriptions.md) | [Русский](subscriptions.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Choosing an output](#choosing-an-output)
1. [Configuring client output](#configuring-client-output)
1. [WARP-AWG](#warp-awg)
1. [App import](#app-import)
<!-- /contents -->

[Import a subscription or scan its QR code](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/import.md) · [Shadowrocket servers and rules](shadowrocket.md)

A client can use local inbounds, assigned nodes, or both. Each subscription contains that
client's eligible connections and credentials. Client assignments, traffic quotas and IP
limits apply independently of the output format. Creating a node does not assign it to
clients automatically.

## Choosing an output

Open the client's QR dialog. The **Subscription** tab provides subscription URLs and
application import codes. The **Links** tab provides individual connection URLs and QR
codes. Refreshing a subscription updates its connection list; an individual link describes
one connection.

| Output | URL selection | Contents |
| --- | --- | --- |
| General subscription | Use the subscription URL without a format parameter | Selects an output for recognized applications; otherwise returns connection links, optionally Base64-encoded according to panel settings |
| sing-box | Add `?format=json` | Client JSON generated from the sing-box subscription settings |
| Clash/Mihomo | Add `?format=clash` | Client YAML generated from the Clash template and its settings |
| Happ | Add `?format=happ` | Compatible connection links using the link subscription's encoding setting |
| Shadowrocket (experimental) | Add `?format=shadowrocket` | YAML server list; signed `.conf` rules use a separate URL |

An explicit format takes priority over User-Agent detection. Without it, the backend
recognizes Happ, Clash/Mihomo-family applications and the official sing-box applications.
Detection uses the application's product identifier; mentioning another core elsewhere in
User-Agent does not change the selected output. Unrecognized applications receive connection
links. Base64 is a setting for link output, not a separate URL format; it does not affect
JSON or YAML.

Application import codes wrap subscription URLs. They are not additional configuration
formats. Happ converts SOCKS5 URLs to `socks://` and omits HTTP/HTTPS proxy URLs. Protocol
and option support depend on the selected format and the application's core and version.
Check that the receiving application supports the connections you configure.

An active subscription may temporarily have no connections for a format, for example
while nodes confirm their assignments after [recovery](nodes-maintenance.md#backup-and-restore).
Downloads still return HTTP 200. With no selectable connections, sing-box JSON keeps
the template targets `proxy`, `auto` and `direct` and blocks TCP and UDP through all
three. In Clash, empty default groups and empty `ALL` expansions without another
source use `REJECT`. Explicit routes and provider references in the template remain
available. With WARP enabled, a selector with no matching proxy, no named source
and no included provider uses `REJECT` as well. A provider list has to contain
at least one source for `include-all-providers` to supply a group.
Refresh the subscription once the nodes confirm access.

## Configuring client output

Each output has its own settings:

- Link subscriptions use the connection settings and link-subscription options.
- sing-box JSON uses its own settings and template.
- Clash/Mihomo YAML uses its own template, including the visual editor for rules,
  rule sets, sub-rules, proxy groups and DNS.
- Shadowrocket has a separate rule template and publishing switch (off by default).
  See the [guide](shadowrocket.md).

The visual editor changes Clash/Mihomo client output only. Server and node inbounds, DNS and
routing are configured separately in the panel.

The Clash generator checks destinations separately for each client, including
those in `sub-rules`. A client who lacks a node or WARP chain may receive fewer
rules than the template shows. Check the last reachable rule in both the main
list and each sub-list. If you use `MATCH,Proxy` with the default groups disabled,
make sure the client actually receives a group named `Proxy`.

In `IP-CIDR,192.0.2.0/24,src,no-resolve`, `src` is the destination and
`no-resolve` is an option. Logical rules and regular expressions can contain
commas, so their destination comes last. If you named an output `src` or
`no-resolve`, check any rules that older versions omitted.

If a group loses all its members, an explicit `empty-fallback` takes priority
over automatic filling. Use `empty-fallback: REJECT` to block traffic when the
only WARP chain in the group is unavailable. If a named fallback is also
unavailable, the panel uses `REJECT`. Without an explicit fallback, the panel
keeps its previous behavior. Groups supplied by a proxy provider can still
receive members on the client.

When the panel numbers a node or WARP chain, a `select` group's
`default-selected` follows the first assigned name only if that connection
survives the group's filters. Explicit numbers and selections in groups that
use proxy providers stay unchanged. The client can restore its saved choice.

For HTTP rule sets, `proxy: West` follows the first number assigned to the
managed node `West`. An explicit name such as `West #2` stays unchanged.
If the client has no such connection, the download can fail. For a shared
template, choose a group available to all recipients.

Check the generated YAML before relying on `PASS-RULE`. The name filter can
drop it. A successful import alone does not tell you which rule handled a
connection. With `rule-providers`, the client reads local files or fetches URLs.
Subscribers can see any credentials you include in the template.

If a rule works in the downloaded YAML but not in the app, compare the profile
the core loaded with the file you downloaded. In Clash Mi, **Overwrite** also
replaces `sub-rules` and `rule-providers`. Choose **Do not overwrite** to use
the subscription rules as supplied. To put local rules first, choose
**Overwrite - Insert at Beginning**.

On OpenWrt, OpenClash can move a provider path such as `./lists/work.yaml`
to `./rule_provider/work.yaml`. Use distinct filenames for different sets.
For `type: file`, check that the file exists at the path the core reads.
For `type: http`, that path holds the cache.

For node connections, generation uses confirmed applied settings and client access. Pending
grants and unconfirmed new endpoints are withheld. Local and remote connections use the
selected output format. See [client assignments](nodes-model.md).

External links and subscriptions configured for a client also pass through the selected
converter. Importing an external connection does not add its protocol to the panel's or
agent's sing-box core. Review template-specific constructs and dynamic connection references
in the generated subscription for that client.

Generated names are unique within each JSON or YAML subscription. A local
connection, a node or an earlier imported link keeps its name when a later
connection has the same label. The later one receives a numeric suffix.
In sing-box JSON the panel updates references to a renamed detour from
the same imported subscription. In Clash, names already assigned to template
proxies, groups and built-in routes take precedence over generated names.
Mihomo reserves `DIRECT`, `REJECT`, `REJECT-DROP`, `COMPATIBLE`, `PASS`,
`PASS-RULE` and `GLOBAL`. A generated proxy with one of those exact names
gets a suffix. A rule targeting the built-in name keeps its meaning.
Keep names within a custom template distinct. Check any literal names in
your rules after changing assignments. Original links stay unchanged.

When you save a Clash template or change **Support 'all'**, the panel checks
explicit references between proxy groups. If a new link creates a cycle such
as `A → B → A`, the panel rejects the entire settings change. The API returns
`clash_group_cycle` in the error message. You can still repair an existing cycle
or save unrelated settings. The check accounts for `exclude-filter` and leaves
client-specific proxy names and provider names to the subscription generator.

Subscription URLs, exported configurations and individual links contain access information.
Keep them out of source repositories, issues and public artifacts.

### Shared proxy checks

If several `url-test` or `fallback` groups check the same proxies, open **Settings → Clash Subscription** and turn on **Shared proxy checks**. Leave it off for clients without Mihomo inline provider support. Use custom groups with the default groups disabled. The initial interval is 60 seconds and the timeout is 5000 ms. Both values must be positive integers. The interval can be at most one day and the timeout must be shorter than the interval.

Save the settings and select a client to compare the estimated number of checks per cycle. The preview uses saved data and skips clients with remote subscriptions. One check may open several connections. Manual tests, retries and idle groups can change the actual totals.

The panel puts eligible proxies and chains in the `Shared` inline provider only if they already receive checks and both the check count and the scheduled rate decrease. Automatic groups sharing a check must agree on the URL, expected status and `lazy` setting. The panel keeps the original checks if the template supplies providers or static proxies, a rule needs a proxy by name, or it cannot preserve the order of group members.

With [WARP recovery](warp.md#warp-recovery-in-clash) enabled, a chain keeps its original WARP group as the first hop. Only the chain goes into `Shared`. Each automatic group that also lists the WARP connection itself still checks that entry on its own schedule. The preview counts those checks on both sides of the comparison. The recovery pair's internal probes are outside this estimate.

The shared interval and timeout apply to the generated profile. The template and subscription URL stay intact. To restore the original schedule, turn the option off, save and refresh the subscription in the app.

## WARP-AWG

[Client WARP-AWG](warp.md) adds numbered WireGuard proxies and optional node chains to Clash/Mihomo YAML. The default Auto group skips WARP and its chains. Custom groups can include them. A WARP-only policy hides the direct route.

## App import

Use `?format=import-clash` or `?format=import-happ` on an existing subscription URL to request HTML under the same access checks. The app receives the standard `format=clash` or `format=happ` URL. Automatic launch requires HTTPS and may need a second tap. Omit subscription paths from reverse proxy logs and keep debug logging off on public hosts.

To add the subscription on another device, select **Show QR code** and scan it in Clash Mi or Happ. The code contains the same URL as **Copy link**. If a reverse proxy changes the host or path, set the public subscription URI so the panel can match the address in the browser.

The existing SQL settings store holds `subImportApps` as a JSON string. Read the current settings, edit the desired fields and save the complete catalog through the settings API. See `service/sub_import_apps.json` for the seed. Saved values take effect on the next request. Downloads require HTTPS. Use `happ://add/{url}` for Happ and `clashmi://install-config?url={encoded}` for Clash Mi. Clash Mi also accepts a URL-encoded `name` and `overwrite=true` or `overwrite=false` once each. Keep the placeholder unchanged. The page handles Clash Mi’s extra decoding step. Never include secrets. Regional store links do not change the account region.

The page uses the browser’s `Accept-Language` header to select English (fallback), Russian, Persian, Vietnamese, Simplified Chinese or Traditional Chinese. Restoring defaults for one app resets its URLs and launch template without changing its switch. Save to apply the reset.

Under subscription settings, select **Quick subscription import** and the apps to offer. The master switch `subImportEnabled` defaults to true. Switching it off preserves the per-app `disabled` flags. A blank URL hides its button. Regional links require iOS or macOS. Leave all platforms and Other versions empty to omit downloads entirely.

A full `/load` response lists available `clash`, `happ` and `shadowrocket` imports in `subImportFormats`. Disabled pages reject even previously shared links. Client Info and custom HTTP headers are omitted from import HTML only. Ordinary subscriptions keep their settings.

<a id="shadowrocket-import"></a>

### Happ routing

Use `full:cdn.example.test` for one exact host and `domain:example.test` for the domain and its subdomains. Both entries belong in the domain list.

New installations have no routing profile. Once published, `?format=import-happ` offers to install the profile or download it as JSON from `?format=happ-routing`. Both require an active subscription and quick import enabled for Happ. The regular `?format=happ` response remains a list of connections.

When rules are published, the page waits for a tap so mobile browsers can show both actions. Add the subscription first, return to the page and install the rules. Both the install and copy buttons use the same standard Base64 payload with padding. Without a published profile, quick import still attempts to open the app on page load.

The install button uses [Happ's routing link](https://www.happ.su/main/dev-docs/routing) `happ://routing/onadd/`. Happ activates the profile and replaces one with the same name. To pick up changes, install the profile again and reconnect. Unpublishing keeps the saved settings and leaves previously imported profiles on the device.

With **App default**, the panel omits the corresponding `Geositeurl` or `Geoipurl` field. [Happ’s routing guide](https://www.happ.su/main/dev-docs/routing) lists the [Loyalsoldier releases](https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest). For Russian lists such as `ru-blocked`, choose RunetFreedom for [GeoSite](https://github.com/runetfreedom/russia-blocked-geosite) or [GeoIP](https://github.com/runetfreedom/russia-blocked-geoip). Each choice sets only that file’s URL. Happ downloads the databases. The panel server does not store or fetch them.

The editor fetches category names from the frontend repository’s [happ-geo branch](https://github.com/serbo26-lab/s-ui-frontend-node/tree/happ-geo). A daily GitHub Actions workflow verifies the database checksums and publishes changed lists. If the update fails, the previous lists remain available. Suggestions do not change the URLs or rules sent to Happ.

Before publishing, check the URLs and categories. Different builds can use different entries under the same name. All subscribers receive the same profile, so keep tokens and other secrets out of the URLs.

### Shadowrocket in Quick subscription import

Both `?format=import-shadowrocket` and the existing `{client}/shadowrocket/install` route use
the same catalog, active-client check, language selection, download links and privacy headers.
The two-step page requires Shadowrocket publishing, the master import switch and the
Shadowrocket app switch. Disabling quick import removes the installation URL from the client
dialog. Existing YAML and rules URLs keep working for authorized clients. Disabling publication
also closes both update endpoints. A missing rules template leaves the server list available.

The default action is `shadowrocket://add/{url}`. The optional June action is
`shadowrocket://add/sub://{base64}?remarks={remarks}`. It uses standard padded Base64 of the
complete prepared URL in UTF-8, including the format parameter, and `encodeURIComponent` of the
same title as the subscription headers. Copy and QR carry the original HTTPS URLs. Manual
Subscribe is always an alternative. The fixed second action adds the separate configuration
after the user checks the list. Neither step starts automatically. Test import, refresh and
activation on the device.

A saved Clash Mi and Happ catalog remains valid. The third entry comes from the embedded
defaults until customized. A two-app update preserves existing Shadowrocket overrides. Restore
one entry in Settings and save to reset its launch and download fields without changing its
switch. Configure only public HTTPS downloads without placeholders, markup or credentials.
Regional App Store links are shortcuts. Availability depends on the device and region. No custom
HTML or script is loaded from settings.
