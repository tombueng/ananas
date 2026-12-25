# Gateway

![Gateway](../bilder/de/dark/gateway.webp)

Das Gateway ist die Eingangstür für deine Apps und VMs. Es besteht aus nginx, einem Webserver, der vor den Apps steht. Er bietet HTTPS an, lässt nur bestimmte Netze herein, begrenzt Anfragen und zeigt eine Fehlerseite, wenn eine App gerade nicht läuft. Du findest es unter **Apps → Gateway**. Die Technik steht im Admin-Handbuch unter *App-Gateway*.

Apps aus dem [Katalog](katalog.md) liegen danach nur noch auf `127.0.0.1` und sind allein über das Gateway erreichbar. Die Adresse ändert sich dabei von `http://` auf `https://`; die Portnummer bleibt.

## Warum bei Apps „App-Gateway“ steht

Im Katalog steht bei manchen Apps, ihre automatische Einrichtung der Anmeldung (SSO) hänge am App-Gateway. Gemeint ist dieses nginx vor der App: Manche Apps nehmen die Anmeldung über das Portal nur über eine HTTPS-Adresse an. Das Portal kann sie deshalb erst einrichten, wenn die App hinter dem Gateway liegt. Ohne Gateway gilt die lokale Anmeldung der App.

## Eine App hinter das Gateway stellen

1. Auf der Seite **Gateway** bei der App **Zugang…** wählen (oder im [Katalog](katalog.md) auf der Karte der App).
2. Oben prüfen, ob ein gültiges **Zertifikat** angezeigt wird. Ohne Zertifikat bleibt die App auf ihrem eigenen Port. Zertifikate holst du im [Zertifikats-Assistenten](assistenten.md#zertifikate).
3. **Wer darf zugreifen** festlegen: *Heimnetz* (Vorgabe), *Tunnelnetz (Sicherungspartner)*, *Internet* und weitere Netze als CIDR (zum Beispiel `203.0.113.0/24`, eine je Zeile).
4. Bei Apps ohne eigene Anmeldung **Portal-Anmeldung vorschalten** einschalten: Besucher müssen sich dann zuerst am Portal anmelden.
5. Unter **Grenzwerte** bei Bedarf Anfragen pro Sekunde, gleichzeitige Verbindungen, größten Upload und Zeitlimit ändern.
6. **Gateway einschalten**, dann **Testen**. **Vorschau der nginx-Datei** zeigt vorher, was geschrieben wird.

Wer ohne das Heimnetz einstellt, bekommt eine Warnung: Du könntest dich von hier aus aussperren.

## Eine VM oder eine beliebige Adresse eintragen

1. **Adresse hinzufügen** wählen und die Art angeben: *App*, *VM*, *Stapel* oder *Adresse*.
2. Einen **Kurznamen** vergeben (a-z, 0-9, Bindestrich).
3. Bei einer VM schlägt **Vorschlag aus libvirt** die Adresse der Weboberfläche vor, etwa `192.168.1.147:8123` für Home Assistant. Gemeint ist die Weboberfläche, nicht die Konsole. Ist die VM aus, ist keine Adresse bekannt.
4. Netze und Grenzwerte wie oben einstellen und speichern.

**Modus:** *Eigener HTTPS-Port* funktioniert immer. *Per Name auf Port 443* braucht ein Zertifikat, das den Namen abdeckt; für Katalog-Apps gibt es ihn nicht.

## Vorhandene nginx-Seiten übernehmen

**Vorhandene nginx-Seiten übernehmen** liest die aktiven nginx-Seiten der NAS und schlägt sie als Dienste vor. Das Ansehen ändert nichts. Mit **Übernehmen** entsteht ein Gateway-Dienst. Die alte Seite musst du vorher abschalten, wenn sie denselben Port benutzt. Steht dort *nicht übernehmbar*, passt die Seite nicht zum Schema (zum Beispiel mehrere Ziele).

## Die Fehlerseite

Läuft eine App nicht, zeigt das Gateway statt einer kahlen Fehlermeldung eine eigene Seite. Sie nennt den Zustand: *läuft*, *startet*, *gestoppt*, *Port zu* oder *nicht erreichbar*. Unter *Zusatzzeile auf der Fehlerseite* kannst du einen Satz ergänzen, etwa wen man anrufen soll.

## Direktzugriff auf VMs sperren

Eine VM an der Brücke ist im Heimnetz auch direkt erreichbar und umgeht dann das Gateway. Der Schalter **Direktzugriff auf den Webport der VM sperren** hält andere Rechner davon ab; nur die NAS selbst und nginx kommen noch durch.

1. Beim VM-Dienst den Schalter einschalten und speichern.
2. Unten im Abschnitt **Direktzugriff auf VMs sperren** die Regeln ansehen und **Regeln laden (Rückfall in 90 s)** wählen.
3. Prüfen, ob die VM über das Gateway noch geht, und **Regeln behalten** wählen. Sonst nimmt die NAS die Regeln nach 90 Sekunden von selbst zurück. **Zurücknehmen** geht jederzeit.

Handy-Apps, die die Direktadresse benutzen, funktionieren nach dem Sperren nicht mehr. Stelle sie auf die Gateway-Adresse um.

## Wenn etwas nicht klappt

- **Die Seite sagt, das Gateway sei nicht verfügbar:** Auf diesem Gerät fehlt nginx oder ein Zertifikat (zum Beispiel auf der DS213j). Die Apps bleiben auf ihren direkten Ports.
- **Die App ist nach dem Einschalten nicht mehr erreichbar:** Nimm die neue Adresse mit `https://`. Prüfe, ob dein Netz bei *Wer darf zugreifen* angehakt ist. Mit **Gateway ausschalten** geht die App zurück auf den eigenen Port.
- **Der Browser warnt vor dem Zertifikat:** Das Zertifikat deckt den Namen nicht ab, unter dem du die NAS aufrufst. Prüfe den Namen im Zertifikats-Assistenten.
- **Nach dem Sperren geht die VM nicht mehr:** Nichts tun und 90 Sekunden warten, dann sind die Regeln wieder weg. Oder **Zurücknehmen**.
