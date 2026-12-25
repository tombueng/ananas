# Passkeys (WebAuthn)

Ein **Passkey** ist ein Schlüsselpaar in einem Gerät (Windows Hello, Touch ID, Android), einem Passwortmanager oder einem Sicherheitsschlüssel (YubiKey u. a.). Der private Teil verlässt das Gerät nie; das Portal kennt nur den öffentlichen Teil. Freigegeben wird er mit Fingerabdruck, Gesicht, PIN oder durch Berühren.

Das Portal kann Passkeys auf zwei Arten verwenden:

| Weg | Ablauf | Zählt als |
|---|---|---|
| **Zweiter Faktor** | Passwort richtig → statt des Einmalcodes den Passkey bestätigen | zwei Faktoren (Passwort + Besitz des Schlüssels), auch ohne PIN/Fingerabdruck |
| **Anmeldung ohne Passwort** | „Mit Passkey anmelden“ auf der Anmeldeseite | zwei Faktoren, **aber nur mit Benutzerprüfung** (PIN, Fingerabdruck, Gesicht). Ein Passkey, der nur berührt wird, ersetzt das Passwort nicht (Fehler `passkey_needs_uv`) |

Alles ist **aus**, solange `[auth] passkeys = false` (Vorgabe) steht. Ohne den Schalter ändert sich an Anmeldung, Oberfläche und Dateien nichts.

## Voraussetzungen

1. **Gültiges HTTPS-Zertifikat und ein Rechnername.** Browser lassen Passkeys nur in einem „sicheren Kontext“ zu und binden sie an eine **Relying-Party-ID** (RP-ID, ein Rechnername, nie eine IP-Adresse). Mit dem selbstsignierten Zertifikat und `https://192.168.1.52:5001` geht es nicht. Das Zertifikat muss für den Namen gültig sein (siehe [Zertifikat](index.md#zertifikat)).
2. **Immer derselbe Name.** Ein Passkey, der unter `nas.example.org` angelegt wurde, funktioniert nur dort (und unter Unternamen, wenn die RP-ID die Oberdomain ist). Öffnet jemand das Portal unter einem anderen Namen, bietet die Oberfläche keine Passkeys an und sagt, unter welcher Adresse es geht.
3. Ein Browser mit WebAuthn (alle aktuellen).

## Einschalten

```toml
[auth]
passkeys = true
# "preferred" (Vorgabe): PIN/Fingerabdruck, wenn der Schlüssel es kann.
# "required": immer; Schlüssel ohne Benutzerprüfung werden abgelehnt.
passkey_user_verification = "preferred"
# Name, den der Authenticator zeigt; leer = ui.title bzw. Rechnername
passkey_rp_name = ""
```

Die RP-ID und die erlaubten Ursprünge (Origins) kommen **aus der Konfiguration, nie aus der Anfrage**:

| Wert | Vorgabe | Überschreiben mit |
|---|---|---|
| RP-ID | Rechnername von `[oidc] issuer`, sonst `[gateway] host` | `passkey_rp_id = "nas.example.org"` |
| Origins | der Issuer und `https://<RP-ID>[:Port von [server] https]` | `passkey_origins = ["https://nas.example.org:5001"]` |

Beispiel mit dem Issuer `https://nas.example.org:5001`: RP-ID `nas.example.org`, Origin `https://nas.example.org:5001`. Eine Oberdomain als RP-ID (`passkey_rp_id = "home.example.org"`) lässt Passkeys auf allen Unternamen zu, dann müssen die Origins einzeln eingetragen werden. Fehlt beides (kein Issuer, keine RP-ID), lehnt `nasportal check-config` die Datei ab.

Danach `sudo systemctl restart nasportal nasportal-helper`. Beim Start steht im Log `passkeys: relying party …`.

!!! warning "Die RP-ID später ändern"
    Alle bisherigen Passkeys sind dann wertlos (sie gehören zur alten RP-ID). Wiederherstellung: `sudo nasportal passkey-reset <user>` und neu anlegen.

## Benutzung

**Anlegen:** *Konto → Passkeys → Passkey hinzufügen*, Namen vergeben, dem Dialog des Browsers folgen. Bis zu 10 je Benutzer. Die Liste zeigt Name, Anlage, letzte Nutzung und ob der Passkey „synchronisiert“ ist (Passwortmanager/Cloud-Konto kopiert ihn auf andere Geräte).

**Ab dem ersten Passkey** fragt die Passwortanmeldung als zweiten Schritt nach dem Passkey (oder, falls eingerichtet, nach dem Einmalcode). Das Anlegen beendet alle anderen Sitzungen, die nur mit dem Passwort geöffnet wurden.

**Anmelden ohne Passwort:** Auf der Anmeldeseite „Mit Passkey anmelden“. Mit eingetipptem Benutzernamen bietet der Browser dessen Passkeys an; ohne Namen zeigt er die gespeicherten („auffindbare“ Passkeys, `residentKey` bevorzugt). Ob ein Benutzername existiert, verrät die Antwort nicht.

**Umbenennen und Löschen:** Anlegen und Löschen verlangen das Passwort, außer die Anmeldung ist weniger als 5 Minuten her (eine gestohlene Sitzung soll sich keinen eigenen Passkey anlegen können). Beim Löschen enden alle anderen Sitzungen des Kontos.

## Zusammenspiel mit den übrigen Regeln

| Regel | Wirkung |
|---|---|
| Herkunft ([Herkunftsregeln](../architecture/security.md#herkunftsregeln)) | gilt unverändert, auch für Passkey-Anmeldungen |
| `admin_groups`, gesperrt, abgelaufen | werden nach dem Passkey geprüft; abgelehnte Konten sehen nur „Passkey nicht akzeptiert“ |
| `totp_required_groups` | Ein Passkey **erfüllt** die Pflicht für den zweiten Faktor: Mitglieder ohne TOTP dürfen auf der Einrichtungsseite stattdessen einen Passkey anlegen. Den letzten Passkey (ohne TOTP) kann ein Mitglied nicht löschen |
| Ratenbegrenzung | Fehlversuche zählen in dieselbe Sperre je IP wie Passwörter; das Anfordern von Challenges ist zusätzlich je IP begrenzt |
| OIDC (`amr`) | Passkey ohne Passwort: `["hwk","user","mfa"]`; Passwort + Passkey: `["pwd","hwk","user","mfa"]` (RFC 8176) |
| OIDC `mfa = always`/`from_origins` | verlangt `otp` **oder** `mfa`, also einen Einmalcode oder einen Passkey als zweiten Faktor (UV bei Anmeldung ohne Passwort) |
| Vertraute Geräte | unverändert (entstehen nur nach einem Einmalcode) |
| Audit-Log | `passkey.add`, `passkey.rename`, `passkey.remove`, `passkey.reset` und Anmeldungen als `login` mit `factor: passkey`; nie Signaturen oder Browserdaten |

## Wenn das Gerät weg ist

* **Zwei Passkeys anlegen** (z. B. Laptop und Sicherheitsschlüssel) und/oder **zusätzlich TOTP** mit Wiederherstellungscodes einrichten. Hat das Konto TOTP, kann man sich bei verlorenem Passkey mit Passwort + Einmalcode (oder Wiederherstellungscode) anmelden und den Passkey dann löschen.
* Nur Passkeys und alle verloren: auf der NAS `sudo nasportal passkey-reset <user>` (entfernt alle Passkeys des Benutzers, Eintrag `passkey.reset` mit `SUDO_USER`). Danach genügt das Passwort wieder. TOTP bleibt davon unberührt (`totp-reset` ist der eigene Befehl).
* Ein anderer Administrator kann Passkeys eines Kontos über die Oberfläche **nicht** entfernen; das geht nur auf der Konsole.

## Sicherheit in Kürze

* Die gesamte Prüfung läuft im Root-Helfer: Challenge (32 Zufallsbytes, einmalig, 3 Minuten, auch ein fehlgeschlagener Versuch verbraucht sie), Origin, RP-ID-Hash, Benutzeranwesenheit, optional Benutzerprüfung, Signatur und Signaturzähler (muss wachsen; ein Rücksprung verweigert die Anmeldung und steht im Audit-Log als möglicher Klon). Der Web-Dienst reicht nur durch.
* Nur Attestation `none`; Algorithmen ES256, EdDSA und RS256. Die Implementierung ist eigener Code (`internal/webauthn`, ca. 600 Zeilen, ohne neue Abhängigkeit, ca. 80 KB im Programm; `go-webauthn` liegt nicht im Modulcache und brächte viele Pakete mit).
* Ablage: `/etc/nasportal/totp/passkeys/<user>.json` (Ordner 0700, Datei 0600, root, atomar geschrieben): Credential-ID, öffentlicher Schlüssel, Zähler, Name, Zeitstempel. Keine Geheimnisse.
* Nicht umgesetzt: Attestation-Prüfung (Hersteller des Schlüssels), Erweiterungen, Verwaltung der Passkeys eines Benutzers durch andere Administratoren.

## Fehlersuche

| Meldung / Verhalten | Ursache |
|---|---|
| Die Seite zeigt „Passkeys gehen nur unter …“ | Portal unter einem Namen geöffnet, der nicht zu RP-ID/Origins passt (z. B. IP-Adresse). Unter der genannten Adresse öffnen |
| Browser meldet `SecurityError` | RP-ID passt nicht zum Host, oder das Zertifikat ist nicht gültig |
| „Der Passkey wurde nicht akzeptiert“ | Details im Log des Portals (`passkey login failed … passkey rejected: …`): falscher Origin, abgelaufene Challenge, Signatur, Zähler |
| „… kann das Passwort nicht ersetzen“ (`passkey_needs_uv`) | Der Schlüssel hat nicht geprüft (nur Berührung). Erst Passwort, dann Passkey als zweiten Faktor; oder `passkey_user_verification = "required"` und einen anderen Schlüssel anlegen |
| Anmeldung wiederholt mit Passwort gefragt, Passkey fehlt | Das Konto hat Passkeys, aber der Browser/die Adresse kann sie nicht: Adresse wechseln. Das Portal fällt nie auf „nur Passwort“ zurück |
