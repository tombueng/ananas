# nasportal und das AnaNAS-System

Dokumentation für das selbst gebaute NAS-System auf Debian 13 (Beispielgeräte **nas1**, x86, und **nas2**, ARM).
Das Herzstück ist **nasportal**, eine schnelle, sparsame Weboberfläche mit API, zentraler Anmeldung (OIDC), App-Katalog, Gateway und Dateimanager; dazu **Pulse** (Überwachung), die **Chronik** (Verlauf),
**ananas-appupdate**, die Kopia-Sicherung über WireGuard, die eigene Paketquelle und das Selbst-Update der Startkette.

Alle Pfade, Routen, Schlüssel und Befehle sind **englisch**; nur Oberflächentexte sind deutsch/englisch übersetzt.

**Neu hier?** [Funktionen im Überblick](funktionen.md) · [Features at a glance](features.md)

## Lesepfade

### Ich betreibe das System (Admin)
1. [Überblick](architecture/overview.md): Geräte, Dienste, Ports, Vertrauensgrenzen
2. [Admin-Handbuch](admin/index.md): Installation, Konfiguration, Zertifikate, Fehlersuche
3. [Zentrale Anmeldung (OIDC)](admin/oidc.md), [Zugriff auf Apps](admin/app-access-policy.md), [Gateway](admin/gateway.md), [App-Katalog](admin/catalog.md), [Katalog anpassen](admin/katalog-anpassung.md), [Pulse-Kanäle](admin/pulse-channels.md)
4. [Sicherung zwischen zwei Standorten (Kopia)](admin/backup-guide.md), [Wiederherstellungsprobe](admin/restore-test.md), [Fehlersuche](admin/troubleshooting.md)
5. Bedienung für Anwender: [Benutzerhandbuch](benutzerhandbuch/index.md)

### Ich entwickle mit (Entwickler)
1. [Überblick](architecture/overview.md) und [Komponenten](architecture/components.md)
2. [Aufbau des Portals](architektur.md): Go-Pakete, SSE-Hub, Frontend, Entscheidungen
3. Referenzen: [API-Routen](reference/api.md) (mit [Beispielen](api.md)), [Konfiguration](reference/config.md), [Befehlszeile](reference/cli.md)
4. [Sicherheit](architecture/security.md): Rechte, Helfer, Geheimnisse, Bedrohungsmodell
5. Bauen und Testen: `portal/README.md` (`make`, `make test`, `make mock`); [Glossar](glossary.md)

### Es brennt (Notfall)
1. [Fehlersuche](admin/troubleshooting.md): häufige Fehler mit Diagnosebefehlen
2. Daten wiederherstellen: [Sicherung (Kopia), Wiederherstellen](admin/backup-guide.md#wiederherstellen-schritt-fur-schritt), [Wiederherstellungsprobe](admin/restore-test.md)
3. [Notfallpaket](architecture/components.md#notfallpaket): Funktion und Inhalt

## Inhalt

| Bereich | Seiten |
|---|---|
| Architektur | [Überblick](architecture/overview.md), [Komponenten](architecture/components.md), [Sicherheit](architecture/security.md), [Aufbau des Portals](architektur.md) |
| Referenz | [API-Routen](reference/api.md), [API mit Beispielen](api.md), [Konfiguration](reference/config.md), [Befehlszeile](reference/cli.md), [Glossar](glossary.md) |
| Handbücher | [Benutzerhandbuch](benutzerhandbuch/index.md) (zugleich die Hilfe in der Oberfläche), [Admin-Handbuch](admin/index.md) |
| Admin im Einzelnen | [App-Katalog](admin/catalog.md), [Sicherung (Kopia)](admin/backup-guide.md), [Fehlersuche](admin/troubleshooting.md), [Zentrale Anmeldung](admin/oidc.md), [Gateway](admin/gateway.md), [Pulse-Kanäle](admin/pulse-channels.md), [Wiederherstellungsprobe](admin/restore-test.md), [USV](admin/ups.md), [Speicher-Assistent (zweite Platte, RAID1)](admin/storage-assistant.md), [Quoten](admin/quotas.md), [Energie (Verbrauch, Profile, Schlafen, Wake-on-LAN)](admin/power.md) |
