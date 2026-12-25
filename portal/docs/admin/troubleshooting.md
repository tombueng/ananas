# Fehlersuche: Symptom, Ursache, Diagnose, Abhilfe

Häufige Fehler mit Ursache, Diagnose (Befehl) und Abhilfe. Bauplan der Dienste: [Komponenten](../architecture/components.md).

Alle Befehle laufen auf dem betroffenen Gerät (`ssh nas1`, `ssh nas2`); „root“ heißt `sudo`. Allgemein gilt: zuerst `journalctl -u <dienst> -n 50`, dann `systemctl status <dienst>`.

!!! warning "Vorsicht beim Arbeiten über SSH"
    * Mit `&` über SSH gestartete Hintergrundprozesse sterben mit der Sitzung. Im Vordergrund mit `timeout` oder mit `systemd-run` starten.
    * `pkill -f <muster>` kann die eigene Shell treffen. Muster mit dem `[x]`-Trick schreiben (`pkill -f '[n]asportal'`).
    * Auf Geräten mit minimalem Abbild (nas2, 512 MB RAM) gibt es weder `curl` noch Python: `wget`, `sh` und `apt-get` benutzen.

## Inhalt

* [Portal und Anmeldung](#portal-und-anmeldung) (F1 bis F11)
* [Katalog, Apps und Gateway](#katalog-apps-und-gateway) (F12 bis F18)
* [Sicherung und Tunnel](#sicherung-und-tunnel) (F19 bis F27)
* [Pulse (Benachrichtigungen)](#pulse-benachrichtigungen) (F28 bis F32)
* [Geräte, Start und Updates](#gerate-start-und-updates) (F33 bis F40)
* [Netz und Dienste](#netz-und-dienste) (F41 bis F44)

## Portal und Anmeldung

### F1 Portal nicht erreichbar

* **Ursache:** Dienst gestoppt, Konfigurationsfehler (Exit 2 beim Start, unbekannte Schlüssel sind ein Fehler) oder Port belegt.
* **Diagnose:** `systemctl status nasportal nasportal-helper`, `journalctl -u nasportal -n 50`, `nasportal check-config`, `sudo ss -ltnp | grep 500`.
* **Abhilfe:** Konfiguration berichtigen, dann `sudo systemctl restart nasportal-helper nasportal`.

### F2 Anmeldung: „nicht möglich“ oder Seiten ohne Daten („unavailable“)

* **Ursache:** Der Root-Helfer läuft nicht oder der Web-Dienst erreicht den Socket nicht.
* **Diagnose:** `ls -l /run/nasportal/helper.sock` (Modus 0660, Gruppe `nasportal`), `journalctl -u nasportal-helper -n 50`.
* **Abhilfe:** `sudo systemctl restart nasportal-helper nasportal`. Keine weiteren Benutzer in die Gruppe `nasportal` aufnehmen: sie darf den Helfer ansprechen.

### F3 Anmeldung scheitert mit richtigem Passwort

* **Ursache:** Konto nicht in `administrators` oder `sudo` (nur diese Gruppen dürfen sich anmelden, die Meldung ist absichtlich nicht unterscheidbar), Konto gesperrt, Fehlversuch-Sperre (5 Fehlversuche je IP, 10 min) oder die **Anmeldeherkunft** des Benutzers erlaubt diese Adresse nicht (Mail „Anmeldung abgelehnt“, Audit `origin.rejected`).
* **Diagnose:** `id <benutzer>`, `sudo grep origin /var/log/nasportal/audit.log | tail`.
* **Abhilfe:** `sudo nasportal access-reset <benutzer>` (Notweg ohne Portal, auditiert: Benutzer darf sich wieder von überall anmelden); sonst 10 min warten.

### F4 Zwei-Faktor-Code wird immer abgelehnt

* **Ursache:** Uhr von NAS oder Handy falsch (erlaubt ist nur eine Zeitscheibe Abweichung, ±30 s) oder Gerät verloren.
* **Diagnose:** `timedatectl`, `chronyc tracking`. Nach 5 falschen Codes sperrt der Helfer 5 min („too many wrong codes“).
* **Abhilfe:** Zeit korrigieren, 5 min warten. Gerät und Wiederherstellungscodes verloren: `sudo nasportal totp-reset <benutzer>` (zweiter Faktor entfernt, Eintrag `totp.reset` im Änderungsprotokoll; `--config` muss das erste Argument sein).

### F5 „Diesem Gerät vertrauen“ fragt trotzdem nach dem Code

* **Ursache:** Passwort oder TOTP wurden geändert (beendet das Vertrauen), anderer Hostname (das Cookie gilt je Host), Cookies gelöscht oder privates Fenster, `trust_device_days = 0`, oder die Datei `trusted-devices.json` war beschädigt und wurde zu `….kaputt-<zeit>` umbenannt (Journal: `trusted devices: … unreadable, moved to …`).
* **Diagnose:** Änderungsprotokoll nach `device.removed` mit `grund` durchsehen; `[auth] trust_device_days` prüfen.
* **Abhilfe:** Einmal Code eingeben und den Haken erneut setzen. Die Liste steht unter *Konto → Vertraute Geräte*.

### F6 Nach einem Update zeigt ein offener Browser-Tab falsche oder leere Daten

* **Ursache:** Ein Tab, der vor dem Update geladen wurde, kennt die Felder der neuen Version nicht.
* **Diagnose:** Browser-Konsole zeigt fehlende Felder. **Abhilfe:** Seite neu laden. Eigene Skripte: [API-Routen](../reference/api.md).

### F7 Browser meldet SSL-Fehler bei HTTP-Apps (Actual Budget :5006, Vikunja :3456)

* **Ursache:** Ein alter HSTS-Eintrag für `nas.example.org` erzwingt HTTPS; HSTS gilt je Hostname für alle Ports.
* **Diagnose:** Seite zeigt „Verbindung nicht sicher“ nur für diese Ports. **Abhilfe:** HSTS-Eintrag im Browser löschen (das Portal sendet `max-age=0`, solange `[server] hsts = false`), dauerhaft: die App hinter das [Gateway](gateway.md) legen (HTTPS je App).

### F8 Datei-Explorer: Dateiprozess startet nicht („fork/exec … operation not permitted“)

* **Ursache:** Die Helfer-Unit hat `User=root` zusammen mit `NoNewPrivileges=yes`; systemd nimmt dem Helfer dann `CAP_SETUID`, und der Prozess mit der Identität des Benutzers lässt sich nicht starten.
* **Diagnose:** `journalctl -u nasportal-helper | grep -i CAP_`, der Helfer warnt beim Start, wenn `CAP_SETUID`/`CAP_SETGID` fehlen. **Abhilfe:** Die mitgelieferte Unit verwenden; bei eigener Unit `User=root` entfernen.

### F9 Seite „Sicherung“ oder Verlauf leer

* **Ursache:** `ananas-chronik` läuft nicht, oder der Benutzer `nasportal` ist nicht in der Gruppe `ananas-chronik` (Socket 0660).
* **Diagnose:** `systemctl status ananas-chronik`, `id nasportal`; `sudo ananas-chronik api GET /v1/retention`. Meldet das Programm „service not reachable“: nicht als root bzw. Gruppenmitglied aufgerufen oder Dienst aus.
* **Abhilfe:** Dienst starten; fehlt die Gruppe: `sudo adduser nasportal ananas-chronik`, `sudo systemctl restart nasportal`.

### F10 Ressourcenverlauf leer nach dem Neustart

* **Ursache:** `[history] dir` nicht beschreibbar oder `""` (dann nur im RAM).
* **Diagnose:** `ls -ld /var/lib/nasportal/history`. **Abhilfe:** Besitzer `nasportal` setzen; Wert in der Konfiguration prüfen.

### F11 Netz- oder Tunneländerung „wartet auf Bestätigung“, Verbindung weg

* **Ursache:** Absicht: Änderungen am Netzwerk und am Tunnelzugang fallen nach `confirm_seconds` (Vorgabe 90 s) ohne Bestätigung zurück. Bestätigt werden muss von der **neuen** Adresse bzw. Seite aus, nicht über einen Proxy.
* **Diagnose:** `systemctl list-timers 'nasportal-*'`, `journalctl -u 'nasportal-net-rollback-*'`. **Abhilfe:** nichts tun, der Rückfall stellt den alten Zustand her. Beim Tunnelzugang zeigt „Der Tunnelzugang ist noch nicht eingerichtet“ eine ältere Firewall: Knopf *Jetzt einrichten* oder `sudo nasportal tunnel-prepare`.

## Katalog, Apps und Gateway

### F12 App lässt sich nicht installieren: Port belegt oder Ordner fremd

* **Ursache:** Der Port gehört einem laufenden Dienst, steht in `catalog.reserved_ports` oder der Ordner `/volume1/docker/<app>` gehört keiner Katalog-App (keine Markierung `.nasportal-catalog.json`).
* **Diagnose:** `sudo ss -ltnup | grep :<port>`; die Karte nennt den Grund. **Abhilfe:** anderen Port wählen (erst nach der Installation in `compose.yaml`/`.env`, die Vorlage bleibt unberührt); mit Gateway gilt interner Port = Webport + 10000.

### F13 App startet nicht auf einem 32-Bit-ARM-Gerät („exec format error“ oder bricht sofort ab)

* **Ursache:** Das Image gibt es nicht für 32-Bit-ARM (armhf). Viele Vorlagen sagen das ausdrücklich („Läuft nicht auf 32-Bit-ARM“), bei anderen steht nichts im Text.
* **Diagnose:** `docker logs <container> | head`; Tabelle in [App-Katalog](catalog.md#die-apps-im-uberblick). **Abhilfe:** App auf einem x86-64-Gerät betreiben.

### F14 Anpassung (SSO) steht auf „unvollständig“

* **Ursache:** Der Anpasser prüft den Weg Container → Anmeldedienst und nimmt im Zweifel zurück: `compose.yaml` kennt die Anpassungsdatei nicht (Vorlage mit anderem Image), App antwortet am Webport nicht (150 s), Einrichtungsseite (Gitea/Forgejo) nicht durchlaufen, oder `[oidc] issuer`/Zertifikat fehlt. Die App läuft mit den alten Einstellungen weiter.
* **Diagnose:** `sudo nasportal catalog status <app>` (Exit 3 = unvollständig), Protokoll in `.nasportal-customization.json`; Erreichbarkeit aus dem Container: `docker run --rm --add-host nas.example.org:host-gateway busybox wget -qO- https://nas.example.org:5001/.well-known/openid-configuration`.
* **Abhilfe:** Voraussetzung nachholen, dann `sudo nasportal catalog postrun <app>` (sicher wiederholbar). Siehe [Katalog-Apps anpassen](katalog-anpassung.md).

### F15 Anmeldung über Immich, Arcane, Paperless oder eine andere App scheitert („invalid redirect_uri“, Issuer)

* **Ursache:** Rücksprungadresse nicht in `[[oidc.clients]]`, Issuer in der App nicht exakt gleich (https, ohne `/` am Ende), oder der Benutzer ist nicht in `allowed_groups`/`allowed_users` (Zugriffsregeln je App, `mfa`, `mfa_origins`).
* **Diagnose:** `nasportal check-config`, `journalctl -u nasportal | grep oidc`, Audit `oidc.login`/`oidc.token`. **Abhilfe:** Adresse ergänzen (Muster nur, wo nötig), `sudo systemctl restart nasportal`; Details: [Zentrale Anmeldung → Fehlersuche](oidc.md#fehlersuche), [Zugriff auf Apps](app-access-policy.md). Home Assistant: Notzugang `http://homeassistant.local:8123/?skip_oidc_redirect=true`.

### F16 Gateway-Adresse zeigt „Dienst nicht erreichbar“ (503)

* **Ursache:** App läuft nicht, nginx-Datei fehlerhaft oder das Netz der Anfrage ist für den Dienst nicht freigegeben (Vorgabe: nur Heimnetz).
* **Diagnose:** `sudo nasportal gateway status`, `sudo nginx -t`, `docker ps`. **Abhilfe:** App starten (die Fehlerseite zeigt, ob der Dienst gestoppt ist, startet oder der Port zu ist); `sudo nasportal gateway states` frischt diesen Zustand auf; `sudo nasportal gateway remove <app>` bringt den direkten Port zurück. Siehe [Gateway](gateway.md).

### F17 Name `nas.example.org` im Heimnetz nicht auflösbar

* **Ursache:** Der Router (z. B. Fritzbox) verwirft private Adressen in öffentlichen Namen (DNS-Rebind-Schutz). Im Heimnetz funktioniert der Name sonst nur über IPv6.
* **Diagnose:** `getent hosts nas.example.org`. **Abhilfe:** Den Namen als Ausnahme im DNS-Rebind-Schutz des Routers eintragen. Port 80 öffnet die NAS für das Zertifikat selbst per UPnP.

### F18 App-Update zurückgerollt oder Version gesperrt

* **Ursache:** `ananas-appupdate` stellt nach fehlgeschlagener Prüfung (läuft nicht stabil: alle Dienste gesund, weniger als 3 Neustarts, 90 s am Stück) alte Images und Daten wieder her; die fehlgeschlagene Version bleibt gesperrt. Ein Absturz oder Stromausfall mitten im Update hinterlässt ein Journal.
* **Diagnose:** `sudo ananas-appupdate status`, Ereignis `update.app` im Update-Verlauf des Portals, `journalctl -u ananas-appupdate`. **Abhilfe:** Ursache klären, dann `sudo ananas-appupdate unlock <projekt>`; ein unterbrochenes Update nimmt `sudo ananas-appupdate resume` zurück (beim Start macht das `ananas-appupdate-fortsetzen.service`). Nie Datenbank-Hauptversionen von Hand in die Vorlage schreiben, ohne Dump.

## Sicherung und Tunnel

Gesamtbild: [Sicherung zwischen zwei Standorten](backup-guide.md).

### F19 Tunnel tot (kein Handschlag)

* **Ursache:** Der Router eines Standorts hat eine neue WAN-IPv4 (dynamisch), die UPnP-Freigabe UDP 51820 fehlt, oder die Gegenstelle hat den Endpunkt noch nicht neu aufgelöst.
* **Diagnose:** `sudo wg show` (letzter Handschlag), am Standort mit der Freigabe `upnpc -l | grep 51820` (manche Router antworten auf die Rückfrage von `upnpc` mit 714, obwohl die Freigabe steht: mit `-l` prüfen), auf der Gegenstelle `journalctl -u tunnel-endpunkt`.
* **Abhilfe:** Die Gegenstelle löst den Endpunkt (`home.example.org`) nach 3 min ohne Handschlag neu auf (`tunnel-endpunkt.timer` alle 2 min); der andere Standort lernt die neue Adresse aus den Paketen. Freigabe neu setzen.

### F20 Sicherung läuft nicht oder ist zu alt (Pulse `backup.<auftrag>`)

* **Ursache:** Auftrag pausiert, Tunnel tot, Ziel voll, falsches Passwort, oder Gerät war aus.
* **Diagnose:** `systemctl list-timers 'kopia-*'`, `systemctl status kopia-<auftrag>`, `journalctl -u kopia-<auftrag> -n 100`, `sudo ananas-backup list`, `sudo ananas-chronik api GET /v1/backups`.
* **Abhilfe:** Ursache beheben; `sudo ananas-backup resume <auftrag>` oder `sudo systemctl start --no-block kopia-<auftrag>.service`.

### F21 Sicherung ist pausiert (Warnung nach 24 h)

* **Ursache:** Absicht (Leitung gebraucht, Umzug) und dann vergessen. Die Pause sperrt Zeitplan und Fortsetzen nach dem Neustart.
* **Diagnose:** `sudo ananas-backup list`. **Abhilfe:** `sudo ananas-backup resume <auftrag>`.

### F22 Unterbrochener Lauf (Neustart, Umzug, Stromausfall) setzt nicht fort

* **Ursache:** Das Fortsetzen hängt an der Marke `<auftrag>.interrupted` und an `kopia-<auftrag>-fortsetzen.timer`. Kopia schreibt alle 45 min einen Zwischenstand, davor ist bei einem Abbruch Arbeit verloren.
* **Diagnose:** `ls /var/lib/kopia/`, `systemctl cat kopia-<auftrag>-fortsetzen.timer`. **Abhilfe:** Auftrag von Hand starten; schon Übertragenes wird nicht noch einmal gesendet.

### F23 `kopia snapshot list <pfad>` findet nichts

* **Ursache:** Pfade mit `@` (z. B. `/volume1/@neuessystem`) liest Kopia als `benutzer@rechner:pfad`.
* **Abhilfe:** `kopia snapshot list --all` und mit der Objekt-ID wiederherstellen. Schritte: [Wiederherstellen](backup-guide.md#wiederherstellen-schritt-fur-schritt).

### F24 Die Erstsicherung zeigt falsche Prozent oder eine unmögliche Restzeit

* **Ursache:** Kopia zählt je Quelle; solange keine Quelle fertig ist, ist die zu übertragende Menge nur eine **Obergrenze** (die Sicherungsseite erklärt das). Auf schwachen ARM-Geräten ohne NEON/AES begrenzt die CPU Tunnel und Kopia auf wenige MB/s.
* **Diagnose:** Block „Wie viel, wie schnell“ auf der Sicherungsseite; `.sizes`/`.done` in `/var/lib/kopia/`. **Abhilfe:** abwarten; Tage sind normal. Vor Ort im LAN ist die Drossel aus.

### F25 Alarm „ungewöhnliche Änderungsmenge“ (kritisch, Mail auch nachts)

* **Ursache:** In 24 h wurde mehr als das Dreifache des Üblichen (und mindestens 5 GB) neu, geändert oder gelöscht: echte Massenänderung (Import, Umzug von Ordnern) oder **Ransomware/Löschung**.
* **Diagnose:** Snapshot-Liste, Chronik `/v1/backups`, Dateien im Portal ansehen. **Abhilfe:** zuerst klären, was passiert ist, **erst dann weitersichern**; bei einer erklärten Änderung `change_floor_gb`/`change_off` in der Pulse-Konfiguration anpassen.

### F26 Wiederherstellungsprobe rot (`restore_test`)

* **Ursache:** Ziel nicht erreichbar, falsches Repository-Passwort („invalid repository password“), Platz fehlt, Größe/Prüfsumme weicht ab.
* **Diagnose:** `journalctl -u ananas-restore-test -n 50`, `cat /var/lib/kopia/<auftrag>.restore-test.json`. **Abhilfe:** [Wenn die Probe rot ist](restore-test.md#wenn-die-probe-rot-ist); Probe wiederholen: `sudo ananas-restore-test <auftrag>`. Eine Abweichung bei einer Datei, die sich nicht verändert hat, ist ein ernstes Zeichen: Sicherung und Ziel gründlich prüfen.

### F27 Drossel greift nicht oder bremst zu stark

* **Ursache:** Der Router beantwortet die UPnP-Abfrage der Upload-Rate nicht (Ersatzwert 20 000 kbit/s), Timer aus, oder die Gegenstelle steht im selben LAN (dann absichtlich ungebremst).
* **Diagnose:** `tc qdisc show dev wg-<gegenstelle>`, `systemctl status tunnel-drossel@wg-<gegenstelle>.timer`, `cat /etc/default/tunnel-drossel`. **Abhilfe:** Anteile und Nachtfenster in `/etc/default/tunnel-drossel` setzen; wirkt beim nächsten Lauf (5 min), auch auf laufende Sicherungen.

## Pulse (Benachrichtigungen)

### F28 Keine Mail, keine ntfy-Nachricht

* **Ursache:** Kanal nicht eingerichtet, Ruhezeit (22:00–07:00, nur Kritisches kommt sofort), Stufe unter `min_level`, Passwortdatei mit zu offenen Rechten, Server ohne STARTTLS.
* **Diagnose:** `sudo nasmelder test-channel mail` (auch `ntfy`, `webhook`, `syslog`), `last_error` in `/run/nasmelder/state.json`, `journalctl -u nasmelder -b`. **Abhilfe:** `sudo chmod 600 /etc/nasmelder/smtp-passwort`; bei „kein STARTTLS“ Port 465 mit `security = "tls"`; Kanäle: [Pulse-Kanäle](pulse-channels.md). Fehlt `state.json`, läuft Pulse nicht (`systemctl status nasmelder`).

### F29 Falscher Alarm „Snapshot zu alt“

* **Ursache:** (a) btrbk legt nur bei Änderungen einen Snapshot an, und die Aufbewahrung löschte nach 24 h den einzigen aktuellen einer unveränderten Freigabe; (b) Kopia-Snapshots erhöhen die Btrfs-Generation, ohne etwas zu ändern.
* **Abhilfe:** `snapshot_preserve_min latest` in `/etc/btrbk/btrbk.conf` setzen; Pulse prüft wie btrbk mit `find-new`, unveränderte Freigaben gelten nicht als veraltet. **Diagnose:** `systemctl status btrbk.timer`, `sudo btrbk run`; eine aufgegebene Freigabe in `[checks.snapshots] ignore` eintragen.

### F30 Prüfung „Zeitüberschreitung“ oder „Failed to start transient scope unit“

* **Ursache:** Ein Programm hängt (oft `smartctl` an einem defekten Laufwerk), oder `systemd-run --scope` für `apt-get`/`journalctl` (Schlüssel `isolate`) ist nicht möglich.
* **Diagnose:** `sudo nasmelder check --debug`. **Abhilfe:** `check_timeout` erhöhen oder das Laufwerk ausschließen; `isolate = []` setzen und `MemoryMax` erhöhen (`systemctl edit nasmelder`, `[Service] MemoryMax=256M`).

### F31 Meldung nach unerwartetem Neustart (`start.*`)

* **Ursache:** Strom weg, Absturz, Watchdog oder harter Reset; Pulse erkennt es an der Marke von `nasmelder-startmarke.service`.
* **Diagnose:** `journalctl -b -1 -e` (letzter Start), `cat /run/ds218plus/startversuch` (0 normal, 2 = Rückfallstart), `ds218plus-selbst-update status`. **Abhilfe:** Ursache klären; nach einem Update-Rückfall die gesperrte Fassung nicht erzwingen.

### F32 Viele Anmeldefehler gemeldet (`logins.*`)

* **Ursache:** Fremde Versuche (SSH, Portal, Samba) oder eigene Tippfehler. Samba-Fehlversuche werden nur gezählt, wenn `smb.conf` `logging = systemd file` und `log level = 1 auth_audit:2` hat.
* **Diagnose:** Adressen im Mailtext, `journalctl -g 'Failed' -u ssh`. **Abhilfe:** bei Fremden Portfreigaben am Router, Herkunftsregeln und Tunnelzugang prüfen; eigene Adressen in `ignore_ips`.

## Geräte, Start und Updates

### F33 Gerät mit zweistufigem Start (nas2) startet nicht normal

* **Ursache:** Nach 3 Fehlstarts geht Stufe 1 in den Rettungsmodus (kein Rückfall auf ein kaputtes System).
* **Diagnose:** Der Rettungsmodus holt sich seine Adresse per DHCP und nimmt SSH-Anmeldung mit hinterlegtem Schlüssel an; dort `stufe1 status`, `stufe1 protokoll`. **Abhilfe:** `ds213j-selbst-update status`; Wiederherstellungspunkt der Wurzel ist `system-vorher.img`; mit `stufe1 weiter` den Rettungsmodus verlassen.

### F34 nas1 startet im Rettungssystem (Rückfallstart)

* **Ursache:** Ein Start kam nach einem Update nicht bis zum Ende; der Startversuchszähler auf dem Boot-Flash (`grubenv`) startet beim nächsten Mal das Rettungssystem mit SSH. Danach der Selbst-Update-Rückfall: bewährter Kernel → Wiederherstellungspunkt der Wurzel → Vorgänger → RAM-Rettung.
* **Diagnose:** `cat /run/ds218plus/startversuch`, `ds218plus-selbst-update status`. **Abhilfe:** gesperrten Kandidaten nicht erzwingen; nach der Ursachenklärung `ds218plus-selbst-update entsperren`.

### F35 Platte lässt sich nicht entsperren (TPM)

* **Ursache:** Der TPM gibt den Schlüssel nur im bekannten gemessenen Startzustand frei (heute gebunden an PCR 7).
* **Abhilfe:** Per SSH im Startsystem (Dropbear, sofern eingerichtet) den Wiederherstellungsschlüssel aus dem [Notfallpaket](../architecture/components.md#notfallpaket) eingeben, oder die SSD an einem Linux-PC mit `cryptsetup open` öffnen. Schlüssel nie in Chat oder Doku kopieren.

### F36 HA-VM ohne Netz nach einem Docker-Update

* **Ursache:** Docker setzt `FORWARD` auf `DROP`; gebrückter Verkehr der VM wird verworfen.
* **Diagnose:** `sudo iptables -S FORWARD`, `systemctl status br0-weiterleitung`. **Abhilfe:** `sudo systemctl restart br0-weiterleitung.service` (lässt gebridgten Verkehr durch).

### F37 HA-VM meldet „keine Verbindung“ nach Hardware- oder VM-Änderung

* **Ursache:** Die Netzwerkkarte muss auf PCI-Adresse 00:03.0 bleiben; HAOS bindet die Verbindung daran (`enp0s3`).
* **Diagnose:** `virsh dumpxml homeassistant | grep -A3 "<interface"`. **Abhilfe:** Adresse wiederherstellen (`virsh edit homeassistant`), VM neu starten; Konsole im Portal oder Cockpit (VNC der VM muss auf `127.0.0.1` lauschen).

### F38 Freigabe lässt sich nicht einbinden (Modus 000), PC meldet „Zugriff verweigert“

* **Ursache:** Beim Zurückspielen von Daten wurden die Rechte der Freigabe-Wurzel nicht gesetzt.
* **Diagnose:** `ls -ld /volume1/<freigabe>`, vom PC aus die Freigabe einbinden und auflisten. **Abhilfe:** Rechte/ACL der Wurzel setzen; nach jeder Änderung an Rechten, Samba oder Daten den Test wiederholen.

### F39 Eine Windows-Freigabe von nas2 lädt langsam oder bricht ab (unter Last)

* **Ursache:** Während der Erstsicherung (Load 6–8 auf einem Kern) bekam Samba zu wenig CPU.
* **Diagnose:** `smbclient -L //nas2 -N`, `systemctl show smbd -p CPUWeight`. **Abhilfe:** smbd/nmbd haben Vorrang (`CPUWeight=1000`, `Nice=-5`, `IOWeight=1000`), Kopia und der SFTP-Empfang Nachrang (im Systemabbild und im Kopia-Skript übernommen). Danach mit `smbclient` prüfen.

### F40 Lüfter der DS213j wechselt zwischen „Störung“ und „behoben“, udev frisst CPU

* **Ursache:** `fan1_alarm` ist bei der DS213j kein Pegel, sondern wechselt, solange der Lüfter dreht; der Kerneltreiber schickte bei jeder Flanke ein uevent (etwa 50 je Sekunde, 20 % CPU in udev). `luefter` tastet deshalb über 1,5 s ab.
* **Diagnose:** `sudo luefter status`, `top` (udev). **Abhilfe:** aktuelles `luefter` und Kernel einspielen; Profil: `luefter profil leise|normal|kuehl|voll`.

## Netz und Dienste

### F41 Container startet nicht: Port belegt

* **Ursache:** Port doppelt vergeben (Katalog `reserved_ports` oder anderer Container). **Diagnose:** `sudo ss -ltnup | grep :<port>`, `docker ps`. **Abhilfe:** anderen Port in `.env` setzen, Gateway-Port = Webport + `port_offset` (10000).

### F43 Zertifikat läuft ab (Pulse `certificates.*`)

* **Ursache:** certbot erneuert Zertifikate selbst; Namen, die nicht per HTTP-01 erreichbar sind, brauchen eine Erneuerung per DNS-01.
* **Diagnose:** `sudo certbot renew --dry-run`, `systemctl status certbot.timer`; Port 80 öffnet die NAS für die Prüfung selbst per UPnP. **Abhilfe:** Erneuerung anstoßen; sonst Ablauf und Zuständigkeit je Zertifikat prüfen.

### F44 Docker-Image-Update zeigt immer „unknown“

* **Ursache:** Kein ausgehendes HTTPS zur Registry, oder das Image hat keine RepoDigests (per `docker load` übernommen).
* **Diagnose:** `curl -sI https://registry-1.docker.io/v2/` (401 ist richtig; auf der DS213j `wget -S`). **Abhilfe:** Netz prüfen; ein Pull per Digest beseitigt die fehlenden RepoDigests.

## Wenn nichts davon passt

1. `nasportal selftest` (als root) fragt alle Live-Datenquellen einmal ab und zeigt, welche fehlt.
2. Änderungsprotokoll `/var/log/nasportal/audit.log` (JSON-Zeilen, auch abgelehnte Versuche) und `journalctl -u nasportal -u nasportal-helper -f`.
3. Pulse: `sudo nasmelder check -v` zeigt alle Prüfungen mit Schlüsseln.
4. Wiederherstellung von Daten und Konfiguration: [Sicherung](backup-guide.md#wiederherstellen-schritt-fur-schritt), [Wiederherstellungsprobe](restore-test.md).
