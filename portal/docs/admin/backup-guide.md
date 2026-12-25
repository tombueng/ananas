# Sicherung zwischen zwei Standorten (Kopia): Anleitung

Zwei Standorte (hier nas1 und nas2) sichern sich gegenseitig mit **Kopia** (verschlüsselt auf dem Sender) durch den WireGuard-Tunnel. Diese Seite fasst Aufbau, Zeitpläne, Drossel, Pause und die Wiederherstellung zusammen; die Probe beschreibt [Wiederherstellungsprobe](restore-test.md). Die Bedienung im Portal steht im [Benutzerhandbuch](../benutzerhandbuch/sicherung.md), Alarme von Pulse in den [Pulse-Kanälen](pulse-channels.md).

Ein **zweites Ziel in der Cloud** (S3, Backblaze B2, Wasabi, SFTP, rclone) richtet der Assistent in der Seite *Sicherung* ein: [Cloud-Sicherung](cloud-backup.md). Er legt einen weiteren Auftrag `cloud` mit eigenem Repository und eigenem Passwort an und verändert die Aufträge dieser Seite nicht.

## Aufbau

```
nas2 (Sender „nach-nas1“)                              nas1 (Sender „nach-nas2“)
/volume1/<Freigabe> ── kopia ──▶ SFTP ─┐     ┌─ SFTP ◀── kopia ── /volume1 (außer Backup-nas2),
                                    │          │                     je Subvolume aus einem Snapshot
        wg-nas1 10.213.218.2 ═══════╧══ WireGuard (UDP 51820) ══╧═════ wg-nas2 10.213.218.1
```

| Auftrag | Sender | Empfänger (SFTP-Käfig, nur Schlüssel) | Quellen | Zeit |
|---|---|---|---|---|
| `nach-nas1` | nas2 (DS213j) | nas1, Konto `nas2-backup`, Ordner `/volume1/Backup-nas2/kopia-nas2` | eine Freigabe unter `/volume1` | täglich 02:30 |
| `nach-nas2` | nas1 (DS218+) | nas2, Konto `nas1-backup`, Ordner `/volume1/Backup-nas1/kopia-nas1` | ganz `/volume1` außer `Backup-nas2`; je Subvolume aus einem schreibgeschützten Btrfs-Snapshot unter `/volume1/.kopia-stand/` | täglich 01:30 |

Eigenschaften:

* **Verschlüsselt auf dem Sender** (Inhalt und Namen). DS213j: `CHACHA20-POLY1305-HMAC-SHA256`, BLAKE3-256, ohne Kompression (auf dem ARM-Gerät ohne AES-NI/NEON etwa doppelt so schnell wie AES-GCM). DS218+: AES256-GCM, zstd-fastest. Transport: OpenSSH mit `chacha20-poly1305` (`--external`).
* **Aufbewahrung** (Kopia-Richtlinie): 10 letzte, 14 täglich, 8 wöchentlich, 12 monatlich, 3 jährlich. Ausgenommen: `@eaDir`, `#recycle`, `#snapshot`, `.snapshots`, `.DS_Store`, `Thumbs.db`.
* **Der Tunnel ist die Grenze:** Von nas2 geht nur SSH/SFTP auf das Konto `nas2-backup` (Käfig, nur `/kopia`); von nas1 aus SSH und Portal. Wer eine Seite übernimmt, kommt nur an das verschlüsselte Repository der Gegenrichtung. Stufen für mehr Zugriff: [Gateway und Tunnelzugang](gateway.md), `[tunnel_access]` in der [Konfiguration](../reference/config.md).
* **Schutz gegen eine übernommene Gegenstelle:** Auf nas1 sichert btrbk den Ordner `Backup-nas2` stündlich schreibgeschützt (6 Monate). Auf nas2 gibt es das nicht (ext4 ohne Snapshots): eine übernommene nas1 könnte das Repository dort löschen.
* **Passwörter:** Je Repository ein Passwort auf dem Sender (`/etc/kopia/<auftrag>/passwort`), Kopie im verschlüsselten [Notfallpaket](../architecture/components.md#notfallpaket) (Passphrase nur beim Betreiber). **Ohne Passwort ist die Sicherung wertlos**; zusätzlich offline aufbewahren. Die Passwörter stehen nie in dieser Doku.

## Zeitpläne

| Wann | Was | Einheit |
|---|---|---|
| täglich 01:30 | Sicherung DS218+ → DS213j | `kopia-nach-nas2.timer` |
| täglich 02:30 | Sicherung DS213j → DS218+ | `kopia-nach-nas1.timer` |
| sonntags 05:00 | Stichprobe: 1 % der Dateien vollständig lesen und prüfen (`kopia snapshot verify --verify-files-percent=1`) | `kopia-<auftrag>-pruefen.timer` |
| mittwochs 03:30 (+ bis 45 min Zufall) | **Wiederherstellungsprobe**: 3 zufällige Dateien wirklich zurückholen und vergleichen | `ananas-restore-test.timer` |
| 5 min nach dem Start | unterbrochenen Lauf fortsetzen (nur wenn die Marke `<auftrag>.interrupted` liegt) | `kopia-<auftrag>-fortsetzen.timer` |
| alle 5 min | Drossel im Tunnel neu setzen | `tunnel-drossel@<wg>.timer` |
| alle 45 min während eines Laufs | Kopia schreibt einen Zwischenstand; ein abgebrochener Lauf setzt dort fort | – |

Die Aufträge laufen mit `Nice=15` und `CPUWeight=10`: Samba, Portal und Home Assistant haben Vorrang (auf nas2 mit 512 MB RAM und einem Kern wichtig). Der Auftrag ruft `/usr/lib/nasmelder/kopia-run` auf, das Kopia unter `script` startet, damit Fortschrittszeilen entstehen; Ergebnisse landen in `/run/kopia/` und `/var/lib/kopia/<auftrag>.*` und werden von Pulse und der Chronik gelesen. Dateinamen der Marken: `.ok`, `.checked`, `.paused`, `.interrupted`, `.history`, `.sizes`, `.done`, `.runs`.

Wann das Fortsetzen nach dem Start einsetzt, steht im Timer: `systemctl cat kopia-<auftrag>-fortsetzen.timer`.

Den Stand zeigt das Portal unter *Sicherung* (Fortschritt, Tempo, Restzeit, Verlauf 30 Tage); Rohdaten: `sudo ananas-chronik api GET /v1/backups`.

## Drossel

Der Upload ist oft begrenzt (DSL) und soll das Heimnetz nicht ausbremsen. Gedrosselt wird **im Tunnel**, nicht in Kopia (Kopia liest seine eigene Drossel nur beim Start; die Kopia-Grenze steht deshalb bei 900 Mbit/s). `tunnel-drossel` (alle 5 min) setzt einen `tbf` auf die Schnittstelle des Tunnels:

* Gegenstelle im selben LAN (z. B. Erstsicherung vor Ort): **ungebremst**.
* sonst **50 % der Upload-Rate tagsüber, 80 % von 1 bis 6 Uhr**; die Rate fragt das Skript per UPnP beim Router ab. Antwortet sie nicht, gilt ein Ersatzwert von 20 000 kbit/s.
* Einstellbar in `/etc/default/tunnel-drossel` (`SHARE_DAY`, `SHARE_NIGHT`, `NIGHT_FROM`, `NIGHT_TO`).
* Wirkt sofort, auch auf eine laufende Sicherung. Prüfen: `tc qdisc show dev wg-<gegenstelle>`; die Chronik zeigt Drossel und Tempo.

Grenze schwacher ARM-Geräte (nas2): ohne NEON/AES teilen sich WireGuard, SSH und Kopia einen Kern, etwa **3,4 MB/s** für beide Richtungen zusammen. Die Erstsicherung dauert deshalb Tage; Pulse zeigt dabei „erster Lauf läuft“ (Info, keine Mail).

## Pause und Fortsetzen

```
sudo ananas-backup list                  # Aufträge und Pause (ohne root möglich)
sudo ananas-backup pause nach-nas2    # hält den Auftrag an und sperrt ihn
sudo ananas-backup resume nach-nas2   # Sperre aufheben, unterbrochenen Lauf starten
```

*Pause* stoppt den Auftrag und sperrt ihn gegen den Zeitplan **und** gegen das Fortsetzen nach einem Neustart (Drop-in `pausiert.conf` mit `ConditionPathExists=!…paused`). Kopia macht danach am letzten Zwischenstand weiter; schon Übertragenes wird nicht noch einmal gesendet. Im Portal: Knopf *Pausieren* / *Fortsetzen* auf der Sicherungsseite (nur Administratoren, im Änderungsprotokoll als `backup.pause`). Pulse meldet eine Pause zuerst als Info, **nach 24 Stunden als Warnung**. Die Chronik zeigt `"state":"paused"` mit `paused_since`.

Eine Pause ist angebracht, wenn die Leitung gebraucht wird oder bei einem Umzug. Ob ein Auftrag noch pausiert ist, zeigt `ananas-backup list`.

Von Hand starten: `sudo systemctl start --no-block kopia-nach-nas2.service`. Fortschritt: `journalctl -u kopia-nach-nas2 -n 50`, `systemctl status kopia-nach-nas2`.

## Wiederherstellen, Schritt für Schritt

### A. Einzelne Dateien oder Ordner zurückholen (Sender lebt)

1. Auf dem **Sender** (DS218+ für `nach-nas2`, DS213j für `nach-nas1`) als root anmelden: `sudo -i`.
2. Umgebung des Auftrags laden (Passwort und Repository-Pfad stehen dort; nichts davon ausgeben):
   ```bash
   set -a; . /etc/kopia/nach-nas2/umgebung; set +a
   export KOPIA_CONFIG_PATH=/etc/kopia/nach-nas2/repository.config
   ```
3. Stände ansehen: `kopia snapshot list --all`. **Immer `--all`**: Pfade mit `@` (z. B. `/volume1/@neuessystem`) liest Kopia sonst als `benutzer@rechner:pfad` und findet nichts.
4. Zurückholen, am besten in einen **neuen** Ordner, nie über Originale:
   ```bash
   kopia restore <snapshot-oder-objekt-id> /volume1/wiederherstellung
   kopia mount all /mnt/kopia           # alle Stände durchsuchen, dann normal kopieren
   ```
5. Prüfen (Stichprobe `diff -r` gegen das Original, falls vorhanden), dann an den richtigen Ort verschieben. Ist ein Zeitpunkt wichtiger als die neueste Fassung, hilft auch die Zeitreise der Btrfs-Snapshots in der Dateiansicht des Portals (auf dem Gerät mit btrbk, stündlich).

### B. Der Sender ist verloren (Gerät defekt, Platte ersetzt)

Nötig sind nur das **Repository-Passwort** und Zugang zum **Empfänger**:

1. Kopia installieren (Paket `kopia`).
2. Verbinden, entweder lokal auf dem Empfänger
   `kopia repository connect filesystem --path /volume1/Backup-nas2/kopia-nas2` (Daten von nas2, liegt auf nas1) bzw. `/volume1/Backup-nas1/kopia-nas1` (Daten von nas1, liegt auf nas2), oder von einem anderen Rechner per SFTP:
   `kopia repository connect sftp --host … --username nas2-backup --keyfile … --path /kopia`.
3. Passwort eingeben (aus dem Notfallpaket), `kopia snapshot list --all`, dann wie unter A.

### C. Ein ganzer Standort ist weg

Die Daten des anderen Standorts liegen verschlüsselt im Repository des Partners. Mit dem verschlüsselten [Notfallpaket](../architecture/components.md#notfallpaket) (Passphrase nur beim Betreiber) kommt man an die Repository-Passwörter und den LUKS-Wiederherstellungsschlüssel; danach Kopia installieren, das Repository verbinden (B) und zurückholen (A). Entschlüsseln und Passwörter nur auf einem vertrauenswürdigen Rechner.

### D. Nach der Wiederherstellung

* Rechte und Besitzer prüfen (Kopia stellt sie wieder her, aber UIDs gelten nur, wenn das Zielsystem dieselben Benutzer hat); Samba-Freigaben danach vom PC aus testen.
* Windows-Clients (SMB) müssen ihre Freigaben unverändert sehen: mit `smbclient` testen, nie den Hash ausgeben.
* Auftrag neu starten und das Ergebnis in Pulse und im Portal ansehen.

## Wiederherstellungsprobe

Eine Sicherung ist erst etwas wert, wenn sich daraus wiederherstellen lässt. Deshalb holt `ananas-restore-test` **jede Woche** je Auftrag drei zufällige Dateien aus dem letzten Snapshot wirklich zurück (nach `/var/lib/ananas-restore-test/`), vergleicht Größe und SHA-256 mit den unveränderten Originalen und schreibt `/var/lib/kopia/<auftrag>.restore-test.json`. Pulse (`restore_test`) wird **kritisch**, wenn die Probe fehlschlägt oder 14 Tage keine gelungene vorliegt; bei Erfolg kommt höchstens einmal je Woche eine Info. Ablauf, Ergebnisdatei, Grenzen (Dateien über 64 MB werden nicht gezogen) und was bei Rot zu tun ist: [Wiederherstellungsprobe](restore-test.md).

Von Hand: `sudo ananas-restore-test` (alle Aufträge) oder `sudo ananas-restore-test nach-nas2`.

## Konsistente App-Sicherung

Kopia liest Dateien, während Docker-Apps weiterlaufen. Damit eine Datenbank nicht halb geschrieben im Stand landet, schreibt `ananas-app-dump` (POSIX-Shell) **vor** jedem Kopia-Lauf pro Katalog-App einen Dump nach `<App-Ordner>/.ananas-dump/` und erzeugt die `.kopiaignore` mit den Ausschlüssen (Caches, Vorschaubilder, Transcodes). Was die App braucht, steht im Rezept `[backup]` ihrer Vorlage ([Katalog](catalog.md)); die Katalogseite zeigt je installierter App die Zeile „Sicherung“ (Dump, Ausschlüsse, letzter Lauf).

- **Einbau:** `kopia-run` ruft den Schritt vor dem Lauf auf (`/usr/lib/ananas/ananas-app-dump`, fehlt die Datei, passiert nichts) und danach `ananas-app-dump --resume`. Bei Aufträgen mit Btrfs-Snapshot (DS218+, `STAND_DIR`) steht der Aufruf im Auftragsskript **vor** den Snapshots (`kopia-sender-einrichten.sh`), damit die Dumps im Snapshot liegen; `ANANAS_APP_DUMP_DONE=1` verhindert den zweiten Lauf.
- **Nie tödlich:** Ein Fehler verhindert die Sicherung nicht. Das Ergebnis steht je App in `<App-Ordner>/.app-dump.json` (`ok`, `skipped`, `size_b`, `error`) und für den ganzen Lauf in `/var/lib/ananas-app-dump/.app-dump.json`. Ein fehlgeschlagener Dump lässt den älteren liegen.
- **Übersprungen** (kein Fehler): der Dienst läuft nicht, der Host-Befehl (`sqlite3`) ist nicht installiert, die Datenbankdatei fehlt noch.
- **`quiesce = "stop"`:** hält die Container nach dem Dump an und startet sie mit `--resume` nach dem Lauf (und zu Beginn jedes Laufs, falls ein Lauf hart abgebrochen wurde; Marke `.ananas-dump/.stopped`). In den mitgelieferten Vorlagen ist keine App auf `stop` gesetzt.
- **Überwachung:** Pulse liest das Laufergebnis mit der Prüfung `app_dump` (`[checks.app_dump]`). Kritisch, wenn der letzte Lauf Dumps mit Fehlern hatte (die Meldung nennt App und Grund); Warnung, wenn das Ergebnis älter als 3 Tage ist, obwohl Apps mit Rezept installiert sind. Ohne Datei oder ohne solche Apps bleibt die Prüfung still.
- **Von Hand:** `sudo ananas-app-dump --list` (zeigt, was passieren würde), `sudo ananas-app-dump [app …]`, `--resume`. Einstellungen in `/etc/ananas/app-dump.conf` (`APPS_DIR`, `TIMEOUT`, `SYNC`).
- **Wiederherstellen:** Dump aus dem Kopia-Stand holen (`<App>/.ananas-dump/…`), App stoppen, `psql`/`mariadb`/`sqlite3` einspielen. PostgreSQL-Dump: `docker compose exec -T db psql -U <benutzer> < postgres.sql`; SQLite-Sicherung ist eine fertige Datenbankdatei (`.backup`): an die Stelle der Datenbank kopieren.

## Überwachung

| Prüfung (Pulse) | Meldet |
|---|---|
| `backup.<auftrag>` | Spur `<auftrag>.ok` älter als 30 h (Warnung), Stichprobe `.checked` älter als 8 Tage (Info), Pause länger als 24 h (Warnung); solange der Auftrag läuft, ist eine alte Spur nur Info (Erstsicherung) |
| ungewöhnliche Änderungsmenge | kritisch (Mail auch nachts): in 24 h mehr als das Dreifache des Üblichen (9 von 10 Tagen der letzten 30) und mindestens 5 GB neu/geändert/verschwunden; scharf nach 7 Tagen mit Folgeläufen; je Sicherung `change_factor`, `change_floor_gb`, `change_off`. **Zuerst klären, ob Ransomware oder eine Löschung dahintersteckt**, erst dann weitersichern |
| `restore_test` | siehe oben |
| `start` | unerwarteter Neustart (Strom, Absturz): laufende Sicherungen brechen ab und setzen fort |

Die Prüfungen konfiguriert `[[checks.backup.path]]` in `/etc/nasmelder/config.toml`, siehe die [Pulse-Kanäle](pulse-channels.md) für Benachrichtigungswege (ntfy, Mail, Webhook, Syslog).

## Wenn etwas nicht klappt

| Beobachtung | Seite |
|---|---|
| Sicherung läuft nicht oder zu alt | [Fehlersuche: Sicherung und Tunnel](troubleshooting.md#sicherung-und-tunnel) |
| Probe rot | [Wiederherstellungsprobe](restore-test.md#wenn-die-probe-rot-ist) |
| Tunnel tot | [Fehlersuche](troubleshooting.md#sicherung-und-tunnel) |
| Umzug eines Standorts | Vorher die Sicherung pausieren und die Geräte sauber herunterfahren (siehe oben) |
