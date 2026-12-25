# Architektur: Überblick

Diese Seite zeigt das Gesamtsystem: zwei Geräte, ihre Dienste, die Datenflüsse zwischen ihnen und die Vertrauensgrenzen.
Einzelheiten je Komponente stehen in [Komponenten](components.md), Sicherheit in [Sicherheit](security.md), Fehlersuche in der [Fehlersuche](../admin/troubleshooting.md).
Der interne Aufbau des Portals (Go-Pakete, Frontend, SSE-Hub) steht in [Architektur des Portals](../architektur.md); diese Seite ersetzt ihn nicht.

Die Ports und Zeiten stammen aus Code, Units und Konfigurationsbeispielen. Die Adressen sind Beispiele.

## Die beiden Geräte

| | **nas1** (DS218+, Standort A) | **nas2** (DS213j, Standort B) |
|---|---|---|
| Hardware | Celeron J3355 (2 Kerne), 10 GB RAM, eine SSD 4 TB (Schacht 2 leer) | Armada 370 (ARMv7, **ohne NEON und AES**), 512 MB RAM, 2× WD30EFRX als RAID 0 (ext4, LVM) |
| Betriebssystem | Debian 13 amd64, LUKS2 + TPM, Btrfs | Debian 13 armhf als Abbild `@neuessystem/system.img` (Loop-Wurzel) |
| Start | UEFI → GRUB vom Boot-Flash (USB-DOM) → Kernel-Satz mit Selbst-Update | U-Boot → **Stufe 1** im SPI-Flash → Direktstart; Selbst-Update per kexec |
| Adresse | 192.168.1.52 (`nas1.local`), WireGuard 10.213.218.1 | 192.168.1.24 per DHCP (`nas2.example.org`), WireGuard 10.213.218.2 |
| Rolle | Daten, Apps, VMs (Home Assistant), Portal, Paketquelle, Empfang für die Sicherung eines Windows-Rechners | SMB-Freigabe für einen Windows-Rechner, Empfang der Sicherung der DS218+, eigenes Portal |

## Geräte, Netze und Tunnel

```mermaid
flowchart LR
    subgraph NET["Internet"]
        INET(("Internet"))
    end
    subgraph MAU["Standort A, LAN 192.168.1.0/24"]
        FB1["Router A<br/>UPnP-Freigabe: UDP 51820"]
        DS2["nas1 (DS218+)<br/>192.168.1.52<br/>wg-nas2 10.213.218.1"]
        PC["PC, Handy, Home Assistant VM .147"]
    end
    subgraph INK["Standort B, LAN 192.168.1.0/24"]
        FB2["Router B<br/>keine Freigabe nötig"]
        DS3["nas2 (DS213j)<br/>192.168.1.24 DHCP<br/>wg-nas1 10.213.218.2"]
        WER["Windows-Rechner (SMB)"]
    end
    PC -->|"HTTPS 5001, SMB 445, SSH 22"| DS2
    WER -->|"SMB 445"| DS3
    DS3 -->|"WireGuard UDP 51820, Keepalive 25 s<br/>baut die Verbindung selbst auf"| FB1
    FB1 -->|"UDP 51820"| DS2
    DS2 -->|"Tunnel: SSH 22 (alice, Sicherungskonto), Portal 5001"| DS3
    DS3 -->|"Tunnel: nur SFTP-Käfig des Sicherungskontos,<br/>APT-Quelle 8099"| DS2
    INET --- FB1
    INET --- FB2
```

* **Ein einziger Port ist an Standort A dauerhaft offen:** UDP 51820 (WireGuard, per UPnP erneuert). An Standort B ist keiner offen.
  Zeitweilig kommt TCP 80 für die Let's-Encrypt-Prüfung dazu (die DS218+ öffnet es selbst per UPnP).
* Die DS213j löst `home.example.org` (dynamischer DNS-Name) neu auf, wenn 3 min kein Handschlag kam (`tunnel-endpunkt.timer`). Standort A lernt eine neue Adresse von Standort B aus den Paketen (WireGuard-Roaming).
* Portal der DS213j ist von Standort A aus über `https://nas.example.org:5011/` erreichbar (nginx-Proxy auf der DS218+, nur LAN Standort A).

## Dienste auf nas1

```mermaid
flowchart TB
    subgraph EXT["außen: LAN-Clients, Browser"]
        B["Browser"]
        S["SMB-Clients"]
        A["Apps mit OIDC: Immich, Arcane, Paperless, Home Assistant"]
    end
    subgraph NGX["nginx (root, Ports 80, 443, 8443, 5003, 9090, 8099, 5011, 8124, 8778, Gateway-Ports)"]
        N["Reverse-Proxy und Gateway"]
    end
    subgraph WEB["Benutzer nasportal (ohne Rechte, MemoryMax 96M)"]
        P["nasportal 5000/5001<br/>Portal, API, SSE, OIDC-Anbieter"]
    end
    subgraph ROOT["root"]
        H["nasportal helper<br/>/run/nasportal/helper.sock<br/>feste Whitelist, SO_PEERCRED"]
        MEL["nasmelder (Pulse)<br/>/run/nasmelder/state.json"]
        APP["ananas-appupdate<br/>Timer 03:30"]
        HW["ds218plus-hw<br/>/run/ds218plus/state.json, cmd"]
        KOP["kopia-nach-nas2<br/>Timer 01:30"]
    end
    subgraph CHR["Benutzer ananas-chronik (ohne Rechte, MemoryMax 96M)"]
        C["ananas-chronik<br/>/run/ananas-chronik/api.sock<br/>TCP 127.0.0.1:8790"]
    end
    subgraph SYS["System"]
        D["Docker: Paperless 8777, Immich 2283, Arcane 5002, teddycloud"]
        V["libvirt: VM homeassistant .147"]
        SMB["Samba 139/445"]
        BT["btrbk (stündlich)"]
        WG["WireGuard wg-nas2"]
    end
    B -->|HTTPS| N
    N -->|"127.0.0.1:5001, auth_request /api/auth/verify"| P
    B -->|"HTTPS 5001"| P
    A -->|"OIDC: /oidc/authorize, /oidc/token"| P
    S --> SMB
    P <-->|"Unix-Socket, JSON je Verbindung"| H
    P -->|"liest"| MEL
    P -->|"HTTP über Unix-Socket"| C
    P -->|"liest"| HW
    P -->|"schreibt Befehle"| HW
    H --> D
    H --> V
    H --> SMB
    H --> BT
    MEL -->|"liest SMART, Btrfs, Journal, Docker, virsh"| SYS
    APP -->|"Docker, Btrfs-Snapshots"| D
    APP -->|"Ereignis update.app"| C
    C -->|"liest Dateien von kopia-run, apt-Verlauf, tc"| KOP
    KOP -->|"SFTP über Tunnel"| WG
```

Lesehilfe: Pfeile zeigen den Aufruf bzw. Datenfluss. Der Web-Dienst `nasportal` ist der **einzige** Prozess, der Browser-Anfragen beantwortet; alles
Privilegierte läuft über den Helfer. nginx steht davor, wo ein Dienst keine eigene Anmeldung hat oder HTTPS braucht.

## Dienste auf nas2 (DS213j)

Gleiche Bausteine, kleiner: `nasportal` (5000/5001, nur LAN), `nasportal helper`, `nasmelder` (Pulse), `ananas-chronik`, `luefter` (PID-Lüfterregler),
Samba (Windows-Freigabe, `backup`), WireGuard `wg-nas2` (baut die Verbindung selbst auf), Kopia-Sender `kopia-nach-nas1` (Timer 02:30), SFTP-Käfig für das Sicherungskonto,
Firewall `nftables` mit eigener Kette für den Tunnel, Updates stündlich aus der eigenen Quelle, **Selbst-Update** (`ds213j-selbst-update`, `ds213j-stufe1`). Ohne Docker, ohne libvirt; deshalb kein `ananas-appupdate`.
RAM: etwa 80 MB ohne, 250 MB mit laufender Sicherung (Kopia ~170 MB) von 512 MB.

## Datenflüsse im Überblick

| Von | Nach | Was | Weg |
|---|---|---|---|
| Browser | Portal | Oberfläche, JSON-API, Live-Werte (SSE alle 2 s), VM-Konsolen (WebSocket) | HTTPS 5001 (5000 leitet um) |
| Portal | Helfer | jede privilegierte Aktion mit festen Parametern (Benutzer, Samba, Snapshots, Container, VMs, apt, …) | Unix-Socket `/run/nasportal/helper.sock`, eine JSON-Anfrage je Verbindung |
| Portal | Chronik | Verlauf, Sicherungsstand, Update-Verlauf, Aufbewahrung, Tokens (durchgereicht, nur Admins schreiben) | Unix-Socket `/run/ananas-chronik/api.sock` |
| Portal | Pulse | Zustand aller Prüfungen lesen; Kanäle ändern nur über den Helfer | Datei `/run/nasmelder/state.json` |
| Portal | `ds218plus-hw` | Hardwarezustand lesen, Lüfter/LED/Piepen setzen | `/run/ds218plus/state.json`, Befehlsdatei `/run/ds218plus/cmd` |
| nginx | Portal | „Ist jemand angemeldet?“ für Dateimanager, Cockpit, Gateway | `auth_request` auf `/api/auth/verify`, Antwort 204/401/403 mit Kopfzeilen |
| Apps | Portal | Anmeldung (OIDC Code-Flow, PKCE) | `/oidc/…`, Issuer z. B. `https://nas.example.org:5001` |
| `kopia-run` | Chronik, Pulse | Fortschritt, Läufe, Größen | Dateien unter `/var/lib/kopia` und `/run/kopia` (lesend) |
| Appupdate | Chronik | Ereignis `update.app` | Unix-Socket der Chronik; unzustellbare Ereignisse bleiben im Zustand (höchstens 200) |
| Pulse, Chronik, Portal | Selbst-Update-Meldung | Rückfälle von Kernel oder Wurzel | `/run/ananas/selbst-update.json`, Journal `MESSAGE_ID=32dde33a3c7f43b68db9e7f589719ba2` |
| Kopia (Sender) | Empfänger | verschlüsselte Sicherung | SFTP über WireGuard als Sicherungskonto des Empfängers, nur Schlüssel, Käfig auf `/kopia` |
| Geräte | APT-Quelle | eigene Pakete (nasportal, nasmelder, ananas-chronik, luefter, ds213j-stufe1) | HTTP `192.168.1.52:8099` bzw. `10.213.218.1:8099` (Tunnel), signiert |

## Ports und Sockets

| Gerät | Port / Socket | Dienst | Erreichbar aus |
|---|---|---|---|
| beide | 22 | SSH (nur Schlüssel) | LAN; aus dem Tunnel nur das Konto des SFTP-Käfigs bzw. `alice` vom Hauptgerät aus |
| beide | 5000 → 5001 | nasportal (HTTP leitet auf HTTPS) | LAN (Tunnel je nach Stufe) |
| DS218+ | 80, 443 | nginx, leitet auf 5001 | LAN |
| DS218+ | 8443 | nginx → Home Assistant 192.168.1.147:8123 (`ha.example.org`) | LAN |
| DS218+ | 5002, 5003, 9090 | Arcane (Docker, Compose-Verwaltung), Dateimanager (FileBrowser Quantum hinter `auth_request`), Cockpit | LAN |
| DS218+ | 2283, 8777, 3000 | Immich, Paperless, paperless-ai | LAN |
| DS218+ | 8124, 8778 | nginx-Fenster-Proxys, damit HA und Paperless im Portal-Desktop eingebettet werden dürfen | LAN |
| DS218+ | 8099 | APT-Quelle „AnaNAS“ (nginx, nur LAN, das Gerät selbst und 10.213.218.2) | LAN, Tunnel |
| DS218+ | 5011 | nginx-Proxy auf das Portal der DS213j | LAN Standort A |
| DS218+ | 139, 445, 137/138, 3702, 5353, 123 | Samba, WSD, mDNS, NTP | LAN |
| DS218+ | Rettungs-SSH (eigener sshd) | zweiter sshd mit eigenem Port | LAN |
| DS218+ | Dropbear im Initramfs | Fern-Entsperren, falls der TPM nicht entsperrt | LAN |
| DS218+ | UDP 51820 | WireGuard | Internet (UPnP), nur der Partner als Peer |
| DS218+ | 192.168.1.210 | teddycloud (macvlan, eigene MAC) | LAN |
| DS213j | 445, 139 | Samba (nur LAN), Name `DS-BACKUP` | LAN Standort B |
| DS213j | 80 | `systemd-socket-proxyd` leitet auf Port 5000 | LAN |
| DS213j | Rettungsmodus | dropbear auf 22 (nur Schlüssel), wenn Stufe 1 nicht startet | LAN |
| beide | `/run/nasportal/helper.sock` | Root-Helfer (0660, Gruppe `nasportal`) | nur Web-Dienst und root |
| beide | `/run/ananas-chronik/api.sock`, TCP `127.0.0.1:8790` | Chronik | Gruppe `ananas-chronik`; TCP nur mit Token |
| beide | `/var/run/docker.sock`, `qemu:///system` | Docker, libvirt (nur DS218+) | root, Helfer |


## Vertrauensgrenzen

```mermaid
flowchart TB
    subgraph Z0["Zone 0: Internet (nicht vertrauenswürdig)"]
        I["beliebige Absender"]
    end
    subgraph Z1["Zone 1: Heimnetz (vertrauenswürdig für Lesen und Anmeldung)"]
        L["PC, Handy, Apps"]
    end
    subgraph Z2["Zone 2: Tunnel zur Gegenstelle (teilvertraut)"]
        T["Gegenstelle 10.213.218.x<br/>Stufe backup_only, portal_and_apps oder all"]
    end
    subgraph Z3["Zone 3: Gerät"]
        W["Web-Dienst (ohne Rechte)"]
        R["Root-Helfer (Whitelist)"]
        K["Container und VMs (eigene Netze)"]
    end
    I -->|"nur UDP 51820, WireGuard-Schlüssel"| T
    I -.->|"alles andere verworfen"| Z1
    L -->|"Passwort, TOTP, Herkunftsregel"| W
    T -->|"nftables-Kette zugang"| W
    W -->|"SO_PEERCRED, 64 KiB, feste Operationen"| R
    R --> K
```

| Grenze | Wer kontrolliert | Wie |
|---|---|---|
| Internet → Gerät | Router + nftables | UPnP-Freigabe nur UDP 51820 (und zeitweise 80); WireGuard lässt nur den eingetragenen Peer durch |
| Heimnetz → Portal | Portal | Anmeldung (Passwort, optional TOTP), Herkunftsregel je Benutzer, Sperre nach Fehlversuchen; nginx-Gateway je App nur Heimnetz als Vorgabe |
| Tunnel → Gerät | nftables Kette `zugang` (vom Portal geschrieben) | Stufe `backup_only` (nur SFTP-Käfig, APT), `portal_and_apps`, `all`; Rückfall-Timer, bis bestätigt |
| Web-Dienst → Root | Helfer | Unix-Socket 0660, `SO_PEERCRED` (root oder UID des Web-Benutzers), nur Operationen der Whitelist mit geprüften Argumenten, Audit-Protokoll |
| Apps → Portal | OIDC-Anbieter | registrierte Clients, exakte Rücksprungadressen, PKCE, 60-s-Codes |
| Container/VM → Host | Docker, libvirt, Brücke `br0` | Katalog-Apps lauschen mit Gateway nur auf `127.0.0.1`; Docker setzt FORWARD auf DROP, `br0-weiterleitung.service` lässt die HA-VM durch |
| Standort A → Standort B | Kopia (Verschlüsselung auf dem Sender) | übernommene Gegenstelle erreicht nur das verschlüsselte Repository, nicht Daten oder LAN |

## Zwei typische Abläufe

**Anmeldung am Portal mit zweitem Faktor**

```mermaid
sequenceDiagram
    participant B as Browser
    participant P as nasportal
    participant H as Helfer (root)
    B->>P: POST /api/login (Benutzer, Passwort)
    P->>H: auth.verify (Passwort gegen /etc/shadow, Gruppen, TOTP aktiv?)
    H-->>P: Konto, Gruppen
    P->>P: Admin-Gruppe? Herkunftsregel? Ratenbegrenzung
    P-->>B: Ticket (3 min, an IP gebunden)
    B->>P: POST /api/login/totp (Code)
    P->>H: TOTP prüfen (RFC 6238, einmalig je Zeitscheibe)
    H-->>P: ok
    P-->>B: Cookie nasportal_sid (HttpOnly, SameSite=Lax) und CSRF-Token
```

**App meldet sich über das Portal an (OIDC)**

```mermaid
sequenceDiagram
    participant B as Browser
    participant A as App (Immich, Arcane, ...)
    participant P as nasportal
    B->>A: "Mit Portal anmelden"
    A-->>B: Weiterleitung /oidc/authorize?client_id&redirect_uri&code_challenge
    B->>P: GET /oidc/authorize
    P-->>B: ohne Sitzung: /login?target=... , danach zurück
    P-->>B: redirect_uri?code=...&iss=...
    A->>P: POST /oidc/token (Code, Geheimnis oder code_verifier)
    P-->>A: id_token (RS256), access_token (1 h)
    A->>P: GET /oidc/userinfo
    P-->>A: Name, E-Mail, Gruppen, Extra-Claims
```
