// Quick check of the pure task-manager logic (node tools/prozesse-modell-test.mjs).
import assert from 'node:assert/strict';
import { baue, zeile, summe } from '../src/components/prozesse/modell.js';

const st = (pid, pp, n, g, extra = {}) => ({ pid, pp, n, an: n, g, u: 'root', s: 1, ...extra });
const rows = [
  zeile([1, 100, 1000, 1, 0, 0, 83, 0, 5], st(1, 0, 'systemd', 's:system')),
  zeile([10, 3000, 2000, 4, 0, 2048, 83, 0, 5], st(10, 1, 'smbd', 's:smbd.service')),
  zeile([11, 500, 2000, 1, 0, 0, 83, 0, 5], st(11, 10, 'smbd-notifyd', 's:smbd.service')),
  zeile([20, 9000, 8000, 2, 10, 20, 82, 0, 5], st(20, 1, 'postgres', 'a:c:paperless', { u: 'x' })),
  zeile([30, 0, 0, 1, 0, 0, 73, 0, -1], st(30, 2, 'kworker', 'k:kernel', { k: 1 })),
];
const gruppen = new Map([
  ['s:system', { k: 's', n: 'Systembasis' }], ['s:smbd.service', { k: 's', n: 'Samba' }],
  ['a:c:paperless', { k: 'a', n: 'Paperless' }], ['k:kernel', { k: 'k', n: 'Kernel' }],
]);
const o = { rows, gruppen, modus: 'gruppiert', suche: '', sort: { feld: 'cpu', ab: true }, zu: new Set(), locale: 'de-DE', kernel: false, kategorie: 'alle' };
let r = baue(o);
// categories a, s, k; groups collapsed
assert.deepEqual(r.items.filter((i) => i.typ === 'kat').map((i) => i.kat), ['a', 's', 'k']);
assert.equal(r.items.filter((i) => i.typ === 'proz').length, 0);
// open the samba group
r = baue({ ...o, zu: new Set(['o:g:s:smbd.service']) });
assert.equal(r.items.filter((i) => i.typ === 'proz').length, 2);
// search opens everything and hides the rest
r = baue({ ...o, suche: 'notify' });
assert.equal(r.items.filter((i) => i.typ === 'proz').length, 1);
assert.equal(r.items.filter((i) => i.typ === 'gruppe').length, 1);
// flat list without kernel threads, sorted by CPU
r = baue({ ...o, modus: 'liste' });
assert.deepEqual(r.items.map((i) => i.r.pid), [20, 10, 11, 1]);
// process tree
r = baue({ ...o, modus: 'baum' });
assert.deepEqual(r.items.map((i) => [i.r.pid, i.tiefe]), [[1, 0], [20, 1], [10, 1], [11, 2]]);
assert.equal(summe(rows).n, 5);
console.log('Prozesse-Modell: ok');
