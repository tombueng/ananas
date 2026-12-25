# Aufbau des Portals (für Entwickler)

Diese Seite beschreibt, wie `nasportal` von innen aufgebaut ist: Ziele, Prozesse, Go-Pakete, Datenfluss, Frontend und die bewussten Entscheidungen. Das Gesamtsystem (zwei Geräte, Dienste, Ports, Vertrauensgrenzen) zeigt der [Überblick](architecture/overview.md), je Komponente steht Zweck, Unit, Dateien und Limit in [Komponenten](architecture/components.md), Rechte und Geheimnisse in [Sicherheit](architecture/security.md). Schlüssel, Routen und Befehle sind nur in den Referenzen beschrieben: [Konfiguration](reference/config.md), [API-Routen](reference/api.md), [Befehlszeile](reference/cli.md).

## Ziele

1. **Klarer Zustand auf einen Blick:** Probleme zuerst, mit Direktsprung und Lösungsvorschlag.
2. **Sparsam:** Web-Dienst unter 30 MB RAM (Limit der Unit 96 MB), Frontend unter 300 KB (gzip), wenig CPU auf zwei Celeron-Kernen; derselbe Code läuft auch auf der DS213j (ARM, 512 MB RAM).
3. **Sicher ohne Root:** Die Weboberfläche läuft ohne Rechte; Privilegiertes geht über einen kleinen Helfer mit fester Liste.
4. **Nicht doppelt bauen:** Das Portal bleibt eine Sicht auf vorhandene Werkzeuge (systemd, Samba, btrfs, Docker, libvirt, nginx, Kopia, apt) und ruft sie mit Argumentlisten auf; Cockpit und Arcane werden eingebettet bzw. verlinkt.
5. **Kein Zustand in der Oberfläche:** Alles Dauerhafte liegt in Dateien mit klarem Besitzer; Neustart des Portals meldet niemanden ab (Sitzungen in `sessions.json`).

## Prozesse

```
Browser ──HTTPS──▶ nasportal (User nasportal)
                    ├─ eingebettetes Frontend (embed.FS, vorkomprimiert)
                    ├─ JSON-API /api/…, SSE /api/events, WebSocket (VM-Konsolen)
                    ├─ OIDC-Anbieter /oidc/… (Codes und Token im RAM, RS256-Schlüssel in state_dir)
                    ├─ liest /proc, /sys, statfs, state.json von ds218plus-hw, state.json von Pulse
                    ├─ Chronik-Client (Unix-Socket) ──▶ ananas-chronik
                    └─ Unix-Socket ──▶ nasportal helper (root, feste Operationsliste)
                                         ├─ Passwort- und TOTP-Prüfung, Benutzer, Samba, ACLs
                                         ├─ smartctl, btrfs, Docker, virsh, apt, Journal, nft, nginx
                                         └─ Datei-Operationen als angemeldeter Linux-Benutzer (Kindprozess)
```

Beide Prozesse stammen aus **derselben** statischen Go-Binärdatei (`CGO_ENABLED=0`, amd64 und armhf): Unterbefehl `helper` für den Root-Teil, weitere Unterbefehle für Notwege (`access-reset`, `totp-reset`, `tunnel-prepare`, `catalog`, `gateway`, `pam-token`), Liste in der [Befehlszeile](reference/cli.md). Im Ein-Prozess-Modus (`[helper] socket = ""`) ruft der Web-Dienst denselben Code über `priv.NewLocal` auf (nur für Tests). Der **Mock-Modus** (`--mock`) simuliert alles im Speicher.

## Backend (Go)

Pakete unter `portal/internal/`:

| Bereich | Pakete | Aufgabe |
|---|---|---|
| Einstieg, HTTP | `cmd/nasportal`, `server` | Unterbefehle; Routen (Go-1.22-Muster), Sicherheitsköpfe, Sitzungen, CSRF, SSE-Hub, statische Dateien |
| Konfiguration | `config`, `legacyfields` | TOML laden, strenge Prüfung, eingebettete Beispieldatei |
| Anmeldung | `auth`, `totp`, `devices`, `access`, `origin`, `jwt`, `oidc` | Passwort, Gruppen, Sitzungen, Ratenbegrenzung; TOTP; vertraute Geräte; Anmelderegeln je Benutzer und Herkunftsklassen (`lan`, `tunnel`, `internet`); HS256-Token für `auth_request`; OpenID-Connect-Anbieter mit Zugriffsregeln je App |
| Privilegien | `priv`, `sysexec`, `fsx`, `audit`, `jobs` | `Backend` (`Direct`, `Client`, `Server` mit Whitelist `adminOps` und `SO_PEERCRED`-Prüfung), Programme mit Argumentliste und festem Environment, Sicherungskopien und atomares Schreiben, Änderungsprotokoll, Hintergrund-Jobs mit Zeilenpuffer |
| Messen und Anzeigen | `source`, `sysinfo`, `hardware`, `storage`, `history`, `timeline`, `linkspeed`, `ups`, `processes`, `services`, `journal` | `Source` (Live kombiniert eigene Messungen mit `priv`, cacht SMART 10 min, Btrfs 1 min, Container 3 s, apt 30 min); Ressourcenverlauf; Ereignis-Zeitleiste; echte Linkgeschwindigkeit; USV über NUT; Task-Manager |
| Verwalten | `accounts`, `samba`, `snapshots`, `system`, `network`, `netedit`, `powerschedules`, `updates`, `imageupdate`, `packages`, `gettingstarted` | Benutzer, Freigaben (`smb.conf`-Aufteilung, `testparm`, ACLs), btrbk-Snapshots, Neustart/Timer/apt-Upgrade, Netzwerk bearbeiten mit Rückfall, Zeitpläne, apt- und Image-Updates, Paket-Changelogs, Einrichtungs-Checkliste |
| Container, VMs, Apps | `docker`, `stacks`, `vms`, `wsock`, `apps`, `catalog`, `gateway`, `assistants` | minimaler Docker-Client über den Socket, Compose-Stapel, `virsh` und WebSocket-Konsolen (noVNC, seriell), App-Kacheln, App-Katalog mit Anpassern (SSO), nginx-Gateway, geführte Assistenten (Zertifikate, Portfreigaben, Sicherungspartner) |
| Dateien | `files` | Datei-Explorer: jede Operation in einem kurzlebigen Kindprozess mit der Linux-Identität des Benutzers (Kernel prüft Rechte), `openat2 RESOLVE_BENEATH`, Vorschaubilder mit Speichergrenze |
| Sicherung, Verlauf, Meldungen | `backup`, `chronik`, `melder`, `tunnelaccess` | Stand der eingehenden Sicherungen, Pause/Fortsetzen; Client der Chronik ; Pulse-Zustand und -Kanäle; Tunnelzugang in drei Stufen mit Rückfall |
| Sonstiges | `model`, `mock`, `omv`, `tlsutil` | gemeinsame Typen, Mock, OMV-Platzhalter, selbstsigniertes ECDSA-Zertifikat |
| Frontend | `web/` | `embed.FS` mit dem gebauten Frontend |

Aufbau und Besitz der Dateien, die die Pakete schreiben (`state_dir`, `helper.state_dir`): [Komponenten](architecture/components.md).

### Live-Daten

Ein Hub misst alle 2 Sekunden (`Sample`) und liest den Hardware-Zustand. Er hält 180 Werte (6 Minuten) für die Kurven und verteilt Ereignisse an höchstens 16 SSE-Verbindungen:

* `event: sample`: CPU %, RAM, Last, Laufzeit, Netzraten je Schnittstelle (alle 2 s)
* `event: hardware`: vollständiger Hardware-Zustand, nur bei Änderung
* `event: logout`: Sitzung abgelaufen

Langsame Clients verlieren einzelne Ereignisse, statt andere aufzuhalten. Den längeren Verlauf schreibt `internal/history` (48 h, 30 Tage) bzw. `ananas-chronik` (bis ein Jahr).

### Hardware-Befehle

`ds218plus-hw` liest `/run/ds218plus/cmd` alle 0,15 s, führt die Zeile aus und löscht die Datei. Das Portal schreibt die Zeile in eine temporäre Datei im selben Verzeichnis und benennt sie dann um, damit der Dienst nie eine halbe Zeile liest. Liegt noch ein unverarbeiteter Befehl, wartet es bis zu 3 s und meldet sonst „belegt“ (HTTP 409). Auf der DS213j regelt `luefter` den Lüfter; ein Lüfterprofil lässt sich im Portal dort nicht wählen.

### Speicher sparen

* `debug.SetMemoryLimit(24 MiB)` und `SetGCPercent(50)` im Web-Dienst; auf Rechnern mit mindestens 4 GB RAM gilt eine größere Grenze (160 MiB), damit große Fotos Vorschaubilder bekommen (je Vorschau eine Dekodierung gleichzeitig, JPEG bis 16 MP). Die Unit begrenzt auf `MemoryMax=96M`.
* Frontend-Dateien liegen eingebettet im Binary und werden vorkomprimiert (`.gz`) ausgeliefert, keine Komprimierung zur Laufzeit.
* Teure Aufrufe werden gecacht; Abfragen pausieren, wenn der Browser-Tab nicht sichtbar ist.
* Passwort-Hashing wird serialisiert; nach yescrypt gibt `debug.FreeOSMemory()` die 16 MiB sofort zurück.

## Verwalten: Aktionen und Rückfall

```
Browser ─POST + CSRF─▶ Web-Dienst ─Actor{Benutzer, IP}─▶ Helfer
                                                       ├─ Whitelist (adminOps) + Prüfung jedes Parameters
                                                       ├─ Sicherung → Änderung → Prüfung (testparm, nft -c, nginx -t, apt-config) → ggf. Rücknahme
                                                       ├─ Änderungsprotokoll /var/log/nasportal/audit.log
                                                       └─ lange Vorgänge: Job → Ausgabe per SSE im Browser
```

Drei Muster ziehen sich durch das Portal:

* **Sicherung, Prüfung, Rücknahme:** Konfigurationsdateien (Samba, nginx, Pulse, OIDC-Clients) werden vor der Änderung kopiert (`admin.backup_dir`), nach der Änderung geprüft und bei Fehler zurückgesetzt. Nur der betroffene Block wird geändert, fremde Parameter bleiben.
* **Bestätigung mit Rückfall:** Änderungen, die den Zugang abschneiden können (Netzwerk, Tunnelzugang), laufen mit Rückfall-Timer (`systemd-run`, `nasportal net-rollback`/`tunnel-rollback`, Vorgabe 90 s) und müssen von der neuen Adresse aus bestätigt werden.
* **Defensive Anpassung:** Der Katalog-Anpasser (SSO, Zeitzone, Sprache) beweist jeden Schritt am öffentlichen Info-Endpunkt der App und nimmt bei Misserfolg zurück, siehe [Katalog-Apps anpassen](admin/katalog-anpassung.md).

## Frontend (Svelte 5)

* **Svelte 5 + Vite**, keine UI-Bibliothek. Router (History-API), i18n (Englisch als Grundsprache, Deutsch als Übersetzung), Theme und Datenabruf sind je eine kleine Datei in `web/src/lib/`; Seiten in `web/src/pages/`, die Desktop-Oberfläche (Fenster, Taskleiste, Widgets) in `web/src/desktop/`.
* **Zwei Ansichten:** Auf großen Bildschirmen mit Maus (ab 1024 px) der **Desktop** mit Fenstern für jede Seite; Handy und schmale Fenster zeigen eine Seite nach der anderen („klassische Ansicht“ auch am großen Bildschirm wählbar). Anordnung, Theme und Ansicht je Benutzer auf dem Server (`GET/PUT /api/desktop`).
* **Code-Splitting:** Die Übersicht steckt im Haupt-Bundle; alle anderen Seiten werden beim ersten Aufruf nachgeladen.
* **Design-System** in `web/src/styles/tokens.css`: 20 Themes (AnaNAS Night/Day und 18 weitere, zwei mit hohem Kontrast), jedes vor dem Build gegen WCAG AA geprüft (`tools/themes-pruefen.mjs`). Schrift *Atkinson Hyperlegible Next* (OFL), Icons Lucide (ISC), Diagramme uPlot (MIT).
* **Hilfe:** `import.meta.glob` lädt `docs/benutzerhandbuch/*.md` als eigene kleine Dateien nach; ein Mini-Markdown-Renderer (escaped alles) stellt sie dar. Englisch: `*.en.md`.
* **Interne Bezeichner:** i18n-Schlüssel des Frontends (`kat.laeuft`, `area.zugang`) sind intern und bleiben deutsch; nur sichtbare Texte werden übersetzt.

## Bewusste Entscheidungen

| Entscheidung | Grund |
|---|---|
| Go-Standardbibliothek statt Web-Framework | kleine Binärdatei, wenig Speicher, geringe Abhängigkeitslast |
| Eigener Docker-Client statt `moby/client` | wenige Aufrufe genügen; spart Megabytes |
| `virsh` statt libvirt-RPC | keine cgo-/RPC-Abhängigkeit; Aufrufe sind selten |
| SSE statt WebSocket für Live-Werte | einseitiger Datenstrom, funktioniert mit jedem Proxy, Wiederverbindung eingebaut (WebSocket nur für Konsolen) |
| Sitzungen als Datei mit SHA-256 der Token | Neustart meldet niemanden ab; im Dateiinhalt steht kein nutzbares Token |
| Ein Konto, ein TOTP für alles (OIDC-Anbieter im Portal) | statt eines zweiten Anmeldedienstes (Authelia); Apps bekommen nur, was sie brauchen |
| Löschen nur mit Namenseingabe | Daten (Freigabe-Subvolume, Home-Ordner, App-Daten) nur nach Eintippen des Namens |
| Wiederherstellen nie überschreibend | Kopie „(wiederhergestellt …)“ neben dem Original |
| Eine Binärdatei für amd64 und armhf | dieselbe Fehlerquelle weniger; 32-Bit-Eigenheiten werden mitgetestet (Btrfs-Erkennung) |
