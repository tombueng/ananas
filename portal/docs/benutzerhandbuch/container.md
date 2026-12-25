# Container

![Container](../bilder/de/dark/containers.webp)

Die Seite listet alle Docker-Container, gruppiert nach **Stapeln**. Ein Stapel ist ein Ordner mit einer `compose.yaml` (oder `docker-compose.yml`) direkt unter `/volume1/docker` oder `/opt` – also das, was Dockge verwaltet. Auch gestoppte Stapel ohne laufende Container erscheinen. Container, die zu keinem Stapel gehören, stehen unter *Einzelne Container*.

## Updates finden

Die NAS prüft alle paar Stunden, ob es für die Images der laufenden Container neuere Versionen gibt. Ein Container mit neuerem Image trägt das Etikett **Update**, der Stapel zeigt die Anzahl. **Auf Updates prüfen** in der Leiste über der Liste fragt sofort nach. Eingespielt wird ein Update mit **Aktualisieren** am Stapel.

Lokal gebaute Images (zum Beispiel `paperless-brother-scan:local`) lassen sich nicht prüfen; sie erscheinen ohne Etikett.

## Stapel bedienen

Jeder Stapel lässt sich mit dem Pfeil links auf- und zuklappen.

Im Kopf jedes Stapels:

- **Starten** – `docker compose up -d`
- **Neu starten** – `docker compose restart`
- **Stoppen** – `docker compose down` (Container werden entfernt, Daten in Volumes und Ordnern bleiben)
- **Aktualisieren** – neue Images laden und die Container damit neu erstellen (`pull` + `up -d`)

Die Ausgabe erscheint live in einem Fenster; der Vorgang läuft auch weiter, wenn du es schließt.

## Zustand

- **läuft** (grün), **gestoppt** (grau), **startet neu** (gelb).
- **gesund / krank / prüft:** Ergebnis des Health-Checks, falls der Container einen hat. *Krank* heißt: Der Container läuft, aber seine Selbstprüfung schlägt fehl.
- Darunter steht, wie lange der Container läuft oder wann er beendet wurde. *Exited (0)* ist ein normales Ende, andere Zahlen deuten auf einen Fehler.
- **Ports** zeigen, über welchen Port des NAS der Dienst erreichbar ist (`8777→8000/tcp`: NAS-Port 8777 führt auf Port 8000 im Container).

## Bedienen

- **Starten** startet einen gestoppten Container.
- **Neu starten** und **Stoppen** fragen vorher nach, weil der Dienst dabei kurz oder dauerhaft wegfällt.
- **Protokoll** zeigt die letzten Zeilen der Ausgabe. Du kannst 100 bis 1000 Zeilen wählen, automatisch alle 5 Sekunden aktualisieren lassen und den Text kopieren.

Die Liste aktualisiert sich alle 10 Sekunden. Das Suchfeld findet Container nach Name, Image und Stapel.

## Was hier nicht geht

Stapel anlegen und Compose-Dateien bearbeiten erledigst du in **Dockge** (Knopf *In Dockge öffnen*). Das Portal löscht bewusst nichts.

## Wenn Docker nicht erreichbar ist

*Docker ist nicht erreichbar* bedeutet, dass der Docker-Dienst nicht läuft oder der Root-Helfer des Portals fehlt:

```
systemctl status docker
systemctl status nasportal-helper
```
