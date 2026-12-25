# API-Referenz: Routen

Diese Seite listet **alle Routen** des Web-Dienstes `nasportal`. Sie ist aus dem Quelltext erzeugt;
Beispiele für Anfragen und Antworten stehen in der [API-Beschreibung](../api.md).

!!! note "Feldnamen"
    Antworten haben immer die englischen Feldnamen.

## Gemeinsame Regeln

| Thema | Regel |
|---|---|
| Format | JSON (`application/json; charset=utf-8`); Anfragekörper höchstens 64 KiB (`maxBody`), unbekannte Felder werden abgelehnt (`DisallowUnknownFields`) |
| Fehler | `{"error": "<Text>", "code": "<Kennung>"}`; Kennungen: `invalid` (400), `unauthenticated` (401), `denied`/`csrf` (403), `notfound` (404), `busy`/`conflict` (409), `unavailable` (503), sonst 500; unbekannter `/api/…`-Pfad: 404 `notfound` |
| Sitzung | Cookie `nasportal_sid` (mit TLS `__Host-nasportal_sid`), `HttpOnly`, `SameSite=Lax`. **Nur Mitglieder von `[auth] admin_groups` können eine Sitzung bekommen**; „Sitzung“ in der Spalte *Zugriff* heißt also immer: angemeldeter Administrator |
| Schreibzugriffe | alles außer `GET`/`HEAD` verlangt `X-CSRF-Token` (aus `GET /api/session`) und prüft Herkunft (`Origin` gleicher Host; `Sec-Fetch-Site` mit `cross-site` oder `same-site` wird abgelehnt) |
| Aktivität | `X-User-Activity: 1` verlängert bei `GET` die Leerlaufzeit; reine Hintergrundabfragen tun es nicht |
| Prüfung je Anfrage | Konto noch gültig (nicht gesperrt/gelöscht/aus der Admingruppe)? Herkunftsregel des Benutzers erfüllt? Sonst 401 „session ended“ |
| `SetupOnly` | Eine Sitzung, die erst TOTP einrichten muss (Pflichtgruppe), darf nur `/api/session`, `/api/logout`, `/api/account/totp`, `…/start`, `…/confirm` sowie `/api/account/passkeys` und `…/register/start`, `…/register/finish` aufrufen (sonst 403 `totp_setup_required`) |
| Cache | alle `/api/…`-Antworten mit `Cache-Control: no-store` |
| Aktionen mit Rückgabe `ref` | lange Vorgänge laufen als Job; die Antwort nennt die Job-Kennung, Ausgabe über `GET /api/jobs/{id}` bzw. `…/events` |

**Zugriffsklassen:** *öffentlich* = ohne Sitzung; *Sitzung* = gültige Sitzung (Administrator), bei Schreibzugriffen mit CSRF;
*Sitzung + Admin-Prüfung* = zusätzlich prüft der Handler die Admin-Gruppe noch einmal (Verteidigung in der Tiefe, heute wegen der Anmelderegel immer erfüllt).

## Routen


### Anmeldung und Sitzung

| Methode | Pfad | Zweck | Zugriff |
|---|---|---|---|
| GET | `/api/account/devices` | vertraute Geräte des eigenen Kontos | Sitzung |
| POST | `/api/account/devices/remove-all` | alle vertrauten Geräte entfernen | Sitzung |
| POST | `/api/account/devices/{id}/remove` | ein vertrautes Gerät entfernen | Sitzung |
| POST | `/api/account/sessions/end` | alle anderen Sitzungen des Benutzers beenden | Sitzung |
| GET | `/api/account/totp` | TOTP-Status des eigenen Kontos | Sitzung |
| POST | `/api/account/totp/confirm` | Einrichtung mit einem Code bestätigen | Sitzung |
| POST | `/api/account/totp/disable` | TOTP abschalten (Passwort und Code nötig; bei Pflichtgruppe gesperrt) | Sitzung |
| POST | `/api/account/totp/start` | TOTP-Einrichtung beginnen (otpauth-Link, Wiederherstellungscodes) | Sitzung |
| GET | `/api/account/passkeys` | Passkeys des eigenen Kontos (`enabled`, `passkeys[]`, `max`, `password_required`, `required`) | Sitzung |
| POST | `/api/account/passkeys/register/start` | Optionen für `navigator.credentials.create()` (Challenge 3 min, Attestation `none`; `password`, außer die Anmeldung ist < 5 min alt, sonst 403 `password_required`) | Sitzung (auch `SetupOnly`) |
| POST | `/api/account/passkeys/register/finish` | neuen Passkey prüfen und speichern (`client_data_json`, `attestation_object`, `transports`, `name`); 400 `bad_passkey` | Sitzung (auch `SetupOnly`) |
| POST | `/api/account/passkeys/{id}/remove` | Passkey löschen (`password`, außer die Anmeldung ist < 5 min alt); beendet andere Sitzungen | Sitzung |
| POST | `/api/account/passkeys/{id}/rename` | Passkey umbenennen (`name`) | Sitzung |
| GET | `/api/auth/target` | prüft einen `?target=` der Anmeldeseite (nur https, gleicher Hostname, kein Open Redirect) und liefert `redirect` | Sitzung |
| GET | `/api/auth/verify` | Prüfung für nginx `auth_request`: setzt `X-Remote-User`, `X-Remote-Groups`, bei Loopback-Aufrufern `X-Portal-Token` (JWT, 5 min) und `X-Basic-Auth` (nur `aud=cockpit`); `?group=` verlangt Gruppe, `?aud=dateimanager` oder `?aud=cockpit` | Sitzungscookie (für nginx `auth_request`; 204/401/403) |
| POST | `/api/login` | Passwortschritt der Anmeldung (`username`, `password`, `remember`, `target`); antwortet mit Sitzung oder mit Ticket für den TOTP-Schritt. Standard users (`[oidc] allow_standard_users`) get only an app session (`app_only: true`, own cookie, no CSRF token) and only when `target` is the `/oidc/authorize` URL of an app that names them; every other case answers 401 `bad_credentials` like a wrong password. Every portal route refuses an app session with 403 `app_session_only` | öffentlich (gleiche Herkunft, Ratenbegrenzung) |
| POST | `/api/login/passkey/finish` | Passkey-Antwort prüfen (`id`, `client_data_json`, `authenticator_data`, `signature`, `user_handle`; dazu `ticket`, `target`, `remember`). Mit Ticket: zweiter Faktor; ohne: Anmeldung ohne Passwort, nur mit Benutzerprüfung (sonst 401 `passkey_needs_uv`). 401 `bad_passkey`; 404 `passkeys_off` | öffentlich (gleiche Herkunft, Ratenbegrenzung) |
| POST | `/api/login/passkey/start` | Optionen für `navigator.credentials.get()` (`username` oder `ticket`, beides optional; ohne = auffindbare Passkeys) | öffentlich (gleiche Herkunft, Ratenbegrenzung) |
| POST | `/api/login/totp` | zweiter Schritt: TOTP- oder Wiederherstellungscode gegen das Ticket | Ticket aus dem Passwortschritt |
| POST | `/api/logout` | Sitzung beenden | Sitzung |
| GET | `/manifest.webmanifest` | Web App Manifest (Name = `[ui] title` oder „AnaNAS“, Icons, `start_url /`), `application/manifest+json`, `no-cache`; `/sw.js` und `/offline.html` ebenfalls `no-cache`, `/icons/*` einen Tag | öffentlich |
| GET | `/api/meta` | Produktname, Version, Titel, Theme, Sprache, Mock-Kennzeichen, Tage für „Gerät merken“ und „Angemeldet bleiben“, `passkeys_enabled`/`passkeys` (an dieser Adresse nutzbar)/`passkey_rp` (für die Anmeldeseite) | öffentlich |
| GET | `/api/session` | Benutzer, Gruppen, Ablauf, CSRF-Token, ob nur die TOTP-Einrichtung erlaubt ist (`SetupOnly`) | Sitzung |

### Zentrale Anmeldung (OIDC)

| Methode | Pfad | Zweck | Zugriff |
|---|---|---|---|
| GET | `/.well-known/openid-configuration` | OIDC-Discovery (nur wenn `[oidc] issuer` gesetzt ist) | öffentlich |
| GET | `/oidc/authorize` | Autorisierungsendpunkt (Code-Flow, PKCE S256); Anmeldung über `/login?target=` | Sitzungscookie, sonst Weiterleitung zur Anmeldung |
| POST | `/oidc/authorize` | wie GET (Formular-Variante) | Sitzungscookie, sonst Weiterleitung zur Anmeldung |
| GET | `/oidc/jwks` | öffentlicher RS256-Schlüssel (JWKS) | öffentlich |
| GET | `/oidc/logout` | Abmeldung (RP-initiated, `post_logout_redirect_uris`) | öffentlich |
| POST | `/oidc/logout` | wie GET | öffentlich |
| POST | `/oidc/token` | Code gegen ID-Token und Zugriffstoken tauschen (1 h) | Client (Geheimnis oder PKCE) |
| GET | `/oidc/userinfo` | Benutzerangaben (Name, E-Mail, Gruppen, Extra-Claims) | Bearer-Zugriffstoken |
| POST | `/oidc/userinfo` | wie GET | Bearer-Zugriffstoken |

### Mandanten

Nur mit `[tenants] enabled = true` (sonst 404). Ein Mandanten-Nutzer, ein Mandanten-Admin und ein Sysadmin, der einen Mandanten betreten hat, dürfen **nur** die Routen dieses Abschnitts (und `GET /api/session`, `POST /api/logout`, `GET`/`PUT /api/desktop`, die eigenen `/api/account/totp…` und `POST /api/account/sessions/end`) aufrufen; jede andere Route antwortet 403. `GET /api/session` enthält bei eingeschalteten Mandanten das Objekt `scope` (`kind` `system` oder `tenant`, `tenant`, `role`, `permissions`, `sysadmin`, `acting`, `acting_as`).

| Methode | Pfad | Zweck | Zugriff |
|---|---|---|---|
| GET | `/api/tenants` | alle Mandanten mit Nutzern, Grenzen, Status | Sysadmin (Geräteebene) |
| POST | `/api/tenants` | Mandant anlegen: `id`, `name`, `limits`, optional `admin` {`name`, `full_name`, `password`} | Sysadmin |
| GET | `/api/tenants/{id}` | ein Mandant | Sysadmin |
| PATCH | `/api/tenants/{id}` | `name`, `limits`, `disabled` ändern | Sysadmin |
| DELETE | `/api/tenants/{id}?confirm={id}` | Mandant löschen (nur ohne Nutzer, Ordner bleibt) | Sysadmin |
| POST | `/api/tenants/{id}/enter` | Mandant betreten (Sitzungszustand `acting_tenant`, protokolliert) | Sysadmin |
| POST | `/api/tenant/leave` | Mandant verlassen | Sysadmin im Mandanten |
| GET | `/api/tenant` | eigener Mandant, Rolle, Rechte, Ordner | Mandanten-Mitglied |
| GET | `/api/tenant/users` | Nutzer des eigenen Mandanten, Grenzen | Mandanten-Admin (Recht `users`) |
| POST | `/api/tenant/users` | Nutzer anlegen: `name` (ohne Präfix), `full_name`, `password`, `role` (`admin`/`user`), `permissions` | Mandanten-Admin |
| PATCH | `/api/tenant/users/{name}` | `full_name`, `role`, `permissions`, `disabled` ändern | Mandanten-Admin |
| DELETE | `/api/tenant/users/{name}?confirm={name}&delete_home=1` | Nutzer löschen | Mandanten-Admin |
| POST | `/api/tenant/users/{name}/password` | Passwort setzen (beendet die Sitzungen des Nutzers) | Mandanten-Admin |
| POST | `/api/tenant/password` | eigenes Passwort ändern: `current`, `password` | Mandanten-Mitglied |
| POST | `/api/tenant/users/{name}/second-factor/reset` | remove the second factor (code secret, passkeys) of a user of the own tenant; ends the user's sessions; not for the own account | Mandanten-Admin |
| GET | `/api/tenant/usage` | storage of the own tenant: `quota` {`disk_gb`, `used`, `used_known`, `limit`, `percent`, `state`, `reason`, `enforced`, `mismatch`} | Mandanten-Mitglied |
| GET | `/api/tenant/activity` | activity view from the change log: `entries` (newest first), `users`, `kinds`; query `user`, `kind`, `from`, `to` (YYYY-MM-DD), `limit`; the sysadmin may add `tenant` | Mandanten-Admin, Sysadmin |
| GET | `/api/tenant/apps` | apps allowed for tenants (`tenant_ok` templates) with `limits`, `install_available: false` | Mandanten-Admin (Recht `apps`) |
| GET | `/api/tenants/quotas` | plan and state of the disk limits: `available`, `mount`, `enabled`, `rescan`, `enable_command`, `disable_command`, `tenants[]` with `quota` | Sysadmin (Geräteebene) |
| POST | `/api/tenants/quotas/enable` | `{confirm: true}`: switch btrfs quotas on for the volume of the tenant folders and apply the stored limits; 400 without `confirm` | Sysadmin (Geräteebene) |
| POST | `/api/tenants/quotas/sync` | apply the stored disk limits of all tenants | Sysadmin (Geräteebene) |
| POST | `/api/tenants/quotas/disable` | `{confirm: true}`: switch the quotas off again (drops all limits of the file system) | Sysadmin (Geräteebene) |
| GET/POST | `/api/explorer/…` | the file explorer; for a tenant account it has the single root `mine` (the tenant folder) | Mandanten-Mitglied (Recht `files`) |

Fehler: `denied` (403), `invalid` (400), `notfound` (404), `conflict` (409: Name vergeben, Nutzergrenze erreicht, Mandant hat noch Nutzer). Der Mandant kommt nie aus dem Pfad oder Body der Nutzer-Routen, sondern aus der Sitzung.

### Websites (Hosting)

Nur mit `[hosting] enabled = true` und vorhandenem Docker (sonst 404 für alle Routen dieses Abschnitts; `GET /api/meta` enthält dann `capabilities.hosting = false`). Mandanten-Nutzer brauchen das Recht `hosting`, Mandanten-Admins haben es immer, ein Sysadmin sieht auf der Geräteebene alle Websites, nach dem Betreten eines Mandanten nur dessen. Die Routen stehen auf der Erlaubnisliste der Mandanten; der Mandant kommt **nie** aus Pfad oder Body (nur der Sysadmin auf der Geräteebene darf bei `POST` ein `tenant` nennen), und der Root-Helfer prüft Mitgliedschaft, Recht und Mandant jeder Website noch einmal. Eine fremde Website antwortet wie eine, die es nicht gibt: 404. Änderungen laufen als Job und antworten mit `{ok, id, job, target}`.

| Methode | Pfad | Zweck | Zugriff |
|---|---|---|---|
| GET | `/api/hosting/runtimes` | Laufzeiten mit Versionen und Images, Vorlagen, Standard-Updatefenster | Recht `hosting` |
| GET | `/api/hosting/sites` | sichtbare Websites mit Zustand (`live`), Auslastung (`usage`), Platte, Domains und Zertifikat (`domain_info`), Updatestand (`update`), dazu Grenzen und Verbrauch des Mandanten (`use`) | Recht `hosting` |
| POST | `/api/hosting/sites` | anlegen: `id` (`[a-z][a-z0-9-]{1,31}`), `name`, `runtime` (`static`/`php`/`python`/`node`/`java`), `version`, `entry`, `domains[]`, `env{}`, `limits{ram_mb,cpus,disk_mb}`, `public`, `update_window`, `template` (`welcome`/`empty`), `tenant` (nur Sysadmin) | Recht `hosting` |
| GET | `/api/hosting/sites/{id}` | eine Website | Recht `hosting` |
| PATCH | `/api/hosting/sites/{id}` | ändern: `name`, `version`, `entry`, `domains`, `env`, `limits`, `public`, `update_window` (die Laufzeit selbst ändert sich nicht). Version, Einstieg, Umgebung und Grenzen starten eine neue Generation (Rolling Update), Name, Domains und Erreichbarkeit nur das Gateway | Recht `hosting` |
| DELETE | `/api/hosting/sites/{id}?confirm={id}&delete_data=1` | löschen; `confirm` muss die ID sein; die Dateien bleiben, außer mit `delete_data` | Recht `hosting` |
| POST | `/api/hosting/sites/{id}/{start\|stop\|restart\|update}` | Aktion; `update` zieht Images und ersetzt nur bei neueren (Body `{"force":true}` immer) | Recht `hosting` |
| GET | `/api/hosting/sites/{id}/logs?tail=` | letzte Zeilen der Container (`lines[]`, 1–2000, Standard 200) | Recht `hosting` |
| GET | `/api/hosting/sites/{id}/domains/{domain}/check` | Domain-Assistent, nur lesend: Befunde `findings[{code, level, args}]` (Stufen `ok`, `info`, `warn`, `error`), `ready`, `covered`, `expires`, `vhost`, `dns` (`ok`/`cname`/`mismatch`/`none`/`unknown`), `need_email`, `webroot`. `domain` muss in der Domain-Liste der Website stehen | Recht `hosting` |
| POST | `/api/hosting/sites/{id}/domains/{domain}/certificate` | Zertifikat per certbot (Webroot) anfordern, als Job: Body `{test, confirm, email}`. `test` = Probelauf gegen den Staging-Server (`--dry-run`, nichts wird ausgestellt); ohne `test` muss `confirm` die Domain sein, `email` nur wenn certbot keine Kontaktadresse kennt (wird nicht gespeichert). Läuft nur bei einer Prüfung ohne Blocker | Recht `hosting` |
| GET | `/api/hosting/sites/{id}/cron` | aufgezeichnete Läufe der Cron-Aufträge, neueste zuerst: `runs[{job, started, seconds, status, exit_code, trigger, output[], error, count}]` (je Auftrag die letzten 20, je Lauf die letzten 50 Zeilen) | Recht `hosting` |
| POST | `/api/hosting/sites/{id}/cron/{job}/run` | einen Cron-Auftrag jetzt ausführen (Job); die Liste selbst ändert `PATCH …/sites/{id}` mit `cron:[{id,schedule,command,enabled,timeout_seconds}]` (höchstens 20, Befehl ≤ 500 Zeichen, Zeitgrenze 5–3600 s) | Recht `hosting` |
| GET | `/api/hosting/sites/{id}/databases` | nur mit `[hosting] databases = true` (sonst 404): `engines[{id,name,image,state,ram_limit_mb,mem_mb,databases}]`, `databases[{name,full,engine,state,host,port,user,size_bytes,last_dump,revealable}]`, `env[]` (Namen der Variablen, nie Werte), `dumps[{name,size,time}]`, `dump_dir`. **Nie ein Passwort.** Die Liste `GET /api/hosting/sites` enthält im Kopf `databases{enabled,engines[]}` und `sftp{enabled,port,state,accounts}` | Recht `hosting` |
| POST | `/api/hosting/sites/{id}/databases` | Datenbank anlegen (Job): `{name, engine}`, `name` = `^[a-z][a-z0-9_]{0,30}$`, `engine` = `mariadb` oder `postgres`. Name und Benutzer: `<site>_<name>` | Recht `hosting` |
| DELETE | `/api/hosting/sites/{id}/databases/{name}?confirm={site}_{name}&dump=1` | Datenbank und Benutzer löschen (Job); `confirm` muss der volle Name sein; `dump=1` schreibt vorher einen Dump | Recht `hosting` |
| POST | `/api/hosting/sites/{id}/databases/{name}/password` | neues Passwort setzen (Job); die Website wird neu ausgerollt | Recht `hosting` |
| POST | `/api/hosting/sites/{id}/databases/{name}/dump` | Dump nach `<site>/data/dumps/` schreiben (Job), die neuesten 10 bleiben | Recht `hosting` |
| POST | `/api/hosting/sites/{id}/databases/{name}/reveal` | das Passwort **einmal** nach Anlegen/Neusetzen: `{name,engine,host,port,database,user,password}` (`Cache-Control: no-store`); danach 404. Im Audit-Protokoll als `hosting.db_reveal` ohne Antwort | Recht `hosting` |
| GET | `/api/hosting/sites/{id}/sftp` | nur mit `[hosting] sftp = true` (sonst 404): `port`, `passwords`, `state`, `host_key` (Fingerabdruck), `accounts[{label,login,keys[{key,type,bits,fingerprint,comment}],password,created}]`, `exposure{state: unknown\|forwarded\|not_forwarded\|other_device,external,target}` (nur gelesen aus den Portfreigaben des Routers), `folders[]` | Recht `hosting` |
| GET | `/api/hosting/sites/{id}/sftp/log` | die letzten 50 Anmeldungen der Konten der Website: `entries[{time,result: accepted\|failed\|unknown_user,account,ip,method,fingerprint}]` | Recht `hosting` |
| POST | `/api/hosting/sites/{id}/sftp/accounts` | Konto anlegen (Job): `{account, keys[], password?}`; `account` = `^[a-z][a-z0-9-]{0,23}$`, Login `<site>.<account>`; Schlüssel `ssh-ed25519` oder `ssh-rsa` ≥ 3072 Bit, einzeilig, ohne Optionen; `password` nur mit `sftp_passwords = true` (mindestens 12 Zeichen, im Audit-Protokoll geschwärzt) | Recht `hosting` |
| PUT | `/api/hosting/sites/{id}/sftp/accounts/{account}` | Schlüssel ersetzen (`keys`), Passwort setzen (`password`) oder entfernen (`clear_password`) (Job) | Recht `hosting` |
| DELETE | `/api/hosting/sites/{id}/sftp/accounts/{account}` | Konto löschen (Job); der Container verschwindet mit dem letzten Konto | Recht `hosting` |
| GET | `/api/hosting/sites/{id}/stats` | frische Messung: `cpu_percent`, `mem_mb`, `mem_limit_mb`, `net_rx`, `net_tx`, `pids` | Recht `hosting` |

Fehler: `denied` (403: kein Recht), `invalid` (400: ungültige ID, Domain, Variable, Grenze, Fenster; Grenzen des Mandanten erreicht), `notfound` (404), `conflict` (409: ID oder Domain vergeben), `busy` (409: Website wird gerade geändert).

### Benutzer, Herkunft, Tunnelzugang

| Methode | Pfad | Zweck | Zugriff |
|---|---|---|---|
| GET | `/api/accounts` | Benutzer und Gruppen (Linux + Samba), Schutzregeln, Gruppen, Mindestlänge | Sitzung |
| POST | `/api/accounts/groups` | Gruppe anlegen | Sitzung |
| POST | `/api/accounts/groups/{name}/delete` | Gruppe löschen | Sitzung |
| POST | `/api/accounts/origin-default` | Vorgabe der Anmeldeherkunft für neue Benutzer setzen | Sitzung + Admin-Prüfung |
| POST | `/api/accounts/users` | Benutzer anlegen (Linux, Samba, Home mit ACL) | Sitzung |
| GET | `/api/accounts/users/{name}/devices` | vertraute Geräte eines Benutzers (Benutzerverwaltung) | Sitzung |
| POST | `/api/accounts/users/{name}/devices/remove-all` | alle vertrauten Geräte eines Benutzers entfernen | Sitzung |
| POST | `/api/accounts/users/{name}/devices/{id}/remove` | vertrautes Gerät eines Benutzers entfernen | Sitzung |
| POST | `/api/accounts/users/{name}/origin` | Anmeldeherkunft eines Benutzers setzen (`lan`, `tunnel`, `internet`, feste Adressen) | Sitzung + Admin-Prüfung |
| POST | `/api/accounts/users/{name}/{action}` | Aktion `password`, `lock`, `groups`, `ssh` oder `delete` | Sitzung |
| GET | `/api/origin` | Herkunftsklasse der eigenen Anfrage, Netze, Regeln aller Benutzer | Sitzung + Admin-Prüfung |
| GET | `/api/tunnel-access` | Stufe des Tunnelzugangs (`backup_only`, `portal_and_apps`, `all`), Regeln, ausstehende Änderung | Sitzung + Admin-Prüfung |
| POST | `/api/tunnel-access/apply` | Stufe anwenden; Rückfall-Timer läuft bis zur Bestätigung | Sitzung + Admin-Prüfung |
| POST | `/api/tunnel-access/confirm` | Änderung bestätigen | Sitzung + Admin-Prüfung |
| POST | `/api/tunnel-access/prepare` | ältere Firewall vorbereiten (leere Kette `zugang` + `jump`) | Sitzung + Admin-Prüfung |
| POST | `/api/tunnel-access/preview` | Regeln einer Stufe ansehen (nichts ändert sich) | Sitzung + Admin-Prüfung |
| POST | `/api/tunnel-access/revert` | Änderung zurücknehmen | Sitzung + Admin-Prüfung |

### System, Hardware, Speicher

| Methode | Pfad | Zweck | Zugriff |
|---|---|---|---|
| GET | `/api/events` | ohne `range`: Server-Sent Events: `sample` (alle 2 s), `hardware` (bei Änderung), `logout`; höchstens 16 Verbindungen (mit `?range=24h\|7d` Alias der Zeitleiste) | Sitzung |
| GET | `/api/hardware` | Hardwarezustand der DS218+ (LEDs, Temperaturen, Lüfter) aus `state.json` | Sitzung |
| POST | `/api/hardware` | Hardwarebefehl (Lüfter, LED-Test, Piepen) an `ds218plus-hw` über die Befehlsdatei; 409 wenn noch ein Befehl wartet | Sitzung |
| GET | `/api/ups` | USV-Zustand aus NUT (nur lesen): `enabled` (`false` = `[ups]` aus), `available`, `state` (`status` OL/OB/LB, `charge` %, `runtime` s, `load` %, `voltage` V, `model`), `on_battery`, `low_battery`, `shutdown_recommended`, `shutdown_order`; gleiche Felder in `/run/ananas/ups.json` ([USV](../admin/ups.md)) | Sitzung |
| GET | `/api/history` | Ressourcenverlauf (1-Minuten-Mittel 48 h, 15-Minuten-Mittel 30 Tage) | Sitzung |
| GET | `/api/logs` | Journal-Units, die das Portal anzeigen darf | Sitzung |
| GET | `/api/logs/{unit}` | Journalzeilen einer Unit (`lines`, Stufe, Textfilter) | Sitzung |
| GET | `/api/logs/sources` | Log centre ([Logs](../admin/logs.md)): selectable sources `{admin, sources[]}` (`id`, `group` system/kernel/container/site/auth/audit, `label`, `site`, `part`); ids are `unit:<name>`, `kernel`, `container:<name>`, `site:<id>:access\|error\|cron`, `auth`, `audit` | Administrator |
| GET | `/api/logs/query` | Entries of several sources, merged by time: `sources` (comma separated), `since`, `until` (unix ms), `level` (`error`, `warning`, `info`, `debug`), `q` (case-insensitive text), `limit` (default 500, at most 5000), `boot` (`""`, `0`, `-1`), `before` (page of older entries) or `after` (entries after a cursor, for following). Answers `{entries[] (t, src, p, ident, pid, msg, auth), older, last, warnings[]}`, oldest first, credentials masked; 400 for a source that is not allowed, 403 for a tenant scope | Administrator |
| GET | `/api/logs/export` | Same filter, streamed as `text/plain` (attachment), newest first, at most 20 MiB (a `# stopped` note ends a cut export) | Administrator |
| GET | `/api/logs/overview` | Errors and warnings of the last 24 h per service: `{since, errors, warnings, items[] (name, src, errors, warnings, last), capped}`, cached 60 s | Administrator |
| GET | `/api/logs/health` | Journal size and limits (`journal.conf`), `files[]` (ten largest below `/var/log`), `logrotate`, `docker` (log driver), `manage` (`[logs] manage`), `revert` | Administrator |
| POST | `/api/logs/settings/plan` | `{max_use_mib, retention_days, reset, restart}` (all optional): dry run of a change of the journald limits (`{title, confirm, steps[], warnings[], blockers[], ok}`). 503 while `[logs] manage = false` | Administrator |
| POST | `/api/logs/settings/apply` | `{request, confirm}`: applies as a job (`{job}`); `confirm` must equal the `confirm` of a fresh plan, else 400; audited. 503 while off | Administrator |
| POST | `/api/logs/settings/revert` | `{confirm}` (the `title` of `revert`): puts back the drop-in as it was; 404 when there is nothing to undo; audited | Administrator |
| POST | `/api/logs/vacuum/plan` | `{size_mib, days}`: how much `journalctl --vacuum-*` would free (`current`, `after`, `freed`, `files`, `ok`, `confirm`). 503 while off | Administrator |
| POST | `/api/logs/vacuum/apply` | `{request, confirm}`: runs the vacuum as a job (cannot be undone); audited | Administrator |
| GET | `/api/hosting/logs/sources`, `/query`, `/export` | The same three routes for tenant accounts: only the access and error logs, cron runs and containers of the account's own websites; every other source answers 403 | Recht `hosting` |
| GET | `/api/packages/changelog` | Changelog eines Pakets (`name`, `arch`, `from`, `to`) | Sitzung |
| GET | `/api/power-schedules` | Zeitpläne für Neustart/Ausschalten (systemd-Timer) | Sitzung |
| POST | `/api/power-schedules` | Zeitplan anlegen | Sitzung |
| POST | `/api/power-schedules/check` | Zeitplan prüfen (Vorschau) | Sitzung |
| POST | `/api/power-schedules/{id}/delete` | Zeitplan löschen | Sitzung |
| GET | `/api/processes` | Prozessliste (Task-Manager) | Sitzung |
| POST | `/api/processes/unit` | systemd-Unit eines Prozesses steuern | Sitzung + Admin-Prüfung |
| GET | `/api/processes/{pid}` | Einzelheiten zu einem Prozess | Sitzung |
| POST | `/api/processes/{pid}/nice` | Priorität ändern | Sitzung + Admin-Prüfung |
| POST | `/api/processes/{pid}/signal` | Signal senden | Sitzung + Admin-Prüfung |
| GET | `/api/services` | `systemctl show` der Units aus `[services] units` | Sitzung |
| GET | `/api/storage` | Laufwerke mit SMART, Dateisysteme, Btrfs-Details | Sitzung |
| GET | `/api/app-progress` | Fortschrittszähler laufender Apps: `apps[]` mit `app`, `name`, `time`, `error`, `counters[]` (`id`, `label`, `label_en`, `known`, `value`, bei Anteilen `of`, `total`, `percent`); nur Apps, deren Container läuft; leer bei `[app_progress] enabled = false` ([App-Katalog](../admin/catalog.md)) | Sitzung |
| GET | `/api/push/key` | `{enabled, public_key, admin}`; bei ausgeschaltetem Push nur `{enabled: false}` ([Handy-App](../admin/pwa.md)) | Sitzung |
| GET | `/api/push/subscriptions` | eigene Geräte: `devices[]` (`id`, `label`, `service`, `min_severity`, `created`, `last_ok`, `last_error`, `last_error_at`); nie Endpunkt oder Schlüssel; 409 bei ausgeschaltetem Push | Administrator |
| POST | `/api/push/subscribe` | `PushSubscription` des Browsers (`endpoint`, `keys.p256dh`, `keys.auth`, `expirationTime`) plus optional `min_severity` (`info`, `warn` Vorgabe, `critical`) und `label`; legt an oder aktualisiert; 400 bei Endpunkt ohne https oder mit lokaler Adresse, 409 beim Gerätelimit | Administrator |
| DELETE | `/api/push/subscriptions/{id}` | eigenes Gerät entfernen (`id` = erste 16 Hexziffern von SHA-256 des Endpunkts) | Administrator |
| DELETE | `/api/push/subscribe` | `{endpoint}`: eigenes Gerät entfernen | Administrator |
| POST | `/api/push/test` | `{id?}`: Testnachricht an ein eigenes Gerät oder alle; `results[]` (`id`, `ok`, `removed`, `error`); 429 bei zu schnellem Wiederholen, 409 ohne Gerät | Administrator |
| POST | `/api/push/hook` | Pulse-Webhook (`severity`, `title`, `host`, `check`; `text` wird verworfen): Nachricht an alle Geräte, deren Mindeststufe passt; Antwort `{sent, failed, removed}`; 401 ohne richtigen Bearer-Token, 404 bei ausgeschaltetem Push. Über HTTP nur von `127.0.0.1`/`::1` ohne Weiterleitung | Bearer-Token (`hook_token_file`) |
| GET | `/api/quotas` | Btrfs-Quoten: `mounts` (`enabled`, `rescan`), `targets` (je Freigabe/Home-Subvolume `id`, `used`, `limit`, `percent`, `warn_percent`, `state`, `reason`), `homes_total`/`homes_subvolume`; nur lesend ([Quoten](../admin/quotas.md)) | Sitzung |
| POST | `/api/quotas/enable` | `{mount, confirm: true}`: Quoten einschalten (startet einen Rescan); ohne `confirm` 400 | Administrator |
| POST | `/api/quotas/limit` | `{id, size, warn_percent}`: Limit einer Freigabe (`share:<Name>`) oder eines Home-Subvolumes (`home:<Benutzer>`); `size` z. B. `500 GB`, 1 GB bis 1 PB; 400 bei „kein Subvolume“, 409 bei ausgeschalteten Quoten | Administrator |
| POST | `/api/quotas/unlimit` | `{id}`: Limit entfernen | Administrator |
| POST | `/api/quotas/disable` | `{mount, confirm: true}`: Quoten wieder ausschalten (verwirft alle Limits des Dateisystems); ohne `confirm` 400 | Administrator |
| GET | `/api/power` | Energie-Kontrollzentrum ([Energie](../admin/power.md)): `enabled` (Änderungen erlaubt), `device`, `measurement` (`source` rapl/model, Watt von Package/Core/Uncore/DRAM, `cpu_percent`, `net_kbps`), `estimate` (`total_watts`, `parts[{id,watts,source}]`, `accuracy`, Kalibrierung), `consumers[]` (Schätzung je Container/VM/Dienst), `disks[]` (Zustand ohne Aufwecken), `cost`, `profile` (aktiv, Probe, Abweichung), `profiles[]`, `capabilities[]`, `sleep` (Prüfungen, `blockers[]`, letzter Versuch), `wol`, `peers[]`, `hints[]`, `pulse`; gleiche Inhalte in verkürzter Form in `/run/ananas/power.json` | Sitzung |
| POST | `/api/power/profile` | `{profile, trial}`: Profil anwenden (mit Probe nach `trial_minutes`); 404 unbekannt, 409 bei laufender Probe oder Fehler (alles schon Gesetzte wird zurückgestellt), 503 bei `[power] enabled = false` | Administrator |
| POST | `/api/power/profile/confirm`, `…/revert`, `…/reset` | Probe bestätigen / letztes Profil zurücknehmen / alle Einstellungen auf die Werte vor dem ersten Profil | Administrator |
| POST | `/api/power/calibrate` | `{watts}`: Summe auf einen Messwert eines Steckdosenmessgeräts abgleichen (1–500 W, höchstens 200 W Abstand); `0` entfernt den Abgleich | Administrator |
| POST | `/api/power/wol` | `{mode: "g"\|"d"}`: Wake-on-LAN dieses Geräts ein/aus (geht beim Neustart verloren) | Administrator |
| POST | `/api/power/wake` | `{peer}` (Eintrag aus `[[power.peers]]`) oder `{mac, broadcast}`: Magic Packet senden | Administrator |
| POST | `/api/power/sleep` | `{mode, wake_in_minutes \| wake, force, confirm: true}`: jetzt schlafen. Ohne `confirm` 400; vorher läuft der Trockenlauf, bei Verhinderung 409 mit den Gründen; sonst startet der Befehl getrennt und die Antwort kommt vor dem Schlafen | Administrator |
| POST | `/api/power/sleep-schedule` | `{mode, calendar, wake, label, confirm: true}`: Schlafplan anlegen (Systemd-Timer, Aktion `sleep`; erscheint in `/api/power-schedules`, Löschen dort); ohne `confirm` 400, 503 wenn Schlafen aus ist oder die Hardware keinen Weckalarm hat | Administrator |
| GET | `/api/mail/check?domain=…[&selector=…]` | E-mail readiness check ([E-mail](../admin/mail.md)), read only. `domain` is a public mail domain (two or more labels, letters, digits, hyphens; IP addresses, `localhost` and internal names such as `.local`, `.lan`, `.box` answer 400); `selector` is an optional DKIM selector. Answers `{domain, host, time, router, wan4, wan6, verdict, findings[], records[]}`. `verdict`: `receive` (`possible`\|`steps_needed`\|`unknown`), `receive_missing[]` (`mx`, `forward25`, `wan_private`), `send_direct` (`possible`\|`not_recommended`\|`unknown`), `send_direct_why[]`, `relay` (`recommended`\|`optional`). `findings[]` is `{group (dns\|reverse\|port25\|blocklist\|summary), code, level (ok\|info\|warn\|error), args}`; an error or timeout is a finding with an `*_unknown` code, never `ok`. `records[]` is `{purpose (mx\|host\|spf\|dkim\|dmarc), type, name, value, alt, needs (relay_include\|dkim_key\|wan), present}`. Probes: DNS (MX, A/AAAA, TXT, PTR, block lists) and a TCP connect with greeting read and QUIT to two fixed mail servers on port 25, 5 s each; the router is only read (UPnP) | Administrator (tenant scopes: 403) |
| GET | `/api/memory` | Memory page ([Memory](../admin/memory.md)): `enabled` (`false`: nothing else is read), `ram` (bytes: `total`, `available`, `free`, `cached`, `buffers`, `swap_total`, `swap_free`), `swaps[]`, `zram` (`supported`, `active`, `disksize`, `orig`, `compr`, `ratio`, `algorithm`, `algorithms[]`, `config_size`, `max_mib`), `swapfile` (`supported`, `fs`, `path`, `exists`, `size`, `used`, `free`, `reserve`, `min_mib`, `max_mib`), `sysctl[]` (`key`, `value`, `persisted`, `default`, `min`, `max`, `step`, `warn`, `changed`), `schedulers[]`, `top[]` (processes with the most swap, with `container` or `unit`), `revert` (the change that undo would take back) | Administrator |
| POST | `/api/memory/plan` | `{zram: {mode: ""\|"off"\|"mib"\|"percent", value, algorithm}, swapfile: {size_mib}, sysctl: {key: value}, sysctl_reset: [key], scheduler: {disk: name}, scheduler_reset: [disk]}` (every part optional): dry run. Answers `{title, confirm, steps[], warnings[], blockers[], ok}` where each entry is `{code, args}`; nothing is changed. 503 while `[memory] enabled = false` | Administrator |
| POST | `/api/memory/apply` | `{request: <as for plan>, confirm}`: applies the change as a job (`{job}`); `confirm` must equal the `confirm` of a fresh plan, else 400; a refused plan answers 400, a change that cannot be done 409; audited. 503 while off | Administrator |
| POST | `/api/memory/revert` | `{confirm}` (the `title` of `revert`): restores the state before the last change as a job; 404 when there is nothing to undo; audited | Administrator |
| GET | `/api/sftp` | SFTP access of the device ([SFTP access](../admin/sftp.md)): `enabled` (`false`: nothing else is read), `port`, `passwords`, `service` (`installed`, `active`, `enabled`, `desired`), `host_key` (fingerprint), `connections` (-1 = unknown), `accounts[]` (`name`, `comment`, `keys[]` with `type`, `bits`, `fingerprint`, `comment` – never the key –, `password`, `active`, `expires`, `state`, `grants[]`, `mounts[]`, `last_login`), `shares[]` (what can be offered, `offered`, `why`), `users[]` (users that could get an account), `exposure` (`state`: `forwarded`, `not_forwarded`, `other_device`, `unknown`, read only), `findings[]`, `revert`, `max`, `recent[]` | Administrator |
| GET | `/api/sftp/log` | the last 100 sign-in attempts of the second sshd, newest first: `time`, `result` (`accepted`, `failed`, `unknown_user`, `denied`), `account`, `ip`, `method`, `fingerprint` | Administrator |
| POST | `/api/sftp/plan` | `{action: "account_save"\|"account_delete"\|"service_on"\|"service_off"\|"test", name, account: {name, create, comment, add_keys[], remove_keys[] (fingerprints), password, active, expires, grants: [{share, path, name, write}]}}`: dry run. Answers `{title, confirm, steps[], warnings[], blockers[], mounts[], ok}`; nothing is changed. 503 while `[sftp] enabled = false` | Administrator |
| POST | `/api/sftp/test` | `{name}`: what an account sees (`mounts[]` with `mode` and, when it can be asked, `access`: `rw`, `r`, `none`, `unknown`); nothing is started | Administrator |
| POST | `/api/sftp/apply` | `{request: {action: "service_on"\|"service_off"}, confirm}`: starts or stops the service as a job (`{job}`); `confirm` must equal the `confirm` of a fresh plan, else 400; audited | Administrator |
| POST | `/api/sftp/accounts` | `{account: <as for plan>, confirm}`: creates or changes an account as a job; keys and passwords are never written to the audit log or answered | Administrator |
| POST | `/api/sftp/accounts/delete` | `{name, confirm}`: deletes an account as a job (the user and the files stay) | Administrator |
| POST | `/api/sftp/revert` | `{confirm}` (the `title` of `revert`): restores the state before the last change as a job; 404 when there is nothing to undo | Administrator |
| GET | `/api/cloudsync` | Cloud sync ([Cloud sync](../admin/cloud-sync.md)): `enabled` (`false`: nothing else is read), `ram_mb`, `ram_ok` (needs 3000 MB), `rclone{installed,path,version,hint}` (`hint` = `sudo apt install rclone` when missing), `remotes[]` (`name`, `type`, `managed`, `options{}` without secrets, `has{<secret field>: true}`, `bucket`, `used_by[]`, `last_test`), `jobs[]` (`name`, `direction`: `upload`\|`mirror`\|`download`, `share`, `path`, `local`, `remote`, `remote_path`, `target`, filters, `bwlimit`, `transfers`, `checkers`, `schedule{kind,time,day}`, `max_delete_percent`, `max_delete_files`, `backup_dir`, `armed`, `state`: `idle`\|`running`\|`disabled`, `can_run`, `last{id,mode,trigger,start,end,result,duration_s,bytes,transfers,checks,deletes,errors,checksum_errors,last_error,exit_code}`, `dry{...}` without files, `dry_fits`, `next`, `problems[]`), `shares[]`, `types[]` (the fields of each connection form, `secret` marks write-only fields), `limits`, `defaults`. **Never a secret** | Administrator |
| GET | `/api/cloudsync/dryrun?name=` | the last dry run of a job: `new`, `changed`, `delete`, `bytes`, `dest_files`, `max_delete`, `exceeds`, `result`, `error`, `files[{kind: new\|changed\|delete, path, size}]` (the first 50 of each kind); 404 before the first one | Administrator |
| GET | `/api/cloudsync/log?name=&run=` | the log of one run (default: the newest; last 200 lines, secrets masked): `lines[]`, `run{}`, `runs[]` (the last 10), `running` | Administrator |
| POST | `/api/cloudsync/plan` | `{request: {action, name?, remote?, job?}}`; `action` is `remote_save`, `remote_delete`, `job_save`, `job_delete`, `job_arm`, `job_disarm`, `job_run`, `job_dryrun` or `job_cancel`. `remote: {name, type, create, options{}, credentials{}}` (secrets only in `credentials`, empty = keep); `job: {name, create, comment, direction, share, path, remote, remote_path, include[], exclude[], max_size, min_age, bwlimit, transfers, checkers, schedule, max_delete_percent, max_delete_files, backup_dir}`. Answers `{title, confirm, steps[], warnings[], blockers[], ok}`; nothing is changed | Administrator |
| POST | `/api/cloudsync/apply` | `{request, confirm}`: carries the change out as a job (`{job}`); `confirm` must equal the `confirm` of a fresh plan, else 400; audited (`credentials` is masked). The plan of `job_arm` names the numbers of the dry run in its `confirm` | Administrator |
| POST | `/api/cloudsync/test` | `{name}`: lists the top level of a connection (30 s at most): `ok`, `message` (shortened, masked), `entries[]`, `duration`; audited | Administrator |
| GET | `/api/storage-assistant` | Speicher-Assistent: `enabled`, `stage` (`disabled`, `unavailable`, `no_disk`, `ready_to_prepare`, `ready_to_add`, `ready_to_balance`, `balancing`, `done`), `level`, `profiles`, `devices` (mit `errors`), `balance`, `candidates`, `prepared`, `backup`, `job`; nur lesend ([Speicher-Assistent](../admin/storage-assistant.md)) | Sitzung |
| GET | `/api/storage-assistant/plan?device=/dev/sdb` | Trockenlauf für eine Platte: `blockers`, `warnings`, `steps` mit Befehlen, `confirm`, `smart`; ändert nichts; 503 bei `enabled = false` | Administrator |
| POST | `/api/storage-assistant/smart-test` | `{device}`: SMART-Kurztest | Administrator |
| POST | `/api/storage-assistant/prepare` | `{device, confirm}`: Partition und LUKS2 anlegen; `confirm` = `<Gerät> <Seriennummer>` | Administrator |
| POST | `/api/storage-assistant/add` | `{device, confirm, confirm_backup}`: `btrfs device add`; verlangt die `crypttab`-Zeile; 400 ohne `confirm_backup` bei alter Sicherung | Administrator |
| POST | `/api/storage-assistant/balance` | `{device, confirm, confirm_backup}`: `btrfs balance start -dconvert=raid1 -mconvert=raid1` als Auftrag; Antwort `{job, target}` | Administrator |
| POST | `/api/storage-assistant/cancel` | `{}`: bricht einen laufenden Auftrag von Assistent 2 ab (Volume, Ersetzen, Rückbau), sonst `btrfs balance cancel`; 409 ohne laufenden Vorgang | Administrator |
| GET | `/api/storage-assistant/disks` | Plattenmanager: alle ganzen Platten mit Partitionen, Signaturen (`signatures`), Belegung, Einhängepunkten, `role` (`system`, `volume`, `mounted`, `holder`, `signed`, `free`), `locked`/`lock_reasons`, erlaubten `actions` (`wipe`, `gpt`, `partition`), `new_volume`; 503 bei `enabled = false` ([Speicher-Assistent](../admin/storage-assistant.md#speicher-assistent-2-platten-und-volumes)) | Administrator |
| GET | `/api/storage-assistant/disk-plan?op=wipe\|gpt\|partition&device=/dev/sdb&part_type=&name=&size_mib=` | Trockenlauf einer Plattenaktion (`blockers`, `warnings`, `signatures`, `steps`, `confirm`); ändert nichts | Administrator |
| POST | `/api/storage-assistant/disk-op` | `{op, device, part_type, name, size_mib, confirm}`: `wipefs --all`, neue GPT oder neue Partition; `confirm` = `<Gerät> <Seriennummer>`; 409 bei Systemplatte, Volume-Gerät oder eingehängt | Administrator |
| GET | `/api/storage-assistant/volume-plan?profile=single\|raid1\|raid10&devices=/dev/sdb,/dev/sdc&encrypt=1&label=&mount=` | Trockenlauf eines neuen Btrfs-Volumes: `devices`, `steps` mit allen Befehlen, `proposals` (Zeilen für `crypttab`/`fstab`, nur Vorschlag), `confirm` (`<Gerät> <Seriennummer>` je Platte, Komma getrennt) | Administrator |
| POST | `/api/storage-assistant/volume-create` | `{profile, devices, encrypt, label, mount, confirm}`: Partition, optional LUKS2, `mkfs.btrfs`, Einhängen als Auftrag; Antwort `{job, target}` | Administrator |
| GET | `/api/storage-assistant/replace-plan?device=/dev/sdb&devid=2` | Trockenlauf: fehlendes Gerät eines degradierten RAID1 durch eine neue Platte ersetzen (`btrfs replace`) | Administrator |
| POST | `/api/storage-assistant/replace-prepare` | `{device, confirm}`: Partition und LUKS2-Container der Ersatzplatte (auch bei degradiertem Volume) | Administrator |
| POST | `/api/storage-assistant/replace` | `{device, devid, confirm, confirm_backup}`: `btrfs replace start -B` als Auftrag; verlangt offenen Container und `crypttab`-Zeile; Antwort `{job, target}` | Administrator |
| GET | `/api/storage-assistant/shrink-plan?remove=/dev/mapper/daten2` | Trockenlauf: ein Gerät aus dem Volume nehmen (Balance auf `single`/`DUP`, `device remove`) | Administrator |
| POST | `/api/storage-assistant/shrink` | `{remove, confirm, confirm_backup}`: Rückbau als Auftrag; `confirm` nennt die Platte, die das Gerät trägt; Antwort `{job, target}` | Administrator |
| POST | `/api/storage/{action}` | Aktion `scrub` (start/cancel/status), `smart-test` (short/long) oder `fstrim` | Sitzung |
| GET | `/api/system` | Rechnername, Kernel, Laufzeit, CPU-/RAM-Werte, Modell | Sitzung |
| GET | `/api/system/info` | Systemdetails inkl. DMI-Daten und Startversuchszähler | Sitzung |
| GET | `/api/system/settings` | Neustart-Uhrzeit u. a. Systemeinstellungen | Sitzung |
| POST | `/api/system/{action}` | Aktion `upgrade` (apt über `systemd-run`), `power` (reboot/poweroff nach 3 s) oder `reboot-time` | Sitzung |
| GET | `/api/tasks` | systemd-Timer aus `[tasks] timers` | Sitzung |
| POST | `/api/tasks/{timer}/{action}` | Timer `run`, `enable` oder `disable` | Sitzung |
| GET | `/api/timeline` | Ereignis-Zeitleiste (Starts, apt-Läufe, Snapshots, Anmeldungen, Änderungen, Container-Abstürze …) | Sitzung |
| GET | `/api/updates` | ausstehende apt-Pakete, Sicherheitsupdates, letzter unattended-upgrades-Lauf, Neustart nötig | Sitzung |
| GET | `/api/updates/images` | Container-Image-Updates (Registry-Digest-Vergleich, zwischengespeichert) | Sitzung |
| POST | `/api/updates/images/check` | Image-Prüfung sofort anstoßen | Sitzung |
| GET | `/api/updates/auto` | automatic updates: `apps` (`available`, `projects[]` with `name`, `mode`, `last_run_mode`, `source`, `result`, `text`, `services`; `as_of`, `running`, `timer`), `ha` (`available`, `settings`, `time`, `timer`, `running`, `status` incl. `pending`, `skipped`, `steps`, `previous`), `system` (unattended-upgrades, read only) ([Automatic updates](../admin/auto-updates.md)) | Sitzung |
| PUT | `/api/updates/auto/apps/{name}` | `{mode: auto\|notify\|off}` writes `modes.json`; unknown project or mode 400 | Administrator |
| PUT | `/api/updates/auto/ha` | `{apps, supervisor, core, os, time, enabled}`: parts, nightly time (HH:MM), timer on/off | Administrator |
| POST | `/api/updates/auto/ha/check` | `ananas-ha-update --check` as a job (read only), answer `{job}` | Administrator |
| POST | `/api/updates/auto/ha/run` | starts `ananas-ha-update.service`; 409 while a run is active | Administrator |

### Freigaben, Snapshots, Dateien

| Methode | Pfad | Zweck | Zugriff |
|---|---|---|---|
| POST | `/api/explorer/delete` | Löschen | Sitzung |
| GET | `/api/explorer/file` | Datei ausliefern oder Vorschau (Hilfsprozess als der angemeldete Benutzer) | Sitzung |
| HEAD | `/api/explorer/file` | Kopfzeilen einer Datei | Sitzung |
| POST | `/api/explorer/folder` | Ordner anlegen | Sitzung |
| GET | `/api/explorer/list` | Ordnerinhalt (`share`, `path`) | Sitzung |
| POST | `/api/explorer/move` | Verschieben oder Kopieren | Sitzung |
| POST | `/api/explorer/rename` | Umbenennen | Sitzung |
| GET | `/api/explorer/search` | Suche (`hits`, `aborted`) | Sitzung |
| GET | `/api/explorer/shares` | Dateimanager: Freigaben, die der Benutzer sieht | Sitzung |
| POST | `/api/explorer/upload` | Hochladen | Sitzung |
| GET | `/api/explorer/zip` | Auswahl als ZIP | Sitzung |
| GET | `/api/shares` | Samba-Freigaben aus `smb.conf` und verbundene Clients (`smbstatus`) | Sitzung |
| POST | `/api/shares/create` | Freigabe anlegen (Subvolume, Konfigurationsdatei, Index-Zeile) | Sitzung |
| GET | `/api/shares/manage` | Verwaltungsansicht der Freigaben (Parameter, Pfade, Volume) | Sitzung |
| POST | `/api/shares/migrate` | Freigaben aus der Haupt-`smb.conf` in `freigaben.d` überführen | Sitzung |
| GET | `/api/shares/{name}/acl` | POSIX-ACL des Freigabeordners | Sitzung |
| POST | `/api/shares/{name}/{action}` | Aktion `update`, `preview` (Vorschau von Abschnitt und Exportdatei, schreibt nichts), `acl`, `remove` oder `delete-data` (Löschen nur mit Namenseingabe). `spec` kennt zusätzlich `time_machine`, `time_machine_max_size` und `nfs{enabled,clients,read_only}`, siehe [Time Machine und NFS](../admin/shares-timemachine-nfs.md) | Sitzung |
| GET | `/api/snapshots` | btrbk-Snapshots je Freigabe, Alter, letzter/nächster Lauf. Mit `?changes=1` (nur Administratoren) steht je Snapshot `change` (Kurzfassung der Änderungen seit dem vorherigen Stand, `state`: `ready`, `pending`, `running`, `failed`, `oldest`) und je Freigabe `changes{total,computed,failed,running}` | Sitzung |
| GET | `/api/snapshots/browse` | Inhalt eines Snapshots durchsuchen (`snapshot`, `path`) | Sitzung |
| GET | `/api/snapshots/changes` | Änderungsübersicht: Fortschritt und Zusammenfassungen je Freigabe (`group`, ohne = alle); startet die Berechnung im Hintergrund. Siehe [Zeitreise](../admin/snapshots.md) | Administrator, nicht Mandanten |
| GET | `/api/snapshots/changes/{to}` | betroffene Dateien eines Snapshot-Paares (`from` nur der Vorgänger, `kind=created\|modified\|deleted\|renamed\|meta`, `dir` Pfadpräfix oder `.`, `q` Suchtext, `offset`, `limit` ≤ 500); 409 solange nicht berechnet | Administrator, nicht Mandanten |
| POST | `/api/snapshots/changes/compute` | `{group}`: Berechnung starten oder vorziehen, fehlgeschlagene Paare erneut versuchen | Administrator, nicht Mandanten |
| POST | `/api/snapshots/{action}` | Aktion `restore` (nie überschreibend), `create` oder `btrbk` (Lauf) | Sitzung |

### Netzwerk

| Methode | Pfad | Zweck | Zugriff |
|---|---|---|---|
| GET | `/api/network` | Schnittstellen, Bridges, Router, DNS, Live-Raten | Sitzung |
| POST | `/api/network/apply` | Netzwerkänderung anwenden; Rückfall-Timer (`confirm_seconds`) läuft | Sitzung |
| POST | `/api/network/confirm` | Änderung bestätigen (`id`, `token`); bewusst ohne Sitzung, weil sich die Adresse geändert haben kann; je IP ratenbegrenzt; Audit-Akteur `netzwerk-bestaetigung` | einmaliges Token + ID (ohne Sitzung) |
| POST | `/api/network/preview` | Vorschau einer Netzwerkänderung (nichts wird geändert) | Sitzung |
| POST | `/api/network/revert` | Änderung sofort zurücknehmen | Sitzung |
| GET | `/api/network/settings` | bearbeitbare Netzwerkeinstellungen (networkd-Datei) | Sitzung |

### Container, Stapel, VMs, Katalog, Gateway

| Methode | Pfad | Zweck | Zugriff |
|---|---|---|---|
| GET | `/api/apps` | App-Kacheln mit Erreichbarkeitsprüfung | Sitzung |
| GET | `/api/catalog` | App-Katalog: Vorlagen (mit `description`, `long_description`, `long_description_en`; Anzeige der Langtexte im Frontend fehlt noch), installierte Apps, Port-Belegung, Gateway-Adresse | Sitzung |
| POST | `/api/catalog/{id}/customization` | Anpassung (SSO, lokale Anmeldung aus) einer installierten App | Sitzung |
| GET | `/api/catalog/{id}/icon` | Symbol der Vorlage: `icon.svg` aus dem Vorlagenordner (SVG); Katalog derzeit 77 Apps | Sitzung |
| POST | `/api/catalog/{id}/install` | App installieren (Job) | Sitzung |
| POST | `/api/catalog/{id}/remove` | App entfernen; Daten löschen nur mit Bestätigung der ID (Job) | Sitzung |
| GET | `/api/containers` | Docker-Container (Liste, Zustand) | Sitzung |
| GET | `/api/containers/{id}/logs` | Protokollzeilen eines Containers (`tail`) | Sitzung |
| POST | `/api/containers/{id}/{action}` | Container `start`, `stop` oder `restart` | Sitzung |
| GET | `/api/guard` | Firewall-Wächter: Zustand (`enabled`, `loaded`, `pending`, `deadline`), `settings`, `defaults`, `never_ban`, `exempt_ports`, `sources`, `bans` (mit `remaining_seconds`), `events` (neueste zuerst), `rules` (Vorschau, lädt nichts). Gleiche Kernfelder in `/run/ananas/guard.json`, siehe [Firewall](../admin/firewall-guard.md) | Sitzung |
| POST | `/api/guard/settings` | `{settings}`: Schwellen und Quellen (`login`, `ssh`, `threshold`, `ssh_threshold`, `window_minutes`, `ban_minutes`, `max_ban_hours`); ändert kein nft | Sitzung |
| POST | `/api/guard/apply` | Tabelle laden und Rückfall-Timer starten | Sitzung |
| POST | `/api/guard/confirm` | geladene Tabelle behalten (stoppt den Timer) | Sitzung |
| POST | `/api/guard/revert` | zurück zum letzten bestätigten Stand | Sitzung |
| POST | `/api/guard/off` | Notaus: Tabelle löschen, bleibt aus | Sitzung |
| POST | `/api/guard/ban` | `{addr, minutes, reason, confirm:true}`: Adresse oder Netz von Hand sperren; Quellen aus `never_ban` und ein inaktiver Wächter werden mit 400 abgelehnt | Sitzung |
| POST | `/api/guard/unban` | `{addr, confirm:true}`: Sperre aufheben | Sitzung |
| GET | `/api/gateway` | Gateway-Zustand (Dienste, Standardwerte, Zertifikate) | Sitzung |
| GET | `/api/gateway/direct-block` | Regeln und Zustand der Direktzugriff-Sperre (lädt nichts) | Sitzung |
| GET | `/api/gateway/import` | Vorschläge aus vorhandenen nginx-Seiten (nur lesen) | Sitzung |
| GET | `/api/gateway/vm-targets` | VMs aus libvirt mit Adresse und vorgeschlagenem Web-Ziel | Sitzung |
| POST | `/api/gateway/defaults` | Standardwerte des Gateways setzen | Sitzung |
| POST | `/api/gateway/direct-block/{action}` | Direktzugriff-Sperre laden (apply, Rückfall-Timer), bestätigen (confirm) oder zurücknehmen (revert) | Sitzung |
| POST | `/api/gateway/preview` | erzeugte nginx-Datei ansehen | Sitzung |
| POST | `/api/gateway/services` | Dienst anlegen oder ändern (Port- oder Host-Modus, Netze, Limits) | Sitzung |
| POST | `/api/gateway/services/{id}/remove` | Dienst aus dem Gateway nehmen | Sitzung |
| POST | `/api/gateway/services/{id}/test` | Dienst testen (nginx-Prüfung, Erreichbarkeit) | Sitzung |
| GET | `/api/stacks` | Compose-Stapel unter `[stacks] roots` | Sitzung |
| POST | `/api/stacks/{name}/{action}` | Stapel `up`, `down`, `restart` oder `update` (Job) | Sitzung |
| GET | `/api/vms` | libvirt-VMs | Sitzung |
| GET | `/api/vms/{name}/serial` | WebSocket: serielle Konsole (`virsh console`) | Sitzung |
| GET | `/api/vms/{name}/vnc` | WebSocket: VNC-Konsole (noVNC), nur Loopback-VNC; höchstens 4 Konsolen | Sitzung |
| POST | `/api/vms/{name}/{action}` | VM `start`, `shutdown` (ACPI) oder `reboot` | Sitzung |
| GET | `/api/vms/{name}/snapshots` | Snapshots, Schalter (`settings`), `supported`/`reason` (`not_qcow2`, `no_disk`), `can_clone` | Sitzung |
| POST | `/api/vms/{name}/snapshots` | interner Snapshot `{name, description}` (VM aus, nur qcow2) | Administrator |
| DELETE | `/api/vms/{name}/snapshots/{snapshot}` | internen Snapshot löschen (VM aus); extern: 409 mit Handschritten | Administrator |
| PUT | `/api/vms/{name}/snapshot-settings` | `{auto_before_stop, keep}`: Snapshot vor Herunterfahren/Neustart durchs Portal, `keep` 1–20 | Administrator |
| POST | `/api/vms/{name}/clone` | `{name}`: klont die ausgeschaltete VM (`virt-clone`), Antwort `{job}` | Administrator |

### Sicherung, Chronik, Meldungen

| Methode | Pfad | Zweck | Zugriff |
|---|---|---|---|
| GET | `/api/client-backup` | PC-Sicherung: `enabled`, `kopia_found`, `repo_ready`, `server` (`running`, `url`, `fingerprint`), `retention`, `stale_days`, `stale`, `devices` (`name`, `user`, `os`, `locked`, `last_snapshot`, `age_days`, `size`, `snapshots`, `state` = `ok`/`stale`/`never`/`locked`); `?refresh=1` umgeht den Zwischenspeicher (1 min) ([PC-Sicherung](../admin/client-backup.md)) | Administrator |
| GET | `/api/protection` | Schutz-Übersicht: `time`, `state`, `summary`, `targets` (`local`, `partner`, `cloud`, `pc`), `items` (je Freigabe, App, VM, Konfiguration, PC mit einem Eintrag je Ziel, `dump`, `hints`), `retention`, `notes`. Nur lesend; nicht vorhandene Teile fehlen ([Schutz-Übersicht](../admin/protection-overview.md)) | Administrator |
| GET | `/api/cloud-backup` | Cloud-Sicherung: `enabled`, `script_found`, `kopia_found`, `configured`, `paused`, `credentials_stored`, `password_stored` (nur ob die Dateien da sind, nie ihr Inhalt), `settings` (Ziel des bestehenden Auftrags), `defaults` (aus `[backup.cloud]`), `providers`, `candidates`, `sizes`, `last_run`, `job` (`cloud`) ([Cloud-Sicherung](../admin/cloud-backup.md)) | Administrator |
| POST | `/api/cloud-backup/test` | `{settings, credentials}` Verbindungstest mit Zeitlimit; Antwort `{result, detail, public_key, endpoint}`, `result` = `new`/`existing`/`password_needed`/`wrong_password`/`auth`/`bucket`/`network`/`tls`/`ssh_key`/`other`; `detail` ohne Geheimnisse; 400 bei ungültigen Eingaben (zum Beispiel `http://`-Endpunkt), 503 wenn aus. Nicht im Änderungsprotokoll, `Cache-Control: no-store` | Administrator |
| POST | `/api/cloud-backup/sizes` | `{paths}` Größe der Ordner (`du`, höchstens 30 s je Ordner); Ordner außerhalb von `source_roots` 400 | Administrator |
| POST | `/api/cloud-backup/setup` | `{settings: {provider, endpoint, bucket, prefix, region, user, path, remote, sources, day, time, throttle_mbit}, credentials: {access_key, secret_key, repo_password, host_key}, mode}` legt Repository an oder verbindet, schreibt Auftrag und Timer; Antwort `{state: "created"\|"connected", repo_password, job}`, **`repo_password` nur bei neu erzeugtem Passwort und nur hier** (`Cache-Control: no-store`); Schlüssel und Passwörter stehen nicht im Änderungsprotokoll; 409 bei vorhandenem Repository ohne Passwort, falschem Schlüssel oder nicht erreichbarem Speicher | Administrator |
| POST | `/api/cloud-backup/run` | Auftrag `cloud` jetzt starten; 404 solange nicht eingerichtet | Administrator |
| POST | `/api/cloud-backup/disable` | `{forget}` Auftrag und Timer entfernen; `forget` löscht auch die gespeicherten Zugangsdaten; Repository-Passwort und Daten bleiben | Administrator |
| POST | `/api/client-backup/init` | Repository anlegen; 409 wenn vorhanden, 503 wenn `enabled = false` oder Kopia fehlt | Administrator |
| POST | `/api/client-backup/server` | `{action: "start"\|"stop"}` Sicherungsserver (Einheit `ananas-client-backup.service`) | Administrator |
| PUT | `/api/client-backup/retention` | `{daily, weekly, monthly}` Aufbewahrung (1–3650, 0–520, 0–240) | Administrator |
| POST | `/api/client-backup/devices` | `{name, os}` Gerät anlegen; Antwort `{device, password}`, **Passwort nur hier** (`Cache-Control: no-store`); 409 bei doppeltem Namen | Administrator |
| POST | `/api/client-backup/devices/{name}/password` | neues Passwort (entsperrt ein gesperrtes Gerät); Antwort wie oben | Administrator |
| POST | `/api/client-backup/devices/{name}/lock` | Konto entfernen, Snapshots bleiben | Administrator |
| POST | `/api/client-backup/devices/{name}/delete` | `{confirm: <Name>, delete_snapshots}`; falsche Bestätigung 400 | Administrator |
| GET | `/api/client-backup/devices/{name}/setup?os=windows\|macos\|linux` | Einrichtungsskript `{filename, script, url, fingerprint}` (ohne Passwort); 503 solange der Server nie lief (kein Zertifikat) | Administrator |
| GET | `/api/backup` | Status der Sicherungs-Empfänge `[[backup.incoming]]` (Größe, Schlüssel, letzte Anmeldung, Schutz-Snapshots) | Sitzung |
| POST | `/api/backup/{job}/pause` | Kopia-Auftrag pausieren (`ananas-backup pause` über den Helfer, auditiert) | Sitzung + Admin-Prüfung |
| POST | `/api/backup/{job}/resume` | pausierten Auftrag fortsetzen | Sitzung + Admin-Prüfung |
| GET | `/api/chronik/backups` | Sicherungsaufträge, Fortschritt, Tempo, Drossel (durchgereicht von ananas-chronik) | Sitzung |
| GET | `/api/chronik/events` | Ereignisse (`kind`-Präfix, `from`, `to`, `limit`) | Sitzung |
| GET | `/api/chronik/points` | Messwerte (`series` mehrfach, `from`, `to`, `step`) | Sitzung |
| GET | `/api/chronik/retention` | Aufbewahrungsgrenzen und Belegung der Chronik-Datenbank | Sitzung |
| PUT | `/api/chronik/retention` | Grenzen setzen (`max_age_days` 1–3650, `max_size_bytes` 100 MiB–1 TiB) | Sitzung + Admin-Prüfung |
| GET | `/api/chronik/series` | Messreihen auflisten (`prefix`) | Sitzung |
| DELETE | `/api/chronik/tokens` | Token löschen (`name`) | Sitzung + Admin-Prüfung |
| GET | `/api/chronik/tokens` | Tokens der Fremd-Apps (nur Namen) | Sitzung + Admin-Prüfung |
| POST | `/api/chronik/tokens` | Token anlegen (`name`); das Token wird einmal angezeigt | Sitzung + Admin-Prüfung |
| GET | `/api/chronik/updates` | Update-Verlauf (Pakete und Apps) mit Statistik; `from`, `to`, `limit` | Sitzung |
| GET | `/api/notifications` | Zustand von nasmelder (Pulse) aus `state.json` | Sitzung |
| GET | `/api/notifications/settings` | Kanäle ntfy/Mail (Geheimnisse nur als gesetzt/nicht gesetzt) | Sitzung |
| POST | `/api/notifications/settings` | Kanäle speichern (Helfer ändert nur die Kanal-Zeilen, Gegenprobe, Rücknahme bei Fehler) | Sitzung |
| POST | `/api/notifications/test` | Testnachricht (`channel` ntfy\|mail) | Sitzung |

### Aufträge, Protokoll, Oberfläche, Assistenten

| Methode | Pfad | Zweck | Zugriff |
|---|---|---|---|
| GET | `/api/assistants/backup-partner` | Sicherungspartner-Assistent (Tunnel, Schlüssel, Zugang) | Sitzung |
| GET | `/api/assistants/certificates` | Zertifikatsassistent: Zustand der Zertifikate | Sitzung |
| POST | `/api/assistants/certificates/check` | Zertifikat prüfen | Sitzung + Admin-Prüfung |
| GET | `/api/assistants/certificates/example` | Beispiel für die Eingabe | Sitzung |
| POST | `/api/assistants/certificates/install` | eigenes Zertifikat einspielen | Sitzung + Admin-Prüfung |
| POST | `/api/assistants/certificates/renew` | Let's-Encrypt-Zertifikat erneuern | Sitzung + Admin-Prüfung |
| POST | `/api/assistants/certificates/watch` | Überwachung des Zertifikats ein/aus | Sitzung + Admin-Prüfung |
| GET | `/api/assistants/dns` | DNS-Assistent: erwartete Einträge und Befund | Sitzung |
| GET | `/api/assistants/port-forwards` | Portfreigaben-Assistent (Fritzbox per UPnP/TR-064) | Sitzung |
| GET | `/api/assistants/port-forwards/managed` | gewünschte Freigaben (Konfiguration) gegen den Router: Zustand `ok`/`missing`/`expired`/`foreign`/`off`/`unknown`, fremde Einträge, DDNS-Prüfung, siehe [Portfreigaben](../admin/port-forwards.md) | Sitzung |
| POST | `/api/assistants/port-forwards/switch` | Freigabe an/aus und/oder Enddatum (`{"name","on","until"}`) | Sitzung + Admin-Prüfung |
| POST | `/api/assistants/port-forwards/renew` | Laufzeit einer gewünschten Freigabe erneuern (`{"name"}`) | Sitzung + Admin-Prüfung |
| GET | `/api/audit` | letzte Zeilen des Änderungsprotokolls (`lines`) | Sitzung |
| GET | `/api/desktop` | Desktop-Anordnung des Benutzers (Fenster, Taskleiste, Widgets) | Sitzung |
| PUT | `/api/desktop` | Desktop-Anordnung speichern | Sitzung |
| GET | `/api/getting-started` | Einrichtungs-Checkliste (Zustand je Punkt) | Sitzung |
| POST | `/api/getting-started/{id}/hide` | Punkt ausblenden | Sitzung |
| POST | `/api/getting-started/{id}/show` | Punkt wieder einblenden | Sitzung |
| GET | `/api/initial-setup` | Ersteinrichtung: Schritte, Fortschritt, Werte | Sitzung |
| POST | `/api/initial-setup/cancel` | Ersteinrichtung abbrechen | Sitzung + Admin-Prüfung |
| POST | `/api/initial-setup/language` | Sprache setzen (`value`) | Sitzung + Admin-Prüfung |
| POST | `/api/initial-setup/name` | Gerätename setzen (`value`) | Sitzung + Admin-Prüfung |
| POST | `/api/initial-setup/reset` | Ersteinrichtung zurücksetzen | Sitzung + Admin-Prüfung |
| POST | `/api/initial-setup/restart` | Neustart-Zeit setzen (`value`) | Sitzung + Admin-Prüfung |
| POST | `/api/initial-setup/step` | Schritt als erledigt/übersprungen markieren | Sitzung + Admin-Prüfung |
| POST | `/api/initial-setup/timezone` | Zeitzone setzen (`value`) | Sitzung + Admin-Prüfung |
| GET | `/api/initial-setup/timezones` | Zeitzonenliste | Sitzung |
| GET | `/api/jobs` | Hintergrund-Jobs | Sitzung |
| GET | `/api/jobs/{id}` | ein Job mit Ausgabe | Sitzung |
| GET | `/api/jobs/{id}/events` | SSE: Live-Ausgabe eines Jobs | Sitzung |
| POST | `/api/sign-in-service/check` | Konfiguration der Clients prüfen (Rücksprungadressen, Muster) | Sitzung + Admin-Prüfung |
| GET | `/api/sign-in-service/clients` | OIDC-Clients (Anmeldedienst) mit Zustand, ohne Geheimnisse | Sitzung + Admin-Prüfung |
| GET | `/api/app-access` | Matrix "who may use which app" (accounts x apps; marks standard users) | Sitzung + Admin-Prüfung |
| GET | `/api/sign-in-service/standard-users` | `{enabled, users:[{name, full_name, groups}]}`: state of `[oidc] allow_standard_users` and the standard accounts (no administrators, no tenant accounts, not locked, regular UID) offered for `allowed_users` | Sitzung + Admin-Prüfung |
| POST | `/api/sign-in-service/clients` | OIDC-Client anlegen | Sitzung + Admin-Prüfung |
| POST | `/api/sign-in-service/clients/{id}/{action}` | Aktion `update`, `delete` oder `secret` (neues Geheimnis, wird einmal angezeigt) | Sitzung + Admin-Prüfung |

## Seiten und statische Dateien

Alles, was kein `/api/`-, `/oidc/`- oder `/.well-known/`-Pfad ist, liefert `handleStatic`: das eingebettete Frontend
(vorkomprimiert) mit Rückfall auf `index.html` für Routen der Oberfläche. Seiten-Routen sind englisch; die Oberfläche schreibt `/anmeldedienst` auf `/sign-in-service` um.

## Hinweis

Die Zugriffsspalte „Sitzung“ gilt für **jeden** Administrator. Ein Rollenmodell mit eingeschränkten Konten gibt es nicht (siehe [Zugriff auf Apps](../admin/app-access-policy.md)).
