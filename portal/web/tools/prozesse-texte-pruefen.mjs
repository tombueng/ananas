// Every tp('key') of the task manager exists in German and English, and both
// dictionaries have the same keys. Dynamic keys are listed in DYNAMISCH.
import { readFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';

const wurzel = new URL('../src/', import.meta.url).pathname;
const dateien = [...readdirSync(join(wurzel, 'components/prozesse')).map((f) => join(wurzel, 'components/prozesse', f)), join(wurzel, 'pages/Prozesse.svelte')];
const src = readFileSync(join(wurzel, 'components/prozesse/texte.js'), 'utf8');
const block = (name) => {
  const m = src.match(new RegExp(`const ${name} = \\{([\\s\\S]*?)\\n\\};`));
  return new Set([...m[1].matchAll(/^\s*'?([A-Za-z0-9_.]+)'?:/gm)].map((x) => x[1]));
};
const en = block('en');
const de = block('de');
let fehler = 0;
for (const k of en) if (!de.has(k)) (console.error('fehlt auf Deutsch:', k), fehler++);
for (const k of de) if (!en.has(k)) (console.error('fehlt auf Englisch:', k), fehler++);
const DYNAMISCH = [
  ...['verlauf', 'cpu', 'rss', 'ramp', 'thr', 'rd', 'wr', 'fds', 'start', 'nutzer', 'pid', 'zustand'].map((k) => 'c.' + k),
  ...['R', 'S', 'D', 'Z', 'T', 't', 'I', 'X'].map((k) => 'z.' + k),
  ...['k', 'u', 'c', 't', 'p', 'n'].map((k) => 'q.' + k),
  ...['a', 's', 'u', 'k'].map((k) => 'k.' + k),
  ...['belegt', 'cache', 'puffer', 'frei'].map((k) => 'l.m.' + k),
  ...['rss', 'anon', 'datei', 'shm', 'swap', 'peak', 'freiw', 'erzw'].map((k) => 'd.s.' + k),
];
for (const k of DYNAMISCH) if (!en.has(k)) (console.error('dynamischer Schlüssel fehlt:', k), fehler++);
for (const f of dateien) {
  if (!/\.(svelte|js)$/.test(f) || f.endsWith('texte.js')) continue;
  for (const m of readFileSync(f, 'utf8').matchAll(/\btp\('([A-Za-z0-9_.]+)'(?!\s*\+)/g)) if (!en.has(m[1])) (console.error(`${f}: unbekannter Schlüssel ${m[1]}`), fehler++);
}
for (const k of ['a.beenden', 'a.kill']) for (const s of ['.titel', '.text']) if (!en.has(k + s)) (console.error('fehlt', k + s), fehler++);
for (const k of ['a.einheit.restart', 'a.einheit.stop']) for (const s of ['.titel', '.text']) if (!en.has(k + s)) (console.error('fehlt', k + s), fehler++);
if (fehler) process.exit(1);
console.log(`Prozesse-Texte: ${en.size} Schlüssel, Deutsch und Englisch vollständig`);
