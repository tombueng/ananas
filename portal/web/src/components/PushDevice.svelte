<script>
  // "Notifications on this device": subscribes this browser to web push
  // (service worker /sw.js, VAPID key from GET /api/push/key) and lists the
  // devices of the signed-in administrator. Loaded on demand (own chunk).
  import { untrack } from 'svelte';
  import Toggle from './Toggle.svelte';
  import Icon from './Icon.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { api } from '../lib/api.js';
  import { toast } from '../lib/state.svelte.js';
  import { relTime } from '../lib/format.js';
  import { tp } from '../lib/texte-push.js';

  const key = resource('/api/push/key');
  let mine = $state([]);

  let reg = $state(null);
  let sub = $state(null);
  let thisId = $state('');
  let permission = $state(typeof Notification === 'undefined' ? 'unsupported' : Notification.permission);
  let level = $state('warn');
  let busy = $state(false);
  let testing = $state(false);

  const supported = typeof window !== 'undefined' && 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window;
  const secure = typeof window !== 'undefined' && window.isSecureContext;
  const on = $derived(!!sub);

  async function idOf(endpoint) {
    const d = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(endpoint));
    return [...new Uint8Array(d)].slice(0, 8).map((b) => b.toString(16).padStart(2, '0')).join('');
  }
  const b64ToBytes = (s) => {
    const p = s.replace(/-/g, '+').replace(/_/g, '/') + '='.repeat((4 - (s.length % 4)) % 4);
    return Uint8Array.from(atob(p), (c) => c.charCodeAt(0));
  };

  async function loadDevices() {
    try {
      mine = (await api('/api/push/subscriptions')).devices || [];
    } catch {
      mine = [];
    }
  }

  async function refresh() {
    if (!supported || !secure) return;
    reg = (await navigator.serviceWorker.getRegistration('/')) || null;
    sub = reg ? await reg.pushManager.getSubscription() : null;
    thisId = sub ? await idOf(sub.endpoint) : '';
    permission = Notification.permission;
    const d = $state.snapshot(mine).find((x) => x.id === thisId);
    if (d) level = d.min_severity;
  }

  $effect(() => {
    if (key.data?.enabled && key.data.admin !== false) {
      untrack(async () => {
        await loadDevices();
        await refresh();
      });
    }
  });

  async function post(s, minLevel) {
    const j = s.toJSON();
    await api('/api/push/subscribe', { method: 'POST', body: { endpoint: j.endpoint, keys: j.keys, min_severity: minLevel } });
  }

  async function switchOn() {
    busy = true;
    try {
      if (!reg) throw new Error(tp('tp.noworker'));
      const perm = await Notification.requestPermission();
      permission = perm;
      if (perm !== 'granted') throw new Error(tp('tp.denied'));
      const s = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: b64ToBytes(key.data.public_key) });
      try {
        await post(s, level);
      } catch (e) {
        await s.unsubscribe().catch(() => {});
        throw e;
      }
      toast(tp('tp.on'));
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      busy = false;
      await refresh();
      loadDevices();
    }
  }

  async function switchOff() {
    busy = true;
    try {
      const s = sub;
      if (s) {
        await api('/api/push/subscribe', { method: 'DELETE', body: { endpoint: s.endpoint } }).catch(() => {});
        await s.unsubscribe().catch(() => {});
      }
      toast(tp('tp.off'));
    } finally {
      busy = false;
      await refresh();
      loadDevices();
    }
  }

  const toggle = (v) => (v ? switchOn() : switchOff());

  async function changeLevel() {
    if (!sub) return;
    try {
      await post(sub, level);
      toast(tp('tp.saved'));
      loadDevices();
    } catch (e) {
      toast(e.message, 'error', 8000);
    }
  }

  async function test() {
    testing = true;
    try {
      const d = await api('/api/push/test', { method: 'POST', body: { id: thisId } });
      const r = d.results?.[0];
      if (r?.ok) toast(tp('tp.test.ok'));
      else if (r?.removed) toast(tp('tp.test.gone'), 'error', 8000);
      else toast(tp('tp.test.fail', { e: r?.error || '?' }), 'error', 8000);
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      testing = false;
      loadDevices();
    }
  }

  async function remove(d) {
    try {
      await api(`/api/push/subscriptions/${encodeURIComponent(d.id)}`, { method: 'DELETE' });
      if (d.id === thisId && sub) await sub.unsubscribe().catch(() => {});
      toast(tp('tp.removed'));
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      await refresh();
      loadDevices();
    }
  }

  const state_ = $derived(!supported ? 'unsupported' : !secure ? 'insecure' : !reg ? 'noworker' : permission === 'denied' ? 'denied' : 'ok');
</script>

{#if key.data?.enabled && key.data.admin !== false}
  <section class="abschnitt" aria-labelledby="push-t" data-testid="push-device">
    <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="push-t">{tp('tp.title')}</h2></div>
    <div class="gruppe push">
      <div class="kopf">
        <span class="app-symbol gehaeuse"><Icon name="bell" size={20} /></span>
        <p class="leise small">{tp('tp.intro')}</p>
      </div>
      {#if state_ !== 'ok'}
        <div class="hinweis warn"><span class="led warn" aria-hidden="true"></span><div class="text">{tp('tp.' + state_)}</div><span></span></div>
      {/if}
      <Toggle checked={on} label={tp('tp.toggle')} hint={tp('tp.toggle.hint')} disabled={busy || state_ === 'unsupported' || state_ === 'insecure' || (state_ !== 'ok' && !on)} onchange={toggle} />
      {#if on}
        <div class="field">
          <label for="push-lv">{tp('tp.level')}</label>
          <select id="push-lv" class="input" bind:value={level} onchange={changeLevel}>
            <option value="info">{tp('tp.level.info')}</option>
            <option value="warn">{tp('tp.level.warn')}</option>
            <option value="critical">{tp('tp.level.critical')}</option>
          </select>
        </div>
        <div class="knoepfe"><button class="btn" type="button" disabled={testing} onclick={test}>{testing ? tp('tp.testing') : tp('tp.test')}</button></div>
      {/if}
      <h3 class="klein">{tp('tp.devices')}</h3>
      {#if !mine.length}
        <p class="leise small">{tp('tp.devices.none')}</p>
      {:else}
        <ul class="liste">
          {#each mine as d (d.id)}
            <li data-testid="push-gerat-{d.id}">
              <span>
                <b>{d.label || d.service}</b>{#if d.id === thisId} <span class="etikett">{tp('tp.this')}</span>{/if}
                <span class="leise small block">
                  {d.service} · {tp('tp.level.' + d.min_severity)} ·
                  {d.last_ok ? tp('tp.lastok', { t: relTime(d.last_ok) }) : tp('tp.never')}{#if d.last_error} · {tp('tp.lasterr', { e: d.last_error })}{/if}
                </span>
              </span>
              <button class="btn small ghost danger" type="button" onclick={() => remove(d)}>{tp('tp.remove')}</button>
            </li>
          {/each}
        </ul>
      {/if}
      <p class="leise small">{tp('tp.hook')}</p>
    </div>
  </section>
{:else if key.error}
  <p class="leise small">{tp('tp.err')}</p>
{/if}

<style>
  .push {
    display: grid;
    gap: var(--a-4);
    padding: var(--a-5) var(--a-6) var(--a-6);
  }
  .kopf {
    display: grid;
    grid-template-columns: auto 1fr;
    gap: 14px;
    align-items: center;
  }
  .kopf p,
  .push p {
    margin: 0;
  }
  .klein {
    font-size: 1rem;
    margin: var(--a-2) 0 0;
  }
  .knoepfe {
    display: flex;
    gap: var(--a-2);
  }
  .liste {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--a-3);
  }
  .liste li {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: var(--a-3);
  }
  .block {
    display: block;
  }
</style>
