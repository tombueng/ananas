// Misst, was der erste Aufruf laedt (index.html + modulepreload + Stylesheets,
// gzip wie ausgeliefert), Chunk-Anzahl, groesste Chunks und i18n-Texte.
import fs from 'node:fs';
import zlib from 'node:zlib';
const gz = (f) => zlib.gzipSync(fs.readFileSync(f), { level: 9 }).length;
const html = fs.readFileSync('dist/index.html', 'utf8');
const files = [...html.matchAll(/(?:src|href)="(\/assets\/[^"]+)"/g)].map((m) => m[1]);
let js = 0, css = 0, rj = 0, rc = 0;
for (const f of files) {
  const p = 'dist' + f, g = gz(p), r = fs.statSync(p).size;
  if (f.endsWith('.css')) { css += g; rc += r; } else { js += g; rj += r; }
}
const kib = (n) => (n / 1024).toFixed(1);
console.log(`initial: ${files.length} Dateien, JS ${kib(js)} KiB + CSS ${kib(css)} KiB = ${kib(js + css)} KiB gzip (roh ${kib(rj + rc)} KiB)`);
const all = fs.readdirSync('dist/assets').filter((f) => !f.endsWith('.gz'));
console.log(`chunks: ${all.filter((f) => f.endsWith('.js')).length} js, ${all.filter((f) => f.endsWith('.css')).length} css`);
console.log('groesste 10 (gzip):');
all.map((f) => [f, gz('dist/assets/' + f)]).sort((a, b) => b[1] - a[1]).slice(0, 10)
  .forEach(([f, g]) => console.log(`  ${kib(g).padStart(7)} KiB  ${f}`));
const txt = all.filter((f) => /^(i18n|texte|help-texte)/.test(f));
console.log('texte-chunks:', txt.map((f) => `${f} ${kib(gz('dist/assets/' + f))}`).join(', '));
