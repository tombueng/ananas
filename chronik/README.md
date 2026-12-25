# ananas-chronik

Zentrale Datenbank („Chronik“) für das selbstgebaute NAS: Messwerte der Maschine und der Dienste, Sicherungsläufe,
Update-Verlauf und Ereignisse beliebiger Apps. Ein Dienst, eine SQLite-Datei, eine kleine HTTP-Schnittstelle.
Referenz: `portal/docs/reference/cli.md` und `portal/docs/reference/config.md`. Die Oberfläche (nasportal) liest über den Socket.

* Go, statisch (`CGO_ENABLED=0`), SQLite über `modernc.org/sqlite`; amd64 und armhf (ARMv7 mit VFPv3, **ohne NEON**).
* Läuft als Benutzer `ananas-chronik`, ohne Rechte, stark abgeschottet (siehe `packaging/ananas-chronik.service`).
* Speicher: Ziel unter 30 MB (Go-Speichergrenze 24 MiB, `MemoryMax=96M`), Schreiben gesammelt alle 5 Minuten,
  eine Datenbankverbindung, Seiten-Cache 1 MB.

## Installation

```sh
# Paket aus der AnaNAS-Quelle (tools/apt-repo/apt-repo.sh) oder von Hand
sudo apt-get install ./ananas-chronik_0.2.0_amd64.deb      # DS213j: _armhf.deb
systemctl status ananas-chronik
sudo ananas-chronik api GET /v1/retention
```

Die Installation legt Benutzer und Gruppe an, erzeugt `/volume1/.ananas/chronik` (Besitzer `ananas-chronik`),
macht `/var/lib/kopia` und seine Dateien lesbar (0755/0644), trägt `nasportal` (falls vorhanden) in die Gruppe
`ananas-chronik` ein (und startet es neu, damit die Gruppe gilt) und schaltet den Dienst ein. Wo Docker läuft,
kommt `ananas-chronik-container.timer` dazu (Containernamen für die Prozessmessung, alle 5 Minuten, als root).

Dateien: `/usr/bin/ananas-chronik`, `/etc/ananas-chronik/config.toml` (Konffile), `/usr/lib/ananas-chronik/container-namen` (Skript, Name bleibt),
Units unter `/usr/lib/systemd/system/`. Daten `/volume1/.ananas/chronik/chronik.db` (+ `-wal`, `-shm`), bleiben auch
beim Entfernen und bei `purge` liegen.

Für **Sicherungen** braucht es `nasmelder` mit dem erweiterten `kopia-run` (schreibt `.runs` und `.run.json`).
Ohne das zeigt die Chronik laufende Sicherungen nur mit dem, was `nasmelder` bisher schon festhielt (Fortschritt,
Quelle).

## Aufruf

```
ananas-chronik [--config FILE] run                       Dienst (systemd)
ananas-chronik token new NAME | list | delete NAME       Fremd-Apps verwalten (als root oder Gruppe ananas-chronik)
ananas-chronik api METHOD PATH [JSON]                    Aufruf über den Socket, z. B. api GET /v1/backups
ananas-chronik version
```

## Schnittstelle

HTTP/JSON, Zeiten in Unix-Sekunden, Fehler `{"error": "..."}`. Über den Socket `/run/ananas-chronik/api.sock`
(Modus 0660, Gruppe `ananas-chronik`) gilt voller Zugriff. Über TCP (Vorgabe `127.0.0.1:8790`, weitere Adressen in
`tcp = [...]`) nur mit `Authorization: Bearer <token>`; ein Token darf nur Serien und Ereignisse mit dem Präfix
`app.<name>.` schreiben und lesen.

| Aufruf | Zweck |
|---|---|
| `POST /v1/points` `{"points":[{"series","t","value"}]}` | Messwerte schreiben (`t` fehlt = jetzt) → `{"accepted":n}` |
| `GET /v1/series?prefix=` | `{"series":[{"name","unit","first","last"}]}` |
| `GET /v1/points?series=a&series=b&from=&to=&step=` | `{"step":60,"series":{"a":[[t,mean,max],…]}}`, höchstens ~600 Punkte je Serie |
| `POST /v1/events` `{"kind","t","data":{}}` | Ereignis schreiben → `{"id":n}` |
| `GET /v1/events?kind=<prefix>&from=&to=&limit=` | `{"events":[{"id","t","kind","data"}]}`, neueste zuerst (Vorgabe 100, höchstens 1000) |
| `GET /v1/backups` | Aufträge mit Zustand, Fortschritt, Tagesübersicht (nur Socket) |
| `GET /v1/updates?from=&to=&limit=` | Update-Verlauf mit Statistik (nur Socket) |
| `GET/PUT /v1/retention` | Grenzen und Belegung (nur Socket) |
| `GET/POST/DELETE /v1/tokens` | Tokens der Apps (nur Socket); Löschen mit `{"name"}`, `?name=` oder `/v1/tokens/<name>` |

Grenzen je Token (Konfiguration `[limits]`): 1000 Punkte je Anfrage, 120 Anfragen und 3000 Punkte je Minute,
200 Serien, 5000 Ereignisse je Tag, Ereignisdaten höchstens 16 KiB. Namen: `[A-Za-z0-9._@:+-]`, höchstens 128
Zeichen.

Beispiel für eine App:

```sh
sudo ananas-chronik token new wetter        # zeigt das Token einmal an
curl -s -H "Authorization: Bearer $TOKEN" -d '{"points":[{"series":"app.wetter.temp","value":3.5}]}' http://127.0.0.1:8790/v1/points
```

Docker-Container erreichen den Host nicht über `127.0.0.1`: dafür die Adresse der Brücke eintragen
(`tcp = ["127.0.0.1:8790", "172.17.0.1:8790"]`). Fehlt eine Adresse beim Start, versucht der Dienst es jede Minute neu.

## Was gesammelt wird

* **System** (60 s): `sys.cpu`, `sys.load1`, `sys.mem_used`, `sys.swap`, `sys.temp.cpu`, `sys.disk.<dev>.temp`,
  `net.<if>.rx|tx` (B/s, echte Schnittstellen und `wg*`), `disk.<dev>.read|write` (B/s),
  `fs.root|volume1.used|free`.
* **Prozesse** (60 s): `proc.<unit>.cpu` (Prozent der **ganzen Maschine**) und `.mem` (Byte ohne freigebbaren
  Dateicache) je systemd-Dienst, Container und VM; nur die größten (`[processes]`). Container heißen nach ihrem
  Namen, wenn `ananas-chronik-container.timer` läuft, sonst `docker-<12 Zeichen>`; VMs `vm-<name>`.
* **VM-Speicher** (60 s, `[vms]`): `vm.<name>.mem_assigned` (Byte, was die VM vom Host bekommen hat, „actual“ des Ballons),
  `.mem_rss` (Byte, residenter Speicher des qemu-Prozesses auf dem Host) und `.mem_used` (Byte, was der **Gast** wirklich
  braucht: `available - usable` aus `virsh dommemstat`). `mem_used` gibt es nur, wenn der Gast Ballon-Statistiken meldet
  (virtio-Ballon mit Statistik-Intervall, z. B. `virsh dommemstat <vm> --period 30 --live`, dauerhaft `<stats period='30'/>`
  am `<memballoon>` der VM-Definition); ohne sie (oder bei über 5 min altem `last_update`) fehlt die Reihe, und es bleibt bei `mem_assigned`/`mem_rss`, erfunden wird
  nichts. Grund: `proc.vm-<name>.mem` (cgroup des qemu-Prozesses) wächst auf den zugewiesenen Speicher zu, weil der Gast freien
  Speicher als Dateicache nutzt, und sagt deshalb wenig über die Belastung aus. Der Dienst selbst fragt libvirt nicht; der
  Root-Hilfsdienst `container-namen` schreibt die Ausgabe von `virsh -r dommemstat` je laufender VM nach
  `/run/ananas-chronik-namen/vm-memstat.txt` (nur lesende Verbindung; ohne `virsh` keine Datei und keine Messung).
* **Energie** (`[power]`, Vorgabe an): liest `/run/ananas/power.json` (schreibt das Portal alle 30 s, siehe `portal/docs/admin/power.md`) und legt `power.watts`, `power.soc_watts` (W), `power.cost_day`, `power.app.<name>.watts` (geschätzter Anteil je Container, `vm-<name>`, `svc-<name>`) und `power.disk.<dev>.state` (0 aktiv, 1 Standby, 2 Schlaf) an. Gemessen wird hier nichts; eine Datei, die älter als 5 Minuten ist, wird ignoriert.
* **Apps** (60 s, `[apps]`): `app.<projekt>.cpu` (Prozent, 100 = ein voller Kern, wie `docker stats`), `.mem` (Byte ohne
  freigebbaren Dateicache), `.net_rx|net_tx` und `.io_read|io_write` (B/s), je Compose-Projekt (= Katalog-App, Summe
  über alle ihre Container; höchstens `max_count` = 64). Quellen sind dieselben wie bei `docker stats` (cgroup v2:
  `cpu.stat`, `memory.current`, `io.stat`; Netz aus `/proc/<pid>/net/dev` im Namensraum des Containers), aber ohne
  Docker-Aufruf: Der Dienst sieht fremde `/proc` nicht (`ProtectProc=invisible`), deshalb schreibt der Root-Hilfsdienst
  `ananas-chronik-container.timer` jede Minute `/run/ananas-chronik-namen/net.tsv` und alle 5 Minuten
  `container.tsv` (mit dritter Spalte Compose-Projekt). Ohne den Hilfsdienst gibt es keine Apps-Serien. Container
  im Host-Netz haben keine Netzwerkwerte. Das Portal zeigt sie auf der Katalogseite (Sparkline, Diagramme). Ein
  fremder Token `wetter` darf `app.wetter.*` schreiben: gleiche Namen wie eine Katalog-App vermeiden.
* **Sicherungen**: aus den Dateien von `kopia-run` (siehe `melder/packaging/kopia-run`). Je Lauf ein Ereignis
  `backup.run` und die Serien `backup.<job>.new_b|uploaded_b|total_b|duration_s`. Aufträge, Ziel
  und Termine kommen aus den systemd-Units `kopia-<job>.service|timer` (Beschreibung „Sicherung X (Kopia nach Y)“ oder „Backup X (Kopia to Y)“).
* **Updates**: `/var/log/apt/history.log*` → Ereignisse `update.package`. „Veröffentlicht“ = Datum des
  Changelog-Eintrags der Version; fehlt die Doku (DS213j: `path-exclude=/usr/share/doc/*`), die Zeit der `.deb` im
  apt-Cache bzw. die jüngste Änderungszeit der installierten Paketdateien (Debian begrenzt sie auf das
  Changelog-Datum, an beiden Geräten gegen die Changelogs geprüft). `update.app` schreibt `ananas-appupdate`.

### Sicherungen: Pause, Tempo, Restzeit

* `GET /v1/backups` meldet `"state":"paused"` und `paused_since` (Unix-s), solange die Marke
  `/var/lib/kopia/<job>.paused` (Inhalt Unix-Sekunden, von `ananas-backup pause`) existiert. Der Rest bleibt
  sichtbar: `start`, `finished_sources`, `total` und `current` (zuletzt laufende Quelle, letzter Stand aus dem beim Pausieren
  eingetragenen Lauf; `rate_bps` und `remaining_s` sind 0). `next` ist 0, der Zeitplan ruht.
* Tempo (`current.rate_bps`, Upload) und Restzeit der laufenden Quelle (`current.remaining_s`) rechnet die Chronik aus eigenen
  Proben der letzten 30 Minuten; Kopias Angabe „left“ wird nie gebraucht (sie fehlt, solange Kopia noch schätzt). Gab es im
  Fenster nur Übersprungenes, gilt die Messung seit Beginn der Quelle. `total.remaining_s` ist die grobe Restzeit des ganzen
  Laufs (Rest der Quelle plus `expected_b` minus Verarbeitetes, im Lesetempo der Quelle), nur wenn `expected_b` bekannt ist.

### Sicherungen: Menge, Tempo, Drossel

Zusätzlich zu den Feldern oben liefert `GET /v1/backups` je Auftrag (auch bei `pausiert` und nach Abbruch, Stand beim Anhalten):

* `total`: `expected_b` (Summe der Quellgrößen aus `/var/lib/kopia/<job>.sizes`; fertige Quellen zählen mit der tatsächlichen
  Größe aus `.done`; ohne Schätzung die Größen des letzten vollständigen Laufs), `expected_complete`, `backed_up_b`, `open_b`,
  `percent`, `uploaded_b`, `to_transfer_b_estimated` (offen × Anteil neuer Daten der fertigen Quellen, `null` wenn nicht
  ableitbar), `new_share`, `sources_done`, `sources_total`, `pass` (es gibt einen angefangenen Durchgang). `percent`, `open_b`
  und die Schätzung fehlen (`null`/0), solange nicht alle Quellgrößen bekannt sind.
* `sources`: eine Zeile je Quelle (`source`, `path`, `size_b` oder `null`, `backed_up_b`, `uploaded_b`, `percent`, `state`
  `done|running|halted|open`).
* `rate` (Byte/s, `null` = unbekannt): `mean_bps` (hochgeladen durch aktive Zeit des Durchgangs, ohne Pausen), `current_bps` (letzte
  5 min, beim Pausieren die 5 min davor) und `peak_bps` aus `net.<wg>.tx`, `remaining_s_rough` (Schätzung durch Durchschnitt), `active_s`, `since`.
  Die Schnittstelle folgt aus dem Ziel (`10.213.218.2` → `wg-nas2`, `.1` → `wg-nas1`), überschreibbar mit `[interfaces]`
  oder `interface` je `[[job]]`. Die Rate umfasst den ganzen Tunnelverkehr.
* `bandwidth`: aus `tc -j qdisc show dev <wg>` `throttle_bit_s` (`null` = ungedrosselt; `unthrottled_reason` `lan`, wenn der Timer
  `tunnel-drossel@<wg>.timer` läuft), `share_percent` und `schedule` aus `/etc/default/tunnel-drossel` (Vorgabe 50/80 %, 1–6 Uhr;
  Variablen `SHARE_DAY|SHARE_NIGHT|NIGHT_FROM|NIGHT_TO`),
  `limit_history` und `priority` (`kind` `none|classes|unknown`: nur die Warteschlange des Tunnels wird geprüft). Der Dienst braucht
  dafür `tc` (iproute2) und `AF_NETLINK` in der Unit.
* `rate_history`: Rate der letzten 24 h in 5-Minuten-Schritten, `points` = `[t, mean, peak]`.

Ohne die Dateien `.sizes`/`.done` fehlen nur die Größen („wird noch ermittelt“).

## Aufbewahrung

Rohwerte 31 Tage, 15-Minuten-Verdichtung (Mittel, Max) und Ereignisse bis zum maximalen Alter. Über der
Größengrenze (Datei samt WAL) fallen zuerst die ältesten Messwerte, dann die ältesten Ereignisse; der Platz wird
freigegeben (`incremental_vacuum`). Aufgeräumt wird 2 Minuten nach dem Start, stündlich und nach jeder Änderung.
Vorgaben 365 Tage und 10 GiB, gespeichert in der Datenbank (nicht in `config.toml`).

## Fehlersuche

* `journalctl -u ananas-chronik` – Fehler beim Lesen einzelner Quellen stehen dort, der Dienst läuft weiter.
* „service not reachable“ bei `ananas-chronik api …`: läuft er? Aufruf als root oder Mitglied der Gruppe.
* Sicherungen leer: `ls -l /var/lib/kopia` (muss 0755 sein) und `systemctl cat kopia-<auftrag>.service`
  (Beschreibung „Sicherung … (Kopia nach …)“ oder „Backup … (Kopia to …)“).
* Prozesse ohne Containernamen: `systemctl status ananas-chronik-container.timer`, `/run/ananas-chronik-namen/container.tsv`.

## Entwicklung

```sh
make test        # go vet, go test (inkl. echtem kopia-run mit Ersatz-kopia)
make debs        # dist/ananas-chronik_<v>_amd64.deb und _armhf.deb
```

Version: `var version` in `cmd/ananas-chronik/main.go` und erster Eintrag von `packaging/debian/changelog`.
Temporäre Dateien liegen in `build/tmp`.

## English summary

ananas-chronik is a small Go service that stores system/process metrics, backup runs and update history from the
apt logs in one SQLite database (WAL, raw data 31 days, 15-minute rollups, limited by age and size; defaults 365 days
and 10 GiB). JSON over a Unix socket gives full access (used by nasportal); an optional TCP listener serves other apps
with per-app bearer tokens limited to the namespace `app.<name>.`. Install the `.deb`, check
`ananas-chronik api GET /v1/retention`. Backup runs need `kopia-run` from nasmelder.
