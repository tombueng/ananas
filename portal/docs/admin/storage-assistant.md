# Speicher-Assistent: zweite Platte und Btrfs-RAID1

Die DS218+ (nas1) hat zwei Schächte, aber nur eine SSD. Der Speicher-Assistent führt einen Administrator Schritt für Schritt durch den Einbau einer **zweiten Platte in Schacht 2** und die Umwandlung des Datenvolumes von „eine Platte“ in **Btrfs-RAID1** (jede Datei zweimal, auf beiden Platten). Er steht auf der Seite *Speicher* unter den Dateisystemen („Zweite Platte und RAID1“).

!!! danger "Vorsicht: schreibt auf Platten"
    Der Assistent formatiert und verändert Platten. Vor dem ersten Einsatz: frische Sicherung, den Plan lesen, die Befehle mit dem Abschnitt [Manuelle Befehle](#manuelle-befehle) vergleichen und einen Termin wählen, an dem die NAS Stunden langsam sein darf.

## Was der Assistent tut und was nicht

| Tut | Tut nicht |
|---|---|
| neue Platte erkennen (`lsblk`), nur eine **leere, unpartitionierte** Platte vorschlagen | eine Platte mit Partitionen, Dateisystem- oder Partitionstabellen-Signatur anfassen (im RAID1-Ablauf löscht er nie eine Signatur; das ist ausdrücklich Aufgabe des [Plattenmanagers](#speicher-assistent-2-platten-und-volumes)) |
| SMART lesen, SMART-Kurztest starten | USB-, Wechsel- und Hotplug-Platten benutzen |
| Plan zeigen (Trockenlauf) mit allen Befehlen | die Systemplatte oder ein Gerät des Datenvolumes verändern |
| Partition und **LUKS2** anlegen, mit **demselben Schlüssel** wie der vorhandene Datencontainer | ein neues Schlüsselverfahren erfinden, den TPM neu binden oder `/etc/crypttab` schreiben |
| `btrfs device add`, dann `btrfs balance start -dconvert=raid1 -mconvert=raid1` als Auftrag mit Fortschritt und Abbruch | die **Systempartition** spiegeln (nur das Datenvolume wird RAID1) |
| Sicherungsstand prüfen (Kopia, älter als 24 h → Warnung und ausdrückliche Bestätigung) | `crypttab` oder `fstab` schreiben (nur Vorschlagszeilen) |
| zusätzlich (Assistent 2): Platten verwalten, neues Volume anlegen, Platte bei degradiertem RAID1 ersetzen, auf weniger Platten zurückbauen | die Einhängeoption `degraded` setzen, Systemplatten oder eingehängte Platten verändern |
| Status anzeigen, Fehlerzähler, Pulse-Datei bei degradiertem RAID1 | die Einhängeoption `degraded` setzen |

## Voraussetzungen (so ist die DS218+ aufgebaut)

Auf einer DS218+ mit Debian gilt:

* Die SSD hat eine GPT mit zwei LUKS2-Partitionen: `system` (64 GiB, TPM-gebunden über Clevis) und `daten` (Rest).
* `daten` wird mit einer **Schlüsseldatei** `/etc/luks-keys/daten.key` geöffnet (Rechte 0400, liegt nur auf der verschlüsselten Systempartition). Zusätzlich hat der Container ein Wiederherstellungs-Passwort. `/etc/crypttab`: `daten UUID=… /etc/luks-keys/daten.key luks,discard`.
* Auf `/dev/mapper/daten` liegt Btrfs, eingehängt unter `/srv/dev-disk-by-uuid-<uuid>`, `/volume1` ist ein Verweis darauf. Profile zunächst `Data single`, `Metadata DUP`.

Der Assistent **übernimmt dieses Verfahren**: der neue Container bekommt denselben Schlüssel (die Schlüsseldatei), liegt in `crypttab` mit Schlüsseldatei und öffnet sich damit wie `daten` nach dem Entsperren der Systempartition per TPM. Er prüft nur, ob die Schlüsseldatei da, nicht leer und nicht für andere lesbar ist; er liest den Schlüssel nie selbst, `cryptsetup` bekommt nur den Dateipfad.

Außerdem nötig: `sfdisk`, `lsblk`, `cryptsetup`, `btrfs-progs`, `udevadm` (alle in Debian vorhanden) und für die SMART-Prüfung `smartmontools`.

## Einschalten

Standardmäßig ist alles **aus**. In `/etc/nasportal/config.toml`:

```toml
[storage_assistant]
enabled = true
```

dann `sudo systemctl restart nasportal-helper nasportal`. Alle Schlüssel mit Vorgaben stehen in der [Konfigurationsreferenz](../reference/config.md). Solange `enabled = false` gilt, verweigert der **Helfer** (nicht nur die Oberfläche) jeden Schritt mit „assistant is off“ und führt keinen Plattenbefehl aus. Die Seite zeigt dann nur den lesenden Zustand des Volumes (Profile, Geräte, Fehlerzähler). Nach dem Umbau darf `enabled = true` bleiben: die zerstörerischen Schritte brauchen weiter jedes Mal die getippte Bestätigung.

## Ablauf

Die Seite leitet den Zustand jedes Mal **aus dem System** ab (nie aus einer gespeicherten Marke). Nach einem Neustart oder einem Abbruch steht sie also an der richtigen Stelle.

| Stand (`stage`) | Bedeutung | Was die Seite anbietet |
|---|---|---|
| `disabled` | Assistent aus | nur Anzeige |
| `unavailable` | Volume nicht lesbar (kein Btrfs, `btrfs` fehlt) | Fehlermeldung |
| `no_disk` | ein Gerät, keine verwendbare neue Platte | Hinweis zum Einbau |
| `ready_to_prepare` | neue Platte gefunden | Plan, SMART-Kurztest, Platte vorbereiten |
| `ready_to_add` | Platte hat die LUKS-Partition und ist geöffnet, aber noch nicht im Volume | `crypttab`-Zeile, Aufnehmen und Umwandeln |
| `ready_to_balance` | zweites Gerät im Volume, Profile noch nicht RAID1 | Umwandlung starten |
| `balancing` | Umwandlung läuft oder ist angehalten | Fortschritt, Protokoll, Abbrechen |
| `done` | Daten und Metadaten RAID1 auf mindestens zwei Geräten | Hinweise |

### 1. Neue Platte erkennen

`lsblk -J -b -p` liefert den Baum. Eine Platte ist nur **verwendbar**, wenn alles gilt:

* ganze Platte (`sdX`, `nvmeXnY`), nicht schreibgeschützt, nicht Wechsel-/Hotplug-Platte, Anschlussart in `transports` (Vorgabe `sata`, `ata`, `nvme`; `usb` nie);
* **keine** Partitionen, **kein** Dateisystem, **keine** Partitionstabelle, nichts eingehängt, kein Swap;
* nicht Teil des Datenvolumes und nicht die Systemplatte (jedes Gerät im Baum wird gegen die Geräte des Volumes geprüft);
* **hat eine Seriennummer** (sonst lässt sie sich nicht bestätigen);
* mindestens so groß wie das größte Gerät des Volumes **plus 32 MiB** (GPT und LUKS2-Kopf kosten etwa 18 MiB; eine gleich große Platte wäre kleiner als das vorhandene Gerät, und die Spiegelung bekäme nicht alles unter).

Nicht verwendbare Platten stehen mit dem Grund in der Liste (`mounted`, `in_volume`, `has_partitions`, `too_small`, …), sind aber nicht wählbar. Eine gebrauchte Platte mit Signatur muss ein Mensch bewusst leeren (`wipefs -a`, oder im [Plattenmanager](#speicher-assistent-2-platten-und-volumes) mit getippter Bestätigung); der RAID1-Ablauf tut das nie von selbst.

### 2. SMART-Kurzprüfung

*SMART-Kurztest starten* ruft `smartctl -t short <Platte>` auf (die Platte testet selbst, etwa zwei Minuten). Der Plan zeigt das Ergebnis:

* **hält auf:** `smart_failed` (Gesamturteil „failed“), `smart_selftest_failed` (letzter Selbsttest fehlgeschlagen);
* **Warnung:** `smart_sectors` (umgelagerte, anstehende oder nicht korrigierbare Sektoren; eine neue Platte hat keine), `smart_unknown` (nicht lesbar), `smart_no_selftest` (noch kein Selbsttest gelaufen).

### 3. Plan anzeigen (Trockenlauf)

*Diese Platte prüfen und den Plan zeigen* ändert nichts. Der Plan enthält:

* die **Befehle** aller sieben Schritte, genau so, wie der Helfer sie später startet;
* **Blocker** (der Plan ist gesperrt) und **Warnungen**;
* den Text, den man zum Bestätigen tippt: `<Gerät> <Seriennummer>`, zum Beispiel `/dev/sdb S6PXNG0R123456E`;
* den Sicherungsstand.

| Schritt | Befehl | Wer |
|---|---|---|
| 1 `partition` | `printf 'label: gpt\ntype=CA7D7CCB-63ED-4C53-861C-1742536059CC, name=daten2\n' \| sfdisk --quiet --wipe never --wipe-partitions never /dev/sdb` | Assistent (zerstörerisch) |
| 2 `luks_format` | `cryptsetup luksFormat --batch-mode --type luks2 --label daten2 --key-file /etc/luks-keys/daten.key /dev/sdb1` | Assistent (zerstörerisch) |
| 3 `luks_open` | `cryptsetup open --allow-discards --type luks2 --key-file /etc/luks-keys/daten.key /dev/sdb1 daten2` | Assistent |
| 4 `keyslot` | `cryptsetup luksAddKey --key-file /etc/luks-keys/daten.key /dev/sdb1` (fragt das Wiederherstellungs-Passwort) | **von Hand**, empfohlen |
| 5 `crypttab` | `echo 'daten2 UUID=<uuid> /etc/luks-keys/daten.key luks,discard' >> /etc/crypttab` | **von Hand**, Pflicht |
| 6 `device_add` | `btrfs device add /dev/mapper/daten2 /srv/dev-disk-by-uuid-<uuid>` | Assistent (zerstörerisch) |
| 7 `balance` | `btrfs balance start -dconvert=raid1 -mconvert=raid1 /srv/dev-disk-by-uuid-<uuid>` | Assistent (Auftrag) |

Warum die beiden Handschritte nicht automatisch laufen: Schritt 4 braucht das Wiederherstellungs-Passwort, das das Portal nie sieht. Schritt 5 ändert die Startkonfiguration; das Portal schreibt sie nicht, prüft aber, ob die Zeile da ist (Name `daten2` und die LUKS-UUID), und **verweigert Schritt 6 ohne sie**: sonst wäre das Volume nach dem nächsten Neustart unvollständig. Die fertige Zeile mit der echten UUID zeigt die Seite zum Kopieren.

Weitere Blocker: `volume_degraded`, `balance_running`, `already_raid1`, `volume_has_multiple_devices`, `key_file_missing` / `key_file_invalid` / `key_file_permissions`, `not_enough_space` (die belegten Daten passen mit Spiegel nicht auf das kleinere Gerät, gerechnet mit 95 % Füllung). Warnungen, die immer gelten: `system_not_mirrored`, `window_unmirrored`, `degraded_boot_manual`; dazu `backup_stale`, `backup_unknown`, `no_recovery_keyslot`.

### 4. Sicherungsstand

Der Assistent liest die Spuren der Kopia-Aufträge: `<backup_trace_dir>/<Auftrag>.ok` (Vorgabe `/var/lib/kopia`), deren Änderungszeit der Zeitpunkt der letzten erfolgreichen Sicherung ist (dieselben Dateien, die die Pulse-Prüfung benutzt). Mit `backup_jobs = []` zählt die **jüngste** Spur aller Aufträge; mit einer Liste muss **jeder** genannte Auftrag frisch sein (die **älteste** Spur entscheidet, eine fehlende Spur heißt „unbekannt“). Zusätzlich steht der jüngste lokale Snapshot als Information da (er entscheidet nichts: lokale Snapshots liegen auf demselben Volume).

Ist die Sicherung **älter als `max_backup_age_hours` (24 h) oder unbekannt**, zeigt der Plan `backup_stale`/`backup_unknown`, und *Aufnehmen* und *Umwandlung* verlangen ein Häkchen („Ich bestätige, dass ich trotzdem eine brauchbare Sicherung habe“). Der Helfer lehnt ohne `confirm_backup` ab. Rat: nicht bestätigen, sondern eine Sicherung laufen lassen (`systemctl start kopia-<Auftrag>.service`) und den Assistenten danach neu laden. Die Spur sagt nur, dass der Auftrag lief, nicht, dass die Wiederherstellung funktioniert: die [Wiederherstellungsprobe](restore-test.md) ist dafür da.

### 5. Platte vorbereiten (Schritte 1 bis 3)

*Platte vorbereiten …* fragt mit Dialog nach und verlangt `<Gerät> <Seriennummer>` getippt. Der Helfer prüft **erneut**: Gerätename gegen das Muster `^/dev/(sd[a-z]{1,2}|nvme[0-9]{1,2}n[0-9]{1,2})$`, die Platte gegen den frischen `lsblk`-Baum, die Bestätigung gegen die Seriennummer, die `lsblk` meldet (nie gegen einen Wert des Aufrufers). Dann `sfdisk`, Warten auf udev, Kontrolle, dass die eine Partition erschienen ist (sonst wird **nichts formatiert**), `luksFormat`, `open`. Das Volume wird nicht angefasst. Ein Fehler in der Mitte bricht ab und meldet, wo (siehe [Fehlerbilder](#fehlerbilder)).

### 6. `crypttab` und Wiederherstellungs-Passwort (Handarbeit)

Die Seite zeigt die `crypttab`-Zeile und wartet. Nach `sudo nano /etc/crypttab` (Zeile anhängen) erkennt sie sie bei der nächsten Aktualisierung (alle 30 s oder Seite neu laden). Empfohlen: `cryptsetup luksAddKey` (Schritt 4), damit der Container wie `daten` ein Wiederherstellungs-Passwort hat; ohne es hängt alles an der Schlüsseldatei. Die Seite zeigt die Zahl der Schlüsselplätze; ein einziger löst die Warnung `no_recovery_keyslot` aus. Ob die Zeile stimmt, zeigt erst der nächste Neustart (danach `lsblk` und `journalctl -b -u systemd-cryptsetup@daten2`); deshalb den Neustart nicht erst mitten in die Umwandlung legen.

### 7. Aufnehmen und umwandeln (Schritte 6 und 7)

Die Schaltfläche *Platte aufnehmen und RAID1-Umwandlung starten …* macht beides **hintereinander** mit derselben Bestätigung, weil zwischen `device add` und dem Ende der Umwandlung neue Daten **ohne Kopie** auf beide Platten verteilt werden (`window_unmirrored`): fällt in dieser Zeit eine Platte aus, sind Dateien verloren. Der Helfer hat zwei getrennte Operationen (`storage_assist.add`, `storage_assist.balance`); schlägt die zweite fehl, steht die Seite auf `ready_to_balance` mit gelber Warnung und bietet *RAID1-Umwandlung starten …* an.

`device add` wird **ohne `-f`** aufgerufen: hätte der Container wider Erwarten schon ein Dateisystem, verweigert Btrfs.

Die Umwandlung ist ein **Auftrag** (`internal/jobs`, Sperre `storage-balance`, ein Lauf zur Zeit):

* Befehl: `btrfs balance start -dconvert=raid1 -mconvert=raid1 <Einhängepunkt>`. Ist schon ein Teil RAID1 (nach Abbruch), hängt der Assistent `,soft` an (`-dconvert=raid1,soft -mconvert=raid1,soft`: bereits umgewandelte Chunks werden übersprungen); ist die Umwandlung **angehalten**, nimmt er `btrfs balance resume`.
* Fortschritt: alle 15 s fragt der Auftrag `btrfs balance status` und schreibt `##progress <Prozent>` und „balance: N of about M chunks (P %)“ ins Protokoll; Seite und Auftragsfenster zeigen den Balken.
* Abbrechen: *Umwandlung abbrechen* führt `btrfs balance cancel` aus. Btrfs hält nach dem aktuellen Chunk an; das Volume bleibt konsistent, schon umgewandelte Chunks bleiben gespiegelt. Der Auftrag endet als „fehlgeschlagen“ mit dem Text „cancelled by an administrator …“. Später erneut starten setzt fort.
* Ende: der Auftrag liest `btrfs filesystem df` und gilt nur als erfolgreich, wenn **Data und Metadata** nur noch RAID1 sind. Sonst steht der Befund im Protokoll und der Auftrag schlägt fehl.
* Dauer: je nach Datenmenge Stunden (alles wird gelesen und doppelt geschrieben, über LUKS auf einem Celeron J3355). Die NAS bleibt benutzbar, aber langsamer. **Nicht ausschalten**, den Dienst `nasportal-helper` nicht neu starten (der Auftrag läuft als Kindprozess des Helfers; ein Neustart des Dienstes beendet `btrfs`, Btrfs hält die Umwandlung dann an). Ein Auftrag endet nach `jobs.MaxDuration` (6 h); die Umwandlung ist dann angehalten, ein erneuter Start setzt fort.

## Bestätigungen, Audit, Sicherheit

* **Getippte Bestätigung** `<Gerät> <Seriennummer>` für *Vorbereiten*, *Aufnehmen/Umwandeln* und *Umwandlung starten*. Der Helfer akzeptiert `/dev/sdb NEW2` und `sdb new2` (Seriennummer ohne Rücksicht auf Groß-/Kleinschreibung), nichts anderes (kein dritter Teil, kein anderes Gerät). Die Seriennummer stammt aus `lsblk`, nicht vom Aufrufer.
* **Standard aus**, im Helfer erzwungen. Schreibende Operationen nur für Administratoren (Gruppe aus `[auth] admin_groups`) mit CSRF-Kopf.
* **Keine Shell**: jedes Programm bekommt eine Argumentliste (`sysexec`). Der einzige Wert des Aufrufers, der in einen Befehl gelangt, ist der Gerätename, und er muss das Muster oben erfüllen **und** in der frischen `lsblk`-Liste eine ganze Platte sein. Mapper-Name, Schlüsseldatei, Einhängepunkt kommen aus der Konfiguration und werden beim Laden gegen `[A-Za-z0-9._/@+-]` und `..` geprüft; `mapper_name` darf nicht `daten` oder `system` sein.
* **Audit**: jede Operation außer `status` und `plan` steht im Änderungsprotokoll (`/var/log/nasportal/audit.log`) mit Benutzer, Adresse, Gerät, getipptem Text, Ergebnis (auch Ablehnungen) und der Auftragsnummer: `storage_assist.smart_test`, `.prepare`, `.add`, `.balance`, `.cancel`, und die der [Platten und Volumes](#speicher-assistent-2-platten-und-volumes): `storage_manager.disk_op`, `.volume_create`, `.replace_prepare`, `.replace`, `.shrink`.
* **Eine Operation zur Zeit** (Sperre im Helfer); jede prüft Zustand und Plan beim Aufruf **neu**.

## Statusseite

Die Seite zeigt immer (auch bei `enabled = false`):

* **Profile** je Typ (`Data`, `Metadata`, `System`), zum Beispiel `single`/`DUP`/`DUP` vorher und `RAID1`/`RAID1`/`RAID1` nachher; bei halber Umwandlung zwei Einträge (`single + RAID1`).
* **Geräte** (`btrfs filesystem show --raw`) mit Größe, Belegung, `fehlt`-Marke.
* **Fehlerzähler** je Gerät aus `btrfs device stats` (Schreiben, Lesen, Flush, Prüfsumme, Generation). Ein Zähler über null färbt die Seite gelb. Zurücksetzen erst nach Behebung der Ursache: `btrfs device stats -z <Einhängepunkt>` (das Portal setzt nie zurück).
* **Stufe** (`level`): `critical` (Gerät fehlt: RAID1 degradiert), `warning` (Fehlerzähler, oder zwei Geräte ohne Spiegelung), `info` (Umwandlung läuft), sonst `ok`.

## Pulse: Statusdatei und Warnung bei degradiertem RAID1

Der Web-Dienst fragt den Helfer alle `[storage_assistant] interval_seconds` (300) und schreibt `/run/ananas/storage-raid.json` atomar (0644). Geschrieben wird, solange der Assistent **an** ist **oder** das Volume zwei oder mehr Geräte hat (ein laufendes RAID wird auch bei `enabled = false` überwacht); ein Einzelplatten-Volume mit ausgeschaltetem Assistenten bekommt keine Datei. `status_file = ""` schaltet das Schreiben ab. Das Verzeichnis ist dasselbe wie bei [USV](ups.md) und [Quoten](quotas.md).

```json
{
  "version": 1,
  "updated": 1764660000,
  "enabled": true,
  "level": "critical",
  "stage": "done",
  "redundant": false,
  "degraded": true,
  "missing": 1,
  "devices": 2,
  "errors": 0,
  "balancing": false,
  "profiles": {"data": ["RAID1"], "metadata": ["RAID1"], "system": ["RAID1"]},
  "message": "RAID1 degraded: 1 of 2 devices missing"
}
```

`level` ist `ok`, `warning` oder `critical`; eine Pulse-Prüfung soll bei `critical` (`degraded: true`) den Kanal „kritisch“ und bei `warning` „Warnung“ auslösen, und eine Datei, die älter als etwa 15 Minuten ist, als „Statusdienst steht“ melden. **nasmelder liest die Datei nicht**; es gibt keine Pulse-Prüfung dafür. Bis dahin zeigt nur die Seite *Speicher* den Zustand.

## Risiken

| Risiko | Wirkung | Gegenmittel |
|---|---|---|
| falsche Platte erwischt | Datenverlust auf dieser Platte | Seriennummer tippen und mit dem Aufkleber vergleichen; nur leere Platten ohne Signatur; Systemplatte und Volume-Geräte gesperrt |
| Platte fällt während der Umwandlung aus | die Umwandlung bricht ab; bis zum Ende nicht gespiegelt | frische Sicherung vorher; zwischen `add` und Ende keine Pause machen |
| Strom weg / Neustart mitten in der Umwandlung | Btrfs bleibt konsistent, Umwandlung angehalten | `btrfs balance resume` bzw. erneut starten; USV nutzen |
| `crypttab`-Zeile fehlt | nach dem Neustart fehlt ein Gerät, das Volume bindet nicht ein | der Assistent verweigert `device add` ohne Zeile |
| Systempartition ungespiegelt | Ausfall der ersten Platte: System neu aufsetzen, die **Daten** sind auf der zweiten Platte | Konfigurationssicherung ([Sicherung](backup-guide.md)) |
| RAID ist keine Sicherung | Löschen, Verschlüsseln durch Schadsoftware, Brand, Diebstahl gelten für beide Platten | Kopia-Sicherung zum anderen Standort bleibt |
| beide Platten gleichzeitig am selben Netzteil/Controller | gemeinsame Ursache | nicht lösbar, Sicherung |
| Last und Dauer | NAS langsam, Home-Assistant-VM und Paperless laufen langsamer | Zeitpunkt wählen (Nacht, Wochenende) |
| Boot mit fehlender Platte | Volume bindet ohne `degraded` nicht ein, Dienste starten nicht | siehe [Fehlerbilder](#fehlerbilder); das Portal setzt `degraded` nie |

## Rückfall und Rückbau

Bis einschließlich Schritt 5 ist das Volume unberührt: die neue Platte lässt sich verwerfen.

* **Nach Schritt 1 bis 3 (vorbereitet), vor dem Aufnehmen:** `sudo cryptsetup close daten2`, die `crypttab`-Zeile entfernen, dann die Platte leeren (nur nach Gerätename und Seriennummer prüfen!): `sudo wipefs -a /dev/sdb1 && sudo wipefs -a /dev/sdb` (oder `sfdisk --delete /dev/sdb`). Danach erkennt der Assistent sie wieder als neue Platte.
* **Während der Umwandlung:** *Umwandlung abbrechen* (`btrfs balance cancel`). Das Volume bleibt benutzbar mit gemischten Profilen. Weiter später oder zurück (nächster Punkt).
* **Zurück zu einer Platte** (Rückbau; im Reiter „Auf weniger Platten zurück“ als Plan und Auftrag, hier die Handarbeit; Sicherung vorher):

    ```
    sudo btrfs balance start -dconvert=single -mconvert=dup /srv/dev-disk-by-uuid-<uuid>
    sudo btrfs device remove /dev/mapper/daten2 /srv/dev-disk-by-uuid-<uuid>
    ```

    `device remove` verschiebt die Daten auf das bleibende Gerät und braucht dort genug freien Platz. Erst auf `single` umwandeln, weil Btrfs bei RAID1 nicht unter zwei Geräte geht. Dann `crypttab`-Zeile entfernen, `cryptsetup close daten2`.
* **Eine Platte ist defekt (RAID1 degradiert):** Volume liest weiter. Neue Platte im Reiter „Platte ersetzen“ vorbereiten und ersetzen (Plan und Auftrag, siehe oben); von Hand heißt das: `sudo btrfs replace start <devid-der-fehlenden> /dev/mapper/daten3 /srv/dev-disk-by-uuid-<uuid>`; die `devid` steht in `btrfs filesystem show`. Fehlt die Platte beim Start, bindet Debian das Volume nicht ein: einmalig `sudo mount -o degraded /dev/mapper/daten /srv/dev-disk-by-uuid-<uuid>`, nach dem Ersetzen ohne `degraded` normal.

## Manuelle Befehle

Der ganze Ablauf ohne Portal (zum Vergleichen und als Rückfallebene). `X` ist die neue Platte, `/mnt` der Einhängepunkt des Datenvolumes (`readlink -f /volume1`). Erst lesen, **dann** ändern:

```bash
# Zustand lesen (ändert nichts)
lsblk -o NAME,SIZE,TYPE,TRAN,SERIAL,FSTYPE,PTTYPE,MOUNTPOINTS
sudo btrfs filesystem show --raw /mnt ; sudo btrfs filesystem df -b /mnt
sudo btrfs device stats /mnt ; sudo btrfs balance status /mnt
sudo smartctl -a /dev/sdX ; sudo smartctl -t short /dev/sdX     # Ergebnis nach 2 Minuten: smartctl -l selftest /dev/sdX
sudo cryptsetup luksDump /dev/sdX1 | sed -n '/Keyslots/,/Tokens/p'
stat -c '%a %U %s' /etc/luks-keys/daten.key                     # 400 root, nicht leer

# Vorbereiten (zerstörerisch für /dev/sdX)
printf 'label: gpt\ntype=CA7D7CCB-63ED-4C53-861C-1742536059CC, name=daten2\n' | sudo sfdisk --quiet --wipe never --wipe-partitions never /dev/sdX
sudo udevadm settle
sudo cryptsetup luksFormat --batch-mode --type luks2 --label daten2 --key-file /etc/luks-keys/daten.key /dev/sdX1
sudo cryptsetup open --allow-discards --type luks2 --key-file /etc/luks-keys/daten.key /dev/sdX1 daten2
sudo cryptsetup luksAddKey --key-file /etc/luks-keys/daten.key /dev/sdX1          # Wiederherstellungs-Passwort
echo "daten2 UUID=$(sudo cryptsetup luksUUID /dev/sdX1) /etc/luks-keys/daten.key luks,discard" | sudo tee -a /etc/crypttab

# Aufnehmen und umwandeln
sudo btrfs device add /dev/mapper/daten2 /mnt
sudo btrfs balance start -dconvert=raid1 -mconvert=raid1 /mnt      # Vordergrund; in einer zweiten Sitzung: btrfs balance status /mnt
sudo btrfs balance cancel /mnt                                     # abbrechen
sudo btrfs balance resume /mnt                                     # angehaltene Umwandlung fortsetzen
sudo btrfs balance start -dconvert=raid1,soft -mconvert=raid1,soft /mnt   # nach Abbruch: nur Rest

# Kontrolle
sudo btrfs filesystem df /mnt     # überall RAID1
sudo btrfs scrub start -B /mnt    # liest beide Kopien und prüft die Prüfsummen
```

Beim Umwandeln der Metadaten stellt Btrfs die System-Chunks mit um; steht in `btrfs filesystem df` unter `System` noch `DUP`, `sudo btrfs balance start -sconvert=raid1 -f /mnt`.

## Fehlerbilder

| Meldung oder Code | Ursache | Abhilfe |
|---|---|---|
| „the storage assistant is off“ (503) | `[storage_assistant] enabled = false` | in der Konfiguration einschalten, Helfer und Portal neu starten |
| Platte fehlt in der Liste | nicht erkannt, USB/Hotplug, Anschlussart nicht erlaubt | `lsblk -o NAME,TRAN,RM,HOTPLUG`; `transports` prüfen; Kabel, Schacht |
| `has_partitions`, `has_filesystem`, `has_partition_table` | gebrauchte Platte | Platte prüfen, **Seriennummer vergleichen**, dann von Hand `wipefs -a /dev/sdX` |
| `too_small` | kleiner als das größte Volume-Gerät + 32 MiB | größere Platte; die 870 EVO 4 TB passt, weil `daten` 64 GiB kleiner als die ganze SSD ist |
| `no_serial` | Platte meldet keine Seriennummer (Gehäuse, USB-Brücke) | andere Platte/direkter SATA-Anschluss; ohne Seriennummer gibt es keine Bestätigung |
| `key_file_permissions` | Schlüsseldatei für andere lesbar | `sudo chmod 400 /etc/luks-keys/daten.key` |
| `key_file_missing` | anderer Pfad | `[storage_assistant] key_file` setzen (`grep luks-keys /etc/crypttab`) |
| `not_enough_space` | Daten füllen mehr als 95 % des kleineren Geräts | aufräumen oder größere Platte |
| „partitioning … failed“ | `sfdisk` lehnte ab (Platte belegt, Fehler) | Ausgabe lesen; Platte ist ggf. teilweise beschrieben: `lsblk`, dann Rückfall |
| „partition … did not appear“ | udev kam nicht nach | `sudo partprobe /dev/sdX`, Seite neu laden; es wurde **nichts formatiert** |
| „luksFormat … failed“ | Schlüsseldatei nicht lesbar, zu wenig RAM für Argon2 | Meldung lesen; die Platte hat nun eine Partition: `wipefs -a /dev/sdX1`, `wipefs -a /dev/sdX`, neu |
| „opening the container failed“ | Name `daten2` belegt | `ls /dev/mapper`; `mapper_name` ändern oder `cryptsetup close` |
| „… does not name daten2 with UUID=…“ (409) | `crypttab`-Zeile fehlt oder UUID/Name falsch | Zeile von der Seite kopieren und anhängen |
| `volume_has_multiple_devices` | das Volume hat schon zwei Geräte | Zustand mit `btrfs filesystem show` prüfen |
| „the last backup is older than 24 h or unknown“ (400) | Sicherung alt/unbekannt | Sicherung laufen lassen oder ausdrücklich bestätigen |
| „confirmation missing or wrong“ (400) | falscher Text | genau `<Gerät> <Seriennummer>` tippen |
| `ERROR: error during balancing … No space left on device` | zu wenig freier Platz auf dem kleineren Gerät | Daten aufräumen, Snapshots löschen (`btrfs subvolume delete`), erneut starten (setzt fort) |
| Auftrag „balance finished, but the profiles are not RAID1“ | Umwandlung beendet, Profile gemischt | `btrfs filesystem df`; erneut starten (`soft`); ggf. System-Chunks wie oben |
| Auftrag „cancelled by an administrator …“ | abgebrochen | gewollt; erneut starten setzt fort |
| Auftrag endet nach 6 h | `jobs.MaxDuration` | `btrfs balance status`; Seite zeigt „angehalten“; erneut starten |
| Seite: „RAID1 ist degradiert“ | ein Gerät fehlt oder antwortet nicht | `dmesg \| grep -i btrfs`, `cryptsetup status daten2`, Kabel; Ersetzen siehe [Rückfall](#ruckfall-und-ruckbau) |
| Nach Neustart fehlt `daten2`, Volume bindet nicht ein | `crypttab`-Zeile fehlt oder Schlüsseldatei erst nach `daten` verfügbar | `journalctl -b -u 'systemd-cryptsetup@daten2'`; `sudo mount -o degraded …` nur einmalig zur Rettung |
| Fehlerzähler > 0 | I/O- oder Prüfsummenfehler | `smartctl -a`, Kabel, `btrfs scrub start -B`; Zähler erst nach Behebung mit `btrfs device stats -z` löschen |
| „… is not on a btrfs file system“ | `mount` zeigt nicht auf Btrfs (z. B. DS213j, ext4) | der Assistent ist nur für die DS218+ gedacht |

## Speicher-Assistent 2: Platten und Volumes

Auf der Seite *Speicher* folgt unter „Zweite Platte und RAID1“ der Abschnitt **„Platten und Volumes“** mit vier Reitern. Er ist Teil desselben Assistenten: derselbe Schalter (`[storage_assistant] enabled`, **Standard aus**, im Helfer erzwungen), dieselbe Konfiguration, dieselbe Bestätigung. Alles Lesende und alle Pläne sind nur für Administratoren; **nichts** ändert etwas, bevor ein Mensch `<Gerät> <Seriennummer>` getippt hat.

### Reiter „Platten“ (Plattenmanager)

Eine Liste aller ganzen Platten (`lsblk`) mit Partitionen und darunter liegenden Containern: Größe, Dateisystem-/LUKS-/RAID-/Swap-Signatur, Bezeichnung, Belegung (`FSUSED`), Einhängepunkte, Partitionstabelle. Jede Platte bekommt eine Rolle und, wenn nötig, eine **Sperre**:

| Rolle | Sperrgrund (`lock_reasons`) | Aktionen |
|---|---|---|
| `system` | `system`: etwas darauf ist unter `/`, `/boot`, `/efi`, `/usr`, `/var`, `/etc`, `/home`, `/opt`, … eingehängt | **keine** |
| `volume` | `in_volume`: ein Gerät des Datenvolumes (auch ohne Einhängepunkt) | keine |
| `mounted` | `mounted` oder `swap` (aktiver Swap) | keine |
| `holder` | `holder_active`: ein offener LUKS-Container, LVM- oder RAID-Gerät liegt darauf | keine (erst schließen) |
| – | `read_only`, `no_serial` (ohne Seriennummer gibt es keine Bestätigung), `volume_unreadable` (das Datenvolume ist nicht lesbar, also unbekannt, welche Platten es benutzt), `not_a_disk` | keine |
| `signed` | – (Signatur, Partitionstabelle oder Partitionen vorhanden) | `wipe`, `gpt`, `partition` (nur mit GPT) |
| `free` | – (nichts darauf) | `gpt` |

Die drei Aktionen, jede mit Plan (Trockenlauf), Blockern, Warnungen und den **genauen Befehlen**, danach die getippte Bestätigung:

| Aktion | Befehle | Hinweis |
|---|---|---|
| **Signaturen löschen** (`wipe`) | `wipefs --all <Partition>` für jede Partition, dann `wipefs --all <Platte>`, `udevadm settle`; danach prüft der Helfer, dass `lsblk` nichts mehr findet | Der Plan zeigt vorher `wipefs --no-act --json <Platte>` (gefundene Signaturen mit Offset). Nur lesbare Spuren, **keine** sichere Löschung der Daten |
| **Neue GPT** (`gpt`) | `printf 'label: gpt\n' \| sfdisk --quiet --wipe always --wipe-partitions always <Platte>` | Vorhandene Partitionen verschwinden aus der Tabelle (Warnung `partitions_lost`); die Daten liegen bis zum Überschreiben noch da |
| **Partition anlegen** (`partition`) | `printf 'size=<N>MiB, type=<GUID>, name=<Name>\n' \| sfdisk --quiet --append --wipe never --wipe-partitions always <Platte>` | Parameter: Größe in MiB (0 = Rest), Typ `linux`, `luks`, `efi`, `swap`, Name `^[A-Za-z0-9_-]{1,36}$`. Blocker: keine GPT, 128 Partitionen, nicht genug Platz (gerechnet mit 2 MiB Reserve) |

USB- oder Wechselplatten dürfen bearbeitet werden, mit der Warnung `removable`. Läuft `wipefs` in „Device or resource busy“ (udev prüft die Platte noch), wartet der Helfer auf `udevadm settle` und wiederholt bis zu fünfmal.

!!! note "Desktop-Automounter"
    Auf einem Rechner mit Desktop hängt der Automounter (udisks, KDE) frisch formatierte Btrfs-/ext4-Partitionen von sich aus ein. Genau das macht der Plattenmanager sichtbar und sperrt die Platte (`mounted`). Auf der NAS ohne Desktop kommt das nicht vor. Beim Loop-Test (unten) war es der Grund für ein hängendes `wipefs`.

### Reiter „Neues Volume“

Baut ein **neues** Btrfs-Volume auf **frischen** Platten. Das Datenvolume und die RAID1-Umwandlung von oben bleiben unberührt.

* **Aufbau** (`profile`): `single` (genau eine Platte, Daten `single`, Metadaten `DUP`), `raid1` (mindestens 2 Platten, `-d raid1 -m raid1`), `raid10` (mindestens 4, `-d raid10 -m raid10`). Höchstens 8 Platten.
* **Platten**: nur solche, die `new_volume` sind (keine Partition, keine Signatur, keine Partitionstabelle, nichts eingehängt, nicht im Volume, nicht schreibgeschützt/Wechselplatte, Anschlussart in `transports`, Seriennummer vorhanden). Ein Platte mit Altlast zuerst im Reiter „Platten“ leeren.
* **Verschlüsselung** (`encrypt`): LUKS2 **je Platte** mit der Schlüsseldatei `key_file` (dasselbe Verfahren wie oben, `--label` und Mapper-Name `<Bezeichnung>_<n>`); ohne Häkchen liegt Btrfs direkt auf der Partition (Warnung `unencrypted`).
* **Bezeichnung** `^[a-z][a-z0-9_]{0,15}$` (nicht `daten`, `system` oder `mapper_name`), **Einhängepunkt** genau eine Ebene unter `/srv` oder `/mnt`, ein einfacher Name (`^[a-z0-9][a-z0-9._-]{0,62}$`, kein `..`). Das Verzeichnis darf nicht existieren oder muss leer sein; es darf nichts eingehängt sein (`mount_in_use`, `mount_not_empty`, `mount_not_a_directory`).
* **Bestätigung**: `<Gerät> <Seriennummer>` **für jede Platte**, durch Komma getrennt, in beliebiger Reihenfolge (`/dev/sdb S1, /dev/sdc S2`). Eine Sicherungsprüfung gibt es nicht, weil nur leere Platten betroffen sind.

Plan und Auftrag (Befehle in dieser Reihenfolge, je Platte wo sinnvoll):

| Schritt | Befehl |
|---|---|
| `partition` | `printf 'label: gpt\ntype=<GUID>, name=<Bezeichnung>_<n>\n' \| sfdisk --quiet --wipe never --wipe-partitions never <Platte>`, `udevadm settle`; **danach Kontrolle**, dass genau eine Partition erschienen ist, sonst wird nichts formatiert |
| `luks_format` | `cryptsetup luksFormat --batch-mode --type luks2 --label <Mapper> --key-file <key_file> <Partition>` |
| `luks_open` | `cryptsetup open --allow-discards --type luks2 --key-file <key_file> <Partition> <Mapper>` |
| `mkfs` | `mkfs.btrfs -L <Bezeichnung> -d <Profil> -m <Profil> <Geräte…>` (ohne `-f`), bei mehreren Geräten `btrfs device scan <Geräte…>` |
| `mkdir`, `mount` | `mkdir -p <Einhängepunkt>`, `mount -t btrfs -o noatime <erstes Gerät> <Einhängepunkt>` |
| `crypttab`, `fstab` | **nur Vorschlag, von Hand**: `<Mapper> UUID=<uuid> <key_file> luks,discard` je Platte und `UUID=<uuid> <Einhängepunkt> btrfs noatime,nofail 0 0` |

Die UUIDs sind im Plan noch Platzhalter (`placeholder: true`). Am Ende des Auftrags liest der Helfer `btrfs filesystem show --raw` und `cryptsetup luksUUID` und **druckt die fertigen Zeilen mit echten UUIDs ins Protokoll** (`proposal crypttab: …`, `proposal fstab: …`); er prüft außerdem, dass Anzahl der Geräte und Profile stimmen (`btrfs filesystem df`). `fstab`/`crypttab` schreibt das Portal **nie**: das Einhängen gilt nur bis zum Neustart. Erst nach dem Eintragen und einem Probe-Neustart (oder `mount -a`) ist das Volume dauerhaft.

### Reiter „Platte ersetzen“ (degradiertes RAID1)

Für das Datenvolume im Zustand „RAID1 degradiert“ (ein Gerät fehlt, Profile noch RAID1): das fehlende Gerät wird durch eine neue Platte ersetzt (`btrfs replace`). Der Reiter erscheint mit Inhalt nur, wenn die Seite `degraded` meldet. Drei Stufen:

1. **Plan** (`replace_plan`): Blocker `not_degraded`, `not_mirrored` (Daten oder Metadaten nicht RAID1: dann ist das Fehlende nicht rekonstruierbar), `balance_running`, `source_unknown`/`source_ambiguous` (kein oder mehrere fehlende Geräte mit `devid`: dann `devid` wählen), `target_too_small` (die neue Platte, abzüglich 32 MiB Overhead, ist kleiner als das verlorene Gerät), `already_in_volume`, dazu die Plattenblocker wie bei jeder neuen Platte und die Schlüsseldatei-Prüfung. Warnungen: Sicherung, `window_unmirrored` (bis zum Ende keine Redundanz), `degraded_boot_manual`, `crypttab_old_line` (in der `crypttab` steht noch eine Zeile mit dem Namen des verlorenen Containers; sie nennt die alte Platte und muss ersetzt werden).
2. **Platte vorbereiten** (`replace_prepare`, getippte Bestätigung): wie Schritt 5 oben (Partition, `luksFormat`, `open` mit `mapper_name`), aber auch bei degradiertem Volume erlaubt. Danach **von Hand** die `crypttab`-Zeile (die Seite zeigt sie; sie wird erkannt, wenn Name und LUKS-UUID stimmen) und möglichst das Wiederherstellungs-Passwort (`luksAddKey`).
3. **Ersetzen** (`replace`, Auftrag, getippte Bestätigung plus Sicherungsentscheidung): `btrfs replace start -B <devid> /dev/mapper/<mapper_name> <Einhängepunkt>` (Vordergrund; Fortschritt aus `btrfs replace status -1`, Abbruch `btrfs replace cancel`). Ist die neue Platte größer als das verlorene Gerät: `btrfs filesystem resize <devid>:max`. Am Ende liest der Helfer das Volume neu und verlangt: kein Gerät fehlt, die neue Platte ist Gerät des Volumes, Daten und Metadaten sind gespiegelt.

!!! warning "Chunks, die im degradierten Zustand entstanden"
    Wurde das Volume degradiert eingehängt und beschrieben, legt Btrfs neue Chunks als `single` an (so beim Loop-Test beobachtet: nach dem Ersetzen standen `single + RAID1` in `btrfs filesystem df`). Der Auftrag erkennt das und startet dann selbst `btrfs balance start -f -dconvert=raid1,soft -mconvert=raid1,soft -sconvert=raid1,soft <Einhängepunkt>` (schon gespiegelte Chunks werden übersprungen); der Plan zeigt diesen Schritt als `balance_soft`. Erst danach gilt der Auftrag als erfolgreich.

Ein Volume, das im Ausfall nicht mehr einbindet, muss einmalig von Hand mit `mount -o degraded` eingehängt werden; das setzt das Portal nie.

### Reiter „Auf weniger Platten zurück“ (Rückbau)

Nimmt **ein** Gerät aus einem gesunden Volume mit zwei oder mehr Geräten (`shrink_plan`, `shrink`). Man wählt das Gerät (`remove`, zum Beispiel `/dev/mapper/daten2`); bestätigt wird mit `<Platte> <Seriennummer>` der Platte, die es trägt (so steht es im Plan).

* Bleiben danach **zwei oder mehr** Geräte: nur `btrfs device remove <Gerät> <Einhängepunkt>` (RAID1 bleibt).
* Bleibt **eines** übrig: erst `btrfs balance start -f -dconvert=single,soft -mconvert=dup,soft -sconvert=dup,soft <Einhängepunkt>` (Btrfs geht bei RAID1 nicht unter zwei Geräte; `-f` ist für die System-Chunks nötig; `soft` überspringt schon umgewandelte Chunks, ein Neustart des Auftrags setzt also fort), dann `btrfs device remove`. Die Spiegelung ist danach weg (Warnung `mirror_lost`).
* Blocker: `volume_degraded` (erst ersetzen), `single_device`, `balance_running`, `unsupported_profile` (alles außer `single`, `DUP`, `RAID1` bei Daten, Metadaten und System, also kein RAID10/RAID1c3), `device_not_in_volume`, `disk_unknown`, `system_disk` (das Gerät liegt auf der Systemplatte), `not_enough_space` (belegt > 95 % der verbleibenden Geräte, bei RAID1 mit Faktor 2).
* Fortschritt: Balance wie bei der RAID1-Umwandlung, `device remove` über die Belegung des Geräts (`btrfs filesystem show --raw`).
* **Von Hand danach** (der Plan zeigt es als Schritt `cleanup`): die `crypttab`-Zeile entfernen, `cryptsetup close <Mapper>`, die Platte im Plattenmanager leeren.

### Aufträge, Fortschritt, Abbruch

Neues Volume, Ersetzen und Rückbau sind **Aufträge** (`internal/jobs`, Sperre `storage-op`, ein Auftrag zur Zeit; die Pläne für Ersetzen und Rückbau verweigern bei laufender Balance). Das Auftragsfenster zeigt `##step`/`##progress`; auf der Seite steht bei laufendem Auftrag ein Kasten mit *Protokoll zeigen* und *Auftrag abbrechen*. Der Abbruch (`POST /api/storage-assistant/cancel`, derselbe Weg wie bei der Balance) tut zuerst, was der aktuelle Schritt vorsieht, und beendet dann das Programm:

| Auftrag und Schritt | Abbruch |
|---|---|
| Volume anlegen, zwischen den Programmen | das nächste Programm startet nicht mehr; bei verschlüsselten Volumes vor `mkfs` werden die geöffneten Container wieder geschlossen (`cryptsetup close`); Partitionen bleiben (im Plattenmanager leerbar) |
| Ersetzen | `btrfs replace cancel`, dann wird `btrfs` beendet; das Volume bleibt degradiert und konsistent, ein erneuter Start beginnt von vorn |
| Umwandlung beim Rückbau | `btrfs balance cancel`; schon umgewandelte Chunks bleiben, ein erneuter Start setzt fort |
| `device remove` | das Programm wird beendet (SIGKILL über den Kontext); der Kernel hält die Verlagerung eventuell nicht sofort an. Danach `btrfs filesystem show` und `btrfs balance status` lesen |

Nach jedem Fehler oder Abbruch schreibt der Auftrag einen Hinweis ins Protokoll („The volume stays consistent …“); der Auftrag endet als „fehlgeschlagen“ mit „cancelled by an administrator …“.

### Schnittstelle

Alle Pfade für Administratoren (Lesen mit Sitzung, Schreiben zusätzlich CSRF-Kopf); Helfer-Operationen `storage_manager.*`. Bei `enabled = false` antworten alle mit 503.

| Methode | Pfad | Inhalt |
|---|---|---|
| GET | `/api/storage-assistant/disks` | alle Platten mit Rolle, Sperrgründen, Aktionen |
| GET | `/api/storage-assistant/disk-plan?op=wipe\|gpt\|partition&device=&part_type=&name=&size_mib=` | Trockenlauf einer Plattenaktion |
| POST | `/api/storage-assistant/disk-op` | `{op, device, part_type, name, size_mib, confirm}` |
| GET | `/api/storage-assistant/volume-plan?profile=&devices=a,b&encrypt=1&label=&mount=` | Trockenlauf neues Volume |
| POST | `/api/storage-assistant/volume-create` | `{profile, devices, encrypt, label, mount, confirm}` → `{job, target}` |
| GET | `/api/storage-assistant/replace-plan?device=&devid=` | Trockenlauf Ersetzen |
| POST | `/api/storage-assistant/replace-prepare` | `{device, confirm}` |
| POST | `/api/storage-assistant/replace` | `{device, devid, confirm, confirm_backup}` → `{job, target}` |
| GET | `/api/storage-assistant/shrink-plan?remove=` | Trockenlauf Rückbau |
| POST | `/api/storage-assistant/shrink` | `{remove, confirm, confirm_backup}` → `{job, target}` |
| POST | `/api/storage-assistant/cancel` | `{}`: bricht den laufenden Auftrag ab (bei keinem: die Balance, sonst 409) |

Die Antwort eines Plans ist dieselbe Struktur wie bei `/plan` (`blockers`, `warnings`, `steps`, `confirm`, `backup`, `need_backup_confirm`), ergänzt um `op`, `devices` (je Platte Gerät, Seriennummer, Größe), `signatures`, `proposals` (`kind`, `line`, `placeholder`), `profile`, `mount`.

### Sicherheit von Assistent 2

* **Keine Shell**, jede Eingabe gegen feste Muster: Gerät `^/dev/(sd[a-z]{1,2}|nvme[0-9]{1,2}n[0-9]{1,2})$` (**nie** `/dev/loop*`; Loop-Geräte gibt es nur im Test), Partitionsname `^[A-Za-z0-9_-]{1,36}$`, Typ aus fester Liste, Bezeichnung und Einhängepunkt wie oben, das zu entfernende Volume-Gerät `^/dev/[A-Za-z0-9][A-Za-z0-9._/-]{0,79}$` **und** nachweislich Gerät des Volumes. Der einzige Text, der als Standardeingabe an `sfdisk` geht, wird aus geprüften Werten gebaut.
* **Bestätigung gegen `lsblk`**: Seriennummer nie vom Aufrufer. Der Helfer liest vor jeder Aktion Platten und Volume **neu**; Plan und Ausführung benutzen dieselbe Schrittliste.
* **Audit**: `storage_manager.disk_op`, `.volume_create`, `.replace_prepare`, `.replace`, `.shrink` (Benutzer, Adresse, alle Parameter einschließlich getipptem Text, Ergebnis, Auftragsnummer); Pläne und Listen werden nicht protokolliert.
* **Aus bleibt aus**: bei `enabled = false` läuft kein Plattenbefehl, auch kein lesender `lsblk` der neuen Operationen.

### Manuelle Befehle (Assistent 2)

```bash
# Plattenmanager
lsblk -o NAME,SIZE,TYPE,SERIAL,FSTYPE,LABEL,FSUSED,MOUNTPOINTS
sudo wipefs --no-act /dev/sdX                 # zeigen, was gelöscht würde
sudo wipefs --all /dev/sdX1 ; sudo wipefs --all /dev/sdX
printf 'label: gpt\n' | sudo sfdisk --wipe always --wipe-partitions always /dev/sdX
printf 'size=1024MiB, type=0FC63DAF-8483-4772-8E79-3D69D8477DE4, name=data\n' | sudo sfdisk --append /dev/sdX

# neues Volume (RAID1, verschlüsselt, zwei Platten X und Y)
sudo mkfs.btrfs -L neu -d raid1 -m raid1 /dev/mapper/neu_1 /dev/mapper/neu_2    # nach Partition + luksFormat + open wie oben
sudo btrfs device scan /dev/mapper/neu_1 /dev/mapper/neu_2
sudo mkdir -p /srv/neu ; sudo mount -t btrfs -o noatime /dev/mapper/neu_1 /srv/neu

# Plattentausch bei degradiertem RAID1
sudo mount -o degraded /dev/mapper/daten /mnt                                   # einmalig, falls nicht eingebunden
sudo btrfs filesystem show --raw /mnt                                           # devid der fehlenden Platte
sudo btrfs replace start -B <devid> /dev/mapper/daten2 /mnt ; sudo btrfs replace status /mnt
sudo btrfs filesystem resize <devid>:max /mnt                                   # nur bei größerer neuer Platte
sudo btrfs balance start -f -dconvert=raid1,soft -mconvert=raid1,soft -sconvert=raid1,soft /mnt   # falls single-Chunks entstanden

# Rückbau auf eine Platte
sudo btrfs balance start -f -dconvert=single,soft -mconvert=dup,soft -sconvert=dup,soft /mnt
sudo btrfs device remove /dev/mapper/daten2 /mnt
```

### Fehlerbilder (Assistent 2)

| Meldung oder Code | Ursache | Abhilfe |
|---|---|---|
| `invalid device …` (400) | Gerätename passt nicht zum Muster | nur ganze Platten (`/dev/sdb`), nie Partitionen oder Mapper |
| `volume_unreadable` | `[storage_assistant] mount` zeigt nicht auf Btrfs, `btrfs` fehlt | Konfiguration prüfen; ohne lesbares Volume sperrt der Assistent alles |
| `mount_not_empty`, `mount_in_use` | Einhängepunkt belegt | anderen Namen wählen oder das Verzeichnis leeren/aushängen |
| `mapper_in_use` | ein Container dieses Namens ist offen | `cryptsetup close <Name>` oder andere Bezeichnung |
| `not_mirrored` beim Ersetzen | Profile nicht RAID1 | ohne Spiegel ist das Verlorene weg; Wiederherstellung aus der Sicherung |
| `target_too_small` | neue Platte kleiner als das verlorene Gerät | größere Platte |
| „partition … did not appear after partitioning; nothing was formatted“ | udev kam nicht nach | `sudo partprobe /dev/sdX`, neu versuchen; es wurde nichts formatiert |
| `wipefs … busy` | Platte noch eingehängt oder von einem Dienst geöffnet | `findmnt`, `lsof`; Automounter/Desktop `umount` |
| Auftrag „… finished, but the profiles are not mirrored“ | nach dem Ersetzen blieben `single`-Chunks und die Umwandlung schlug fehl | `btrfs filesystem df`, Balance von Hand (siehe oben), Speicherplatz prüfen |
| Auftrag „the volume was made, but the profiles differ“ | `mkfs.btrfs` hat andere Profile angelegt | `btrfs filesystem df <Einhängepunkt>`; Volume verwerfen und neu anlegen |

### Test mit Loop-Geräten

`internal/storageassist/loop_test.go` lässt **echtes** `btrfs`, `cryptsetup`, `sfdisk`, `wipefs`, `losetup` auf selbst angelegten Loop-Geräten laufen: Platten-Manager (GPT, Partitionen, Signaturen löschen), RAID1-Volume, Rückbau auf eine Platte mit Prüfsumme einer Testdatei, LUKS2-RAID1, ein „verlorenes“ Gerät (Loop abhängen), Mount `-o degraded`, Plattentausch mit `replace` und Scrub. Er läuft **nur**, wenn `ANANAS_LOOP_TESTS=1` gesetzt ist und der Test als root läuft; sonst wird er übersprungen, ein normales `go test ./...` fasst den Kernel nie an. Der Test benutzt nur Geräte, die er selbst anlegt (`/dev/loopN` wird vom Manager nur akzeptiert, wenn der Test es erlaubt; die Konfiguration kennt diese Möglichkeit nicht), und räumt Einhängungen, Mapper und Loop-Geräte am Ende weg.

```bash
cd portal
go test -c -o build/loop.test ./internal/storageassist
sudo env ANANAS_LOOP_TESTS=1 ANANAS_LOOP_DIR=$PWD/build/loop-run ./build/loop.test -test.run Loop -test.v
rm -rf build/loop.test build/loop-run
```

`ANANAS_LOOP_DIR` ist optional (sonst ein temporäres Verzeichnis). Der Test braucht `losetup`, `mkfs.btrfs`, `btrfs`, `cryptsetup`, `sfdisk`, `wipefs`, `udevadm`, `mount`, `lsblk` und ein Kernelmodul `dm_crypt`; etwa 35 s. **Nicht auf der NAS ausführen.** Was er gefunden hat: `btrfs filesystem show` kennt `-b` nicht (richtig: `--raw`), der Desktop-Automounter hängt Partitionen ein, und ein im Ausfall beschriebenes Volume enthält danach `single`-Chunks.

## Technik

* Assistent 2: `internal/storageassist/{diskmgr,volume,replace,seq}.go` (Plattenmanager, neues Volume, Ersetzen und Rückbau, gemeinsame Schrittliste für Plan und Ausführung), `internal/priv/storagemanager.go` (Helfer-Operationen `storage_manager.*`, `StorageManagerBackend` in `priv.AdminBackend` eingebettet), `internal/server/storagemanager.go`, `internal/mock/storagemanager.go` (Demo), `web/src/components/StorageManager.svelte`, `web/src/lib/texte-storagemanager.js`.
* Pakete: `internal/storageassist` (Parser für `lsblk`, `btrfs filesystem show/df`, `device stats`, `balance status`, `luksDump`, `crypttab`; Manager mit Plan und Schritten), `internal/priv/storageassist.go` (Helfer-Operationen `storage_assist.*`, in `priv.AdminBackend` eingebettet), `internal/server/storageassist.go` (Routen), `internal/mock/storageassist.go` (Demo mit simuliertem System), `web/src/components/StorageAssistant.svelte`, Texte in `web/src/lib/texte-storageassistant.js` (Englisch Basis, Deutsch).
* Die Fortschrittszeile `##progress <Prozent>` ist eine Erweiterung von `internal/jobs`: ein Runner kann seinen eigenen Prozentwert melden (sonst wird er aus den Schritten geschätzt).
* Tests: alle Befehle laufen über ein `sysexec.Cmd` mit Fake-Runner; die Tests prüfen, dass bei falscher Bestätigung, ausgeschaltetem Assistenten, Systemplatte, Einschleusungsversuchen (`/dev/sdb;reboot`, `--help`, `sdb`, `/dev/sdb1`) **kein** zerstörerischer Aufruf passiert. Es wird nie ein echtes Gerät berührt.

### Schnittstelle (Sitzung nötig, Schreibzugriffe nur Administratoren mit CSRF-Kopf)

| Methode | Pfad | Inhalt |
|---|---|---|
| GET | `/api/storage-assistant` | Status (siehe oben); Sitzung genügt |
| GET | `/api/storage-assistant/plan?device=/dev/sdb` | Trockenlauf; Administrator |
| POST | `/api/storage-assistant/smart-test` | `{device}` |
| POST | `/api/storage-assistant/prepare` | `{device, confirm}` |
| POST | `/api/storage-assistant/add` | `{device, confirm, confirm_backup}` |
| POST | `/api/storage-assistant/balance` | `{device, confirm, confirm_backup}` → `{job, target}` |
| POST | `/api/storage-assistant/cancel` | `{}` |

## Grenzen

* Der RAID1-Ablauf (Schritte 1 bis 7) nutzt nur die erste Partition je Platte, genau eine LUKS-Partition über die ganze Platte; RAID1c3/RAID10 zählt die Erkennung als gespiegelt. Assistent 2 baut RAID10 nur als **neues** Volume und baut es nicht zurück (`unsupported_profile`).
* Plattenmanager und neues Volume schreiben weder `crypttab` noch `fstab`; ohne die Zeilen ist ein neues Volume nach dem Neustart nicht eingebunden. Keine Verwaltung von LVM, mdadm, Swap oder Dateisystemen außer Btrfs.
* Keine automatische `crypttab`-Zeile, kein Wiederherstellungs-Passwort-Schritt im Portal (bewusst).
* Der Dienst `nasportal-helper` darf keine Einschränkung haben, die `/dev`, `/run/cryptsetup` oder `/etc/crypttab` sperrt (`PrivateDevices`, `ProtectSystem=strict`): die mitgelieferte Einheit tut das nicht.
* Nach dem Umbau: Scrub regelmäßig (`btrfs scrub`, Seite *Speicher*), Btrbk-Snapshots und Kopia unverändert weiter.

## Siehe auch

[Quoten je Freigabe](quotas.md), [USV](ups.md), [Sicherung zwischen zwei Standorten](backup-guide.md), [Wiederherstellungsprobe](restore-test.md), [Konfigurationsreferenz](../reference/config.md), [Fehlersuche](troubleshooting.md).
