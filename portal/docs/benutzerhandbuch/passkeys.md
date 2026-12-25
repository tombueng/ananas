# Passkeys

Ein Passkey ist ein Schlüssel, der in einem Gerät steckt: im Laptop, im Handy oder in einem Sicherheitsschlüssel. Du gibst ihn mit Fingerabdruck, Gesicht, PIN oder durch Berühren frei. Passkeys lassen sich nicht erraten und nicht auf einer gefälschten Seite eintippen. Im Portal dienen sie als zweiter Faktor nach dem Passwort und, wenn der Passkey dich mit PIN oder Fingerabdruck prüft, auch als Anmeldung ganz ohne Passwort.

Passkeys sind nur sichtbar, wenn dein Administrator sie eingeschaltet hat. Du verwaltest sie unter **Konto** im Abschnitt *Passkeys* (siehe auch [Anmeldung und Sicherheit](konto.md)).

## Einen Passkey anlegen

1. Das Portal unter der **Adresse** öffnen, die der Administrator festgelegt hat. Unter einer anderen Adresse (etwa der IP-Adresse) zeigt die Seite *Passkeys gehen nur unter …*.
2. **Passkey hinzufügen** wählen und einen **Namen** vergeben, zum Beispiel *Laptop* oder *Sicherheitsschlüssel*.
3. **Anlegen** drücken. Ist die Anmeldung schon eine Weile her, fragt das Portal einmal nach dem Passwort.
4. Dem Dialog des Browsers folgen: Finger auflegen, PIN eingeben oder den Schlüssel berühren.

Als *synchronisiert* gekennzeichnete Passkeys kopiert dein Passwortmanager oder dein Cloud-Konto auf andere Geräte. *mit PIN/Biometrie* heißt, dass der Passkey dich selbst prüft; nur diese ersetzen das Passwort.

## Mit einem Passkey anmelden

- **Ohne Passwort:** Auf der Anmeldeseite **Mit Passkey anmelden** wählen und im Dialog bestätigen.
- **Als zweiter Faktor:** Passwort eingeben, dann **Mit Passkey bestätigen**. Statt des Einmalcodes genügt der Passkey.

## Passkeys umbenennen und entfernen

In der Liste stehen Name, Hinzufügedatum und *Zuletzt benutzt*. **Umbenennen** ändert nur den Namen. **Entfernen** verlangt dein Passwort; danach sind alle anderen Sitzungen abgemeldet, nur die aktuelle bleibt.

!!! tip "Zwei Wege offen halten"
    Lege zwei Passkeys an oder zusätzlich den Einmalcode. Geht das einzige Gerät verloren, kommst du sonst nicht mehr hinein. Ein Administrator kann es auf der Konsole zurücksetzen.

## Wenn etwas nicht klappt

- **„Passkeys gehen nur unter …“:** Öffne das Portal unter genau dieser Adresse. Passkeys sind an den Namen der Seite gebunden.
- **„Dieser Browser kann keine Passkeys“:** Nimm einen aktuellen Browser oder ein anderes Gerät.
- **„Der Passkey hat dich nicht mit PIN oder Fingerabdruck geprüft“:** Dieser Passkey kann das Passwort nicht ersetzen. Melde dich mit dem Passwort an und bestätige dann mit dem Passkey.
- **Entfernen wird abgelehnt:** Deine Gruppe braucht einen zweiten Faktor. Behalte mindestens einen Passkey oder richte zuerst den Einmalcode ein.
