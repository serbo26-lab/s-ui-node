# Back up, upgrade and recover the installation

[English](operations.md) | [Русский](operations.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Capture a recovery point](#topic-1)
1. [Rehearse restore and migrate](#topic-2)
1. [Upgrade the panel and embedded interface](#topic-3)
1. [Roll back safely](#topic-4)
1. [Diagnostic storage limits](#diagnostic-storage-limits)
<!-- /contents -->

These commands assume the [manual systemd layout](install.md) and its default SQLite path. Use Bash as root on the panel host. On a customized installation first inspect unit overrides, mounts, `SUI_DB_FOLDER`, `SUI_NODE_AGENT_DIR` and certificate paths privately. Use the actual paths everywhere. A wrong database path can initialize a second empty installation.

```mermaid
flowchart LR
  A["1 · SQLite + WAL + keys"] --> B["2 · SHA-256"]
  B --> C["3 · Offline restore"]
  C --> D["4 · Backend + UI"]
  D --> E{"5 · TLS, APIV2, DB"}
  E -->|OK| F["6 · Check agents and subscriptions"]
  E -->|Error| G["7 · Restore 1"]
  G --> E
```

<a id="topic-1"></a>

## Capture a recovery point

1. Schedule downtime. Pause writes through the panel and API. Record any pending node changes, certificate requests and WARP registrations. Restoring SQLite cannot undo a request already processed by a provider.
2. Record the panel version, service state, client and node counts and pending changes. Download **Full backup with node recovery key**. Include statistics and changes if you need their history. Check the ZIP and store it privately. Back up TLS files and the [managed certificate directory](certificates.md) separately.

   The CLI command `sui backup -output FILE` exports SQLite only. Keep `node-provision.key` with encrypted data. Check the exit status and verify the backup before replacing an older copy. The command checks the database tables and runs `PRAGMA quick_check`. With `-output -` the database goes to standard output. Redirect it only to a new private file. The shell truncates an existing file before the command starts.
3. For an offline snapshot run the following from `/`. The stop interrupts local connections. Remote agents may keep their last configuration and accumulate usage. Prevent concurrent administrators, automation and other writers. Confirm `inactive` before copying. The private destination must be on storage with adequate space. Include nonstandard external files, proxy configuration, environment files, unit drop-ins and symlink targets in the same encrypted backup set.

**Foreign key checks.** Current installations store `NULL` when an inbound or service has no TLS profile. In an older database, `tls_id = 0` can mean the same thing and appear in `PRAGMA foreign_key_check`. The commands below use the constraint ID (`fkid`) and row value to allow only that specific zero reference to `tls.id` in `inbounds` or `services`. Stop on any missing positive ID, another broken reference or a SQL error.

```bash
cd /
set -euo pipefail
umask 077
systemctl show s-ui -p ExecStart -p WorkingDirectory -p FragmentPath -p UnitFileState
/usr/local/s-ui/sui -v
test -d /var/backups || install -d -m 0700 /var/backups
df -h /usr/local /var/backups
snap=$(mktemp -d /var/backups/sui.XXXXXXXX)
printf '%s\n' "$snap"
systemctl stop s-ui
state=$(systemctl show s-ui -p ActiveState --value) || exit 1
test "$state" = inactive || exit 1
db=/usr/local/s-ui/db/s-ui.db
test -s "$db"
sqlite3 -bail -readonly "$db" ".backup '$snap/panel.sqlite'" || exit 1
test -s "$snap/panel.sqlite"
integrity=$(sqlite3 -bail -readonly "$snap/panel.sqlite" 'PRAGMA integrity_check;') || exit 1
test "$integrity" = ok || exit 1
valid=$(sqlite3 -bail -readonly "$snap/panel.sqlite" <<'SQL'
WITH no_tls(child, rid) AS (
  SELECT 'inbounds', rowid FROM inbounds WHERE typeof(tls_id) = 'integer' AND tls_id = 0
  UNION ALL
  SELECT 'services', rowid FROM services WHERE typeof(tls_id) = 'integer' AND tls_id = 0
)
SELECT count(*) = 5 AND NOT EXISTS (
  SELECT "table", rowid, parent, fkid FROM pragma_foreign_key_check
  EXCEPT
  SELECT n.child, n.rid, 'tls', k.id
  FROM no_tls AS n CROSS JOIN pragma_foreign_key_list(n.child) AS k
  GROUP BY n.child, n.rid, k.id
  HAVING count(*) = 1 AND k."table" = 'tls' AND k."from" = 'tls_id' AND k."to" = 'id'
)
FROM sqlite_master WHERE type = 'table' AND name IN ('settings','clients','inbounds','services','tls');
SQL
) || exit 1
test "$valid" = 1 || exit 1
tar -cpf "$snap/files.tar" usr/local/s-ui usr/bin/s-ui etc/s-ui-tls etc/systemd/system/s-ui.service
(cd "$snap" && sha256sum files.tar panel.sqlite > SHA256SUMS && sha256sum --strict -c SHA256SUMS)
```

Record `snap` in the change record, protect a separate copy of the manifest and transfer the snapshot to encrypted storage off the server. If taking a backup only, restart the previously running service with `systemctl start s-ui` once data and paths are confirmed. If checks fail, preserve the source, stop the change and investigate. Do not initialize a replacement database over missing storage.

<a id="topic-2"></a>

## Rehearse restore and migrate

Use an isolated machine with external access blocked, including to DNS providers and nodes. Verify the trusted manifest, list the tar members and inspect ownership. With `snap` pointing to the restored private directory, use an empty location. Do not run any original service units there.

```bash
set -euo pipefail
(cd "$snap" && sha256sum --strict -c SHA256SUMS && tar -tf files.tar)
trial=$(mktemp -d)
tar -xpf "$snap/files.tar" -C "$trial"
cp "$snap/panel.sqlite" "$trial/check.sqlite"
test -s "$trial/check.sqlite"
integrity=$(sqlite3 -bail -readonly "$trial/check.sqlite" 'PRAGMA integrity_check;') || exit 1
test "$integrity" = ok || exit 1
valid=$(sqlite3 -bail -readonly "$trial/check.sqlite" <<'SQL'
WITH no_tls(child, rid) AS (
  SELECT 'inbounds', rowid FROM inbounds WHERE typeof(tls_id) = 'integer' AND tls_id = 0
  UNION ALL
  SELECT 'services', rowid FROM services WHERE typeof(tls_id) = 'integer' AND tls_id = 0
)
SELECT count(*) = 5 AND NOT EXISTS (
  SELECT "table", rowid, parent, fkid FROM pragma_foreign_key_check
  EXCEPT
  SELECT n.child, n.rid, 'tls', k.id
  FROM no_tls AS n CROSS JOIN pragma_foreign_key_list(n.child) AS k
  GROUP BY n.child, n.rid, k.id
  HAVING count(*) = 1 AND k."table" = 'tls' AND k."from" = 'tls_id' AND k."to" = 'id'
)
FROM sqlite_master WHERE type = 'table' AND name IN ('settings','clients','inbounds','services','tls');
SQL
) || exit 1
test "$valid" = 1 || exit 1
sqlite3 -bail -readonly "$trial/check.sqlite" 'SELECT count(*) FROM clients;'
"$trial/usr/local/s-ui/sui" -v
"$trial/usr/local/s-ui/sui" verify-agents
```

Compare counts and enabled flags, secret availability, administrator access, assignment sources, WARP revisions, known links, ports and certificates. Rehearse using the full ZIP in **Backup → Restore** on an isolated panel. Import **replaces** its database and can change the login address and credentials. Check for warnings about cleared TLS paths before exposing anything. Refresh all tabs.

For a migration from S-UI, start with a consistent SQLite snapshot. Exports from 1.6.10 and 1.6.11 can enable disabled inbounds. Compare their flags with the running source before switching. The import runs migrations and rejects incompatible data. Assign nodes separately. For the reverse transfer, use [Export for S-UI 1.7.2](backup-compatibility.md) and review the exclusions.

<a id="topic-3"></a>

## Upgrade the panel and embedded interface

These steps assume a stopped systemd service with the default database location. Run them as root in the transfer directory, outside the existing installation. [Verify the package](install.md#topic-4), including the frontend revision, and test it against an isolated copy with the same unit and database layout. Keep the previous snapshot.

The script replaces the installation files and migrates the database. Stop on any error. If the service was stopped, it stays stopped until you start it in the next step.

```bash
set -euo pipefail
test -s /usr/local/s-ui/db/s-ui.db
state=$(systemctl show s-ui -p ActiveState --value) || exit 1
test "$state" = inactive || exit 1
(cd s-ui && sha256sum --strict -c SHA256SUMS && ./sui verify-agents)
bash ./s-ui/install-transaction.sh "$PWD/s-ui"
cmp s-ui/sui /usr/local/s-ui/sui
/usr/local/s-ui/sui -v
/usr/local/s-ui/sui verify-agents
```

The unit is `Type=simple`. Start can return before the web listener opens. The check below allows 90 seconds plus the last bounded probe. The CLI tests TCP only. The HTTPS request separately requires a trusted certificate, the real host, port and path, HTTP 200 and this panel's HTML. Replace the example URL. On failure keep access closed and inspect diagnostics privately. Repeat after any listener change.

```bash
set -euo pipefail
cmp s-ui/SOURCE.txt /usr/local/s-ui/SOURCE.txt
cmp s-ui/SHA256SUMS /usr/local/s-ui/SHA256SUMS
(cd /usr/local/s-ui && sha256sum --strict -c SHA256SUMS)
systemctl start s-ui
(
  set -euo pipefail
  umask 077
  page=$(mktemp)
  trap 'rm -f -- "$page"' EXIT
  deadline=$((SECONDS + 90))
  while (( SECONDS < deadline )); do
    systemctl is-active --quiet s-ui || break
    if timeout 6 /usr/local/s-ui/sui healthcheck &&
       status=$(curl --proto '=https' --connect-timeout 3 --max-time 6 \
         -fsS -o "$page" -w '%{http_code}' https://panel.example.test:2095/app/login) &&
       test "$status" = 200 && grep -Fq 'id="app"' "$page" &&
       grep -Fq 'S-UI Nodes' "$page" && systemctl is-active --quiet s-ui; then
      exit 0
    fi
    sleep 2
  done
  systemctl status s-ui --no-pager >&2 || true
  journalctl -u s-ui -n 50 --no-pager >&2 || true
  exit 1
)
```

Compare the running executable and embedded UI to the new package. Preserve the new `SOURCE.txt` and `SHA256SUMS` with the package. The transaction copies the executable, scripts, unit template and agent directory. The corrected transaction validates and replaces both provenance files together. A supported legacy package with neither leaves neither installed. Skip the two comparisons and installed manifest check only in that case, verify their absence and compare files with the independently verified package. An older updater can retain stale metadata. Check the actual binary and agents before accepting a version. Review service overrides separately. With an external database follow [environment inheritance](fork-updates.md). Never mix a new entry page with cached assets. Reload all administrator tabs before editing.

Check HTTPS login, APIV2, assignments, quotas and a test subscription. After a move, keep the old panel offline before switching DNS or allowing the new panel to contact nodes. Restore file paths and owners. Check each node's control certificates and SSH fingerprint, then compare the saved and applied revisions. Keep the agent state. Account for usage since the snapshot. [Update agents](nodes-maintenance.md) individually when needed.

<a id="topic-4"></a>

## Roll back safely

> A restore can discard recent changes. Stop writes and save the current state, including the private backup created by the updater. Identify credentials, DNS records and grants changed after the snapshot. Resolve any gaps before restoring access.

1. If automatic recovery ran, check the actual executable, unit, database, keys and enabled state before taking further action. A startup you requested separately after a stopped upgrade needs manual recovery on failure.
2. On the isolated recovery host restore the verified archive to an empty staging directory. Keep a complete backup of the current target. With **all** processes stopped, move its old directories aside intact. Install the staged installation directory, service file, menu, TLS and any custom files in their original paths with ownership preserved. For a standalone snapshot put `panel.sqlite` in an empty database directory as `s-ui.db` with its matching key and ancillary files. Never mix WAL or SHM files from different snapshots. Use one recovery point for code and data.
3. Run `systemctl daemon-reload` and restore the previous startup policy. Start the previous version in isolation. Verify the database, login, URLs, key fingerprints and subscriptions. Reconcile changes made after the snapshot. Reconnect only one panel to the nodes.

## Diagnostic storage limits

- Change journal: defaults to 30 days, with an independent 50,000-row cap
  applied daily in short batches. Existing explicit age settings are respected.
- IP-control journal: existing 7-day / 10,000-event policy; the last confirmed
  excess remains a separate client fact. Node address history already caps
  completed changes at 200 per node. The chart retention setting defaults
  to 30 days. Cumulative traffic and allowance counters are not purged.
- The core's optional regular-file log is capped at 32 MiB; on reaching the
  limit it starts a new log in the same file. Standard output, stderr and
  managed node system-journal limits are unaffected. A single oversized
  diagnostic line is skipped.
- Obsolete node deployment and certificate material older than 30 days can be
  pruned only for recently observed, fully reconciled nodes, preserving the
  latest 20 deployment and 3 certificate versions, desired/applied/current
  state, pending work, leases and restoration. Offline/unconfirmed nodes are
  exempt. Provisioning stage events retain the latest 100 per job; request
  identity and recovery plans remain intact for idempotency.
- Keep template versions for rollback and protocol identity checks. Cleanup leaves client records, subscriptions, access rules, credentials and cumulative traffic intact. SQLite reuses free pages. The database file may stay the same size. Cleanup does not run `VACUUM`.
