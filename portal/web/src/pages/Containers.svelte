<script>
  import Icon from '../components/Icon.svelte';
  import PageHeader from '../components/PageHeader.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import Loading from '../components/Loading.svelte';
  import Dialog from '../components/Dialog.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { toast, errorText } from '../lib/state.svelte.js';
  import { useRouter } from '../lib/router.svelte.js';
  const router = useRouter();
  import { openJob } from '../lib/jobs.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { expandHost, relTime } from '../lib/format.js';
  import Segmented from '../components/Segmented.svelte';

  const cts = resource('/api/containers', { interval: 10_000 });
  const apps = resource('/api/apps');
  let q = $state(router.query.get('q') || '');
  let filter = $state('all');
  let pending = $state({});

  const dockge = $derived(apps.data?.apps?.find((a) => a.id === 'dockge'));
  const list = $derived(cts.data?.containers || []);
  const shown = $derived(
    list.filter((c) => {
      if (filter === 'running' && c.state !== 'running') return false;
      if (filter === 'stopped' && c.state === 'running') return false;
      if (!q) return true;
      return (c.name + ' ' + c.image + ' ' + (c.project || '')).toLowerCase().includes(q.toLowerCase());
    }),
  );
  const stk = resource('/api/stacks', { interval: 15_000 });
  // newer images in the registry (checked by the server every few hours)
  const img = resource('/api/updates/images', { interval: 60_000 });
  const imgVon = $derived(Object.fromEntries((img.data?.containers || []).map((x) => [x.container, x])));
  const imgStapel = $derived(Object.fromEntries((img.data?.stacks || []).map((x) => [x.name, x])));
  let prueft = $state(false);
  async function updatesPruefen() {
    prueft = true;
    try {
      await api('/api/updates/images/check', { method: 'POST', body: {} });
      for (let i = 0; i < 30; i++) {
        await new Promise((r) => setTimeout(r, 2000));
        await img.reload();
        if (!img.data?.checking) break;
      }
      const n = img.data?.counts?.update || 0;
      toast(n ? t('img.gefunden', { n }) : t('img.aktuell'));
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      prueft = false;
    }
  }
  const shownIds = $derived(new Set(shown.map((c) => c.id)));
  // Stacks = folders with a compose file (also those that are down); the rest is grouped by project label.
  const groups = $derived.by(() => {
    if (stk.data?.available) {
      const out = [];
      for (const st of stk.data.stacks) {
        const items = st.containers.filter((c) => shownIds.has(c.id)).map((c) => shown.find((x) => x.id === c.id));
        if (items.length || (!q && filter !== 'running')) out.push([st.name, items, st]);
      }
      const loose = (stk.data.loose || []).filter((c) => shownIds.has(c.id)).map((c) => shown.find((x) => x.id === c.id));
      if (loose.length) out.push(['', loose, null]);
      return out;
    }
    const m = new Map();
    for (const c of shown) {
      const k = c.project || '';
      if (!m.has(k)) m.set(k, []);
      m.get(k).push(c);
    }
    return [...m.entries()].map(([k, v]) => [k, v, null]).sort((a, b) => (a[0] === '' ? 1 : b[0] === '' ? -1 : a[0].localeCompare(b[0])));
  });

  let stackBusy = $state('');
  async function stackAct(st, action) {
    const needConfirm = { down: 'danger', restart: '', update: '' };
    if (action in needConfirm) {
      const ok = await confirm({
        title: t('stk.' + action + '.q', { s: st.name }),
        detail: t('stk.' + action + '.d', { n: st.containers.length }),
        items: st.containers.map((c) => c.name),
        confirmLabel: t('stk.' + action),
        danger: action === 'down',
      });
      if (!ok) return;
    }
    stackBusy = st.name;
    try {
      const r = await api(`/api/stacks/${encodeURIComponent(st.name)}/${action}`, { method: 'POST' });
      openJob(r, t('stk.job', { s: st.name, a: t('stk.' + action) }));
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      stackBusy = '';
      setTimeout(() => {
        cts.reload();
        stk.reload();
      }, 1500);
    }
  }

  async function act(c, action) {
    if (action !== 'start') {
      const ok = await confirm({
        title: t('ct.confirm.' + action, { c: c.name }),
        detail: t('ct.confirm.' + action + '.d'),
        confirmLabel: t('ct.' + action),
        danger: action === 'stop',
      });
      if (!ok) return;
    }
    pending = { ...pending, [c.id]: action };
    try {
      await api(`/api/containers/${encodeURIComponent(c.name)}/${action}`, { method: 'POST' });
      toast(t('ct.done.' + action, { c: c.name }));
      await cts.reload();
    } catch (err) {
      toast(err.message, 'error', 8000);
    } finally {
      const { [c.id]: _, ...rest } = pending;
      pending = rest;
    }
  }

  // ---- logs ----
  let logOpen = $state(false);
  let logCt = $state(null);
  let logLines = $state([]);
  let logErr = $state('');
  let logTail = $state(200);
  let logFollow = $state(false);
  let logBusy = $state(false);
  let pre = $state();

  async function loadLogs() {
    if (!logCt) return;
    logBusy = true;
    try {
      const d = await api(`/api/containers/${encodeURIComponent(logCt.name)}/logs?tail=${logTail}`);
      logLines = d.lines;
      logErr = '';
      queueMicrotask(() => pre && (pre.scrollTop = pre.scrollHeight));
    } catch (err) {
      logErr = err.message;
    } finally {
      logBusy = false;
    }
  }
  function openLogs(c) {
    logCt = c;
    logLines = [];
    logErr = '';
    logOpen = true;
    loadLogs();
  }
  $effect(() => {
    if (!logOpen || !logFollow) return;
    const iv = setInterval(loadLogs, 5000);
    return () => clearInterval(iv);
  });
  async function copyLogs() {
    try {
      await navigator.clipboard.writeText(logLines.join('\n'));
      toast(t('common.copied'));
    } catch {}
  }
  function led(c) {
    if (c.health === 'unhealthy') return 'fehler';
    if (c.state === 'running') return c.health === 'starting' ? 'blau' : 'ok';
    if (c.state === 'restarting') return 'warn';
    return 'aus';
  }
  function stapelLed(items, st) {
    if (items.some((c) => c.health === 'unhealthy' || c.state === 'restarting')) return 'warn';
    const an = items.filter((c) => c.state === 'running').length;
    if (!items.length) return 'aus';
    return an === items.length ? 'ok' : an ? 'warn' : 'aus';
  }
</script>

<div class="page">
  <PageHeader title={t('ct.title')} intro={t('ct.intro')}>
    <a class="btn small" href="/apps"><Icon name="apps" size={15} />{t('nav.apps')}</a>
    {#if dockge}
      <a class="btn small" href={expandHost(dockge.url)} target="_blank" rel="noopener noreferrer"><Icon name="external" size={15} />{t('ct.openDockge')}</a>
    {/if}
  </PageHeader>

  <div class="toolbar">
    <input class="input search" type="search" placeholder={t('ct.filterText')} bind:value={q} aria-label={t('ct.filterText')} />
    <Segmented bind:value={filter} label="Filter" options={[['all', t('common.all')], ['running', t('ct.filter.running')], ['stopped', t('ct.filter.stopped')]]} />
    <span class="spacer"></span>
    <span class="leise small num">{t('ct.zaehler', { r: list.filter((c) => c.state === 'running').length, n: list.length, s: groups.filter((g) => g[0]).length })}</span>
    {#if img.data?.available}
      <button class="btn small" type="button" disabled={prueft || img.data.checking} onclick={updatesPruefen} title={img.data.last_check ? t('img.zuletzt', { t: relTime(img.data.last_check) }) : ''}>
        <Icon name="package" size={15} />{prueft || img.data.checking ? t('img.prueft') : img.data.counts?.update ? t('img.anzahl', { n: img.data.counts.update }) : t('img.pruefen')}
      </button>
    {/if}
    <button class="btn small ghost" type="button" onclick={() => cts.reload()}><Icon name="refresh" size={15} />{t('common.refresh')}</button>
  </div>

  {#if cts.loading}
    <Loading rows={6} />
  {:else if cts.error}
    <ErrorState title={errorText(cts.error, t('ct.title'))} onretry={() => cts.reload()} />
  {:else if !cts.data.available}
    <EmptyState icon="containers" title={t('ct.unavailable')} detail={`${t('ct.unavailable.d')}. ${cts.data.error || ''}`}>
      <button class="btn" type="button" onclick={() => cts.reload()}><Icon name="refresh" size={15} />{t('common.retry')}</button>
    </EmptyState>
  {:else if !list.length}
    <EmptyState icon="containers" title={t('ct.empty')} detail={t('ct.empty.d')}>
      <a class="btn primary" href="/catalog"><Icon name="package" size={15} />{t('nav.catalog')}</a>
    </EmptyState>
  {:else if !shown.length}
    <EmptyState icon="search" title={t('ct.nomatch')} />
  {:else}
    <div class="stapelliste">
      {#each groups as [project, items, st] (project)}
        {@const l = stapelLed(items, st)}
        <details class="gruppe stapel" open>
          <summary>
            <Icon name="chevron" size={16} />
            <span class="kopf">
              <span class="titel"><Icon name="layers" size={16} />{project || t('ct.noStack')}</span>
              {#if st}<span class="pfad" title={st.dir + '/' + st.file}>{st.dir}</span>{/if}
            </span>
            <span class="status {l}"><span class="led {l}" aria-hidden="true"></span><span class="wort num">{t('ct.laufen', { r: items.filter((c) => c.state === 'running').length, n: items.length })}</span>{#if imgStapel[project]?.updates}<span class="etikett blau">{t('img.stapel', { n: imgStapel[project].updates })}</span>{/if}</span>
            {#if st}
              <span class="stapel-akt">
                {#if !st.running}
                  <button class="btn small primary" type="button" disabled={stackBusy === st.name} onclick={(e) => { e.preventDefault(); stackAct(st, 'up'); }}><Icon name="play" size={14} /><span class="lbl">{t('stk.up')}</span></button>
                {:else}
                  <button class="btn small" type="button" disabled={stackBusy === st.name} onclick={(e) => { e.preventDefault(); stackAct(st, 'restart'); }}><Icon name="restart" size={14} /><span class="lbl">{t('stk.restart')}</span></button>
                  <button class="btn small ghost danger" type="button" disabled={stackBusy === st.name} onclick={(e) => { e.preventDefault(); stackAct(st, 'down'); }}><Icon name="stop" size={14} /><span class="lbl">{t('stk.down')}</span></button>
                {/if}
                <button class="btn small ghost" type="button" disabled={stackBusy === st.name} onclick={(e) => { e.preventDefault(); stackAct(st, 'update'); }} title={t('stk.update.h')}><Icon name="refresh" size={14} /><span class="lbl">{t('stk.update')}</span></button>
              </span>
            {:else}<span></span>{/if}
          </summary>
          {#if st && !items.length}
            <p class="leer-text">{t('stk.empty')}</p>
          {:else}
            <table class="table zeilen">
              <thead><tr><th scope="col">{t('ct.container')}</th><th scope="col">{t('ct.zustand')}</th><th scope="col">{t('ct.ports')}</th><th scope="col"><span class="sr-only">{t('ct.aktionen')}</span></th></tr></thead>
              <tbody>
                {#each items as c (c.id)}
                  {@const cl = led(c)}
                  <tr>
                    <td class="wer"><span class="name">{c.name}{#if imgVon[c.name]?.status === 'update'} <span class="etikett blau" title={t('img.seit', { t: relTime(imgVon[c.name].update_since) })}>{t('img.update')}</span>{/if}</span><span class="image" title={c.image}>{c.image}</span></td>
                    <td data-titel={t('ct.zustand')}>
                      <span class="status {cl}"><span class="led {cl}" aria-hidden="true"></span><span class="wort">{t('ct.state.' + c.state)}{c.health ? ', ' + t('ct.health.' + c.health) : ''}</span></span>
                      <span class="seit">{c.status}</span>
                    </td>
                    <td class="ports num" data-titel={t('ct.ports')}>{#each c.ports as p (p)}<span class="port">{p}</span>{:else}<span class="leise">{t('ct.intern')}</span>{/each}</td>
                    <td class="actions">
                      {#if pending[c.id]}
                        <span class="leise small" aria-live="polite">{t('common.loading')}</span>
                      {:else if c.state === 'running'}
                        <button class="btn small ghost" type="button" onclick={() => act(c, 'restart')} aria-label={`${t('ct.restart')}: ${c.name}`} title={t('ct.restart')}><Icon name="restart" size={15} /></button>
                        <button class="btn small ghost danger" type="button" onclick={() => act(c, 'stop')} aria-label={`${t('ct.stop')}: ${c.name}`} title={t('ct.stop')}><Icon name="stop" size={15} /></button>
                      {:else}
                        <button class="btn small" type="button" onclick={() => act(c, 'start')} aria-label={`${t('ct.start')}: ${c.name}`}><Icon name="play" size={15} />{t('ct.start')}</button>
                      {/if}
                      <button class="btn small ghost" type="button" onclick={() => openLogs(c)} aria-label={`${t('ct.logs')}: ${c.name}`}><Icon name="logs" size={15} /><span class="lbl">{t('ct.logs')}</span></button>
                    </td>
                  </tr>
                {/each}
              </tbody>
            </table>
          {/if}
        </details>
      {/each}
    </div>
  {/if}
</div>

<Dialog bind:open={logOpen} side wide title={t('ct.logs.title', { c: logCt?.name || '' })}>
  {#snippet headerExtra()}
    <label class="small muted tail">
      {t('ct.logs.lines')}
      <select class="input" bind:value={logTail} onchange={loadLogs}>
        {#each [100, 200, 500, 1000] as n (n)}<option value={n}>{n}</option>{/each}
      </select>
    </label>
  {/snippet}
  {#if logErr}
    <ErrorState title={logErr} onretry={loadLogs} />
  {:else if !logLines.length && !logBusy}
    <p class="muted">{t('ct.logs.empty')}</p>
  {:else}
 <!-- Scrollable output must be reachable by keyboard (WCAG 2.1.1). -->
    <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
    <pre class="log" bind:this={pre} tabindex="0" aria-label={t('ct.logs')}>{logLines.join('\n')}</pre>
  {/if}
  {#snippet footer()}
    <label class="follow small"><input type="checkbox" bind:checked={logFollow} />{t('ct.logs.follow')}</label>
    <span class="spacer"></span>
    <button class="btn" type="button" onclick={copyLogs}><Icon name="copy" size={15} />{t('common.copy')}</button>
    <button class="btn" type="button" onclick={loadLogs} disabled={logBusy}><Icon name="refresh" size={15} />{t('common.refresh')}</button>
  {/snippet}
</Dialog>

<style>
  .search {
    width: 260px;
    min-height: 36px;
  }
  .stapelliste {
    display: grid;
    gap: var(--a-3);
  }
  .stapel > summary {
    list-style: none;
    display: grid;
    grid-template-columns: 18px minmax(0, 1fr) auto auto;
    gap: var(--a-4);
    align-items: center;
    min-height: 60px;
    padding: 10px var(--a-4) 10px var(--a-5);
    cursor: pointer;
  }
  .stapel > summary::-webkit-details-marker {
    display: none;
  }
  .stapel > summary:hover {
    background: var(--flaeche-2);
  }
  .stapel > summary > :global(svg) {
    color: var(--text-3);
    transition: transform var(--bew-kurz) var(--kurve-aus);
  }
  .stapel[open] > summary > :global(svg) {
    transform: rotate(90deg);
  }
  .stapel[open] > summary {
    border-bottom: 1px solid var(--linie);
  }
  .kopf {
    display: grid;
    min-width: 0;
  }
  .kopf .titel {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    font-stretch: 104%;
    font-weight: 620;
  }
  .kopf .titel :global(svg) {
    color: var(--text-3);
  }
  .pfad {
    font-size: var(--t-sm);
    color: var(--text-3);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .stapel-akt {
    display: flex;
    gap: var(--a-1);
  }
  .leer-text {
    margin: 0;
    padding: var(--a-4) var(--a-5);
    color: var(--text-2);
  }
  .zeilen {
    table-layout: fixed;
  }
  .zeilen th {
    background: var(--flaeche-2);
  }
  .zeilen th:nth-child(1) {
    width: 40%;
  }
  .zeilen th:nth-child(2) {
    width: 24%;
  }
  .zeilen th:nth-child(3) {
    width: 18%;
  }
  .zeilen th:first-child,
  .zeilen td:first-child {
    padding-left: var(--a-6);
  }
  .wer {
    overflow: hidden;
  }
  .name {
    display: block;
    font-weight: 620;
  }
  .image {
    display: block;
    color: var(--text-3);
    font-size: var(--t-sm);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .seit {
    display: block;
    font-size: var(--t-sm);
    color: var(--text-3);
  }
  .ports {
    max-width: 200px;
  }
  .port {
    display: inline-block;
    margin: 2px 4px 2px 0;
    padding: 1px 7px;
    border-radius: 6px;
    background: var(--flaeche-3);
    font-size: var(--t-sm);
  }
  .actions {
    text-align: right;
    white-space: nowrap;
  }
  .log {
    margin: 0;
    height: 100%;
    min-height: 60vh;
    overflow: auto;
    padding: var(--a-4);
    background: var(--gehaeuse-3);
    color: #d5dbe1;
    border-radius: var(--r-gruppe);
    font: 12.5px/1.55 var(--schrift-code);
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .tail {
    display: flex;
    align-items: center;
    gap: var(--a-2);
  }
  .tail select {
    min-height: 32px;
    width: auto;
  }
  .follow {
    display: flex;
    align-items: center;
    gap: var(--a-2);
    font-weight: 560;
  }
  @container (max-width: 1100px) {
    .stapel > summary {
      grid-template-columns: 18px minmax(0, 1fr) auto;
    }
    .stapel-akt {
      grid-column: 2 / -1;
    }
    .lbl {
      display: none;
    }
  }
  @container (max-width: 1023px) {
    .search {
      width: 100%;
    }
    .zeilen thead {
      display: none;
    }
    .zeilen {
      table-layout: auto;
    }
    .zeilen,
    .zeilen tbody,
    .zeilen tr,
    .zeilen td {
      display: block;
    }
    .zeilen tr {
      position: relative;
      padding: 10px var(--a-4);
      border-top: 1px solid var(--linie);
    }
    .zeilen tr:first-child {
      border-top: 0;
    }
    .zeilen td,
    .zeilen td:first-child {
      border: 0;
      padding: 2px 0;
      text-align: left;
    }
    .zeilen td.actions {
      position: absolute;
      right: 6px;
      top: 6px;
    }
    .wer {
      max-width: calc(100% - 110px);
    }
    .ports {
      max-width: none;
    }
  }
</style>
