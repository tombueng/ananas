# Time Machine und NFS je Freigabe

Zwei Schalter im Freigaben-Editor (Seite Freigaben, Reiter Einstellungen). Beide sind standardmäßig aus. Solange sie aus sind, bleibt der Abschnitt einer Freigabe in `/etc/samba/freigaben.d/` unverändert (die Tests prüfen das: Speichern ohne Schalter ändert nichts, es entsteht keine Exportdatei und `exportfs` wird nicht aufgerufen).

Beide Schalter gelten nur für Freigaben, die das Portal verwaltet (`freigaben.d`).

## Time Machine (SMB)

Schalter „Als Time-Machine-Ziel anbieten“. Das Portal schreibt in den Abschnitt der Freigabe:

```ini
   vfs objects = catia fruit streams_xattr
   fruit:time_machine = yes
   fruit:time_machine_max_size = 2T
```

- `vfs objects`: `catia fruit streams_xattr` stehen vorn, bereits gesetzte Module (`shadow_copy2`, `recycle`, …) bleiben erhalten und werden nicht doppelt eingetragen. Ein Modul wird nie entfernt, auch nicht beim Ausschalten; es fallen nur die Parameter `fruit:time_machine` und `fruit:time_machine_max_size` weg.
- `fruit:time_machine_max_size`: optional, im Editor als Zahl mit GB oder TB. Gespeichert wird `500G` oder `2T`; erlaubt sind 1 bis 9999999 und die Einheit `G` oder `T`. Leer heißt unbegrenzt.
- Voraussetzung: das Dateisystem der Freigabe kennt erweiterte Attribute (xattr), also Btrfs oder ext4. Auf `/volume1` (Btrfs) ist das erfüllt.
- Der Mac findet das Ziel per Bonjour. Dafür muss Avahi auf dem NAS laufen (`avahi-daemon`, Dienst `_smb._tcp`, optional `_adisk._tcp` mit `dk0=adVF=0x82` für die Anzeige in den Time-Machine-Einstellungen). Das Portal installiert Avahi nicht und zeigt nur den Hinweis. Ohne Avahi wählt man das Ziel in Time Machine von Hand über `smb://<nas>/<Freigabe>`.

## NFS-Export

Schalter „Per NFS freigeben (nur NFSv4)“. Das Portal schreibt `/etc/exports.d/ananas-<Freigabe>.exports` und führt `exportfs -ra` aus:

```text
# Managed by nasportal (share fotos) - do not edit by hand.
/volume1/fotos 192.168.1.0/24(rw,sync,no_subtree_check,root_squash)
```

- Clients: eine Liste von CIDR-Netzen, Pflicht. Kein `*`, keine Rechnernamen, keine Optionen, kein `/0`. Höchstens 32 Netze; IPv6 wird in eckige Klammern gesetzt. Das Netz wird auf die Netzadresse gekürzt (`192.168.1.7/24` wird `192.168.1.0/24`).
- Wählbar ist nur `ro` oder `rw`. `sync`, `no_subtree_check` und `root_squash` sind fest. Optional „Alle Benutzer auf ein Konto abbilden“: statt `root_squash` steht `all_squash` (mit `anonuid=`/`anongid=`, wenn UID/GID angegeben sind). Ein Client kann sich dann nicht mehr als anderer Benutzer ausgeben; alle Zugriffe laufen als dieses Konto.
- Der Ordner muss der feste Pfad der Freigabe sein, innerhalb von `samba.volume`, ein echter Ordner (kein Symlink) und nur aus Buchstaben, Ziffern und `_ . - /` bestehen.
- Das Paket `nfs-kernel-server` muss installiert sein (`apt install nfs-kernel-server`, das Portal installiert es nicht). Fehlt es, meldet das Portal „Paket nicht installiert“ und schreibt nichts. Ausschalten funktioniert auch ohne das Paket (die Datei wird entfernt).
- „Nur NFSv4“ ist eine Einstellung des NFS-Servers und keine Zeile in der Exportdatei. Sie gehört nach `/etc/nfs.conf`:

  ```ini
  [nfsd]
  vers2=n
  vers3=n
  vers4=y
  ```

  Das Portal ändert diese Datei nicht. Mit NFSv4 genügt der TCP-Port 2049 in der Firewall.
- Wird eine Freigabe aus dem Portal entfernt, verschwindet auch ihre Exportdatei.

## Vorschau und Rückfall

Die Schaltfläche „Vorschau der Konfiguration“ zeigt den Freigabe-Abschnitt und die Exportdatei, so wie sie gespeichert würden (`POST /api/shares/<name>/preview`). Es wird nichts geschrieben.

Beim Speichern gilt:

1. Alle Eingaben werden geprüft (Größe, CIDR, Pfad).
2. Der NFS-Teil wird zuerst geschrieben und mit `exportfs -ra` geladen. Lehnt `exportfs` ab, kommt die alte Exportdatei zurück.
3. Danach der Samba-Abschnitt: Sicherung, schreiben, `testparm -s`, `smbcontrol all reload-config`. Lehnt Samba die Konfiguration ab, kommt der alte Abschnitt zurück und auch der Export wird auf den alten Stand gesetzt.

Die Sicherungen liegen wie bei allen Freigabe-Änderungen unter `admin.backup_dir`.

## Konfiguration

| Schlüssel | Vorgabe | Bedeutung |
|---|---|---|
| `samba.exports_dir` | `/etc/exports.d` | Ordner der Exportdateien; `""` schaltet den NFS-Schalter ab |

Siehe auch [Betrieb: Freigaben](index.md) und [Konfiguration](../reference/config.md).
