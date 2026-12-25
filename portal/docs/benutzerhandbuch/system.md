# Updates und Neustart

![Updates und Neustart](../bilder/de/dark/system.webp)

## Updates

Oben steht, welche Pakete aktualisiert werden können, davon Sicherheitsupdates, und wann zuletzt geprüft wurde. **Jetzt prüfen** fragt die Paketlisten neu ab (höchstens einmal pro Minute).

**Jetzt aktualisieren** installiert alle Updates sofort (`apt-get update` und `apt-get dist-upgrade`). Die Ausgabe erscheint live in einem Fenster; du kannst es schließen, die Aktualisierung läuft weiter. Geänderte Konfigurationsdateien bleiben erhalten.

Wird dabei das Portal selbst aktualisiert, startet es neu und die Seite verbindet sich kurz neu. Die Aktualisierung läuft in einer eigenen systemd-Einheit weiter; ihr vollständiges Protokoll liegt unter `/var/log/nasportal/jobs/`.

Ohne Klick installiert *unattended-upgrades* Updates jede Nacht automatisch. Was wann eingespielt wurde, zeigt der [Update-Verlauf](update-verlauf.md).

## Automatischer Neustart

Manche Updates (z. B. ein neuer Kernel) brauchen einen Neustart. Das NAS startet dann automatisch zur eingestellten Uhrzeit neu. Die Uhrzeit änderst du hier; das Portal sichert die Datei `/etc/apt/apt.conf.d/52ds218plus-unattended` vorher und prüft die Änderung mit `apt-config`.

## Zeitpläne für Neustart und Ausschalten

Hier legst du fest, dass die NAS zu festen Zeiten neu startet oder ausgeht. Die nächste geplante Aktion steht auch unten in der Leiste.

So legst du einen Zeitplan an:

1. **Zeitplan anlegen** drücken.
2. *Neu starten* oder *Ausschalten* wählen.
3. Bei **Wann** eine Vorlage antippen (*Sonntags 04:30*, *Täglich 03:00*, *Werktags 23:00*, *Am Monatsersten 05:00*) oder selbst schreiben, zum Beispiel `Sun 04:30` oder `Mon..Fri 23:00`. Darunter erscheinen sofort die nächsten drei Zeitpunkte.
4. Einen **Namen** vergeben und **Zeitplan anlegen** drücken.

**Löschen** entfernt einen Zeitplan. Einschalten zu einer Uhrzeit ist hier nicht möglich; eine ausgeschaltete NAS geht nur mit der Taste am Gerät wieder an.

## Neu starten und ausschalten

- **Neu starten** startet das NAS neu. Freigaben, Apps und VMs sind für einige Minuten nicht erreichbar.
- **Herunterfahren** schaltet das NAS aus; es bleibt aus, bis jemand den Einschaltknopf drückt.

Vor beidem zeigt das Portal, welche virtuellen Maschinen und Container gerade laufen. VMs werden sauber heruntergefahren, Container gestoppt; beide starten nach dem Neustart automatisch wieder.
