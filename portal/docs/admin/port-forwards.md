# Portfreigaben und DDNS-Assistent

![Portfreigaben und DDNS-Assistent](../bilder/de/dark/ports.webp)

Die Seite **Assistenten → Portfreigaben** zeigt, was der Router weiterleitet, und (wenn eingeschaltet) schaltet die Freigaben, die in der Konfiguration stehen. Alles läuft über UPnP/IGD an `<Gateway>:49000` ohne Anmeldung; es wird kein zusätzliches Paket gebraucht (`upnpc` wird vom Portal nicht benutzt).

## Was die Seite kann

| Teil | Zustand |
|---|---|
| Liste der Router-Freigaben, Abgleich mit lauschenden Diensten, Hinweis „nichts dahinter“ | `GET /api/assistants/port-forwards`, nur lesend |
| Gewünschte Freigaben aus der Konfiguration gegen den Router, Zustand je Freigabe | ja |
| Schalter an/aus, Enddatum, Erneuern | nur für Einträge aus der Konfiguration |
| Statusdatei `/run/ananas/portforwards.json` für nasmelder | ja |
| DDNS-Assistent (WAN-Adresse, Namensauflösung, Hinweise) | nur prüfend |

## Sicherheitsregeln

- Ohne `[port_forwards] enabled = true` schreibt das Portal **nie** an den Router. Die Seite zeigt dann nur.
- Das Portal legt nur Freigaben an, erneuert oder entfernt nur Freigaben, die als `[[port_forwards.forward]]` in der Konfiguration stehen. Alle anderen (auch UDP 51820, solange sie dort nicht stehen) bleiben unberührt, sie erscheinen unter „Im Router, nicht in der Konfiguration“.
- Auch konfigurierte Freigaben ändert das Portal nur, wenn (a) ein Administrator schaltet oder erneuert, (b) ein von Ihnen gesetztes Enddatum erreicht ist (dann wird sie entfernt) oder (c) `auto_renew = true` bei dieser Freigabe steht.
- Hat der Router den Port für ein anderes Gerät oder einen anderen Zielport (`foreign`), legt das Portal nichts darüber und entfernt nichts.
- Nur IPv4. IPv6-Pinholes (WANIPv6FirewallControl) bleiben außerhalb des Portals.

## Konfiguration

```toml
[port_forwards]
enabled = true
status_file = "/run/ananas/portforwards.json"
interval_seconds = 60
ddns_name = "home.example.org"

[[port_forwards.forward]]
name = "tunnel"
protocol = "UDP"
external = 51820
lease_seconds = 3600
auto_renew = true

[[port_forwards.forward]]
name = "event"
protocol = "TCP"
external = 8080
lease_seconds = 900
until = "2027-01-31"
```

Schlüssel: siehe [Konfiguration](../reference/config.md). `until` gilt den ganzen genannten Tag (Ende am folgenden Tag 00:00 Ortszeit). Die Laufzeit (`lease`) der Router-Freigabe wird nie länger gesetzt als bis zum Enddatum; der Router löscht sie dann von selbst.

Die Schalterstellungen und Enddaten, die in der Oberfläche gesetzt werden, stehen in `<server.state_dir>/port-forwards.json` (0600) und gehen der Konfiguration vor.

**Läuft ein Timer, der dieselbe Freigabe erneuert** (ein eigener systemd-Timer oder ein Skript mit `upnpc`), legt er sie nach einem Ausschalten oder Enddatum wieder an. Dann diesen Timer anhalten und stattdessen `auto_renew = true` setzen. Den Schritt macht das Portal nicht von selbst.

## Zustände

| Zustand | Bedeutung | gilt als Problem |
|---|---|---|
| `ok` | gewünscht, der Router hat sie für dieses Gerät und diesen Zielport | nein |
| `missing` (fehlt) | gewünscht, der Router hat sie nicht (Laufzeit abgelaufen, nie angelegt, oder abgeschaltet) | ja |
| `expired` (abgelaufen) | das Enddatum ist vorbei; ist die Freigabe noch da, entfernt das Portal sie in der nächsten Runde | nur solange sie noch da ist |
| `foreign` (fremd) | der Router hat diesen Port, aber für ein anderes Gerät oder einen anderen Zielport | ja |
| `off` | per Schalter ausgeschaltet | nein |
| `unknown` | der Router antwortet nicht | ja |

## Schalten

Der Schalter legt die Freigabe an (`AddPortMapping`, Ziel = diese NAS auf der Schnittstelle des Standard-Gateways, oder `target`) oder entfernt sie (`DeletePortMapping`). „Erneuern“ setzt die Laufzeit neu. Beides verlangt Administratorrechte, steht im Journal (`port forward <name> switched by <Benutzer>`) und wird vom Router nur angenommen, wenn UPnP für dieses Gerät erlaubt ist (Fritzbox: Heimnetz → Netzwerk → Gerät „Selbstständige Portfreigaben erlauben“). Manche Router (z. B. Fritzbox) antworten auf Rückfragen manchmal mit 714, obwohl die Freigabe steht; das Portal liest deshalb nach jeder Änderung die Liste neu.

## DDNS-Assistent

Zeigt die öffentliche IPv4 (`GetExternalIPAddress`) und die IPv6 des Routers (`X_AVM_DE_GetExternalIPv6Address`), löst `ddns_name` per DNS auf (A und AAAA) und vergleicht. Ergebnis `verdict`:

| `verdict` | Bedeutung |
|---|---|
| `ok` | der Name zeigt auf die öffentliche IPv4 des Routers |
| `no_name` | `ddns_name` ist leer |
| `no_router` | der Router antwortet nicht |
| `no_public_v4` | keine öffentliche IPv4 (DS-Lite, CGNAT `100.64.0.0/10`, private Adresse) |
| `not_resolved` | der Name hat keine Adresse |
| `mismatch` | der Name zeigt auf eine andere IPv4 oder hat nur IPv6 |

Zu jedem Ergebnis gehören Klartext-Hinweise (`hints`, Codes wie `check_ddns_service`, `wait_ttl`, `cgnat`), die die Oberfläche übersetzt. Die IPv6-Abweichung ist nur ein Hinweis, kein Fehler: Der Name darf auf ein Gerät hinter dem Router zeigen. Am Router ändert der Assistent nichts.

## Statusdatei für nasmelder

`/run/ananas/portforwards.json`, atomar geschrieben (0644) alle `interval_seconds`. Das Verzeichnis `/run/ananas` muss für den Portal-Benutzer beschreibbar sein (wie bei der [USV](ups.md): `nasportal-ups.tmpfiles`, `nasportal-ups.dropin.conf`). Fehlt das Recht, steht eine Zeile im Journal und die Seite läuft weiter. Die Datei entsteht nur mit `enabled = true`; `status_file = ""` schaltet sie ab. nasmelder liest die Datei mit der Prüfung `port_forwards` (`[checks.port_forwards]`): kritisch bei `missing`/`expired`, Warnung bei `foreign`/`unknown` oder wenn `time` älter als `max_age` (15 min) ist (Portal läuft nicht).

```json
{
  "enabled": true,
  "available": true,
  "time": 1764680000,
  "problem": true,
  "problems": 1,
  "wan_ipv4": "87.182.225.31",
  "wan_ipv6": "2a02:810d::1",
  "forwards": [
    {"name": "tunnel", "protocol": "UDP", "external": 51820, "state": "ok", "problem": false, "remaining_time": 2690},
    {"name": "event", "protocol": "TCP", "external": 8080, "state": "missing", "problem": true, "until": 1798243200}
  ],
  "foreign": 3,
  "ddns": {"name": "home.example.org", "verdict": "ok"}
}
```

| Feld | Bedeutung |
|---|---|
| `available` | `false`: der Router antwortet nicht, Grund in `error`, alle Zustände `unknown` |
| `problem`, `problems` | mindestens eine Freigabe im Zustand mit „Problem“ oder ein DDNS-Ergebnis außer `ok` (nur mit `ddns_name`) |
| `forwards[].state` | `ok`, `missing`, `expired`, `foreign`, `off`, `unknown` |
| `forwards[].until` | Unix-Zeit des Endes (Beginn des Folgetags), fehlt ohne Enddatum |
| `forwards[].remaining_time` | Restlaufzeit der Router-Freigabe in Sekunden, fehlt bei Dauerfreigabe oder wenn sie fehlt |
| `foreign` | Zahl der Router-Freigaben, die nicht in der Konfiguration stehen (kein Problem) |
| `ddns.verdict` | siehe oben |

## Schnittstellen

Siehe [API](../reference/api.md): `GET /api/assistants/port-forwards/managed`, `POST …/switch` (`{"name","on","until"}`, `until` als `YYYY-MM-DD` oder `""`), `POST …/renew` (`{"name"}`). Fehler: 404 unbekannter Name, 409 Verwaltung aus, Konflikt mit fremdem Eintrag, Enddatum vorbei, 400 falsches Datum, 502 Router.

## Tests und Demo

Die Tests benutzen einen Router im Speicher (`assistants.MemRouter`) und einen Fake-Resolver; es gibt keine Netzwerkaufrufe. Der Demo-Modus (`--mock`) zeigt alle Zustände mit denselben Klassen.
