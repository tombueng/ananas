# Freigaben

![Freigaben](../bilder/de/dark/shares.webp)

Diese Seite zeigt die Samba-Freigaben des NAS – also die Ordner, die Windows, macOS und Linux im Netzwerk sehen –, wer gerade verbunden ist, und lässt dich Freigaben anlegen, ändern und entfernen.

## Verwaltung einrichten (einmalig)

Solange alle Freigaben in einer einzigen `smb.conf` stehen, kann das Portal sie nur anzeigen. **Verwaltung einrichten** teilt die Datei einmalig auf:

- `[global]` bleibt in `/etc/samba/smb.conf`, die am Ende `include = /etc/samba/freigaben.conf` bekommt,
- jede Freigabe kommt in eine eigene Datei unter `/etc/samba/freigaben.d/`,
- `freigaben.conf` enthält je Freigabe eine `include`-Zeile.

Vorher wird `smb.conf` gesichert (`/var/lib/nasportal/backup/…`). `testparm -s` muss vorher und nachher **exakt dieselbe** Konfiguration ergeben – sonst stellt das Portal den alten Zustand wieder her und ändert nichts. Für die Clients ändert sich nichts.

## Die Liste

Jede Freigabe steht in einer Zeile mit **Zustand** (Leuchte und Wort, zum Beispiel *bereit*, *1 verbunden*, *abgeschaltet*), **Zugriff** (wer hinein darf) und **Schutz** (Etiketten *Snapshots* und *Papierkorb*). Ein durchgestrichenes Auge kennzeichnet versteckte Freigaben. Über der Liste filterst du nach Namen oder wählst *Alle*, *Sichtbar*, *Versteckt*. Unter der Liste steht, wer gerade verbunden ist, ob verschlüsselt oder nur signiert.

Freigaben mit dem Etikett *von Hand* stehen nicht in der vom Portal verwalteten Einstellung und lassen sich hier nur ansehen.

## Freigabe anlegen

So legst du eine Freigabe an:

1. **Freigabe anlegen** drücken (oder `Strg` + `K` und *Freigabe anlegen*).
2. Namen eintragen. Erlaubt sind Buchstaben, Ziffern, Punkt, Strich und Unterstrich.
3. Unter *Schutz* **Vorherige Versionen** (stündliche Snapshots) und **Papierkorb** einschalten, unter *Sichtbarkeit* festlegen, ob sie in der Netzwerkumgebung erscheint.
4. Unter *Wer darf die Freigabe öffnen?* Personen oder Gruppen hinzufügen; leer heißt: alle angemeldeten Benutzer.
5. **Freigabe anlegen** drücken.

Was dabei im Hintergrund passiert:

**Freigabe anlegen** fragt nach Name, Beschreibung und den Eigenschaften unten. Das Portal legt `/volume1/<name>` als Btrfs-Subvolume an (eigene Snapshots möglich), setzt die Berechtigungen, schreibt die Konfigurationsdatei, prüft sie mit `testparm` und lädt Samba neu. Bestehende Verbindungen bleiben dabei erhalten.

## Freigabe bearbeiten

Ein Klick auf die Zeile oder **Bearbeiten** öffnet die Schublade rechts mit drei Reitern:

- **Einstellungen:** Beschreibung, sichtbar, nur lesen, Papierkorb, Vorherige Versionen und *Wer darf die Freigabe öffnen?* (`valid users`). Andere Einstellungen in der Datei bleiben unverändert.
- **Berechtigungen:** Dateirechte je Benutzer oder Gruppe – *Lesen/Schreiben*, *Lesen* oder *Kein Zugriff*. Sie gelten für den Freigabe-Ordner und werden an neue Dateien vererbt. *Auf alle vorhandenen Dateien und Ordner darunter anwenden* überträgt sie im Hintergrund auf den ganzen Inhalt (das dauert bei vielen Dateien einige Minuten; der Fortschritt erscheint live).
- **Entfernen:** nimmt die Freigabe aus Samba heraus – **die Daten bleiben**. Erst danach lassen sich die Daten mit **Daten endgültig löschen** entfernen; dazu musst du den Namen eintippen. Gelöscht werden nur Btrfs-Subvolumes direkt unter `/volume1`, die keine Freigabe mehr benutzt.

Jede Änderung wird vorher gesichert und mit `testparm` geprüft. Lehnt Samba die neue Konfiguration ab, bleibt die alte aktiv. Alle Aktionen stehen im [Änderungsprotokoll](protokolle.md).

!!! note "home und homes"
    Die Freigaben *home* und *homes* gehören zu den Benutzerkonten und lassen sich nicht entfernen. Den Inhalt von *home* (je Benutzer `/volume1/homes/<name>`) legt die Seite [Benutzer](benutzer.md) an.

!!! tip "Zwei Ebenen"
    *Wer darf die Freigabe öffnen?* entscheidet Samba beim Verbinden. Die *Berechtigungen* sind die Dateirechte darunter. Für die meisten Fälle reicht es, die Berechtigungen zu pflegen und *Wer darf …* leer zu lassen.

## Verbunden

Die Tabelle listet jede geöffnete Freigabe mit Benutzer, Rechner (IP-Adresse), Protokoll und seit wann die Verbindung besteht. Ein Benutzer, der mehrere Freigaben geöffnet hat, steht mehrfach da.

| Anzeige | Bedeutung |
|---|---|
| verschlüsselt | Die Daten laufen verschlüsselt durchs Netz (SMB3-Verschlüsselung). |
| signiert | Die Daten sind gegen Veränderung geschützt, aber lesbar. |
| unverschlüsselt | Weder verschlüsselt noch signiert – nur im eigenen Heimnetz vertretbar. |
| Protokoll | `SMB3_11` ist aktuell. `SMB2_…` deutet auf ein altes Gerät hin. |

Die Liste kommt von `smbstatus`. Läuft Samba nicht, steht dort *Verbindungen nicht abrufbar*.

## Kennzeichen

| Kennzeichen | Bedeutung |
|---|---|
| nur lesen | Die Freigabe ist grundsätzlich schreibgeschützt. Die Dateirechte im Ordner gelten zusätzlich. |
| versteckt (durchgestrichenes Auge) | Erscheint nicht in der Netzwerkumgebung. Erreichbar über `\\nas1\Name`. |
| Gastzugang | Ohne Anmeldung erreichbar. Im Heimnetz meist unerwünscht. |
| Papierkorb | Gelöschte Dateien landen im Ordner `#recycle` statt sofort zu verschwinden. |
| Snapshots | Windows zeigt ältere Stände aus der [Zeitreise](snapshots.md) unter *Eigenschaften → Vorherige Versionen*. |
| abgeschaltet | Die Freigabe ist eingetragen, aber deaktiviert. |

**Zugriff** nennt, wer die Freigabe öffnen darf: einzelne Benutzer, Gruppen oder *alle angemeldeten Benutzer*, wenn keine Einschränkung eingetragen ist.

Antwortet der Hilfsdienst des Portals nicht, lassen sich Freigaben nur ansehen; ein Hinweis oben sagt das.

## Time Machine und NFS einschalten

Beide Schalter stehen im Reiter **Einstellungen** der Freigabe und sind ab Werk aus. Solange sie aus sind, bleibt die Freigabe unverändert. Sie gelten nur für Freigaben, die das Portal verwaltet.

**Time Machine (für Macs):**

1. Die Freigabe öffnen, **Als Time-Machine-Ziel anbieten** einschalten.
2. Optional eine **Höchstgröße** eintragen (zum Beispiel `500 GB` oder `2 TB`), damit das Backup nicht den ganzen Platz belegt. Leer heißt unbegrenzt.
3. **Vorschau der Konfiguration** ansehen und speichern.
4. Am Mac in den Time-Machine-Einstellungen das Ziel wählen. Findet der Mac es nicht (dafür muss Avahi auf der NAS laufen), wähle *Mit Server verbinden* und `smb://nas1/<Freigabe>`.

**NFS (für Linux und andere Unix-Rechner):**

1. **Per NFS freigeben (nur NFSv4)** einschalten.
2. Unter **Erlaubte Netze** ein Netz je Zeile eintragen, zum Beispiel `192.168.1.0/24`. Kein `*`, keine Rechnernamen.
3. **Nur lesen** bleibt eingeschaltet, solange der Rechner nichts schreiben soll. Für Schreibzugriff schaltest du es aus und bestätigst ausdrücklich.
4. Speichern. Fehlt auf der NAS das Paket `nfs-kernel-server`, meldet das Portal das und schreibt nichts.

Das Portal prüft alles vor dem Speichern. Lehnt NFS oder Samba die neue Einstellung ab, kehrt die alte zurück.

## Wenn etwas nicht klappt

- **Der Mac findet das Time-Machine-Ziel nicht:** Bonjour (Avahi) läuft nicht auf der NAS. Verbinde von Hand mit `smb://…`.
- **Time Machine ist ausgegraut:** Das Dateisystem der Freigabe kennt keine erweiterten Attribute; sie müssen auf Btrfs oder ext4 liegen.
- **NFS lässt sich nicht speichern:** *Paket nicht installiert*, oder die Netzangabe ist ungültig (es muss ein Netz mit Netzmaske sein, etwa `192.168.1.0/24`).
- **Eine Freigabe lässt sich nur ansehen:** Sie steht *von Hand* in der Samba-Konfiguration und gehört nicht dem Portal.
