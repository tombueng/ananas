// Data of the history service (/api/chronik/…): loading with a refresh whose
// pace follows what is happening, and small helpers.
import { api, poll } from './api.js';
import { locale } from './i18n.svelte.js';
import { relTime } from './format.js';

// chronikDaten(path | () => path, () => ms): reloads when the path changes
// and every ms while the tab is visible. data.available === false means the
// service is not there. Call during component initialisation.
export function chronikDaten(pfad, takt = () => 60_000) {
  const r = $state({ data: null, error: null, loading: true, stand: 0 });
  let lauf = 0;
  const weg = () => (typeof pfad === 'function' ? pfad() : pfad);
  async function laden(p = weg()) {
    if (!p) return;
    const nr = ++lauf;
    try {
      const d = await api(p);
      if (nr !== lauf) return;
      r.data = d;
      r.error = null;
      r.stand = Date.now() / 1000;
    } catch (e) {
      if (nr === lauf) r.error = e;
    } finally {
      if (nr === lauf) r.loading = false;
    }
  }
  r.reload = () => laden();
  $effect(() => {
    const p = weg();
    laden(p);
  });
  $effect(() => {
    const ms = takt();
    return poll(() => laden(), ms);
  });
  return r;
}

export function punkteUrl(namen, von, schritt = 0) {
  const q = new URLSearchParams();
  for (const n of namen) q.append('series', n);
  q.set('from', String(Math.floor(von)));
  q.set('step', String(schritt));
  return '/api/chronik/points?' + q;
}

// whether a finished or planned source entry means the folder
export function gleicheQuelle(ordner, quelle) {
  if (!quelle) return false;
  const a = ordner.replace(/\/+$/, '');
  const b = quelle.replace(/\/+$/, '');
  return a === b || a.endsWith('/' + b) || b.endsWith(':' + a);
}

// "today, 02:00", "yesterday, 02:00" or date and time
export function wannText(unix) {
  if (!unix) return '–';
  const d = new Date(unix * 1000);
  const heute = new Date();
  const tage = Math.round((new Date(d.getFullYear(), d.getMonth(), d.getDate()) - new Date(heute.getFullYear(), heute.getMonth(), heute.getDate())) / 86400000);
  const uhr = d.toLocaleTimeString(locale(), { hour: '2-digit', minute: '2-digit' });
  if (Math.abs(tage) <= 1) {
    const wort = new Intl.RelativeTimeFormat(locale(), { numeric: 'auto' }).format(tage, 'day');
    return `${wort}, ${uhr}`;
  }
  return d.toLocaleString(locale(), { weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
}

// "40 hours ago": hours up to two days (relTime rounds 40 hours to "day before
// yesterday"), then days
export function vorText(unix) {
  if (!unix) return '–';
  const diff = unix - Date.now() / 1000;
  const rtf = new Intl.RelativeTimeFormat(locale(), { numeric: 'always' });
  if (Math.abs(diff) < 3600) return relTime(unix);
  if (Math.abs(diff) < 48 * 3600) return rtf.format(Math.round(diff / 3600), 'hour');
  return rtf.format(Math.round(diff / 86400), 'day');
}

// local date as YYYY-MM-DD, n days back
export function tagVor(n) {
  const d = new Date();
  d.setDate(d.getDate() - n);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

// A backup job that has not succeeded for this long is called out.
export const ALT_NACH = 50 * 3600;

// A pause that lasts longer than this is coloured as a warning (as in nasmelder).
export const PAUSE_WARN_NACH = 24 * 3600;
export const pauseLang = (a, jetzt = Date.now() / 1000) => a.state === 'paused' && !!a.paused_since && jetzt - a.paused_since > PAUSE_WARN_NACH;

// 'pausiert' | 'laeuft' | 'fehler' | 'nie' | 'alt' | 'ok'
export function auftragLage(a, jetzt = Date.now() / 1000) {
  if (a.state === 'paused') return 'pausiert';
  if (a.state === 'running') return 'laeuft';
  if (a.state === 'error') return 'fehler';
  if (a.state === 'never' || !a.last_success) return 'nie';
  return jetzt - a.last_success > ALT_NACH ? 'alt' : 'ok';
}

export const zielName = (a) => a.destination?.name || a.destination?.target || '?';
