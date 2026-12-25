# Firewall mit automatischer Sperre (Wächter)

![Firewall mit automatischer Sperre (Wächter)](../bilder/de/dark/firewall.webp)

Der Wächter sperrt eine Adresse für einige Zeit, wenn sie wiederholt scheitert (Login-Sperren des Portals, optional fehlgeschlagene SSH-Anmeldungen). Er besitzt **eine eigene nft-Tabelle** `inet ananas_guard` und fasst keine andere Regel an. Die Seite heißt *Firewall* (Bereich Netzwerk), die Kommandozeile `nasportal guard`.

**Standard: aus.** Ohne `[guard] enabled = true` und ohne Aktivierung auf der Seite wird nichts geladen, niemand gesperrt, keine Datei in `/run/ananas` geschrieben und kein Prozess zusätzlich gestartet (die Schleife im Helfer prüft nur, ob der Wächter je benutzt wurde).

## Was nie gesperrt wird

Die Ausnahmen stehen in der Kette **vor** den Sperren:

| Ausnahme | Quelle |
|---|---|
| Loopback (`lo`, `127.0.0.0/8`, `::1`), Link-lokal `fe80::/10` | fest eingebaut |
| Heimnetz und Tunnelnetz | `[networks] lan` und `tunnel`, dazu die Vorgabe `[guard] never_ban` (`192.168.1.0/24`, `10.213.218.0/24`) |
| alle Adressen dieses Geräts | beim Laden aus den Schnittstellen gelesen |
| weitere Netze | `[guard] never_ban = [...]` |
| Notfallzugänge (Rettungs-SSH, Fern-Entsperren beim Start, **WireGuard 51820/udp**) | fest eingebaut: Verkehr zu diesen Ports wird nie verworfen, auch von einer gesperrten Adresse nicht |

IPv4-gemappte IPv6-Adressen (`::ffff:192.168.1.5`) werden vor jedem Vergleich in IPv4 umgewandelt, ebenso Netze. Ein Netz, das ein geschütztes Netz auch nur berührt, wird nicht gesperrt. Eine Sperre per Hand oder automatisch für so eine Quelle wird abgelehnt (im Ereignisprotokoll als „abgelehnt (geschützt)“). Gespeicherte Sperren, die inzwischen unter den Schutz fallen, werden beim Laden weggelassen.

Der Schutz gilt **nur für Verkehr zu diesem Gerät** (Kette `input`). Von Docker veröffentlichte Ports laufen über `forward` und werden vom Wächter nicht erfasst (siehe „Grenzen“).

## Quellen der Sperren

| Quelle | Schalter | Zählt | Standard |
|---|---|---|---|
| `login` | `[guard] login`, Seite | jedes **Sperr-Ereignis** der Login-Sperre des Portals (die Sperre für eine Client-Adresse nach `auth.max_failures` Fehlversuchen). Gezählt wird je Adresse, bei IPv6 je /64 | an (wirkt erst bei aktivem Wächter) |
| `ssh` | `[guard] ssh`, Seite | jede fehlgeschlagene SSH-Anmeldung aus dem Journal (`ssh.service`, `sshd.service` und der zweite sshd des [SFTP-Zugangs](sftp.md), `ananas-sftp.service`), alle 30 s gelesen. Die Adresse ist die **letzte** „from … port …“-Angabe der Zeile, damit ein vom Angreifer gewählter Benutzername keine fremde Adresse einschmuggeln kann | aus |

Nach **N** Ereignissen (`threshold`, Vorgabe 3; SSH: `ssh_threshold`, Vorgabe 5) innerhalb von **T** Minuten (`window_minutes`, 60) wird die Adresse für **D** Minuten gesperrt (`ban_minutes`, 60). Bei jeder Wiederholung verdoppelt sich die Zeit bis höchstens `max_ban_hours` (24 h). Eine Woche ohne Sperre setzt die Zählung zurück. Während eine Adresse gesperrt ist, zählen weitere Ereignisse nicht. Die Seite speichert die Werte im Zustand des Helfers (`<helper.state_dir>/guard/guard.json`); sie überschreiben die Vorgaben aus der Konfiguration.

## Aktivieren, mit Rückfall

1. Seite *Firewall* → „Aktivieren …“ (oder `sudo nasportal guard apply`). Der Helfer prüft die Regeln (`nft -c`), startet den transienten Timer `nasportal-guard-rollback` (`systemd-run`, Standard 90 s, `[guard] confirm_seconds`) und lädt dann die Tabelle. Schlägt eines davon fehl, bleibt alles wie vorher.
2. Funktioniert das Portal noch, „Bestätigen und behalten“ (oder `nasportal guard confirm`). Das stoppt den Timer und merkt sich: Wächter an.
3. Ohne Bestätigung ruft der Timer `nasportal guard revert` auf: der zuletzt bestätigte Zustand kommt zurück, oder die Tabelle wird entfernt. Dasselbe passiert beim Start des Helfers, wenn eine Aktivierung offen war.

Beim Neustart lädt die Unit `nasportal-guard.service` den bestätigten Zustand (`nasportal guard restore`, ohne Timer). Eine Unit-Datei ist als **Beispiel** vorgesehen und **nicht installiert**. Ohne die Unit ist die Tabelle nach einem Neustart weg (sicherer Zustand); die Seite zeigt dann „Gewünscht, aber nicht geladen“. Mit `[guard] enabled = true` lädt `restore` auch ohne vorherige Bestätigung, solange niemand den Wächter über die Seite oder `guard off` ausdrücklich ausgeschaltet hat. Gesperrte Adressen überleben den Neustart nur, solange ihre Zeit nicht abgelaufen ist.

## Notaus

* Seite: „Notaus“ (mit Bestätigung).
* Kommandozeile: `sudo nasportal guard off`. Stoppt den Rückfall-Timer, löscht die Tabelle, vergisst alle Sperren und bleibt auch nach einem Neustart aus. Funktioniert auch mit kaputter Konfigurationsdatei (dann mit Vorgabe-Tabellenname).
* Ohne das Portal: `sudo nft delete table inet ananas_guard`.

## Seite *Firewall*

Zustand (aus, geladen und wartet auf Bestätigung, aktiv, gewünscht aber nicht geladen), aktuelle Sperren mit Restzeit, Grund, Quelle und Wiederholungsstufe, Sperre aufheben (mit Bestätigung), Adresse von Hand sperren (mit Bestätigung; IPv4-Netze ab /24, IPv6 ab /64), Protokoll der letzten 50 Ereignisse (200 werden gespeichert), die Regeln für automatische Sperren (N, T, D, längste Sperre, Quellen) und eine Vorschau der nft-Regeln, wie sie jetzt geladen würden. Die Liste „Nie gesperrt“ ist nur zur Anzeige; sie steht in der Konfigurationsdatei.

## Erzeugte Regeln

```
table inet ananas_guard
delete table inet ananas_guard
table inet ananas_guard {
    set never4 { type ipv4_addr; flags interval; elements = { 10.213.218.0/24, 127.0.0.0/8, 192.168.1.0/24 } }
    set never6 { type ipv6_addr; flags interval; elements = { ::1, fe80::/10 } }
    set ban4 { type ipv4_addr; flags interval, timeout; elements = { 203.0.113.9 timeout 3601s } }
    set ban6 { type ipv6_addr; flags interval, timeout; }
    chain input {
        type filter hook input priority -10; policy accept;
        iifname "lo" accept
        ip saddr @never4 accept
        ip6 saddr @never6 accept
        tcp dport { <Notfall-Ports> } accept
        udp dport { 51820 } accept
        ip saddr @ban4 drop comment "guard ban"
        ip6 saddr @ban6 drop comment "guard ban"
    }
}
```

`accept` beendet nur diese Kette; Regeln anderer Tabellen (Docker, Tunnel `inet tunnel_<gegenstelle>`, `gw_vm`) gelten weiter. Priorität −10 liegt vor der Standardpriorität der anderen Filterketten. Die Tabelle wird mit der Zeile `delete table` in einer Datei atomar ersetzt; neue und aufgehobene Sperren laufen einzeln mit `nft add element` / `nft delete element`, mit Ablaufzeit im Kernel (`timeout`). Alle nft-Aufrufe sind Argumentlisten, nie Shell-Zeichenketten; Adressen werden als `netip` geprüft.

## Statusdatei für Pulse

`[guard] status_file` (Vorgabe `/run/ananas/guard.json`, `""` = nicht schreiben, Rechte 0644). Wird bei jeder Änderung und alle 30 s vom Helfer aktualisiert; sie entsteht erst, wenn der Wächter benutzt wird.

```json
{
  "enabled": true,           // gewünscht (bestätigt oder per Konfiguration)
  "active": true,            // Tabelle ist im Kernel geladen
  "pending": false,          // geladen, noch nicht bestätigt
  "table": "inet ananas_guard",
  "bans": 1,                 // aktive Sperren
  "bans_24h": 3,             // Sperren der letzten 24 Stunden
  "banned": [ { "addr": "203.0.113.9", "source": "login", "reason": "login lockout", "until": "2026-12-02T14:00:00Z" } ],
  "last_ban":   { "time": "...", "kind": "ban", "addr": "203.0.113.9", "source": "login", "detail": "..." },
  "last_event": { "time": "...", "kind": "ban", "addr": "...", "source": "...", "detail": "...", "actor": "" },
  "updated": "2026-12-02T13:00:05Z"
}
```

Brauchbare Pulse-Regeln: `enabled && !active` (Wächter gewünscht, aber nicht geladen), `pending` länger als `confirm_seconds`, Anstieg von `bans_24h`.

## Grenzen

* **Gateway:** Es gibt keine Sperrquelle aus dem Gateway; `auth_request` von nginx antwortet für jeden noch nicht angemeldeten Besucher mit 401, das ist kein Fehlversuch.
* **Docker-Ports:** veröffentlichte Container-Ports gehen über `forward`/DNAT und werden von der `input`-Kette nicht erfasst.
* **Je Dienst und Netz** getrennte Regeln gibt es nicht; die Sperre gilt für alle Ports außer den Notfallzugängen.
* Die Quelle `login` meldet über den Helfer nur die Sperren des **Anmeldeformulars**; die Limiter für Passkeys und OIDC zählen nicht mit.
