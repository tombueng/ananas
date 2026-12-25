# Apps

![Apps](../bilder/de/dark/apps.webp)

Hier stehen alle Anwendungen des NAS als Kacheln mit Beschreibung und Adresse. **Öffnen** startet die App in einem neuen Tab, *n Container* führt zu ihren Containern. Neue Apps holst du über **App hinzufügen** aus dem [Katalog](katalog.md).

## Erreichbarkeit

Das Portal fragt jede App einmal pro Minute ab:

- **erreichbar** (grüne Leuchte): Die App antwortet. Daneben steht die Antwortzeit.
- **antwortet nicht** (bernsteinfarbene Leuchte): Keine Antwort. Darunter steht der Grund, z. B. *connection refused* (die App läuft nicht) oder *no route to host* (Adresse nicht erreichbar).
- **nicht geprüft** (hohle Leuchte): Für diese App ist keine Prüfadresse eingetragen.

!!! note "teddycloud und andere Container im macvlan-Netz"
    Container mit eigener IP-Adresse im Heimnetz (macvlan) sind vom NAS selbst aus nicht erreichbar, obwohl sie für alle anderen Geräte funktionieren. Die Kachel zeigt dann *antwortet nicht*. Das ist kein Fehler der App.

## Suchen und filtern

Das Suchfeld durchsucht Namen und Beschreibungen. Daneben filterst du nach Bereich (System, Medien, Dateien, Zuhause).

## Kacheln ändern

Die Kacheln stehen in der Konfigurationsdatei `/etc/nasportal/config.toml` im Abschnitt `[[apps]]`. Wie das geht, beschreibt das Admin-Handbuch.

## Apps im Fenster

Auf dem [Desktop](desktop.md) öffnen sich Apps, die der Admin dafür freigegeben hat, in einem Fenster statt in einem neuen Tab. Der Pfeil-Knopf in der Titelleiste öffnet sie bei Bedarf zusätzlich im Tab.

Damit das geht, muss die App unter `https` auf demselben Rechner laufen wie das Portal und das Einbetten erlauben, und zwar nur für das Portal dieses Rechners. Das richtet der Admin in nginx ein und versieht die Kachel mit `embed = true`. Die Anmeldung der App gilt im Fenster genauso wie im Tab.

| Im Fenster | Im neuen Tab |
|---|---|
| Immich, Arcane, Dateimanager, Cockpit | Paperless, Home Assistant, teddycloud, paperless-ai |

Die Apps rechts sind nur über `http` erreichbar, und eine verschlüsselte Seite wie das Portal darf keine unverschlüsselte einbetten. Im Start-Menü kannst du jede App per Rechtsklick mit *Im Fenster öffnen* trotzdem probieren. Oben im Fenster steht dann ein Hinweis: Lehnt die App das Einbetten ab, bleibt das Fenster leer, und du öffnest sie besser im neuen Tab.

## Cockpit ohne zweite Anmeldung

Ist es eingerichtet, brauchst du für Cockpit kein eigenes Passwort mehr:

- Bist du im Portal angemeldet, zeigt Cockpit kurz eine Zwischenseite und meldet dich dann unter deinem Benutzernamen an.
- Dafür stellt das Portal einen Schlüssel aus, der nur für Cockpit und nur für dein Konto gilt und nach fünf Minuten verfällt. Cockpit prüft ihn wie ein Passwort.
- Bist du nicht angemeldet, geht es erst zur Anmeldeseite des Portals und danach zurück zu Cockpit.
- Klappt etwas nicht, erscheint die gewohnte Anmeldung von Cockpit. Benutzername und Passwort gelten dort ganz normal.

Rufe Cockpit unter demselben Namen auf wie das Portal (zum Beispiel beide unter `nas1`); die Portal-Anmeldung gilt je Rechnername. Der Admin kann die Einrichtung jederzeit zurücknehmen; dann meldet sich Cockpit wieder mit seiner eigenen Anmeldung an.

## Welche App wofür

| App | Wofür |
|---|---|
| OpenMediaVault | Freigaben, Benutzer, Netzwerk, Laufwerke einrichten |
| Dockge | Container-Stapel anlegen und bearbeiten |
| Cockpit | Konsole im Browser, virtuelle Maschinen |
| Immich | Fotos und Videos vom Handy sichern und ansehen |
| OpenCloud | Dateien im Browser und auf allen Geräten |
| Kopia | Sicherungen, als Client und als Server |
| Home Assistant | Hausautomation |
| Paperless | Dokumente scannen und ablegen |
| teddycloud | Toniebox-Server |

## Apps hinter dem Gateway

Katalog-Apps lassen sich hinter das [Gateway](gateway.md) stellen: Dann erreichst du sie über `https://` mit Zertifikat, und nur die erlaubten Netze kommen herein. Ist eine App nicht erreichbar, zeigt das Gateway eine eigene Fehlerseite mit dem Zustand der App.

## Wenn etwas nicht klappt

- **Die Kachel zeigt *antwortet nicht*:** Der Grund steht darunter. Läuft der Container? Siehe [Container](container.md).
- **Nach dem Gateway-Einschalten ist die `http://`-Adresse tot:** Nimm `https://` mit demselben Port.
- **Eine App fehlt in der Liste:** Sie ist nicht aus dem Katalog oder noch nicht installiert, siehe [Katalog](katalog.md).
