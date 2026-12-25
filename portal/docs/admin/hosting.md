# Websites (Hosting)

![Websites (Hosting)](../bilder/de/dark/hosting.webp)

Die App **Websites** betreibt kleine Websites und Web-Apps auf dem Gerät: statische Dateien, PHP, Python, Node.js oder Java. Jede Website läuft in **einem eigenen kleinen Container** mit eigenem Docker-Netz, eigenen Grenzen und eigenen Domains; das vorhandene App-Gateway (nginx) veröffentlicht sie mit HTTPS. Sie ist mandantenfähig: Familie, Verein oder Kunden verwalten ihre Websites selbst, der Sysadmin sieht alle.

**Standard: aus.** Ohne Schalter antworten alle `/api/hosting/…`-Routen mit 404, die Seite ist unsichtbar und `capabilities.hosting` in `/api/meta` ist `false`. Auch mit Schalter bleibt sie ohne Docker unsichtbar (zum Beispiel auf der DS213j).

## Einschalten

```toml
[hosting]
enabled = true
base = "/volume1/hosting"        # Websites der Geräteebene: <base>/<id>/{www,data,logs}
update_window = "03:00-05:00"    # tägliches Fenster für Image-Updates
# jeweils eigener Schalter, Standard aus:
databases = true                 # gemeinsame Datenbankserver (MariaDB, PostgreSQL), siehe „Datenbanken“
sftp = true                      # Dateizugriff per SFTP, siehe „Dateizugriff (SFTP)“
# sftp_port = 2022               # Port auf dem Gerät
# sftp_passwords = false         # Passwort-Anmeldung erlauben (Standard: nur SSH-Schlüssel)
# sftp_bind = ""                 # Adresse des SFTP-Ports (Standard: LAN-Adresse des Geräts)
# domain_suffixes = []           # leer: Mandanten dürfen KEINE eigenen Domains eintragen
# tenant_public = false          # Mandanten dürfen Websites „aus dem Internet erreichbar“ schalten
# max_site_ram_mb = 4096         # Obergrenze je Website für Mandanten (0 = 4096, -1 = keine)
# max_site_cpus = 4              # dito CPUs (0 = 4, -1 = keine)
```

Danach `systemctl restart nasportal nasportal-helper`. Alle Schlüssel stehen in der [Konfigurationsreferenz](../reference/config.md). Für Domains braucht das Gateway nginx und ein gültiges Zertifikat, das den Namen abdeckt (siehe [Gateway](gateway.md) und Seite *Zertifikate*). Ohne beides laufen die Websites trotzdem, sind aber nicht unter ihren Namen erreichbar; die Seite sagt, was fehlt.

Mandanten müssen eingeschaltet sein, damit Mandanten-Nutzer Websites verwalten ([Mandanten](tenants.md)); der Sysadmin braucht sie nicht.

## Laufzeiten und Images

| Laufzeit | Container | Versionen (Standard fett) | Bemerkung |
|---|---|---|---|
| `static` | `nginx:<v>-alpine` | **1.28**, 1.27 | liefert `www/` aus; kleinster und sicherster Fall |
| `php` | `php:<v>-fpm-alpine` + `nginx:1.28-alpine` | 8.4, **8.3**, 8.2 | zwei Container: php-fpm und ein kleiner nginx davor (64 MB und 0,25 CPU zusätzlich zur Grenze). `exec`, `system`, `shell_exec` u. ä. sind abgeschaltet, `open_basedir` auf `www`, `data`, `/tmp` |
| `python` | `python:<v>-slim` | 3.13, **3.12**, 3.11 | gunicorn, Einstieg `modul:app` (WSGI, Standard `app:app`) oder `asgi:modul:app` (uvicorn-Worker). `requirements.txt` wird beim Start nach `data/pylib` installiert |
| `node` | `node:<v>-alpine` | 24, **22**, 20 | `npm install` bei geändertem `package.json`; Start mit `npm start`, `server.js` oder `index.js`, Einstieg einstellbar (`server.js`, `npm run start`) |
| `java` | `eclipse-temurin:<v>-jre-alpine` | 25, **21**, 17 | eigenständige `app.jar` oder `app.war` (Spring-Boot-artig, eigener Server). Ohne Datei antwortet ein Platzhalter mit 503 |

Die Container lauschen intern auf Port **8080** (Umgebungsvariable `PORT`). Alle Tags stehen zentral im Code (`internal/hosting/runtimes.go`) und lassen sich je Laufzeit oder je Version überschreiben:

```toml
[hosting.images]
php = "php:8.3-fpm-alpine"          # alle PHP-Versionen
node-22 = "registry.example/node:22-alpine"
```

Die Vorlagen (Compose-Datei, nginx- und php-fpm-Konfiguration, Startskripte, Startseiten) sind in das Programm eingebettet. Die erzeugten Dateien liegen **root-eigen** in `<helper.state_dir>/hosting/<id>/` (`compose-a.yaml`, `compose-b.yaml`, …) und werden bei jeder Änderung überschrieben; ein Mandant kann sie nicht ändern.

## Ordner einer Website

```
<base>/<id>/                       oder <tenants.base>/<mandant>/sites/<id>/
├── www/    deine Dateien (der Container liest sie; PHP, Python, Node, Java dürfen auch schreiben)
├── data/   beschreibbarer App-Speicher: SQLite, Uploads, installierte Pakete (pylib, .npm)
└── logs/   Zugriffs- und Fehlerprotokolle des Webservers (nginx)
```

Der Ordner `<id>` gehört `root` (0755); `www`, `data`, `logs` gehören dem Eigentümer der Website und der Mandantengruppe `t-<mandant>` (0770, setgid). Nur diese drei Ordner werden in den Container eingehängt (und die erzeugten Konfigurationsdateien schreibgeschützt). Eine Website, deren `www`, `data` oder `logs` kein einfacher Ordner ist (zum Beispiel ein Link), wird nicht gestartet. Beim Löschen bleiben die Dateien standardmäßig erhalten.

Der Container läuft als **Nutzer des Eigentümers** (`uid` des Kontos `<mandant>.<name>`, `gid` der Gruppe `t-<mandant>`); bei Websites der Geräteebene als das Konto des Anlegenden. Konten unter UID 1000 (also root und Systemkonten) werden abgelehnt. Legt der Sysadmin eine Website für einen Mandanten an, gehört sie dem ersten aktiven Administrator des Mandanten.

## Sicherheitsmodell

Jeder Container bekommt, unabhängig von der Laufzeit:

| Maßnahme | Wirkung |
|---|---|
| eigenes Docker-Netz `ws-<id>` und, mit Datenbank, ein eigenes internes Netz `ws_<id>_db` | Websites sehen einander nicht, auch nicht über das Datenbanknetz; der Web-Port ist nur auf `127.0.0.1:<Port>` veröffentlicht, das Gateway ist der einzige Zugang |
| `read_only: true` + `tmpfs` für `/tmp` (`noexec`) | das Wurzeldateisystem ist unveränderlich |
| `cap_drop: [ALL]`, `no-new-privileges` | keine Linux-Capabilities, kein Rechtegewinn durch setuid |
| Nicht-root-Benutzer (`uid:gid` des Eigentümers) | auch ein ausgebrochener Prozess ist kein root |
| `pids_limit`, `mem_limit` (ohne Swap), `cpus`, `nofile`/`nproc`-Grenzen | Fork-Bomben, Speicherfresser und Dauerlast bleiben im Container |
| nur `www`, `data`, `logs` und die erzeugten Dateien eingehängt | kein Zugriff auf das Gerät, `create_host_path: false` |
| Protokollrotation (10 MB × 3) | Docker-Logs füllen die Platte nicht |

Jeder Dienst jeder Laufzeit hat diese Eigenschaften, nie `privileged`, nie `network_mode`, nie ein Einhängen außerhalb der Website-Ordner.

### Rechte

| Wer | Sieht und verwaltet |
|---|---|
| Sysadmin (Geräteebene) | alle Websites aller Mandanten und der Geräteebene; kann beim Anlegen einen Mandanten nennen |
| Sysadmin, der einen Mandanten betreten hat | nur die Websites dieses Mandanten (wie dessen Admin) |
| Mandanten-Admin | alle Websites des eigenen Mandanten |
| Mandanten-Nutzer mit Recht `hosting` | alle Websites des eigenen Mandanten |
| Mandanten-Nutzer ohne das Recht | nichts (403) |

Geprüft wird an **vier Stellen**: Browser (blendet aus), Erlaubnisliste des Servers (`tenantRoutes` mit dem Recht `hosting`; ein Test geht alle Routen mit Nutzer, Admin und Sysadmin im Mandanten durch), Handler (`RequirePermission`) und der **Root-Helfer** (`hosting.Service`), der Mitgliedschaft, Recht und Mandanten-Zugehörigkeit jeder Website erneut prüft. Der Mandant einer Anfrage kommt nie aus dem Body. Eine Website eines anderen Mandanten antwortet **404**, als gäbe es sie nicht.

### Grenzen aus den Mandanten-Grenzen

Beim Anlegen und Ändern werden die Grenzen des Mandanten durchgesetzt (0 = unbegrenzt): `sites` (Anzahl), `ram_mb` (Summe der Speichergrenzen aller Websites, bei PHP plus 64 MB) und `cpu_percent` (Summe der CPU-Anteile, 100 = ein Kern). `disk_gb` ist die Btrfs-Quote des Mandantenordners; je Website gilt zusätzlich eine weiche Plattengrenze (`disk_mb`): über der Grenze wird eine Website nicht gestartet oder aktualisiert, bis Platz frei ist.

Eigene Domains: **Ist `[hosting] domain_suffixes` leer (Standard), dürfen Mandanten keine Domains eintragen**, nur der Sysadmin. Mit Einträgen (zum Beispiel `["kunden.example.org"]`) dürfen Mandanten Namen unterhalb dieser Domains eintragen. Bereits eingetragene Namen, die nicht dazu passen (vom Sysadmin gesetzt), bleiben unverändert; die Oberfläche markiert sie mit „Für Mandanten nicht erlaubt“. Der Sysadmin ist nie beschränkt.

**Öffentlich:** Der Schalter *Aus dem Internet erreichbar* steht Mandanten nur zu, wenn `[hosting] tenant_public = true` gesetzt ist; sonst schaltet ihn nur der Sysadmin (eine bereits öffentliche Website bleibt es).

**Ressourcen je Website:** Mandanten dürfen einer einzelnen Website höchstens `max_site_ram_mb` (Standard 4096 MB) und `max_site_cpus` (Standard 4) geben, zusätzlich zu den Summen-Grenzen des Mandanten. Der Sysadmin ist nicht beschränkt; `-1` hebt die Grenze auf.

**Website-IDs:** Die IDs `system`, `portal`, `nasportal`, `default`, `admin`, `root`, `db`, `sftp`, `cron`, `sftp-build`, `sites`, `secrets` und `tmp` sind reserviert. 

### Grenzen des Modells

* **Container teilen den Kernel mit dem Gerät.** Gegen Familie, Freunde und kleine Projekte, denen man vertraut, reicht das beschriebene Modell. Für **Fremde** (Kunden, die beliebigen Code ausführen) ist eine **VM je Mandant** die richtige Wahl; ein Kernel-Fehler hebt die Container-Grenze auf.
* Container können ausgehende Verbindungen aufbauen, auch ins Heimnetz und zu Diensten, die auf dem Host auf allen Adressen lauschen. Wer fremden Code zulässt, sollte das mit der Firewall (Kette `DOCKER-USER`) einschränken. Die Seite *Firewall* erledigt das nicht für Websites.
* Umgebungsvariablen stehen im Klartext in `sites.json` (0640, nur für den Helfer lesbar) und sind für Administratoren sichtbar. Für echte Geheimnisse ist das nicht gedacht.
* „Schlafen bei Leerlauf“, eigenes DNS und Mail-Versand gibt es nicht. Datenbanken und SFTP gibt es hinter eigenen Schaltern (nächste Abschnitte); ohne sie: SQLite im Ordner `data`, Dateien über den Dateimanager oder Freigaben.
* Die Fehlerseiten des Gateways (gestoppt, startet) verweisen auf das Portal; Besucher einer öffentlichen Website sehen diesen Hinweis.

## Domains und Zertifikate

Jede Website hat null oder mehr Domains. Beim Eintragen wird geprüft:

* gültiger Hostname: mindestens zwei Teile (`www.example.org`), nur Buchstaben, Ziffern und `-`, Teile höchstens 63 Zeichen, Endung nur Buchstaben (oder Punycode `xn--…`), insgesamt höchstens 253 Zeichen; keine IP-Adresse, kein Platzhalter (`*`), kein Port, keine Groß-/Kleinschreibung (wird klein gemacht);
* **nicht doppelt vergeben**: weder bei einer anderen Website (auch nicht eines anderen Mandanten) noch bei einem anderen Dienst des Gateways oder dem Namen des Portals;
* höchstens zehn Domains je Website.

Die Domains gehören zu **einem** Gateway-Dienst `ws-<id>` (Art `site`, Modus `host`): ein nginx-`server` auf Port 443 mit allen Namen in `server_name`, TLS mit dem passenden Zertifikat der Zertifikatsverwaltung (`/etc/letsencrypt/live`). Es gibt keine zweite Proxy-Instanz. Ohne Domain-Eintrag legt das Gateway nichts an.

**Erreichbarkeit:** Standard ist das Heimnetz. Der Schalter *Aus dem Internet erreichbar* öffnet den Dienst für alle Netze (dann muss der Router Port 443 auf das Gerät weiterleiten, siehe *Portfreigaben*). Die DNS-Einträge (A/AAAA oder CNAME) legt man beim DNS-Anbieter an; eine eigene DNS-Verwaltung gibt es nicht.

Findet das Gateway kein Zertifikat, das den Namen abdeckt, bleibt die Website erreichbar über den Host-Port, aber nicht unter dem Namen; die Domain-Liste zeigt je Name „kein gültiges Zertifikat“ und die Übersicht den Grund. Der **Domain-Assistent** (nächster Abschnitt) besorgt das Zertifikat.

### Domain-Assistent: Zertifikat je Domain

Im Reiter *Domains und Zertifikat* zeigt jede gespeicherte Domain eine **Statuszeile** (DNS geprüft?, Zertifikat gültig bis …, vom Gateway veröffentlicht?) und zwei Knöpfe:

* **Prüfen** liest nur und ändert nichts. Das Ergebnis ist eine Liste von Befunden (Code, Stufe `ok`/`info`/`warn`/`error`; die Oberfläche übersetzt die Codes). Ein `error` ist ein Blocker.
* **Zertifikat besorgen** öffnet dieselbe Prüfung als Plan. Dort gibt es **Nur testen** und **Zertifikat besorgen**; die echte Anforderung verlangt zusätzlich die Bestätigung durch Eintippen der Domain.

Was die Prüfung ansieht:

| Befund | Prüfung | Stufe |
|---|---|---|
| `name_ok` / `name_invalid` | gültiger Hostname (siehe oben), keine IP, kein `localhost`, keine internen Endungen (`.local`, `.lan`, `.home`, `.internal`, `.fritz.box` …), höchstens 253 Zeichen | ok / error |
| `not_site_domain`, `domain_taken` | die Domain steht in der Domain-Liste dieser Website und bei keiner anderen (systemweit eindeutig) | error |
| `dns_ok`, `dns_cname_ok` | A/AAAA lösen auf die WAN-Adresse des Routers auf (Abfrage per UPnP wie beim DDNS-Assistenten, `assistants.CheckDDNS`); ein CNAME auf den DDNS-Namen (`[port_forwards] ddns_name`), den Gateway-Host oder den Rechnernamen zählt als ok | ok |
| `dns_not_resolved`, `dns_mismatch` | Name löst nicht auf / zeigt auf eine andere Adresse | error |
| `dns_router_unknown`, `dns_no_public_v4`, `dns_aaaa_unverified`, `dns_cname_ip_differs` | Router antwortet nicht, keine öffentliche IPv4 (CGNAT), AAAA-Eintrag ohne passende eigene Adresse (Let's Encrypt versucht IPv6 zuerst), CNAME-Ziel zeigt gerade auf eine andere Adresse | warn |
| `port80_forwarded` / `port80_other_device` / `port80_not_forwarded` / `port80_unknown` | nur ein Hinweis aus den Portfreigaben des Routers (Port 80 TCP auf dieses Gerät?); es verbindet sich nichts von außen | ok / warn / warn / info |
| `covered` | das Gateway deckt den Namen schon mit einem gültigen Zertifikat ab: es ist keines nötig (*Zertifikat besorgen* veröffentlicht dann nur die Website neu) | ok |
| `certbot_missing`, `webroot_missing`, `email_missing` | certbot fehlt, der Ordner für die Prüfdateien fehlt, certbot kennt keine Kontaktadresse | error |
| `renewal_missing` | weder `certbot.timer` noch ein Cron-Eintrag erneuert Zertifikate | warn |

**Ablauf der Anforderung** (Job mit Protokoll, `hosting.domain_certificate`): Die Prüfung läuft im Job noch einmal; **nur ohne Blocker** wird certbot gestartet, mit genau diesen Argumenten:

```
certbot certonly --webroot -w <webroot> -d <domain> --non-interactive --agree-tos --keep-until-expiring --cert-name <domain>
```

* **Webroot** wird nicht fest eingebaut: aus einer vorhandenen Erneuerungsdatei (`/etc/letsencrypt/renewal/*.conf`, Verfahren `webroot`), sonst aus dem `location ^~ /.well-known/acme-challenge/`-Block der nginx-Konfiguration, sonst `/var/www/acme`. nginx muss diesen Pfad auf Port 80 ausliefern (auf der DS218+ der Fall).
* **Kontakt-E-Mail** kommt aus dem vorhandenen certbot-Konto (`/etc/letsencrypt/accounts/…/regr.json`). Kennt certbot keine, ist das ein Blocker; die Seite fragt dann danach. Die Adresse geht nur als `--email` an certbot und landet in dessen Konto; das Portal speichert sie nicht (auch nicht im Audit-Protokoll, dort ist das Feld `email` geschwärzt). Es gibt kein stilles `--register-unsafely-without-email`.
* **Nur testen** hängt `--dry-run` an: Probelauf gegen den Staging-Server von Let's Encrypt, ohne Zertifikat auszustellen oder zu speichern, ohne Rate-Limit-Risiko der echten Server. (Bewusst nicht `--test-cert`: das würde unter `/etc/letsencrypt/live/<domain>/` ein nicht vertrauenswürdiges Staging-Zertifikat ablegen, das das Gateway wegen seines gültigen Datums verwenden würde.)
* **Port 80 am Router:** Nur die **Hauptadministration** (Sysadmin außerhalb eines Mandanten) lässt den Lauf die Freigabe öffnen (`ds218plus-portfreigabe auf 80`) und danach wieder schließen. War Port 80 schon freigegeben (etwa vom Administrator parallel), wird nichts geöffnet und **nichts geschlossen**. Mandanten-Konten bekommen bei fehlender Freigabe den Hinweis „Port 80 muss der Hauptadministrator freigeben“; der Lauf prüft dann nur. Zusätzlich höchstens fünf Zertifikatsläufe (Tests eingeschlossen) je Mandant und Domain und Stunde.
* **Grenzen werden nicht umgangen.** Nach drei fehlgeschlagenen echten Anforderungen für denselben Namen innerhalb einer Stunde wartet das Portal (Grenze von Let's Encrypt: fünf Fehlversuche je Name und Stunde). Die letzten Zeilen der certbot-Ausgabe stehen im Job-Protokoll und in der Fehlermeldung. Es läuft höchstens eine Anforderung zugleich.
* **Danach** schreibt der Job das Gateway-Vhost der Website neu (wie *Domains → Speichern*) und warnt, wenn kein Erneuerungs-Timer vorhanden ist (`systemctl enable --now certbot.timer`).
* **Wo das Zertifikat liegt:** certbot legt es unter `/etc/letsencrypt/live/<domain>/fullchain.pem` ab. Genau dort sucht das Gateway (`[gateway] cert_dir`, Standard `/etc/letsencrypt/live`); eine Verknüpfung oder Kopie ist nicht nötig. Weicht `cert_dir` ab, meldet der Job, dass das Gateway das Zertifikat nicht sieht.

Rechte: Sysadmin oder Mandant mit dem Recht `hosting` für die **eigene** Website; eine fremde Website antwortet 404. Die Domain muss in der Domain-Liste der Website stehen, die systemweit eindeutig ist.

**Grenzen:** Das Vhost einer Website verwendet das Zertifikat, das die **erste** Domain abdeckt, für alle Namen (`server_name`). Weitere Namen funktionieren nur, wenn dieses Zertifikat sie mit abdeckt (der Assistent weist darauf hin). **Platzhalter-Zertifikate** (`*.example.org`) brauchen die DNS-Prüfung (DNS-01) und gehören nicht dazu; stattdessen je Name ein Zertifikat.

## Aktionen und Jobs

Alle Aktionen laufen als **Jobs** (Live-Protokoll in der Oberfläche, je Website höchstens ein Job zugleich):

| Aktion | Ablauf |
|---|---|
| Anlegen | Ordner und Startseite anlegen → Docker-Netz → Container starten → auf „gesund“ warten → Gateway → fertig. Bei einem Fehler bleibt die Website im Zustand `failed` mit Grund; *Starten* wiederholt, *Löschen* räumt auf |
| Starten / Stoppen / Neu starten | `compose up -d`, `stop`, `restart` der aktiven Generation; Stoppen lässt Container und Dateien stehen |
| Einstellungen | Version, Einstieg, Umgebung, Grenzen: neue Generation per Rolling Update (siehe unten). Name, Domains, Erreichbarkeit, Update-Fenster: nur Eintrag und Gateway, die Container bleiben |
| Löschen | nur nach **Eingabe der ID**: Container beider Generationen, Gateway-Eintrag, Netz und erzeugte Dateien entfernen; Dateien nur mit der Option *Auch die Dateien löschen* |

Die Laufzeit einer Website ändert sich nicht (neue Website anlegen); die Version schon.

## Datenbanken

Mit `[hosting] databases = true` kann jede Website (außer *static*, die keinen Code ausführt) Datenbanken auf **gemeinsamen Datenbankservern** des Geräts bekommen: **ein** Container je Engine für das ganze Gerät, nicht einer je Website. Das hält den Speicherbedarf klein (DS218+ mit 10 GB: MariaDB höchstens 512 MB, PostgreSQL höchstens 384 MB, einstellbar mit `mariadb_ram_mb` und `postgres_ram_mb`; die DS213j hat kein Docker und damit keine Websites).

| Engine | Image (überschreibbar mit `[hosting.images]` `mariadb` / `postgres`) | Laufzeit der Container |
|---|---|---|
| `mariadb` | `mariadb:11.4` (LTS) | Nutzer 999, `read_only`, `cap_drop ALL`, `no-new-privileges`, keine Rückgabe von Capabilities, `--skip-name-resolve`, `--local-infile=0`, höchstens 60 Verbindungen |
| `postgres` | `postgres:17-alpine` | Nutzer 70, wie oben; `pg_hba.conf` erlaubt dem Superuser `postgres` keine Netzwerk-Anmeldung, alle anderen Rollen nur mit scram-sha-256 |

**Netz und Start:** Die Server haben ihr Heimnetz `ws-db` (ohne Weg nach draußen, `--internal`, **kein** Host-Port); dort hängt **keine** Website. **Jede Website mit Datenbank bekommt ihr eigenes internes Netz `ws_<id>_db`** (bei PHP hängt nur der php-fpm-Container, der den Code ausführt, darin); der gemeinsame Datenbankserver wird mit `docker network connect` an jedes dieser Netze gehängt (ohne Neustart, laufende Verbindungen bleiben; nach dem Neuanlegen des Servers holt der Helfer das nach). Zwei Websites mit Datenbank teilen also nie ein Netz und erreichen weder php-fpm (Port 9000) noch die Anwendung (Port 8080) der anderen. `DB_HOST` bleibt der Name des Servers (`ws-db-mariadb`, Docker-DNS im jeweiligen Netz). Das Netz verschwindet, wenn die letzte Datenbank oder die Website gelöscht wird. `php-fpm` lauscht weiter auf allen Adressen seines Containers (die Adresse des nginx steht beim Anlegen nicht fest); die Trennung leistet das Netz, in dem nur die eigenen Container hängen. Der Server einer Engine startet, wenn die erste Datenbank angelegt wird, und bleibt nach dem Löschen der letzten **gestoppt** (die Daten bleiben); startet man eine Website mit Datenbank, startet der Helfer auch ihren Server. Die Daten liegen in `<base>/.db/<engine>/` (root-eigen, 0700 für die Container-UID).

**Je Datenbank:** Name `<site>_<name>` (Bindestriche der Website-ID werden zu `_`; `<name>` muss `^[a-z][a-z0-9_]{0,30}$` erfüllen, der volle Name ist höchstens 63 Zeichen und auf dem ganzen Gerät eindeutig), ein **Benutzer gleichen Namens** mit zufälligem Passwort (32 Zeichen), Rechte **nur** auf diese Datenbank (kein `GRANT OPTION`, kein `SUPER`, kein `CREATEDB`; bei MariaDB wird der Unterstrich im `GRANT` geschützt, bei PostgreSQL ist die Datenbank für `PUBLIC` gesperrt), höchstens 20 Verbindungen, höchstens fünf Datenbanken je Website.

**Zugangsdaten in der Website:** Der erste Eintrag (nach Name) steht in `DB_ENGINE`, `DB_HOST`, `DB_PORT`, `DB_NAME`, `DB_USER`, `DB_PASSWORD`, **jede** Datenbank zusätzlich in `DB_<NAME>_…`. Sie liegen in einer root-eigenen Datei `dbenv-<slot>.env` (0600), die compose liest; **nicht** in `compose-*.yaml` und nicht in `sites.json`. Eine eigene Umgebungsvariable gleichen Namens wird verworfen. Weil die Variablen erst in einer neuen Generation ankommen, startet das Anlegen, das Löschen und das Setzen eines neuen Passworts ein Rolling Update der Website (siehe unten).

| Aktion (`hosting.apply`) | Ablauf |
|---|---|
| `db.create` | Server starten (falls nötig) → Datenbank und Benutzer anlegen → Passwort speichern → Website neu ausrollen. Bei einem Fehler bleibt kein Eintrag und kein Passwort zurück |
| `db.password_reset` | neues Passwort setzen → Website neu ausrollen; das neue Passwort wird einmal angezeigt |
| `db.dump` | `mariadb-dump` bzw. `pg_dump` im Server-Container, gepackt nach `<site>/data/dumps/<name>-<Zeitstempel>.sql.gz` (0640, Eigentümer der Website); die **neuesten 10** je Datenbank bleiben |
| `db.delete` | **Bestätigung: der volle Name** (`<site>_<name>`); mit `dump_first` zuerst ein Dump (schlägt er fehl, wird nichts gelöscht); dann Zugang der Website entfernen, dann Datenbank und Benutzer löschen |
| `hosting.db_status` (lesend) | Datenbanken mit Größe, Zustand und RAM der Server, Dump-Liste; **nie** ein Passwort |

Eine Website mit Datenbanken lässt sich erst löschen, wenn ihre Datenbanken gelöscht sind (die Daten sollen nicht aus Versehen verloren gehen).

**Passwort sehen:** Die Oberfläche zeigt das Passwort **einmal** nach dem Anlegen oder Setzen (Knopf „Passwort zeigen (einmalig)“, Route `…/reveal`, im Audit-Protokoll vermerkt, aber ohne das Passwort). Danach nur durch „Neues Passwort setzen“. Das Passwort wird bis zu 15 Minuten im Speicher des Helfers bereitgehalten (nicht auf der Platte); nach einem Neustart des Helfers gibt es nur noch ein neues.

**Sicherung:** Der Ordner `data/dumps` liegt in `data/` und wird von Kopia mit der Website gesichert; die Schutz-Übersicht zeigt das als Hinweis in der Zeile der Website. Die laufenden Datenbankdateien (`<base>/.db`) sind **keine** sichere Sicherung (sie ändern sich beim Kopieren); wiederherstellen aus einem Dump: `gunzip -c <name>.sql.gz | docker exec -i -e MYSQL_PWD … ws-db-mariadb mariadb …` bzw. `psql`.

## Dateizugriff (SFTP)

Dieser Dateizugriff gilt nur für **Websites**. SFTP für Freigaben des Geräts (Handy, Kunden, Scanner) ist eine eigene Funktion mit eigenem Schalter: [SFTP-Zugang](sftp.md).

Mit `[hosting] sftp = true` gibt es **einen** SFTP-Container (`ws-sftp`) für das Gerät. Jedes **Konto** gehört zu einer Website und sieht nur deren Ordner: `www/` und `data/` (schreibbar, als Nutzer und Gruppe der Website, damit die Rechte stimmen) und `logs/` (nur lesbar). Die erzeugten Konfigurationsdateien (Compose, Passwörter, Schlüssel) sind nicht erreichbar. Konten legt man im Reiter **Dateizugriff** der Website an (höchstens 5 je Website, 50 je Gerät); der Login heißt `<site>.<name>`.

| Eigenschaft | Umsetzung |
|---|---|
| Wahl der Lösung | ein kleiner Container mit OpenSSH und `internal-sftp` statt Systemkonten und `Match`-Block im sshd des Geräts: kein Eingriff in `/etc/passwd`, `sshd_config` oder die Rettungszugänge des Geräts |
| Sperrzone | `ChrootDirectory /sftp/%u`; darin sind nur die Ordner der Website des Kontos eingehängt (`/sftp/<login>/www|data|logs`); `ForceCommand internal-sftp -u 0007`, keine Shell, kein TTY, keine Weiterleitungen (`DisableForwarding yes`) |
| Konfiguration | `sshd_config`, `passwd`, `group`, `shadow` und die Schlüsseldateien werden vom Helfer erzeugt (root-eigen) und **schreibgeschützt** eingehängt; `AllowUsers` nennt genau die Konten. Bei jeder Änderung wird der Container ersetzt (bestehende Verbindungen enden) |
| Container | `read_only`, `cap_drop ALL` mit nur `SYS_CHROOT`, `SETUID`, `SETGID` zurück, `no-new-privileges`, 64 MB, `pids_limit` 128, eigenes Netz `ws-sftp`; das Image wird beim ersten Start aus `alpine:3.22` + `openssh-server` gebaut (überschreibbar mit `[hosting.images] sftp`) |
| Anmeldung | **SSH-Schlüssel** (`ssh-ed25519` oder `ssh-rsa` ab 3072 Bit, einzeilig, **ohne Optionen davor**; ein Schlüssel kann also nie ändern, was die Anmeldung tut; gespeichert werden nur Typ und Schlüssel, kein Kommentar). **Passwort nur mit `sftp_passwords = true`** (Standard aus): mindestens 12 Zeichen, als SHA-512-Hash im Geheimnisspeicher des Helfers, nie im Klartext |
| Schutz vor Raten | `MaxAuthTries 3`, `LoginGraceTime 20`, `MaxStartups 6:50:20`. Die Firewall-Sperre des Portals (`internal/guard`) wirkt auf die Eingangskette des Geräts; über Docker veröffentlichte Ports laufen daran vorbei und werden von ihr **nicht** gesperrt. Darum die Empfehlung: nur Schlüssel, Port nicht ohne Grund ins Internet |
| Port | `sftp_port` (Standard **2022**; 22 ist der sshd des Geräts; 2200 und 2222 sind für Notfallzugänge reserviert) |
| Start | der Container startet mit dem ersten Konto und wird mit dem letzten entfernt; die Konten einer gelöschten Website verschwinden mit ihr |
| Protokoll | die letzten 50 Anmeldungen (angemeldet, fehlgeschlagen, unbekannter Name) aus dem sshd-Log, je Website nur die Anmeldungen ihrer Konten; Versuche mit unbekannten Namen sieht nur die Hauptadministration |

**Erreichbarkeit:** Der Port wird nur auf der **LAN-Adresse** des Geräts veröffentlicht (`[hosting] sftp_bind`; Standard: Adresse der Schnittstelle mit der Standardroute, ist sie nicht zu finden `127.0.0.1` mit einem Hinweis im Protokoll; `0.0.0.0` = alle Adressen), also im **Heimnetz** erreichbar. Ändert sich die LAN-Adresse (DHCP), muss der Container neu erzeugt werden (nächste Kontoänderung) oder `sftp_bind` fest gesetzt werden. Das Portal öffnet **nie** automatisch eine Freigabe in Router oder Firewall. Die Oberfläche sagt dazu „nur im LAN erreichbar, Weitergabe ins Internet ist eine bewusste Entscheidung der Hauptadministration“ und **liest** aus den Portfreigaben des Routers (UPnP wie beim Domain-Assistenten), ob der Port weitergeleitet wird (`not_forwarded`, `forwarded`, `other_device`, `unknown`). Eine Freigabe richtet die Hauptadministration selbst ein (Seite *Portfreigaben*).

| Aktion (`hosting.apply`) | Ablauf |
|---|---|
| `sftp.account_create` | Konto `<site>.<account>` mit `keys[]` (und optional `password`) anlegen → Container erzeugen oder ersetzen |
| `sftp.account_update` | Schlüssel ersetzen (`keys`), Passwort setzen (`password`) oder entfernen (`clear_password`); ein Konto behält mindestens einen Schlüssel oder ein Passwort |
| `sftp.account_delete` | Konto entfernen (Dateien bleiben); mit dem letzten Konto verschwindet der Container |
| `hosting.sftp_status`, `hosting.sftp_log` (lesend) | Konten, Zustand, Fingerabdruck des Host-Schlüssels, Router-Freigabe; die letzten Anmeldungen |

## Sicherheit und Grenzen (Datenbanken und SFTP)

* **Geheimnisse:** Root-Passwörter der Server, Passwörter der Datenbank-Benutzer und SFTP-Hashes stehen nur in `<helper.state_dir>/hosting/secrets.json` (0600) und in root-eigenen Dateien (`*.env`, `secret-shadow`, 0600) im Zustandsordner. Sie erscheinen nicht in Antworten, im Audit-Protokoll, in Protokollen und im Job-Protokoll (Ausgaben der SQL-Clients werden zusätzlich geschwärzt, weil `psql` Anweisungen in Fehlern wiederholen kann). SQL geht über die Standardeingabe von `docker exec`, Passwörter über die Umgebung des Clients, nie über eine Argumentzeile (`ps` zeigt sie nicht).
* **Mandanten:** Datenbanken und Konten gehören zur Website; Mandanten sehen und ändern nur die der eigenen Websites (Recht `hosting`), eine fremde Website antwortet 404. Der Root-Helfer prüft das erneut. Die gemeinsamen Server selbst sieht jeder mit dem Recht (Zustand, Speicher, Anzahl der sichtbaren Datenbanken), nicht ihre Zugangsdaten.
* **Isolation:** Websites untereinander bleiben getrennt; wer in seinem `ws_<id>_db` ist, erreicht den Server, aber nur mit dem Passwort **seiner** Datenbank, und dieser Benutzer hat nur dort Rechte. Die Namen der Datenbanken und Rollen anderer Websites kann ein PostgreSQL-Benutzer über `pg_database` und `pg_roles` weiterhin lesen (das ist in PostgreSQL für alle Rollen sichtbar und nicht abschaltbar, ohne Interna zu ändern); verbinden kann er sich dorthin nicht, und die Wartungsdatenbanken `postgres` und `template1` sind für Website-Rollen gesperrt. Namen von Systemdatenbanken (`information_schema`, `performance_schema`, `mysql`, `sys`, `postgres`, `template0`, `template1`) sind als Name einer Website-Datenbank gesperrt. Ein Fehler im Datenbankserver selbst (gemeinsamer Kernel, gemeinsamer Prozess) hebt diese Trennung auf; für Fremde bleibt eine VM je Mandant die richtige Wahl.
* **Dump-Ordner:** Er liegt in `data/` und gehört dem Eigentümer der Website. Der Helfer schreibt dort als root, öffnet ihn aber **ohne Links zu folgen** (`os.Root`): ein Link `dumps → /etc` wird abgelehnt.
* **Nicht vorhanden:** Datenbank-Quoten je Mandant, automatische Dumps nach Zeitplan (Cron je Website kann `db.dump` nicht auslösen), phpMyAdmin/Adminer, Ersetzen des SFTP-Containers ohne kurze Unterbrechung, FTPS.

## Geplante Aufgaben (Cron)

Jede Website kann **Cron-Aufträge** haben (Reiter *Geplante Aufgaben*, höchstens 20): `{id, schedule, command, enabled, timeout_seconds}` in der Website-Konfiguration (`PATCH …/sites/{id}` mit `cron`).

* **Zeitplan:** fünf Felder (`Minute Stunde Tag Monat Wochentag`) mit Zahlen, Listen (`1,15`), Bereichen (`9-17`) und Schritten (`*/5`, `0-30/10`), Wochentag 0–7 (0 und 7 = Sonntag), oder `@hourly`, `@daily`, `@weekly`, `@monthly`, `@yearly`. Namen (`mon`, `jan`) und `@reboot` gibt es nicht. Wie bei Cron gilt: sind Tag und Wochentag beide eingeschränkt, genügt einer. Ortszeit des Geräts.
* **Befehl:** eine Zeile, höchstens 500 Zeichen, ohne Steuerzeichen. Er läuft als `docker exec <container> timeout -k 10 <s> sh -c '<befehl>'` **im Container der Website** (bei PHP im php-fpm-Container), mit dem Benutzer und den Grenzen des Containers (schreibgeschütztes Wurzeldateisystem, keine Capabilities, nur `www`, `data`, `logs`). Der Befehl läuft **nie auf dem Gerät**; es wird kein Host-Shell benutzt, deshalb ist keine Filterung von Shell-Zeichen nötig.
* **Zeitgrenze:** Standard 5 Minuten, 5 Sekunden bis 1 Stunde. `timeout` beendet den Befehl auch im Container; Exit-Code 124/137 gilt als „Zeit überschritten“.
* **Planer:** der Helfer prüft jede Minute (`HostingLoop`, keine eigene Systemd-Einheit). Läuft ein Auftrag noch, wird er **nicht ein zweites Mal gestartet** (Sperre je Website und Auftrag); der übersprungene Lauf wird einmal vermerkt und gezählt. Gestoppte Websites führen nichts aus. Ein kurzer Ausfall des Helfers verliert höchstens zehn Minuten nicht (nachgeholt wird einmal).
* **Protokoll:** je Lauf Zeit, Dauer, Status (`ok`, `failed`, `timeout`, `error`, `skipped`), Exit-Code, Auslöser (Zeitplan oder von Hand) und die **letzten 50 Zeilen** der Ausgabe (Zeilen auf 400 Zeichen gekürzt); je Auftrag die **letzten 20 Läufe** in `<helper.state_dir>/hosting/cron/<id>.json` (0640). *Jetzt ausführen* startet einen Lauf als Job mit Live-Protokoll.
* **Rechte:** wie alle Einstellungen der Website: Mandanten nur für die eigenen Websites (Recht `hosting`), fremde Websites antworten 404. Das Löschen der Website löscht auch ihr Lauf-Protokoll.

## Rolling Update und automatische Aktualisierung

Jede Website hat zwei Plätze (*Slots*) `a` und `b` mit eigenem Compose-Projekt (`ws-<id>-a`, `ws-<id>-b`) und eigenem Host-Port. Eine Aktualisierung geht so:

1. neue Konfiguration für den freien Slot erzeugen, Plattengrenze prüfen;
2. neue Images **ziehen** (`compose pull`); ist nichts neuer (Image-ID unverändert) und läuft die Website, ist das Ergebnis „aktuell“ und es passiert nichts;
3. den neuen Container **neben dem alten** starten;
4. auf die **Gesundheitsprüfung** warten (`health_timeout_seconds`); ein beendeter oder „unhealthy“ Container bricht ab;
5. den **Gateway-Upstream umschalten** (nginx-Datei neu, `nginx -t`, Reload);
6. den **alten Slot stoppen und entfernen**, `sites.json` aktualisieren.

**Bei jedem Fehler** (Pull, Start, Gesundheit, Gateway) wird der neue Slot entfernt, die alte Version bleibt unverändert im Betrieb und der Grund erscheint im Job-Protokoll und am Eintrag (`update.error`, „Update fehlgeschlagen“ in der Liste). Es gibt keinen Zustand, in dem die Website halb umgestellt ist: das Umschalten des Gateways ist der letzte Schritt vor dem Abbau des alten Slots; eine Unterbrechung des Helfers (Neustart) wird beim Start repariert (`Recover`).

**Automatisch erzwungen:** Einmal täglich, im Fenster `update_window` (Standard `03:00-05:00`, Ortszeit), startet der Helfer für jede laufende Website den Job *Aktualisieren* (nur Pull und Rollen bei neuerem Image). Jede Website darf ihr **Fenster wählen** (mindestens 30 Minuten, auch über Mitternacht), aber **nicht abschalten**: ein leeres oder zu kurzes Fenster wird abgelehnt. Gestoppte Websites werden nicht aktualisiert. Der Updatestand je Website (letzte Prüfung, letztes Update, Ergebnis, Fehler, Image-IDs) steht in der Liste und im Reiter *Aktualisierung*; *Jetzt aktualisieren* prüft sofort (mit Option, die Container auch ohne neueres Image zu ersetzen).

## Oberfläche

Seite **Websites** (Desktop-App, nur sichtbar mit `capabilities.hosting`; im Mandanten-Portal für das Recht `hosting`):

* **Kopf der Seite:** Karten „Datenbankserver MariaDB / PostgreSQL“ (läuft/gestoppt, RAM von Grenze, Anzahl Datenbanken) und „Dateizugriff (SFTP)“ (Zustand, Port, Konten), wenn die Funktion eingeschaltet ist.
* **Liste „Meine Websites“** mit Status-LED, Domain, Laufzeit und Version, Balken für Speicher und CPU (Docker-Statistik, 15 s zwischengespeichert), Plattenbelegung, letzter Anfrage (aus dem Gateway-Zugriffsprotokoll), Updatestand und Schnellaktionen; Kacheln für Anzahl, reservierten Speicher und CPU (im Mandanten gegen dessen Grenzen) und das Update-Fenster. Ein Hinweis erscheint, wenn das Gateway keine Domains veröffentlichen kann.
* **Detail** (Seitenleiste mit Reitern): Übersicht, Domains und Zertifikat (mit Statuszeile, *Prüfen* und *Zertifikat besorgen*), Laufzeit und Umgebung (Variablen), Geplante Aufgaben (Cron und Läufe), Dateien (Pfade, Plattenbelegung, Link zum Dateimanager für den Sysadmin), **Datenbanken** (nur mit `databases = true`), **Dateizugriff** (nur mit `sftp = true`), Protokolle, Ressourcen (Live-Werte alle 5 s, Grenzen), Aktualisierung.
* **Assistent „Neue Website“**: Name und ID, Laufzeit mit Version und Vorlage, Domain, Erreichbarkeit und Größe.

## Programmierschnittstelle

Siehe [API-Referenz](../reference/api.md#websites-hosting): `GET`/`POST /api/hosting/sites`, `GET`/`PATCH`/`DELETE /api/hosting/sites/{id}`, `POST …/{start|stop|restart|update}`, `GET …/logs?tail=`, `GET …/stats`, `GET /api/hosting/runtimes`; Domain-Assistent `GET …/domains/{domain}/check` und `POST …/domains/{domain}/certificate`; Cron `GET …/cron` und `POST …/cron/{job}/run`; Datenbanken `GET|POST …/databases`, `DELETE …/databases/{name}`, `POST …/databases/{name}/{password|dump|reveal}`; SFTP `GET …/sftp`, `GET …/sftp/log`, `POST …/sftp/accounts`, `PUT|DELETE …/sftp/accounts/{account}`.

## Zustand und Sicherung

`sites.json` liegt in `<helper.state_dir>/hosting/` (0640, atomar geschrieben; eine unlesbare Datei wird nie überschrieben, die Funktion meldet dann „nicht verfügbar“). Zusammen mit den Ordnern `<id>/www|data` und den Konten ist eine Website vollständig beschrieben; `sites.json` (mit den Cron-Einträgen) gehört in die Sicherung der Helfer-Zustände, die Ordner in die Datensicherung. Die Compose-Dateien lassen sich daraus jederzeit neu erzeugen; das Lauf-Protokoll der Cron-Aufträge (`hosting/cron/`) ist verzichtbar.

**Schutz-Übersicht:** Die Seite *Schutz* (`/api/protection`) führt jede Website als Eintrag der Art *Website* mit ihrem Ordner (`<base>/<id>`, bei Mandanten `<tenants.base>/<mandant>/sites/<id>`, darin `www`, `data`, `logs`). Sie zeigt nur an, ob die Btrfs-Snapshots und die Kopia-Aufträge (Partner, Cloud) den Ordner abdecken: ein Auftrag, der den Ordner oder einen Ordner darüber liest, deckt voll ab; liest er nur `www` oder `data`, steht „teilweise“ da. Eine Website ohne jede Sicherung steht als *ungeschützt*. Es entsteht **keine** neue Sicherungsrichtlinie und kein Auftrag; wer eine Website sichern will, nimmt den Ordner in einen Kopia-Auftrag auf. SQLite-Dateien in `data` werden dabei wie jede Datei kopiert (kein Datenbank-Dump). Die Einträge erscheinen nur mit `[hosting] enabled = true`.

## Fehlersuche

| Beobachtung | Ursache und Abhilfe |
|---|---|
| Seite „nicht verfügbar“ (404) | `[hosting] enabled = true`, Docker vorhanden, Portal und Helfer neu gestartet |
| Website `failed`, Grund „… not healthy“ | Protokolle der Website ansehen (Reiter *Protokolle*); bei Python/Node dauert die erste Paketinstallation, `health_timeout_seconds` erhöhen |
| „no valid certificate covers the name“ | Im Reiter *Domains und Zertifikat* bei der Domain *Zertifikat besorgen* (Domain-Assistent); Platzhalter-Zertifikate gehen nur über die Seite *Zertifikate* |
| Assistent meldet `dns_mismatch` oder `port80_not_forwarded` | DNS-Eintrag auf die WAN-Adresse des Routers legen, Port 80 im Router auf das Gerät weiterleiten (Seite *Portfreigaben*), nach der TTL erneut prüfen |
| certbot-Fehler im Job-Protokoll | die letzten Zeilen stehen im Protokoll; erst *Nur testen*, nach drei Fehlversuchen je Stunde wartet das Portal |
| Cron-Lauf `error` oder `skipped` | Fehlertext im Lauf ansehen: Container nicht erreichbar, Website gestoppt oder der vorige Lauf läuft noch |
| „account … is a system account“ | der Eigentümer hat eine UID unter 1000; ein normales Konto verwenden |
| Update schlägt fehl, Website läuft weiter | Grund steht im Reiter *Aktualisierung*; die alte Version ist unverändert in Betrieb |
| Port-Konflikt | `port_min`/`port_max` anpassen |
| Datenbankserver „nicht gesund“ oder `…not healthy` beim Anlegen | `docker logs ws-db-mariadb` (bzw. `ws-db-postgres`); der erste Start legt die Systemtabellen an und braucht auf einem kleinen Gerät bis zu zwei Minuten, `health_timeout_seconds` erhöhen |
| „the password was already shown“ | das Passwort wird nur einmal angezeigt: *Neues Passwort setzen* |
| SFTP-Anmeldung scheitert | Reiter *Dateizugriff*, letzte Anmeldungen ansehen; Schlüssel ohne Optionen eintragen; `docker logs ws-sftp`; Port und Router-Freigabe prüfen |
| „databases are switched off“ / „SFTP is switched off“ | `[hosting] databases = true` bzw. `sftp = true`, Portal und Helfer neu starten |
