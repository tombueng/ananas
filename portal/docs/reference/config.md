# Konfigurationsreferenz

Alle Schlüssel der Portal-Konfiguration `/etc/nasportal/config.toml` (mitgelieferte Beispieldatei: `nasportal example-config`). Danach die Konfigurationen von
**ananas-chronik**, **ananas-appupdate**, **nasmelder (Pulse)** und **luefter** sowie die wichtigsten Dateien außerhalb der TOML-Dateien.

!!! note "Regeln für alle Dateien"
    * **Unbekannte Schlüssel sind ein Fehler** (Tippfehler fallen sofort auf): Portal, Chronik, Appupdate und nasmelder lehnen die Datei ab.
    * Fehlende Schlüssel bekommen die **Vorgabe** (Spalte *Vorgabe* = Wert im Code, `Defaults()`); die Beispieldatei kann abweichen, wo sie Werte ausdrücklich setzt.
    * Prüfen ohne Neustart: `nasportal check-config [DATEI]` (Ausgabe `Warning: …` je veralteten Schlüssel, Exit 1 bei Fehlern).
    * Änderungen wirken nach `sudo systemctl restart nasportal nasportal-helper` (nasmelder: `reload`).
    * Pfade müssen, wo nichts anderes steht, absolut sein; ein leerer Pfad schaltet die zugehörige Funktion ab.

## nasportal

### `[server]`

| Schlüssel | Vorgabe | Bedeutung | Prüfung |
|---|---|---|---|
| `http` | `":5000"` | HTTP-Port; bei aktivem HTTPS nur Weiterleitung. `""` = aus | `host:port`, 1–65535; http und https nicht beide leer |
| `https` | `":5001"` | HTTPS-Port. `""` = aus (dann liefert HTTP direkt; nur hinter TLS-Proxy sinnvoll) | wie oben |
| `redirect_http` | `true` | HTTP leitet auf HTTPS um | |
| `tls_cert`, `tls_key` | `""` | eigenes Zertifikat (PEM). Leer = selbstsigniertes ECDSA-Zertifikat unter `state_dir` | nur zusammen |
| `state_dir` | `"/var/lib/nasportal"` | Ablage des Web-Dienstes (gehört `nasportal`): Zertifikat, `oidc-signing-key.pem`, `sessions.json`, `trusted-devices.json`, `gateway.json`, `history/` | nicht leer |
| `cookie_suffix` | `""` | wird an die Namen der Portal-Cookies angehängt. Nötig, wenn ein zweites Portal unter demselben Rechnernamen erreichbar ist (z. B. über einen anderen Port weitergeleitet): Browser teilen Cookies zwischen allen Ports. Ändern meldet alle ab und vergisst gemerkte Geräte | `a-z`, `0-9`, `-`, höchstens 16 Zeichen |
| `hsts` | `false` | `Strict-Transport-Security` senden. `false` sendet bei TLS `max-age=0` (HSTS gilt je Hostname für alle Ports und würde HTTP-Apps anderer Ports aussperren) | |

Kommandozeile überschreibt: `--http`, `--https` (`off` schaltet HTTPS ab), `--state-dir`.

### `[auth]`

| Schlüssel | Vorgabe | Bedeutung | Prüfung |
|---|---|---|---|
| `admin_groups` | `["administrators","sudo"]` | nur Mitglieder dürfen sich anmelden (und OIDC/`auth_request` nutzen) | nicht leer, gültige Gruppennamen |
| `session_idle_minutes` | `60` | Abmeldung nach so vielen Minuten ohne Bedienung | 1–10080 |
| `session_max_hours` | `12` | spätestens danach neue Anmeldung | 1–720 |
| `max_failures` | `5` | Fehlversuche je IP (je Benutzername doppelt so viele), dann Sperre | 1–100 |
| `lockout_minutes` | `10` | Dauer der Sperre | 1–1440 |
| `totp_required_groups` | `[]` | Mitglieder müssen TOTP einrichten, bevor sie das Portal nutzen können | Gruppennamen |
| `totp_dir` | `"/etc/nasportal/totp"` | TOTP-Datei je Benutzer (root, 0600; Ordner 0700) | absolut, nicht `/` |
| `totp_issuer` | `""` | Name in der Authenticator-App; leer = `ui.title` bzw. Rechnername | ≤ 64 Zeichen, kein `:` |
| `jwt_key` | `"/etc/nasportal/jwt-dateimanager.key"` | Schlüssel der signierten Token (HS256, 5 min) für `auth_request` (Dateimanager, Cockpit). `""` = keine Token. Der Helfer legt die Datei beim Start an (`root:nasportal 0640`) | absolut |
| `trust_device_days` | `365` | „Diesem Gerät vertrauen“: so lange reicht nach einem TOTP-Code das Passwort. `0` = aus | 0–3650 |
| `remember_days` | `30` | „Angemeldet bleiben“: Leerlaufgrenze. `0` = aus | 0–365, nicht größer als `remember_max_days` |
| `remember_max_days` | `365` | Höchstdauer einer „Angemeldet bleiben“-Sitzung | 1–3650 |
| `passkeys` | `false` | Passkeys (WebAuthn) als zweiter Faktor und für die Anmeldung ohne Passwort; Ablage `<totp_dir>/passkeys/<user>.json`. Aus = nichts ändert sich, siehe [Passkeys](../admin/passkeys.md) | `true`/`false`; mit `true` muss sich eine RP-ID ergeben |
| `passkey_user_verification` | `"preferred"` | `"required"`: immer PIN/Fingerabdruck, Schlüssel ohne Benutzerprüfung werden abgelehnt | `preferred`, `required` |
| `passkey_rp_name` | `""` | Name, den der Authenticator zeigt; leer = `ui.title` bzw. Rechnername | ≤ 64 Zeichen |
| `passkey_rp_id` | `""` | Relying-Party-ID (Rechnername); leer = Host von `oidc.issuer`, sonst `gateway.host` | Rechnername, keine IP, kein Port |
| `passkey_origins` | `[]` | erlaubte Ursprünge; leer = Issuer und `https://<RP-ID>[:Port von server.https]` | `https://…` (Host gehört zur RP-ID) |

### `[helper]`

| Schlüssel | Vorgabe | Bedeutung |
|---|---|---|
| `socket` | `"/run/nasportal/helper.sock"` | Unix-Socket des Root-Helfers (Modus 0660, Gruppe `allowed_group`). `""` = ohne Helfer; dann muss das Portal als root laufen (nicht empfohlen) |
| `allowed_group` | `"nasportal"` | nur root und der Web-Dienst (Hauptgruppe dieser Gruppe) dürfen den Helfer ansprechen (`SO_PEERCRED`) |
| `state_dir` | `"/var/lib/nasportal-helper"` | Zustand des Helfers (ausstehende Änderungen, Sicherungssätze); root 0700; **muss getrennt** von `server.state_dir` liegen |

### `[hardware]`

| Schlüssel | Vorgabe | Bedeutung |
|---|---|---|
| `model` | `"DS218+"` | Modellname für die Oberfläche |
| `state_file` | `"/run/ds218plus/state.json"` | Zustand von `ds218plus-hw` (nur lesen) |
| `cmd_file` | `"/run/ds218plus/cmd"` | Befehlsdatei (atomar schreiben; `ds218plus-hw` liest alle 0,15 s) |

### `[ui]`

| Schlüssel | Vorgabe | Bedeutung |
|---|---|---|
| `title` | `""` | Anzeigename; leer = Rechnername |
| `theme` | `"auto"` | `auto`, `light` oder `dark` |
| `language` | `"de"` | `de` oder `en` |
| `show_hostname_on_login` | `true` | Rechnername auf der Anmeldeseite |

### Kleine Abschnitte für Anzeige und Quellen

| Abschnitt | Schlüssel | Vorgabe | Bedeutung |
|---|---|---|---|
| `[services]` | `units` | leer (Beispieldatei listet 11 Units) | systemd-Units für „Dienste“ und die Protokollseite; Endung `.service`, `.socket`, `.timer`, `.mount`, `.target` oder `.path` |
| `[docker]` | `socket` | `/var/run/docker.sock` | Docker-Engine-Socket |
| `[vms]` | `uri` | `qemu:///system` | libvirt-URI für `virsh` und `virt-clone`; die Schalter der VM-Snapshots liegen in `<helper.state_dir>/vm-snapshots.json` ([VM-Snapshots](../admin/vm-snapshots.md)) |
| | `cockpit_url` | `https://{host}:9090/machines` | Link zur Cockpit-Konsole; `{host}` = Hostname aus der Adresszeile |
| | `image_dir` | `/var/lib/libvirt/images` | Ordner für die Platten von VMs, die das Portal anlegt (Home-Assistant-Assistent) |
| `[updates]` | `cache_minutes` | `30` | apt-Simulation höchstens so oft (1–1440) |
| | `unattended_log` | `/var/log/unattended-upgrades/unattended-upgrades.log` | Protokoll der automatischen Updates |
| | `unattended_conf` | `/etc/apt/apt.conf.d/53ananas-neustart` | enthält `Automatic-Reboot-Time` (änderbar im Portal) |
| | `images` | `true` | Container-Images gegen die Registry prüfen (anonym, nur HEAD) |
| | `image_hours` | `6` | Ergebnis so lange wiederverwenden (1–168) |
| | `image_local_registries` | `[]` | Registries im Heimnetz, die trotz privater Adresse angefragt werden dürfen (alles andere muss öffentlich sein) |
| `[ups]` | `enabled` | `false` | USV-Anzeige (NUT) einschalten, siehe [USV](../admin/ups.md) |
| | `nut_host`, `nut_port` | `localhost`, `3493` | NUT-Server (`upsd`); Port 1–65535 |
| | `ups_name` | `ups` | Name aus `ups.conf` (Buchstaben, Ziffern, `_.-`) |
| | `shutdown_order` | `["vm:homeassistant","docker"]` | Reihenfolge fürs Herunterfahren, nur in die Statusdatei geschrieben; Einträge `docker`, `vm:<Name>`, `container:<Name>` |
| | `low_battery_percent` | `30` | im Batteriebetrieb darunter: `shutdown_recommended` (1–99) |
| | `runtime_min_seconds` | `300` | im Batteriebetrieb darunter: `shutdown_recommended` (0–86400) |
| | `status_file` | `/run/ananas/ups.json` | Statusdatei für nasmelder; `""` = nicht schreiben |
| `[client_backup]` | `enabled` | `false` | PC-Sicherung (Kopia-Server für PCs und Macs) einschalten; aus = nichts wird angelegt oder gestartet ([PC-Sicherung](../admin/client-backup.md)) |
| | `repo_dir` | `/volume1/clients-backup/kopia-repo` | Kopia-Repository der Geräte (sauberer absoluter Pfad); der übergeordnete Ordner muss existieren |
| | `state_dir` | `/var/lib/ananas-client-backup` | Geräteliste, Kopia-Konfiguration, Zertifikat und Repository-Passwort (root, 0700) |
| | `env_file` | `/etc/ananas/client-backup.env` | Umgebung der Einheit `ananas-client-backup.service` (root, 0600), vom Helfer geschrieben |
| | `kopia` | `/usr/bin/kopia` | Kopia-Programm |
| | `listen`, `port` | `0.0.0.0`, `51515` | Adresse des Servers (nur private, Loopback- oder unbestimmte Adresse) und Port (1024–65535); die Einheit lässt nur LAN und Tunnel zu |
| | `server_host` | `nas1.local` | Name oder Adresse in den Einrichtungsskripten |
| | `stale_days` | `3` | Gerät ohne Snapshot so lange gilt als veraltet (1–365) |
| | `keep_daily`, `keep_weekly`, `keep_monthly` | `14`, `8`, `12` | Aufbewahrung beim Anlegen des Repositorys (1–3650, 0–520, 0–240); danach in der Seite änderbar (`devices.json`) |
| | `status_file` | `/run/ananas/client-backup.json` | Statusdatei für Pulse; `""` = nicht schreiben |
| | `interval_seconds` | `900` | Abstand der Prüfung im Helfer (30–86400) |
| `[app_progress]` | `enabled` | `true` | Fortschrittszähler laufender Apps (Immich, Katalog-Apps mit `[progress]`) lesen; die Abfragen laufen nur, solange der Container der App läuft, siehe [App-Katalog](../admin/catalog.md) |
| | `cache_seconds` | `30` | Wie lange ein Ergebnis wiederverwendet wird (5–3600) |
| `[push]` | `enabled` | `false` | Web-Push aufs Handy einschalten, siehe [Handy-App](../admin/pwa.md#web-push-benachrichtigungen-aufs-handy) |
| | `subject` | `""` | Absenderkennung gegenüber den Push-Diensten (RFC 8292 `sub`): `mailto:adresse` oder `https://…`; Pflicht, sobald `enabled = true` |
| | `key_file` | `/etc/nasportal/push-vapid.key` | privater VAPID-Schlüssel (P-256, PEM); der Helfer legt ihn beim ersten Gebrauch an (0600, Besitzer `owner`) |
| | `hook_token_file` | `/etc/nasportal/push-hook-token` | Bearer-Token für `POST /api/push/hook` (Pulse-Webhook), 0600, vom Helfer angelegt |
| | `store_file` | `/var/lib/nasportal/push-devices.json` | Abonnements der Geräte (JSON, 0600, vom Web-Dienst geschrieben) |
| | `owner` | `nasportal` | Besitzer der beiden Geheimnisdateien; `""` = nicht ändern |
| | `ttl_seconds` | `86400` | Wie lange ein Push-Dienst eine Nachricht für ein ausgeschaltetes Gerät aufhebt (60–2419200) |
| | `max_devices_per_user` | `10` | Abonnements je Benutzer (1–100) |
| `[quotas]` | `warn_percent` | `90` | Standardschwelle der Quotenwarnung in Prozent (1–99), je Freigabe überschreibbar; siehe [Quoten](../admin/quotas.md). Quoten selbst schaltet nur ein Administrator in der Oberfläche ein |
| | `status_file` | `/run/ananas/quotas.json` | Statusdatei für Pulse; `""` = nicht schreiben |
| | `interval_seconds` | `300` | Abstand der Messung für die Statusdatei (30–86400) |
| `[tenants]` | `enabled` | `false` | Mandanten einschalten (eigene Bereiche mit Nutzern, Ordner und Grenzen); aus: alle Mandanten-Routen antworten 404, nur Administratoren können sich anmelden. Siehe [Mandanten](../admin/tenants.md) |
| | `base` | `/volume1/tenants` | Ordner, unter dem jeder Mandant `<base>/<id>/` bekommt (absolut, nicht `/`) |
| `[hosting]` | `enabled` | `false` | App **Websites** einschalten (ein kleiner Container je Website); aus: alle `/api/hosting/…`-Routen antworten 404, die Seite ist unsichtbar, `capabilities.hosting` ist `false`. Braucht Docker. Siehe [Websites](../admin/hosting.md) |
| | `base` | `/volume1/hosting` | Ordner der Websites der Geräteebene `<base>/<id>/{www,data,logs}` (absolut, nicht `/`); Websites eines Mandanten liegen in `<tenants.base>/<mandant>/sites/<id>/` |
| | `update_window` | `03:00-05:00` | tägliches Fenster `HH:MM-HH:MM` (Ortszeit, mindestens 30 Minuten) für Image-Updates; jede Website darf ein eigenes wählen, aber nicht abschalten |
| | `port_min`, `port_max` | `18000`, `18999` | Host-Ports (nur `127.0.0.1`) der Web-Container; je Website zwei (laufende und neue Version beim Update) |
| | `health_timeout_seconds` | `300` | so lange darf ein neuer Container bis „gesund“ brauchen (10–3600) |
| | `domain_suffixes` | `[]` | Mandanten dürfen nur Namen unterhalb dieser Domains eintragen; **leer = Mandanten dürfen keine eigenen Domains eintragen** (der Sysadmin ist nie beschränkt; schon eingetragene fremde Namen bleiben und werden markiert) |
| | `tenant_public` | `false` | Mandanten dürfen eine Website „aus dem Internet erreichbar“ schalten; aus: nur der Sysadmin |
| | `max_site_ram_mb`, `max_site_cpus` | `0` (= 4096 MB, 4 CPUs) | Obergrenze je einzelner Website für Mandanten-Konten (`-1`/`-1` = keine; der Sysadmin ist nicht beschränkt), zusätzlich zu den Summen-Grenzen des Mandanten |
| | `databases` | `false` | gemeinsame Datenbankserver (MariaDB, PostgreSQL) einschalten: ein Container je Engine für das ganze Gerät, eine Datenbank und ein Benutzer je Website; aus: alle `…/databases`-Routen antworten 404. Siehe [Datenbanken](../admin/hosting.md#datenbanken) |
| | `mariadb_ram_mb`, `postgres_ram_mb` | `512`, `384` | Speichergrenze der beiden Datenbank-Container (128–16384 MB) |
| | `sftp` | `false` | Dateizugriff per SFTP einschalten (ein Container, je Konto eine Sperrzone mit `www/` und `data/` einer Website); aus: alle `…/sftp`-Routen antworten 404. Siehe [Dateizugriff](../admin/hosting.md#dateizugriff-sftp) |
| | `sftp_port` | `2022` | Port des SFTP-Servers auf dem Gerät (1024–65535, nicht 2200/2222, nicht im Web-Port-Bereich). Der Port wird **nicht** automatisch im Router oder in der Firewall geöffnet |
| | `sftp_passwords` | `false` | Passwort-Anmeldung für SFTP-Konten erlauben (sonst nur SSH-Schlüssel); braucht `sftp = true` |
| | `sftp_bind` | `""` | IPv4-Adresse, auf der der SFTP-Port veröffentlicht wird; leer = LAN-Adresse des Geräts (Schnittstelle mit der Standardroute), nicht ermittelbar = `127.0.0.1`; `0.0.0.0` = alle Adressen |
| `[hosting.images]` | `<laufzeit>` oder `<laufzeit>-<version>` | – | überschreibt den Image-Verweis (Laufzeiten `static`, `php`, `python`, `node`, `java`), z. B. `php = "php:8.3-fpm-alpine"`; außerdem `mariadb` (Standard `mariadb:11.4`), `postgres` (`postgres:17-alpine`) und `sftp` (Basis-Image `alpine:3.22`, aus dem der SFTP-Container gebaut wird) |
| `[memory]` | `enabled` | `false` | Switch the page **Settings > Memory** on (zram, one swap file, selected `vm.*` values, I/O scheduler); off: the helper refuses every plan, apply and undo and reads nothing, `capabilities.memory` is `false`, the page explains the switch. See [Memory](../admin/memory.md) |
| `[sftp]` | `enabled` | `false` | Switch the **SFTP access** (tab *Shares > SFTP access*) on: a second sshd (`ananas-sftp.service`) with `internal-sftp` only, chroot per account, shares bind-mounted into it. Off: the helper refuses every plan, change, undo and check, nothing is installed, `capabilities.sftp` is `false`. See [SFTP access](../admin/sftp.md) |
| | `port` | `2023` | port of the second sshd (1024–65535, not 2022, 2200, 2222, not in the web port range of `[hosting]`); never opened in the router or firewall by the portal |
| | `passwords` | `false` | allow the Linux password of an account for SFTP logins (default: SSH keys only); needs `enabled = true` |
| `[cloudsync]` | `enabled` | `false` | Switch **Cloud sync** (page *Backup > Cloud sync*) on: copy or mirror folders of shares to S3, B2, Google Drive, OneDrive, Dropbox, WebDAV or SFTP with rclone (connections in `/etc/ananas/rclone.conf`, one systemd unit and timer per task). Off: the helper refuses every plan, change and test, the job units refuse to run, `capabilities.cloudsync` is `false`. The page is also hidden below 3 GB of RAM (DS213j) and shows `sudo apt install rclone` when `/usr/bin/rclone` is missing; the portal never installs it. See [Cloud sync](../admin/cloud-sync.md) |
| | `status_file` | `/run/ananas/cloud-sync.json` | status file for nasmelder (`updated`, `jobs[{name,last_ok,last_result,last_error,age}]`); `""` = do not write; an absolute path otherwise |
| `[logs]` | `manage` | `false` | Allow the log page to change the journald limits (drop-in `/etc/systemd/journald.conf.d/90-ananas.conf`) and to clean up the journal; off: the helper refuses plan, apply, undo and vacuum (reading logs is not switched). See [Logs](../admin/logs.md) |
| | `extra_units` | `[]` | systemd units administrators may read in addition to the built-in ones and `[services].units` (valid unit names only) |
| | `samba_log` | `/var/log/samba/log.smbd` | Samba log read for the sign-in view; a clean absolute path below `/var/log`, `""` = not read |
| `[power]` | `enabled` | `false` | Änderungen erlauben (Profile, Schlafen, Wake-on-LAN, Wecken). `false` = nur Messen und Anzeigen, siehe [Energie](../admin/power.md) |
| | `status_file` | `/run/ananas/power.json` | Statusdatei für Pulse und ananas-chronik; `""` = nicht schreiben |
| | `interval_seconds` | `30` | Abstand der Messschleife (10–3600) |
| | `price_per_kwh`, `currency` | `0.35`, `"EUR"` | Strompreis (0–10) und Währungskürzel |
| | `co2_grams_per_kwh` | `380` | CO2-Faktor; `0` blendet CO2 aus (0–2000) |
| | `default_profile` | `""` | Profil, das `nasportal power restore` beim Start anwendet, wenn keines bestätigt ist |
| | `trial_minutes` | `5` | Probezeit eines im Portal angewendeten Profils (0–120); `0` = keine Probe |
| | `net_interface` | `""` | physischer Port für EEE und Wake-on-LAN; leer = erkennen |
| `[power.model]` | `base_watts`, `cpu_idle_watts`, `cpu_max_watts` | `0` | Werte des Schätzmodells (0 = Vorgabe der Geräteklasse; 0–500 W) |
| | `hdd_active_watts`, `hdd_standby_watts`, `ssd_active_watts`, `ssd_standby_watts`, `fan_max_watts` | `0` | dito |
| | `psu_efficiency` | `0` | Netzteil-Wirkungsgrad 0,5–1,0 (0 = Vorgabe 0,85/0,8) |
| | `wall_offset_watts` | `0` | fester Aufschlag auf die Summe (−200…200); hat Vorrang vor der Kalibrierung im Portal |
| | `measured_idle_watts`, `measured_idle_notice` | `0`, `""` | eigener Messwert, wird nur neben der Schätzung angezeigt |
| `[power.sleep]` | `enabled` | `false` | Schlafen erlauben (zusätzlich zu `[power] enabled`) |
| | `mode` | `suspend` | `suspend` oder `poweroff` |
| | `defer_minutes` | `60` | so lange wird ein verhindertes Schlafen minütlich neu versucht (0–720) |
| | `block_on_smb`, `block_on_logins`, `block_on_vms`, `block_on_ups`, `block_on_network` | `true` | Prüfungen, siehe [Energie](../admin/power.md) |
| | `busy_net_kbps` | `256` | Netzverkehr (KiB/s), ab dem das Gerät als benutzt gilt (1–1000000) |
| | `busy_processes` | `kopia, rsync, restic, borg, apt, apt-get, dpkg, unattended-upgr, btrfs, mdadm, fsck, cryptsetup` | Programmnamen (`comm`, höchstens 15 Zeichen), die das Schlafen verhindern |
| | `ignore_vms` | `[]` | VM-Namen, die nicht verhindern |
| | `keep_awake_dir` | `/run/ananas/keep-awake` | Wachhalte-Dateien |
| | `post_wake_units` | `[]` | Units, die nach dem Aufwachen neu gestartet werden (z. B. `wg-quick@wg-nas2.service`) |
| | `rtc` | `rtc0` | RTC mit `wakealarm` |
| `[[power.peers]]` | `name`, `mac`, `broadcast`, `host`, `probe_port` | – | Wake-on-LAN-Ziele; `broadcast` leer = 255.255.255.255; `host`/`probe_port` (22) nur für die Erreichbarkeitsanzeige |
| `[power.profiles.<name>]` | `label`, `governor`, `epp`, `max_freq_percent`, `no_turbo`, `standby_minutes`, `sata_lpm`, `usb_autosuspend`, `pci_runtime_pm`, `eee`, `wol`, `fan`, `leds_off` | – | eigenes Profil oder Ersatz eines eingebauten (`performance`, `balanced`, `saving`); fehlende Felder lassen die Einstellung unberührt |
| `[storage_assistant]` | `enabled` | `false` | Speicher-Assistent für Schacht 2 (Btrfs-RAID1) einschalten; aus = der Helfer verweigert alle Schritte und führt keinen Plattenbefehl aus, siehe [Speicher-Assistent](../admin/storage-assistant.md) |
| | `mount` | `/volume1` | Btrfs-Volume, das erweitert wird (Verweise werden aufgelöst) |
| | `key_file` | `/etc/luks-keys/daten.key` | Schlüsseldatei des vorhandenen Datencontainers; der neue Container bekommt denselben Schlüssel |
| | `mapper_name`, `crypttab` | `daten2`, `/etc/crypttab` | Mapper-Name des neuen Containers; die crypttab muss ihn nennen, bevor die Platte aufgenommen wird (das Portal schreibt sie nie) |
| | `transports` | `["sata", "ata", "nvme"]` | erlaubte lsblk-Anschlussarten (`usb` nie) |
| | (Assistent 2) | – | Plattenmanager, neues Volume, Plattentausch und Rückbau haben **keine eigenen Schlüssel** und hängen am selben `enabled`. Sie nutzen `key_file` (LUKS2 je Platte), `mapper_name` (Ersatzplatte), `crypttab` (Prüfung der Zeile), `transports`, `max_backup_age_hours`/`backup_*`. Einhängepunkte eines neuen Volumes: genau eine Ebene unter `/srv` oder `/mnt` (nicht einstellbar). Loop-Geräte nimmt der Helfer nie an (nur der Test mit `ANANAS_LOOP_TESTS=1`) |
| | `max_backup_age_hours` | `24` | ältere oder unbekannte Sicherung braucht eine Bestätigung (1–720) |
| | `backup_trace_dir`, `backup_jobs` | `/var/lib/kopia`, `[]` | Ordner der `<Auftrag>.ok`-Spuren; leer = die jüngste aller Spuren zählt, sonst muss jeder genannte Auftrag frisch sein |
| | `status_file` | `/run/ananas/storage-raid.json` | Statusdatei für Pulse; `""` = nicht schreiben |
| | `interval_seconds` | `300` | Abstand der Messung für die Statusdatei (30–86400) |
| `[port_forwards]` | `enabled` | `false` | gewünschte Freigaben schalten, Schleife und Statusdatei einschalten; aus = nur anzeigen, nie am Router schreiben, siehe [Portfreigaben](../admin/port-forwards.md) |
| | `status_file` | `/run/ananas/portforwards.json` | Statusdatei für nasmelder; `""` = nicht schreiben |
| | `interval_seconds` | `60` | Abstand der Prüfrunde (10–86400) |
| | `ddns_name` | `""` | MyFRITZ-/DynDNS-Name für den DDNS-Assistenten |
| `[[port_forwards.forward]]` | `name`, `protocol`, `external` | – | Name (`A-Za-z0-9_.-`, eindeutig), `TCP` oder `UDP`, Port von außen (1–65535); Protokoll und Port nur einmal |
| | `internal` | wie `external` | Zielport |
| | `description` | Name | Beschreibung im Router |
| | `target` | diese NAS | private IPv4 des Ziels; leer = Adresse auf der Schnittstelle des Standard-Gateways |
| | `lease_seconds` | `0` | Laufzeit im Router (0 = dauerhaft, höchstens 604800); nie länger als bis `until` |
| | `enabled` | `true` | Schalterstellung, solange in der Oberfläche nichts gesetzt wurde |
| | `until` | `""` | `YYYY-MM-DD`: nach diesem Tag automatisch aus |
| | `auto_renew` | `false` | das Portal legt die Freigabe selbst wieder an bzw. erneuert sie, wenn sie gewünscht ist |
| `[network]` | `hide` | `["lo","veth","br-","docker","virbr","vnet","macvtap"]` | Schnittstellen mit diesen Namensanfängen ausblenden |
| `[omv]` | `socket` | `/var/run/openmediavault/engined.sock` | OMV-Anbindung (nur vorbereitet, nicht aktiv) |
| `[tasks]` | `timers` | paperless-ai-waechter, ladebericht, btrbk, apt-daily-upgrade, fstrim | Timer, die unter „Aufgaben“ steuerbar sind (`*.timer`) |
| `[stacks]` | `roots` | `["/volume1/docker","/opt"]` | Ordner, deren direkte Unterordner mit Compose-Datei Stapel sind (nicht `/`) |
| `[history]` | `dir` | `/var/lib/nasportal/history` | Ressourcenverlauf, alle 10 min angehängt. Leer = nur RAM |
| `[events]` | `apt_history` | `/var/log/apt/history.log` | Quelle der Zeitleiste |
| | `boot_attempt` | `/run/ds218plus/startversuch` | Startversuchszähler (0 normal, 2 Rückfall) |
| | `docker` | `true` | Container-Abstürze aus dem Docker-Ereignisprotokoll |
| `[melder]` | `status` | `/run/nasmelder/state.json` | Zustand von nasmelder (nur lesen) |
| | `config` | `/etc/nasmelder/config.toml` | Kanäle bearbeiten; `""` schaltet die Einstellungsseite ab |
| | `unit`, `binary` | `nasmelder.service`, `/usr/bin/nasmelder` | für Neustart und Testnachricht |
| `[chronik]` | `socket` | `/run/ananas-chronik/api.sock` | Verlaufsdatenbank; leer = aus. `nasportal` muss in der Gruppe `ananas-chronik` sein |

### `[samba]` und `[snapshots]`

| Schlüssel | Vorgabe | Bedeutung |
|---|---|---|
| `samba.conf` | `/etc/samba/smb.conf` | `""` = Freigaben-Seite aus |
| `samba.index` | `/etc/samba/freigaben.conf` | eine `include`-Zeile je Freigabe |
| `samba.shares_dir` | `/etc/samba/freigaben.d` | eine Datei je Freigabe |
| `samba.volume` | `/volume1` | neue Freigaben entstehen hier als Btrfs-Subvolume |
| `samba.exports_dir` | `/etc/exports.d` | NFS-Exportdateien `ananas-<Freigabe>.exports`; `""` = NFS-Schalter aus |
| `snapshots.dir` | `/volume1/.snapshots` | btrbk-Snapshots; `""` = Seite aus |
| `snapshots.max_age_hours` | `3` | Hinweis, wenn der neueste Snapshot älter ist (0 = nie; 0–8760) |
| `snapshots.retention` | `"24h 14d 8w 6m"` | nur Anzeige |
| `snapshots.timer` | `btrbk.timer` | für „letzter/nächster Lauf“ |

### `[accounts]` und `[admin]`

| Schlüssel | Vorgabe | Bedeutung |
|---|---|---|
| `accounts.min_uid` | `1033` | nächste freie UID ab diesem Wert (1000–59999) |
| `accounts.home_base` | `/volume1/homes` | Home-Ordner `<home_base>/<name>` |
| `accounts.samba_home` | `/srv/samba-home` | Verknüpfung für die Freigabe `home` |
| `accounts.assignable_groups` | `["administrators","sudo","docker","libvirt","users"]` | im Portal vergebbare Gruppen (plus selbst angelegte) |
| `accounts.min_password` | `10` | Mindestlänge (8–128) |
| `admin.audit_log` | `/var/log/nasportal/audit.log` | Änderungsprotokoll (JSON-Zeilen, Passwörter entfernt) |
| `admin.jobs_dir` | `/var/log/nasportal/jobs` | Ausgabe der Hintergrund-Jobs |
| `admin.backup_dir` | `/var/lib/nasportal-helper/backup` | Sicherungskopien vor Änderungen; liegt der Wert in `server.state_dir`, ersetzt ihn die Prüfung mit einer Warnung |
| `admin.backup_keep_days` / `backup_keep_sets` | `90` / `200` | Sicherungssätze danach löschen (1–3650 / 10–100000); täglich im Helfer |

### `[catalog]` und `[gateway]`

| Schlüssel | Vorgabe | Bedeutung |
|---|---|---|
| `catalog.dir` | `/usr/share/nasportal/catalog` | Vorlagen (`meta.toml` + `compose.yaml`); fehlt der Ordner, gilt die eingebaute Kopie |
| `catalog.apps_dir` | `/volume1/docker` | installierte Apps `<apps_dir>/<app>/` (nicht `/`) |
| `catalog.reserved_ports` | 20 Ports (22, 80, 139, 443, 445, 2200, 2283, 3000, 5000–5003, 5020, 8099, 8124, 8443, 8777, 8778, 9090, 51820) | Ports, die eine Katalog-App nie belegt (die Beispieldatei nennt eine kürzere Liste; gilt, wenn gesetzt) |
| `gateway.state` | `/var/lib/nasportal/gateway.json` | Dienste und Standardwerte |
| `gateway.sites_available`, `sites_enabled` | `/etc/nginx/sites-available`, `…/sites-enabled` | `sites_available = ""` schaltet das Gateway ab |
| `gateway.cert_dir` | `/etc/letsencrypt/live` | `<Name>/fullchain.pem` |
| `gateway.pages_dir` | `/var/lib/nasportal/gateway-pages` | Fehlerseiten (nginx liefert sie unter `/_gw/`) |
| `gateway.log_dir` | `/var/log/nginx` | `gateway-<id>.log` |
| `gateway.nginx_binary` | `nginx` | |
| `gateway.host` | `""` | Name der HTTPS-Adressen; leer = Host von `oidc.issuer` |
| `gateway.port_offset` | `10000` | interner Port = Webport + Offset (nächster freier; 0–60000) |
| `gateway.direct_file` | `/var/lib/nasportal/gateway-direct.nft` | Regeln der optionalen Direktzugriff-Sperre für VMs (`.confirmed` = bestätigter Stand) |
| `gateway.direct_family`, `direct_table` | `inet`, `gw_vm` | nft-Familie (`inet` oder `bridge`) und Tabellenname |
| `gateway.direct_allow` | `[]` | weitere Adressen/Netze, die den gesperrten VM-Port weiter direkt erreichen (die Adressen der Maschine selbst immer) |

Katalog-Vorlagen: Ordner `<id>/` mit `meta.toml`, `compose.yaml` und optional `icon.svg` (ausgeliefert über `GET /api/catalog/{id}/icon`); der Katalog enthält mehrere Dutzend Apps. Felder von `meta.toml` u. a.: `id`, `name`, `description`, `description_en`, `long_description`, `long_description_en` (Absätze durch Leerzeilen), `category`, `image`, `license`, `homepage`, `web_port`, `web_path`, `web_scheme`, `memory_mb`, `ports`, `folders`, `owner`, `notice`. Die Anzeige der Langtexte im Frontend fehlt noch (**offen**). Umbenennungen: `[anpassung]` → `[customization]`, `kein_sso` → `no_sso`, `kein_sso_en` → `no_sso_en`, `lokal_aus` → `local_off`; alte Namen werden in fremden Katalogordnern weiter gelesen. Werte von `sso`: `yes`, `manual`, `no` (in alten Katalogordnern `ja`, `manuell`, `nein`, die der Leser übersetzt; die Vorlagen des Pakets nutzen die englischen). Aufbau der Vorlagen: [App-Katalog](../admin/catalog.md).

### `[guard]` (Firewall mit automatischer Sperre)

Siehe [Firewall](../admin/firewall-guard.md). Vorgabe: aus, es ändert sich nichts auf dem System.

| Schlüssel | Vorgabe | Bedeutung |
|---|---|---|
| `enabled` | `false` | `nasportal guard restore` lädt die Tabelle beim Start auch ohne vorherige Bestätigung; ein Klick auf der Seite oder `guard off` hat Vorrang |
| `table` | `ananas_guard` | Name der nft-Tabelle (Familie `inet`) |
| `never_ban` | `["127.0.0.0/8","::1/128","fe80::/10","192.168.1.0/24","10.213.218.0/24"]` | Quellen, die nie gesperrt werden (Adressen oder Netze); `[networks]`, die Adressen des Geräts und Loopback kommen immer dazu |
| `login` | `true` | Quelle: Sperr-Ereignisse der Login-Sperre |
| `ssh` | `false` | Quelle: fehlgeschlagene SSH-Anmeldungen aus dem Journal |
| `threshold` | `3` | Sperr-Ereignisse (N) bis zur Sperre (1–100) |
| `ssh_threshold` | `5` | fehlgeschlagene SSH-Anmeldungen bis zur Sperre (1–1000) |
| `window_minutes` | `60` | Zeitfenster T (1–10080) |
| `ban_minutes` | `60` | Dauer D der ersten Sperre, verdoppelt je Wiederholung (1–10080) |
| `max_ban_hours` | `24` | längste Sperre (1–720) |
| `confirm_seconds` | `90` | Zeit zum Bestätigen einer Aktivierung (20–600) |
| `status_file` | `/run/ananas/guard.json` | Statusdatei für Pulse; `""` = nicht schreiben |

Die Seite *Firewall* speichert N, T, D und die Quellenschalter im Zustand des Helfers (`<helper.state_dir>/guard/`); diese Werte gelten vor den Vorgaben hier.

### `[backup]` (eingehende Sicherungen)

| Schlüssel | Vorgabe | Bedeutung |
|---|---|---|
| `backup.key_dir` | `/etc/ssh/sicherung` | `<konto>.keys` mit den SSH-Schlüsseln der Gegenstelle |
| `[[backup.incoming]]` `name` | `Remote` | Anzeigename (eindeutig, ≤ 64 Zeichen) |
| `path` | `/volume1/Backup-Remote/kopia-nas2` | Ordner, in den die Gegenstelle per SFTP schreibt (sauber, absolut, nicht `/`) |
| `account` | `nas2-backup` | SFTP-Konto |
| `share` | `""` | Freigabe, deren btrbk-Snapshots den Ordner schützen; leer = erster Ordner unter `/volumeN` |

### `[backup.cloud]` (zweites Kopia-Ziel in der Cloud)

Standard: aus. **Zugangsdaten gehören nie hierher** (ein Schlüssel wie `access_key` ist ein Konfigurationsfehler); der Helfer schreibt sie nach `env_file` (root, 0600). Anleitung: [Cloud-Sicherung](../admin/cloud-backup.md).

| Schlüssel | Vorgabe | Bedeutung |
|---|---|---|
| `backup.cloud.enabled` | `false` | Assistent und Auftrag zulassen; aus = nichts wird verbunden, angelegt oder hochgeladen |
| `provider`, `endpoint`, `bucket`, `prefix`, `region` | `""` | füllen den Assistenten vor. `provider` leer, `s3`, `b2`, `wasabi`, `minio`, `sftp` oder `rclone`; `endpoint` Rechnername mit optionalem Port, **nur https** (`http://` wird abgelehnt); `bucket` 3–63 Zeichen `a-z 0-9 . -`; `prefix` Buchstaben, Ziffern und `. _ - /`, kein `..`; `region` Kleinbuchstaben, Ziffern, `-` |
| `script` | `/usr/lib/ananas/ananas-cloud-backup` | Root-Skript |
| `env_file` | `/etc/ananas/cloud-backup.env` | Zugangsdaten des Speichers (root, 0600), vom Skript geschrieben |
| `kopia_dir`, `lib_dir`, `unit_dir` | `/etc/kopia`, `/var/lib/kopia`, `/etc/systemd/system` | Ort von `cloud/passwort`, Statusdateien `cloud.*` und Einheiten `kopia-cloud*` |
| `source_roots` | `["/volume1"]` | nur Ordner darunter lassen sich wählen (nicht leer) |
| `default_sources` | `[]` | im Assistenten vorgewählt; leer = nichts (nur Wichtiges sichern) |
| `exclude` | `["Backup-Remote", "clients-backup"]` | Ordnernamen unter den Wurzeln, die nicht angeboten werden (dazu die Ordner aus `[[backup.incoming]]` und `client_backup.repo_dir`) |
| `default_day`, `default_time` | `sun`, `03:00` | Vorgabe für den Zeitplan (`daily`, `mon` … `sun`; `HH:MM`) |
| `default_throttle_mbit` | `20` | Upload-Grenze in Mbit/s (1–10000) |
| `test_seconds` | `45` | Zeitlimit des Verbindungstests (5–300) |

### `[networks]`, `[tunnel_access]`, `[network_settings]`, `[power_schedules]`, `[getting_started]`

| Schlüssel | Vorgabe | Bedeutung |
|---|---|---|
| `networks.lan` | `[]` (= `127.0.0.0/8, ::1/128, 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 169.254.0.0/16, fc00::/7, fe80::/10`) | Netze der Klasse `lan`; globale IPv6-Präfixe eigener Schnittstellen kommen automatisch dazu |
| `networks.tunnel` | `[]` (= `10.213.218.0/30`) | Klasse `tunnel`; wird **zuerst** geprüft, der Rest ist `internet`. Loopback und Docker-Brücken zählen als `lan` |
| `networks.login_origin_file` | `/etc/nasportal/login-origins.json` | Anmelderegeln je Benutzer (nur der Helfer schreibt); fehlt die neue Datei und gibt es die alte, wird `anmeldeherkunft.json` genutzt |
| `tunnel_access.file` | `/etc/ananas/tunnel-zugang.nft` | nft-Datei, die das Portal schreibt (nur die Kette `chain` leeren/füllen); `""` = aus |
| `tunnel_access.table` | `inet tunnel_nas2` (DS213j: `inet filter`) | nft-Tabelle |
| `tunnel_access.chain` | `zugang` | leere Kette in der festen Firewall |
| `tunnel_access.peer` | `10.213.218.2` (DS213j: `10.213.218.1`) | Tunneladresse der Gegenstelle; erzeugte Regeln passen nur auf sie |
| `tunnel_access.app_ports` | `[]` | HTTPS-Ports, die die Stufe `portal_and_apps` zusätzlich zum Portal-Port öffnet |
| `tunnel_access.blocked_ports` | `[]` | bleiben auch bei `all` zu |
| `tunnel_access.confirm_seconds` | `90` | Bestätigungsfrist, danach Rücknahme (15–900) |
| `tunnel_access.prepare_file`, `prepare_chain` | `/etc/nftables.d/tunnel-nas2.nft`, `input` (DS213j: `/etc/nftables.conf`, `aus_nas1`) | ältere Firewall vorbereiten (leere Kette + `jump`); leer = nicht angeboten |
| `network_settings.interface` | `br0` | Schnittstelle der Netzwerkbearbeitung |
| `network_settings.network_file` | `/etc/systemd/network/22-br0.network` | `""` = Bearbeiten aus; Endung `.network` |
| `network_settings.port_files` | `["/etc/systemd/network/21-eth0.network"]` | Brückenmitglieder (gleiche MTU) |
| `network_settings.confirm_seconds` | `90` | Frist, 30–600 |
| `network_settings.notes` | ein Hinweistext (HA-VM, teddycloud) | Hinweise bei jeder Änderung |
| `power_schedules.unit_dir` | `/etc/systemd/system` | dort entstehen `nasportal-power-<id>.timer` (ältere Läufe hießen `nasportal-energie-*`) |
| `getting_started.immich_url` | `http://127.0.0.1:2283/api/server/config` | Prüfpunkt Immich (http/https) |
| `getting_started.dockge_db` | `/opt/dockge/data/dockge.db` | Dockge-Datenbank (Prüfung per `sqlite3`) |
| `getting_started.arcane` | `arcane` | Containername; `""` = keine Prüfung |
| `getting_started.certificate` | `""` | Zertifikatsdatei für den Prüfpunkt |
| `getting_started.certificate_days` | `7` | Warnschwelle in Tagen (0–365) |
| `getting_started.ha_backup_dir`, `ha_backup_days` | `/volume1/homeassistant-backup`, `8` | Home-Assistant-Sicherung muss jünger sein (1–365) |
| `getting_started.links` | leer | Ziele je Punkt überschreiben, z. B. `{ dockge = "http://{host}:5002/" }` |
| `getting_started.hidden` | `[]` | Punkte, die nicht erscheinen |

### `[oidc]` (zentrale Anmeldung)

Aus, solange `issuer` leer ist. Ausführlich mit Ablauf und Beispielen: [Zentrale Anmeldung (OIDC)](../admin/oidc.md).

| Schlüssel | Vorgabe | Bedeutung |
|---|---|---|
| `issuer` | `""` | öffentliche Adresse des Portals, `https`, ohne Pfad und ohne `/` am Ende, z. B. `https://nas.example.org:5001` (alle Apps tragen exakt diese Zeichenkette ein) |
| `allow_standard_users` | `false` | Main switch (set in the file only, restart): ordinary accounts (regular UID 1000-59999, no admin group, no tenant account, not locked or expired) may sign in to apps with their NAS password - only to apps whose `[[oidc.clients]]` entry names them (`allowed_users`, or a non-admin group of `allowed_groups` they have), never to the portal. Apps without such a list stay closed to them. See [Standard users](../admin/oidc.md#standard-users-normal-accounts) |
| `email_domain` | `""` | Benutzer ohne Eintrag in `[oidc.emails]` bekommen `<login>@<domain>`; leer = keine E-Mail-Angabe |
| `[oidc.emails]` | – | Adresse je Login, `login = "adresse"` |
| `[[oidc.clients]]` `id` | – | 1–64 Zeichen `A-Za-z0-9_.-`, eindeutig |
| `name` | – | Anzeigename |
| `secret_file` | – | Geheimnis, eine Zeile, mindestens 16 Zeichen, `root:nasportal 0640`; anlegen mit `nasportal oidc-client-secret <id>`; nicht für öffentliche Clients |
| `public` | `false` | App ohne Geheimnis; dann **PKCE S256 Pflicht**, Token-Endpunkt-Methode `none` |
| `redirect_uris` | – | genau verglichen; Muster mit `*`: `:*` jeder Port, `*.` Unterdomains (mindestens zwei Marken dahinter), `/*` am Ende Pfad und alles darunter; `http://localhost`, `127.0.0.1`, `[::1]` ohne Port gelten für jeden Port (RFC 8252); `http` nur für Heimnetz-Namen, sonst `https`; eigene Schemata für Handy-Apps |
| `post_logout_redirect_uris` | `[]` | erlaubte Rücksprünge nach der Abmeldung |
| `allowed_groups` | `[]` | Benutzer muss in einer sein; leer (mit leeren `allowed_users`) = jeder Portalbenutzer |
| `allowed_users` | `[]` | einzelne Logins zusätzlich zu den Gruppen |
| `allowed_tenants` | `[]` | tenant IDs: only members of these tenants may use the app, on top of the group/user rule; tenant accounts get into apps that list their tenant only (needs `[tenants] enabled`); see [Tenants](../admin/tenants.md) |
| `mfa` | `""` (= `never`) | `never`, `always`, `from_origins` |
| `mfa_origins` | `[]` | bei `from_origins` Pflicht: `lan`, `tunnel`, `internet` |
| `require_pkce` | `false` | Autorisierungsanfrage muss `code_challenge` (S256) tragen |
| `[oidc.clients.claims.<name>]` | – | Extra-Claim nur für diese App: `default` und/oder `by_group = [{group, value}]` (erste passende Gruppe gewinnt); reservierte Namen (`iss`, `sub`, `aud`, `groups`, `email` …) sind verboten |

Feste Werte im Code: Code gültig 60 s, Zugriffs- und ID-Token 1 h, Scopes `openid profile email groups`.

### `[[apps]]` (Kacheln)

| Schlüssel | Bedeutung |
|---|---|
| `name` | Pflicht, eindeutig (daraus entsteht die Kennung `Slug(name)`) |
| `description`, `description_en` | Beschreibung |
| `icon` | eines von `settings, container, terminal, image, folder, archive, home, file-text, radio, server, cloud, database, shield, globe, monitor, music, video, book, app` |
| `category` | Gruppierung |
| `url` | Pflicht, http/https; `{host}` = Hostname aus der Adresszeile |
| `health_url` | alle 60 s abgefragt (`{host}` = 127.0.0.1); leer = keine Prüfung |
| `health_insecure` | selbstsignierte Zertifikate bei der Prüfung erlauben |
| `embed` | App im Desktop-Fenster statt neuem Tab (https; der Proxy muss `frame-ancestors` für das Portal erlauben) |

## ananas-chronik

Datei `/etc/ananas-chronik/config.toml` (Konffile; ohne Datei gelten die Vorgaben). Quelle: `chronik/internal/config/config.go`, Details `chronik/README.md`.

| Schlüssel | Vorgabe | Bedeutung |
|---|---|---|
| `data` | `/volume1/.ananas/chronik` | Ordner mit `chronik.db` (+ `-wal`, `-shm`) |
| `socket` | `/run/ananas-chronik/api.sock` | Unix-Socket (0660, Gruppe `ananas-chronik`), voller Zugriff |
| `tcp` | `["127.0.0.1:8790"]` | TCP-Adressen, nur mit Bearer-Token (Docker: z. B. `172.17.0.1:8790` ergänzen) |
| `interval` | `1m` | Messintervall |
| `write_interval` | `5m` | gesammeltes Schreiben |
| `[limits]` `points_per_request` | `1000` | je Token |
| `requests_per_minute` | `120` | |
| `points_per_minute` | `3000` | |
| `series_per_app` | `200` | |
| `events_per_day` | `5000` | |
| `[processes]` `enabled` | `true` | Prozessmessung je Dienst/Container/VM |
| `min_cpu` | `1` | Schwelle in Prozent der ganzen Maschine |
| `min_mem_mb` | `0` (= 1,5 % des RAM, mindestens 8 MiB) | |
| `max_count` | `10` | höchstens so viele |
| `[apps]` `enabled`, `max_count` | `true`, `64` | Messung je Compose-Projekt (Reihen `app.<projekt>.*`) |
| `[vms]` `enabled`, `max_count` | `true`, `16` | VM-Speicher aus den Balloon-Statistiken (Reihen `vm.<name>.*`) |
| `[power]` `enabled`, `file`, `max_count` | `true`, `/run/ananas/power.json`, `40` | liest die Statusdatei des Energie-Kontrollzentrums und schreibt die Reihen `power.*` (nichts wird hier gemessen; Datei älter als 5 Minuten wird ignoriert), siehe [Energie](../admin/power.md) |
| `[targets]` | leer | Anzeigenamen der Sicherungsziele, `adresse = "Name"` |
| `[interfaces]` | leer | Tunnelschnittstelle je Ziel (Vorgabe: `10.213.218.2` → `wg-nas2`, `.1` → `wg-nas1`) |
| `[[job]]` `name`, `folders`, `interface` | – | Ergänzungen je Sicherungsauftrag |

Aufbewahrung (365 Tage, 10 GiB) steht **in der Datenbank**, nicht in der Datei (`PUT /v1/retention`, Portal-Seite „Aufbewahrung“).
Weitere Eingaben: `--container-names` (Vorgabe `/run/ananas-chronik-namen/container.tsv`, vom Timer als root geschrieben), `/etc/default/tunnel-drossel` (liest `SHARE_DAY|SHARE_NIGHT|NIGHT_FROM|NIGHT_TO`).

## ananas-appupdate

Datei `/etc/ananas-appupdate/config.toml` (ohne Datei gelten die Vorgaben). Quelle: `appupdate/internal/updater/config.go`, kommentiertes Beispiel `appupdate/config.example.toml`, Vorschlag für nas1: `appupdate/beispiel-nas1.toml`.

| Schlüssel | Vorgabe | Bedeutung |
|---|---|---|
| `apps_dir` | `/volume1/docker` | Ort der Katalog-Apps |
| `catalog_dir` | `/usr/share/nasportal/katalog` | Vorlagen für „neuere Vorlage“ |
| `catalog_mode` | `auto` | `auto`, `notify`, `off` für Katalog-Apps |
| `foreign_mode` | `notify` | wie oben für eingetragene Fremdprojekte |
| `check_time` | `10m` | Höchstdauer der Prüfung nach dem Start |
| `stable` | `90s` | so lange muss alles am Stück laufen |
| `interval` | `5s` | Abstand der Prüfungen |
| `keep_days` | `14` | Wiederherstellungspunkte erfolgreicher Updates |
| `state_dir` | `/var/lib/ananas-appupdate` | Zustand, Journal `running.json` |
| `status_file` | `/run/ananas/app-update.json` | Status (weltlesbar) |
| `chronik_socket` | `/run/ananas-chronik/api.sock` | Ereignisse `update.app` |
| `[[project]]` `name` | – | Compose-Projektname (`[a-z0-9][a-z0-9_-]{0,62}`) |
| `folder`, `files`, `env_file` | – | Ordner, Compose-Dateien, `.env` |
| `mode` | `notify` | `auto`, `notify`, `off` |
| `data` | – | Ordner mit dem App-Zustand (Wiederherstellungspunkt; Btrfs nötig) |
| `exclude_data` | – | beschreibbare Mounts, die nie zurückgespielt werden (Nutzdaten) |
| `web` | – | Adresse, die nach dem Update antworten muss (jede Antwort < 500) |
| `check_time` | | je Projekt |

## nasmelder (Pulse)

Datei `/etc/nasmelder/config.toml`; **alle Schlüssel mit Vorgabe und Erläuterung** stehen in der README von nasmelder
(Abschnitte „Konfiguration“ und „Die Prüfungen“) und in `nasmelder example-config`. Kurzüberblick:

| Bereich | Schlüssel (Vorgabe) |
|---|---|
| global | `hostname`, `interval` (5m), `check_timeout` (2m), `state_file` (`/var/lib/nasmelder/state.json`), `status_file` (`/run/nasmelder/state.json`), `isolate` (`["apt-get","journalctl"]`) |
| `[notify]` | `min_level` (warn), `warn_delay` (2h), `critical_delay` (5m), `remind` (24h), `resolve_delay` (10m), `quiet_hours` (22:00-07:00), `daily_report` |
| `[ntfy]` | `enabled`, `url`, `topic`, `token_file`, `click`, `tags`, `[ntfy.priority]` |
| `[mail]` | `enabled`, `host`, `port`, `security`, `username`, `password_file` (Modus 0600!), `from`, `to`, `link` |
| `[webhook]` | `enabled`, `url` (https; http nur für Heimnetz-Namen, keine Zugangsdaten in der URL), `token_file`, `timeout` (10s), `retries` (2, 0–5) |
| `[syslog]` | `enabled`, `network` (`""` = lokaler Socket, `udp`, `tcp`), `address`, `tag`, `facility` |
| `[checks.<name>]` | `enabled` und Schwellen je Prüfung: `smart`, `filesystem`, `btrfs`, `systemd`, `snapshots`, `hardware`, `updates`, `docker`, `vms`, `logins`, `certificates`, `backup` (`[[checks.backup.path]]`: `name`, `path`, `max_age`, `newest`, `level`, `unit`, `change_factor`, `change_floor_gb`, `change_off`), `restore_test` (`enabled`, `max_age` 14d, `report_every` 7d), `start` (`enabled`; unsauberer Neustart laut `nasmelder-startmarke.service`), `power` (`enabled`, `file` `/run/ananas/power.json`, `max_age` 15m; Hinweise des Energie-Kontrollzentrums, nasmelder 0.3.10, siehe [Energie](../admin/power.md)) |

Beschreibung der Kanäle und Prüfungen: [Pulse-Kanäle](../admin/pulse-channels.md), [Wiederherstellungsprobe](../admin/restore-test.md).

`--testdata` und `--debug` sind Kommandozeilenoptionen (siehe [Befehle](cli.md)).

## luefter

Datei `/etc/luefter.toml`, Zustand `/run/luefter/zustand.json`; Profile `leise`, `normal` (Vorgabe), `kuehl`, `voll`. Die Schlüssel sind deutsch benannt.

## Weitere Konfigurationsdateien (keine TOML)

| Datei | Gerät | Zweck |
|---|---|---|
| `/etc/default/tunnel-drossel` | beide | Anteil der Upload-Rate (`SHARE_DAY`, `SHARE_NIGHT`, `NIGHT_FROM`, `NIGHT_TO`; Vorgabe 50/80 %, 1–6 Uhr) |
| `/etc/kopia/<job>/` | Sender | `repository.config`, `umgebung`, `passwort` (Geheimnis), `known_hosts`, Auftragsdatei |
| `/etc/ssh/sicherung/<konto>.keys` | Empfänger | SSH-Schlüssel der Gegenstelle (`restrict …`) |
| `/etc/nftables.d/` (DS218+, Tunnel-Datei), `/etc/nftables.conf` (DS213j) | | feste Tunnel-Firewall mit leerer Kette `zugang` |
| `/etc/ananas/tunnel-zugang.nft` | beide | vom Portal geschriebene Regeln der gewählten Tunnelstufe |
| `/etc/apt/sources.list.d/ananas.sources`, `kopia.sources`, `/etc/apt/preferences.d/ananas.pref`, `/etc/apt/apt.conf.d/55ananas-repo` | beide | eigene Paketquelle |
| `/etc/samba/freigaben.conf`, `/etc/samba/freigaben.d/*` | DS218+ | vom Portal verwaltete Freigaben |
| `/etc/btrbk/btrbk.conf` | DS218+ | Snapshot-Zeitplan (`snapshot_preserve_min latest`) |
| `/etc/nginx/sites-enabled/ananas-gw-<id>.conf` | DS218+ | vom Gateway erzeugte Dienste |
