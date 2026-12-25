# Sicherung

![Sicherung](../bilder/de/dark/backup.webp)

Snapshots schützen vor Versehen. Gegen den Ausfall des Laufwerks, Diebstahl oder Feuer hilft nur eine Kopie an einem anderen Ort. Diese Seite zeigt ehrlich, was davon heute schon da ist, und vor allem: **was die Sicherung gerade tut**.

## Ausgehende Sicherung: was passiert gerade?

Für jeden Sicherungsauftrag steht oben ein Satz, der sagt, wie es steht, zum Beispiel *nas1 sichert gerade nach nas2*. Darunter:

- **Von und Nach:** welche Maschine und welche Ordner gesichert werden und wohin die Daten gehen. Bei mehreren Ordnern klappst du die Liste auf.
- **Begonnen:** seit wann der Lauf arbeitet.
- **Wie viel, wie schnell:** *X von Y gesichert (Z %)* mit Balken, darunter *noch durchzusehen A, davon voraussichtlich etwa B zu übertragen (Schätzung)* und *bisher übertragen C*. Y ist die Summe der Quellgrößen, die das Sicherungsskript mit `kopia snapshot estimate` schätzt; fertige Ordner zählen mit ihrer tatsächlichen Größe. B nimmt den Anteil neuer Daten in den bereits fertigen Ordnern und wendet ihn auf den Rest an, es ist also nur eine Schätzung und fehlt, solange noch kein Ordner fertig ist. Ist die Größe noch nicht ermittelt, steht das da, statt Nullen zu zeigen. Das **Tempo** nennt *Durchschnitt* (übertragene Daten durch die Zeit, in der die Sicherung gearbeitet hat), *aktuell* (letzte 5 Minuten) und *Spitze* (seit Beginn des Durchgangs) sowie eine grobe Restzeit. Alles bleibt bei *pausiert* und nach einem Abbruch stehen (Stand beim Anhalten).
- **Drossel und Priorität:** Der Sicherungstunnel wird gedrosselt, damit Videotelefonie nicht leidet: tagsüber auf 50 %, von 1 bis 6 Uhr auf 80 % der Upload-Rate der Leitung (einstellbar in `/etc/default/tunnel-drossel`); stehen beide NAS im selben Netz, ist er ungedrosselt. Eine **Prioritätsmarkierung** (DSCP, Prioritätsklassen) ist nicht gesetzt: Videotelefonie wird durch die Drossel geschützt, nicht durch Vorrang. Geprüft wird nur die Warteschlange des Tunnels; ob der Router selbst priorisiert, sieht das Portal nicht.
- **Übertragungsrate, letzte 24 Stunden:** Grafik der Rate an der Tunnel-Schnittstelle (5-Minuten-Mittel) mit der Drossel als gestrichelter Linie. Gemessen wird alles, was durch den Tunnel geht, nicht nur diese Sicherung.
- **Jetzt: Quelle n von m:** Kopia sichert die Ordner nacheinander. Der Balken zeigt, wie weit der gerade bearbeitete Ordner ist. Dazu stehen da *durchgesehen* (was Kopia geprüft hat), *davon neu gelesen* (was sich geändert hat und gelesen werden musste), *übertragen* (was tatsächlich zur Gegenstelle ging), das Tempo und die Restzeit **dieses Ordners**.
- **Ganzer Lauf:** bei älteren Sicherungsskripten ohne Größenschätzung: wie viel von der Gesamtmenge geschafft ist. Als Gesamtmenge gilt dann die Größe des letzten vollständigen Laufs.
- **Quellen:** alle Ordner mit Größe, Anteil und Zustand (fertig, läuft, offen) sowie dem, was davon übertragen wurde.

Tempo und Restzeit rechnet der Verlaufsdienst aus seinen eigenen Messungen der letzten halben Stunde (Kopias eigene Zeitangabe wird nicht gebraucht); in den ersten Minuten eines Ordners stehen sie noch nicht da. Die Restzeit **dieses Ordners** ist die belastbare Zahl. Unter *Ganzer Lauf* steht, wenn die Gesamtmenge bekannt ist, zusätzlich eine **grobe Restzeit** des ganzen Laufs: der Rest dieses Ordners plus die noch offenen Ordner im gleichen Tempo. Unveränderte Daten gehen schneller, der Lauf endet deshalb oft früher.

Die Seite fragt während eines Laufs alle 5 Sekunden nach. Meldet Kopia länger als fünf Minuten nichts, weist ein Hinweis darauf hin; bei einer sehr großen Datei ist das normal.

| Zustand | Bedeutung |
|---|---|
| **läuft** | Ein Lauf arbeitet gerade. |
| **wartet** | Kein Lauf, der letzte war in Ordnung. Der nächste Termin steht darunter. |
| **pausiert** | Ein Administrator hat den Auftrag angehalten. Es läuft nichts und der Zeitplan ist aus, bis er fortgesetzt wird. |
| **fehlgeschlagen** | Der letzte Lauf ist mit einem Fehler zu Ende gegangen. Der Hinweis nennt das Protokoll. Der nächste Lauf macht dort weiter, wo der Fehler auftrat. |
| **nie gelaufen** | Es gibt noch keinen erfolgreichen Lauf. |

!!! note "Erste Vollsicherung"
    Der erste Lauf überträgt alles und kann bei einer DSL-Leitung Tage dauern. Er ist als *Erste Vollsicherung* gekennzeichnet. Erst danach gilt die Sicherung außer Haus als vorhanden; bis dahin weist das Portal darauf hin.

### Sicherung pausieren und fortsetzen

Mit **Pausieren** hältst du einen Auftrag an, zum Beispiel wenn die Leitung für etwas anderes gebraucht wird. Vorher fragt die Seite nach: Der laufende Lauf wird abgebrochen und der Zeitplan ausgesetzt. Beim **Fortsetzen** macht Kopia am letzten gesicherten Stand weiter; schon Übertragenes wird nicht noch einmal gesendet, nur kleine Teile des Ordners, der gerade lief, werden noch einmal durchgesehen.

Solange der Auftrag pausiert ist, steht oben deutlich *Pausiert seit …*, dazu der Stand, bei dem er angehalten wurde. Nach 24 Stunden färbt sich der Hinweis gelb, und nasmelder meldet die Pause als Warnung, damit sie nicht vergessen wird. Pausieren und Fortsetzen dürfen nur Administratoren; beides steht im Änderungsprotokoll.

### Verlauf der letzten 30 Tage

Zahlen für **Gestern**, **Vorgestern** und die **letzten 30 Tage** (neu hinzugekommene und tatsächlich übertragene Daten) und ein Säulendiagramm je Tag. Ein rotes Dreieck markiert Tage mit einem fehlgeschlagenen Lauf. Mit der Maus über eine Säule fahren oder das Diagramm mit der Tabulatortaste anwählen und mit den Pfeiltasten durch die Tage gehen. Darunter listet **Läufe** jeden einzelnen Lauf mit Beginn, Dauer und Ergebnis.

Die Daten stammen vom Verlaufsdienst *ananas-chronik*. Fehlt er, sagt die Seite das und zeigt nur den Empfang unten.

## Wer sichert wohin (ohne Verlaufsdienst)

Ohne den Verlaufsdienst zeigt die Seite die beiden Orte, diese NAS und die Gegenstelle, mit einer Linie je Richtung:

- **grün:** Diese Richtung läuft. Darunter steht, wann zuletzt etwas geschrieben wurde.
- **bernstein, gestrichelt:** Diese Richtung fehlt noch.

## Eingehende Sicherungen: Empfang für einen anderen Standort

Ein anderer Standort schreibt seine verschlüsselte Kopia-Sicherung per SFTP in einen eigenen Ordner dieser NAS. Für jeden Empfang zeigt die Seite:

| Feld | Bedeutung |
|---|---|
| Belegt | Platz, den die Sicherung auf dem Laufwerk braucht, und die Zahl der Dateien. Gemessen wird stündlich im Hintergrund. |
| Zuletzt geschrieben | Wann Kopia zuletzt etwas geändert hat. |
| Letzte Anmeldung | Wann sich die Gegenstelle zuletzt per SSH-Schlüssel angemeldet hat, mit Adresse. |
| Konto | Das Konto der Gegenstelle und wie viele Schlüssel hinterlegt sind. |
| Schutz-Snapshots | Stündliche Snapshots des Empfangsordners. Selbst wenn jemand die Gegenstelle übernimmt und dort alles löscht, bleiben hier die alten Stände. |

*Verbunden, aber nichts geschrieben* heißt: Die Gegenstelle meldet sich an, ihre Sicherung läuft aber nicht durch. Dann dort nachsehen.

## 3-2-1, ehrlich gezählt

Drei Kopien auf zwei Arten von Datenträgern, eine davon außer Haus. Snapshots liegen auf demselben Laufwerk wie die Daten und zählen deshalb nicht als Kopie.

## Cloud-Sicherung (zweites Ziel)

Für die Kopie außer Haus gibt es neben der zweiten NAS einen Cloud-Speicher als zweites Ziel. Der Block *Cloud-Sicherung* auf dieser Seite ist nur für Administratoren sichtbar und **ausgeschaltet**, bis er in der Konfiguration eingeschaltet wird (siehe Administrationshandbuch, „Cloud-Sicherung“).

Der Assistent hat drei Schritte:

1. **Verbindung:** Anbieter wählen (S3-kompatibel, Backblaze B2, Wasabi, MinIO, SFTP oder ein rclone-Remote), Bucket und Zugangsschlüssel eintragen und *Verbindung testen*. Der Test sagt, ob der Bucket erreichbar und leer ist, ob dort schon ein Repository liegt oder was schiefgeht (Schlüssel abgelehnt, Bucket fehlt, Netz). Die Schlüssel werden nur an eine Datei weitergegeben, die nur root lesen kann, und nie wieder angezeigt.
2. **Was und wann:** die Ordner wählen, die wirklich wichtig sind (Dokumente, Fotos, App-Daten), nicht unbedingt alles. *Größen anzeigen* zeigt, wie viel Daten das sind; **einen Preis nennt das Portal nicht**, bitte beim Anbieter nachsehen. Vorgabe: wöchentlich sonntags um 03:00 Uhr, Upload höchstens 20 Mbit/s, damit Ihre Leitung frei bleibt.
3. **Prüfen und anlegen:** Alles wird auf dem NAS verschlüsselt, bevor es hochgeladen wird; der Anbieter kann nichts lesen.

!!! warning "Das Repository-Passwort"
    Beim Anlegen erscheint **einmal** ein Passwort. **Geht es verloren, sind die Daten in der Cloud verloren.** Sofort in den Passwortmanager kopieren.

Der Lauf erscheint danach oben bei den anderen Aufträgen (Fortschritt, Verlauf, Pause) als Auftrag `cloud`; *Jetzt sichern* startet ihn sofort. Die wöchentliche Wiederherstellungsprobe prüft ihn mit, holt aber nur kleine Dateien zurück, damit keine Abrufgebühren anfallen.

## Etwas zurückholen

- **Aus der Zeitreise:** einzelne Dateien und Ordner, am schnellsten. Siehe [Zeitreise](snapshots.md).
- **Von der Gegenstelle:** wenn das Laufwerk ausfällt, mit Kopia aus dem Repository an der Gegenstelle. Möglich, sobald der erste vollständige Lauf durch ist.

## Die Wiederherstellungsprobe

Eine Sicherung ist erst etwas wert, wenn sich daraus zurückholen lässt. Deshalb holt die NAS **jede Woche** je Auftrag drei zufällige Dateien aus dem letzten Stand wirklich zurück und vergleicht sie mit den Originalen. Das Ergebnis meldet die NAS (siehe [Meldungen](meldungen.md)):

- Klappt es, steht nur eine Info da, höchstens einmal pro Woche.
- Schlägt es fehl oder liegt seit 14 Tagen keine gelungene Probe vor, meldet die NAS **kritisch**, auch nachts.

Sichtbar ist die Probe in den Meldungen. Der Administrator startet sie bei Bedarf von Hand (`sudo ananas-restore-test`). Dateien über 64 MB zieht die Probe nicht.

## Sicherung der Apps: Datenbank-Dumps

Läuft eine Datenbank während der Sicherung, kann ihr Stand halb geschrieben sein. Deshalb schreibt die NAS **vor jedem Lauf** für jede Katalog-App, die es braucht, eine Kopie der Datenbank in den Ordner `.ananas-dump` der App und lässt Caches und Vorschaubilder aus. Was jede App bekommt, zeigt ihre Karte im [Katalog](katalog.md) unter *Sicherung*. Ein fehlgeschlagener Dump verhindert die Sicherung nicht; die NAS meldet ihn als kritisch und lässt den älteren Dump liegen. Zurückholen musst du die Datenbank von Hand: Dump aus dem Stand holen, App stoppen und einspielen (Anleitung im Admin-Handbuch).

## Konfigurationen sichern

Bevor das Portal eine Einstellungsdatei ändert (Freigaben, Netzwerk, Anmeldedienst, Gateway), legt es eine Kopie der alten Fassung ab. Lehnt der Dienst die neue Fassung ab, kehrt das Portal von selbst zur alten zurück.

## Wenn etwas nicht klappt

- **Die Sicherung läuft nicht, steht aber nicht auf pausiert:** Der letzte Lauf ist fehlgeschlagen oder die Gegenstelle ist nicht erreichbar. Der Hinweis nennt das Protokoll; der nächste Lauf macht dort weiter.
- **Die Meldung „Wiederherstellungsprobe fehlgeschlagen“:** Ziel nicht erreichbar, Passwort falsch oder eine Datei weicht ab. Der Administrator prüft zuerst den Tunnel und den Platz (`journalctl -u ananas-restore-test`).
- **Die Sicherung ist pausiert und keiner weiß, warum:** *Fortsetzen* drücken. Nach 24 Stunden Pause meldet die NAS eine Warnung.
- **Es steht nur *Geschätzt*, die Restzeit fehlt:** In den ersten Minuten eines Ordners gibt es noch kein belastbares Tempo.

## Konfigurationssicherung

Auf jedem Gerät sichert `ananas-config-backup` täglich um 00:50 Uhr alle Einstellungen (Portal, Samba, nginx, WireGuard, Compose-Dateien ohne Daten, VM-Definitionen, Paketliste) verschlüsselt nach `/var/backups/ananas-config` und behält die letzten 8 Stände. Die Passphrase liegt nur auf dem Gerät (`/root/ananas-config-backup.pass`) und sollte zusätzlich getrennt vom Gerät aufbewahrt werden. `ananas-config-restore --plan <Datei>` zeigt, was zurückgespielt würde.
