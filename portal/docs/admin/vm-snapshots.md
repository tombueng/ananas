# VM-Snapshots und Klone

Auf der Seite **Virtuelle Maschinen** hat jede VM den Knopf *Snapshots…*. Dort legt das Portal **interne qcow2-Snapshots** einer ausgeschalteten VM an, löscht sie, klont die VM und kann vor dem Ausschalten oder Neustart durchs Portal automatisch einen Snapshot machen. **Wiederherstellen macht das Portal nie selbst:** es zeigt die genauen Befehle mit einer Warnung.

## Entscheidung: intern statt extern

| | intern (`virsh snapshot-create-as <vm>`) | extern (`--disk-only --atomic`) |
|---|---|---|
| Zurücksetzen | `virsh snapshot-revert` | gibt es in libvirt nicht |
| Löschen | `virsh snapshot-delete`, libvirt erledigt es | Overlay-Kette muss von Hand zurückgeführt werden (`blockcommit --active --pivot`, nur der jüngste, sonst `qemu-img`) |
| VM läuft | nur mit Speicherabbild: Gast steht, während der RAM geschrieben wird; mit UEFI/pflash unzuverlässig | geht, aber Absturz-konsistent |
| Risiko für Home Assistant | Pause | Kette bleibt liegen, Löschen kann schiefgehen |

Gewählt ist deshalb die **sichere Variante: interner Snapshot bei ausgeschalteter VM.** Das ist absturzfrei (der Gast schreibt nichts), libvirt kann ihn zurücksetzen und löschen, und das Portal muss keine Overlay-Ketten verwalten. Folgen:

- Anlegen und Löschen gehen nur bei **ausgeschalteter** VM (`shut off`). Bei laufender VM sind die Knöpfe gesperrt, die API antwortet 409.
- **Alle Platten müssen qcow2 sein.** Hat eine VM eine raw-Platte, steht dort der Hinweis „nicht unterstützt“ (`reason: not_qcow2`); das ist kein Fehler, und es wird nie ein Snapshot versucht. Eine Platte als raw läuft schneller, kennt aber keine Snapshots; wer beides will, wandelt sie mit `qemu-img convert -O qcow2` um (VM aus, vorher kopieren).
- Höchstens 32 Snapshots je VM (lange Ketten bremsen).
- **Bereits vorhandene externe Snapshots** (etwa aus Cockpit) werden angezeigt (Marke *extern*), aber nicht entfernt: die Antwort nennt die Handschritte (`virsh blockcommit … --active --pivot`, dann `virsh snapshot-delete … --metadata`).
- Bei UEFI-VMs hängt es von der libvirt-Version ab, ob der NVRAM mit gesichert wird. Meldet libvirt einen Fehler, erscheint er unverändert im Portal.

## Wiederherstellen (von Hand)

Der Dialog *Wiederherstellen…* zeigt für den gewählten Snapshot:

```bash
virsh shutdown homeassistant
virsh domstate homeassistant      # warten auf: shut off
virsh snapshot-revert homeassistant vor-haos-17
virsh start homeassistant
```

Alles, was die VM seit dem Snapshot auf ihre Platten geschrieben hat, geht verloren. Vorher einen neuen Snapshot anlegen, wenn der jetzige Stand vielleicht zurückgebraucht wird. Es gibt bewusst keine Portal-Schnittstelle dafür.

## Automatik vor Ausschalten und Neustart

Schalter je VM (Standard **aus**) plus *Automatische Snapshots behalten* (1 bis 20, Standard 3), gespeichert im Helfer unter `<helper.state_dir>/vm-snapshots.json`. Er gilt nur für **Aktionen des Portals** (*Herunterfahren*, *Neustart* auf der VM-Seite), nicht für Befehle auf dem Host oder Updates innerhalb der VM.

Ist er an, tut das Portal bei *Herunterfahren* und *Neustart*:

1. Es bittet den Gast per ACPI um das Herunterfahren (`virsh shutdown`, nie `destroy`).
2. Der Helfer wartet bis zu drei Minuten, bis die VM `shut off` ist.
3. Er legt `auto-YYYYMMDD-HHMMSS` an (Beschreibung „before shutdown/reboot from the portal“).
4. Er löscht ältere `auto-…`-Snapshots über die Aufbewahrung hinaus; eigene Snapshots (ohne Präfix `auto-`) bleiben unberührt.
5. Bei *Neustart* startet er die VM danach wieder (`virsh start`), auch wenn der Snapshot misslang.

Hört der Gast nicht rechtzeitig auf, passiert nichts weiter: kein Snapshot, kein Start, kein Erzwingen. Bei nicht unterstützten Platten wird die Aktion wie sonst ausgeführt (`virsh shutdown`/`reboot`) und das Fehlen des Snapshots in der Chronik vermerkt. Ein Neustart über das Portal dauert mit dem Schalter so lange wie ein volles Herunterfahren und Starten. Startet der Helfer währenddessen neu, bleibt der Snapshot aus.

## Klonen

*Klonen…* kopiert eine **ausgeschaltete** VM mit `virt-clone --original <vm> --name <neu> --auto-clone` (Paket `virtinst`; fehlt es, ist der Knopf mit Hinweis gesperrt). Das Portal prüft vorher: Namen (`[A-Za-z0-9][A-Za-z0-9_.+-]{0,63}`, nicht der alte, nicht vergeben), Zustand, alle Platten sind Dateien und im selben Verzeichnis **mindestens Größe der Kopie plus 1 GiB frei**. Das Kopieren läuft als Job (Live-Protokoll im Portal). Der Klon bekommt neue UUID und MAC-Adresse und startet ausgeschaltet. Beim Klon der HA-VM nie beide gleichzeitig am selben Netz laufen lassen, ohne Adressen und Integrationen angepasst zu haben.

## Schnittstellen, Audit und Chronik

* API: siehe [API-Referenz](../reference/api.md) (`/api/vms/{name}/snapshots`, `…/snapshot-settings`, `…/clone`). Lesen für jede Sitzung, Ändern nur für Administratoren.
* Helfer-Operationen: `vm.snapshots` (lesend), `vm.snapshot_create`, `vm.snapshot_delete`, `vm.snapshot_settings`, `vm.clone`. Es gibt keine für Zurücksetzen.
* Änderungsprotokoll (`audit.log`): jede Anfrage mit Benutzer und IP; die Automatik des Portals als `vm.snapshot_auto` (Benutzer „portal (automatic)“).
* Chronik: Ereignisse `vm.snapshot.create`, `vm.snapshot.delete`, `vm.snapshot.skipped` und `vm.clone` mit `data` = `{vm, snapshot, result, detail, auto}` über `POST /v1/events` (nur wenn `[chronik] socket` gesetzt ist; ohne den Dienst geschieht nichts weiter). Anzeige in der Chronik unter *Ereignisse* (`kind`-Präfix `vm.`).
* Konfiguration: keine neuen Schlüssel; `vms.uri`, `helper.state_dir`, `chronik.socket` und `admin.audit_log` werden mitbenutzt.

## Tests

Alle `virsh`-Aufrufe sind in den Tests durch einen Fake-Runner ersetzt (`internal/vms/snapshots_test.go`, `internal/priv/vmsnap_test.go`); `nasportal --mock` zeigt Demodaten (Home Assistant mit Snapshots, `debian-test` mit raw-Platte).
