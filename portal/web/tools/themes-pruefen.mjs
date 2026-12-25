// Prüft alle Themes gegen WCAG AA (läuft vor jedem Build, npm run build).
// Text und Akzent als Schrift >= 4,5:1, Feldränder und Fokus >= 3:1.
import { THEMES, tokens, contrast } from '../src/lib/themes.js';

const PAARE = [
  // [Vordergrund, Hintergrund, Mindestwert]
  ['text', 'grund', 4.5], ['text', 'flaeche', 4.5], ['text', 'flaeche-3', 4.5],
  ['text-2', 'flaeche', 4.5], ['text-2', 'grund', 4.5], ['text-3', 'flaeche', 4.5],
  ['taste', 'flaeche', 4.5], ['taste', 'grund', 4.5], ['taste-text', 'taste', 4.5], ['taste-text', 'taste-hover', 4.5],
  ['taste', 'taste-weich', 4.5], ['link', 'flaeche', 4.5],
  ['ok-text', 'flaeche', 4.5], ['ok-text', 'ok-weich', 4.5],
  ['warn-text', 'flaeche', 4.5], ['warn-text', 'warn-weich', 4.5],
  ['fehler-text', 'flaeche', 4.5], ['fehler-text', 'fehler-weich', 4.5],
  ['linie-feld', 'flaeche', 3], ['fokus-ring', 'grund', 3],
  ['gehaeuse-text', 'gehaeuse-2', 4.5], ['gehaeuse-text-2', 'gehaeuse-taste', 4.5], ['gehaeuse-text-3', 'gehaeuse-1', 4.5],
  ['text', 'fenster-kopf', 4.5],
];

let fehler = 0;
const ids = new Set();
for (const th of THEMES) {
  if (ids.has(th.id)) { console.error(`${th.id}: doppelt`); fehler++; }
  ids.add(th.id);
  const v = tokens(th);
  for (const [a, b, min] of PAARE) {
    const c = contrast(v[a], v[b]);
    if (c < min) {
      console.error(`${th.id}: ${a} ${v[a]} auf ${b} ${v[b]} = ${c.toFixed(2)}:1 (mindestens ${min})`);
      fehler++;
    }
  }
}
if (THEMES.length !== 20) { console.error(`erwartet 20 Themes, gefunden ${THEMES.length}`); fehler++; }
if (fehler) { console.error(`\n${fehler} Kontrastfehler`); process.exit(1); }
console.log(`Themes: ${THEMES.length} geprüft, alle Paare erfüllen WCAG AA`);
