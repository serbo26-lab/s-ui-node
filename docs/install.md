# Install S-UI Nodes on clean Linux hosts

[English](install.md) | [Русский](install.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [1. Prepare the machines](#topic-1)
1. [2A. Build without an expiring artifact](#topic-2)
1. [2B. Use a verified Preview instead](#topic-3)
1. [3. Check before installing](#topic-4)
1. [4. Secure the panel before first use](#topic-5)
1. [5. Connect one node](#topic-6)
1. [6. Prove a subscription](#topic-7)
1. [7. Connect the bot and check the whole path](#topic-8)
<!-- /contents -->

Use this path for a private installation of panel 1.6.11 with its embedded interface, sing-box 1.14.9, a managed node and bot 0.1.0. It uses a manual systemd installation. The public release installer and automatic updates require published assets. No independent release is available for this baseline. For a populated machine start with [recovery and upgrades](operations.md). Keep a recovery console open.

```mermaid
flowchart TD
  A["1 · Linux, DNS, TLS"] --> B["2A · Git + npm + Go"]
  A --> C["2B · Actions Preview"]
  B --> D["3 · SHA-256 + verify-agents"]
  C --> D
  D --> E["4 · systemd + HTTPS"]
  E --> F["5 · SSH + mTLS"]
  F --> G["6 · Client + subscription"]
  G --> H["7 · APIV2 + Telegram + Platega"]
```

<a id="topic-1"></a>

## 1. Prepare the machines

The example uses Debian 13 amd64 and Bash. The native systemd layout has been rehearsed on Debian 13 amd64. Other build targets are listed in [native operations](native-operations.md). A successful cross-build does not qualify a host OS. Reserve space for the source tree, both compiler caches, two unpacked packages, SQLite with its WAL, keys and a verified backup. No universal disk or RAM minimum has been measured.

| Host | Operator and directory | Connectivity |
|---|---|---|
| Build | Ordinary account in a new private directory | HTTPS to GitHub, npm, Go module sources and the toolchain distributors |
| Panel | root, `/usr/local/s-ui` | Admin network and bot to TCP 2095, subscribers to TCP 2096. Outbound SSH to the node. Allow only the DNS and certificate services you use |
| Node | root or installer with noninteractive sudo, trusted console | SSH from panel, selected TCP/UDP listeners from clients. Allow TCP 80 only when needed for HTTP-01 or the website |
| Bot | Dedicated Linux user on a separate machine | HTTPS to Telegram and Platega, panel TCP 2095 over HTTPS. Optional callback via HTTPS 443 to a loopback listener |

Use a network policy that denies public access to the panel, agent management and both HTTP listeners before startup. Check IPv6 too. Point `panel.example.test` and `sub.example.test` to the panel and `edge.example.test` to the node. Replace these examples throughout with names you control. Check every A and AAAA record from its intended consumer. Provide a trusted certificate chain and its matching private key for each HTTPS name through your certificate authority. DNS-01 needs authority over the selected zone. A node certificate is separate from the panel certificate. Synchronize clocks before using TLS, expiry or billing.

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

## 2A. Build without an expiring artifact

On the build machine, download the **Linux x64** archive for Node.js 26.15.1 from [Node.js](https://nodejs.org/dist/v26.15.1/) and **linux-amd64** Go 1.27.5 from [Go](https://go.dev/dl/). Verify the signed Node.js checksums according to its distribution instructions and obtain the Go digest from the trusted download listing. Do not copy a digest from an unverified mirror. Run as the build user from a private directory containing just the two archives. The prompts take the two expected SHA-256 strings. Use a new directory for every build. Failure in a subshell must stop the procedure.

```bash
set -euo pipefail
umask 077
read -r -p 'Node.js SHA-256: ' node_hash
read -r -p 'Go SHA-256: ' go_hash
printf '%s  %s\n' "$node_hash" node-v26.15.1-linux-x64.tar.xz \
  "$go_hash" go1.27.5.linux-amd64.tar.gz | sha256sum --strict -c -
tar -xf node-v26.15.1-linux-x64.tar.xz
tar -xzf go1.27.5.linux-amd64.tar.gz
export PATH="$PWD/node-v26.15.1-linux-x64/bin:$PWD/go/bin:$PATH"
node -v
go version
git clone --no-checkout https://github.com/serbo26-lab/s-ui-node.git panel
cd panel
git switch --detach f6581d7da9979f893344db305c05cdc2480b1445
git submodule update --init --recursive
test "$(git -C frontend rev-parse HEAD)" = 8af6111c82a7553167539f6f6d0d6ebc1c781ad3
test "$(git -C frontend rev-parse HEAD)" = "$(git rev-parse HEAD:frontend)"
grep -Fx "ARG FRONTEND_REF=$(git rev-parse HEAD:frontend)" .oss-scanner/Dockerfile
test -z "$(git status --porcelain)"
go mod download
go mod verify
(cd frontend && npm ci --ignore-scripts && npm run build)
mkdir -p web/html
cp -R frontend/dist/. web/html/
. ./build-tags.sh
mkdir s-ui
CGO_ENABLED=1 go build -mod=readonly -tags "$(tags_for test)" \
  -ldflags "$(ldflags_for test)" -o s-ui/sui main.go
sh ./build-node-agents.sh s-ui/agents
GITHUB_SHA="$(git rev-parse HEAD)" FRONTEND_SHA="$(git rev-parse HEAD:frontend)" \
  python3 .github/scripts/release_archive.py pack linux-amd64
sha256sum s-ui-linux-amd64.tar.gz
```

This reproducible procedure selects the repository's `test` profile **without Naive outbound** and links against host libraries. Use the same distribution and architecture for the target. For Naive and the static release profile use 2B or reproduce the Cronet toolchain in [Preview](../.github/workflows/preview.yml), including the exact cronet-go revision, sysroot and external linker flags. A rebuild need not have the same digest as Preview. Record tool versions, flags, both revisions and your archive digest outside the package. Transfer the tarball and its `.sha256` sidecar through an authenticated channel to a new root-only directory on the panel. Communicate the trusted digest independently. Continue at 3.

If npm rejects the lock or the pinned module replacement cannot be downloaded, verify network access and the exact commits, including the Go module named in `replace`. Do not regenerate the locks, substitute another submodule or strip build tags. Discard only the failed private build directory after preserving diagnostics.

<a id="topic-3"></a>

## 2B. Use a verified Preview instead

On the panel host as root in a new private directory, use the ZIP from [Preview for the reviewed backend](https://github.com/serbo26-lab/s-ui-node/actions/runs/50516899003). In GitHub check repository, workflow, completed checks, commit `f6581d7da9979f893344db305c05cdc2480b1445` and the artifact named `s-ui-linux-amd64`. Store it as `s-ui-linux-amd64.zip`. The workflow requests 30 days of retention. If absent, use 2A or obtain a newly reviewed build with its own digests. The values below apply only to this run.

```bash
set -euo pipefail
umask 077
echo '3d8ad190cfb0279111ad9a101007ab72c6e121e9e71e3bc95db88f3ac1d45e2a  s-ui-linux-amd64.zip' | sha256sum --strict -c -
unzip s-ui-linux-amd64.zip
echo '0da6d989e5ef781bea8b931d376c98e87d8624176d448e51b50e5b99eedc4eb7  s-ui-linux-amd64.tar.gz' | sha256sum --strict -c -
```

<a id="topic-4"></a>

## 3. Check before installing

As root on the panel in the private transfer directory, compare the independently recorded digest first. A sidecar delivered with an archive detects corruption only. Expect the `s-ui/` tree with executable, service, two scripts, four agent/host binaries, their digests, manifest and source information. Stop before extraction on any unexpected path, link or file. Expect all checks to pass, versions 1.6.11 and v1.14.9, and exit status zero for `verify-agents`.

```bash
set -euo pipefail
umask 077
test ! -e s-ui
sha256sum --strict -c s-ui-linux-amd64.tar.gz.sha256
tar -tvzf s-ui-linux-amd64.tar.gz
```

```bash
tar --no-same-owner -xzf s-ui-linux-amd64.tar.gz
(cd s-ui && sha256sum --strict -c SHA256SUMS && cat SOURCE.txt)
grep -Fx 'backend=f6581d7da9979f893344db305c05cdc2480b1445' s-ui/SOURCE.txt
grep -Fx 'frontend=8af6111c82a7553167539f6f6d0d6ebc1c781ad3' s-ui/SOURCE.txt
grep -Fx 'platform=linux-amd64' s-ui/SOURCE.txt
./s-ui/sui -v
./s-ui/sui verify-agents
```

<a id="topic-5"></a>

## 4. Secure the panel before first use

Continue as root in the transfer directory. Put the CA-supplied chains and keys there as `panel.pem`, `panel.key`, `sub.pem` and `sub.key` in PEM format. Check the names, expiry, full chains and matching public keys privately. Replace `panel.example.test`, `sub.example.test`, `operator` and the ports or paths consistently. Use a unique random password stored in a password manager. Disable tracing and session recording. Use a fresh Bash session without a custom `SUI_DB_FOLDER`.

> **Stop if the installation already exists.** Creating the database initializes a default administrator. Do not start the service until the credential change and certificate checks succeed. The supplied unit runs as root. The bot needs its own service account.

```bash
set -euo pipefail
set +x
umask 077
if printenv SUI_DB_FOLDER >/dev/null; then exit 1; fi
test ! -e /usr/local/s-ui
test ! -e /etc/s-ui-tls
test ! -e /etc/systemd/system/s-ui.service
test ! -e /usr/bin/s-ui
test "$(systemctl show -p LoadState --value s-ui.service)" = not-found
for name in panel sub; do
  openssl x509 -in "$name.pem" -noout -checkend 86400
  openssl x509 -in "$name.pem" -noout -checkhost "$name.example.test"
  cmp <(openssl x509 -in "$name.pem" -pubkey -noout) \
      <(openssl pkey -in "$name.key" -pubout)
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
systemctl start s-ui
systemctl is-active s-ui
./sui healthcheck
curl -fsS -o /dev/null https://panel.example.test:2095/app/login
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

## 5. Connect one node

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

## 6. Prove a subscription

In **Clients** add a disposable enabled client with a unique unpredictable name, group `LabBasic`, a future expiry and a small finite quota. Leave local inbounds and direct nodes empty. Reopen it and confirm the inherited node and applied access. In the QR dialog compare **Links** with **Subscription**. Use an authorized private device to import the supported format and refresh it. Confirm the node name, hostname, port, successful connection and traffic on the correct card. A pending assignment, unsupported conversion or exhausted quota can leave no working route. See [subscriptions](subscriptions.md) and [diagnosis](troubleshooting.md). Disable the test client after the check. Never share its URL, QR or credentials.

<a id="topic-8"></a>

## 7. Connect the bot and check the whole path

1. As the panel administrator open **Admins → Token → Add**. Enter a recognizable description, select an expiry and add it. Copy the full value once to the bot's private token file. Treat it as administrative access. If lost, revoke and replace it. The API root is `https://panel.example.test:2095/app/apiv2`. Test it [with a read](api.md) from the bot host.
2. Follow [bot installation](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/install.md) through offline initialization. Use a separate approved test identity for polling. Configure [one tariff](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/offers.md) with one enabled period and `LabBasic`. Review its group, nodes and IP policy. Keep sales private. A synthetic manual client with the test user's numeric TGID and a recognized PLAN can exercise card discovery without creating a payment.
3. Verify that only the owner can see that subscription, the returned host is `sub.example.test`, the links refresh and the configured limits agree. Reopen both services after a controlled restart and repeat the reads. Check pending actions before retrying anything. Keep sales closed until authorized payment, delivery and restore tests pass. Save [a coordinated backup](operations.md). If handoff fails, stop bot intake first and reconcile external effects before rolling anything back.
