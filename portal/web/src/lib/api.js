// JSON API client: adds the CSRF token, marks user activity and turns HTTP
// errors into Error objects with .status and .code.
import { app, recentlyActive } from './state.svelte.js';

export class ApiError extends Error {
  constructor(message, status, code, body) {
    super(message);
    this.status = status;
    this.code = code;
    this.body = body;
    this.network = status === 0;
  }
}

let onUnauthorized = () => {};
export function setUnauthorizedHandler(fn) {
  onUnauthorized = fn;
}

export async function api(path, { method = 'GET', body, signal } = {}) {
  const headers = { Accept: 'application/json' };
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  if (method !== 'GET' && app.session?.csrf) headers['X-CSRF-Token'] = app.session.csrf;
  if (recentlyActive()) headers['X-User-Activity'] = '1';
  let resp;
  try {
    resp = await fetch(path, {
      method,
      headers,
      body: body !== undefined ? JSON.stringify(body) : undefined,
      credentials: 'same-origin',
      signal,
    });
  } catch (e) {
    if (e.name === 'AbortError') throw e;
    throw new ApiError(e.message || 'network error', 0, 'network');
  }
  let data = null;
  const text = await resp.text();
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = { error: text.slice(0, 200) };
    }
  }
  if (!resp.ok) {
    const err = new ApiError(data?.error || resp.statusText, resp.status, data?.code || '', data);
    if (resp.status === 401 && path !== '/api/login' && path !== '/api/session') onUnauthorized(err);
    throw err;
  }
  return data;
}

// Polls fn every ms while the tab is visible; returns a stop function.
export function poll(fn, ms) {
  let timer = null;
  let stopped = false;
  const tick = async () => {
    if (stopped) return;
    if (document.visibilityState === 'visible') {
      try {
        await fn();
      } catch {}
    }
    if (!stopped) timer = setTimeout(tick, ms);
  };
  const onVis = () => {
    if (document.visibilityState === 'visible' && !stopped) {
      clearTimeout(timer);
      tick();
    }
  };
  document.addEventListener('visibilitychange', onVis);
  timer = setTimeout(tick, ms);
  return () => {
    stopped = true;
    clearTimeout(timer);
    document.removeEventListener('visibilitychange', onVis);
  };
}
