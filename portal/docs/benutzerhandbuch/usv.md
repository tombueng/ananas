# USV

Eine USV ist eine Batterie, die die NAS bei Stromausfall weiterlaufen lässt. Das Portal zeigt ihren Zustand an. Es schaltet nichts: Das geordnete Herunterfahren übernimmt ein eigener Dienst (`upsmon`), den der Administrator einrichtet. Ohne eingerichtete USV erscheint nichts davon.

## Den Zustand ablesen

- Auf der [Übersicht](uebersicht.md) steht eine Zeile mit der USV.
- Auf der Seite [Hardware](hardware.md) zeigt ein eigenes Feld **Zustand**, **Ladung**, **Restlaufzeit**, **Last** und **Eingangsspannung**.

| Zustand | Bedeutung |
|---|---|
| Netzbetrieb (OL) | Strom ist da, die Batterie wird geladen. |
| Batteriebetrieb (OB) | Der Strom ist ausgefallen, die NAS läuft aus der Batterie. |
| Batterie fast leer (LB) | Es bleibt nur noch kurz Zeit. Die NAS fährt bald herunter. |

Das Portal fragt die USV alle 10 Sekunden. Fehlen Werte, hat die USV sie nicht gemeldet.

## Was beim Stromausfall passiert

Sobald die Batterie fast leer ist, fährt die NAS in einer festen Reihenfolge herunter: zuerst die VMs (zum Beispiel Home Assistant), dann die Container, dann das System. Nach der Rückkehr des Stroms startet die NAS je nach BIOS-Einstellung *Nach Stromausfall* von selbst.

!!! warning "Nicht ausprobieren"
    Ein echter Test (`upsmon -c fsd`) fährt die NAS tatsächlich herunter. Das macht nur der Administrator, nachdem er alle gewarnt hat.

## Wenn etwas nicht klappt

- **Die USV-Zeile fehlt:** Die Anzeige ist nicht eingeschaltet. Bitte den Administrator (*USV (NUT)* im Admin-Handbuch).
- **„nicht erreichbar“ oder alte Werte:** Der USV-Dienst (NUT) läuft nicht, oder das Portal läuft nicht. Der Administrator prüft `upsc ups@localhost`.
- **Die Werte springen:** Manche USV-Modelle melden Spannung oder Last nicht. Fehlende Werte werden nicht angezeigt.
