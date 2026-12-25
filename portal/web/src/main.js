import './styles/tokens.css';
import './styles/base.css';
import { mount } from 'svelte';
import App from './App.svelte';

// After an update the open page still points to chunk files of the old build (they are gone: 404).
// Reload once so the new index.html and its chunks are used; a guard prevents a reload loop.
addEventListener('vite:preloadError', (e) => {
  const last = Number(sessionStorage.getItem('ananas.reloaded') || 0);
  if (Date.now() - last > 30000) {
    sessionStorage.setItem('ananas.reloaded', String(Date.now()));
    e.preventDefault();
    location.reload();
  }
});

mount(App, { target: document.getElementById('app') });

// Installable app: the service worker caches only static files (see
// public/sw.js). Browsers allow it on HTTPS and localhost only.
if (import.meta.env.PROD && 'serviceWorker' in navigator && (location.protocol === 'https:' || location.hostname === 'localhost')) {
  addEventListener('load', () => navigator.serviceWorker.register('/sw.js').catch(() => {}));
}
