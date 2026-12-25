# Benutzer

![Benutzer](../bilder/de/dark/users.webp)

Hier verwaltest du die Konten des NAS: wer auf Freigaben zugreifen, sich per SSH anmelden oder das Portal bedienen darf. Jedes Konto ist ein Linux-Konto mit einem Samba-Konto für die Freigaben; das Portal hält beide Passwörter gleich.

## Benutzer anlegen

**Benutzer anlegen** öffnet ein Formular am rechten Rand:

| Feld | Hinweis |
|---|---|
| Benutzername | Kleinbuchstaben, Ziffern, `_` und `-`, beginnt mit einem Buchstaben. Reservierte Namen (root, admin, nobody …) sind gesperrt. |
| Vollständiger Name | optional, ohne Doppelpunkt und Komma |
| Passwort | mindestens 10 Zeichen; gilt für Freigaben und – mit SSH – für die Konsole |
| Gruppen | z. B. *administrators* (darf das Portal verwalten), *docker*, *libvirt* oder eigene Gruppen |
| SSH-Anmeldung erlaubt | nur für Konten, die die Konsole brauchen |

Das Portal vergibt die nächste freie UID ab 1033, Hauptgruppe ist *users*. Es legt den Home-Ordner `/volume1/homes/<name>` an (nur der Benutzer und die Gruppe *administrators* haben Zugriff) und verknüpft ihn mit der Freigabe **home**: Jeder Benutzer sieht dort seinen eigenen Ordner.

Fehler zeigt das Formular direkt am Feld. Schlägt ein Schritt auf dem NAS fehl, wird das halb angelegte Konto wieder entfernt.

## Benutzer bearbeiten

**Bearbeiten** öffnet die Einstellungen eines Kontos:

- **Passwort setzen** ändert das Linux- und das Samba-Passwort gleichzeitig. Ein gesperrtes Konto bleibt dabei gesperrt.
- **Gruppen** ersetzen die vorhandenen Zusatzgruppen. Systemgruppen, die hier nicht angeboten werden, bleiben unverändert.
- **SSH-Anmeldung erlaubt** schaltet zwischen `/bin/bash` und `/usr/sbin/nologin` um.
- **Vertraute Geräte** zeigt die Browser, in denen sich das Konto ohne Zwei-Faktor-Code anmelden kann, mit Browser, System, letzter Nutzung und Adresse. **Entfernen** bzw. **Alle entfernen** entzieht das Vertrauen (steht im Änderungsprotokoll mit deinem Namen). Ein Passwort setzen, Sperren, Löschen oder das Entfernen aus den Admin-Gruppen beendet das Vertrauen ohnehin.
- **Sperren** verhindert jede Anmeldung – an Freigaben und per SSH, auch mit SSH-Schlüssel. Die Daten bleiben unangetastet. **Entsperren** hebt das auf.
- **Benutzer löschen** entfernt Linux- und Samba-Konto. Der Home-Ordner bleibt standardmäßig erhalten; nur wenn du *Home-Ordner ebenfalls löschen* anhakst, wird er im Hintergrund gelöscht. Zur Sicherheit musst du den Benutzernamen eintippen.

!!! warning "Schutzregeln"
    Das eigene Konto lässt sich weder sperren noch löschen, und du kannst dir die Verwaltungsrechte nicht selbst entziehen. Der letzte aktive Administrator kann von niemandem gesperrt, gelöscht oder herabgestuft werden. So kann sich niemand versehentlich aussperren.

## Anmelden erlaubt von (Heimnetz, Tunnel, Internet)

Für jedes Konto stellst du ein, **von wo** es sich am Portal anmelden darf. Das gilt auch für die Apps, die sich über das Portal anmelden (Anmeldedienst, Dateimanager, Cockpit): Sie fragen ja das Portal, also gilt dieselbe Regel.

| Herkunft | Gemeint ist |
|---|---|
| **Heimnetz** | Geräte zu Hause (WLAN und Kabel am Router) und die Apps auf der NAS selbst |
| **Tunnel** | die andere NAS am Ende des Sicherungstunnels und was sie weiterreicht. Wirkt nur, wenn [Zugriff aus dem Tunnelnetz](assistenten.md#zugriff-aus-dem-tunnelnetz) das Portal durchlässt |
| **Internet** | jede andere Adresse |

Dazu kommen **feste Adressen** (eine Adresse oder ein Netz je Zeile, z. B. `203.0.113.0/24`): Sie dürfen sich immer anmelden, egal zu welcher Herkunft sie gehören.

- Die Liste zeigt je Konto die erlaubten Herkünfte (*überall* = noch keine Regel gespeichert); der Filter über der Liste zeigt z. B. alle Konten, die aus dem Internet herein dürfen. Darüber steht, woher **du** gerade kommst („Du bist gerade im Heimnetz“).
- **Konten ohne gespeicherte Regel** dürfen sich von überall anmelden. Erst mit **Speichern** gilt eine Regel.
- **Neue Benutzer** bekommen die *Vorgabe für neue Benutzer* (unter der Liste, zunächst nur Heimnetz). Bestehende Benutzer behalten ihre Regel, wenn du die Vorgabe änderst.
- Eine **abgelehnte Anmeldung** sieht aus wie ein falsches Passwort – es verrät nicht, dass das Passwort stimmt. Im [Änderungsprotokoll](protokolle.md) steht `herkunft.abgelehnt` mit Benutzer, Adresse und Herkunft.
- Eine **laufende Sitzung** endet, sobald sie aus einer nicht erlaubten Herkunft benutzt wird (`herkunft.sitzung_beendet`), ebenso nach dem Entzug einer Herkunft.

!!! warning "Schutz vor Aussperren"
    Du kannst dir nicht die Herkunft nehmen, aus der du gerade zugreifst (die Seite warnt, der Server lehnt ab). Das Heimnetz bleibt für mindestens einen aktiven Administrator erlaubt. Hilft alles nichts: auf der NAS als root `nasportal access-reset <benutzer>` – danach darf sich der Benutzer wieder von überall anmelden (steht im Änderungsprotokoll). Bei einer beschädigten Regeldatei lehnt das Portal vorsichtshalber jede Anmeldung ab, bis dieser Befehl lief.

## Gruppen

Unter der Kontenliste stehen die **Gruppen**. Mit *Neue Gruppe* und **Gruppe anlegen** legst du eigene Gruppen an (z. B. *familie*), **Löschen** entfernt sie wieder. Gruppen eignen sich, um Freigaben mehreren Personen zugleich zu öffnen. System- und Verwaltungsgruppen (*administrators*, *users*, *sudo*, *docker*, *libvirt* …) sind geschützt.

## Was die Liste zeigt

Jedes Konto steht mit Anfangsbuchstabe, Name, Rolle in Klartext (*darf alles verwalten* oder *nutzt Freigaben und Apps*) und den Anmeldewegen (*Passwort*, *SSH*). Ein Klick auf die Zeile öffnet die Schublade zum Bearbeiten. Die eigene Zwei-Faktor-Anmeldung steht unter [Anmeldung und Sicherheit](konto.md).


| Kennzeichen | Bedeutung |
|---|---|
| Admin | Mitglied von *administrators* oder *sudo*: darf das Portal verwalten |
| gesperrt | kann sich nirgends anmelden |
| SSH | darf sich per SSH anmelden |
| kein Passwort | es ist kein Passwort gesetzt (z. B. Dienstkonten) |
| kein Samba-Konto / Samba aus | Zugriff auf Freigaben nicht möglich – Passwort neu setzen legt das Samba-Konto an |

Alle Änderungen stehen im [Änderungsprotokoll](protokolle.md).
