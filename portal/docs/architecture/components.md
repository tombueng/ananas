# Komponenten

Je Komponente: **Zweck, Paket, Unit, Konfiguration, Dateien und Zustand, Logs, Schnittstelle, Abhängigkeiten, Ressourcenlimits.**
Die Gesamtsicht steht in [Überblick](overview.md). Werte stammen aus den Units unter `*/packaging/`, den Konfigurationsstrukturen im Code und den READMEs der Teilprojekte.

Kurzübersicht:

| Komponente | Programm | Paket | Gerät | Läuft als |
|---|---|---|---|---|
| [Portal](#nasportal-web-dienst) | `nasportal` | `nasportal` | beide | `nasportal` |
| [Root-Helfer](#nasportal-helper-root-helfer) | `nasportal helper` | `nasportal` | beide | root |
| [Chronik](#ananas-chronik) | `ananas-chronik` | `ananas-chronik` | beide | `ananas-chronik` |
| [Pulse](#nasmelder-pulse) | `nasmelder` | `nasmelder` | beide | root |
| [App-Update](#ananas-appupdate) | `ananas-appupdate` | `ananas-appupdate` | nur mit Docker (DS218+) | root |
| [Lüfter](#luefter-und-ds218plus-hw) | `luefter` / `ds218plus-hw` | `luefter` (DS213j) / Overlay (DS218+) | beide | root |
| [Kopia-Sicherung](#kopia-sicherung) | `kopia` + `kopia-run` | `kopia` (packages.kopia.io) + `nasmelder` | beide | root |
| [Tunnel](#sicherungstunnel-wireguard) | WireGuard, `tunnel-drossel` | Einrichtungsskripte | beide | root |
| [Paketquelle](#eigene-paketquelle-ananas) | nginx, `apt-repo.sh` | – | DS218+ (Server), beide (Client) | nginx |
| [Gateway](#app-gateway-nginx) | nginx (vom Portal verwaltet) | `nginx` | DS218+ | root |
| [OIDC-Anbieter](#oidc-anbieter-im-portal) | Teil von `nasportal` | `nasportal` | DS218+ | `nasportal` |
| [App-Katalog](#app-katalog) | Teil von `nasportal` | `nasportal` | DS218+ | Helfer |
| [Selbst-Update DS218+](#selbst-update-ds218) | `ds218plus-selbst-update` | Overlay | DS218+ | root |
| [Stufe 1 und Selbst-Update DS213j](#stufe-1-und-selbst-update-ds213j) | `ds213j-stufe1`, `ds213j-selbst-update` | `ds213j-stufe1`, `ds213j-module-<kver>` | DS213j | root |
| [Notfallpaket](#notfallpaket) | Skript auf dem Betreiber-PC | – | PC | – |

## nasportal (Web-Dienst)

| | |
|---|---|
| **Zweck** | Weboberfläche und JSON-API des NAS: Übersicht, Hardware, Speicher, Freigaben, Snapshots, Container, VMs, Benutzer, Updates, Sicherungsstand, Katalog, Gateway, Dateimanager, Task-Manager, Assistenten; dazu OIDC-Anbieter und `auth_request`-Prüfung |
| **Paket** | `nasportal` (amd64, armhf); eine statische Go-Datei mit eingebettetem Svelte-Frontend. Abhängigkeiten: `adduser`, `systemd`; empfohlen `smartmontools`, `btrfs-progs`, `unattended-upgrades` |
| **Unit** | `nasportal.service` (`User=nasportal`, `Restart=on-failure`, startet nach `nasportal-helper.service` und `ananas-chronik.service`) |
| **Konfiguration** | `/etc/nasportal/config.toml` (Konffile, `root:nasportal 0640`) – [Konfigurationsreferenz](../reference/config.md) |
| **Dateien und Zustand** | `/var/lib/nasportal` (`server.state_dir`, 0750): selbstsigniertes Zertifikat, `oidc-signing-key.pem` (RSA 2048, 0600), `sessions.json` (nur Prüfsummen der Sitzungsschlüssel, 0600), `trusted-devices.json` (Token-Hashes, 0600), `gateway.json`, `gateway-pages/`, `history/` (Ressourcenverlauf, JSON-Zeilen), Desktop-Anordnung je Benutzer |
| **Logs** | `journalctl -u nasportal`; Änderungsprotokoll `/var/log/nasportal/audit.log` (schreibt der Helfer); Job-Ausgaben `/var/log/nasportal/jobs/` |
| **Schnittstelle** | HTTP 5000 (leitet um) und HTTPS 5001; [API-Referenz](../reference/api.md); SSE `/api/events`; WebSocket für VM-Konsolen; OIDC unter `/oidc/…` |
| **Abhängigkeiten** | Helfer-Socket (ohne ihn funktionieren Anmeldung, SMART, Docker, VMs nicht); optional Chronik-Socket, Pulse-Zustandsdatei, `ds218plus-hw`-Dateien, nginx für `auth_request`-Nutzer |
| **Ressourcen** | `MemoryMax=96M`; im Code `GOGC=50` und Speichergrenze 24 MiB (bei ≥ 4 GB RAM: 160 MiB, größere Vorschaubilder); gemessen 9,7 MB RSS (Test-PC), 13–15 MB im Mock; 10 s Header-Timeout, 30 s Lese-Timeout; höchstens 16 SSE-Verbindungen, 4 VM-Konsolen |
| **Härtung** | `NoNewPrivileges`, leere `CapabilityBoundingSet`, `ProtectSystem=strict`, `PrivateDevices`, `MemoryDenyWriteExecute`, `SystemCallFilter=@system-service`, `UMask=0027`, nur `AF_UNIX AF_INET AF_INET6 AF_NETLINK` |
| **Hinweise** | Betrieb ohne Helfer (`helper.socket = ""`) nur als root. Portnummer 80/443 bräuchte `AmbientCapabilities=CAP_NET_BIND_SERVICE` (auf der DS218+ übernimmt nginx) |

## nasportal helper (Root-Helfer)

| | |
|---|---|
| **Zweck** | Alles Privilegierte hinter einer **festen Liste von Operationen** mit geprüften Parametern: Passwortprüfung (`/etc/shadow`), TOTP-Prüfung, SMART, Btrfs, Docker, virsh, apt, Samba, Benutzer, ACLs, Snapshots, Compose, Katalog, Gateway, nft-Regeln, Netzwerkdateien, Dateimanager-Prozesse, Pulse-Kanäle, Sicherungs-Pause |
| **Paket** | wie Portal (gleiche Binärdatei, Unterbefehl `helper`) |
| **Unit** | `nasportal-helper.service` (läuft bewusst **ohne** `User=root`-Zeile, damit `CAP_SETUID/SETGID` für die Dateimanager-Kindprozesse erhalten bleiben); startet vor `nasportal.service`, nach `local-fs`, `ds218plus-hw`, `docker`, `libvirtd` |
| **Konfiguration** | dieselbe `config.toml` (`[helper]`, `[admin]`, alle Pfade der Operationen) |
| **Dateien und Zustand** | `/run/nasportal/helper.sock` (0660, Gruppe `nasportal`); `/var/lib/nasportal-helper` (root 0700: unbestätigte Netzwerk-/Tunneländerungen, Sicherungssätze); `/var/log/nasportal/` (0750); `/etc/nasportal/totp/`, `/etc/nasportal/oidc/*.secret`, `/etc/nasportal/jwt-dateimanager.key`, `login-origins.json` |
| **Logs** | `journalctl -u nasportal-helper`; Audit `/var/log/nasportal/audit.log` (jede Operation mit Akteur, IP, Ergebnis; Passwörter, Token, Geheimnisse werden entfernt) |
| **Schnittstelle** | eine JSON-Anfrage je Verbindung (`{"op","args","actor"}`, höchstens 64 KiB, Frist 90 s, Operation 85 s); Antwort `{"ok","kind","error","data"}`; Strom-Operationen nur für VM-serielle Konsole und Dateimanager. Sicherungs-Operation: Katalog der Operationen in `internal/priv` (`adminOps` und die `Op…`-Konstanten) und im [Admin-Handbuch](../admin/index.md) |
| **Abhängigkeiten** | systemd, Docker/libvirt (DS218+), `smartctl`, `btrfs`, `testparm`, `setfacl`, `nft`, `nginx`, `apt-get` (läuft über `systemd-run` außerhalb der Unit) |
| **Ressourcen** | `MemoryMax=512M`; `ProtectSystem` bewusst nicht strikt (schreibt Benutzer, Samba, ACLs, Compose); `NoNewPrivileges`, `PrivateTmp`, Kernel-Schutz bleiben |
| **Besonderheiten** | Beim Start: Rücknahme abgelaufener Netzwerk-/Tunneländerungen (`RecoverOnStart`), tägliches Aufräumen alter Sicherungssätze (`backup_keep_days` 90, `backup_keep_sets` 200). Interne Timer-Befehle `net-rollback`, `tunnel-rollback` ([CLI](../reference/cli.md)) |

## ananas-chronik

| | |
|---|---|
| **Zweck** | Zentrale Datenbank („Chronik“): Messwerte (System, Prozesse, Netz, Platten, Dateisysteme), Sicherungsläufe samt Fortschritt/Tempo/Drossel, Update-Verlauf (apt und Apps), Ereignisse beliebiger Apps (mit Token) |
| **Paket** | `ananas-chronik` (amd64, armhf); SQLite über `modernc.org/sqlite` (kein cgo) |
| **Unit** | `ananas-chronik.service` (`User=ananas-chronik`, `Restart=on-failure`, `RestartSec=30`); optional `ananas-chronik-container.timer`/`.service` (Containernamen für die Prozessmessung, alle 5 min, als root; nur wo Docker läuft) |
| **Konfiguration** | `/etc/ananas-chronik/config.toml` (Konffile) – [Referenz](../reference/config.md#ananas-chronik); Aufbewahrung in der Datenbank |
| **Dateien und Zustand** | `/volume1/.ananas/chronik/chronik.db` (+ `-wal`, `-shm`; bleibt bei Entfernen und `purge`); `/run/ananas-chronik/api.sock` (0660, Gruppe `ananas-chronik`); liest `/var/lib/kopia/*` (Marken, `.runs`, `.sizes`, `.done`, `.paused`), `/run/kopia/*`, `/var/log/apt/history.log*`, `/etc/default/tunnel-drossel`, `tc -j qdisc show` |
| **Logs** | `journalctl -u ananas-chronik` (Fehler einzelner Quellen stehen dort, der Dienst läuft weiter) |
| **Schnittstelle** | HTTP/JSON über den Socket (voller Zugriff) und `127.0.0.1:8790` (nur mit Bearer-Token, Präfix `app.<name>.`): `/v1/points`, `/v1/series`, `/v1/events`, `/v1/backups`, `/v1/updates`, `/v1/retention`, `/v1/tokens`; Tabelle in der [CLI-Referenz](../reference/cli.md#schnittstelle-der-chronik) |
| **Abhängigkeiten** | Mount `/volume1` (`RequiresMountsFor`); Benutzer `nasportal` muss in der Gruppe `ananas-chronik` sein (das Paket trägt ihn ein); `iproute2` (`tc`) |
| **Ressourcen** | `MemoryMax=96M`, `GOMEMLIMIT=24MiB`, `GOGC=50`, `TasksMax=64`, `Nice=10`, `CPUWeight=20`, `IOWeight=20`; Schreiben gesammelt alle 5 min; eine Datenbankverbindung, Seiten-Cache 1 MB. Aufbewahrung Vorgabe 365 Tage / 10 GiB (Rohwerte 31 Tage, dann 15-Minuten-Verdichtung) |
| **Härtung** | wie der Web-Dienst; zusätzlich `ProtectProc=invisible`, schreibbar nur `/volume1/.ananas/chronik` |

## nasmelder (Pulse)

| | |
|---|---|
| **Zweck** | Zustandsüberwachung und Benachrichtigung: Prüfungen alle 5 min, meldet nur **Zustandswechsel** (neu, schlimmer, behoben, Erinnerung) per ntfy, E-Mail (HTML + Text), Webhook, Syslog; schreibt den Zustand für das Portal |
| **Paket** | `nasmelder` (amd64, armhf); Produktname **Pulse**. Enthält außerdem `kopia-run`, `kopia-sizes`, `ananas-backup`, `startmarke` |
| **Unit** | `nasmelder.service` (root, `ExecReload` = SIGHUP, `Restart=on-failure`, `RestartSec=30`); `nasmelder-startmarke.service` (oneshot, merkt unsauberes Herunterfahren) |
| **Konfiguration** | `/etc/nasmelder/config.toml` (Konffile; bereits englisch); Geheimnisse `/etc/nasmelder/smtp-passwort`, `ntfy-token` (0600, sonst abgelehnt) – [Referenz](../reference/config.md#nasmelder-pulse) |
| **Dateien und Zustand** | `/var/lib/nasmelder/state.json` (gemerkte Stufen, 0700-Ordner); `/run/nasmelder/state.json` (für das Portal, 0644); `/var/lib/nasmelder/unclean` (unsauberer Neustart) |
| **Logs** | `journalctl -u nasmelder -b` (jede Meldung als „Meldung neu/behoben/…“); `last_error` in `state.json` bei Sendefehlern |
| **Schnittstelle** | CLI ([Befehle](../reference/cli.md#nasmelder-pulse)); `state.json` mit `level`, `counts`, `checks[]` (`key`, `check`, `level`, `title`, `text`, `action`, `since`, `notified`) |
| **Abhängigkeiten** | `smartctl`, `btrfs`, `systemctl`, `journalctl`, `apt-get`, Docker-Socket, `virsh` (soweit vorhanden); `ds218plus-hw`-Zustand; Kopia-Dateien unter `/var/lib/kopia`; Selbst-Update-Meldung |
| **Ressourcen** | `MemoryMax=64M`, `Nice=10`, `CPUWeight=20`, `IOWeight=20`; gemessen 9–10 MB RSS; `apt-get` und `journalctl` laufen über `systemd-run --scope` (`isolate`) |
| **Härtung** | Fähigkeiten nur `CAP_SYS_RAWIO CAP_SYS_ADMIN CAP_DAC_READ_SEARCH`; `ProtectSystem=strict` (schreibbar `/var/lib/nasmelder`, `/run/nasmelder`), `ProtectHome=read-only` |

Prüfungen (`[checks.<name>]`): `smart`, `filesystem`, `btrfs`, `systemd`, `snapshots`, `hardware`, `updates`, `docker`, `vms`, `logins`, `certificates`, `backup` (u. a. Kopia-Spuren, Änderungsmenge, Pause), dazu im Code `restore_test` und `start`. Meldungsschlüssel (z. B. `smart.sda`, `filesystem./volume1`) und Gegenmaßnahmen: [Fehlersuche](../admin/troubleshooting.md) und [Pulse-Kanäle](../admin/pulse-channels.md).

## ananas-appupdate

| | |
|---|---|
| **Zweck** | Aktualisiert Docker-Compose-Projekte nachts mit Wiederherstellungspunkt (Btrfs-Snapshot der Datenordner) und automatischem Rückfall, wenn die neue Version nicht stabil läuft. Katalog-Apps `auto`, eingetragene Fremdprojekte `notify`, alles andere wird nie angefasst |
| **Paket** | `ananas-appupdate` (amd64, armhf). Braucht `docker` mit `compose`-Plugin, `btrfs-progs`, `cp` |
| **Unit** | `ananas-appupdate.timer` (täglich 03:30, bis 20 min Streuung, nachholend) → `ananas-appupdate.service` (oneshot, `KillMode=mixed`, `TimeoutStartSec=6h`); `ananas-appupdate-fortsetzen.service` beim Start, nur wenn ein Journal liegt |
| **Konfiguration** | `/etc/ananas-appupdate/config.toml` (optional) – [Referenz](../reference/config.md#ananas-appupdate); Vorschlag `appupdate/beispiel-nas1.toml` |
| **Dateien und Zustand** | `/var/lib/ananas-appupdate/` (0700: Zustand, Journal `running.json`, gesperrte Versionen, Sicherungen der `compose.yaml`); Wiederherstellungspunkte `<Laufwerk>/.ananas/appupdate/<projekt>/<zeit>-<n>` (nur root); Status `/run/ananas/app-update.json` (weltlesbar) |
| **Logs** | `journalctl -u ananas-appupdate`; Ereignis `update.app` in der Chronik; Statusdatei zeigt `result` je Projekt |
| **Schnittstelle** | CLI `run`, `check`, `resume`, `unlock`, `status` ([Befehle](../reference/cli.md#ananas-appupdate)); Registry-Abfragen nur `HEAD /v2/<repo>/manifests/<tag>` |
| **Abhängigkeiten** | Docker, Btrfs, Chronik-Socket (nicht zwingend: Ereignisse werden nachgeliefert), Katalogvorlagen |
| **Ressourcen** | `Nice=15`, `IOSchedulingClass=idle`, `CPUSchedulingPolicy=batch`; keine `MemoryMax`-Angabe |
| **Nie automatisch** | Datenbank-Hauptversionen, `latest`-Tags bei Datenbank-Images, Nextcloud-Hauptversionen, Herabstufungen |

## luefter und ds218plus-hw

| | `luefter` (DS213j; DS218+ nur als Programm, dort regelt `ds218plus-hw`) | `ds218plus-hw` (DS218+) |
|---|---|---|
| **Zweck** | PID-Lüfterregler mit Profilen `leise`, `normal` (Vorgabe), `kuehl`, `voll`; Lüfter darf stehen, springt bei 72 °C CPU bzw. 44 °C Platte an; harte Grenzen 85/50 °C | Lüfterkurve, LEDs (LP3943), Mikrocontroller (Piepser, Power-LED), Schachtstrom |
| **Paket** | `luefter` (amd64, armhf); das amd64-Paket schaltet den Dienst bei der Installation bewusst nicht ein | kein Paket: Skript `/usr/local/sbin/ds218plus-hw` im Overlay des Systemabbilds |
| **Unit** | `luefter.service` | `ds218plus-hw.service` (`Restart=always`, `RestartSec=3`) |
| **Konfiguration** | `/etc/luefter.toml` (Schlüssel noch deutsch) | im Skript |
| **Zustand** | `/run/luefter/zustand.json` | `/run/ds218plus/state.json`; Befehle über `/run/ds218plus/cmd` |
| **Ressourcen** | `MemoryMax=48M`, etwa 4 MB RSS | – |
| **Besonderheit** | `fan1_alarm` der DS213j ist kein Pegel, sondern wechselt, solange der Lüfter dreht (Stillstand wird so erkannt); Kernel-Patch 0003 gegen uevent-Flut | Shutdown-Hook: Mikrocontroller „C“ bei Neustart, „1“ beim Ausschalten |

## Kopia-Sicherung

| | |
|---|---|
| **Zweck** | Verschlüsselte Sicherung in beide Richtungen: `nach-nas1` (DS213j → DS218+, Quelle eine Windows-Freigabe, 02:30), `nach-nas2` (DS218+ → DS213j, ganz `/volume1` außer dem Empfangsordner des Partners, je Subvolume aus einem schreibgeschützten Snapshot unter `/volume1/.kopia-stand/`, 01:30) |
| **Paket** | `kopia` aus `packages.kopia.io` (nicht umgepackt); Skripte `kopia-run`, `kopia-sizes`, `ananas-backup` aus `nasmelder` |
| **Units** | je Auftrag `kopia-<job>.service` + `.timer`, `kopia-<job>-pruefen.service/.timer` (sonntags 05:00, `kopia snapshot verify --verify-files-percent=1`), `kopia-<job>-fortsetzen.service/.timer` (setzt unterbrochenen Lauf fort); alle Nachrang (`Nice=15`, `CPUWeight=10`, `IOWeight=10`, `GOMEMLIMIT` Vorgabe 256 MiB, DS213j 192 MiB); Pause: Drop-in `kopia-<job>.service.d/paused.conf` |
| **Konfiguration** | Einrichtung mit den Skripten `kopia-sender-einrichten.sh` (Sender) und `sicherung-empfang-einrichten.sh` (Empfänger); `/etc/kopia/<job>/` (`repository.config`, `umgebung`, `passwort`, `known_hosts`) |
| **Zustand** | `/var/lib/kopia/<job>.ok` (Erfolgsspur), `.checked`, `.history`, `.runs`, `.sizes`, `.done`, `.paused`, `.interrupted`; `/run/kopia/kopia-<job>.progress|.source|.run.json|.parts`; Logs `/var/log/kopia/<job>/` |
| **Verfahren** | Repository auf dem Sender verschlüsselt (DS213j: CHACHA20-POLY1305-HMAC-SHA256, BLAKE3-256, ohne Kompression; DS218+: AES256-GCM, zstd-fastest); Transport OpenSSH `chacha20-poly1305`; Aufbewahrung 10 letzte, 14 täglich, 8 wöchentlich, 12 monatlich, 3 jährlich |
| **Empfänger** | SFTP-Käfig (Sicherungskonto je Richtung, nur Schlüssel in `/etc/ssh/sicherung/<konto>.keys`, nur `/kopia`); Schutz gegen eine übernommene Gegenstelle: auf einem Btrfs-Empfänger stündliche schreibgeschützte btrbk-Snapshots des Empfangsordners (6 Monate); auf einem ext4-Empfänger gibt es keine Snapshots |
| **Überwachung** | Pulse `[[checks.backup.path]]` (Spur ≤ 30 h, Stichprobe ≤ 8 Tage, Änderungsmenge), Portal-Seite „Sicherung“ aus der Chronik |
| **Ressourcen** | DS213j: Kopia ~170 MB RAM, begrenzt Tunnel + Kopia auf etwa 3,4 MB/s (kein NEON/AES) |

## Sicherungstunnel (WireGuard)

| | |
|---|---|
| **Zweck** | Einziger Weg zwischen den Standorten: DS213j `wg-nas1` 10.213.218.2/30 ↔ DS218+ `wg-nas2` 10.213.218.1/30, UDP 51820, Keepalive 25 s, die DS213j baut auf |
| **Einrichtung** | Einrichtungsskript je Gerät: auf der DS218+ eigene nft-Tabelle, SSH-Sperre für Tunnelkonten, UPnP-Freigabe; auf der DS213j `tunnel-endpunkt.timer` und das Sicherungskonto |
| **Firewall** | feste Regeln + **leere Kette `zugang`**, die das Portal über `/etc/ananas/tunnel-zugang.nft` füllt (`ananas-tunnel-zugang.service` lädt sie beim Start); DS218+: eigene nft-Tabelle, DS213j: eigene Kette in `/etc/nftables.conf` in `/etc/nftables.conf` |
| **Drossel** | `tunnel-drossel@<wg>.timer` alle 5 min: Gegenstelle im selben LAN → ungebremst, sonst `tbf` auf 50 % (tagsüber) bzw. 80 % (1–6 Uhr) der vom Router gemeldeten Upload-Rate; `/etc/default/tunnel-drossel` |
| **Geheimnisse** | `/etc/wireguard/wg-*.key` (0640 root:systemd-network), nur auf dem Gerät |
| **Prüfen** | `sudo wg show`, `sudo nft list ruleset`, `tc qdisc show dev wg-nas1` (DS218+: `wg-nas2`) |

## Eigene Paketquelle „AnaNAS“

Signiertes APT-Repository, damit unsere Pakete genauso automatisch kommen wie Debian-Updates.

| | |
|---|---|
| **Server** | nginx auf der DS218+, Port 8099, Verzeichnis `/var/www/ananas-apt` (Besitzer `alice`), nur LAN, das Gerät selbst und 10.213.218.2 |
| **Inhalt** | `nasportal`, `nasmelder`, `luefter`, `ananas-chronik` (laut `ananas.pref`), `ds213j-stufe1`, `ds213j-module-<kver>`; je Paket und Architektur die drei neuesten Fassungen; `Release` mit Origin/Label `AnaNAS`, `InRelease` + `Release.gpg`, Schlüssel ed25519 |
| **Pflege** | Skript `apt-repo.sh` (bauen, prüfen, hochladen); Version erhöhen und Changelog schreiben vorher |
| **Client** | `ananas.sources`, `kopia.sources`, `ananas.pref` (Priorität 1 für alles außer den Eigenpaketen), `55ananas-repo` (unattended-upgrades erlaubt Origin `AnaNAS` und Site `packages.kopia.io`), `ananas-repo-pruefen.timer` (stündlich) |
| **Takt** | `apt-daily.timer` und `apt-daily-upgrade.timer` stündlich; Neustart bei Bedarf 04:30 |

## App-Gateway (nginx)

Zweck, Konfiguration (`[gateway]`), Modi (`port`, `host`), Fehlerseiten, Rate-Limits: [Gateway](../admin/gateway.md).
Komponente im Portal (`internal/gateway`, Seite „Gateway“, CLI `nasportal gateway …`); nginx selbst läuft als normaler Dienst. Erzeugt `/etc/nginx/sites-available/ananas-gw-<id>.conf` aus einer festen Vorlage (Name nur aus der geprüften Kennung), prüft Zertifikat und `nginx -t`, bei Fehler Rücknahme. Zustand `/var/lib/nasportal/gateway.json`, Logs `/var/log/nginx/gateway-<id>.log`. Katalog-Apps lauschen hinter dem Gateway nur auf `127.0.0.1:<Port + port_offset>`. Fehlerseiten mit Dienstzustand (`gateway-pages/<id>/state.json`), optionale nft-Tabelle `gw_vm` (Direktzugriff auf VMs sperren, `gateway.direct_file`) und der lesende Import vorhandener nginx-Seiten gehören ebenfalls dazu.

## OIDC-Anbieter im Portal

Teil des Web-Dienstes (`internal/oidc`, `internal/server/oidc.go`); aktiv, sobald `[oidc] issuer` gesetzt ist. Clients (Immich, Arcane, Paperless, Home Assistant mit `hass-oidc-auth`, öffentlicher Client `projekte`) und Geheimnisse in `/etc/nasportal/oidc/<id>.secret` (`root:nasportal 0640`). Codes und Zugriffstoken liegen nur im RAM (höchstens 5000 Codes, 20000 Token), der Signierschlüssel in `server.state_dir`. Einrichtung: [Zentrale Anmeldung](../admin/oidc.md), Zugriffsregeln je App: [App-Zugriff](../admin/app-access-policy.md).

## App-Katalog

Vorlagen `meta.toml` + `compose.yaml` je App unter `/usr/share/nasportal/catalog/<id>/` (Paket; sonst eingebaute Kopie), installierte Apps unter `/volume1/docker/<id>/` mit Markierung `.nasportal-catalog.json`. Installation, Entfernen, Anpassung (SSO, lokale Anmeldung aus), Aktualisierung: [Katalog anpassen](../admin/katalog-anpassung.md). Alle Vorlagen: fester Image-Tag (kein `latest`), `restart: unless-stopped`, Speicherlimit, kein `privileged`, kein `network_mode: host`, kein Docker-Socket.

## Selbst-Update DS218+

| | |
|---|---|
| **Zweck** | Neuer Kernel als **Kandidat** mit genau einem Startversuch; Rückfall bewährt → Wiederherstellungspunkt der Wurzel (Btrfs-Snapshot `@snapshots/vor-update-<zeit>`) → Vorgänger → RAM-Rettungssystem |
| **Programm** | `ds218plus-selbst-update status/quittieren/entsperren/frist-aus`, `ds218plus-flash-sync` (Kernel-Hook), `ds218plus-start-ok`, `ds218plus-startfrist` |
| **Zustand** | `/debian/grubenv`, `/debian/gesperrt`, `/debian/ereignisse` auf dem Boot-Flash (p2); `/run/ds218plus/startversuch` (2 = Rückfallstart); Meldung `/run/ananas/selbst-update.json` |

## Stufe 1 und Selbst-Update DS213j

| | |
|---|---|
| **Zweck** | Der Flash (U-Boot-Bereiche `zImage` und `rd.gz`) enthält nur **Stufe 1**: schlanker Mainline-Mainline-Kernel + Startsystem. Sie setzt `md2` → LVM `vg1/volume_1` zusammen (die Systemarrays md0/md1 werden **nie** angefasst) und startet `@neuessystem/system.img` als Loop-Wurzel (Direktstart) |
| **Rettung** | nach 3 Fehlstarts (Startzähler) Rettungsmodus: DHCP, dropbear Port 22 (nur Schlüssel), Shell auf ttyS0, kein Neustart |
| **Selbst-Update** | Kernel A/B per kexec: Kandidat genau einmal, dann bewährt, sonst automatisch zurück und gesperrt; Wurzel mit Wiederherstellungspunkt `system-vorher.img` (Kopie in Stufe 1, Übernahme nach bestätigtem Start). Meldung `/run/ananas/selbst-update.json`; Befehle `ds213j-selbst-update …` |
| **Pakete** | `ds213j-stufe1` (legt Kandidat und neue Stufe 1 nur **bereit**; Flashen bleibt `ds213j-stufe1-flashen`), `ds213j-module-<kver>` (je Kernel ein Paket, `NeverAutoRemove`) |

## Notfallpaket

Verschlüsseltes Archiv auf dem Rechner des Betreibers mit allem, was sich nach einem Totalverlust nicht aus den Geräten herstellen lässt: Kopia-Repository-Passwörter, LUKS-Wiederherstellungsschlüssel und Schlüssel externer Sicherungsplatten. Die Passphrase kennt nur der Betreiber; das Archiv selbst darf an einem zweiten Ort (z. B. Cloud-Speicher) liegen, weil es verschlüsselt ist. Es wird mit einem Skript neu erzeugt, wenn sich eines der Geheimnisse ändert. Wo Passwörter hineingehören: [Sicherung](../admin/backup-guide.md), [Cloud-Sicherung](../admin/cloud-backup.md); Wiederherstellung: [Wiederherstellungsprobe](../admin/restore-test.md).

## Weitere Dienste (kurz)

| Dienst | Gerät | Hinweis |
|---|---|---|
| Samba | beide | DS218+: Freigaben (SMB 2.0 aufwärts, kein SMB1), `smb.conf` von Hand (kein OMV), `freigaben.conf`/`freigaben.d/` vom Portal verwaltet; DS213j: Windows-Freigabe, `backup`, `smbd`/`nmbd` mit Vorrang (`CPUWeight=1000`, `Nice=-5`) |
| btrbk | DS218+ | stündlich Snapshots unter `/volume1/.snapshots`, `snapshot_preserve_min latest`, Anzeige im Portal und als „Vorherige Versionen“ |
| Docker-Apps | DS218+ | Paperless (8777), paperless-ai (3000), BrotherScan (Host-Netz), Immich (2283), Arcane (5002), FileBrowser Quantum (127.0.0.1:8090 hinter nginx 5003), teddycloud (macvlan .210); Daten unter `/volume1/docker` |
| libvirt | DS218+ | VM `homeassistant` (feste MAC, .147, Netzkarte fest auf PCI 00:03.0, nicht ändern) |
| Cockpit | DS218+ | Port 9090 mit SSO über das Portal (`pam-token`) |
| certbot | DS218+ | `nas.example.org` (Let's Encrypt, Erneuerung per `certbot.timer`), Port 80 öffnet die DS218+ für die Prüfung selbst per UPnP |
