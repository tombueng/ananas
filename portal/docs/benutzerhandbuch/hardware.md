# Hardware

![Hardware](../bilder/de/dark/hardware.webp)

Diese Seite zeigt Temperaturen, Lüfter und Leuchten der DS218+ und lässt dich den Lüfter einstellen. Die Werte liefert der Dienst **ds218plus-hw**, der den Mikrocontroller und den LED-Baustein des Geräts anspricht. Er aktualisiert alle 10 Sekunden.

## Temperaturen

| Bauteil | Normal | Warnung |
|---|---|---|
| Prozessor | bis 70 °C | ab 75 °C gelb, ab 85 °C rot |
| Laufwerk | bis 45 °C | ab 50 °C gelb, ab 55 °C rot |

Steigen die Werte dauerhaft, prüfe, ob die Lüftungsschlitze frei sind und der Lüfter läuft.

## Lüfter

- **Automatisch** (empfohlen): Die Drehzahl folgt Prozessor- und Laufwerkstemperatur.
- **Fest eingestellt:** Der Lüfter läuft mit der gewählten Drehzahl (15 bis 99 %). Wähle die Drehzahl mit dem Schieberegler und klicke **Drehzahl übernehmen**. Mit Pfeiltasten lässt sich der Regler in 1-%-Schritten bewegen.

Die feste Einstellung gilt, bis der Dienst neu startet (z. B. nach einem Neustart des NAS). Danach regelt er wieder automatisch.

!!! warning "Nicht unter 15 %"
    Unter 15 % meldet der Mikrocontroller einen Lüfterausfall und piept. Deshalb lässt das Portal keine kleineren Werte zu.

## Signale

- **LED-Test:** Alle Leuchten gehen nacheinander kurz an. So prüfst du, ob jede LED funktioniert.
- **Piepen:** Das Gerät piept einmal. Praktisch, um es im Regal zu finden.

## Wenn keine Werte kommen

*Der Hardware-Dienst liefert keine Daten* bedeutet: ds218plus-hw läuft nicht oder schreibt seine Statusdatei nicht. Ohne den Dienst regelt niemand den Lüfter. Auf der Konsole prüfen:

```
systemctl status ds218plus-hw
journalctl -u ds218plus-hw -n 50
```

*Die Werte sind älter als 35 Sekunden* bedeutet: Der Dienst läuft, hängt aber. Neu starten mit `systemctl restart ds218plus-hw`.

## USV

Ist eine USV (Batterie gegen Stromausfall) eingerichtet, zeigt die Seite ein Feld mit Zustand, Ladung, Restlaufzeit, Last und Eingangsspannung. Einzelheiten stehen unter [USV](usv.md).
