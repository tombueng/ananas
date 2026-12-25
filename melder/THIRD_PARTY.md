# Abhängigkeiten und Lizenzen / Dependencies and licenses

Stand / as of: Version 0.1.4. Alle Lizenzen sind mit GPL-3.0-or-later vereinbar; es gibt keine AGPL-Komponenten.
All licenses are compatible with GPL-3.0-or-later; there are no AGPL components.

## In der Binärdatei / in the binary

| Modul / module | Version | Lizenz / license | Zweck / purpose |
|---|---|---|---|
| Go-Standardbibliothek / Go standard library | 1.26 | BSD-3-Clause | Laufzeit, HTTP, TLS, SMTP, JSON |
| github.com/BurntSushi/toml | 1.6.0 | MIT | Konfigurationsdatei / configuration file |

## Zur Laufzeit aufgerufen (nicht enthalten) / called at runtime (not included)

| Programm / program | Paket / package | Lizenz / license |
|---|---|---|
| smartctl | smartmontools | GPL-2.0-or-later |
| btrfs | btrfs-progs | GPL-2.0-only |
| systemctl, journalctl, systemd-run | systemd | LGPL-2.1-or-later |
| apt-get | apt | GPL-2.0-or-later |
| virsh | libvirt-clients | LGPL-2.1-or-later |

Die Programme werden als eigene Prozesse gestartet; nasmelder linkt nichts davon.
These programs run as separate processes; nasmelder links none of them.
