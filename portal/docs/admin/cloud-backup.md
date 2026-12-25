# Cloud-Sicherung (zweites Kopia-Ziel)

Neben der Sicherung zum anderen Standort ([Sicherung zwischen zwei Standorten](backup-guide.md)) kann das NAS ein **zweites Kopia-Repository in der Cloud** pflegen: S3-kompatibler Speicher (Amazon S3, **Backblaze B2** über die S3-Schnittstelle, **Wasabi**, **MinIO**), ein SFTP-Server oder ein bereits eingerichtetes **rclone-Remote**. Damit gibt es neben den beiden Standorten einen dritten Ort („3-2-1“). Die Einrichtung ist ein Assistent in der Seite *Sicherung*.

Vor dem Einsatz mit einem kleinen Test-Bucket und einem unwichtigen Ordner durchspielen.

!!! note "Cloud sync is something else"
    This page is about **Kopia snapshots** in the cloud. To mirror plain files of a share to Google Drive, OneDrive, Dropbox, S3 or WebDAV, see [Cloud sync](cloud-sync.md).

**Standard: aus.** Ohne `[backup.cloud] enabled = true` verbindet das Portal nichts, legt nichts an und lädt nichts hoch. Auch danach passiert nichts, bis ein Administrator den Assistenten abschließt.

## Aufbau

```
/volume1/<gewählte Ordner> ── kopia-run cloud ──▶ Kopia-Repository (verschlüsselt auf dem NAS) ──▶ S3 / B2 / Wasabi / SFTP / rclone
                                   │
              kopia-cloud.service/.timer  (wie jeder andere Auftrag; Status in /var/lib/kopia/cloud.*)
```

* **Ein Auftrag namens `cloud`:** `kopia-cloud.service` mit `-pruefen`- und `-fortsetzen`-Einheiten, gestartet von `kopia-run` (Paket nasmelder). Deshalb zeigen die Chronik, die Sicherungsseite (Fortschritt, Verlauf, Pause) und Pulse den Lauf ohne weitere Einrichtung; die Einheit trägt die Beschreibung `Backup cloud (Kopia to <Anbieter Bucket>)`, aus der die Chronik das Ziel liest. Statusdateien im selben Format: `cloud.ok`, `cloud.runs`, `cloud.sizes`, `cloud.ordner`, `cloud.checked`, `cloud.restore-test.json`.
* **Eigenes Repository, eigenes Passwort**, getrennt vom Repository zum anderen Standort (`/etc/kopia/cloud/passwort`, root, 0600). Ein Fehler oder Passwortwechsel hier berührt die Sicherung zum anderen Standort nicht.
* **Verschlüsselt auf dem NAS** (Kopia: Inhalt und Dateinamen, AES-256-GCM, BLAKE3). Der Anbieter sieht nur verschlüsselte Blöcke.
* **Zugangsdaten nie in der Portal-Konfiguration.** Die Schlüssel des Speichers stehen in `/etc/ananas/cloud-backup.env` (root, 0600), die der Helfer schreibt; die Einheiten lesen sie mit `EnvironmentFile=`. Die Seite zeigt sie nie wieder an. Ein Schlüssel wie `access_key` in `[backup.cloud]` ist ein Konfigurationsfehler (unbekannter Schlüssel). Hinweis: Kopia legt die Zugangsdaten des Speichers beim Verbinden auch in seiner `repository.config` unter `/etc/kopia/cloud/` ab (root, 0600); beide Dateien sind gleich geschützt.
* **Ablauf der Rechte:** Der Web-Prozess (`nasportal`) prüft die Eingaben und reicht sie an den Root-Helfer weiter; der Helfer startet nur `/usr/lib/ananas/ananas-cloud-backup` mit festen Verben (`test`, `setup`, `disable`), die Werte stehen in dessen Umgebung, **nie in den Argumenten** (nicht in der Prozessliste). Das Skript prüft alles noch einmal.

## Einschalten

1. Kopia und das Paket nasmelder (mit `kopia-run`) sind auf dem NAS (wie für die Sicherung zum anderen Standort).
2. Das Root-Skript muss unter `/usr/lib/ananas/ananas-cloud-backup` liegen (root, 0755).

3. In `/etc/nasportal/config.toml`:

   ```toml
   [backup.cloud]
   enabled = true
   ```

   Danach `sudo nasportal check-config` und das Portal neu starten. Alle anderen Schlüssel (`provider`, `endpoint`, `bucket`, `prefix`, `region`, `default_sources`, `default_day`, `default_time`, `default_throttle_mbit`) füllen nur den Assistenten vor, siehe [Konfigurationsreferenz](../reference/config.md).
4. Seite *Sicherung* öffnen, Block **Cloud-Sicherung → Cloud-Sicherung einrichten**.

## Der Assistent

**Schritt 1, Verbindung.** Anbieter und Felder (siehe unten), dazu Zugangsschlüssel. *Verbindung testen* verbindet mit einer Wegwerf-Kopia-Konfiguration (Zeitlimit `test_seconds`, Vorgabe 45 s) und meldet, was dort liegt:

| Ergebnis | Bedeutung |
|---|---|
| `new` | erreichbar, Bucket leer: ein neues Repository wird angelegt |
| `existing` | erreichbar, es gibt ein Repository und das angegebene Passwort passt: wird verbunden |
| `password_needed` / `wrong_password` | dort liegt ein Repository (zum Beispiel von einem anderen NAS); sein Passwort eingeben |
| `auth` | Zugangsschlüssel abgelehnt oder ohne Recht auf diesen Bucket |
| `bucket` | Bucket gibt es nicht (oder in anderer Region) |
| `network` / `tls` | nicht erreichbar bzw. Zertifikat nicht vertrauenswürdig |
| `ssh_key` | (SFTP) der Server akzeptiert den Schlüssel noch nicht; den angezeigten öffentlichen Schlüssel eintragen und erneut testen |

Fehlertexte werden vom Skript und noch einmal vom Portal von Schlüsseln, Passwörtern und signierten Adressen bereinigt und auf eine kurze Zeile gekürzt. Der Test ändert nichts (nur bei SFTP wird das Schlüsselpaar des NAS angelegt) und steht deshalb nicht im Änderungsprotokoll.

**Schritt 2, was und wann.** Ordner unterhalb von `source_roots` (Vorgabe `/volume1`; Repositories anderer Standorte und der PC-Sicherung werden nicht angeboten). Es ist nichts vorgewählt, solange `default_sources` leer ist: nur das Wichtige sichern (Dokumente, Fotos, App-Daten), nicht alles. *Größen anzeigen* misst die Ordner (`du`, höchstens 30 s je Ordner) und zeigt die Summe; **einen Preis nennt das Portal nicht**, die Kosten hängen von Anbieter und Tarif ab. Vorgabe: **wöchentlich sonntags 03:00**, Upload-Grenze **20 Mbit/s**.

**Schritt 3, prüfen und anlegen.** Zusammenfassung mit den Hinweisen: clientseitig verschlüsselt, und **geht das Repository-Passwort verloren, sind die Daten in der Cloud verloren**. *Anlegen und starten* erzeugt (falls neu) ein zufälliges Passwort, legt das Repository an, setzt Aufbewahrung und Drossel, schreibt Auftrag und Einheiten und schaltet die Timer ein. Das erzeugte Passwort erscheint **einmal** in einem eigenen Fenster; es steht nur noch in `/etc/kopia/cloud/passwort`. **Sofort in den Passwortmanager und ins [Notfallpaket](#notfallpaket) kopieren.**

Danach zeigt der Block Ziel, Ordner, Zeitplan und letzten Lauf; *Jetzt sichern* startet den Auftrag sofort (`systemctl start --no-block kopia-cloud.service`), *Ändern* öffnet den Assistenten mit den gespeicherten Werten (Zugangsschlüssel werden nie angezeigt und müssen neu eingegeben werden), *Ausschalten* entfernt Auftrag und Timer. Pausieren und Fortsetzen gehen wie bei jedem Auftrag über die Sicherungsseite (`ananas-backup pause cloud`).

## Was Kopia anlegt

* Aufbewahrung: 4 neueste, 7 tägliche, 12 wöchentliche, 12 monatliche, 3 jährliche Snapshots; Kompression `zstd-fastest`; Ausnahmen wie bei den anderen Aufträgen (`@eaDir`, `#recycle`, `.snapshots` …); nur ein Dateisystem.
* Upload-Drossel: `kopia repository throttle set --upload-bytes-per-second` (Mbit/s × 125000). Kopia liest sie beim Start des Auftrags; eine Änderung wirkt beim nächsten Lauf. Die Drossel steht im Repository und gilt für jedes Gerät, das dieses Repository nutzt.
* Stichprobe: **monatlich** (`kopia-cloud-pruefen.timer`, 1. des Monats 05:00, 0,2 % der Dateien), weil Lesen aus der Cloud Abrufgebühren kosten kann. Die Pulse-Prüfung für die Stichprobe (Standard: 8 Tage) muss dafür großzügiger eingestellt werden, siehe unten.
* Wiederholung: Bei einem Fehler (Verbindung weg, Schlüssel abgelehnt) wiederholt systemd den Auftrag nur alle **30 Minuten**, damit eine falsche Einstellung nicht tagelang Anfragen erzeugt, die Geld kosten.
* Die Dateien werden **live gelesen** (kein Btrfs-Snapshot). Vor dem Lauf schreibt `ananas-app-dump` (falls installiert) konsistente Datenbank-Dumps der Katalog-Apps; Hinweise im [Sicherungs-Leitfaden](backup-guide.md).

## Anbieter-Beispiele

Allen gemeinsam: einen **eigenen Schlüssel nur für diesen Bucket** anlegen (Anwendungsschlüssel, nicht das Hauptkonto), den Bucket vorher selbst anlegen, **keine** Objektsperre/Aufbewahrungsfrist des Anbieters einschalten (Kopia löscht beim Aufräumen alte Blöcke selbst). Der Bucket-Name und die Region müssen zum Endpunkt passen.

| Anbieter | Anbieter-Feld | Endpunkt | Region | Zugangsdaten |
|---|---|---|---|---|
| **Backblaze B2** | `b2` (S3-Schnittstelle) | leer = `s3.<Region>.backblazeb2.com`, oder von Hand, etwa `s3.us-west-004.backblazeb2.com` | zum Endpunkt, etwa `us-west-004` (steht bei den Bucket-Details) | *keyID* als Zugangsschlüssel-ID, *applicationKey* als geheimer Schlüssel; Schlüssel auf diesen Bucket beschränken, Rechte lesen, schreiben, auflisten, löschen |
| **Wasabi** | `wasabi` | leer = `s3.<Region>.wasabisys.com`, etwa `s3.eu-central-1.wasabisys.com` | etwa `eu-central-1` | Zugangsschlüssel und geheimer Schlüssel eines Benutzers mit Richtlinie nur für diesen Bucket |
| **Amazon S3** | `s3` | leer = `s3.amazonaws.com` | Region des Buckets, etwa `eu-central-1` | IAM-Benutzer mit Richtlinie `s3:ListBucket`, `GetObject`, `PutObject`, `DeleteObject` nur auf diesen Bucket |
| **MinIO / anderes S3** | `minio` | **Pflicht**, etwa `minio.example.org:9000` (nur https; der Server braucht ein vertrauenswürdiges Zertifikat) | meist leer oder `us-east-1` | Zugangsschlüssel und geheimer Schlüssel des MinIO-Benutzers |
| **SFTP** | `sftp` | Server, etwa `backup.example.org:22` | – | Benutzer, Ordner (etwa `/kopia`) und **Hostschlüssel** des Servers (`known_hosts`-Format). Anmeldung nur per Schlüssel: das NAS erzeugt `/etc/ananas/cloud-backup.id_ed25519`, der Assistent zeigt den öffentlichen Teil zum Eintragen beim Server. Kein Passwort in der Konfiguration |
| **rclone-Remote** | `rclone` | – | – | `name:ordner`; das Remote muss für root schon unter `rclone config` eingerichtet sein (Google Drive, OneDrive, Dropbox …); seine Geheimnisse bleiben in der rclone-Konfiguration. rclone muss installiert sein. Kopia nennt rclone-Ziele selbst experimentell: erst mit wenig Daten probieren |

Nicht angeboten sind Ziele, die Kopia nicht direkt kann (zum Beispiel ein reiner Ordnerabgleich mit Google Drive ohne rclone).

## Kosten und Sicherheit

* **Kosten:** Das Portal nennt keinen Preis, sondern nur die Größe der gewählten Ordner. Schauen Sie beim Anbieter nach: Speicher je GB und Monat, Mindestspeicherdauer oder Mindestmenge, Abruf- (Egress) und Anfragegebühren; die Bedingungen unterscheiden sich je Anbieter und ändern sich. Die erste Übertragung schickt alles; danach nur Änderungen, plus Verwaltungsdaten. Wegen Aufbewahrung (12 monatliche …) liegt mehr im Speicher als die Quellen groß sind.
* **Dauer:** Bei 20 Mbit/s sind das etwa 9 GB je Stunde (rund 215 GB je Tag); die Erstsicherung großer Ordner dauert Tage. Ein unterbrochener Lauf (Neustart, Pause) setzt am letzten Zwischenstand fort.
* **Passwort:** Verloren = Daten verloren, der Anbieter kann nicht helfen. Aufbewahren: Passwortmanager, Notfallpaket, nicht nur auf dem NAS.
* **Schlüssel:** nur für diesen Bucket, nur die nötigen Rechte; bei Verdacht beim Anbieter widerrufen und im Assistenten (*Ändern*) neue eintragen.
* **Schutz vor Löschen:** Ein Angreifer mit Root auf dem NAS hat auch die Schlüssel und könnte den Bucket leeren. Wer das ausschließen will, nutzt beim Anbieter Versionierung oder einen Schlüssel ohne Löschrecht und lässt das Aufräumen (Wartung) von einem anderen Rechner laufen. Das Portal richtet das nicht ein.

## Notfallpaket

Das Repository-Passwort der Cloud gehört wie die Passwörter der Kopia-Aufträge ins verschlüsselte [Notfallpaket](../architecture/components.md#notfallpaket): `/etc/kopia/cloud/passwort` und die Angaben zum Ziel (`/var/lib/kopia/cloud.target.json`: Anbieter, Endpunkt, Bucket, Präfix, Region – **ohne** Schlüssel). Die Zugangsschlüssel des Speichers sind ersetzbar (beim Anbieter neu erzeugen), das Passwort nicht.

## Wiederherstellung auf einem anderen Rechner

Gebraucht werden **nur** das Repository-Passwort und ein Zugangsschlüssel mit Leserecht (oder ein neuer, beim Anbieter erzeugter). Das NAS wird nicht gebraucht.

```bash
# Kopia installieren (aktuelle Version), dann verbinden:
export KOPIA_PASSWORD='<Repository-Passwort>'
export AWS_ACCESS_KEY_ID='<Schlüssel-ID>' AWS_SECRET_ACCESS_KEY='<geheimer Schlüssel>'
kopia repository connect s3 --bucket <bucket> --endpoint <endpunkt> [--region <region>] [--prefix <präfix>/]
kopia snapshot list --all
kopia restore <snapshot-oder-objekt-id> /ziel          # oder: kopia mount all /mnt/kopia
```

SFTP: `kopia repository connect sftp --host … --username … --path … --keyfile <Schlüssel> --known-hosts <Datei>`. rclone: `kopia repository connect rclone --remote-path name:ordner` (rclone vorher einrichten). Das Präfix mit abschließendem `/` angeben, genau wie im Assistenten angezeigt (`cloud.target.json`). Pfade mit `@` versteht `kopia snapshot list <pfad>` falsch: `--all` nehmen. Soll das NAS selbst wiederhergestellt werden, ist die Cloud die Quelle statt des anderen Standorts.

## Wiederherstellungsprobe

`ananas-restore-test` ([Wiederherstellungsprobe](restore-test.md)) geht alle `kopia-*.service`-Aufträge durch und erfasst den Auftrag `cloud` ohne weitere Einstellung mit: Es liest Repository und Passwort aus `/etc/kopia/cloud/`, nimmt die Zugangsdaten aus der in der Einheit genannten `cloud-backup.env` (nur `AWS_*` und `RCLONE_*`, nie ausgegeben) und holt drei zufällige Dateien zurück. **Weil jedes zurückgeholte Byte Abrufgebühren kosten kann, wählt die Probe beim Cloud-Auftrag nur Dateien bis 8 MB** (`ANANAS_RT_CLOUD_MAX_BYTES`). Ergebnis: `/var/lib/kopia/cloud.restore-test.json`, wie bei den anderen.

## Überwachung (Pulse)

Die Chronik erkennt den Auftrag selbst. Pulse braucht wie bei jedem Auftrag einen Eintrag in `/etc/nasmelder/config.toml`; bei wöchentlichem Lauf großzügige Fristen:

```toml
[[checks.backup.path]]
name = "Cloud-Sicherung"
path = "/var/lib/kopia/cloud.ok"
max_age = "9d"          # wöchentlicher Lauf plus Reserve
unit = "kopia-cloud.service"

[[checks.backup.path]]
name = "Cloud-Sicherung, Stichprobe"
path = "/var/lib/kopia/cloud.checked"
max_age = "35d"         # monatlich
level = "info"
```

Bei täglichem Zeitplan `max_age = "30h"` wie bei den anderen Aufträgen.

## Zurücknehmen

*Ausschalten* im Block oder `sudo /usr/lib/ananas/ananas-cloud-backup disable`: entfernt Timer und Einheiten. Das Repository-Passwort (`/etc/kopia/cloud/passwort`), `repository.config` und die Daten in der Cloud bleiben; erneutes Einrichten mit demselben Ziel verbindet wieder (`STATE=connected`) und macht weiter. `disable forget` (Kontrollkästchen „Auch die gespeicherten Zugangsschlüssel löschen“) entfernt zusätzlich `cloud-backup.env` und den SFTP-Schlüssel. Den Bucket löschen Sie beim Anbieter.

## Fehlersuche

| Beobachtung | Ursache und Abhilfe |
|---|---|
| Block zeigt „ausgeschaltet“ | `[backup.cloud] enabled = true` setzen, Portal neu starten |
| „Hilfsskript nicht installiert“ | Skript nach `/usr/lib/ananas/ananas-cloud-backup` kopieren (Einschalten, Schritt 2) |
| Test: `auth` | Schlüssel falsch, abgelaufen oder ohne Recht auf diesen Bucket; Endpunkt und Region zum Bucket passend? |
| Test: `bucket` | Bucket-Name falsch geschrieben oder in anderer Region; bei B2 stimmt die Region im Endpunkt mit dem Bucket überein? |
| Test: `tls` | Selbstsigniertes Zertifikat (MinIO): ein vertrauenswürdiges Zertifikat einrichten; http wird nicht angeboten |
| Anlegen: „Repository existiert, Passwort fehlt oder falsch“ (Exit 5) | Im Bucket liegt schon ein Repository; sein Passwort im Assistenten eintragen oder einen anderen Bucket/ein anderes Präfix nehmen |
| Auftrag läuft nicht an | `systemctl status kopia-cloud.service`, `journalctl -u kopia-cloud.service`; Zugangsdaten abgelaufen? |
| Wiederherstellungsprobe `failed` | `cat /var/lib/kopia/cloud.restore-test.json`; Zugangsschlüssel noch gültig? Kopie des Passworts im Notfallpaket noch aktuell? |
