# Wiederherstellungsprobe der Sicherung

Eine Sicherung ist erst etwas wert, wenn sich daraus wiederherstellen lässt. `ananas-restore-test` prüft das jede Woche selbst: Je Kopia-Sicherungsauftrag holt es drei zufällige Dateien aus dem letzten Snapshot zurück, vergleicht sie mit dem Original und meldet das Ergebnis an Pulse.

## Ablauf

1. **Aufträge finden:** alle `kopia-<auftrag>.service` in `/etc/systemd/system` (ohne `-pruefen` und `-fortsetzen`). Ein Auftrag, der gerade läuft oder pausiert ist (`ananas-backup pause`), wird übersprungen.
2. **Snapshot wählen:** Kopia liefert den letzten Snapshot je Quelle (`kopia snapshot list --all`). Gehören zum Auftrag mehrere Quellen (Datei `/var/lib/kopia/<auftrag>.ordner`), wird eine zufällig gewählt.
3. **Dateien ziehen:** `kopia ls -l -r` wird als Datenstrom gelesen; ein Reservoir von 40 zufälligen gewöhnlichen Dateien (1 Byte bis 64 MB) bleibt übrig. So genügt wenig Speicher, auch bei Millionen Dateien auf der DS213j mit 512 MB RAM.
4. **Auswahl:** Aus den 40 kommen drei, **bevorzugt solche, deren Original seit dem Snapshot unverändert ist** (gleiche Größe und gleiche Änderungszeit).
5. **Wiederherstellen** nach `/var/lib/ananas-restore-test/<auftrag>.XXXXXX/` (`kopia restore`), dann prüfen:
   - Größe gleich der im Snapshot,
   - bei unverändertem Original: SHA-256 von Kopie und Original gleich.
6. **Aufräumen:** Wegwerfordner und Kopien werden gelöscht, am Anfang auch Reste eines abgebrochenen Laufs.
7. **Ergebnis schreiben:** `/var/lib/kopia/<auftrag>.restore-test.json`, für jeden lesbar, atomar ersetzt.

Dateien, deren Original sich verändert hat oder nicht mehr existiert (z. B. Quellen aus einem Snapshot unter `/volume1/.kopia-stand/`), werden trotzdem zurückgeholt; Kopia prüft beim Lesen die Hashes der Inhalte. Verglichen wird nur, wo ein Vergleich aussagekräftig ist. Das Feld `compared` zählt diese Fälle.

## Zeitplan und Last

`ananas-restore-test.timer`: mittwochs 03:30 Uhr plus bis zu 45 Minuten Zufallsverzögerung (die Sicherungen laufen um 01:30 und 02:30, die Stichprobe am Sonntag um 05:00). `Persistent=true` holt einen verpassten Lauf nach. Der Dienst läuft mit `Nice=19`, `IOSchedulingClass=idle`, `CPUSchedulingPolicy=idle`, höchstens 192 MB Speicher und 4 Stunden Laufzeit. Er hängt an `/etc/kopia`: Geräte ohne Kopia-Aufträge tun nichts.

**Cloud-Auftrag:** Der Auftrag `cloud` ([Cloud-Sicherung](cloud-backup.md)) wird wie die anderen erfasst. Seine Zugangsdaten liest die Probe aus der in `kopia-cloud.service` genannten `cloud-backup.env` (nur `AWS_*` und `RCLONE_*`, nie ausgegeben). Weil jedes zurückgeholte Byte Abrufgebühren kosten kann, nimmt sie dort nur Dateien bis 8 MB (`ANANAS_RT_CLOUD_MAX_BYTES`, Vorgabe `8000000`).

Von Hand: `sudo ananas-restore-test` (alle Aufträge) oder `sudo ananas-restore-test nach-nas2`. Die Ausgabe erscheint auch im Journal (`journalctl -u ananas-restore-test`). Exit-Code 1, wenn eine Probe fehlschlug.

## Ergebnisdatei

```json
{
  "version": 1,
  "job": "nach-nas2",
  "time": 1796176570,
  "duration_s": 41,
  "result": "ok",
  "snapshot": "k1225e8467d6c565269142b807ed33108",
  "source": "/volume1/Daten",
  "restored": 3,
  "compared": 2,
  "failed": 0,
  "error": "",
  "files": [
    {"path": "Fotos/2024/img_0412.jpg", "size": 3811042, "status": "ok", "compared": true},
    {"path": "Dokumente/Vertrag.pdf", "size": 120331, "status": "ok", "compared": true},
    {"path": "Musik/x.flac", "size": 22190332, "status": "ok", "compared": false}
  ]
}
```

| `result` | Bedeutung |
|---|---|
| `ok` | alle ausgewählten Dateien kamen vollständig zurück |
| `failed` | Snapshot-Liste oder Wiederherstellung fehlgeschlagen (Ziel nicht erreichbar, falsches Passwort), Größe falsch oder Prüfsumme weicht ab; `error` und `files[].status` (`restore_failed`, `size_mismatch`, `mismatch`) nennen den Grund |
| `inconclusive` | nichts zu prüfen (keine Datei im Snapshot); zählt nicht als Probe |

Die Schlüssel sind englisch; `path` ist relativ zur Quelle `source`.

## Prüfung in Pulse

Die Prüfung `restore_test` (Abschnitt `[checks.restore_test]`) liest die Ergebnisdateien aller Aufträge aus der `[[checks.backup.path]]`-Konfiguration (Unit `kopia-<auftrag>.service`) sowie alle vorhandenen `*.restore-test.json`.

| Lage | Stufe |
|---|---|
| letzte Probe `failed` | **kritisch**, sofort (Mail auch nachts) |
| keine erfolgreiche Probe seit mehr als `max_age` (14 Tage) | **kritisch** |
| noch keine Ergebnisdatei | in Ordnung; die Uhr läuft ab dem ersten Blick von Pulse, nach 14 Tagen kritisch |
| erfolgreiche Probe | **Info**, höchstens einmal je `report_every` (7 Tage) angekündigt; dazwischen „in Ordnung“ |
| Ergebnisdatei unlesbar | kritisch |

```toml
[checks.restore_test]
enabled = true
max_age = "14d"
report_every = "7d"
```

Mit der Standard-Mindeststufe `min_level = "warn"` kommt eine Info-Meldung nur an, wer `min_level = "info"` setzt; sichtbar ist sie immer in der Oberfläche und im Status. Kritische Fälle gehen über alle Kanäle, auch über [Webhook und Syslog](pulse-channels.md).

## Wenn die Probe rot ist

1. `journalctl -u ananas-restore-test -n 50` und die Ergebnisdatei ansehen (`cat /var/lib/kopia/<auftrag>.restore-test.json`).
2. **Ziel erreichbar?** Sicherungstunnel, Platz, Passwort (`/etc/kopia/<auftrag>/umgebung`). Ein Fehler wie „invalid repository password“ oder „connection refused“ steht in `error`.
3. Probe wiederholen: `sudo ananas-restore-test <auftrag>`.
4. Bleibt `mismatch` oder `restore_failed` bei einer einzelnen Datei: `kopia snapshot verify --verify-files-percent=10` auf dem Sender, dann eine neue Sicherung anstoßen. Eine Abweichung bei einer Datei, die sich zwischen Snapshot und Probe nicht verändert hat, ist ein ernstes Zeichen: Sicherung und Ziel gründlich prüfen.

Wiederherstellen im Ernstfall: [Sicherung](backup-guide.md#wiederherstellen-schritt-fur-schritt).

## Grenzen

- Geprüft werden drei Dateien je Woche, kein vollständiger Beweis; für Breite sorgt die Stichprobe `kopia snapshot verify` (1 % der Dateien, sonntags).
- Dateien über 64 MB werden nicht gezogen (Zeit und Platz auf schwachen Geräten). `ANANAS_RT_MAX_BYTES` ändert das in einem Drop-in der Unit.
