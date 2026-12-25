# Abhängigkeiten und Lizenzen

Stand: Version 0.1.0. Alle Lizenzen sind mit GPL-3.0-or-later vereinbar. Es gibt keine proprietären und keine AGPL-Komponenten.

## Im Programm enthalten (wird ausgeliefert)

### Go (in der Binärdatei)

| Modul | Version | Lizenz | Zweck |
|---|---|---|---|
| Go-Standardbibliothek | 1.26 | BSD-3-Clause | Laufzeit, HTTP, TLS, JSON |
| github.com/BurntSushi/toml | 1.6.0 | MIT | Konfigurationsdatei |
| github.com/GehirnInc/crypt | 2023-03-20 | BSD-2-Clause | sha512-crypt / sha256-crypt |
| github.com/openwall/yescrypt-go | 1.0.0 | BSD-3-Clause | yescrypt (Debian-Passwort-Hashes) |
| golang.org/x/crypto | 0.25.0 | BSD-3-Clause | indirekt (von yescrypt-go) |
| golang.org/x/image | 0.48.0 | BSD-3-Clause | WebP und BMP lesen (Vorschaubilder im Datei-Explorer, nur die Pakete `webp` und `bmp`) |
| rsc.io/qr | 0.2.0 | BSD-3-Clause | QR-Code für die Zwei-Faktor-Einrichtung (SVG, im Server erzeugt; ab 0.4.1) |

### Frontend (im Bundle)

| Paket | Version | Lizenz | Zweck |
|---|---|---|---|
| svelte | 5.59.2 | MIT | Oberflächen-Framework (Laufzeit) |
| @lucide/svelte | 1.82.0 | ISC | Icons (nur die verwendeten) |
| clsx | 2.1.1 | MIT | indirekt (von @lucide/svelte) |
| noVNC (Kern) | 1.6.0 | MPL-2.0 (`core/des.js` BSD-2-Clause) | VM-Bildschirm; Quelle unverändert in `web/src/vendor/novnc/core`, eigener Teil, der erst beim Öffnen des Bildschirms lädt; Herkunft und Lizenztext in `web/src/vendor/novnc/` |
| pako (von noVNC) | aus noVNC 1.6.0 | MIT, zlib-Teil Zlib | Kompression für noVNC, `web/src/vendor/novnc/vendor/pako` |
| Archivo (Omnibus-Type) | 2020 | OFL-1.1 | Schrift, variable Datei zugeschnitten mit `design/tools/schrift.py` auf `web/src/styles/fonts/archivo.woff2`; Lizenztext daneben |

## Nur zum Bauen (nicht ausgeliefert)

| Paket | Version | Lizenz |
|---|---|---|
| vite | 8.4.0 | MIT |
| @sveltejs/vite-plugin-svelte | 7.3.2 | MIT |
| rolldown, @rolldown/* | 1.3.4 | MIT |
| lightningcss | 1.33.0 | MPL-2.0 |
| postcss | 8.5.34 | MIT |
| acorn, esrap, magic-string, zimmerframe, … | – | MIT |
| aria-query, axobject-query, detect-libc | – | Apache-2.0 |
| source-map-js | 1.2.4 | BSD-3-Clause |
| picocolors | 1.1.1 | ISC |

Vollständige Liste: `cd web && npm ls --all`.

## Nur in Tests

`go mod` lädt für Tests von Abhängigkeiten zusätzlich `gopkg.in/yaml.v3` (MIT/Apache-2.0), `github.com/davecgh/go-spew` (ISC) und `github.com/pmezard/go-difflib` (BSD-3-Clause); sie landen nicht in der Binärdatei.

## Verlinkte, nicht eingebundene Programme

Das Portal verlinkt nur auf diese Programme bzw. ruft deren Kommandozeilen auf; ihr Code ist nicht Teil von nasportal:

| Programm | Lizenz |
|---|---|
| OpenMediaVault | GPL-3.0 |
| Dockge | MIT |
| Cockpit | LGPL-2.1 |
| Immich | AGPL-3.0 (eigenständige App, nur verlinkt) |
| OpenCloud | Apache-2.0 |
| Kopia | Apache-2.0 |
| Home Assistant | Apache-2.0 |
| Paperless-ngx | GPL-3.0 |
| teddycloud | MIT |
| smartmontools (`smartctl`) | GPL-2.0 |
| btrfs-progs | GPL-2.0 |
| libvirt (`virsh`) | LGPL-2.1 |
| Docker Engine | Apache-2.0 |

## Lizenztexte

- MIT, ISC, BSD: Copyright-Hinweise der Pakete liegen in deren Quellen (`go env GOMODCACHE`, `web/node_modules/*/LICENSE`). Für ein Release werden sie in `/usr/share/doc/nasportal/` gesammelt (offener Punkt).
- OFL-1.1: Die Schrift darf eingebettet und weitergegeben werden; sie wird nicht verändert und nicht einzeln verkauft.
