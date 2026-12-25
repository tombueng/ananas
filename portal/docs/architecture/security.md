# Sicherheit

Wie das System seine Benutzer, Dienste und Daten schützt: Authentifizierung, Sitzungen, zweiter Faktor, zentrale Anmeldung (OIDC),
Herkunftsregeln, Gateway und Firewall, Helfer-Socket, Geheimnisse und ein Bedrohungsmodell. Alle Angaben sind aus Code, Units und Skripten abgeleitet.

!!! warning "Grenzen dieser Seite"
    Beschrieben ist, was Code und Konfiguration vorsehen. Den tatsächlichen Zustand eines Geräts (Router-Freigaben, Dateirechte, Einstellungen) muss der Betreiber selbst prüfen.

## Überblick in einem Bild

| Ebene | Schutz |
|---|---|
| Netz | Router: nur UDP 51820 dauerhaft offen; Tunnel nur zwischen den zwei Stationen; nftables-Kette `zugang`; nginx-Gateway je App mit Netzlisten |
| Anmeldung | Passwort gegen `/etc/shadow` im Root-Helfer, optional TOTP oder Passkeys (WebAuthn, Standard aus), vertraute Geräte, Herkunftsregel je Benutzer, Ratenbegrenzung, nur Administratorgruppen |
| Sitzung | 256-Bit-Token, `HttpOnly`/`Secure`/`SameSite=Lax`, CSRF-Token + Herkunftsprüfung, Konto- und Herkunftsprüfung je Anfrage |
| Prozesse | Web-Dienst ohne Rechte, Root-Helfer mit fester Whitelist, gehärtete systemd-Units, Chronik ohne Rechte |
| Daten | LUKS2 + TPM (DS218+), Kopia-Repositories verschlüsselt auf dem Sender, Snapshots (btrbk) gegen Löschen, bei Zielen ohne Snapshots (ext4) keine Schutzkopie des Sicherungsziels |
| Boot | Selbst-Update mit Rückfall; Rettungswege je Gerät (siehe [Fehlersuche](../admin/troubleshooting.md)) |

## Authentifizierung

* **Wer sich anmelden darf:** nur Konten, die in `[auth] admin_groups` sind (Vorgabe `administrators`, `sudo`; primäre und zusätzliche Gruppen), nicht gesperrt, nicht abgelaufen. Ein „Benutzer ohne Adminrechte“ bekommt dieselbe Fehlermeldung `401 bad_credentials` wie ein falsches Passwort (kein Passwort-Orakel; der Grund steht nur im Log).
* **Passwortprüfung nur im Helfer** gegen `/etc/shadow`: yescrypt (`$y$`, Debian-Standard), sha512-crypt (`$6$`, auch übernommene Konten), sha256-crypt; MD5/DES werden abgelehnt. Unbekannte, gesperrte und abgelaufene Konten prüfen einen Dummy-Hash mit gleichen Kosten (kein Benutzer-Orakel über die Laufzeit). Das Hashing ist serialisiert (yescrypt braucht kurz 16 MiB, danach `debug.FreeOSMemory()`).
* **Ratenbegrenzung:** Der Versuch wird **vor** der Prüfung atomar gezählt; `max_failures` (5) je IP (IPv6 je /64) und doppelt so viele je Benutzername innerhalb von `lockout_minutes` (10); höchstens 2 Passwortprüfungen gleichzeitig, 1 je Adresse, darüber sofort `429`; jede Fehlanmeldung wird um 0,4 s verzögert; zusätzlich begrenzt der Helfer selbst (20 Fehlversuche je Benutzer in 10 min).
* **Ein Konto, überall:** Linux-Benutzer sind die Konten für Portal, SSH, Samba (Samba-Passwort wird mitgesetzt) und – über OIDC – die Apps. Es gibt **keine** eigene Benutzerdatenbank des Portals.
* **Passwort setzen:** `[accounts] min_password` (10 Zeichen), Wechsel beendet alle anderen Sitzungen und das Gerätevertrauen des Kontos.

## Sitzungen

| Eigenschaft | Wert |
|---|---|
| Token | 256 Bit aus `crypto/rand`, im Cookie `nasportal_sid`; mit TLS **`__Host-nasportal_sid`** (kein Domain-Attribut, `Path=/`, `Secure`) |
| Attribute | `HttpOnly`, `SameSite=Lax` (damit nginx-geschützte Apps auf anderen Ports der Domain den Cookie sehen und Weiterleitungen nach der Anmeldung funktionieren) |
| Lebensdauer | `session_idle_minutes` (60) Leerlauf, `session_max_hours` (12) insgesamt; mit Haken „Angemeldet bleiben“: `remember_days` (30) Leerlauf, höchstens `remember_max_days` (365), persistentes Cookie |
| Ablage | im RAM und in `server.state_dir/sessions.json` (0600, **nur Prüfsummen** der Token); Sitzungen überstehen einen Neustart des Portals |
| Neues Token | bei jeder Anmeldung (keine Sitzungsfixierung); Abmeldung löscht serverseitig |
| CSRF | je Sitzung ein zweites Token (`X-CSRF-Token`), konstante Zeit; zusätzlich `Origin` muss zum Host passen, `Sec-Fetch-Site` mit `cross-site`/`same-site` wird abgelehnt; die Anmeldung akzeptiert nur `application/json` |
| Je Anfrage geprüft | Konto existiert, nicht gesperrt/abgelaufen, noch in einer Admingruppe (`account.status` über den Helfer); Herkunftsregel des Benutzers erlaubt die Adresse dieser Anfrage |
| Beendet sofort durch | Sperren, Löschen, Entzug der Admingruppe, Passwortwechsel (die auslösende Sitzung bleibt), TOTP ein-/ausgeschaltet (andere Sitzungen), „Andere Sitzungen beenden“, Herkunftsregel verbietet die aktuelle Adresse |
| Längere Verbindungen | SSE prüft alle 15 s, ob die Sitzung noch gilt; VM-Konsolen enden mit der Sitzung; WebSockets verlangen passenden `Origin` |

Antwortköpfe: strenge CSP (`script-src 'self'`, kein `unsafe-inline` für Skripte, `worker-src 'self'`, `manifest-src 'self'`, `object-src 'none'`, `frame-ancestors 'none'`, `frame-src` nur Apps desselben Hosts per https), `X-Frame-Options: DENY`, `nosniff`, `Referrer-Policy: same-origin`, COOP `same-origin`, `Permissions-Policy` ohne Kamera/Mikrofon/Standort, `Cache-Control: no-store` für `/api`. HSTS nur bei `[server] hsts = true`, sonst `max-age=0` (HSTS gilt je Hostname für alle Ports).

## Zweiter Faktor (TOTP)

* **Verfahren:** RFC 6238, SHA-1, 30 s, 6 Ziffern, ±1 Zeitscheibe, **jede Zeitscheibe nur einmal**; 10 Wiederherstellungscodes (gesalzen gehasht, je einmal).
* **Ablage:** `/etc/nasportal/totp/<user>.json` (Ordner 0700, Datei 0600, root). Das Geheimnis sieht der Web-Dienst nur einmal bei der Einrichtung (otpauth-Link für den QR-Code).
* **Prüfung nur im Helfer;** nach 5 falschen Codes je Benutzer in 5 min lehnt der Helfer 5 min lang jede Prüfung ab, unabhängig vom Web-Dienst (ein manipulierter Web-Dienst kann nicht durchprobieren).
* **Ablauf:** Passwort richtig + TOTP aktiv → **Ticket** (3 min, an die IP gebunden, 5 Versuche), erst nach gültigem Code entsteht die Sitzung. `/api/auth/verify` kennt nur vollständige Sitzungen.
* **Pflicht:** `totp_required_groups`: Mitglieder ohne TOTP kommen in eine Sitzung, die nur die Einrichtung erlaubt (`SetupOnly`, 403 `totp_setup_required` sonst); Abschalten ist gesperrt. `/api/auth/verify`, OIDC und `auth_request` zählen so eine Sitzung nicht als Anmeldung.
* **Abschalten** braucht Passwort und Code (oder Wiederherstellungscode). **Notweg bei verlorenem Gerät:** `sudo nasportal totp-reset <user>` (Audit `totp.reset` mit `SUDO_USER`).

### Passkeys (WebAuthn, `[auth] passkeys`, Standard aus)

Zweiter Faktor **und** Anmeldung ohne Passwort; Handbuch: [Passkeys](../admin/passkeys.md). Ohne den Schalter gibt es die Routen nicht (404 `passkeys_off`), die Passwortanmeldung bleibt unverändert.

* **Prüfung nur im Helfer** (`internal/webauthn`, eigener Code nach WebAuthn L2, Attestation nur `none`, ES256/EdDSA/RS256, keine neue Abhängigkeit): Challenge 32 Zufallsbytes, einmalig, 3 Minuten, wird auch bei einem fehlgeschlagenen Versuch verbraucht (kein Replay); Origin aus der Konfiguration (`passkey_origins`, nie aus der Anfrage); RP-ID-Hash; Benutzeranwesenheit; Benutzerprüfung (UV) bei `passkey_user_verification = "required"`; Signatur über `authData ‖ SHA-256(clientDataJSON)`; Signaturzähler muss wachsen (Rücksprung = abgelehnt, im Log als möglicher Klon; Schlüssel ohne Zähler senden immer 0 und bleiben erlaubt); `crossOrigin` verboten; Credential-IDs sind eindeutig über alle Benutzer.
* **Ablage:** `/etc/nasportal/totp/passkeys/<user>.json` (Ordner 0700, Datei 0600, root, atomar): Credential-ID, öffentlicher COSE-Schlüssel, Zähler, Name, Zeitstempel, zufälliges User-Handle (nie der Login-Name). Nur der Helfer schreibt; der Web-Dienst sieht die Ordner nicht. Beim Löschen eines Benutzers werden seine Passkeys entfernt.
* **Faktoren:** Passkey nach dem Passwort (Ticket) = zwei Faktoren, `amr` `["pwd","hwk","user","mfa"]`. Passkey allein nur **mit** UV = zwei Faktoren (`["hwk","user","mfa"]`); ohne UV lehnt das Portal die Anmeldung ab (`passkey_needs_uv`) – ein bloß berührter Schlüssel ersetzt das Passwort nicht. Hat ein Konto Passkeys, fragt die Passwortanmeldung immer den zweiten Faktor; auf einer Adresse, die keine Passkeys kann, fällt sie **nicht** auf „nur Passwort“ zurück.
* **Weiter geprüft:** Herkunftsregel des Benutzers, Admingruppe, gesperrt/abgelaufen (jeweils nach dem Passkey, Antwort bleibt allgemein), `totp_required_groups` (ein Passkey erfüllt die Pflicht; der letzte Faktor ist nicht löschbar), Ratenbegrenzung (Fehlversuche in die IP-Sperre, Challenges je IP begrenzt, höchstens 512 offene Challenges im Helfer), CSRF/Origin wie beim Passwort. OIDC `mfa`-Regeln nehmen `otp` **oder** `mfa`.
* **Anlegen und Löschen** brauchen das Passwort (oder eine Anmeldung unter 5 Minuten): eine gestohlene Sitzung kann sich so keinen eigenen Passkey für die spätere Anmeldung ohne Passwort anlegen. Löschen beendet die anderen Sitzungen. Unbekannte Benutzernamen bekommen in `login/passkey/start` eine erfundene (stabile) Credential-ID, damit die Antwort keine Benutzer verrät.
* **Notweg:** `sudo nasportal passkey-reset <user>` (Audit `passkey.reset` mit `SUDO_USER`). Audit-Aktionen `passkey.add/rename/remove`, Anmeldungen als `login` mit `factor: passkey`; Browserdaten und Signaturen werden nicht protokolliert.

### Vertraute Geräte

Nach einem gültigen Code darf ein Browser (Haken „Diesem Gerät vertrauen“) bis zu `trust_device_days` (365) Tage mit **Passwort allein** auskommen. Das Token liegt nur im Cookie `__Host-nasportal_device` (bis zu vier Token), auf der NAS nur sein SHA-256 in `trusted-devices.json` (0600). Das Vertrauen endet bei Passwort- oder TOTP-Änderung, Sperre, Löschung, Entzug der Admingruppe, Entfernen in der Liste (Konto → *Vertraute Geräte* oder Benutzerverwaltung). Ein vertrauter Browser ersetzt **nie** das Passwort. Ein „Step-up“ (`nasportal_stepup`, 10 min) erzwingt bei Apps mit `mfa = always` den echten Code trotz Vertrauen.

## Zentrale Anmeldung (OIDC)

Das Portal ist OpenID-Connect-Anbieter (Authorization Code, PKCE S256, RS256-ID-Token). **Eine** Benutzerverwaltung, **ein** TOTP für alle Apps; Apps legen keine eigenen Konten an.

| Punkt | Festlegung |
|---|---|
| Wer | genau die portalfähigen Konten; je Client `allowed_groups`, `allowed_users` (leer = jeder Portalbenutzer) |
| Clients | im Konfigurationsabschnitt registriert, Geheimnis in `/etc/nasportal/oidc/<id>.secret` (≥ 16 Zeichen, `root:nasportal 0640`); öffentliche Clients (`public = true`) ohne Geheimnis, **PKCE Pflicht**, `token_endpoint_auth_method none` |
| Rücksprungadressen | exakter Vergleich; Muster nur, wo der Admin ausdrücklich `*` einträgt (`:*`, `*.`, `/*`); Loopback-HTTP ohne Port gilt für jeden Port (RFC 8252); `http` nur für Heimnetz-Namen; mit Warnung, wenn ein Muster exakt behandelt wird |
| Codes und Token | Code 60 s, einmalig mit Wiederverwendungs-Erkennung; Zugriffs- und ID-Token 1 h; **nur im RAM** (höchstens 5000 Codes, 20000 Token); plain-PKCE wird abgelehnt |
| Schlüssel | RSA 2048 in `server.state_dir/oidc-signing-key.pem` (0600, Eigentümer `nasportal`); öffentlich über `/oidc/jwks` |
| Zusätze | Nonce, `auth_time`, `at_hash`, `iss` in der Autorisierungsantwort (RFC 9207), `amr` (`pwd`, `otp`, `trusted_device`), Extra-Claims je Client (reservierte Namen verboten) |
| MFA je App | `mfa = never` (Vorgabe), `always`, `from_origins` (`lan`/`tunnel`/`internet`): fehlt dann der echte zweite Faktor, wird die Portalsitzung beendet und mit Step-up neu angemeldet; Benutzer ohne TOTP sehen die Einrichtungsseite |
| Zustimmung | keine Zustimmungsseite: alle Clients stehen vom Admin eingetragen |
| Rücksprung nach Login | `/login?target=…` nur auf demselben Hostnamen per https (`SafeTarget`), sonst keine Weiterleitung (kein Open Redirect) |

**Einschränkung:** Es können sich nur Portal-Administratoren an Apps anmelden; Konten ohne Adminrechte nicht (`oidcSession` prüft die Admingruppe). Ein Entwurf für Regeln je App und Benutzer steht in [App-Zugriff](../admin/app-access-policy.md).

### Anmeldung für nginx-Apps (`auth_request`)

`GET /api/auth/verify` antwortet für gültige Admin-Sitzungen mit **204** und `X-Remote-User`, `X-Remote-Groups`; sonst 401 (ohne Text), mit `?group=` bei Nichtmitgliedschaft 403. Fehlversuche zählen **nicht** als fehlgeschlagene Anmeldung. Nur wenn die Anfrage von **Loopback** kommt (nginx), kommt zusätzlich `X-Portal-Token`: **JWT HS256, 5 min**, `sub`, `groups`, `iss=nasportal`, `aud` = `dateimanager` oder `cockpit`; der Dateimanager prüft die Signatur statt einem Klartext-Header zu glauben. Für Cockpit entsteht `X-Basic-Auth` = base64(`user:token`), das PAM mit `nasportal pam-token` prüft (nur wenn das „Passwort“ ein gültiges JWT für genau diesen Benutzer ist). Schlüssel `/etc/nasportal/jwt-dateimanager.key` (64 Hex-Zeichen, `root:nasportal 0640`, vom Helfer beim Start angelegt). nginx muss `X-Real-IP $remote_addr` mitschicken, damit die Herkunftsregeln die echte Adresse sehen, und den Portal-Cookie **nicht** an die App weiterreichen.

## Herkunftsregeln

* **Klassen** (`internal/origin`): `tunnel` zuerst geprüft (10.213.218.0/30), dann `lan` (private Bereiche, Loopback, Link-local, ULA, globale IPv6-/64 der eigenen Schnittstellen; Docker-Brücken und Loopback zählen als `lan`, weil Apps das Portal von dort aufrufen), der Rest ist `internet`. Konfigurierbar über `[networks] lan/tunnel`.
* **Regel je Benutzer** (`/etc/nasportal/login-origins.json`, nur der Helfer schreibt; Schlüssel `users`, `allowed`, `exceptions`): erlaubte Klassen plus bis zu 32 feste Adressen/Netze als Ausnahmen. Neue Benutzer bekommen die Vorgabe **nur Heimnetz**. Benutzer ohne Eintrag dürfen von überall. Eine Regel, die nichts erlaubt, wird abgelehnt; mindestens ein aktiver Administrator muss aus dem Heimnetz anmelden können.
* **Wo geprüft wird:** beim Passwortschritt (vor jeder Auskunft, ob das Passwort stimmt), bei **jeder** Anfrage mit Sitzung und bei `auth/verify`. Eine Sitzung, deren Adresse nicht mehr erlaubt ist, endet („session ended“) und erzeugt `origin.session_ended`; abgelehnte Anmeldungen `origin.rejected` im Audit-Log.
* **Echte Client-Adresse:** die TCP-Adresse; nur wenn der Peer **Loopback** ist (nginx), zählt `X-Real-IP`, sonst der letzte Eintrag von `X-Forwarded-For`. Ein Browser kann das also nicht fälschen.
* **Notweg:** `sudo nasportal access-reset <user>` setzt die Regel auf „von überall“ (Audit).

## Gateway, nginx und nftables

### Firewall-Wächter (automatische Sperre)

Eigene nft-Tabelle `inet ananas_guard` (Kette `input`, Priorität −10, Sets `ban4`/`ban6` mit Ablaufzeit), **vorgabegemäß aus**. Ausnahmen stehen vor den Sperren: Loopback, Link-lokal, Heimnetz, Tunnelnetz, Adressen des Geräts, `[guard] never_ban`, und die Notfallzugänge (SSH-Rettungsport, Fern-Entsperren, WireGuard 51820/udp; diese Ports werden nie verworfen). Der Helfer prüft jede Adresse als `netip` (IPv4-gemappte werden entpackt, Netze müssen mindestens /24 bzw. /64 sein), nft läuft nur mit Argumentlisten. Aktivierung mit Rückfall-Timer (`systemd-run`), Notaus `nasportal guard off`. Quellen: Login-Sperren des Portals, optional SSH-Journal; Das Gateway-`auth_request` liefert kein Fehlversuch-Signal. Siehe [Firewall und automatische Sperre](../admin/firewall-guard.md).

### App-Gateway

Katalog-Apps liegen hinter nginx (HTTPS auf dem bisherigen Webport, App nur auf `127.0.0.1:<Port + 10000>`), **Vorgabe nur Heimnetz**; Tunnelnetz und Internet sind Schalter je Dienst. nginx liefert Rate-Limit (429) und Verbindungsgrenzen je Adresse, Größenlimit, Zeitlimit, WebSocket, Zugriffsprotokoll, `X-Content-Type-Options`, `Referrer-Policy`, Einbettung nur durch das Portal (`frame-ancestors`), **kein HSTS**, optional Portal-Anmeldung als Vorstufe (`auth_request`). Fehlerseiten sind statisch (Deutsch/Englisch). Änderungen: feste Vorlage, Dateiname `ananas-gw-<id>.conf` nur aus geprüfter Kennung, Zertifikat muss gültig sein (sonst bleibt der direkte Port, nie ein kaputter Server-Block), `nginx -t` vor dem Reload, bei Fehler Rücknahme. VMs an `br0` bleiben im LAN direkt erreichbar; der direkte Weg lässt sich zusätzlich per nft-Regel sperren (beschrieben in [App-Gateway](../admin/gateway.md), nicht automatisch eingerichtet).

### Tunnel-Firewall (nftables)

* **Feste Regeln** (nft-Tabelle bzw. Kette je Gerät): Von der Gegenstelle zum Hauptgerät nur SSH/SFTP (Sicherungskonto im Käfig, nur Schlüssel, nur `/kopia`) und die APT-Quelle Port 8099 (nur Lesen); alle anderen Konten haben aus dem Tunnel kein Anmeldeverfahren. Vom Hauptgerät zur Gegenstelle: SSH und Portal 5001; Samba und alles andere zu. Keine Weiterleitung ins LAN.
* **Stufen** (Portal, Assistent „Sicherungspartner“): `backup_only` (Vorgabe, Kette `zugang` leer), `portal_and_apps` (zusätzlich Portal-Port und `app_ports`), `all` (alles außer `blocked_ports`; Weiterleitung ins LAN bleibt zu). Das Portal schreibt `/etc/ananas/tunnel-zugang.nft` (leert und füllt nur die Kette `zugang`), geladen beim Start durch `ananas-tunnel-zugang.service`.
* **Änderungsprotokoll:** `nft -c -f` (Prüfung) → Rückfall-Timer (`systemd-run`, `nasportal tunnel-rollback`) → `nft -f` → Bestätigung innerhalb `confirm_seconds` (90 s) **von der betroffenen Seite aus**, sonst automatische Rücknahme; auch beim Start des Helfers, wenn die Frist während eines Neustarts verstrich.
* **Wirkung:** Wird die Gegenstelle übernommen, erreicht der Angreifer bei `backup_only` nur das verschlüsselte Kopia-Repository der Gegenrichtung, nicht deren Daten oder LAN. Bei höheren Stufen mehr; das Portal warnt davor.
* **Router:** Dauerhaft nur UDP 51820 (WireGuard). Tunnelschlüssel `/etc/wireguard/wg-*.key` (0640 `root:systemd-network`).

## Der Helfer-Socket und die Rechte

* **Zugang:** `/run/nasportal/helper.sock`, Modus 0660, Gruppe `nasportal` (`RuntimeDirectory=nasportal`, Modus 0755). Beim Verbindungsaufbau liest der Helfer per `SO_PEERCRED` Benutzer und Gruppe der Gegenstelle: **zugelassen** sind root, oder UID/GID des Web-Benutzers `nasportal` (Hauptgruppe + UID; Mitglieder der Gruppe über `sg` kommen nicht hinein). Alle anderen bekommen `denied`. **Niemand sonst gehört in die Gruppe `nasportal`:** wer den Helfer erreicht, kann alle Verwaltungsaktionen auslösen.
* **Whitelist:** Jede Operation ist fest verdrahtet (`dispatch`/`adminOps` in `internal/priv`); Unbekanntes wird abgelehnt. Argumente werden einzeln geprüft (Namen per Regex, Pfade ohne `..` und Symlinks, nur eigene Konfigurationswerte für Tabellen, Ketten, Dateien). Keine Shell, feste Umgebung, Argumentlisten mit `--`.
* **Begrenzungen:** Anfrage ≤ 64 KiB, Verbindung 90 s, Operation 85 s; ein Befehl je Verbindung (Ausnahmen: serielle VM-Konsole, Dateimanager-Strom).
* **Änderungen mit Netz und doppeltem Boden:** Sicherung → Änderung → Prüfung (`testparm`, `apt-config`, `nft -c`, `nginx -t`, `systemctl is-active`) → bei Fehler Rücknahme; Netzwerk- und Tunnelwechsel zusätzlich mit Bestätigungsfrist und einmaligem Token (192 Bit).
* **Protokoll:** `/var/log/nasportal/audit.log` (JSON-Zeilen, Akteur und IP aus dem Web-Dienst): Passwörter, Token, Codes und Geheimnisse werden auch verschachtelt entfernt. Die Aktionen heißen z. B. `tunnel.apply`, `origin.set`, `device.removed`, `catalog.install`, `file.delete`, `backup.pause`; ältere Einträge mit deutschen Aktionsnamen (`tunnel.anwenden`, `herkunft.setzen` …) zeigt die Anzeige weiterhin an, die Log-Datei wird nie umgeschrieben.
* **Dateimanager:** Der Helfer startet je Vorgang einen Kindprozess `nasportal file` **als der angemeldete Benutzer** (UID/GID, `CAP_SETUID/SETGID` nötig; deshalb steht in der Unit kein `User=root` zusammen mit `NoNewPrivileges`). So gelten Dateirechte und ACLs des Benutzers.
* **Trennung der Zustandsordner:** `helper.state_dir` (root 0700) muss getrennt von `server.state_dir` (Web-Benutzer) liegen; der Helfer liest nichts aus dem Ordner des Web-Benutzers, Zustandsdateien nur als reguläre root-Dateien mit enger Modusprüfung.

## Geheimnisse und wo sie liegen

!!! danger "Inhalte nie in die Doku, nie in Chat, nie in Git"
    Diese Tabelle nennt **Orte auf dem Gerät**, keine Werte. Kopien von Schlüsseln und Passwörtern gehören in den Passwortmanager des Betreibers und ins verschlüsselte [Notfallpaket](components.md#notfallpaket), nicht in ein Repository.

| Geheimnis | Ort | Rechte / Hinweis |
|---|---|---|
| Benutzerpasswort-Hashes | `/etc/shadow` | root; Samba-Hashes in `smbpasswd`/`passdb` |
| TOTP-Geheimnisse und Wiederherstellungscodes | `/etc/nasportal/totp/<user>.json` | root 0600 in 0700 |
| Passkeys (nur öffentliche Schlüssel) | `/etc/nasportal/totp/passkeys/<user>.json` | root 0600 in 0700 |
| Sitzungs-Prüfsummen, Gerätevertrauen | `/var/lib/nasportal/sessions.json`, `trusted-devices.json` | 0600, Eigentümer `nasportal`, nur Hashes |
| OIDC-Signierschlüssel | `/var/lib/nasportal/oidc-signing-key.pem` | 0600, `nasportal` |
| OIDC-Client-Geheimnisse | `/etc/nasportal/oidc/<id>.secret` | `root:nasportal 0640` (Ordner 0750); Kopie in den jeweiligen Apps |
| JWT-Schlüssel (Dateimanager, Cockpit) | `/etc/nasportal/jwt-dateimanager.key` | `root:nasportal 0640` |
| Kopia-Repository-Passwörter | Sender `/etc/kopia/<job>/passwort`; Kopie im **Notfallpaket** | ohne sie ist die Sicherung wertlos; zusätzlich offline aufheben |
| SSH-Schlüssel der Sicherungskonten | Empfänger `/etc/ssh/sicherung/<konto>.keys` (nur öffentliche Teile, `restrict …`); privat auf dem Sender | |
| WireGuard-Schlüssel | `/etc/wireguard/wg-*.key` | nur auf dem Gerät, 0640 `root:systemd-network` |
| LUKS-Schlüssel und Wiederherstellungs-Passwort | Schlüsseldatei `/etc/luks-keys/daten.key` auf der verschlüsselten Systempartition; Wiederherstellungs-Passwort im **Notfallpaket** | Entsperren normal per TPM (PCR 7) |
| Pulse-Zugang | `/etc/nasmelder/smtp-passwort`, `ntfy-token` | 0600, sonst lehnt Pulse ab |
| APT-Signierschlüssel (Betreiber der Paketquelle) | privat nur auf dem Build-Rechner | ed25519; öffentlicher Schlüssel im Paket der Paketquelle |
| Let's-Encrypt-Konto und Schlüssel | `/etc/letsencrypt/` | certbot |

Chronik-Tokens (Fremd-Apps) legt `ananas-chronik token new` an, gespeichert werden nur Hashes; das Token wird einmal angezeigt.

## Bedrohungsmodell

**Schutzgüter:** Nutzdaten (Fotos, Dokumente, Daten der Apps und VMs), die Sicherungen und ihre Schlüssel, die Administrationsrechte (root auf beiden Geräten), die Verfügbarkeit der zwei Geräte.

| Angreifer / Lage | Was er kann | Maßnahmen | Restrisiko |
|---|---|---|---|
| Fremder im Internet | nur UDP 51820 erreichen | WireGuard (nur der eingetragene Peer antwortet), kein anderer Port dauerhaft offen; Portal und Apps nicht erreichbar | zeitweilig offene Freigaben (z. B. TCP 80 für Let's Encrypt); der Router-Zugang ist nicht Teil dieses Systems |
| Gerät im Heimnetz (infiziert, Gast) | Portal, SMB, SSH, Apps im LAN erreichen | Anmeldung nur Admins, Ratenbegrenzung, TOTP, Herkunftsregel „nur Heimnetz“ hilft hier nicht; Apps nur über das Gateway auf `127.0.0.1`; keine Fernzugriffsdienste ohne Anmeldung | Heimnetz gilt als vertrauenswürdig: SMB und Samba-Passwörter bleiben das Standard-Risiko; kein SMB1 mehr; eine Firewall für SMB/NTP/SSH auf Heimnetz-Präfixe gibt es nicht |
| Gestohlenes Passwort | Anmelden als Admin | TOTP oder Passkeys (Pflicht für `administrators` möglich), Gerätevertrauen nur nach Code, Sperre, Audit, Mail bei Fehlversuchen (Pulse `logins`) | TOTP ist **nicht** erzwungen, solange `totp_required_groups` leer ist (Vorgabe) |
| Übernommene Gegenstelle (anderer Standort) | Tunnel nutzen, Daten des Partners lesen/löschen | Tunnelstufe `backup_only`; Käfig auf `/kopia`; Kopia-Verschlüsselung auf dem Sender (Repository für den Empfänger unlesbar); btrbk-Snapshots auf Zielen mit Btrfs | Ein Ziel mit ext4 hat **keine Snapshots** des empfangenen Repositories: eine übernommene Gegenstelle könnte es löschen |
| Kompromittierter Web-Dienst | Aufrufe an den Helfer | Web-Dienst ohne Rechte, Unit gehärtet; Helfer nur Whitelist, Parameterprüfung, Audit; TOTP-Prüfung und -Sperre im Helfer | Alle Whitelist-Operationen sind für den Web-Dienst ausführbar; ein Fehler in einer Operation wäre ein Weg zu root  |
| Kompromittierter Container oder Katalog-App | Angriff auf den Host über Docker-Netz | Gateway: App nur auf `127.0.0.1`; Vorlagen ohne `privileged`, Host-Netz, Docker-Socket; feste Image-Tags; `ananas-appupdate` mit Rückfall | `/volume1/docker` ist ein einziges Subvolume; Docker-Apps laufen als root im Container, soweit die App es verlangt |
| Diebstahl der DS218+ | an die SSD kommen | LUKS2; Entsperren per TPM (PCR 7) | PCR 7 schützt die ausgebaute SSD, **nicht das ganze Gerät**; mit Secure Boot aus bootet das Gerät auch im fremden Netz selbst |
| Diebstahl eines Geräts ohne Plattenverschlüsselung | an die Daten kommen | keine (Verschlüsselung ist nur auf dem Gerät mit LUKS eingerichtet) | Daten im Ruhezustand unverschlüsselt |
| Angreifer mit Zugriff auf `/volume1` (SMB-Benutzer) | Geheimnisse in App-Ordnern lesen | App-Ordner root 0750 bei Neuinstallation | Rechte bestehender Ordner unter `/volume1/docker` prüfen |
| Fehlbedienung / Fehler beim Update | Dienst oder Gerät unbenutzbar | Rückfall-Timer bei Netzwerk-/Tunneländerungen, Selbst-Update mit A/B-Kernel und Wiederherstellungspunkt, `ananas-appupdate` mit Rückfall, Vorab-Snapshots, Rettungswege | |

**Nicht Teil des Modells:** Ein Angreifer mit root auf dem Gerät; Angriffe auf Router oder DNS-Anbieter sowie auf den Ablageort des Notfallpakets (dort liegt nur das verschlüsselte Paket); Seitenkanäle auf dem Celeron.

## Bekannte Grenzen

* `totp_required_groups` ist in der Vorgabe leer: TOTP ist nur erzwungen, wenn der Betreiber die Gruppen einträgt.
* Eine Firewall für Dienste im Heimnetz (SMB/NTP/SSH auf Heimnetz-Präfixe) gibt es nicht.
* Plattenverschlüsselung ist nur auf dem Gerät mit LUKS eingerichtet; Sicherungsziele mit ext4 haben keine Snapshots.
