// History-API router. The Go server answers every non-API path with
// index.html, so deep links like /containers work after a reload.
// Every page belongs to one of eight areas (Bereiche). The rail shows the
// areas with their status light; the active area unfolds its pages.

export const bereiche = [
  { id: 'uebersicht', label: 'area.uebersicht', icon: 'dashboard' },
  { id: 'dateien', label: 'area.dateien', icon: 'folder' },
  { id: 'speicher', label: 'area.speicher', icon: 'storage' },
  { id: 'apps', label: 'area.apps', icon: 'apps' },
  { id: 'sicherung', label: 'area.sicherung', icon: 'archive' },
  { id: 'zugang', label: 'area.zugang', icon: 'users' },
  { id: 'netzwerk', label: 'area.netzwerk', icon: 'network' },
  { id: 'system', label: 'area.system', icon: 'settings' },
];

export const routes = [
  { path: '/', key: 'dashboard', label: 'nav.dashboard', icon: 'dashboard', help: 'uebersicht', area: 'uebersicht' },
  { path: '/files', key: 'files', label: 'nav.files', icon: 'folder', help: 'dateien', area: 'dateien' },
  { path: '/shares', key: 'shares', label: 'nav.shares', icon: 'shares', help: 'freigaben', area: 'dateien' },
  { path: '/snapshots', key: 'snapshots', label: 'nav.snapshots', icon: 'snapshots', help: 'snapshots', area: 'dateien' },
  { path: '/storage', key: 'storage', label: 'nav.storage', icon: 'storage', help: 'speicher', area: 'speicher' },
  { path: '/apps', key: 'apps', label: 'nav.apps', icon: 'apps', help: 'apps', area: 'apps' },
  { path: '/containers', key: 'containers', label: 'nav.containers', icon: 'containers', help: 'container', area: 'apps' },
  { path: '/vms', key: 'vms', label: 'nav.vms', icon: 'vms', help: 'vms', area: 'apps' },
  { path: '/catalog', key: 'catalog', label: 'nav.catalog', icon: 'package', help: 'katalog', area: 'apps' },
  { path: '/backup', key: 'backup', label: 'nav.backup', icon: 'archive', help: 'sicherung', area: 'sicherung' },
  { path: '/protection', key: 'protection', label: 'nav.protection', icon: 'shieldCheck', help: 'sicherung', area: 'sicherung' },
  { path: '/cloud-sync', key: 'cloudsync', label: 'nav.cloudsync', icon: 'cloud', help: 'sicherung', area: 'sicherung' },
  { path: '/client-backup', key: 'clientbackup', label: 'nav.clientbackup', icon: 'monitor', help: 'pc-sicherung', area: 'sicherung' },
  { path: '/tenants', key: 'tenants', label: 'nav.tenants', icon: 'users', help: 'mandanten', area: 'zugang' },
  { path: '/my-users', key: 'myusers', label: 'nav.myusers', icon: 'users', help: 'mandanten', area: 'zugang' },
  { path: '/users', key: 'users', label: 'nav.users', icon: 'users', help: 'benutzer', area: 'zugang' },
  { path: '/hosting', key: 'hosting', label: 'nav.hosting', icon: 'globe', help: 'apps', area: 'apps' },
  { path: '/gateway', key: 'gateway', label: 'nav.gateway', icon: 'shieldCheck', help: 'gateway', area: 'apps' },
  { path: '/sign-in-service', key: 'anmeldedienst', label: 'nav.anmeldedienst', icon: 'shieldCheck', help: 'anmeldedienst', area: 'zugang' },
  { path: '/account', key: 'account', label: 'nav.account', icon: 'key', help: 'konto', area: 'zugang' },
  { path: '/network', key: 'network', label: 'nav.network', icon: 'network', help: 'netzwerk', area: 'netzwerk' },
  { path: '/system', key: 'system', label: 'nav.system', icon: 'package', help: 'system', area: 'system' },
  { path: '/hardware', key: 'hardware', label: 'nav.hardware', icon: 'hardware', help: 'hardware', area: 'system' },
  { path: '/energy', key: 'energy', label: 'nav.energy', icon: 'zap', help: 'energie', area: 'system' },
  { path: '/memory', key: 'memory', label: 'nav.memory', icon: 'memory', help: 'system', area: 'system' },
  { path: '/resources', key: 'resources', label: 'nav.resources', icon: 'activity', help: 'verlauf', area: 'system' },
  { path: '/update-history', key: 'updatehistory', label: 'nav.updatehistory', icon: 'clock', help: 'update-verlauf', area: 'system' },
  { path: '/history-storage', key: 'chronik', label: 'nav.chronik', icon: 'database', help: 'aufbewahrung', area: 'system' },
  { path: '/tasks', key: 'tasks', label: 'nav.tasks', icon: 'calendar', help: 'aufgaben', area: 'system' },
  { path: '/appearance', key: 'appearance', label: 'nav.appearance', icon: 'sun', help: 'erscheinungsbild', area: 'system' },
  { path: '/notifications', key: 'notifications', label: 'nav.notifications', icon: 'bell', help: 'meldungen', area: 'system' },
  { path: '/processes', key: 'processes', label: 'nav.processes', icon: 'memory', help: 'prozesse', area: 'system' },
  { path: '/logs', key: 'logs', label: 'nav.logs', icon: 'logs', help: 'protokolle', area: 'system' },
  { path: '/assistants', key: 'assistants', label: 'nav.assistants', icon: 'sliders', help: 'assistenten', area: 'system' },
  { path: '/setup', key: 'setup', label: 'nav.setup', icon: 'sliders', help: 'ersteinrichtung', area: 'system' },
  { path: '/certificates', key: 'certificates', label: 'nav.certificates', icon: 'shieldCheck', help: 'assistenten', area: 'netzwerk' },
  { path: '/ports', key: 'ports', label: 'nav.ports', icon: 'router', help: 'assistenten', area: 'netzwerk' },
  { path: '/mail', key: 'mail', label: 'nav.mail', icon: 'mail', help: 'assistenten', area: 'netzwerk' },
  { path: '/firewall', key: 'firewall', label: 'nav.firewall', icon: 'shieldCheck', help: 'firewall', area: 'netzwerk' },
  { path: '/backup-partner', key: 'backuppartner', label: 'nav.backuppartner', icon: 'archive', help: 'assistenten', area: 'sicherung' },
  { path: '/phone-vpn', key: 'phonevpn', label: 'nav.phonevpn', icon: 'globe', help: 'assistenten', area: 'netzwerk' },
  { path: '/help', key: 'help', label: 'nav.help', icon: 'help', help: 'index', area: 'system' },
];

import { getContext } from 'svelte';
import { app } from './state.svelte.js';
import { tenantPages, hostingOn } from './tenant.svelte.js';

// Which pages this account may open: a tenant scope (also a sysadmin acting in a
// tenant) only gets its own few pages; "Tenants" is for the device administrator
// and only when [tenants] is on; "My users" only inside a tenant.
export function sichtbar(r) {
  const sc = app.session?.scope;
  if (sc?.kind === 'tenant') return tenantPages().includes(r.key);
  if (r.key === 'hosting') return hostingOn();
  if (r.key === 'hardware') return app.meta?.hardware !== false;
  if (r.key === 'myusers') return false;
  if (r.key === 'cloudsync') return !!app.meta?.capabilities?.cloudsync && sc?.kind !== 'tenant';
  if (r.key === 'tenants') return !!app.meta?.capabilities?.tenants && sc?.kind === 'system' && !!sc.sysadmin;
  return true;
}
export function sichtbareRoutes() {
  return routes.filter(sichtbar);
}
export function sichtbareBereiche() {
  const ok = new Set(sichtbareRoutes().map((r) => r.area));
  return bereiche.filter((b) => ok.has(b.id));
}

// first page of an area (where its rail key leads)
export function areaStart(id) {
  return sichtbareRoutes().find((r) => r.area === id)?.path || '/';
}
export function areaPages(id) {
  return sichtbareRoutes().filter((r) => r.area === id);
}

// Reads a query parameter by its English name.
export function qget(query, name, legacy) {
  return query.get(name) ?? (legacy ? query.get(legacy) : null);
}

// Legacy German routes: rewritten to the current route on load and navigation.
export const legacyRoutes = { '/anmeldedienst': '/sign-in-service' };
export function fixLegacyPath(p) {
  return legacyRoutes[p] || p;
}

// an old bookmark opens the current route
if (legacyRoutes[location.pathname]) history.replaceState(null, '', fixLegacyPath(location.pathname) + location.search + location.hash);

export const router = $state({ path: location.pathname, query: new URLSearchParams(location.search) });

// Pages call useRouter() during init: inside a desktop window they get the
// window's own route ({path, query}), otherwise the global one.
export function useRouter() {
  return getContext('fenster-router') || router;
}

// The desktop takes over navigation (opens or focuses the app window).
// The hook returns true when it handled the target.
let hook = null;
export function setNavigateHook(fn) {
  hook = fn;
}

// Route of the focused desktop window: global router and address bar follow
// it without adding history entries.
export function setGlobalRoute(to) {
  const u = new URL(to, location.origin);
  u.pathname = fixLegacyPath(u.pathname);
  if (u.pathname + u.search !== location.pathname + location.search) history.replaceState(null, '', u.pathname + u.search + u.hash);
  router.path = u.pathname;
  router.query = u.searchParams;
}

export function current() {
  const p = router.path;
  if (p.startsWith('/help')) return routes.find((r) => r.key === 'help');
  return routes.find((r) => r.path === p) || routes[0];
}

export function navigate(to, { replace = false } = {}) {
  const u0 = new URL(to, location.origin);
  to = fixLegacyPath(u0.pathname) + u0.search + u0.hash;
  if (hook && hook(to, { replace })) return;
  const u = new URL(to, location.origin);
  if (u.pathname + u.search === location.pathname + location.search) return;
  if (replace) history.replaceState(null, '', u.pathname + u.search + u.hash);
  else history.pushState(null, '', u.pathname + u.search + u.hash);
  router.path = u.pathname;
  router.query = u.searchParams;
}

export function initRouter() {
  addEventListener('popstate', () => {
    router.path = location.pathname;
    router.query = new URLSearchParams(location.search);
  });
  // Intercept same-origin links so navigation stays inside the app.
  document.addEventListener('click', (e) => {
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    const a = e.target.closest?.('a[href]');
    if (!a || a.target || a.hasAttribute('download') || a.origin !== location.origin) return;
    if (a.pathname.startsWith('/api/')) return;
    e.preventDefault();
    navigate(a.pathname + a.search);
  });
}
