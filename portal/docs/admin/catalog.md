# App-Katalog: Aufbau, neue Apps, Übersicht

![App-Katalog: Aufbau, neue Apps, Übersicht](../bilder/de/dark/catalog.webp)

Der Katalog ist eine Sammlung von Docker-Compose-Vorlagen. Jede App ist ein Ordner `catalog/<id>/` im Quelltext des Portals; das Paket `nasportal` installiert ihn nach `/usr/share/nasportal/catalog/<id>/`, eine eingebaute Kopie dient als Rückfall (und im Mock-Modus). Bedienung für Anwender: [Katalog](../benutzerhandbuch/katalog.md). Anpassung (SSO, Zeitzone, Sprache): [Katalog-Apps anpassen](katalog-anpassung.md). HTTPS und Netze je App: [Gateway](gateway.md). Alle Konfigurationsschlüssel des Katalogs: [Konfiguration](../reference/config.md#catalog-und-gateway).

## Aufbau eines Vorlagenordners

| Datei | Pflicht | Inhalt |
|---|---|---|
| `meta.toml` | ja | Beschreibung, Image, Ports, Einstellungen (`[[env]]`), Anpassung (`[customization]`) |
| `compose.yaml` | ja | die Compose-Datei der App; Werte nur als `${VARIABLE}` aus `.env` |
| `icon.svg` | nein (fehlt bei einigen Apps) | Symbol der Karte, ausgeliefert über `GET /api/catalog/{id}/icon`; fehlt es, zeigt die Oberfläche ein neutrales Symbol |

Eine installierte App liegt in `<catalog.apps_dir>/<id>/` (Vorgabe `/volume1/docker/<id>`) mit `compose.yaml`, `.env` (erzeugte Geheimnisse, Modus 0600), den Datenordnern und der Markierung `.nasportal-catalog.json` (das Portal schreibt zusätzlich `.nasportal-katalog.json`; appupdate liest beide). **Nur Ordner mit der Markierung fasst das Portal wieder an** (Neuinstallation, Entfernen, Löschen, Update).

### Felder von `meta.toml`

| Feld | Pflicht | Bedeutung und Prüfung |
|---|---|---|
| `id` | ja | Ordnername; `[a-z0-9][a-z0-9-]{0,31}` |
| `name` | ja | Anzeigename |
| `description`, `description_en` | `description` ja | ein Satz für die Karte (Deutsch, Englisch) |
| `long_description`, `long_description_en` | nein | Text für die Detailansicht, Absätze durch Leerzeilen. Übliche Gliederung: Wofür, „Funktionen:“, „Hinweise:“ (RAM, Registrierung, Anmeldung). |
| `category` | ja (Konvention) | `Dateien`, `Haushalt`, `Medien`, `Netzwerk`, `Sicherheit`, `Spiele`, `Werkzeuge`; Oberflächentext, nicht übersetzt |
| `image` | ja | **feste Version**, `name:tag`, nie `:latest`; muss in `compose.yaml` als Zeile `image: <image>` vorkommen |
| `license`, `homepage` | ja (Konvention) | SPDX-Kennung und Projektseite |
| `web_port`, `web_scheme`, `web_path` | `web_port`, `web_scheme` ja, **außer** bei Apps mit `[service]` (dort verboten) | Port der Weboberfläche (muss unter `ports` als `tcp` stehen), `http` oder `https`, Pfad (Vorgabe `/`; z. B. `/web` bei Plex, `/admin/` bei Pi-hole) |
| `memory_mb` | ja (Konvention) | Arbeitsspeicher der App insgesamt (Summe aller Container); die Oberfläche zeigt ihn vor der Installation |
| `ports` | ja, nicht leer | `"8085/tcp"`; mit `@VAR` bindet der Port an die Adresse aus `.env` (z. B. `"53/udp@DNS_BIND"`). Jeder Port muss in `compose.yaml` veröffentlicht sein |
| `folders` | nein | Datenordner unterhalb des App-Ordners (einfache Namen) |
| `owner` | nein | `uid:gid` der Datenordner, wenn der Container nicht als root schreibt |
| `notice`, `notice_en` | ja (Konvention) | Hinweis vor der Installation: erste Anmeldung, Registrierung abschalten, Plattform („Läuft nicht auf 32-Bit-ARM.“) |
| `needs_ack` | nein | `true` = der Hinweis muss vor der Installation bestätigt werden (Apps ohne Anmeldung, DNS-Server, rechtlich heikle Werkzeuge) |
| `arch` | ja (Konvention) | Liste aus `amd64`, `arm64`, `armv7` (32-Bit-ARM, DS213j): für welche Prozessorarchitekturen es das Image gibt. Leer/fehlend = unbekannt, überall angeboten. Der Katalog zeigt Apps, die auf dem Gerät nicht laufen, ausgegraut mit Grund und verweigert die Installation (API: Fehler `invalid`). Das Portal kennt die Architektur aus `runtime.GOARCH` (`arm` = `armv7`); API: `host_arch` am Katalog, je App `arch` und `runs_here` |
| `[service]` | nein | Dienst ohne Weboberfläche (Spiele-Server), siehe „Apps ohne Weboberfläche“ |
| `[backup]` | nein | Rezept für eine konsistente Sicherung, siehe unten |
| `[progress]` | nein | Fortschrittszähler aus der Datenbank der App (Balken auf der Katalogseite), siehe „Fortschrittszähler“ |
| `[[env]]` | nein | eine Einstellung in `.env`: `name` (`[A-Z][A-Z0-9_]*`), `description`, entweder `generate` oder `default`, `show = true` zeigt den Wert einmal als Startpasswort |
| `[customization]` | nein | `sso` (`yes`, `manual`, `no`), `adapter`, `no_sso`/`no_sso_en` (was statt SSO gilt), `notice_sso`/`notice_sso_en` (ersetzt `notice`, solange SSO aktiv ist), `local_off = "new"` (lokale Anmeldung bei Neuinstallation abschalten) |

#### Rezept `[backup]` (konsistente App-Sicherung)

Kopia kopiert Dateien, während die App läuft; Datenbanken können dabei halb geschrieben sein. Das Rezept sagt `ananas-app-dump` (`/usr/lib/ananas/ananas-app-dump`, läuft vor dem Kopia-Lauf, siehe [Sicherung](backup-guide.md#konsistente-app-sicherung)), was zu tun ist. Nur Anzeige im Portal (Katalogseite, Zeile „Sicherung“); das Portal führt nichts aus.

| Schlüssel | Bedeutung |
|---|---|
| `dump_command` | Befehl, der den Dump auf die Standardausgabe schreibt (`pg_dumpall`, `mariadb-dump`). Mit `dump_service` läuft er per `sh -c` **im Container** (`docker compose exec -T`), ohne `dump_service` auf dem Host im App-Ordner; dort ersetzt `{out}` den Pfad der Ergebnisdatei (`sqlite3 db/x.db ".backup '{out}'"`) |
| `dump_service` | Compose-Dienst, in dem der Befehl läuft (muss in `compose.yaml` stehen); Umgebungsvariablen wie `$POSTGRES_USER` gelten im Container |
| `dump_needs` | Pfad im App-Ordner, der existieren muss, sonst wird übersprungen (`sqlite3` würde eine leere Datenbank anlegen) |
| `dump_file` | Name im Ordner `<app>/.ananas-dump/` (Vorgabe `dump.sql`, einfacher Dateiname) |
| `exclude` | Muster (wie `.gitignore`, relativ zum App-Ordner, kein `/` am Anfang, kein `..`, kein `!`) für Wiederherstellbares: Caches, Vorschaubilder, Transcodes, Suchindizes. Ergibt `<app>/.kopiaignore` (nur eine selbst erzeugte Datei, eine handgemachte bleibt) |
| `quiesce` | `none` (Vorgabe: Kopieren im Betrieb), `stop` (Container während des Kopierens anhalten, danach starten), `snapshot` (der Auftrag kopiert einen schreibgeschützten Btrfs-Snapshot, nichts anzuhalten; so bei der Sicherung der DS218+) |

Zusätzlich legt `nasportal catalog backup-sync` (läuft vor jedem Sicherungslauf als root) eine Kopie unter `/var/lib/ananas/app-recipes/<app>.recipe` an; `ananas-app-dump` liest bevorzugt diese root-eigene Kopie und führt nichts aus, was nicht root gehört oder von anderen beschreibbar ist. Das Portal schreibt das Rezept bei der Installation als `<app>/.ananas-backup` (einfache `schlüssel=wert`-Zeilen, damit die Shell es ohne TOML-Parser liest). Von Hand: `sudo nasportal catalog backup-sync` (macht `ananas-app-dump` selbst, wenn `nasportal` im Pfad ist). Ausgeschlossen wird nur, was die App von selbst neu aufbaut; die rohen Datenbankordner (z. B. `db/` bei PostgreSQL) bleiben im Kopieren, der Dump ist die zweite, konsistente Sicherung daneben.

#### Apps ohne Weboberfläche `[service]` (Spiele-Server)

Ein Spiele-Server hat keinen Webport, deshalb passt weder der Weblink noch das App-Gateway. Das Feld `[service]` beschreibt stattdessen die Ports, mit denen sich Spieler verbinden:

```toml
[service]
kind = "game"                      # "game" oder "service"

[[service.ports]]
proto = "tcp"                      # tcp oder udp
port = 25565
hint = "Spieler verbinden sich mit <NAS>:25565"      # eine Zeile, höchstens 200 Zeichen
hint_en = "Players connect to <NAS>:25565"
```

Regeln der Prüfung beim Laden: `kind` ist `game` oder `service`; mindestens ein Port; jeder Dienstport steht auch unter `ports` (gleiche Nummer und Protokoll, sonst wird er nicht in der Compose-Datei geprüft) und kommt nur einmal vor; `proto` ist `tcp` oder `udp`; die Hinweise sind einzeilig. **`web_port`, `web_scheme` und `web_path` dürfen nicht gesetzt sein**, ein Anpassungs-Adapter (`[customization] adapter`) ebenso nicht; `[customization] sso = "no"` mit `no_sso` bleibt Pflicht wie bei allen Vorlagen. `compose.yaml` darf `WEB_BIND`/`WEB_PORT` nicht verwenden (das Portal legt sie für diese Apps nicht an).

Was das Portal anders macht: Die Karte zeigt die Ports mit Protokoll und Hinweis, den Satz „Portfreigabe am Router nötig, wenn Spieler von außerhalb des Heimnetzes kommen“ und einen Link auf die Seite **Portfreigaben** statt „Öffnen“ und „Zugang…“ (Gateway). Bei der Installation wird das Gateway übersprungen (kein `WEB_BIND`, keine nginx-Datei), die Anpassung läuft ohne Adapter nur als Vermerk, und die App taucht nicht als Kachel mit Weblink in der App-Liste auf (`web_port` ist 0). `nasportal gateway apply <id>` lehnt solche Apps mit `invalid` ab. API: `GET /api/catalog` liefert je App `service: {kind, ports: [{proto, port, hint, hint_en}]}`; `web_port` ist 0, `web_scheme` und `web_path` sind leer.

Die mitgelieferten Spiele-Server (Kategorie *Spiele*): `minecraft-java` (TCP 25565), `minecraft-bedrock` (TCP und UDP 19132 und UDP 7551 für die Erkennung im Heimnetz; das Image nutzt NetherNet, der Verbindungsaufbau läuft über HTTP auf TCP 19132), `valheim` (UDP 2456 bis 2458, nur amd64), `terraria` (TCP 7777), `palworld` (UDP 8211, nur amd64, mindestens 8 GB RAM). Besonderheiten:

- **EULA** (Minecraft): Die Compose-Datei setzt `EULA=TRUE`; deshalb ist `needs_ack = true`, und der Hinweis nennt die EULA. Ohne bestätigten Hinweis installiert die API nicht.
- **Speichergrenze** (Minecraft Java): `MEMORY` ist der Java-Heap (Vorgabe `2G`), `MEMORY_LIMIT` die Grenze des Containers (`mem_limit`, Vorgabe `3g`, etwa 1 GB mehr). Beide stehen in `.env` und werden gemeinsam erhöht. Valheim und Palworld haben feste `mem_limit` in der Compose-Datei (6 g bzw. 10 g); Palworld braucht mindestens 8 GB, empfohlen sind 16 GB (die DS218+ hat 10 GB).
- **Sicherung:** Das Rezeptformat kennt nur *vor* dem Kopieren (`dump_command`), keinen Schritt danach. Minecraft Java und Palworld rufen deshalb über RCON `save-all flush` bzw. `save` auf (`dump_service`, Ergebnis in `.ananas-dump/`) und kopieren danach aus einem Btrfs-Snapshot (`quiesce = "snapshot"`); `save-off`/`save-on` (Schreiben anhalten und wieder aufnehmen) ist im Rezept nicht möglich. Die anderen sichern aus dem Snapshot ohne Speicherbefehl (Bedrock, Terraria) bzw. nehmen die Sicherungskopien des Images (`config/backups` bei Valheim). Die heruntergeladene Server-Software (Valheim `server/`, Palworld `steamapps`, `Engine`, `Pal/Content`, `Pal/Binaries`; Minecraft `logs`, `libraries`, `versions`) steht unter `exclude`, weil sie sich neu laden lässt.
- **RCON-Kennwort:** wird erzeugt (`generate = "password"`) und nur im Container genutzt; der RCON-Port wird **nicht** veröffentlicht.
- **Server- und Administratorkennwort** (Valheim, Terraria, Palworld) erscheinen einmal als Startpasswort.
- **Images** mit fester Version: `itzg/minecraft-server:2026.11.1-java25`, `itzg/minecraft-bedrock-server:2026.12.0`, `lloesche/valheim-server:sha-0ab6cdcc16dd` (das Projekt veröffentlicht nur `latest` und `sha-…`-Marken), `ryshe/terraria:vanilla-1.4.6.1`, `thijsvanloef/palworld-server-docker:v2.8.1-linux`. Plattformen laut Docker-Hub-Angaben. Das Bedrock-Image läuft auf arm64 nur über eine Emulation.

#### Fortschrittszähler `[progress]` (optional)

Manche Apps arbeiten nach dem Import lange im Hintergrund (Immich liest Metadaten, erkennt Gesichter, baut den Suchindex). `[progress]` nennt feste, **nur lesende** Abfragen, deren Ergebnis die Katalogseite als Zähler mit Prozentbalken zeigt („Fortschritt laufender Apps“).

```toml
[progress]
kind = "psql"                  # nur "psql" (PostgreSQL im Container)
container = "immich_postgres"  # Name des Containers
user = "postgres"
database = "immich"

[[progress.counter]]
id = "assets"                  # [a-z][a-z0-9_]*, je App einmalig, höchstens 8 Zähler
label = "Medien gesamt"
label_en = "Media total"
query = 'SELECT count(*) FROM asset WHERE "deletedAt" IS NULL'

[[progress.counter]]
id = "faces"
label = "Gesichter erkannt"
label_en = "Faces detected"
of = "assets"                  # Anteil an diesem Zähler (Prozentbalken); ohne `of` nur die Zahl
query = 'SELECT count(*) FROM asset a JOIN asset_job_status j ON j."assetId" = a.id WHERE a."deletedAt" IS NULL AND j."facesRecognizedAt" IS NOT NULL'
```

Regeln, die die Prüfung beim Laden der Vorlage durchsetzt (sonst wird die Vorlage abgelehnt): jede Abfrage ist **ein** `SELECT` ohne `;` und ohne Rückstrich, höchstens 1000 Zeichen und liefert **eine ganze Zahl**; Container, Benutzer und Datenbank sind einfache Namen; `of` verweist auf einen anderen Zähler derselben App. Es gibt keine Eingaben vom Aufrufer: Weder die Weboberfläche noch die API können eine Abfrage oder einen Containernamen mitgeben.

So läuft es: Der Root-Helfer (`app_progress.list`, nur lesend, ohne Audit-Eintrag) fragt Docker, ob ein Container dieses Namens im Compose-Projekt der App **läuft**. Nur dann (und nur dann) startet er je Zähler `docker exec -e PGOPTIONS="-c default_transaction_read_only=on" <container> psql -X -U <user> -d <database> -At -c <abfrage>` (ohne Shell; die Sitzung ist zusätzlich schreibgeschützt, Zeitgrenze 10 s je Abfrage). Das Ergebnis wird `[app_progress] cache_seconds` (30 s) zwischengespeichert, damit mehrere offene Seiten die Datenbank nicht belasten. Fehlgeschlagene Zähler zeigen „–“ und eine Zeile mit der ersten Fehlerzeile von `psql`. Ausschalten: `[app_progress] enabled = false` (Vorgabe `true`, das heißt nur „darf fragen“; ohne laufenden Container passiert nichts).

Das Compose-Projekt ist bei Katalog-Apps die App-ID. **Immich** ist keine Katalog-App (es läuft als eigenes Compose-Projekt `immich` unter `/volume1/docker/immich`); das Portal kennt dafür eine eingebaute Vorlage mit den vier Zählern **Medien gesamt**, **Metadaten gelesen** (`asset_job_status."metadataExtractedAt"`), **Gesichter erkannt** (`"facesRecognizedAt"`) und **Smart-Suche (CLIP)** (Zeilen in `smart_search`), jeweils für nicht gelöschte Medien (`asset."deletedAt" IS NULL`). Eine Katalogvorlage gleicher App-ID hätte Vorrang. Die Abfragen folgen dem Schema von Immich 1.13x/2.x; ändert Immich Tabellen- oder Spaltennamen, zeigt die Seite „Einige Zahlen konnten nicht gelesen werden“, und die Abfragen stehen in `internal/appprogress/appprogress.go`.

`generate` kennt `secret` (43 Zeichen), `password` (20 Zeichen), `hex32`, `uuid`, `hostname`, `lan_ip`, `tz`, `uid`, `gid`, `host_url:<port>`, `https_url:<port>` und `dir:<Kandidat>|<Kandidat>` (erster vorhandener Ordner; `./name` = unterhalb des App-Ordners).

Das Portal ergänzt jede Vorlage selbst um `WEB_BIND` und `WEB_PORT` (Adresse und Port der Weboberfläche; hinter dem Gateway `127.0.0.1:` und der interne Port) und bei Apps mit Adapter um `SSO_HOST`. Die Compose-Datei veröffentlicht den Webport deshalb als `"${WEB_BIND}${WEB_PORT}:<Containerport>"`.

!!! note "Schlüsselnamen"
    Die Schlüssel heißen `[customization]`, `no_sso`, `no_sso_en`, `local_off`; die Werte von `sso` heißen `yes`, `manual`, `no`.

## Katalogseite: Architektur, Sicherung, Auslastung

- **Architektur:** Apps, die auf diesem Gerät nicht laufen (`arch` ohne die Architektur des Geräts), stehen ausgegraut mit dem Grund („Läuft nicht auf diesem Gerät: Das Image gibt es für amd64, arm64, dieses Gerät ist armv7“); „Installieren“ ist gesperrt, und die API lehnt `POST /api/catalog/<id>/install` mit `invalid` ab. Apps ohne `arch` werden überall angeboten.
- **Fortschritt:** Über der Liste der installierten Apps stehen die Zähler laufender Apps mit `[progress]` (und Immich), alle 30 s aktualisiert (`GET /api/app-progress`).
- **Sicherung:** Jede installierte App zeigt „Sicherung: Datenbank-Dump + Ausschlüsse …“ aus dem Rezept `[backup]`, bei Dump-Apps das Ergebnis des letzten Laufs von `ananas-app-dump` (`<App>/.app-dump.json`). Nur Anzeige.
- **Spiele-Server:** Apps mit `[service]` zeigen Port, Protokoll und Hinweis statt eines Weblinks und haben kein Gateway („Zugang…“ fehlt).
- **Auslastung:** Laufende Apps zeigen zwei kleine Verläufe (Prozessor, Speicher, 3 Stunden), „Auslastung“ öffnet Diagramme für Prozessor, Speicher, Netzwerk und Laufwerk (1 Stunde bis 7 Tage). Die Werte stammen aus der Chronik (`app.<app>.cpu|mem|net_rx|net_tx|io_read|io_write`, jede Minute, Aufbewahrung wie alle Serien); ohne Chronik oder Hilfsdienst erscheint nichts bzw. ein Hinweis. Siehe `chronik/README.md`.

## Eine App hinzufügen

1. Ordner `portal/catalog/<id>/` anlegen, `meta.toml` und `compose.yaml` schreiben (am einfachsten von einer ähnlichen App kopieren). Die `id` muss dem Ordnernamen gleichen.
2. Image mit fester Version wählen und prüfen, ob es `amd64` (DS218+) und `armhf` (DS213j) gibt: `go run probe/regq.go check <image:tag>` im Ordner `appupdate/` zeigt Plattformen und Build-Datum, `go run probe/cfg.go <image:tag>` Ports, Volumes und Benutzer. Ergebnis in `arch` (z. B. `["amd64", "arm64"]`) und im `notice` festhalten („Läuft nicht auf 32-Bit-ARM.“); `TestEmbeddedArch` prüft, dass beides zusammenpasst. Wenn unsicher: nur `amd64` und `arm64` eintragen. Dann das Rezept `[backup]` ergänzen, wenn Datenbank und Datenordner der App sicher bekannt sind (`compose.yaml` lesen).
3. Optional `icon.svg` danebenlegen (Aufbau wie bei den vorhandenen, z. B. `catalog/vaultwarden/icon.svg`).
4. Prüfen: `make test` (der Test `TestEmbeddedTemplates` lädt alle Vorlagen und lehnt Verstöße ab, s. Checkliste). Mit `make mock` erscheint die App im Katalog des Mock-Modus.
5. Tabelle unten neu erzeugen: `python3 -I run/doku/katalog-tabelle.py` im Ordner `portal/`.
6. Paket bauen und installieren (`make deb`); danach `sudo systemctl restart nasportal`. `ananas-appupdate` erkennt eine neuere Vorlagen-Version (neues `image` in `compose.yaml`) und spielt sie nachts ein.
7. Soll die App SSO können: Adapter in `internal/catalog/adapters.go` ergänzen und `[customization] sso = "yes"` setzen; sonst `manual` oder `no` mit `no_sso`-Text. Ablauf und Regeln: [Katalog-Apps anpassen](katalog-anpassung.md). Ein Adapter ist Code, kein Vorlagenfeld.

## Checkliste für gute Vorlagen

Vom Test erzwungen (sonst wird die Vorlage beim Laden übersprungen und gemeldet):

- [ ] `id` gleich Ordnername, `name` und `description` gesetzt
- [ ] `image` mit fester Version (kein `:latest`), identisch in `compose.yaml`
- [ ] `restart: unless-stopped` und `mem_limit:` in jedem Dienst
- [ ] `web_scheme` ist `http` oder `https`, `web_port` steht unter `ports`, jeder Port ist in `compose.yaml` veröffentlicht (Apps mit `[service]`: stattdessen jeder `service.ports`-Eintrag steht unter `ports`, kein `web_*`)
- [ ] jede `${VARIABLE}` der Compose-Datei ist in `meta.toml` definiert; `generate` nur mit bekannten Erzeugern; `default` ohne Zeilenumbruch und `'`
- [ ] `folders` einfache Namen, `owner` als `uid:gid`
- [ ] bei `[customization]`: Wert von `sso` gültig, `no_sso` gesetzt bei `no` und `manual`, bei Adapter: `anpassung.env` als `env_file` und `${SSO_HOST}:host-gateway` unter `extra_hosts`

Aus Erfahrung (nicht automatisch geprüft):

- [ ] Port nicht in `catalog.reserved_ports` (22, 80, 443, 5000–5003, 8443, 9090 und weitere, siehe [Konfiguration](../reference/config.md#catalog-und-gateway)) und nicht doppelt zu einer anderen Vorlage; die Tabelle unten zeigt die vergebenen Webports
- [ ] Startpasswort der App entweder erzeugen (`generate`, `show = true`) oder im `notice` sagen, wie das erste Konto entsteht („gleich das Administratorkonto anlegen“)
- [ ] Registrierung: wenn offen, den Schalter nennen (`SIGNUPS_ALLOWED`, `DISABLE_SIGNUPS`)
- [ ] `memory_mb` ehrlich: Summe aller Container, nicht nur der Hauptdienst; `mem_limit` etwas darüber
- [ ] Datenbanken (`postgres`, `mariadb`, `redis` …) mit fester Hauptversion; `ananas-appupdate` hebt Hauptversionen nie von selbst an
- [ ] Datenordner auf dem Datenvolumen (Btrfs), damit der Wiederherstellungspunkt von `ananas-appupdate` greift; keine Nutzdaten in benannten Volumes ohne Not
- [ ] Apps ohne eigene Anmeldung: `needs_ack = true` und Hinweis „nur im LAN betreiben“
- [ ] `arch` gesetzt (im Zweifel `amd64`, `arm64`); `[backup]` nur mit sicher bekanntem Datenbankpfad; Plattform (32-Bit-ARM, nur amd64) und Hinweise auf HTTPS-Zwang (Vaultwarden, PhotoPrism) im `notice`
- [ ] englische Texte (`description_en`, `long_description_en`, `notice_en`) vollständig; Bezeichner und Schlüssel englisch
- [ ] Lizenz und Projektseite stimmen; Inhalte-Hinweis bei Download-Werkzeugen (Urheberrecht)

## Die Apps im Überblick

Die Tabelle ist erzeugt (`portal/run/doku/katalog-tabelle.py`, liest `catalog/*/meta.toml`); nicht von Hand ändern.
**Portal-SSO:** *ja (automatisch)* = ein Adapter richtet die Anmeldung über das Portal ein, *von Hand* = die App kann OpenID, die Einrichtung ist nicht automatisiert, *nein* = die App kann kein OpenID.
**Architekturen** stammt aus dem Feld `arch`; **32-Bit-ARM** (DS213j) heißt: `armv7` steht darin. Bei den meisten Apps ist `armv7` nur eingetragen, wo das Image sicher dafür gebaut wird (sonst im Zweifel *nein*). **Sicherung** zeigt das Rezept `[backup]`: *Dump* (Datenbank-Dump vor dem Kopieren), *Ausschluss* (Caches nicht sichern), *Stopp*/*Snapshot* (`quiesce`).

<!-- apps:start -->

Die Tabelle zeigt **102 Apps**. Portal-SSO: 16 automatisch, 19 von Hand, 67 nein. 32-Bit-ARM (armv7): 23 ja, 79 nein, 0 in der Vorlage nicht gesagt. Sicherungsrezept (`[backup]`): 63. Symbol (`icon.svg`) bei 82 von 102. Kategorien: Dateien 12, Haushalt 17, Medien 22, Netzwerk 17, Sicherheit 4, Spiele 5, Werkzeuge 25.

| App (`id`) | Kategorie | RAM (MB) | Portal-SSO | Architekturen | 32-Bit-ARM | Sicherung | Symbol | Webport / Dienstport | Ersetzt |
|---|---|---:|---|---|---|---|---|---:|---|
| DocuSeal (`docuseal`) | Dateien | 768 | von Hand | amd64, arm64 | nein | Dump | ja | 3045 | – |
| Duplicati (`duplicati`) | Dateien | 1024 | nein | amd64, arm64 | nein | – | ja | 8200 | Hyper Backup, Cloud Sync |
| File Browser (`filebrowser`) | Dateien | 128 | nein | amd64, arm64, armv7 | ja | – | ja | 8106 | File Station |
| Gokapi (`gokapi`) | Dateien | 128 | von Hand | amd64, arm64, armv7 | ja | Dump | nein | 53842 | Drive |
| Nextcloud (`nextcloud`) | Dateien | 1536 | von Hand | amd64, arm64 | nein | Dump, Ausschluss | ja | 8082 | Drive, Calendar, Contacts |
| OpenCloud (`opencloud`) | Dateien | 1024 | von Hand | amd64, arm64 | nein | – | nein | 9200 | Drive |
| PicoShare (`picoshare`) | Dateien | 128 | nein | amd64, arm64, armv7 | ja | – | nein | 4001 | – |
| rclone Cloud-Sync (`rclone`) | Dateien | 640 | nein | amd64, arm64 | nein | – | ja | 5572 | Cloud Sync |
| Restic REST Server (`restic-rest-server`) | Dateien | 128 | nein | amd64, arm64, armv7 | ja | – | nein | 8107 | Hyper Backup |
| Syncthing (`syncthing`) | Dateien | 256 | nein | amd64, arm64, armv7 | ja | – | ja | 8384 | Drive |
| Teedy (`teedy`) | Dateien | 768 | nein | amd64 | nein | Stopp | nein | 8120 | – |
| UrBackup (`urbackup`) | Dateien | 1024 | nein | amd64, arm64 | nein | Snapshot | nein | 55414 | Active Backup for Business |
| Actual Budget (`actual-budget`) | Haushalt | 512 | ja (automatisch) | amd64, arm64 | nein | Snapshot | ja | 5006 | – |
| Baikal (`baikal`) | Haushalt | 192 | nein | amd64, arm64 | nein | Dump | ja | 8101 | Calendar, Contacts |
| Beaver Habits (`beaverhabits`) | Haushalt | 128 | nein | amd64, arm64, armv7 | ja | – | nein | 8119 | – |
| Firefly III (`firefly-iii`) | Haushalt | 512 | nein | amd64, arm64 | nein | Dump | ja | 8097 | – |
| Grocy (`grocy`) | Haushalt | 256 | nein | amd64, arm64 | nein | – | ja | 9283 | – |
| Homebox (`homebox`) | Haushalt | 256 | ja (automatisch) | amd64, arm64 | nein | Dump | ja | 7745 | – |
| Joplin Server (`joplin-server`) | Haushalt | 768 | nein | amd64, arm64 | nein | Dump | ja | 22300 | Note Station |
| KitchenOwl (`kitchenowl`) | Haushalt | 256 | von Hand | amd64, arm64 | nein | Dump | ja | 8112 | – |
| Mealie (`mealie`) | Haushalt | 512 | ja (automatisch) | amd64, arm64 | nein | Dump | ja | 9925 | – |
| Memos (`memos`) | Haushalt | 256 | von Hand | amd64, arm64 | nein | Dump | ja | 5230 | Note Station |
| Paperless-ngx (`paperless-ngx`) | Haushalt | 1536 | ja (automatisch) | amd64, arm64 | nein | Dump, Ausschluss | ja | 8000 | – |
| Radicale (`radicale`) | Haushalt | 64 | nein | amd64, arm64 | nein | – | ja | 5232 | – |
| Immich (`immich`) | Medien | 4096 | nein (manuell) | amd64, arm64 | nein | Dump, Ausschluss | ja | 2285 | – |
| Tandoor Recipes (`tandoor`) | Haushalt | 768 | ja (automatisch) | amd64, arm64 | nein | Dump, Ausschluss | ja | 8109 | – |
| Trilium Next (`trilium`) | Haushalt | 512 | von Hand | amd64, arm64 | nein | Dump | ja | 8095 | Note Station |
| Vikunja (`vikunja`) | Haushalt | 256 | ja (automatisch) | amd64, arm64 | nein | Dump | ja | 3456 | – |
| Wallos (`wallos`) | Haushalt | 128 | von Hand | amd64, arm64, armv7 | ja | Dump | nein | 8282 | – |
| Wiki.js (`wikijs`) | Haushalt | 768 | von Hand | amd64, arm64 | nein | Dump | ja | 3034 | – |
| Audiobookshelf (`audiobookshelf`) | Medien | 256 | von Hand | amd64, arm64 | nein | Dump, Ausschluss | ja | 13378 | Audio Station |
| autobrr (`autobrr`) | Medien | 128 | von Hand | amd64, arm64, armv7 | ja | Dump | ja | 7474 | – |
| Bazarr (`bazarr`) | Medien | 384 | nein | amd64, arm64 | nein | Dump, Ausschluss | ja | 6767 | Video Station |
| Calibre-Web (`calibre-web`) | Medien | 256 | nein | amd64, arm64 | nein | Dump | ja | 8108 | – |
| Calibre-Web Automated (`calibre-web-automated`) | Medien | 512 | nein | amd64, arm64 | nein | Dump | ja | 8125 | – |
| Jellyfin (`jellyfin`) | Medien | 1536 | nein | amd64, arm64 | nein | Dump, Ausschluss | ja | 8096 | Video Station |
| Kavita (`kavita`) | Medien | 512 | von Hand | amd64, arm64 | nein | Dump, Ausschluss | ja | 8091 | – |
| Komga (`komga`) | Medien | 1024 | ja (automatisch) | amd64, arm64 | nein | Dump, Ausschluss | ja | 25600 | – |
| Lidarr (`lidarr`) | Medien | 512 | nein | amd64, arm64 | nein | Dump, Ausschluss | ja | 8686 | Audio Station, Download Station |
| Lyrion Music Server (`lyrion`) | Medien | 512 | nein | amd64, arm64, armv7 | ja | Ausschluss | ja | 9000 | Audio Station |
| MeTube (`metube`) | Medien | 512 | nein | amd64, arm64 | nein | – | ja | 8111 | Download Station |
| mStream (`mstream`) | Medien | 256 | nein | amd64, arm64 | nein | – | ja | 3043 | – |
| Navidrome (`navidrome`) | Medien | 192 | nein | amd64, arm64 | nein | Dump, Ausschluss | ja | 4533 | Audio Station |
| PhotoPrism (`photoprism`) | Medien | 2048 | von Hand | amd64, arm64 | nein | Dump, Ausschluss | ja | 2342 | Photos |
| PiGallery2 (`pigallery2`) | Medien | 512 | nein | amd64, arm64 | nein | Ausschluss | ja | 8118 | – |
| Pinchflat (`pinchflat`) | Medien | 512 | nein | amd64, arm64 | nein | – | nein | 8945 | Download Station |
| Plex Media Server (`plex`) | Medien | 2048 | nein | amd64, arm64 | nein | Ausschluss, Snapshot | nein | 32400 | Video Station, Audio Station |
| Prowlarr (`prowlarr`) | Medien | 384 | nein | amd64, arm64 | nein | Dump, Ausschluss | ja | 9696 | Download Station |
| Radarr (`radarr`) | Medien | 512 | nein | amd64, arm64 | nein | Dump, Ausschluss | ja | 7878 | Video Station, Download Station |
| Seerr (`seerr`) | Medien | 512 | nein | amd64, arm64 | nein | Dump | ja | 5055 | – |
| Sonarr (`sonarr`) | Medien | 512 | nein | amd64, arm64 | nein | Dump, Ausschluss | ja | 8989 | Video Station, Download Station |
| Tautulli (`tautulli`) | Medien | 256 | nein | amd64, arm64, armv7 | ja | Dump, Ausschluss | nein | 8181 | – |
| AdGuard Home (`adguard-home`) | Netzwerk | 128 | nein | amd64, arm64, armv7 | ja | – | ja | 3005 | DNS Server |
| Aria2 mit AriaNg (`aria2`) | Netzwerk | 128 | nein | amd64, arm64 | nein | – | nein | 8105 | Download Station |
| Beszel (`beszel`) | Netzwerk | 128 | von Hand | amd64, arm64, armv7 | ja | – | ja | 8090 | – |
| FlareSolverr (`flaresolverr`) | Netzwerk | 768 | nein | amd64, arm64 | nein | – | ja | 8191 | – |
| Gotify (`gotify`) | Netzwerk | 128 | ja (automatisch) | amd64, arm64, armv7 | ja | Dump | nein | 8088 | – |
| JDownloader 2 (`jdownloader2`) | Netzwerk | 1024 | nein | amd64, arm64 | nein | – | nein | 5800 | Download Station |
| LibreSpeed (`librespeed`) | Netzwerk | 128 | nein | amd64, arm64 | nein | – | ja | 8117 | – |
| ntfy (`ntfy`) | Netzwerk | 128 | nein | amd64, arm64, armv7 | ja | – | ja | 8089 | – |
| PairDrop (`pairdrop`) | Netzwerk | 128 | nein | amd64, arm64 | nein | – | nein | 3044 | – |
| Pi-hole (`pihole`) | Netzwerk | 256 | nein | amd64, arm64 | nein | Dump | ja | 8115 | DNS Server |
| qBittorrent (`qbittorrent`) | Netzwerk | 512 | nein | amd64, arm64 | nein | – | ja | 8086 | Download Station |
| SABnzbd (`sabnzbd`) | Netzwerk | 512 | nein | amd64, arm64 | nein | – | ja | 8098 | Download Station |
| SearXNG (`searxng`) | Netzwerk | 512 | nein | amd64, arm64, armv7 | ja | – | ja | 8123 | – |
| SmokePing (`smokeping`) | Netzwerk | 256 | nein | amd64, arm64 | nein | – | nein | 8116 | – |
| Stalwart Mail Server (`stalwart`) | Netzwerk | 600 | von Hand | amd64, arm64 | nein | Stopp | ja | 8080 (Web); IMAPS 993, Versand 587/465 nur an der LAN-Adresse, Port 25 nicht veröffentlicht | – |
| Speedtest Tracker (`speedtest-tracker`) | Netzwerk | 384 | nein | amd64, arm64 | nein | – | ja | 8102 | – |
| Transmission (`transmission`) | Netzwerk | 256 | nein | amd64, arm64 | nein | – | ja | 9091 | Download Station |
| wg-easy (`wg-easy`) | Netzwerk | 256 | nein | amd64, arm64 | nein | – | ja | 51821 | VPN Server |
| ClamAV (`clamav`) | Sicherheit | 3072 | nein | amd64, arm64 | nein | Ausschluss | nein | 3310 | Antivirus Essential |
| Frigate (`frigate`) | Sicherheit | 2048 | nein | amd64, arm64 | nein | Ausschluss | ja | 8971 | Surveillance Station |
| PrivateBin (`privatebin`) | Sicherheit | 128 | nein | amd64, arm64 | nein | – | ja | 8092 | – |
| Vaultwarden (`vaultwarden`) | Sicherheit | 128 | von Hand | amd64, arm64, armv7 | ja | Dump | ja | 8085 | – |
| Minecraft Bedrock Server (`minecraft-bedrock`) | Spiele | 1024 | nein | amd64, arm64 | nein | Ausschluss, Snapshot | ja | Spielport 19132/tcp+udp, Erkennung 7551/udp | – |
| Minecraft Java Server (`minecraft-java`) | Spiele | 3072 | nein | amd64, arm64 | nein | Dump, Ausschluss, Snapshot | ja | Spielport 25565/tcp | – |
| Palworld Server (`palworld`) | Spiele | 8192 | nein | amd64 | nein | Dump, Ausschluss, Snapshot | ja | Spielport 8211/udp (Ausschlüsse im Test geprüft) | – |
| Terraria Server (`terraria`) | Spiele | 1024 | nein | amd64, arm64 | nein | Snapshot | ja | Spielport 7777/tcp | – |
| Valheim Server (`valheim`) | Spiele | 4096 | nein | amd64 | nein | Ausschluss, Snapshot | ja | Spielport 2456/udp, 2457/udp, 2458/udp | – |
| Apprise API (`apprise-api`) | Werkzeuge | 128 | nein | amd64, arm64 | nein | – | nein | 8121 | – |
| BookStack (`bookstack`) | Werkzeuge | 768 | von Hand | amd64, arm64 | nein | Dump | ja | 6875 | – |
| ByteStash (`bytestash`) | Werkzeuge | 128 | von Hand | amd64, arm64, armv7 | ja | Dump | ja | 5100 | – |
| changedetection.io (`changedetection`) | Werkzeuge | 384 | nein | amd64, arm64 | nein | – | ja | 8094 | – |
| CyberChef (`cyberchef`) | Werkzeuge | 64 | nein | amd64, arm64 | nein | – | ja | 8093 | – |
| draw.io (`drawio`) | Werkzeuge | 512 | nein | amd64, arm64 | nein | – | ja | 8110 | – |
| ESPHome (`esphome`) | Werkzeuge | 1024 | nein | amd64, arm64 | nein | – | ja | 6052 | – |
| Forgejo (`forgejo`) | Werkzeuge | 512 | ja (automatisch) | amd64, arm64 | nein | Dump | ja | 3032 | Git Server |
| FreshRSS (`freshrss`) | Werkzeuge | 256 | von Hand | amd64, arm64 | nein | Ausschluss | ja | 8084 | – |
| Gitea (`gitea`) | Werkzeuge | 512 | ja (automatisch) | amd64, arm64 | nein | Dump | ja | 3031 | Git Server |
| Grafana (`grafana`) | Werkzeuge | 384 | ja (automatisch) | amd64, arm64, armv7 | ja | Dump | ja | 3030 | – |
| Healthchecks (`healthchecks`) | Werkzeuge | 384 | nein | amd64, arm64 | nein | Dump | ja | 8103 | – |
| Heimdall (`heimdall`) | Werkzeuge | 256 | nein | amd64, arm64 | nein | – | ja | 8114 | – |
| Homepage (`homepage`) | Werkzeuge | 256 | nein | amd64, arm64 | nein | – | nein | 3035 | – |
| Karakeep (`karakeep`) | Werkzeuge | 1536 | ja (automatisch) | amd64, arm64 | nein | Dump, Ausschluss | ja | 3041 | – |
| linkding (`linkding`) | Werkzeuge | 256 | ja (automatisch) | amd64, arm64 | nein | Dump | ja | 9092 | – |
| Linkwarden (`linkwarden`) | Werkzeuge | 2048 | ja (automatisch) | amd64, arm64 | nein | Dump | nein | 3036 | – |
| Miniflux (`miniflux`) | Werkzeuge | 256 | ja (automatisch) | amd64, arm64, armv7 | ja | Dump | ja | 8081 | – |
| Node-RED (`node-red`) | Werkzeuge | 256 | nein | amd64, arm64 | nein | – | ja | 1880 | – |
| Readeck (`readeck`) | Werkzeuge | 256 | ja (automatisch) | amd64, arm64 | nein | Dump | ja | 8104 | – |
| Shiori (`shiori`) | Werkzeuge | 128 | nein | amd64, arm64, armv7 | ja | Dump | ja | 8122 | – |
| SiYuan (`siyuan`) | Werkzeuge | 512 | nein | amd64, arm64, armv7 | ja | – | ja | 6806 | Note Station |
| Stirling-PDF (`stirling-pdf`) | Werkzeuge | 1024 | von Hand | amd64, arm64 | nein | Ausschluss | ja | 8087 | – |
| Uptime Kuma (`uptime-kuma`) | Werkzeuge | 256 | nein | amd64, arm64, armv7 | ja | Dump | ja | 3001 | – |
| Wallabag (`wallabag`) | Werkzeuge | 384 | nein | amd64, arm64, armv7 | ja | – | ja | 8113 | – |

<!-- apps:end -->

## Siehe auch

- [Zentrale Anmeldung (OIDC)](oidc.md) und [Zugriff auf Apps](app-access-policy.md)
- [Fehlersuche](troubleshooting.md): Port belegt, App antwortet nicht, Anpassung unvollständig

![App installieren](../bilder/de/dark/detail-katalog-installieren.webp)
