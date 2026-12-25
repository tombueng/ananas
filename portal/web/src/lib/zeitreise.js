// Helpers of the time travel page: wording of a point in time, the summary of a change and the bars.
import { locale } from './i18n.svelte.js';
import { bytes, num } from './format.js';
import { tz } from './texte-zeitreise.js';

const startOfDay = (d) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();

// "Today 23:00", "Yesterday 03:01", "Mon, 30 Nov, 05:01"
export function whenText(unix) {
  if (!unix) return '–';
  const d = new Date(unix * 1000);
  const now = new Date();
  const days = Math.round((startOfDay(d) - startOfDay(now)) / 86400000);
  const time = new Intl.DateTimeFormat(locale(), { timeStyle: 'short' }).format(d);
  if (days === 0) return `${tz('tz.when.today')} ${time}`;
  if (days === -1) return `${tz('tz.when.yesterday')} ${time}`;
  const opts = { weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' };
  if (d.getFullYear() !== now.getFullYear()) opts.year = 'numeric';
  return new Intl.DateTimeFormat(locale(), opts).format(d);
}

export const exactTime = (unix) => (unix ? new Intl.DateTimeFormat(locale(), { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(unix * 1000)) : '–');

// Parts of a summary for chips and sentences. Never colour alone: every part has words.
export function parts(c, sum) {
  const out = [];
  const min = sum?.partial ? tz('tz.c.partial') + ' ' : '';
  if (c.created) out.push({ kind: 'created', icon: 'plus', n: c.created, text: min + tz('tz.c.created', { n: num(c.created) }) });
  if (c.modified) out.push({ kind: 'modified', icon: 'refresh', n: c.modified, text: min + tz('tz.c.modified', { n: num(c.modified) }) });
  if (c.deleted) {
    const s = sum?.bytes?.removed;
    out.push({
      kind: 'deleted',
      icon: 'trash',
      n: c.deleted,
      text: min + (s ? tz('tz.c.deleted.size', { n: num(c.deleted), s: bytes(s) }) : tz('tz.c.deleted', { n: num(c.deleted) })),
    });
  }
  if (c.renamed) out.push({ kind: 'renamed', icon: 'external', n: c.renamed, text: min + tz('tz.c.renamed', { n: num(c.renamed) }) });
  return out;
}

// The same as one sentence (screen readers, the "in plain words" line).
export const sentence = (c, sum) => parts(c, sum).map((p) => p.text).join(', ');

// Widths (percent) of the three bar segments; the whole bar grows with the logarithm of the amount.
export function barOf(c, maxTotal) {
  const total = (c.created || 0) + (c.modified || 0) + (c.deleted || 0);
  if (!total || !maxTotal) return null;
  const whole = Math.max(8, (Math.log10(1 + total) / Math.log10(1 + maxTotal)) * 100);
  const w = (n) => (n / total) * whole;
  return { created: w(c.created || 0), modified: w(c.modified || 0), deleted: w(c.deleted || 0) };
}

export const netText = (sum) => {
  const d = sum?.bytes?.delta || 0;
  if (!d) return '';
  return tz('tz.row.size.net', { s: (d > 0 ? '+' : '−') + bytes(Math.abs(d)) });
};

export const flagKnown = (f) => ['mass_delete', 'mass_change', 'big_growth', 'many_renames_same_ext', 'partial'].includes(f);

// Folder and file name of a path, for the list (folder dimmed, name emphasised).
export function splitPath(p) {
  const i = p.lastIndexOf('/');
  return i < 0 ? ['', p] : [p.slice(0, i + 1), p.slice(i + 1)];
}

export const parentOf = (p) => {
  const i = p.lastIndexOf('/');
  return i < 0 ? '' : p.slice(0, i);
};
