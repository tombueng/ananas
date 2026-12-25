<script>
  // Memory: RAM and swap at a glance, zram, one swap file, a short list of kernel values and the
  // I/O scheduler. Every change is checked first (plan dialog), needs a confirmation, runs as a
  // job and can be undone. Off unless [memory] enabled = true.
  import PageHeader from '../components/PageHeader.svelte';
  import Icon from '../components/Icon.svelte';
  import Loading from '../components/Loading.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import Dialog from '../components/Dialog.svelte';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { openJob } from '../lib/jobs.svelte.js';
  import { resource } from '../lib/resource.svelte.js';
  import { toast, errorText } from '../lib/state.svelte.js';
  import { ibytes, num, dateTime } from '../lib/format.js';
  import { tm } from '../lib/texte-memory.js';

  const MiB = 1048576;
  const res = resource('/api/memory', { interval: 10_000 });
  const st = $derived(res.data);

  // ---------------------------------------------------------------- editable copy of the settings
  let draft = $state(null);
  let base = null;
  let initialized = false;

  function fromStatus(s) {
    const z = s.zram;
    const f = s.swapfile;
    const zMiB = z.active ? Math.round(z.disksize / MiB) : z.config_mib || Math.min(2048, z.max_mib);
    return {
      zramOn: z.active,
      zramMiB: Math.max(64, Math.min(z.max_mib, zMiB)),
      algo: z.algorithm || z.config_algorithm || z.algorithms[0] || '',
      swapOn: f.exists,
      swapMiB: f.exists ? Math.round(f.size / MiB) : Math.min(2048, f.max_mib),
      sys: Object.fromEntries(s.sysctl.map((x) => [x.key, x.value])),
      reset: {},
      sch: Object.fromEntries(s.schedulers.map((x) => [x.device, x.current])),
      schReset: {},
    };
  }
  function init(s) {
    draft = fromStatus(s);
    base = fromStatus(s);
  }
  $effect(() => {
    if (st?.enabled && !initialized) {
      initialized = true;
      init(st);
    }
  });

  // what differs between the edited copy and the device
  const request = $derived.by(() => {
    if (!draft || !base || !st?.enabled) return {};
    const r = {};
    if (!draft.zramOn && base.zramOn) r.zram = { mode: 'off' };
    else if (draft.zramOn) {
      const c = {};
      if (!base.zramOn || draft.zramMiB !== base.zramMiB) {
        c.mode = 'mib';
        c.value = draft.zramMiB;
      }
      if (draft.algo !== base.algo) c.algorithm = draft.algo;
      if (c.mode || c.algorithm) r.zram = c;
    }
    if (!draft.swapOn && base.swapOn) r.swapfile = { size_mib: 0 };
    else if (draft.swapOn && (!base.swapOn || draft.swapMiB !== base.swapMiB)) r.swapfile = { size_mib: draft.swapMiB };
    const sy = {};
    const rs = [];
    for (const k of Object.keys(draft.sys)) {
      if (draft.reset[k]) rs.push(k);
      else if (draft.sys[k] !== base.sys[k]) sy[k] = draft.sys[k];
    }
    if (Object.keys(sy).length) r.sysctl = sy;
    if (rs.length) r.sysctl_reset = rs;
    const sc = {};
    const sr = [];
    for (const d of Object.keys(draft.sch)) {
      if (draft.schReset[d]) sr.push(d);
      else if (draft.sch[d] !== base.sch[d]) sc[d] = draft.sch[d];
    }
    if (Object.keys(sc).length) r.scheduler = sc;
    if (sr.length) r.scheduler_reset = sr;
    return r;
  });
  const dirty = $derived(Object.keys(request).length > 0);

  function setKey(x, v) {
    draft.sys[x.key] = Number.isFinite(v) ? Math.max(x.min, Math.min(x.max, Math.round(v))) : x.value;
    draft.reset[x.key] = false;
  }
  function resetKey(x) {
    draft.sys[x.key] = x.default;
    draft.reset[x.key] = true;
  }
  const canReset = (x) => x.changed || x.persisted != null;

  // ---------------------------------------------------------------- plan, apply, undo
  let plan = $state(null);
  let planOpen = $state(false);
  let busy = $state(false);

  async function check() {
    busy = true;
    try {
      plan = await api('/api/memory/plan', { method: 'POST', body: request });
      planOpen = true;
    } catch (e) {
      toast(errorText(e), 'error', 9000);
    } finally {
      busy = false;
    }
  }

  async function apply() {
    const p = plan;
    planOpen = false;
    const ok = await confirm({ title: tm('mem.apply.title'), detail: p.title, confirmLabel: tm('mem.apply.go'), danger: p.warnings.length > 0 });
    if (!ok) return;
    busy = true;
    try {
      const ref = await api('/api/memory/apply', { method: 'POST', body: { request: { ...request }, confirm: p.confirm } });
      openJob(ref, tm('mem.job'));
      watch(ref.job);
    } catch (e) {
      toast(errorText(e), 'error', 9000);
      busy = false;
    }
  }

  async function undo() {
    const r = st.revert;
    const ok = await confirm({ title: tm('mem.undo.title'), detail: tm('mem.undo.detail', { t: r.title }), confirmLabel: tm('mem.undo.go'), danger: true });
    if (!ok) return;
    busy = true;
    try {
      const ref = await api('/api/memory/revert', { method: 'POST', body: { confirm: r.title } });
      openJob(ref, tm('mem.undo'));
      watch(ref.job);
    } catch (e) {
      toast(errorText(e), 'error', 9000);
      busy = false;
    }
  }

  // waits for the job, then reads everything again and takes the new state as the starting point
  async function watch(id) {
    for (let i = 0; i < 600; i++) {
      await new Promise((r) => setTimeout(r, 1500));
      try {
        const out = await api('/api/jobs/' + encodeURIComponent(id));
        if (out.job.state === 'running') continue;
        await res.reload();
        if (res.data?.enabled) init(res.data);
        toast(out.job.state === 'ok' ? tm('mem.apply.done') : tm('mem.apply.failed'), out.job.state === 'ok' ? 'ok' : 'error', out.job.state === 'ok' ? 4500 : 12000);
        break;
      } catch {}
    }
    busy = false;
  }

  // text of a step, warning or refusal; sizes in the arguments are bytes
  const BYTES = new Set(['used', 'need', 'available', 'free', 'reserve', 'others']);
  function say(kind, f) {
    const a = {};
    for (const [k, v] of Object.entries(f.args || {})) a[k] = BYTES.has(k) && typeof v === 'number' ? ibytes(v) : Array.isArray(v) ? v.join(', ') : v;
    return tm('mem.' + kind + '.' + f.code, a);
  }

  // ---------------------------------------------------------------- display helpers
  const ram = $derived(st?.ram);
  const parts = $derived.by(() => {
    if (!ram?.total) return [];
    const cache = ram.cached + ram.buffers;
    const used = Math.max(0, ram.total - ram.free - cache);
    return [
      ['used', tm('mem.ram.used'), used],
      ['cache', tm('mem.ram.cache'), cache],
      ['free', tm('mem.ram.free'), ram.free],
    ];
  });
  const pctOf = (v, tot) => (tot > 0 ? Math.max(0, Math.min(100, (100 * v) / tot)) : 0);
  const swapUsed = $derived((st?.swaps || []).reduce((s, d) => s + d.used, 0));
  const swapSize = $derived((st?.swaps || []).reduce((s, d) => s + d.size, 0));
  const knobName = (k) => tm('mem.k.' + k);
  const rangeStep = (x) => (x.key === 'vm.min_free_kbytes' ? 128 : 1);
</script>

<div class="page memory">
  <PageHeader title={tm('mem.title')} intro={tm('mem.intro')}>
    <button class="btn small" type="button" onclick={() => res.reload()}><Icon name="refresh" size={15} />{tm('mem.reload')}</button>
  </PageHeader>

  {#if res.loading}
    <Loading rows={5} />
  {:else if res.error}
    <ErrorState title={errorText(res.error, tm('mem.error'))} onretry={() => res.reload()} />
  {:else if !st.enabled}
    <EmptyState icon="memory" title={tm('mem.off.title')} detail={tm('mem.off.detail')}>
      <pre class="code">{tm('mem.off.code')}</pre>
    </EmptyState>
  {:else}
    <section class="abschnitt" aria-labelledby="mem-ram">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="mem-ram">{tm('mem.ram')}</h2></div>
      <div class="panel stack">
        <div class="bar" role="img" aria-label={parts.map(([, l, v]) => l + ' ' + ibytes(v)).join(', ')}>
          {#each parts as [id, , v] (id)}<span class={id} style:width={pctOf(v, ram.total) + '%'}></span>{/each}
        </div>
        <ul class="legend">
          {#each parts as [id, label, v] (id)}
            <li><span class="dot {id}" aria-hidden="true"></span>{label} <strong>{ibytes(v)}</strong></li>
          {/each}
          <li class="leise">{tm('mem.ram.of', { n: ibytes(ram.total) })}</li>
        </ul>
        <p class="small leise">{tm('mem.ram.cache.d')}</p>
        {#if st.swaps.length}
          <p class="strong">{tm('mem.swap.total', { used: ibytes(swapUsed), size: ibytes(swapSize) })}</p>
          <div class="bar swapbar" aria-hidden="true"><span class="used" style:width={pctOf(swapUsed, swapSize) + '%'}></span></div>
          <ul class="swaps">
            {#each st.swaps as d (d.name)}
              <li><span class="badge">{tm('mem.swap.kind.' + d.kind)}</span> <code>{d.name}</code> {ibytes(d.used)} / {ibytes(d.size)} · {tm('mem.swap.prio', { p: d.priority })}</li>
            {/each}
          </ul>
          {#if st.zram.active && st.zram.orig > 0}
            <p class="small leise">{tm('mem.swap.zram', { orig: ibytes(st.zram.orig), compr: ibytes(st.zram.compr), f: num(st.zram.ratio, 1) })}</p>
          {/if}
        {:else}
          <p class="leise">{tm('mem.swap.none')}</p>
        {/if}
      </div>
    </section>

    {#if draft}
      <section class="abschnitt" aria-labelledby="mem-zram">
        <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="mem-zram">{tm('mem.zram')}</h2></div>
        <div class="panel stack">
          <p class="small leise">{tm('mem.zram.d')}</p>
          {#if !st.zram.supported}
            <p class="hinweis warn"><span></span><span class="text">{tm('mem.zram.unsupported')}</span><span></span></p>
          {:else}
            <label class="check"><input type="checkbox" bind:checked={draft.zramOn} /> {tm('mem.zram.on')}</label>
            {#if draft.zramOn}
              <div class="row">
                <label for="mem-zs">{tm('mem.zram.size')}</label>
                <input id="mem-zs" type="range" min="64" max={st.zram.max_mib} step="64" bind:value={draft.zramMiB} aria-valuetext={draft.zramMiB + ' MiB'} />
                <span class="val"><input class="input num" type="number" min="64" max={st.zram.max_mib} step="64" bind:value={draft.zramMiB} aria-label={tm('mem.zram.size') + ' (MiB)'} /> MiB</span>
              </div>
              <div class="row">
                <label for="mem-za">{tm('mem.zram.algo')}</label>
                <select id="mem-za" class="input" bind:value={draft.algo}>
                  {#each st.zram.algorithms as a (a)}<option value={a}>{a}</option>{/each}
                </select>
                <span class="small leise">{tm('mem.zram.algo.d')}</span>
              </div>
              {#if !st.zram.algorithms_known}<p class="small leise">{tm('mem.zram.unverified')}</p>{/if}
            {/if}
            {#if st.zram.config_size}<p class="small leise">{tm('mem.zram.cfg', { c: st.zram.config_size + (st.zram.config_algorithm ? ', ' + st.zram.config_algorithm : '') })}</p>{/if}
          {/if}
        </div>
      </section>

      <section class="abschnitt" aria-labelledby="mem-file">
        <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="mem-file">{tm('mem.file')}</h2></div>
        <div class="panel stack">
          <p class="small leise">{tm('mem.file.d')}</p>
          {#if !st.swapfile.supported}
            <p class="hinweis warn"><span></span><span class="text">{tm('mem.file.unsupported', { fs: st.swapfile.fs || '?' })}</span><span></span></p>
          {:else}
            <label class="check"><input type="checkbox" bind:checked={draft.swapOn} /> {st.swapfile.exists ? tm('mem.file') : tm('mem.file.create')}</label>
            {#if draft.swapOn}
              <div class="row">
                <label for="mem-fs">{tm('mem.file.size')}</label>
                <input id="mem-fs" type="range" min={st.swapfile.min_mib} max={Math.min(st.swapfile.max_mib, 8192)} step="256" bind:value={draft.swapMiB} aria-valuetext={draft.swapMiB + ' MiB'} />
                <span class="val"><input class="input num" type="number" min={st.swapfile.min_mib} max={st.swapfile.max_mib} step="256" bind:value={draft.swapMiB} aria-label={tm('mem.file.size') + ' (MiB)'} /> MiB</span>
              </div>
            {:else if !st.swapfile.exists}
              <p class="leise">{tm('mem.file.none')}</p>
            {/if}
            <p class="small leise">
              {#if st.swapfile.exists}{tm('mem.file.path', { p: st.swapfile.path, fs: st.swapfile.fs, used: ibytes(st.swapfile.used) })} {/if} {tm('mem.file.free', { free: ibytes(st.swapfile.free), reserve: ibytes(st.swapfile.reserve) })}
            </p>
          {/if}
        </div>
      </section>

      <section class="abschnitt" aria-labelledby="mem-kern">
        <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="mem-kern">{tm('mem.kernel')}</h2></div>
        <div class="panel stack">
          <p class="small leise">{tm('mem.kernel.d')}</p>
          {#each st.sysctl as x (x.key)}
            <div class="knob">
              <div class="kname">
                <label for={'k-' + x.key}><strong>{knobName(x.key)}</strong></label>
                <code class="small leise">{x.key}</code>
                {#if x.persisted != null}<span class="badge">{tm('mem.k.persisted')}</span>{/if}
              </div>
              <p class="small leise">{tm('mem.k.' + x.key + '.d')}</p>
              {#if x.enum}
                <div class="row">
                  <select id={'k-' + x.key} class="input" value={draft.sys[x.key]} onchange={(e) => setKey(x, Number(e.currentTarget.value))}>
                    {#each [0, 1, 2] as o (o)}<option value={o}>{o} · {tm('mem.k.' + x.key + '.' + o + (o === 2 ? '.n' : ''))}</option>{/each}
                  </select>
                </div>
              {:else}
                <div class="row">
                  <div class="slide">
                    <input id={'k-' + x.key} type="range" min={x.min} max={x.max} step={rangeStep(x)} value={draft.sys[x.key]} oninput={(e) => setKey(x, Number(e.currentTarget.value))}
                      aria-valuetext={draft.sys[x.key] + (x.unit ? ' ' + x.unit : '')} />
                    <span class="mark" style:left={pctOf(x.default - x.min, x.max - x.min) + '%'} title={tm('mem.k.default', { v: x.default })} aria-hidden="true"></span>
                  </div>
                  <span class="val"><input class="input num" type="number" min={x.min} max={x.max} step={rangeStep(x)} value={draft.sys[x.key]} onchange={(e) => setKey(x, Number(e.currentTarget.value))} aria-label={tm('mem.k.value', { k: knobName(x.key) })} />{x.unit ? ' ' + x.unit : ''}</span>
                </div>
              {/if}
              <div class="kfoot small leise">
                <span>{tm('mem.k.default', { v: x.default + (x.unit ? ' ' + x.unit : '') })}</span>
                {#if canReset(x) && !draft.reset[x.key]}<button class="btn small ghost" type="button" onclick={() => resetKey(x)}>{tm('mem.k.reset')}</button>{/if}
              </div>
              {#if x.key === 'vm.overcommit_memory' && draft.sys[x.key] === 2}
                <p class="hinweis warn"><span></span><span class="text">{tm('mem.k.vm.overcommit_memory.2')}</span><span></span></p>
              {/if}
            </div>
          {/each}
        </div>
      </section>

      <section class="abschnitt" aria-labelledby="mem-sched">
        <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="mem-sched">{tm('mem.sched')}</h2></div>
        <div class="panel stack">
          <p class="small leise">{tm('mem.sched.d')}</p>
          {#each st.schedulers as d (d.device)}
            <div class="row">
              <label for={'s-' + d.device}>{tm('mem.sched.disk', { d: d.device })} <span class="badge">{d.rotational ? tm('mem.sched.rot') : tm('mem.sched.ssd')}</span></label>
              <select id={'s-' + d.device} class="input" value={draft.sch[d.device]} onchange={(e) => { draft.sch[d.device] = e.currentTarget.value; draft.schReset[d.device] = false; }}>
                {#each d.options as o (o)}<option value={o}>{o}</option>{/each}
              </select>
              {#if d.persisted}
                <span class="small leise">{tm('mem.sched.saved')}</span>
                {#if !draft.schReset[d.device]}<button class="btn small ghost" type="button" onclick={() => { draft.schReset[d.device] = true; draft.sch[d.device] = d.default || d.current; }}>{tm('mem.k.reset')}</button>{/if}
              {/if}
            </div>
          {:else}
            <p class="leise">{tm('mem.sched.none')}</p>
          {/each}
        </div>
      </section>

      <div class="leiste" role="group" aria-label={tm('mem.check')}>
        <button class="btn primary" type="button" disabled={!dirty || busy} onclick={check}>{tm('mem.check')}</button>
        {#if dirty}<button class="btn ghost" type="button" disabled={busy} onclick={() => init(st)}>{tm('mem.discard')}</button>{:else}<span class="leise small">{tm('mem.nochange')}</span>{/if}
        {#if st.revert}
          <span class="rechts small leise">{tm('mem.undo.last', { t: st.revert.title, u: st.revert.user, time: dateTime(st.revert.time) })}</span>
          <button class="btn" type="button" disabled={busy} onclick={undo}><Icon name="restart" size={15} />{tm('mem.undo')}</button>
        {/if}
      </div>
    {/if}

    <section class="abschnitt" aria-labelledby="mem-top">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="mem-top">{tm('mem.top')}</h2></div>
      <p class="small leise">{tm('mem.top.d')}</p>
      {#if !st.top.length}
        <p class="leise">{tm('mem.top.none')}</p>
      {:else}
        <div class="panel tabellenpanel">
          <table class="table">
            <thead><tr><th>{tm('mem.top.col.name')}</th><th>{tm('mem.top.col.from')}</th><th class="num">{tm('mem.top.col.swap')}</th></tr></thead>
            <tbody>
              {#each st.top as p (p.pid)}
                <tr><td>{p.name} <span class="leise small">#{p.pid}</span></td><td>{p.container || p.unit || '–'}</td><td class="num">{ibytes(p.swap)}</td></tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}
    </section>
  {/if}
</div>

<Dialog bind:open={planOpen} title={tm('mem.plan.title')}>
  {#if plan}
    <div class="form">
      {#if plan.blockers.length}
        <div>
          <h3 class="small">{tm('mem.plan.block')}</h3>
          <ul class="list">{#each plan.blockers as b}<li class="hinweis fehler"><span></span><span class="text">{say('b', b)}</span><span></span></li>{/each}</ul>
        </div>
      {/if}
      {#if plan.steps.length}
        <div>
          <h3 class="small">{tm('mem.plan.steps')}</h3>
          <ul class="list">{#each plan.steps as s}<li>{say('s', s)}</li>{/each}</ul>
        </div>
      {/if}
      {#if plan.warnings.length}
        <div>
          <h3 class="small">{tm('mem.plan.warn')}</h3>
          <ul class="list">{#each plan.warnings as w}<li class="hinweis warn"><span></span><span class="text">{say('w', w)}</span><span></span></li>{/each}</ul>
        </div>
      {/if}
    </div>
  {/if}
  {#snippet footer()}
    <button class="btn ghost" type="button" onclick={() => (planOpen = false)}>{tm('mem.plan.back')}</button>
    <button class="btn primary" type="button" disabled={!plan?.ok || busy} onclick={apply}>{tm('mem.plan.apply')}</button>
  {/snippet}
</Dialog>

<style>
  .stack {
    display: grid;
    gap: var(--a-3);
    padding: var(--a-5);
  }
  .bar {
    display: flex;
    height: 14px;
    border-radius: 999px;
    overflow: hidden;
    background: var(--flaeche-3);
  }
  .bar span {
    height: 100%;
  }
  .bar .used,
  .dot.used {
    background: var(--kurve-mem, var(--taste));
  }
  .bar .cache,
  .dot.cache {
    background: color-mix(in srgb, var(--kurve-mem, var(--taste)) 40%, var(--flaeche-3));
  }
  .bar .free,
  .dot.free {
    background: transparent;
  }
  .swapbar {
    height: 8px;
  }
  .legend,
  .swaps,
  .list {
    display: flex;
    flex-wrap: wrap;
    gap: var(--a-2) var(--a-5);
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .list {
    display: grid;
    gap: var(--a-2);
  }
  .swaps {
    display: grid;
    gap: var(--a-2);
    font-size: 0.875rem;
  }
  .dot {
    display: inline-block;
    width: 10px;
    height: 10px;
    margin-right: 6px;
    border-radius: 50%;
    border: 1px solid var(--linie-2);
  }
  .check {
    display: flex;
    gap: var(--a-3);
    align-items: center;
    font-weight: 600;
  }
  .row {
    display: grid;
    grid-template-columns: minmax(7rem, 11rem) minmax(0, 1fr) auto;
    gap: var(--a-3);
    align-items: center;
  }
  .row input[type='range'],
  .slide {
    width: 100%;
  }
  .slide {
    position: relative;
  }
  .slide input {
    width: 100%;
  }
  .mark {
    position: absolute;
    top: -3px;
    width: 2px;
    height: 8px;
    background: var(--text-2);
    border-radius: 1px;
    pointer-events: none;
  }
  .val {
    display: flex;
    align-items: center;
    gap: 6px;
    white-space: nowrap;
  }
  .val .num {
    width: 6.5rem;
    text-align: right;
  }
  .knob {
    display: grid;
    gap: var(--a-2);
    padding-top: var(--a-3);
    border-top: 1px solid var(--linie);
  }
  .kname {
    display: flex;
    gap: var(--a-3);
    align-items: baseline;
    flex-wrap: wrap;
  }
  .kfoot {
    display: flex;
    gap: var(--a-3);
    align-items: center;
  }
  .leiste {
    position: sticky;
    bottom: 0;
    display: flex;
    gap: var(--a-3);
    align-items: center;
    flex-wrap: wrap;
    padding: var(--a-3) var(--a-2);
    background: var(--flaeche);
    border-top: 1px solid var(--linie);
    box-shadow: 0 40px 0 0 var(--flaeche);
    z-index: 2;
  }
  .leiste .rechts {
    margin-left: auto;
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
    .val .num {
      flex: 1;
      width: auto;
    }
    .leiste .rechts {
      margin-left: 0;
      width: 100%;
    }
  }
</style>
