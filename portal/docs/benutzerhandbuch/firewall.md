# Firewall und automatische Sperre

![Firewall und automatische Sperre](../bilder/de/dark/firewall.webp)

Die Seite **Netzwerk → Firewall** sperrt eine Adresse für einige Zeit, wenn von dort wiederholt falsche Passwörter oder fehlgeschlagene SSH-Anmeldungen kommen. Das schützt vor dem Durchprobieren von Passwörtern. Die Funktion ist **ab Werk aus**. Heimnetz, Tunnelnetz, die NAS selbst und die Notzugänge (SSH Port 2200, Entsperren Port 2222) werden nie gesperrt.

## Den Wächter einschalten

1. **Aktivieren …** wählen und die Rückfrage lesen. Die Regeln werden sofort geladen.
2. Prüfen, ob das Portal weiter funktioniert, und innerhalb der angezeigten Zeit **Bestätigen und behalten** drücken. Ohne Bestätigung kehrt die NAS selbst zum vorherigen Zustand zurück. **Zurück** macht das sofort.
3. Der Zustand oben zeigt *Aktiv*, *Geladen, wartet auf deine Bestätigung*, *Aus* oder *Gewünscht, aber nicht geladen*. Letzteres heißt: Nach einem Neustart sind die Regeln nicht geladen worden; mit **Aktivieren …** lädst du sie neu.

**Notaus** schaltet den Wächter aus und hebt alle Sperren auf. Er bleibt danach aus, bis du ihn wieder aktivierst.

## Wann wird gesperrt?

Unter **Regeln für automatische Sperren** stellst du ein:

- die **Quelle**: *Login-Sperren* (zu viele falsche Passwörter am Portal) und optional *fehlgeschlagene SSH-Anmeldungen*,
- wie viele Fehlversuche **innerhalb von wie vielen Minuten** zählen,
- die **Dauer** der ersten Sperre und die **längste Sperre** in Stunden.

Jede Wiederholung verdoppelt die Zeit bis zur längsten Sperre. Eine ruhige Woche setzt die Zählung zurück.

## Sperren ansehen, aufheben, von Hand setzen

- **Aktuelle Sperren** zeigt Adresse, Grund, Quelle, Restzeit und den Beginn. **Sperre aufheben** lässt die Adresse sofort wieder zu; scheitert sie weiter, wird sie erneut und länger gesperrt.
- **Adresse sperren** sperrt von Hand: eine IPv4-Adresse (Netz mindestens /24) oder IPv6 (mindestens /64), Minuten und optional ein Grund.
- **Letzte Ereignisse** listet, was geschehen ist, zum Beispiel *gesperrt* oder *abgelehnt (geschützt)*.

## Wenn etwas nicht klappt

- **Du hast dich selbst ausgesperrt:** Heimnetz und Tunnel sind geschützt. Kommst du aus dem Internet, warte die Restzeit ab oder lass einen Administrator die Sperre aufheben. Auf der NAS: `sudo nasportal guard off`.
- **„Sperren geht nur bei aktivem Wächter“:** Zuerst aktivieren und bestätigen.
- **Eine Adresse lässt sich nicht sperren:** Sie gehört zum Heimnetz, zum Tunnel oder zur NAS selbst (*abgelehnt (geschützt)*).
- **Nach dem Neustart ist alles frei:** Der Wächter war nicht bestätigt. Aktivieren und diesmal bestätigen.
