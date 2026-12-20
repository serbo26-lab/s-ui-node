# Contributing to s-ui-node

[English](CONTRIBUTING.md) | [Русский](CONTRIBUTING.ru.md)

<!-- navigation -->
[Overview](README.md) · [All guides](docs/index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Development environment](#topic-1)
1. [Project structure](#topic-2)
1. [Code and documentation](#topic-3)
1. [Verification](#topic-4)
1. [Pull requests](#topic-5)
1. [Reporting issues](#topic-6)
<!-- /contents -->

Submit backend changes to [s-ui-node](https://github.com/serbo26-lab/s-ui-node) and
interface changes to
[s-ui-frontend-node](https://github.com/serbo26-lab/s-ui-frontend-node). Keep feature work
separate from synchronization with the original project. See also the [threat
model](.oss-scanner/threat_model.md), [QUIC dependency](docs/sing-quic.md) and [Windows
files](windows/README.md).

<a id="topic-1"></a>

## Development environment

Use the Go version in `go.mod` and Node.js 26 for the frontend. Install Git and the C
toolchain required by the selected build profile. Clone both source trees:

```sh
git clone --recurse-submodules https://github.com/serbo26-lab/s-ui-node.git
cd s-ui-node
```

The frontend is pinned as a submodule. Build its assets before building a backend with the
embedded web interface:

```sh
(cd frontend && npm ci --ignore-scripts && npm run build)
mkdir -p web/html
cp -R frontend/dist/. web/html/
. ./build-tags.sh
go build -tags "$(tags_for test)" -ldflags "$(ldflags_for test)" -o sui .
SUI_DB_FOLDER=./db ./sui
```

This example uses the `test` profile, which avoids the Cronet toolchain needed for Naive.
`build.sh` and `runSUI.sh` use the `dev` profile and require that toolchain. GitHub release
workflows configure the full release toolchain. Use a separate database and credentials for
development; never connect a test instance to production nodes.

<a id="topic-2"></a>

## Project structure

- `api/`, `web/`, `service/`: authenticated APIs, web server and panel services.
- `database/`, `cmd/`: persistence, migrations, backup and command-line operations.
- `core/`: the local sing-box runtime.
- `nodes/`, `nodeagent/`, `nodehost/`, `nodewebsite/`: node control, agent runtime,
  restricted host operations and managed website support.
- `antiabuse/`: optional IP control.
- `sub/`, `util/`: link subscriptions, sing-box JSON, Clash/Mihomo YAML, Happ
  adaptation and conversion utilities. See [subscriptions](docs/subscriptions.md).
- `frontend/`: the pinned frontend submodule.
- `build-tags.sh`: the shared build profiles and linker flags.

<a id="topic-3"></a>

## Code and documentation

Keep new features in their existing modules and minimize changes to shared S-UI code. Reuse
the panel's UI terminology. Do not mix unrelated refactoring with a feature or upstream
synchronization. Format Go files with `gofmt`.

English Markdown pages use `name.md`; their Russian translations use `name.ru.md`. Keep both
versions complete, with a language selector after the title. Update translations and
same-language links when changing a document. Preserve API identifiers, commands, examples
and technical limits in translation.

Never commit deployment databases, backups, server addresses, private domains, credentials,
tokens, private keys or real client configurations. Use documented example addresses and
explicit placeholders in public examples.

<a id="topic-4"></a>

## Verification

Run checks appropriate to the changed behavior. The regular CI uses:

```sh
. ./build-tags.sh
go test -tags "$(tags_for test)" -ldflags "$(ldflags_for test)" ./...
go test -race -short -tags "$(tags_for test)" -ldflags "$(ldflags_for test)" ./...
go vet ./...
```

`test`, `dev`, `release`, `windows`, `docker` and `agent` profiles are defined in
`build-tags.sh`; do not duplicate their tag lists elsewhere. The full pipeline also checks
native node lifecycle, restricted SSH operations, workflow syntax and IP control. A passing
build is not a substitute for checking the affected runtime behavior. Use isolated fixtures
and preserve unrelated data and services.

When changing authentication or web transport, cover login, refresh and logout over both
HTTP and HTTPS. When changing node deployment, check saved versus applied state, recovery
and subscriptions. Document the actual scope of checks without claiming untested platforms
or client applications.

<a id="topic-5"></a>

## Pull requests

Create a focused branch from `main`. Submit a short title and a factual summary to this
fork's `main`, reference relevant issues and keep commits reviewable. Do not send
fork-specific changes to the original project automatically. Resolve review comments in the
same branch and keep required checks enabled. Changes are merged after review; a draft is
not a published release.

<a id="topic-6"></a>

## Reporting issues

Use the repository's [bug report](.github/ISSUE_TEMPLATE/bug_report.md), [feature
request](.github/ISSUE_TEMPLATE/feature_request.md) or
[question](.github/ISSUE_TEMPLATE/question-template.md) template. Include the version or
commit, installation method, environment and reproducible steps. Remove access information
from logs and screenshots. Follow [Security](SECURITY.md) for vulnerability reports.
