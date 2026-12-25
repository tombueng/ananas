# Handy-App und Schnellstatus

Du kannst das Portal wie eine App auf den Startbildschirm legen. Außerdem gibt es eine schlanke Statusseite fürs Handy unter `/quick`, die den Zustand der NAS auf einen Blick zeigt.

## Das Portal als App installieren

Das geht nur über **HTTPS mit gültigem Zertifikat** (siehe [Zertifikate](assistenten.md#zertifikate)). Mit einem selbst signierten Zertifikat zeigt das Handy die Seite, bietet aber keine Installation an.

- **Android (Chrome):** Portal öffnen, anmelden, Menü ⋮, *App installieren*.
- **iPhone und iPad (Safari):** Teilen-Symbol, *Zum Home-Bildschirm*. Es muss Safari sein.
- **Computer (Chrome, Edge):** Installationssymbol in der Adressleiste.

Die App öffnet das Portal ohne Browserleiste. Die Anmeldung läuft wie im Browser. Eine neue Version übernimmt die App beim nächsten Start. Zum Entfernen löschst du sie wie jede andere App.

## Der Schnellstatus

Öffne `https://<NAS>:5001/quick` (setze ein Lesezeichen) oder halte das App-Symbol lange gedrückt und wähle *Quick status*. Die Seite zeigt in einer Spalte:

1. die **Gesamtampel** mit den dringendsten Hinweisen,
2. die **Sicherung** je Ziel: läuft sie, mit geschätzter Restzeit, sonst letzter Erfolg und nächster Lauf,
3. den **Speicherplatz**,
4. die **Warnungen der letzten 24 Stunden**,
5. die **USV**, falls eingerichtet.

**Aktualisieren** lädt alles neu.

## Wenn etwas nicht klappt

- **Das Handy bietet keine Installation an:** Das Zertifikat ist selbst signiert oder gilt für einen anderen Namen. Öffne das Portal unter dem Namen aus dem Zertifikat.
- **Ohne Verbindung erscheint nur „Offline“:** Das ist Absicht. Die App speichert keine Messwerte der NAS. **Erneut versuchen**, sobald das Netz da ist.
- **Es kommen keine Mitteilungen aufs Handy:** Die App kennt keine Push-Nachrichten. Richte ntfy ein ([Meldungen](meldungen.md)).
- **Die App zeigt noch die alte Version:** Alle Fenster der App schließen und neu starten.
