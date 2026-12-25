// „Lage“: the shared picture of the NAS. Loads the endpoints the overview and
// the rail need, computes the notices and the status light of every area.
// Started once per session from App.svelte; pages read it instead of
// fetching the same data again.
import { api } from './api.js';
import { live } from './live.svelte.js';
import { computeAlerts } from './alerts.js';
import { jobsState } from './jobs.svelte.js';
import { t } from './i18n.svelte.js';

const QUELLEN = {
  storage: ['/api/storage', 120_000],
  updates: ['/api/updates', 300_000],
  containers: ['/api/containers', 30_000],
  vms: ['/api/vms', 60_000],
  services: ['/api/services', 60_000],
  apps: ['/api/apps', 60_000],
  snapshots: ['/api/snapshots', 120_000],
  meldungen: ['/api/notifications', 60_000],
  shares: ['/api/shares', 120_000],
  sicherung: ['/api/backup', 60_000],
  chronik: ['/api/chronik/backups', 15_000], // outgoing backup jobs
  energie: ['/api/power-schedules', 300_000],
  netz: ['/api/network/settings', 30_000],
  images: ['/api/updates/images', 600_000],
};

class Lage {
  storage = $state.raw(null);
  updates = $state.raw(null);
  containers = $state.raw(null);
  vms = $state.raw(null);
  services = $state.raw(null);
  apps = $state.raw(null);
  snapshots = $state.raw(null);
  meldungen = $state.raw(null);
  shares = $state.raw(null);
  sicherung = $state.raw(null);
  chronik = $state.raw(null);
  energie = $state.raw(null);
  netz = $state.raw(null);
  images = $state.raw(null);
  geladen = $state(0);
  fehler = $state.raw({});
}

export const lage = new Lage();
let timers = [];
let sichtbar = null;

async function laden(name) {
  try {
    lage[name] = await api(QUELLEN[name][0]);
    if (lage.fehler[name]) lage.fehler = { ...lage.fehler, [name]: null };
  } catch (e) {
    lage.fehler = { ...lage.fehler, [name]: e };
  } finally {
    lage.geladen++;
  }
}

export function lageStarten() {
  lageStoppen();
  for (const [name, [, ms]] of Object.entries(QUELLEN)) {
    laden(name);
    timers.push(setInterval(() => document.visibilityState === 'visible' && laden(name), ms));
  }
  // a tab that was hidden shows old data until the next tick: reload when it comes back
  if (!sichtbar) {
    sichtbar = () => document.visibilityState === 'visible' && Promise.all(Object.keys(QUELLEN).map(laden));
    document.addEventListener('visibilitychange', sichtbar);
  }
}
export function lageStoppen() {
  timers.forEach(clearInterval);
  timers = [];
  if (sichtbar) document.removeEventListener('visibilitychange', sichtbar);
  sichtbar = null;
}
export function lageNeu(name) {
  return name ? laden(name) : Promise.all(Object.keys(QUELLEN).map(laden));
}

// Notices for the bell: the nasmelder checks if it runs, otherwise the
// portal's own checks. Each: {level: danger|warn|info, title, detail, action, href}
const zielVon = {
  snapshots: '/snapshots', smart: '/storage', storage: '/storage', fs: '/storage', filesystem: '/storage', btrfs: '/storage', raid: '/storage', scrub: '/storage', quotas: '/storage',
  updates: '/system', ha_update: '/system', systemd: '/system', start: '/system', hardware: '/hardware', power: '/energy', logins: '/logs',
  container: '/containers', containers: '/containers', docker: '/containers', vm: '/vms', vms: '/vms', network: '/network',
  certificates: '/certificates', port_forwards: '/ports', backup: '/backup', kopia: '/backup', app_dump: '/backup', client_backup: '/client-backup',
};
export function meldungen() {
  const m = lage.meldungen;
  let liste;
  if (m?.available && m.checks) {
    liste = m.checks
      .filter((c) => c.level !== 'ok')
      .map((c) => ({ level: c.level === 'critical' ? 'danger' : c.level, title: c.title, detail: c.text, action: c.action, href: zielVon[c.check] || '/notifications', since: c.since }));
  } else {
    liste = hinweise();
  }
  // a failed or missing off-site backup is worth a notice even if no check reports it
  const si = lage.sicherung;
  const jobs = auftraege();
  if (!liste.some((x) => x.href === '/backup')) {
    for (const a of jobs.filter((a) => a.state === 'error')) {
      liste = [...liste, { level: 'warn', title: t('sich.meldung.fehler', { z: a.destination?.name || a.destination?.target || '?' }), detail: t('sich.meldung.fehler.d', { n: a.name }), href: '/backup' }];
    }
    if (jobs.length && !jobs.some((a) => a.last_success)) {
      liste = [...liste, { level: 'warn', title: t('sich.meldung.unfertig'), detail: t('sich.meldung.unfertig.d'), href: '/backup' }];
    } else if (!jobs.length && si && !si.send?.configured) {
      liste = [...liste, { level: 'warn', title: t('sich.meldung'), detail: t('sich.meldung.d'), href: '/backup' }];
    }
  }
  const rang = { danger: 0, warn: 1, info: 2 };
  return liste.sort((a, b) => rang[a.level] - rang[b.level]);
}

// outgoing backup jobs of the history service ([] without it)
export function auftraege() {
  return lage.chronik?.jobs || [];
}

export function hinweise() {
  return computeAlerts({
    hardware: live.hardware,
    storage: lage.storage,
    updates: lage.updates,
    containers: lage.containers,
    vms: lage.vms,
    services: lage.services,
    apps: lage.apps,
    snapshots: lage.snapshots,
  });
}

export function alleGeladen() {
  return lage.geladen >= Object.keys(QUELLEN).length;
}

const stufe = { danger: 'fehler', warn: 'warn', info: 'ok' };
const schlimmer = { fehler: 3, warn: 2, blau: 1, ok: 0, aus: -1 };
function schlimmste(list, start = 'ok') {
  let w = start;
  for (const l of list) if (schlimmer[l] > schlimmer[w]) w = l;
  return w;
}

// Which area a notice belongs to (by its link).
function bereichVon(href = '') {
  if (href.startsWith('/storage')) return 'speicher';
  if (href.startsWith('/snapshots') || href.startsWith('/shares')) return 'dateien';
  if (href.startsWith('/containers') || href.startsWith('/apps') || href.startsWith('/vms')) return 'apps';
  if (/^\/(network|certificates|ports|mail|firewall|gateway|phone-vpn)/.test(href)) return 'netzwerk';
  if (href.startsWith('/backup') || href.startsWith('/client-backup') || href.startsWith('/cloud-sync')) return 'sicherung';
  if (href.startsWith('/users')) return 'zugang';
  return 'system';
}

// Status light per area: { led: 'ok'|'warn'|'fehler'|'blau'|'aus', puls, titel }
export function bereichsLeuchten() {
  const out = {
    uebersicht: { led: 'ok' },
    dateien: { led: 'ok' },
    speicher: { led: 'ok' },
    apps: { led: 'ok' },
    sicherung: { led: 'aus', titel: 'area.sicherung.offen' },
    zugang: { led: 'ok' },
    netzwerk: { led: 'ok' },
    system: { led: 'ok' },
  };
  for (const a of hinweise()) {
    const b = bereichVon(a.href);
    const l = stufe[a.level] || 'ok';
    out[b].led = schlimmste([l], out[b].led);
    out[b].zahl = (out[b].zahl || 0) + (l === 'ok' ? 0 : 1);
  }
  // nasmelder checks (the same checks that send ntfy/mail)
  const pruefBereich = { snapshots: 'dateien', smart: 'speicher', storage: 'speicher', fs: 'speicher', scrub: 'speicher', updates: 'system', backup: 'sicherung', kopia: 'sicherung', app_dump: 'sicherung', client_backup: 'sicherung', certificates: 'netzwerk', port_forwards: 'netzwerk', container: 'apps', containers: 'apps', vm: 'apps', network: 'netzwerk' };
  for (const c of lage.meldungen?.checks || []) {
    const l = c.level === 'critical' ? 'fehler' : c.level === 'warn' ? 'warn' : null;
    if (!l) continue;
    const b = pruefBereich[c.check] || 'system';
    if (schlimmer[l] > schlimmer[out[b].led]) out[b] = { ...out[b], led: l, zahl: (out[b].zahl || 0) + 1 };
  }
  // backup: receiving folders must be fine, the reverse direction must exist
  const si = lage.sicherung;
  const jobs = auftraege();
  if (si || jobs.length) {
    const probleme = (si?.receive || []).filter((r) => !r.present || r.errors?.length || r.snapshots?.stale).length + jobs.filter((a) => a.state === 'error').length;
    if (probleme) out.sicherung = { led: 'warn', zahl: probleme };
    else if (jobs.some((a) => a.state === 'running')) out.sicherung = { led: 'blau', puls: true };
    else if (jobs.length ? !jobs.some((a) => a.last_success) : !si.send?.configured) out.sicherung = { led: 'warn', zahl: 1, titel: jobs.length ? undefined : 'area.sicherung.offen' };
    else out.sicherung = { led: 'ok' };
  }
  const info = live.system?.info;
  if (info && !info.interfaces?.some((i) => i.up && i.addrs?.length)) out.netzwerk.led = 'fehler';
  // a running job lights its area blue (unless something is worse)
  for (const j of jobsState.list || []) {
    if (j.state !== 'running') continue;
    const k = j.kind || '';
    const b = /snap|share|restore|copy|sync/.test(k) ? 'dateien' : /scrub|smart|trim|storage/.test(k) ? 'speicher' : /stack|container|vm/.test(k) ? 'apps' : /user|group/.test(k) ? 'zugang' : 'system';
    if (out[b].led === 'ok') out[b] = { ...out[b], led: 'blau', puls: true };
  }
  out.uebersicht.led = schlimmste(
    Object.entries(out)
      .filter(([k]) => k !== 'uebersicht' && k !== 'sicherung')
      .map(([, v]) => (v.led === 'blau' ? 'ok' : v.led)),
  );
  return out;
}
