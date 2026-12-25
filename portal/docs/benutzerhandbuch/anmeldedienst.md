# Anmeldedienst

![Anmeldedienst](../bilder/de/dark/sign-in-service.webp)

Der Anmeldedienst ist die zentrale Anmeldung für die Apps auf der NAS. Immich, Arcane, Paperless und alles andere, was OpenID Connect (OIDC) kann, lassen Passwort und Zwei-Faktor-Code vom Portal prüfen und bekommen Name, E-Mail und Gruppen des Benutzers. In den Apps braucht dann niemand ein eigenes Passwort. Wie das für die Benutzer aussieht, steht unter [Anmelden bei anderen Apps](anmeldung.md#anmelden-bei-anderen-apps).

Die Seite hat zwei Reiter: **Benutzer** ist dieselbe Verwaltung wie unter [Benutzer](benutzer.md), **Apps** sind die angebundenen Apps (OIDC-Clients).

## Wer sich anmelden kann

Administratoren (Mitglieder der Verwaltungsgruppen, nicht gesperrt) nach den Regeln der jeweiligen App. Je App lässt sich das weiter auf bestimmte Gruppen oder einzelne Benutzer einschränken. Eine Zustimmungsseite gibt es nicht; alle Apps sind von dir eingetragen und gelten als vertrauenswürdig.

**Normale Nutzer** (gewöhnliche Konten, die keine Administratoren und keine Mandanten-Konten sind) können sich mit ihrem NAS-Kennwort ebenfalls an einer App anmelden – aber nur, wenn der Hauptschalter an ist (`allow_standard_users` im Abschnitt `[oidc]` der Konfigurationsdatei; der Abschnitt *Normale Nutzer* im Reiter **Apps** zeigt, ob er an ist) und nur an Apps, die sie unter *Einzelne Benutzer* oder in einer angehakten Gruppe nennen. Eine App ohne solche Liste bleibt für sie geschlossen. Ins Portal selbst kommen sie nie. Apps, die normale Nutzer nennen, tragen die Marke *auch für normale Nutzer*. Normale Nutzer können einen eigenen Einmalcode noch nicht selbst einrichten; eine App, die immer einen Code verlangt, bleibt deshalb für jemanden ohne Code geschlossen.

## Anbieter und Discovery-Adresse

Oben steht die **Discovery-Adresse**, zum Beispiel `https://nas.example.org:5001/.well-known/openid-configuration`, und darunter der **Aussteller (Issuer)**. Die meisten Apps brauchen nur drei Angaben: diese Adresse, die Client-ID und bei vertraulichen Apps das Geheimnis. **Kopieren** legt die Adresse in die Zwischenablage.

| Hinweis oben | Bedeutung |
|---|---|
| *Der Anmeldedienst ist aus* | In der Konfiguration ist kein Issuer eingetragen. Apps lassen sich schon vorbereiten; sie funktionieren, sobald der Issuer eingetragen und das Portal neu gestartet ist. |
| *Der Anbieter läuft nicht* | Der Issuer ist gesetzt, aber der Anbieter ist nicht gestartet. Der Grund steht im Protokoll des Portals. Änderungen werden gespeichert und gelten nach einem Neustart. |

Läuft der Anbieter, gilt jede Änderung an den Apps sofort, ohne Neustart.

!!! note "Voraussetzungen"
    Die Apps holen sich Schlüssel und Token selbst über HTTPS beim Portal. Dafür braucht der Issuer-Name ein gültiges Zertifikat (siehe [Assistenten](assistenten.md#zertifikate)), und der Name muss auch aus den Containern heraus auf die NAS zeigen. Einzelheiten stehen im Admin-Handbuch.

## Eine App anlegen

**Neue App** öffnet ein Formular am rechten Rand. Das Portal prüft die Angaben schon beim Tippen.

| Feld | Hinweis |
|---|---|
| Client-ID | Wird in der App eingetragen. Buchstaben, Ziffern, `_ . -`, bis 64 Zeichen. Lässt sich später nicht mehr ändern. |
| Name | Steht auf der Anmeldeseite, zum Beispiel *Immich*. |
| Art der App | *Vertraulich* oder *Öffentlich*, siehe unten. |
| PKCE verlangen | Die App muss eine PKCE-Prüfsumme (S256) mitschicken. |
| Rücksprungadressen | Wohin das Portal den Browser nach der Anmeldung zurückschickt, eine je Zeile. |
| Erlaubte Gruppen | Wer die App benutzen darf. |
| Adressen nach dem Abmelden | Unter *Erweitert*, optional. |

**App anlegen** speichert. Bei einer vertraulichen App erscheint danach das Geheimnis (siehe unten).

### Vertraulich oder öffentlich

- **Vertraulich** (empfohlen): Die App läuft auf einem Server und kann ein Geheimnis aufbewahren, etwa Immich, Paperless oder Home Assistant. Sie meldet sich beim Portal mit Client-ID und Geheimnis.
- **Öffentlich:** Die App kann kein Geheimnis aufbewahren, weil sie beim Benutzer läuft: ein Kommandozeilenwerkzeug, ein Programm auf Rechner oder Handy, ein Entwicklungsserver. Sie bekommt kein Geheimnis; dafür ist PKCE Pflicht. In der App bleibt das Feld für das Client-Geheimnis leer, als Anmeldemethode am Token-Endpunkt gilt `none`.

### PKCE

PKCE schützt davor, dass jemand einen abgefangenen Anmeldecode einlöst. Das Portal prüft PKCE immer, wenn die App es mitschickt; **PKCE verlangen** lehnt Apps ab, die es nicht tun. Bei öffentlichen Apps ist der Schalter immer an. Bei vertraulichen Apps einschalten, wenn die App es kann (Paperless zum Beispiel mit `OAUTH_PKCE_ENABLED`).

### Rücksprungadressen

Eine Adresse je Zeile, genau so, wie die App sie schickt; die App nennt sie meist in ihrer Anleitung zu OIDC. Das Portal schickt den Browser nur an eine eingetragene Adresse zurück.

- `https` ist Pflicht, außer im Heimnetz: Namen ohne Punkt (`nas1`), `.local`, `.fritz.box` und private IP-Adressen dürfen auch `http` verwenden.
- Handy-Apps verwenden ein eigenes Schema, zum Beispiel `app.immich:///oauth-callback`.
- Keine Leerzeichen, kein `#`, keine Adresse doppelt. Fehler zeigt das Formular mit der Zeilennummer.

### Muster

Für eigene Projekte auf wechselnden Ports oder unter mehreren Unterdomains darf eine Adresse Muster enthalten. Die App bekommt in der Liste dann das Etikett *Muster*.

| Muster | passt auf |
|---|---|
| `:*` als Port | jeden Port, zum Beispiel `https://nas.example.org:*/callback` |
| `*.` am Anfang des Namens | Unterdomains; dahinter müssen mindestens zwei Namensteile stehen, `*.de` geht also nicht |
| `/*` am Ende | diesen Pfad und alles darunter |
| `http://localhost/…` ohne Port | jeden Port auf diesem Rechner |

`*` an anderen Stellen lehnt das Formular ab. Muster sind bequem, aber weniger streng: Für Apps im Dauerbetrieb besser genaue Adressen eintragen.

### Erlaubte Gruppen

Nur Mitglieder einer angehakten Gruppe dürfen die App benutzen. Ist keine angehakt, dürfen alle, die sich im Portal anmelden dürfen. Eine angehakte Gruppe, die es auf der NAS nicht (mehr) gibt, trägt das Etikett *unbekannte Gruppe*. Wird jemand abgelehnt, meldet die App meist *access denied*.

## Das Geheimnis

Das Geheimnis einer vertraulichen App zeigt das Portal **nur ein einziges Mal**, direkt nach dem Anlegen bzw. nach **Neues Geheimnis erzeugen**, zusammen mit der Client-ID und der Discovery-Adresse. Trag es gleich in der App ein und bestätige mit **Ich habe es eingetragen**. Als Anmeldemethode am Token-Endpunkt kann die App `client_secret_basic` oder `client_secret_post` verwenden.

- Später lässt es sich nicht mehr anzeigen, nur durch ein neues ersetzen.
- Ein neues Geheimnis gilt sofort: Bis die App das neue hat, kann sie niemanden anmelden.
- Fehlt die Geheimnis-Datei auf der NAS, steht in der Liste *Geheimnis fehlt*. Dann ein neues erzeugen.

## Ändern und löschen

Ein Klick auf eine App öffnet sie zum Bearbeiten. Die Liste zeigt je App Art, PKCE, Gruppen und Zahl der Rücksprungadressen; *Nicht aktiv* heißt, dass der laufende Anbieter die App nicht verwenden kann.

**App löschen** beendet die Anmeldung über diese App sofort; zur Bestätigung tippst du die Client-ID ein. Die Geheimnis-Datei wird entfernt, eine Kopie bleibt in der Sicherung. Zusätzliche Claims, die nur in der Konfigurationsdatei stehen, bleiben bei jeder Änderung erhalten.

Jede Änderung steht mit deinem Namen im Änderungsprotokoll.

## Wer darf was

Der Reiter **Wer darf was** zeigt eine Tabelle: in den Zeilen die Konten, in den Spalten die Apps. Jede Zelle sagt *erlaubt*, *nicht erlaubt* oder *braucht Code, keiner eingerichtet*. Die Spalte *Einmalcode eingerichtet* zeigt, wer schon einen zweiten Faktor hat. Die Tabelle ändert nichts; die Regeln stellst du je App im Reiter **Apps** ein. Normale Nutzer sind in der Tabelle markiert; sie bekommen nur bei Apps ein Häkchen, die sie nennen (und nur, solange der Hauptschalter an ist).

## Einzelne Benutzer und den zweiten Faktor je App festlegen

Beim Bearbeiten einer App im Reiter **Apps** gibt es zwei Felder, die zu den erlaubten Gruppen hinzukommen:

1. **Einzelne Benutzer:** Anmeldenamen, durch Komma getrennt, die die App zusätzlich benutzen dürfen, auch ohne Mitglied einer Gruppe zu sein. Unter dem Feld werden die gewöhnlichen Konten als Knöpfe angeboten: anklicken zum Hinzufügen. So lässt du auch ein Familienmitglied die App nutzen.
2. **Zweiter Faktor** je Netz (siehe [Anmeldung und Sicherheit](konto.md)):
   - *Nicht zusätzlich*: Passwort genügt.
   - *Nur bei Anmeldung aus …*: Der Einmalcode wird nur verlangt, wenn die Anmeldung aus den angehakten Netzen (Heimnetz, Tunnel, Internet) kommt. Praktisch: im Heimnetz ohne Code, aus dem Internet mit.
   - *Immer*: Der Einmalcode wird bei jeder Anmeldung an dieser App abgefragt. Ein „vertrauter Browser“ ersetzt ihn hier nicht.

3. **Speichern.**

Hat jemand noch keinen Einmalcode eingerichtet, sagt die Matrix das; er muss ihn zuerst unter *Konto* einrichten, sonst kommt er nicht in die App. Wird die Regel geändert, melden sich alle an dieser App neu an.

## Wenn etwas nicht klappt

- **Die App meldet „access denied“:** Der Benutzer ist weder in einer erlaubten Gruppe noch bei *Einzelne Benutzer* eingetragen, oder sein Konto ist gesperrt. Die Tabelle *Wer darf was* zeigt es.
- **Der Code wird verlangt, aber der Benutzer hat keinen:** Unter *Konto* den Einmalcode einrichten oder die Regel auf *Nicht zusätzlich* stellen.
- **Die App bekommt kein Geheimnis mehr akzeptiert:** Nach *Neues Geheimnis erzeugen* gilt nur das neue; in der App eintragen.
- **Der Anbieter läuft nicht (Hinweis oben):** Der Administrator trägt den Issuer ein oder startet das Portal neu; die Gründe stehen im Protokoll.
