# Update-Verlauf

![Update-Verlauf](../bilder/de/dark/update-history.webp)

Der Update-Verlauf zeigt, was auf der NAS wann eingespielt wurde und wie alt die Version dabei schon war. Aufgeführt sind Pakete des Betriebssystems und, wenn der App-Aktualisierer läuft, Apps.

## Die Liste

| Spalte | Bedeutung |
|---|---|
| Wann | Zeitpunkt der Änderung. |
| Was | Name, Art (Paket oder App), ob aktualisiert, installiert oder entfernt wurde und ob etwas schiefging. *Zurückgenommen* heißt: Die neue App-Version lief nicht richtig und die alte wurde wiederhergestellt. *Nur gemeldet* heißt: Es gab eine neue Version, sie wurde aber nicht eingespielt. |
| Version | Von welcher Version auf welche. |
| Veröffentlicht | Datum der Version: der Eintrag im Changelog des Pakets, bei Apps das Erstellungsdatum des Images. |
| Verzug | Eingespielt minus veröffentlicht. So siehst du, wie schnell Updates ankommen. |
| Automatisch | Ob das Update von selbst kam (unattended-upgrades, App-Aktualisierer) oder von Hand. |

## Auswerten

- Oben stehen die **Zahl der Änderungen**, der **übliche Verzug** (Median) und der **größte Verzug**.
- Zwei Diagramme zeigen **Änderungen je Monat** und den **üblichen Verzug je Monat**. Mit der Maus oder den Pfeiltasten lassen sich die Werte lesen.
- **Zeitraum, Art, Eingespielt** und die **Namenssuche** grenzen die Liste ein. Die Zahlen und Diagramme folgen dem Filter. Am Ende zeigt *Mehr zeigen* weitere Zeilen.

Die Daten stammen vom Verlaufsdienst *ananas-chronik*. Er liest beim ersten Start die vorhandenen apt-Protokolle nach, deshalb reicht der Verlauf weiter zurück als seine Installation. Ohne den Dienst gibt es keinen Update-Verlauf; die Seite sagt das.
