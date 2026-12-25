// Turns API data into a prioritised list of notices with a direct link to
// the page where the problem can be looked at or fixed.
import { t } from './i18n.svelte.js';
import { temp, relTime } from './format.js';

const rank = { danger: 0, warn: 1, info: 2 };

export function computeAlerts({ hardware, storage, updates, containers, vms, services, apps, snapshots }) {
  const a = [];
  const add = (level, title, detail, href) => a.push({ level, title, detail, href });

  if (hardware && !hardware.none) {
    if (!hardware.available) add('warn', t('alert.hw.missing'), t('alert.hw.missing.d'), '/hardware');
    else if (hardware.stale) add('warn', t('alert.hw.stale'), t('alert.hw.stale.d', { s: Math.round(hardware.age) }), '/hardware');
    if (hardware.boot_fallback) add('danger', t('alert.boot.fallback'), t('alert.boot.fallback.d'), '/hardware');
    const st = hardware.state;
    if (st) {
      if (st.cpu_temp >= 75) add(st.cpu_temp >= 85 ? 'danger' : 'warn', t('alert.cpu.hot', { t: temp(st.cpu_temp) }), t('alert.cpu.hot.d'), '/hardware');
      for (const [port, v] of Object.entries(st.disk_temps || {})) {
        if (v >= 50) add(v >= 55 ? 'danger' : 'warn', t('alert.disk.hot', { d: st.disks?.[port] || port, t: temp(v) }), t('alert.disk.hot.d'), '/hardware');
      }
      for (const [bay, s] of Object.entries(st.bays || {})) {
        if (s === 'orange') add('danger', t('alert.bay.orange', { b: bay }), t('alert.bay.orange.d'), '/storage');
      }
    }
  }

  if (storage) {
    for (const d of storage.disks || []) {
      const s = d.smart;
      if (!s) continue;
      if (s.passed === false) add('danger', t('alert.smart.failed', { d: d.name }), t('alert.smart.failed.d'), '/storage');
      const bad = (s.reallocated || 0) + (s.pending || 0) + (s.uncorrectable || 0);
      if (bad > 0) add('warn', t('alert.smart.sectors', { d: d.name, n: bad }), t('alert.smart.sectors.d'), '/storage');
      if (s.wear_used_percent >= 80) add('warn', t('alert.smart.wear', { d: d.name, n: s.wear_used_percent }), t('alert.smart.wear.d'), '/storage');
    }
    for (const f of storage.filesystems || []) {
      if (!f.size) continue;
      const p = Math.round((100 * f.used) / f.size);
      if (p >= 85) add(p >= 95 ? 'danger' : 'warn', t('alert.fs.full', { m: f.mount, n: p }), t('alert.fs.full.d'), '/storage');
    }
  }

  if (snapshots) {
    if (!snapshots.available && /does not exist|no permission/.test(snapshots.error || '')) {
      add('warn', t('alert.snap.missing'), t('alert.snap.missing.d', { e: snapshots.error }), '/snapshots');
    }
    for (const g of snapshots.groups || []) {
      if (g.stale) add('warn', t('alert.snap.stale', { g: g.name }), t('alert.snap.stale.d', { t: relTime(g.newest) }), '/snapshots');
    }
  }

  if (updates) {
    if (updates.reboot_required) add('warn', t('alert.reboot'), t('alert.reboot.d', { p: (updates.reboot_packages || []).join(', ') || '–' }), '/');
    if (updates.unattended?.result === 'error') add('warn', t('alert.unattended.error'), t('alert.unattended.error.d'), '/');
    if (updates.security > 0) add('info', t('alert.updates.security', { n: updates.security }), t('alert.updates.security.d'), '/');
  }

  if (containers) {
    if (!containers.available) add('warn', t('alert.docker.down'), containers.error || '', '/containers');
    for (const c of containers.containers || []) {
      if (c.health === 'unhealthy') add('warn', t('alert.container.unhealthy', { c: c.name }), t('alert.container.unhealthy.d'), '/containers?q=' + encodeURIComponent(c.name));
    }
  }
  if (vms && !vms.available) add('info', t('alert.libvirt.down'), vms.error || '', '/vms');

  if (services?.services) {
    for (const s of services.services) {
      if (s.active === 'failed') add('warn', t('alert.service.failed', { u: s.unit }), t('alert.service.failed.d', { u: s.unit }), '/');
    }
  }

  if (apps?.apps) {
    for (const ap of apps.apps) {
      if (ap.health?.state === 'down') add('info', t('alert.app.down', { a: ap.name }), ap.health.error || '', '/apps');
    }
  }

  return a.sort((x, y) => rank[x.level] - rank[y.level]);
}
