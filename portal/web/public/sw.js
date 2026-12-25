// Service worker of the portal. Deliberately tiny and safe:
//  - caches ONLY the static, content-hashed files below /assets/ and the
//    icons (cache-first) plus /offline.html (shown when a page load fails);
//  - never touches /api/ or any other request: no API answer and no session
//    data is ever stored, so signing out has nothing secret to clear;
//  - no skipWaiting/clients.claim: a new version takes over at the next
//    start (all windows closed), the running page is never reloaded;
//  - web push (opt-in, [push] enabled): shows a notification with a title and
//    a level only; the message holds nothing else. A click opens /quick.
const CACHE = 'ananas-static-v1';
const OFFLINE = '/offline.html';
const MAX_ENTRIES = 80; // old hashed files of earlier releases fall out first

self.addEventListener('install', (e) => {
  e.waitUntil(caches.open(CACHE).then((c) => c.add(new Request(OFFLINE, { cache: 'reload' }))));
});

self.addEventListener('activate', (e) => {
  e.waitUntil(caches.keys().then((ks) => Promise.all(ks.filter((k) => k !== CACHE).map((k) => caches.delete(k)))));
});

const cacheable = (url) => url.origin === self.location.origin && (url.pathname.startsWith('/assets/') || url.pathname.startsWith('/icons/'));

async function cacheFirst(req) {
  const c = await caches.open(CACHE);
  const hit = await c.match(req);
  if (hit) return hit;
  const res = await fetch(req);
  if (res.ok && res.type === 'basic') {
    await c.put(req, res.clone());
    const keys = await c.keys();
    for (const k of keys.slice(0, Math.max(0, keys.length - MAX_ENTRIES))) {
      if (new URL(k.url).pathname !== OFFLINE) await c.delete(k);
    }
  }
  return res;
}

self.addEventListener('fetch', (e) => {
  const req = e.request;
  if (req.method !== 'GET') return;
  const url = new URL(req.url);
  if (cacheable(url)) {
    e.respondWith(cacheFirst(req));
  } else if (req.mode === 'navigate' && url.origin === self.location.origin) {
    e.respondWith(fetch(req).catch(() => caches.match(OFFLINE).then((r) => r || Response.error())));
  }
});

// ---- web push -------------------------------------------------------------
// Payload (JSON, encrypted for this device): {v, t: title, l: level, c: check, x: test, n: time}.
const LEVELS = {
  en: { critical: 'Critical', warn: 'Warning', ok: 'All clear', info: 'Information' },
  de: { critical: 'Kritisch', warn: 'Warnung', ok: 'Entwarnung', info: 'Information' },
};

self.addEventListener('push', (e) => {
  let d = {};
  try {
    d = e.data ? e.data.json() : {};
  } catch {
    d = {};
  }
  const lang = (self.navigator && self.navigator.language ? self.navigator.language : 'en').toLowerCase().startsWith('de') ? 'de' : 'en';
  const level = LEVELS[lang][d.l] ? d.l : 'info';
  // a push must always show something (userVisibleOnly), even for a broken payload
  const title = typeof d.t === 'string' && d.t ? d.t.slice(0, 200) : 'NAS';
  e.waitUntil(
    self.registration.showNotification(title, {
      body: LEVELS[lang][level],
      tag: typeof d.c === 'string' && d.c ? d.c : 'nas',
      renotify: true,
      requireInteraction: level === 'critical',
      icon: '/icons/icon-192.png',
      badge: '/icons/icon-192.png',
      data: { url: '/quick' },
    }),
  );
});

self.addEventListener('notificationclick', (e) => {
  e.notification.close();
  const target = new URL('/quick', self.location.origin).href;
  e.waitUntil(
    self.clients.matchAll({ type: 'window', includeUncontrolled: true }).then((list) => {
      for (const c of list) {
        if (new URL(c.url).origin === self.location.origin && 'focus' in c) {
          return c.focus().then((f) => (f && 'navigate' in f ? f.navigate(target) : f));
        }
      }
      return self.clients.openWindow(target);
    }),
  );
});
