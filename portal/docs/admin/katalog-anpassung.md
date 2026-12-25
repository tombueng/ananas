# Katalog-Apps: Anpassung an diese NAS (SSO und mehr)

Jede Katalog-App kann eine **Anpassung** haben: ein kleines, vorsichtiges Programm im Portal („Adapter“), das nach dem Start der App und nach jedem Update

- die App beim **Anmeldedienst** des Portals anmeldet (OpenID Connect, siehe [Zentrale Anmeldung](oidc.md)) und ihr Aussteller-Adresse, Client-ID und Geheimnis gibt,
- danach die **Registrierung** abschaltet (und auf Wunsch die lokale Anmeldung),
- Zeitzone, Sprache Deutsch, Telemetrie/Update-Prüfung und die öffentliche Adresse setzt, soweit die App das über Einstellungen zulässt.

Wo der Anmeldedienst nicht eingerichtet ist (`oidc.issuer` fehlt), bleibt es bei lokalen Konten; die App wird nur mit den Grundeinstellungen angepasst.

## Was wo steht

| Datei im App-Ordner | Inhalt |
|---|---|
| `compose.yaml` | Vorlage aus dem Katalog; liest `anpassung.env` (`env_file`) und trägt den Anmeldedienst als `extra_hosts: ["${SSO_HOST}:host-gateway"]` ein, damit der **Container den Aussteller-Namen im LAN erreicht** (aus dem Container gäbe es sonst nur die WAN-Adresse) und das Zertifikat des Namens gilt |
| `.env` | erzeugte Geheimnisse der App; das Anpassungssystem ergänzt fehlende Schlüssel und setzt `SSO_HOST` (Host des Ausstellers; `sso.invalid` solange kein SSO aktiv ist) |
| `anpassung.env` | **gehört dem Anpassungssystem** (0600, enthält das Client-Geheimnis). Alle Einstellungen der App, die per Umgebung gehen. Wird bei jedem Lauf neu berechnet; eigene Einstellungen gehören in `compose.yaml` |
| `.nasportal-anpassung.json` | Ergebnis des letzten Laufs: Zustand, Schritte, Protokoll (ohne Geheimnisse) |

Das Geheimnis des Clients liegt zusätzlich als `/etc/nasportal/oidc/<app>.secret` (root:nasportal 0640) im Anmeldedienst. Client-ID = App-Kennung; Gruppe `administrators` darf sich anmelden. Weiterleitungsadressen: Webport der App auf der LAN-Adresse, dem Rechnernamen und der Adresse der Basis-URL (`PUBLIC_URL`/`BASE_URL`), je mit dem Callback-Pfad der App.

## Regeln jedes Laufs

1. **Voraussetzungen prüfen:** App im Katalog installiert, `compose.yaml` kennt `anpassung.env` (sonst wird sie durch die Vorlage ersetzt, **nur wenn das Image gleich ist**, sonst „unvollständig“ mit Hinweis auf appupdate), App antwortet am Webport (Zeitlimit 150 s), App-spezifische Voraussetzung (Gitea/Forgejo: Einrichtungsseite durchlaufen; Actual: Passwort-Einrichtung nur mit `--erzwingen` umstellen).
2. **Sichern:** `compose.yaml`, `.env`, `anpassung.env` kommen vor jeder Änderung in das Sicherungsverzeichnis des Portals (`admin.backup_dir`).
3. **Stufe 0:** Grundeinstellungen + SSO schreiben, App mit `docker compose up -d` neu erstellen (nur wenn sich Dateien ändern), warten, **öffentlichen Info-Endpunkt der App prüfen** (z. B. Vikunja `/api/v1/info` nennt den OpenID-Anbieter erst, wenn der Container die Discovery des Portals erreicht – das beweist den ganzen Weg).
4. **Rückfall:** läuft die App mit den neuen Einstellungen nicht an oder zeigt die Prüfung kein SSO, werden die alten Dateien wiederhergestellt und die App wieder gestartet. Zustand „unvollständig“ mit Text; die App läuft weiter.
5. **Stufe 1 (erst nach bewiesenem SSO):** Registrierung aus; lokale Anmeldung nur bei Neuinstallation (Vorlage `local_off = "neu"`, derzeit nur Vikunja) oder auf Wunsch (`--lokal-aus`, wird gemerkt). Danach wieder Prüfung; schlägt sie fehl, geht es auf Stufe 0 zurück.
6. **Schon erledigt?** Jeder Schritt vergleicht Soll und Ist. Ein zweiter Lauf ändert und startet nichts (im Protokoll „schon so“).
7. **Nie** Eingriffe in Datenbanken oder Nutzdaten. Einstellungen gehen nur über Umgebungsvariablen oder die dokumentierte Befehlszeile der App (`docker compose exec`, bei Gitea/Forgejo `admin auth add-oauth`).
8. Geheimnisse erscheinen in keinem Protokoll (maskiert) und nicht in `.nasportal-anpassung.json`.

## Aufruf

| Weg | Befehl |
|---|---|
| Oberfläche | Katalog → installierte App → **Anpassung erneut ausführen** (Job; Zustand und Protokoll der letzten Ausführung darunter) |
| API | `POST /api/catalog/<id>/anpassung` mit `{"local_off": true\|false, "erzwingen": false}` |
| Befehlszeile | `sudo nasportal catalog postrun <id> [--local-off\|--local-on] [--enforce]`, `… --all`, `… catalog status [<id>]` (Ausgang 0 = ok, 3 = unvollständig) |
| Bei der Installation | letzter Schritt des Installationsauftrags; ein Fehler macht die Installation nicht ungültig |

### Nach Updates (appupdate)

`ananas-appupdate` hat keinen Haken für einen Nachlauf und wird dafür nicht geändert. Weil `katalog nachlauf` idempotent ist und fremde Zustände nie verschlimmert, genügt ein Drop-in, das nach jedem Lauf des Aktualisierers den Nachlauf für alle Katalog-Apps startet:

```ini
# /etc/systemd/system/ananas-appupdate.service.d/nachlauf.conf
[Service]
ExecStopPost=-/usr/bin/nasportal catalog postrun --all
```

(`-` = Fehler des Nachlaufs lassen den Update-Dienst nicht fehlschlagen.) Hat appupdate `compose.yaml` ersetzt, enthält die neue Vorlage dieselben `env_file`/`extra_hosts`-Zeilen; `anpassung.env` und `.env` bleiben, die Einstellungen gelten sofort, und der Nachlauf bestätigt sie. Bei einer Rücknahme (Rückfall) wird die alte Vorlage mit den neuen Dateien kombiniert; der nächste Nachlauf stellt den Stand her.

## Voraussetzungen im Portal

- `[oidc] issuer = "https://<host>:5001"` gesetzt, **gültiges Zertifikat** für den Namen (Let's Encrypt), siehe [Zentrale Anmeldung](oidc.md).
- Aus Containern erreichbar: der Name muss im Container auf die NAS zeigen (das macht `extra_hosts … host-gateway`, also die Adresse der Docker-Brücke) und Port 5001 muss aus den Docker-Netzen erreichbar sein (Firewall). Test auf der NAS: `docker run --rm --add-host nas.example.org:host-gateway busybox wget -qO- https://nas.example.org:5001/.well-known/openid-configuration`.
- Das laufende Portal übernimmt neue Clients beim nächsten Öffnen der Katalogseite (und nach „Anpassung ausführen“ von selbst); sonst `systemctl restart nasportal`.

## Welche Apps SSO bekommen

Geprüft am Quelltext der jeweils gepinnten Version.

| App | Weg | Rolle aus Gruppe | Prüfpunkt | Notzugang |
|---|---|---|---|---|
| Vikunja 2.8.0 | Umgebung `VIKUNJA_AUTH_OPENID_PROVIDERS_PORTAL_*` | – | `/api/v1/info` | bei Neuinstallation ist die lokale Anmeldung aus: in `anpassung.env` `VIKUNJA_AUTH_LOCAL_ENABLED` entfernen oder `sudo nasportal catalog postrun vikunja --lokal-an` |
| Gitea 28.4.0 | `gitea admin auth add-oauth` + `GITEA__oauth2_client__*` | `administrators` → Admin | Anmeldeseite enthält `/user/oauth2/portal` | lokales Admin-Konto bleibt |
| Forgejo 17.0.2 | `forgejo admin auth add-oauth` + `FORGEJO__oauth2_client__*` | wie Gitea | wie Gitea | lokales Admin-Konto bleibt |
| Grafana 13.3.2 | `GF_AUTH_GENERIC_OAUTH_*` (kein Discovery: Endpunkte aus dem Issuer) | `administrators` → GrafanaAdmin, sonst Viewer | `/login` enthält `generic_oauth` | Konto `admin` bleibt |
| Miniflux 2.3.6 | `OAUTH2_*` | `administrators` → Admin | `/login` enthält `/oauth2/oidc/redirect` | Konto `admin` bleibt |
| Gotify 3.1.1 | `GOTIFY_OIDC_*` | `administrators` → Admin | `/gotifyinfo` (`"oidc":true`) | Konto `admin` bleibt. Gotify beendet sich beim Start, wenn das Portal fehlt (Neustartrichtlinie fängt das ab) |
| Mealie 3.31.0 | `OIDC_*` | `administrators` → Admin | `/api/app/about` | Startkonto bleibt (Passwort ändern) |
| linkding 1.47.0 | `OIDC_OP_*`/`OIDC_RP_*`, Endpunkte einzeln | keine | `/login/` enthält `/oidc/authenticate/` | Konto `admin`; `LD_DISABLE_LOGIN_FORM` blendet nur das Formular aus |
| Paperless-ngx 3.5.1 | allauth `PAPERLESS_SOCIALACCOUNT_PROVIDERS` | `administrators` → Superuser | `/api/auth/headless/browser/v1/config` | Konto `admin` bleibt |
| Komga 1.30.2 | `SPRING_SECURITY_OAUTH2_CLIENT_*` | keine (Admin in der App vergeben) | `/api/v1/oauth2/providers` | erstes lokales Konto bleibt. Komga beendet sich, wenn das Portal beim Start fehlt |
| Actual Budget 26.12.0 | `ACTUAL_OPENID_*` | keine; der erste Portal-Nutzer wird Eigentümer | `/account/needs-bootstrap` | nur bei frischer Einrichtung automatisch; sonst `--erzwingen` |
| Readeck 0.23.6 | `READECK_AUTH_OIDC_PROVIDERS_PORTAL_*` | `administrators` → admin | Anmeldeseite enthält `/login/oidc` | lokales Konto der Einrichtung bleibt |
| Linkwarden 2.17.0 | `NEXT_PUBLIC_OIDC_ENABLED`, `OIDC_*` | keine | `/api/v1/auth/providers` nennt `oidc` | Konto der Einrichtung bleibt, Registrierung bleibt offen |
| Karakeep 0.35.0 | `OAUTH_*` (NextAuth-Anbieter `custom`) | keine; der erste Benutzer der Installation ist Administrator | `/api/auth/providers` nennt `custom` | Registrierung und Passwort-Anmeldung bleiben; `--lokal-aus` setzt `DISABLE_PASSWORD_AUTH` |
| Homebox 0.27.1 | `HBOX_OIDC_*` | keine | `/api/v1/status` (`oidc.enabled`) | Registrierung bleibt; lokale Anmeldung bleibt, `--lokal-aus` setzt `HBOX_OIDC_ALLOW_LOCAL_LOGIN=false` |
| Tandoor 2.7.9 | allauth `SOCIAL_PROVIDERS` + `SOCIALACCOUNT_PROVIDERS` (Wert ohne true/false/null, weil Tandoor ihn mit `ast.literal_eval` liest) | keine; neue Benutzer kommen als „user“ in Raum 1 (`SOCIAL_DEFAULT_ACCESS/GROUP`), nie als Administrator | Anmeldeseite `/accounts/login/` enthält `/accounts/oidc/portal/login/` | zuerst `/setup` (lokales Administratorkonto), das bleibt; Passwort-Anmeldung nicht abschaltbar |

**SSO möglich, nicht automatisiert** (Hinweistext in der Oberfläche): BookStack (`AUTH_METHOD=oidc` ersetzt die lokale Anmeldung ganz, kein Verknüpfen über die E-Mail-Adresse, Rollen nur über externe IDs an den Rollen in der Datenbank: eine Automatik sperrt das Administratorkonto aus), Wallos (Einstellungen nur in der Datenbank/Oberfläche), Beszel (PocketBase-Anbieter in der Datenbank), Gokapi (nur Konfigurationsdatei/Einrichtungsassistent), Memos (nur JSON-Konfigurationsdatei, keine Admin-Zuordnung), Nextcloud (App `user_oidc` per `occ app:install` aus dem App-Store, Gruppe `admin` ≠ `administrators`), Kavita (Datei + Datenbank), Audiobookshelf (nur Admin-API/Datenbank), FreshRSS (nur Debian-Image mit `mod_auth_openidc`, x86-64), Stirling-PDF (`SECURITY_OAUTH2_*`, beendet sich ohne Portal), Vaultwarden (`SSO_*`, braucht https-Adresse), PhotoPrism (`PHOTOPRISM_OIDC_*`, braucht https-Adresse), Trilium Next (`TRILIUM_OAUTH_*`, nur ein Benutzer), Wiki.js (nur in der Datenbank), OpenCloud (eigener IdP muss aus, Rollenzuordnung nur in `proxy.yaml`).

**Keine SSO-Unterstützung:** Firefly III (nur Proxy-Kopfzeile `remote_user_guard`), Seerr (Plex/Jellyfin/lokal), Jellyfin (nur ein archiviertes Plugin), Navidrome (nur Proxy-Kopfzeile), Uptime Kuma, sowie ohne OIDC: AdGuard Home, changedetection.io, CyberChef, Node-RED, ntfy, PrivateBin, qBittorrent, Syncthing, Transmission sowie rclone, Duplicati, Frigate, UrBackup, ClamAV, Baikal, Sonarr/Radarr/Lidarr/Prowlarr/Bazarr, Plex, JDownloader, SABnzbd, Aria2, Homepage, Speedtest Tracker, Healthchecks, wg-easy. Für jede steht in `meta.toml` (`no_sso`) ein Text, was stattdessen gilt (lokales Passwort setzen, nur im LAN).

## Notzugang, wenn das Portal ausfällt

Das Anpassungssystem sperrt nie die einzige Verwaltung: Apps mit einem Startkonto (Grafana, Miniflux, Gotify, Mealie, linkding, Paperless-ngx, Gitea, Forgejo) behalten die lokale Anmeldung. Wo die lokale Anmeldung aus ist (Vikunja bei Neuinstallation, oder auf Wunsch):

1. `sudo nasportal catalog postrun <app> --lokal-an` (braucht kein Portal-SSO), oder
2. in `/volume1/docker/<app>/anpassung.env` die Zeile der lokalen Abschaltung entfernen (Vikunja: `VIKUNJA_AUTH_LOCAL_ENABLED`, Gotify: `GOTIFY_LOCALAUTH_ENABLED`, Grafana: `GF_AUTH_DISABLE_LOGIN_FORM`, Miniflux: `DISABLE_LOCAL_AUTH`, Mealie: `ALLOW_PASSWORD_LOGIN`, Paperless: `PAPERLESS_DISABLE_REGULAR_LOGIN`, Gitea: `GITEA__service__ENABLE_PASSWORD_SIGNIN_FORM`, Forgejo: `FORGEJO__service__ENABLE_INTERNAL_SIGNIN`) und `docker compose up -d` im App-Ordner. Der nächste Nachlauf stellt sonst den Wunsch wieder her; vorher mit `--lokal-an` den Wunsch zurücknehmen.

## Vikunja: vorhandene Installation anpassen

Eine vorhandene Installation ohne `env_file` (zum Beispiel `/volume1/docker/vikunja`) wird so angepasst:

```
sudo nasportal catalog postrun vikunja
```

Der Lauf ersetzt `compose.yaml` durch die Vorlage (gleiches Image, Sicherung unter `admin.backup_dir`), ergänzt `.env` um `SSO_HOST`, legt `anpassung.env` an, trägt den Client `vikunja` im Anmeldedienst ein, startet Vikunja neu, prüft `/api/v1/info`, schaltet die Registrierung ab und lässt die lokale Anmeldung stehen (kein frischer Stand). Ein bereits registriertes lokales Konto wird bei der ersten Portal-Anmeldung übernommen, wenn die E-Mail-Adresse übereinstimmt (`EMAILFALLBACK`; die Portal-Adresse steht unter `[oidc] email_domain`/`[oidc.emails]`). Danach optional `--lokal-aus`.
