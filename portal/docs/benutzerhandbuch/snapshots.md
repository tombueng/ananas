# Zeitreise

![Zeitreise](../bilder/de/dark/snapshots.webp)

Snapshots sind schreibgeschützte Stände deiner Freigaben zu einem bestimmten Zeitpunkt. Das Programm **btrbk** legt sie stündlich an und räumt alte nach einem festen Plan wieder ab. Ein Snapshot braucht anfangs fast keinen Platz; erst wenn sich Dateien ändern, wächst er.

## Was aufbewahrt wird

Die Fächer oben zeigen die Aufbewahrung als Plätze: links die Monate, dann Wochen, Tage und ganz rechts die letzten 24 Stunden. Jeder grüne Platz ist ein vorhandener Stand, hohle Plätze füllen sich noch. So siehst du auf einen Blick, wie weit du zurückreisen kannst.

## Was die Seite zeigt

- **Anzahl** aller Snapshots und der Freigaben, die gesichert werden.
- **Aufbewahrung**, z. B. *24 stündlich, 14 täglich, 8 wöchentlich, 6 monatlich*: Die letzten 24 Stunden bleibt jede Stunde erhalten, danach ein Stand pro Tag für 14 Tage, dann einer pro Woche für 8 Wochen und einer pro Monat für 6 Monate.
- **Zeitplan:** wann btrbk zuletzt lief und wann der nächste Lauf ansteht (`btrbk.timer`).
- Pro Freigabe den **neuesten** und **ältesten** Snapshot und eine **Zeitleiste**. Die Zeitleiste ist gestaucht: Der letzte Tag bekommt so viel Platz wie das halbe Jahr dahinter. So siehst du, wie die Snapshots mit dem Alter dünner werden.
- **Alle anzeigen** klappt die vollständige Liste mit Datum und Verzeichnisnamen auf.

## Warnung „veraltet“

Ist der neueste Snapshot einer Freigabe älter als 3 Stunden, markiert die Seite sie als *veraltet*, und die Übersicht zeigt einen Hinweis. btrbk läuft normalerweise stündlich – dann stimmt etwas nicht:

```
systemctl status btrbk.timer btrbk.service
journalctl -u btrbk.service -n 50
```

Das Protokoll von btrbk findest du auch auf der Seite [Protokolle](protokolle.md) unter `btrbk.timer`.

## So holst du eine Datei zurück

1. Bei der Freigabe **Durchsuchen** drücken (oder in der Liste einen älteren Stand wählen).
2. Zum Ordner gehen, die Datei oder den Ordner wählen und **Wiederherstellen** drücken.
3. Die Kopie liegt danach neben dem Original. Das Vorgänge-Fach zeigt den Fortschritt.

## Durchsuchen und wiederherstellen

**Durchsuchen** (beim neuesten Snapshot einer Freigabe oder über das Ordnersymbol in der Liste) öffnet den Snapshot wie einen Dateimanager. Mit **Wiederherstellen** holst du eine Datei oder einen ganzen Ordner zurück:

- Die Kopie kommt **neben** das Original, als `Name (wiederhergestellt 2025-01-15 1030).pdf`. Es wird nie etwas überschrieben.
- Gibt es den ursprünglichen Ordner nicht mehr, landet die Kopie in der obersten Ebene der Freigabe.
- Kopiert wird mit Btrfs-Reflinks: Das geht schnell und braucht zunächst keinen zusätzlichen Platz. Große Ordner laufen im Hintergrund, der Fortschritt erscheint live.

## Snapshot jetzt

- **Snapshot jetzt** bei einer Freigabe legt sofort einen schreibgeschützten Snapshot mit btrbk-Namen an (z. B. `share.20250115T1030`). btrbk räumt ihn später nach seiner Aufbewahrung wieder ab.
- **Alle jetzt sichern** startet `btrbk run` für alle Freigaben, wie es der Timer stündlich tut.

## Weitere Wege, Dateien zurückzuholen

- **Windows:** Rechtsklick auf den Ordner in der Freigabe → *Eigenschaften* → *Vorherige Versionen*. Das funktioniert bei Freigaben mit dem Kennzeichen *Vorherige Versionen* (siehe [Freigaben](freigaben.md)).
- **Auf dem NAS:** Die Snapshots liegen als normale, schreibgeschützte Ordner unter `/volume1/.snapshots/<freigabe>.<datum>`. Von dort einfach zurückkopieren, z. B. `cp -a /volume1/.snapshots/share.20250115T0400/Ordner /volume1/share/`.

!!! warning "Kein Ersatz für eine Sicherung"
    Snapshots liegen auf derselben SSD wie die Daten. Fällt die SSD aus, sind auch die Snapshots weg. Eine Sicherung auf ein anderes Gerät (Kopia, anderer Standort) bleibt nötig.
