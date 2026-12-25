# Schutz-Übersicht: Was ist wie geschützt?

![Schutz-Übersicht: Was ist wie geschützt?](../bilder/de/dark/protection.webp)

Die Seite *Sicherung → Schutz-Übersicht* (Route `/protection`, Schnittstelle `GET /api/protection`) beantwortet eine Frage für das ganze Gerät: **Welche Daten haben welche Kopien, wie frisch sind sie, und was fehlt?** Sie ersetzt keine der Sicherungsseiten ([Sicherung](backup-guide.md), [Cloud-Sicherung](cloud-backup.md), [PC-Sicherung](client-backup.md), [Wiederherstellungsprobe](restore-test.md)), sondern fasst deren Zustand zusammen und verweist zur jeweiligen Einrichtung. Die Seite ist nur für Administratoren und **liest nur**: sie startet nichts und ändert nichts.

## Was die Seite zeigt

* **Gesamtzustand und Zähler:** wie viele Einträge geschützt, mit Achtung, mit Problem oder ungeschützt sind.
* **Wohin Kopien gehen:** eine Karte je Ziel mit Zustand, letztem Erfolg, Zahl der erfassten Einträge, Ergebnis der Wiederherstellungsprobe und einem Link zur Einrichtung. Ein Ziel, das noch nicht eingerichtet ist (z. B. die Cloud), erscheint als „Nicht eingerichtet“ mit Knopf *Einrichten*.
* **Daten:** eine Zeile je Datenbestand mit einer Spalte je Ziel, dem Alter der letzten Kopie und der Ampel. Das Schlechteste steht oben. Ein Klick auf die Zeile zeigt Pfad, Verfahren, Auftrag, Zeit der letzten Kopie, Datenbank-Dump, alle Hinweise und den Link zur Seite, auf der man es behebt.
* **Aufbewahrung:** welche Regeln gelten (nur Anzeige).

### Ziele

| Ziel (`id`) | Bedeutung | Quelle |
|---|---|---|
| `local` | Auf diesem Gerät: Btrfs-Snapshots (btrbk) der Freigaben und Apps, VM-Snapshots (libvirt), verschlüsseltes Konfigurationsarchiv | Snapshot-Seite, VM-Snapshots, Zustandsdatei von `ananas-config-backup` |
| `partner` | Kopia-Aufträge zum Partnerstandort (alle Aufträge außer `cloud`) | Verlaufsdienst (`/v1/backups`), siehe [Sicherung](backup-guide.md) |
| `cloud` | Kopia-Auftrag `cloud` | Verlaufsdienst und [Cloud-Sicherung](cloud-backup.md) |
| `pc` | PCs, die auf dieses NAS sichern | [PC-Sicherung](client-backup.md) |

Ein Ziel, das es auf dem Gerät nicht geben kann, fehlt in der Antwort ganz: Ohne Docker (DS213j) gibt es keine Apps und kein Cloud-Ziel, ohne Libvirt keine VMs, ohne Verlaufsdienst keine Spalte *Partnerstandort* (stattdessen eine Notiz `history_unavailable`). Das ist kein Fehler.

### Datenbestände

| Art (`kind`) | Eintrag | Zuordnung zu den Zielen |
|---|---|---|
| `share` | jede Samba-Freigabe, die vorhanden ist (Pfad mit `%U` wird am Platzhalter gekürzt) | Snapshot-Gruppe mit dem Namen des obersten Ordners unter dem Volume-Einhängepunkt; Kopia-Aufträge, deren Quellordner den Pfad enthalten |
| `app` | jede installierte Katalog-App | wie Freigaben, über den Ordner der App; zusätzlich der **Datenbank-Dump** (siehe unten) |
| `site` | jede Website der App *Websites* (nur mit `[hosting] enabled = true`) | der Website-Ordner `<base>/<id>` (`www`, `data`, `logs`): Snapshots über den obersten Ordner, Kopia, wenn ein Auftrag den Ordner oder einen Ordner darüber liest; nur `www` oder `data` zählt als teilweise. Nur Anzeige, siehe [Websites](hosting.md#zustand-und-sicherung) |
| `vm` | jede Virtuelle Maschine | VM-Snapshots; Kopia, wenn ein Quellordner eines Auftrags den VM-Namen im Ordnernamen trägt (Näherung, der Plattenpfad ist hier nicht bekannt) |
| `config` | die Konfiguration des NAS (`/var/backups/ananas-config`) | verschlüsseltes Archiv, dazu Kopia, wenn der Ordner Quelle eines Auftrags ist |
| `pc` | jedes nicht gesperrte Gerät der PC-Sicherung | Snapshot des Geräts; ob das Repository selbst zum Partner oder in die Cloud kopiert wird, steht als Hinweis dabei |

Die Quellordner der Kopia-Aufträge kommen aus dem Verlaufsdienst. Ein Pfad unter `/volume1/.kopia-stand/<Name>` (schreibgeschützter Snapshot, aus dem Kopia liest) wird auf `/volume1/<Name>` zurückgerechnet. Deckt ein Auftrag nur Ordner **unterhalb** eines Eintrags ab, ist die Abdeckung `partial` und der Eintrag mindestens „Achtung“.

Freigaben, in denen ein anderer Standort sein Repository ablegt (`[[backup.incoming]]`), tragen den Hinweis `replica` und müssen nicht in einem Partner-Auftrag stehen.

## Die Ampel

Je Ziel gilt (Schwellen in `protection.DefaultLimits`):

| Ziel | Achtung | Problem |
|---|---|---|
| Btrfs-Snapshots | Gruppe älter als `snapshots.max_age_hours` (`Stale`), Timer inaktiv | – |
| Partner (Kopia) | letzter Erfolg älter als 36 Stunden; Auftrag pausiert; letzter Lauf fehlgeschlagen, aber jüngerer Erfolg vorhanden; erster Lauf läuft noch | nie erfolgreich oder letzter Erfolg älter als 7 Tage |
| Cloud (Kopia) | täglicher Plan: wie Partner; wöchentlicher Plan (`Day` nicht `daily`): älter als 9 Tage; pausiert | täglicher Plan älter als 7 Tage, wöchentlicher älter als 14 Tage; nie erfolgreich |
| Konfigurationsarchiv | älter als 36 Stunden, letzter Lauf fehlgeschlagen, nicht verschlüsselt | nie gelungen, älter als 7 Tage, nicht eingerichtet |
| VM-Snapshot | neuester älter als 60 Tage | – |
| PC | Gerät `stale` laut PC-Sicherung | länger als 30 Tage ohne Snapshot |
| Wiederherstellungsprobe | letzte Probe älter als 21 Tage | letzte Probe fehlgeschlagen (`result: failed`) |

Der Zustand eines **Eintrags** ist das Schlechteste seiner Ziele, des Datenbank-Dumps und der Hinweise mit Stufe `warn` oder `error`. Dazu:

* **ungeschützt** (`unprotected`): kein Ziel deckt den Eintrag ab. Ein Dump allein genügt nicht, er liegt neben den Daten.
* **mindestens Achtung**, wenn keine Kopie außerhalb des Geräts (Partner oder Cloud) existiert (`not_offsite` oder `no_offsite_target`). Das gilt nicht für PCs und `replica`-Freigaben.
* Eine fehlgeschlagene **Wiederherstellungsprobe** macht das Ziel rot: Eine Kopie, die sich nicht zurückholen lässt, zählt nicht.

Die Zeit des letzten Erfolgs eines Kopia-Auftrags gilt für den **ganzen Auftrag**, nicht je Quellordner: Der Verlaufsdienst führt sie nur je Auftrag.

### Datenbank-Dumps der Apps

Apps mit Rezept für einen Dump (`dump_command`, `dump_service` oder `dump_file` im Katalog) zeigen den Stand von `<App-Ordner>/.app-dump.json` (geschrieben von `ananas-app-dump` vor dem Kopia-Lauf): `ok` bis 36 Stunden, Achtung bis 7 Tage oder übersprungen (App lief nicht) oder noch nie gedumpt, Problem bei Fehler oder älter als 7 Tage. Ohne Dump kann die Kopie der Dateien einer laufenden Datenbank unstimmig sein.

## Aufbewahrung (nur Anzeige)

| Regel | Quelle |
|---|---|
| Btrfs-Snapshots | `snapshots.retention` (z. B. `24h 14d 8w 6m`), **aus der Konfiguration gelesen** |
| Kopia zum Partner | 10 neueste, 14 täglich, 8 wöchentlich, 12 monatlich, 3 jährlich |
| Kopia in die Cloud | 4 neueste, 7 täglich, 12 wöchentlich, 12 monatlich, 3 jährlich |
| PC-Sicherung | täglich, wöchentlich, monatlich laut Seite *PC-Sicherung* (aus der Konfiguration gelesen) |
| VM-Snapshots | Zahl der automatischen Snapshots je VM (Schalter „vor dem Herunterfahren“) |
| Konfigurationsarchive | `KEEP=` aus `/etc/ananas/config-backup.conf` (Vorgabe 8) |

Die beiden Kopia-Zeilen sind die Werte, die `kopia-sender-einrichten.sh` und `ananas-cloud-backup` setzen (`source: setup`). Kopia hält die Richtlinie im Repository; das Portal öffnet die Repositories nicht, deshalb wird eine von Hand geänderte Richtlinie hier **nicht** erkannt. Geändert wird nichts auf dieser Seite.

## Schnittstelle

`GET /api/protection` (nur Administratoren, sonst 401/403). Alle Schlüssel englisch; Anzeigetexte gibt es nicht, nur Codes, die die Oberfläche übersetzt.

```json
{
  "time": 1796264400,
  "state": "unprotected",
  "summary": {"ok": 4, "warn": 7, "error": 0, "unprotected": 8, "total": 19},
  "targets": [
    {"id": "partner", "configured": true, "state": "warn", "last_success": 1796180000,
     "jobs": ["nach-nas2"], "items": 6,
     "restore_test": {"job": "nach-nas2", "time": 1795800000, "result": "ok"},
     "hints": [{"code": "partner_paused", "level": "warn", "args": {"since": 1796100000}}],
     "link": "/backup"}
  ],
  "items": [
    {"id": "share:Daten", "kind": "share", "name": "Daten", "path": "/volume1/Daten", "state": "ok",
     "last_success": 1796260000, "age_s": 4400,
     "targets": [
       {"id": "local", "state": "ok", "method": "btrfs", "last_success": 1796260000, "age_s": 4400},
       {"id": "partner", "state": "ok", "method": "kopia", "job": "nach-nas2", "last_success": 1796220000}
     ],
     "hints": [], "link": "/shares"}
  ],
  "retention": [
    {"target": "local", "scope": "btrfs", "rule": "24h 14d 8w 6m", "hourly": 24, "daily": 14, "weekly": 8, "monthly": 6, "source": "config"}
  ],
  "notes": []
}
```

* `targets[].state` und `items[].targets[].state`: `ok`, `warn`, `error`, `none` (deckt den Eintrag nicht ab). `items[].state` kennt zusätzlich `unprotected`. `items[].targets` hat **je Ziel der Übersicht einen Eintrag**, in derselben Reihenfolge wie `targets`.
* `hints[].level`: `info`, `warn`, `error`; `code` und `args` stehen im Quelltext (`internal/protection`) und in `web/src/lib/texte-protection.js`.
* `items[].dump` nur bei Apps mit Dump-Rezept.
* Zeiten sind Unix-Sekunden, Alter in Sekunden (`age_s`).

## Aufbau im Quelltext

| Teil | Datei |
|---|---|
| Bewertung (reine Funktion `Build`, ohne Zugriff aufs System) | `internal/protection/` (`protection.go`, `targets.go`, `items.go`, `retention.go`) |
| Zustandsdateien (Konfigurationsarchiv, Ergebnisse der Wiederherstellungsprobe), gelesen vom Root-Helfer, Operation `protection.files` (ohne Audit, nur lesend) | `internal/priv/protection.go`, `internal/protection/files.go` |
| Sammeln der Eingaben, Route | `internal/server/protection.go` |
| Demo-Quelle | `internal/mock/protection.go` |
| Seite und Texte (Englisch Basis, Deutsch Übersetzung) | `web/src/pages/Protection.svelte`, `web/src/lib/texte-protection.js` |

Das Portal fragt für die Antwort die vorhandenen Quellen ab (Freigaben, Snapshots, Katalog, VMs und VM-Snapshots, Verlaufsdienst, Cloud- und PC-Sicherung); nicht vorhandene Teile werden ausgelassen. Pulse (nasmelder) wird nicht berührt: die Alarme von Pulse bleiben, wie sie sind.

## Grenzen

* Die tatsächliche Kopia-Richtlinie wird nicht aus den Repositories gelesen (siehe oben).
* VM-Platten werden den Kopia-Aufträgen nur über den Ordnernamen zugeordnet. Liegen die Images in einem Ordner mit anderem Namen, steht die VM zu Unrecht ohne Partnerkopie da.
* Der Erfolg eines Kopia-Auftrags gilt für den ganzen Auftrag; ob einzelne Quellen im letzten Lauf fehlten, sieht man auf der Seite *Sicherung*.
* Die Übersicht prüft nicht, ob Passwörter und Schlüssel des Notfallpakets noch stimmen ([Notfallpaket](../architecture/components.md#notfallpaket)); das zeigt nur die Wiederherstellungsprobe indirekt.
