# Zentrale Anmeldung (OIDC)

Das Portal ist ein **OpenID-Connect-Anbieter** (OIDC, Ablauf „Authorization Code“). Andere Apps auf dem NAS – Immich, Arcane, Paperless-ngx und alles, was OIDC kann – melden ihre Benutzer über das Portal an. Niemand braucht mehr eigene Passwörter in den Apps: Es gilt die Anmeldung des Portals mit Linux-Passwort und, falls eingerichtet, Zwei-Faktor-Code.

- **Who can sign in (English, see [Standard users](#standard-users-normal-accounts)):** administrators (members of `[auth] admin_groups`, not locked, not expired) as before, tenant accounts only to apps that name their tenant (`allowed_tenants`, see [Mandanten](tenants.md)), and - only with `[oidc] allow_standard_users = true` - ordinary accounts ("standard users") only to apps that name them. `allowed_groups` and `allowed_users` narrow it per app; `mfa` and `mfa_origins` demand the one-time code or a passkey as second factor (always, or only from home network/tunnel/internet), see `app-access-policy.md`.
- **Keine Zustimmungsseite:** Alle Apps sind vom Admin eingetragen und gelten als vertrauenswürdig.
- **Nichts auf der Platte außer dem Signierschlüssel:** Codes und Zugriffstoken liegen nur im Arbeitsspeicher.
- **Auch für eigene Projekte:** Muster in den Rücksprungadressen und öffentliche Clients ohne Geheimnis – siehe [Eigene Projekte](#eigene-projekte-muster-und-offentliche-clients).

## Standard users (normal accounts)

By default only administrators (and, with tenants on, tenant accounts for apps of their tenant) can sign in to apps. A family member with an ordinary NAS account cannot use Immich or Paperless with it. `[oidc] allow_standard_users = true` changes that, safely and per app.

A **standard user** is a regular account that is
- not in an `[auth] admin_groups` group (an administrator is never a standard user),
- not a tenant account (not in the tenant state, and no group of the shape `t-<id>`, also while tenants are off),
- not locked and not expired,
- a regular UID (1000-59999; root and system accounts such as 999 or 60000 and above never count).

Rules, all enforced in the server:

1. **Main switch, default off.** `allow_standard_users = false` (the default): nothing changes, standard users get no session at all. Switching it on is done in the configuration file only (restart the portal); the sign-in service page shows the state and an explanation.
2. **Per app, never global.** A standard user gets into an app only when the app's `[[oidc.clients]]` entry names it: `allowed_users = ["anna"]` (login names, case-insensitive), or a group in `allowed_groups` that the account really has (primary or supplementary; mind that `users` is the primary group of almost every account). An app **without** such a list stays closed to standard users (for administrators an empty list still means "everybody"). Admin groups never count for standard users on either side, so listing `administrators` in `allowed_groups` opens nothing to them. An app with `allowed_tenants` is closed to them, too.
3. **Never the portal.** The sign-in creates a session of its own kind (`app_only`) under its own cookie (`nasportal_app`, `__Host-nasportal_app` with TLS), not the portal cookie. Every portal entry point (`/api/*`, the event stream, WebSockets and consoles, the nginx `auth_request` endpoint, helper calls behind them) reads only the portal cookie, and additionally refuses any session marked `app_only` (403 `app_session_only`), even if the token were copied into the portal cookie. An access token of an app is never accepted by the portal. `/api/login` lets a standard user in only when the return target is the `/oidc/authorize` URL of an app that names it; any other login (no target, another target, an app that does not name the account, switch off, system UID, ...) answers exactly like a wrong password (401 `bad_credentials`) and counts as a failed attempt.
4. **Second factor and limits.** `mfa` / `mfa_origins` of the app apply unchanged: the one-time code (TOTP) or a passkey is asked at the login page, a standard user who has none stays out of an app that demands one (the page says to ask the administrator). Failed attempts use the same limits as the portal login (per address and per account, lockout, firewall guard). Trusted devices ("trust this device") are never created for an app-only sign-in.
5. **Claims.** `sub`, `preferred_username`, `name`, `email` (if configured), `groups` (only the real groups of the account), the app's extra claims by group. Never `tenant`, `tenant_role` or `permissions`.
6. **Checked again.** After sign-in the app session lives only while the account is a standard user (locked, expired, deleted, promoted to administrator or turned into a tenant account: the session ends). The token endpoint checks account and app policy again when the code is redeemed (a code issued before the account was locked or the switch turned off is refused with `invalid_grant`), and userinfo does the same for an access token (401, tokens revoked). There are no refresh tokens (only `authorization_code`), so nothing can outlive a withdrawn permission by more than the access token's check. Changing an app's `allowed_*`/`mfa` drops its open codes and tokens (as before).
7. **Logout.** `/oidc/logout` ends the portal session and the app session of the browser and expires both cookies. A portal login in a browser that holds an app session ends that app session and vice versa (last sign-in wins).

Setting it up:

```toml
[oidc]
issuer = "https://nas.example.org:5001"
allow_standard_users = true

[[oidc.clients]]
id = "immich"
secret_file = "/etc/nasportal/oidc/immich.secret"
redirect_uris = ["https://nas.example.org:2283/auth/login", "app.immich:///oauth-callback"]
allowed_groups = ["administrators"]   # admins as before
allowed_users  = ["anna", "ben"]      # standard users, by name ...
# allowed_groups = ["administrators", "familie"]   # ... or by group
```

Sign-in service page (tab Apps): section *Normal users* shows the switch (on/off), apps that name standard users carry the mark *also for normal users* (or *list has no effect for normal users yet* while the switch is off), and the field *Single users* offers the standard accounts (no administrators, no tenant accounts, not locked) as buttons. The tab *Who may do what* marks standard users and shows what they may use.

**Known gaps.** Standard users cannot set up or change their own second factor, password or passkeys (there is no self-service page for them, by design: no portal access). Today the one-time code can only be set up through a portal session, so an account that never had one stays out of apps with `mfa = always`; keep `mfa` off for apps that standard users need, or set the code up while the account is temporarily an administrator. Passkeys of a standard user work as second factor at the login page when they exist. Changing the password or locking the account is done on the users page (it ends the app sessions). The `X-Remote-User` `auth_request` mode (nginx apps) stays admin-only.

## Ablauf

```
Browser ──▶ App (z. B. Immich)  „Mit Portal anmelden“
        ──▶ https://<issuer>/oidc/authorize?client_id=immich&redirect_uri=…&state=…&nonce=…&code_challenge=…
              ├─ keine (vollständige) Portal-Sitzung auf diesem Host:
              │    ──▶ /login?ziel=<genau diese authorize-Adresse>
              │        Passwort (+ TOTP-Code) ──▶ zurück zu /oidc/authorize
              └─ Sitzung gültig, Gruppe passt:
                   ──▶ redirect_uri?code=…&state=…&iss=<issuer>
App-Server ──▶ POST /oidc/token  (Client-ID + Geheimnis, Code, ggf. code_verifier;
                                   öffentlicher Client: Client-ID + code_verifier, kein Geheimnis)
           ◀── id_token (RS256), access_token (1 h)
App-Server ──▶ GET /oidc/userinfo  (Bearer access_token)  ◀── Name, E-Mail, Gruppen …
```

Die Rücksprungadresse nach der Anmeldung (`/login?ziel=…`) nimmt das Portal nur an, wenn sie auf demselben Host per `https` liegt (wie schon für den Dateimanager) oder genau auf dem Ursprung des Issuers. Sonst gibt es keine Weiterleitung – offene Weiterleitungen sind ausgeschlossen. Wer zuerst die Zwei-Faktor-Anmeldung einrichten muss (`totp_required_groups`), landet nach der Einrichtung ebenfalls wieder bei der App.

## Vor dem Einschalten

1. **Eine feste Adresse (Issuer).** Alle Apps tragen genau dieselbe ein, z. B. `https://nas.example.org:5001` – `https`, ohne Pfad, **ohne `/` am Ende** (Arcane/go-oidc vergleicht die Zeichenkette exakt). Das Portal ist auch unter `nas1` oder der IP erreichbar; für OIDC zählt nur der Issuer. Ruft eine App `/oidc/authorize` unter einem anderen Namen auf, leitet das Portal zuerst auf den Issuer um.
2. **Gültiges Zertifikat für diesen Namen.** Die App-Server holen Discovery, Schlüssel und Token selbst per HTTPS und prüfen das Zertifikat. Mit dem selbstsignierten Zertifikat des Portals scheitert das. Lösung: Let's-Encrypt-Zertifikat (z. B. `*.home.example.org`) über `[server] tls_cert`/`tls_key` einbinden; der Schlüssel muss für den Benutzer `nasportal` lesbar sein (Abschnitt [Zertifikat](index.md#zertifikat)).
3. **Die Container erreichen den Issuer.** Der Name muss auch *in den Containern* auf die NAS zeigen (lokaler DNS-Eintrag im Router bzw. Ausnahme vom DNS-Rebind-Schutz, sonst `extra_hosts: ["nas.example.org:192.168.1.52"]` in der `compose.yaml`), und Port 5001 muss aus den Docker-Netzen erreichbar sein (Firewall). Test aus dem Container:

```
sudo docker exec -it immich_server wget -qO- https://nas.example.org:5001/.well-known/openid-configuration
```

4. **Cookie gilt je Hostname.** Die Portal-Sitzung hängt am Namen, unter dem man das Portal aufgerufen hat. Wer im Portal unter `https://nas1:5001` angemeldet ist, muss sich beim ersten App-Login unter dem Issuer-Namen noch einmal anmelden. Danach genügt die eine Sitzung für alle Apps (bis zur Leerlauf- bzw. Höchstdauer aus `[auth]`).
5. **Uhrzeit.** ID-Token tragen `iat`, `exp` (1 h) und `auth_time`. NAS per NTP synchron halten (`timedatectl`); Container nutzen die Uhr des Hosts. Apps auf anderen Rechnern brauchen ebenfalls eine richtige Uhr.

## Konfiguration

In `/etc/nasportal/config.toml` (die Beispielkonfiguration enthält denselben Block auskommentiert):

```toml
[oidc]
issuer = "https://nas.example.org:5001"
email_domain = "example.org"          # <login>@example.org, wenn unten nichts steht

[oidc.emails]                          # optional: abweichende Adressen je Login
alice = "alice@example.org"

[[oidc.clients]]
id = "immich"
name = "Immich"
secret_file = "/etc/nasportal/oidc/immich.secret"
redirect_uris = [
  "app.immich:///oauth-callback",
  "http://nas1:2283/auth/login",
  "http://nas1:2283/user-settings",
]
post_logout_redirect_uris = ["http://nas1:2283/auth/login"]
allowed_groups = ["administrators"]
require_pkce = false
[oidc.clients.claims.immich_role]
default = "user"
by_group = [{ group = "administrators", value = "admin" }]

[[oidc.clients]]
id = "arcane"
name = "Arcane"
secret_file = "/etc/nasportal/oidc/arcane.secret"
redirect_uris = ["http://nas1:3552/auth/oidc/callback"]
allowed_groups = ["administrators"]

[[oidc.clients]]
id = "paperless"
name = "Paperless"
secret_file = "/etc/nasportal/oidc/paperless.secret"
redirect_uris = ["http://nas1:8777/accounts/oidc/nasportal/login/callback/"]
allowed_groups = ["administrators"]
require_pkce = true
```

| Schlüssel | Bedeutung |
|---|---|
| `issuer` | öffentliche Adresse des Portals; leer = zentrale Anmeldung aus. `https://host[:port]`, kein Pfad, kein `/` am Ende, Hostname klein; `http` nur für `localhost`/127.0.0.1 (Entwicklung) |
| `email_domain` | Domain für `<login>@<domain>`; leer = keine E-Mail für Logins ohne Eintrag in `[oidc.emails]` |
| `[oidc.emails]` | Login → Adresse. Sinnvoll, wenn ein vorhandenes App-Konto eine andere Adresse hat |
| `id` | Client-ID (1–64 Zeichen `A–Z a–z 0–9 _ . -`), eindeutig |
| `name` | Anzeigename (Fehlerseiten, Protokoll) |
| `secret_file` | Datei mit dem Geheimnis, eine Zeile, `root:nasportal 0640`; wird beim Start gelesen. Pflicht, außer bei `public = true` (dort verboten) |
| `public` | `true` = öffentlicher Client ohne Geheimnis (Kommandozeile, Desktop, Entwicklung); PKCE `S256` ist dann Pflicht. Vorgabe `false`. Siehe [Eigene Projekte](#eigene-projekte-muster-und-offentliche-clients) |
| `redirect_uris` | erlaubte Rücksprungadressen, **exakter Vergleich** (Groß-/Kleinschreibung, Port, Pfad, `/` am Ende). Auch [Muster](#muster) mit `*` sowie Loopback-Adressen ohne Port für jeden Port. Mindestens eine |
| `post_logout_redirect_uris` | erlaubte Ziele nach dem Abmelden über die App (exakt oder Muster wie oben) |
| `allowed_groups` | nur Mitglieder dieser Gruppen; leer = alle, die sich im Portal anmelden dürfen (Administratoren). Standard users: only a group they really have, never an admin group; empty = closed to them |
| `allowed_users` | login names that may use the app in addition to the groups (case-insensitive). Standard users get in only by this list or by a group of `allowed_groups`, see [Standard users](#standard-users-normal-accounts) |
| `require_pkce` | `true` = Anmeldung nur mit PKCE (`S256`). PKCE wird immer geprüft, wenn die App es schickt; `plain` wird nie angenommen. Bei `public = true` immer an |
| `[oidc.clients.claims.<name>]` | zusätzliche Angabe nur für diese App: `default` und/oder `by_group` (erste passende Gruppe gewinnt). Ohne `by_group` ein fester Wert. Namen, die das Portal selbst setzt (`sub`, `email`, `groups` …), sind nicht erlaubt |

Regeln für Rücksprungadressen (Prüfung beim Start, Fehler mit Klartext):

- `https://…` mit Hostnamen: immer.
- `http://…` nur für Rechner im Heimnetz: Name ohne Punkt (`nas1`), `localhost`, `*.local`, `*.fritz.box`, `*.home.arpa`, `*.internal`, Loopback und private IP-Adressen (RFC 1918, `fc00::/7`, link-local). Öffentliche Namen nur mit `https`.
- eigene Schemata von Handy-Apps nur in umgekehrter Domain-Schreibweise (RFC 8252), z. B. `app.immich:///oauth-callback`.
- nie mit Fragment (`#`), Benutzerangabe oder Leerzeichen; jede Adresse nur einmal.
- mit `*`: ein Muster nach den Regeln unter [Muster](#muster).

Wird eine App unter mehreren Namen benutzt (`nas1`, IP, Domain), jede Variante eintragen – die App schickt die Adresse, unter der sie gerade aufgerufen wurde.

Prüfen und übernehmen:

```
nasportal check-config && sudo systemctl restart nasportal nasportal-helper
journalctl -u nasportal -n 20 | grep oidc
# oidc: issuer https://nas.example.org:5001, key Ab3…, clients arcane, immich, paperless
```

## Eigene Projekte: Muster und öffentliche Clients

Die Portal-Anmeldung lässt sich auch für eigene Programme nutzen – Kommandozeilenwerkzeuge, Desktop-Apps, Entwicklungsserver auf wechselnden Ports, kleine Dienste auf der NAS oder unter Unterdomains. Dafür gibt es zwei Bausteine: **Muster** in den Rücksprungadressen und **öffentliche Clients** ohne Geheimnis.

Ein Client für alle eigenen Projekte:

```toml
[[oidc.clients]]
id = "projekte"
name = "Eigene Projekte"
public = true
redirect_uris = [
  "http://localhost/*",
  "http://127.0.0.1/*",
  "http://192.168.1.52:*/*",
  "http://nas1:*/*",
  "http://nas1.local:*/*",
  "https://nas.example.org:*/*",
  "https://*.nas.example.org:*/*",
]
allowed_groups = ["administrators"]
```

Danach `nasportal check-config && sudo systemctl restart nasportal` – ein Geheimnis braucht dieser Client nicht. Im Projekt eintragen:

| Angabe | Wert |
|---|---|
| Issuer / Discovery | `https://nas.example.org:5001` bzw. `…/.well-known/openid-configuration` |
| Client ID | `projekte`, **kein** Client Secret |
| Token endpoint auth method | `none` |
| PKCE | `S256` (Pflicht) |
| Redirect URI | die eigene Callback-Adresse, z. B. `http://localhost:5173/auth/callback` oder `https://wiki.nas.example.org/oidc/callback` |
| Scopes | `openid profile email` (nach Bedarf `groups`) |

### Muster

| Muster | passt auf | passt nicht auf |
|---|---|---|
| `http://localhost/cb` (ohne Port, auch ohne `*`) | `http://localhost/cb`, `http://localhost:4711/cb` – jeder Port (RFC 8252 7.3); ebenso `http://127.0.0.1/…` und `http://[::1]/…` | `http://localhost:4711/cb/x`, `https://localhost/cb`, `http://127.0.0.1:4711/cb` |
| `https://nas.example.org:*/callback` | jeder Port und auch ohne Port: `…:5001/callback`, `https://nas.example.org/callback` | `…/callback/`, `…/callback/x` |
| `https://*.nas.example.org/cb` | eine oder mehrere Marken davor: `https://a.nas.example.org/cb`, `https://a.b.nas.example.org/cb` | `https://nas.example.org/cb` (die Domain selbst), `https://nas.example.org.evil.com/cb`, `https://evil-nas.example.org/cb` |
| `https://nas.example.org/app/*` | `/app`, `/app/`, `/app/callback`, `/app/a/b` | `/appx`, `/app/../admin`, `/app/%2e%2e/admin` |

Regeln:

- `*` nur an diesen drei Stellen: als ganze linke Marke `*.` (dahinter mindestens zwei Marken eines Domainnamens, keine IP-Adresse – `*.de` wird abgelehnt), als Port `:*` und am Pfadende als `/*`. Ein `*` mitten im Host oder Pfad, in der Query oder bei eigenen Schemata (`app.immich://…`) lehnt die Konfigurationsprüfung mit Klartext ab.
- Muster schreiben den Host klein. Schema (`http`/`https`) und Query werden immer exakt verglichen – Muster haben meist keine Query, dann darf auch die angefragte Adresse keine haben (auch kein leeres `?`).
- `http` bleibt dem Heimnetz vorbehalten wie bei exakten Adressen. Bei `*.` entscheidet die Basisdomain: `http://*.nas1.local/*` ist erlaubt, `http://*.nas.example.org/*` nicht (dort nur `https`).
- Einträge **ohne** `*` werden weiter exakt verglichen. Einzige Erweiterung: `http://localhost/…`, `http://127.0.0.1/…` und `http://[::1]/…` ohne Port gelten für jeden Port. Ist ein solcher Eintrag kein gültiges Muster (z. B. wegen ungewöhnlicher Zeichen), gilt er nur exakt (Hinweis beim Start).

Bevor eine angefragte Adresse mit einem Muster verglichen wird, prüft das Portal sie streng und lehnt ab, was ein Browser oder der Server der App anders lesen könnte: Benutzerangabe (`http://localhost@evil.com/`), Fragment, Backslash, Leer-, Steuer- und Nicht-ASCII-Zeichen (Umlaut-Domains in der `xn--`-Form), Prozentzeichen im Host, ungewöhnliche IP-Schreibweisen (`127.1`, `0x7f.0.0.1`, `2130706433`, `010.0.0.1`), Ports außerhalb 1–65535 oder mit führender Null, `.`- und `..`-Abschnitte im Pfad – auch kodiert (`%2e%2e`) oder als `..;` – sowie kodierte `/` und `\`. Der Host wird in Kleinbuchstaben verglichen. Die Antwort geht an genau die geschickte Adresse, und die Token-Anfrage muss dieselbe Zeichenkette als `redirect_uri` enthalten.

### Öffentliche Clients

`public = true` ist für Programme gedacht, die kein Geheimnis sicher aufbewahren können (alles, was auf dem Rechner des Benutzers läuft). Dann gilt:

- kein `secret_file` (die Prüfung lehnt es ab), `nasportal oidc-client-secret` verweigert den Client;
- PKCE `S256` ist Pflicht – ohne `code_challenge` antwortet `/oidc/authorize` mit `error=invalid_request`;
- `/oidc/token` nimmt `client_id` im Formular **ohne** Geheimnis an (`token_endpoint_auth_method` `none`; Basic mit leerem Passwort gilt ebenfalls als „kein Geheimnis“) und verlangt den passenden `code_verifier`;
- schickt ein öffentlicher Client doch ein Geheimnis, antwortet die Token-Stelle `401 invalid_client` (Eintrag `oidc.token` im Änderungsprotokoll) – ein Geheimnis kann hier nichts umgehen;
- vertrauliche Clients (mit `secret_file`) müssen sich weiter mit ihrem Geheimnis anmelden; `client_id` allein reicht dort nie. Ein Code gilt nur für den Client, dem er ausgestellt wurde.

Reine Browser-Apps ohne eigenen Server können den Code nicht selbst eintauschen: Die Token-Stelle sendet keine CORS-Kopfzeilen. Den Tausch übernimmt das Backend des Projekts, das Kommandozeilenprogramm selbst oder bei der Entwicklung der Proxy des Dev-Servers (z. B. Vite `server.proxy` für `/oidc`).

### Bequem, aber weniger streng

Muster sind bequem, öffnen aber mehr: Jeder Dienst, der unter einer passenden Adresse antwortet – irgendein Programm auf `localhost`, ein Container mit veröffentlichtem Port auf der NAS, eine beliebige Unterdomain –, kann Anmeldecodes für `projekte` empfangen und mit eigenem PKCE einlösen, solange ein Benutzer aus `allowed_groups` angemeldet ist. Deshalb:

- **Produktiv-Apps behalten eigene, exakte Clients** (wie Immich, Arcane, Paperless oben), möglichst mit Geheimnis. Ein Client mit Mustern ist für Entwicklung und eigene Werkzeuge gedacht.
- `allowed_groups` eng halten (im Beispiel nur `administrators`).
- Eigene Projekte prüfen im ID-Token `aud` = `projekte` und `iss`. Keine App sollte Token mit fremder `aud` annehmen – ein Token für `projekte` gilt für alle Projekte dieses Clients gleichermaßen.
- Wird ein Projekt ernst, bekommt es einen eigenen Eintrag mit exakten `redirect_uris`.

## Geheimnisse

Am einfachsten mit dem eingebauten Befehl (Eintrag `[[oidc.clients]]` muss schon existieren):

```
sudo nasportal oidc-client-secret immich
# Geheimnis für immich in /etc/nasportal/oidc/immich.secret geschrieben – in der App eintragen …
# kVb3…43 Zeichen…
```

Er schreibt 32 Zufallsbytes als base64url (43 Zeichen, nur `A–Z a–z 0–9 - _` – nichts, was in Formularen, URLs oder `.env`-Dateien Ärger macht) nach `secret_file`, setzt `root:nasportal 0640` (Ordner `0750`), zeigt das Geheimnis **einmal** an und protokolliert `oidc.secret`. Ein vorhandenes Geheimnis ersetzt er nur mit `--force`. Von Hand geht es auch:

```
sudo install -d -o root -g nasportal -m 0750 /etc/nasportal/oidc
openssl rand -hex 32 | sudo tee /etc/nasportal/oidc/immich.secret >/dev/null
sudo chown root:nasportal /etc/nasportal/oidc/immich.secret && sudo chmod 0640 /etc/nasportal/oidc/immich.secret
```

`openssl rand -hex` statt `-base64`: `+`, `/` und `=` werden von manchen Apps bei der Basic-Anmeldung nicht kodiert. Das Portal probiert zwar beide Lesarten, Hex ist aber eindeutig. Mindestlänge 16 Zeichen. Geheimnisse stehen nie im Protokoll. **Nach jeder Änderung `sudo systemctl restart nasportal`** – die Dateien werden nur beim Start gelesen (es gibt kein Neuladen). Fehlt eine Datei oder ist sie zu kurz, bleibt nur diese App gesperrt (Hinweis im Journal, Fehlerseite „Anwendung nicht verfügbar“); das Portal und die anderen Apps laufen weiter.

## Signierschlüssel

`/var/lib/nasportal/oidc-signing-key.pem` (`server.state_dir`), RSA 2048 Bit, PKCS#8, Modus `0600`, gehört dem Benutzer `nasportal`. Er entsteht beim ersten Start mit gesetztem `issuer`; eine zu offene Datei wird auf `0600` gesetzt, Symlinks werden nicht gelesen. Die Schlüssel-ID (`kid`) ist der RFC-7638-Fingerabdruck. Kann der Schlüssel weder gelesen noch angelegt werden, bleibt die zentrale Anmeldung aus (Endpunkte antworten `503`), das Portal selbst läuft weiter.

Schlüssel wechseln: Datei löschen, `sudo systemctl restart nasportal`. Die Apps holen den neuen Schlüssel aus `/oidc/jwks`, sobald ein Token mit unbekannter `kid` kommt (Immich und go-oidc sofort; andere spätestens nach ihrem Zwischenspeicher). Eine Sicherung des Schlüssels ist nicht nötig.

## Apps einrichten

### Immich

*Verwaltung → Einstellungen → Authentifizierung → OAuth*:

| Feld | Wert |
|---|---|
| Issuer URL | `https://nas.example.org:5001` |
| Client ID / Secret | `immich` / Inhalt von `immich.secret` |
| Scope | `openid email profile` |
| Token endpoint auth method | `client_secret_post` oder `client_secret_basic` (beides geht) |
| ID token signing algorithm | `RS256` |
| Profile signing algorithm | `none` |
| Role claim | `immich_role` (aus dem Beispiel oben: Mitglieder von `administrators` werden Immich-Admins) |
| Storage label claim | `preferred_username` |
| Mobile redirect URI override | aus (`app.immich:///oauth-callback` ist eingetragen) |

In `redirect_uris` stehen `app.immich:///oauth-callback` (Handy-App) und `<Immich-Adresse>/auth/login` sowie `<Immich-Adresse>/user-settings` (Konto verknüpfen) – mit genau dem Host und Port, unter dem Immich im Browser geöffnet wird. Immich verknüpft ein vorhandenes Konto über die E-Mail-Adresse; dafür muss die Adresse aus `[oidc.emails]`/`email_domain` zur Adresse des Immich-Kontos passen. Immich braucht eine E-Mail-Adresse – ohne `email_domain` und ohne Eintrag scheitert die Anmeldung.

### Arcane

In den OIDC-Einstellungen von Arcane (Oberfläche oder die Umgebungsvariablen laut Arcane-Dokumentation):

| Angabe | Wert |
|---|---|
| Issuer | `https://nas.example.org:5001` (exakt, ohne `/` am Ende) |
| Client ID / Secret | `arcane` / Inhalt von `arcane.secret` |
| Scopes | `openid email profile` |
| Admin-Zuordnung | Claim `groups`, Wert `administrators` |

Die Callback-Adresse zeigt Arcane in seinen OIDC-Einstellungen an (Form `<Arcane-Adresse>/auth/oidc/callback`); genau diese in `redirect_uris` eintragen.

### Paperless-ngx

Umgebung des Webservers (`docker-compose.env` bzw. `environment:`):

```
PAPERLESS_APPS=allauth.socialaccount.providers.openid_connect
PAPERLESS_SOCIALACCOUNT_PROVIDERS={"openid_connect":{"OAUTH_PKCE_ENABLED":true,"APPS":[{"provider_id":"nasportal","name":"NAS-Portal","client_id":"paperless","secret":"<Inhalt von paperless.secret>","settings":{"server_url":"https://nas.example.org:5001"}}]}}
PAPERLESS_URL=http://nas1:8777
# optional:
PAPERLESS_SOCIAL_AUTO_SIGNUP=true
PAPERLESS_SOCIAL_ACCOUNT_SYNC_GROUPS=true
```

Die Rücksprungadresse ist `<PAPERLESS_URL>/accounts/oidc/<provider_id>/login/callback/` – hier `http://nas1:8777/accounts/oidc/nasportal/login/callback/` (mit `/` am Ende). Mit `OAUTH_PKCE_ENABLED` schickt Paperless PKCE, deshalb im Beispiel `require_pkce = true`. Vorhandene Paperless-Benutzer verbinden ihr Konto unter *Profil → Verbundene Konten*.

## Endpunkte

| Methode | Pfad | Zweck |
|---|---|---|
| GET | `/.well-known/openid-configuration` | Discovery; alle Adressen beginnen mit dem Issuer |
| GET | `/oidc/jwks` | öffentlicher Schlüssel (`kty RSA`, `alg RS256`, `use sig`, `kid`, `n`, `e`) |
| GET, POST | `/oidc/authorize` | Anmeldung (`response_type=code`, Ergebnis immer als Query) |
| POST | `/oidc/token` | Code gegen Token tauschen (`grant_type=authorization_code`) |
| GET, POST | `/oidc/userinfo` | Angaben zum Benutzer (`Authorization: Bearer …`, bei POST auch Formularfeld `access_token`) |
| GET, POST | `/oidc/logout` | Abmelden (`end_session_endpoint`) |

Ist `issuer` leer, antworten alle diese Pfade `404`.

## Verhalten im Detail

**Anmeldung (`/oidc/authorize`).** Zuerst werden `client_id` und `redirect_uri` geprüft. Passen sie nicht, zeigt das Portal eine Fehlerseite und leitet **nirgendwohin** weiter. Alle späteren Fehler gehen als `error=…&error_description=…&state=…&iss=…` an die App zurück: `unsupported_response_type`, `invalid_scope` (ohne `openid`), `invalid_request` (doppelte Parameter, PKCE fehlt/falsch, `prompt=none` mit anderen Werten …), `request_not_supported`, `login_required`, `access_denied` (nicht in `allowed_groups`/`allowed_users`; Standardnutzer: die App nennt das Konto nicht). Unterstützt: `state`, `nonce`, `code_challenge` + `code_challenge_method=S256`, `prompt=none` (ohne Sitzung `login_required`, sonst still), `prompt=login` und `max_age` (beendet die Portal-Sitzung dieses Browsers und verlangt eine neue Anmeldung), `scope`. Eine Sitzung, die erst noch TOTP einrichten muss, zählt nicht als Anmeldung.

**Codes.** Zufällig (256 Bit), 60 s gültig, genau einmal einlösbar, gebunden an App, `redirect_uri`, `nonce`, PKCE-Challenge, Benutzer und Anmeldezeit. Jeder Einlöseversuch verbraucht den Code. Wird ein schon benutzter Code noch einmal vorgelegt, verfallen die damit ausgegebenen Zugriffstoken sofort (`invalid_grant`, Eintrag im Änderungsprotokoll). Schickt eine App einen `code_verifier` zu einem Code ohne Challenge, wird das abgelehnt (Schutz vor PKCE-Downgrade).

**Token (`/oidc/token`).** Anmeldung der App per `client_secret_basic` oder `client_secret_post` (nicht beides zugleich), Vergleich in konstanter Zeit; öffentliche Clients nur mit `client_id` ohne Geheimnis (`none`) und mit PKCE. Antwort: `access_token` (zufällig, 1 h, nur im Speicher), `token_type: Bearer`, `expires_in: 3600`, `id_token`, `scope`; immer mit `Cache-Control: no-store`. Fehler als OAuth-JSON: `invalid_client` (`401` mit `WWW-Authenticate`), `invalid_grant`, `invalid_request`, `unsupported_grant_type`. Fehlgeschlagene Anfragen werden je Adresse gezählt: nach `4 × max_failures` Fehlern in `lockout_minutes` antwortet das Portal `429` mit `Retry-After`. Diese Sperre ist von der Login-Sperre getrennt – ein falsch eingetragenes Geheimnis sperrt also nicht die Anmeldung am Portal. Refresh-Token gibt es nicht; die Apps führen nach der Anmeldung ihre eigenen Sitzungen.

**ID-Token.** JWS mit RS256 und `kid` im Kopf. Felder: `iss`, `sub` (Login, klein geschrieben), `aud` und `azp` (Client-ID), `iat`, `exp` (1 h), `auth_time` (Anmeldung am Portal), `amr` (`["pwd","otp"]` mit Zwei-Faktor-Code, mit [Passkeys](passkeys.md) `["hwk","user","mfa"]` bzw. `["pwd","hwk","user","mfa"]`, `["pwd","trusted_device"]` über ein [vertrautes Gerät](index.md#diesem-gerat-vertrauen), `["pwd"]` ohne TOTP), `nonce` (falls geschickt), `at_hash`, dazu die Benutzerangaben:

| Scope | Angaben |
|---|---|
| `openid` (Pflicht) | `sub` |
| `profile` | `preferred_username` (Login), `name` (voller Name aus dem GECOS-Feld, sonst Login), `groups` |
| `email` | `email`, `email_verified: true` (nur wenn eine Adresse bekannt ist) |
| `groups` | `groups` (Unix-Gruppen, primäre und zusätzliche) |
| immer | die `claims` der App, z. B. `immich_role` |

`/oidc/userinfo` liefert dieselben Benutzerangaben als JSON. Ist das Konto inzwischen gesperrt, gelöscht oder nicht mehr in `admin_groups`, antwortet es `401` (`WWW-Authenticate: Bearer error="invalid_token"`) und alle Zugriffstoken des Benutzers verfallen. For standard users the account class and the app policy are checked again at every call. Die Angaben stammen vom Zeitpunkt der Anmeldung; geänderte Gruppen gelten bei der nächsten Anmeldung in der App.

**Abmelden (`/oidc/logout`).** Beendet die Portal-Sitzung dieses Browsers (Eintrag `oidc.logout`). Danach geht es zu `post_logout_redirect_uri` (mit `state`), aber nur, wenn die Adresse für die App eingetragen ist, die über `client_id` oder `id_token_hint` (Signatur des Portals, abgelaufen ist erlaubt) bestimmt wurde – widersprechen sich beide, gibt es keine Weiterleitung. Sonst zeigt das Portal die Anmeldeseite. Hinweis: Wie bei jedem einfachen Anbieter kann jede Webseite diesen Link aufrufen und so die Portal-Sitzung beenden (nur lästig, nicht gefährlich).

**Neustart des Portals.** Offene Codes und Zugriffstoken gehen verloren, die Portal-Sitzungen ebenfalls. Bereits angemeldete Benutzer bleiben in den Apps angemeldet (eigene Sitzungen der Apps); nur wer sich gerade anmeldet, muss es noch einmal tun.

## Protokoll

Ins Änderungsprotokoll (`/var/log/nasportal/audit.log`, Seite *Protokolle → Änderungen*) schreibt der Root-Helfer:

| Aktion | Wann |
|---|---|
| `oidc.login` (erledigt) | Code an eine App ausgegeben: Benutzer, App, IP |
| `oidc.login` (Fehler) | Anmeldung abgelehnt, z. B. nicht in `allowed_groups` |
| `oidc.token` (Fehler) | App-Anmeldung gescheitert (falsches Geheimnis, unbekannte App) oder Code ungültig, abgelaufen, schon benutzt |
| `oidc.logout` | Abmeldung über eine App |
| `oidc.secret` | `nasportal oidc-client-secret` auf der Konsole |

Anfragen mit unbekannter App oder falscher Rücksprungadresse stehen nur im Journal (`journalctl -u nasportal | grep oidc`), weil sie ohne Anmeldung beliebig oft möglich sind. Geheimnisse, Codes und Token stehen nirgends im Protokoll.

Neue Helfer-Operation: `oidc.audit` (`oidc_event` mit `action` = `login`/`token`/`logout`, `client`, `user`, `error`) – schreibt nur diesen einen Eintrag, prüft Aktion, Client-ID und Benutzernamen, kürzt den Fehlertext.

## Fehlersuche

| Symptom | Prüfen |
|---|---|
| Fehlerseite „Unbekannte Anwendung“ | `client_id` in der App = `id` in `[[oidc.clients]]`? Neu gestartet? |
| Fehlerseite „Rücksprungadresse nicht eingetragen“ | Die Seite zeigt die Adresse, die die App geschickt hat – genau so in `redirect_uris` eintragen (Host, Port, Pfad, `/` am Ende). Bei Mustern: Query vorhanden? Domain selbst statt Unterdomain? `http` statt `https`? Ungewöhnliche Schreibweise (Großbuchstaben im Schema, `..` im Pfad, IP in Kurzform)? |
| Fehlerseite „Anwendung nicht verfügbar“ | `journalctl -u nasportal | grep 'oidc client'` – Geheimnis fehlt, zu kurz oder nicht lesbar (`ls -l /etc/nasportal/oidc`, Ordner `0750 root:nasportal`) |
| App: „issuer mismatch“ / „unexpected issuer“ | Issuer in der App exakt wie `[oidc] issuer`, ohne `/` am Ende |
| App: Zertifikatsfehler, „self signed certificate“ | Portal mit vertrauenswürdigem Zertifikat für den Issuer-Namen betreiben |
| App: Zeitüberschreitung bei Discovery | Name und Port 5001 aus dem Container erreichbar? (Test oben) |
| `invalid_client` | Geheimnis in der App = Inhalt der Datei? Nach Änderung `systemctl restart nasportal`. Öffentlicher Client (`public = true`): in der App **kein** Client Secret eintragen, Auth-Methode `none` |
| `access_denied` | Benutzer in einer der `allowed_groups`? (`id <login>`) Standard user: named in `allowed_users` or in a listed non-admin group, `allow_standard_users = true`? |
| Standard user gets `invalid username or password` at the app login | the app must name the account (`allowed_users`/`allowed_groups`), switch on, UID 1000-59999, not locked, no admin, no tenant account; the log says `login refused user=... no access to the portal and no app named` |
| `invalid_grant` „code expired“ | Code älter als 60 s – App-Server zu langsam oder Uhrzeit falsch |
| `429` an der Token-Stelle | zu viele Fehlversuche von dieser Adresse; `lockout_minutes` warten, Geheimnis prüfen |
| Immer wieder die Anmeldeseite | Portal-Sitzung gilt je Hostname: Anmeldung unter dem Issuer-Namen; Leerlaufzeit `[auth] session_idle_minutes` |
| Immich: „no email“ | `email_domain` setzen oder `[oidc.emails]` |
| Handy-App kommt nicht zurück | `app.immich:///oauth-callback` in `redirect_uris`; in der Immich-App die Server-Adresse verwenden, die auch im Browser funktioniert |
