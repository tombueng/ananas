# Virtuelle Maschinen

![Virtuelle Maschinen](../bilder/de/dark/vms.webp)

Hier siehst du die virtuellen Maschinen (VMs) des NAS, zum Beispiel Home Assistant. Sie laufen mit libvirt/KVM.

## Angezeigt wird

- **Zustand:** läuft, aus, fährt herunter, pausiert, abgestürzt.
- **vCPUs und RAM**, die der VM zugeteilt sind.
- **Startet mit dem NAS**, wenn die VM beim Hochfahren automatisch startet.

## Bedienen

- **Starten** schaltet eine ausgeschaltete VM ein.
- **Herunterfahren** schickt dem Gastsystem das Signal zum Herunterfahren, wie ein kurzer Druck auf den Einschaltknopf. Das Gastsystem beendet sich sauber. Reagiert es nicht (z. B. weil es hängt), schaltest du die VM in Cockpit hart aus.
- **Neu starten** startet das Gastsystem neu.
- **Bildschirm öffnen** zeigt den Bildschirm der VM direkt im Portal. Tastatur und Maus gehen dann an die VM. Oben stehen *Strg Alt Entf* und *Vollbild*. Der Bildschirm lädt erst beim Öffnen (etwa 200 kB) und läuft über eine verschlüsselte Verbindung zum Portal.
- **Serielle Konsole** zeigt die Textkonsole der VM (ttyS0). Zeilen tippst du unten ein, *Strg C* bricht ein Programm ab. Das Gastsystem braucht dafür eine Anmeldung auf ttyS0.
- **Cockpit** öffnet die VM dort: Einstellungen, Snapshots, Geräte.

Vor dem Herunterfahren und Neustarten fragt das Portal nach.

## Snapshots und Klone

*Snapshots…* unter einer VM legt Snapshots einer ausgeschalteten VM an, löscht sie und klont die VM. Wiederherstellen zeigt nur die Befehle. Optional macht das Portal vor *Herunterfahren* und *Neustart* automatisch einen Snapshot. Einzelheiten: [VM-Snapshots und Klone](../admin/vm-snapshots.md).

## Home-Assistant-VM anlegen

**Home-Assistant-VM anlegen** (oben auf der Seite) lädt das offizielle Home-Assistant-OS-Abbild von GitHub, legt daraus eine VM an und startet sie. Du wählst Name, Arbeitsspeicher, Prozessorkerne und die Netzwerkbrücke; die VM bekommt in diesem Netz eine eigene Adresse. Auf deinen Datenträgern ändert sich nur die neue Abbilddatei.

![Home-Assistant-VM anlegen](../bilder/de/dark/detail-vm-haos.webp)

Der Ablauf läuft als Auftrag mit Protokoll: herunterladen (die Prüfsumme wird verglichen, wenn GitHub eine nennt), entpacken, VM anlegen, starten. Schlägt ein Schritt fehl, räumt das Portal das Halbfertige weg. Nach dem Start braucht Home Assistant einige Minuten für die erste Einrichtung; danach erreichst du es auf Port 8123 der Adresse der VM. Die VM startet mit dem NAS.

Voraussetzungen: ein amd64-Gerät mit KVM (`/dev/kvm`), `libvirt`, `xz`, UEFI-Firmware (`ovmf`), eine Netzwerkbrücke (siehe Netzwerk) und etwa 8 GB freier Platz im Abbildordner (`vms.image_dir`). Was fehlt, nennt der Dialog.

## Andere VMs

Andere VMs legst du in **Cockpit** unter *Virtuelle Maschinen* an. Sie erscheinen danach automatisch hier.

## Wenn libvirt nicht erreichbar ist

```
systemctl status libvirtd
systemctl status nasportal-helper
```

## Eine VM sichern: Snapshot anlegen

Ein Snapshot hält den Zustand aller Platten einer VM fest. So legst du einen an:

1. Die VM **herunterfahren**. Das Portal macht Snapshots nur bei ausgeschalteten VMs.
2. Unter der VM **Snapshots…** öffnen.
3. Einen **Namen** (Buchstaben, Ziffern, `. _ + -`) und optional eine Beschreibung eintragen, **Snapshot anlegen**.

Die Liste zeigt auch automatische Snapshots (*automatisch*). **Löschen** entfernt einen Snapshot endgültig. *extern* gekennzeichnete Snapshots zeigt das Portal nur an. **Wiederherstellen…** führt nicht selbst aus, sondern zeigt die Befehle, die ein Administrator auf der NAS ausführt: Alles, was die VM seit dem Snapshot geschrieben hat, geht dabei verloren.

**Vor Ausschalten oder Neustart** kann das Portal selbst einen Snapshot anlegen (Vorgabe: aus). Dann fährt es die VM bei *Herunterfahren* und *Neu starten* zuerst herunter und legt einen Snapshot namens `auto-…` an; ein Neustart dauert entsprechend länger. Eingestellt wird auch, wie viele automatische Snapshots bleiben (1 bis 20).

## Eine VM klonen

1. VM herunterfahren, **Klonen…** wählen.
2. Einen **Namen des Klons** eintragen und **Klonen starten**.

Der Klon bekommt eigene Platten, eine eigene MAC-Adresse und eine eigene UUID und startet ausgeschaltet. Das Portal prüft vorher, ob genug Platz frei ist.

## Zugang über das Gateway

**Zugang…** stellt die Weboberfläche der VM hinter das [Gateway](gateway.md), mit Netzfilter und Fehlerseite, die den Zustand der VM zeigt.

## Wenn etwas nicht klappt

- **„Keine Snapshots unterstützt“:** Die VM hat eine Platte, die nicht im qcow2-Format ist, oder keine eigene Platte. Dann hilft ein Klon oder Cockpit.
- **Anlegen oder Klonen ist ausgegraut:** Die VM läuft noch. Zuerst herunterfahren.
- **„Zum Klonen braucht der Host virt-clone“:** Der Administrator installiert `virtinst`.
- **Zu wenig Platz zum Klonen:** Erst Platz schaffen, siehe [Speicher](speicher.md).
