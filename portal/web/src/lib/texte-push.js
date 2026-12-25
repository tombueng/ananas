// Texts of the web push settings ("Notifications on this device"). English is
// the base language, German the translation. tp('key', {n}) like t().
import { i18n } from './i18n.svelte.js';

const en = {
  'tp.title': 'Notifications on this device',
  'tp.intro': 'Pulse messages (title and level only, no details) as a push notification on this phone or computer, even when the portal is closed.',
  'tp.unsupported': 'This browser cannot show push notifications. On an iPhone or iPad the portal must be added to the home screen first (iOS 16.4 or later).',
  'tp.insecure': 'Push needs HTTPS with a valid certificate. With a self-signed certificate the browser refuses the service worker.',
  'tp.noworker': 'The service worker is not running yet. Reload the page; it only starts on HTTPS (or localhost) in the built portal.',
  'tp.denied': 'Notifications are blocked for this site. Allow them in the browser settings for the site, then switch on again.',
  'tp.toggle': 'Notify this device',
  'tp.toggle.hint': 'Asks the browser for permission the first time.',
  'tp.level': 'Notify from',
  'tp.level.info': 'everything (information and up)',
  'tp.level.warn': 'warnings and critical (and all-clear)',
  'tp.level.critical': 'critical only',
  'tp.test': 'Send test message',
  'tp.testing': 'Sending...',
  'tp.test.ok': 'Test message sent. It should appear in a moment.',
  'tp.test.fail': 'The push service refused the message: {e}',
  'tp.test.gone': 'The push service no longer knows this device. Switch notifications off and on again.',
  'tp.on': 'Notifications switched on for this device.',
  'tp.off': 'Notifications switched off for this device.',
  'tp.saved': 'Saved.',
  'tp.devices': 'Your devices',
  'tp.devices.none': 'No device is subscribed yet.',
  'tp.this': 'this device',
  'tp.remove': 'Remove',
  'tp.removed': 'Device removed.',
  'tp.lastok': 'last delivered {t}',
  'tp.never': 'nothing delivered yet',
  'tp.lasterr': 'last error: {e}',
  'tp.hook': 'Pulse hands its messages to the portal through the webhook channel; see the guide "Mobile app and quick status".',
  'tp.err': 'Could not load the push settings.',
};

const de = {
  'tp.title': 'Benachrichtigungen auf diesem Gerät',
  'tp.intro': 'Pulse-Meldungen (nur Titel und Stufe, keine Einzelheiten) als Push-Benachrichtigung auf diesem Handy oder Rechner, auch wenn das Portal geschlossen ist.',
  'tp.unsupported': 'Dieser Browser kann keine Push-Benachrichtigungen zeigen. Auf iPhone und iPad muss das Portal zuerst zum Home-Bildschirm hinzugefügt werden (ab iOS 16.4).',
  'tp.insecure': 'Push braucht HTTPS mit gültigem Zertifikat. Bei einem selbstsignierten Zertifikat verweigert der Browser den Service Worker.',
  'tp.noworker': 'Der Service Worker läuft noch nicht. Seite neu laden; er startet nur über HTTPS (oder localhost) im gebauten Portal.',
  'tp.denied': 'Benachrichtigungen sind für diese Seite gesperrt. In den Website-Einstellungen des Browsers erlauben, dann erneut einschalten.',
  'tp.toggle': 'Dieses Gerät benachrichtigen',
  'tp.toggle.hint': 'Beim ersten Mal fragt der Browser nach der Erlaubnis.',
  'tp.level': 'Benachrichtigen ab',
  'tp.level.info': 'allem (Information und höher)',
  'tp.level.warn': 'Warnungen und Kritischem (und Entwarnungen)',
  'tp.level.critical': 'nur Kritischem',
  'tp.test': 'Testnachricht senden',
  'tp.testing': 'Sende ...',
  'tp.test.ok': 'Testnachricht gesendet. Sie sollte gleich erscheinen.',
  'tp.test.fail': 'Der Push-Dienst hat die Nachricht abgelehnt: {e}',
  'tp.test.gone': 'Der Push-Dienst kennt dieses Gerät nicht mehr. Benachrichtigungen aus- und wieder einschalten.',
  'tp.on': 'Benachrichtigungen für dieses Gerät eingeschaltet.',
  'tp.off': 'Benachrichtigungen für dieses Gerät ausgeschaltet.',
  'tp.saved': 'Gespeichert.',
  'tp.devices': 'Ihre Geräte',
  'tp.devices.none': 'Noch kein Gerät angemeldet.',
  'tp.this': 'dieses Gerät',
  'tp.remove': 'Entfernen',
  'tp.removed': 'Gerät entfernt.',
  'tp.lastok': 'zuletzt zugestellt {t}',
  'tp.never': 'noch nichts zugestellt',
  'tp.lasterr': 'letzter Fehler: {e}',
  'tp.hook': 'Pulse gibt seine Meldungen über den Webhook-Kanal an das Portal weiter; siehe Anleitung „Handy-App und Schnellstatus“.',
  'tp.err': 'Die Push-Einstellungen konnten nicht geladen werden.',
};

export function tp(key, params) {
  let s = (i18n.lang === 'de' ? de[key] : en[key]) ?? en[key] ?? key;
  if (params) s = s.replace(/\{(\w+)\}/g, (m, k) => (params[k] !== undefined ? String(params[k]) : m));
  return s;
}
