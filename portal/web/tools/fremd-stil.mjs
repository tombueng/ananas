// Stylesheets im AnaNAS-Stil für Drittanbieter-Apps hinter nginx (Immich, Arcane).
// Je App und Theme eine Datei <app>-<theme>.css, dazu <app>-auto.css (folgt dem System).
// nginx wählt die Datei nach dem Cookie ananas_theme, den das Portal setzt
// (hw/ds218plus/debian/post-install/apps/fremd-stil-einrichten.sh).
// Geändert werden nur Farbvariablen der Apps (Marke, Hintergrund, Flächen, Text,
// Linien); Code, Layout, Logos und Lizenzhinweise der Apps bleiben unverändert.
//
//   node tools/fremd-stil.mjs ZIELORDNER
import fs from 'node:fs';
import path from 'node:path';
import { THEMES, STANDARD, tokens, themeById, mix } from '../src/lib/themes.js';

const ziel = process.argv[2];
if (!ziel) {
  console.error('Aufruf: node tools/fremd-stil.mjs ZIELORDNER');
  process.exit(2);
}
fs.mkdirSync(ziel, { recursive: true });

const rgb = (h) => [1, 3, 5].map((i) => parseInt(h.slice(i, i + 2), 16)).join(' ');

// Paar aus hellem und dunklem Theme: das gewählte für seine Grundart, AnaNAS für die andere
function paar(th) {
  const hell = th.base === 'light' ? th : themeById(STANDARD.light);
  const dunkel = th.base === 'dark' ? th : themeById(STANDARD.dark);
  return { hell: tokens(hell), dunkel: tokens(dunkel) };
}

const KOPF = (app, name) => `/* AnaNAS-Stil für ${app}: ${name}. Nur Farbvariablen; erzeugt von portal/web/tools/fremd-stil.mjs */\n`;

// ---------------------------------------------------------------- Immich
// Variablen als RGB-Tripel ("66 80 175"), getrennt für hell und dunkel; dazu die
// Skala --immich-ui-primary-50…950 der neueren Bausteine (dunkel: umgekehrt, wie bei Immich)
const STUFEN = [50, 100, 200, 300, 400, 500, 600, 700, 800, 900, 950];
function skala(farbe, umgekehrt) {
  return STUFEN.map((l) => {
    const s = umgekehrt ? 1000 - l : l;
    const c = s < 500 ? mix(farbe, '#ffffff', ((500 - s) / 500) * 0.94) : mix(farbe, '#000000', ((s - 500) / 500) * 0.85);
    return `  --immich-ui-primary-${l}: ${c} !important;`;
  }).join('\n');
}
function immich(h, d) {
  return `:root:not(.dark) {\n${skala(h.taste, false)}\n}\n.dark, :root.dark {\n${skala(d.taste, true)}\n}\n:root {
  --immich-primary: ${rgb(h.taste)} !important;
  --immich-bg: ${rgb(h.grund)} !important;
  --immich-fg: ${rgb(h.text)} !important;
  --immich-gray: ${rgb(h['flaeche-3'])} !important;
  --immich-dark-primary: ${rgb(d.taste)} !important;
  --immich-dark-bg: ${rgb(d.grund)} !important;
  --immich-dark-fg: ${rgb(d.text)} !important;
  --immich-dark-gray: ${rgb(d.flaeche)} !important;
}
`;
}

// ---------------------------------------------------------------- Arcane (shadcn-Variablen)
function shadcn(v) {
  return `  --background: ${v.grund} !important;
  --foreground: ${v.text} !important;
  --card: ${v.flaeche} !important;
  --card-foreground: ${v.text} !important;
  --popover: ${v.flaeche} !important;
  --popover-foreground: ${v.text} !important;
  --primary: ${v.taste} !important;
  --primary-foreground: ${v['taste-text']} !important;
  --secondary: ${v['flaeche-3']} !important;
  --secondary-foreground: ${v.text} !important;
  --muted: ${v['flaeche-3']} !important;
  --muted-foreground: ${v['text-2']} !important;
  --accent: ${v['flaeche-3']} !important;
  --accent-foreground: ${v.text} !important;
  --border: ${v.linie} !important;
  --input: ${v['linie-2']} !important;
  --ring: ${v['fokus-ring']} !important;
  --sidebar: ${v['flaeche-2']} !important;
  --sidebar-foreground: ${v.text} !important;
  --sidebar-primary: ${v.taste} !important;
  --sidebar-primary-foreground: ${v['taste-text']} !important;
  --sidebar-accent: ${v['flaeche-3']} !important;
  --sidebar-accent-foreground: ${v.text} !important;
  --sidebar-border: ${v.linie} !important;
  --sidebar-ring: ${v['fokus-ring']} !important;
`;
}
function arcane(h, d) {
  return `:root:not(.dark) {\n${shadcn(h)}}\n:root.dark, .dark {\n${shadcn(d)}}\n`;
}

// ---------------------------------------------------------------- Dateimanager (FileBrowser Quantum)
function fb(v) {
  return `  --background: ${v.grund} !important;
  --alt-background: ${v['flaeche-3']} !important;
  --surfacePrimary: ${v.flaeche} !important;
  --surfaceSecondary: ${v['flaeche-3']} !important;
  --textPrimary: ${v.text} !important;
  --textSecondary: ${v['text-2']} !important;
  --divider: ${v.linie} !important;
  --iconBackground: ${v['flaeche-3']} !important;
  --primaryColor: ${v.taste} !important;
`;
}
function dateimanager(h, d) {
  return `:root:not(.dark-mode) {\n${fb(h)}}\n.dark-mode, :root.dark-mode {\n${fb(d)}}\n`;
}

const APPS = { immich, arcane, dateimanager };
let n = 0;
for (const [app, fn] of Object.entries(APPS)) {
  for (const th of THEMES) {
    const { hell, dunkel } = paar(th);
    fs.writeFileSync(path.join(ziel, `${app}-${th.id}.css`), KOPF(app, th.name) + fn(hell, dunkel));
    n++;
  }
  // auto: AnaNAS Day/Night, die App folgt ihrer eigenen Hell/Dunkel-Einstellung
  const auto = paar(themeById(STANDARD.light));
  auto.dunkel = tokens(themeById(STANDARD.dark));
  fs.writeFileSync(path.join(ziel, `${app}-auto.css`), KOPF(app, 'AnaNAS (wie das System)') + fn(auto.hell, auto.dunkel));
  n++;
}
console.log(`${n} Stylesheets in ${ziel}`);
