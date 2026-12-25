# Benachrichtigungskanäle

Die NAS meldet Auffälligkeiten über vier Kanäle. Alle bekommen dieselben Meldungen und folgen denselben Regeln (Mindeststufe, Ruhezeit, Verzögerung). Ob und wohin gemeldet wird, stellst du unter [Meldungen](meldungen.md) ein.

| Kanal | Wofür |
|---|---|
| **ntfy** | Push aufs Handy |
| **E-Mail** | Nachricht und Tagesbericht |
| **Webhook** | eine Nachricht im JSON-Format an eine Adresse, zum Beispiel an Home Assistant, n8n oder einen Matrix- oder Telegram-Adapter |
| **Syslog** | ins Systemprotokoll der NAS oder an einen Syslog-Server |

ntfy und E-Mail richtest du auf der Seite *Meldungen* ein. **Webhook und Syslog** stellt der Administrator in der Konfigurationsdatei ein (Admin-Handbuch, *Pulse-Kanäle*); die Seite *Meldungen* zeigt, welche Kanäle an sind.

## Einen Kanal testen

Der Administrator prüft einen Kanal mit `sudo nasmelder test-channel webhook` (oder `ntfy`, `mail`, `syslog`). Der Test läuft auch bei einem noch ausgeschalteten Kanal und nennt bei Fehlern die Ursache.

## Was der Webhook schickt

Eine Meldung enthält die Stufe (`ok`, `info`, `warn`, `critical`), einen Titel, den Text, den Namen der NAS, die Zeit und den Namen der Prüfung (zum Beispiel `backup`, `restore_test`, `smart`). `ok` heißt Entwarnung: Das Problem hat sich erledigt.

## Was Syslog schreibt

Die Zeilen tragen die Stufe und den Titel, etwa `severity=critical [smart] KRITISCH: …`. Lokal findest du sie mit `journalctl -t nasmelder -p warning`.

## Wenn etwas nicht klappt

- **Der Webhook kommt nicht an:** Teste den Kanal. Eine Adresse mit `http://` ist nur im Heimnetz erlaubt. Eine Weiterleitung (3xx) folgt die NAS nicht; trage die endgültige Adresse ein.
- **Die Datei mit dem Zugangsschlüssel wird abgelehnt:** Ihre Rechte dürfen höchstens 600 sein.
- **Es kommt nichts, obwohl der Kanal an ist:** Die Meldung liegt unter der Mindeststufe oder in der Ruhezeit. Prüfe die Regeln auf der Seite *Meldungen*.
- **Ein Kanal fällt aus:** Die anderen werden trotzdem bedient. Fehler stehen im Protokoll `journalctl -u nasmelder`.
