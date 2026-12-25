# Meldungen

![Meldungen](../bilder/de/dark/notifications.webp)

Die NAS prüft alle fünf Minuten, ob etwas deine Aufmerksamkeit braucht: Snapshots, Laufwerke, Speicherplatz, Dienste, Container, Updates. Was sie findet, steht an der Glocke oben rechts und auf dieser Seite. Auf Wunsch schickt sie dir eine Nachricht.

## Was die NAS prüft

Jede Prüfung hat eine Leuchte: grün in Ordnung, blau zur Kenntnis, bernstein bald handeln, rot sofort handeln. Bei Problemen steht darunter, was zu tun ist, und seit wann es besteht.

*Der Melder hat länger nicht geprüft* heißt, dass der Dienst `nasmelder` hängt oder nicht läuft.

## So richtest du Benachrichtigungen ein

**ntfy** (Push aufs Handy):

1. Die App ntfy auf dem Handy installieren und ein Thema abonnieren, das nur du kennst.
2. Hier *Eingeschaltet* wählen, Server (zum Beispiel `https://ntfy.sh`) und dasselbe **Thema** eintragen.
3. **Speichern**, dann **Probe senden**. Die Nachricht muss auf dem Handy ankommen.

**E-Mail:** Mailserver, Port, Verschlüsselung, Benutzername, Passwort, Absender und Empfänger eintragen, **Speichern** und **Probe senden**.

Gespeicherte Zugangsschlüssel und Passwörter zeigt das Portal nie wieder an. Ein leeres Feld behält den gespeicherten Wert.

Ab welcher Stufe eine Nachricht kommt und wann Ruhezeit ist, steht über den Kanälen.

## Weitere Kanäle

Außer ntfy und E-Mail kann die NAS Meldungen als JSON an eine Adresse (Webhook, zum Beispiel für Home Assistant) und ins Systemprotokoll (Syslog) schicken. Die beiden stellt der Administrator ein; siehe [Benachrichtigungskanäle](pulse-kanaele.md). Auf dem Handy zeigt dir die [Handy-App](pwa.md) den Zustand auf einen Blick.

## Wenn etwas nicht klappt

- **Die Probe kommt nicht an:** Server und Thema (ntfy) oder Mailserver und Port prüfen und die Probe noch einmal senden. Gespeicherte Passwörter zeigt das Portal nie; ein leeres Feld behält den alten Wert.
- **Es kommen zu viele oder zu wenige Nachrichten:** Mindeststufe und Ruhezeit stehen über den Kanälen.
- **„Der Melder hat länger nicht geprüft“:** Der Dienst `nasmelder` läuft nicht. Der Administrator startet ihn neu.
