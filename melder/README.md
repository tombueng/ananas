# nasmelder

*Deutsch – [English version below](#english)*

nasmelder überwacht eine selbst gebaute NAS (entwickelt für ein DS218+ mit Debian 13) und meldet Probleme per **ntfy**, **E-Mail**, **Webhook** und **Syslog**, ohne dass ein Browser offen sein muss. Er ist der Ersatz für die Benachrichtigungen eines Hersteller-NAS (Plattenprobleme, volle Platte, Updates, Sicherung). Zusätzlich schreibt er den aktuellen Zustand aller Prüfungen als JSON, damit die Weboberfläche **nasportal** ihn anzeigen kann.

- eine statische Go-Binärdatei, nur Standardbibliothek plus `github.com/BurntSushi/toml`
- Speicherbedarf im Betrieb rund 10 MB (gemessen, siehe [Speicher](#speicher-und-sicherheit))
- meldet nur **Zustandswechsel** (neu, verschlimmert, gebessert, behoben) plus Erinnerungen
- Ruhezeit für Warnungen; Kritisches kommt immer sofort
- Lizenz GPL-3.0-or-later

## Inhalt

1. [Installation](#installation)
2. [Befehle](#befehle)
3. [Konfiguration](#konfiguration)
4. [Die Prüfungen](#die-prüfungen)
5. [Wann gemeldet wird](#wann-gemeldet-wird)
6. [ntfy einrichten](#ntfy-einrichten)
7. [E-Mail einrichten](#e-mail-einrichten) (danach: [Webhook und Syslog](#webhook-und-syslog), [Wiederherstellungsprobe](#wiederherstellungsprobe))
8. [Zustand für die Weboberfläche](#zustand-für-die-weboberfläche-statejson)
9. [Speicher und Sicherheit](#speicher-und-sicherheit)
10. [Fehlersuche](#fehlersuche)
11. [Entwicklung](#entwicklung)

## Installation

```sh
make deb                                   # baut dist/nasmelder_0.3.0_amd64.deb
scp dist/nasmelder_0.3.0_amd64.deb nas1:
ssh nas1 sudo apt install ./nasmelder_0.3.0_amd64.deb
```

Das Paket installiert

| Datei | Zweck |
|---|---|
| `/usr/bin/nasmelder` | Programm |
| `/etc/nasmelder/config.toml` | Konfiguration (conffile, wird bei Updates nicht überschrieben) |
| `/usr/lib/systemd/system/nasmelder.service` | gehärteter Dienst |
| `/usr/share/doc/nasmelder/` | diese Anleitung, Beispielkonfiguration, Lizenz |

Der Dienst wird bei der Erstinstallation aktiviert und gestartet. Solange kein Kanal eingerichtet ist, schreibt er Meldungen nur ins Journal (`journalctl -u nasmelder`) und den Zustand nach `/run/nasmelder/state.json`.

Empfohlene Pakete: `smartmontools` (SMART), `btrfs-progs` (Btrfs). Docker und libvirt werden genutzt, wenn vorhanden.

Erster Test nach der Installation:

```sh
sudo nasmelder check          # alle Prüfungen einmal, Ausgabe im Terminal, nichts wird gesendet
```

## Befehle

| Befehl | Wirkung |
|---|---|
| `nasmelder run` | Dienst: prüft alle `interval` (Vorgabe 5 min), meldet Änderungen, schreibt Zustand und Status. `--once` = nur ein Durchlauf. |
| `nasmelder check` | einmal prüfen und ausgeben, **nichts senden, nichts speichern**. `--json` für maschinenlesbare Ausgabe, `-v` zeigt auch bei OK alle Einzelheiten und die Schlüssel. |
| `nasmelder test-ntfy` | Testnachricht per ntfy (funktioniert auch, wenn `[ntfy] enabled = false`) |
| `nasmelder test-mail` | Testmail (funktioniert auch, wenn `[mail] enabled = false`) |
| `nasmelder test-channel NAME` | Testnachricht über einen Kanal: `ntfy`, `mail`, `webhook` oder `syslog` (auch wenn der Kanal noch abgeschaltet ist) |
| `nasmelder example-config` | kommentierte Beispielkonfiguration ausgeben |
| `nasmelder version` | Version |

Gemeinsame Optionen: `--config DATEI` (Vorgabe `/etc/nasmelder/config.toml`), `--testdata DIR` (aufgezeichnete Testdaten statt des echten Systems, siehe [Entwicklung](#entwicklung)), `--debug` (Diagnosemeldungen der Prüfungen, z. B. übersprungene Geräte oder doppelte Dateisysteme; für den Dienst per `systemctl edit nasmelder` an `ExecStart` anhängen).

Exit-Code von `check`: 0 = alles OK oder nur Info, 1 = Warnung, 2 = kritisch, 3 = Fehler (wie Nagios-Plugins).

## Konfiguration

Die Datei `/etc/nasmelder/config.toml` ist TOML. Die mitgelieferte Datei enthält alle Schlüssel mit ihren Vorgaben und Kommentaren (`nasmelder example-config` zeigt sie erneut). Fehlende Schlüssel bekommen die Vorgabe, **unbekannte Schlüssel sind ein Fehler** – ein Tippfehler schaltet also nicht still eine Prüfung ab.

- Zeitangaben: `"90s"`, `"5m"`, `"6h"`, `"40d"`, `"1d12h"`
- Stufen: `ok`, `info`, `warn`, `critical`
- Nach Änderungen: `sudo systemctl reload nasmelder` (liest die Datei neu; ist sie fehlerhaft, bleibt die alte Konfiguration aktiv und das Journal nennt den Fehler)

Globale Schlüssel:

| Schlüssel | Vorgabe | Bedeutung |
|---|---|---|
| `hostname` | Rechnername | Name in Betreff und Titel |
| `interval` | `5m` | Abstand der Prüfläufe |
| `check_timeout` | `2m` | Höchstdauer einer Prüfung; danach Abbruch, Warnung und der alte Zustand bleibt |
| `state_file` | `/var/lib/nasmelder/state.json` | gemerkter Zustand |
| `status_file` | `/run/nasmelder/state.json` | Zustand für die Weboberfläche |
| `isolate` | `["apt-get", "journalctl"]` | Programme, die über `systemd-run --scope` in eigener Unit laufen (siehe [Speicher](#speicher-und-sicherheit)) |

`[notify]`:

| Schlüssel | Vorgabe | Bedeutung |
|---|---|---|
| `min_level` | `warn` | ab dieser Stufe wird gemeldet |
| `warn_delay` | `2h` | ein Problem wird erst gemeldet, wenn es so lange besteht |
| `critical_delay` | `5m` | Kritisches, sobald es so lange kritisch ist (von der nächsten Prüfung bestätigt) |
| `remind` | `24h` | Erinnerung an offene Probleme, `"0"` = aus |
| `resolve_delay` | `10m` | „Erledigt“ erst, wenn der gute Zustand so lange anhält |
| `quiet_hours` | `22:00-07:00` | Ruhezeit, leer = keine |
| `daily_report` | leer | Uhrzeit des täglichen Kurzberichts per Mail, z. B. `"07:30"` |

## Die Prüfungen

Jede Prüfung hat `enabled = true/false` in ihrem Abschnitt `[checks.<name>]`. Jeder Befund trägt einen **Schlüssel** (z. B. `smart.sda`, `filesystem./volume1`), eine **Stufe**, einen **Titel** und einen erklärenden **Text** („Was los ist“). Warnungen und kritische Befunde sagen außerdem, **warum** das wichtig ist (was passieren kann) und **was zu tun ist**. Was sich von selbst erledigt oder keine Handlung braucht, ist höchstens **Info** und wird nicht gemeldet (z. B. „noch kein Scrub“, solange der monatliche Timer ihn nachholt). Texte nennen Pfade so, wie sie konfiguriert sind (`/volume1`), nie das interne Ziel (`/srv/dev-disk-by-uuid-…`).

### SMART – `[checks.smart]`

`smartctl -j -a -n standby /dev/sdX` für jedes Laufwerk aus `/sys/block` (nur `sd*` und `nvme*n*`; keine Partitionen, loop-, dm-, md- oder zram-Geräte). **Schlafende Platten werden nicht geweckt**; für sie gilt der letzte bekannte Zustand.

| Befund | Stufe | Schwelle (Schlüssel, Vorgabe) |
|---|---|---|
| Gesamtstatus FAILED, Attribut unter Herstellergrenze, NVMe „critical warning“, Reserve unter Grenze | kritisch | – |
| ersetzte Sektoren (ID 5) | warn / kritisch | `reallocated_warn = 1`, `reallocated_crit = 100` |
| schwebende Sektoren (ID 197) | warn / kritisch | `pending_warn = 1`, `pending_crit = 10` |
| unkorrigierbare Fehler (ID 198, Samsung ID 187, NVMe media_errors) | warn / kritisch | `uncorrectable_warn = 1`, `uncorrectable_crit = 10` |
| Abnutzung in % (NVMe Percentage Used, ATA-Statistik, sonst 100 − normierter Wert von Wear_Leveling_Count & Co.) | warn / kritisch | `wear_warn = 80`, `wear_crit = 95` |
| Temperatur | warn / kritisch | `temp_warn = 55`, `temp_crit = 65` |
| Selbsttest fehlgeschlagen | warn | – |
| SMART nicht lesbar (z. B. USB-NVMe-Gehäuse) | info | – |

USB-Geräte hinter einer Brücke, die smartctl nicht kennt („Unknown USB bridge“, z. B. der interne Boot-Flash der DS218+), werden bei automatischer Erkennung still übersprungen; mit `--debug` steht das im Protokoll.

`devices = ["sda"]` legt die Laufwerke fest (dann wird auch ein unbekanntes USB-Gerät als Info gemeldet); fehlt dann eines, ist das **kritisch**. `exclude` blendet Laufwerke aus. Ein Wert `0` schaltet eine Schwelle ab.

### Füllstand – `[checks.filesystem]`

statfs für `mounts = ["/", "/volume1"]`, gerechnet wie `df` (belegt ÷ (belegt + verfügbar)). Warnung ab `warn = 85` %, kritisch ab `crit = 95` %. Symbolische Links werden vorher aufgelöst: Auf der NAS zeigt `/volume1` auf den echten Einhängepunkt `/srv/dev-disk-by-uuid-…`; Titel, Texte und Schlüssel verwenden trotzdem den konfigurierten Namen `/volume1`. Ist das Ziel **kein Einhängepunkt** (z. B. Datenvolume nicht entsperrt) oder der Link kaputt, ist das kritisch.

### Btrfs – `[checks.btrfs]`

- `btrfs device stats <mount>`: **jeder Zähler ≠ 0** wird gemeldet. Lese-, Schreib- und Flush-Fehler = Warnung, Prüfsummen- und Generationsfehler = kritisch. Die Zähler bleiben gespeichert, bis sie nach der Klärung mit `btrfs device stats -z <mount>` zurückgesetzt werden.
- `btrfs scrub status <mount>`: nicht korrigierbare Fehler = kritisch; korrigierte Fehler, abgebrochener Scrub, noch nie gelaufen oder älter als `scrub_max_age = "40d"` = Warnung. Ein laufender Scrub ist OK.

Jedes Btrfs-Dateisystem wird **genau einmal** geprüft; erkannt wird es an seiner Kennung (major:minor) in `/proc/self/mountinfo`. Weitere Subvolume- und Bind-Mounts desselben Dateisystems (z. B. `/srv/sftp/nas2-backup/kopia`) werden übersprungen.

- `mounts = []` (Vorgabe): alle eingehängten Btrfs-Dateisysteme. Liegt eines unter einem Pfad aus `[checks.filesystem] mounts`, wird es unter diesem Namen geprüft (also `/volume1`, Symlink aufgelöst); sonst gilt der Einhängepunkt des obersten Subvolumes, notfalls der kürzeste.
- `mounts = ["/", "/volume1"]`: genau diese Pfade, Symlinks aufgelöst; ein zweiter Pfad auf demselben Dateisystem wird übersprungen (mit `--debug` im Protokoll).

### Dienste – `[checks.systemd]`

- `systemctl --failed --output=json`: jede fehlgeschlagene Unit = Warnung (Ausnahmen in `ignore_failed`).
- `must_run = ["smbd", "ssh", "docker", "libvirtd", "nginx", "ds218plus-hw"]`: läuft einer davon nicht = **kritisch**. Per Socket aktivierte Dienste (z. B. `libvirtd` über `libvirtd.socket`) gelten als bereit, solange ihr Socket aktiv ist. Ein nicht installierter Dienst ergibt eine Warnung (Konfiguration prüfen).

### Snapshots – `[checks.snapshots]`

Neuester Eintrag je Präfix in `dir = "/volume1/.snapshots"`, Namensschema `<freigabe>.<JJJJMMTTThhmm>` (btrbk, auch `_N`-Zusatz und Zeitzonen-Suffix). Älter als `max_age = "3h"` = Warnung. Fehlt das Verzeichnis oder gibt es keinen Snapshot, ebenfalls Warnung. Aufgegebene Freigaben in `ignore` eintragen.

### Hardware – `[checks.hardware]`

Liest `/run/ds218plus/state.json` des Dienstes ds218plus-hw (`cpu_temp`, `disk_temps{port: °C}`, `fan_percent`, `status`, `time`).

| Befund | Stufe | Schwelle |
|---|---|---|
| Datei älter als `max_age = "60s"` (Dienst hängt) oder fehlt | warn | – |
| `status = "warn"` (Status-LED orange) | warn | – |
| CPU | warn / kritisch | `cpu_warn = 80`, `cpu_crit = 95` °C |
| Laufwerk je Port | warn / kritisch | `disk_warn = 55`, `disk_crit = 65` °C |

Bei veralteten Daten bleiben die letzten Temperatur-Befunde stehen (keine falsche Entwarnung).

### Updates – `[checks.updates]`

- `apt-get -s dist-upgrade` höchstens alle `interval = "6h"` (das Ergebnis wird in `state.json` zwischengespeichert, auch über Neustarts). Updates = Info. **Sicherheitsupdates** (Herkunft `*-security`) werden zur Warnung, wenn sie länger als `security_grace = "24h"` offen sind – so bekommt unattended-upgrades Zeit, sie selbst einzuspielen.
- `/run/reboot-required`: Info, ab `reboot_warn_after = "48h"` Warnung (mit den auslösenden Paketen).
- Paketlisten älter als `lists_max_age = "7d"` (apt update läuft nicht) = Warnung.

nasmelder führt selbst **kein** `apt update` aus; das erledigt `apt-daily.timer`.

### Container – `[checks.docker]`

Docker-Engine-API über `socket = "/var/run/docker.sock"` (`GET /containers/json?all=1`).

| Befund | Stufe |
|---|---|
| läuft, aber Gesundheitsprüfung „unhealthy“ | warn |
| startet ständig neu (`restarting`) | warn |
| beendet mit Code ≠ 0, obwohl die Neustart-Regel ihn laufen lassen sollte und Docker aufgegeben hat (`on-failure:N` ausgeschöpft oder Start mit Fehler gescheitert) | warn |
| Container aus `expected` läuft nicht oder fehlt | warn |
| Docker-API nicht erreichbar | warn (die bisherigen Container-Befunde bleiben stehen) |

Ein von Hand gestoppter Container (`docker stop`) gilt nicht als Problem – Docker selbst startet Container mit `always`/`unless-stopped` nach einem Absturz neu. Wer sicher sein will, dass ein Container läuft, trägt ihn in `expected` ein. `ignore` blendet Container ganz aus.

### VMs – `[checks.vms]`

`virsh -c qemu:///system list --all --name` und `domstate --reason` für `expected = ["homeassistant"]`. Läuft eine erwartete VM nicht (aus, angehalten, abgestürzt) = **kritisch**; ist sie nicht definiert = Warnung; libvirt nicht erreichbar = Warnung.

### Anmeldungen – `[checks.logins]`

Fehlgeschlagene Anmeldungen der letzten `window = "1h"` aus dem Journal (`journalctl -o json`), Quellen `sources = ["ssh", "nasportal", "samba"]`:

- **ssh** (`sshd`, `sshd-session`): jede „Failed …“-Zeile zählt; Verbindungen nur mit „Invalid user“ oder „closed by authenticating user … [preauth]“ zählen einmal; erfolgreiche Verbindungen nicht.
- **nasportal**: Zeilen „login failed user=… ip=…“.
- **samba**: auth_audit-Zeilen („Auth: … status [NT_STATUS_…] … remote host [ipv4:…]“) mit einem Status ≠ `NT_STATUS_OK`, auch das JSON-Format. Gelesen werden Einträge mit `SYSLOG_IDENTIFIER=smbd` und – falls Samba keinen Bezeichner mitschickt – alles aus `smbd.service`. Die Kopfzeile („[2026/11/28 09:20:03…, 2] ../../auth/auth_log.c…“) darf als eigener Eintrag oder in derselben Meldung stehen. Dafür in `/etc/samba/smb.conf` unter `[global]`:
  ```
  logging = systemd file
  log level = 1 auth_audit:2
  ```

Ab `threshold = 10` Fehlversuchen (alle Quellen zusammen) = Warnung, ab `critical_threshold` (Vorgabe 0 = nie) kritisch. Der Text nennt die häufigsten Adressen und Benutzernamen. Eigene Adressen (Tippfehler) lassen sich mit `ignore_ips` ausnehmen.

### Zertifikate – `[checks.certificates]`

Erstes Zertifikat jeder PEM-Datei aus `files = ["/etc/ssl/ha.example.org/rsa-fullchain.pem"]` (bei fullchain-Dateien das eigene). Weniger als `warn_days = 21` Tage = Warnung, weniger als `crit_days = 7` oder abgelaufen = kritisch. Fehlende Datei = Warnung.

### Neustart – `[checks.start]`

Meldet einen **unerwarteten Neustart** (Strom weg, Absturz, Watchdog, harter Reset). Dazu schreibt die Unit `nasmelder-startmarke.service` (Hilfsprogramm `/usr/lib/nasmelder/startmarke start|stop`) beim Start eine Marke und löscht sie beim sauberen Herunterfahren. Findet nasmelder nach dem Start noch eine Marke, meldet er die Ausfallzeit, die letzten Protokollzeilen davor und Dateisystem-Meldungen danach. Stufe Warnung, 24 Stunden sichtbar. Ohne die Unit (z. B. nach manueller Installation) kann die Prüfung nichts erkennen.

### Wiederherstellungsprobe – `[checks.restore_test]`

Liest die Ergebnisdateien von `ananas-restore-test` (`/var/lib/kopia/<auftrag>.restore-test.json`, Timer mittwochs nachts). Kritisch, wenn die letzte Probe fehlschlägt oder seit `max_age = "14d"` keine gelungene vorliegt; bei Erfolg Info, höchstens alle `report_every = "7d"`. Ablauf, Ergebnisdatei und Fehlersuche: `portal/docs/admin/restore-test.md`.

### App-Dumps – `[checks.app_dump]`

Liest das Ergebnis von `ananas-app-dump` (`/var/lib/ananas-app-dump/.app-dump.json`, geschrieben vor jedem Kopia-Lauf). Kritisch, wenn der letzte Lauf Dumps mit Fehlern hatte (Meldung nennt App und Grund); Warnung, wenn die Datei älter als `max_age = "3d"` ist, obwohl Apps mit Rezept installiert sind. Ohne Datei oder ohne solche Apps meldet die Prüfung nichts.

### Portfreigaben – `[checks.port_forwards]`

Liest die Statusdatei des Portals (`/run/ananas/portforwards.json`, siehe `portal/docs/admin/port-forwards.md`). Kritisch, wenn eine gewünschte, nicht ausgeschaltete Freigabe fehlt oder abgelaufen ist (Meldung nennt Name, Protokoll und Port); Warnung bei Zustand „fremd“ (Fritzbox leitet den Port an ein anderes Gerät), wenn die Fritzbox nicht antwortet oder wenn die Datei älter als `max_age = "15m"` ist (Portal läuft nicht mehr). Ohne Datei meldet die Prüfung nichts.

### RAID – `[checks.raid]`

Liest die Statusdatei des Speicher-Assistenten im Portal (`/run/ananas/storage-raid.json`, siehe `portal/docs/admin/storage-assistant.md`; sie wird auch für ein laufendes RAID1 geschrieben, wenn der Assistent ausgeschaltet ist). Kritisch bei degradiertem RAID1 (`level = critical` oder `degraded`: Platte fehlt); Warnung bei `level = warning` (Gerätefehler, zweite Platte noch nicht gespiegelt) und wenn die Datei älter als `max_age = "15m"` ist (Portal läuft nicht mehr). Eine laufende Umwandlung ist kein Problem. Ohne Datei meldet die Prüfung nichts.

### Quoten – `[checks.quotas]`

Liest die Statusdatei der Freigabe-Quoten im Portal (`/run/ananas/quotas.json`, siehe `portal/docs/admin/quotas.md`). Warnung je Freigabe oder Home-Ordner, der seine Warnschwelle (Vorgabe 90 %) erreicht hat; kritisch, wenn das Limit erreicht ist (Meldung nennt Name, Belegung und Limit). Warnung, wenn die Datei älter als `max_age = "15m"` ist. Ohne Datei oder bei ausgeschalteten Quoten meldet die Prüfung nichts.

### Energie – `[checks.power]`

Liest die Statusdatei des Energie-Kontrollzentrums im Portal (`/run/ananas/power.json`, siehe `portal/docs/admin/power.md`). Das sind **Hinweise**, höchstens Warnungen, nie kritisch: ein angewendetes Energieprofil, das nicht mehr greift (eine Einstellung wurde von etwas anderem geändert; Meldung nennt die Einstellungen); eine drehende Platte, die eine Woche lang nie im Standby war, obwohl das Profil es verlangt; ein geplantes Schlafen, das beim letzten Mal verhindert wurde (Meldung nennt die Gründe); ein Stromverbrauch, der seit über einer Stunde deutlich über dem üblichen Wert (20. Perzentil der Stundenmittel der letzten Woche) liegt. Ohne Datei, bei veralteter Datei (`max_age = "15m"`, das Portal läuft dann nicht und das melden andere Prüfungen) oder unlesbarer Datei meldet die Prüfung nichts.

### PC-Sicherung – `[checks.client_backup]`

Liest die Statusdatei des Portals (`/run/ananas/client-backup.json`, siehe `portal/docs/admin/client-backup.md`). Warnung je Gerät, das seit `stale_days` (im Portal, Vorgabe 3 Tage) keinen vollständigen Snapshot hat (Meldung nennt das Gerät und das Alter); Warnung, wenn die Datei älter als `max_age = "45m"` ist (Portal läuft nicht mehr). Ohne Datei, bei ausgeschalteter PC-Sicherung oder ohne Repository meldet die Prüfung nichts.

### Home-Assistant-Updates – `[checks.ha_update]`

Liest die Statusdatei des nächtlichen Updates der Home-Assistant-VM (`/var/lib/ananas/ha-update/status.json`, Skript `ananas-ha-update`). Warnung bei fehlgeschlagenem oder zurückgerolltem Update (Meldung nennt Komponente, Versionen und Fehler und das Backup), kritisch wenn auch das Zurückrollen scheiterte, Warnung wenn seit `max_age = "4d"` kein Lauf beendet wurde. Ein reiner Prüflauf (`--check`) zählt nicht; Ohne Datei meldet die Prüfung nichts.

### Sicherung – `[checks.backup]`

Allgemeine Prüfung „Datei oder Verzeichnis muss jünger sein als …“, z. B. für eine spätere Kopia-Sicherung, die nach Erfolg eine Datei anfasst:

```toml
[[checks.backup.path]]
name = "Kopia nas2"
path = "/var/lib/kopia/letzte-sicherung"
max_age = "26h"
newest = false      # true: bei Verzeichnissen zählt der neueste Eintrag
level = "warn"      # Stufe bei Überschreitung: info, warn, critical
```

Fehlt der Pfad, gilt ebenfalls die eingestellte Stufe.

## Wann gemeldet wird

nasmelder merkt sich je Schlüssel, welche Stufe zuletzt gemeldet wurde (`/var/lib/nasmelder/state.json`), und schickt eine Nachricht nur, wenn sich daran etwas ändert:

| Ereignis | Bedingung |
|---|---|
| **Neu** | Stufe erreicht `min_level` und besteht seit `warn_delay` (kritisch: seit `critical_delay`), vorher nichts gemeldet |
| **Verschlimmert** | Stufe steigt (z. B. warn → kritisch), ebenfalls nach `critical_delay` |
| **Erledigt** | Stufe fällt unter `min_level` oder der Eintrag verschwindet (nach `resolve_delay`) – nur für Probleme, zu denen vorher eine Nachricht ging |
| **Erinnerung** | Problem unverändert offen, letzte Meldung länger als `remind` her |

- Ein Problem, das kürzer als `warn_delay` besteht (Container-Neustart, ein Snapshot, der zur nächsten vollen Stunde kommt), löst **gar keine** Nachricht aus, auch kein „Erledigt“. Die Uhr läuft ab dem ersten Anzeichen, auch wenn die Stufe zwischen Warnung und kritisch wechselt.
- Sinkt ein offenes Problem von kritisch auf Warnung, gibt es keine eigene Nachricht; es bleibt offen und wird weiter erinnert.
- Verschwindet ein Eintrag im ersten Lauf nach Start oder Neuladen (umbenannter Einhängepunkt, geänderte Konfiguration), wird er still verworfen.
- Alle Ereignisse eines Prüflaufs kommen gebündelt in **einer** Nachricht: oben eine Liste, dann je Problem „Was ist los?“, „Ist es schlimm?“ und „Musst du etwas tun?“ (mit „Ja, heute.“ bei kritisch, „Ja, in den nächsten Tagen.“ bei Warnungen und der Anleitung), danach Erledigtes und die schon gemeldeten, weiterhin offenen Probleme.
- **Mails** gehen als Text und HTML raus (multipart/alternative). Die HTML-Fassung hat einen Kopf mit Gerät und Gesamtzustand und eine Karte je Problem; die Stufe steht immer als Wort, nicht nur als Farbe. Nur Tabellen und Inline-CSS, keine Bilder oder Schriften von außen, schmal genug fürs Handy. Mit `link` unter `[mail]` verlinkt jede Mail die Weboberfläche. Beispiele: `doku/beispielmails/` im Projekt. Der Betreff nennt das schwerste Problem selbst. Die Liste der offenen Probleme setzt auch deren Erinnerung zurück, so kommen Erinnerungen gesammelt.
- **Ruhezeit** (`quiet_hours`): nur neue oder verschlimmerte **kritische** Probleme gehen sofort raus. Warnungen, Besserungen, Entwarnungen und Erinnerungen warten bis zum Ende der Ruhezeit – und entfallen, wenn sie sich bis dahin erledigt haben.
- `resolve_delay` verhindert Meldungsketten, wenn ein Wert um eine Schwelle pendelt.
- Schlägt das Senden auf allen Kanälen fehl, wird es beim nächsten Lauf wiederholt. Klappt es auf einem Kanal, gilt die Meldung als zugestellt.
- Kann eine Prüfung nicht messen (Platte schläft, Docker-API weg, Zeitüberschreitung), bleiben ihre bisherigen Befunde stehen – es gibt keine falsche Entwarnung.
- Ohne eingerichteten Kanal werden die Ereignisse nur ins Journal geschrieben.
- **Tagesbericht** (`daily_report = "07:30"`, nur per Mail): Liste aller offenen Punkte und aller Prüfungen. Er wird innerhalb von drei Stunden nach der Uhrzeit nachgeholt (z. B. nach einem Neustart um 8 Uhr), aber nicht mehr spätabends.

Zum Neuanfang (alle aktuellen Probleme erneut melden): `systemctl stop nasmelder; rm /var/lib/nasmelder/state.json; systemctl start nasmelder`.

## ntfy einrichten

1. In der ntfy-App ein Thema abonnieren. Bei `ntfy.sh` ist das Thema öffentlich lesbar, wer den Namen kennt – also einen langen Zufallsnamen wählen (`openssl rand -hex 12`) oder einen eigenen ntfy-Server mit Zugriffsschutz nutzen.
2. Optional ein Zugangs-Token anlegen (eigener Server: `ntfy token add nasmelder`) und ablegen:
   ```sh
   sudo install -m 600 /dev/null /etc/nasmelder/ntfy-token
   sudo sh -c 'echo tk_… > /etc/nasmelder/ntfy-token'
   ```
3. Konfiguration:
   ```toml
   [ntfy]
   enabled = true
   url = "https://ntfy.sh"
   topic = "nas1-9f3c1a…"
   token_file = "/etc/nasmelder/ntfy-token"   # leer = ohne Anmeldung
   click = "https://nas1.local:5001"   # öffnet beim Antippen die Weboberfläche
   ```
4. `sudo nasmelder test-ntfy`, dann `sudo systemctl reload nasmelder`.

Priorität je Stufe in `[ntfy.priority]` (Vorgabe: kritisch 5 = dringend, Warnung 4, Info 3, Entwarnung 2). Tags: 🚨 kritisch, ⚠️ Warnung, ℹ️ Info, ✅ behoben, 🔔 Erinnerung, plus `tags = ["nas"]`.

## E-Mail einrichten

Am besten über ein **eigenes Postfach** (z. B. `nas@example.org`), nicht über das persönliche.

```sh
sudo install -m 600 /dev/null /etc/nasmelder/smtp-passwort
sudo nano /etc/nasmelder/smtp-passwort       # nur das Passwort, eine Zeile
```

```toml
[mail]
enabled = true
host = "smtp.strato.de"
port = 465                       # 465 = TLS, 587 = STARTTLS
username = "nas@example.org"
password_file = "/etc/nasmelder/smtp-passwort"
from = "nas@example.org"
to = ["alice@example.org"]
link = "https://nas1:5001"   # optional: Weboberfläche am Ende jeder Mail
```

- `security` leer = nach Port (465 → `tls`, sonst `starttls`). Bei `starttls` bricht nasmelder ab, wenn der Server kein STARTTLS anbietet – Passwörter gehen nie unverschlüsselt raus. `none` nur für einen Relay auf localhost.
- Die Passwortdatei muss **Rechte 600** haben (höchstens für den Besitzer lesbar), sonst wird sie abgelehnt.
- Anmeldung mit AUTH PLAIN, sonst AUTH LOGIN.
- `sudo nasmelder test-mail`, dann `sudo systemctl reload nasmelder`.

Betreff: `[nas1] KRITISCH: SSD sda: SMART meldet Ausfall`. Kritische Mails tragen `X-Priority: 1`. Jede Mail enthält eine Text- und eine HTML-Fassung; Mailprogramme im Nur-Text-Modus zeigen die Textfassung.

## Webhook und Syslog

Zwei weitere Kanäle neben ntfy und Mail, siehe `portal/docs/admin/pulse-channels.md`:

```toml
[webhook]
enabled = true
url = "https://home.example.org/api/webhook/nas"   # https; http nur im LAN
token_file = "/etc/nasmelder/webhook-token"        # Rechte 600, optional
# timeout = "10s", retries = 2

[syslog]
enabled = true            # lokal (journald, Priorität bleibt erhalten) oder network = "udp", address = "host:514"
```

`sudo nasmelder test-channel webhook` bzw. `syslog` prüft den Kanal. Adresse und Token stehen nie im Journal.

## Wiederherstellungsprobe

`ananas-restore-test` (Timer `ananas-restore-test.timer`, mittwochs nachts) holt je Kopia-Auftrag drei zufällige Dateien aus dem letzten Snapshot zurück, vergleicht die Prüfsummen mit unveränderten Originalen und schreibt `/var/lib/kopia/<auftrag>.restore-test.json`. Die Prüfung `restore_test` meldet kritisch, wenn die Probe fehlschlägt oder 14 Tage keine gelungene vorliegt. Einzelheiten: `portal/docs/admin/restore-test.md`.

## Zustand für die Weboberfläche (`state.json`)

Nach jedem Lauf schreibt nasmelder `/run/nasmelder/state.json` (atomar, Rechte 644, für nasportal lesbar). Fehlt die Datei, läuft nasmelder nicht (systemd entfernt `/run/nasmelder` beim Stoppen); ist `generated` deutlich älter als `interval_seconds`, hängt er.

```json
{
  "version": 1,
  "host": "nas1",
  "program": "nasmelder 0.3.0",
  "generated": "2025-01-15T10:00:00+01:00",
  "interval_seconds": 300,
  "next_check": "2025-01-15T10:05:00+01:00",
  "level": "critical",
  "counts": { "ok": 24, "info": 2, "warn": 8, "critical": 1 },
  "notify": {
    "channels": ["ntfy", "mail"],
    "min_level": "warn",
    "quiet_hours": "22:00-07:00",
    "last_sent": "2025-01-15T10:00:00+01:00"
  },
  "checks": [
    {
      "key": "smart.sda",
      "check": "smart",
      "check_label": "Laufwerke (SMART)",
      "level": "ok",
      "title": "SSD sda: in Ordnung",
      "text": "Samsung SSD 870 EVO 4TB (S758NX0W700351A), 33 °C, Abnutzung 1 %, 23.985 Betriebsstunden.",
      "since": "2025-01-15T10:00:00+01:00",
      "last_check": "2025-01-15T10:00:00+01:00",
      "notified": "ok"
    }
  ]
}
```

- `level`: `ok`, `info`, `warn`, `critical`; `action` („Was tun“) ist nur bei Problemen gesetzt, `text` und `action` fehlen, wenn leer.
- `since`: seit wann die aktuelle Stufe gilt; `notified`: zuletzt gemeldete Stufe.
- `checks` ist nach Prüfung (Reihenfolge wie oben) und Schlüssel sortiert; `check` ist einer von `smart, filesystem, btrfs, systemd, snapshots, hardware, updates, docker, vms, logins, certificates, backup`.
- `notify.last_sent` fehlt, solange nichts gesendet wurde; `notify.last_error` ist nur gesetzt, wenn das letzte Senden fehlschlug.

## Speicher und Sicherheit

**Speicher.** Gemessen mit den Testdaten: `nasmelder check` höchstens 7,5 MB RSS, der Dienst im Dauerbetrieb 9,3–9,5 MB RSS. Ein echter Prüflauf in der Sandbox des Dienstes (Arbeitsrechner mit 4 GB Journal, kalter Seiten-Cache) kam für die ganze Unit einschließlich smartctl, btrfs und systemctl auf 12,3 MB Spitze. `apt-get` (über 100 MB) und `journalctl` (Seiten-Cache der Journaldateien, bis 70 MB) laufen deshalb über `systemd-run --scope` in einer eigenen Unit (Schlüssel `isolate`); sie behalten die Abschottung des Dienstes, fallen aber nicht unter dessen `MemoryMax=64M`. Das wirkt nur, wenn nasmelder als root unter systemd läuft; sonst werden die Programme direkt gestartet.

**Abschottung.** Der Dienst läuft als root, weil smartctl rohe ATA-Befehle, btrfs ioctls und Journal, `docker.sock` und libvirt Rechte brauchen. Alles andere ist gesperrt: `ProtectSystem=strict` (nur `/var/lib/nasmelder` und `/run/nasmelder` beschreibbar), `ProtectHome=read-only`, `PrivateTmp`, `NoNewPrivileges`, nur die Fähigkeiten `CAP_SYS_RAWIO`, `CAP_SYS_ADMIN` und `CAP_DAC_READ_SEARCH`, Systemaufruf-Filter `@system-service`, `MemoryMax=64M`, niedrige CPU- und IO-Priorität. `systemd-analyze security` bewertet die Unit mit 3,0 („OK“). nasmelder nimmt keine Verbindungen an; es spricht nur ntfy und den SMTP-Server an.

## Fehlersuche

| Beobachtung | Abhilfe |
|---|---|
| Was sieht nasmelder gerade? | `sudo nasmelder check` (als root, sonst fehlen SMART/Btrfs/Journal), `sudo nasmelder check -v` mit Schlüsseln |
| Protokoll des Dienstes | `journalctl -u nasmelder -b` – jede Meldung steht dort als „Meldung neu/behoben/…“ |
| Konfiguration wird abgelehnt | Die Meldung nennt den Schlüssel, z. B. „unbekannte Schlüssel: checks.smart.temp_warning“. Prüfen mit `nasmelder check --config DATEI` |
| „Programm fehlt“ | Paket installieren (`smartmontools`, `btrfs-progs`, `libvirt-clients`) oder die Prüfung abschalten |
| Keine Nachricht kommt an | `sudo nasmelder test-ntfy` / `test-mail`; `last_error` in `state.json`; Ruhezeit? Stufe unter `min_level`? |
| „hat zu offene Rechte“ | `sudo chmod 600 /etc/nasmelder/smtp-passwort` (bzw. Token-Datei) |
| „der Server bietet kein STARTTLS an“ | Port 465 mit `security = "tls"` verwenden |
| Zertifikatsfehler beim Mailserver | Systemzeit und `ca-certificates` prüfen; `host` muss zum Zertifikat passen |
| „Failed to start transient scope unit“ bei Updates/Anmeldungen | `isolate = []` setzen und `MemoryMax` erhöhen: `systemctl edit nasmelder` → `[Service]` `MemoryMax=256M` |
| Prüfung „Zeitüberschreitung“ | Ein Programm hängt (oft smartctl an einem defekten Laufwerk); `check_timeout` erhöhen oder das Laufwerk ausschließen |
| Docker meldet einen absichtlich gestoppten Container | in `[checks.docker] ignore` eintragen |
| Snapshot-Warnung für eine aufgegebene Freigabe | in `[checks.snapshots] ignore` eintragen |
| Samba-Fehlversuche werden nicht gezählt | `logging = systemd file` und `log level = 1 auth_audit:2` in `smb.conf`, dann `systemctl restart smbd`; prüfen mit `journalctl -u smbd -g "Auth:"` |
| Ein Gerät oder Dateisystem fehlt in der Ausgabe | `sudo nasmelder check --debug` zeigt übersprungene USB-Geräte und doppelte Btrfs-Einhängungen |
| Alles noch einmal melden lassen | Dienst stoppen, `state.json` löschen, Dienst starten |
| `state.json` fehlt | Dienst läuft nicht: `systemctl status nasmelder` |

## Entwicklung

```sh
make            # statische Binärdatei build/nasmelder (CGO_ENABLED=0)
make test       # go vet + go test ./...
make deb        # dist/nasmelder_<version>_amd64.deb (dpkg-deb, Konfiguration als conffile)
make demo       # nasmelder check mit den Testdaten
make mem        # Speicher-Höchstwert von nasmelder check mit Testdaten
```

Temporäre Dateien von `go build`/`go test` landen in `build/tmp`.

Alle externen Zugriffe laufen über die Schnittstelle `sys.System` (Befehle, Dateien, statfs, Docker-Socket). `testdata/system.toml` beschreibt eine aufgezeichnete DS218+ (Uhrzeit, Befehlsausgaben, Dateien, Verzeichnisse, Änderungszeiten, statfs, Docker-API); damit laufen die Tests und `nasmelder check --testdata testdata --config testdata/config.toml` ohne root und ohne echte Hardware. Testdaten: smartctl-JSON einer Samsung 870 EVO (sowie WD Red mit schwebenden Sektoren, Boot-Flash hinter unbekannter USB-Brücke, schlafende Platte, abgenutzte NVMe), `/proc/self/mountinfo` der NAS (Symlink `/volume1`, Bind-Mount des Datenvolumes), `btrfs device stats` (sauber/Fehler), `btrfs scrub status` (fertig, Fehler, nie, alt, abgebrochen), Journal-JSON (sshd-session, nasportal, Samba auth_audit im Debian-Format mit getrennter Kopfzeile und im Format der Samba-Dokumentation), Docker-Container-Liste und -inspect, `apt-get -s dist-upgrade`, systemctl-Ausgaben, ds218plus-hw-Zustand, ein Test-Zertifikat.

Aufbau: `cmd/nasmelder` (Befehle), `internal/config` (Konfiguration, eingebettete Beispieldatei), `internal/check` (Prüfungen und Parser), `internal/state` (Zustand, Ereignisse, Ruhezeit), `internal/notify` (ntfy, SMTP, Texte), `internal/engine` (Prüflauf, `state.json`), `internal/sys` (System und Testsystem).

---

<a id="english"></a>

# nasmelder (English)

nasmelder monitors a self-built NAS (developed for a DS218+ running Debian 13) and reports problems via **ntfy**, **e-mail**, **webhook** and **syslog** without a browser being open. It is the replacement for the notifications of a vendor NAS (disk problems, full volume, updates, backup). It also writes the current state of all checks as JSON so that the **nasportal** web interface can display it.

- a single static Go binary, standard library plus `github.com/BurntSushi/toml`
- about 10 MB of memory in operation
- reports **state changes** only (new, worse, resolved) plus reminders, and only once a problem has lasted (`warn_delay` 2h, `critical_delay` 5m)
- quiet hours for warnings; critical problems are always sent at once
- license GPL-3.0-or-later

All user-facing texts (messages, check output) are in German.

## Installation

```sh
make deb
sudo apt install ./dist/nasmelder_0.3.0_amd64.deb
sudo nasmelder check
```

Installs `/usr/bin/nasmelder`, `/etc/nasmelder/config.toml` (conffile), the hardened unit `nasmelder.service` (enabled and started on first install) and the documentation in `/usr/share/doc/nasmelder/`. Without a configured channel, events only go to the journal. Recommended packages: `smartmontools`, `btrfs-progs`.

## Commands

| Command | Effect |
|---|---|
| `nasmelder run` | service: check every `interval` (default 5 min), notify on changes, write state and status; `--once` for a single run |
| `nasmelder check` | check once and print, **send and store nothing**; `--json`, `-v` (details and keys for OK items too) |
| `nasmelder test-ntfy` / `test-mail` | send a test message (works even while the channel is disabled) |
| `nasmelder test-channel NAME` | test message through `ntfy`, `mail`, `webhook` or `syslog` |
| `nasmelder example-config` | print the commented example configuration |
| `nasmelder version` | version |

Options: `--config FILE` (default `/etc/nasmelder/config.toml`), `--testdata DIR` (recorded data instead of the real system), `--debug` (diagnostic messages, e.g. skipped devices or duplicate filesystems). Exit code of `check`: 0 OK/info, 1 warning, 2 critical, 3 error (Nagios-compatible).

## Configuration

TOML file `/etc/nasmelder/config.toml`; the shipped file lists every key with its default. Missing keys take the default, **unknown keys are an error**. Durations: `"90s"`, `"5m"`, `"6h"`, `"40d"`. Levels: `ok`, `info`, `warn`, `critical`. Apply changes with `systemctl reload nasmelder` (an invalid file is rejected and the old configuration stays active).

Global keys: `hostname`, `interval` (5m), `check_timeout` (2m), `state_file`, `status_file`, `isolate` (`["apt-get", "journalctl"]`). `[notify]`: `min_level` (warn), `remind` (24h), `resolve_delay` (10m), `quiet_hours` (22:00-07:00), `daily_report` (empty = off).

## Checks

Every check has `enabled` in `[checks.<name>]`. Each finding has a **key** (e.g. `smart.sda`), a **level**, a **title**, an explanatory **text** and, for problems, an **action** ("Was tun").

| Check | Source | Thresholds (defaults) |
|---|---|---|
| `smart` | `smartctl -j -a -n standby` for `sd*`/`nvme*n*` from `/sys/block`; sleeping disks are not woken up; USB devices with "Unknown USB bridge" (e.g. the DS218+ boot flash) are skipped silently | FAILED/attribute below vendor threshold/NVMe critical warning = critical; reallocated 1/100, pending 1/10, uncorrectable 1/10 (warn/crit); wear 80/95 %; temperature 55/65 °C; failed self-test = warn; configured drive missing = critical |
| `filesystem` | statfs of `["/", "/volume1"]`, like df; symlinks are resolved (`/volume1` → `/srv/dev-disk-by-uuid-…`), texts show the configured name | 85 % warn, 95 % critical; target not a mount point or dangling link = critical |
| `btrfs` | `btrfs device stats`, `btrfs scrub status`; each filesystem once (major:minor from `/proc/self/mountinfo`), bind/subvolume mounts skipped; auto mode uses the names from `[checks.filesystem] mounts` | any counter ≠ 0 (corruption/generation = critical); scrub: uncorrectable = critical, corrected/aborted/never/older than 40 days = warn |
| `systemd` | `systemctl --failed --output=json`, `systemctl show` | failed unit = warn; `must_run` (smbd, ssh, docker, libvirtd, nginx, ds218plus-hw) not running = critical (socket-activated units with an active socket count as ready) |
| `snapshots` | newest `<share>.<YYYYMMDDThhmm>` in `/volume1/.snapshots` | older than 3 h = warn |
| `hardware` | `/run/ds218plus/state.json` | stale > 60 s or missing = warn; CPU 80/95 °C; disk 55/65 °C |
| `updates` | `apt-get -s dist-upgrade` at most every 6 h (cached), `/run/reboot-required`, apt list age | updates = info; security updates (`*-security`) pending > 24 h = warn; reboot required = info, > 48 h warn; lists older than 7 days = warn |
| `docker` | Engine API on `/var/run/docker.sock` | unhealthy, restarting, Docker gave up on a container whose restart policy wants it running (on-failure:N used up or start error), `expected` container not running/missing = warn |
| `vms` | `virsh list --all --name`, `domstate --reason` | expected VM (homeassistant) not running = critical, not defined = warn |
| `logins` | `journalctl -o json` of the last hour: sshd/sshd-session, nasportal ("login failed"), Samba auth_audit (`SYSLOG_IDENTIFIER=smbd` or unit `smbd.service`) | ≥ 10 failures = warn (with IPs and user names); optional critical threshold |
| `certificates` | first certificate of each PEM file | < 21 days warn, < 7 days or expired critical |
| `backup` | `[[checks.backup.path]]` name/path/max_age/newest/level | older than `max_age` or missing = configured level |
| `start` | marker file written by `nasmelder-startmarke.service` and removed on clean shutdown | marker found after boot = warn (unexpected restart, shown for 24 h) |
| `restore_test` | `/var/lib/kopia/<job>.restore-test.json` from `ananas-restore-test` (weekly) | failed test or no successful test for `max_age` (14 d) = critical; success = info at most every `report_every` (7 d) |
| `app_dump` | `/var/lib/ananas-app-dump/.app-dump.json` from `ananas-app-dump` (before each Kopia run) | `failed > 0` = critical (app and reason named); file older than `max_age` (3 d) with `apps > 0` = warn; no file / no apps = silent |
| `client_backup` | `/run/ananas/client-backup.json` written by the portal (PC backup) | device without a complete snapshot for `stale_days` (portal setting, 3 d) = warn (device named); file older than `max_age` (45 min) = warn; no file / feature off = silent |
| `raid` | `/run/ananas/storage-raid.json` written by the portal (storage assistant) | `level = critical` / `degraded` = critical; `level = warning` or file older than `max_age` (15 min) = warn; balance running = ok; no file = silent |
| `quotas` | `/run/ananas/quotas.json` written by the portal (share quotas) | target `state = full` = critical, `warn` = warn (name, usage, limit named); file older than `max_age` (15 min) = warn; no file / quotas off = silent |
| `power` | `/run/ananas/power.json` written by the portal (energy control centre) | hints, warning at most: applied profile no longer holds, spinning disk never in standby for a week, last scheduled sleep prevented (reasons named), power clearly above the usual level for over an hour; no file / stale file = silent |
| `port_forwards` | `/run/ananas/portforwards.json` written by the portal | wanted forward `missing`/`expired` = critical (name, protocol, port named); `foreign`/`unknown` or file older than `max_age` (15 min) = warn; no file = silent |

When a check cannot measure (disk asleep, Docker API down, timeout), its previous findings are kept – no false "resolved" messages. For Samba auth logging set `logging = systemd file` and `log level = 1 auth_audit:2` in `smb.conf`.

## When notifications are sent

Per key nasmelder remembers the level last reported (`/var/lib/nasmelder/state.json`) and sends **New**, **Worse**, **Resolved** and **Reminder** (after `remind`) events. A problem is reported only after it has lasted `warn_delay` (default 2h; critical: `critical_delay`, 5m), so short hiccups cause no message at all. "Resolved" is sent only for problems the user heard about; keys that vanish in the first run after a start or reload (changed configuration) are dropped silently. A milder level of an open problem is not sent. Every warning or critical finding carries a text, an impact ("why it matters") and an action. All events of one run are bundled into one message, which also lists the other open problems. During **quiet hours** only new or worse critical problems are sent; the rest waits until the quiet hours end and is dropped if it resolved itself meanwhile. `resolve_delay` suppresses flapping. Failed deliveries are retried on the next run. The optional **daily report** (mail only) lists all open items.

## ntfy

```toml
[ntfy]
enabled = true
url = "https://ntfy.sh"            # or your own server
topic = "nas1-<random>"    # acts like a password on ntfy.sh
token_file = "/etc/nasmelder/ntfy-token"   # optional, mode 600
click = "https://nas1.local:5001"
```

Priorities per level in `[ntfy.priority]` (critical 5, warn 4, info 3, resolved 2). Test with `nasmelder test-ntfy`.

## E-mail

```toml
[mail]
enabled = true
host = "smtp.strato.de"
port = 465                 # 465 = implicit TLS, 587 = STARTTLS
username = "nas@example.org"
password_file = "/etc/nasmelder/smtp-passwort"   # password only, mode 600 required
from = "nas@example.org"
to = ["alice@example.org"]
link = "https://nas1:5001"   # optional link to the web interface
```

Mails are multipart/alternative (plain text and HTML with inline CSS only). With STARTTLS the connection is aborted if the server does not offer it; credentials are never sent unencrypted. AUTH PLAIN, fallback AUTH LOGIN. Test with `nasmelder test-mail`.

## Webhook, syslog and restore test

* **Webhook:** `[webhook]` posts every notification as JSON to `url` (https; http only in the LAN). Optional bearer token from `token_file` (mode 600), `timeout` 10 s, `retries` 2. URL and token are never logged.
* **Syslog:** `[syslog]` writes to the local journald socket (priority is kept) or to a remote server (`network = "udp"|"tcp"`, `address = "host:514"`).
* Test with `nasmelder test-channel webhook|syslog`. Details: `portal/docs/admin/pulse-channels.md`.
* **Restore test:** the script `ananas-restore-test` (timer `ananas-restore-test.timer`, Wednesdays at night) restores three random files of the latest Kopia snapshot per job into `/var/lib/ananas-restore-test`, compares checksums with unchanged originals and writes `/var/lib/kopia/<job>.restore-test.json`. See `portal/docs/admin/restore-test.md`.

## Status file for the web interface

`/run/nasmelder/state.json` (atomic, mode 644) – see the German section above for a full example. Top level: `version` (1), `host`, `program`, `generated`, `interval_seconds`, `next_check`, `level`, `counts`, `notify` (`channels`, `min_level`, `quiet_hours`, optional `last_sent`, `last_error`), `checks[]` with `key`, `check`, `check_label`, `level`, `title`, `text`, `action`, `since`, `last_check`, `notified`. A missing file means the service is not running.

## Memory and security

Measured with the test data: `nasmelder check` peaks at 7.5 MB RSS, the service at 9.3–9.5 MB. A real run inside the service sandbox peaked at 12.3 MB for the whole unit including smartctl. `apt-get` and `journalctl` run via `systemd-run --scope` in their own unit (`isolate`) so their memory is not charged to `MemoryMax=64M`. The unit runs as root (needed for smartctl, btrfs, journal, docker.sock, libvirt) with `ProtectSystem=strict`, writable `/var/lib/nasmelder` and `/run/nasmelder` only, `ProtectHome=read-only`, `PrivateTmp`, `NoNewPrivileges`, capabilities limited to `CAP_SYS_RAWIO CAP_SYS_ADMIN CAP_DAC_READ_SEARCH`, syscall filter `@system-service`; `systemd-analyze security` rates it 3.0 ("OK").

## Troubleshooting

- `sudo nasmelder check -v` shows what nasmelder sees; `journalctl -u nasmelder -b` shows every event.
- Configuration errors name the offending key.
- "Programm fehlt": install the package or disable the check.
- No message arrives: `test-ntfy`/`test-mail`, `notify.last_error` in `state.json`, quiet hours, `min_level`.
- "zu offene Rechte": `chmod 600` the password/token file.
- systemd-run errors for updates/logins: set `isolate = []` and raise `MemoryMax` via `systemctl edit nasmelder`.
- Start over (report everything again): stop the service, delete `state.json`, start it.

## Development

`make`, `make test`, `make deb`, `make demo`, `make mem`. All external access goes through the `sys.System` interface; `testdata/system.toml` describes a recorded DS218+ so tests and `nasmelder check --testdata testdata --config testdata/config.toml` run without root or hardware. Temporary build files go to `build/tmp`.
