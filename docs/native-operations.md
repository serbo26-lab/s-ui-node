# Native installation and recovery

[English](native-operations.md) | [Русский](native-operations.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Identify and protect the installation](#topic-1)
1. [Verify the candidate](#topic-2)
1. [Install, switch from S-UI or update](#topic-3)
1. [On failure](#topic-4)
<!-- /contents -->

The native layout uses `/usr/local/s-ui`, the `s-ui` service and the `s-ui`
menu. This guide covers Linux with systemd. The installer also contains an
OpenRC path for Alpine. The isolated systemd rehearsal on Debian 13 amd64
does not certify OpenRC, Windows or a container. See the [Windows files](../windows/README.md)
and [build instructions](../CONTRIBUTING.md) for other layouts.

> **Before the first release** use the [source or Preview installation](install.md) and [manual upgrade procedure](operations.md). The release installer and built-in updater depend on published assets. Never run the installer over a manual installation or a mounted container volume. The installer path below describes an isolated release rehearsal.

<a id="topic-1"></a>

## Identify and protect the installation

For an upgrade, check the listening socket, main process, service definition,
working directory, effective database folder and mounted storage. Inspect
service settings privately. Ensure the binary belongs to this installation.

```sh
systemctl show s-ui -p MainPID -p ExecStart -p WorkingDirectory -p FragmentPath
systemctl is-active s-ui
systemctl is-enabled s-ui
/usr/local/s-ui/sui -v
df -h /usr/local
```

Record the starting state, the administrator login, working subscription and
a test connection. Make a fresh [full backup](backup-compatibility.md), check
its integrity and rehearse recovery away from live nodes. Keep referenced
certificates and keys, the previous package, service overrides and any external
database directory. Allow space for both installations, a database copy and
extraction. Resolve missing mounts, wrong paths or failing integrity checks first.

<a id="topic-2"></a>

## Verify the candidate

The first independent release is pending. Preview builds Linux amd64 from
the reviewed commit. For a full rehearsal select **Release S-UI** at the
accepted main commit with **publish** off. A push of that same main commit
to a branch under `verify/release/` also checks the full build without publishing.
The matrix targets Linux amd64, arm64, armv7, armv6, armv5, 386 and s390x
and Windows amd64 and arm64. Building an archive does not test its runtime.

Use a trusted workflow run and match its artifact digest before extracting.
In a new private directory on Linux amd64, after extracting the Actions ZIP,
check the selected archive with its accompanying checksum. For the complete
release bundle check `sha256sum --strict -c SHA256SUMS` with all nine files present.

```sh
sha256sum --strict -c s-ui-linux-amd64.tar.gz.sha256
tar -tzf s-ui-linux-amd64.tar.gz
tar -xzf s-ui-linux-amd64.tar.gz
(cd s-ui && sha256sum --strict -c SHA256SUMS && cat SOURCE.txt)
```

Compare the backend and frontend commits with the run and its `frontend`
gitlink. The scanner's `FRONTEND_REF` must match that same commit.
Check the platform and sing-box in `SOURCE.txt`, then run `./s-ui/sui -v`
and `./s-ui/sui verify-agents` on a compatible machine. The Linux package
includes the service, menu, transaction script, agent and host binaries for
Linux amd64 and arm64 with their manifest. No working database belongs in it.

<a id="topic-3"></a>

## Install, switch from S-UI or update

1. Use an isolated machine with console access. A clean host needs Bash,
   trusted CA certificates, a supported package manager and free ports.
   For a migration from original S-UI, stop other writers and preserve the
   original installation. Use the same verified database folder. To move to
   another machine, restore a supported SQLite backup into the new panel
   instead of copying a running SQLite file. Do not let two panels manage
   the same nodes or DNS.
2. The release installer, archive and `SHA256SUMS` must come from the same
   reviewed version. For a private rehearsal, serve them from a controlled
   HTTPS fixture and direct only the test build's release URLs there. Test
   both latest lookup and explicit version. Public download commands depend
   on the first independent release. Do not substitute upstream assets.
3. Run the checked installer as root in the test environment. Set the panel
   and subscription ports and paths. Save the initial administrator credentials
   privately. On upgrade, decline changes to keep existing settings. If using
   an external database, follow the [service environment rules](fork-updates.md).
4. Verify `s-ui status`, the running executable and the inherited service
   settings. Reopen the panel, sign in, compare clients, IDs, traffic and
   subscription outputs and make an authenticated test connection. Review
   node status before considering a separate manual agent update.
5. For later native upgrades the console provides `s-ui update`. The web
   updater requires the native systemd layout. Check the source, version and
   notes in the update dialog. Keep console access open until the service
   restarts and the checks above succeed.

<a id="topic-4"></a>

## On failure

A missing or invalid checksum must leave the running service alone. A failed
migration or startup triggers an automatic rollback. Check the previous
binary, account, database, node recovery key, service state and a client
connection. Keep the private snapshot named by the installer until a verified
replacement is available.

If automatic recovery reports an error, stop further updates and prevent
concurrent writers. Preserve the failed state separately. With the service
stopped, restore the previous installation directory and any external
database from the same recovery point, including its matching keys, menu,
unit and overrides. Preserve ownership, modes and symlinks. Do not mix a new
database with an older executable. Run `systemctl daemon-reload`, restore the
previous enabled state and start the service only if it was running before.
Repeat the checks above. A stale lock requires verifying that no update
process is active before intervening.
