# Pulse: Benachrichtigungskanäle

Pulse (`nasmelder`) meldet Änderungen über vier Kanäle. Jeder Kanal hat einen eigenen Abschnitt in `/etc/nasmelder/config.toml` und kann einzeln ein- und ausgeschaltet werden. Nach Änderungen: `sudo systemctl reload nasmelder`. Beispielkonfiguration: `nasmelder example-config`.

| Kanal | Abschnitt | Zweck |
|---|---|---|
| `ntfy` | `[ntfy]` | Push aufs Handy |
| `mail` | `[mail]` | E-Mail, auch Tagesbericht |
| `webhook` | `[webhook]` | JSON an eine Adresse: Home Assistant, n8n, Matrix- oder Telegram-Adapter |
| `syslog` | `[syslog]` | Systemprotokoll (journald) oder ein Syslog-Server |

Alle Kanäle bekommen dieselben Meldungen und unterliegen denselben Regeln aus `[notify]` (Mindeststufe, Ruhezeit, Verzögerung, Erinnerung). Nur der Tagesbericht geht ausschließlich per Mail.

## Testen

```
sudo nasmelder test-channel ntfy
sudo nasmelder test-channel mail
sudo nasmelder test-channel webhook
sudo nasmelder test-channel syslog
```

Der Test läuft auch, wenn der Kanal noch `enabled = false` hat. `test-ntfy` und `test-mail` gibt es weiterhin. Der Befehl endet mit Fehlercode 3, wenn das Senden scheitert, und nennt die Ursache (HTTP-Status, Verbindungsfehler, Rechte der Token-Datei).

## Webhook

```toml
[webhook]
enabled = true
url = "https://home.example.org/api/webhook/nas-pulse"
token_file = "/etc/nasmelder/webhook-token"
timeout = "10s"
retries = 2
```

| Schlüssel | Bedeutung |
|---|---|
| `url` | Ziel. `https://` überall. `http://` nur im lokalen Netz: private oder lokale IP-Adresse (192.168.x.x, 10.x.x.x, 172.16-31.x.x, 127.x, fe80::, fd00::/8), Name ohne Punkt, `.local`, `.lan`, `.home.arpa`. Zugangsdaten in der Adresse (`https://user:pw@…`) werden abgelehnt. |
| `token_file` | Datei mit einem Bearer-Token (eine Zeile). Rechte höchstens 600, sonst lehnt Pulse die Datei ab. Leer = keine `Authorization`-Kopfzeile. |
| `timeout` | Höchstdauer je Versuch (1 s bis 2 min), Vorgabe 10 s. |
| `retries` | Wiederholungen nach einem Fehler, 0 bis 5, Vorgabe 2 (also bis zu 3 Versuche, Wartezeit 2 s, dann 4 s). |

Eigenschaften:

- Anfrage: `POST` mit `Content-Type: application/json`, `User-Agent: nasmelder`, optional `Authorization: Bearer <Token>`.
- Erfolg ist jeder Status 2xx. Wiederholt wird bei Verbindungsfehlern, Zeitüberschreitung, 429 und 5xx; bei anderen Fehlern (400, 401, 403, 404 …) sofort aufgegeben.
- Weiterleitungen (3xx) werden **nicht** verfolgt, damit der Token nie an einen anderen Server geht. Die Adresse muss die endgültige sein.
- **Geheimnisse stehen nie im Journal:** Fehlermeldungen enthalten weder die Adresse (Pfad und Parameter tragen oft einen Schlüssel) noch den Token. Der Test zeigt nur Protokoll und Rechnername des Ziels.

### Nutzlast

Eine Meldung ist ein JSON-Objekt mit genau diesen Feldern:

| Feld | Inhalt |
|---|---|
| `severity` | `ok` (Entwarnung), `info`, `warn` oder `critical` |
| `title` | Titel ohne Rechnernamen, Deutsch |
| `text` | Text der Meldung (mehrzeilig, Klartext; bei mehreren Ereignissen alle zusammen) |
| `host` | Name des NAS (`hostname` aus der Konfiguration, sonst Rechnername) |
| `time` | Zeitpunkt des Sendens, RFC 3339 |
| `check` | Name der Prüfung, wenn alle Ereignisse von einer stammen (`smart`, `filesystem`, `backup`, `restore_test`, `app_dump`, `port_forwards`, `client_backup` …), sonst leer |

Kritische Meldung:

```json
{
  "severity": "critical",
  "title": "KRITISCH: Wiederherstellungsprobe „nach-nas2“ fehlgeschlagen",
  "text": "Die Probe vom 02.12.2026 03:41 hat eine Datei aus dem letzten Snapshot nicht heil zurückgebracht: …",
  "host": "nas1",
  "time": "2026-12-02T03:50:12+01:00",
  "check": "restore_test"
}
```

Entwarnung:

```json
{
  "severity": "ok",
  "title": "Erledigt: Füllstand /volume1",
  "text": "Hat sich erledigt, du musst nichts mehr tun: …",
  "host": "nas1",
  "time": "2026-12-02T09:15:00+01:00",
  "check": "filesystem"
}
```

Testnachricht (`nasmelder test-channel webhook`): `severity` ist `info`, `title` ist „Testnachricht“, `check` ist leer.

### Beispiele

**Home Assistant** (Automatisierung mit Webhook-Auslöser, lokal, ohne Token):

```toml
[webhook]
enabled = true
url = "http://homeassistant.local:8123/api/webhook/nas-pulse"
```

In der Automatisierung stehen die Felder als `trigger.json.severity`, `trigger.json.title` usw. zur Verfügung. Webhook-IDs in Home Assistant sind selbst geheim; die Adresse nie weitergeben.

**Web-Push aufs Handy:** Das Portal nimmt die Nutzlast selbst entgegen und gibt Titel und Stufe (nie den Text) als Push-Benachrichtigung weiter: `url = "http://127.0.0.1:5000/api/push/hook"` mit dem Token aus `/etc/nasportal/push-hook-token`. Einrichtung und Grenzen: [Handy-App und Schnellstatus](pwa.md#web-push-benachrichtigungen-aufs-handy). Ein eigener Pulse-Kanal `webpush` ist noch nicht gebaut; der Webhook-Kanal ist nur einmal vorhanden.

**Matrix oder Telegram:** Pulse spricht deren APIs nicht selbst. Ein kleiner Adapter (n8n, Node-RED oder ein Skript), der die Nutzlast entgegennimmt und die Nachricht weiterreicht, genügt. Das Format oben ist stabil; neue Felder kommen höchstens hinzu.

## Syslog

```toml
[syslog]
enabled = true
network = ""            # "" = lokal, "udp" oder "tcp" = entfernter Server
address = ""            # nur bei udp/tcp: "host:514"
tag = "nasmelder"
facility = "daemon"
```

- **Lokal** (`network = ""`): Pulse schreibt in den Socket `/dev/log`, den journald liest. Die Priorität bleibt erhalten, so lassen sich Meldungen filtern: `journalctl -t nasmelder -p warning`.
- **Entfernt:** `network = "udp"` oder `"tcp"` mit `address = "host:514"` schickt dieselben Zeilen an einen Syslog-Server (z. B. rsyslog auf einem anderen Gerät). Die Verbindung wird nach einem Fehler beim nächsten Senden neu aufgebaut. Unverschlüsselt: nur im eigenen Netz oder über den Sicherungstunnel verwenden.

Zuordnung der Stufen:

| `severity` | Syslog-Priorität |
|---|---|
| `critical` | crit (2) |
| `warn` | warning (4) |
| `info` | info (6) |
| `ok` | notice (5) |

Zeilenaufbau: `severity=<Stufe> [<Prüfung>] <Titel>: <Text>`, Zeilenumbrüche im Text werden zu Leerzeichen, die Zeile wird auf 900 Byte gekürzt. Beispiel:

```
nasmelder[812]: severity=critical [smart] KRITISCH: SSD sda: SMART meldet Ausfall: Die SSD …
```

`facility` darf `daemon`, `user`, `auth`, `authpriv`, `local0` bis `local7` und die übrigen klassischen Namen sein.

## Hinweise

- Fällt ein Kanal aus, werden die anderen trotzdem bedient; Fehler stehen im Journal (`journalctl -u nasmelder`) und im Status (`notify.last_error`).
- Wer Pulse nur beobachten will, schaltet alle Kanäle ab: Meldungen stehen dann nur im Journal und in der Oberfläche.
