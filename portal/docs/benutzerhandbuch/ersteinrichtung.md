# Ersteinrichtung

Die Ersteinrichtung geht die wichtigsten Einstellungen einer neuen NAS nacheinander durch. Auf dem Desktop öffnet sie sich nach der Anmeldung von selbst, bis sie abgeschlossen oder auf später verschoben ist. Sonst findest du sie unter [Assistenten](assistenten.md) oder über die Suche.

## So funktioniert sie

Links stehen die Schritte mit ihrem Stand, rechts der aktuelle Schritt. Ein Klick auf einen Schritt links springt direkt dorthin.

- **Speichern und weiter** übernimmt die Einstellung und markiert den Schritt als *erledigt*.
- **Überspringen** lässt alles, wie es ist, und markiert den Schritt als *übersprungen*.
- **Zurück** geht einen Schritt zurück, ohne etwas zu ändern.
- **Später fortsetzen** schließt die Ersteinrichtung vorerst. Der Fortschritt bleibt gespeichert; sie öffnet sich dann nicht mehr von selbst, und du setzt sie unter *Assistenten* mit **Fortsetzen** fort.
- **Von vorn** markiert alle Schritte wieder als offen. Einstellungen, die du schon vorgenommen hast, bleiben, wie sie sind.

Der Fortschritt gilt für das Gerät, nicht für ein Konto: Was ein Administrator erledigt hat, sehen alle als erledigt.

## Die Schritte

| Schritt | Was du einstellst |
|---|---|
| Sprache | Deutsch oder English für das Portal in diesem Browser. Mit *Auch als Vorgabe für die Anmeldeseite und neue Browser verwenden* gilt sie auch dort. Jeder Benutzer kann die Sprache später im Konto-Menü umstellen. |
| Gerätename | Der Name, der im Portal, im Browser-Tab und in Nachrichten von Pulse erscheint, zum Beispiel *nas2*, bis 40 Zeichen. Der Netzwerkname (Hostname) steht darunter und ändert sich dabei nicht. |
| Zeitzone | Danach richten sich die Zeiten in Protokollen, Zeitplänen und Nachrichten. |
| Mail | Der Mailserver (SMTP), über den Pulse meldet, wenn etwas Aufmerksamkeit braucht: Platte, Sicherung, Zertifikat, Updates. Server, Port, Verschlüsselung, Benutzername, Passwort, Absender und Empfänger eintragen; **Testmail senden** prüft die Angaben. Push-Nachrichten über ntfy richtest du unter [Meldungen](meldungen.md) ein. Ohne Pulse gibt es hier nichts einzustellen. |
| Wartungsfenster | Die Uhrzeit, zu der die NAS neu startet, wenn ein automatisch eingespieltes Update das braucht (nur dann). Kritische Sicherheitsupdates können nach einer Vorwarnung auch zu einer anderen Zeit neu starten. Darunter steht die bisherige Zeit und aus welcher Datei sie stammt. |
| Zertifikat | Zeigt das Zertifikat des Portals mit Aussteller und Ablauf. **Zertifikat-Assistent öffnen** führt zu den [Zertifikaten](assistenten.md#zertifikate); **So lassen** hakt den Schritt ab. |
| Sicherungspartner | Zeigt, wie viele Tunnel und Sicherungsaufträge es gibt. **Sicherungspartner öffnen** führt zum [Sicherungspartner](assistenten.md#sicherungspartner); **So lassen** hakt den Schritt ab. |
| Zusammenfassung | Alle Schritte mit ihrem Wert und Stand. Ein Klick auf einen Schritt öffnet ihn noch einmal. **Einrichtung abschließen** beendet die Ersteinrichtung. |

!!! note "Neustart des Portals"
    Gerätename und Sprachvorgabe stehen in der Konfiguration des Portals. Nach dem Speichern startet das Portal neu; die Seite lädt nach ein paar Sekunden von selbst. Die Konfigurationsdatei wird vorher gesichert.

Jede Einstellung lässt sich später wiederholen: unter *Assistenten* mit **Erneut durchgehen** oder auf der Seite, auf der sie sonst steht (zum Beispiel [Updates und Neustart](system.md) für das Wartungsfenster).
