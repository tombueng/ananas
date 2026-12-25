# Anmelden

Du meldest dich mit deinem normalen Benutzerkonto des NAS an, also mit demselben Namen und Passwort wie für die Netzwerkfreigaben.

## Wer sich anmelden darf

Nur Konten in der Gruppe **administrators** oder **sudo** dürfen das Portal benutzen. Bei allen anderen Konten meldet das Portal einfach *Benutzername oder Passwort stimmt nicht*, auch wenn das Passwort richtig ist. So verrät die Anmeldeseite niemandem, welche Konten es gibt und welches Passwort stimmt. Ein Konto nimmst du auf der Konsole mit `sudo adduser <name> administrators` in die Gruppe auf.

## Anmelden bei anderen Apps

Hat der Admin die zentrale Anmeldung eingerichtet, gibt es in Immich, Arcane oder Paperless einen Knopf wie *Mit Portal anmelden*. Er führt auf diese Anmeldeseite; nach Passwort (und ggf. Zwei-Faktor-Code) geht es von selbst zur App zurück. Bist du im Portal schon angemeldet, merkst du davon nichts – die App öffnet sich gleich. Die Anmeldung gilt für die Adresse, unter der das Portal geöffnet ist; unter einem anderen Namen (z. B. mit der IP statt `nas1`) musst du dich einmal neu anmelden. Lehnt eine App dich ab („access denied“), fehlt deinem Konto die Gruppe, die der Admin für diese App vorgesehen hat.

## Wenn die Anmeldung nicht klappt

| Meldung | Bedeutung und Abhilfe |
|---|---|
| Benutzername oder Passwort stimmt nicht | Groß-/Kleinschreibung prüfen. Die Feststelltaste zeigt das Portal an. Stimmt das Passwort sicher, fehlt dem Konto vermutlich die Gruppe *administrators* (`sudo adduser <name> administrators`). |
| Zu viele Versuche gleichzeitig | Das Portal prüft höchstens zwei Anmeldungen zur selben Zeit. Es wartet kurz und versucht es selbst noch einmal; klappt auch das nicht, nach ein paar Sekunden erneut anmelden. |
| Zu viele Fehlversuche | Nach 5 Fehlversuchen ist die Anmeldung von diesem Gerät für 10 Minuten gesperrt. Abwarten. |
| Der Server antwortet nicht | Der Dienst läuft nicht. Auf der Konsole: `systemctl status nasportal` |

## Sicherheit

- Die Verbindung ist verschlüsselt (HTTPS). Beim ersten Besuch warnt der Browser, weil das NAS ein selbst ausgestelltes Zertifikat verwendet. Vergleiche den Fingerabdruck mit dem im Systemprotokoll (`journalctl -u nasportal`) und bestätige die Ausnahme einmalig.
- Nach 60 Minuten ohne Bedienung meldet dich das Portal ab. Eine offene Übersicht allein hält die Sitzung nicht offen.
- **Abmelden** oben rechts beendet die Sitzung sofort.
- Ändert sich am Konto etwas Wichtiges, endet die Sitzung von selbst, spätestens nach 30 Sekunden: wenn das Konto gesperrt oder gelöscht wird, aus der Gruppe *administrators* fällt oder sein Passwort wechselt. Das Portal wechselt dann ruhig zur Anmeldeseite und sagt, warum.
- Unter [Anmeldung und Sicherheit](konto.md) meldest du alle anderen Browser auf einmal ab.
