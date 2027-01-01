# HTTPS for the panel and subscriptions

[English](certificates.md) | [Русский](certificates.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Issue a certificate](#issue-a-certificate)
1. [Use the certificate](#use-the-certificate)
1. [Renewal and recovery](#renewal-and-recovery)
<!-- /contents -->

Use **Settings → Certificates** when the panel serves HTTPS itself. The interface and the subscription service can share a certificate or use different files. If a reverse proxy handles HTTPS, check the certificate it serves to visitors. Changing the panel paths alone will leave that certificate unchanged.

The [TLS settings for inbounds](administration.md#topic-4) and [node certificates](node-resources.md) have their own settings and renewal schedules.

## Issue a certificate

1. Choose a Cloudflare DNS profile and the zone it can manage. You can reuse a profile from Nodes without entering its token again. To add one, load the available zones and allow the zone you intend to use.
2. Decide whether to create address records. If DNS is already set up, leave both subdomain fields empty. Otherwise enter a public IP and a short name such as `panel` or `sub` for each service you want to publish. Both names use the same address. For different addresses, create the records yourself.
3. Choose **Issue certificate**. The panel keeps a matching address record. If it finds conflicting records, check the name and address in Cloudflare before retrying. Address records are created during initial setup. Check them separately if issuance fails or the server moves.
4. Wait for the issuer and expiry date. The certificate covers the zone itself and one subdomain level. For `example.org`, it covers `panel.example.org` and `sub.example.org`. A name such as `one.sub.example.org` needs separate coverage.

The panel proves domain control to Let’s Encrypt with DNS-01. It needs permission to create and remove challenge records even when you skip address records. Port 80 can stay closed.

## Use the certificate

Under **Certificate usage**, check the interface and subscription rows separately. Use **Apply** for an empty row or **Replace** to change the two file paths. **Undo** cancels a pending change. Check the key and certificate paths in the corresponding tab before saving.

Set the domain, listen address, port, path and public URI separately. Keep a second way to reach the server. Save settings, restart the panel after changing the paths, and open the public interface in a new browser session. Refresh a test subscription and check its HTTPS connection separately.

## Renewal and recovery

Automatic renewal starts enabled. The first attempt is due when one third of the certificate lifetime remains. The card shows the next attempt and any error. If DNS access changes, check the selected profile and zone first. Use manual renewal after correcting the cause. Wait at least five minutes between attempts and observe the issuer’s limits.

Keep the managed paths through `<domain>.current`. They point to the current key and certificate after renewal. Check the expiry date on a fresh TLS connection. If it still shows the old date, compare the live paths and file permissions, then check any reverse proxy.

Include the private `panel-certificates` directory beside the database in your [backup and recovery plan](operations.md). Preserve its files, permissions and symbolic links. A database copy alone cannot restore the private keys.
