# USV (NUT)

Die DS218+ kann eine USB-USV überwachen. Das Portal **liest** den Zustand von NUT (Network UPS Tools) und zeigt ihn an; es schaltet nichts. Das geordnete Herunterfahren übernimmt `upsmon` mit einem Skript (siehe unten). Ohne `[ups] enabled = true` ist die Funktion aus und nichts erscheint in der Oberfläche.

## 1. NUT installieren (Debian 13)

```bash
sudo apt install nut
lsusb                      # USV suchen (Hersteller-ID merken)
sudo nut-scanner -U        # schlägt Treiber und Optionen vor
```

Beispieldateien werden mit dem Gerät geliefert, aber **nicht** automatisch installiert:

| Datei | Inhalt |
|---|---|
| `/etc/nut/nut.conf` | `MODE=standalone` |
| `/etc/nut/ups.conf` | Abschnitt `[ups]` mit `driver = usbhid-ups`, `port = auto` |
| `/etc/nut/upsd.conf` | `LISTEN 127.0.0.1 3493` (nur lokal) |
| `/etc/nut/upsd.users` | Benutzer `upsmon` (Passwort ändern), `upsmon primary` |
| `/etc/nut/upsmon.conf` | `MONITOR ups@localhost 1 upsmon <Passwort> primary`, `SHUTDOWNCMD` |

```bash
sudo systemctl restart nut-driver-enumerator nut-server nut-monitor
upsc ups@localhost         # alle Werte; ups.status sollte OL zeigen
```

Der Abschnittsname in `ups.conf` ist der `ups_name` des Portals (Vorgabe `ups`). Ist `upsd` nicht auf `localhost`, passen `nut_host` und `nut_port` an. Port 3493 nicht ins Netz öffnen.

## 2. Portal einschalten

```toml
[ups]
enabled = true
nut_host = "localhost"
nut_port = 3493
ups_name = "ups"
shutdown_order = ["vm:homeassistant", "docker"]
low_battery_percent = 30
runtime_min_seconds = 300
status_file = "/run/ananas/ups.json"
```

Schlüssel: siehe [Konfiguration](../reference/config.md). Danach `sudo systemctl restart nasportal`. Die Übersicht zeigt eine Zeile mit der USV, die Seite „Hardware“ ein Feld mit Zustand, Ladung, Restlaufzeit, Last und Eingangsspannung.

Zustände: `OL` Netzbetrieb, `OB` Batteriebetrieb, `LB` Batterie fast leer (aus `ups.status`; `LB` hat Vorrang vor `OB`, dieses vor `OL`).

## 3. Statusdatei `/run/ananas/ups.json`

Das Portal fragt NUT alle 10 Sekunden ab und schreibt das Ergebnis atomar (Rechte 0644) in `status_file`. Das Verzeichnis `/run/ananas` muss für den Portal-Benutzer beschreibbar sein: `nasportal-ups.tmpfiles` (`d /run/ananas 0775 root nasportal`) und `nasportal-ups.dropin.conf` (`ReadWritePaths=-/run/ananas`, wegen `ProtectSystem=strict`). Fehlt das Recht, steht eine Zeile im Journal und die Anzeige läuft weiter. `status_file = ""` schaltet das Schreiben ab.

```json
{
  "enabled": true,
  "available": true,
  "time": 1764680000,
  "state": {
    "status": "OB",
    "status_raw": "OB DISCHRG",
    "charge": 74,
    "runtime": 1320,
    "load": 31,
    "voltage": 0,
    "model": "APC Back-UPS BX1600MI"
  },
  "on_battery": true,
  "low_battery": false,
  "shutdown_recommended": false,
  "shutdown_order": ["vm:homeassistant", "docker"]
}
```

| Feld | Bedeutung |
|---|---|
| `time` | Unix-Zeit der Abfrage; veraltet die Datei (> 60 s), läuft das Portal nicht |
| `available` | `false`: NUT nicht erreichbar, dann steht der Grund in `error` und `state` fehlt |
| `state.status` | `OL`, `OB`, `LB` oder `unknown`; `status_raw` ist `ups.status` unverändert |
| `state.charge`, `runtime`, `load`, `voltage` | Prozent, Sekunden, Prozent, Volt (Eingang). Fehlt ein Wert in NUT, fehlt das Feld |
| `on_battery` | `status` ist `OB` oder `LB` |
| `low_battery` | `status` ist `LB` |
| `shutdown_recommended` | nur im Batteriebetrieb: `LB`, oder `charge <= low_battery_percent`, oder `runtime <= runtime_min_seconds` |
| `shutdown_order` | Reihenfolge aus der Konfiguration: `vm:<Name>`, `container:<Name>`, `docker` |

Gedacht ist die Datei für Auswertungen wie eine Pulse-Meldung bei Batteriebetrieb.

## 4. Geordnetes Herunterfahren (Beispiel)

`upsmon` löst `SHUTDOWNCMD` aus, sobald NUT „Batterie leer“ meldet (`LB`). Das Beispielskript `ananas-ups-shutdown.sh` liest `shutdown_order` aus der Statusdatei (Rückfall: HA-VM, dann Docker), fährt die HA-VM per `virsh shutdown` herunter (bis 120 s, danach `virsh destroy`), stoppt die Container und schaltet aus:

```bash
sudo install -m 0755 ananas-ups-shutdown.sh /usr/local/sbin/ananas-ups-shutdown
sudo apt install jq
```

Der Rechner startet nach der Rückkehr des Stroms je nach BIOS-Einstellung „Nach Stromausfall“ wieder von selbst. Testen ohne Stromausfall: `sudo upsmon -c fsd` löst das Herunterfahren **wirklich** aus, deshalb vorher Nutzer warnen.
