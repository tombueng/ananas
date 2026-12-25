# Aufbewahrung des Verlaufs

Der Verlaufsdienst *ananas-chronik* hebt Messwerte (Prozessor, Netz, Platten, Füllstände …), Ereignisse (Updates, Sicherungsläufe) und Werte anderer Apps auf. Diese Seite legt fest, wie lange und wie viel.

## Grenzen

- **Höchstens aufheben (Tage):** Vorgabe 365. Minutenwerte bleiben 31 Tage, ältere Werte als Mittelwerte je 15 Minuten, Ereignisse bis zum Höchstalter.
- **Höchstens belegen (GiB):** Vorgabe 10. Gemeint ist die Datei der Datenbank einschließlich ihres Schreibprotokolls. Über der Grenze löscht der Dienst zuerst die ältesten Messwerte, dann Ereignisse und gibt den Platz frei.

Was zuerst erreicht ist, gilt. Wer die Grenzen senkt, löscht damit Daten endgültig; das Portal fragt vorher nach.

Oben stehen der **belegte Platz** als Balken, der **älteste Wert** und die Zahl der gespeicherten Messwerte und Ereignisse.

## Zugang für andere Apps

Eine App kann eigene Werte und Ereignisse im Verlauf ablegen, zum Beispiel eine Waage oder ein Skript. Dazu legst du hier ein **Token** an und gibst es der App.

- Ein Token gehört zu einem Namen (Kleinbuchstaben, Ziffern, `-` und `_`). Damit darf die App nur Serien und Ereignisse schreiben und lesen, die mit `app.<name>.` beginnen.
- Das Token wird **nur einmal** angezeigt, direkt nach dem Anlegen. Kopiere es sofort. Gespeichert wird nur ein Hash; ein verlorenes Token lässt sich nur löschen und neu anlegen.
- Die App sendet es als `Authorization: Bearer <token>` an die Adresse des Dienstes, vorgegeben ist `127.0.0.1:8790`.
- **Löschen** sperrt das Token sofort. Bereits gespeicherte Werte bleiben, bis sie verfallen.

Änderungen an Grenzen und Tokens dürfen nur Mitglieder der Administratorgruppen vornehmen.
