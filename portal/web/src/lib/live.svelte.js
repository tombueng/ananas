// Live data from /api/system (history) and the SSE stream /api/events.
import { api } from './api.js';

const HISTORY = 180;

class Live {
  connected = $state(false);
  system = $state.raw(null);
  sample = $state.raw(null);
  hardware = $state.raw(null);
  history = $state.raw({ t: [], cpu: [], mem: [], rx: [], tx: [] });
}

export const live = new Live();

let es = null;
let onLogout = () => {};

export function setLogoutHandler(fn) {
  onLogout = fn;
}

function sumNet(net) {
  let rx = 0;
  let tx = 0;
  for (const v of Object.values(net || {})) {
    rx += v.rx;
    tx += v.tx;
  }
  return [rx, tx];
}

function push(s) {
  const h = live.history;
  if (h.t.length && h.t[h.t.length - 1] >= s.t) return;
  const [rx, tx] = sumNet(s.net);
  const cut = h.t.length >= HISTORY ? 1 : 0;
  live.history = {
    t: [...h.t.slice(cut), s.t],
    cpu: [...h.cpu.slice(cut), s.cpu],
    mem: [...h.mem.slice(cut), s.mem_used],
    rx: [...h.rx.slice(cut), rx],
    tx: [...h.tx.slice(cut), tx],
  };
}

export async function loadSystem() {
  const d = await api('/api/system');
  live.system = d;
  if (d.history?.t?.length) live.history = d.history;
  return d;
}

export function connect() {
  disconnect();
  es = new EventSource('/api/events');
  es.onopen = () => {
    live.connected = true;
  };
  es.onerror = () => {
    live.connected = false;
    // EventSource retries by itself; a closed stream (e.g. 401) needs a check
    if (es && es.readyState === EventSource.CLOSED) {
      setTimeout(async () => {
        try {
          await api('/api/session');
          connect();
        } catch (e) {
          // 401: signed out or session ended; otherwise the server is just away
          if (e.status === 401) onLogout(e);
          else connect();
        }
      }, 3000);
    }
  };
  es.addEventListener('sample', (e) => {
    const s = JSON.parse(e.data);
    live.sample = s;
    push(s);
  });
  es.addEventListener('hardware', (e) => {
    live.hardware = JSON.parse(e.data);
  });
  es.addEventListener('logout', () => {
    // the session is gone (expired or ended elsewhere); the reason is not known here
    disconnect();
    onLogout({});
  });
}

export function disconnect() {
  if (es) {
    es.close();
    es = null;
  }
  live.connected = false;
}
