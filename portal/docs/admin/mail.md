# E-mail (readiness check and Stalwart)

![E-mail (readiness check and Stalwart)](../bilder/de/dark/mail.webp)

The page **Network > E-mail** answers one question before you install a mail server on this NAS: **what works from your internet line and what does not?** It only reads and measures. It sends no mail, opens no port, changes no DNS entry and does not touch the router. Installing the mail server is a separate step in the [app catalogue](catalog.md) (**Stalwart Mail Server**).

The page is for administrators only. Tenant scopes (also a system administrator acting inside a tenant) get 403 on `GET /api/mail/check`, because the route is not on the tenant allow-list. There is no switch; nothing changes without you. Every check makes DNS queries, connects to port 25 of a remote server and asks block lists, so the helper allows **at most 10 checks per minute** in total; the eleventh answers "too many mail checks".

## Why a home line is a poor place to send mail from

A NAS on a private DSL line (dynamic address, no say over the reverse DNS entry) can **receive** mail for your domain if you forward port 25 and point the MX record at it. **Sending** straight to other providers is a different matter:

- Large recipients check that the sending address has a **reverse DNS (PTR) entry** that names the mail host and resolves back to the address. A home line has a generic provider name such as `p57b6e2ac.dip0.t-ipconnect.de`, and you usually cannot change it.
- Address ranges of home and dynamic lines are on **block lists** (for example the Spamhaus policy list, PBL) on purpose: such addresses are not meant to deliver mail directly.
- Some providers **block outgoing port 25** altogether; others accept the connection and refuse the address in the greeting.
- The public address **can change** at any time. A new address starts without reputation, and SPF and DNS entries have to follow it.

The recommended set-up is therefore: **mailboxes and storage on the NAS, sending through a relay (smart host)**. A relay is an SMTP server of a provider that other providers trust. Typical choices are the SMTP relay of your domain or hosting provider or a mail delivery service such as Mailgun, Brevo or SMTP2GO. Compare the terms yourself; the portal recommends no provider.

## What the check measures

| Step | What is done | What it does **not** say |
|---|---|---|
| DNS records of the domain | MX, address of the mail host (`mail.<domain>` or your own MX host), SPF (`v=spf1`), DKIM for a selector you enter, DMARC (`_dmarc`), and optionally MTA-STS and TLS reporting | It cannot judge whether the content of your SPF record is right for your senders, only whether one exists and is not wide open (`+all`, `?all`) or doubled |
| Reverse DNS | PTR of the WAN IPv4 (and IPv6 if there is one) against the mail host; the host must resolve back to the address | On a home line the answer is practically always "no"; the check says so plainly |
| Outgoing port 25 | A TCP connection to two large public mail servers (`gmail-smtp-in.l.google.com`, `mx01.mail.icloud.com`), read the greeting, `QUIT`. Nothing is sent. Result per target: greeting 220, connected but no greeting in time, refused in the greeting (for example 554), or no connection | A working connection does not mean your mail will be accepted |
| Incoming port 25 | Only the **port forwards of the router** (UPnP, read only) | Whether your provider lets port 25 in cannot be measured from inside. Test from outside |
| Block lists | The WAN IPv4 against Spamhaus ZEN, Barracuda and SpamCop through the resolver of this NAS | A list that refuses to answer this resolver (Spamhaus `127.255.255.x`) counts as **unknown**, not as clean |

Every probe has its own time limit of 5 seconds. **An error or a timeout is "unknown", never "OK".** The domain is checked strictly before anything is queried: a public name with at least two labels, letters, digits and hyphens only. IP addresses, `localhost`, internal names (`.local`, `.lan`, `.home`, `.box`, `.internal`, `.test`, …) and anything with special characters are refused with a 400. The only machines the check connects to are the two fixed mail servers above; names from your DNS records are only looked up, never connected to.

## The overall assessment

Three statements, each with its reasons:

- **Receiving mail for your domain**: *possible* (MX points at this line and port 25 is forwarded to this NAS), *possible with steps* (the missing steps are listed: MX, port forward, public address) or *unknown* (the router did not answer).
- **Sending directly**: *possible*, *not recommended* (reasons: no or foreign reverse DNS, outgoing port 25 blocked, a large provider refuses the address, listed on a block list, no public address) or *unknown*.
- **Sending through a relay**: *recommended* unless direct sending looks possible; then *optional*. Even then a relay is the more reliable way on a line with a changing address.

Below the findings, the page names the **recommended next step** and, while Stalwart is not installed, a button that opens the catalogue.

## Stalwart in the catalogue

The template `stalwart` (image `stalwartlabs/stalwart`, fixed version tag) is set up conservatively:

- The web interface (admin) is published like every catalogue app, behind the app gateway if you use it.
- **IMAPS (993) and submission (587, 465) are bound to the LAN address only** (`LAN_BIND` in `.env`), so they answer in the home network.
- **Port 25 is not published.** The template never opens anything towards the internet; forwarding port 25 is your own decision, made after this check.
- Data lives in `config/` (`/etc/stalwart`) and `data/` (`/var/lib/stalwart`). Both are copied by the backup; because the mail store is a database, the backup **stops the service during the copy** (`quiesce = stop`).
- RAM limit 768 MB (about 300 to 600 MB in use). Not offered on the DS213j (no Docker, 512 MB RAM) and not on 32-bit ARM.
- The password of the user `admin` is generated (`ADMIN_PASSWORD` in `.env`), shown once after the installation and used as Stalwart's recovery administrator. Create your own administrator accounts in the app after the first set-up.
- Single sign-on: **manual**. Stalwart can use OpenID Connect as a directory, but that is configured by hand in the app; the portal never writes to Stalwart's configuration.
- Version 1.x of Stalwart cannot be upgraded in place from 0.x, and some releases ask for manual steps after the upgrade (default role permissions, spam rules, relay credentials). Read the release notes of the vendor before you change the tag.

!!! note "The image has not been started by the portal tests"
    The template is validated (fixed tag, ports, variables, folders, backup rule) by the catalogue tests. Starting the real image and running through Stalwart's wizard happens on the device; see the checklist in the change notes.

## After the installation

When Stalwart is installed, the page also shows:

1. **DNS records to copy**: MX, the mail host (a CNAME to your dynamic DNS name if there is one, otherwise an A record with the WAN address), SPF, DKIM and DMARC. Each shows whether it exists as recommended.
    - **SPF** lists only the real senders. With a relay, use the `include:` of your relay provider (the page shows `RELAY-SPF-DOMAIN` as a placeholder). The variant for direct sending (`v=spf1 mx ip4:<WAN> ~all`) is shown separately.
    - **DKIM**: the key exists only after you have added the domain in Stalwart; copy it from there, then enter the selector on this page to check the record.
    - **DMARC** starts at `v=DMARC1; p=none` (watch only). Tighten it later.
    - **MX**: only change it when you want mail to arrive here and the server works. If the domain's mail goes to another provider today, moving the MX moves all incoming mail.
2. **Set up sending through a relay**: a numbered guide for the Stalwart web interface (wizard, relay route, DKIM, SPF, test mail, mail program settings). It is a guide only; menu names can differ between Stalwart versions (see the Stalwart documentation).

## Operations and routes

| Helper operation | Route | Mutating | Notes |
|---|---|---|---|
| `mail.check` | `GET /api/mail/check?domain=…&selector=…` | no | read only, administrators only |

Answers are described in the [API reference](../reference/api.md).
