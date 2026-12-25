// Helpers of the log centre.

export const WINDOWS = { '1h': 3600e3, '24h': 86400e3, '7d': 7 * 86400e3 };

// query string of /query and /export; empty values are left out
export function params(o) {
  const p = new URLSearchParams();
  if (o.sources?.length) p.set('sources', o.sources.join(','));
  if (o.since) p.set('since', String(Math.floor(o.since)));
  if (o.until) p.set('until', String(Math.floor(o.until)));
  if (o.level && o.level !== 'debug') p.set('level', o.level);
  if (o.text) p.set('q', o.text);
  if (o.boot) p.set('boot', o.boot);
  if (o.limit) p.set('limit', String(o.limit));
  if (o.before) p.set('before', o.before);
  if (o.after) p.set('after', o.after);
  return p.toString();
}

const fmts = new Map();
// "2026-12-03 21:04:05" in local time or UTC (the sv-SE format is ISO-like in every browser)
export function stamp(ms, utc, withMs = false) {
  const key = (utc ? 'u' : 'l') + (withMs ? 'm' : '');
  let f = fmts.get(key);
  if (!f) {
    f = new Intl.DateTimeFormat('sv-SE', {
      timeZone: utc ? 'UTC' : undefined,
      year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit',
      ...(withMs ? { fractionalSecondDigits: 3 } : {}),
    });
    fmts.set(key, f);
  }
  return f.format(ms).replace(',', '.');
}

// text split into plain and highlighted parts (case-insensitive substring)
export function splitHits(text, q) {
  if (!q) return [{ t: text, hit: false }];
  const out = [];
  const lt = text.toLowerCase();
  const lq = q.toLowerCase();
  let i = 0;
  while (i < text.length) {
    const j = lt.indexOf(lq, i);
    if (j < 0) break;
    if (j > i) out.push({ t: text.slice(i, j), hit: false });
    out.push({ t: text.slice(j, j + q.length), hit: true });
    i = j + q.length;
  }
  if (i < text.length) out.push({ t: text.slice(i), hit: false });
  return out;
}

export const levelClass = (p) => (p <= 3 ? 'err' : p === 4 ? 'warn' : p === 7 ? 'debug' : '');

// value of <input type="datetime-local"> (local time, no zone) <-> ms
export function localInput(ms) {
  const d = new Date(ms);
  const p = (n) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;
}
export const fromLocalInput = (s) => (s ? new Date(s).getTime() : 0);
