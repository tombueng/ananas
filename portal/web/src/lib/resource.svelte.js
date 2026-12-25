// Loads an API endpoint into reactive state and optionally re-polls it.
// Must be called during component initialisation (uses $effect).
import { api, poll } from './api.js';

export function resource(path, { interval = 0 } = {}) {
  const r = $state({ data: null, error: null, loading: true });
  let inflight = null;
  async function load(p = path) {
    if (inflight) return inflight;
    inflight = (async () => {
      try {
        r.data = await api(typeof p === 'string' ? p : path);
        r.error = null;
      } catch (e) {
        r.error = e;
      } finally {
        r.loading = false;
        inflight = null;
      }
    })();
    return inflight;
  }
  r.reload = load;
  load();
  if (interval) {
    $effect(() => poll(() => load(), interval));
  }
  return r;
}
