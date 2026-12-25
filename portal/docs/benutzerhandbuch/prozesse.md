# Task-Manager

![Task-Manager](../bilder/de/dark/processes.webp)

Der Task-Manager zeigt, was gerade auf der NAS läuft und was es verbraucht: oben die **Leistung** des ganzen Geräts, darunter alle Programme mit verständlichem Namen, einem Satz Beschreibung und einer Live-Kurve. Hängt ein Programm, kannst du es hier beenden, einen Dienst neu starten oder seine Priorität senken.

Alle Kurven zeigen nur die **letzten zwei Minuten** und leben im Speicher des Browsers. Nichts wird aufgezeichnet oder gespeichert; wer den Verlauf über Tage sehen will, findet ihn unter [Leistungsverlauf](verlauf.md). Solange das Fenster nicht offen und sichtbar ist, fragt es die NAS auch nicht ab.

## Leistung

Vier Kacheln wie in der Leistungsansicht von Windows. Ein Klick wählt eine aus, darunter erscheinen ihr großer Verlauf und die Einzelheiten. Mit dem Pfeil bei **Leistung** klappst du den ganzen Bereich zu; dann bleibt eine Zeile mit den beiden wichtigsten Werten.

| Kachel | Was du siehst |
|---|---|
| **Prozessor** | Auslastung aller Kerne, Verlauf je Kern, Takt (wenn lesbar), Last der letzten 1, 5 und 15 Minuten, Laufzeit seit dem Start, Temperaturen, Zahl der Prozesse, Threads, laufenden Container und virtuellen Maschinen |
| **Arbeitsspeicher** | Ein Balken aus *Belegt*, *Zwischengespeichert* (Cache), *Puffer* und *Frei*, dazu *Verfügbar für Programme*, gemeinsamer Speicher, Swap belegt und frei und die sechs größten Verbraucher (ein Klick öffnet sie) |
| **Datenträger** | je Platte Lesen und Schreiben pro Sekunde als Verlauf und wie viel Prozent der Zeit die Platte beschäftigt ist |
| **Netzwerk** | je Anschluss und je WireGuard-Tunnel Empfangen und Senden, bei Anschlüssen mit der echten Verbindungsgeschwindigkeit. Die virtuellen Schnittstellen der Container und VMs bleiben ausgeblendet |

Mit der Maus über einen großen Verlauf fahren (oder die Pfeiltasten, wenn er den Fokus hat) liest die Werte des Moments ab; die Zeile über dem Diagramm nennt sie auch für Screenreader.

Oben rechts stellst du ein, wie oft aktualisiert wird: alle 1, 2, 5 oder 10 Sekunden, oder **Anhalten**, damit sich nichts bewegt, während du liest. Die NAS liest ihre Prozesstabelle höchstens alle 2 Sekunden; die Einstellung *alle 1 s* wiederholt also nur die letzte Messung. Ist der Browser-Tab im Hintergrund, pausiert die Anzeige von selbst.

## Die Liste: Namen, Beschreibungen, Gruppen

Statt `qemu-system-x86_64` steht dort **VM „homeassistant“** mit dem Satz *Home Assistant OS: die Hausautomation läuft als eigene virtuelle Maschine*. Den Namen und die Beschreibung holt die NAS in dieser Reihenfolge:

1. eine **eigene Tabelle** der bekannten Programme dieser NAS (Samba, nginx, Docker, libvirt, Kopia, WireGuard, die Dienste des Portals, Datenbanken in Containern, Immich, Paperless …); bei virtuellen Maschinen steht der libvirt-Name der VM dabei,
2. die **Beschreibung des systemd-Dienstes**,
3. bei **Containern** Name, Image und Compose-Projekt aus den Docker-Angaben,
4. bei **Kernel-Threads** eine Erklärung nach Namensmuster (`kworker`, `ksoftirqd`, `jbd2`, `btrfs-…`),
5. die **Beschreibung des Debian-Pakets** des Programms,
6. zuletzt der Programmname.

Unter **Details** steht, woher beides stammt (*Bekanntes Programm*, *Beschreibung des Dienstes*, …). Der Rohname steht klein hinter dem Namen, die Befehlszeile in den Details.

### Drei Ansichten

| Ansicht | Zeigt |
|---|---|
| **Gruppen** | Einen Baum: *Anwendungen* (Compose-Projekte wie Paperless oder Immich, virtuelle Maschinen), *Systemdienste*, *Benutzerprogramme* (nach Benutzer) und *Kernel*. Jede Gruppe lässt sich auf- und zuklappen und zeigt Summen für CPU, Speicher, Lesen und Schreiben, die Zahl der Prozesse und eine eigene Kurve. Die Gruppen beginnen zugeklappt; **Alle öffnen** und **Alle schließen** helfen. |
| **Liste** | Alle Prozesse flach, nach der gewählten Spalte sortiert |
| **Prozessbaum** | Eltern und Kinder: Wer hat wen gestartet |

### Suchen, filtern, sortieren

- Das **Suchfeld** durchsucht Name, Beschreibung, Befehlszeile, Benutzer, Dienst, Container und Prozessnummer. In der Gruppenansicht klappt es dabei alles auf, was passt.
- **Filter**: *nur aktive* (brauchen Prozessor oder Platte), *nur meine*, *Kernel-Threads zeigen* (in der Gruppenansicht steht *Kernel* immer als zugeklappte Gruppe da) und die Gruppe (Anwendungen, Systemdienste, Benutzerprogramme, Kernel).
- Ein Klick auf eine **Spaltenüberschrift** sortiert, ein zweiter dreht um.
- **Spalten** wählt aus: Verlauf (letzte 2 Minuten), CPU, Speicher, Speicher in Prozent, Threads, Lesen/s, Schreiben/s, offene Dateien, Start, Benutzer, PID, Zustand. Bei schmalem Fenster blendet die Liste die weniger wichtigen Spalten von selbst aus.
- Ansicht, Spalten, Sortierung, Filter, Aktualisierung und die geöffneten Gruppen merkt sich der Browser.

**CPU** ist der Anteil am ganzen Gerät: 100 % heißt, alle Kerne sind voll ausgelastet. Auf einer NAS mit zwei Kernen zeigt ein Programm, das einen Kern ganz belegt, deshalb 50 %. **Lesen** und **Schreiben** zählen, was wirklich von der Platte kommt oder dorthin geht; **Offene Dateien** und die Plattenwerte liest ein Hilfsprogramm mit Administratorrechten, ohne es fehlen sie.

## Details zu einem Prozess oder einer Gruppe

Ein Klick auf eine Zeile öffnet rechts die Details (auf dem Handy und in schmalen Fenstern ersetzen sie die Liste, **Zurück zur Liste** führt zurück):

- Name, Beschreibung, Zustand und die Aktionen,
- große Live-Graphen für CPU, Speicher, Lesen und Schreiben, Threads,
- Befehlszeile (mit Kopieren), Programmdatei, Arbeitsordner, Benutzer, Start und Laufzeit, Priorität, Dienst, Container (Image, Compose-Dienst) oder VM, Kontrollgruppe, Speicherdetails,
- Eltern und Kinder; ein Klick springt zum jeweiligen Prozess,
- Netzwerkverbindungen und offene Dateien (nur für Administratoren).

Bei einer Gruppe stehen statt dessen die Summen und die Liste ihrer Prozesse.

## Aktionen

Alle Aktionen sind Sache von Administratoren, fragen vorher nach und stehen mit deinem Namen im Änderungsprotokoll (siehe [Protokolle](protokolle.md)). Die NAS führt sie über ihren Hilfsdienst mit festen Argumenten aus, nie über eine Shell.

| Aktion | Was passiert |
|---|---|
| **Beenden** | Das Programm wird gebeten, sich zu beenden (SIGTERM). Es kann noch speichern und aufräumen. |
| **Sofort beenden** | Das Programm wird sofort angehalten (SIGKILL) und kann nichts mehr speichern. Nur nehmen, wenn *Beenden* nicht geholfen hat. |
| **Dienst neu starten / stoppen** | Für den systemd-Dienst, zu dem der Prozess gehört (oder der Gruppe). Kritische Dienste (SSH, Samba, nginx, Docker, libvirt, das Portal …) verlangen zusätzlich, dass du den Namen des Dienstes eintippst. |
| **Container neu starten** | Startet den Docker-Container (oder alle der Gruppe) neu. |
| **Priorität** | Ändert den nice-Wert von −5 (hoch) bis +19 (niedrig). Ein niedrigerer Wert lässt anderen Programmen mehr Rechenzeit, nützlich bei einem Kopiervorgang, der die NAS ausbremst. |
| **VM verwalten** | Virtuelle Maschinen startest und beendest du auf der Seite [Virtuelle Maschinen](vms.md). Der Task-Manager beendet ihren Prozess nicht. |

- Ungesicherte Daten des Programms können beim Beenden verloren gehen. Gehört der Prozess zu einem Dienst, startet systemd ihn eventuell gleich wieder.
- Die NAS prüft vor jeder Aktion, ob unter der Nummer noch dasselbe Programm läuft. Ist es inzwischen beendet und die Nummer neu vergeben, passiert nichts.

### Geschützte Prozesse und Dienste

Bei manchen fehlen die Knöpfe, und die NAS lehnt die Aktion auch selbst ab. Ohne sie läuft das System nicht oder du sperrst dich aus dem Portal aus:

- Prozess 1 (`systemd`) und die Kernel-Threads
- das Journal (`systemd-journald`), `systemd-udevd`, `systemd-logind` und alle anderen Dienste, die mit `systemd-` beginnen
- der Systembus (`dbus-daemon`, `dbus-broker`) und `polkit`
- das Portal selbst (`nasportal`) als Prozess und der Helfer des Portals (`nasportal-helper`) auch als Dienst

Den *Dienst* `nasportal` kannst du nach der zusätzlichen Bestätigung neu starten; die Seite lädt dann kurz nicht. Auf der Konsole geht dasselbe mit `sudo systemctl restart nasportal`.

## Wenn etwas nicht klappt

- **Knöpfe fehlen oder sind grau:** Du bist kein Administrator, oder der Prozess ist geschützt (siehe oben).
- **„Beenden“ hilft nicht:** Das Programm reagiert nicht. Nach einer Weile *Sofort beenden* wählen; ungespeicherte Daten gehen dabei verloren.
- **Der Prozess ist gleich wieder da:** Ein Dienst startet ihn neu. Stoppe den Dienst, nicht den Prozess.
- **Die Aktion wird abgelehnt:** Die Prozessnummer gehört inzwischen einem anderen Programm. Lade die Liste neu.
