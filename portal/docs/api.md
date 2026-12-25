# API mit Beispielen

Diese Seite zeigt **Anfragen und Antworten an Beispielen**. Die vollständige Liste aller Routen mit Zweck und Zugriffsklasse steht in der [Routenreferenz](reference/api.md); sie ist aus dem Quelltext erzeugt und maßgeblich.

!!! note "Namen"
    Pfade, Query-Parameter, JSON-Felder und Aufzählungswerte sind englisch (`/api/catalog`, `/api/tunnel-access`, `/api/processes`). Ältere deutsche Pfade antworten weiter über denselben Handler mit den Kopfzeilen `Deprecation: true` und `Link: <neuer Pfad>; rel="successor-version"`. Antworten tragen nur die englischen Feldnamen.

## Grundregeln in Kürze

Alle Endpunkte liegen unter `/api/` und sprechen JSON (UTF-8, Anfragekörper höchstens 64 KiB, unbekannte Felder werden abgelehnt). Vollständige Regeln: [Gemeinsame Regeln](reference/api.md#gemeinsame-regeln).

* **Anmeldung:** `POST /api/login` setzt das Sitzungs-Cookie `nasportal_sid` (mit TLS `__Host-nasportal_sid`, `HttpOnly`). Nur Mitglieder von `[auth] admin_groups` bekommen eine Sitzung. Alle Routen außer `/api/meta`, `/api/login`, `/api/login/totp` und den OIDC-Endpunkten verlangen sie, sonst `401`.
* **CSRF:** Jede Anfrage außer `GET`/`HEAD` braucht `X-CSRF-Token` (Wert `csrf` aus der Anmeldung oder `GET /api/session`); fremde `Origin`/`Sec-Fetch-Site` werden mit `403` abgelehnt.
* **Fehler:** `{"error": "<Text>", "code": "<Kennung>"}`; Kennungen `invalid` (400), `unauthenticated`/`bad_credentials`/`bad_code`/`ticket_invalid` (401), `denied`/`csrf`/`totp_setup_required`/`totp_required` (403), `notfound` (404), `busy`/`conflict` (409), `ratelimit` (429, mit `Retry-After`), `unavailable` (503).
* **Lange Vorgänge** laufen als Job: Die Antwort nennt die Kennung (`job` bzw. `ref`), die Ausgabe kommt über `GET /api/jobs/{id}` und `…/events`.
* **Aktivität:** nur ändernde Anfragen und solche mit `X-User-Activity: 1` verlängern die Sitzung.

Die Beispiele nutzen `curl -k` (selbstsigniertes Zertifikat); mit dem Let's-Encrypt-Zertifikat von `nas.example.org` entfällt `-k`.

```bash
B=https://nas:5001
curl -k -c jar -H 'Content-Type: application/json' \
     -d '{"username":"admin","password":"…"}' $B/api/login
# → {"csrf":"…","expires":1795830000,"idle_minutes":60,"user":"admin","remember":false}
CSRF=…   # Wert aus der Antwort
```

## Anmeldung mit Zwei-Faktor-Code

```
POST /api/login {username, password, remember?, target?}
 ├─ 200 {csrf, user, …}                                   → angemeldet
 ├─ 200 {csrf, user, …, "totp_setup_required": true}      → eingeschränkte Sitzung: nur TOTP einrichten
 ├─ 200 {"totp_required": true, "ticket": "…", "expires_in": 180, "methods": ["totp","passkey"]}
 │      POST /api/login/totp {ticket, code, trust_device?, remember?, target?}
 │       ├─ 200 {csrf, user, …, "factor": "totp"|"recovery"|"device", "recovery_left": 9, "redirect"?}
 │       ├─ 401 {"code": "bad_code"}        falscher Code (höchstens 5 je Ticket)
 │       ├─ 401 {"code": "ticket_invalid"}  Ticket abgelaufen (3 min) oder verbraucht → zurück zum Passwort
 │       └─ 429 {"code": "ratelimit", "retry_after": 300}
 └─ 401 bad_credentials | 429 ratelimit
```

* Das Ticket ist 3 Minuten gültig und an die IP gebunden. Ein Browser mit gültigem Cookie `nasportal_device` (vertrautes Gerät) bekommt statt `totp_required` sofort die Sitzung mit `"factor": "device"`.
* `code` darf Leerzeichen enthalten; Wiederherstellungscodes haben die Form `k7m2q-x9wfa`.
* Mit `"remember": true` endet die Sitzung erst nach `[auth] remember_days` ohne Nutzung (Vorgabe 30), spätestens nach `remember_max_days` (365). Sitzungen überstehen einen Neustart des Portals.
* Einrichten: `POST /api/account/totp/start` liefert `secret`, `uri` (otpauth) und `svg` (QR-Code), `POST /api/account/totp/confirm {"code"}` erst danach die `recovery_codes` (nur in dieser Antwort). Abschalten: `POST /api/account/totp/disable {"password","code"}`. Gerät und Codes verloren: `sudo nasportal totp-reset <user>`.
* Passkeys (nur mit `[auth] passkeys = true`, [Handbuch](admin/passkeys.md)): `POST /api/login/passkey/start {username? | ticket?}` liefert Optionen für `navigator.credentials.get()`, `POST /api/login/passkey/finish {id, client_data_json, authenticator_data, signature, user_handle?, ticket?, target?, remember?}` die Sitzung (`"factor": "passkey"`). Binärwerte sind base64url. Mit Ticket ist der Passkey der zweite Faktor, ohne Ticket ersetzt er das Passwort und braucht Benutzerprüfung (401 `passkey_needs_uv`). Verwalten: `GET /api/account/passkeys`, `POST …/register/start` und `…/register/finish`, `POST …/{id}/rename`, `POST …/{id}/remove`. Alle Geräte verloren: `sudo nasportal passkey-reset <user>`.
* Vertraute Geräte: `GET /api/account/devices`, `POST /api/account/devices/{id}/remove`, `POST /api/account/devices/remove-all`; andere Konten unter `/api/accounts/users/{name}/devices…`.

Für nginx `auth_request` und Rückleitung der Anmeldeseite: [Anmeldung für andere Web-Apps](admin/index.md#anmeldung-fur-andere-web-apps-nginx-auth_request) (`GET /api/auth/verify`, `GET /api/auth/target?target=`).

## System und Live-Werte

```
GET /api/meta          (ohne Anmeldung)
{"product":"nasportal","version":"0.34.0","title":"nas1","hostname":"nas1","theme":"auto",
 "language":"de","mock":false,"model":"DS218+","remember_days":30,"trust_device_days":365}
```

```
GET /api/system
{"title":"nas1","interval":2,"mock":false,
 "info":{"hostname":"nas1","os":"Debian GNU/Linux 13 (trixie)","arch":"amd64","cores":2,"uptime":285120.5,
         "load":[0.21,0.33,0.24],"cpu":7.5,"mem":{"total":10737418240,"used":3650722201,"available":7086696039},
         "interfaces":[{"name":"eth0","up":true,"speed_mbps":1000,"rx":81234,"tx":30311}]},
 "history":{"t":[…],"cpu":[…],"mem":[…],"rx":[…],"tx":[…]}}
```

Einheiten: Bytes, Bytes/s, Sekunden, Prozent. `history` hält bis zu 180 Werte (6 Minuten). Längere Verläufe: `GET /api/history?metric=<liste>&range=1h|6h|24h|48h|7d|30d` (Ressourcenverlauf des Portals) und `GET /api/chronik/points` (bis ein Jahr, siehe unten).

```
GET /api/events                    (Server-Sent Events, höchstens 16 Verbindungen)
event: sample    data: {"t":1795800004,"cpu":8.2,"mem_used":…,"load":[…],"uptime":…,"net":{"eth0":{"rx":79000,"tx":31000}}}   alle 2 s
event: hardware  data: {"available":true,"model":"DS218+","stale":false,"state":{…}}                                       bei Änderung
event: logout    data: {}                                                                                              Sitzung abgelaufen
```

Mit `?range=24h|7d|30d` liefert dieselbe Route die Ereignis-Zeitleiste als JSON (auch als `GET /api/timeline`).

```bash
curl -k -b jar -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' \
     -d '{"command":"fan","value":40}' $B/api/hardware        # Lüfter fest auf 40 % (15–99); "auto", "beep", "led-test"
# → {"command":"fan 40","ok":true}
```

## App-Katalog

```
GET /api/catalog
{"available":true,"apps_dir":"/volume1/docker","apps":[
  {"id":"vaultwarden","name":"Vaultwarden","description":"…","description_en":"…","long_description":"…","long_description_en":"…",
   "category":"Sicherheit","synology":"","image":"vaultwarden/server:1.37.5","web_port":8085,"web_path":"/","web_scheme":"http",
   "memory_mb":128,"license":"AGPL-3.0-only","ports":["8085/tcp"],"folders":["data"],"sso_support":"manual",
   "needs_ack":false,"installed":false,"data_present":false,"running":0,"containers":0,"conflicts":[]}]}
```

`installed` = vom Katalog angelegt; `data_present` = App-Ordner vorhanden; `conflicts` nennt belegte oder reservierte Ports und fremde Ordner. Das Symbol liefert `GET /api/catalog/{id}/icon` (SVG, `icon.svg` der Vorlage). Aufbau der Vorlagen und die Liste aller Apps: [App-Katalog](admin/catalog.md).

```bash
curl -k -b jar -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' \
     -d '{"accept_notice":true}' $B/api/catalog/vaultwarden/install
# → {"job":"20260101-060231-d45035916781","target":"/volume1/docker/vaultwarden"}
curl -k -b jar -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' \
     -d '{"delete_data":false}' $B/api/catalog/vaultwarden/remove                          # Daten löschen nur mit {"delete_data":true,"confirm":"<id>"}
curl -k -b jar -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' \
     -d '{"local_off":false}' $B/api/catalog/vaultwarden/customization                      # Anpassung erneut ausführen
```

Fehler bei der Installation: `400` (Hinweis nicht bestätigt), `404` (nicht im Katalog), `409` (bereits installiert, fremder Ordner, Port belegt).

## Sicherung, Chronik, Meldungen

```bash
curl -k -b jar $B/api/backup                                    # eingehende Sicherungen (Größe, Schlüssel, letzte Anmeldung)
curl -k -b jar $B/api/chronik/backups                           # ausgehende Aufträge: Zustand, Fortschritt, Tempo, Drossel
curl -k -b jar -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' -d '{}' \
     $B/api/backup/nach-nas2/pause                           # … /resume setzt fort ({"ok":true})
curl -k -b jar "$B/api/chronik/points?series=sys.cpu&series=sys.mem_used&from=1795700000&to=1795800000&step=900"
curl -k -b jar "$B/api/chronik/events?kind=update.&limit=50"
```

Die Chronik-Routen reichen die Antwort von `ananas-chronik` durch (Zeiten in Unix-Sekunden). Ist der Dienst nicht erreichbar, antworten lesende Routen `200 {"available": false, "reason": "off|missing|denied|unreachable"}`, ändernde `503`. Query-Namen sind `from`, `to`, `series`, `step`, `kind` (alt `von`, `bis`, `serie`, `schritt`, `art`); Namen dürfen nur `A–Z a–z 0–9 _ . : @ \ / -` enthalten. Zustände der Aufträge: `running`, `waiting`, `error`, `never`, `paused`. Die Schnittstelle des Dienstes selbst steht in der [Befehlszeilenreferenz](reference/cli.md#schnittstelle-der-chronik); Aufbewahrung und Tokens: `GET/PUT /api/chronik/retention`, `GET/POST/DELETE /api/chronik/tokens`.

```bash
curl -k -b jar $B/api/notifications                              # Zustand von Pulse (state.json)
curl -k -b jar -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' \
     -d '{"channel":"ntfy"}' $B/api/notifications/test          # Testnachricht; Kanäle: Pulse-Kanäle
```

Kanäle (ntfy, Mail, Webhook, Syslog) und ihre Einstellungen: [Pulse-Kanäle](admin/pulse-channels.md).

## Benutzer, Herkunft, Tunnelzugang, Gateway

| Aufgabe | Aufruf (Auswahl) |
|---|---|
| Benutzer anlegen, Passwort, sperren, Gruppen, SSH, löschen | `POST /api/accounts/users`, `POST /api/accounts/users/{name}/{action}` mit `password`, `lock`, `groups`, `ssh`, `delete` |
| Anmeldeherkunft je Benutzer | `GET /api/origin`, `POST /api/accounts/users/{name}/origin` (`lan`, `tunnel`, `internet`, feste Adressen) |
| Tunnelzugang der Station | `GET /api/tunnel-access`, `POST /api/tunnel-access/preview`, `…/apply` (Rückfall-Timer), `…/confirm`, `…/revert`, `…/prepare`; Stufen `backup_only`, `portal_and_apps`, `all` |
| Gateway (nginx vor Apps und VMs) | `GET /api/gateway`, `POST /api/gateway/services`, `…/services/{id}/remove`, `…/services/{id}/test`, `…/preview`, `…/defaults` |
| Anmeldedienst (OIDC-Clients) | siehe [Zentrale Anmeldung](admin/oidc.md); Zugriffsregeln je App (`allowed_users`, `mfa`, `mfa_origins`): [Zugriff auf Apps](admin/app-access-policy.md) |
| Updates | `GET /api/updates`, `GET /api/updates/images`, `POST /api/system/upgrade`, `GET /api/packages/changelog?name=&arch=&from=&to=` |

Änderungen, die den Zugang verändern können (Netzwerk, Tunnelzugang), laufen mit Bestätigung und automatischem Rückfall nach `confirm_seconds` (90 s); die Bestätigung kommt von der neuen Adresse aus.

## Zentrale Anmeldung (OIDC) für Apps

Nur für Apps, nicht für die Oberfläche; die Endpunkte liegen außerhalb von `/api/` und gibt es nur bei gesetztem `[oidc] issuer`. Einrichtung, Muster in Rücksprungadressen, öffentliche Clients (`public = true`, PKCE Pflicht) und Fehlersuche: [Zentrale Anmeldung (OIDC)](admin/oidc.md).

```bash
curl -s -u immich:"$(sudo cat /etc/nasportal/oidc/immich.secret)" \
     -d grant_type=authorization_code -d code=… -d redirect_uri=http://nas1:2283/auth/login \
     https://nas.example.org:5001/oidc/token
# → {"access_token":"…","token_type":"Bearer","expires_in":3600,"id_token":"eyJ…","scope":"openid email profile"}
curl -s -H "Authorization: Bearer …" https://nas.example.org:5001/oidc/userinfo
# → {"sub":"alice","preferred_username":"alice","email":"…","email_verified":true,"groups":["users","administrators"]}
```

Das ID-Token trägt `amr`: `["pwd","otp"]`, `["pwd","trusted_device"]` oder `["pwd"]`. Hat ein Client `mfa` gesetzt (`always` oder `from_origins`) und fehlt der zweite Faktor, leitet `/oidc/authorize` zur Anmeldung mit erneutem Code um (Schritt „step-up“). Fehler: `{"error":"invalid_grant","error_description":"code expired"}` mit `400`; `invalid_client` und `invalid_token` mit `401`; `429` mit `Retry-After`.

## Chronik für Fremd-Apps (TCP, Bearer-Token)

Apps schreiben Messwerte und Ereignisse direkt an `ananas-chronik` (Vorgabe `127.0.0.1:8790`, aus Docker-Containern die Adresse der Brücke). Ein Token darf nur Serien und Ereignisse mit dem Präfix `app.<name>.` schreiben und lesen; anlegen mit `sudo ananas-chronik token new <name>` (wird einmal angezeigt).

```bash
curl -s -H "Authorization: Bearer $TOKEN" \
     -d '{"points":[{"series":"app.wetter.temp","value":3.5}]}' http://127.0.0.1:8790/v1/points
curl -s -H "Authorization: Bearer $TOKEN" \
     -d '{"kind":"app.wetter.alarm","data":{"text":"Frost"}}' http://127.0.0.1:8790/v1/events
```


## Hinweise

* Die Spalte „Sitzung“ der Referenz gilt für **jeden** Administrator; Rollen mit eingeschränkten Konten gibt es nicht ([Zugriff auf Apps](admin/app-access-policy.md)).
* Die Beispielwerte sind gekürzt; maßgeblich sind die Antworten einer laufenden Version (`nasportal --mock` liefert Beispieldaten ohne NAS).
