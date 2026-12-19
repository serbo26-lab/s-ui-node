# Security policy

[English](SECURITY.md) | [Русский](SECURITY.ru.md)

<!-- navigation -->
[Overview](README.md) · [All guides](docs/index.md)
<!-- /navigation -->

## Supported versions

The first independent release of this fork is in preparation. Report issues against the
current `main` and include the exact commit. Once releases are published, security fixes
target the latest supported release; reproduce issues on the newest version before reporting
them.

## Reporting a vulnerability

Do not disclose vulnerability details, credentials or working exploits in public issues,
discussions or pull requests. Use this fork's [Security
page](https://github.com/serbo26-lab/s-ui-node/security) and its private reporting option
when available. If no private channel is listed, request one without publishing the
vulnerability details. Reports about this fork must not be sent automatically to the
original S-UI maintainer.

Include the version or commit, installation method, affected component, reproduction steps
and expected impact. State whether exploitation requires an administrator session or API
token. Provide only the minimum sanitized evidence needed to reproduce the issue; never
include production credentials or backups.

## Disclosure

Allow time for assessment and a fix before public disclosure. Coordinate the publication of
technical details and attribution with the maintainer. Do not assume the response deadlines
or contact details of the original project apply to this independent fork.

## Scope

The scope includes the panel, cookie and token APIs, subscription server, installer and
scripts, managed node agents and helpers, and the matching
[frontend](https://github.com/serbo26-lab/s-ui-frontend-node).

Report vulnerabilities in sing-box itself to
[SagerNet/sing-box](https://github.com/SagerNet/sing-box). Reports about this fork should
explain how its code or deployment uses an affected dependency. Documented setup defaults,
optional plain HTTP and actions an administrator performs on their own configuration are
not, by themselves, an authentication bypass. Unexpected host command execution or file
access remains in scope even when an administrator session is required.
