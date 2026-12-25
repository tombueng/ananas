# ananas-appupdate

Aktualisiert Docker-Compose-Projekte auf der NAS: nachts, mit Wiederherstellungspunkt der Daten und
automatischem Rückfall, wenn die neue Version nicht stabil läuft. Läuft als root, nur wo Docker läuft
(DS218+ und DS213j, Debian 13, `amd64` und `armhf`). Eine statische Go-Datei, keine Laufzeitpakete
außer `docker` (mit `compose`-Plugin), `btrfs-progs` (für Wiederherstellungspunkte) und `cp`.

## Was es prüft

Quellen:

* **Katalog-Apps** (Ordner mit `.nasportal-catalog.json`, unter `apps_dir`, Vorgabe `/volume1/docker`):
  eine neuere Vorlage im Katalog (`/usr/share/nasportal/catalog/<app>/compose.yaml`) oder ein neuer
  Digest zum Tag. Vorgabe: **auto**.
* **Weitere Projekte**, die als `[[project]]` in `/etc/ananas-appupdate/config.toml` stehen: neuer
  Digest zum Tag der compose-Datei. Vorgabe: **notify**. Was nicht eingetragen ist, wird nie angefasst.

Neue Versionen erkennt es ohne Herunterladen: `HEAD /v2/<repo>/manifests/<tag>` an der Registry (bei
Docker Hub zählt das nicht gegen die Pull-Grenze), verglichen mit den `RepoDigests` des laufenden
Containers. Ein anonymes Token holt es selbst; private Images kann es nicht prüfen (dann steht eine Notiz
im Status). Übersprungen werden Dienste mit `build:`, lokale Images ohne Registry und Images, die per
`@sha256:` festgenagelt sind.

Modi je Projekt: `auto` (aktualisieren), `notify` (nur Ereignis und Status), `off`.

## Ablauf in `auto`

1. **Vorprüfung.** Läuft das Projekt, gesund und (falls `web` gesetzt oder bei Katalog-Apps der Web-Port)
   antwortet es? Sonst nur melden: ein schon kaputtes Projekt wird nicht „repariert“. Angehaltene
   Projekte und Dienste bleiben angehalten.
2. **Wiederherstellungspunkt planen.** Die Datenordner stehen fest (siehe unten) und liegen alle auf Btrfs,
   ohne eigenes Subvolume darunter. Geht das nicht: nur melden.
3. Alte Image-IDs merken und mit einem Etikett `ananas-rueckfall/<projekt>-<n>:<zeit>` vor `docker image prune`
   schützen. Journal `/var/lib/ananas-appupdate/running.json` schreiben.
4. Bei neuer Katalogvorlage: `compose.yaml` ersetzen (alte Fassung unter
   `/var/lib/ananas-appupdate/backup/<projekt>/<zeit>/`).
5. `docker compose pull` der betroffenen Dienste (läuft die alte Version währenddessen weiter).
   Datenbank-Hauptversion prüfen (`PG_MAJOR` usw. des neuen Images); bei Abweichung abbrechen, nichts gestartet.
   Ist das neue Image für diese Plattform dasselbe, passiert nichts weiter.
6. `docker compose stop` (damit der Snapshot konsistent ist), dann je Subvolume
   `btrfs subvolume snapshot -r` nach `<Laufwerk>/.ananas/appupdate/<projekt>/<zeit>-<n>` (Verzeichnis 0700).
7. `docker compose up -d --no-build --pull never <vorher laufende Dienste>`.
8. **Prüfung**, höchstens `check_time` (Vorgabe 10 min): alle Dienste laufen, kein `unhealthy`, weniger als
   3 Neustarts, Web-Adresse antwortet (jede Antwort unter 500), und das alles mindestens `stable` (90 s) am Stück.
9. Erfolg: Ereignis `ok`, Wiederherstellungspunkt bleibt `keep_days` (14) liegen, dann wird er gelöscht.
   Fehlschlag: **Rückfall**: Projekt anhalten, den Fehlerzustand als zweiten Snapshot `…-fehlgeschlagen`
   festhalten (dieser wird nie automatisch gelöscht), die Datenordner aus dem Wiederherstellungspunkt
   zurückspielen (`cp -a --reflink=auto`), Etiketten und `compose.yaml` zurücksetzen, alte Version mit
   `--force-recreate` starten und prüfen. Die fehlgeschlagene Version (Digest) ist danach gesperrt, bis sie
   durch eine neuere ersetzt wird oder `ananas-appupdate unlock <projekt>` läuft.

**Absturz oder Stromausfall mitten drin:** das Journal bleibt liegen, `ananas-appupdate-fortsetzen.service`
(beim Start, nur wenn das Journal existiert) bzw. der nächste Lauf nimmt das Update zurück. Wurde die neue
Version noch nie gestartet, werden nur Etiketten und Datei zurückgesetzt und die alte Version gestartet.

**Nie automatisch:**

* Datenbank-Hauptversionen: Images von `postgres`, `mariadb`, `mysql`, `mongo`, `redis`, `valkey`, `influxdb` u. ä.:
  anderer Hauptzweig im Tag, oder ein Tag ohne feste Zahl (`latest`, `stable`), weil sich dahinter eine neue
  Hauptversion verbergen kann.
* Nextcloud: übersprungene Hauptversion.
* Herabstufung: ist der Tag im Projekt neuer als in der Vorlage, bleibt er.
* Nutzdaten löschen. Zurückgespielt werden nur ausdrücklich zum Projekt gehörende Datenordner; der Zustand
  vor dem Zurückspielen bleibt als Snapshot erhalten.

## Datenordner und Wiederherstellungspunkt

* Katalog-Apps: alle beschreibbaren Bind-Mounts im App-Ordner sowie benannte Volumes.
* Weitere Projekte: nur mit `data = [...]`. Jeder beschreibbare Ordner eines Containers muss in `daten` oder
  `exclude_data` stehen, sonst nur melden. In `exclude_data` gehören eingebundene Nutzdaten (Fotos, Freigaben,
  Eingangskörbe): sie werden nie zurückgespielt.
* Abgelehnt (nur melden) wird, wenn: ein Datenordner nicht auf Btrfs liegt (DS213j: ext4), ein eigenes
  Subvolume oder Dateisystem darunter hängt, der Datenordner den ganzen `apps_dir` enthält, oder ein anderer
  Container hineinschreibt.
* `/volume1/docker` ist ein einziges Subvolume. Der Snapshot enthält deshalb alle Projekte, zurückgespielt wird
  nur der Datenordner des einen Projekts. Das Verzeichnis `.ananas/appupdate` ist nur für root lesbar.

## Ergebnis

* Ereignis `update.app` an ananas-chronik (`POST http://unix/v1/events` am Socket
  `/run/ananas-chronik/api.sock`): `{"name","service","image","old","new","published","auto","result","text"}`.
  `result`: `ok`, `rolled_back`, `notify_only`, `error`. `published` ist das Build-Datum des neuen
  Images (Unix-Sekunden, aus der Image-Konfiguration an der Registry). Erreichbarkeit der Chronik ist nicht nötig:
  nicht zugestellte Ereignisse bleiben (höchstens 200) im Zustand und gehen beim nächsten Lauf nach.
  „Nur gemeldet“ kommt nur einmal je Version und Grund, nicht jede Nacht.
* Status `/run/ananas/app-update.json` (weltlesbar): `as_of`, `running`, `projects[]` mit `name`, `mode` (`auto|notify|off`), `source` (`catalog|config`),
  `result` (`current`, `updated`, `rolled_back`, `notify_only`, `error`, `off`, `idle`), `text`, `services[]` (`service`, `image`, `old`, `new`).

## Befehle

```
ananas-appupdate [-config datei] run [projekt…]      prüfen und nach Modus aktualisieren (Timer)
ananas-appupdate check [projekt…]                    nur ansehen, was passieren würde; ändert nichts
ananas-appupdate resume                               ein unterbrochenes Update zurücknehmen
ananas-appupdate unlock <projekt>                     gesperrte Version wieder zulassen
ananas-appupdate status                                Statusdatei anzeigen
```

systemd: `ananas-appupdate.timer` (täglich 03:30 + bis 20 min Streuung, nachholend),
`ananas-appupdate.service` (oneshot, `KillMode=mixed`, damit ein laufender Rückfall nicht abgeschossen wird),
`ananas-appupdate-fortsetzen.service` (beim Start, nur wenn ein Journal liegt).

## Konfiguration

CLI und Schlüssel sind englisch (`[[project]]` mit `folder`, `files`, `env_file`, `mode`, `data`, `exclude_data`, `check_time`; global `catalog_dir`, `catalog_mode`, `foreign_mode`, `state_dir`, `status_file`, `stable`, `interval`, `keep_days`; Modi `auto|notify|off`). Vollständige Liste: `portal/docs/reference/config.md` und `portal/docs/reference/cli.md`.

`/etc/ananas-appupdate/config.toml`, ohne Datei gelten die Vorgaben. Alle Schlüssel mit Erklärung in
`config.example.toml`; unbekannte Schlüssel sind ein Fehler (ein Tippfehler bei `exclude_data` soll nichts
verbreitern). Beispiel mit Begründung je Projekt: `beispiel-nas1.toml`.

## Bauen und prüfen

```
make test      # go vet + go test (Registry gegen httptest, Ablauf gegen gefälschtes docker/btrfs)
make deb       # dist/ananas-appupdate_<v>_{amd64,armhf}.deb
probe/echt/probe.sh   # echte Probe mit Docker und einem Btrfs-Abbild (sudo, kein Netz)
```

`probe/regq.go` und `probe/cfg.go` sind Hilfen zum Pflegen des Katalogs (`go run probe/regq.go tags <image>`,
`go run probe/regq.go check <image:tag>…` zeigt Plattformen und Build-Datum, `go run probe/cfg.go <image:tag>`
Ports, Volumes und Benutzer eines Images; nur Manifest und Konfiguration, keine Schichten).

## Grenzen

* Neue Versionen erkennt es nur zum selben Tag oder über den Katalog. Bei fest versionierten fremden Projekten
  (`paperless-ngx:3.0.5`) meldet es keine neueren Tags.
* Eine Datenbank-Hauptversion hebt man von Hand (Dump, neues Verzeichnis).
* Container-interner Zustand ohne Volume geht bei jedem Neuanlegen verloren (wie bei jedem `docker compose up`).
* Läuft ein Dienst im Host-Netz oder per macvlan, gibt es keine Web-Prüfung, nur „läuft stabil“ und Healthcheck.
