# Aufgaben

![Aufgaben](../bilder/de/dark/tasks.webp)

Aufgaben sind zeitgesteuerte Abläufe des NAS (systemd-Timer), etwa die stündlichen Snapshots (*btrbk*), das wöchentliche Trimmen der SSD (*fstrim*) oder eigene Skripte wie der *ladebericht*.

## Was die Seite zeigt

| Spalte | Bedeutung |
|---|---|
| Zuletzt | wann die Aufgabe zuletzt gestartet wurde |
| Nächster Lauf | wann sie wieder startet; leer, wenn sie abgeschaltet ist |
| Ergebnis | *erfolgreich*, *fehlgeschlagen (Code)* oder *läuft* |
| aktiv | ob die Aufgabe automatisch läuft |

## Bedienen

- **Jetzt ausführen** startet die Aufgabe sofort, unabhängig vom Zeitplan.
- Der Schalter **aktiv** schaltet die Aufgabe ein oder aus (`systemctl enable/disable --now`). Abschalten fragt vorher nach.
- **Protokoll** zeigt die Ausgabe der letzten Läufe auf der Seite [Protokolle](protokolle.md).

Ist eine Aufgabe *fehlgeschlagen*, steht der Grund fast immer im Protokoll.

!!! note "Welche Aufgaben erscheinen"
    Nur Timer aus der Liste `[tasks] timers` in `/etc/nasportal/config.toml` lassen sich hier bedienen – so kann niemand über das Portal beliebige Systemdienste starten.
