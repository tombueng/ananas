# Admin-Handbuch

Dieses Handbuch beschreibt Installation, Konfiguration und Betrieb des Portals (`nasportal`) auf Debian 13 (Aufbau: [Aufbau des Portals](../architektur.md)). Das Gesamtsystem mit beiden Geräten steht im [Überblick](../architecture/overview.md), Fehlersuche und Handgriffe im Alltag in der [Fehlersuche](troubleshooting.md).

!!! note "Wegweiser"
    Verbindlich für die einzelnen Themen sind:

    | Thema | Seite |
    |---|---|
    | Installation auf PC, Raspberry Pi u. a. | [Installation](installation.md) |
    | alle Konfigurationsschlüssel mit Vorgabe und Prüfung | [Konfiguration](../reference/config.md) |
    | alle Routen | [API-Routen](../reference/api.md), Beispiele: [API mit Beispielen](../api.md) |
    | Befehle der Programme | [Befehlszeile](../reference/cli.md) |
    | Fehlersuche (Symptom, Ursache, Befehl, Abhilfe) | [Fehlersuche](troubleshooting.md) |
    | Sicherung zwischen zwei Standorten | [Sicherung (Kopia)](backup-guide.md), [Wiederherstellungsprobe](restore-test.md) |
    | Was ist wie geschützt? (eine Übersicht über alle Daten und Ziele) | [Schutz-Übersicht](protection-overview.md) |
    | PCs und Macs sichern | [PC-Sicherung (Kopia-Server)](client-backup.md) |
    | Zweites Ziel in der Cloud (S3, B2, Wasabi, SFTP, rclone) | [Cloud-Sicherung](cloud-backup.md) |
    | App-Katalog, SSO, Gateway | [App-Katalog](catalog.md), [Katalog anpassen](katalog-anpassung.md), [Gateway](gateway.md) |
    | zentrale Anmeldung, Zugriffsregeln je App | [OIDC](oidc.md), [Zugriff auf Apps](app-access-policy.md) |
    | Mandanten (eigene Bereiche mit Nutzern und Grenzen) | [Mandanten](tenants.md) |
    | Websites (statisch, PHP, Python, Node, Java in Containern) | [Websites](hosting.md) |
    | Ordner mit Cloud-Speichern abgleichen (rclone: S3, Drive, OneDrive, Dropbox, WebDAV, SFTP) | [Cloud-Sync](cloud-sync.md) |
    | Freigaben per SFTP von außerhalb (eigene Konten, nur lesen oder schreiben) | [SFTP-Zugang](sftp.md) |
    | Benachrichtigungen | [Pulse-Kanäle](pulse-channels.md) |
    | Handy (Installation, Schnellstatus) | [PWA](pwa.md) |

## Funktionsumfang (Überblick)

| Bereich | Inhalt |
|---|---|
| Oberfläche | Desktop-Oberfläche (Fenster, Taskleiste, Widgets, Themes), Task-Manager, Cockpit ohne zweite Anmeldung, Assistenten (Zertifikate, Portfreigaben, Sicherungspartner, Handy-VPN), Ersteinrichtung |
| Dateien | eigener **Datei-Explorer** (Zugriff mit der Linux-Identität des Benutzers, Papierkorb, Zeitreise, Vorschaubilder), Sicherungsseite mit Chronik, Update-Verlauf, Leistungsverlauf bis 1 Jahr |
| Anmeldung | **Anmeldedienst** (OIDC-Clients im Portal verwalten), Zugriffsregeln je App (`allowed_users`, `mfa`, `mfa_origins`, Schritt „step-up“ zum Einmalcode), Anmeldeherkunft je Benutzer |
| Apps | App-Katalog mit Anpassungssystem (SSO), **App-Gateway** (nginx vor Apps und VMs: HTTPS, Netze je Dienst, Fehlerseiten, Limits; `nasportal gateway apply\|remove\|status`) |
| Tunnel | **Tunnelzugang** der Station in drei Stufen mit Bestätigung und Rückfall, „Tunnel-Firewall vorbereiten“ (`nasportal tunnel-prepare`) |
| Bezeichner | alle Bezeichner sind **englisch** (API-Pfade, Felder, Konfigurationsschlüssel, Befehle, Dateinamen); `PUBLIC_URL` setzt das Gateway |

Dazu kommen Pulse (nasmelder: Kanäle Webhook und Syslog, Prüfung `restore_test`), die Chronik (`ananas-chronik`) und App-Updates (`ananas-appupdate`): siehe die Seiten oben. Einzelheiten stehen im Benutzerhandbuch.

## Voraussetzungen

| Paket | Wofür | Pflicht |
|---|---|---|
| Debian 13 (amd64) | Grundsystem | ja |
| `ds218plus-hw` | Hardware-Werte, Lüfter, LEDs (nur DS218+) | für die Hardware-Seite |
| `smartmontools` | SMART-Werte | empfohlen |
| `btrfs-progs` | Btrfs-Belegung | bei Btrfs |
| `docker-ce` oder `docker.io` | Container-Seite | optional |
| `libvirt-clients`, `libvirt-daemon-system` | VM-Seite | optional |
| `unattended-upgrades` | automatische Updates | empfohlen |

Fehlt eine Komponente, zeigt die betroffene Seite einen verständlichen Hinweis statt eines Fehlers.

## Installation

### Aus dem .deb-Paket

```
sudo apt install ./nasportal_<version>_amd64.deb      # 32-Bit-ARM: _armhf.deb
```

Das Paket

- legt den Systembenutzer und die Gruppe `nasportal` an,
- installiert `/usr/bin/nasportal`, die Units `nasportal.service` und `nasportal-helper.service`,
- legt `/etc/nasportal/config.toml` aus der Beispielkonfiguration an (wird bei Updates nicht überschrieben),
- startet beide Dienste.

Danach ist das Portal unter `https://<nas>:5001` erreichbar; `http://<nas>:5000` leitet dorthin um.

Auf den Geräten kommen `nasportal`, `nasmelder`, `ananas-chronik`, `ananas-appupdate` und `luefter` aus der eigenen APT-Quelle „AnaNAS“ (stündlich mit den Debian-Updates, siehe [Automatische Updates](auto-updates.md)); ein `.deb` von Hand ist nur für Tests oder eine Neuinstallation nötig.

### Von Hand (ohne Paket)

```
make                                   # baut web/dist und build/nasportal
sudo install -m 0755 build/nasportal /usr/bin/nasportal
sudo install -d -m 0755 /etc/nasportal
sudo sh -c 'nasportal example-config > /etc/nasportal/config.toml'
sudo adduser --system --group --home /var/lib/nasportal --no-create-home nasportal
sudo install -m 0644 packaging/nasportal.service packaging/nasportal-helper.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now nasportal-helper nasportal
```

### Prüfen

```
systemctl status nasportal nasportal-helper
journalctl -u nasportal -n 20      # zeigt u. a. den Zertifikats-Fingerabdruck
nasportal check-config             # Konfiguration prüfen, ohne etwas zu starten
```

## Aufbau: Web-Dienst und Root-Helfer

Das Portal läuft als **zwei Prozesse aus derselben Binärdatei**:

| Dienst | Benutzer | Aufgabe |
|---|---|---|
| `nasportal.service` | `nasportal` (ohne Rechte) | HTTPS, Oberfläche, Sitzungen, Lesen von `/proc`, `/sys`, `state.json`, `systemctl show` |
| `nasportal-helper.service` | `root` | feste Liste privilegierter Aktionen, erreichbar nur über `/run/nasportal/helper.sock` (Modus 0660, Gruppe `nasportal`) |

Der Helfer kennt genau diese Operationen und prüft jedes Argument selbst noch einmal:

| Operation | Was passiert |
|---|---|
| `auth.verify` | Passwort gegen `/etc/shadow` prüfen, Gruppen liefern |
| `hw.command` | eine Zeile `beep`, `led-test`, `auto` oder `fan 15..99` nach `/run/ds218plus/cmd` |
| `storage.smart` | `smartctl -j -a -n standby /dev/sdX` (nur ganze Laufwerke) |
| `storage.btrfs` | `btrfs filesystem usage -b <mount>` (nur echte Btrfs-Einhängepunkte) |
| `docker.list/action/logs` | Docker-API: auflisten, start/stop/restart, Protokoll lesen |
| `vm.list/action` | `virsh list/dominfo/start/shutdown/reboot` |
| `updates.status` | `apt-get -s dist-upgrade` (nur Simulation) und Protokoll von unattended-upgrades |
| `samba.status` | `smbstatus --json` (verbundene Clients; nur lesend, ohne Argumente) |
| `snapshots.list` | Namen der Unterverzeichnisse von `[snapshots] dir` aus der **eigenen** Konfiguration des Helfers (kein Pfad vom Aufrufer). Der Web-Dienst liest das Verzeichnis zuerst selbst und fragt den Helfer nur, wenn ihm die Rechte fehlen. |
| `journal.read` | `journalctl -u <unit> -n <1..1000> -o json` – nur für Units aus `[services].units` der Helfer-Konfiguration; bei `*.timer` zusätzlich die gleichnamige `*.service` |

Dazu kommen die Verwaltungsaktionen (vollständige Liste mit Prüfungen unten unter [Verwaltungsaktionen](#verwaltungsaktionen)) sowie Zeitleiste, VM-Konsolen, Meldungen und App-Katalog (siehe [Ressourcenverlauf, Zeitleiste, Konsolen, Katalog](#ressourcenverlauf-zeitleiste-konsolen-katalog)).

Der Helfer schreibt auch jeden **Anmeldeversuch**, der ihn erreicht, ins Änderungsprotokoll (Aktion `login`, Benutzername bereinigt, Ergebnis `ok` oder `error` mit Grund, z. B. „not in an admin group“; nie das Passwort). Versuche, die schon die Fehlversuchssperre des Web-Dienstes abweist, kommen nicht beim Helfer an und erzeugen keinen Eintrag.

Es gibt keine Operation zum Löschen, keine freien Befehle und keinen Dateizugriff mit frei wählbarem Pfad. Verbindungen von Prozessen, die weder root sind noch die Gruppe `nasportal` haben, lehnt der Helfer anhand der Socket-Credentials (`SO_PEERCRED`) ab. Ändernde Aktionen und Anmeldeversuche landen im Journal des Helfers.

!!! note "Ohne Helfer"
    Mit `socket = ""` im Abschnitt `[helper]` erledigt der Web-Dienst alles selbst. Dann muss er als root laufen. Das ist nur für Tests gedacht.

### Freigaben, Snapshots, Netzwerk, Protokolle

Alle vier Seiten sind **nur lesend**.

- **Freigaben:** Der Web-Dienst liest `/etc/samba/smb.conf` selbst (Debian: 0644). Parameter aus `[global]` gelten als Vorgabe für alle Freigaben, wie bei Samba. Synonyme (`writeable`, `browsable`, `public` …) werden erkannt; Druckerfreigaben ausgeblendet. Die Belegung ist die des Dateisystems (`statfs`), nicht der einzelnen Freigabe – `du` wäre auf dem J3355 zu teuer. Verbindungen liefert `smbstatus --json` über den Helfer (Samba ≥ 4.16). Time-Machine- und NFS-Schalter je Freigabe: [Time Machine und NFS](shares-timemachine-nfs.md).
- **Snapshots:** Verzeichnisnamen im btrbk-Format `<name>.<JJJJMMTT>[T<hhmm>[ss]][±hhmm][_N]`; Einträge ohne Zeitstempel (z. B. `lost+found`) werden gesondert gelistet. Ist `snapshots.dir` für den Benutzer `nasportal` nicht lesbar, fragt der Web-Dienst den Helfer.
- **Netzwerk:** aus `/sys/class/net`, `/proc/net/route`, `/proc/net/ipv6_route`, `/etc/resolv.conf`, `/run/systemd/resolve/resolv.conf` und `/run/systemd/netif/links/*` (zeigt die zuständige `.network`-Datei). Ausgeblendet werden Schnittstellen aus `[network] hide`.
- **Protokolle:** nur Units aus `[services].units`. Der Helfer prüft das gegen **seine** Konfiguration; ein manipulierter Web-Dienst kann also keine fremden Journale lesen.

Der Helfer braucht für `smbstatus` Schreibzugriff auf Samba-Lock-Verzeichnisse; die Unit erlaubt deshalb `ReadWritePaths=-/run/samba -/var/lib/samba -/var/cache/samba -/var/log/samba` (das `-` ignoriert fehlende Pfade). Prüfen auf dem NAS:

```
sudo nasportal selftest | jq '.shares.data.status, .snapshots.data.total, .logs'
```

## Verwaltungsaktionen

Grundregeln für alles, was etwas verändert:

- Nur der Root-Helfer führt Änderungen aus, immer mit Argumentlisten (`exec`), nie über eine Shell. Jeder Parameter wird im Helfer selbst geprüft (Whitelist, regulärer Ausdruck, Länge, Existenz).
- **Änderungsprotokoll:** `/var/log/nasportal/audit.log`, eine JSON-Zeile je Aktion: Zeit, Portal-Benutzer, IP, Aktion, Parameter (Passwörter als `***`), Ergebnis, ggf. Job-ID. Auch abgelehnte Versuche werden protokolliert.
- **Sicherungskopien:** Vor jeder Änderung an einer Konfigurationsdatei landet eine Kopie unter `/var/lib/nasportal-helper/backup/<zeitstempel>/<vollständiger Pfad>` (root, 0700). Sätze älter als `admin.backup_keep_days` (90) oder über `admin.backup_keep_sets` (200) hinaus werden gelöscht.
- **Prüfen vor Anwenden:** Samba-Änderungen müssen `testparm -s` bestehen, die Neustart-Uhrzeit muss in `apt-config dump` erscheinen – sonst wird die Sicherung zurückgespielt.
- **Hintergrund-Jobs** für lange Vorgänge; Ausgabe zusätzlich unter `/var/log/nasportal/jobs/<id>.log`. Je Ziel läuft höchstens ein Job (z. B. ein apt-Lauf, ein Scrub je Dateisystem).
- **Selbstschutz:** Niemand kann das eigene Konto sperren, löschen oder sich die Verwaltungsrechte entziehen; der letzte aktive Administrator bleibt immer erhalten.

| Aktion | Parameter | Prüfungen / Wirkung |
|---|---|---|
| `audit.read` | `lines` | letzte 1–5000 Einträge (nur lesend) |
| `job.list`, `job.get` | `id`, `from` | nur lesend |
| `accounts.list` | – | `/etc/passwd`, `/etc/group`, `/etc/shadow` (nur Sperrstatus), `pdbedit -L -w` |
| `user.create` | `user{name, full_name, password, groups, ssh}` | Name `^[a-z_][a-z0-9_-]{0,31}$`, nicht reserviert, nicht vorhanden; Name ohne `:`/`,`; Passwort ≥ 10, ohne Zeilenumbruch; Gruppen nur aus `assignable_groups` oder GID ≥ 1000. `useradd -u <nächste UID ≥ 1033> -g users -N -M -d /volume1/homes/<n> -s nologin|bash`, `chpasswd`, `smbpasswd -s -a`, Home-Ordner 0700 mit ACL `u:<n>:rwX,g:administrators:rwX` (+ Default-ACL), Link `/srv/samba-home/<n>`. Bei Fehler: Konto wird wieder entfernt. |
| `user.password` | `name`, `password` | nur UID 1000–65533; `chpasswd` + `smbpasswd -s -a`; gesperrte Konten bleiben gesperrt |
| `user.lock` | `name`, `lock` | nicht das eigene Konto, nicht der letzte aktive Admin; `usermod -L -e 1` + `smbpasswd -d` bzw. `usermod -U -e ""` + `smbpasswd -e` |
| `user.groups` | `name`, `groups[]` | Gruppen wie oben; eigene/letzte Adminrechte bleiben; nicht verwaltete Systemgruppen bleiben erhalten; `usermod -G` |
| `user.ssh` | `name`, `ssh` | `usermod -s /bin/bash|/usr/sbin/nologin` |
| `user.delete` | `name`, `confirm` (= name), `delete_home` | Schutzregeln wie Sperren; `smbpasswd -x`, `userdel` (ohne `-r`), Link entfernen; Home nur mit `delete_home` als Job `rm -rf --one-file-system -- /volume1/homes/<n>` (nur dieser Pfad, kein Symlink) |
| `group.create`, `group.delete` | `name` | Namen wie oben; Löschen nur GID ≥ 1000, nicht geschützt (administrators, users, sudo, docker, libvirt …), keine Hauptgruppe; `groupadd`/`groupdel` |
| `samba.manage_status`, `samba.migrate` | – | Aufteilung nur bei verstandenem Layout (kein zweites `[global]`, keine `include`-Zeilen, `freigaben.d` leer); `testparm -s` vorher = nachher, sonst Rücknahme |
| `share.create` | `spec`, `acl[]` | Name `^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$`, nicht reserviert, nicht vorhanden (Groß/Klein egal); Kommentar einzeilig ≤ 200; `valid users`/ACL-Namen müssen existieren. `btrfs subvolume create /volume1/<n>` (sonst `mkdir`), `root:users 2770`, ACL, Datei + Index, `testparm`, `smbcontrol all reload-config` |
| `share.update` | `spec` | nur Freigaben in `freigaben.d`; ändert nur die verwalteten Parameter (comment, browseable, read only, valid users, vfs objects, recycle:*, shadow:*, fruit:time_machine*), Synonyme werden ersetzt. Mit `spec.nfs` zusätzlich `/etc/exports.d/ananas-<name>.exports` und `exportfs -ra` (nur mit installiertem `nfs-kernel-server`, Clients als CIDR-Pflicht, kein `*`; bei Fehler Rückfall). Details: [Time Machine und NFS](shares-timemachine-nfs.md) |
| `share.preview` | `spec` | nur lesen: erzeugter Abschnitt und Exportdatei, schreibt nichts |
| `share.remove` | `name` | nicht `home`/`homes`; Datei + Index-Zeile entfernen, Daten bleiben |
| `share.delete_data` | `name`, `confirm` (= name) | keine Freigabe nutzt den Ordner, nicht homes/docker/home, Btrfs-Subvolume direkt unter `/volume1`; `btrfs subvolume delete` |
| `share.acl`, `share.set_acl` | `name`, `acl[{type,name,perm}]`, `recursive` | Typ user/group, Recht rw/r/none, Namen existieren; `setfacl -x`/`-m` auf den Freigabe-Ordner (inkl. Default-ACL); rekursiv als Job (`setfacl -R`, Default-ACL per `find -type d -exec setfacl`) |
| `snapshot.browse` | `snapshot`, `path` | Name im btrbk-Schema und vorhanden; Pfad ohne `..`, kein Symlink in den Pfadteilen; max. 3000 Einträge |
| `snapshot.restore` | `snapshot`, `path` | wie oben; Ziel neben dem Original als „Name (wiederhergestellt Datum)“, nie überschreiben; Job `cp --reflink=auto -a` |
| `snapshot.create` | `name` | Ordner muss Btrfs-Subvolume sein; `btrfs subvolume snapshot -r` nach `<dir>/<name>.<JJJJMMTTThhmm>[_n]` |
| `snapshot.btrbk` | – | Job `btrbk run` |
| `system.upgrade` | – | Job über `systemd-run` (`nasportal run-upgrade`: `apt-get update`, `apt-get -y dist-upgrade` mit `--force-confold`); läuft außerhalb des Helfers weiter |
| `system.power` | `action` reboot/poweroff | `systemctl reboot|poweroff` nach 3 s |
| `system.reboot_time` | `time` HH:MM | Sicherung, Zeile in `unattended_conf` ändern/ergänzen, Prüfung mit `apt-config dump`, sonst Rücknahme |
| `task.action` | `timer`, `action` run/enable/disable | nur Timer aus `[tasks].timers`; run = `systemctl start --no-block <Unit des Timers>` |
| `storage.scrub_status`, `storage.scrub` | `mount`, `action` start/cancel | nur echte Btrfs-Einhängepunkte; `btrfs scrub start|cancel|status` |
| `storage.smart_test` | `device`, `kind` short/long | nur ganze Laufwerke (`/dev/sdX`, `/dev/nvmeXnY`); `smartctl -t` |
| `storage.fstrim` | – | Job `fstrim -av` |
| `stacks.list`, `stack.action` | `name`, `action` up/down/restart/update | Stapel wird im Helfer neu gesucht (Ordner mit Compose-Datei direkt unter `[stacks].roots`, Symlinks müssen innerhalb bleiben); Job `docker compose -f … --project-directory … up -d|down|restart|pull+up -d` |

Die Helfer-Unit läuft nicht mit `ProtectSystem=strict` (Benutzer, Samba, ACLs und Compose brauchen Schreibzugriff), behält aber `NoNewPrivileges`, `PrivateTmp`, Kernel-Schutz und `MemoryMax=512M`. apt läuft in einer eigenen transienten Unit (`nasportal-upgrade-*`).

## Ressourcenverlauf, Zeitleiste, Konsolen, Katalog

### Ressourcenverlauf

Der Web-Dienst misst alle 2 s und bildet daraus **1-Minuten-Mittel (48 h)** und **15-Minuten-Mittel (30 Tage)**: CPU, RAM, Last, Netz je Schnittstelle, Lesen/Schreiben je Platte (`/proc/diskstats`), CPU- und Plattentemperatur sowie Lüfter (aus `state.json`, nur wenn aktuell) und die Belegung der Dateisysteme (einmal pro Minute, `statfs`). Die Werte liegen in festen Ringpuffern im RAM (float32, zusammen unter 1 MB) und werden **alle 10 Minuten** an Tagesdateien in `[history] dir` angehängt (`1m-JJJJMMTT.jsonl`, `15m-JJJJMMTT.jsonl`, je Schreibvorgang wenige KB) sowie beim Beenden des Dienstes. 1-Minuten-Dateien bleiben 3 Tage, 15-Minuten-Dateien 32 Tage. Beim Start werden sie wieder eingelesen; Lücken (NAS aus) bleiben leer. Kein Helfer nötig: `StateDirectory=nasportal` deckt `/var/lib/nasportal/history` ab.

### Ereignis-Zeitleiste

`GET /api/events?range=24h|7d` sammelt: Systemstarts (`journalctl --list-boots`, über den Helfer), apt-Läufe (`/var/log/apt/history.log` und `.1.gz`, liest der Web-Dienst selbst), btrbk-Snapshots je Tag und veraltete Freigaben, den Startversuchszähler (`/run/ds218plus/startversuch` = 2 → Rückfallstart), Anmeldungen und Änderungen aus dem Änderungsprotokoll (letzte 5000 Einträge), Container-Abstürze/OOM/Neustarts aus dem Docker-Ereignisprotokoll (nur seit dem letzten Docker-Start vorhanden) und aktuelle Warnungen von nasmelder. Das Ergebnis wird 60 s zwischengespeichert. Fällt eine Quelle aus, steht sie unter `errors`; der Rest kommt trotzdem.

### VM-Konsolen

- **VNC:** Der Web-Dienst baut die TCP-Verbindung zu `127.0.0.1:<port>` selbst auf und reicht sie als WebSocket an noVNC weiter. Port und Adresse ermittelt der Helfer aus `virsh dumpxml`; er akzeptiert **nur** VNC, das auf `127.0.0.1`/`::1` lauscht. In der Domain: `<graphics type='vnc' port='-1' autoport='yes' listen='127.0.0.1'><listen type='address' address='127.0.0.1'/></graphics>` (Standard von libvirt, wenn `vnc_listen` in `qemu.conf` nicht geändert wurde).
- **Serielle Konsole:** Der Helfer startet `virsh -c <uri> console --force <vm>` auf einem Pseudo-Terminal und leitet die Bytes über den Helfer-Socket an den Web-Dienst (einziger Datenstrom-Vorgang des Helfers). `--force` übernimmt eine laufende Konsolensitzung (z. B. in Cockpit). Im Gast muss eine Anmeldung auf `ttyS0` laufen (`systemctl enable --now serial-getty@ttyS0`; Home Assistant OS hat sie).
- Höchstens 4 Konsolen gleichzeitig; jede Öffnung steht im Änderungsprotokoll (`vm.display`, `vm.serial`). Endet die Portal-Sitzung, schließt der Web-Dienst die Konsole.

Hinter einem Reverse-Proxy brauchen die beiden Routen WebSocket-Weiterleitung, bei nginx z. B.:

```
location ~ ^/api/vms/[^/]+/(vnc|serial)$ {
    proxy_pass https://127.0.0.1:5001;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_set_header Host $host;
    proxy_read_timeout 1h;
}
```

### Meldungen (nasmelder)

Der Web-Dienst liest `[melder] status` (`/run/nasmelder/state.json`, Modus 0644) selbst. Die Einstellungsseite ändert über den Helfer **nur** die Kanäle in `[melder] config`: in `[ntfy]` die Schlüssel `enabled`, `url`, `topic`, `token_file`, `tags`, `click`, in `[mail]` `enabled`, `host`, `port`, `security`, `username`, `password_file`, `from`, `to`. Alle anderen Zeilen, Kommentare und Prüfungen bleiben unverändert; die Bearbeitung ist zeilenbasiert und wird nach dem Schreiben gegengeprüft (TOML gültig, Werte genau wie verlangt). Fehlt ein Abschnitt, wird er angehängt.

Geheimnisse gibt die API nie aus. Ein neues ntfy-Token bzw. SMTP-Passwort schreibt der Helfer in eine Datei im Ordner der Konfiguration (`/etc/nasmelder/ntfy-token`, `/etc/nasmelder/smtp-passwort` bzw. die dort schon eingetragene Datei), Modus 0600, root; „entfernen“ löscht nur solche Dateien in diesem Ordner. Danach `systemctl restart nasmelder.service`; ist die Unit 2 s später nicht `active`, werden Konfiguration und Geheimnisdateien aus der Sicherung zurückgespielt, nasmelder erneut gestartet und die letzten Journalzeilen gemeldet.

### App-Katalog

Vorlagen liegen in `[catalog] dir` (`/usr/share/nasportal/catalog/<id>/meta.toml` + `compose.yaml`, vom Paket installiert; fehlt der Ordner, nimmt das Portal die eingebaute Kopie). Jede Vorlage wird beim Laden geprüft: ID = Ordnername, festes Image-Tag (kein `latest`) und genau dieses Image in `compose.yaml`, alle Ports dort veröffentlicht, alle `${VAR}` in `meta.toml` definiert, nur bekannte Generatoren, einfache Ordnernamen. Fehlerhafte Vorlagen werden übersprungen und unter `error` gemeldet.

| App | Image | Port(s) | Daten in `<apps_dir>/<id>/` | Besonderheit |
|---|---|---|---|---|
| Jellyfin | `jellyfin/jellyfin:12.4` | 8096 | `config`, `cache` (UID 1000) | Mediathek `/volume1/video` (sonst `./media`) nur lesend |
| Vaultwarden | `vaultwarden/server:1.37.5` | 8085 | `data` | braucht HTTPS-Proxy; Registrierung danach abschalten |
| Stalwart Mail Server | `stalwartlabs/stalwart:v1.2.3` | 8080 (Web), 993/587/465 nur an der LAN-Adresse | `config`, `data` | Port 25 wird nicht veröffentlicht; Sicherung stoppt den Dienst; Bereitschaftsprüfung unter Netzwerk > E-Mail ([mail.md](mail.md)) |
| Syncthing | `syncthing/syncthing:2.1.7` | 8384, 22000/tcp+udp, 21027/udp | `data` (UID 1000) | GUI-Passwort beim ersten Aufruf setzen |
| OpenCloud | `opencloudeu/opencloud:9.1.1` | 9200 (https) | `config`, `data` (UID 1000) | Startpasswort von `admin` wird nach dem Installieren einmal angezeigt (nicht im Job-Protokoll) |
| Audiobookshelf | `ghcr.io/advplyr/audiobookshelf:2.38.0` | 13378 | `config`, `metadata`, `podcasts` | Hörbücher aus `/volume1/audiobooks` (sonst `./audiobooks`) |
| Uptime Kuma | `louislam/uptime-kuma:2.5.12` | 3001 | `data` | – |
| AdGuard Home | `adguard/adguardhome:v0.107.80` | 53 tcp/udp **nur auf der LAN-Adresse**, 3005 (Einrichtung), 8083 | `work`, `conf` | Installation nur mit bestätigtem Hinweis (DNS fürs ganze Netz) |
| Mealie | `ghcr.io/mealie-recipes/mealie:v3.31.0` | 9925 | `data` (UID 1000) | Erstanmeldung `changeme@example.com` / `MyPassword` |
| Stirling-PDF | `stirlingtools/stirling-pdf:3.5.0` | 8087 | `configs`, `logs`, `tessdata`, `pipeline` | ca. 1 GB RAM |
| Navidrome | `deluan/navidrome:0.64.2` | 4533 | `data` (UID 1000) | Musik aus `/volume1/music` (sonst `./music`) nur lesend |

Alle Vorlagen haben `restart: unless-stopped` und ein Speicherlimit; keine braucht `privileged`, `network_mode: host` oder den Docker-Socket.

**Installation** (`catalog.install`, Helfer): ID gültig und im Katalog; Hinweis bestätigt, falls verlangt; `apps_dir` vorhanden; `<apps_dir>/<id>` darf nicht existieren – außer mit der Markierung `.nasportal-katalog.json` einer entfernten Katalog-App (dann werden `.env` und Daten weiterverwendet, `compose.yaml`/`.env` vorher gesichert); kein gleichnamiges Compose-Projekt, das nicht vom Katalog stammt; keine Port-Kollision mit `reserved_ports`, lauschenden Sockets (`/proc/net/tcp*`, `udp*`; bei Bindung an eine Adresse nur Platzhalter oder dieselbe Adresse), veröffentlichten Container-Ports oder anderen installierten Katalog-Apps. Dann: Ordner 0750, Datenordner mit dem Besitzer aus `meta.toml`, `compose.yaml` 0644, `.env` 0600 mit erzeugten Werten (Zufallsgeheimnisse aus `crypto/rand`, Zeitzone, LAN-Adresse, Hostname, Ordner), Markierung; Job `docker compose -f … --project-directory … -p <id> --env-file … pull` und `up -d`.

**Entfernen** (`catalog.remove`): nur Ordner mit Markierung (sonst `403`). Ohne Löschen: `docker compose … down --remove-orphans`, Markierung „entfernt“, Daten bleiben. Mit Löschen zusätzlich Bestätigung = ID; direkt vor dem Löschen prüft der Job erneut, dass der Ordner genau `<apps_dir>/<id>`, kein Symlink und markiert ist.

### Systeminformation

`GET /api/system/info` liefert zusätzlich DMI-Daten (`/sys/class/dmi/id`; die Seriennummer liest der Helfer, weil `product_serial` nur für root lesbar ist) und den Startversuchszähler aus `[events] boot_attempt`.

### Helfer-Operationen (Verlauf, Konsolen, Katalog)

| Operation | Parameter | Prüfungen / Wirkung | Protokoll |
|---|---|---|---|
| `events.system` | `since` | `journalctl --list-boots -o json` (ohne Argumente vom Aufrufer außer der Zeit) und Docker-API `GET /events?since=…&until=jetzt` gefiltert auf `die`, `oom`, `restart`; nur lesend | – |
| `system.dmi` | – | liest `/sys/class/dmi/id/*`, Platzhalterwerte werden verworfen | – |
| `vm.display` | `name` | Name `^[A-Za-z0-9][A-Za-z0-9_.+-]{0,63}$`, VM läuft (`virsh domstate`), VNC-Adresse aus `virsh dumpxml` muss Loopback sein, Port 1–65535; liefert nur Adresse/Port | ja |
| `vm.serial` | `name` | wie oben; `virsh console --force` auf neuem Pseudo-Terminal; danach Datenstrom über die Socket-Verbindung, Ende beendet `virsh` (SIGTERM, nach 2 s SIGKILL) | ja |
| `melder.settings` | – | liest die Kanäle; Geheimnisse nur als „gesetzt ja/nein“ | – |
| `melder.save` | `channels` | Prüfungen siehe API; Sicherung, zeilenbasierte Änderung mit Gegenprobe, Geheimnisdateien 0600, Neustart, bei Fehlschlag Rücknahme | ja (Token/Passwort als `***`) |
| `melder.test` | `channel` ntfy/mail | `nasmelder --config <config> test-ntfy|test-mail`, höchstens 75 s, Ausgabe auf 4000 Zeichen gekürzt | ja |
| `catalog.list` | – | Vorlagen, Markierungen, Container, Port-Belegung; nur lesend | – |
| `catalog.install` | `name`, `accept` | siehe oben; Job | ja |
| `catalog.remove` | `name`, `delete_data`, `confirm` | siehe oben; Job | ja |
| `auth.verify` | `user`, `password` | Passwortprüfung, zusätzlich Eintrag `login` | ja (ohne Passwort) |

## Zwei-Faktor-Anmeldung, Sicherungsstatus, Katalog-Entfernen

### Zwei-Faktor-Anmeldung (TOTP)

- **Ablage:** je Benutzer `/etc/nasportal/totp/<user>.json` (`[auth] totp_dir`), Ordner 0700, Datei 0600, root. Inhalt: Geheimnis (base32), letzte verwendete Zeitscheibe, Salz und SHA-256-Hashes der 10 Wiederherstellungscodes, ggf. eine unbestätigte Einrichtung (verfällt nach 10 min). Der Web-Dienst sieht das Geheimnis nur einmal beim Einrichten (im otpauth-Link für den QR-Code).
- **Prüfung nur im Helfer:** RFC 6238, SHA1, 30 s, 6 Ziffern, ±1 Zeitscheibe, jede Zeitscheibe nur einmal; Wiederherstellungscodes je einmal. Nach 5 falschen Codes je Benutzer innerhalb von 5 min lehnt der Helfer 5 min lang jede Prüfung ab – unabhängig von der Sperre des Web-Dienstes, damit auch ein manipulierter Web-Dienst nicht durchprobieren kann.
- **Anmeldung:** Passwort richtig und TOTP aktiv → kein Cookie, sondern ein Ticket (3 min, an die IP gebunden, höchstens 5 Code-Versuche). Erst nach gültigem Code entsteht die Sitzung. Falsche Codes zählen in die bestehende Fehlversuchssperre. `/api/auth/verify` kennt nur vollständige Sitzungen.
- **Pflicht:** `[auth] totp_required_groups = ["administrators"]` – Mitglieder ohne TOTP können sich anmelden, sehen aber nur die Einrichtung, bis sie bestätigt ist; Abschalten ist für sie gesperrt.
- **Abschalten** braucht Passwort und Code (oder Wiederherstellungscode).
- **Gerät verloren, keine Wiederherstellungscodes:** auf der NAS

```
sudo nasportal totp-reset <user>
```

  löscht die Datei des Benutzers (Eintrag `totp.reset` mit dem `SUDO_USER` im Änderungsprotokoll). Danach meldet er sich nur mit Passwort an (bzw. muss bei Pflicht neu einrichten).
- **Protokoll:** Der Passwortschritt eines TOTP-Kontos erscheint als `login.password`, der abgeschlossene Login als `login` mit `factor` (`totp` oder `recovery`), fehlgeschlagene Codes als `login` mit Ergebnis `error`. Codes und Passwörter stehen nie im Protokoll.

### Sicherung (Statusteil)

`GET /api/backup` zeigt für jeden Eintrag aus `[[backup.incoming]]`:

| Wert | Quelle |
|---|---|
| Größe, Dateien, letzte Änderung | ein Durchlauf durch den Ordner im Helfer (belegte Blöcke wie `du -s`, Hardlinks einmal, Symlinks werden nicht verfolgt); läuft im Hintergrund, Ergebnis 1 h zwischengespeichert. Eine Anfrage wartet höchstens 2 s darauf, sonst kommt der vorige Wert mit `measuring=true`. |
| Schlüssel | Zeilen ohne `#` in `<key_dir>/<account>.keys` |
| letzte Anmeldung | `journalctl SYSLOG_IDENTIFIER=sshd SYSLOG_IDENTIFIER=sshd-session --since=-90d -r -n 1 --grep '^Accepted \S+ for <konto> from '` (OpenSSH ab 9.8 protokolliert als `sshd-session`); ohne PCRE2-Unterstützung werden die letzten 20 000 Einträge in Go durchsucht. 5 min zwischengespeichert. |
| Schutz-Snapshots | neuester btrbk-Snapshot der Freigabe (`freigabe`, sonst der erste Ordner unter `/volumeN`, z. B. `Backup-nas2`) aus der normalen Snapshot-Liste |

### App-Katalog (Entfernen und Pull)

- Entfernen mit `remove_image`: Nach `docker compose down` löscht der Helfer das installierte Image über die Docker-API **ohne** `force`. Docker verweigert das, solange irgendein Container (auch ein gestoppter) das Image nutzt; dann bleibt es und das Job-Protokoll sagt es.
- `docker compose pull --quiet` und `up -d --quiet-pull`: Statt mehrerer tausend Fortschrittszeilen steht alle 10 s eine Zeile im Job-Protokoll. Das gilt auch für „update“ bei Compose-Stapeln.

### Helfer-Operationen (TOTP, Sicherungsstatus)

| Operation | Parameter | Prüfungen / Wirkung | Protokoll |
|---|---|---|---|
| `totp.status` | `name` | Benutzername `^[a-z_][a-z0-9_.-]{0,31}$`; ohne Geheimnisse | – |
| `totp.start` | `name` | Benutzer muss in `/etc/passwd` stehen; nicht wenn schon aktiv; neues Geheimnis (160 bit aus `crypto/rand`) als unbestätigte Einrichtung; liefert Geheimnis und otpauth-URI | ja |
| `totp.confirm` | `name`, `code` | Einrichtung offen und jünger als 10 min, Code gültig; aktiviert und erzeugt 10 Wiederherstellungscodes (nur Hashes gespeichert) | ja (Code als `***`) |
| `totp.disable` | `name`, `password`, `code` | Passwort gegen `/etc/shadow` und Code/Wiederherstellungscode; löscht die Datei | ja (ohne Passwort/Code) |
| `totp.verify` | `name`, `code` | Code (einmal je Zeitscheibe) oder Wiederherstellungscode (einmal); Drosselung siehe oben | als `login` mit `factor` |
| `backup.status` | – | nur Einträge aus der **eigenen** Konfiguration des Helfers, keine Pfade vom Aufrufer; nur lesend | – |
| `catalog.remove` | zusätzlich `remove_image` | Image der Markierung, Löschen ohne `force` | ja |
| `auth.verify` | `user`, `password` | liefert zusätzlich, ob TOTP aktiv ist | `login` bzw. `login.password` |

## Image-Updates, Energie, Netzwerk

### Image-Updates

Der Web-Dienst (ohne Rechte) fragt die Registries selbst ab: anonymes Token, `HEAD /v2/<repo>/manifests/<tag>` mit den Accept-Typen für OCI-Index, Docker-Manifestliste und Einzelmanifest. Docker Hub zählt HEAD-Anfragen nicht gegen das Pull-Limit. Die Liste der laufenden Container mit `RepoDigests`, Betriebssystem und Architektur ihrer Images liefert der Helfer (`docker.images`, nur lesend). Stimmt der Index-Digest nicht, wird der Index geladen und der Eintrag für die lokale Plattform verglichen (wenn das Image per Plattform-Digest gezogen wurde). Lokal gebaute oder umbenannte Images (keine passende Registry-Prüfsumme) und per Digest gepinnte werden nicht abgefragt.

- Zeitplan: erste Prüfung 2 min nach dem Start, dann stündlich für alles, was älter als `[updates] image_hours` (6 h) ist; nicht erreichbare Registries erneut nach 1 h. „Jetzt prüfen“ prüft alles sofort.
- Zustand und Verlauf („neu erkannt seit“) in `/var/lib/nasportal/image-updates.json`; die Zeitleiste behält erkannte Updates 35 Tage.
- Abschalten: `[updates] images = false`.
- Ausgehende Verbindungen: HTTPS zu `registry-1.docker.io`, `auth.docker.io`, `ghcr.io`, `lscr.io` usw. Nur zu öffentlichen Adressen, ohne Proxy, Weiterleitungen nur auf `https` (höchstens 3); eigene Registries im Heimnetz in `[updates] image_local_registries` freigeben.

### Energie

Zeitpläne sind normale, dauerhafte systemd-Units in `[power_schedules] unit_dir`: `nasportal-power-<id>.service` (`Type=oneshot`, `ExecStart=/usr/bin/systemctl reboot|poweroff`) und `nasportal-power-<id>.timer` (`OnCalendar=…`, `AccuracySec=1min`, `Persistent=false` – ein verpasster Termin wird nicht nachgeholt). Sie sind von Hand mit `systemctl list-timers 'nasportal-power-*'` sichtbar und überleben einen Neustart. Einschalten zu einer Uhrzeit (RTC-Wecker) ist nicht möglich; die API meldet es als nicht verfügbar.

### Netzwerk bearbeiten

Ablauf im Helfer beim Anwenden:

1. Prüfen (siehe API), Sicherung der betroffenen Dateien (`22-br0.network`, Port-Dateien bei MTU, `/etc/hosts` bei neuem Namen) unter `/var/lib/nasportal-helper/backup/<zeit>/`.
2. Zustand der offenen Änderung nach `/var/lib/nasportal-helper/netzwerk-ausstehend.json` (root, 0600). Darin steht nur, was beim Laden erneut geprüft wird; Sicherungsordner, Protokoll und Timer leitet der Helfer aus Konfiguration und ID ab.
3. **Rücknahme-Timer** als eigene transiente Unit: `systemd-run --unit=nasportal-net-rollback-<id> --on-active=93 -- /usr/bin/nasportal net-rollback <zustandsdatei> <id>`. Lässt er sich nicht anlegen, wird nichts geändert.
4. Dateien schreiben, ggf. `hostnamectl set-hostname`, dann `networkctl reload` verzögert um 3 s (eigene transiente Unit), damit die Antwort den Browser noch erreicht.
5. Bestätigung von der neuen Adresse (Token, Prüfung der Server-Adresse der Verbindung) → `systemctl stop nasportal-net-rollback-<id>.timer`, Zustandsdatei weg.
6. Keine Bestätigung → der Timer stellt die Dateien und den Namen wieder her, `networkctl reload`, Eintrag `net.rollback` im Änderungsprotokoll. Startet der Helfer (z. B. nach einem Neustart der NAS mitten im Zeitfenster) und die Frist ist abgelaufen, nimmt er die Änderung beim Start zurück.

Notfall von Hand (auf der Konsole): `sudo nasportal net-rollback <id>` (die ID steht in `/var/lib/nasportal-helper/netzwerk-ausstehend.json`), oder die Dateien aus dem Sicherungsordner zurückkopieren und `sudo networkctl reload`.

Geändert werden nur `Address=`/`Gateway=` (IPv4), `DNS=` und `DHCP=` im Abschnitt `[Network]` sowie `MTUBytes=` in `[Link]`; IPv6-Adressen, `[Match]`, `[DHCPv4]` und alle anderen Zeilen bleiben. Dateien mit `[Address]`- oder `[Route]`-Abschnitten oder mehreren IPv4-Adressen bearbeitet das Portal nicht (`editable=false`). Die `.netdev`-Datei der Brücke wird nie angefasst.

Hinter einem Reverse-Proxy funktioniert die Bestätigung nicht (die Verbindung käme von 127.0.0.1): Netzwerkänderungen immer direkt über `https://<adresse>:5001` vornehmen.

### Helfer-Operationen (Image-Updates, Energie, Netzwerk)

| Operation | Parameter | Prüfungen / Wirkung | Protokoll |
|---|---|---|---|
| `docker.images` | – | laufende Container mit Image-Referenz, `RepoDigests`, Plattform (Docker-API, nur lesend) | – |
| `energy.list` | – | liest `nasportal-power-*.timer/.service` und `systemctl show` | – |
| `energy.check` | `calendar` | Zeichen `A–Z a–z 0–9 space * : , . / ~ -`, ≤ 100, nicht mit `-` beginnend; `systemd-analyze calendar --iterations=3 -- <ausdruck>` | – |
| `energy.create` | `action`, `calendar`, `label` | nur `reboot`/`poweroff`; Kalender wie oben und muss künftig ablaufen; Label einzeilig ≤ 60 (`%` wird maskiert); höchstens 20; Units schreiben, `daemon-reload`, `enable --now`; bei Fehler alles weg | ja |
| `energy.delete` | `id` | `^[a-f0-9]{6}$`, Unit vorhanden; `disable --now`, Dateien löschen, `daemon-reload` | ja |
| `net.status` | – | eigene Konfiguration (`[network_settings]`), angehängte VMs (`virsh domiflist`) und macvlan/ipvlan-Container (Docker-API) | – |
| `net.preview` | `net` | Prüfung und Diff, schreibt nichts | – |
| `net.apply` | `net` | siehe oben; nur eine offene Änderung zur Zeit | ja |
| `net.confirm` | `id`, `token`, `local_ip` | Token (SHA-256-Vergleich), Frist, Server-Adresse = neue Adresse (DHCP: Adresse von br0), nie Loopback | ja (Token als `***`) |
| `net.revert` | `id` | sofortige Rücknahme | ja |

## Einrichtungs-Checkliste und Image-Vergleich

### Einrichtungs-Checkliste

`GET /api/getting-started` prüft neun Punkte (Liste in der API-Doku). Der Web-Dienst prüft selbst: Immich (`[getting_started] immich_url`, HTTP mit 3 s Zeitlimit), Snapshots, Sicherung nach außen und TOTP des angemeldeten Benutzers (über `totp.status`). Der Helfer prüft in einem Aufruf (`setup.checks`, nur lesend, alle Pfade aus seiner eigenen Konfiguration, jede Prüfung parallel mit 3 s Zeitlimit):

| Punkt | Prüfung im Helfer |
|---|---|
| `meldungen` | Kanäle aus `[melder] config` (`ntfy.enabled`, `mail.enabled`) |
| `dockge` | `sqlite3 -readonly <dockge_db> 'SELECT COUNT(*) FROM "user";'` – nur wenn der Befehl `sqlite3` installiert ist (`apt install sqlite3`), sonst „unbekannt“; ohne Datenbank fehlt der Punkt (Dockge nicht installiert) |
| `arcane` | `docker inspect --format '{{json .Config.Env}}' <arcane>`, ausgewertet werden nur `ARCANE_AUTH_LOCAL_ENABLED` (muss `false` sein) und `ARCANE_OIDC_ENABLED` (muss `true` sein); kein Container → Punkt fehlt |
| `zertifikat` | erstes Zertifikat in `zertifikat` (PEM; leer = erstes `/etc/letsencrypt/live/*/fullchain.pem`). Erneuert certbot es selbst (`renewal/<name>.conf` und `systemctl is-enabled certbot.timer` oder `/etc/cron.d/certbot`), ist es erledigt, solange es gültig ist; sonst muss `NotAfter` mehr als `zertifikat_tage` in der Zukunft liegen |
| `ha_sicherung` | neueste reguläre Datei unter `ha_backup_dir` (höchstens 3 Ebenen, 20 000 Einträge) jünger als `ha_backup_tage` |

Die gemeinsamen Ergebnisse gelten 5 min. Ausgeblendete Punkte merkt sich der Web-Dienst je Benutzer in `/var/lib/nasportal/getting_started.json`.

### Image-Updates

Images ohne passende `RepoDigests` (`docker load`, lokaler Tag, umbenannt) werden über die Image-ID verglichen: Manifest für die lokale Plattform holen (bei Multi-Arch über den Index), `config.digest`, Manifest- und Index-Digest mit der Image-ID vergleichen. „local“ nur, wenn die Registry Repository oder Tag nicht kennt (404, oder 401/403 trotz Token wie bei Docker Hub für unbekannte Repositories). „Update erkannt seit“ gilt je lokalem Image, nicht je Referenz.

### Helfer-Operation (Checkliste)

| Operation | Parameter | Prüfungen / Wirkung | Protokoll |
|---|---|---|---|
| `setup.checks` | – | siehe Tabelle oben; nur lesend, keine Pfade vom Aufrufer | – |

## Sicherheitsmaßnahmen

Schutzmaßnahmen des Portals im Einzelnen.

| Bereich | Maßnahme |
|---|---|
| **Zustandsdateien des Helfers** | Eigener Ordner `helper.state_dir` = `/var/lib/nasportal-helper` (root, 0700, `StateDirectory=nasportal-helper`); Sicherungen unter `…/backup`. Die Zustandsdatei einer Netzwerkänderung wird nur gelesen, wenn sie eine reguläre Datei (kein Symlink) von root mit Modus 0600 in einem nicht fremd beschreibbaren Ordner ist; ID, Name des Sicherungssatzes, Dateien (nur `network_file`, `port_files`, `/etc/hosts`) und Rechnernamen werden geprüft; Sicherungsordner, Audit-Log und Timer kommen aus Konfiguration und ID. `fsx` stellt nur aus root-eigenen 0700-Ordnern und ohne Symlinks wieder her. Ein `admin.backup_dir` unter `server.state_dir` wird mit Warnung umgelenkt. |
| **Dateimanager-Anmeldung** | `/api/auth/verify` gibt nginx zusätzlich `X-Portal-Token`: JWT HS256, 5 min, `sub`, `groups`, `iss=nasportal`, `aud=dateimanager`; nur bei Anfragen von 127.0.0.1/::1 (nginx), nie an Browser. Schlüssel `/etc/nasportal/jwt-dateimanager.key` (64 Hex-Zeichen, root:nasportal 0640, legt der Helfer beim Start an). Einrichtung siehe unten. |
| **Sitzungen** | Sofortiges Beenden aller Sitzungen des Kontos nach Sperren, Löschen, Entzug der Admin-Gruppe, Passwortwechsel (die eigene, auslösende Sitzung bleibt), nach Ein-/Ausschalten von TOTP (andere Sitzungen). `authed()` und `verify` prüfen bei jeder Anfrage über den Helfer (`account.status`, 30 s zwischengespeichert), ob das Konto existiert, nicht gesperrt (`!`/`*`) oder abgelaufen (shadow-Feld 8) und noch in `admin_groups` ist. Ist der Helfer kurz nicht erreichbar, gilt das letzte Ergebnis. `POST /api/account/sessions/end` (alle anderen Sitzungen des Benutzers). |
| **Login-Sperre** | Versuch wird vor der Passwortprüfung atomar gezählt (Erfolg setzt zurück); höchstens 2 Passwortprüfungen gleichzeitig, 1 je Adresse – darüber sofort `429` statt Warteschlange; IPv6 je /64 gezählt; der Helfer begrenzt zusätzlich selbst auf 20 Fehlversuche je Benutzer und 10 min. |
| **Snapshot-Wiederherstellung** | Statt `cp -a` kopiert der Helfer selbst: Zielordner über eine `openat`-Kette mit `O_NOFOLLOW` ab der Freigabewurzel, alles darunter relativ zu Verzeichnis-Deskriptoren (`openat(O_CREAT|O_EXCL|O_NOFOLLOW)`, `mkdirat`, `symlinkat`, `fchown`, `futimes`). Ein untergeschobener Symlink lässt die Kopie scheitern. Btrfs-Reflinks (FICLONE) bleiben; setuid/setgid-Bits von Dateien werden nicht übernommen, ACLs/xattrs aus dem Snapshot auch nicht (neue Dateien erben die Vorgabe-ACL des Ordners). |
| **Kontoablauf** | Abgelaufene (Feld 8 ≤ heute) und gesperrte Konten werden abgelehnt – gleiche Regel wie die Benutzerseite. |
| **Laufzeit der Anmeldeprüfung** | Unbekannte, gesperrte und abgelaufene Konten prüfen einen Dummy-Hash mit demselben Verfahren und denselben Kosten wie die echten Hashes (z. B. yescrypt `j9T`). |
| **Fehlermeldung bei der Anmeldung** | Nach außen immer `401 bad_credentials`; „kein Admin“ steht nur im Log/Audit. |
| **`.env`-Werte bei Neuinstallation** | Bei einer Neuinstallation werden nur Geheimnisse im exakten Format (`secret`, `password`, `hex32`, `uuid`) und harmlose Werte ohne Generator übernommen; UID/GID, Ordner, Adressen neu erzeugt. Ordner nur als direkte Unterordner; App-Ordner root 0750. |
| **`setfacl`** | Alle `setfacl`-Aufrufe mit `-P`. |
| **Image-Check** | Eigener Dialer: nur öffentliche Adressen (Ausnahme `image_local_registries`), kein Proxy, Weiterleitungen nur `https`, höchstens 3. |
| **Parallel „ausblenden“** | Mutex, atomares Schreiben. |
| **Cookie an Port 5003** | Name `__Host-nasportal_sid` (mit TLS); nginx-Vorlage unten entfernt die Portal-Cookies (`nasportal_sid` und `nasportal_app`) vor FileBrowser. |
| **Geheimnisse in Protokollen** | Startpasswörter nur einmal in der Antwort der Installation (`credentials`), nicht im Job-Log; Sicherungssätze werden nach 90 Tagen bzw. über 200 Sätze gelöscht (beim Start und täglich); ungültige Benutzernamen erscheinen im Audit-Log und Journal als `<ungültig>`. |
| **Gruppe `nasportal`** | Der Helfer prüft neben der Hauptgruppe auch die UID des Kontos `nasportal`; Mitglieder der Gruppe kommen über `sg` nicht hinein. |

Helfer-Operation: `account.status` (`name`) – liest passwd/shadow/group: existiert, gesperrt, abgelaufen, Gruppen; nur lesend, nicht protokolliert.

### Dateimanager mit signiertem Token

Nach dem Quelltext von FileBrowser Quantum (`backend/pkg/settings/auth.go` `JwtAuthConfig`, `backend/internal/auth/jwt.go`, `backend/internal/web/middleware.go`): Bei eingeschaltetem `auth.methods.jwt` liest FileBrowser das Token aus der Kopfzeile `header` (Vorgabe `X-JWT-Assertion`) oder dem Abfrageparameter `jwt`, prüft es mit `golang-jwt/v4` (Algorithmus muss genau `algorithm` sein; Schlüssel = die Bytes des Strings `secret`; `exp`/`iat`/`nbf` werden geprüft), nimmt den Benutzer aus `userIdentifier` (Vorgabe `sub`), die Gruppen aus `groupsClaim` (Vorgabe `groups`), macht Mitglieder von `adminGroup` zu Admins und legt danach ein eigenes Sitzungs-Cookie an. `secret` darf `${VAR}` enthalten; FileBrowser setzt dann die Umgebungsvariable ein.

1. Schlüssel: legt der Helfer an (`ls -l /etc/nasportal/jwt-dateimanager.key` → `-rw-r----- root nasportal`). Für den Container in eine nur für root lesbare Umgebungsdatei übernehmen:

```
sudo install -m 0600 -o root -g root /dev/null /etc/nasportal/dateimanager.env
printf 'PORTAL_JWT_SECRET=%s\n' "$(sudo cat /etc/nasportal/jwt-dateimanager.key)" | sudo tee /etc/nasportal/dateimanager.env >/dev/null
```

2. `/opt/dateimanager/data/config.yaml` – Proxy-Anmeldung aus, JWT an:

```yaml
http:
  port: 80
  trustProxyHeaders: true
  trustedProxies: ["127.0.0.1/32"]   # nur noch für die Client-IP im Log
auth:
  tokenExpirationHours: 1             # eigenes FileBrowser-Cookie kurz halten
  methods:
    password:
      enabled: false
    proxy:
      enabled: false                  # X-Remote-User wird nicht mehr ausgewertet
    jwt:
      enabled: true
      header: X-JWT-Assertion
      secret: "${PORTAL_JWT_SECRET}"
      algorithm: HS256
      userIdentifier: sub
      groupsClaim: groups
      adminGroup: administrators
      logoutRedirectUrl: "/portal-abmelden"
```

3. `/opt/dateimanager/compose.yaml` – Umgebungsdatei einbinden (Rest unverändert):

```yaml
services:
  dateimanager:
    env_file: /etc/nasportal/dateimanager.env
```

4. nginx (`/etc/nginx/sites-available/dateimanager.conf`) – Token weiterreichen, alte Kopfzeilen leeren, Portal-Cookie entfernen:

```nginx
# Portal-Cookies (Sitzung nasportal_sid und App-Sitzung nasportal_app, mit und ohne __Host-) nicht an den Dateimanager
# weitergeben. Eine map entfernt einen Cookie, darum vier hintereinander; muss außerhalb von server stehen
map $http_cookie $cookie_o1 {
    default $http_cookie;
    "~^(?<vor>.*?)(?:^|;\s*)(?:__Host-)?nasportal_(?:sid|app)=[^;]*(?<nach>.*)$" "$vor$nach";
}
map $cookie_o1 $cookie_o2 {
    default $cookie_o1;
    "~^(?<vor>.*?)(?:^|;\s*)(?:__Host-)?nasportal_(?:sid|app)=[^;]*(?<nach>.*)$" "$vor$nach";
}
map $cookie_o2 $cookie_o3 {
    default $cookie_o2;
    "~^(?<vor>.*?)(?:^|;\s*)(?:__Host-)?nasportal_(?:sid|app)=[^;]*(?<nach>.*)$" "$vor$nach";
}
map $cookie_o3 $cookie_ohne_portal {
    default $cookie_o3;
    "~^(?<vor>.*?)(?:^|;\s*)(?:__Host-)?nasportal_(?:sid|app)=[^;]*(?<nach>.*)$" "$vor$nach";
}

server {
    listen 5003 ssl;
    listen [::]:5003 ssl;
    server_name _;
    ssl_certificate     /etc/ssl/nas1/cert.pem;
    ssl_certificate_key /etc/ssl/nas1/key.pem;
    client_max_body_size 0;
    proxy_request_buffering off;

    location = /_portal_pruefen {
        internal;
        proxy_pass https://127.0.0.1:5001/api/auth/verify;
        proxy_ssl_verify off;
        proxy_pass_request_body off;
        proxy_set_header Content-Length "";
        proxy_set_header Cookie $http_cookie;          # hier der volle Cookie
        proxy_set_header X-Original-URI $request_uri;
    }
    location = /portal-abmelden { return 302 https://$host:5001/; }
    location @anmelden { return 302 https://$host:5001/login?target=https://$host:5003/; }
    location / {
        auth_request /_portal_pruefen;
        auth_request_set $portal_token $upstream_http_x_portal_token;
        error_page 401 403 = @anmelden;
        proxy_set_header X-JWT-Assertion $portal_token;
        proxy_set_header X-Remote-User "";             # leer = wird nicht gesendet
        proxy_set_header X-Remote-Groups "";
        proxy_set_header Cookie $cookie_ohne_portal;
        proxy_set_header Host $http_host;
        proxy_set_header X-Forwarded-Proto https;
        proxy_set_header X-Forwarded-Host $http_host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
        proxy_buffering off;
        proxy_read_timeout 1h;
        proxy_pass http://127.0.0.1:8090;
    }
}
```

5. Übernehmen: `sudo nginx -t && sudo systemctl reload nginx`, `cd /opt/dateimanager && sudo docker compose up -d`.

6. Prüfen (vom NAS aus, als normaler Benutzer):

```
curl -s -o /dev/null -w '%{http_code}\n' -H 'X-Remote-User: alice' -H 'X-Remote-Groups: administrators' http://127.0.0.1:8090/api/users   # 401/403 erwartet
curl -s -o /dev/null -w '%{http_code}\n' -H 'X-JWT-Assertion: kaputt' http://127.0.0.1:8090/api/users                                # 403 erwartet
```

   Im Browser `https://<nas>:5003` öffnen: Anmeldung über das Portal funktioniert. Weitere Empfehlungen (kein `group_add administrators`, `/volume1/docker` nicht schreibbar einbinden, keine root-Skripte aus Freigaben, iptables/nftables-Regel) betreffen die Einrichtung der NAS, nicht das Portal.

## Zentrale Anmeldung (OIDC)

Das Portal ist ein OpenID-Connect-Anbieter (Authorization-Code-Ablauf) für die Apps auf dem NAS: Immich, Arcane, Paperless-ngx melden ihre Benutzer über die Portal-Anmeldung (Passwort, TOTP) an. Einrichtung, Konfiguration, App-Einstellungen und Fehlersuche: **[Zentrale Anmeldung (OIDC)](oidc.md)**.

- Abschnitt `[oidc]` mit `issuer` (leer = aus), `email_domain`, `[oidc.emails]` und je App `[[oidc.clients]]` (`id`, `name`, `secret_file`, `redirect_uris`, `post_logout_redirect_uris`, `allowed_groups`, `require_pkce`, `claims`). Strenge Prüfung beim Start (doppelte IDs, leere oder unsichere Rücksprungadressen, reservierte Claim-Namen).
- Endpunkte `/.well-known/openid-configuration`, `/oidc/jwks`, `/oidc/authorize`, `/oidc/token`, `/oidc/userinfo`, `/oidc/logout`.
- Signierschlüssel RSA 2048 entsteht beim ersten Start unter `server.state_dir/oidc-signing-key.pem` (0600). Geheimnisse der Apps unter `/etc/nasportal/oidc/<id>.secret` (`root:nasportal 0640`; das Paket legt den Ordner mit `0750` an), erzeugt mit `sudo nasportal oidc-client-secret <id>`.
- `/login?target=` nimmt zusätzlich Ziele auf dem Ursprung des Issuers an; wer TOTP erst einrichten muss, kommt danach zum Ziel zurück.
- Änderungsprotokoll: `oidc.login`, `oidc.token` (Fehler), `oidc.logout`, `oidc.secret`. Helfer-Operation `oidc.audit`.
- `account.status` liefert zusätzlich den vollen Namen aus dem GECOS-Feld (`name`).

## Angemeldet bleiben

- **Ein Neustart meldet niemanden ab:** Die Sitzungen liegen in `server.state_dir/sessions.json` (`/var/lib/nasportal/…`, Modus 0600, gehört dem Web-Dienst, atomar geschrieben). Gespeichert wird je Sitzung nur der SHA-256 des Tokens, dazu Benutzer, Gruppen, CSRF-Token, Anmeldeart und Zeiten. Abmelden, Löschen und Kontoänderungen werden sofort geschrieben, reine Aktivität höchstens alle 5 Minuten (Schonung der SSD). Eine unlesbare Datei wird zu `….kaputt` umbenannt.
- **Häkchen *Angemeldet bleiben*** bei der Anmeldung (vorausgewählt): Die Sitzung endet erst nach `[auth] remember_days` Tagen ohne Nutzung (Vorgabe 30), spätestens nach `remember_max_days` (Vorgabe 365). Das Cookie ist dann dauerhaft (`Max-Age` = `remember_max_days`). Ohne Häkchen gelten weiter `session_idle_minutes` und `session_max_hours` mit einem Cookie, das beim Schließen des Browsers verfällt. `remember_days = 0` schaltet Häkchen und lange Sitzungen ab.
- Zusammen mit *Diesem Gerät vertrauen* heißt das: Auf dem eigenen Rechner einmal Passwort und Code, danach bleibt man angemeldet, solange man das Portal mindestens alle 30 Tage benutzt, höchstens ein Jahr.
- Passwortwechsel, Ein- oder Ausschalten von TOTP, Sperre, Löschung, Entzug der Admin-Gruppe und *Andere Sitzungen beenden* beenden auch lange Sitzungen, ebenso *Abmelden*.

## Diesem Gerät vertrauen

Nach einem richtigen Zwei-Faktor-Code (TOTP oder Wiederherstellungscode) kann ein Browser für `[auth] trust_device_days` Tage (Vorgabe 365) vertraut werden: Danach reicht dort das Passwort. Der Haken *Diesem Gerät 1 Jahr vertrauen* steht beim Code der Anmeldung und beim Einrichten der Zwei-Faktor-Anmeldung und ist vorausgewählt. `trust_device_days = 0` schaltet die Funktion samt Haken ab.

- **Cookie:** `__Host-nasportal_device` (ohne TLS `nasportal_device`), `Secure`, `HttpOnly`, `SameSite=Lax`, `Path=/`, `Max-Age` = Vertrauensdauer. Inhalt: zufälliges 256-Bit-Token (base64url), bei mehreren Benutzern im selben Browser bis zu vier Token mit `.` getrennt. Wie das Sitzungs-Cookie gilt es je Hostname.
- **Ablage:** `server.state_dir/trusted-devices.json` (`/var/lib/nasportal/…`, Modus 0600, gehört dem Web-Dienst, atomar geschrieben). Gespeichert wird nur der SHA-256 des Tokens, dazu Benutzer, erstellt, zuletzt benutzt, Ablauf, Bezeichnung aus dem User-Agent (*Firefox · Linux*), letzte IP und Fingerabdrücke von Passwort-Hash und TOTP-Geheimnis zum Zeitpunkt des Vertrauens. Ein Neustart beendet das Vertrauen nicht. Eine unlesbare Datei wird zu `….kaputt-<zeit>` umbenannt (dann gilt niemandem mehr vertraut). Höchstens 20 Geräte je Benutzer (das am längsten unbenutzte fällt weg).
- **Anmeldung:** Passwort richtig, Konto mit TOTP, und das Cookie enthält ein gültiges, nicht abgelaufenes Token **genau dieses Benutzers**, dessen Fingerabdrücke noch zum Konto passen → Sitzung ohne Code (`factor: "geraet"`). Sonst folgt der Code. Fehlversuchssperre, Ratenbegrenzung und Helfer-Sperre gelten unverändert für das Passwort.
- **Automatisch beendet**, wenn das Passwort geändert wird (im Portal sofort, auf der Konsole bei der nächsten Prüfung), TOTP abgeschaltet, zurückgesetzt (`nasportal totp-reset`) oder neu eingerichtet wird, das Konto gesperrt, abgelaufen, gelöscht oder nicht mehr in `admin_groups` ist, oder die Frist abläuft. Geprüft wird bei jeder Anmeldung, bei der Kontoprüfung offener Sitzungen (alle 30 s) und stündlich für alle Besitzer vertrauter Geräte.
- **Verwaltung:** *Anmeldung und Sicherheit → Vertraute Geräte* (eigene, mit Markierung *dieses Gerät*) und *Benutzer → Bearbeiten → Vertraute Geräte* (andere Konten), jeweils **Entfernen** und **Alle entfernen**. Wird das eigene aktuelle Gerät entfernt, löscht das Portal auch das Token im Cookie.
- **Änderungsprotokoll:** `device.trusted`, `device.used` (Code übersprungen), `device.removed` mit `grund` (*vom Benutzer entfernt*, *in der Benutzerverwaltung entfernt*, *Passwort geändert*, *Zwei-Faktor-Anmeldung abgeschaltet/entfernt/neu eingerichtet*, *Konto gesperrt/abgelaufen/gelöscht*, *nicht mehr in admin_groups*, *abgelaufen*); wer es ausgelöst hat, steht in *Wer* – bei automatischem Ende `system`.
- **Helfer-Operation** `device.audit` (`geraet_event`: `action`, `user`, `id`, `label`, `grund`) – schreibt nur diesen Eintrag. `account.status` liefert zusätzlich `pw_fp` und `totp_fp`: je 128 Bit SHA-256 über einen festen Präfix und Passwort-Hash bzw. TOTP-Geheimnis. Sie verraten weder das Passwort (das Salz bleibt im Helfer) noch das Geheimnis.
- **OIDC:** Eine Anmeldung über ein vertrautes Gerät ist eine vollständige Portal-Sitzung. Das ID-Token trägt `amr`: `["pwd","otp"]` (mit Code), `["pwd","trusted_device"]` (vertrautes Gerät) oder `["pwd"]` (ohne TOTP). `prompt=login` verlangt das Passwort neu; auf einem vertrauten Gerät entfällt dabei der Code.

## Portal-Login für eigene Projekte

Die zentrale Anmeldung lässt sich auch für eigene Programme nutzen. Einzelheiten und ein fertiger Client: **[Zentrale Anmeldung → Eigene Projekte](oidc.md#eigene-projekte-muster-und-offentliche-clients)**.

- **Muster in `redirect_uris` und `post_logout_redirect_uris`:** `:*` = jeder Port (auch keiner), `*.` als ganze linke Marke = eine oder mehrere Unterdomains (nicht die Domain selbst, mindestens zwei Marken dahinter), `/*` am Ende = dieser Pfad und alles darunter. `http://localhost/…`, `http://127.0.0.1/…` und `http://[::1]/…` ohne Port gelten für jeden Port (RFC 8252 7.3). Einträge ohne `*` werden weiter exakt verglichen. `http` bleibt dem Heimnetz vorbehalten, bei `*.` entscheidet die Basisdomain. Ungültige Muster lehnt die Konfigurationsprüfung mit Klartext ab.
- **Strenge Prüfung der angefragten Adresse**, sobald ein Muster im Spiel ist: keine Benutzerangabe, kein Fragment, kein Backslash, keine Steuer- oder Nicht-ASCII-Zeichen, keine Prozentzeichen im Host, keine ungewöhnlichen IP-Schreibweisen, keine `.`/`..`-Abschnitte im Pfad (auch nicht kodiert). Host in Kleinbuchstaben verglichen, Schema und Query exakt.
- **Öffentliche Clients:** `public = true` statt `secret_file`. PKCE `S256` ist Pflicht, die Token-Stelle nimmt `client_id` ohne Geheimnis an (`token_endpoint_auth_method` `none`, in der Discovery eingetragen). Schickt ein öffentlicher Client trotzdem ein Geheimnis, antwortet sie `invalid_client`. Vertrauliche Clients müssen sich weiter mit Geheimnis anmelden; Codes gelten nur für den Client, dem sie ausgestellt wurden.
- `nasportal oidc-client-secret` lehnt öffentliche Clients ab (sie haben kein Geheimnis).

## Anmeldung für andere Web-Apps (nginx auth_request)

Andere Web-Oberflächen können hinter der Portal-Anmeldung laufen. nginx fragt dazu bei jeder Anfrage `GET /api/auth/verify`:

| Antwort | Bedeutung |
|---|---|
| `204` + `X-Remote-User`, `X-Remote-Groups`, `X-Portal-Token` | gültige Sitzung eines Admins (Leerlauf-Zeit wird verlängert); das signierte Token nur bei Anfragen von 127.0.0.1/::1 und wenn `auth.jwt_key` lesbar ist |
| `401` (ohne Inhalt) | keine/abgelaufene/beendete Sitzung, Konto gesperrt oder kein Admin mehr – nginx leitet zur Anmeldung |
| `403` | mit `?gruppe=<name>`: angemeldet, aber nicht in dieser Gruppe |

Fehlversuche bei `verify` zählen nicht zur Login-Sperre. Die Anmeldeseite `https://<nas>:5001/login?target=<url-kodiert>` leitet nach erfolgreicher Anmeldung zurück – aber nur auf `https`-Adressen desselben Hosts (beliebiger Port). Das Sitzungs-Cookie (`__Host-nasportal_sid`, `Path=/`, `HttpOnly`, `Secure`, `SameSite=Lax`, ohne Domain) gilt für alle Ports des Hosts; nginx sollte es vor der App entfernen (Vorlage oben).

Apps sollten nicht `X-Remote-User` vertrauen (jeder lokale Prozess kann die Kopfzeile setzen), sondern das Token `X-Portal-Token` prüfen: HS256 mit dem Inhalt von `/etc/nasportal/jwt-dateimanager.key` als Schlüssel (die 64 Zeichen als Bytes), Felder `sub`, `groups`, `iat`, `nbf`, `exp` (5 min), `iss=nasportal`, `aud=dateimanager`.

## Konfiguration

Datei: `/etc/nasportal/config.toml`. Nach Änderungen:

```
nasportal check-config && sudo systemctl restart nasportal nasportal-helper
```

Unbekannte Schlüssel sind ein Fehler, damit Tippfehler sofort auffallen. Die kommentierte Beispieldatei liegt unter `/usr/share/doc/nasportal/config.example.toml` und lässt sich mit `nasportal example-config` ausgeben.

### Abschnitte

Alle Schlüssel mit Vorgabe und Prüfung stehen in der **[Konfigurationsreferenz](../reference/config.md)**; sie ist aus dem Code abgeleitet. Überblick der Abschnitte:

| Abschnitt | Wofür |
|---|---|
| `[server]`, `[auth]`, `[helper]` | Ports, Zertifikat, Sitzungen („Angemeldet bleiben“, „Diesem Gerät vertrauen“), TOTP, Fehlversuchssperre, Root-Helfer |
| `[ui]`, `[[apps]]`, `[getting_started]` | Titel, Theme, Sprache, App-Kacheln, Einrichtungs-Checkliste |
| `[hardware]`, `[services]`, `[tasks]`, `[updates]`, `[network]`, `[network_settings]`, `[power_schedules]`, `[ups]`, `[power]` (Energie, [Seite](power.md)) | Hardware-Dienst, angezeigte Units und Timer, Updates, Netzwerk bearbeiten, Zeitpläne, USV (NUT) |
| `[docker]`, `[vms]`, `[stacks]`, `[catalog]`, `[gateway]` | Container und Stapel, libvirt, App-Katalog, nginx-Gateway |
| `[samba]`, `[snapshots]`, `[accounts]`, `[admin]`, `[backup]` | Freigaben, btrbk-Snapshots, Benutzer, Änderungsprotokoll und Sicherungskopien, eingehende Sicherungen |
| `[melder]`, `[chronik]`, `[history]`, `[events]` | Pulse, Chronik, Ressourcenverlauf, Zeitleiste |
| `[oidc]`, `[[oidc.clients]]`, `[networks]`, `[tunnel_access]` | zentrale Anmeldung mit Zugriffsregeln je App, Netzklassen, Tunnelzugang |

Wichtige Schlüssel: `[auth] remember_days`, `remember_max_days`, `trust_device_days`; `[oidc.clients] allowed_users`, `mfa` (`never`, `always`, `from_origins`), `mfa_origins`; `[catalog] reserved_ports` mit den Ports dieser NAS; `[updates] unattended_conf` (Vorgabe `/etc/apt/apt.conf.d/53ananas-neustart`).

### App-Kacheln

```toml
[[apps]]
name = "Paperless"
description = "Dokumente scannen, erkennen, ablegen"
description_en = "Scan, recognise and file documents"
icon = "file-text"
category = "files"            # system, media, files, home oder eigene
url = "http://{host}:8777/"   # {host} = Hostname, unter dem das Portal aufgerufen wurde
health_url = "http://{host}:8777/"   # {host} = 127.0.0.1; leer = keine Prüfung
health_insecure = false       # true bei selbstsignierten Zertifikaten
```

Verfügbare Icons: `settings`, `container`, `terminal`, `image`, `folder`, `archive`, `home`, `file-text`, `radio`, `server`, `cloud`, `database`, `shield`, `globe`, `monitor`, `music`, `video`, `book`, `app`.

Die Prüfung gilt als erfolgreich, wenn die App mit einem HTTP-Status unter 500 antwortet (Anmeldeseiten antworten oft mit 302 oder 401). Umleitungen werden nicht verfolgt.

!!! warning "Port 5001 und Dockge"
    Dockge nutzt standardmäßig ebenfalls Port 5001. In der Beispielkonfiguration ist Dockge deshalb auf 5002 eingetragen; die Portzuordnung in Dockges `compose.yaml` muss dazu passen (`"5002:5001"`).

## Zertifikat

Ohne eigenes Zertifikat erzeugt das Portal beim ersten Start ein selbstsigniertes ECDSA-Zertifikat (10 Jahre gültig) unter `/var/lib/nasportal/cert.pem` mit Hostname, `hostname.local`, `localhost` und allen IP-Adressen des NAS. Der SHA-256-Fingerabdruck steht bei jedem Start im Journal.

Eigenes Zertifikat (z. B. von einer eigenen CA oder per ACME auf einem anderen Weg bezogen):

```toml
[server]
tls_cert = "/etc/nasportal/tls/fullchain.pem"
tls_key  = "/etc/nasportal/tls/privkey.pem"
hsts = true
```

Der Schlüssel muss für den Benutzer `nasportal` lesbar sein (`chgrp nasportal privkey.pem; chmod 0640 privkey.pem`). Neues Zertifikat: Dateien ersetzen, Dienst neu starten. Ein neues selbstsigniertes Zertifikat entsteht, wenn man `cert.pem` und `key.pem` löscht und den Dienst neu startet.

## Sicherheit

- **Anmeldung:** Passwortprüfung im Root-Helfer gegen `/etc/shadow`. Unterstützt werden yescrypt (`$y$`, Debian-Standard), sha512-crypt (`$6$`, auch aus anderen Systemen übernommene Konten) und sha256-crypt (`$5$`). Gesperrte Konten (`!`, `*`) und leere Passwörter werden abgelehnt, ebenso alte MD5-/DES-Hashes. Für unbekannte Benutzer wird zum Zeitausgleich trotzdem ein Hash berechnet.
- **Nur Admins:** Zugang nur für Mitglieder von `admin_groups` (primäre und zusätzliche Gruppen).
- **Ratenbegrenzung:** 5 Fehlversuche pro IP in 10 Minuten sperren diese IP für 10 Minuten; pro Benutzername gilt die doppelte Grenze. Jede Fehlanmeldung wird zusätzlich um 0,4 s verzögert.
- **Sitzungen:** zufälliges 256-bit-Token im Cookie `__Host-nasportal_sid` (mit TLS; ohne TLS `nasportal_sid`; `HttpOnly`, `Secure`, `SameSite=Lax`, damit auch andere Apps auf demselben Host die Anmeldung nutzen können; Schutz vor CSRF übernehmen Token und Herkunftsprüfung), in `server.state_dir/sessions.json` (nur SHA-256 der Tokens), ein Neustart des Dienstes meldet niemanden ab. Mit *Angemeldet bleiben* gelten `remember_days`/`remember_max_days` statt `session_idle_minutes`/`session_max_hours`. Eine Sitzung endet sofort beim Sperren, Löschen, Entzug der Admin-Gruppe und Passwortwechsel; jede Anfrage prüft das Konto (höchstens alle 30 s je Benutzer) auch auf Änderungen, die auf der Konsole gemacht wurden.
- **Vertraute Geräte:** Ein vertrauter Browser ersetzt nur den Zwei-Faktor-Code, nie das Passwort. Das Token liegt nur im Cookie (`HttpOnly`, `Secure`, `__Host-`), auf der NAS nur sein SHA-256; das Vertrauen endet bei Passwort- oder TOTP-Änderung, Sperre, Löschung, Entzug der Admin-Gruppe und nach `trust_device_days`. Wer verhindern will, dass ein gestohlenes Gerät mit bekanntem Passwort genügt, setzt `trust_device_days = 0` oder entfernt das Gerät unter *Vertraute Geräte*.
- **CSRF:** Jede ändernde Anfrage braucht den Kopf `X-CSRF-Token` mit dem Sitzungs-Token. Zusätzlich werden fremde `Origin`- und `Sec-Fetch-Site`-Angaben abgelehnt. Die Anmeldung akzeptiert nur `application/json`.
- **Kopfzeilen:** strenge Content-Security-Policy (nur eigene Skripte), `X-Frame-Options: DENY`, `nosniff`, `Referrer-Policy: same-origin`.
- **Systemd-Härtung:** Der Web-Dienst läuft ohne Rechte mit `ProtectSystem=strict`, `NoNewPrivileges`, `PrivateTmp`, eingeschränkten Adressfamilien und Systemaufrufen.

### yescrypt

yescrypt wird in reinem Go geprüft (Bibliothek `github.com/openwall/yescrypt-go`, BSD-3-Clause). Unterstützt sind die Parameter, die libxcrypt erzeugt (Debian-Standard `$y$j9T$…`). Eine Prüfung braucht dabei kurzzeitig rund 16 MiB Speicher; der Helfer gibt ihn sofort an das System zurück und prüft immer nur ein Passwort gleichzeitig. Ein Rückgriff auf `unix_chkpwd` ist nicht nötig und nicht eingebaut. Sollte ein Hash mit ungewöhnlichen Parametern nicht unterstützt sein, schlägt die Anmeldung fehl; dann das Passwort mit `passwd` neu setzen.

## Speicher- und CPU-Bedarf

Ziel: Web-Dienst unter 30 MB RAM. Der Dienst setzt ein weiches Speicherlimit von 24 MiB für die Go-Laufzeit, misst alle 2 Sekunden `/proc` und hält 6 Minuten Verlauf (180 Werte) für die Live-Anzeige. Der Ressourcenverlauf belegt je Messreihe und Stufe 2880 × 4 Byte, bei rund 15 Reihen zusammen etwa 350 KB; geschrieben werden alle 10 Minuten wenige KB. SMART wird höchstens alle 10 Minuten, die apt-Simulation höchstens alle 30 Minuten ausgeführt. Messung:

```
ps -o rss,cmd -C nasportal
```

## Fehlersuche

Die ausführliche Sammlung (Symptom, Ursache, Diagnosebefehl, Abhilfe) steht unter **[Fehlersuche](troubleshooting.md)**; hier die kurze Liste:

| Symptom | Prüfen |
|---|---|
| Seite lädt nicht | `systemctl status nasportal`, Port belegt? `ss -ltnp | grep 500` |
| Anmeldung: „nicht möglich“ | `systemctl status nasportal-helper`; Gruppe `nasportal` und Socket `/run/nasportal/helper.sock` |
| Hardware ohne Werte | `systemctl status ds218plus-hw`, Datei `/run/ds218plus/state.json` |
| SMART „nicht verfügbar“ | `apt install smartmontools` |
| Container/VMs nicht erreichbar | `systemctl status docker libvirtd` |
| App immer „antwortet nicht“ | `curl -I <health_url>` auf dem NAS; bei macvlan-Containern ist das normal |
| VNC: „listens on 0.0.0.0 … refused“ | VNC der VM auf `127.0.0.1` binden (`virsh edit <vm>`, `<graphics … listen='127.0.0.1'>`), VM neu starten |
| Serielle Konsole bleibt leer | im Gast `serial-getty@ttyS0` aktivieren; Enter drücken; Domain braucht `<serial type='pty'>` + `<console type='pty'>` |
| Meldungen: „status file missing“ | `systemctl status nasmelder`; Pfad `[melder] status` |
| Katalog: Port belegt | `ss -ltnup | grep :<port>`; Port in `compose.yaml` ändern erst nach der Installation (Vorlagen nicht anfassen) |
| Zwei-Faktor-Code wird immer abgelehnt | Uhrzeit von NAS und Handy prüfen (`timedatectl`, NTP); erlaubt sind ±30 s |
| Zwei-Faktor: „too many wrong codes“ | 5 min warten (Sperre im Helfer) |
| Sicherung: `last_login` immer leer | `journalctl -t sshd-session -t sshd | grep Accepted`; Konto-Name in `[[backup.incoming]] konto` |
| Image-Updates immer „unknown“ | ausgehendes HTTPS vom NAS möglich? `curl -sI https://registry-1.docker.io/v2/` (401 ist richtig) |
| Netzwerkänderung kommt immer zurück | von der **neuen** Adresse direkt bestätigen, nicht über einen Proxy; `journalctl -u 'nasportal-net-rollback-*'` |
| Nach dem Update alle abgemeldet | erwartet (Cookie-Name `__Host-nasportal_sid`) |
| Log: „admin.backup_dir … lies in server.state_dir“ | `backup_dir` in `/etc/nasportal/config.toml` auf `/var/lib/nasportal-helper/backup` ändern |
| Anmeldung: sofort „too many failed logins“ | höchstens 2 Prüfungen gleichzeitig / 5 Fehlversuche je Adresse in 10 min; kurz warten |
| Verlauf leer nach Neustart | `[history] dir` beschreibbar? `ls -l /var/lib/nasportal/history` |
| Vertrautes Gerät fragt trotzdem nach dem Code | Passwort oder TOTP geändert? Anderer Hostname (Cookie je Host)? Cookies gelöscht/privates Fenster? Änderungsprotokoll: `device.removed` mit `grund`; `trust_device_days` > 0? |
| Log: „trusted devices: … unreadable, moved to …“ | `trusted-devices.json` war beschädigt; die Liste beginnt leer, alle geben einmal wieder den Code ein |
| Anmeldung über Immich/Arcane/Paperless scheitert | [Zentrale Anmeldung (OIDC) → Fehlersuche](oidc.md#fehlersuche) |

Ausführliche Protokolle: `journalctl -u nasportal -u nasportal-helper -f`.

## Entwicklung

```
make            # Frontend (npm) und Go-Binärdatei bauen
make test       # go vet + go test
make mock       # Mock-Modus auf https://localhost:5001 (admin/admin)
tools/smoke-mock.sh     # Mock starten, Endpunkte per curl prüfen, RSS messen
cd web && npm run dev   # Vite-Entwicklungsserver mit Proxy auf den Mock
```

Der Mock-Modus (`nasportal --mock`) simuliert eine DS218+ mit Docker, VMs und Updates, braucht keine Rechte, liest keine Systemdateien und baut keine Verbindungen zu anderen Geräten auf. Konten: `admin`/`admin` (Administrator) und `gast`/`gast` (ohne Admin-Gruppe, wird abgewiesen).


## Anmeldeherkunft und Tunnelzugriff

Die Klassen **lan / tunnel / internet** sind an einer Stelle definiert (`internal/origin`; Netze aus `[networks]`, global-IPv6 der eigenen Schnittstellen zählt zum lan). Sie dienen den Anmelderegeln je Benutzer (`internal/access`, Seite Benutzer), dem App-Gateway (je App) und dem Zugriff aus dem Tunnelnetz (`internal/tunnelaccess`).

Für das App-Gateway: `origin.Parse(cfg.Networks.LAN, cfg.Networks.Tunnel, origin.Auto()...)` liefert `Networks`; `n.Prefixes(origin.LAN)` bzw. `n.Prefixes(origin.Tunnel)` gibt die Präfixe sortiert als Strings zurück – je einer ergibt eine nginx-Zeile `allow <präfix>;`, danach `deny all;`. `n.ClassFrom("ip:port")` ordnet eine Adresse ein (unlesbar = Internet).

**Wichtig für nginx vor dem Portal:** Das Portal hört selbst und nimmt die TCP-Adresse. Nur wenn die Verbindung von Loopback kommt (nginx auf der NAS), zählt `X-Real-IP` bzw. der letzte Eintrag von `X-Forwarded-For`. Jeder `auth_request` auf `/api/auth/verify` und jeder `proxy_pass` zum Portal sollte deshalb `proxy_set_header X-Real-IP $remote_addr;` setzen (überschreibt, was der Client schickt); die Einrichtungsskripte für Cockpit und Dateimanager tun das.

| Operation | Argumente | Prüfung | Änderungsprotokoll |
|---|---|---|---|
| `origin.set` | `name`, `herkunft` | Benutzer muss ein reguläres Konto sein; Klassen und CIDR geprüft und normalisiert; nicht leer; mindestens ein aktiver Administrator mit Heimnetz | ja |
| `origin.default` | `herkunft` | wie oben (Regel für neue Benutzer) | ja |
| `origin.audit` | `herkunft_event` | nur `abgelehnt` und `sitzung_beendet`; Benutzer, Adresse, Klasse bereinigt | ist selbst der Eintrag |
| `tunnel.status` | – | nur lesend; prüft, ob die Kette in der Firewall existiert | – |
| `tunnel.preview` | `stufe` | nur Text, nichts geladen | – |
| `tunnel.apply` | `stufe`, `klasse` | Parameter aus der **eigenen** Konfiguration (Tabelle, Kette, Peer, Ports) mit festen Mustern geprüft; `nft -c -f`, dann Rückfall-Timer (`systemd-run`), dann `nft -f` | ja |
| `tunnel.confirm` | `id`, `token`, `klasse` | Token (Hash), Frist, Klasse des Bestätigenden | ja (Token als `***`) |
| `tunnel.prepare` | – | Datei und Kette aus der **eigenen** Konfiguration (`vorbereitung_datei`, `vorbereitung_kette`); Textpatch nur für `chain zugang` und `jump zugang`, Sicherung `.vor-zugang`, `nft -c`, atomar, bei Fehler Wiederherstellung; ohne Änderung, wenn die Kette schon läuft | ja |
| `tunnel.revert` | `id` | lädt die zuletzt bestätigte Datei bzw. die erzeugten Regeln der vorigen Stufe | ja |

Die Regeln je Benutzer liegen in `[networks] login_origin_file` (JSON, 0600, root); `AccountStatus` und `auth.verify` liefern sie dem Web-Dienst mit. Der ausstehende Tunnelwechsel liegt in `helper.state_dir/tunnelzugang-ausstehend.json`; `nasportal tunnel-rollback` (vom Timer) und der Helfer beim Start räumen ihn auf.

Notfall ohne Portal: `sudo nasportal tunnel-prepare [--config DATEI]` führt dieselbe Vorbereitung aus (Audit `tunnel.prepare`, Benutzer aus `SUDO_USER`).
