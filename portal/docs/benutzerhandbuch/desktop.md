# Desktop

Auf einem großen Bildschirm mit Maus zeigt das Portal einen Desktop: Jede App öffnet sich in einem eigenen Fenster, mehrere Fenster stehen nebeneinander. Oben steht die Taskleiste, auf dem Hintergrund liegen Symbole und Widgets.

Den Desktop gibt es ab einer Fensterbreite von 1024 Pixeln und mit Maus oder Touchpad. Auf dem Handy und in schmalen Browserfenstern zeigt das Portal die gewohnten Seiten nacheinander (siehe [Klassische Ansicht](#klassische-ansicht)).

## Taskleiste

Von links nach rechts:

| Element | Wirkung |
|---|---|
| **Start** (Ananas und Gerätename) | Öffnet das Start-Menü mit allen Apps. |
| App-Knöpfe | Angeheftete Apps und alle offenen Fenster, ein Knopf je App. Ein Klick holt das Fenster nach vorn, ein zweiter Klick minimiert es. Ein kurzer Strich unter dem Knopf zeigt ein offenes Fenster, ein langer blauer das vorderste. |
| Lupe | Suche nach Seiten, Apps und Befehlen, wie `Strg` + `K`. |
| Blaue Leuchte mit Zahl | Hintergrundaufgaben, die gerade laufen. Erscheint nur dann. |
| Glocke | Öffnet die [Mitteilungen](#mitteilungen). Die Zahl nennt Warnungen und Probleme, rot, sobald ein Problem dabei ist. |
| Uhr | Uhrzeit und Datum. |
| Kreis mit Anfangsbuchstaben | Konto-Menü: *Mein Konto*, *Erscheinungsbild*, Sprache, *Klassische Ansicht*, *Hilfe*, *Abmelden*. |

Ein Rechtsklick auf einen App-Knopf bietet *An die Taskleiste heften* bzw. *Von der Taskleiste lösen*, *Auf den Desktop legen* und bei offenen Fenstern *Schließen*.

## Start-Menü

**Start** oder `Alt` + `Umschalt` + `Leertaste` öffnet das Start-Menü. Es hat zwei Gruppen:

- **System:** die Apps des Portals, zum Beispiel Übersicht, Dateien, Container, Task-Manager, Einstellungen, Anmeldedienst, Assistenten.
- **Apps:** die App-Kacheln aus der Konfiguration (Immich, Paperless, Cockpit …), jeweils mit einer Leuchte, ob die App antwortet.

Das Suchfeld hat sofort den Fokus; `Enter` startet den ersten Treffer. Ein Rechtsklick (oder die Kontextmenü-Taste) auf eine App bietet *Öffnen*, *An die Taskleiste heften*, *Auf den Desktop legen* und bei Apps aus der Konfiguration *In neuem Tab öffnen* oder *Im Fenster öffnen*. Im Menü wählen die Pfeiltasten, `Enter` führt aus, `Esc` schließt.

## Fenster

Jede App hat höchstens ein Fenster. Öffnest du sie noch einmal, kommt ihr Fenster nach vorn. Ein Link im Portal öffnet das Fenster der App, zu der die Seite gehört, zum Beispiel öffnet *Speicher* das Fenster **Einstellungen**.

- **Einstellungen** fasst Speicher, Netzwerk, Updates und Energie, Hardware und Lüfter, Aufgaben und Benachrichtigungen in einem Fenster zusammen; die Bereiche stehen links.
- **Assistenten** enthält auch Zertifikate, Portfreigaben, Sicherungspartner und Handy-VPN (siehe [Assistenten](assistenten.md)).

Die Leuchte in der Titelleiste zeigt den Zustand des Bereichs, zu dem die App gehört.

| Was | So geht es |
|---|---|
| Verschieben | An der Titelleiste ziehen. |
| Größe ändern | An einem Rand oder einer Ecke ziehen. |
| Minimieren | Knopf mit dem Strich, oder den App-Knopf in der Taskleiste anklicken, während das Fenster vorn ist. |
| Maximieren und wiederherstellen | Knopf mit dem Rahmen, Doppelklick auf die Titelleiste oder das Fenster an den oberen Rand ziehen. |
| Einrasten | Das Fenster an den linken oder rechten Bildschirmrand ziehen: Es füllt dann diese Hälfte. Eine Fläche zeigt vorher, wo es landet. |
| Lösen | Ein maximiertes oder eingerastetes Fenster an der Titelleiste wegziehen: Es bekommt seine vorige Größe zurück. |
| Schließen | Knopf mit dem ×. |

Wird das Browserfenster kleiner, rücken die Fenster so zurecht, dass ihre Titelleiste erreichbar bleibt.

### Tastenkürzel

| Taste | Wirkung |
|---|---|
| `Alt` + `Umschalt` + `↑` | Vorderstes Fenster maximieren |
| `Alt` + `Umschalt` + `↓` | Maximiertes oder eingerastetes Fenster wiederherstellen, sonst minimieren |
| `Alt` + `Umschalt` + `←` / `→` | Vorderstes Fenster links bzw. rechts einrasten; noch einmal löst es wieder |
| `Alt` + `Umschalt` + `W` | Vorderstes Fenster schließen |
| `Alt` + `Umschalt` + `D` | Desktop zeigen: alle Fenster minimieren |
| `Alt` + `Umschalt` + `Leertaste` | Start-Menü öffnen und schließen |
| `Strg` + `K` (Mac: `⌘` + `K`) | Suche: Seiten, Apps und Befehle |
| `?` | Hilfe zum vordersten Fenster |
| `Esc` | Kontextmenü, Widget-Auswahl, Start-Menü oder Mitteilungen schließen |

Die übrigen Kürzel stehen unter [Tastatur und Bedienung](tastatur.md).

### Apps aus der Konfiguration

Apps wie Immich oder Cockpit laufen unter einer eigenen Adresse. Normalerweise öffnen sie sich in einem neuen Tab. Hat der Admin eine App fürs Einbetten freigegeben, öffnet sie sich in einem Fenster auf dem Desktop; der Pfeil-Knopf in der Titelleiste öffnet sie zusätzlich in einem neuen Tab. Welche Apps das können, steht unter [Apps im Fenster](apps.md#apps-im-fenster).

## Desktop-Symbole und Anheften

Auf dem Desktop liegen nur die Apps, die du dort haben willst; alle übrigen findest du im Start-Menü. Anfangs sind das Übersicht, Dateien, Freigaben, Zeitreise, Container, Sicherung, Einstellungen und Erscheinungsbild. In der Taskleiste angeheftet sind zunächst Dateien, Container, Task-Manager und Einstellungen.

- **Hinzufügen:** im Start-Menü oder in der Taskleiste per Rechtsklick *Auf den Desktop legen* bzw. *An die Taskleiste heften*.
- **Entfernen:** Rechtsklick auf das Symbol und *Vom Desktop nehmen*, in der Taskleiste *Von der Taskleiste lösen*. Die App selbst bleibt dabei unberührt.
- Die Symbole ordnen sich spaltenweise von links oben an.
- Braucht ein Bereich Aufmerksamkeit, trägt sein Symbol eine bernsteinfarbene oder rote Leuchte. Bei Apps aus der Konfiguration zeigt die Leuchte, dass die App nicht antwortet.

## Widgets

Widgets zeigen ständig, wie es dem Gerät geht. Ein Rechtsklick auf eine freie Stelle des Desktops und **Widget hinzufügen** öffnet die Auswahl:

| Widget | Zeigt |
|---|---|
| Uhr | Uhrzeit, Datum, Gerätename und Laufzeit seit dem Start |
| Prozessor und Speicher | Auslastung in Prozent mit Verlauf |
| Temperaturen und Lüfter | Prozessor- und Laufwerkstemperaturen, Drehzahl des Lüfters |
| Speicherplatz | Belegung und freien Platz der drei größten Dateisysteme, bernstein ab 85 % |
| Hinweise | die ersten vier offenen Meldungen mit Leuchte |
| Dienste | *Alle Dienste laufen.* oder die ausgefallenen Dienste mit Namen |
| Container | laufende und gestoppte Container |
| Netzwerkverkehr | Empfangen und Senden mit Verlauf |
| Sicherung | Empfang je Gegenstelle mit letzter Änderung, und ob das Senden eingerichtet ist |

Beim ersten Start liegen Uhr, Prozessor und Speicher, Speicherplatz und Hinweise rechts auf dem Desktop.

- **Verschieben:** an einer beliebigen Stelle des Widgets ziehen. Es rastet in einem 8-Pixel-Raster ein. Mit der Tastatur: das Widget mit `Tab` auswählen, dann mit den Pfeiltasten um 8 Pixel verschieben, mit `Umschalt` um 64 Pixel.
- Widgets in derselben Spalte überlappen sich nicht: Wird eines höher, rücken die darunter nach unten.
- Der Pfeil `›` oben rechts im Widget öffnet die passende App, zum Beispiel Container.
- Das × entfernt das Widget.

## Mitteilungen

Die Glocke in der Taskleiste klappt rechts eine Seitenleiste auf:

- **Oben** stehen die Meldungen der NAS (von Pulse oder den Prüfungen des Portals) mit Stufe (*Problem*, *Warnung*, *Hinweis*) und Zeit. **Öffnen** führt dorthin, wo du etwas tun kannst.
- **Hintergrundaufgaben** listet die letzten Vorgänge, blau solange sie laufen. Ein Klick zeigt die Ausgabe.
- **Alle Benachrichtigungen** öffnet die Einstellungen zu den Benachrichtigungen (siehe [Meldungen](meldungen.md)).

`Esc` oder ein Klick daneben klappt die Leiste wieder ein.

## Klassische Ansicht

Wer lieber eine Seite nach der anderen sieht, wählt im Konto-Menü **Klassische Ansicht**. Dann steht links die Leiste mit allen Bereichen, wie auf dem Handy. Zurück zum Desktop geht es im Konto-Menü oben rechts mit **Desktop mit Fenstern** oder unter [Erscheinungsbild](erscheinungsbild.md) → *Ansicht*.

## Anordnung je Benutzer

Das Portal merkt sich deinen Desktop für dein Konto auf der NAS: Symbole, angeheftete Apps, Widgets, offene Fenster mit Lage und Größe, dazu Theme, Ananas-Muster und Ansicht. Nach der Anmeldung an einem anderen Rechner sieht der Desktop deshalb genauso aus. Gespeichert wird kurz nach jeder Änderung, ohne dass du etwas drücken musst. Jedes Konto hat seinen eigenen Desktop.

!!! note "Neues Gerät"
    Auf einer frisch eingerichteten NAS öffnet der Desktop von selbst das Fenster [Ersteinrichtung](ersteinrichtung.md), bis sie abgeschlossen oder auf später verschoben ist.
