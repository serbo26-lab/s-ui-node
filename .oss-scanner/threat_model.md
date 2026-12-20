# Threat model: s-ui-node

[English](threat_model.md) | [Русский](threat_model.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](../docs/index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Components and trust boundaries](#topic-1)
1. [Review scope](#topic-2)
1. [Scanner environment](#topic-3)
1. [Severity](#topic-4)
1. [Reports and patches](#topic-5)
1. [Documented defaults](#topic-6)
<!-- /contents -->

<a id="topic-1"></a>

## Components and trust boundaries
s-ui-node is a self-hosted web panel that manages an embedded sing-box proxy core (inbounds, outbounds, endpoints, TLS, clients, traffic limits). The panel binary (`sui`) provides these services:

- Admin panel (`web/`, `api/apiHandler.go`): a Vue SPA (`frontend/`, a submodule) plus a session-cookie JSON API under `<base>/api`. Login, password change, config save, DB import/export, token management, self-update. Reachable from the Internet in most deployments; anyone can reach the login form.
- Token API (`api/apiV2Handler.go`, `<base>/apiv2`): the same actions, authenticated by an API token header instead of a session.
- Subscription server (`sub/`): a separate listener that serves `/<subPath>/<subid>` (plain links, `?format=json`, `?format=clash`, `?format=happ`) to every end user. It is unauthenticated apart from knowing the `subid`, and is accessible to the panel's end users.

Untrusted input:

- Everything an unauthenticated Internet client sends to the panel port and
the subscription port (paths, headers, cookies, `X-Forwarded-*`, Host, query strings, the
login body).
- Subscription IDs and query parameters on the subscription server.
- Remote
content the panel fetches: external subscription URLs (`util/subToJson.go`), link/sub
conversion (`linkConvert`, `subConvert`), GitHub release metadata and downloads for
self-update (`service/update.go`, `service/upgrade.go`), Cloudflare WARP API responses
(`service/warp.go`).
- Remote node observations and acknowledgements (`nodes/`,
`nodeagent/`) are authenticated, but their identity, epoch and revision still need
validation before changing panel state.
- An uploaded database file (`importdb`,
`database/backup.go`) is operator-supplied but should still never lead to code execution or
file writes outside the DB folder.

Trusted: the operator with a valid admin session or API token is trusted to configure the
proxy (they can already point sing-box anywhere). Local shell access to the host, and the
CLI (`cmd/`, `s-ui.sh`, `install.sh`), are out of the attacker's reach and out of scope.

<a id="topic-2"></a>

## Review scope
Most important:
- Authentication and session handling: `api/session.go`, login and brute-force limiting (`service/login_limit.go`), token checks in `api/apiV2Handler.go`, CSRF / same-origin checks (`middleware/csrf.go`), domain validation (`middleware/domainValidator.go`), trusted-proxy handling in `web/web.go`.
- Subscription server (`sub/`): anything that lets one client read another client's config or credentials, enumerate `subid`s, or reach panel functionality.
- Anything that turns panel input into commands, files or paths: `service/upgrade.go` (`exec`, `systemd-run`), DB import/backup, TLS certificate and key file paths (`service/tls.go`, `util/cert.go`).
- Restricted host operations (`nodehost/`) must remain limited to the owned installation; administrator API input must not become arbitrary root commands. IP-control observations (`antiabuse/`) need verified source addresses, client scope and freshness.
- Server-side requests to attacker-influenced URLs (SSRF from `linkConvert` / `subConvert` / external subscriptions).
- Stored XSS in the panel from data that non-admins control (client remarks via subscriptions, external subscription content, sing-box log lines shown in `Logs.vue`).

Less important but in scope:

- Generation of link subscriptions, sing-box JSON, Clash/Mihomo
YAML and Happ output (`util/`, `sub/*Service.go`) where malformed input should not corrupt
other clients' entries.
- Stats and cron jobs (`cronjob/`).

Out of scope:

- sing-box itself and other third-party Go modules; report only how this fork
misuses them.
- npm/Go dependency CVEs without a reachable path in this fork.
- Issues that
require an already-authenticated admin to attack themselves (e.g. an admin putting a bad
outbound in their own config).

<a id="topic-3"></a>

## Scanner environment
- The image built by `.oss-scanner/Dockerfile` has the binary at `/src/sui`. Run it with a scratch DB: `SUI_DB_FOLDER=/tmp/sui-db /src/sui` (first run creates the DB and default admin; `/src/sui admin -h` and `/src/sui setting -h` show how to set credentials, ports and paths).
- The panel defaults to port 2095 and the subscription server to 2096; both are plain HTTP unless TLS is configured.
- Tests: `. ./build-tags.sh && go test -tags "$(tags_for test)" ./...` from `/src`. End-to-end API tests live in `api/login_e2e_test.go` and `api/apiv2_e2e_test.go`; subscription hardening tests in `sub/hardening_test.go` and `sub/anti_probing_test.go` are good templates for reproducers.
- Frontend: `cd /src/frontend && npm test` (vitest).

<a id="topic-4"></a>

## Severity
- **Critical:** unauthenticated remote code execution; unauthenticated authentication bypass to the panel or token API; unauthenticated read of the database, admin credentials or API tokens.
- **High:** RCE, arbitrary file read/write or command injection that needs an admin session or token; reading another client's subscription/credentials without knowing their `subid`; SSRF from an unauthenticated position; stored XSS in the admin panel triggered by data a non-admin controls; CSRF that performs a state-changing admin action.
- **Medium:** SSRF that requires admin; login rate-limit bypass; session fixation or sessions that survive logout/password change; information disclosure of server internals to unauthenticated users; DoS that one unauthenticated request can trigger (crash, unbounded memory).
- **Low:** DoS that needs sustained traffic or admin access; missing hardening headers; issues only exploitable with a misconfigured reverse proxy.

A finding without a working reproducer against the built binary or a test should be rated
one level lower.

<a id="topic-5"></a>

## Reports and patches
- Include a Go test (in the style of the existing `*_test.go` files) or a `curl` sequence against a freshly started `sui` as the reproducer.
- Keep patches minimal and `gofmt`-clean; build tags belong in `build-tags.sh`, not inline.

<a id="topic-6"></a>

## Documented defaults
- Default credentials on a brand-new install are documented and changed during setup; do not report them.
- The panel and subscription server listening on plain HTTP by default is intended (TLS is optional and often terminated by a reverse proxy).
- The container starting as root by default is intentional (TUN needs `CAP_NET_ADMIN`); see `entrypoint.sh`.
