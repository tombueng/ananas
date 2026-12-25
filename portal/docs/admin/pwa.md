# Handy-App und Schnellstatus (PWA)

Das Portal lässt sich als App auf dem Startbildschirm installieren und hat eine schlanke Statusseite für das Handy unter **`/quick`**. Benachrichtigungen aufs Handy (Web-Push) gibt es als **Standard-aus**-Schalter, siehe [Web-Push](#web-push-benachrichtigungen-aufs-handy).

## Voraussetzung

Browser installieren eine Web-App nur über **HTTPS mit gültigem Zertifikat** (oder auf `localhost`). Mit einem selbstsignierten Zertifikat zeigt das Handy die Seite zwar an, bietet aber keine Installation an und startet keinen Service Worker. Das Zertifikat kommt aus dem Zertifikats-Assistenten (Let's Encrypt, siehe Portal → Netzwerk → Zertifikate). Das Handy muss das NAS erreichen: im Heimnetz oder über den Telefon-VPN-Assistenten.

## Installieren

- **Android (Chrome):** Portal öffnen, anmelden, Menü ⋮ → „App installieren“ (oder „Zum Startbildschirm hinzufügen“). Das Symbol heißt wie der Gerätename (`[ui] title`, sonst „AnaNAS“). Langes Drücken auf das Symbol bietet die Verknüpfung „Quick status“.
- **iPhone/iPad (Safari):** Portal öffnen, Teilen-Symbol → „Zum Home-Bildschirm“. Es muss Safari sein.
- **Desktop (Chrome/Edge):** Installationssymbol in der Adressleiste.

Die App öffnet das Portal ohne Browserleiste (`display: standalone`, `start_url /`). Die Anmeldung läuft wie im Browser. Die Statusseite lässt sich auch direkt aufrufen oder als Lesezeichen setzen: `https://<nas>:5001/quick`.

## Schnellstatus `/quick`

Eine Spalte, große Bedienelemente: Gesamtampel mit den dringendsten Hinweisen, Sicherung je Ziel (laufend mit geschätzter Restzeit, sonst letzter Erfolg und nächster Lauf), Speicherplatz, Warnungen der letzten 24 Stunden und die USV, falls `[ups]` aktiv ist. „Aktualisieren“ lädt alles neu. Die Seite nutzt nur vorhandene Schnittstellen (`/api/notifications`, `/api/storage`, `/api/chronik/backups`, `/api/events?range=24h`, `/api/ups`).

## Was der Service Worker tut

`/sw.js` ist klein und bewusst eng gefasst:

- Er speichert nur die **statischen, mit Hashwert benannten Dateien** (`/assets/…`), die Symbole (`/icons/…`) und eine Offline-Seite (`/offline.html`). Cache-first, höchstens 80 Einträge.
- Er fasst **nie** `/api/` oder andere Anfragen an: keine API-Antwort und keine Sitzungsdaten liegen im Cache. Deshalb muss die Abmeldung nichts löschen.
- Bei einem Seitenaufruf ohne Verbindung zeigt er die Offline-Seite (Deutsch/Englisch) mit „Erneut versuchen“.
- **Aktualisierung:** Eine neue Version wird im Hintergrund geladen und übernimmt beim **nächsten Start** der App (alle Fenster geschlossen). Es gibt kein erzwungenes Neuladen.
- `/sw.js`, `/manifest.webmanifest`, `/offline.html` und `index.html` werden bei jedem Start neu geprüft (`Cache-Control: no-cache`); gehashte Dateien sind unveränderlich, Symbole einen Tag gültig.
- Die CSP erlaubt ihn mit `worker-src 'self'` und `manifest-src 'self'`.

Deinstallieren: App wie jede andere entfernen; der Cache verschwindet mit ihr. Im Browser: Website-Einstellungen → Daten löschen.

## Web-Push: Benachrichtigungen aufs Handy

Pulse-Meldungen erscheinen als Benachrichtigung auf dem Handy oder Rechner, auch wenn das Portal geschlossen ist. Standardmäßig **aus**; nicht auf einem Gerät geprüft (siehe „Grenzen“).

**Was ankommt:** nur der **Titel** (mit dem Rechnernamen davor) und die **Stufe** (Kritisch, Warnung, Entwarnung, Information). Der Text der Meldung (Freigaben, Pfade, Zahlen) verlässt das NAS nicht, auch nicht verschlüsselt: Das Portal verwirft ihn. Die Nachricht ist für jedes Gerät einzeln verschlüsselt (RFC 8291, `aes128gcm`); der Push-Dienst von Google, Mozilla oder Apple sieht nur Geheimtext, Größe und Zeit. Ein Tipp auf die Benachrichtigung öffnet `/quick`.

### Einschalten

1. In `/etc/nasportal/config.toml`:

    ```toml
    [push]
    enabled = true
    subject = "mailto:du@example.org"   # Pflicht: Absenderkennung gegenüber den Push-Diensten
    ```

    Danach `sudo systemctl restart nasportal`. Ohne gültiges `subject` startet das Portal nicht. Beim ersten Gebrauch legt der Root-Helfer an: den **VAPID-Schlüssel** `/etc/nasportal/push-vapid.key` (P-256, nur für `nasportal` lesbar, 0600) und das **Token** `/etc/nasportal/push-hook-token` (0600). Beide liegen unter `/etc/nasportal` und sind damit in der verschlüsselten [Konfigurationssicherung](../benutzerhandbuch/sicherung.md) enthalten (ebenso `/var/lib/nasportal/push-devices.json`); wer den Schlüssel löscht, bekommt einen neuen, und alle Geräte müssen sich neu anmelden (ihr Abonnement gehört zum alten Schlüssel).
2. Portal auf dem Handy über HTTPS mit gültigem Zertifikat öffnen (siehe „Voraussetzung“), Seite **Meldungen**, Abschnitt **Benachrichtigungen auf diesem Gerät**: Schalter „Dieses Gerät benachrichtigen“ einschalten, die Frage des Browsers erlauben. „Benachrichtigen ab“ stellt die Mindeststufe ein (Vorgabe: Warnungen und Kritisches; Entwarnungen zählen wie Warnungen). „Testnachricht senden“ prüft den ganzen Weg und zeigt die Antwort des Push-Dienstes.
3. **Pulse anbinden.** Pulse (`nasmelder`) hat keinen eigenen Kanal `webpush`; das Portal nimmt die Meldungen über den vorhandenen **Webhook-Kanal** entgegen (`POST /api/push/hook`). In `/etc/nasmelder/config.toml`:

    ```toml
    [webhook]
    enabled = true
    url = "http://127.0.0.1:5000/api/push/hook"
    token_file = "/etc/nasportal/push-hook-token"
    ```

    Dann `sudo systemctl reload nasmelder` und `sudo nasmelder test-channel webhook`. Die Nachricht „Testnachricht“ der Prüfung hat die Stufe `info`; sie erreicht nur Geräte mit der Mindeststufe „alles“. Die Stufen und Ruhezeiten (`[notify]`) gelten wie bei ntfy, weil Pulse nur sendet, was seine Regeln durchlassen. Der Webhook-Kanal ist **einmal** vorhanden: Wer ihn schon für Home Assistant o. ä. benutzt, muss dort entweder den Push-Haken weiterreichen oder auf den späteren eigenen Kanal warten.

    Port 5000 leitet sonst auf HTTPS um; für **genau diese Anfrage** (`POST /api/push/hook`, Absender `127.0.0.1` oder `::1`, ohne `X-Forwarded-For`) nimmt das Portal sie direkt an. Jede andere Anfrage wird weiter umgeleitet. Den Token prüft das Portal in konstanter Zeit; ohne richtigen Token gibt es 401, bei ausgeschaltetem Push 404.

### Geräte und Datenschutz

- Jeder angemeldete Administrator sieht und entfernt nur **seine** Geräte (Abschnitt „Ihre Geräte“: Browser/System, Push-Dienst, Mindeststufe, letzte Zustellung oder letzter Fehler). Nicht-Administratoren können kein Gerät anmelden, weil die Meldungen das ganze NAS betreffen. Höchstens `max_devices_per_user` (10) je Benutzer.
- Das Abonnement (Adresse beim Push-Dienst, `p256dh`, `auth`) ist ein Geheimnis des Geräts: es steht nur in `store_file` (`/var/lib/nasportal/push-devices.json`, 0600). Die API und das Protokoll zeigen es nie, nur den Rechnernamen des Push-Dienstes und eine Kennung (16 Hexziffern).
- Das Portal sendet nur an `https`-Adressen mit öffentlichem Namen oder öffentlicher IP. Adressen im lokalen Netz, `localhost`, `169.254.…` und Weiterleitungen werden abgelehnt (auch beim Verbinden geprüft, gegen DNS-Tricks): ein Browser kann das Portal so nicht dazu bringen, Anfragen ins eigene Netz zu schicken.
- Meldet der Push-Dienst 404 oder 410 („Abonnement gibt es nicht mehr“), löscht das Portal das Gerät. Andere Fehler stehen am Gerät als „letzter Fehler“; bei Netzfehlern und 5xx gibt es einen zweiten Versuch nach 1,5 s.
- Gerät abmelden: Schalter ausschalten oder in der Liste „Entfernen“. Browser-Daten der Seite löschen entfernt nur das Abonnement im Browser; der Eintrag im Portal verschwindet beim ersten 410 oder von Hand.

### Technik

Eigenes Paket `internal/webpush` ohne neue Abhängigkeit (Standardbibliothek: `crypto/ecdh`, `crypto/hkdf`, `crypto/ecdsa`): VAPID-JWT (ES256, 12 Stunden gültig, `aud` = Ursprung des Push-Dienstes) im Kopf `Authorization: vapid t=…, k=…`, Verschlüsselung nach RFC 8291 mit einem Datensatz (höchstens 3800 Byte Klartext), `TTL` = `[push] ttl_seconds`, `Urgency` `high` bei kritisch und Test, `low` bei Information/Entwarnung. Die Verschlüsselung ist gegen den Testvektor aus RFC 8291 Anhang A geprüft. Der Service Worker (`/sw.js`) zeigt im `push`-Ereignis immer etwas an (Pflicht für `userVisibleOnly`), auch bei kaputter Nutzlast, und bündelt Meldungen derselben Prüfung (`tag`). Kritische Meldungen bleiben stehen, bis man sie wegwischt. Die Einstellungsoberfläche ist ein eigener, nachgeladener Baustein (rund 4 KiB gzip), der Rest des Portals bleibt gleich groß.

## Grenzen

- Ohne Verbindung zeigt die App nur die Offline-Seite, keine alten Messwerte (absichtlich: nichts Gespeichertes über das NAS).
- Web-Push ist **aus**, solange `[push] enabled` nicht gesetzt ist; ntfy, E-Mail und Co. laufen unabhängig davon weiter (siehe [Pulse-Kanäle](pulse-channels.md)).
- **Zustellung durch die Push-Dienste (FCM, Mozilla, Apple) hängt vom Gerät ab.** Apple verlangt ein glaubwürdiges `subject`; ob `mailto:` mit privater Domain reicht, zeigt erst ein Test.
- Wechselt der Browser sein Abonnement von sich aus (`pushsubscriptionchange`), meldet sich das Gerät **nicht** selbst neu an (der Service Worker hat keine Sitzung). Kommt nichts mehr an: Schalter aus und wieder ein.
- Der Kanal heißt „Webhook“ in Pulse, nicht „webpush“, und ist nur einmal belegbar (siehe oben).
- iOS und iPadOS: Web-Push nur, wenn das Portal **zum Home-Bildschirm hinzugefügt** ist (ab iOS 16.4), dazu HTTPS mit gültigem Zertifikat.
