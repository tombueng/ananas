// Actions of the task manager: every one asks first and goes through the
// root helper (audited, fixed argument lists). The portal repeats the
// protection rules of internal/priv/prozesse.go so protected things do not
// even get a button; the helper enforces them regardless.
import { api } from '../../lib/api.js';
import { confirm } from '../../lib/confirm.svelte.js';
import { toast } from '../../lib/state.svelte.js';
import { oeffne } from '../../desktop/desktop.svelte.js';
import { daten } from './store.svelte.js';
import { tp } from './texte.js';

const GESCHUETZT = new Set(['systemd', 'init', 'systemd-journal', 'systemd-udevd', 'systemd-logind', 'dbus-daemon', 'dbus-broker', 'nasportal', 'kthreadd']);
const KRITISCH = new Set(['ssh.service', 'sshd.service', 'nasportal.service', 'libvirtd.service', 'virtqemud.service', 'docker.service', 'containerd.service', 'NetworkManager.service', 'networking.service', 'nginx.service', 'smbd.service']);

export const beendbar = (r) => !r.kernel && r.pid > 1 && !GESCHUETZT.has(r.comm);
export const einheitGesperrt = (u) =>
  /^(systemd-|user@|user-runtime-dir@|getty@|serial-getty@)/.test(u) || ['nasportal-helper.service', 'dbus.service', 'dbus-broker.service', 'polkit.service'].includes(u);
export const einheitKritisch = (u) => KRITISCH.has(u) || u.startsWith('wg-quick@');
export const einheitVerwaltbar = (u) => !!u && u.endsWith('.service') && !einheitGesperrt(u);

const nachher = () => setTimeout(() => daten.jetzt(), 900);
const fehler = (e) => toast(e.message, 'error', 8000);

export async function beenden(r, signal) {
  const k = signal === 'kill' ? 'a.kill' : 'a.beenden';
  const ok = await confirm({ title: tp(k + '.titel', { n: r.name, p: r.pid }), detail: tp(k + '.text'), confirmLabel: tp(k), danger: true });
  if (!ok) return;
  try {
    await api(`/api/processes/${r.pid}/signal`, { method: 'POST', body: { name: r.comm, signal } });
    toast(tp(signal === 'kill' ? 'a.getoetet' : 'a.beendet', { n: r.name }));
    nachher();
  } catch (e) {
    fehler(e);
  }
}

// restart or stop a systemd service; critical ones need the unit name typed
export async function einheit(unit, anzeige, aktion) {
  const kritisch = einheitKritisch(unit);
  const k = 'a.einheit.' + aktion;
  const ok = await confirm({
    title: tp(k + '.titel', { n: anzeige }),
    detail: tp(k + '.text') + (kritisch ? ' ' + tp('a.kritisch', { u: unit }) : ''),
    confirmLabel: tp(k),
    danger: aktion === 'stop' || kritisch,
    typeName: kritisch ? unit : '',
  });
  if (!ok) return;
  try {
    await api('/api/processes/unit', { method: 'POST', body: { unit, action: aktion, extra: kritisch } });
    toast(tp(aktion === 'stop' ? 'a.einheit.gestoppt' : 'a.einheit.neu', { n: anzeige }));
    nachher();
  } catch (e) {
    fehler(e);
  }
}

// restart Docker containers (existing container endpoint, audited by the helper)
export async function containerNeu(ids, anzeige) {
  const ok = await confirm({ title: tp('a.container.titel', { n: anzeige }), detail: tp('a.container.text'), confirmLabel: tp('a.container'), danger: true });
  if (!ok) return;
  try {
    for (const id of ids) await api(`/api/containers/${encodeURIComponent(id)}/restart`, { method: 'POST' });
    toast(tp('a.container.neu', { n: anzeige }));
    nachher();
  } catch (e) {
    fehler(e);
  }
}

export async function prioritaet(r, nice) {
  try {
    await api(`/api/processes/${r.pid}/nice`, { method: 'POST', body: { name: r.comm, nice } });
    toast(tp('a.nice.ok', { n: r.name, v: nice }));
    nachher();
    return true;
  } catch (e) {
    fehler(e);
    return false;
  }
}

// VM actions live on the virtual machines page
export function zurVmSeite() {
  oeffne('vms');
}
export function zuDenContainern() {
  oeffne('containers');
}
