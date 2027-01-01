# Troubleshooting the panel and nodes

[English](troubleshooting.md) | [Русский](troubleshooting.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Collect evidence first](#topic-1)
1. [Startup, login and storage](#topic-2)
1. [Nodes and connections](#topic-3)
1. [Traffic and WARP](#topic-4)
<!-- /contents -->

<a id="topic-1"></a>

## Collect evidence first

Record the first failure time, last working change, affected scope and component versions. On the panel host use the trusted console as root from `/`. The following reads assume the [manual installation](install.md). Adapt paths, domain and port. Keep output private, including addresses, unit paths and logs. A local TLS check requires a listener on the tested address.

```sh
systemctl show s-ui -p ActiveState -p SubState -p NRestarts -p ExecMainStatus -p WorkingDirectory
journalctl -u s-ui --since '-15 minutes' --no-pager
ss -lntup
df -h /usr/local/s-ui
df -i /usr/local/s-ui
timedatectl status
getent ahosts panel.example.test
openssl s_client -connect panel.example.test:2095 -servername panel.example.test -verify_hostname panel.example.test -verify_return_error </dev/null
```

Check the health of the web panel, subscription listener, local core and each agent separately. Capture the precise error without copying any credentials, query strings, cookies, QR codes or configurations. Never send a complete support bundle to a public issue.

<a id="topic-2"></a>

## Startup, login and storage

| Symptom | Likely cause and check | Correction and proof | Stop when |
| --- | --- | --- | --- |
| Unit fails or restarts | Wrong architecture, executable, working directory, mount or certificate path. Compare the unit with the verified package and read the first error. | Restore the intended files and ownership from the verified set. Start once. Confirm stable restart count, login and core status. | The database path changed or the package identity is unclear. |
| `address already in use` | Inspect the address, port and TCP or UDP owner in `ss`. Include IPv6 wildcard binds. | Resolve the collision in the intended listener or its override. Update firewall and published address consistently. Prove a new connection. | The owner is unknown. Do not kill it. |
| Timeout, 403 or wrong page | Compare DNS from both networks, host, port, proxy path and trailing slash. Check for an unintended loopback bind. | Restore approved forwarding and the configured domain. Verify the complete login URI from the administrative network. | TLS identity differs or access would require opening the admin port publicly. |
| `Incorrect username or password.` or temporary lock | Check account, keyboard and source attribution through the proxy. The limiter reports remaining minutes. | Wait the indicated interval. Correct credentials or proxy trust with the owner. Verify one new login and last-login time. | The failures are not yours or ownership is uncertain. Preserve logs. |
| TLS verification error | Compare SAN, chain, time, expiry and server name. Distinguish web, subscription and core certificates. | Install the matching chain and key through the responsible service. Retest with verified TLS and the actual host name. | The issuer is unexpected, the key is missing or the clock is unreliable. |
| `no space left on device` | Check free bytes and inodes on the actual database, log and backup volumes. | Pause writes and expand storage or archive verified, dispensable logs. Check a fresh backup and normal commits. | Storage reports I/O errors. Keep the database, WAL and SHM together. |
| `database is locked`, missing records or integrity error | Check for a second writer, changed `SUI_DB_FOLDER`, missing mount or interrupted import. | Quiesce writers and preserve the complete state. Run the [restore checks](operations.md#topic-2) on an isolated copy. Expect `integrity=ok` and `valid=1`. A listener or service without a TLS profile may store `tls_id=0`. The `fkid` field identifies the constraint. | Results differ, the key is unavailable or a new empty database appeared. Never initialize over it. |
| Update fails or a restore looks older | Compare original and staged manifests, frontend pin, DB path, keys, unit overrides and active executable. | Keep admission closed. Follow [rollback](operations.md) with one consistent recovery point. Verify login, clients, assignments, applied revisions and pending changes. | There are unreconciled writes or external events since the copy. |

<a id="topic-3"></a>

## Nodes and connections

The panel initiates management. Check the stage in **Nodes → Status**. A working subscription URL does not test the node's SSH channel.

| Symptom | Likely cause and check | Correction and proof | Stop when |
| --- | --- | --- | --- |
| `ssh_unreachable` | Wrong address, SSH port, routing or management firewall. Compare with the provider console. | Restore the authorized path. For a changed address use [node recovery](nodes-quickstart.md) and check identity before continuing. Confirm fresh status. | Fingerprint differs or `node_host_identity_mismatch` appears. |
| `agent_startup_unreachable`, `agent_build_mismatch` | Check last installer step, host architecture, package, managed service, protocol v2 and control certificates. | Correct prerequisites. Use [managed retry or update](nodes-maintenance.md). Confirm stable identity and running state. | `agent_epoch_changed_recovery_required` or unexpected reinstall. Preserve state and use the explicit recovery procedure. |
| Configuration saved but unapplied | Compare spec and access revisions and digests, node override, occupied ports, certificate readiness and capability. | Fix the conflicting override or template, confirm intended scope, then verify both applied states and a fresh connection. | `access_state_rollback_or_conflict_detected`, identity conflict or persistent `access_ack_mismatch`. Never edit revision counters. |
| Assigned node missing | Check direct and exact group sources, enabled connections, expiry, quota and pending grants. | Correct the relevant [assignment](nodes-model.md), wait for application and refresh an explicit supported format. Check another member too. | The intended grant differs from applied access. Withhold the link. |
| Subscription absent or unchanged | Compare current Name, subscription origin and path, TLS and actual requested format. An individual link is static. | Reimport the private subscription URL, refresh and check one expected entry. Review [output selection](subscriptions.md). | Content belongs to another account. Treat as a disclosure incident. |
| Only one protocol fails | Compare application support, build profile, port protocol, transport, SNI, clock and certificate. Happ omits HTTP/HTTPS proxy URLs. | Test a known compatible app with one connection. Restore the last working listener or client profile. Confirm handshake and traffic. | A fix would require disabling identity verification. |

<a id="topic-4"></a>

## Traffic and WARP

### Traffic counters stay at zero

Compare the client’s current usage, the inbound total and the last connection time. If only the chart is empty, check history retention and the sampling interval. Confirm that the login belongs to one client and [the agent can attribute traffic](nodes-maintenance.md). Reconnect and wait for the next node report. Usage recorded during an outage can arrive after a reset. Keep the counters intact while investigating.

### A client has reached a limit

Check whether the client is enabled, then compare expiry, usage and the next reset. For an [IP limit](ip-control.md), check the source address and wait for inactive addresses to expire. Increasing the traffic quota leaves occupied IP slots in use.

### A WARP connection is missing

Check the assigned profile, registration target, published numbers, UDP settings and [subscription format](subscriptions.md). Open the WARP tab on the client card.

- `Retry-After` indicates a shared pause. Check `retry_after` and refresh the status after the pause. The panel may still need to retrieve an existing device’s details.
- With `uncertain: true` the request may have succeeded. Check the provider’s records before retrying. If you cannot identify the device, leave the request pending.
- For `warp_retry_changed`, reload all open tabs and review the current registration numbers and revisions before confirming again.

Check a fresh Clash response. Refreshing a subscription does not create a [WARP registration](warp.md).

For browser errors, see [interface diagnostics](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/troubleshooting.md). For import problems, see [subscription links and QR codes](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/import.md).
