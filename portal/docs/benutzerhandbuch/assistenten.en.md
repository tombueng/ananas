# Assistants

![Assistants](../bilder/en/dark/assistants.webp)

The assistants guide you through what would otherwise need scripts on the console: certificates, port forwards, backup partner and remote access for your phone. Every step shows what it found on this device.

The assistants' start page shows one tile per assistant with its current state, for example *3 certificates · next expiry in 54 days* or *2 forwards · 1 to close*, and a light. At the very top is the [Initial setup](ersteinrichtung.md) with its progress; **Continue** or **Review again** opens it.

## Certificates

The page lists all certificates this device uses: for the portal, nginx, Cockpit and Let's Encrypt, plus those only Pulse monitors. Each is shown with names, issuer and expiry date.

| Level | Meaning |
|---|---|
| OK | valid for more than 30 days |
| Expires soon | 30 days or less left |
| Expires in 14 days | 14 days or less left |
| Expires in 7 days | 7 days or less left; renew or replace it now |
| Expired | browsers and apps reject the certificate |
| Not readable | the file is missing or contains no readable certificate |

Labels show *Self-signed*, *Let's Encrypt*, *Not in use* and whether Pulse monitors the certificate. **Details** gives the file, key, who uses it, key type, the certificates in the file and the SHA-256 fingerprint.

### Monitoring by Pulse

Pulse warns before a monitored certificate expires, by email or ntfy (see [Notifications](meldungen.md)), twice: first early and then once more shortly before; how many days before is shown on the page. Certificates Pulse does not monitor yet are listed with a tick; **Add to monitoring** adds the ticked ones. If Pulse's certificate check was switched off, this switches it on. Without Pulse the warnings appear only on this page.

### Let's Encrypt

If Let's Encrypt is set up, the page shows for each certificate how Let's Encrypt validates the name:

- **HTTP:** through a web page on the NAS. With UPnP, port 80 is open only during the renewal; the NAS closes it again afterwards.
- **DNS:** through a DNS record, with no open port at all (see below).

Also shown are the last run (successful or failed) and a note if the certificate comes from the test environment (staging); browsers do not trust such certificates. Certificates renew themselves 30 days before they expire; certbot checks twice a day.

**Renew now** starts the renewal at once as a background task. certbot renews only when the certificate expires in less than 30 days, unless you tick *Renew even if not due yet*; Let's Encrypt allows that at most five times a week. Afterwards nginx, Cockpit and the portal get the new certificate; the portal restarts briefly for this.

### Own certificate for the portal

If you have a certificate from somewhere else, install it for the portal here:

1. Paste the certificate with its chain and the private key in PEM format, or load them with **Choose file**. The key must not be encrypted; if it is already in the upper field, leave the lower one empty.
2. **Check** shows whether the key matches the certificate, the chain is complete and in the right order, the name you are using for the portal right now is included, and the certificate is valid. Problems are listed one by one with what to do.
3. **Use for the portal** replaces the previous certificate. The old files are kept in a backup set. The portal restarts; the page reloads by itself after a few seconds.

!!! warning "Together with Let's Encrypt"
    If Let's Encrypt copies its certificate into the portal on every renewal, the next renewal replaces your own certificate again. The page points this out. If your certificate is to stay, the admin has to switch off this hand-over (the deploy hook).

### DNS validation without an open port

Instead of fetching a web page, Let's Encrypt can also check a DNS record. Then no port has to be open, not even briefly. For this, the record `_acme-challenge.<name>` is delegated once to a DNS service with an API (for example acme-dns or deSEC) that certbot is allowed to change.

1. Sign up with the DNS service. It gives you a target name such as `1a2b….auth.acme-dns.io`.
2. At your own DNS provider, create the CNAME record the page shows: `_acme-challenge.<name>` points to the target name.
3. Enter name and target and press **Check DNS**. The page reports whether the record is visible yet and points to the right target, and shows the current TXT values. DNS changes sometimes take a few minutes.
4. certbot then fetches the certificate with this service's DNS plugin, first as a trial in the test environment. For now the admin sets up this step on the console; after that the certificate renews itself.

## Port forwards

The page shows which ports the router forwards from the internet to which device in your network. It only reads and needs no sign-in at the router (UPnP). At the top are the router, the public IPv4 address and the connection with its speed.

| Column | Meaning |
|---|---|
| From the internet | Port and protocol open from outside |
| To | Target in your network, labelled *this device* or *other device*; the tunnel to the backup partner is labelled *Backup tunnel* |
| Description | The name the device gave the forward |
| Duration | *permanent*, the time left, or *disabled* |
| Check | For forwards to this device: which service answers; the NAS does not check other devices |

If a forward points to this device but no service listens there, it shows *nothing behind it – close it*, and the **Recommendation** names the way in the FRITZ!Box: *Internet › Permit Access › Port Sharing*, delete it there. If the router forwards nothing at all, nothing in your network can be reached from the internet over IPv4, the safest state.

Below are the **services listening on this device**: which ports are open in your network and which only on the device itself. Only those with a forward above can be reached from the internet.

!!! note "What is not listed"
    IPv6 forwards and forwards the router does not report via UPnP are not in the list. If the router does not answer, the FRITZ!Box option *Transmit status information over UPnP* under *Home Network › Network › Network Settings* must be on.

## Backup partner

The page shows the encrypted tunnel to the other NAS and the backup jobs that run through it. It only shows tunnel and jobs; the only thing set here is the [access from the tunnel network](#access-from-the-tunnel-network). Pairing a new partner is done with a script on the console.

**Tunnels** (WireGuard): port and own public key, and for each partner its key, endpoint, last handshake, data transferred, throttle and allowed addresses. *Connected* means the last handshake is less than three minutes old. Otherwise the page says how long there has been none. An endpoint that is *not known yet* is normal when the partner sets up the connection.

**Backup jobs** (Kopia): for each job the last success, next run, last spot check (verification run) and the result of the last run.

| Level | Meaning |
|---|---|
| Up to date | last success less than 30 hours ago |
| First backup still running | no success yet, but the job is running |
| No success for more than 30 hours | check whether the tunnel is up |
| Backup is out of date | no success for more than 72 hours, or the last run failed |

Backups this NAS receives from the partner are shown on the [Backup](sicherung.md) page.

### Access from the tunnel network

A separate section on this page sets **how far the other NAS** (the far end of the tunnel) reaches into this station. The default is today's state.

| Level | What the far end reaches |
|---|---|
| **Backup only** (default) | only what the fixed firewall rules allow: the backup (SSH/SFTP of the backup account), the package source, ping |
| **Portal and apps** | additionally the HTTPS pages of the portal and the apps – not Samba, not SSH. Users still need their password and the rule *Tunnel* in their sign-in origin |
| **Whole station** | like a device in the home network, except the ports named as blocked. SSH still follows its own rules; no way leads into the home network behind the station |

!!! warning "Who sits at the other end"
    At the other end is your other NAS. Whoever takes it over – by theft, a hack or a lost key – gets exactly what the level allows. With the higher levels that is more.

If the tunnel access is not prepared yet, the page shows **“The tunnel access is not set up yet”** instead of the levels. Nothing is broken, the backup keeps running. **Set up now** creates an additional, initially empty chain of rules; existing rules and the running backup stay unchanged, and the level stays *Backup only*. A backup copy of the firewall file (`….vor-zugang`) is made first; if anything goes wrong the previous state is restored. Error messages in this area are in plain words; the technical output is in the fold-out **Technical details**. In an emergency, on the station as root: `nasportal tunnel-prepare`.

**Check and change** shows the rules that will be loaded. The portal checks them with `nft -c`, loads them in one step and gives you the time shown (90 seconds by default) to test. **Confirm** makes the level permanent (it is loaded again at boot); without confirmation the NAS takes the change back itself, even if the portal has stopped meanwhile or the NAS restarts. If you made the change *through the tunnel*, you must confirm through the tunnel as well. Every step is in the [change log](protokolle.md).

## Phone VPN

With WireGuard in the FRITZ!Box your phone reaches the NAS from anywhere as if it were at home, without any port of the NAS being open. The page guides you through the setup in six steps; it takes about five minutes. The portal does not sign in to the router; you work in the FRITZ!Box user interface.

1. **Open the FRITZ!Box** and sign in. You need FRITZ!OS 7.50 or newer.
2. **Add a VPN connection:** *Internet › Permit Access › VPN (WireGuard) › Add VPN connection › Simplified setup › Connect a single device*, enter a name such as *Phone Anna*.
3. **Confirm at the box:** press a button on the FRITZ!Box or dial the code shown on a connected phone.
4. **Install WireGuard on the phone:** install the official WireGuard app. Alternatively the MyFRITZ!App sets up the VPN itself.
5. **Scan the QR code:** in the WireGuard app *+ › Scan from QR code*.
6. **Test it:** switch off Wi-Fi on the phone, switch on the VPN and open the portal address shown.

**Done** ticks off a step; the browser remembers the ticks. **Start over** clears them. The public IPv4 address of your connection is shown as well; the FRITZ!Box stays reachable through its MyFRITZ! address even when that changes.

!!! warning "Security"
    The VPN opens your whole home network to the phone. The settings file from the FRITZ!Box is the key to it; keep it safe. If the phone is lost, delete the connection in the FRITZ!Box.

If the portal does not open over the VPN, the WireGuard app should show a recent handshake. Some mobile networks block UDP.

## Managing port forwards and checking the DDNS name

If management of port forwards is turned on (administrator, configuration), the list gets two additions. Without it the page only shows.

**Wanted forwards.** The configuration says which forwards should exist. The page shows the state per forward:

| State | Meaning |
|---|---|
| fine | The router has the forward for this device. |
| missing | The router does not know it (expired or switched off). |
| expired | The end date has passed; the portal removes it. |
| foreign | The port points to another device. The portal never touches it. |
| off | You switched it off. |

With the **switch** you create or remove a forward, **Renew** extends the lease, and an **end date** applies to the whole day. Only administrators may do this. Other forwards of the router stay untouched and are listed under *In the router, not in the configuration*.

**DDNS assistant.** It compares the public address of your connection with the name (for example `home.example.org`) you use to reach the NAS from outside. It changes nothing at the router. The result:

- *fine*: The name points to your public address.
- *Name points to another address*: The DDNS service has not received the new address yet; wait a little or check its settings.
- *no public IPv4*: Your connection has no address of its own (DS-Lite or CGNAT). Port forwards do not work then; ask your provider or use the tunnel.
- *Name not resolved*: The name does not exist.

**If something does not work:**

- **The page only shows, there are no switches:** Management is off. Ask the administrator.
- **A forward comes back after removal:** Another schedule renews it. Your administrator stops it and sets automatic renewal here instead.
- **The router does not answer:** In the FRITZ!Box turn on *Transmit status information over UPnP*.
