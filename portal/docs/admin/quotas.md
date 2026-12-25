# Quoten je Freigabe (Btrfs-Qgroups)

Das Portal kann für Freigaben, die ein **eigenes Btrfs-Subvolume** sind, ein Größenlimit setzen und bei einer Schwelle (Standard 90 %) warnen. Die Anzeige steht auf der Seite *Speicher* unter den Dateisystemen („Quoten je Freigabe“). Es ist nichts voreingestellt: ohne Klick eines Administrators bleiben Quoten aus und nichts wird geändert.

## Was geht und was nicht

| Fall | Verhalten |
|---|---|
| Freigabe liegt auf **Btrfs** und ist ein **Subvolume** (z. B. DS218+) | Belegung, Limit, Anteil; Limit setzen, ändern, entfernen |
| Freigabe liegt auf Btrfs, ist aber ein gewöhnlicher Ordner | Hinweis „Freigabe ist kein Subvolume“, kein Limit. **Das Portal wandelt nie einen Ordner in ein Subvolume um** (das wäre ein Kopieren der Daten) |
| Freigabe liegt auf ext4/LVM (DS213j) | Hinweis „Nicht auf Btrfs“: Quoten gibt es nur auf Btrfs |
| Freigabe mit `%U`/`%u` im Pfad, `[homes]` | wird nicht aufgeführt (kein einzelner Ordner) |

### Quoten je Benutzer: bewusst nicht

Qgroups zählen **je Subvolume**, nicht je Dateibesitzer. Eine Quote „Benutzer X darf 50 GB belegen“ über alle Freigaben gibt es mit Btrfs nicht; das geht nur mit klassischen Benutzerquoten (ext4/XFS) oder durch ein eigenes Subvolume je Benutzer. Das Portal bietet deshalb nur an:

* **Home-Ordner als Subvolume**: liegt `<accounts.home_base>/<benutzer>` in einem eigenen Subvolume, steht der Ordner als „Home-Ordner“ in der Liste und bekommt ein Limit wie eine Freigabe.
* Sind die Home-Ordner gewöhnliche Ordner (Normalfall), zeigt die Seite einen Hinweis mit der Zahl der Home-Ordner und listet sie nicht auf. Umbau von Hand, falls gewünscht (Konto zuerst sperren, Daten sichern):

  ```
  mv /volume1/homes/anna /volume1/homes/anna.alt
  btrfs subvolume create /volume1/homes/anna
  cp -a --reflink=always /volume1/homes/anna.alt/. /volume1/homes/anna/
  ```

  Rechte und ACLs danach prüfen (`getfacl -R`). Das Portal macht diesen Schritt nicht selbst.

## Quoten einschalten

Auf einem Btrfs-Dateisystem ohne Quoten zeigt die Seite einen Kasten mit **Quoten einschalten …**. Vor dem Einschalten fragt das Portal ausdrücklich nach und erklärt:

* Btrfs zählt ab dann die Belegung je Subvolume und liest dafür das ganze Dateisystem neu ein (`btrfs quota rescan`). Das erzeugt je nach Größe Minuten bis Stunden Last auf den Platten; bis der Rescan fertig ist, sind die Zahlen unvollständig (die Seite zeigt „Rescan läuft“).
* Danach kosten Schreibvorgänge und vor allem das Löschen vieler Snapshots etwas mehr I/O.
* Zurück geht es nur von Hand: `btrfs quota disable /volume1`. Das Portal schaltet Quoten nicht wieder aus.

Der Helfer akzeptiert nur Einhängepunkte von Btrfs-Dateisystemen, auf denen Freigaben oder Home-Ordner liegen, und nur mit `confirm: true`.

## Limit setzen und entfernen

*Limit setzen …* öffnet ein Fenster:

* **Limit**: Zahl mit `GB` oder `TB` (`500 GB`, `1,5 TB`; ohne Einheit GB). Die Stufen sind wie bei Btrfs 1024-basiert (1 GB = 1 GiB). Erlaubt sind 1 GB bis 1 PB.
* **Warnen ab (%)**: 1 bis 99, leer = Standard aus `[quotas] warn_percent`. Die Schwelle je Freigabe liegt im Helfer unter `<helper.state_dir>/quotas.json`.

Das Limit gilt für die **referenzierte** Größe des Subvolumes (`btrfs qgroup limit <Größe> <Pfad>`, also einschließlich Daten, die mit Snapshots geteilt werden). Ist es erreicht, schlagen Schreibvorgänge mit „Disk quota exceeded“ fehl; Samba meldet das als „Platte voll“. Liegt das neue Limit unter der aktuellen Belegung, warnt das Fenster, weil der Ordner dann sofort voll ist. *Limit entfernen* führt `btrfs qgroup limit none` aus; die Belegung wird weiter gezählt.

Alle Änderungen gehen als Operationen `quota.enable`, `quota.limit`, `quota.unlimit` durch den Helfer und stehen im Änderungsprotokoll.

## Zustände

| Zustand | Bedeutung |
|---|---|
| `ok` | Limit gesetzt, unter der Schwelle |
| `warn` | Belegung ≥ Schwelle (Standard 90 %) |
| `full` | Belegung ≥ 100 % des Limits |
| `nolimit` | Quoten an, kein Limit: nur gezählt |
| `unavailable` | siehe `reason`: `not_btrfs`, `not_subvolume`, `quota_disabled`, `no_data` |

## Statusdatei für Pulse: `/run/ananas/quotas.json`

Der Web-Dienst fragt den Helfer alle `[quotas] interval_seconds` (Standard 300) und schreibt das Ergebnis atomar (Rechte 0644). Er liest dabei nur (`quota.status`) und ändert nichts. Das Verzeichnis `/run/ananas` ist dasselbe wie bei der [USV](ups.md) (`nasportal-ups.tmpfiles`, `ReadWritePaths=-/run/ananas`). `status_file = ""` schaltet das Schreiben ab. nasmelder liest die Datei **nicht**; es gibt keine Pulse-Prüfung dafür.

```json
{
  "version": 1,
  "updated": 1764660000,
  "warn_default": 90,
  "enabled": true,
  "warnings": 1,
  "full": 0,
  "targets": [
    {"id": "share:photo", "name": "photo", "kind": "share",
     "used": 799985000000, "limit": 858993459200, "percent": 93.1,
     "warn_percent": 90, "state": "warn"}
  ]
}
```

| Feld | Bedeutung |
|---|---|
| `version` | Format, derzeit 1 |
| `updated` | Unix-Zeit der Messung |
| `warn_default` | Standardschwelle in Prozent |
| `enabled` | Quoten sind auf mindestens einem Dateisystem an |
| `warnings` | Ziele mit Zustand `warn` oder `full` |
| `full` | Ziele mit Zustand `full` |
| `targets[]` | nur Ziele **mit Limit**: `id` (`share:<Name>` oder `home:<Benutzer>`), `name`, `kind` (`share`/`home`), `used` und `limit` in Bytes, `percent` (eine Nachkommastelle), `warn_percent`, `state` (`ok`/`warn`/`full`) |

Ein Pulse-Check kann auf `warnings > 0` warnen und die Ziele mit `state != ok` nennen. Veraltet die Datei (`updated` älter als etwa drei Intervalle), läuft der Web-Dienst nicht oder der Helfer antwortet nicht.

## Technik und Grenzen

* Aufrufe des Helfers (`internal/quotas`): `btrfs quota status`, `btrfs quota rescan -s`, `btrfs qgroup show -re --raw`, `btrfs inspect-internal rootid`, nur beim Ändern `btrfs quota enable` und `btrfs qgroup limit`. Es gibt keinen Aufruf von `qgroup create/assign/destroy` und keinen für `quota disable`.
* Ziele werden vom Helfer aus `smb.conf` und `accounts.home_base` selbst bestimmt und über `share:<Name>` oder `home:<Benutzer>` angesprochen; ein Pfad vom Browser wird nie angenommen. Ein Home-Ordner muss nach Auflösen von Symlinks unter `accounts.home_base` liegen.
* Ein Subvolume innerhalb einer Freigabe (z. B. `photo/2026`) wird nicht einzeln verwaltet; nur das Wurzel-Subvolume der Freigabe.
* Snapshots (btrbk) zählen zum referenzierten Platz geteilter Daten; ein Limit schützt nicht vor dem Platz, den Snapshots festhalten. Die Rechnung steht in `btrfs qgroup show`.
* Auf der DS213j (ext4/LVM) ist der Abschnitt nur ein Hinweis.

## Siehe auch

* API: `GET /api/quotas`, `POST /api/quotas/enable`, `/disable` (the undo: drops all limits of the file system), `/limit`, `/unlimit` ([API-Referenz](../reference/api.md)).
* Konfiguration: `[quotas]` ([Konfiguration](../reference/config.md)).
