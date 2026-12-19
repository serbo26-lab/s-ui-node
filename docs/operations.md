# Back up, upgrade and recover the installation

[English](operations.md) | [Русский](operations.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Capture a recovery point](#topic-1)
1. [Rehearse restore and migrate](#topic-2)
1. [Upgrade the pair](#topic-3)
1. [Roll back safely](#topic-4)
<!-- /contents -->

These commands assume the [manual systemd layout](install.md) and its default SQLite path. Use Bash as root on the panel host. On a customized installation first inspect unit overrides, mounts, `SUI_DB_FOLDER`, `SUI_NODE_AGENT_DIR` and certificate paths privately. Use the actual paths everywhere. A wrong database path can initialize a second empty installation.

```mermaid
flowchart LR
  A["1 · SQLite + WAL + keys"] --> B["2 · SHA-256"]
  B --> C["3 · Offline restore"]
  C --> D["4 · Backend + UI"]
  D --> E{"5 · TLS, APIV2, DB"}
  E -->|OK| F["6 · Agents → Bot"]
  E -->|Error| G["7 · Restore 1"]
  G --> E
```

<a id="topic-1"></a>

## Capture a recovery point

1. Schedule downtime. Pause new orders, reconcile pending actions and [stop and back up the bot](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/operations.md). Keep a private ledger of outstanding payment, access, WARP and delivery operations. An old database cannot undo a provider action.
2. On the panel, record the executable version, enabled state, settings, counts of clients, groups, keys, nodes and pending changes. Wait for in-flight changes. Download **Full backup with node recovery key** in the backup dialog. Keep statistics and changes for a complete restore. Keep this ZIP private, test its integrity and save the external TLS files separately. The CLI `sui backup -output FILE` produces SQLite alone and initializes the database before the copy. A printed failure may still exit with status zero. Require a new file, correct tables and a successful integrity check. Keep `node-provision.key` with encrypted node data.
3. For an offline snapshot run the following from `/`. The stop interrupts local connections. Remote agents may keep their last configuration and accumulate usage. Prevent concurrent administrators, automation and other writers. Confirm `inactive` before copying. The private destination must be on storage with adequate space. Include nonstandard external files, proxy configuration, environment files, unit drop-ins and symlink targets in the same encrypted backup set.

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
test "$(systemctl show s-ui -p ActiveState --value)" = inactive
db=/usr/local/s-ui/db/s-ui.db
test -s "$db"
sqlite3 -readonly "$db" ".backup '$snap/panel.sqlite'"
test "$(sqlite3 -readonly "$snap/panel.sqlite" 'PRAGMA integrity_check;')" = ok
test -z "$(sqlite3 -readonly "$snap/panel.sqlite" 'PRAGMA foreign_key_check;')"
tar -cpf "$snap/files.tar" usr/local/s-ui usr/bin/s-ui etc/s-ui-tls etc/systemd/system/s-ui.service
(cd "$snap" && sha256sum files.tar panel.sqlite > SHA256SUMS && sha256sum --strict -c SHA256SUMS)
```

Record `snap` in the change record, protect a separate copy of the manifest and transfer the snapshot to encrypted storage off the server. If taking a backup only, restart the previously running service with `systemctl start s-ui` once data and paths are confirmed. If checks fail, preserve the source, stop the change and investigate. Do not initialize a replacement database over missing storage.

<a id="topic-2"></a>

## Rehearse restore and migrate

Use an isolated machine with external access blocked, including to DNS providers and nodes. Verify the trusted manifest, list the tar members and inspect ownership. With `snap` pointing to the restored private directory, use an empty location. Do not run any original service units there.

```bash
(cd "$snap" && sha256sum --strict -c SHA256SUMS && tar -tf files.tar)
trial=$(mktemp -d)
tar -xpf "$snap/files.tar" -C "$trial"
cp "$snap/panel.sqlite" "$trial/check.sqlite"
sqlite3 -readonly "$trial/check.sqlite" \
  'PRAGMA integrity_check; PRAGMA foreign_key_check; SELECT count(*) FROM clients;'
"$trial/usr/local/s-ui/sui" -v
"$trial/usr/local/s-ui/sui" verify-agents
```

Compare counts and enabled flags, secret availability, administrator access, assignment sources, WARP revisions, known links, ports and certificates. Rehearse using the full ZIP in **Backup → Restore** on an isolated panel. Import **replaces** its database and can change the login address and credentials. Check for warnings about cleared TLS paths before exposing anything. Refresh all tabs.

For original S-UI start from a consistent SQLite snapshot. Original 1.6.10 and 1.6.11 exports may enable disabled inbounds. Compare flags with the running source before switching. Review [compatibility and exclusions](backup-compatibility.md), including the separate export to original 1.6.11. The staged restore runs legacy migrations and rejects incompatible input. New extensions start without invented node assignments. Never transfer bot tables into the panel.

<a id="topic-3"></a>

## Upgrade the pair

For the exact systemd paths above, prepare the new unpacked `s-ui` directory **outside** the installation. Repeat the [package checks](install.md) using the new trusted hashes and frontend gitlink. Rehearse on an isolated copy with the same database folder and unit layout. Keep the installation snapshot from the previous steps. Run this as root in the verified transfer directory only for an existing, stopped installation with its default database. The transaction handles installation files and migration. It expects an already verified package. Stop on errors. It preserves a previously stopped service, so start it deliberately only if the service should be running.

```bash
set -euo pipefail
test -s /usr/local/s-ui/db/s-ui.db
test "$(systemctl show s-ui -p ActiveState --value)" = inactive
(cd s-ui && sha256sum --strict -c SHA256SUMS && ./sui verify-agents)
bash ./s-ui/install-transaction.sh "$PWD/s-ui"
cmp s-ui/sui /usr/local/s-ui/sui
/usr/local/s-ui/sui -v
/usr/local/s-ui/sui verify-agents
```

```bash
systemctl start s-ui
systemctl is-active s-ui
/usr/local/s-ui/sui healthcheck
journalctl -u s-ui -n 50 --no-pager
```

Compare the running executable and embedded UI to the new package. Preserve the new `SOURCE.txt` and `SHA256SUMS` with the package. The transaction copies the executable, scripts, unit template and agent directory. An older provenance file left inside the installation may still describe a previous build. Review service overrides separately. With an external database follow [environment inheritance](fork-updates.md). Never mix a new entry page with cached assets. Reload all administrator tabs before editing.

Check HTTPS login, APIV2, assigned clients, quota, link output and pending work. For a transfer, stop and isolate the old panel before switching DNS or allowing control traffic from the restored copy. Restore the same paths and owners. Check management certificates, SSH fingerprints and status for every node. Compare saved and applied revisions after rejoining. Preserve agent state. Only then consider [separate agent upgrades](nodes-maintenance.md) one at a time, followed by the bot. Recheck a real authorized subscription and account for usage since the snapshot.

<a id="topic-4"></a>

## Roll back safely

> **Restoring can discard newer work.** Stop admission and writers first. Preserve the failed state, the transaction's private backup and every external event after the snapshot. Determine which credentials, orders, DNS changes and grants are newer. Stop if that history is incomplete.

1. If automatic recovery ran, check the actual executable, unit, database, keys and enabled state before taking further action. A startup you requested separately after a stopped upgrade needs manual recovery on failure.
2. On the isolated recovery host restore the verified archive to an empty staging directory. Keep a complete backup of the current target. With **all** processes stopped, move its old directories aside intact. Install the staged installation directory, service file, menu, TLS and any custom files in their original paths with ownership preserved. For a standalone snapshot put `panel.sqlite` in an empty database directory as `s-ui.db` with its matching key and ancillary files. Never mix WAL or SHM files from different snapshots. Use one recovery point for code and data.
3. Run `systemctl daemon-reload`. Restore the recorded enabled state. Start the previous version in isolation first. Verify both databases, access, web paths, key fingerprints and subscriptions. Reconcile all post-snapshot operations before restoring connectivity, then resume one controller and one poller. Escalate discrepancies before issuing new access.
