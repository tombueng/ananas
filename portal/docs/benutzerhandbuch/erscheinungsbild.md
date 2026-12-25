# Erscheinungsbild

![Erscheinungsbild](../bilder/de/dark/appearance.webp)

Hier wählst du die Farben des Portals, das Muster auf dem Desktop und ob du mit Desktop oder in der klassischen Ansicht arbeitest. Du erreichst die Seite über das Konto-Menü, per Rechtsklick auf den Desktop oder über die Suche (`Strg` + `K`, *Erscheinungsbild*).

## Themes

Zur Wahl stehen 20 Themes, zehn dunkle und zehn helle. Jede Karte zeigt einen kleinen Desktop in den Farben des Themes; ein Klick schaltet sofort um.

| Dunkel | Hell |
|---|---|
| AnaNAS Night | AnaNAS Day |
| Graphite | Aluminium |
| Midnight | Fjord |
| Forest | Meadow |
| Ember | Sandstone |
| Plum | Lavender |
| Ocean | Arctic |
| Espresso | Paper |
| High contrast dark | High contrast light |
| Dusk | Rosé |

**AnaNAS Day** und **AnaNAS Night** sind die Grundfarben des Portals (Gold, Blau, Anthrazit). Die beiden **High contrast**-Themes verwenden nur Schwarz, Weiß und eine kräftige Akzentfarbe, für schlechtes Licht oder schwache Augen.

## Wie das System

**Wie das System** nimmt tagsüber AnaNAS Day und AnaNAS Night, sobald dein Rechner oder Handy auf Dunkelmodus steht. Schaltet das Betriebssystem um, folgt das Portal sofort, ohne neu zu laden. Das ist die Vorgabe.

## Kontrast

Jedes Theme ist auf Lesbarkeit geprüft (WCAG AA): Text hat mindestens das Kontrastverhältnis 4,5 : 1 zu seinem Hintergrund, Rahmen von Eingabefeldern und die Markierung des Tastaturfokus mindestens 3 : 1. Die Prüfung läuft vor jedem Bau des Portals; ein Theme, das sie nicht besteht, kommt gar nicht erst ins Portal. Leuchten und Zustände sind nie nur an der Farbe zu erkennen, sondern stehen immer auch als Text da.

## Ananas-Muster

**Ananas-Muster auf dem Desktop** legt ein feines Rautengitter wie eine Ananasschale über den Hintergrund, links oben am deutlichsten. Ausgeschaltet bleibt ein ruhiger Farbverlauf.

## Ansicht

- **Desktop mit Fenstern:** Taskleiste, Fenster und Widgets (siehe [Desktop](desktop.md)). Gilt nur auf Bildschirmen ab 1024 Pixel Breite mit Maus.
- **Klassisch (eine Seite nach der anderen):** die Leiste links, eine Seite zur Zeit.

## Wo die Wahl gilt

Theme, Muster und Ansicht gehören zu deinem Konto und liegen mit der Anordnung deines Desktops auf der NAS. An einem anderen Rechner sieht das Portal nach der Anmeldung deshalb genauso aus. Andere Benutzer behalten ihre eigene Wahl.

### Auch in Immich, Arcane und dem Dateimanager

Hat der Admin den AnaNAS-Stil für Drittanbieter-Apps eingerichtet, übernehmen **Immich**, **Arcane** und der **Dateimanager** die Farben des gewählten Themes. Das Portal hinterlegt das Theme dafür im Browser, und die NAS gibt diesen Apps ein passendes Stylesheet mit.

- Geändert werden nur Farben. Aufbau, Logos und Lizenzhinweise der Apps bleiben, wie sie sind.
- Ob hell oder dunkel, bestimmt weiter die App selbst mit ihrer eigenen Einstellung. Das gewählte Theme färbt die passende Variante; für die andere nimmt die App AnaNAS Day bzw. AnaNAS Night.
- Das klappt nur, wenn du die App unter demselben Namen aufrufst wie das Portal, zum Beispiel beide unter `nas1` und nicht einmal mit der IP-Adresse.
- Nach einem Theme-Wechsel zeigt eine schon offene App die neuen Farben, sobald du sie neu lädst.

Andere Apps (Paperless, Home Assistant, Cockpit …) behalten ihre eigenen Farben.
