// Desktop shell: app registry, windows, desktop icons, pinned apps, widgets.
// The layout is stored per user in localStorage (ananas.desktop.v1.<user>).
// Navigation inside the portal (links, navigate()) opens or focuses the
// window of the app the target belongs to; one window per app.
import { getMigrated } from '../lib/storage.js';
import { setNavigateHook, setGlobalRoute, fixLegacyPath } from '../lib/router.svelte.js';
import { expandHost } from '../lib/format.js';
import { api } from '../lib/api.js';
import { theme, setTheme } from '../lib/theme.svelte.js';
import { app as appState } from '../lib/state.svelte.js';
import { tenantPages, hostingOn, inTenant, isActing, canManageTenants } from '../lib/tenant.svelte.js';

// ---------------------------------------------------------------- apps
// paths: routes of router.svelte.js the app shows. settings is one window
// with a section list.
export const SYSTEM_APPS = [
  { id: 'overview', icon: 'gauge', paths: ['/'], area: 'uebersicht', w: 1200, h: 800 },
  { id: 'files', icon: 'folderOpen', paths: ['/files'], area: 'dateien', w: 1180, h: 760 },
  { id: 'shares', icon: 'shares', paths: ['/shares'], area: 'dateien' },
  { id: 'timetravel', icon: 'snapshots', paths: ['/snapshots'], area: 'dateien' },
  { id: 'containers', icon: 'containers', paths: ['/containers'], area: 'apps' },
  { id: 'vms', icon: 'vms', paths: ['/vms'], area: 'apps' },
  { id: 'catalog', icon: 'package', paths: ['/catalog'], area: 'apps' },
  { id: 'apps', icon: 'blocks', paths: ['/apps'], area: 'apps' },
  { id: 'hosting', icon: 'globe', paths: ['/hosting'], area: 'apps', w: 1240, h: 780 },
  { id: 'gateway', icon: 'shieldCheck', paths: ['/gateway'], area: 'apps', w: 1100, h: 760 },
  { id: 'firewall', icon: 'shieldCheck', paths: ['/firewall'], area: 'netzwerk', w: 1040, h: 740 },
  { id: 'backup', icon: 'archive', paths: ['/backup', '/protection', '/client-backup'], area: 'sicherung' },
  { id: 'cloudsync', icon: 'cloud', paths: ['/cloud-sync'], area: 'sicherung', w: 1180, h: 780 },
  { id: 'users', icon: 'users', paths: ['/users'], area: 'zugang' },
  { id: 'tenants', icon: 'users', paths: ['/tenants'], area: 'zugang', w: 1180, h: 760 },
  { id: 'myusers', icon: 'users', paths: ['/my-users'], area: 'zugang', w: 1040, h: 740 },
  { id: 'anmeldedienst', icon: 'shieldCheck', paths: ['/sign-in-service'], area: 'zugang', w: 1100, h: 760 },
  { id: 'account', icon: 'key', paths: ['/account'], area: 'zugang', w: 900 },
  { id: 'monitor', icon: 'activity', paths: ['/resources'], area: 'system' },
  { id: 'taskmanager', icon: 'memory', paths: ['/processes'], area: 'system', w: 1100, h: 720 },
  { id: 'updatehistory', icon: 'clock', paths: ['/update-history'], area: 'system', w: 1160, h: 780 },
  { id: 'logs', icon: 'logs', paths: ['/logs'], area: 'system' },
  { id: 'settings', icon: 'settings', paths: ['/storage', '/network', '/system', '/hardware', '/energy', '/memory', '/tasks', '/notifications', '/history-storage'], area: 'system', w: 1180, h: 780 },
  { id: 'assistants', icon: 'sliders', paths: ['/assistants', '/certificates', '/ports', '/backup-partner', '/phone-vpn'], area: 'system', w: 1100, h: 780 },
  { id: 'setup', icon: 'sliders', paths: ['/setup'], area: 'system', w: 1040, h: 760 },
  { id: 'appearance', icon: 'sun', paths: ['/appearance'], w: 980, h: 720 },
  { id: 'help', icon: 'help', paths: ['/help'], prefix: true, w: 900 },
];
// sections of the settings window: path, label key, icon
export const SETTINGS = [
  ['/storage', 'app.storage', 'storage'],
  ['/network', 'app.network', 'network'],
  ['/system', 'app.system', 'package'],
  ['/hardware', 'app.hardware', 'fan'],
  ['/energy', 'app.energy', 'zap'],
  ['/memory', 'app.memory', 'memory'],
  ['/tasks', 'app.tasks', 'calendar'],
  ['/notifications', 'app.notifications', 'bell'],
  ['/history-storage', 'app.chronik', 'database'],
];

const extIcon = { home: 'home', container: 'layers', settings: 'sliders', terminal: 'terminal', image: 'images', file: 'fileStack', 'file-text': 'fileStack', radio: 'radio', archive: 'archive' };

// all apps: system apps and the app tiles of the configuration (/api/apps)
export function alleApps(tiles) {
  const ext = (tiles || []).map((a) => ({
    id: 'ext:' + a.name,
    extern: true,
    name: a.name,
    icon: extIcon[a.icon] || a.icon || 'app',
    url: a.url,
    description: a.description,
    description_en: a.description_en,
    health: a.health?.state,
    embed: !!a.embed,
  }));
  // apps that need something this device does not have (e.g. no Docker) are left out
  const caps = appState.meta?.capabilities || {};
  const braucht = { containers: 'docker', vms: 'vms', gateway: 'gateway' };
  // a tenant scope (also a sysadmin acting in a tenant) only gets its own few apps and no app tiles
  if (inTenant()) return SYSTEM_APPS.filter((a) => tenantPages().includes(a.id));
  return [
    ...SYSTEM_APPS.filter((a) => {
      if (a.id === 'tenants') return canManageTenants();
      if (a.id === 'myusers') return false;
      if (a.id === 'hosting') return hostingOn();
      if (a.id === 'cloudsync') return !!caps.cloudsync;
      return !braucht[a.id] || caps[braucht[a.id]] !== false;
    }),
    ...ext,
  ];
}

export function appFuerPfad(path) {
  for (const a of SYSTEM_APPS) {
    if (a.paths.includes(path)) return a;
    if (a.prefix && a.paths.some((p) => path === p || path.startsWith(p + '/'))) return a;
  }
  return null;
}

// ---------------------------------------------------------------- state
export const TASKLEISTE = 46;
const KEY = 'ananas.desktop.v1.';

const STANDARD = () => ({
  fenster: [],
  fokus: null,
  zz: 10,
  symbole: ['overview', 'files', 'shares', 'timetravel', 'containers', 'backup', 'settings', 'appearance'],
  angeheftet: ['files', 'containers', 'taskmanager', 'settings'],
  widgets: null, // null: place the default set on first start
  muster: true,
});

export const desk = $state(STANDARD());
// not stored
export const ui = $state({ starter: false, mitteilungen: false, galerie: false, menue: null, benutzer: '', geladen: false, snap: null });
export const ansicht = $state({ modus: 'desktop', breit: true });

let speicherTimer = 0;
let neueId = 1;

function uebernehmen(s) {
  if (!s || !Array.isArray(s.fenster)) return false;
  Object.assign(desk, { ...STANDARD(), ...s, fenster: s.fenster.filter((f) => f && f.app && (f.url || appById(f.app))).slice(0, 12).map((f) => (f.path ? { ...f, path: fixLegacyPath(f.path) } : f)) });
  neueId = Math.max(0, ...desk.fenster.map((f) => +String(f.id).replace(/\D/g, '') || 0)) + 1;
  return true;
}

// layout: first from this browser (fast), then from the server (the same on
// every device); theme and view travel with it
export function laden(user) {
  // a sysadmin acting in a tenant gets a separate, never saved layout: the own one stays untouched
  ui.benutzer = (user || '') + (isActing() ? '@' + appState.session.scope.tenant : '');
  // deep link (address bar): its page wins over the stored path of an already open window
  const tiefApp = location.pathname !== '/' ? appFuerPfad(location.pathname) : null;
  const tief = tiefApp ? { app: tiefApp.id, path: location.pathname, search: location.search } : null;
  Object.assign(desk, STANDARD());
  try {
    uebernehmen(JSON.parse(localStorage.getItem(KEY + ui.benutzer) || 'null'));
  } catch {}
  if (inTenant()) tenantLayout();
  ui.geladen = false;
  if (isActing()) {
    ui.geladen = true;
    return;
  }
  api('/api/desktop')
    .then((d) => {
      const s = d?.desktop;
      if (!s || s.v !== 1) return;
      const offen = desk.fenster.map((f) => f.app);
      if (uebernehmen(s.desk)) {
        // windows opened in the meantime (deep link) stay open
        for (const a of offen) if (!fensterVon(a)) oeffne(a);
        if (tief) oeffne(tief.app, { path: tief.path, search: tief.search });
      }
      if (inTenant()) tenantLayout();
      if (s.theme && s.theme !== theme.mode) setTheme(s.theme);
      // only take over the view from the server if it was not just chosen here
      const sv = s.view === 'classic' ? 'klassisch' : s.view || s.ansicht;
      if (!ansichtGewaehlt && (sv === 'klassisch' || sv === 'desktop')) setAnsicht(sv, false);
    })
    .catch(() => {})
    .finally(() => {
      ui.geladen = true;
      speichern();
    });
}

// icons, pins and windows of a tenant scope: only its own apps
function tenantLayout() {
  desk.symbole = desk.symbole.filter((id) => tenantPages().includes(id));
  desk.angeheftet = desk.angeheftet.filter((id) => tenantPages().includes(id));
  if (!desk.symbole.includes('myusers')) desk.symbole.unshift('myusers');
  if (!desk.angeheftet.includes('myusers')) desk.angeheftet.unshift('myusers');
  desk.fenster = desk.fenster.filter((f) => tenantPages().includes(f.app));
  if (desk.widgets) desk.widgets = desk.widgets.filter((w) => w.typ === 'clock');
}

let serverTimer = 0;
export function speichern() {
  clearTimeout(speicherTimer);
  speicherTimer = setTimeout(() => {
    try {
      localStorage.setItem(KEY + ui.benutzer, JSON.stringify(desk));
    } catch {}
  }, 300);
  clearTimeout(serverTimer);
  serverTimer = setTimeout(serverSpeichern, 2000);
}
function serverSpeichern() {
  // only save once this user's layout is loaded; otherwise
  // the empty default would overwrite the saved layout
  if (!ui.benutzer || !ui.geladen || isActing()) return;
  api('/api/desktop', { method: 'PUT', body: { v: 1, desk: JSON.parse(JSON.stringify(desk)), theme: theme.mode, view: ansicht.modus === 'klassisch' ? 'classic' : 'desktop' } }).catch(() => {});
}

export function appById(id) {
  return SYSTEM_APPS.find((a) => a.id === id) || null;
}

// ---------------------------------------------------------------- windows
function flaeche() {
  return { w: innerWidth, h: innerHeight - TASKLEISTE };
}

function startGeometrie(app) {
  const { w, h } = flaeche();
  const n = desk.fenster.filter((f) => !f.min).length;
  const fw = Math.min(app?.w || 1080, w - 80);
  const fh = Math.min(app?.h || 720, h - 40);
  const x = Math.max(16, Math.min(w - fw - 16, Math.round((w - fw) / 2) + (n % 6) * 28 - 70));
  const y = Math.max(8, Math.min(h - fh - 8, 24 + (n % 6) * 28));
  return { x, y, w: fw, h: fh };
}

export function fensterVon(appId) {
  return desk.fenster.find((f) => f.app === appId) || null;
}

export function fokussiere(id) {
  const f = desk.fenster.find((x) => x.id === id);
  if (!f) return;
  f.min = false;
  f.z = ++desk.zz;
  desk.fokus = id;
  if (!f.url) setGlobalRoute(f.path + (f.search || ''));
  speichern();
}

// opens (or focuses) the window of an app; path/search select the page
export function oeffne(appId, { path, search = '' } = {}) {
  ui.starter = false;
  const app = appById(appId);
  if (!app) return null;
  if (inTenant() && !tenantPages().includes(appId)) return null;
  let f = fensterVon(appId);
  // Replace legacy "Files" windows with the explorer
  if (f && f.url) {
    schliesse(f.id);
    f = null;
  }
  const ziel = path || app.paths[0];
  if (f) {
    if (path && (f.path !== ziel || (f.search || '') !== search)) {
      f.path = ziel;
      f.search = search;
    }
  } else {
    f = { id: 'f' + neueId++, app: appId, path: ziel, search, ...startGeometrie(app), z: ++desk.zz, min: false, max: false, snap: null };
    desk.fenster.push(f);
  }
  fokussiere(f.id);
  return f;
}

// external app: a new tab, or (on request) a window with an iframe
export function oeffneExtern(app, { fenster = false } = {}) {
  ui.starter = false;
  const url = expandHost(app.url);
  if (!fenster) {
    window.open(url, '_blank', 'noopener,noreferrer');
    return;
  }
  let f = fensterVon(app.id);
  if (!f) {
    f = { id: 'f' + neueId++, app: app.id, name: app.name, icon: app.icon, url: app.url, embed: !!app.embed, path: '', search: '', ...startGeometrie({ w: 1200, h: 800 }), z: ++desk.zz, min: false, max: false, snap: null };
    desk.fenster.push(f);
  }
  fokussiere(f.id);
}

// start an app from the start menu, a desktop icon or the taskbar
export function starteApp(a) {
  if (!a) return;
  if (a.extern) oeffneExtern(a, { fenster: a.embed });
  else oeffne(a.id);
}

export function schliesse(id) {
  const i = desk.fenster.findIndex((f) => f.id === id);
  if (i < 0) return;
  desk.fenster.splice(i, 1);
  if (desk.fokus === id) fokusAufOberstes();
  speichern();
}

export function minimiere(id) {
  const f = desk.fenster.find((x) => x.id === id);
  if (!f) return;
  f.min = true;
  if (desk.fokus === id) fokusAufOberstes();
  speichern();
}

export function maximiere(id, an) {
  const f = desk.fenster.find((x) => x.id === id);
  if (!f) return;
  f.max = an ?? !(f.max || f.snap);
  f.snap = null;
  fokussiere(id);
}

export function einrasten(id, seite) {
  const f = desk.fenster.find((x) => x.id === id);
  if (!f) return;
  f.max = false;
  f.snap = f.snap === seite ? null : seite;
  fokussiere(id);
}

function fokusAufOberstes() {
  const sichtbar = desk.fenster.filter((f) => !f.min).sort((a, b) => b.z - a.z);
  if (sichtbar.length) fokussiere(sichtbar[0].id);
  else {
    desk.fokus = null;
    setGlobalRoute('/');
  }
}

// taskbar click: focus, or minimise when it already has the focus
export function umschalten(appId) {
  const f = fensterVon(appId);
  if (!f) return oeffne(appId);
  if (desk.fokus === f.id && !f.min) minimiere(f.id);
  else fokussiere(f.id);
}

export function alleMinimieren() {
  for (const f of desk.fenster) f.min = true;
  desk.fokus = null;
  setGlobalRoute('/');
  speichern();
}

// keep windows reachable after the browser window got smaller
export function einpassen() {
  const { w, h } = flaeche();
  for (const f of desk.fenster) {
    f.w = Math.min(f.w, w);
    f.h = Math.min(f.h, h);
    f.x = Math.max(-f.w + 120, Math.min(f.x, w - 120));
    f.y = Math.max(0, Math.min(f.y, h - 40));
  }
}

// ---------------------------------------------------------------- icons, pins
export function aufDesktop(id, an = true) {
  const i = desk.symbole.indexOf(id);
  if (an && i < 0) desk.symbole.push(id);
  if (!an && i >= 0) desk.symbole.splice(i, 1);
  speichern();
}
export function anheften(id, an = true) {
  const i = desk.angeheftet.indexOf(id);
  if (an && i < 0) desk.angeheftet.push(id);
  if (!an && i >= 0) desk.angeheftet.splice(i, 1);
  speichern();
}

// ---------------------------------------------------------------- widgets
export const WIDGETS = ['clock', 'system', 'hardware', 'storage', 'notices', 'services', 'containers', 'network', 'backup'];
export const WIDGET_BREITE = 300;

export function standardWidgets() {
  if (desk.widgets) return;
  const x = Math.max(24, innerWidth - WIDGET_BREITE - 24);
  if (inTenant()) {
    desk.widgets = [{ id: 'w1', typ: 'clock', x, y: 20 }];
    speichern();
    return;
  }
  desk.widgets = [
    { id: 'w1', typ: 'clock', x, y: 20 },
    { id: 'w2', typ: 'system', x, y: 140 },
    { id: 'w3', typ: 'storage', x, y: 330 },
    { id: 'w4', typ: 'notices', x, y: 470 },
  ];
  speichern();
}
export function widgetHinzu(typ) {
  const n = (desk.widgets || []).length;
  const id = 'w' + Date.now().toString(36);
  desk.widgets = [...(desk.widgets || []), { id, typ, x: Math.max(24, innerWidth - WIDGET_BREITE * 2 - 48), y: 20 + (n % 5) * 40 }];
  ui.galerie = false;
  speichern();
}
export function widgetWeg(id) {
  desk.widgets = desk.widgets.filter((w) => w.id !== id);
  speichern();
}

// ---------------------------------------------------------------- navigation
export function desktopAn() {
  setNavigateHook((to) => {
    const u = new URL(to, location.origin);
    if (u.origin !== location.origin || u.pathname.startsWith('/api/') || u.pathname === '/login') return false;
    const app = appFuerPfad(u.pathname);
    if (!app) return false;
    oeffne(app.id, { path: u.pathname, search: u.search });
    return true;
  });
}
export function desktopAus() {
  setNavigateHook(null);
}

// ---------------------------------------------------------------- view
const ANSICHT_KEY = 'ananas.view';
const mqBreit = typeof matchMedia === 'function' ? matchMedia('(min-width: 1024px) and (hover: hover)') : null;
export function ansichtInit() {
  try {
    ansicht.modus = getMigrated(localStorage, ANSICHT_KEY, 'ananas.ansicht') === 'klassisch' ? 'klassisch' : 'desktop';
  } catch {}
  ansicht.breit = mqBreit ? mqBreit.matches : true;
  mqBreit?.addEventListener('change', () => (ansicht.breit = mqBreit.matches));
}
let ansichtGewaehlt = false;
export function setAnsicht(m, merken = true) {
  if (merken) ansichtGewaehlt = true;
  ansicht.modus = m;
  try {
    localStorage.setItem(ANSICHT_KEY, m);
  } catch {}
  if (merken) serverSpeichern();
}
