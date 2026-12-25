<script>
  // Health of the logs (journal size, biggest files, logrotate, Docker log driver) and the journald limits.
  // Changing needs [logs] manage = true: every change is checked first (plan dialog), needs a confirmation,
  // runs as a job, is audited and can be undone; "clean up now" shows how much it frees first.
  import Icon from '../Icon.svelte';
  import Loading from '../Loading.svelte';
  import ErrorState from '../ErrorState.svelte';
  import EmptyState from '../EmptyState.svelte';
  import Dialog from '../Dialog.svelte';
  import { api } from '../../lib/api.js';
  import { confirm } from '../../lib/confirm.svelte.js';
  import { openJob } from '../../lib/jobs.svelte.js';
  import { resource } from '../../lib/resource.svelte.js';
  import { toast, errorText } from '../../lib/state.svelte.js';
  import { ibytes, num, dateTime } from '../../lib/format.js';
  import { tl } from '../../lib/texte-logs.js';

  const res = resource('/api/logs/health', { interval: 30_000 });
  const h = $derived(res.data);
  const conf = $derived(h?.journal.conf);

  // ---- journald limits
  let maxUse = $state(0);
  let days = $state(0);
  let restart = $state(true);
  let init = false;
  $effect(() => {
    if (conf && !init) {
      init = true;
      maxUse = conf.our_max_use_mib || 0;
      days = conf.our_retention_days || 0;
    }
  });
  const request = $derived.by(() => {
    if (!conf) return {};
    const r = {};
    if (maxUse && maxUse !== conf.our_max_use_mib) r.max_use_mib = maxUse;
    if (days && days !== conf.our_retention_days) r.retention_days = days;
    if (Object.keys(r).length) r.restart = restart;
    return r;
  });
  const dirty = $derived(Object.keys(request).length > 0);

  let plan = $state(null);
  let planOpen = $state(false);
  let planFor = $state('settings'); // settings | vacuum
  let busy = $state(false);

  async function check(body = request) {
    busy = true;
    try {
      planFor = 'settings';
      plan = await api('/api/logs/settings/plan', { method: 'POST', body });
      lastBody = body;
      planOpen = true;
    } catch (e) {
      toast(errorText(e), 'error', 9000);
    } finally {
      busy = false;
    }
  }
  let lastBody = {};

  async function apply() {
    const p = plan;
    planOpen = false;
    const ok = await confirm({ title: tl('lg.s.apply.title'), detail: p.title, confirmLabel: tl('lg.s.apply.go'), danger: p.warnings.length > 0 });
    if (!ok) return;
    busy = true;
    try {
      const ref = await api('/api/logs/settings/apply', { method: 'POST', body: { request: lastBody, confirm: p.confirm } });
      openJob(ref, tl('lg.s.job'));
      watch(ref.job, 'lg.s.apply.done', 'lg.s.apply.failed');
    } catch (e) {
      toast(errorText(e), 'error', 9000);
      busy = false;
    }
  }

  async function undo() {
    const r = h.revert;
    const ok = await confirm({ title: tl('lg.s.undo.title'), detail: tl('lg.s.undo.detail', { t: r.title }), confirmLabel: tl('lg.s.undo.go'), danger: true });
    if (!ok) return;
    busy = true;
    try {
      const ref = await api('/api/logs/settings/revert', { method: 'POST', body: { confirm: r.title } });
      openJob(ref, tl('lg.s.undo'));
      watch(ref.job, 'lg.s.apply.done', 'lg.s.apply.failed');
    } catch (e) {
      toast(errorText(e), 'error', 9000);
      busy = false;
    }
  }

  async function watch(id, okKey, failKey) {
    for (let i = 0; i < 600; i++) {
      await new Promise((r) => setTimeout(r, 1500));
      try {
        const out = await api('/api/jobs/' + encodeURIComponent(id));
        if (out.job.state === 'running') continue;
        await res.reload();
        init = false;
        vplan = null;
        toast(out.job.state === 'ok' ? tl(okKey) : tl(failKey), out.job.state === 'ok' ? 'ok' : 'error', out.job.state === 'ok' ? 4500 : 12000);
        break;
      } catch {}
    }
    busy = false;
  }

  // ---- vacuum
  let vSize = $state(0);
  let vDays = $state(0);
  let vplan = $state(null);
  async function preview() {
    busy = true;
    try {
      const body = {};
      if (vSize) body.size_mib = vSize;
      if (vDays) body.days = vDays;
      vplan = await api('/api/logs/vacuum/plan', { method: 'POST', body });
      vbody = body;
    } catch (e) {
      vplan = null;
      toast(errorText(e), 'error', 9000);
    } finally {
      busy = false;
    }
  }
  let vbody = {};
  async function vacuum() {
    const p = vplan;
    const ok = await confirm({ title: tl('lg.v.confirm.title'), detail: tl('lg.v.confirm.detail', { t: p.title, freed: ibytes(p.freed) }), confirmLabel: tl('lg.v.run'), danger: true });
    if (!ok) return;
    busy = true;
    try {
      const ref = await api('/api/logs/vacuum/apply', { method: 'POST', body: { request: vbody, confirm: p.confirm } });
      openJob(ref, tl('lg.v.job'));
      watch(ref.job, 'lg.v.done', 'lg.v.failed');
    } catch (e) {
      toast(errorText(e), 'error', 9000);
      busy = false;
    }
  }

  const BYTES = new Set(['usage', 'limit', 'active']);
  function say(kind, f) {
    const a = {};
    for (const [k, v] of Object.entries(f.args || {})) a[k] = BYTES.has(k) && typeof v === 'number' ? ibytes(v) : v;
    return tl('lg.s.' + kind + '.' + f.code, a);
  }
  const shown = (v, none) => (v ? v : none);
</script>

{#if res.loading}
  <Loading rows={5} />
{:else if res.error}
  <ErrorState title={errorText(res.error, tl('lg.h.error'))} onretry={() => res.reload()} />
{:else}
  <section class="abschnitt" aria-labelledby="lg-hj">
    <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="lg-hj">{tl('lg.h.journal')}</h2></div>
    <div class="panel stack">
      <p class="strong">{tl('lg.h.journal.used', { n: ibytes(h.journal.bytes), f: h.journal.files, a: h.journal.archived })}</p>
      <ul class="facts">
        <li>{tl('lg.h.journal.storage', { s: conf.storage || 'auto' })} · {conf.persistent ? tl('lg.h.journal.persistent') : tl('lg.h.journal.volatile')}</li>
        <li>{tl('lg.h.journal.max', { v: shown(conf.max_use, tl('lg.h.journal.default')) })}</li>
        <li>{tl('lg.h.journal.ret', { v: shown(conf.retention, tl('lg.h.journal.none')) })}</li>
        {#each conf.overrides as f (f)}<li class="hinweis warn"><span></span><span class="text">{tl('lg.h.journal.override', { f })}</span><span></span></li>{/each}
      </ul>
    </div>
  </section>

  <section class="abschnitt" aria-labelledby="lg-hs">
    <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="lg-hs">{tl('lg.s.title')}</h2></div>
    {#if !h.manage}
      <EmptyState icon="logs" title={tl('lg.s.off.title')} detail={tl('lg.s.off.detail')}>
        <pre class="code">{tl('lg.s.off.code')}</pre>
      </EmptyState>
    {:else}
      <div class="panel stack">
        <p class="small leise">{tl('lg.s.intro')}</p>
        <div class="row">
          <label for="lg-max">{tl('lg.s.max')}</label>
          <div>
            <input id="lg-max" class="input num" type="number" min={h.journal.min_max_use_mib} max={h.journal.max_max_use_mib} step="50" bind:value={maxUse} /> MiB
            <span class="small leise">{tl('lg.s.range', { min: h.journal.min_max_use_mib + ' MiB', max: num(h.journal.max_max_use_mib) + ' MiB' })}</span>
          </div>
          <span class="small leise">{tl('lg.s.max.d')}</span>
        </div>
        <div class="row">
          <label for="lg-days">{tl('lg.s.ret')}</label>
          <div>
            <input id="lg-days" class="input num" type="number" min={h.journal.min_days} max={h.journal.max_days} bind:value={days} />
            <span class="small leise">{tl('lg.s.range', { min: h.journal.min_days, max: h.journal.max_days })}</span>
          </div>
          <span class="small leise">{tl('lg.s.ret.d')}</span>
        </div>
        <label class="check"><input type="checkbox" bind:checked={restart} /> {tl('lg.s.restart')}</label>
        <p class="small leise">{tl('lg.s.restart.d')}</p>
        <p class="small leise">{tl('lg.storage.note', { s: conf.storage || 'auto' })}</p>
        <div class="leiste" role="group" aria-label={tl('lg.s.check')}>
          <button class="btn primary" type="button" disabled={!dirty || busy} onclick={() => check()}>{tl('lg.s.check')}</button>
          {#if conf.ours}<button class="btn" type="button" disabled={busy} onclick={() => check({ reset: true, restart })}>{tl('lg.s.reset')}</button>{/if}
          {#if dirty}
            <button class="btn ghost" type="button" disabled={busy} onclick={() => { maxUse = conf.our_max_use_mib || 0; days = conf.our_retention_days || 0; }}>{tl('lg.s.discard')}</button>
          {:else}<span class="leise small">{tl('lg.s.nochange')}</span>{/if}
          {#if h.revert}
            <span class="rechts small leise">{tl('lg.s.undo.last', { t: h.revert.title, u: h.revert.user, time: dateTime(h.revert.time) })}</span>
            <button class="btn" type="button" disabled={busy} onclick={undo}><Icon name="undo" size={15} />{tl('lg.s.undo')}</button>
          {/if}
        </div>
      </div>
    {/if}
  </section>

  {#if h.manage}
    <section class="abschnitt" aria-labelledby="lg-hv">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="lg-hv">{tl('lg.v.title')}</h2></div>
      <div class="panel stack">
        <p class="small leise">{tl('lg.v.intro')}</p>
        <div class="row">
          <label for="lg-vs">{tl('lg.v.size')}</label>
          <input id="lg-vs" class="input num" type="number" min="50" max={h.journal.max_max_use_mib} bind:value={vSize} oninput={() => (vplan = null)} />
          <span></span>
        </div>
        <div class="row">
          <label for="lg-vd">{tl('lg.v.days')}</label>
          <input id="lg-vd" class="input num" type="number" min="1" max={h.journal.max_days} bind:value={vDays} oninput={() => (vplan = null)} />
          <span></span>
        </div>
        <div class="leiste">
          <button class="btn" type="button" disabled={busy || (!vSize && !vDays)} onclick={preview}>{tl('lg.v.preview')}</button>
          {#if vplan}
            {#if vplan.blockers.length}
              <ul class="plain">{#each vplan.blockers as b}<li class="hinweis fehler"><span></span><span class="text">{say('b', b)}</span><span></span></li>{/each}</ul>
            {:else}
              <span class="strong">{tl('lg.v.result', { freed: ibytes(vplan.freed), files: vplan.files, cur: ibytes(vplan.current), after: ibytes(vplan.after) })}</span>
            {/if}
            {#each vplan.warnings as w}<span class="small leise">{say('w', w)}</span>{/each}
            <button class="btn danger" type="button" disabled={busy || !vplan.ok} onclick={vacuum}>{tl('lg.v.run')}</button>
          {/if}
        </div>
      </div>
    </section>
  {/if}

  <section class="abschnitt" aria-labelledby="lg-hf">
    <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="lg-hf">{tl('lg.h.files')}</h2></div>
    <p class="small leise">{tl('lg.h.files.d')}</p>
    {#if !h.files.length}
      <p class="leise">{tl('lg.h.files.none')}</p>
    {:else}
      <div class="panel tabellenpanel">
        <table class="table">
          <thead><tr><th>{tl('lg.h.file.path')}</th><th class="num">{tl('lg.h.file.size')}</th><th>{tl('lg.h.file.time')}</th></tr></thead>
          <tbody>
            {#each h.files as f (f.path)}
              <tr><td class="mono wrap">{f.path}</td><td class="num">{ibytes(f.size)}</td><td>{dateTime(f.mtime)}</td></tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  </section>

  <section class="abschnitt" aria-labelledby="lg-hr">
    <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="lg-hr">{tl('lg.h.rotate')}</h2></div>
    <div class="panel stack">
      {#if !h.logrotate.installed}
        <p class="leise">{tl('lg.h.rotate.none')}</p>
      {:else}
        <ul class="facts">
          {#if h.logrotate.timer_active}<li>{tl('lg.h.rotate.timer', { s: h.logrotate.timer_active })}</li>{/if}
          {#if h.logrotate.last_run}<li>{tl('lg.h.rotate.last', { t: dateTime(h.logrotate.last_run) })}</li>{/if}
          {#if h.logrotate.last_result}<li>{tl('lg.h.rotate.result', { r: h.logrotate.last_result })}</li>{/if}
          <li>{tl('lg.h.rotate.configs', { n: h.logrotate.configs })}</li>
        </ul>
        <p class="small leise">{tl('lg.h.rotate.note')}</p>
      {/if}
    </div>
  </section>

  <section class="abschnitt" aria-labelledby="lg-hd">
    <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="lg-hd">{tl('lg.h.docker')}</h2></div>
    <div class="panel stack">
      <ul class="facts">
        <li>{tl('lg.h.docker.driver', { d: h.docker.driver })}</li>
        {#if h.docker.max_size}<li>{tl('lg.h.docker.limit', { s: h.docker.max_size, f: h.docker.max_file || '1' })}</li>{/if}
        {#if h.docker.unbounded}<li class="hinweis warn"><span></span><span class="text">{tl('lg.h.docker.unbounded')}</span><span></span></li>{/if}
      </ul>
      <p class="small leise">{tl('lg.h.docker.note')}</p>
    </div>
  </section>
{/if}

<Dialog bind:open={planOpen} title={tl('lg.plan.title')}>
  {#if plan}
    <div class="form">
      {#if plan.blockers.length}
        <div>
          <h3 class="small">{tl('lg.plan.block')}</h3>
          <ul class="plain">{#each plan.blockers as b}<li class="hinweis fehler"><span></span><span class="text">{say('b', b)}</span><span></span></li>{/each}</ul>
        </div>
      {/if}
      {#if plan.steps.length}
        <div>
          <h3 class="small">{tl('lg.plan.steps')}</h3>
          <ul class="plain">{#each plan.steps as s}<li>{say('step', s)}</li>{/each}</ul>
        </div>
      {/if}
      {#if plan.warnings.length}
        <div>
          <h3 class="small">{tl('lg.plan.warn')}</h3>
          <ul class="plain">{#each plan.warnings as w}<li class="hinweis warn"><span></span><span class="text">{say('w', w)}</span><span></span></li>{/each}</ul>
        </div>
      {/if}
    </div>
  {/if}
  {#snippet footer()}
    <button class="btn ghost" type="button" onclick={() => (planOpen = false)}>{tl('lg.plan.back')}</button>
    <button class="btn primary" type="button" disabled={!plan?.ok || busy} onclick={apply}>{tl('lg.plan.apply')}</button>
  {/snippet}
</Dialog>

<style>
  .stack {
    display: grid;
    gap: var(--a-3);
    padding: var(--a-5);
  }
  .facts,
  .plain {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--a-2);
  }
  .row {
    display: grid;
    grid-template-columns: minmax(8rem, 14rem) auto minmax(0, 1fr);
    gap: var(--a-3);
    align-items: center;
  }
  .num {
    width: 7rem;
    text-align: right;
  }
  .check {
    display: flex;
    gap: var(--a-3);
    align-items: center;
    font-weight: 600;
  }
  .leiste {
    display: flex;
    gap: var(--a-3);
    align-items: center;
    flex-wrap: wrap;
  }
  .leiste .rechts {
    margin-left: auto;
  }
  .mono {
    font-family: var(--mono);
    font-size: 0.8125rem;
  }
  .wrap {
    overflow-wrap: anywhere;
  }
  .code {
    margin: var(--a-3) 0 0;
    padding: var(--a-3);
    border-radius: var(--r-md);
    background: var(--flaeche-3);
    font-family: var(--mono);
  }
  h3 {
    margin: 0 0 var(--a-2);
  }
  @media (max-width: 640px) {
    .row {
      grid-template-columns: minmax(0, 1fr);
    }
    .leiste .rechts {
      margin-left: 0;
      width: 100%;
    }
  }
</style>
