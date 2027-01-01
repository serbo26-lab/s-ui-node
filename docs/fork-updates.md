# Panel and agent updates

[English](fork-updates.md) | [Русский](fork-updates.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Sign in after the upgrade](#sign-in-after-the-upgrade)
1. [What changes between releases](#what-changes-between-releases)
1. [If the database migration stops](#if-the-database-migration-stops)
1. [Where updates come from](#where-updates-come-from)
1. [Update a systemd installation](#update-a-systemd-installation)
1. [Test rollback and agent updates](#test-rollback-and-agent-updates)
1. [If no release is available](#if-no-release-is-available)
<!-- /contents -->

Before updating, [save a recovery copy](operations.md). Keep the panel, its bundled frontend and its database together. Update remote agents separately after checking the new panel.

The current upstream base is S-UI 1.7.2 with sing-box 1.14.12. Upstream restore progress and
stale-page protection also apply to node-aware backups. The pinned QUIC dependency retains
atomic user updates for node hot reloads.

## Sign in after the upgrade

After upgrading, the panel trusts forwarded headers only from `127.0.0.0/8` and
`::1/128` by default. If a reverse proxy connects from another address, for example
from a container, set `trustedProxies` to the IP addresses or CIDRs of those proxies
and restart the panel. An empty value disables trust in all proxies. This list
determines the client IP for login logs and rate limiting, and whether the panel
accepts `X-Forwarded-Proto` for session cookies. VPN client IP controls are separate.

Sign in once after upgrading. The panel now checks each signed browser session
against the administrator's current ID, username and stored password hash.
The cookie carries an ID and a keyed proof. The password and its hash stay on
the server. Successful changes in the panel renew the initiating browser's
cookie and invalidate earlier cookies for that administrator on the next
request. A CLI reset requires a fresh login on every browser for that account.
Other administrators, APIV2 tokens and node agents keep working. Revoke API
tokens separately if a credential has been compromised.

Logout revokes the current session on the server and clears the browser cookie.
Backups contain an empty sessions table. Import carries over live sessions,
still subject to the account and signature checks.

## What changes between releases

**Upgrading from 1.7.1 to 1.7.2.** When restoring a backup, the panel removes
Hysteria 2 file masquerades so an imported path cannot expose a directory on
the new host. If you serve local files, check the directory and set it again
after restoring. Proxy targets and fixed responses are preserved.

**Upgrading from 1.7.0 to 1.7.1.** Existing routing and DNS rules stay enabled.
Backups preserve disabled rules. For a rollback, restore the backup taken
before the upgrade. Version 1.7.0 ignores the switch and may apply disabled rules.

**Upgrading from 1.6.11 to 1.7.0.** Retain the previous panel package, embedded
UI and a full backup including the node key. Verify the backup on an isolated
instance before the upgrade. The 1.6.12 migration generates missing API service
secrets and removes CCM and OCM services retired in sing-box 1.14.10. Migrate
dependent integrations first. In 1.7.0 route rules, DNS servers and DNS rules
move from the base JSON into separate tables in order. Check the assembled
config, tag references, node health, counters and certificate settings. DNS and
rule edits can apply live. Changes to dependent resources can restart the core.
The change log defaults to `changesLog=true` and `changesAge=30`. Explicit zero disables age-based cleanup, but daily cleanup always keeps at most the latest 50,000 rows.
For rollback stop the new panel and restore the previous binaries, pre-upgrade
database and matching node key together. Never start the old panel against the
migrated database. Writes after the snapshot will be lost on rollback.

## If the database migration stops

**If migration stops.** The version and changes from earlier steps in the
same transaction roll back. Keep the original backup. On a working copy,
inspect the indicated setting, list index or service ID. Resolve conflicting
`config` rows or DNS definitions with the same tag. Keep the intended
definition and its references. Identical copies are supported. Repair malformed
JSON, then retry the upgrade and verify rule order and DNS references. Do not
advance the version manually. For an installation already marked 1.7.0 by an
earlier build, compare against the pre-upgrade backup before attempting recovery.
A retry cannot reconstruct discarded entries.

## Where updates come from

Panel release discovery, archive downloads, the installer and the management script use
[serbo26-lab/s-ui-node](https://github.com/serbo26-lab/s-ui-node). There is no fallback to
upstream S-UI releases. The frontend displays the fork repository in the update dialog and
rejects foreign release-note links.

`service/update.go` defines the shared repository, API, release-page and download URLs.
`install.sh` and `s-ui.sh` use the same fork. Installers and management scripts are fetched
from the selected release tag. Both the installer and the web updater require
`SHA256SUMS`. A missing manifest, missing archive entry or mismatched digest stops the
update before the running panel is stopped.

`api/checkUpdate` caches a successful lookup for six hours and retries a failed lookup after
thirty minutes. No published release, an invalid release response or an unreachable GitHub
endpoint yields no update offer. Dotted numeric release tags retain their existing
version-comparison behavior; a development build is not itself a published release.

The release workflow defaults to a stable release when publication is explicitly
enabled for a tag. Its optional prerelease flag keeps preview releases out of
`releases/latest`. A normal build does not publish a release.

## Update a systemd installation

Native console installation and systemd web updates use `install-transaction.sh`.
The package and checksums are verified before stopping the panel. The transaction
retains a private `.s-ui-backup.*` directory beside the installation, including
the previous files, database and service/menu files. A failed migration or failed
startup restores them together. Successful updates retain the snapshot for
administrator review. Snapshots may contain credentials and need private storage.

## Test rollback and agent updates

**Rehearse rollback in isolation.** Use disposable data, test agents and a
saved test subscription. Keep the copy disconnected from all live nodes.
First check that a damaged package leaves the running process untouched.
Then simulate a startup failure that affects only the candidate. Verify the
previous binary, service configuration, database and menu after rollback.
Check login, API access, counters and a transfer with the saved profile.
Clear the fault, repeat the update and run the same checks again.

Test a managed agent separately. Its installer schedules a local rollback
after 100 seconds if the trial remains unconfirmed. Allow the timer to run
with the controller disconnected. Verify the previous binary, agent identity,
access and usage. After a successful retry, confirm the new binary stays
active past the previous deadline and accepts a new access revision.

Existing service definitions, database environment, stopped/disabled state and
unmanaged installation files are preserved. Fresh installs use the packaged
service defaults. The initial account is randomized even when custom web settings
are selected without a username or password. Save the credentials immediately.
The installer passes administrator passwords through standard input. A shell-only
`SUI_DB_FOLDER` cannot configure a new service. For a running native systemd service
the installer checks the process environment and rejects conflicting overrides.
Recover a missing or empty database before upgrading. For a stopped systemd service with a custom database environment,
export `SUI_DB_FOLDER` explicitly before console installation. The installer rejects a symlink at
the installation path. Web updates are available only
for the native `/usr/local/s-ui/sui` systemd installation.

Docker and manual installations use their existing update paths. Node agent bundles may be
delivered with the panel, but remote agents update only on an administrator's explicit
command. This policy is unchanged.

## If no release is available

Use the [source build or a verified Preview archive](install.md). Record the panel commit and its frontend revision. Keep a copy of the previous package and its matching database for rollback.
