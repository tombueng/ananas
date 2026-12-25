// Theme handling. mode: 'auto' (AnaNAS Day/Night following the system), a
// theme id from themes.js, or the old values 'light'/'dark' (Aluminium,
// Graphite). data-theme carries the base (light/dark) so the built-in token
// sets apply; the theme's own tokens are set as inline custom properties.
import { THEMES, STANDARD, tokens, themeById } from './themes.js';

export const theme = $state({ mode: 'auto', effective: 'light', id: STANDARD.light });

const mq = typeof matchMedia === 'function' ? matchMedia('(prefers-color-scheme: dark)') : null;
const ALT = { light: 'aluminium', dark: 'graphite' };
let gesetzt = [];

function themeFuer(mode) {
  if (mode === 'auto') return themeById(mq?.matches ? STANDARD.dark : STANDARD.light);
  return themeById(ALT[mode] || mode) || themeById(STANDARD.dark);
}

function apply() {
  const th = themeFuer(theme.mode);
  theme.id = th.id;
  theme.effective = th.base;
  const root = document.documentElement;
  root.dataset.theme = th.base;
  root.dataset.themeId = th.id;
  for (const k of gesetzt) root.style.removeProperty('--' + k);
  const v = tokens(th);
  gesetzt = Object.keys(v);
  for (const [k, c] of Object.entries(v)) root.style.setProperty('--' + k, c);
  // Third-party apps on other ports of the same host (cookies apply per
  // host, not per port) get the same theme via nginx
  try {
    const wert = theme.mode === 'auto' ? 'auto' : th.id;
    document.cookie = `ananas_theme=${wert}; Path=/; Max-Age=31536000; SameSite=Lax${location.protocol === 'https:' ? '; Secure' : ''}`;
  } catch {}
  const meta = document.querySelector('meta[name="theme-color"]');
  if (meta) meta.setAttribute('content', v['gehaeuse-2']);
}

function gueltig(m) {
  return m === 'auto' || m === 'light' || m === 'dark' || !!themeById(m);
}

export function initTheme(serverDefault) {
  let m = serverDefault || 'auto';
  try {
    m = localStorage.getItem('nasportal.theme') || m;
  } catch {}
  theme.mode = gueltig(m) ? m : 'auto';
  apply();
  mq?.addEventListener('change', apply);
}

export function setTheme(m) {
  if (!gueltig(m)) return;
  theme.mode = m;
  try {
    localStorage.setItem('nasportal.theme', m);
  } catch {}
  apply();
}

// light <-> dark of the current family (palette command and the old button)
export function cycleTheme() {
  const reihe = ['auto', STANDARD.light, STANDARD.dark];
  const i = reihe.indexOf(theme.mode);
  setTheme(reihe[(i + 1) % reihe.length]);
}

export { THEMES };
