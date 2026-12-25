# Leistungsverlauf

Der Leistungsverlauf zeigt Prozessor, Arbeitsspeicher, Netz, Laufwerke, Temperaturen, Füllstände und die größten Prozesse über die Zeit. So siehst du, ob die NAS nachts arbeitet, wann sie warm wird, was eine App kostet und wie schnell der Speicher voll wird.

## Bedienen

- Oben den **Zeitraum** wählen: 1 Stunde, 24 Stunden, 7 Tage, 30 Tage oder 1 Jahr.
- Mit der Maus über eine Kurve fahren: Ein Kasten zeigt Uhrzeit, Mittelwert und Spitze an dieser Stelle. Mit der Tabulatortaste lässt sich jede Kurve anwählen; die Pfeiltasten links und rechts lesen die Werte, Pos1 und Ende springen an den Anfang und das Ende.
- Jede Tafel nennt oben rechts den Mittelwert, darunter auch die Spitze.

## Die Tafeln

- **Prozessor** mit Last, **Arbeitsspeicher** mit Auslagerung, **Netz** je Schnittstelle (auch der Sicherungstunnel), **Laufwerk** je Platte mit Lesen und Schreiben.
- **Temperaturen** von Prozessor und Platten. Eine gestrichelte bernsteinfarbene Linie markiert die Warngrenze des Prozessors (75 °C).
- **Füllstand** je Dateisystem: das System und der Datenspeicher. Der Verlauf über ein Jahr zeigt, wie schnell der Platz schwindet.
- **Lüfter** bis 30 Tage.
- **Größte Prozesse:** Dienste und Container, sortiert nach CPU oder Speicher im gewählten Zeitraum. Eine Zeile anwählen zeigt ihren Verlauf darunter.

## Farben

Jede Messgröße hat ihre Farbe, in hellem und dunklem Erscheinungsbild: **Prozessor** blau, **Arbeitsspeicher** bernstein, **Netz** grün, **Laufwerk und Füllstand** violett, **Temperatur** rotorange, **Lüfter** türkis. Die zweite Reihe einer Tafel (gesendet, geschrieben, Auslagerung) hat denselben Farbton etwas anders und ist zusätzlich gestrichelt. Liegt ein Wert über 90 % der Grenze (Prozessor 90 %, Arbeitsspeicher und Füllstand 90 % des Ganzen, Temperatur 90 % der Warngrenze), färbt sich dieser Abschnitt der Kurve rot; im Kasten beim Überfahren steht dann „über 90 % der Grenze“.

## Speicher einer VM

Für jede laufende VM gibt es eine Tafel **VM … Speicher**. **zugewiesen** (gestrichelt) ist der Speicher, den die VM vom Host bekommen hat; **vom Gast genutzt** ist das, was die VM wirklich braucht (`available - usable` aus den Ballon-Statistiken von libvirt). Meldet der Gast keine Statistik, steht dort „Nutzung im Gast nicht gemeldet“, und die Tafel zeigt nur den zugewiesenen und den auf dem Host belegten Speicher. Die Statistik schaltet man an der VM ein (`virsh dommemstat <vm> --period 30 --live`, dauerhaft `<stats period='30'/>` am `<memballoon>`); das Portal ändert eine VM dafür nicht. Der Speicher des VM-Prozesses unter *Größte Prozesse* wächst auf den zugewiesenen Wert zu, weil der Gast freien Speicher als Cache nutzt; er ist kein Maß für die Belastung.

## Lesen

- **Lücken** in einer Kurve heißen: Die NAS war aus oder hat nicht gemessen.
- Jeder Punkt ist ein Mittelwert. Unter der Seite steht, wie viel Zeit ein Punkt umfasst: bei 1 und 24 Stunden eine Minute, bei längeren Zeiträumen mehr. Kurze Spitzen erscheinen daher bei langen Zeiträumen flacher; der Kasten beim Überfahren nennt auch den Höchstwert.

## Woher die Daten kommen

Vom Verlaufsdienst *ananas-chronik*, der jede Minute misst und die Werte bis zu einem Jahr aufhebt. Wie lange und wie viel, stellst du unter [Aufbewahrung des Verlaufs](aufbewahrung.md) ein. Läuft der Dienst nicht, zeigt die Seite nur die letzten 30 Tage aus dem Portal selbst, ohne Füllstände und Prozesse, und sagt das oben.

## Der Verlauf einer einzelnen App

Auf der Karte einer Katalog-App zeigt **Auslastung** Prozessor, Speicher, Netzwerk und Laufwerk dieser App. Du wählst den Zeitraum; *jetzt* nennt den aktuellen Wert. Zahlen gibt es erst, wenn der Verlaufsdienst die App eine Weile gemessen hat.

## Wenn etwas nicht klappt

- **Die Tafeln sind leer:** Der Verlaufsdienst *ananas-chronik* läuft nicht oder hat gerade erst begonnen. Die Seite sagt es dann.
- **Eine App zeigt keine Kurve:** Sie läuft nicht oder ist neu. Warte einige Minuten.
- **Die Kurve endet früher als erwartet:** Der Zeitraum ist länger als die Aufbewahrung, siehe [Aufbewahrung des Verlaufs](aufbewahrung.md).
