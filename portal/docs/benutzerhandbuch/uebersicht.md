# Übersicht

![Übersicht](../bilder/de/dark/dashboard.webp)

Die Übersicht sagt in einem Satz, wie es der NAS geht, und zeigt, was sie in den letzten 24 Stunden getan hat.

## Der Zustand in einem Satz

Ganz oben steht die Gerätezeichnung mit ihren Leuchten, wie am echten Gerät: Status, LAN, Disk 1 und Disk 2. Daneben steht der Zustand, zum Beispiel *Alles läuft.* oder *Läuft, mit einem Hinweis.*, und ein Satz dazu: welche Apps antworten, wie alt der letzte Snapshot ist, wie warm die Laufwerke sind.

Darunter stehen laufende Vorgänge (blaue Leuchte) und Hinweise, die etwas von dir brauchen, jeweils mit einem Knopf, der direkt dorthin führt.

## Die Farben

Überall im Portal gilt dieselbe Sprache wie bei den Leuchten am Gerät:

| Leuchte | Bedeutung |
|---|---|
| grün | läuft, alles in Ordnung |
| bernstein | braucht deine Aufmerksamkeit |
| rot | Störung, etwas geht nicht |
| blau | ein Vorgang läuft, oder etwas, das du drücken kannst |
| hohl | aus, leer oder noch nicht eingerichtet |

Auch die Leiste links zeigt für jeden Bereich eine Leuchte. Eine Zahl daneben nennt offene Hinweise.

## Erste Schritte

Auf einer neuen NAS zeigt die Übersicht die Karte **Erste Schritte**: Dinge, die einmal erledigt sein sollten, zum Beispiel *Zwei-Faktor-Anmeldung einrichten*, *Benachrichtigungen einrichten*, *Immich einrichten*, *Dockge-Konto anlegen* bzw. *Arcane nur über das Portal*, *TLS-Zertifikat* oder *Home-Assistant-Sicherung*. Oben steht der Stand, etwa *3 von 8 erledigt*, mit einer Leuchte je Punkt.

- Jeder offene Punkt hat einen Satz, das Ergebnis der Prüfung und einen Knopf, der genau dorthin führt. Apps wie Immich oder Dockge öffnen sich in einem neuen Tab.
- Die NAS prüft selbst, ob ein Punkt erledigt ist, und hakt ihn ab. Lässt sich etwas nicht prüfen, steht das dabei (hohle Leuchte). Punkte für Apps, die gar nicht installiert sind, erscheinen nicht. Ein Zertifikat, das certbot automatisch erneuert, gilt als erledigt, solange es gültig ist.
- Was schon als Hinweis über der Karte steht, wiederholt die Karte nicht.
- **Ausblenden** entfernt einen Punkt, **Alle ausblenden** die ganze Karte. Das gilt für dein Konto auf allen Geräten. Zurück holst du alles mit `Strg` + `K` und *Erste Schritte wieder zeigen*.

Sind alle Punkte erledigt oder ausgeblendet, verschwindet die Karte.

## Gerät jetzt

Das schmale Band zeigt Prozessor, Arbeitsspeicher, Netz, Laufwerkstemperatur und Lüfter mit dem Verlauf der letzten 24 Stunden. Ein Klick führt zum [Leistungsverlauf](verlauf.md) oder zur [Hardware](hardware.md).

## Die letzten 24 Stunden

Die Spur zeigt auf einer Zeitachse bis *jetzt*:

- **System:** Neustarts, Updates, Änderungen im Portal.
- **Vorgänge:** lange Arbeiten wie Zurückspielen oder Prüfungen, blau solange sie laufen.
- **Snapshots:** jeder stündliche Stand ein Strich.
- **Warnungen**, falls es welche gab.
- **Netz:** wie viel übertragen wurde.

Darunter stehen die wichtigsten Ereignisse in Worten. Fährt man mit der Maus über eine Marke, steht dort, was passiert ist.

Paket-Updates nennen die Pakete mit alter und neuer Version, bei mehr als drei Paketen die Zahlen und die ersten Namen. Ein Klick klappt das Update auf: alle Pakete mit Version vorher und nachher, wer es angestoßen hat und wie lange es lief. **Änderungen** zeigt je Paket die Changelog-Einträge genau dieses Updates (lokal von der NAS gelesen), mit Links zu CVEs, Debian-Bugs, tracker.debian.org und dem Sicherheitstracker. Der [Update-Verlauf](update-verlauf.md) zeigt alle Updates.

## Bereiche und Apps

Die Bereiche fassen jede Ecke des Portals in einer Zeile zusammen. Rechts stehen die Apps als Kacheln; ein Klick öffnet die App in einem neuen Tab.

!!! tip "Beim ersten Öffnen"
    Einmal pro Sitzung schaltet sich die Gerätezeichnung ein wie beim Starten der NAS. Wer im Betriebssystem *Bewegung reduzieren* gewählt hat, sieht gleich den fertigen Zustand.
