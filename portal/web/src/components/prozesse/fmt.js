// Number and text formats of the task manager.
import { num, bytes, ibytes, rate } from '../../lib/format.js';
import { locale } from '../../lib/i18n.svelte.js';
import { tp } from './texte.js';

// CPU values arrive in 1/100 percent of the whole machine
export function cpuText(c, stellen = 1) {
  if (c == null) return '–';
  if (c < 5) return c === 0 ? '0 %' : '< 0,1 %'.replace(',', locale().startsWith('de') ? ',' : '.');
  return num(c / 100, stellen) + ' %';
}
export const pctText = (v, s = 0) => num(v, s) + ' %';
export const ramText = (b) => (b ? ibytes(b) : '–');
export const ioText = (b) => (b > 0 ? rate(b) : '0 B/s');
export const mhzText = (m) => (m >= 1000 ? num(m / 1000, 2) + ' GHz' : num(m, 0) + ' MHz');
export const kibText = (kib) => ibytes(kib * 1024);

export function laufzeit(sek) {
  if (sek == null || sek < 0) return '–';
  const d = Math.floor(sek / 86400);
  const h = Math.floor((sek % 86400) / 3600);
  const m = Math.floor((sek % 3600) / 60);
  const s = Math.floor(sek % 60);
  if (d > 0) return tp('t.dh', { d, h });
  if (h > 0) return tp('t.hm', { h, m });
  if (m > 0) return tp('t.ms', { m, s });
  return tp('t.s', { s });
}

export const datumZeit = (u) =>
  new Date(u * 1000).toLocaleString(locale(), { day: '2-digit', month: '2-digit', year: 'numeric', hour: '2-digit', minute: '2-digit' });
export const kurzDatum = (u) => {
  const d = new Date(u * 1000);
  const heute = new Date();
  return d.toDateString() === heute.toDateString()
    ? d.toLocaleTimeString(locale(), { hour: '2-digit', minute: '2-digit' })
    : d.toLocaleDateString(locale(), { day: '2-digit', month: '2-digit' }) + ' ' + d.toLocaleTimeString(locale(), { hour: '2-digit', minute: '2-digit' });
};

export const zustandName = (z) => tp('z.' + z) === 'z.' + z ? z : tp('z.' + z);

// tidy sensor names: "coretemp Package id 0" → "Package id 0"
export function sensorName(n) {
  return n.replace(/'+$/, '').replace(/^(coretemp|k10temp|nvme|amdgpu|drivetemp|acpitz|cpu_thermal|soc_thermal) /i, (m, a) => (/^(nvme|drivetemp|amdgpu)$/i.test(a) ? a + ' ' : ''));
}

export { num, bytes, ibytes, rate };

// memory sizes without a needless ",0": 2,5 GiB, 10 GiB
export const ibKurz = (v) => ibytes(v, 1).replace(/[.,]0(?= )/, '');
