# Anmeldung und Sicherheit

![Anmeldung und Sicherheit](../bilder/de/dark/account.webp)

Hier stellst du ein, wie du dich am Portal anmeldest. Die Seite erreichst du über das Konto-Menü oben rechts (Kreis mit deinem Anfangsbuchstaben) oder unter *Benutzer und Zugang*.

## Zwei-Faktor-Anmeldung einrichten

Mit Zwei-Faktor-Anmeldung reicht ein gestohlenes Passwort nicht mehr: Nach dem Passwort fragt das Portal nach einem sechsstelligen Code aus einer Authenticator-App auf deinem Handy (zum Beispiel Aegis, 2FAS, Google oder Microsoft Authenticator).

1. **Einrichten** drücken.
2. In der App ein neues Konto hinzufügen und den QR-Code scannen. Geht das nicht, das *Geheimnis zum Abtippen* eingeben.
3. Den Code eingeben, den die App jetzt zeigt, und **Bestätigen und einschalten** drücken. Das muss innerhalb von zehn Minuten geschehen.
4. Jetzt erscheinen zehn **Wiederherstellungscodes**. Sie sind nur dieses eine Mal sichtbar. **Kopieren**, **Als Datei speichern** oder **Drucken**, getrennt vom Handy aufbewahren, dann *Ich habe die Codes sicher aufbewahrt* anhaken und **Fertig**.

## Anmelden mit Code

Nach Benutzername und Passwort fragt die Anmeldeseite nach dem **Code**. Der Code wechselt alle 30 Sekunden. Ist das Handy weg, geht statt des Codes einer der Wiederherstellungscodes (Form `k7m2q-x9wfa`); jeder gilt einmal. Danach sagt das Portal, wie viele noch übrig sind.

## Diesem Gerät vertrauen

Beim Code steht der Haken **Diesem Gerät 1 Jahr vertrauen** (schon gesetzt). Bleibt er an, merkt sich dieser Browser die erfolgreiche Anmeldung: Bei den nächsten Anmeldungen hier reichen Benutzername und Passwort, der Code entfällt – höchstens ein Jahr lang (der Administrator kann die Dauer ändern oder die Funktion abschalten). Den Haken gibt es auch beim Einrichten der Zwei-Faktor-Anmeldung. Auf einem fremden oder gemeinsam genutzten Rechner den Haken **entfernen**.

Das Vertrauen endet von selbst, wenn sich dein Passwort ändert, die Zwei-Faktor-Anmeldung ausgeschaltet oder neu eingerichtet wird oder dein Konto gesperrt wird. Es gilt nur für dich: Meldet sich jemand anderes im selben Browser an, fragt das Portal ihn nach seinem Code. Das Vertrauen hängt an der Adresse, unter der du das Portal öffnest (z. B. `nas1` oder die IP) – unter einer anderen Adresse fragt es einmal neu.

## Vertraute Geräte

Die Liste **Vertraute Geräte** zeigt jeden Browser, dem du vertraust: Browser und System (z. B. *Firefox · Linux*), wann er zuletzt benutzt wurde, von welcher Adresse, seit wann und bis wann er vertraut ist. **dieses Gerät** markiert den Browser, vor dem du sitzt. **Entfernen** entzieht einem Gerät das Vertrauen, **Alle entfernen** allen. Eine offene Sitzung bleibt dabei bestehen; bei der nächsten Anmeldung in dem Browser ist der Code wieder nötig.

## Ausschalten

**Zwei-Faktor-Anmeldung ausschalten** verlangt dein Passwort und einen Code oder Wiederherstellungscode. Ist sie für deine Gruppe vorgeschrieben, lässt sie sich nicht ausschalten.

## Überall sonst abmelden

Unter **Angemeldete Browser** beendet **Überall sonst abmelden** alle deine Sitzungen außer der in diesem Browser, zum Beispiel wenn du dich an einem fremden Rechner nicht abgemeldet hast. Die anderen Browser landen bei ihrer nächsten Aktion auf der Anmeldeseite. Das Portal meldet, wie viele Sitzungen es beendet hat.

Dasselbe passiert von selbst, wenn du dein Passwort änderst oder die Zwei-Faktor-Anmeldung ein- oder ausschaltest: Dieser Browser bleibt angemeldet, alle anderen müssen sich neu anmelden.

## Wenn sie vorgeschrieben ist

Hat der Administrator die Zwei-Faktor-Anmeldung für deine Gruppe vorgeschrieben, öffnet sich nach dem ersten Anmelden direkt die Einrichtung. Erst danach erscheint das Portal.

!!! warning "Handy und Codes verloren"
    Dann hilft nur ein Administrator mit Zugang zur Konsole der NAS: `sudo nasportal totp-reset <benutzer>`.

## Passkeys

Neben dem Einmalcode kannst du Passkeys einrichten: Schlüssel in Laptop, Handy oder Sicherheitsschlüssel, die du mit Fingerabdruck, PIN oder Berührung freigibst. Das Portal fragt sie als zweiten Faktor ab, und mit PIN oder Fingerabdruck geht sogar die Anmeldung ohne Passwort. Siehe [Passkeys](passkeys.md).

## Wenn etwas nicht klappt

- **Der Code wird nicht akzeptiert:** Prüfe die Uhrzeit auf dem Handy; der Code hängt davon ab. Warte auf den nächsten Code.
- **Handy verloren:** Ein Administrator setzt die Zwei-Faktor-Anmeldung zurück. Hast du einen Passkey eingerichtet, kommst du auch damit hinein.
- **Ein vertrautes Gerät fragt wieder nach dem Code:** Das Vertrauen ist abgelaufen oder wurde entfernt. Wähle *Diesem Gerät vertrauen* erneut.
