# Katalog

![Katalog](../bilder/de/dark/catalog.webp)

Der Katalog enthält geprüfte Apps, die auf dieser NAS laufen: mit Lizenz, Platzbedarf im Arbeitsspeicher und den Ports, die sie belegen.

## So installierst du eine App

1. Unter **Verfügbar** die App suchen oder nach Kategorie filtern.
2. **Installieren** zeigt, was passiert: Ordner unter `/volume1/docker/<app>`, Arbeitsspeicher, Ports und Lizenz. Manche Apps haben einen Hinweis, den du bestätigen musst.
3. **<App> installieren** lädt das Image und startet die App als Stapel in Dockge. Der Fortschritt steht im Vorgänge-Fach oben rechts.
4. Erzeugt die App ein **Startpasswort**, erscheint es sofort in einem eigenen Fenster, und zwar nur dieses eine Mal. Es steht weder im Vorgangsprotokoll noch im Änderungsprotokoll. **Kopieren** oder **Als Datei speichern**, am besten in den Passwortmanager übernehmen, *Ich habe die Zugangsdaten notiert* anhaken und **Weiter zur Installation**. Das Fenster lässt sich vorher weder mit Esc noch per Klick daneben schließen.
5. Am Ende steht im Protokoll des Vorgangs die Adresse der App. Das Startpasswort änderst du nach der ersten Anmeldung in der App selbst.

!!! note "Neu installiert, Daten behalten"
    Installierst du eine App neu, deren Ordner noch da ist, zeigt das Portal das Startpasswort noch einmal an.

Ist **Installieren** ausgegraut, ist ein Port belegt oder der Ordner gehört einer App, die nicht aus dem Katalog stammt. Der Grund steht auf der Karte.

## Spiele-Server

Spiele-Server (Kategorie *Spiele*: Minecraft Java und Bedrock, Valheim, Terraria, Palworld) haben keine Weboberfläche. Statt eines Links zeigt die Karte die **Ports** mit Protokoll (TCP oder UDP) und einen Hinweis, womit sich Spieler verbinden, zum Beispiel `<NAS>:25565`. Für Mitspieler außerhalb deines Heimnetzes steht dort **Portfreigabe in der Fritzbox nötig**: die genannten Ports richtest du unter [Portfreigaben](assistenten.md#portfreigaben) ein. Ein Gateway (HTTPS, Netzfilter) gibt es für diese Apps nicht, und **Zugang…** fehlt. Bei Minecraft bestätigst du mit der Installation die EULA von Mojang. Der Speicher ist begrenzt (bei Minecraft Java 2 GB Java-Speicher und 3 GB Grenze, in der Datei `.env` änderbar). Palworld braucht mindestens 8 GB und ist auf der DS218+ mit 10 GB knapp. Die Welt wird mitgesichert; bei Minecraft Java und Palworld speichert die Sicherung sie vorher (`save`).

## Entfernen

**Entfernen** stoppt die App und löscht ihre Container. Ordner und Einstellungen bleiben; eine spätere Installation übernimmt sie wieder. Mit *Auch das Image löschen* gibt die NAS zusätzlich den Platz des Images frei, sofern es kein anderer Container braucht.

## Logos

Der Katalog zeigt bewusst neutrale Symbole. Die Apps bringen ihre eigenen Logos mit, sobald sie laufen.

## Die Karte einer App

Jede App hat ein eigenes **Symbol** und einen **Langtext**. Ein Klick auf die Karte zeigt, wofür die App gut ist, ihre wichtigsten Funktionen und Hinweise (Arbeitsspeicher, Registrierung, Anmeldung).| Angabe auf der Karte | Bedeutung |
|---|---|
| **Läuft auf: …** / ausgegraut mit *Läuft nicht auf diesem Gerät* | Für welche Prozessorarchitektur es das Image gibt. Apps, die auf diesem Gerät nicht laufen (zum Beispiel auf der DS213j mit 32-Bit-ARM), lassen sich nicht installieren. |
| **Portal-SSO aktiv** | Die App meldet dich mit deinem Portal-Konto an, siehe unten. |
| *lokale Konten* / *keine SSO-Unterstützung* | Die App hat ihre eigene Anmeldung. |
| *Anpassung unvollständig* / *SSO noch nicht automatisiert* | Das Portal konnte die Anmeldung nicht fertig einrichten oder kann es für diese App nicht; die Anleitung steht beim Hinweis. |
| **Sicherung** | Wie das Portal diese App sichert (siehe unten). |

## Anmeldung mit dem Portal-Konto (SSO)

Bei vielen Apps richtet das Portal nach der Installation die Anmeldung über den [Anmeldedienst](anmeldedienst.md) ein. Du meldest dich dann mit deinem Portal-Konto an; Registrierung und, wo möglich, die lokale Anmeldung werden abgeschaltet. Läuft die Anpassung nicht durch, hilft **Anpassung erneut ausführen**: Sie prüft die App, bringt sie auf den gewünschten Stand und zeigt das **Protokoll des letzten Laufs**. Die App startet nur neu, wenn sich etwas ändert; läuft sie danach nicht an, stellt das Portal den alten Stand wieder her. Mit der Option *Auch die lokale Anmeldung abschalten* gilt nur noch die Portal-Anmeldung; einen Notzugang beschreibt die Anleitung der App.

## Sicherung der App

Unter **Sicherung** steht, wie die App gesichert wird:

- *Datenbank-Dump*: Vor jeder Sicherung schreibt das Portal die Datenbank in eine Datei, damit sie nicht halb geschrieben in der Sicherung landet. Darunter stehen der **letzte Dump** mit Zeit und Größe, *übersprungen* oder *fehlgeschlagen* mit Grund, oder *noch kein Dump*.
- *Ausschlüsse*: Caches und Vorschaubilder, die nicht mitgesichert werden.
- *App stoppt während des Kopierens*: Bei dieser Art ist die App kurz nicht erreichbar.
- *nur Dateien, wie sie sind*: kein besonderes Verfahren nötig.

Mehr dazu unter [Sicherung](sicherung.md#sicherung-der-apps-datenbank-dumps).

## Zugang und Auslastung

**Zugang…** auf der Karte stellt die App hinter das [Gateway](gateway.md): HTTPS, Netzfilter, Fehlerseite. **Auslastung** zeigt Prozessor, Speicher, Netzwerk und Laufwerk der App über die Zeit; der Verlaufsdienst misst jede Minute. Neue Apps haben anfangs keine Messwerte.

## Wenn etwas nicht klappt

- **Installieren ist ausgegraut:** Der Grund steht auf der Karte: Port belegt, Ordner gehört einer anderen App, oder das Gerät hat die falsche Prozessorarchitektur.
- **Das Startpasswort ist weg:** Es erscheint nur einmal. Ändere es in der App, oder entferne die App und installiere sie neu (Ordner und Daten bleiben, das Startpasswort wird noch einmal gezeigt).
- **Die Portal-Anmeldung funktioniert nicht:** *Anpassung erneut ausführen* und das Protokoll lesen. Prüfe im [Anmeldedienst](anmeldedienst.md), ob der Anbieter läuft und du zur erlaubten Gruppe gehörst.
- **Nach dem Gateway-Einschalten geht die `http://`-Adresse nicht mehr:** Verwende `https://` mit demselben Port, siehe [Gateway](gateway.md).

![App installieren](../bilder/de/dark/detail-katalog-installieren.webp)
