<script>
  // Activity view: who changed what and when. A tenant administrator sees the own tenant only; the device
  // administrator sees all tenants (or one, with `tenants` given). Filters: person, kind, time.
  import Icon from './Icon.svelte';
  import Loading from './Loading.svelte';
  import ErrorState from './ErrorState.svelte';
  import { api } from '../lib/api.js';
  import { dateTime } from '../lib/format.js';
  import { errorText } from '../lib/state.svelte.js';
  import { tt } from '../lib/texte-tenants.js';

  // tenants: [{id, name}] for the device administrator (a filter), null inside a tenant
  let { tenants = null, system = false } = $props();
  let f = $state({ tenant: '', user: '', kind: '', from: '', to: '' });
  let data = $state(null);
  let error = $state(null);
  let loading = $state(true);
  let seq = 0;

  async function load() {
    const mine = ++seq;
    const p = new URLSearchParams();
    for (const [k, v] of Object.entries(f)) if (v) p.set(k, v);
    try {
      const d = await api('/api/tenant/activity' + (p.toString() ? '?' + p : ''));
      if (mine !== seq) return;
      data = d;
      error = null;
    } catch (e) {
      if (mine === seq) error = e;
    } finally {
      if (mine === seq) loading = false;
    }
  }
  $effect(() => {
    // reload when a filter changes
    void [f.tenant, f.user, f.kind, f.from, f.to];
    load();
  });

  const when = (iso) => dateTime(Math.floor(new Date(iso).getTime() / 1000));
  const what = (e) => {
    const key = 'ac.a.' + e.action;
    const s = tt(key);
    return s === key ? e.action : s;
  };
</script>

<section class="abschnitt" aria-labelledby="ac-h">
  <div class="abschnitt-kopf">
    <h2 class="abschnittstitel" id="ac-h">{tt('ac.title')}</h2>
    <button class="btn small ghost rechts" type="button" onclick={load}><Icon name="refresh" size={14} />{tt('ac.reload')}</button>
  </div>
  <p class="leise small">{tt(system ? 'ac.intro.sys' : 'ac.intro')}</p>
  <div class="filter">
    {#if tenants}
      <label>{tt('ac.f.tenant')}
        <select class="input" bind:value={f.tenant}>
          <option value="">{tt('ac.all')}</option>
          {#each tenants as x (x.id)}<option value={x.id}>{x.name}</option>{/each}
        </select>
      </label>
    {/if}
    <label>{tt('ac.f.user')}
      <select class="input" bind:value={f.user}>
        <option value="">{tt('ac.all')}</option>
        {#each data?.users || [] as u (u)}<option value={u}>{u}</option>{/each}
      </select>
    </label>
    <label>{tt('ac.f.kind')}
      <select class="input" bind:value={f.kind}>
        <option value="">{tt('ac.all')}</option>
        {#each data?.kinds || [] as k (k)}<option value={k}>{tt('ac.k.' + k)}</option>{/each}
      </select>
    </label>
    <label>{tt('ac.f.from')}<input class="input" type="date" bind:value={f.from} /></label>
    <label>{tt('ac.f.to')}<input class="input" type="date" bind:value={f.to} /></label>
  </div>
  {#if loading}
    <Loading rows={4} />
  {:else if error}
    <ErrorState title={errorText(error, tt('ac.title'))} onretry={load} />
  {:else if !data.entries.length}
    <p class="leise">{tt('ac.none')}</p>
  {:else}
    <div class="gruppe">
      <table class="table aktiv">
        <thead>
          <tr>
            <th scope="col">{tt('ac.col.time')}</th>
            <th scope="col">{tt('ac.col.user')}</th>
            <th scope="col">{tt('ac.col.what')}</th>
            <th scope="col">{tt('ac.col.target')}</th>
            <th scope="col">{tt('ac.col.result')}</th>
          </tr>
        </thead>
        <tbody>
          {#each data.entries as e, i (i)}
            <tr>
              <td class="num" data-titel={tt('ac.col.time')}>{when(e.time)}</td>
              <td data-titel={tt('ac.col.user')}>{#if e.device}<span class="etikett blau">{tt('ac.device')}</span>{:else}<span class="num">{e.user}</span>{/if}</td>
              <td data-titel={tt('ac.col.what')}>{what(e)} <span class="etikett">{tt('ac.k.' + e.kind)}</span></td>
              <td class="num" data-titel={tt('ac.col.target')}>{e.target || ''}</td>
              <td data-titel={tt('ac.col.result')}>
                {#if e.result === 'ok'}<span class="status"><span class="led ok" aria-hidden="true"></span></span>
                {:else}<span class="status fehler" title={e.error}><span class="led fehler" aria-hidden="true"></span><span class="wort">{tt('ac.failed')}</span></span>{/if}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</section>

<style>
  .filter {
    display: flex;
    flex-wrap: wrap;
    gap: var(--a-3);
    margin: var(--a-3) 0;
  }
  .filter label {
    display: grid;
    gap: 2px;
    font-size: var(--t-sm, 0.8125rem);
    color: var(--text-2);
  }
</style>
