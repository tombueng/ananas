<script>
  // The log viewer: pick sources, period, level and text; the server filters and masks. "Follow live"
  // asks for entries after the newest one every 2 s while the page is visible (the same polling the
  // other live pages use; no WebSocket needed for text lines).
  import Icon from '../Icon.svelte';
  import ErrorState from '../ErrorState.svelte';
  import Loading from '../Loading.svelte';
  import EmptyState from '../EmptyState.svelte';
  import Segmented from '../Segmented.svelte';
  import Overview from './Overview.svelte';
  import { api } from '../../lib/api.js';
  import { errorText } from '../../lib/state.svelte.js';
  import { num } from '../../lib/format.js';
  import { tl } from '../../lib/texte-logs.js';
  import { WINDOWS, params, stamp, splitHits, levelClass, localInput, fromLocalInput } from './util.js';

  let { base = '/api/logs', admin = true, unit = '' } = $props();

  const PREFS = 'nasportal.logs.prefs';
  const SEL = 'nasportal.logs.sel.' + (admin ? 'admin' : 'tenant');
  const saved = (() => {
    try {
      return JSON.parse(localStorage.getItem(PREFS) || '{}');
    } catch {
      return {};
    }
  })();

  // ---- state
  let sources = $state(null);
  let srcErr = $state(null);
  let selected = $state([]);
  let win = $state('24h');
  let fromS = $state(localInput(Date.now() - 6 * 3600e3));
  let toS = $state('');
  let level = $state(saved.level || 'debug');
  let text = $state('');
  let textLive = $state('');
  let boot = $state('');
  let limit = $state(saved.limit || 500);
  let wrap = $state(saved.wrap ?? true);
  let mono = $state(saved.mono ?? true);
  let utc = $state(saved.utc ?? false);
  let follow = $state(false);
  let filter = $state('');

  let entries = $state([]);
  let older = $state('');
  let last = $state('');
  let warnings = $state([]);
  let err = $state(null);
  let busy = $state(false);
  let loadedAt = 0;
  let box = $state();
  let seq = 0;

  $effect(() => {
    localStorage.setItem(PREFS, JSON.stringify({ wrap, mono, utc, limit, level }));
  });
  // the search text is sent after a short pause
  $effect(() => {
    const v = textLive;
    const h = setTimeout(() => (text = v.trim()), 350);
    return () => clearTimeout(h);
  });

  // ---- sources
  api(base + '/sources')
    .then((d) => {
      sources = d.sources;
      const ids = new Set(d.sources.map((s) => s.id));
      let sel = [];
      if (unit && ids.has('unit:' + unit)) sel = ['unit:' + unit];
      else {
        try {
          sel = JSON.parse(localStorage.getItem(SEL) || '[]').filter((x) => ids.has(x));
        } catch {}
      }
      if (!sel.length) {
        const first = ['unit:nasportal.service', 'kernel'].find((x) => ids.has(x)) || d.sources.find((s) => s.part === 'access')?.id || d.sources[0]?.id;
        sel = first ? [first] : [];
      }
      selected = sel;
    })
    .catch((e) => (srcErr = e));

  $effect(() => {
    if (unit && sources?.some((s) => s.id === 'unit:' + unit)) selected = ['unit:' + unit];
  });
  $effect(() => {
    if (sources) localStorage.setItem(SEL, JSON.stringify(selected));
  });

  const byId = $derived(Object.fromEntries((sources || []).map((s) => [s.id, s])));
  const labelOf = (id) => {
    const s = byId[id];
    if (!s) return id;
    if (s.id === 'kernel') return tl('lg.src.kernel');
    if (s.id === 'auth') return tl('lg.src.auth');
    if (s.id === 'audit') return tl('lg.src.audit');
    if (s.group === 'site') return `${s.site} · ${tl('lg.src.part.' + s.part)}`;
    return s.label;
  };
  const groups = $derived.by(() => {
    const order = ['system', 'kernel', 'auth', 'audit', 'container', 'site'];
    const q = filter.trim().toLowerCase();
    return order
      .map((g) => ({ g, items: (sources || []).filter((s) => s.group === g && (!q || labelOf(s.id).toLowerCase().includes(q) || s.id.toLowerCase().includes(q))) }))
      .filter((x) => x.items.length);
  });
  function toggle(id) {
    selected = selected.includes(id) ? selected.filter((x) => x !== id) : [...selected, id];
  }
  const hasJournal = $derived(selected.some((s) => s.startsWith('unit:') || s === 'kernel' || s === 'auth'));
  const authOnly = $derived(selected.length === 1 && selected[0] === 'auth');

  // ---- query
  const until = $derived(win === 'custom' && toS ? fromLocalInput(toS) : 0);
  function filters() {
    const now = Date.now();
    const since = win === 'custom' ? fromLocalInput(fromS) : now - WINDOWS[win];
    return { sources: selected, since, until, level, text, boot: hasJournal ? boot : '' };
  }

  async function load() {
    if (!selected.length) {
      entries = [];
      return;
    }
    const my = ++seq;
    busy = true;
    try {
      const f = filters();
      const d = await api(base + '/query?' + params({ ...f, limit }));
      if (my !== seq) return;
      entries = d.entries;
      older = d.older || '';
      last = d.last || '';
      warnings = d.warnings || [];
      loadedAt = Date.now();
      err = null;
      queueMicrotask(() => box && (box.scrollTop = box.scrollHeight));
    } catch (e) {
      if (my === seq) err = e;
    } finally {
      if (my === seq) busy = false;
    }
  }

  async function loadOlder() {
    if (!older || busy) return;
    const my = ++seq;
    busy = true;
    const keep = box?.scrollHeight || 0;
    try {
      const d = await api(base + '/query?' + params({ ...filters(), limit, before: older }));
      if (my !== seq) return;
      entries = [...d.entries, ...entries];
      older = d.older || '';
      warnings = d.warnings || warnings;
      queueMicrotask(() => box && (box.scrollTop = box.scrollHeight - keep));
    } catch (e) {
      if (my === seq) err = e;
    } finally {
      if (my === seq) busy = false;
    }
  }

  // reload when a filter changes
  $effect(() => {
    selected;
    win;
    fromS;
    toS;
    level;
    text;
    boot;
    limit;
    if (sources) load();
  });

  // ---- follow
  async function tick() {
    if (document.visibilityState !== 'visible' || busy || !selected.length || until) return;
    const my = seq;
    try {
      const f = filters();
      const q = last ? { ...f, after: last } : { ...f, since: loadedAt };
      const d = await api(base + '/query?' + params({ ...q, limit: 500 }));
      if (my !== seq || !d.entries.length) return;
      const stick = box && box.scrollHeight - box.scrollTop - box.clientHeight < 48;
      let all = [...entries, ...d.entries];
      if (all.length > 20000) {
        all = all.slice(-15000);
        older = '';
      }
      entries = all;
      last = d.last || last;
      warnings = d.warnings || warnings;
      if (stick) queueMicrotask(() => box && (box.scrollTop = box.scrollHeight));
    } catch {}
  }
  $effect(() => {
    if (!follow || until) return;
    const iv = setInterval(tick, 2000);
    const vis = () => document.visibilityState === 'visible' && tick();
    document.addEventListener('visibilitychange', vis);
    return () => {
      clearInterval(iv);
      document.removeEventListener('visibilitychange', vis);
    };
  });

  function pickFromOverview(src) {
    selected = [src];
    level = 'warning';
    win = '24h';
    queueMicrotask(() => document.getElementById('lg-viewer')?.scrollIntoView({ behavior: 'smooth', block: 'start' }));
  }

  const exportHref = $derived(base + '/export?' + params({ ...filters(), limit: 0 }));
  const nErr = $derived(entries.filter((e) => e.p <= 3).length);
  const nWarn = $derived(entries.filter((e) => e.p === 4).length);
  const multi = $derived(selected.length > 1);

  function warnText(w) {
    return tl('lg.w.' + w.code, { src: labelOf(w.src), msg: w.msg || '' });
  }
</script>

{#if srcErr}
  <ErrorState title={errorText(srcErr, tl('lg.src.error'))} />
{:else if !sources}
  <Loading rows={4} />
{:else if !sources.length}
  <EmptyState icon="logs" title={tl('lg.src.empty')} detail={tl('lg.src.empty.d')} />
{:else}
  {#if admin}<Overview onpick={pickFromOverview} {utc} />{/if}

  <section class="viewer panel" id="lg-viewer" aria-label={tl('lg.title')}>
    <details class="srcs">
      <summary>
        <span class="strong">{tl('lg.src')}</span>
        <span class="small leise">{selected.length ? tl('lg.src.n', { n: selected.length }) : tl('lg.src.none')}</span>
        <span class="chips">
          {#each selected.slice(0, 4) as id (id)}<span class="chip">{labelOf(id)}</span>{/each}
          {#if selected.length > 4}<span class="chip">+{selected.length - 4}</span>{/if}
        </span>
      </summary>
      <div class="srcbox">
        <div class="srctools">
          <input class="input" type="search" placeholder={tl('lg.src.search')} aria-label={tl('lg.src.search')} bind:value={filter} />
          <button class="btn small ghost" type="button" disabled={!selected.length} onclick={() => (selected = [])}>{tl('lg.src.clear')}</button>
        </div>
        <div class="groups">
          {#each groups as grp (grp.g)}
            <fieldset>
              <legend>{tl('lg.src.g.' + grp.g)}</legend>
              {#each grp.items as s (s.id)}
                <label class="check"><input type="checkbox" checked={selected.includes(s.id)} onchange={() => toggle(s.id)} /> <span>{labelOf(s.id)}</span></label>
              {/each}
            </fieldset>
          {/each}
        </div>
      </div>
    </details>

    <div class="bar">
      <Segmented bind:value={win} label={tl('lg.win')} size="sm" options={[['1h', tl('lg.win.1h')], ['24h', tl('lg.win.24h')], ['7d', tl('lg.win.7d')], ['custom', tl('lg.win.custom')]]} />
      <select class="input" bind:value={level} aria-label={tl('lg.level')}>
        {#each ['debug', 'info', 'warning', 'error'] as l (l)}<option value={l}>{tl('lg.level.' + l)}</option>{/each}
      </select>
      <input class="input find" type="search" placeholder={tl('lg.search')} aria-label={tl('lg.search.label')} bind:value={textLive} />
      {#if hasJournal}
        <select class="input" bind:value={boot} aria-label={tl('lg.boot')}>
          {#each [['', 'lg.boot.all'], ['0', 'lg.boot.0'], ['-1', 'lg.boot.-1']] as [v, k] (v)}<option value={v}>{tl(k)}</option>{/each}
        </select>
      {/if}
    </div>
    {#if win === 'custom'}
      <div class="bar">
        <label class="small">{tl('lg.from')} <input class="input" type="datetime-local" bind:value={fromS} /></label>
        <label class="small">{tl('lg.to')} <input class="input" type="datetime-local" bind:value={toS} /></label>
      </div>
    {/if}

    <div class="bar tools">
      <label class="check"><input type="checkbox" bind:checked={follow} disabled={!!until} /> {tl('lg.follow')}</label>
      <label class="check"><input type="checkbox" bind:checked={wrap} /> {tl('lg.wrap')}</label>
      <label class="check"><input type="checkbox" bind:checked={mono} /> {tl('lg.mono')}</label>
      <Segmented bind:value={utc} label={tl('lg.tz')} size="sm" options={[[false, tl('lg.local')], [true, tl('lg.utc')]]} />
      <label class="small lim">{tl('lg.limit')}
        <select class="input" bind:value={limit}>{#each [200, 500, 1000, 2000, 5000] as n (n)}<option value={n}>{num(n)}</option>{/each}</select>
      </label>
      <span class="spacer"></span>
      <button class="btn small" type="button" onclick={load} disabled={busy}><Icon name="refresh" size={15} />{tl('lg.refresh')}</button>
      <a class="btn small" href={exportHref} download title={tl('lg.export.d')}><Icon name="file-text" size={15} />{tl('lg.export')}</a>
    </div>
    {#if until && follow}<p class="small leise">{tl('lg.follow.off')}</p>{/if}

    <div class="stats small leise" aria-live="polite">
      <span>{older ? tl('lg.shown.more', { n: num(entries.length) }) : tl('lg.shown', { n: num(entries.length) })}</span>
      {#if nErr}<span class="badge danger">{tl('lg.prio.3')}: {num(nErr)}</span>{/if}
      {#if nWarn}<span class="badge warn">{tl('lg.prio.4')}: {num(nWarn)}</span>{/if}
      <span class="spacer"></span>
      <span>{tl('lg.masked')}</span>
    </div>
    {#each warnings as w, i (i)}
      <p class="hinweis warn"><span></span><span class="text">{warnText(w)}</span><span></span></p>
    {/each}

    {#if err}
      <ErrorState title={errorText(err, tl('lg.error'))} onretry={load} />
    {:else if !selected.length}
      <p class="leise">{tl('lg.src.none')}</p>
    {:else if busy && !entries.length}
      <Loading rows={8} />
    {:else if !entries.length}
      <EmptyState icon="logs" title={tl('lg.empty')} detail={tl('lg.empty.d')} />
    {:else if authOnly}
      <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
      <div class="scroll" bind:this={box} tabindex="0" role="region" aria-label={tl('lg.src.auth')}>
        <table class="table auth">
          <thead>
            <tr><th>{tl('lg.col.time')}</th><th>{tl('lg.col.result')}</th><th>{tl('lg.col.user')}</th><th>{tl('lg.col.ip')}</th><th>{tl('lg.col.via')}</th><th>{tl('lg.col.method')}</th></tr>
          </thead>
          <tbody>
            {#each [...entries].reverse() as e, i (e.t + ':' + i)}
              <tr class:fail={e.auth && !e.auth.ok}>
                <td class="num"><time datetime={new Date(e.t).toISOString()}>{stamp(e.t, utc)}</time></td>
                <td>{#if e.auth?.ok}<span class="badge ok">{tl('lg.auth.ok')}</span>{:else}<span class="badge warn">{tl('lg.auth.fail')}</span>{/if}</td>
                <td>{#each splitHits(e.auth?.user || '', text) as p}{#if p.hit}<mark>{p.t}</mark>{:else}{p.t}{/if}{/each}</td>
                <td class="mono">{e.auth?.ip || '–'}</td>
                <td>{tl('lg.auth.via.' + (e.auth?.via || 'portal'))}</td>
                <td>{e.auth?.method || ''}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
      {#if older}<button class="btn" type="button" onclick={loadOlder} disabled={busy}>{tl('lg.older')}</button>{/if}
    {:else}
      {#if older}<button class="btn" type="button" onclick={loadOlder} disabled={busy}>{tl('lg.older')}</button>{/if}
      <!-- Scrollable output must be reachable by keyboard (WCAG 2.1.1). -->
      <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
      <ol class="log" class:wrap class:mono bind:this={box} tabindex="0" aria-label={tl('lg.title')}>
        {#each entries as e, i (e.t + ':' + i)}
          <li class={levelClass(e.p)}>
            <time datetime={new Date(e.t).toISOString()} title={stamp(e.t, utc, true)}>{stamp(e.t, utc)}</time>
            <span class="lv" title={tl('lg.prio.' + e.p)}>{e.p <= 5 ? tl('lg.prio.' + e.p) : ''}</span>
            <span class="m">
              {#if multi}<span class="sr">{labelOf(e.src)}</span>{/if}
              {#if e.ident}<span class="id">{e.ident}{e.pid ? `[${e.pid}]` : ''}</span>{/if}
              {#each splitHits(e.msg, text) as p}{#if p.hit}<mark>{p.t}</mark>{:else}{p.t}{/if}{/each}
            </span>
          </li>
        {/each}
      </ol>
    {/if}
  </section>
{/if}

<style>
  .viewer {
    display: grid;
    gap: var(--a-3);
    padding: var(--a-4);
    min-width: 0;
  }
  .srcs summary {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: var(--a-3);
    cursor: pointer;
    min-height: 32px;
  }
  .chips {
    display: flex;
    gap: var(--a-2);
    flex-wrap: wrap;
  }
  .chip {
    padding: 1px 8px;
    border-radius: 999px;
    background: var(--flaeche-3);
    font-size: 0.75rem;
  }
  .srcbox {
    display: grid;
    gap: var(--a-3);
    padding-top: var(--a-3);
  }
  .srctools {
    display: flex;
    gap: var(--a-3);
    flex-wrap: wrap;
  }
  .srctools .input {
    flex: 1;
    min-width: 12rem;
  }
  .groups {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(15rem, 1fr));
    gap: var(--a-3);
    max-height: 18rem;
    overflow: auto;
  }
  fieldset {
    margin: 0;
    padding: var(--a-2) var(--a-3);
    border: 1px solid var(--linie);
    border-radius: var(--r-md, 8px);
    display: grid;
    gap: 2px;
    align-content: start;
  }
  legend {
    padding: 0 4px;
    font-size: 0.75rem;
    font-weight: 650;
    color: var(--text-2);
  }
  .check {
    display: flex;
    gap: var(--a-2);
    align-items: center;
    font-size: 0.875rem;
    min-height: 28px;
    overflow-wrap: anywhere;
  }
  .bar {
    display: flex;
    gap: var(--a-3);
    align-items: center;
    flex-wrap: wrap;
  }
  .bar .input {
    width: auto;
    min-height: 34px;
  }
  .bar .find {
    flex: 1;
    min-width: 12rem;
  }
  .lim {
    display: flex;
    align-items: center;
    gap: var(--a-2);
  }
  .spacer {
    flex: 1;
  }
  .stats {
    display: flex;
    gap: var(--a-3);
    align-items: center;
    flex-wrap: wrap;
  }
  .log {
    list-style: none;
    margin: 0;
    padding: var(--a-2) 0;
    max-height: calc(100dvh - 330px);
    min-height: 260px;
    overflow: auto;
    background: #0f1318;
    color: #d7dee6;
    border-radius: var(--r-md, 8px);
    font-size: 12.5px;
    line-height: 1.5;
  }
  .log.mono {
    font-family: var(--mono);
  }
  .log li {
    display: grid;
    grid-template-columns: 20ch 9ch minmax(0, 1fr);
    gap: var(--a-3);
    padding: 1px var(--a-3);
    border-left: 3px solid transparent;
  }
  .log time,
  .lv {
    color: #8b97a5;
    white-space: nowrap;
  }
  .m {
    white-space: pre;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .log.wrap .m {
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .id {
    color: #8fb3ff;
    margin-right: 0.5em;
  }
  .sr {
    color: #b2a5ff;
    margin-right: 0.5em;
  }
  .sr::after {
    content: ' ·';
  }
  .log li.err {
    background: rgba(255, 110, 100, 0.12);
    border-left-color: #ff7d70;
  }
  .log li.err .lv {
    color: #ff9d93;
    font-weight: 700;
  }
  .log li.warn {
    background: rgba(240, 181, 80, 0.1);
    border-left-color: #efb550;
  }
  .log li.warn .lv {
    color: #f3c470;
    font-weight: 700;
  }
  .log li.debug {
    opacity: 0.6;
  }
  .log :global(mark),
  .auth :global(mark) {
    background: #ffd54a;
    color: #1b1b1b;
    border-radius: 2px;
    padding: 0 1px;
  }
  .scroll {
    overflow: auto;
    max-height: calc(100dvh - 330px);
  }
  .auth tr.fail td {
    background: color-mix(in srgb, var(--warn, #efb550) 12%, transparent);
  }
  .mono {
    font-family: var(--mono);
  }
  @media (max-width: 720px) {
    .log li {
      grid-template-columns: minmax(0, 1fr);
      gap: 0;
      padding-block: 3px;
    }
    .lv {
      display: none;
    }
    .log {
      max-height: calc(100dvh - 260px);
    }
  }
</style>
