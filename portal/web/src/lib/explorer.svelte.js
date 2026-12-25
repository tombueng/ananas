// File explorer: API helpers, file kinds and the upload queue. Uploads go
// one file per request (the body is the file, no multipart) so the portal
// streams them straight to the NAS; XMLHttpRequest reports the progress.
import { app, recentlyActive, toast } from './state.svelte.js';
import { ApiError } from './api.js';

const q = (o) => {
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(o)) {
    if (Array.isArray(v)) for (const x of v) p.append(k, x);
    else if (v !== undefined && v !== null && v !== '') p.set(k, v);
  }
  return p.toString();
};

export const join = (dir, name) => (dir && name ? dir + '/' + name : dir || name);
export const eltern = (p) => (p.includes('/') ? p.slice(0, p.lastIndexOf('/')) : '');
export const basis = (p) => p.slice(p.lastIndexOf('/') + 1);

// Wire format (English) <-> the field names the explorer components use
// internally. Responses are translated by exIn(), request bodies by exOut().
// Keys not listed (name, readable, broken, comment, local_only, ...) are the
// same on both sides.
const EX_IN = {
  entries: 'eintraege', shares: 'freigaben', type: 'typ', size: 'groesse', time: 'zeit', writable: 'schreibbar',
  target: 'ziel', recycle_bin: 'papierkorb', recycle_bin_tree: 'papierkorb_baum', path: 'pfad', paths: 'pfade',
  kind: 'art', error: 'fehler', done: 'erledigt', hits: 'treffer', aborted: 'abgebrochen', folder: 'ordner',
};
const EX_OUT = {
  share: 'share', freigabe: 'share', pfad: 'path', pfade: 'paths', ziel_freigabe: 'target_share', ziel: 'target',
  kopieren: 'copy', konflikt: 'conflict', endgueltig: 'permanent', ordner: 'folder',
};
const mapKeys = (v, m) => {
  if (Array.isArray(v)) return v.map((x) => mapKeys(x, m));
  if (v && typeof v === 'object') return Object.fromEntries(Object.entries(v).map(([k, x]) => [m[k] ?? k, mapKeys(x, m)]));
  return v;
};
export const exIn = (d) => mapKeys(d, EX_IN);
const CONFLICT = { ersetzen: 'replace', beide: 'both' };
export const exOut = (b) => {
  const o = mapKeys(b, EX_OUT);
  if (o.conflict in CONFLICT) o.conflict = CONFLICT[o.conflict];
  return o;
};

// address of a file: download, inline preview (view=1), as text or as a thumbnail (view=small)
export function dateiUrl(freigabe, pfad, ansicht = '') {
  return '/api/explorer/file?' + q({ share: freigabe, path: pfad, view: ansicht === 'klein' ? 'small' : ansicht });
}
export function zipUrl(freigabe, pfade) {
  return '/api/explorer/zip?' + q({ share: freigabe, path: pfade });
}
export const listeUrl = (freigabe, pfad) => '/api/explorer/list?' + q({ share: freigabe, path: pfad });
export const sucheUrl = (freigabe, pfad, text) => '/api/explorer/search?' + q({ share: freigabe, path: pfad, q: text });

// starts a download without leaving the page
export async function herunterladen(url) {
  // ask for the first byte first: on an error the server answers with JSON, which a plain
  // download would save as "file.json" instead of telling the user what is wrong
  try {
    const r = await fetch(url, { headers: { Range: 'bytes=0-0' }, credentials: 'same-origin' });
    if (!r.ok) {
      let msg = '';
      try {
        const j = await r.json();
        msg = j?.error?.message || j?.message || (typeof j?.error === 'string' ? j.error : '');
      } catch {
        /* no JSON body */
      }
      toast(msg || `HTTP ${r.status}`, 'error', 8000);
      return;
    }
  } catch {
    /* network problem: let the browser try */
  }
  const a = document.createElement('a');
  a.href = url;
  a.download = '';
  a.rel = 'noopener';
  document.body.appendChild(a);
  a.click();
  a.remove();
}

// ---------------------------------------------------------------- kinds

const ARTEN = {
  bild: ['png', 'jpg', 'jpeg', 'gif', 'webp', 'avif', 'bmp', 'ico'],
  video: ['mp4', 'm4v', 'webm', 'ogv', 'mov', 'mkv'],
  audio: ['mp3', 'm4a', 'aac', 'ogg', 'oga', 'opus', 'flac', 'wav'],
  pdf: ['pdf'],
  text: ['txt', 'md', 'markdown', 'log', 'csv', 'tsv', 'json', 'yaml', 'yml', 'toml', 'ini', 'conf', 'cfg', 'env', 'xml', 'html', 'htm',
    'svg', 'css', 'js', 'mjs', 'cjs', 'ts', 'jsx', 'tsx', 'svelte', 'vue', 'go', 'mod', 'sum', 'py', 'rb', 'pl', 'php', 'sh', 'bash', 'zsh',
    'fish', 'c', 'h', 'cpp', 'hpp', 'cc', 'rs', 'java', 'kt', 'swift', 'cs', 'sql', 'properties', 'service', 'timer', 'mount', 'nfo',
    'srt', 'vtt', 'gitignore', 'dockerfile', 'makefile', 'tex', 'bib', 'rst', 'adoc', 'diff', 'patch', 'lua', 'r', 'scss', 'less'],
  archiv: ['zip', 'gz', 'tgz', 'xz', 'zst', 'bz2', '7z', 'rar', 'tar', 'iso', 'dmg', 'deb', 'rpm'],
  tabelle: ['xls', 'xlsx', 'ods'],
  dokument: ['doc', 'docx', 'odt', 'rtf', 'ppt', 'pptx', 'odp', 'pages', 'epub'],
};
const ART_VON = {};
for (const [art, l] of Object.entries(ARTEN)) for (const e of l) ART_VON[e] = art;
const TEXT_NAMEN = new Set(['makefile', 'dockerfile', 'readme', 'license', 'changelog', 'authors', 'copying', 'todo']);

export function endung(name) {
  const i = name.lastIndexOf('.');
  return i > 0 ? name.slice(i + 1).toLowerCase() : '';
}

// kind of an entry: ordner, bild, video, audio, pdf, text, archiv, tabelle, dokument, datei, aussen, sonst
export function art(e) {
  if (e.typ === 'd' || (e.typ === 'l' && e.ziel === 'd')) return 'ordner';
  if (e.typ === 'l' && !e.ziel) return 'aussen';
  if (e.typ === 's') return 'sonst';
  const x = endung(e.name);
  if (ART_VON[x]) return ART_VON[x];
  if (!x && TEXT_NAMEN.has(e.name.toLowerCase())) return 'text';
  return 'datei';
}

export const vorschaubar = (a) => a === 'bild' || a === 'video' || a === 'audio' || a === 'pdf' || a === 'text';

// ---------------------------------------------------------------- uploads

export const hoch = $state({ liste: [], offen: false });
let neueId = 1;
let laeuft = false;
let konfliktFrage = null; // async (posten) => 'ersetzen' | 'ueberspringen'
let nachJedem = null; // called after every finished item (refresh)

export function hochladenEinrichten({ frage, fertig }) {
  konfliktFrage = frage;
  nachJedem = fertig;
}

// posten: {art:'datei', file, freigabe, pfad, name} or {art:'ordner', freigabe, pfad, name}
export function einreihen(posten, gruppe) {
  for (const p of posten) {
    hoch.liste.push({ id: neueId++, gruppe, status: 'wartet', geladen: 0, groesse: p.file?.size || 0, fehler: '', xhr: null, ...p });
  }
  hoch.offen = true;
  weiter();
}

export function abbrechen(id) {
  const p = hoch.liste.find((x) => x.id === id);
  if (!p) return;
  if (p.status === 'laeuft') p.xhr?.abort();
  else if (p.status === 'wartet') p.status = 'abgebrochen';
}
export function alleAbbrechen() {
  for (const p of hoch.liste) abbrechen(p.id);
}
export function erledigteWeg() {
  hoch.liste = hoch.liste.filter((p) => p.status === 'wartet' || p.status === 'laeuft');
  if (!hoch.liste.length) hoch.offen = false;
}

const gruppenEntscheidung = new Map(); // gruppe → 'ersetzen' | 'ueberspringen'

async function weiter() {
  if (laeuft) return;
  laeuft = true;
  try {
    for (;;) {
      const p = hoch.liste.find((x) => x.status === 'wartet');
      if (!p) break;
      p.status = 'laeuft';
      try {
        if (p.art === 'ordner') await ordnerAnlegen(p);
        else await senden(p, false);
        p.status = 'fertig';
      } catch (e) {
        if (e.code === 'conflict' && p.art === 'datei') {
          let wahl = gruppenEntscheidung.get(p.gruppe);
          if (!wahl && konfliktFrage) {
            const r = await konfliktFrage(p);
            wahl = r.wahl;
            if (r.alle) gruppenEntscheidung.set(p.gruppe, wahl);
          }
          if (wahl === 'ersetzen') {
            try {
              p.geladen = 0;
              await senden(p, true);
              p.status = 'fertig';
            } catch (e2) {
              setzeFehler(p, e2);
            }
          } else p.status = 'uebersprungen';
        } else setzeFehler(p, e);
      }
      nachJedem?.(p);
    }
  } finally {
    laeuft = false;
  }
}

function setzeFehler(p, e) {
  if (e.name === 'AbortError') p.status = 'abgebrochen';
  else {
    p.status = 'fehler';
    p.fehler = e.message || String(e);
  }
}

async function ordnerAnlegen(p) {
  const r = await fetch('/api/explorer/folder', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': app.session?.csrf || '', 'X-User-Activity': '1' },
    body: JSON.stringify(exOut({ freigabe: p.freigabe, pfad: p.pfad, name: p.name })),
  });
  if (r.ok) return;
  const d = await r.json().catch(() => ({}));
  if (d.code === 'conflict') return; // exists already: fine, files go in there
  throw new ApiError(d.error || r.statusText, r.status, d.code || '');
}

function senden(p, ersetzen) {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    p.xhr = xhr;
    xhr.open('POST', '/api/explorer/upload?' + q({ share: p.freigabe, path: p.pfad, name: p.name, replace: ersetzen ? '1' : '' }));
    xhr.setRequestHeader('X-CSRF-Token', app.session?.csrf || '');
    xhr.setRequestHeader('Content-Type', 'application/octet-stream');
    if (recentlyActive()) xhr.setRequestHeader('X-User-Activity', '1');
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable) p.geladen = e.loaded;
    };
    xhr.onload = () => {
      p.xhr = null;
      if (xhr.status >= 200 && xhr.status < 300) {
        p.geladen = p.groesse;
        resolve();
        return;
      }
      let d = {};
      try {
        d = JSON.parse(xhr.responseText);
      } catch {}
      reject(new ApiError(d.error || xhr.statusText, xhr.status, d.code || ''));
    };
    xhr.onerror = () => {
      p.xhr = null;
      reject(new ApiError('network error', 0, 'network'));
    };
    xhr.onabort = () => {
      p.xhr = null;
      const e = new Error('abgebrochen');
      e.name = 'AbortError';
      reject(e);
    };
    xhr.send(p.file);
  });
}

// files and folders dropped from the desktop (folders through
// webkitGetAsEntry, read completely before anything is queued)
export async function ausAblage(dt) {
  const eintraege = [];
  const items = [...(dt.items || [])].filter((i) => i.kind === 'file');
  const roh = items.map((i) => (i.webkitGetAsEntry ? i.webkitGetAsEntry() : null));
  if (!roh.length || roh.some((x) => !x)) {
    for (const f of dt.files || []) eintraege.push({ art: 'datei', file: f, rel: '', name: f.name });
    return eintraege;
  }
  const datei = (fe) => new Promise((res, rej) => fe.file(res, rej));
  const lesen = (r) => new Promise((res, rej) => r.readEntries(res, rej));
  async function gehe(entry, rel, tiefe) {
    if (entry.isFile) {
      eintraege.push({ art: 'datei', file: await datei(entry), rel, name: entry.name });
    } else if (entry.isDirectory && tiefe < 32) {
      eintraege.push({ art: 'ordner', rel, name: entry.name });
      const r = entry.createReader();
      for (;;) {
        const teil = await lesen(r);
        if (!teil.length) break;
        for (const c of teil) await gehe(c, join(rel, entry.name), tiefe + 1);
      }
    }
  }
  for (const e of roh) await gehe(e, '', 0);
  return eintraege;
}
