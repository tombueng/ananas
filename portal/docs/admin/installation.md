# Installation auf beliebiger Hardware

Ananas läuft auf Debian 13 und davon abgeleiteten Systemen mit systemd, zum Beispiel auf einem PC, einem Mini-Server oder einem Raspberry Pi.

| Architektur | Beispiele |
|---|---|
| `amd64` | PC, Mini-PC, DS218+ |
| `arm64` | Raspberry Pi 3, 4, 5 mit 64-Bit-System |
| `armhf` (ab ARMv7) | Raspberry Pi 2 oder neuer mit 32-Bit-System, DS213j |

Raspberry Pi 1 und Zero (ARMv6) werden nicht unterstützt.

!!! note "Getestete Architekturen"
    Betrieben wird Ananas auf `amd64` (DS218+) und `armhf` (DS213j).

## Aus einem Ordner mit Paketen

Die `.deb`-Dateien und `tools/install.sh` auf das Gerät kopieren, dann:

```bash
sudo ./install.sh --debs .
```

Das Skript wählt je Paket die neueste Fassung für die Architektur des Geräts und installiert `nasportal`, `nasmelder` (Pulse) und `ananas-chronik`. Mit `--dry-run` zeigt es nur, was es täte. `--with-apps` nimmt zusätzlich `ananas-appupdate` dazu; das zieht Docker mit.

## Aus der eigenen Paketquelle

Wer die Paketquelle erreicht (im Heimnetz), bindet sie ein und installiert mit `apt`:

```bash
sudo ./repo-einbinden.sh --url http://<adresse>:8099/ --ohne-kopia
```

```bash
sudo apt install nasportal nasmelder ananas-chronik
```

## Anmelden

`https://<gerät>:5001` öffnen und das zunächst selbstsignierte Zertifikat bestätigen. Anmelden kann sich ein Systemkonto aus der Gruppe `sudo` oder `administrators`.

## Gerätespezifische Hardware

Lüfter, LEDs, Piepser und Ein-Aus-Taster sind je Gerät verschieden. Ohne den Hardware-Dienst zeigt die Oberfläche den Gerätenamen des Systems, lässt die Seite „Hardware“ und die Gerätezeichnung weg und meldet nichts als fehlend.

Wer eigene Hardware anbinden will, liefert einen Dienst, der alle 10 Sekunden eine Zustandsdatei schreibt, und trägt in `/etc/nasportal/config.toml` ein:

```toml
[hardware]
model = "Mein Gerät"
state_file = "/run/meinhardware/state.json"
cmd_file = "/run/meinhardware/cmd"
```

Aufbau der Dateien: siehe [Konfiguration](../reference/config.md) und `portal/internal/hardware`.

## Was noch anzupassen ist

Mehrere Vorgaben gehen von einem Datenträger unter `/volume1` aus (Benutzerordner, Apps, Snapshots). Wer die Daten woanders hat, ändert `accounts.home_base`, `stacks.roots` und die übrigen Pfade in der Konfiguration.
