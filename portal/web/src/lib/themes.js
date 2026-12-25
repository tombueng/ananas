// AnaNAS themes. Each theme sets a few base colours; the remaining design
// tokens (lines, soft fills, hover) are derived here so that every theme
// covers the whole token set of styles/tokens.css. tools/themes-pruefen.mjs
// checks every theme against WCAG AA before each build (text >= 4.5:1,
// field borders and focus >= 3:1).
//
// base: which built-in token set (light/dark) the theme starts from.
// bg/surface/text/text2/accent/accentText: the core palette.
// chassis: taskbar and rail ("the device"), always a dark-ish metal.
// wall: desktop wallpaper [top, bottom, lattice colour].

export const THEMES = [
  { id: 'ananas-night', name: 'AnaNAS Night', base: 'dark', bg: '#15191d', surface: '#1e242a', text: '#f3f6f9', text2: '#a9b4bf', accent: '#e5a922', accentText: '#181c20', link: '#f8d053', chassis: '#101317', wall: ['#1b2127', '#0f1215', '#e5a922'] },
  { id: 'ananas-day', name: 'AnaNAS Day', base: 'light', bg: '#eef1f4', surface: '#ffffff', text: '#181c20', text2: '#4f5a66', accent: '#966307', accentText: '#ffffff', chassis: '#1b2026', wall: ['#f6e7c4', '#e4ebf1', '#b87a14'] },
  { id: 'graphite', name: 'Graphite', base: 'dark', bg: '#17191c', surface: '#1e2125', text: '#e9ebee', text2: '#aab1b9', accent: '#8fa9ff', accentText: '#0e1530', chassis: '#131518', wall: ['#22262b', '#121417', '#8fa9ff'] },
  { id: 'aluminium', name: 'Aluminium', base: 'light', bg: '#edeff1', surface: '#ffffff', text: '#15181c', text2: '#4e5660', accent: '#2448d6', accentText: '#ffffff', chassis: '#1b1e22', wall: ['#f4f5f7', '#d9dde2', '#2448d6'] },
  { id: 'midnight', name: 'Midnight', base: 'dark', bg: '#0f1626', surface: '#172033', text: '#e8eefb', text2: '#a3b1cc', accent: '#6ea8ff', accentText: '#0a1222', chassis: '#0b101c', wall: ['#1a2744', '#0a0f1b', '#6ea8ff'] },
  { id: 'fjord', name: 'Fjord', base: 'light', bg: '#e9f1f2', surface: '#fbfefe', text: '#102326', text2: '#3f5a5e', accent: '#0d6b73', accentText: '#ffffff', chassis: '#14282b', wall: ['#d6ecee', '#eef5f3', '#0d6b73'] },
  { id: 'forest', name: 'Forest', base: 'dark', bg: '#121a15', surface: '#1a241d', text: '#e6f0e8', text2: '#a2b6a7', accent: '#7fd18b', accentText: '#0c1a10', chassis: '#0d130f', wall: ['#1d2c21', '#0b100c', '#7fd18b'] },
  { id: 'meadow', name: 'Meadow', base: 'light', bg: '#eef3e8', surface: '#ffffff', text: '#17200f', text2: '#4c5a40', accent: '#3f6b12', accentText: '#ffffff', chassis: '#1d2617', wall: ['#e4efd2', '#f4f1e2', '#3f6b12'] },
  { id: 'ember', name: 'Ember', base: 'dark', bg: '#1a1412', surface: '#241c19', text: '#f6ebe6', text2: '#bfaaa1', accent: '#ff8f5a', accentText: '#1f0e05', chassis: '#120d0b', wall: ['#2e1d17', '#110c0a', '#ff8f5a'] },
  { id: 'sandstone', name: 'Sandstone', base: 'light', bg: '#f3eee6', surface: '#fffcf7', text: '#2a2118', text2: '#5f5244', accent: '#8a3b12', accentText: '#ffffff', chassis: '#2a221b', wall: ['#ecdfc9', '#f6f1e8', '#8a3b12'] },
  { id: 'plum', name: 'Plum', base: 'dark', bg: '#18131d', surface: '#221b29', text: '#f1e9f6', text2: '#b4a6c0', accent: '#c99bff', accentText: '#1a0d29', chassis: '#110d15', wall: ['#2b1f36', '#0f0b13', '#c99bff'] },
  { id: 'lavender', name: 'Lavender', base: 'light', bg: '#f1eff8', surface: '#ffffff', text: '#1d1830', text2: '#544c6c', accent: '#5b3cc4', accentText: '#ffffff', chassis: '#201b33', wall: ['#e3ddf5', '#f3f0f8', '#5b3cc4'] },
  { id: 'ocean', name: 'Ocean', base: 'dark', bg: '#0e1a1d', surface: '#152529', text: '#e3f3f5', text2: '#9cb9be', accent: '#4fd1d9', accentText: '#062024', chassis: '#0a1315', wall: ['#143036', '#081012', '#4fd1d9'] },
  { id: 'arctic', name: 'Arctic', base: 'light', bg: '#edf3f8', surface: '#ffffff', text: '#0f1d2a', text2: '#45576a', accent: '#1f5fa3', accentText: '#ffffff', chassis: '#16212c', wall: ['#dceaf5', '#f5f8fb', '#1f5fa3'] },
  { id: 'espresso', name: 'Espresso', base: 'dark', bg: '#191512', surface: '#231d19', text: '#f2ebe4', text2: '#b9ab9d', accent: '#d9a66b', accentText: '#1e1309', chassis: '#120f0d', wall: ['#2c2219', '#0f0c0a', '#d9a66b'] },
  { id: 'paper', name: 'Paper', base: 'light', bg: '#f7f7f5', surface: '#ffffff', text: '#111111', text2: '#4a4a4a', accent: '#1a1a1a', accentText: '#ffffff', chassis: '#1a1a1a', wall: ['#fbfbf9', '#ecece8', '#1a1a1a'] },
  { id: 'contrast-dark', name: 'High contrast dark', base: 'dark', bg: '#000000', surface: '#0b0b0b', text: '#ffffff', text2: '#e0e0e0', accent: '#ffd400', accentText: '#000000', chassis: '#000000', wall: ['#000000', '#000000', '#ffd400'], strong: true },
  { id: 'contrast-light', name: 'High contrast light', base: 'light', bg: '#ffffff', surface: '#ffffff', text: '#000000', text2: '#1f1f1f', accent: '#0033cc', accentText: '#ffffff', chassis: '#000000', wall: ['#ffffff', '#ffffff', '#0033cc'], strong: true },
  { id: 'dusk', name: 'Dusk', base: 'dark', bg: '#161a24', surface: '#1f2430', text: '#eceef5', text2: '#a7adbf', accent: '#f2b25c', accentText: '#1d1406', chassis: '#10131a', wall: ['#2a2540', '#11131b', '#f2b25c'] },
  { id: 'rose', name: 'Rosé', base: 'light', bg: '#f8eff1', surface: '#ffffff', text: '#2a1419', text2: '#634850', accent: '#a3214a', accentText: '#ffffff', chassis: '#2a171c', wall: ['#f3dde3', '#faf3f4', '#a3214a'] },
];

export const STANDARD = { light: 'ananas-day', dark: 'ananas-night' };

// ---------------------------------------------------------------- colours
function hexRgb(h) {
  const s = h.replace('#', '');
  return [0, 2, 4].map((i) => parseInt(s.slice(i, i + 2), 16));
}
function rgbHex(c) {
  return '#' + c.map((v) => Math.round(Math.max(0, Math.min(255, v))).toString(16).padStart(2, '0')).join('');
}
// a + (b - a) * p
export function mix(a, b, p) {
  const x = hexRgb(a);
  const y = hexRgb(b);
  return rgbHex(x.map((v, i) => v + (y[i] - v) * p));
}
export function luminance(h) {
  return hexRgb(h)
    .map((v) => {
      const c = v / 255;
      return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
    })
    .reduce((s, c, i) => s + c * [0.2126, 0.7152, 0.0722][i], 0);
}
export function contrast(a, b) {
  const [x, y] = [luminance(a), luminance(b)].sort((m, n) => n - m);
  return (x + 0.05) / (y + 0.05);
}
// move fg towards text colour until it reaches min contrast on bg
function reach(fg, bg, toward, min) {
  let c = fg;
  for (let i = 1; i <= 20 && contrast(c, bg) < min; i++) c = mix(fg, toward, i / 20);
  return c;
}

// status colours per base, made readable on this theme's surfaces
const STATUS = {
  light: { ok: '#0f6e3a', warn: '#8a5100', fehler: '#b4261c' },
  dark: { ok: '#5ed897', warn: '#f4b95a', fehler: '#ff8a7d' },
};

// all CSS custom properties of a theme
export function tokens(th) {
  const dark = th.base === 'dark';
  const t = th.text;
  const s = th.surface;
  const v = {
    grund: th.bg,
    flaeche: s,
    'flaeche-2': mix(s, th.bg, 0.5),
    'flaeche-3': mix(s, t, dark ? 0.07 : 0.06),
    linie: mix(s, t, th.strong ? 0.5 : dark ? 0.1 : 0.12),
    'linie-2': mix(s, t, th.strong ? 0.7 : dark ? 0.17 : 0.2),
    'linie-feld': reach(mix(s, t, 0.42), s, t, 3.2),
    text: t,
    'text-2': reach(th.text2, s, t, 4.8),
    'text-3': reach(mix(th.text2, s, 0.12), s, t, 4.6),
    taste: th.accent,
    'taste-hover': mix(th.accent, dark ? '#ffffff' : '#000000', 0.14),
    'taste-text': th.accentText,
    'taste-weich': mix(s, th.accent, dark ? 0.16 : 0.08),
    link: reach(th.link || th.accent, s, t, 4.6),
  };
  for (const [k, c] of Object.entries(STATUS[th.base])) {
    const weich = mix(s, c, dark ? 0.12 : 0.1);
    v[k + '-weich'] = weich;
    v[k + '-text'] = reach(reach(c, s, t, 4.6), weich, t, 4.6);
  }
  const ch = th.chassis;
  Object.assign(v, {
    'gehaeuse-1': mix(ch, '#ffffff', 0.06),
    'gehaeuse-2': ch,
    'gehaeuse-3': mix(ch, '#000000', 0.2),
    'gehaeuse-taste': mix(ch, '#ffffff', 0.12),
    'gehaeuse-linie': mix(ch, '#ffffff', 0.14),
    'gehaeuse-text': '#eef0f2',
    'gehaeuse-text-2': reach('#a4acb4', mix(ch, '#ffffff', 0.12), '#ffffff', 4.6),
    'gehaeuse-text-3': reach('#959da6', mix(ch, '#ffffff', 0.06), '#ffffff', 4.5),
    'kurve-1': reach(th.accent, s, t, 3),
    'kurve-2': v['text-3'],
    'kurve-raster': mix(s, t, 0.08),
    'tapete-1': th.wall[0],
    'tapete-2': th.wall[1],
    'tapete-muster': th.wall[2],
    'fenster-kopf': dark ? mix(s, t, 0.04) : mix(s, th.bg, 0.6),
    'fokus-ring': reach(th.link || th.accent, th.bg, t, 3),
  });
  return v;
}

export function themeById(id) {
  return THEMES.find((x) => x.id === id) || null;
}
