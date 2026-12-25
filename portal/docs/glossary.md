# Glossar

| Begriff | Bedeutung |
|---|---|
| **AnaNAS** | Projektname des selbst gebauten NAS-Systems; Name der eigenen APT-Quelle |
| **ananas-appupdate** | Programm für nächtliche Docker-App-Updates mit Wiederherstellungspunkt und Rückfall |
| **ananas-backup** | Skript: Kopia-Aufträge pausieren und fortsetzen  |
| **ananas-chronik / Chronik** | zentrale Verlaufsdatenbank (SQLite) für Messwerte, Sicherungsläufe, Updates, Ereignisse |
| **Adapter (Katalog-Anpassung)** | Code im Portal, der eine installierte Katalog-App an diese NAS anpasst (Portal-SSO, Registrierung aus, Zeitzone); siehe [Katalog anpassen](admin/katalog-anpassung.md) |
| **Audit-Log** | `/var/log/nasportal/audit.log`, Änderungsprotokoll des Helfers (JSON-Zeilen, ohne Geheimnisse; Texte in Listen wie Cron-Befehle sind auf 80 Zeichen gekürzt und Muster wie `password=…`, `token=…`, `user:pw@host` und `Bearer …` sind maskiert) |
| **auth_request** | nginx-Mechanismus: fragt vor der Auslieferung beim Portal (`/api/auth/verify`), ob jemand angemeldet ist |
| **Bewährter Kernel** | beim Selbst-Update der zuletzt erfolgreich gestartete Kernel; Rückfallziel |
| **btrbk** | erzeugt stündlich Btrfs-Snapshots je Freigabe; Anzeige als „Vorherige Versionen“ |
| **Btrfs** | Dateisystem mit Subvolumes je Freigabe und Snapshots |
| **Dateimanager** | FileBrowser Quantum hinter nginx (Port 5003) und die Dateiansicht im Portal (Explorer) |
| **nas1 / nas2** | Platzhalter für die beiden Geräte (Standort A und B) |
| **Gateway** | vom Portal verwaltetes nginx vor Katalog-Apps und VMs (HTTPS, Netze je Dienst, Fehlerseiten) |
| **Helfer (nasportal helper)** | Root-Prozess mit fester Operationsliste; erreichbar nur über den Socket `/run/nasportal/helper.sock` |
| **Herkunft** | Klasse einer Verbindung: `lan`, `tunnel` oder `internet`; Grundlage der Anmelderegeln je Benutzer |
| **Issuer** | öffentliche Adresse des OIDC-Anbieters, z. B. `https://nas.example.org:5001` |
| **Job** | Hintergrundvorgang mit Live-Protokoll (Installation, apt-Upgrade, ACL-Änderung) |
| **Kandidat** | beim Selbst-Update ein neuer Kernel, der genau einmal probiert wird |
| **Katalog** | Sammlung von App-Vorlagen (`meta.toml` + `compose.yaml`, derzeit 77 Apps) |
| **kexec** | Start eines Kernels aus einem laufenden Linux; Mittel des Selbst-Updates |
| **Kopia** | verschlüsselnde Sicherungssoftware;  |
| **kopia-run** | Skript um `kopia snapshot create`, schreibt Fortschrittsdateien  |
| **luefter** | PID-Lüfterregler (Profile `leise`, `normal`, `kuehl`, `voll`) |
| **Mock-Modus** | `nasportal --mock`: simulierte DS218+ zum Ausprobieren, Anmeldung `admin`/`admin` |
| **nasmelder / Pulse** | Überwachung und Benachrichtigung (ntfy, Mail, Webhook, Syslog); Produktname Pulse |
| **nasportal** | Weboberfläche mit API, OIDC-Anbieter und Desktop |
| **nft / nftables** | Firewall; Kette `zugang` regelt den Zugriff der Gegenstelle aus dem Tunnel |
| **OIDC** | OpenID Connect; das Portal ist Anbieter für Immich, Arcane, Paperless, Home Assistant u. a. |
| **PKCE** | Schutz des Code-Flows; Pflicht für öffentliche Clients (S256) |
| **Step-up (Zugriffsregel)** | fehlt bei einer App mit `mfa` der zweite Faktor, leitet der Anmeldedienst zur erneuten Eingabe des Einmalcodes um; siehe [Zugriff auf Apps](admin/app-access-policy.md) |
| **Rückfall** | automatische Rücknahme: Rollback-Timer (Netz, Tunnel), Selbst-Update, App-Update |
| **SSE** | Server-Sent Events: Live-Werte alle 2 s (`/api/events`) |
| **Stufe 1** | Startsystem im SPI-Flash der ARM-Station (Kernel + Initramfs), startet `system.img` |
| **Selbst-Update** | Kernel-A/B und Wiederherstellungspunkt der Wurzel mit automatischem Rückfall |
| **Sitzungscookie** | `nasportal_sid` bzw. `__Host-nasportal_sid` mit TLS |
| **TOTP** | zeitbasierter Einmalcode (RFC 6238), zweiter Faktor |
| **Tunnel** | WireGuard `10.213.218.0/30` zwischen den beiden Standorten |
| **Tunnelstufe** | `backup_only`, `portal_and_apps` oder `all`: wie weit die Gegenstelle reicht |
| **Vertrautes Gerät** | Browser, der nach einem TOTP-Code bis zu 365 Tage nur das Passwort braucht |
| **Wiederherstellungspunkt** | Btrfs-Snapshot bzw. Abbildkopie, auf die ein Rückfall zurückgreift (`system-vorher.img`, Snapshots der App-Daten) |
| **Wiederherstellungsprobe** | wöchentliche Probe `ananas-restore-test`: drei zufällige Dateien aus dem letzten Kopia-Snapshot zurückholen und vergleichen; siehe [Wiederherstellungsprobe](admin/restore-test.md) |
| **wsdd2** | Windows-Netzwerkerkennung (WSD) |
