# Protokolle

![Protokolle](../bilder/de/dark/logs.webp)

Die Seite hat drei Reiter:

- **Systemprotokoll** – die letzten Einträge im Journal der wichtigsten Dienste (unten beschrieben),
- **Änderungsprotokoll** – jede Änderung über das Portal,
- **Hintergrund-Jobs** – lange Vorgänge wie Updates oder Rechte-Übertragungen mit ihrer Ausgabe.

## Änderungsprotokoll

Jede Aktion, die etwas verändert – Benutzer anlegen, Passwort setzen, Freigabe ändern, Container stoppen, Lüfter einstellen … –, steht hier mit Zeit, Benutzer, IP-Adresse, den Angaben und dem Ergebnis. Passwörter werden nie protokolliert. Fehlgeschlagene Versuche sind rot hinterlegt. Die Datei liegt auf dem NAS unter `/var/log/nasportal/audit.log` (eine JSON-Zeile je Aktion).

## Hintergrund-Jobs

Lange Vorgänge laufen im Hintergrund weiter, auch wenn du das Fenster schließt. Oben rechts zeigt das Portal, wie viele gerade laufen. Hier siehst du alle Jobs seit dem letzten Start des Portals und kannst ihre Ausgabe erneut öffnen. Die Ausgaben stehen zusätzlich unter `/var/log/nasportal/jobs/`.

## Systemprotokoll

Hier liest du die letzten Einträge im Systemprotokoll (*Journal*) der wichtigsten Dienste – ohne Konsole. Welche Dienste erscheinen, legt die Liste `units` im Abschnitt `[services]` der Konfiguration fest.

## Bedienen

- Links (auf dem Handy oben) den **Dienst** wählen.
- **Stufe:** *Alle*, *Warnungen und Fehler* oder *Nur Fehler*.
- **Text filtern** durchsucht Meldung und Programmname.
- **Zeilen:** 100 bis 1000 der neuesten Einträge.
- **Alle 10 s aktualisieren** holt neue Einträge automatisch, solange die Seite sichtbar ist.
- **Kopieren** legt die angezeigten Zeilen in die Zwischenablage, z. B. für eine Fehlermeldung.

Die neuesten Einträge stehen unten. **Fehler** sind rot hinterlegt, **Warnungen** gelb. Bei einem Timer wie `btrbk.timer` zeigt die Seite zusätzlich das Protokoll des zugehörigen Dienstes (`btrbk.service`), denn dort steht, was der Lauf getan hat.

Über die Suche (`Strg`+`K`) springst du direkt zum Protokoll eines Dienstes, z. B. mit „Protokoll: smbd“.

## Stufen

| Stufe | Bedeutung |
|---|---|
| Notfall, Alarm, kritisch, Fehler | Etwas ist schiefgegangen. Meldung lesen; oft steht die Ursache direkt darin. |
| Warnung | Ungewöhnlich, aber der Dienst läuft weiter. |
| Hinweis, Info | Normaler Betrieb. |
| Debug | Details für die Fehlersuche, blass dargestellt. |

## Mehr auf der Konsole

```
journalctl -u smbd -f            # live mitlesen
journalctl -u smbd --since today
journalctl -b -p err             # alle Fehler seit dem Start
```
