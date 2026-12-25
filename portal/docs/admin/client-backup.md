# PC-Sicherung (Kopia-Server für Windows, Mac und Linux)

![PC-Sicherung (Kopia-Server für Windows, Mac und Linux)](../bilder/de/dark/client-backup.webp)

Die Seite *PC-Sicherung* sichert PCs und Macs mit **Kopia** auf das NAS. Sie ersetzt „Active Backup for Business“ in Maßen: Dateisicherung der Benutzerordner, ein Konto je Gerät, Versionen nach Aufbewahrungsregel, Sicht im Portal. Ein **Abbild des ganzen Rechners** (Bare-Metal-Wiederherstellung) und ein Sicherungsagent für Dienste (SQL, Exchange) gehören **nicht** dazu.

Vor dem Einsatz mit einem Testgerät durchspielen (Abschnitt „Erste Inbetriebnahme“).

**Standard: aus.** Ohne `[client_backup] enabled = true` legt das Portal nichts an, startet nichts und greift auf kein Gerät zu. Auch danach passiert nichts, bis ein Administrator das Repository anlegt und den Server startet.

## Aufbau

```
PC / Mac / Linux ── Kopia ──▶ HTTPS (Port 51515, nur LAN/Tunnel) ──▶ kopia server (ananas-client-backup.service)
   Konto  name@clients                                                      │
   Passwort einmal angezeigt                                                ▼
                                                      Repository /volume1/clients-backup/kopia-repo
```

* **Eigenes Repository „clients“**, getrennt vom Repository der Standort-Sicherung ([Sicherung zwischen zwei Standorten](backup-guide.md)). Ordner und Passwort sind andere, ein Fehler hier berührt diese Sicherung nicht.
* **Warum der Kopia-Server und nicht SFTP oder SMB:** Jedes Gerät hat ein eigenes Konto mit eigenem Passwort, das einzeln gesperrt werden kann, und bekommt nie Zugriff auf das Repository-Passwort oder die Dateien im Repository. Bei SFTP/SMB müsste jeder PC das Repository-Passwort kennen und könnte die Daten der anderen lesen und löschen. Der Server prüft außerdem das Zertifikat per Fingerabdruck (kein Vertrauen auf eine Zertifizierungsstelle nötig).
* **Verschlüsselung:** Inhalt und Namen sind im Repository mit dem Repository-Passwort verschlüsselt (Kopia-Vorgabe AES-256-GCM). Die Verbindung PC ↔ Server ist TLS mit dem selbst erzeugten Zertifikat.
* **Aufbewahrung** (Kopia-Richtlinie im Repository, gilt für alle Geräte): 14 täglich, 8 wöchentlich, 12 monatlich (plus die letzten 5 und 3 jährliche); in der Seite einstellbar. Die Geräte wenden sie beim nächsten Snapshot an.

## Einschalten

1. Kopia auf dem NAS installieren (`/usr/bin/kopia`).
2. Die Einheit `ananas-client-backup.service` installieren (einmal, kein `enable`):

   ```bash
   sudo cp ananas-client-backup.service /etc/systemd/system/
   sudo systemctl daemon-reload
   ```

   Sie liest `/etc/ananas/client-backup.env` (schreibt der Helfer, root, 0600), lässt nur Verbindungen aus `127.0.0.0/8`, `10.0.0.0/8` (LAN und Tunnel), `172.16.0.0/12`, `192.168.0.0/16`, `fe80::/10`, `fc00::/7` zu (`IPAddressDeny=any`) und schaltet die Web-Oberfläche von Kopia ab (`--no-ui`).
3. In `/etc/nasportal/config.toml`:

   ```toml
   [client_backup]
   enabled = true
   # repo_dir = "/volume1/clients-backup/kopia-repo"   # Vorgabe
   ```

   Den Ordner `/volume1/clients-backup` mit `btrfs subvolume create` anlegen, wenn er ein eigenes Subvolume sein soll (Snapshots und Quote; das Portal erzeugt nur `kopia-repo` darin). Portal neu starten (`systemctl restart nasportal nasportal-helper`).
4. Im Portal *PC-Sicherung* → **Repository anlegen**. Der Helfer erzeugt das Repository-Passwort (40 Zeichen, `<state_dir>/repo-password`, root, 0600), legt das Repository an und setzt die Aufbewahrung. **Das Passwort in das [Notfallpaket](../architecture/components.md#notfallpaket) legen:** ohne es sind die Sicherungen der PCs verloren.
5. **Server starten.** Beim ersten Start erzeugt Kopia das Zertifikat; danach zeigt die Seite den **Fingerabdruck** (SHA-256).

Der Server läuft nur, bis er gestoppt wird oder die DS neu startet; er wird nie beim Hochfahren gestartet. Nach dem Neustart zeigt die Seite „gestoppt“; die PCs holen verpasste Sicherungen beim nächsten Termin nach, sobald der Server wieder läuft.

## Geräte

*Gerät hinzufügen* fragt Namen (`[a-z0-9-]`, bis 32 Zeichen) und optional das System. Der Helfer legt das Konto `name@clients` an (`kopia server user add`) und gibt das **Passwort einmal** zurück: 24 Zeichen ohne Verwechslungsbuchstaben, nur im Fenster, nirgends gespeichert (Kopia hält nur einen Hash), nicht im Änderungsprotokoll, Antwort mit `Cache-Control: no-store`. Beim Schließen verschwindet es aus der Seite.

| Aktion | Wirkung |
|---|---|
| Einrichten | zeigt das Skript für Windows, macOS oder Linux zum Kopieren oder Herunterladen |
| Neues Passwort | `kopia server user set …`: der PC muss sein Passwort erneuern (`kopia repository connect server` mit dem neuen) |
| Sperren | Konto entfernen (`kopia server user delete`), das Gerät bleibt in der Liste, **die Snapshots bleiben**; bis der Server seine Benutzerliste neu liest (30 s) laufen offene Sitzungen weiter |
| Entsperren | legt das Konto mit einem neuen Passwort neu an |
| Löschen | Konto weg, Gerät aus der Liste; Namen eintippen zur Bestätigung. Mit dem Häkchen **auch alle Snapshots** (`kopia snapshot delete <id> --delete` je Snapshot, nicht rückgängig zu machen). Ohne Häkchen bleiben die Snapshots im Repository und sind mit dem Administrator-Zugang weiter lesbar |

Bei sehr vielen Snapshots kann „Löschen mit Snapshots“ die Frist von 90 Sekunden des Helfer-Aufrufs überschreiten: dann noch einmal ausführen; was schon gelöscht ist, wird übersprungen (der Vorgang ist wiederholbar).

## Einrichtungsskripte

Pro Gerät erzeugt die Seite ein Skript je System. Es enthält Adresse (`https://<server_host>:<port>`), Fingerabdruck und Gerätenamen, **kein Passwort**; das Passwort wird beim Ablauf abgefragt (verdeckte Eingabe) und nur über die Umgebungsvariable `KOPIA_PASSWORD` an Kopia gereicht, nie in der Adresse und nie in der Befehlszeile. Der Verbindungsaufruf lautet:

```
kopia repository connect server --url https://nas.example:51515 --server-cert-fingerprint <hex> \
  --override-username <gerät> --override-hostname clients
```

| System | Installation von Kopia | Zeitplan | Ordner |
|---|---|---|---|
| Windows (PowerShell, normaler Benutzer) | `winget install Kopia.Kopia`, sonst Hinweis | Aufgabenplanung, täglich 12:30, nachholen wenn aus, nur mit Netz | Desktop, Documents, Pictures, Music, Videos (sonst das Profil) |
| macOS (Terminal) | `brew install kopia`, sonst Hinweis | launchd-Agent, täglich 12:30 (ein schlafender Mac holt nach) | Desktop, Documents, Pictures, Music, Movies |
| Linux (bash) | Kopia muss installiert sein, sonst Hinweis | systemd-Benutzer-Timer, täglich 12:30 (+ bis 15 min), `Persistent=true` | Desktop, Documents, Pictures, Music, Videos |

Kopia speichert das Passwort auf dem PC in seiner Konfigurationsdatei (Benutzer-Verzeichnis, nur für den Benutzer lesbar), damit die Sicherung allein läuft. Das Skript weist darauf hin und rät zum Passwortmanager. macOS fragt einmal nach dem Zugriff auf Dokumente und Schreibtisch.

## Überwachung

* Der Helfer prüft alle `interval_seconds` (900) die Snapshots der Geräte (`kopia snapshot list --all --json`) und schreibt `/run/ananas/client-backup.json` für Pulse (nasmelder):

  ```json
  {"updated":1796000000,"enabled":true,"repo_ready":true,"server_running":true,"stale_days":3,
   "devices":[{"name":"laptop-anna","state":"ok","last_snapshot":1795990000,"age_days":0}],
   "stale_count":1,"stale_names":["pc-werkstatt"]}
  ```
* Ein Gerät ist **veraltet** (`stale`), wenn sein letzter vollständiger Snapshot älter als `stale_days` (3) ist, oder wenn es seit dem Anlegen so lange keinen hat. Gesperrte Geräte zählen nicht. Beim Übergang schreibt der Helfer ein Ereignis `client_backup.stale` (Chronik, Änderungsprotokoll), bei Besserung `client_backup.recovered`; jeweils einmal, nicht bei jeder Prüfung.
* Pulse (nasmelder, Prüfung `client_backup`, Quelltext `melder/internal/check/clientbackup.go`) liest die Statusdatei: eine Warnung je veraltetem Gerät (Schlüssel `client_backup:<Gerät>`, Meldung nennt Gerät und Alter) und eine Warnung, wenn die Datei älter als `max_age` (45 Minuten) ist. Ohne Datei, bei ausgeschalteter PC-Sicherung oder ohne Repository meldet die Prüfung nichts. Ein gestoppter Server ist **kein** Alarm: erst wenn Geräte darüber veralten, warnt Pulse.

## Sicherheit

* Der Server ist nur im LAN und im Tunnel erreichbar (`IPAddressAllow`). **Den Port nicht am Router freigeben.** Der Tunnel erreicht ihn nur, wenn der [Tunnelzugang](gateway.md) die Station weit genug öffnet; ein Gerät am anderen Standort bekommt ihn nur bei der Stufe, die den Port erlaubt (`[tunnel_access] app_ports`).
* Jedes Gerät hat nur sein eigenes Konto. Ein gestohlener PC: Konto sperren; Snapshots und die anderen Geräte bleiben unberührt. Wer das Passwort eines Geräts hat, kann **dessen** Snapshots lesen und mit Kopia auch löschen (Aufbewahrung und Wartung liegen beim Client); gegen ein übernommenes Gerät schützt nur die Sicherung des Repositories selbst (Btrfs-Snapshots von `/volume1/clients-backup`, siehe [Sicherung zwischen zwei Standorten](backup-guide.md)).
* Das Passwort eines neuen Kontos steht kurz in der Befehlszeile von `kopia server user add` (`--user-password`), sichtbar für andere lokale Benutzer mit `ps`. Auf dem NAS arbeiten nur Administratoren.
* Alle Aufrufe gehen mit festen Argumentlisten ohne Shell durch den Helfer; Gerätenamen sind auf `[a-z0-9-]{1,32}` begrenzt und werden im Helfer erneut geprüft; Skriptvorlagen setzen nur geprüfte Werte ein.

## Erste Inbetriebnahme (Testlauf)

1. Repository anlegen, Server starten, Gerät `test` hinzufügen, Passwort kopieren.
2. Auf einem Testrechner das Skript laufen lassen, „Erste Sicherung jetzt“ bestätigen.
3. Seite: Snapshot und Größe erscheinen (nach höchstens einer Minute, Zwischenspeicher; *Aktualisieren* lädt neu).
4. Wiederherstellen: `kopia snapshot list`, `kopia restore <id> /ziel`.
5. Gerät sperren: der PC bekommt beim nächsten Snapshot einen Anmeldefehler (nach bis zu 30 s). Gerät löschen mit Snapshots.

## Fehlersuche

| Symptom | Ursache und Abhilfe |
|---|---|
| Seite: „PC-Sicherung ist ausgeschaltet“ | `[client_backup] enabled = true` setzen, Portal neu starten |
| „Kopia ist nicht installiert“ | `kopia` in `[client_backup] kopia` prüfen |
| „Ordner … existiert nicht (Sicherungsvolume nicht eingehängt?)“ | `repo_dir` liegt unter einem nicht eingehängten Volume; der Helfer legt den übergeordneten Ordner nie selbst an |
| Server startet nicht | `journalctl -u ananas-client-backup`; Einheit installiert? `/etc/ananas/client-backup.env` vorhanden (wird beim Start geschrieben)? Port belegt (`ss -ltn`)? |
| PC: „server certificate fingerprint mismatch“ | Zertifikat wurde neu erzeugt (Datei `server.crt` im Statusordner gelöscht); Skript neu erzeugen und laufen lassen |
| PC: „unauthorized“ nach dem Anlegen | Der Server liest seine Benutzerliste alle 30 s neu; kurz warten. Sonst Passwort neu erzeugen |
| Gerät „veraltet“, PC war aus | normal; sobald er sichert, wird es grün. `stale_days` anpassen |

Siehe auch: [Konfiguration `[client_backup]`](../reference/config.md), [API-Routen](../reference/api.md), [Benutzerhandbuch](../benutzerhandbuch/pc-sicherung.md).
