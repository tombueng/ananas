# Abhängigkeiten und Lizenzen / Dependencies and licenses

Stand / as of: Version 0.1.0. Alle Lizenzen sind mit GPL-3.0-or-later vereinbar; es gibt keine AGPL-Komponenten.
All licenses are compatible with GPL-3.0-or-later; there are no AGPL components.

## In der Binärdatei / in the binary

| Modul / module | Version | Lizenz / license | Zweck / purpose |
|---|---|---|---|
| Go-Standardbibliothek / Go standard library | 1.26 | BSD-3-Clause | Laufzeit, HTTP, JSON |
| github.com/BurntSushi/toml | 1.6.0 | MIT | Konfigurationsdatei / configuration file |
| modernc.org/sqlite | 1.63.0 | BSD-3-Clause | SQLite ohne cgo (SQLite selbst: gemeinfrei / public domain) |
| modernc.org/libc, mathutil, memory | siehe go.mod | BSD-3-Clause | Laufzeit für modernc.org/sqlite |
| github.com/dustin/go-humanize | 1.1.0 | MIT | von modernc.org/sqlite |
| github.com/google/uuid | 1.6.0 | BSD-3-Clause | von modernc.org/sqlite |
| github.com/mattn/go-isatty | 0.0.24 | MIT | von modernc.org/libc |
| github.com/ncruces/go-strftime | 1.1.0 | MIT | von modernc.org/sqlite |
| github.com/remyoudompheng/bigfft | 2023 | BSD-3-Clause | von modernc.org/sqlite |
| golang.org/x/sys | 0.49.0 | BSD-3-Clause | Systemaufrufe / system calls |

## Zur Laufzeit aufgerufen (nicht enthalten) / called at runtime (not included)

| Programm / program | Paket / package | Lizenz / license |
|---|---|---|
| systemctl | systemd | LGPL-2.1-or-later |
| docker (nur ananas-chronik-container.service, als root) | docker.io / docker-ce | Apache-2.0 |

Die Programme werden als eigene Prozesse gestartet; ananas-chronik linkt nichts davon.
