# Netzwerk

![Netzwerk](../bilder/de/dark/network.webp)

Die Seite zeigt, wie das NAS im Netz hängt: Anschlüsse, Adressen, Router und Namensauflösung. Mit **Netzwerk bearbeiten** änderst du die wichtigsten Einstellungen.

## So änderst du Adresse, Router, DNS oder Namen

Eine falsche Netzwerk-Einstellung kann die NAS vom Netz trennen. Deshalb nimmt sie jede Änderung von selbst zurück, wenn du sie nicht innerhalb von 90 Sekunden von der neuen Adresse aus bestätigst.

1. **Netzwerk bearbeiten** drücken.
2. *Feste Adresse* oder *Vom Router (DHCP)* wählen und Adresse mit Präfix (zum Beispiel `192.168.1.52/24`), Gateway, DNS-Server, Rechnername und MTU eintragen.
3. **Vorschau** zeigt Warnungen, die betroffenen Geräte (etwa die Home-Assistant-VM an br0) und genau, was sich in den Einstellungsdateien ändert.
4. **Anwenden und bestätigen**: Der Browser wechselt zur Bestätigungsseite unter der neuen Adresse. Bei einer neuen Adresse kommt zuerst die Zertifikatswarnung des Browsers, die du bestätigen musst. Die Seite bestätigt dann von selbst und zeigt die verbleibende Zeit groß an.
5. *Übernommen.* heißt: Die neue Einstellung gilt. Danach meldest du dich unter der neuen Adresse an.

Kommt keine Bestätigung, gilt nach 90 Sekunden wieder die alte Einstellung, auch wenn das Portal selbst nicht mehr läuft. Solange eine Änderung wartet, zeigt jede Seite oben einen Hinweis mit der Restzeit und **Jetzt zurücknehmen**.

!!! warning "DHCP"
    Mit DHCP ist die neue Adresse vorher unbekannt. Das ist nur sinnvoll, wenn die Fritzbox der NAS immer dieselbe Adresse gibt.

Lässt sich die Einstellung nicht sicher bearbeiten (etwa mehrere Adressen an einem Anschluss), zeigt die Seite den Grund und bleibt zur Ansicht.

## Übersicht

| Feld | Bedeutung |
|---|---|
| Hostname | Name des NAS im Netz (z. B. `nas1`, erreichbar als `nas1.local`). |
| Router (IPv4/IPv6) | Über welches Gerät das NAS ins Internet geht, meist die Fritzbox. |
| DNS-Server | Wer Namen in Adressen übersetzt. Mit *systemd-resolved* fragt das NAS einen lokalen Dienst, der an die genannten Server weiterleitet. |
| Suchdomäne | Wird an kurze Namen angehängt (z. B. `fritz.box`). |

## Anschlüsse

- **Bridge (br0):** ein virtueller Switch im NAS. Die IP-Adresse des NAS liegt hier; der Netzwerkanschluss und die virtuellen Maschinen (z. B. Home Assistant) hängen als *Ports* daran. So bekommt die VM eine eigene Adresse im Heimnetz.
- **Ethernet (eth0):** die Netzwerkbuchse. Als *Port von br0* hat sie selbst keine Adresse.
- **Zustand:** *verbunden* heißt Kabel steckt und Verbindung steht; *getrennt* heißt kein Kabel oder Gegenstelle aus.
- **Geschwindigkeit** wird mit dem Switch ausgehandelt; 1 Gbit/s ist das Maximum der DS218+. Steht dort 100 Mbit/s, ist meist das Kabel schuld.
- **IPv6** zeigt alle Adressen; *nur lokal* (fe80::…) gilt nur im eigenen Netzsegment.
- **Datenmenge** zählt seit dem Start, **Jetzt** ist die aktuelle Rate.

Virtuelle Anschlüsse von Docker und VMs (`veth…`, `vnet…`, `docker0`) sind ausgeblendet.

## Firewall und automatische Sperre

Unter **Firewall** sperrt die NAS Adressen, von denen wiederholt falsche Passwörter oder SSH-Anmeldungen kommen. Siehe [Firewall und automatische Sperre](firewall.md).

## Wenn etwas nicht klappt

- **Nach einer Netzwerkänderung ist die NAS nicht mehr erreichbar:** Bestätige die Änderung nicht; sie wird nach der Wartezeit automatisch zurückgenommen.
- **Eine Adresse kommt nicht mehr ins Portal:** Vielleicht ist sie in der [Firewall](firewall.md) gesperrt. Dort kannst du die Sperre aufheben.
