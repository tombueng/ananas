# Befehlszeilen-Referenz

Alle Unterbefehle der vier Programme **nasportal**, **ananas-chronik**, **ananas-appupdate** und **nasmelder (Pulse)** sowie der Hilfsprogramme
`luefter`, `ananas-backup`, `kopia-run`, `kopia-sizes`. Quelle sind die `main.go`-Dateien und Skripte; Hilfetexte und
Meldungen der Programme sind englisch.

Rechte: „root“ heißt `sudo`. Die Programme sind statische Go-Dateien (amd64 und armhf).

## nasportal

```
nasportal [--config FILE] [--mock] [--state-dir DIR] [--http ADDR] [--https ADDR|off]     Web-Dienst
nasportal helper [--config FILE]                                                           Root-Helfer
nasportal <Unterbefehl> …
```

Vorgabe der Konfiguration: `/etc/nasportal/config.toml`. Unterbefehle, die Geheimnisse oder Systemdateien berühren, laufen nur als root.

| Befehl | Wer | Zweck |
|---|---|---|
| *(ohne Unterbefehl)* | Benutzer `nasportal` (Unit `nasportal.service`) | Web-Dienst. `--mock` simuliert eine DS218+ mit Testdaten (Konten `admin`/`admin`, `gast`/`gast`; ohne Rechte, ohne Verbindung zu anderen Geräten); `--state-dir`, `--http`, `--https` überschreiben die Konfiguration (`--https off` schaltet TLS ab). Exit 2 bei Konfigurationsfehler, 1 bei Start-/Laufzeitfehler |
| `helper [--config FILE]` | root (Unit `nasportal-helper.service`) | Privilegierter Helfer: Socket `[helper] socket`, Whitelist der Operationen, Prüfung der Gegenstelle per `SO_PEERCRED`. Führt `virsh`/`virt-clone` für VM-Snapshots und Klone nur mit festen Verben aus (kein Zurücksetzen). Quoten: `btrfs quota`/`qgroup` nur mit festen Verben (`quota.status`, `quota.enable`, `quota.limit`, `quota.unlimit`). Räumt täglich alte Sicherungssätze auf und nimmt unbestätigte Netzwerk- und Tunneländerungen beim Start zurück |
| `power status [--json]` | jeder (root für RAPL und Platten) | Energieübersicht wie die Seite *Energie*: Leistung, Aufstellung, Verbraucher, Platten, Fähigkeiten, Schlafprüfung (nur Lesen, weckt keine Platte) |
| `power apply <Profil> [--trial]`, `revert`, `confirm`, `reset` | root | Profil anwenden (mit `--trial` Probe nach `[power] trial_minutes`) / letztes zurücknehmen / Probe bestätigen / alles auf die Werte vor dem ersten Profil. Alles braucht `[power] enabled = true`. Der Helfer startet diese Befehle in eigenen Units (`systemd-run`) |
| `power restore` | root | beim Start: das bestätigte Profil (oder `default_profile`) wieder anwenden; ein unbestätigtes wird verworfen (Beispiel-Unit `packaging/nasportal-power.service.example`) |
| `power wol --set g\|d`, `power wake <Peer \| MAC> [Broadcast]` | root, `wake` jeder | Wake-on-LAN dieses Geräts setzen / Magic Packet senden |
| `power sleep [--scheduled] [--mode suspend\|poweroff] [--wake HH:MM \| --wake-in MIN] [--force] [--dry-run] [--settle S]` | root | prüfen, RTC-Weckalarm setzen, schlafen. `--scheduled` (Schlafplan) wartet bis `defer_minutes` auf Verhinderer; `--dry-run` prüft nur (Exit 3 bei Verhinderung); `--force` übergeht weiche Gründe (nie im Zeitplan). Exit 3 bei „verhindert“ oder Fehler |
| `power inhibit <Name> <Grund> -- <Befehl …>` | root | Befehl ausführen und das Gerät währenddessen wachhalten (Wachhalte-Datei) |
| `check-config [DATEI]` | jeder | Konfiguration laden und prüfen, Warnungen ausgeben, `OK`; Exit 1 bei Fehlern. Vorgabe-Datei wie oben |
| `example-config` | jeder | kommentierte Beispielkonfiguration auf `stdout` |
| `version`, `--version`, `-v` | jeder | Version |
| `selftest [--config FILE]` | root | alle Live-Datenquellen einmal abfragen und als JSON ausgeben (ohne Anmeldung; benutzt den Helfer-Socket wie der Web-Dienst). Zum Prüfen einer frischen Installation |
| `totp-reset [--config FILE] <user>` | root | zweiten Faktor eines Benutzers entfernen (Gerät und Wiederherstellungscodes verloren); Eintrag `totp.reset` im Änderungsprotokoll. `--config` muss das **erste** Argument sein |
| `passkey-reset [--config FILE] <user>` | root | alle Passkeys eines Benutzers entfernen (Geräte verloren); Eintrag `passkey.reset` im Änderungsprotokoll. `--config` muss das **erste** Argument sein |
| `totp-code <base32-Geheimnis>` | jeder | Entwicklungshilfe (Mock-Modus): aktueller Code zu einem Geheimnis |
| `access-reset [--config FILE] <user>` | root | Notweg ohne Portal: Benutzer darf sich wieder von jeder Herkunft anmelden (auditiert) |
| `oidc-client-secret [--config FILE] [--force] <client-id>` | root | Geheimnis für einen `[[oidc.clients]]`-Eintrag erzeugen, nach `secret_file` schreiben (`root:<allowed_group> 0640`) und **einmal** anzeigen; ein vorhandenes ersetzt nur `--force`. Nicht für `public = true` |
| `catalog postrun [--config FILE] [--local-off / --local-on] [--enforce] <app>` und `catalog postrun --all` | root | Anpassung installierter Katalog-Apps (SSO, Zeitzone, Sprache, Telemetrie) erneut ausführen; sicher wiederholbar. `--local-off` schaltet die lokale Anmeldung aus (wird gemerkt), `--local-on` wieder ein; `--enforce` nimmt an, was der Anpasser sonst verweigert. Siehe [Katalog anpassen](../admin/katalog-anpassung.md) |
| `catalog status [--config FILE] [<app>]` | root | Zustand der Anpassung |
| `gateway apply [--config FILE] <app>` | root | Katalog-App hinter das nginx-Gateway legen (HTTPS auf dem bisherigen Port, App auf `127.0.0.1:<Port+Offset>`) |
| `gateway remove [--config FILE] <app>` | root | zurück auf den direkten Port |
| `gateway status [--config FILE]` | root | Dienste, Adressen, Zustand, Zertifikate. Siehe [Gateway](../admin/gateway.md) |
| `gateway states [--config FILE]` | root | alle Dienste anfragen und den Zustand der Fehlerseiten (`state.json`) auffrischen |
| `gateway direct-block preview\|apply\|confirm\|revert\|restore [--config FILE]` | root | optionale nft-Sperre des Direktzugriffs auf VMs: `apply` lädt mit automatischem Rückfall (90 s), `confirm` behält, `revert` nimmt zurück, `restore` lädt den bestätigten Stand (Start), `preview` druckt die Regeln |
| `guard status\|preview\|apply\|confirm\|revert\|off\|restore\|scan [--config FILE]`, `guard ban <Adresse> [Minuten]`, `guard unban <Adresse>` | root | Firewall mit automatischer Sperre (nft-Tabelle `inet ananas_guard`, Vorgabe aus): `apply` lädt mit Rückfall-Timer, `confirm` behält, `revert` (auch vom Timer gerufen) nimmt zurück, **`off` ist der Notaus** (löscht die Tabelle, auch bei kaputter Konfiguration), `restore` lädt den bestätigten Stand beim Start (nichts, wenn aus), `scan` liest einmal das SSH-Journal. Siehe [Firewall](../admin/firewall-guard.md) |
| `tunnel-prepare [--config FILE]` | root | ältere Tunnel-Firewall um die leere Kette `zugang` und den `jump` ergänzen (gleich wie der Knopf „Jetzt einrichten“) |
| `pam-token [--config FILE] [--aud cockpit]` | PAM (`pam_exec`, `expose_authtok`) | prüft, ob das „Passwort“ ein gültiges Portal-Token für `PAM_USER` ist (Cockpit-Anmeldung); gibt nichts aus, Exit 0 = gültig |
| `file` | **intern**, vom Helfer als angemeldeter Benutzer gestartet | eine Dateioperation des Dateimanagers |
| `run-upgrade --exit-file F` | **intern**, vom Helfer per `systemd-run` | `apt-get update` und `dist-upgrade` außerhalb des Helfers |
| `tunnel-rollback [--config FILE] <id>` | **intern**, Timer des Helfers | nicht bestätigte Änderung des Tunnelzugangs zurücknehmen |
| `net-rollback [--config FILE] <id>` | **intern**, Timer des Helfers | nicht bestätigte Netzwerkänderung zurücknehmen |

Die **internen** Befehle nicht von Hand aufrufen. Ein hängender Rollback-Timer zeigt sich mit `systemctl list-timers 'nasportal-*'`.

## ananas-chronik

```
ananas-chronik [--config FILE] [--container-names FILE] <Befehl>
```

Vorgabe der Konfiguration `/etc/ananas-chronik/config.toml`. Aufruf als root oder Mitglied der Gruppe `ananas-chronik` (Socket 0660).

| Befehl | Zweck |
|---|---|
| `run` | Dienst (Unit `ananas-chronik.service`) |
| `token new NAME` | Token für eine Fremd-App anlegen; wird **einmal** angezeigt. Das Token darf nur Serien/Ereignisse mit dem Präfix `app.<NAME>.` schreiben und lesen (TCP, Bearer) |
| `token list` | Tokens (Namen) auflisten |
| `token delete NAME` | Token löschen |
| `api METHOD PATH [JSON]` | beliebigen Aufruf über den Socket absetzen, z. B. `ananas-chronik api GET /v1/backups`; Antwort auf `stdout` |
| `version` | Version |

Option `--container-names`: Datei mit Containernamen, Vorgabe `/run/ananas-chronik-namen/container.tsv`.
Antwort „service not reachable“ heißt: Dienst läuft nicht oder fehlende Gruppenrechte. Schnittstellen: [API der Chronik](#schnittstelle-der-chronik).

### Schnittstelle der Chronik

Über den Socket voller Zugriff, über TCP (`127.0.0.1:8790`) nur mit Token. Zeiten in Unix-Sekunden, Fehler `{"error": …}`.

| Aufruf | Zweck |
|---|---|
| `POST /v1/points` | Messwerte schreiben (`{"points":[{"series","t","value"}]}`) |
| `GET /v1/series?prefix=` | Serien auflisten |
| `GET /v1/points?series=&from=&to=&step=` | Werte, höchstens ~600 Punkte je Serie |
| `POST /v1/events` | Ereignis schreiben (`{"kind","t","data"}`) |
| `GET /v1/events?kind=&from=&to=&limit=` | Ereignisse |
| `GET /v1/backups` | Sicherungsaufträge, Fortschritt, Tempo, Drossel (nur Socket) |
| `GET /v1/updates` | Update-Verlauf (nur Socket) |
| `GET`, `PUT /v1/retention` | Aufbewahrung (nur Socket) |
| `GET`, `POST`, `DELETE /v1/tokens` | Tokens (nur Socket) |

Grenzen je Token siehe [Konfiguration](config.md#ananas-chronik).

## ananas-appupdate

```
ananas-appupdate [-config FILE] <Befehl>        (Vorgabe /etc/ananas-appupdate/config.toml)
```

Läuft als root, nur wo Docker läuft. Units: `ananas-appupdate.timer` (täglich 03:30 mit bis zu 20 min Streuung) → `ananas-appupdate.service`; `ananas-appupdate-fortsetzen.service` beim Start, wenn ein Journal liegt.

| Befehl | Zweck |
|---|---|
| `run [Projekt…]` | prüfen und je Modus (`auto`, `notify`, `off`) aktualisieren, mit Wiederherstellungspunkt und automatischem Rückfall |
| `check [Projekt…]` | nur ansehen, was passieren würde; ändert nichts |
| `resume` | ein unterbrochenes Update (Absturz, Stromausfall) zurücknehmen |
| `unlock <Projekt>` | eine nach Fehlschlag gesperrte Version wieder zulassen |
| `status` | letzte Statusdatei (`/run/ananas/app-update.json`) ausgeben |
| `version` | Version |


## nasmelder (Pulse)

```
nasmelder [--config FILE] <Befehl> [Optionen]        (Vorgabe /etc/nasmelder/config.toml)
```

| Befehl | Zweck |
|---|---|
| `run` | Dienst (`nasmelder.service`): prüft alle `interval` (5 min), meldet Zustandswechsel, schreibt `state.json`; `--once` = ein Durchlauf |
| `check` | einmal prüfen und ausgeben, **nichts senden, nichts speichern**; `--json`, `-v` |
| `test-ntfy`, `test-mail` | Testnachricht über den Kanal (auch bei `enabled = false`) |
| `test-channel NAME` | Testnachricht über `ntfy`, `mail`, `webhook` oder `syslog` |
| `example-config` | kommentierte Beispielkonfiguration |
| `version`, `help` | Version bzw. Hilfe |

Optionen für alle: `--config FILE` (auch `-c`), `--testdata DIR` (aufgezeichnete Testdaten statt des echten Systems), `--debug`.
Exit-Code von `check` (wie Nagios): 0 = OK/Info, 1 = Warnung, 2 = kritisch, 3 = Fehler. Nach Konfigurationsänderung `systemctl reload nasmelder`.

Hilfsprogramme im Paket `nasmelder` (`/usr/lib/nasmelder/`): `kopia-run`, `kopia-sizes`, `startmarke start|stop` (Unit `nasmelder-startmarke.service`), `ananas-backup` und der Verweis `ananas-sicherung`.

## ananas-backup, kopia-run, kopia-sizes

| Programm | Aufruf | Zweck |
|---|---|---|
| `ananas-backup` | `pause <job>`, `resume <job>`, `list [job]` | Kopia-Auftrag anhalten und sperren (Zeitplan, Fortsetzen nach Neustart) bzw. wieder freigeben und, falls unterbrochen, starten. Als root (außer `list`). Exit 1 = nicht root, 2 = unbekanntes Verb oder Auftrag. Pausen über 24 h meldet Pulse als Warnung |
| `kopia-run <job> <quelle>…` | von der Unit `kopia-<job>.service` | `kopia snapshot create` unter `script`; schreibt `/run/kopia/kopia-<job>.progress|.source|.run.json` und `/var/lib/kopia/<job>.history|.runs` |
| `kopia-sizes <job> <quelle>…` | im Hintergrund | Größe der Quellen per `kopia snapshot estimate` nach `/var/lib/kopia/<job>.sizes` |

## luefter

```
luefter [-c /etc/luefter.toml] [BEFEHL]        (Vorgabe: dienst)
```

Die Befehle sind deutsch: `dienst [-trocken]`, `pruefen`, `profil [NAME]` (`leise`, `normal`, `kuehl`, `voll`), `status`,
`notfall` (Lüfter voll, für `ExecStopPost`), `simulieren [-profil … -umgebung … -dauer … -alle … -ruht]`, `version`. Signale: `HUP` Konfiguration neu laden, `USR1` Statuszeile ins Protokoll.

## Weitere Werkzeuge auf den Geräten und im Projekt

| Werkzeug | Ort | Zweck |
|---|---|---|
| `ds213j-selbst-update status / zustand / wiederherstellungspunkt --jetzt / kandidat / entsperren <kennung> / pakete` | DS213j | Selbst-Update: Überblick, JSON, Wiederherstellungspunkt der Wurzel, Kernel-Kandidat, Sperren aufheben |
| `ds213j-stufe1-flashen status / probestart [--ja] / flashen [--ja] / aufraeumen` | DS213j | neue Stufe 1 prüfen, per kexec erproben, in den Flash schreiben (Rückfallsicherungen eingebaut) |
| `stufe1 status / protokoll / weiter` | Rettungsshell der DS213j | Zustand, Protokoll, Rettungsmodus verlassen |
| `ds218plus-selbst-update status / quittieren / entsperren / frist-aus` | DS218+ | Selbst-Update der Startkette |
| `ds218plus-portfreigabe liste` | DS218+ | UPnP-Portfreigaben des Routers (z. B. UDP 51820); bei `upnpc` manchmal Antwort 714 trotz bestehender Freigabe: mit `upnpc -l` prüfen | – das Portal zeigt und schaltet sie auch ([Portfreigaben](../admin/port-forwards.md)), das Skript bleibt für IPv6-Pinholes und als Rückfall |
| `systemctl start\|stop ananas-client-backup.service` | DS218+ | Kopia-Server der PC-Sicherung (sonst durch das Portal gesteuert, nie beim Hochfahren; [PC-Sicherung](../admin/client-backup.md)). Auf den PCs erzeugt das Portal die Einrichtungsskripte; es gibt dafür keinen eigenen Befehl in `nasportal` |
| `ananas-cloud-backup test\|setup\|disable [forget]` | DS218+ (root; installiert als `/usr/lib/ananas/ananas-cloud-backup`) | Cloud-Sicherung ([Cloud-Sicherung](../admin/cloud-backup.md)): `test` verbindet mit einer Wegwerf-Konfiguration und gibt `RESULT=` aus, `setup` legt Repository, Auftrag `cloud` und Timer an, `disable` entfernt Auftrag und Timer (Passwort und Daten bleiben; `forget` löscht auch die Zugangsdaten). Eingaben nur über die Umgebung (`CLOUD_*`, `AWS_*`, `REPO_PASSWORD`), nie als Argumente; wird vom Helfer des Portals gestartet. Exit 2 ungültige Eingabe, 3 SSH-Schlüssel fehlt, 4 kein Repository, 5 Passwort fehlt oder falsch, 6 Speicher nicht erreichbar |
| `tunnel-drossel` (`tunnel-drossel@<wg>.timer`) | beide | Upload-Drossel des Tunnels, alle 5 min |
