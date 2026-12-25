// Shared helpers for the live graphs: series are aligned to the END of the
// shared time axis (a process that started later has a shorter series).
import { FENSTER } from './store.svelte.js';

// points [{t, v}] of a series (null values are gaps)
export function punkte(zeiten, werte) {
  if (!werte?.length || !zeiten?.length) return [];
  const off = zeiten.length - werte.length;
  const out = [];
  for (let i = 0; i < werte.length; i++) {
    const t = zeiten[off + i];
    if (t != null) out.push({ t, v: werte[i], i: off + i });
  }
  return out;
}

// Length of the visible time window: the data so far (at least 30 s), at most 2 minutes.
export const fensterLaenge = (zeiten) => (zeiten.length < 2 ? 30 : Math.min(FENSTER, Math.max(30, Math.ceil((zeiten[zeiten.length - 1] - zeiten[0] + 2) / 10) * 10)));
export const fensterStart = (zeiten) => (zeiten.length ? zeiten[zeiten.length - 1] - fensterLaenge(zeiten) : 0);
export const xAnteil = (t, t0, laenge = FENSTER) => Math.min(1, Math.max(0, (t - t0) / laenge));

export function max(reihen, boden = 0) {
  let m = boden;
  for (const r of reihen) for (const v of r.werte || []) if (v != null && v > m) m = v;
  return m;
}
