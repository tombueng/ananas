# Dateimanager

![Dateimanager](../bilder/de/dark/files.webp)

Der Dateimanager zeigt deine Freigaben direkt im Portal: Ordner durchsuchen, Dateien ansehen, hochladen, herunterladen, kopieren, verschieben, umbenennen und löschen. Du siehst nur, was du mit deinen eigenen Rechten auf der NAS auch sonst sehen dürftest. Ein zweites Passwort gibt es nicht. Administratoren sehen zusätzlich unter **Orte** die eingehängten Datenträger.

## Eine Datei ansehen

1. Unter **Dateien** eine Freigabe öffnen und durch die Ordner gehen.
2. Doppelklick (oder `Enter`) auf eine Datei öffnet den **Betrachter**.
3. Im Betrachter blätterst du mit den Pfeiltasten `←` und `→` (auf dem Handy: wischen) zur vorigen und nächsten Datei; `Pos1` und `Ende` springen zur ersten und letzten. Bei Bildern wechselt `Leertaste` oder `F` zwischen *An Fenster anpassen* und *In Originalgröße zeigen*.
4. `Esc` schließt den Betrachter.

Der Betrachter zeigt Bilder, Videos, Audio, PDF und Text (die ersten Zeilen einer großen Datei; sie werden nie ausgeführt). Alles andere lässt sich über **Herunterladen** oder **In neuem Tab öffnen** holen. In der Kachelansicht zeigt die Liste Vorschaubilder; auf Rechnern mit viel Arbeitsspeicher auch für große Fotos.

## Hochladen, kopieren, verschieben

- **Hochladen:** Dateien oder Ordner aus dem Dateimanager Ihres Rechners ins Fenster ziehen (*Loslassen, um hierher hochzuladen*) oder **Hochladen** wählen. Der Fortschritt steht im Fach *Hochladen*; einzelne Übertragungen lassen sich abbrechen. Gibt es eine Datei schon, fragt das Portal: ersetzen, beide behalten oder überspringen.
- **Kopieren, Ausschneiden, Einfügen:** wie im Datei-Explorer deines Rechners, auch mit `Strg` + `C`, `X`, `V`. **Verschieben nach …** und **Kopieren nach …** öffnen eine Zielwahl.
- **Herunterladen:** Dateien einzeln oder mehrere zusammen *Als ZIP*.
- **Suchen:** Das Feld filtert den aktuellen Ordner; **In Unterordnern suchen** durchsucht alles darunter (höchstens 15 Sekunden).

## Löschen und zurückholen

**Löschen** verschiebt in den Papierkorb der Freigabe (Ordner `#recycle`), wenn sie einen hat. Dort lässt sich etwas durch Herausverschieben zurückholen; im Papierkorb selbst löscht **Endgültig löschen** für immer. Freigaben ohne Papierkorb löschen sofort und endgültig, darauf weist das Portal hin. Frühere Stände zeigt **Ältere Stände**, siehe [Zeitreise](snapshots.md).

## Am Rechner

Unter Windows erreichst du dieselben Ordner im Explorer unter `\\nas1`, unter macOS im Finder mit *Gehe zu → Mit Server verbinden* und `smb://nas1`.

## Wenn etwas nicht klappt

- **„Keine Berechtigung“:** Deine Rechte auf der NAS reichen für diesen Ordner nicht. Bitte den Administrator um Rechte unter [Freigaben](freigaben.md).
- **Keine Vorschau:** Für diese Dateiart gibt es keinen Betrachter. Lade die Datei herunter.
- **Die Suche hört auf:** Es sind zu viele Dateien oder die 15 Sekunden sind um. Suche in einem tieferen Ordner oder mit einem genaueren Namen.
- **„Existiert schon“ oder „Gerade beschäftigt“:** Nimm einen anderen Namen oder versuche es gleich noch einmal.
