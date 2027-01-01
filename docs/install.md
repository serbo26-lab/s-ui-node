# Install S-UI Nodes on clean Linux hosts

[English](install.md) | [Русский](install.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

- [1. Prepare the machines](#topic-1)
- [2A. Build from source](#topic-2)
- [2B. Use a Preview package](#topic-3)
- [3. Check before installing](#topic-4)
- [4. Secure the panel before first use](#topic-5)
- [5. Choose a connection](#topic-6)
- [6. Test the first subscription](#topic-7)
<!-- /contents -->

This guide uses Bash and systemd on a clean Debian 13 amd64 host. It covers S-UI 1.7.2 with sing-box 1.14.12. Choose **2A** to build from source or **2B** for a Preview package. Both include the web interface and the node agents.

For an existing installation, start with [backup and recovery](operations.md). Keep a recovery console open until you have tested the new login.
<a id="topic-1"></a>

## 1. Prepare the machines

Reserve disk space for the source tree, build caches, two unpacked packages, the SQLite database with its WAL and a backup. A separate node is optional. For other targets, see [package platforms](native-operations.md).

| Host | Operator and directory | Connectivity |
|---|---|---|
| Build | Ordinary account in a new private directory | HTTPS to GitHub, npm, Go module sources and the toolchain distributors |
| Panel | root, `/usr/local/s-ui` | TCP 2095 from the admin network and TCP 2096 from client devices. Outbound SSH if you manage nodes |
| Node | root or installer with noninteractive sudo, trusted console | SSH from panel, selected TCP/UDP listeners from clients. Allow TCP 80 only when needed for HTTP-01 or the website |

Restrict both listeners before startup, including over IPv6. Replace `panel.example.test` and `sub.example.test` with your hostnames. Check their A and AAAA records and prepare a trusted certificate chain and matching key for each. Check the server clock. The optional node uses its own name, `edge.example.test`, and certificate.

Run as root from `/` on the build and panel machines. Review the package transaction before accepting it. On a shared machine keep existing packages required by other services. If a target path, service or port is already in use, stop and identify its owner.

```bash
cd /
apt-get update
apt-get install ca-certificates curl git build-essential python3 xz-utils unzip jq sqlite3 openssl iproute2
uname -m
systemctl --version
df -h /usr/local /var
ss -lntup
getent ahosts panel.example.test
getent ahosts sub.example.test
```

<a id="topic-2"></a>

## 2A. Build from source

Install Go 1.27.5 and Node.js 26 from trusted distributions. Use an ordinary account and an empty directory on the build host. Record the full commit ID you plan to deploy from [the panel repository](https://github.com/serbo26-lab/s-ui-node/commits/main/). Use the frontend revision recorded by that commit. The build stops if the submodule and scanner disagree.

```bash
set -euo pipefail
umask 077
node -v
go version
read -r -p 'Panel commit: ' backend
[[ $backend =~ ^[0-9a-f]{40}$ ]]
git clone --no-checkout https://github.com/serbo26-lab/s-ui-node.git panel
cd panel
git switch --detach "$backend"
git submodule update --init --recursive
pin=$(git rev-parse HEAD:frontend)
test "$(git rev-parse HEAD)" = "$backend"
test "$(git -C frontend rev-parse HEAD)" = "$pin"
grep -Fx "ARG FRONTEND_REF=$pin" .oss-scanner/Dockerfile
test -z "$(git status --porcelain)"
printf 'backend=%s\nfrontend=%s\n' "$backend" "$pin"
go mod download
go mod verify
(cd frontend && npm ci --ignore-scripts && npm run build)
mkdir -p web/html
cp -R frontend/dist/. web/html/
. ./build-tags.sh
mkdir s-ui
tags=$(tags_for test) || exit 1
flags=$(ldflags_for test) || exit 1
CGO_ENABLED=1 go build -mod=readonly -tags "$tags" \
  -ldflags "$flags" -o s-ui/sui main.go
sh ./build-node-agents.sh s-ui/agents
GITHUB_SHA="$backend" FRONTEND_SHA="$pin" \
  python3 .github/scripts/release_archive.py pack linux-amd64
sha256sum s-ui-linux-amd64.tar.gz
```

The `test` profile links against host libraries and omits the Naive outbound. Use a matching system on the target. For a static build with Naive, use [Preview](../.github/workflows/preview.yml). Record the two commit IDs, tool versions and archive digest. Transfer the archive and its `.sha256` file to a new private directory on the panel host. Use a separate trusted channel for the expected digest and commit IDs. Continue at step 3.

If npm rejects the lock or the pinned module replacement cannot be downloaded, verify network access and the exact commits, including the Go module named in `replace`. Do not regenerate the locks, substitute another submodule or strip build tags. Discard only the failed private build directory after preserving diagnostics.

<a id="topic-3"></a>

## 2B. Use a Preview package

Open [Preview runs](https://github.com/serbo26-lab/s-ui-node/actions/workflows/preview.yml) and select a successful build for a reviewed commit. Record the backend commit, its `frontend` submodule revision and the trusted SHA-256 digest of the tarball. For a pull request, use the source revision the workflow packaged. A run number alone does not identify a build.

Download the `s-ui-linux-amd64` artifact and unpack the ZIP in an empty private directory. It must contain `s-ui-linux-amd64.tar.gz` and `s-ui-linux-amd64.tar.gz.sha256`. If the artifact expired or its source cannot be verified, build from source instead.

<a id="topic-4"></a>

## 3. Check before installing

As root, enter the transfer directory on the panel host. Compare the archive with the digest you recorded independently. The bundled checksum alone can only detect accidental damage. Inspect the listing before extracting. Stop if anything is outside `s-ui/` or if it contains unexpected links or files. See [package contents](native-operations.md).

```bash
set -euo pipefail
umask 077
test ! -e s-ui && test ! -L s-ui || exit 1
read -r -p 'Archive SHA-256: ' expected
[[ $expected =~ ^[0-9a-f]{64}$ ]]
printf '%s  %s\n' "$expected" s-ui-linux-amd64.tar.gz | sha256sum --strict -c -
sha256sum --strict -c s-ui-linux-amd64.tar.gz.sha256
tar -tvzf s-ui-linux-amd64.tar.gz
```
Enter the two recorded commit IDs. Check that `sui -v` reports the expected version and `verify-agents` exits successfully.
```bash
tar --no-same-owner -xzf s-ui-linux-amd64.tar.gz
(cd s-ui && sha256sum --strict -c SHA256SUMS && cat SOURCE.txt)
read -r -p 'Panel commit: ' backend
read -r -p 'Frontend commit: ' frontend
[[ $backend =~ ^[0-9a-f]{40}$ && $frontend =~ ^[0-9a-f]{40}$ ]]
grep -Fx "backend=$backend" s-ui/SOURCE.txt
grep -Fx "frontend=$frontend" s-ui/SOURCE.txt
grep -Fx 'sing_box=v1.14.12' s-ui/SOURCE.txt
grep -Fx 'platform=linux-amd64' s-ui/SOURCE.txt
./s-ui/sui -v
./s-ui/sui verify-agents
```

<a id="topic-5"></a>

## 4. Secure the panel before first use

Continue as root in the transfer directory. Put the CA-supplied chains and keys there as `panel.pem`, `panel.key`, `sub.pem` and `sub.key` in PEM format. Check the names, expiry, full chains and matching public keys privately. Replace `panel.example.test`, `sub.example.test`, `operator` and the ports or paths consistently. Use a unique random password stored in a password manager. Disable tracing and session recording. Use a fresh Bash session without a custom `SUI_DB_FOLDER`.

> Stop if an installation already exists. The first database initialization creates a default administrator. Change the credentials and check both certificates before starting the service. The supplied unit runs as root.

```bash
set -euo pipefail
set +x
umask 077
if printenv SUI_DB_FOLDER >/dev/null; then exit 1; fi
for dest in /usr/local/s-ui /etc/s-ui-tls /etc/systemd/system/s-ui.service /usr/bin/s-ui; do
  test ! -e "$dest" && test ! -L "$dest" || exit 1
done
load_state=$(systemctl show -p LoadState --value s-ui.service) || exit 1
test "$load_state" = not-found || exit 1
for name in panel sub; do
  openssl x509 -in "$name.pem" -noout -checkend 86400
  openssl x509 -in "$name.pem" -noout -checkhost "$name.example.test"
  cert_pub=$(openssl x509 -in "$name.pem" -pubkey -noout) || exit 1
  key_pub=$(openssl pkey -in "$name.key" -pubout) || exit 1
  test -n "$cert_pub" && test "$cert_pub" = "$key_pub" || exit 1
done
```

Check the printed hostname match for each certificate before continuing.

```bash
install -d -m 0700 /etc/s-ui-tls /usr/local/s-ui
install -m 0600 panel.pem panel.key sub.pem sub.key /etc/s-ui-tls/
cp -a s-ui/. /usr/local/s-ui/
install -m 0755 s-ui/s-ui.sh /usr/bin/s-ui
install -m 0644 s-ui/s-ui.service /etc/systemd/system/s-ui.service
cd /usr/local/s-ui
sha256sum --strict -c SHA256SUMS
./sui verify-agents
read -r -s -p 'New password: ' pass
printf '\n'
printf '%s\n' "$pass" | ./sui admin -username operator -password-stdin
unset pass
./sui setting -domain panel.example.test -port 2095 -path /app/ \
  -certFile /etc/s-ui-tls/panel.pem -keyFile /etc/s-ui-tls/panel.key \
  -subPort 2096 -subPath /sub/
systemctl daemon-reload
```

The unit is `Type=simple`. Start can return before the web listener opens. The check below allows 90 seconds plus the last bounded probe. The CLI tests TCP only. The HTTPS request separately requires a trusted certificate, the real host, port and path, HTTP 200 and this panel's HTML. Replace the example URL. On failure keep access closed and inspect diagnostics privately. Repeat after any listener change.

```bash
set -euo pipefail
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

Expect `reset admin credentials success`, correct settings, an active service and a trusted login page. If startup fails, leave public access blocked, stop the unit, inspect `journalctl -u s-ui -n 50 --no-pager` privately and correct the paths or listener conflict. Some settings may already have been written. To abandon a fresh installation, stop and disable the unit, quarantine only the files just installed and reload systemd. Preserve keys and data if any access was issued.

1. Open `https://panel.example.test:2095/app/` from the admin network. Sign in with the username and password just set. A host mismatch can return 403. Keep certificate verification enabled. In **Settings → Interface**, confirm **Panel URI**, time zone and trusted proxies. Limit proxy trust to actual forwarding addresses.
2. In **Settings → Subscription** set **Domain** to `sub.example.test`, **SSL Certificate Path** to `/etc/s-ui-tls/sub.pem`, **SSL Key Path** to `/etc/s-ui-tls/sub.key` and **Subscription URI** to `https://sub.example.test:2096/sub/`. Save, apply the restart and sign in again. Include the final slash. These paths are on the panel host. Publishing a URL does not configure TLS on its own.
3. From the panel host, verify the chain and hostname. Only then allow subscriber traffic to that listener. Enable startup after a successful check. Renew both certificates before expiry and check both listeners again after a restart.

```bash
openssl s_client -connect sub.example.test:2096 -servername sub.example.test \
  -verify_hostname sub.example.test -verify_return_error -brief </dev/null
systemctl enable s-ui
```

<a id="topic-6"></a>

## 5. Choose a connection

For a single server, [add a local inbound](administration.md#topic-3) and continue to step 6. To place the listener on a separate server, follow the node setup below.

On a clean Debian 13 node use its trusted provider console as root from `/`. Keep SSH private to management networks. Arrange a permitted initial password login for root or an installer with `sudo -n`. If policy forbids the required login, stop here and agree a provisioning method. Do not weaken SSH policy globally. Check that the selected port, for example TCP 8443, is free.

```bash
cd /
apt-get update
apt-get install openssh-server python3 ca-certificates iproute2
systemctl is-active ssh
systemctl --version
uname -m
python3 --version
ss -lntup
for key in /etc/ssh/ssh_host_*_key.pub; do ssh-keygen -lf "$key" -E sha256; done
```

1. Open **Nodes → Inbound templates → Add inbound template**. Enable VLESS with a unique tag. Choose **Set manually** for the port, use TCP 8443, enable ordinary TLS with the node certificate and select **Domain of this node** for the server name. Check both sides of the connection and save. No separate sing-box service is needed.
2. In **Nodes → Add node**, enter the name, IP, SSH port and user. Select this template. In the fields that appear, choose **Manage DNS myself** and **PEM certificate and key** for `edge.example.test`. Supply the chain and matching key in a secure session. Fill in the SSH password and select **Install node**. Compare the host key algorithm and fingerprint with the independent console before confirming password transmission. Cancel on mismatch. Follow [node setup](nodes-quickstart.md) through completion and verify the certificate and applied revision. Resolve collisions with a per-node override. Allow the chosen client port in the provider firewall. Starting without templates omits these domain and certificate fields.
3. In the node's **Clients** tab assign the group `LabBasic`. Check spelling and saved group count. If interrupted, check the last completed stage before using **Retry setup**. To back out, remove this assignment and disable the test listener. Review [managed removal](nodes-maintenance.md) before retiring the node.

<a id="topic-7"></a>

## 6. Test the first subscription

1. Create an enabled test client with a unique, unpredictable name, a future expiry and a small quota. Assign the local inbound or use the group `LabBasic` from step 5. For the group test, leave direct assignments empty and wait for the node to confirm access.
2. Open the client's QR dialog. [Import the subscription](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/import.md) on a test device and refresh it. Verify the server address and port, connect and check the client's traffic counters.
3. If a connection is missing, check the [format](subscriptions.md), expiry, quota and node status. See [troubleshooting](troubleshooting.md) for the next checks.
4. Disable the test account. Save a [full backup](operations.md) and keep the TLS files with it. For subsequent HTTPS renewals, see [Certificates](certificates.md).
