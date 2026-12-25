// Texts of the sign-in origin per user (users page) and of the tunnel
// exposure (backup partner page). English is the base language, German the
// translation. tz('key', {n}) works like t().
import { i18n } from './i18n.svelte.js';

const en = {
  // ---- sign-in origin per user
  'hz.titel': 'Sign in allowed from',
  'hz.intro':
    'The portal – and with it the apps that sign in through the portal – lets a user in only from the networks ticked here. A refused sign-in looks like a wrong password; it is written to the audit log with user, address and network. A running session ends as soon as it is used from a network that is not allowed.',
  'hz.lan': 'Home network',
  'hz.lan.h': 'Devices at home (Wi-Fi and cable on the router) and the apps on the NAS itself.',
  'hz.tunnel': 'Tunnel',
  'hz.tunnel.h':
    'The other NAS at the end of the backup tunnel and whatever it passes on. Works only if “Access from the tunnel network” lets the portal through (Backup partner).',
  'hz.internet': 'Internet',
  'hz.internet.h': 'Every other address. Allow it only for accounts that need it, and only with two-factor login.',
  'hz.kurz.lan': 'Home',
  'hz.kurz.tunnel': 'Tunnel',
  'hz.kurz.internet': 'Internet',
  'hz.ausnahmen': 'Fixed addresses',
  'hz.ausnahmen.h': 'One per line: an address or a network (e.g. 203.0.113.5 or 203.0.113.0/24). They may always sign in, whatever network they belong to.',
  'hz.ausnahmen.fehler': '“{z}” is not an address or network (CIDR)',
  'hz.jetzt.lan': 'You are in the home network right now ({a}).',
  'hz.jetzt.tunnel': 'You are coming through the tunnel right now ({a}).',
  'hz.jetzt.internet': 'You are coming from the internet right now ({a}).',
  'hz.jetzt.neben': 'Your own session',
  'hz.warn.selbst': 'You would lock yourself out: you are in the {k} right now, and this account would no longer be allowed from there.',
  'hz.warn.keine': 'Tick at least one network or enter a fixed address – otherwise nobody can sign in with this account.',
  'hz.warn.lan': 'Keep the home network for at least one active administrator, otherwise nobody can sign in at home any more.',
  'hz.warn.internet': 'The internet is open for this account: use a long password and two-factor login.',
  'hz.alle': 'Everywhere (as before)',
  'hz.alle.d': 'No rule has been saved for this account yet: it can sign in from everywhere, as before the rule existed. Saving a rule changes that.',
  'hz.speichern': 'Save',
  'hz.gespeichert': 'Sign-in origin of {u} saved',
  'hz.notfall': 'If nobody can sign in any more: on the NAS as root run “nasportal zugang-zuruecksetzen {u}” – the user may then sign in from everywhere again.',
  'hz.spalte': 'Sign in from',
  'hz.filter': 'Origin',
  'hz.filter.alle': 'Any origin',
  'hz.filter.lan': 'Home network allowed',
  'hz.filter.tunnel': 'Tunnel allowed',
  'hz.filter.internet': 'Internet allowed',
  'hz.filter.keine': 'No rule yet',
  'hz.ausnahmen.kurz': '+{n} address | +{n} addresses',
  'hz.alle.kurz': 'everywhere',
  'hz.vorgabe': 'New users',
  'hz.vorgabe.d': 'Where newly created users may sign in from. Existing users keep their rule.',
  'hz.vorgabe.gespeichert': 'Default for new users saved',
  'hz.vorgabe.aendern': 'Change default',
  'hz.vorgabe.aktuell': 'New users may sign in from: {l}',
  'hz.vorgabe.ausnahmen': 'plus fixed addresses',

  // ---- tunnel exposure
  'tz.titel': 'Access from the tunnel network',
  'tz.intro':
    'How far the other NAS at the end of the backup tunnel reaches into this station. The default is today’s state: only what the backup needs.',
  'tz.wer':
    'At the other end is the other NAS of yours ({peer}). Whoever takes it over – by theft, a hack or a lost key – gets exactly what the level here allows, and with the higher levels that is more: a stranger could then try passwords on the portal and the apps, or reach everything in this station.',
  'tz.aktuell': 'Current level',
  'tz.stufe.nur_sicherung': 'Backup only',
  'tz.stufe.nur_sicherung.d':
    'Today’s state. The other NAS reaches only what the fixed firewall rules allow: the backup (SSH/SFTP of the backup account), the package source and ping. Nothing else.',
  'tz.stufe.portal_und_apps': 'Portal and apps',
  'tz.stufe.portal_und_apps.d':
    'Additionally the HTTPS pages of the portal (port {p}) and the apps (ports {a}). Not Samba, not SSH. Users still need a password – and the rule “Tunnel” in their sign-in origin.',
  'tz.stufe.alles': 'Whole station',
  'tz.stufe.alles.d':
    'Like a device in the home network: every service of this station answers, except the blocked ports ({g}). SSH still follows its own rules (only the backup account); there is no way into the home network behind the station.',
  'tz.gesperrt.keine': 'none blocked',
  'tz.keine.apps': 'none set',
  'tz.peer': 'Other end',
  'tz.regeln': 'Rules in the firewall',
  'tz.regeln.leer': 'No extra rules – only the fixed ones apply.',
  'tz.datei': 'File: {f}, chain {k} in {t}',
  'tz.waehlen': 'Choose level',
  'tz.vorschau': 'Check and change…',
  'tz.dlg.titel': 'Change to “{s}”',
  'tz.dlg.regeln': 'These rules will be loaded',
  'tz.dlg.ablauf':
    'The rules are checked first (nft -c), then loaded in one step. You then have {s} seconds to test and confirm; without confirmation they are taken back automatically, also after a restart.',
  'tz.dlg.tunnel': 'You are using the tunnel right now. Confirm from the tunnel as well – otherwise the change is rolled back.',
  'tz.dlg.verstanden': 'I know that the other NAS reaches more with this level.',
  'tz.dlg.anwenden': 'Load now',
  'tz.hoeher.warnung.portal_und_apps':
    'Whoever takes over the other NAS can then reach the sign-in pages of the portal and the apps (not Samba, not SSH).',
  'tz.hoeher.warnung.alles':
    'Whoever takes over the other NAS then reaches every service of this station like a device in the home network – Samba, Home Assistant, Paperless … Only the blocked ports stay closed.',
  'tz.ausstehend.titel': 'Waiting for your confirmation',
  'tz.ausstehend.text': 'Level “{s}” is active. Test it (from the other NAS), then confirm. Rollback to “{a}” in {z}.',
  'tz.ausstehend.von': 'Started by {u}.',
  'tz.ausstehend.ohnetoken': 'This page lost the confirmation code (reloaded). Roll back, then apply again.',
  'tz.bestaetigen': 'Confirm',
  'tz.zuruecknehmen': 'Roll back now',
  'tz.bestaetigt': 'Level “{s}” confirmed',
  'tz.zurueckgenommen': 'Change rolled back',
  'tz.angewendet': 'Level “{s}” is active – please confirm',
  'tz.nichtverfuegbar': 'The tunnel network cannot be set here',
  'tz.nichtverfuegbar.d': 'The firewall is not prepared (hw/tunnel/README.md): {e}',
  'tz.bleibt': 'Nothing changes on the stations by merely looking at this page.',
  'tz.sek': '{n} s',

  // ---- tunnel exposure: states and errors in plain words
  'tz.np.titel': 'The tunnel access is not set up yet',
  'tz.np.text':
    'This station still has the older tunnel firewall, which lacks one small piece for this setting. Nothing is broken, and the backup keeps running as usual. “Set up now” adds the missing piece.',
  'tz.np.wirkung': 'An additional, initially empty chain of rules is created. Existing rules and the running backup stay unchanged.',
  'tz.np.knopf': 'Set up now',
  'tz.np.laeuft': 'Setting up …',
  'tz.np.fertig': 'The tunnel access is set up. The level is still “Backup only”.',
  'tz.np.fertig.schon': 'The tunnel access was already set up.',
  'tz.np.manuell': 'This cannot be set up from here automatically. Ask whoever installed the station, or see the technical details.',
  'tz.aus.titel': 'This setting is switched off',
  'tz.aus.text': 'The tunnel access is not configured on this station, so nothing can be changed here.',
  'tz.fehler.titel': 'The tunnel access cannot be read right now',
  'tz.fehler.text': 'Nothing was changed. Try again in a moment; if it stays like this, the technical details help whoever looks after the station.',
  'tz.technik': 'Technical details',
  'tz.err.konflikt': 'That did not work right now: another change is waiting for confirmation, or the level is already set. Nothing was changed.',
  'tz.err.ungueltig': 'The firewall did not accept the rules. Nothing was changed.',
  'tz.err.token': 'The confirmation did not match (wrong code, or the tunnel is needed to confirm). Nothing was changed.',
  'tz.err.zeit': 'Too late: the change is already being taken back.',
  'tz.err.nicht': 'This function is not available on this station.',
  'tz.err.allgemein': 'That did not work. The previous settings are still in force.',
  'hz.err.selbst': 'You would lock yourself out: the rule must allow the network you are using right now.',
  'hz.err.ungueltig': 'The rule is not valid: check the networks and the fixed addresses.',
  'hz.err.unbekannt': 'This user no longer exists.',
  'hz.err.allgemein': 'The sign-in origin could not be saved. Nothing was changed.',
};

const de = {
  'hz.titel': 'Anmelden erlaubt von',
  'hz.intro':
    'Das Portal – und damit die Apps, die sich über das Portal anmelden – lässt einen Benutzer nur aus den hier angehakten Netzen herein. Eine abgelehnte Anmeldung sieht aus wie ein falsches Passwort; sie steht mit Benutzer, Adresse und Netz im Änderungsprotokoll. Eine laufende Sitzung endet, sobald sie aus einem nicht erlaubten Netz benutzt wird.',
  'hz.lan': 'Heimnetz',
  'hz.lan.h': 'Geräte zu Hause (WLAN und Kabel am Router) und die Apps auf der NAS selbst.',
  'hz.tunnel': 'Tunnel',
  'hz.tunnel.h':
    'Die andere NAS am Ende des Sicherungstunnels und was sie weiterreicht. Wirkt nur, wenn „Zugriff aus dem Tunnelnetz“ das Portal durchlässt (Sicherungspartner).',
  'hz.internet': 'Internet',
  'hz.internet.h': 'Jede andere Adresse. Nur für Konten erlauben, die es brauchen, und nur mit Zwei-Faktor-Anmeldung.',
  'hz.kurz.lan': 'Heimnetz',
  'hz.kurz.tunnel': 'Tunnel',
  'hz.kurz.internet': 'Internet',
  'hz.ausnahmen': 'Feste Adressen',
  'hz.ausnahmen.h': 'Eine pro Zeile: Adresse oder Netz (z. B. 203.0.113.5 oder 203.0.113.0/24). Sie dürfen sich immer anmelden, egal zu welchem Netz sie gehören.',
  'hz.ausnahmen.fehler': '„{z}“ ist keine Adresse und kein Netz (CIDR)',
  'hz.jetzt.lan': 'Du bist gerade im Heimnetz ({a}).',
  'hz.jetzt.tunnel': 'Du kommst gerade durch den Tunnel ({a}).',
  'hz.jetzt.internet': 'Du kommst gerade aus dem Internet ({a}).',
  'hz.jetzt.neben': 'Deine eigene Sitzung',
  'hz.warn.selbst': 'Du würdest dich aussperren: Du bist gerade im Netz „{k}“, und dieses Konto dürfte von dort nicht mehr herein.',
  'hz.warn.keine': 'Mindestens ein Netz anhaken oder eine feste Adresse eintragen – sonst kann sich mit diesem Konto niemand mehr anmelden.',
  'hz.warn.lan': 'Das Heimnetz muss für mindestens einen aktiven Administrator erlaubt bleiben, sonst kann sich zu Hause niemand mehr anmelden.',
  'hz.warn.internet': 'Das Internet ist für dieses Konto offen: langes Passwort und Zwei-Faktor-Anmeldung verwenden.',
  'hz.alle': 'Von überall (wie bisher)',
  'hz.alle.d': 'Für dieses Konto ist noch keine Regel gespeichert: Es darf sich von überall anmelden, wie vor Einführung der Regel. Mit dem Speichern einer Regel ändert sich das.',
  'hz.speichern': 'Speichern',
  'hz.gespeichert': 'Anmeldeherkunft von {u} gespeichert',
  'hz.notfall': 'Wenn sich niemand mehr anmelden kann: auf der NAS als root „nasportal zugang-zuruecksetzen {u}“ ausführen – der Benutzer darf sich dann wieder von überall anmelden.',
  'hz.spalte': 'Anmelden von',
  'hz.filter': 'Herkunft',
  'hz.filter.alle': 'Jede Herkunft',
  'hz.filter.lan': 'Heimnetz erlaubt',
  'hz.filter.tunnel': 'Tunnel erlaubt',
  'hz.filter.internet': 'Internet erlaubt',
  'hz.filter.keine': 'Noch keine Regel',
  'hz.ausnahmen.kurz': '+{n} Adresse | +{n} Adressen',
  'hz.alle.kurz': 'überall',
  'hz.vorgabe': 'Neue Benutzer',
  'hz.vorgabe.d': 'Von wo sich neu angelegte Benutzer anmelden dürfen. Bestehende Benutzer behalten ihre Regel.',
  'hz.vorgabe.gespeichert': 'Vorgabe für neue Benutzer gespeichert',
  'hz.vorgabe.aendern': 'Vorgabe ändern',
  'hz.vorgabe.aktuell': 'Neue Benutzer dürfen sich anmelden von: {l}',
  'hz.vorgabe.ausnahmen': 'plus feste Adressen',

  'tz.titel': 'Zugriff aus dem Tunnelnetz',
  'tz.intro':
    'Wie weit die andere NAS am Ende des Sicherungstunnels in diese Station hineinreicht. Vorgabe ist der heutige Stand: nur, was die Sicherung braucht.',
  'tz.wer':
    'Am anderen Ende sitzt deine andere NAS ({peer}). Wer sie übernimmt – durch Diebstahl, einen Einbruch oder einen verlorenen Schlüssel –, bekommt genau das, was die Stufe hier erlaubt; und bei den höheren Stufen ist das mehr: Ein Fremder könnte dann Passwörter am Portal und an den Apps probieren oder alles in dieser Station erreichen.',
  'tz.aktuell': 'Aktuelle Stufe',
  'tz.stufe.nur_sicherung': 'Nur Sicherung',
  'tz.stufe.nur_sicherung.d':
    'Heutiger Stand. Die andere NAS erreicht nur, was die festen Firewall-Regeln erlauben: die Sicherung (SSH/SFTP des Sicherungskontos), die Paketquelle und Ping. Sonst nichts.',
  'tz.stufe.portal_und_apps': 'Portal und Apps',
  'tz.stufe.portal_und_apps.d':
    'Zusätzlich die HTTPS-Seiten des Portals (Port {p}) und der Apps (Ports {a}). Nicht Samba, nicht SSH. Benutzer brauchen weiter ihr Passwort – und in ihrer Anmeldeherkunft die Regel „Tunnel“.',
  'tz.stufe.alles': 'Ganze Station',
  'tz.stufe.alles.d':
    'Wie ein Gerät im Heimnetz: Jeder Dienst dieser Station antwortet, außer den gesperrten Ports ({g}). SSH folgt weiter den eigenen Regeln (nur das Sicherungskonto); ins Heimnetz hinter der Station gibt es keinen Weg.',
  'tz.gesperrt.keine': 'keine gesperrt',
  'tz.keine.apps': 'keine eingetragen',
  'tz.peer': 'Gegenstelle',
  'tz.regeln': 'Regeln in der Firewall',
  'tz.regeln.leer': 'Keine zusätzlichen Regeln – es gelten nur die festen.',
  'tz.datei': 'Datei: {f}, Kette {k} in {t}',
  'tz.waehlen': 'Stufe wählen',
  'tz.vorschau': 'Prüfen und ändern …',
  'tz.dlg.titel': 'Auf „{s}“ umstellen',
  'tz.dlg.regeln': 'Diese Regeln werden geladen',
  'tz.dlg.ablauf':
    'Die Regeln werden zuerst geprüft (nft -c) und dann in einem Schritt geladen. Danach hast du {s} Sekunden zum Testen und Bestätigen; ohne Bestätigung werden sie automatisch zurückgenommen, auch nach einem Neustart.',
  'tz.dlg.tunnel': 'Du benutzt gerade den Tunnel. Bestätige deshalb auch durch den Tunnel – sonst wird die Änderung zurückgenommen.',
  'tz.dlg.verstanden': 'Mir ist klar, dass die andere NAS mit dieser Stufe mehr erreicht.',
  'tz.dlg.anwenden': 'Jetzt laden',
  'tz.hoeher.warnung.portal_und_apps':
    'Wer die andere NAS übernimmt, erreicht dann die Anmeldeseiten des Portals und der Apps (nicht Samba, nicht SSH).',
  'tz.hoeher.warnung.alles':
    'Wer die andere NAS übernimmt, erreicht dann jeden Dienst dieser Station wie ein Gerät im Heimnetz – Samba, Home Assistant, Paperless … Nur die gesperrten Ports bleiben zu.',
  'tz.ausstehend.titel': 'Wartet auf deine Bestätigung',
  'tz.ausstehend.text': 'Stufe „{s}“ ist aktiv. Teste sie (von der anderen NAS aus) und bestätige dann. Rücknahme auf „{a}“ in {z}.',
  'tz.ausstehend.von': 'Gestartet von {u}.',
  'tz.ausstehend.ohnetoken': 'Diese Seite hat den Bestätigungscode verloren (neu geladen). Zurücknehmen und erneut anwenden.',
  'tz.bestaetigen': 'Bestätigen',
  'tz.zuruecknehmen': 'Jetzt zurücknehmen',
  'tz.bestaetigt': 'Stufe „{s}“ bestätigt',
  'tz.zurueckgenommen': 'Änderung zurückgenommen',
  'tz.angewendet': 'Stufe „{s}“ ist aktiv – bitte bestätigen',
  'tz.nichtverfuegbar': 'Das Tunnelnetz lässt sich hier nicht einstellen',
  'tz.nichtverfuegbar.d': 'Die Firewall ist nicht vorbereitet (hw/tunnel/README.md): {e}',
  'tz.bleibt': 'Allein durch das Ansehen dieser Seite ändert sich auf den Stationen nichts.',
  'tz.sek': '{n} s',

  'tz.np.titel': 'Der Tunnelzugang ist noch nicht eingerichtet',
  'tz.np.text':
    'Diese Station hat noch die ältere Tunnel-Firewall, der für diese Einstellung ein kleines Stück fehlt. Es ist nichts kaputt, und die Sicherung läuft ganz normal weiter. „Jetzt einrichten“ ergänzt das Fehlende.',
  'tz.np.wirkung': 'Es wird eine zusätzliche, zunächst leere Regelkette angelegt. Bestehende Regeln und die laufende Sicherung bleiben unverändert.',
  'tz.np.knopf': 'Jetzt einrichten',
  'tz.np.laeuft': 'Wird eingerichtet …',
  'tz.np.fertig': 'Der Tunnelzugang ist eingerichtet. Die Stufe ist weiterhin „Nur Sicherung“.',
  'tz.np.fertig.schon': 'Der Tunnelzugang war schon eingerichtet.',
  'tz.np.manuell': 'Das lässt sich hier nicht automatisch einrichten. Frag, wer die Station eingerichtet hat, oder sieh in die technischen Einzelheiten.',
  'tz.aus.titel': 'Diese Einstellung ist abgeschaltet',
  'tz.aus.text': 'Der Tunnelzugang ist auf dieser Station nicht eingerichtet, deshalb lässt sich hier nichts ändern.',
  'tz.fehler.titel': 'Der Tunnelzugang lässt sich gerade nicht abfragen',
  'tz.fehler.text': 'Es wurde nichts geändert. Versuche es gleich noch einmal; bleibt es so, helfen die technischen Einzelheiten dem, der die Station betreut.',
  'tz.technik': 'Technische Einzelheiten',
  'tz.err.konflikt': 'Das ging gerade nicht: Es wartet schon eine andere Änderung auf Bestätigung, oder die Stufe gilt bereits. Es wurde nichts geändert.',
  'tz.err.ungueltig': 'Die Firewall hat die Regeln nicht angenommen. Es wurde nichts geändert.',
  'tz.err.token': 'Die Bestätigung hat nicht gepasst (falscher Code, oder sie muss durch den Tunnel erfolgen). Es wurde nichts geändert.',
  'tz.err.zeit': 'Zu spät: Die Änderung wird schon zurückgenommen.',
  'tz.err.nicht': 'Diese Funktion gibt es auf dieser Station nicht.',
  'tz.err.allgemein': 'Das hat nicht geklappt. Die bisherigen Einstellungen gelten weiter.',
  'hz.err.selbst': 'Du würdest dich aussperren: Die Regel muss das Netz erlauben, das du gerade benutzt.',
  'hz.err.ungueltig': 'Die Regel ist nicht gültig: Netze und feste Adressen prüfen.',
  'hz.err.unbekannt': 'Diesen Benutzer gibt es nicht mehr.',
  'hz.err.allgemein': 'Die Anmeldeherkunft konnte nicht gespeichert werden. Es wurde nichts geändert.',
};

export function tz(key, params) {
  let s = (i18n.lang === 'de' ? de[key] : en[key]) ?? en[key] ?? key;
  if (s.includes(' | ')) {
    const [one, many] = s.split(' | ');
    s = params && params.n === 1 ? one : many;
  }
  if (params) s = s.replace(/\{(\w+)\}/g, (m, k) => (params[k] !== undefined ? String(params[k]) : m));
  return s;
}

export const KLASSEN = ['lan', 'tunnel', 'internet'];

// Friendly text for a failed request of the tunnel area (the raw message
// belongs only into the fold-out "technical details").
export function tunnelFehler(e) {
  const st = e?.status;
  const text =
    st === 409 ? tz('tz.err.konflikt') : st === 400 ? tz('tz.err.ungueltig') : st === 401 || st === 403 ? tz('tz.err.token')
    : st === 503 ? tz('tz.err.nicht') : tz('tz.err.allgemein');
  return { text: e?.message && /too late/i.test(e.message) ? tz('tz.err.zeit') : text, technik: [st, e?.code, e?.message].filter(Boolean).join(' · ') };
}

// Friendly text for a failed save of a sign-in origin rule.
export function herkunftFehler(e) {
  if (e?.code === 'selbstaussperrung') return tz('hz.err.selbst');
  if (e?.status === 409) return tz('hz.warn.lan');
  if (e?.status === 400) return tz('hz.err.ungueltig');
  if (e?.status === 404) return tz('hz.err.unbekannt');
  return tz('hz.err.allgemein');
}
