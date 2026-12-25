import { t, locale } from './i18n.svelte.js';

const nf = (opts) => new Intl.NumberFormat(locale(), opts);

export function num(v, digits = 0) {
  if (v == null || Number.isNaN(v)) return '–';
  return nf({ maximumFractionDigits: digits, minimumFractionDigits: digits }).format(v);
}

// Storage sizes in decimal units (what drive vendors print on the label).
export function bytes(v, digits = 1) {
  if (v == null) return '–';
  const u = ['B', 'kB', 'MB', 'GB', 'TB', 'PB'];
  let i = 0;
  while (Math.abs(v) >= 1000 && i < u.length - 1) {
    v /= 1000;
    i++;
  }
  return `${num(v, i === 0 ? 0 : v >= 100 ? 0 : digits)} ${u[i]}`;
}

// Memory in binary units (how the kernel counts RAM).
export function ibytes(v, digits = 1) {
  if (v == null) return '–';
  const u = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
  let i = 0;
  while (Math.abs(v) >= 1024 && i < u.length - 1) {
    v /= 1024;
    i++;
  }
  return `${num(v, i === 0 ? 0 : v >= 100 ? 0 : digits)} ${u[i]}`;
}

export function rate(v) {
  if (v == null) return '–';
  return bytes(v, v < 10e6 ? 1 : 0) + '/s';
}

// Line speeds in bits per second (what the provider and the router print).
export function bitrate(v) {
  if (v == null) return '–';
  if (v >= 1e6) return `${num(v / 1e6, v >= 1e8 ? 0 : 1)} Mbit/s`;
  return `${num(v / 1e3, 0)} kbit/s`;
}

export function pct(v, digits = 0) {
  if (v == null || Number.isNaN(v)) return '–';
  return `${num(v, digits)} %`;
}

export function temp(v) {
  if (v == null) return '–';
  return `${num(v, 0)} °C`;
}

export function duration(sec) {
  if (sec == null) return '–';
  const d = Math.floor(sec / 86400);
  const h = Math.floor((sec % 86400) / 3600);
  const m = Math.floor((sec % 3600) / 60);
  if (d > 0) return `${t('unit.d', { n: d })} ${t('unit.h', { n: h })}`;
  if (h > 0) return `${t('unit.h', { n: h })} ${t('unit.min', { n: m })}`;
  return t('unit.min', { n: m });
}

export function relTime(unix) {
  if (!unix) return '–';
  const diff = unix - Date.now() / 1000;
  const abs = Math.abs(diff);
  if (abs < 45) return t('time.now');
  const rtf = new Intl.RelativeTimeFormat(locale(), { numeric: 'auto' });
  if (abs < 3600) return rtf.format(Math.round(diff / 60), 'minute');
  if (abs < 86400) return rtf.format(Math.round(diff / 3600), 'hour');
  return rtf.format(Math.round(diff / 86400), 'day');
}

export function dateTime(unix) {
  if (!unix) return '–';
  return new Intl.DateTimeFormat(locale(), { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(unix * 1000));
}

// Replace the {host} placeholder with the host the browser uses for the portal.
export function expandHost(url) {
  if (!url) return url;
  const h = location.hostname.includes(':') ? `[${location.hostname}]` : location.hostname;
  return url.replaceAll('{host}', h);
}

export function usageLevel(p) {
  if (p >= 95) return 'danger';
  if (p >= 85) return 'warn';
  return 'ok';
}

// Time of day, e.g. 09:40
export function uhrzeit(unix) {
  if (!unix) return '–';
  return new Intl.DateTimeFormat(locale(), { hour: '2-digit', minute: '2-digit' }).format(new Date(unix * 1000));
}

// "Trust this device for 1 year" – the trust period in years when it is
// a whole number of years, else in days (auth.trust_device_days).
export function vertrauenText(days) {
  return days % 365 === 0 ? t('geraet.vertrauen.jahre', { n: days / 365 }) : t('geraet.vertrauen.tage', { n: days });
}
