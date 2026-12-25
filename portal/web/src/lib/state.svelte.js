// Global application state (Svelte 5 runes in a module).
import { t } from './i18n.svelte.js';

export const app = $state({
  meta: null, // /api/meta
  session: null, // {user, csrf, expires}
  sessionMessage: '', // shown on the login page
  helpOpen: false,
  paletteOpen: false,
  navOpen: false,
  einschalten: false, // power-up sequence of the overview is playing
});

// ---------- toasts ----------
export const toasts = $state([]);
let toastId = 0;

export function toast(msg, kind = 'ok', ms = 4500) {
  const id = ++toastId;
  toasts.push({ id, msg, kind });
  setTimeout(() => dismiss(id), ms);
}

export function dismiss(id) {
  const i = toasts.findIndex((x) => x.id === id);
  if (i >= 0) toasts.splice(i, 1);
}

// ---------- user activity (extends the idle timeout) ----------
let lastActivity = Date.now();
export function markActivity() {
  lastActivity = Date.now();
}
export function recentlyActive() {
  return Date.now() - lastActivity < 60_000;
}

export function errorText(err, what) {
  if (!err) return '';
  if (err.network) return t('err.network');
  if (err.code === 'csrf') return t('err.csrf');
  // the root helper does every change to the system; say what to check
  if (/helper not reachable|helper\.sock/i.test(err.message || '')) return t('err.helfer');
  if (err.code === 'totp_setup_required') return t('err.totpSetup');
  if (what) return `${t('err.load', { what })} ${err.message}`;
  return err.message;
}
