# App-Gateway (nginx vor den Apps)

![App-Gateway (nginx vor den Apps)](../bilder/de/dark/gateway.webp)

Katalog-Apps (und VMs, Stapel, beliebige Adressen) erreicht man über einen nginx-Server mit HTTPS. Eine Katalog-App lauscht dann nur noch auf `127.0.0.1:<interner Port>`; nginx ist die einzige Tür und damit die Firewall. Voraussetzung: nginx und ein gültiges Zertifikat auf der Maschine (DS218+: ja; DS213j: kein nginx, die Apps bleiben auf ihrem direkten HTTP-Port, die Oberfläche sagt das).

## Konfiguration

```toml
[gateway]
state           = "/var/lib/nasportal/gateway.json"   # Dienste und Standardwerte
sites_available = "/etc/nginx/sites-available"        # "" = Gateway aus
sites_enabled   = "/etc/nginx/sites-enabled"
cert_dir        = "/etc/letsencrypt/live"             # <Name>/fullchain.pem
pages_dir       = "/var/lib/nasportal/gateway-pages"  # Fehlerseiten
log_dir         = "/var/log/nginx"                    # gateway-<id>.log
nginx_binary    = "nginx"
host            = ""                                  # Name der HTTPS-Adressen; leer = Host von oidc.issuer
port_offset     = 10000                               # interner Port = Webport + Offset (nächster freier)
direct_file     = "/var/lib/nasportal/gateway-direct.nft"  # Regeln der Direktzugriff-Sperre
direct_family   = "inet"                              # nft-Familie: inet oder bridge
direct_table    = "gw_vm"                             # nft-Tabelle
direct_allow    = []                                  # weitere Quellen mit Direktzugriff (neben den Adressen dieser Maschine)
```

Netze (Heimnetz, Tunnelnetz) kommen ausschließlich aus `[netze]` und `internal/herkunft` (`Prefixe`, `Auto()` für das globale IPv6-/64).

## Was das Gateway tut

- **HTTPS auf dem Webport** der App (Modus `port`) mit dem Zertifikat des Hostnamens; **nur Heimnetz** als Vorgabe. Tunnelnetz und Internet sind Schalter je Dienst und als Vorgabe im Abschnitt „Standardwerte“ der Seite *Gateway*; weitere Netze als CIDR.
- Anfragerate und Verbindungen je Adresse (429), Größenlimit, WebSocket, Zeitlimit, Zugriffsprotokoll je Dienst, `X-Content-Type-Options`, `Referrer-Policy`, Einbettung im Portal-Fenster nur durch das Portal (`frame-ancestors`), **kein HSTS**, optional Portal-Anmeldung als Vorstufe (`auth_request` gegen `/api/auth/verify`).
- **Fehlerseiten** (`502.html` Port zu, `503.html` nicht erreichbar, `504.html` Zeitüberschreitung – alle mit Status 503 –, dazu 403 und 429): statisch, Deutsch/Englisch nach Browsersprache, Farben nach Cookie `ananas_theme`, laden sich alle 5 s neu. Die 5xx-Seiten zeigen den **Zustand** des Dienstes und verlinken das Portal zum Starten (siehe unten). Sie liegen unter `pages_dir/<id>/` und werden von nginx selbst ausgeliefert; **nginx braucht das Portal dafür nicht**.
- **Modus `host`** (namensbasiert auf 443, eigener `server_name`): für VMs, Stapel und Adressen. Nur wenn ein gültiges Zertifikat den Namen abdeckt (Zertifikatsdatei geprüft, Wildcards); sonst bleibt es beim Port-Modus und die Oberfläche erklärt, was fehlt. Für Katalog-Apps nicht vorgesehen: ihre eigene Adresse (SSO, `PUBLIC_URL`) müsste sich ändern.
- **Sicherheit der Änderung:** feste Vorlage, Dateiname `ananas-gw-<id>.conf` nur aus der geprüften Kennung, Zertifikat vorhanden und gültig (sonst bleibt der Dienst auf seinem direkten Port – nie ein kaputter Server-Block), `nginx -t` vor jedem Reload, bei Fehler Datei und Link wieder entfernt bzw. alter Stand zurück, Rückbau idempotent. Netze ohne Heimnetz (und ohne Internet) verlangen eine zusätzliche Bestätigung. Alle Helfer-Operationen (`gateway.apply|remove|test|defaults`) stehen im Prüfprotokoll.

## Katalog-Apps

Alle Vorlagen veröffentlichen den Webport als `"${WEB_BIND}${WEB_PORT}:<Container-Port>"`. Ohne Gateway ist `WEB_BIND=` leer und `WEB_PORT` der Webport (Vorgabe). Mit Gateway ist `WEB_BIND=127.0.0.1:` und `WEB_PORT` der interne Port. Ein neu installierter App wird so verfahren: App starten, warten bis sie am internen Port antwortet, erst dann nginx-Datei schreiben und laden; scheitert das, geht die App zurück auf den direkten Port. Beim Entfernen wird der nginx-Eintrag zuerst entfernt. `PUBLIC_URL`/`BASE_URL` der App werden auf `https://<Name>:<Port>` gesetzt, die SSO-Rücksprungadressen (`katalog nachlauf`) folgen.

appupdate prüft Katalog-Apps weiter am Webport der Vorlage; das ist jetzt der nginx-Port: Antwortet die App nicht, liefert nginx 503, und das gilt als „antwortet nicht“ (richtig); jede Antwort unter 500 gilt als lebendig.

### Bestehende Apps hinter das Gateway nehmen

```
sudo nasportal gateway status
sudo nasportal gateway apply vikunja      # http://…:3456 -> https://<Name>:3456, App auf 127.0.0.1:13456
sudo nasportal gateway apply actual-budget  # 5006 -> https, App auf 127.0.0.1:15006
sudo nasportal gateway remove vikunja     # zurück auf den direkten Port
```

`apply` ersetzt bei Bedarf `compose.yaml` durch die Vorlage (nur bei gleichem Image; Sicherung unter `admin.backup_dir`), ergänzt `WEB_BIND`/`WEB_PORT` in `.env`, startet die App am internen Port neu (kurze Unterbrechung), schreibt nach erreichbarer App die nginx-Datei und führt danach `katalog nachlauf` aus (SSO-Adressen). Bei jedem Fehler kommt die App auf ihren direkten Port zurück. Vorher prüfen: Lesezeichen und Mobile-Apps der App auf `https://` umstellen; Vikunja und Actual hängen per SSO am Portal, ihre Rücksprungadressen werden mit angepasst. Dasselbe geht in der Oberfläche: Katalog → App → *Zugang…* → *Gateway einschalten*.

## Oberfläche

- **Zugang** (gemeinsame Komponente `Access.svelte`): im Katalog je installierter App, auf der VM-Seite je VM, auf der Seite *Gateway* je Dienst. Modus, Name/Port, Ziel (VM: Adresse der Weboberfläche von Hand), Netze mit Schaltern, Portal-Anmeldung, Grenzwerte, Vorschau der erzeugten nginx-Datei, Zertifikatszustand, Testknopf (Datei, Ziel, HTTPS-Port mit Zertifikat, Anfrage durch nginx).
- **Gateway** (Seite unter *Apps*): Standardwerte (Rate, Verbindungen, Größe, Zeitlimit, Netze), Übersicht aller Dienste mit Adresse, Netzen und Zustand, Zertifikate, eigene Adressen hinzufügen.
- Apps-Liste: installierte Katalog-Apps hinter dem Gateway zeigen die HTTPS-Adresse und lassen sich im Fenster öffnen (`embed`).

## Fehlerseiten mit Zustand

Neben den Seiten liegt `pages_dir/<id>/state.json` (`{"state","since","checked"}`). nginx liefert sie als `/_gw_state.json` (gleicher Netzfilter wie der Dienst), die Fehlerseite liest sie alle 5 s und zeigt den Zustand; bei `running` lädt sie neu.

| Zustand | Bedeutung | Anzeige |
|---|---|---|
| `stopped` | Container bzw. VM läuft nicht | „… ist gestoppt“ + Hinweis und Link *Zum Portal* (Apps → `/apps`, VMs → `/vms`, sonst `/gateway`) zum Starten |
| `starting` | Container/VM läuft, Port antwortet noch nicht (oder Zeitüberschreitung) | „… startet gerade“ |
| `port_closed` | Maschine läuft, auf dem Zielport lauscht nichts | „Port ist zu“ + Hinweis zum Starten |
| `unknown` | nicht ermittelt | allgemeine „nicht erreichbar“-Seite |

Ermittelt wird er vom Root-Helfer: TCP-Verbindung zum Ziel; antwortet es nicht, fragt er den Träger (App über den Katalog, VM über `virsh`) und unterscheidet so gestoppt/startend. Aufgefrischt wird beim Anwenden eines Dienstes, bei jeder Abfrage der Seite *Gateway* (30 s) und per `sudo nasportal gateway states` (z. B. aus einem Timer). Nur bei Änderung oder nach einer Minute wird die Datei neu geschrieben. Ohne aktuelle Datei zeigt die Seite den allgemeinen Text des Fehlercodes. Der Zustand erscheint auch im Zugang und in der Dienstliste.

## VMs

Eine VM an `br0` ist im LAN direkt erreichbar; das Gateway schützt zunächst nur den Weg über nginx. Zwei Hilfen:

**VM-Ziel aus libvirt.** Im Zugang einer VM (und im Dialog *Adresse hinzufügen* → VM) schlägt *Vorschlag aus libvirt* Adresse und Webport vor: `virsh domifaddr` (Lease, Gast-Agent, ARP-Tabelle), danach werden übliche Webports (8123, 80, 443, 8080, 8443, 3000, 8096, 9090) kurz angefragt; antwortende stehen oben. Nichts wird gespeichert, bis du speicherst. API: `GET /api/gateway/vm-targets`.

**Direktzugriff sperren (optional, Vorgabe aus).** Schalter je Dienst *Direktzugriff auf den Webport der VM sperren* (`block_direct`, `block_ports` für weitere Ports; nicht für Katalog-Apps, Ziel muss eine IP-Adresse sein). Der Schalter wirkt **nicht von selbst**: die Seite *Gateway* zeigt die erzeugten Regeln (Vorschau, lädt nichts), *Regeln laden* lädt sie mit **automatischem Rückfall** (90 s), *Regeln behalten* bestätigt, *Zurücknehmen* geht auf den letzten bestätigten Stand (oder entfernt die Tabelle).

```
table inet gw_vm
delete table inet gw_vm
table inet gw_vm {
    chain forward {
        type filter hook forward priority filter; policy accept;
        ip daddr 192.168.1.147 tcp dport { 8123 } ip saddr != { 192.168.1.52 } drop comment "gw vm-homeassistant"
    }
}
```

Ablauf von *Laden*: Regeln in `direct_file` schreiben → `nft -c -f` (Prüfung) → transienter Timer `systemd-run --unit=nasportal-gw-direct-rollback --on-active=90 -- nasportal gateway direct-block revert` → `nft -f`. Ohne Bestätigung nimmt der Timer zurück (Stand davor oder Tabelle entfernt); scheitert Prüfung oder Timer, wird nichts geladen. Bestätigte Regeln liegen in `direct_file.confirmed`; nach einem Neustart lädt sie `nasportal gateway direct-block restore` (Unit dafür **nicht** mitgeliefert, von Hand eintragen). Die Quellen mit Zugriff sind die Adressen dieser Maschine (nginx spricht von dort mit der VM; Verkehr des Hosts läuft ohnehin nicht durch `forward`) plus `direct_allow`. Bei Brücken ohne `br_netfilter` greift `inet forward` nicht auf gebrückten Verkehr: dann `direct_family = "bridge"` setzen. Befehle: `sudo nasportal gateway direct-block preview|apply|confirm|revert|restore`; API: `GET /api/gateway/direct-block`, `POST /api/gateway/direct-block/{apply|confirm|revert}`.

Mobile-Apps und die Tonie-Box sprechen teils Ports direkt an; deshalb ist der Schalter je Dienst aus.

## Import vorhandener nginx-Seiten

Seite *Gateway* → *nginx-Seiten durchsuchen* (`GET /api/gateway/import`, auch ohne Oberfläche nur lesend): liest die aktiven Seiten in `sites_enabled` (Symlinks aufgelöst, eigene `ananas-gw-*` übersprungen), erkennt je `server`-Block Ports, Namen, Zertifikat und `proxy_pass` (auch über `upstream`) und schlägt einen Dienst vor (Kennung aus Servername/Datei, VM-Adressen aus libvirt → Art `vm`). Nicht übernehmbar sind Seiten ohne `proxy_pass`, mit Variablen, Unix-Sockets oder Pfadanteil im Ziel (Grund steht in der Zeile). **Keine Datei wird verändert.**

*Übernehmen* ist ein eigener Schritt und legt über die normale Dienst-API einen Gateway-Dienst an. Bedient die alte Seite denselben Port (HA 8124, Paperless 8778 …), meldet die Vorschau einen Konflikt und schlägt einen freien Port vor; `apply` verweigert einen Port, den noch eine fremde nginx-Seite bedient – die alte Seite muss vorher bewusst ausgeschaltet werden. Läuft die alte Seite über HTTP, spricht der Port danach HTTPS (Lesezeichen und Apps anpassen).

## Grenzen

1. Die Fehlerseite hat keinen Startknopf; sie zeigt den Zustand und verlinkt das Portal. Der Zustand kommt aus dem Helfer, nicht von nginx selbst; die Seite *Gateway* frischt ihn beim Öffnen auf (ein Timer für `nasportal gateway states` ist nicht mitgeliefert).
2. Der Host-Modus ist für Katalog-Apps nicht vorgesehen (die Adresse der App müsste mitwandern).
3. Eine Unit zum Laden der bestätigten Sperr-Regeln beim Start ist nicht mitgeliefert.
4. TLS-Durchleitung per SNI (`stream` + `ssl_preread`) gibt es nicht: Port 443 wird auf der DS218+ im `http`-Kontext bedient.
5. Der Import übernimmt nur Port-Modus-Dienste mit einfachem `proxy_pass`; Cockpit (Pfad `/machines`) und Seiten mit Variablen oder Sockets bleiben von Hand.
6. VM-Aktionen laufen synchron über `virsh`, nicht als Aufträge; es gibt kein Fortschrittsabzeichen dafür.
