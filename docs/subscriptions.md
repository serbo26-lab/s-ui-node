# Client subscriptions

[English](subscriptions.md) | [Русский](subscriptions.ru.md)

A client can use local inbounds, assigned nodes, or both. Its subscription is
assembled from eligible connections and its own credentials. Assignments and
traffic/IP limits apply to the client independently of its subscription format.
Creating a node does not assign it to clients automatically.

## Choosing a format

Open the client's QR dialog. The Subscription tab offers subscription addresses
and application import codes; Links contains individual connection URLs and QR
codes. A subscription can be refreshed after changes, while an individual link
represents a single connection.

| Format | Address | Content |
| --- | --- | --- |
| General subscription | The ordinary subscription URL | Selects a format for recognized applications; otherwise returns connection links, optionally Base64-encoded by panel settings |
| sing-box | Add `?format=json` | Client JSON generated using the sing-box subscription settings |
| Clash/Mihomo | Add `?format=clash` | Client YAML generated using the Clash template and its settings |
| Happ | Add `?format=happ` | Compatible connection links, using the link subscription's encoding setting |

An explicit format takes priority over User-Agent detection. Without it, the
backend recognizes Happ, Clash/Mihomo-family applications and the official
sing-box applications. Other applications receive the general link output;
the backend does not select JSON just because a User-Agent mentions sing-box
somewhere in its text. Changing Base64 encoding affects link output, not JSON
or YAML. There are no separate `format=base64` or `format=raw` endpoints.

The QR dialog also offers application import codes. These wrap subscription
addresses; they are not additional configuration formats. Happ adapts SOCKS5 URLs
to `socks://` and omits HTTP/HTTPS proxy URLs. Support for other protocols and
settings depends on the selected format and the application's core/version.
A generated subscription does not guarantee that every application supports
every configured protocol.

## Editing client configuration

Ordinary link subscriptions use the connection settings and subscription options.
Sing-box JSON has its own settings/template. Clash/Mihomo has a separate YAML
template, including its visual editor for rules, proxy groups and DNS.
Changes in that editor affect Clash/Mihomo output only; they do not configure
the server's DNS/routes, node inbounds, or another subscription format.

For node connections, generation uses confirmed applied settings and client
access. Pending grants and unconfirmed new endpoints are withheld. Local and
remote connections use the selected output path; a node does not require the
client to choose Clash/Mihomo. See [assignments](nodes-model.md).

External links and subscriptions configured for a client also pass through the
selected converter. Importing an external connection does not add its protocol
to the panel's or agent's sing-box core. Template-only constructs and dynamic
connection references should be checked in the generated client subscription.

Subscription URLs, exported configurations and individual links contain access
information. Keep them out of source repositories, issues and public artifacts.
