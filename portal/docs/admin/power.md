# Energie-Kontrollzentrum

Die Seite **Energie** zeigt, wie viel Strom das Gerät braucht, wer ihn verbraucht und was er kostet. Sie bietet Hebel, den Verbrauch zu senken: **Energieprofile** (CPU-Takt, Plattenstandby, USB/PCIe/SATA-Stromsparen, Ethernet-Stromsparen, Lüfter, LEDs), **Schlafen mit Weckzeit** und **Wake-on-LAN**.

!!! warning "Standard: nur Messen und Anzeigen"
    Ohne `[power] enabled = true` ändert das Portal **nichts** am Gerät. Messen, Schätzen, Anzeigen und die Chronik-Reihen laufen immer (das ist nur Lesen). Profile, Schlafen, Wake-on-LAN und Kalibrierung der Anzeige gehen erst mit dem Schalter, und Schlafen zusätzlich erst mit `[power.sleep] enabled = true`. Schlafen und Ausschalten machen ein Gerät für ihre Nutzer unerreichbar, deshalb gibt es nirgends eine Automatik, die das ohne ausdrückliche Zustimmung einschaltet.

## 1. Messung

### 1.1 Was wirklich gemessen wird

Kein Gerät dieser Familie hat einen eigenen Strommesser für die Steckdose. Das Portal kann deshalb nur **den Prozessor** messen, und das nur auf der DS218+:

| Gerät | Quelle | Was |
|---|---|---|
| DS218+ (Celeron J3355) | Intel RAPL, `/sys/class/powercap/intel-rapl:*/energy_uj` (Zähler in Mikrojoule, nur root lesbar) | Package (Prozessor mit Grafik und Uncore) und DRAM getrennt, dazu core und uncore als Teile des Package. Leistung = Zählerdifferenz / Zeit, mit Überlauf-Behandlung (`max_energy_range_uj`) und Plausibilitätsgrenze (400 W je Zone) |
| DS213j (Armada 370) | kein Zähler | reines Modell: Leerlauf- und Volllastleistung des Prozessors aus der CPU-Auslastung (`/proc/stat`) |

Der Helfer (root) liest die Zähler und rechnet; die Oberfläche bekommt Watt, nie Rohwerte. Ein Messfenster ist der Abstand zweier Messungen (Schleife `interval_seconds`, Vorgabe 30 s, mindestens 5 s zwischen zwei echten Messungen, sonst gilt die letzte). Das erste Fenster nach dem Start ist leer („erstes Messfenster läuft“).

### 1.2 Das Schätzmodell für das ganze Gerät

Die Summe an der Steckdose wird so gerechnet (alle Teile stehen auf der Seite einzeln mit ihrer Quelle):

```
DC = Prozessor (gemessen, DS218+) oder Modell (DS213j)
   + DRAM (gemessen, nur DS218+)
   + Platine, Speicher, Netzwerk, Controller  (base_watts)
   + je Platte nach Zustand                   (hdd_active/standby, ssd_active/standby)
   + Lüfter = fan_max_watts * (Prozent/100)^3 (nur DS218+, wenn der Lüfterdienst antwortet)
Steckdose = DC / psu_efficiency + Korrektur aus der Kalibrierung
```

Vorgaben (Spalte *Quelle der Zahl*: Datenblatt oder Faustwert, **nicht an diesen Geräten gemessen**):

| Wert | x86 (DS218+) | ARM (DS213j) | Quelle der Zahl |
|---|---|---|---|
| `base_watts` | 3,5 W | 3,0 W | Faustwert für Platine, Speicher, Netzwerk und Controller |
| `cpu_idle_watts` | 1,8 W (Leerlaufanteil von Package + DRAM, für die Verteilung auf Dienste) | 0,8 W | Faustwert |
| `cpu_max_watts` | 10 W (nur ohne RAPL) | 2,4 W | TDP des J3355; Armada 370 geschätzt |
| `hdd_active_watts` | 4,2 W | 4,2 W | WD30EFRX-Datenblatt (lesen/schreiben 4,4 W, Leerlauf 4,1 W) |
| `hdd_standby_watts` | 0,4 W | 0,4 W | WD30EFRX-Datenblatt |
| `ssd_active_watts` | 0,6 W | 0,6 W | Faustwert für eine SATA-SSD, die meist leer läuft |
| `ssd_standby_watts` | 0,1 W | 0,1 W | Faustwert (SATA-SSDs erreichen Standby kaum) |
| `fan_max_watts` | 1,5 W | 1,5 W | Faustwert |
| `psu_efficiency` | 0,85 | 0,8 | Faustwert für das Netzteil bei niedriger Last |

Alle Werte lassen sich unter `[power.model]` überschreiben; 0 heißt „Vorgabe“.

### 1.3 Genauigkeit, ehrlich

- **Prozessoranteil (DS218+):** RAPL ist ein Modell des Prozessors selbst, kein Messgerät; er stimmt für Trends sehr gut und im Betrag auf wenige Zehntel Watt bis einige Prozent. Das ist der genaueste Teil.
- **Rest:** Datenblattwerte. Gemeinsam mit dem Netzteil-Wirkungsgrad ist die Summe **auf etwa ±20–30 % genau, solange nicht kalibriert wurde**. Auf der DS213j (reines Modell) eher schlechter.
- **Kalibrierung:** Ein Steckdosenmessgerät zwischen Steckdose und Netzteil stecken, die Watt unter *Energie → Abgleichen* eintragen. Das Portal speichert die Differenz zum Modell als festen Aufschlag (`power-calib.json`, Helfer-Verzeichnis) und rechnet ihn auf jede Summe. Das ist ein fester Abstand, kein Faktor; er gilt am besten nahe dem Lastzustand der Messung. Der Aufschlag wird in der Aufstellung als „Korrektur aus der Kalibrierung“ sichtbar, die Genauigkeit zeigt „abgeglichen“. 0 W eintragen (Knopf *Abgleich entfernen*) löscht ihn. `[power.model] wall_offset_watts` setzt einen festen Aufschlag in der Konfiguration (hat Vorrang), `measured_idle_watts` und `measured_idle_notice` zeigen einen eigenen Messwert nur daneben an.
- Die Seite schreibt immer dazu, ob eine Zahl **gemessen**, **Modell** oder **konfiguriert** ist und ob die Summe **abgeglichen**, eine **Schätzung (Prozessor gemessen)** oder **nur gerechnet** ist.

### 1.4 Wer verbraucht wie viel (Verbraucherliste)

Das ist eine **Schätzung**, keine Messung. Verfahren:

1. Von der gemessenen SoC-Leistung (Package + DRAM, ohne RAPL das Modell) wird der **Leerlaufanteil** (`cpu_idle_watts`) als eigene Zeile „Leerlauf“ abgezogen.
2. Der Rest („dynamischer Anteil“) wird nach **CPU-Zeit** verteilt. CPU-Zeit je Verbraucher aus den cgroups (`cpu.stat usage_usec`): `system.slice/docker-<id>.scope` (Container, Name und Compose-Projekt aus der Docker-Liste), `machine.slice/machine-qemu-…-<name>.scope` (VMs, die vCPU-Threads sind darin eingerechnet), `system.slice/*.service` (Dienste, z. B. Samba, Portal), `user.slice/user-<uid>.slice`.
3. Was die Gruppen nicht erklären (Kernel-Threads, Interrupts, sehr kurze Prozesse) steht als „Kernel und kurze Aufträge“.

Grenzen: Platten, Platine, Lüfter und Netzteilverlust werden **nicht** auf Dienste verteilt (sie stehen in der Aufstellung). CPU-Zeit ist kein Strom: ein Dienst, der den Speicher oder die Platte belastet, wird zu niedrig bewertet. Die Verteilung ist eine Beschreibung des Fenster-Durchschnitts. Die Liste zeigt die größten 12, der Rest steht als „kleinere zusammen“.

### 1.5 Plattenzustand ohne Aufwecken

`smartctl -n standby -i /dev/sdX` fragt eine Platte, ohne sie zu wecken: Im Standby antwortet `smartctl` „Device is in STANDBY mode“ (Exit 2) und sendet nichts; eine wache Platte zeigt „Power mode is: ACTIVE or IDLE“. Das Portal fragt nur ATA-Platten; USB-Geräte (der Boot-Flash der DS218+, `sdb`) werden **nie angefasst**, NVMe wird nicht auf Standby geprüft. Pro Platte merkt sich der Helfer, seit wann der Zustand gilt und wie lange sie in den letzten 24 Stunden im Standby war (`power-usage.json`).

### 1.6 Kosten und CO2

`[power] price_per_kwh` (Vorgabe 0,35), `currency` (EUR), `co2_grams_per_kwh` (Vorgabe 380, 0 blendet CO2 aus). Angezeigt: aktuelle Leistung hochgerechnet auf Stunde, Tag, Monat (365/12 Tage) und Jahr, außerdem **heute bisher** aus der tatsächlich aufgezeichneten Energie (Stundenwerte, `power-usage.json`, 8 Tage). Der CO2-Wert ist ein Durchschnittsfaktor des Netzes, kein Echtzeitwert.

### 1.7 Chronik-Reihen und Statusdatei

Das Portal schreibt alle `interval_seconds` die Datei `/run/ananas/power.json` (0644, für Pulse und `ananas-chronik`). **ananas-chronik** liest sie (Abschnitt `[power]` der Chronik-Konfiguration, Vorgabe an) und schreibt:

| Reihe | Einheit | Inhalt |
|---|---|---|
| `power.watts` | W | ganzes Gerät (Schätzung) |
| `power.soc_watts` | W | Prozessor und Speicher (gemessen oder Modell) |
| `power.cost_day` | Währung | Kosten pro Tag bei der aktuellen Leistung |
| `power.app.<name>.watts` | W | Anteil eines Containers (`<name>` = Containername), einer VM (`vm-<name>`) oder eines Dienstes (`svc-<name>`); `idle`, `system` |
| `power.disk.<dev>.state` | – | 0 aktiv, 1 Standby, 2 Schlaf (unbekannt wird nicht geschrieben) |

**Abweichung von der ersten Planung:** Die Reihen heißen `power.app.<name>.watts` (statt `power.<app>.watts`) und `power.disk.<dev>.state` (statt `power.disk.state`), damit ein Container namens „disk“ oder „watts“ keine feste Reihe überdeckt. Eine Datei, die älter als fünf Minuten ist, wird ignoriert.

Schema der Statusdatei (`version` 1): `updated`, `enabled`, `device`, `source` (rapl/model), `accuracy` (calibrated/rapl_model/model), `watts`, `soc_watts`, `consumers[{kind,name,watts}]`, `disks[{name,state,state_code}]`, `cost_per_day`, `currency`, `profile`, `drift[]`, `pending`, `sleep{enabled,blockers[],last_result,last_time}`, `pulse{profile_mismatch,disk_never_standby,sleep_prevented,above_base,baseline_watts,wanted_standby}`.

## 2. Energieprofile

Ein Profil ist ein Satz von Einstellungen. **Fähigkeiten werden erkannt, nicht angenommen:** Für jede Einstellung prüft das Portal beim Lesen, ob dieses Gerät sie kann; nicht unterstützte werden übersprungen und mit Grund angezeigt („nicht auf diesem Gerät: kein USB-Gerät, das schlafen darf“). Die Spalte *Verifiziert* zeigt `read`: **gefunden, aber das Schreiben wurde von den Entwicklern auf diesen Geräten nicht ausprobiert** (siehe 8).

### 2.1 Eingebaute Profile

| Profil | CPU | Platten | Rest |
|---|---|---|---|
| `performance` (Leistung) | Governor `performance`, 100 % Takt, Turbo an | Standby aus | SATA `max_performance`, EEE aus |
| `balanced` (Ausgewogen) | Governor `schedutil`, 100 % Takt, Turbo an | Standby nach 30 min | SATA `med_power_with_dipm`, USB-Auto-Suspend, EEE an |
| `saving` (Sparsam) | `schedutil`, **60 % Takt, Turbo aus** | Standby nach 10 min | SATA `med_power_with_dipm`, USB-Auto-Suspend, PCIe-Runtime-PM, EEE an, LEDs aus |

Kein eingebautes Profil berührt Wake-on-LAN oder den Lüfter. Eigene Profile oder Änderungen stehen in der Konfiguration (ein Profil gleichen Namens ersetzt das eingebaute):

```toml
[power.profiles.night]
label = "Night"
governor = "schedutil"
max_freq_percent = 50      # 10-100 % von cpuinfo_max_freq, auf 100 MHz gerundet
no_turbo = true
standby_minutes = 5        # 0 = Standby aus; 1-20 min in 5-s-Schritten, darüber in 30-min-Schritten bis 330
sata_lpm = "med_power_with_dipm"
usb_autosuspend = true
pci_runtime_pm = true
eee = true
wol = "g"                  # Magic Packet an lassen
fan = 0                    # 0 = automatisch, 25-99 = fester Prozentwert (nur DS218+)
leds_off = true
```

### 2.2 Die Einstellungen im Einzelnen

| Einstellung | Datei / Befehl | Erkennung | Hinweise und Risiken |
|---|---|---|---|
| `governor` | `/sys/devices/system/cpu/cpuN/cpufreq/scaling_governor` | `scaling_available_governors` | DS218+: `performance schedutil` (kein `powersave`). Nicht angebotene Governor werden abgelehnt. DS213j: kein cpufreq |
| `epp` | `…/energy_performance_preference` | Datei vorhanden | DS218+ im Modus `intel_cpufreq` (passiv): **nicht vorhanden** |
| `max_freq_percent` | `…/scaling_max_freq` | `cpuinfo_max_freq`, `cpuinfo_min_freq` | begrenzt auch die Spitzenleistung; Dienste werden langsamer |
| `no_turbo` | `/sys/devices/system/cpu/intel_pstate/no_turbo` | Datei vorhanden | spart Spitzenleistung, kostet Geschwindigkeit |
| `standby_minutes` | `smartctl -s standby,N /dev/sdX`, falls `hdparm` fehlt der Rückfall `hdparm -S N` | nur **drehende ATA-Platten** (SSDs und USB nicht); `smartctl` oder `hdparm` muss da sein | **Der Wert lässt sich nicht von der Platte zurücklesen.** Beim Zurücknehmen wird der Standby auf „aus“ gestellt. `hdparm` ist auf beiden Geräten **nicht installiert**, `smartctl` schon; wer `hdparm` will: `apt install hdparm` |
| `sata_lpm` | `/sys/class/scsi_host/hostN/link_power_management_policy` | Datei vorhanden | `min_power` ist nicht in den eingebauten Profilen (kann bei manchen SSDs Fehler verursachen) |
| `usb_autosuspend` | `/sys/bus/usb/devices/*/power/control` (`auto`/`on`) | Geräte ohne Massenspeicher- und HID-Schnittstelle, keine Root-Hubs | Der **Boot-Flash der DS218+** (USB, Massenspeicher) wird nie angefasst |
| `pci_runtime_pm` | `/sys/bus/pci/devices/*/power/control` | Geräte außer Speicher- (Klasse 01) und Netzwerk-Controllern (Klasse 02) | wenige Geräte betroffen; im Zweifel `saving` nicht benutzen |
| `eee` | `ethtool --set-eee <port> eee on|off` | `ethtool --show-eee` antwortet | DS218+: unterstützt (Zustand „enabled – inactive“); DS213j: ungeprüft |
| `wol` | `ethtool -s <port> wol g|d` | `Supports Wake-on` enthält `g` | DS218+ meldet `pumbg` und steht schon auf `g`; DS213j meldet `pg`, steht auf `d` (aus). Geht beim Neustart verloren (siehe 4) |
| `fan` | `ds218plus-hw`-Befehle (`fan N`, `auto`) | Lüfterdienst antwortet | nur DS218+. **Lüfterwächter:** hält ein Profil den Lüfter fest und wird die CPU ≥ 80 °C oder eine Platte ≥ 52 °C heiß, stellt das Portal den Lüfter sofort auf automatisch. DS213j: den Lüfter regelt das Gerät selbst (hwmon `gpio_fan`) |
| `leds_off` | `/sys/class/leds/*/brightness` = 0 | LEDs, deren Name nicht `amber|red|fault|fail|alarm|warn|error|status` enthält | **Warn- und Status-LEDs bleiben an**, sonst bliebe eine kaputte Platte unbemerkt. DS218+: LEDs hängen am Controller, nicht in sysfs; DS213j: nur die gelben Platten-LEDs, also nichts zu schalten |

Bewusst **nicht** gebaut: C-States (das Kernel-Verhalten auf der DS218+ siehe unten), `powertop --auto-tune` (stellt zu viel pauschal um), Plattenparameter wie APM/AAM, Swappiness und Ähnliches.

!!! note "DS218+: kein CPU-Idle-Treiber"
    `/sys/devices/system/cpu/cpuidle/current_driver` steht auf `none`, obwohl `intel_idle` im Kernel ist: Der Prozessor kommt vermutlich nur bis C1, nicht in die tiefen Schlafzustände. Das ist eine der wahrscheinlichen Ursachen eines höheren Leerlaufverbrauchs. Die Seite zeigt dazu einen Hinweis. Mögliche Stellschrauben sind die C-State-Einstellung im UEFI und der Kernel-Parameter `intel_idle.max_cstate`.

### 2.3 Probe und Rückfall

- Jede Änderung läuft über den Root-Helfer (Eintrag im Änderungsprotokoll mit dem handelnden Benutzer) und dort in einer **eigenen Systemd-Einheit** (`systemd-run`, `nasportal power apply`), weil der Helfer wegen `ProtectKernelTunables` `/sys` nur lesen darf.
- Ein Profil wird mit **Probe** angewendet (`[power] trial_minutes`, Vorgabe 5; 0 = keine Probe): Es bleibt nur, wenn es in der Oberfläche **bestätigt** wird; sonst nimmt es das Portal nach Ablauf selbst zurück. (Die Rücknahme prüft jede Statusabfrage; läuft das Portal nicht, kommt sie erst, wenn es wieder läuft. Ein Neustart verwirft ein unbestätigtes Profil.)
- Schlägt eine Einstellung beim Anwenden fehl, werden **alle schon gesetzten** sofort zurückgestellt; das Profil wird dann nicht aktiv.
- *Zurücknehmen* stellt die Werte vor dem letzten Anwenden wieder her. *Zurück zu den Originalwerten* (`power reset`) stellt jede Einstellung auf den Wert vor der **allerersten** Änderung durch diese Funktion (Basiswert wird beim ersten Schreiben gemerkt).
- Die Seite zeigt, wenn etwas anderes eine Einstellung eines aktiven Profils verändert hat („Profil greift nicht mehr“); die Plattenstandby-Zeit kann nicht verglichen werden.
- **Nach einem Neustart** sind die Kernel-Einstellungen zurück auf den Standard. Die mitgelieferte Beispiel-Unit `packaging/nasportal-power.service.example` ruft `nasportal power restore` auf: wendet das bestätigte Profil (sonst `default_profile`) wieder an. Sie wird **nicht automatisch installiert**.

## 3. Schlafen und Aufwecken

### 3.1 Wie

| Modus | Ablauf | Aufwecken |
|---|---|---|
| `suspend` (Ruhezustand im RAM, `systemctl suspend`) | Der Speicher bleibt unter Strom (wenige Watt), alles friert ein und läuft danach weiter | RTC-Weckalarm (`/sys/class/rtc/rtc0/wakealarm`) oder Magic Packet |
| `poweroff` | sauberes Herunterfahren, nahezu kein Strom | RTC-Alarm (muss die Hardware aus dem ausgeschalteten Zustand zulassen) oder Wake-on-LAN von einem anderen Gerät |

Fähigkeiten: **DS218+:** `/sys/power/state` = `freeze mem disk`, `mem_sleep` = `s2idle [deep]`, RTC `rtc_cmos` mit `wakealarm`: Ruhezustand und RTC-Wecken *sind laut Kernel vorhanden*. **DS213j:** `/sys/power/state` ist **leer**: kein Ruhezustand; nur `poweroff`; RTC `rtc-s35390a` hat eine `wakealarm`-Datei, ob die Hardware daraus einschaltet, ist **ungeprüft** (Marvell-Plattform, vermutlich nicht verdrahtet). Beides wurde **nicht ausprobiert** (kein Suspend, kein Poweroff bei den Proben).

### 3.2 Zeitplan

Ein Schlafplan ist ein Systemd-Timer des vorhandenen Zeitplans (**Aktion `sleep`** neben `reboot` und `poweroff`; *System → Zeitpläne* zeigt ihn mit). Er startet `nasportal power sleep --scheduled --mode suspend --wake 06:30`. Er entsteht nur in der Seite *Energie* mit einer ausdrücklichen **Bestätigung** und nur, wenn `[power] enabled` und `[power.sleep] enabled` an sind und das Gerät das kann (RTC-Alarm vorhanden; für `suspend` auch der Kernel). Der Dienst hat keine Startzeit-Begrenzung, weil `systemctl suspend` erst nach dem Aufwachen zurückkehrt.

Ablauf bei Auslösung:

1. **Aufschub:** Verhindert etwas das Schlafen, prüft der Befehl jede Minute erneut, **bis `[power.sleep] defer_minutes`** (Vorgabe 60) vergangen sind; danach wird das Schlafen **übersprungen** und das Ergebnis „verhindert“ gespeichert (Pulse meldet es).
2. **Konflikt mit anderen Zeitplänen:** Fällt ein geplanter Neustart/Ausschalt-Zeitplan (oder ein anderer Schlafplan) zwischen jetzt und die Weckzeit, gilt das als Verhinderungsgrund.
3. RTC-Alarm setzen und zurücklesen. Misslingt es und es gibt kein Wake-on-LAN (Magic Packet) als Rückweg, wird **nicht** geschlafen.
4. `systemctl suspend` bzw. `poweroff`.
5. Nach dem Aufwachen: Alarm löschen, die `post_wake_units` neu starten (z. B. `wg-quick@wg-<gegenstelle>.service`, damit der Sicherungstunnel wieder aufgeht), Ergebnis speichern.

### 3.3 Prüfungen vor dem Schlafen („würde jetzt verhindert durch …“)

Die Seite zeigt den **Trockenlauf** jederzeit: dieselben Prüfungen wie beim echten Schlafen, ohne zu schlafen. Weiche Gründe lassen sich nur beim manuellen *Jetzt schlafen* mit einem Haken übergehen, **nie** im Zeitplan; harte nie.

| Grund | Prüfung | Vorgabe | Art |
|---|---|---|---|
| Programm läuft | `/proc/*/comm` ist eines aus `busy_processes` (`kopia`, `rsync`, `restic`, `borg`, `apt`, `apt-get`, `dpkg`, `unattended-upgr`, `btrfs`, `mdadm`, `fsck`, `cryptsetup`) | immer | weich |
| Samba-Sitzungen | `smbstatus` zählt Sitzungen | `block_on_smb = true` | weich |
| Anmeldungen | `loginctl list-sessions`: Klasse `user` (SSH, Konsole, auch die SSH-Sitzung eines Sicherungsjobs); die `manager`-Zeilen zählen nicht | `block_on_logins = true` | weich |
| VMs laufen | libvirt; nur für `suspend`; `ignore_vms` nimmt VMs aus | `block_on_vms = true` | weich |
| USV im Batteriebetrieb | `/run/ananas/ups.json` | `block_on_ups = true` | weich |
| Netzwerk beschäftigt | Verkehr des physischen Ports ≥ `busy_net_kbps` KiB/s | `block_on_network = true`, 256 | weich |
| Portal-Aufträge | laufende Aufträge (Updates, ACL-Änderungen …); nur in der Oberfläche sichtbar, **nicht im Zeitplan** | immer | weich |
| Systemd-Sperren | logind-Inhibitoren im Modus `block` mit `sleep` (bzw. `shutdown`); `delay` zählt nicht (libvirt, unattended-upgrades) | immer | weich |
| Wachhalte-Dateien | Dateien in `keep_awake_dir` (siehe 3.4) | immer | weich |
| Zeitplan-Konflikt | siehe oben | immer | weich |
| Modus nicht möglich | kein `mem` in `/sys/power/state` bei `suspend` | – | **hart** |
| kein Weckalarm | `wakealarm` fehlt (und kein Magic Packet möglich) | – | **hart** |

### 3.4 Schlaf-Verhinderer für Dienste

Ein Dienst hält das Gerät wach, indem er

- eine **systemd-Sperre** hält: `systemd-inhibit --what=sleep:shutdown --who=<Name> --why="<Grund>" <Befehl>` (Modus `block`, das macht jedes Skript mit einer Zeile), oder
- `sudo nasportal power inhibit <name> "<Grund>" -- <Befehl> [Argumente]` startet: legt `<keep_awake_dir>/<name>` an (`pid=…`, `reason=…`), führt den Befehl aus und löscht die Datei danach; oder
- von Hand eine Datei `<keep_awake_dir>/<name>` anlegt: Zeilen `reason=…`, optional `pid=<n>` (zählt, solange der Prozess lebt) und `until=<Unix-Zeit>`; eine Datei ohne Schlüssel gilt als Grund. Verwaiste Dateien (Prozess weg, Frist vorbei) werden ignoriert. Vorgabe-Ordner `/run/ananas/keep-awake` (gehört root, entsteht beim ersten `inhibit`).

### 3.5 Empfehlungen für diese beiden Geräte

- **DS218+:** Die Home-Assistant-VM läuft ständig; `suspend` wird deshalb von `block_on_vms` verhindert. Wer sie bewusst mit einfrieren lässt, trägt `ignore_vms = ["homeassistant"]` ein, **nimmt dann aber Home Assistant (Automationen, Sensoren, Alarme) für die Schlafzeit außer Betrieb** und verliert die Verbindung zu Geräten, die ihn brauchen. Auch Paperless, Immich, teddycloud und Samba sind dann nicht erreichbar. Die Toniebox (teddycloud) und Backups erwarten ein wachendes Gerät.
- **DS213j (Sicherungsziel am anderen Standort):** Schlafen nur **außerhalb des Sicherungsfensters** der DS218+ (`[backup]`-Plan, Standard Sonntag 03:00). Läuft eine Sicherung, hält die SSH-Sitzung des Sicherungsbenutzers das Gerät wach. Kein Suspend möglich; `poweroff` mit RTC-Alarm ist ungeprüft; Wake-on-LAN ist dort aus.
- **Tunnel:** `post_wake_units = ["wg-quick@wg-<gegenstelle>.service"]` startet den WireGuard-Tunnel nach dem Aufwachen neu (Name der Unit auf dem Gerät prüfen: `systemctl list-units 'wg-quick@*'`). Ein Gerät, das schläft, ist für den Sicherungspartner nicht erreichbar; **zwei schlafende Geräte wecken sich nicht gegenseitig.**

## 4. Wake-on-LAN

- **Dieses Gerät:** Die Seite zeigt Port, MAC, unterstützte Arten (`pumbg`) und den aktuellen Zustand (`g` = Magic Packet an). *Einschalten* setzt `ethtool -s <port> wol g`. **Die Einstellung geht beim Neustart verloren**; dauerhaft wird sie mit einer Profileinstellung `wol = "g"` (mit `restore`-Unit) oder besser mit der Systemd-Datei `packaging/nasportal-power-wol.link.example` (`WakeOnLan=magic`, nach `/etc/systemd/network/10-wol.link`).
- **Andere Geräte** (`[[power.peers]]`: `name`, `mac`, optional `broadcast`, `host`, `probe_port`): Knopf *Wecken* sendet ein Magic Packet (6×0xFF, dann 16× die MAC, UDP-Broadcast Port 9). Die Ampel zeigt, ob `host` auf `probe_port` (22) antwortet.
- **Beliebige MAC:** Eingabefeld mit optionaler Broadcast-Adresse.
- **Grenze:** Das Paket bleibt im lokalen Netz. Ein Broadcast kommt **nicht** durch den Sicherungstunnel; ein Gerät am anderen Standort lässt sich nur von einem Gerät in dessen Netz wecken (oder per Router-Funktion dort, nicht Teil dieser Funktion).
- Raw-Frames (EtherType 0x0842) sind nicht umgesetzt.

## 5. Oberfläche, Rechte, Schnittstellen

- Seite **Energie** (Route `/energy`) unter *System* (im Desktop: Einstellungen → Energie), auf der Übersicht eine Zeile „Energie: etwa X W, Y € pro Tag“.
- Lesen: jede Sitzung. Ändern (Profil, Schlafen, WoL, Kalibrierung, Wecken): **Administratoren**, mit CSRF-Prüfung, im Änderungsprotokoll.
- API: `GET /api/power`, `POST /api/power/profile`, `…/profile/confirm|revert|reset`, `…/calibrate`, `…/wol`, `…/wake`, `…/sleep`, `…/sleep-schedule` (siehe [API-Referenz](../reference/api.md)).
- Befehlszeile: `nasportal power status|apply|revert|confirm|reset|restore|wol|wake|sleep|inhibit` (siehe [CLI-Referenz](../reference/cli.md)).
- Konfiguration: `[power]`, `[power.model]`, `[power.sleep]`, `[[power.peers]]`, `[power.profiles.<name>]` ([Konfigurationsreferenz](../reference/config.md)).

## 6. Pulse

Die Prüfung `power` (`[checks.power]`) liest `/run/ananas/power.json` und gibt Hinweise (höchstens Warnung): Profil greift nicht mehr; drehende Platte seit einer Woche nie im Standby, obwohl das Profil es verlangt; Schlafplan wurde zuletzt verhindert (mit Gründen); Verbrauch seit über einer Stunde deutlich über dem Üblichen (20. Perzentil der Stundenmittel der letzten Woche, mindestens 24 Stunden Daten, `> 1,6×` und `> +3 W`). Kein File oder veraltete Datei: still.

## 7. Risiken

- **Schlafen unterbricht Dienste und Sicherungen.** Die Prüfungen mindern das, ersetzen aber keine Absprache mit den Nutzern.
- Profile können Dienste verlangsamen (`saving`: 60 % Takt, Turbo aus). Die Probe nimmt sie zurück, wenn niemand bestätigt.
- `standby_minutes` auf einer Platte, die ständig kurz angefragt wird, erzeugt mehr Anläufe (Verschleiß) als Ersparnis. Ein Standby unter 10 Minuten lohnt nur für Platten, die wirklich lange ruhen.
- Ein fester Lüfterwert kann zu warm werden (Wächter siehe 2.2); bei Zweifel `fan = 0`.
- Das Portal ändert nie BIOS/UEFI-Einstellungen.

## 8. Geprüft und ungeprüft

**Geprüft** (reale, nur lesende Proben und Tests mit gefälschten Dateisystemen):

- RAPL auf der DS218+ lesen und in Watt rechnen (Tabelle unten); Überlauf, Glitch, fehlende Rechte (Test).
- Plattenzustand `smartctl -n standby -i` auf beiden Geräten (ATA-SSD, WD-Red-Platten, USB-Flash), Parser auf Standby/Schlaf/aktiv/USB-Brücke/Rechtefehler (Test).
- Fähigkeitserkennung gegen den echten sysfs-Aufbau beider Geräte (nur Lesen).
- Magic Packet (102 Bytes) über UDP auf Loopback, Zeitplan-, Verhinderer- und Konfliktlogik, Rückfall bei Teilfehlern, Probe-Ablauf (Tests mit gefälschtem sysfs).

**Nicht geprüft, ehrlich:**

- **Kein einziges Schreiben auf einem echten Gerät**: weder ein Profil noch `smartctl -s standby`, `ethtool -s`, EEE, Lüfter. Die Schreibwege sind getestet, aber nur gegen gefälschte Verzeichnisse. Erster echter Test: Profil *auf Probe* anwenden.
- **Kein Suspend, kein Poweroff, kein Aufwecken** (auch nicht per RTC oder WoL) auf einem Gerät; ob die DS218+ aus `suspend` zuverlässig aufwacht (Firmware, Controller, VM, Netzwerk) und ob die DS213j aus dem Poweroff per RTC oder WoL einschaltet, ist nicht gesichert.
- Standby von SSDs (Samsung 870 EVO): Die Platte antwortet immer „ACTIVE or IDLE“; Ersparnis sehr klein.
- Genauigkeit der Summe gegen ein echtes Steckdosenmessgerät: **nicht verglichen**. Die Vorgabewerte sind Datenblatt-Schätzungen.
- Verbraucherliste ist ein Modell aus CPU-Zeit und nicht mit einer Messung verglichen.
- Ob `smartctl -s standby,N` auf der WD Red wirkt (statt `hdparm -S`), ist ungeprüft.
- Die Nachlaufzeit des WireGuard-Tunnels nach dem Aufwachen ist nicht gemessen.

## 9. Fehlerbilder

| Beobachtung | Ursache und Abhilfe |
|---|---|
| Seite zeigt „Messen, Änderungen aus“ | `[power] enabled = false` (Vorgabe). In `/etc/nasportal/config.toml` einschalten, `sudo systemctl restart nasportal nasportal-helper` |
| „RAPL counters are readable by root only“ im Fehlerfeld | Der Helfer läuft nicht als root oder kommt nicht an `/sys/class/powercap`; `systemctl status nasportal-helper` |
| Leistung 0 / „erstes Messfenster“ bleibt | Die Messung braucht zwei Werte im Abstand ≥ 1 s; Helfer neu gestartet? Portal-Schleife läuft nur mit Statusdatei-Pfad nicht leer |
| Verbraucherliste leer | CPU-Zeit nicht lesbar (`/sys/fs/cgroup` v1 statt v2) oder Docker-Liste leer |
| Profil sofort wieder weg | Probe nicht bestätigt (Standard 5 min), oder ein Neustart; bestätigen und die `restore`-Unit einrichten |
| „Profil greift nicht mehr“ | ein anderes Programm (z. B. `tuned`, `cpufrequtils`, `power-profiles-daemon`) stellt den Governor um; abschalten |
| Plattenstandby wirkt nicht | Platte wird von Diensten geweckt (Pulse: *nie im Standby*); Container-Protokolle, Docker-Healthchecks, Datenbanken, Btrfs-`commit`-Takt prüfen; `smartctl -s standby,N` wird von manchen Firmwares ignoriert |
| „Schlafen würde verhindert durch …“ | steht in der Liste, jede Zeile nennt den Grund; `kopia` läuft, Benutzer angemeldet, VM läuft … |
| Gerät schläft nicht und meldet keinen Grund | der Zeitplan hat `defer_minutes` aufgebraucht: *letzter Versuch: verhindert*; Journal: `journalctl -u nasportal-power-<id>.service` |
| Gerät wacht nicht auf | RTC-Alarm gesetzt? (`cat /sys/class/rtc/rtc0/wakealarm`) bei `poweroff` unterstützt die Hardware das Einschalten nicht; Wake-on-LAN im UEFI/Treiber prüfen; im Notfall am Gerät einschalten |
| Tunnel nach dem Aufwachen weg | `post_wake_units` fehlt oder falsch; `systemctl restart wg-quick@wg-<gegenstelle>` von Hand |
| Magic Packet kommt nicht an | anderes Netz (Broadcast kommt nicht durch den Tunnel), Zielgerät hat Wake-on-LAN aus (`ethtool eth0` zeigt `Wake-on: d`) oder wurde nicht sauber heruntergefahren |
