# PC-Sicherung

![PC-Sicherung](../bilder/de/dark/client-backup.webp)

Hier sicherst du Windows-, Mac- und Linux-PCs auf das NAS. Das ist die Sicherung der **Dateien** in den Benutzerordnern (Desktop, Dokumente, Bilder, Musik, Videos), nicht ein Abbild des ganzen Rechners. Sie ist nur für Administratoren sichtbar und standardmäßig **ausgeschaltet**: Ein Administrator muss sie in der Konfiguration einschalten (siehe Admin-Handbuch). Ohne das steht auf der Seite nur ein Hinweis.

## So funktioniert es

Auf dem NAS läuft auf Wunsch ein kleiner Sicherungsserver (Kopia). Jeder PC bekommt ein **eigenes Konto** mit einem eigenen Passwort und schickt seine Daten verschlüsselt dorthin, einmal am Tag. Die Daten bleiben als Versionen erhalten: 14 Tage täglich, 8 Wochen wöchentlich, 12 Monate monatlich (einstellbar).

Der Server nimmt nur Verbindungen aus dem Heimnetz und dem Tunnel an, nie aus dem Internet. Er läuft nur, wenn du ihn startest. Ein PC, der unterwegs ist, sichert deshalb erst wieder, wenn er im Heimnetz ist und der Server läuft.

## Einrichten in vier Schritten

1. **Repository anlegen** (einmalig, Knopf auf der Seite). Das Passwort dieses Repositorys liegt auf dem NAS; bewahre eine Kopie im Passwortmanager auf.
2. **Server starten.** Beim ersten Start entsteht das Zertifikat; die Seite zeigt dann seinen **Fingerabdruck**.
3. **Gerät hinzufügen:** Namen vergeben (zum Beispiel `laptop-anna`). Das **Passwort erscheint nur einmal.** Kopiere es in deinen Passwortmanager, bevor du das Fenster schließt.
4. **Einrichten:** Wähle das System, kopiere oder lade das Skript, führe es auf dem PC aus. Es installiert Kopia (wenn möglich), fragt nach dem Passwort, verbindet den PC mit dem Server und legt die tägliche Sicherung an (Windows: Aufgabenplanung, Mac: launchd, Linux: systemd-Timer, jeweils 12:30 und nachholend, wenn der PC aus war). Am Ende kannst du die erste Sicherung gleich starten.

Das Passwort steht nicht im Skript und nicht in einer Adresse. Kopia speichert es auf dem PC in seiner Konfiguration, damit die Sicherung ohne dich läuft.

## Die Liste der Geräte

| Spalte | Bedeutung |
|---|---|
| Letzter Snapshot | wann das Gerät zuletzt vollständig gesichert hat |
| Größe | Größe der neuesten Snapshots (vor Verschlüsselung und Kompression) |
| Zustand | *in Ordnung*, *veraltet* (länger als 3 Tage kein Snapshot), *noch kein Snapshot* (frisch angelegt) oder *gesperrt* |

Ein veraltetes Gerät erscheint oben als Hinweis, in der Chronik als Ereignis und bei Pulse als Warnung. Ein Notebook, das eine Woche im Urlaub war, ist danach wieder grün, sobald es sichert.

## Aktionen

- **Neues Passwort:** wenn das Passwort verloren ist. Auf dem PC das Skript noch einmal ausführen.
- **Sperren:** das Gerät kann sich nicht mehr verbinden (verloren, gestohlen). **Seine Snapshots bleiben.** *Entsperren* erzeugt ein neues Passwort.
- **Löschen:** entfernt das Konto und das Gerät aus der Liste. Du tippst zur Bestätigung den Namen ein. Mit dem Häkchen werden auch alle Snapshots dieses Geräts gelöscht, das lässt sich nicht rückgängig machen.
- **Aufbewahrung:** wie viele tägliche, wöchentliche und monatliche Versionen Kopia behält. Wirkt beim nächsten Snapshot jedes Geräts.

## Dateien zurückholen

Auf dem PC: `kopia snapshot list`, dann `kopia restore <Snapshot-Nummer> <Zielordner>`. Mit der Kopia-App (KopiaUI) geht es auch grafisch. Ein Administrator kann Dateien auch auf dem NAS zurückholen (Admin-Handbuch).

## Grenzen

- Kein Abbild des ganzen Computers, keine Sicherung von Datenbanken oder laufenden Programmen.
- Wird ein PC gestohlen, sperrst du ihn; mit seinem Passwort könnte sonst jemand **seine** Snapshots lesen. Andere Geräte bleiben unberührt.
- Die Sicherung ist so gut wie das Passwort des Repositorys, das du getrennt vom NAS aufbewahrst: ohne es sind die Snapshots nicht zu öffnen.
