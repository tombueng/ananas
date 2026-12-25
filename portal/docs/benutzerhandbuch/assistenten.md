# Assistenten

![Assistenten](../bilder/de/dark/assistants.webp)

Die Assistenten führen durch das, wofür sonst Skripte auf der Konsole nötig wären: Zertifikate, Portfreigaben, Sicherungspartner und Fernzugang fürs Handy. Jeder Schritt zeigt, was er auf diesem Gerät gefunden hat.

Die Startseite der Assistenten zeigt eine Kachel je Assistent mit dem aktuellen Stand, zum Beispiel *3 Zertifikate · nächster Ablauf in 54 Tagen* oder *2 Freigaben · 1 zu schließen*, und eine Leuchte. Ganz oben steht die [Ersteinrichtung](ersteinrichtung.md) mit ihrem Fortschritt; **Fortsetzen** oder **Erneut durchgehen** öffnet sie.

## Zertifikate

Die Seite listet alle Zertifikate, die dieses Gerät verwendet: für das Portal, nginx, Cockpit und Let's Encrypt, dazu solche, die nur Pulse überwacht. Jedes steht mit Namen, Aussteller und Ablaufdatum da.

| Stufe | Bedeutung |
|---|---|
| In Ordnung | gilt noch mehr als 30 Tage |
| Läuft bald ab | noch höchstens 30 Tage |
| Läuft in 14 Tagen ab | noch höchstens 14 Tage |
| Läuft in 7 Tagen ab | noch höchstens 7 Tage; jetzt erneuern oder ersetzen |
| Abgelaufen | Browser und Apps lehnen das Zertifikat ab |
| Nicht lesbar | die Datei fehlt oder enthält kein lesbares Zertifikat |

Etiketten zeigen *Selbst signiert*, *Let's Encrypt*, *Nicht in Gebrauch* und ob Pulse das Zertifikat überwacht. **Details** nennt Datei, Schlüssel, wer es verwendet, Schlüsseltyp, die Zertifikate in der Datei und den SHA-256-Fingerabdruck.

### Überwachung durch Pulse

Pulse warnt vor dem Ablauf eines überwachten Zertifikats per Mail oder ntfy (siehe [Meldungen](meldungen.md)), zweimal, zuerst früh und dann noch einmal kurz vorher; wie viele Tage vorher, steht auf der Seite. Zertifikate, die Pulse noch nicht überwacht, stehen angehakt in einer Liste; **In die Überwachung aufnehmen** trägt die angehakten ein. War die Zertifikatsprüfung von Pulse ausgeschaltet, wird sie dabei eingeschaltet. Ohne Pulse gibt es die Warnungen nur auf dieser Seite.

### Let's Encrypt

Ist Let's Encrypt eingerichtet, steht hier je Zertifikat, wie Let's Encrypt den Namen bestätigt:

- **HTTP:** über eine Webseite der NAS. Mit UPnP ist Port 80 nur während der Erneuerung offen; danach schließt die NAS ihn wieder.
- **DNS:** über einen DNS-Eintrag, ganz ohne offenen Port (siehe unten).

Dazu kommen der letzte Lauf (erfolgreich oder fehlgeschlagen) und ein Hinweis, falls das Zertifikat aus der Testumgebung (Staging) stammt; solchen Zertifikaten vertrauen Browser nicht. Zertifikate erneuern sich 30 Tage vor dem Ablauf selbst; certbot prüft zweimal täglich.

**Jetzt erneuern** startet die Erneuerung sofort als Hintergrundaufgabe. certbot erneuert nur, wenn das Zertifikat in weniger als 30 Tagen abläuft, außer du hakst *Auch erneuern, wenn es noch nicht fällig ist* an; Let's Encrypt erlaubt das höchstens fünfmal pro Woche. Danach bekommen nginx, Cockpit und das Portal das neue Zertifikat; das Portal startet dafür kurz neu.

### Eigenes Zertifikat für das Portal

Hast du ein Zertifikat von einer anderen Stelle, setzt du es hier für das Portal ein:

1. Zertifikat mit Kette und den privaten Schlüssel im PEM-Format einfügen oder mit **Datei wählen** laden. Der Schlüssel muss unverschlüsselt sein; steht er schon im oberen Feld, bleibt das untere leer.
2. **Prüfen** zeigt, ob der Schlüssel zum Zertifikat passt, die Kette vollständig und richtig sortiert ist, der Name stimmt, unter dem du das Portal gerade aufrufst, und das Zertifikat gilt. Probleme stehen einzeln da, mit dem, was zu tun ist.
3. **Für das Portal verwenden** ersetzt das bisherige Zertifikat. Die alten Dateien bleiben in einem Sicherungssatz erhalten. Das Portal startet neu, die Seite lädt nach ein paar Sekunden von selbst.

!!! warning "Zusammen mit Let's Encrypt"
    Kopiert Let's Encrypt sein Zertifikat bei jeder Erneuerung auch ins Portal, ersetzt die nächste Erneuerung dein eigenes Zertifikat wieder. Die Seite weist darauf hin. Soll dein Zertifikat bleiben, muss der Admin diese Weitergabe (den Deploy-Hook) abschalten.

### DNS-Bestätigung ohne offenen Port

Statt eine Webseite abzurufen, kann Let's Encrypt auch einen DNS-Eintrag prüfen. Dann muss kein Port offen sein, auch nicht kurz. Dafür wird der Eintrag `_acme-challenge.<name>` einmalig an einen DNS-Dienst mit API delegiert (zum Beispiel acme-dns oder deSEC), den certbot ändern darf.

1. Beim DNS-Dienst anmelden. Er nennt einen Zielnamen, etwa `1a2b….auth.acme-dns.io`.
2. Beim eigenen DNS-Anbieter den CNAME-Eintrag anlegen, den die Seite anzeigt: `_acme-challenge.<name>` zeigt auf den Zielnamen.
3. Namen und Ziel eintragen und **DNS prüfen**. Die Seite meldet, ob der Eintrag schon sichtbar ist und auf das richtige Ziel zeigt, und zeigt die aktuellen TXT-Werte. DNS-Änderungen brauchen manchmal einige Minuten.
4. Danach holt certbot das Zertifikat mit dem DNS-Plugin dieses Dienstes, zuerst zur Probe in der Testumgebung. Diesen Schritt richtet der Admin auf der Konsole ein; danach erneuert sich das Zertifikat selbst.

## Portfreigaben

Die Seite zeigt, welche Ports der Router aus dem Internet an welches Gerät im Heimnetz weiterleitet. Sie liest nur und braucht keine Anmeldung am Router (UPnP). Oben stehen der Router, die öffentliche IPv4-Adresse und der Anschluss mit Geschwindigkeit.

| Spalte | Bedeutung |
|---|---|
| Aus dem Internet | Port und Protokoll, die von außen offen sind |
| An | Ziel im Heimnetz, mit Etikett *dieses Gerät* oder *anderes Gerät*; der Tunnel zum Sicherungspartner trägt *Sicherungstunnel* |
| Beschreibung | der Name, den das Gerät der Freigabe gegeben hat |
| Dauer | *dauerhaft*, die Restzeit, oder *ausgeschaltet* |
| Prüfung | bei Freigaben an dieses Gerät: welcher Dienst antwortet; andere Geräte prüft die NAS nicht |

Zeigt eine Freigabe auf dieses Gerät, ohne dass dort ein Dienst lauscht, steht *nichts dahinter – schließen* da, und die **Empfehlung** nennt den Weg in der FRITZ!Box: *Internet › Freigaben › Portfreigaben*, dort löschen. Gibt der Router gar nichts frei, ist aus dem Internet über IPv4 nichts im Heimnetz erreichbar, der sicherste Zustand.

Darunter stehen die **lauschenden Dienste dieses Geräts**: welche Ports im Heimnetz offen sind und welche nur auf dem Gerät selbst. Aus dem Internet erreichbar sind nur die mit einer Freigabe oben.

!!! note "Was hier fehlt"
    IPv6-Freigaben und Freigaben, die der Router nicht per UPnP meldet, stehen nicht in der Liste. Antwortet der Router nicht, muss in der FRITZ!Box unter *Heimnetz › Netzwerk › Netzwerkeinstellungen* die Option *Statusinformationen über UPnP übertragen* eingeschaltet sein.

## Sicherungspartner

Die Seite zeigt den verschlüsselten Tunnel zur anderen NAS und die Sicherungsaufträge, die durch ihn laufen. Tunnel und Aufträge zeigt sie nur an; einstellen lässt sich hier nur der [Zugriff aus dem Tunnelnetz](#zugriff-aus-dem-tunnelnetz). Einen neuen Partner koppelt man per Skript auf der Konsole.

**Tunnel** (WireGuard): Port und eigener öffentlicher Schlüssel, je Gegenstelle deren Schlüssel, Endpunkt, letzter Handschlag, übertragene Datenmenge, Drossel und erlaubte Adressen. *Verbunden* heißt: Der letzte Handschlag ist jünger als drei Minuten. Sonst steht da, seit wann keiner mehr kam. *Endpunkt noch nicht bekannt* ist normal, wenn die Gegenstelle die Verbindung aufbaut.

**Sicherungsaufträge** (Kopia): je Auftrag letzter Erfolg, nächster Lauf, die letzte Stichprobe (Prüflauf) und das Ergebnis des letzten Laufs.

| Stufe | Bedeutung |
|---|---|
| Aktuell | letzter Erfolg vor weniger als 30 Stunden |
| Erstsicherung läuft noch | noch kein Erfolg, der Auftrag läuft aber gerade |
| Seit mehr als 30 Stunden kein Erfolg | nachsehen, ob der Tunnel steht |
| Sicherung ist veraltet | seit mehr als 72 Stunden kein Erfolg, oder der letzte Lauf ist fehlgeschlagen |

Sicherungen, die diese NAS von der Gegenstelle empfängt, zeigt die Seite [Sicherung](sicherung.md).

### Zugriff aus dem Tunnelnetz

Ein eigener Abschnitt auf dieser Seite stellt ein, **wie weit die andere NAS** (die Gegenstelle des Tunnels) in diese Station hineinreicht. Vorgabe ist der heutige Stand.

| Stufe | Was die Gegenstelle erreicht |
|---|---|
| **Nur Sicherung** (Vorgabe) | nur, was die festen Firewall-Regeln erlauben: die Sicherung (SSH/SFTP des Sicherungskontos), die Paketquelle, Ping |
| **Portal und Apps** | zusätzlich die HTTPS-Seiten des Portals und der Apps – nicht Samba, nicht SSH. Benutzer brauchen weiter ihr Passwort und in ihrer Anmeldeherkunft die Regel *Tunnel* |
| **Ganze Station** | wie ein Gerät im Heimnetz, außer den ausdrücklich gesperrten Ports. SSH folgt weiter den eigenen Regeln; ins Heimnetz hinter der Station führt kein Weg |

!!! warning "Wer am anderen Ende sitzt"
    Am anderen Ende sitzt deine andere NAS. Wer sie übernimmt – durch Diebstahl, einen Einbruch oder einen verlorenen Schlüssel –, bekommt genau das, was die Stufe erlaubt. Bei den höheren Stufen ist das mehr.

Ist der Tunnelzugang noch nicht vorbereitet, steht dort statt der Stufen **„Der Tunnelzugang ist noch nicht eingerichtet“**. Nichts ist kaputt, die Sicherung läuft weiter. **Jetzt einrichten** legt eine zusätzliche, zunächst leere Regelkette an; bestehende Regeln und die laufende Sicherung bleiben unverändert, die Stufe bleibt *Nur Sicherung*. Vorher entsteht eine Sicherungskopie der Firewall-Datei (`….vor-zugang`); geht etwas schief, wird der vorherige Stand wiederhergestellt. Fehlermeldungen in diesem Bereich sind in einfachen Worten gehalten, die technische Ausgabe steht im Aufklappbereich **Technische Einzelheiten**. Notfalls auf der Station als root: `nasportal tunnel-prepare`.

**Prüfen und ändern** zeigt die Regeln, die geladen werden. Das Portal prüft sie mit `nft -c`, lädt sie in einem Schritt und gibt dir die angezeigte Zeit (Vorgabe 90 Sekunden) zum Testen. **Bestätigen** macht die Stufe dauerhaft (sie wird beim Start wieder geladen); ohne Bestätigung nimmt die NAS die Änderung selbst zurück, auch wenn das Portal inzwischen steht oder die NAS neu startet. Hast du die Änderung *durch den Tunnel* gemacht, musst du auch durch den Tunnel bestätigen. Jeder Schritt steht im [Änderungsprotokoll](protokolle.md).

## Handy-VPN

Mit WireGuard in der FRITZ!Box erreicht dein Handy die NAS von überall, als wäre es zu Hause, ohne dass ein Port der NAS offen sein muss. Die Seite führt in sechs Schritten durch die Einrichtung; sie dauert etwa fünf Minuten. Das Portal meldet sich dabei nicht am Router an, du arbeitest in der Oberfläche der FRITZ!Box.

1. **FRITZ!Box öffnen** und anmelden. Nötig ist FRITZ!OS 7.50 oder neuer.
2. **VPN-Verbindung hinzufügen:** *Internet › Freigaben › VPN (WireGuard) › VPN-Verbindung hinzufügen › Vereinfachte Einrichtung › Einzelnes Gerät verbinden*, Namen eingeben, etwa *Handy Anna*.
3. **An der Box bestätigen:** eine Taste an der FRITZ!Box drücken oder an einem angeschlossenen Telefon den angezeigten Code wählen.
4. **WireGuard aufs Handy:** die offizielle WireGuard-App installieren. Alternativ richtet die MyFRITZ!App das VPN selbst ein.
5. **QR-Code scannen:** In der WireGuard-App *+ › Aus QR-Code erstellen*.
6. **Ausprobieren:** WLAN am Handy ausschalten, VPN einschalten und die angezeigte Adresse des Portals öffnen.

**Erledigt** hakt einen Schritt ab; die Häkchen merkt sich der Browser. **Von vorn** setzt sie zurück. Die öffentliche IPv4-Adresse deines Anschlusses steht dabei; die FRITZ!Box bleibt über ihre MyFRITZ!-Adresse erreichbar, auch wenn diese wechselt.

!!! warning "Sicherheit"
    Das VPN öffnet dem Handy das ganze Heimnetz. Die Einstellungsdatei aus der FRITZ!Box ist der Schlüssel dazu, gut verwahren. Geht das Handy verloren, die Verbindung in der FRITZ!Box löschen.

Öffnet sich das Portal über das VPN nicht, sollte in der WireGuard-App ein frischer Handschlag stehen. Manche Mobilfunknetze sperren UDP.

## Portfreigaben verwalten und den DDNS-Namen prüfen

Ist die Verwaltung von Portfreigaben eingeschaltet (Administrator, Konfiguration), bekommt die Liste zwei Zusätze. Ohne sie zeigt die Seite nur.

**Gewünschte Freigaben.** Die Konfiguration nennt, welche Freigaben es geben soll. Die Seite zeigt je Freigabe den Zustand:

| Zustand | Bedeutung |
|---|---|
| in Ordnung | Der Router hat die Freigabe für dieses Gerät. |
| fehlt | Der Router kennt sie nicht (abgelaufen oder ausgeschaltet). |
| abgelaufen | Das Enddatum ist vorbei; das Portal entfernt sie. |
| fremd | Der Port zeigt auf ein anderes Gerät. Das Portal fasst ihn nie an. |
| ausgeschaltet | Du hast sie per Schalter ausgeschaltet. |

Mit dem **Schalter** legst du eine Freigabe an oder entfernst sie, mit **Erneuern** verlängerst du die Laufzeit, und ein **Enddatum** gilt den ganzen Tag. Nur Administratoren dürfen das. Andere Freigaben des Routers bleiben unberührt und stehen unter *Im Router, nicht in der Konfiguration*.

**DDNS-Assistent.** Er vergleicht die öffentliche Adresse deines Anschlusses mit dem Namen (zum Beispiel `home.example.org`), unter dem du die NAS von unterwegs erreichen willst. Er ändert nichts am Router. Das Ergebnis:

- *in Ordnung*: Der Name zeigt auf deine öffentliche Adresse.
- *Name zeigt auf eine andere Adresse*: Der DDNS-Dienst hat die neue Adresse noch nicht erhalten; warte kurz oder prüfe seine Einstellungen.
- *keine öffentliche IPv4*: Dein Anschluss hat keine eigene Adresse (DS-Lite oder CGNAT). Portfreigaben wirken dann nicht; frage deinen Anbieter oder nimm den Tunnel.
- *Name nicht aufgelöst*: Der Name existiert nicht.

**Wenn etwas nicht klappt:**

- **Die Seite zeigt nur, es gibt keine Schalter:** Die Verwaltung ist ausgeschaltet. Bitte den Administrator.
- **Eine Freigabe kommt nach dem Entfernen zurück:** Ein anderer Zeitplan erneuert sie. Dein Administrator stoppt ihn und stellt die automatische Erneuerung stattdessen hier ein.
- **Der Router antwortet nicht:** In der FRITZ!Box *Statusinformationen über UPnP übertragen* einschalten.
