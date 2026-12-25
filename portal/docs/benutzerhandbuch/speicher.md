# Speicher

![Speicher](../bilder/de/dark/storage.webp)

Die Seite zeigt die Laufwerke mit ihren SMART-Werten und alle eingehängten Dateisysteme.

## Laufwerke

Jedes Laufwerk erscheint mit Schacht, Gerätename (`/dev/sda`), Modell und Art (SSD oder Festplatte).

| Wert | Bedeutung |
|---|---|
| SMART in Ordnung | Die Selbstdiagnose des Laufwerks meldet keine Fehler. |
| SMART fehlgeschlagen | Das Laufwerk erwartet seinen Ausfall. Sofort sichern und tauschen. |
| Ruhezustand – nicht geweckt | Die Festplatte schläft. Das Portal weckt sie nicht nur für eine Anzeige. |
| Betriebsstunden | Wie lange das Laufwerk insgesamt gelaufen ist. |
| Defekte Sektoren | Umgelagerte, schwebende und nicht korrigierbare Sektoren zusammen. Sollte 0 sein. Steigt der Wert, Laufwerk tauschen. |
| Abnutzung | Nur bei SSDs: verbrauchter Anteil der Schreibmenge, für die der Hersteller garantiert. Ab 80 % warnt das Portal. |

Die SMART-Werte werden höchstens alle 10 Minuten neu gelesen.

### Selbsttest

**Kurztest** (etwa 2 Minuten) und **Langtest** (mehrere Stunden, liest jeden Sektor) starten den eingebauten Selbsttest des Laufwerks. Es bleibt währenddessen nutzbar. Fortschritt und Ergebnis des letzten Tests stehen bei *Selbsttest*. Schlafende Festplatten werden dafür nicht geweckt.

## Dateisysteme

Für jedes Dateisystem: Einhängepunkt, Typ, Gerät und Belegung. Der Balken wird ab 85 % gelb und ab 95 % rot.

Bei **Btrfs** steht zusätzlich, wie oft Daten und Metadaten gespeichert werden (×1 = einfach, ×2 = doppelt) und wie viel Platz noch keinem Bereich zugeteilt ist.

### Prüfung (Scrub)

**Prüfung starten** lässt Btrfs alle Daten lesen und mit ihren Prüfsummen vergleichen. So fallen schleichende Lesefehler auf, bevor man die Daten braucht. Die Prüfung läuft im Kernel weiter, auch wenn du die Seite schließt; der Fortschritt aktualisiert sich alle paar Sekunden. Empfehlung: einmal im Monat. *no errors found* ist das gewünschte Ergebnis.

### SSD trimmen

**SSD trimmen** (`fstrim`) teilt der SSD mit, welche Blöcke frei sind. Das passiert ohnehin wöchentlich automatisch (siehe [Aufgaben](aufgaben.md)).

!!! note "Nur Anzeige"
    Laufwerke einbinden, RAID und Verschlüsselung richtest du derzeit auf der Konsole ein. Die Samba-Freigaben stehen auf der Seite [Freigaben](freigaben.md), ältere Stände auf der Seite [Snapshots](snapshots.md).

## Quoten je Freigabe

Eine Quote begrenzt, wie viel Platz eine Freigabe belegen darf. Sie ist ab Werk aus und funktioniert nur für Freigaben, die ein eigenes Btrfs-Unterlaufwerk (Subvolume) sind. Die Tabelle **Quoten je Freigabe** steht unter den Dateisystemen.

1. **Quoten einschalten …** wählen (einmalig je Dateisystem). Btrfs zählt danach die Belegung je Freigabe und liest dazu das ganze Dateisystem neu ein. Das belastet die Platten bei großen Volumes Minuten bis Stunden. Solange der *Rescan* läuft, sind die Zahlen unvollständig.
2. Bei einer Freigabe **Limit setzen …** wählen und die Größe eintragen, zum Beispiel `500 GB` oder `1,5 TB` (mindestens 1 GB). Optional **Warnen ab (%)** (Vorgabe 90).
3. Die Tabelle zeigt **Belegt**, **Limit**, **Anteil am Limit** und den Zustand *in Ordnung*, *fast voll* oder *voll*. **Limit ändern …** und **Limit entfernen** gehören auch dazu.

Ist das Limit erreicht, schlagen Schreibvorgänge mit „Disk quota exceeded“ fehl. Ein Limit unter der aktuellen Belegung macht den Ordner sofort voll; das Portal warnt davor.

Quoten **je Benutzer** gibt es nicht: Btrfs zählt je Freigabe, nicht je Dateibesitzer. Nur ein Home-Ordner, der ein eigenes Subvolume ist, bekommt ein Limit.

## Wenn etwas nicht klappt

- **„Nicht auf Btrfs“:** Quoten gibt es nur auf Btrfs (nicht auf der DS213j).
- **„Freigabe ist kein Subvolume“:** Ein gewöhnlicher Ordner lässt sich nicht begrenzen. Das Portal wandelt nie selbst um, weil dabei Daten kopiert würden.
- **Die Zahlen fehlen:** Der Rescan läuft noch, oder die Quoten sind noch nicht eingeschaltet.
- **Das Limit lässt sich nicht setzen:** Die Eingabe muss eine Zahl mit GB oder TB sein.
