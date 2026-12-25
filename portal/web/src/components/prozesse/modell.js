// Pure logic of the task manager: building the display list (groups, flat,
// process tree), sums, filtering, sorting. No Svelte, no DOM: testable with node.

export const KATEGORIEN = ['a', 's', 'u', 'k']; // applications, system services, user programs, kernel

// sort fields and their natural direction (true = largest first)
export const SORT_ABSTEIGEND = { cpu: true, rss: true, ramp: true, thr: true, rd: true, wr: true, fds: true, start: false, nutzer: false, pid: false, name: false, zustand: false };

export function aktiv(r) {
  return r.cpu >= 5 || r.rd + r.wr > 1024;
}

// one row from the compact live array and the static description
export function zeile(p, st) {
  return {
    pid: p[0],
    cpu: p[1], // 1/100 % of the whole machine
    rss: p[2] * 1024, // bytes
    thr: p[3],
    rd: Math.max(0, p[4]),
    wr: Math.max(0, p[5]),
    zustand: String.fromCharCode(p[6] || 63),
    nice: p[7],
    fds: p[8], // -1 = not readable
    ppid: st.pp,
    comm: st.n,
    befehl: st.c || '',
    nutzer: st.u || '',
    start: st.s,
    kernel: !!st.k,
    einheit: st.e || '',
    container: st.ci || '',
    cname: st.cn || '',
    image: st.im || '',
    dienst: st.sv || '',
    cgroup: st.cg || '',
    gid: st.g,
    name: st.an || st.n,
    besch: st.be || '',
    quelle: st.q || 'n',
  };
}

const leer = () => ({ cpu: 0, rss: 0, rd: 0, wr: 0, thr: 0, fds: 0, n: 0, start: Infinity, pid: Infinity });
function addiere(s, r) {
  s.cpu += r.cpu;
  s.rss += r.rss;
  s.rd += r.rd;
  s.wr += r.wr;
  s.thr += r.thr;
  if (r.fds > 0) s.fds += r.fds;
  s.n++;
  if (r.start < s.start) s.start = r.start;
  if (r.pid < s.pid) s.pid = r.pid;
}

export function summe(rows) {
  const s = leer();
  for (const r of rows) addiere(s, r);
  return s;
}

function wertVon(feld, x, memTotal) {
  switch (feld) {
    case 'name':
      return x.name || '';
    case 'nutzer':
      return x.nutzer || '';
    case 'zustand':
      return x.zustand || '';
    case 'ramp':
      return x.rss;
    default:
      return x[feld] ?? 0;
  }
}

export function vergleicher(feld, ab, locale) {
  return (a, b) => {
    const x = wertVon(feld, a);
    const y = wertVon(feld, b);
    let r = typeof x === 'string' ? x.localeCompare(y, locale) : x - y;
    if (r === 0) r = (a.name || '').localeCompare(b.name || '', locale) || (a.pid ?? 0) - (b.pid ?? 0);
    return ab ? -r : r;
  };
}

// text a row is searched in
export function suchtext(r, gruppenName) {
  return `${r.name} ${r.comm} ${r.befehl} ${r.besch} ${r.nutzer} ${r.pid} ${r.einheit} ${r.cname} ${r.image} ${gruppenName}`.toLowerCase();
}

// Builds the visible rows of the table.
// o: {rows, gruppen: Map gid→info, modus: 'gruppiert'|'liste'|'baum', suche, nurAktiv, nurMeine, ich, kernel, kategorie,
//     sort: {feld, ab}, zu: Set of collapsed ids, locale}
export function baue(o) {
  const { rows, gruppen, modus, sort, zu, locale } = o;
  const s = o.suche.trim().toLowerCase();
  const gname = (gid) => gruppen.get(gid)?.n || gid;
  const kernelZeigen = o.kernel || o.kategorie === 'k' || modus === 'gruppiert';
  let l = rows.filter((r) => {
    const kat = (gruppen.get(r.gid)?.k) || (r.kernel ? 'k' : 's');
    if (o.kategorie && o.kategorie !== 'alle' && kat !== o.kategorie) return false;
    if (r.kernel && !kernelZeigen) return false;
    if (o.nurAktiv && !aktiv(r)) return false;
    if (o.nurMeine && r.nutzer !== o.ich) return false;
    if (s && !suchtext(r, gname(r.gid)).includes(s)) return false;
    return true;
  });
  const cmp = vergleicher(sort.feld, sort.ab, locale);
  const suchend = !!s;
  if (modus === 'liste') {
    l.sort(cmp);
    return { items: l.map((r) => ({ typ: 'proz', id: 'p' + r.pid, tiefe: 0, r })), anzahl: l.length, summe: summe(l) };
  }
  if (modus === 'baum') return baumListe(l, cmp, zu, suchend);
  // grouped: category → group → process
  const kats = new Map();
  for (const r of l) {
    const info = gruppen.get(r.gid);
    const kat = info?.k || (r.kernel ? 'k' : 's');
    if (!kats.has(kat)) kats.set(kat, new Map());
    const gm = kats.get(kat);
    if (!gm.has(r.gid)) gm.set(r.gid, []);
    gm.get(r.gid).push(r);
  }
  const items = [];
  const gesamt = summe(l);
  const knoten = (x) => ({ ...x, name: x.name });
  const katKnoten = [];
  for (const k of KATEGORIEN) {
    const gm = kats.get(k);
    if (!gm) continue;
    const gks = [];
    for (const [gid, members] of gm) {
      const info = gruppen.get(gid) || { n: gid, k };
      gks.push({ typ: 'gruppe', id: 'g:' + gid, gid, kat: k, info, name: info.n, rows: members, ...summe(members), nutzer: '', zustand: '' });
    }
    gks.sort(cmp);
    const alle = gks.flatMap((g) => g.rows);
    katKnoten.push({ typ: 'kat', id: 'k:' + k, kat: k, name: k, gruppen: gks, ...summe(alle), nutzer: '', zustand: '' });
  }
  // categories keep their fixed order (applications first); groups and processes follow the sort
  for (const kn of katKnoten) {
    const offen = suchend || !zu.has(kn.id);
    items.push({ ...kn, tiefe: 0, offen, kinder: kn.gruppen.length });
    if (!offen) continue;
    for (const g of kn.gruppen) {
      const gOffen = suchend ? true : zu.has('o:' + g.id); // groups start collapsed; "o:" = opened by the user
      items.push({ ...g, tiefe: 1, offen: gOffen, kinder: g.rows.length });
      if (!gOffen) continue;
      for (const r of [...g.rows].sort(cmp)) items.push({ typ: 'proz', id: 'p' + r.pid, tiefe: 2, r });
    }
  }
  return { items, anzahl: l.length, summe: gesamt };
}

function baumListe(l, cmp, zu, suchend) {
  const pids = new Set(l.map((r) => r.pid));
  const kinder = new Map();
  const wurzeln = [];
  for (const r of l) {
    if (r.ppid && r.ppid !== r.pid && pids.has(r.ppid)) {
      if (!kinder.has(r.ppid)) kinder.set(r.ppid, []);
      kinder.get(r.ppid).push(r);
    } else wurzeln.push(r);
  }
  const items = [];
  const gesehen = new Set();
  const gehe = (r, tiefe) => {
    if (gesehen.has(r.pid)) return;
    gesehen.add(r.pid);
    const ks = (kinder.get(r.pid) || []).sort(cmp);
    const offen = suchend || !zu.has('t:' + r.pid);
    items.push({ typ: 'proz', id: 'p' + r.pid, tiefe, r, kinder: ks.length, offen, baum: true });
    if (offen) for (const k of ks) gehe(k, tiefe + 1);
  };
  for (const r of wurzeln.sort(cmp)) gehe(r, 0);
  return { items, anzahl: l.length, summe: summe(l) };
}

// all descendants of a process (for the detail panel)
export function nachkommen(rows, pid) {
  const k = new Map();
  for (const r of rows) {
    if (!k.has(r.ppid)) k.set(r.ppid, []);
    k.get(r.ppid).push(r);
  }
  const out = [];
  const st = [pid];
  while (st.length) {
    for (const c of k.get(st.pop()) || []) {
      out.push(c);
      st.push(c.pid);
    }
  }
  return out;
}

// parents up to the root, nearest first
export function vorfahren(byPid, r) {
  const out = [];
  let p = byPid.get(r.ppid);
  while (p && out.length < 12 && !out.includes(p)) {
    out.push(p);
    p = byPid.get(p.ppid);
  }
  return out;
}

// ---- history helpers ----

export function anhaengen(arr, v, max) {
  if (!arr) return [v];
  return arr.length >= max ? arr.slice(arr.length - max + 1).concat(v) : arr.concat(v);
}

// The API (English keys) -> the shape the task manager components use; older key spellings are accepted too.
const statikIn = (s) => ({ ...s, an: s.fn ?? s.an, be: s.desc ?? s.be, sv: s.svc ?? s.sv, im: s.img ?? s.im });
export function procIn(a) {
  const g = a.groups ?? a.gruppen ?? {};
  const sys = a.sys || {};
  const m = sys.mem || {};
  return {
    ...a,
    z: a.t ?? a.z,
    neu: (a.new ?? a.neu ?? []).map(statikIn),
    gruppen: Object.fromEntries(Object.entries(g).map(([k, v]) => [k, { ...v, b: v.desc ?? v.b }])),
    sys: {
      ...sys,
      kerne: sys.cores ?? sys.kerne,
      platten: sys.disks ?? sys.platten,
      netz: (sys.net ?? sys.netz)?.map((x) => ({ ...x, a: x.kind ?? x.a })),
      mem: { ...m, frei: m.free ?? m.frei, avail: m.avail ?? m.verf, buf: m.buf ?? m.puf },
    },
  };
}
export function detailIn(d) {
  if (!d) return d;
  return { ...d, netz: d.net ?? d.netz, dateien: (d.files ?? d.dateien)?.map((f) => ({ ...f, z: f.z ?? f.t })) };
}
