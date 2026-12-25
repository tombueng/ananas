# Mandanten

![Mandanten](../bilder/de/dark/tenants.webp)

Ein **Mandant** ist ein abgeschlossener Bereich auf dem Gerät für eine Familie, einen Verein oder einen kleinen Betrieb: eigene Nutzer, ein eigener Ordner, eigene Grenzen. Die Funktion ist standardmäßig **aus**; die Hauptadministration schaltet sie in der Konfiguration ein (`[tenants] enabled = true`). Ohne den Schalter gibt es die Seiten dieses Kapitels nicht.

Dieses Kapitel hat zwei Teile: einen für die **Hauptadministration** (Geräteverwaltung) und einen für **Mandanten-Administratoren und -Nutzer**.

## Für die Hauptadministration

Die App **Mandanten** (Bereich *Zugang*) zeigt alle Mandanten mit Nutzern, Grenzen und Zustand.

- **Neuer Mandant** legt Name, Grenzen und auf Wunsch gleich den ersten Administrator an. Das Gerät erzeugt dafür die Gruppe `t-<id>`, den Ordner `<Basis>/<id>` und Linux-Konten der Form `<id>.<name>` ohne Shell, ohne sudo und ohne Samba-Zugang.
- **Betreten** schaltet dich in den Mandanten. Du siehst dann genau das, was dessen Administrator sieht, und handelst als dieser. Ein Banner oben erinnert daran und führt mit **Zurück zum Gerät** wieder heraus. Alles, was du dort tust, steht mit deinem Namen und dem Mandanten im Änderungsprotokoll. Die **Dateien** eines Mandanten öffnest du so nicht: Sie sind nur mit den Konten des Mandanten erreichbar.
- **Sperren** beendet alle Sitzungen des Mandanten und verhindert neue Anmeldungen. Konten und Daten bleiben.
- **Löschen** geht nur ohne Nutzer. Der Ordner mit den Daten bleibt liegen.

### Speichergrenzen

Die Grenze „Speicher (GB)“ eines Mandanten ist zunächst nur eingetragen. Sie **gilt erst**, wenn die Btrfs-Quoten für das Volume eingeschaltet sind – und das sind sie standardmäßig nicht. Der Abschnitt **Speichergrenzen (Quoten)** auf der Mandantenseite zeigt dafür einen Plan:

- welcher Befehl läuft (`btrfs quota enable -- /volume1`),
- dass das Dateisystem danach den Platz jedes Subvolumes nachzählt (Rescan) und das auf einem kleinen Gerät die Platte Minuten bis Stunden belasten kann,
- wie du es rückgängig machst (`btrfs quota disable`; das verwirft **alle** Grenzen des Dateisystems, auch die von Freigaben und Home-Ordnern).

Nichts geschieht ohne deine Bestätigung. Danach setzt das Gerät die Grenzen aller Mandanten. Je Mandant siehst du **belegt / Grenze / Prozent**; ab 90 % steht dort „fast voll“. Solange die Quoten aus sind, steht bei jeder Grenze ehrlich: *wird nicht erzwungen*. **Eingetragene Grenzen setzen** wiederholt den Schritt, etwa nachdem du eine Grenze geändert hast.

### Aktivität

Unter den Mandanten zeigt **Aktivität in Mandanten**, wer wann was geändert hat – für alle Mandanten oder einen, mit Filtern nach Person, Art und Zeit. Es ist ein Auszug des Änderungsprotokolls; Passwörter und andere Geheimnisse werden nie aufgezeichnet.

### Anmeldung an Apps (OpenID)

Mandanten-Konten können sich nur an Apps anmelden, die ihren Mandanten ausdrücklich nennen (`allowed_tenants` beim Eintrag der App im Anmeldedienst). Solche Apps bekommen die Angaben `tenant`, `tenant_role` (`admin` oder `user`) und `permissions` sowie die Gruppe `t-<id>`. Geräte-Administratoren und Mitglieder anderer Mandanten kommen dort nicht hinein. Details: Admin-Handbuch, *Mandanten*.

### Was ein Mandant nicht hat

Kein Samba- und kein SFTP-Konto, keine Passkeys und keine vertrauten Geräte (der Einmalcode funktioniert), keine eigenen Freigaben, kein Zeitreise. Apps lassen sich für Mandanten nicht installieren.

## Für Mandanten-Administratoren

Du meldest dich mit deinem Konto `<mandant>.<name>` an und siehst nur deinen Mandanten. In der App **Meine Nutzer** steht oben, wie viel Speicher dein Mandant belegt und welche Grenze gilt. Darunter wählst du:

### Nutzer

Hier legst du Leute an, änderst Rollen und Rechte, setzt Passwörter, schaltest Konten ab und löschst sie. Rechte pro Nutzer: **Websites**, **Dateien**, **Apps** und **Nutzer**; Administratoren haben alles. Du kannst dich nicht selbst abschalten, löschen oder herabstufen.

Hat jemand das Handy mit dem Authenticator verloren, öffne seinen Eintrag und wähle **Zweiten Faktor zurücksetzen**. Die Person wird abgemeldet und kann den Einmalcode neu einrichten. Deinen eigenen Faktor setzt du über *Mein Passwort* / *Zwei-Faktor-Anmeldung* zurück, nicht hier.

### Aktivität

Der Reiter **Aktivität** zeigt, wer in deinem Mandanten wann was getan hat: Nutzer angelegt, Websites geändert, Dateien hochgeladen oder gelöscht. Du kannst nach Person, Art und Zeitraum filtern. Handelt die Hauptadministration bei dir, steht dort „Geräteverwaltung“ statt eines Namens.

### Apps

Der Reiter **Apps** zeigt die kurze Liste von Apps, die für Mandanten erlaubt sind (nur Apps ohne besondere Rechte auf dem Gerät). Installiert werden sie nicht in diesem Bereich; die Liste zeigt die erlaubten Apps und deine Grenzen für Apps und Arbeitsspeicher.

## Für alle Mandanten-Nutzer

### Dateien

Die App **Dateien** zeigt dir nur **Mein Bereich**, den Ordner deines Mandanten (Recht *Dateien* nötig). Du kannst Ordner anlegen, hochladen, herunterladen, umbenennen, verschieben und löschen. Es gibt hier keinen Papierkorb: **Löschen ist endgültig** und wird vorher nachgefragt. Oben siehst du, wie voll der Speicher deines Mandanten ist. Ist er voll, lassen sich keine Dateien mehr schreiben; die Meldung heißt dann „Kein Platz mehr“.

### Passwort und zweiter Faktor

Unter **Meine Nutzer** änderst du dein eigenes Passwort und richtest die Zwei-Faktor-Anmeldung mit einem Einmalcode ein. Auf anderen Geräten wirst du beim Passwortwechsel abgemeldet.
