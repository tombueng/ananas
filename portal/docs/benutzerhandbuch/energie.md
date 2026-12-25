# Energie

![Energie](../bilder/de/dark/energy.webp)

Die Seite **Energie** zeigt, wie viel Strom dein Gerät braucht, wer ihn verbraucht und was das kostet. Sie bietet dir Hebel, den Verbrauch zu senken. Ob du etwas ändern darfst, entscheidet der Administrator in der Konfiguration; solange er das nicht eingeschaltet hat, zeigt die Seite nur Zahlen.

!!! note "Was „gemessen“ heißt"
    Das Gerät hat keinen eigenen Strommesser. Die Seite sagt bei jeder Zahl, ob sie **gemessen** (vom Prozessor gemeldet), aus einem **Modell** (Datenblattwerte) oder **konfiguriert** ist. Mit einem Steckdosenmessgerät kannst du die Summe **abgleichen**. Ohne Abgleich ist die Summe eine Schätzung, auf etwa ±20–30 % genau.

## Leistung und Kosten

- **Leistung jetzt:** die Summe an der Steckdose in Watt, darunter wie sicher sie ist (*abgeglichen*, *Schätzung*, *nur gerechnet*). Auf der [Übersicht](uebersicht.md) steht eine Zeile dazu.
- **Kosten:** pro Tag, Monat und Jahr bei der jetzigen Leistung und dem eingestellten Strompreis, dazu der Verbrauch von heute bisher und (wenn eingestellt) der CO2-Ausstoß.
- **Leistung im Verlauf:** 24 Stunden oder 7 Tage, aus dem [Verlauf](verlauf.md). Er füllt sich in den ersten Minuten.
- **Woraus die Summe besteht:** Prozessor, Speicher, Platine, jede Platte, Lüfter, Netzteilverlust.

## Wer wie viel verbraucht

Die Liste zeigt die Container, virtuellen Maschinen und Dienste mit ihrem **geschätzten** Anteil. Der Anteil folgt der Rechenzeit; was der Leerlauf des Prozessors ohnehin braucht, steht als eigene Zeile. Platten und Platine werden nicht auf Dienste verteilt. Es ist eine Orientierung („wer verbraucht am meisten“), keine Messung.

## Platten

Für jede Platte steht, ob sie dreht, im **Standby** oder wach ist (SSD). Der Zustand wird gelesen, ohne die Platte aufzuwecken. Eine Platte im Standby spart etwa 4 Watt, braucht aber einige Sekunden zum Anlaufen.

## Energieprofile

Ein Profil stellt mehrere Dinge auf einmal ein (Prozessortakt, Plattenstandby, Stromsparen für USB, PCIe, SATA und Netzwerk, LEDs). Es gibt *Leistung*, *Ausgewogen* und *Sparsam*; der Administrator kann eigene anlegen. Auf der Karte steht, was das Profil **auf diesem Gerät** ändern würde und was das Gerät nicht kann.

1. **Anwenden…** und bestätigen.
2. Das Profil läuft **auf Probe** (Vorgabe 5 Minuten). Prüfe, ob alles wie gewohnt läuft, und wähle **Behalten**. Tust du nichts, nimmt das Portal es von selbst zurück. **Zurücknehmen** geht jederzeit.
3. **Zurück zu den Originalwerten** setzt alles auf den Zustand vor dem ersten Profil.

Zeigt die Seite „Profil greift nicht mehr“, hat ein anderes Programm eine Einstellung geändert; wende das Profil erneut an.

## Schlafen und Aufwecken

Das Gerät kann nachts schlafen und zu einer festen Zeit aufwachen. Das spart am meisten, hat aber einen Preis: **Solange es schläft, sind Dateien, Apps, Home Assistant und Sicherungen nicht erreichbar.** Deshalb ist es standardmäßig aus und verlangt beim Anlegen eine ausdrückliche Bestätigung.

- Unter **Wenn jetzt Schlafenszeit wäre** steht jederzeit, was das Schlafen **verhindern würde**: laufende Sicherung oder Update, angemeldete Benutzer, offene Samba-Verbindungen, laufende virtuelle Maschine, USV im Batteriebetrieb, Programme, die wach bleiben wollen.
- Ein **Schlafplan** hat eine Schlafzeit (z. B. `Mon..Sun 23:30`), eine Weckzeit (z. B. `06:30`) und einen Modus: *Ruhezustand* (schnell, braucht den Weckalarm der Uhr) oder *Ausschalten* (spart mehr, braucht Alarm oder Wake-on-LAN).
- Verhindert etwas das Schlafen, versucht der Plan es eine Weile erneut (Vorgabe 60 Minuten) und überspringt es dann. Das letzte Ergebnis steht auf der Seite, und die Benachrichtigung (Pulse) weist darauf hin.
- **Jetzt schlafen…** schickt das Gerät sofort schlafen, mit Weckzeit und Bestätigung.

!!! warning "Bevor du Schlafen einschaltest"
    Frage alle, die das Gerät nutzen. Auf der NAS laufen Home Assistant, Paperless, Immich und die Sicherung; die zweite NAS am anderen Standort braucht die erste während des Sicherungsfensters wach. Lege das Schlafen außerhalb davon.

## Wake-on-LAN

Ein **Magic Packet** schaltet ein Gerät im selben Netz ein. Unter **Andere Geräte** stehen die vom Administrator eingetragenen Geräte mit einer Ampel (erreichbar oder nicht) und dem Knopf **Wecken**. Für dieses Gerät zeigt die Seite, ob es selbst Wake-on-LAN kann und ob es an ist. Das Paket kommt nicht durch den Sicherungstunnel: Die NAS am anderen Standort lässt sich nur von dort aus wecken.

## Mit einem Steckdosenmessgerät abgleichen

Stecke ein Messgerät zwischen Steckdose und Netzteil, lies die Watt ab (am besten bei gleichmäßiger Last) und trage sie ein. Die Seite rechnet danach einen festen Aufschlag auf. **Abgleich entfernen** löscht ihn.

## Was dieses Gerät kann

Zeigt für jede Einstellung, ob das Gerät sie kann, den jetzigen Wert und, wenn nicht, den Grund. „read“ bedeutet: gefunden, aber das Schreiben wurde noch nicht auf deinem Gerät erprobt; deshalb laufen Profile auf Probe.

## Wenn etwas nicht klappt

- **„Messen, Änderungen aus“:** Der Administrator hat die Änderungen nicht eingeschaltet (Admin-Handbuch *Energie*).
- **Leistung fehlt kurz nach dem Start:** Die Messung braucht zwei Werte; nach einer halben Minute ist sie da.
- **Die Liste „wer verbraucht“ ist leer:** gleiche Ursache.
- **Das Profil ist verschwunden:** Es war auf Probe und wurde nicht bestätigt, oder das Gerät wurde neu gestartet.
- **Schlafen wird immer verhindert:** Die Liste nennt den Grund. Typisch: laufende virtuelle Maschine oder eine angemeldete Sitzung.
