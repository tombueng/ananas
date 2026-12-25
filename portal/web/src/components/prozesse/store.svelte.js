// Live data of the task manager. Polls /api/processes only while a task
// manager window is open and visible, keeps the last ~2 minutes of every
// process, group and system figure in memory (never stored, never sent
// anywhere) and exposes everything as reactive state.
import { getMigrated } from '../../lib/storage.js';
import { api } from '../../lib/api.js';
import { i18n } from '../../lib/i18n.svelte.js';
import { zeile, anhaengen, procIn } from './modell.js';

export const FENSTER = 120; // seconds shown in the graphs
const MAX_PUNKTE = 130;

const VORGABE = {
  v: 1,
  modus: 'gruppiert', // gruppiert | liste | baum
  spalten: ['verlauf', 'cpu', 'rss', 'rd', 'wr', 'nutzer'],
  sort: { feld: 'cpu', ab: true },
  rate: 2,
  nurAktiv: false,
  nurMeine: false,
  kernel: false,
  kategorie: 'alle',
  leistung: true, // performance overview open
  leistungTab: 'cpu',
  offen: [], // groups opened by the user ("o:g:…") and collapsed items ("k:…", "t:…")
};

function laden() {
  try {
    const s = JSON.parse(getMigrated(localStorage, 'nasportal.processes', 'nasportal.prozesse') || 'null');
    if (s && s.v === 1) return { ...VORGABE, ...s };
  } catch {}
  return { ...VORGABE };
}

class Einstellungen {
  d = $state(laden());
  speichern() {
    try {
      localStorage.setItem('nasportal.processes', JSON.stringify(this.d));
    } catch {}
  }
  setze(k, v) {
    this.d[k] = v;
    this.speichern();
  }
}
export const einst = new Einstellungen();

function serie(h, werte, max) {
  const out = h || {};
  for (const [k, v] of Object.entries(werte)) out[k] = anhaengen(out[k], v, max);
  return out;
}

class Daten {
  bereit = $state(false);
  fehler = $state.raw(null);
  pausiert = $state(false);
  io = $state(false);
  zeiten = $state.raw([]); // seconds of the samples
  rows = $state.raw([]);
  byPid = $state.raw(new Map());
  gruppen = $state.raw(new Map()); // gid → {k, n, b, i}
  gsum = $state.raw(new Map()); // gid → latest sums
  ghist = $state.raw(new Map()); // gid → {cpu, rss, rd, wr, thr, n}
  phist = $state.raw(new Map()); // pid → {cpu, rss, rd, wr, thr}
  sys = $state.raw(null);
  shist = $state.raw({}); // system series
  tick = $state(0);

  #statik = new Map();
  #gen = 0;
  #gruppen = new Map();
  #timer = null;
  #zuletzt = 0;
  #laeuft = false;
  #holen = false;
  #refs = 0;
  #sichtbar = () => true;
  #lang = i18n.lang;

  // a page calls start() on mount and the returned function on destroy
  start(sichtbar) {
    this.#refs++;
    this.#sichtbar = sichtbar || (() => true);
    if (this.#refs === 1) {
      if (Date.now() / 1000 - this.#zuletzt > 30) this.#leeren();
      document.addEventListener('visibilitychange', this.#vis);
      this.#plane(0);
    }
    return () => {
      this.#refs = Math.max(0, this.#refs - 1);
      if (this.#refs === 0) {
        clearTimeout(this.#timer);
        this.#timer = null;
        document.removeEventListener('visibilitychange', this.#vis);
      }
    };
  }

  #vis = () => {
    if (document.visibilityState === 'visible') this.#plane(0);
  };

  #leeren() {
    this.#statik = new Map();
    this.#gruppen = new Map();
    this.#gen = 0;
    this.zeiten = [];
    this.phist = new Map();
    this.ghist = new Map();
    this.shist = {};
  }

  pause(an) {
    this.pausiert = an;
    if (!an) this.#plane(0);
  }

  setzeRate() {
    this.#plane(einst.d.rate * 1000);
  }

  jetzt() {
    return this.#plane(0);
  }

  #plane(ms) {
    clearTimeout(this.#timer);
    if (this.#refs === 0) return;
    this.#timer = setTimeout(() => this.#poll(), ms);
  }

  async #poll() {
    if (this.#refs === 0) return;
    const aus = this.pausiert || document.visibilityState !== 'visible' || !this.#sichtbar();
    if (aus || this.#laeuft) {
      this.#plane(1000);
      return;
    }
    this.#laeuft = true;
    try {
      if (this.#lang !== i18n.lang) {
        this.#lang = i18n.lang;
        this.#statik = new Map();
        this.#gruppen = new Map();
        this.#gen = 0;
      }
      let a = procIn(await api(`/api/processes?gen=${this.#gen}&lang=${i18n.lang}`));
      // server restarted or entries missing: ask for everything once
      if (a.gen < this.#gen || a.p.some((p) => !this.#statik.has(p[0]) && !(a.neu || []).some((s) => s.pid === p[0]))) {
        this.#statik = new Map();
        this.#gruppen = new Map();
        this.#gen = 0;
        a = procIn(await api(`/api/processes?gen=0&lang=${i18n.lang}`));
      }
      this.#verarbeite(a);
      this.fehler = null;
    } catch (e) {
      this.fehler = e;
      this.bereit = this.bereit && true;
    } finally {
      this.#laeuft = false;
      this.#plane(einst.d.rate * 1000);
    }
  }

  #verarbeite(a) {
    if (this.zeiten.length && a.z <= this.zeiten[this.zeiten.length - 1]) return; // same snapshot again
    this.#gen = a.gen;
    for (const s of a.neu || []) this.#statik.set(s.pid, s);
    for (const [id, g] of Object.entries(a.gruppen || {})) this.#gruppen.set(id, g);
    this.#zuletzt = a.z;
    this.io = a.io;

    const zeiten = anhaengen(this.zeiten, a.z, MAX_PUNKTE);
    let start = 0;
    while (start < zeiten.length && zeiten[start] < a.z - FENSTER - 6) start++;
    const zt = start ? zeiten.slice(start) : zeiten;
    const n = zt.length;
    const kapp = (s) => {
      for (const k of Object.keys(s)) if (s[k].length > n) s[k] = s[k].slice(s[k].length - n);
      return s;
    };

    const rows = [];
    const byPid = new Map();
    const phist = new Map();
    const gs = new Map();
    for (const p of a.p) {
      const st = this.#statik.get(p[0]);
      if (!st) continue;
      const r = zeile(p, st);
      rows.push(r);
      byPid.set(r.pid, r);
      phist.set(r.pid, kapp(serie(this.phist.get(r.pid), { cpu: r.cpu, rss: r.rss, rd: r.rd, wr: r.wr, thr: r.thr }, MAX_PUNKTE)));
      const g = gs.get(r.gid) || { cpu: 0, rss: 0, rd: 0, wr: 0, thr: 0, n: 0 };
      g.cpu += r.cpu;
      g.rss += r.rss;
      g.rd += r.rd;
      g.wr += r.wr;
      g.thr += r.thr;
      g.n++;
      gs.set(r.gid, g);
    }
    const ghist = new Map();
    for (const [gid, g] of gs) ghist.set(gid, kapp(serie(this.ghist.get(gid), { cpu: g.cpu, rss: g.rss, rd: g.rd, wr: g.wr, thr: g.thr, n: g.n }, MAX_PUNKTE)));

    // system series
    const s = a.sys;
    const mem = s.mem;
    const benutzt = Math.max(0, mem.tot - mem.frei - mem.buf - mem.cache);
    const w = { cpu: s.cpu, mem: benutzt * 1024, cache: mem.cache * 1024, swap: (mem.st - mem.sf) * 1024, last: s.load[0] };
    (s.kerne || []).forEach((v, i) => (w['k' + i] = v));
    (s.platten || []).forEach((d) => {
      w['d' + d.n + 'r'] = d.rd;
      w['d' + d.n + 'w'] = d.wr;
      w['d' + d.n + 'u'] = d.u;
    });
    (s.netz || []).forEach((x) => {
      w['n' + x.n + 'r'] = x.rx;
      w['n' + x.n + 't'] = x.tx;
    });
    (s.temp || []).forEach((x, i) => (w['t' + i] = x.v));
    const shist = kapp(serie({ ...this.shist }, w, MAX_PUNKTE));

    this.zeiten = zt;
    this.rows = rows;
    this.byPid = byPid;
    this.phist = phist;
    this.gruppen = new Map(this.#gruppen);
    this.gsum = gs;
    this.ghist = ghist;
    this.sys = s;
    this.shist = shist;
    this.bereit = true;
    this.tick++;
  }
}

export const daten = new Daten();
