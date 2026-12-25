<script>
  import Icon from '../components/Icon.svelte';
  import PageHeader from '../components/PageHeader.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import Loading from '../components/Loading.svelte';
  import SnapshotBrowser from '../components/SnapshotBrowser.svelte';
  import SnapshotGroup from '../components/SnapshotGroup.svelte';
  import Faecher from '../components/Faecher.svelte';
  import { api } from '../lib/api.js';
  import { openJob } from '../lib/jobs.svelte.js';
  import { toast } from '../lib/state.svelte.js';
  import { resource } from '../lib/resource.svelte.js';
  import { errorText } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { tz } from '../lib/texte-zeitreise.js';
  import { relTime, dateTime } from '../lib/format.js';
  import { useRouter, qget } from '../lib/router.svelte.js';
  const router = useRouter();

  // ?changes=1: administrators get the short summary of every point in time
  const sn = resource('/api/snapshots?changes=1', { interval: 60_000 });
  const d = $derived(sn.data);
  let brOpen = $state(false);
  let brSnap = $state('');
  let brTime = $state(0);
  let brStart = $state('');
  // from the file explorer: ?share=…&path=… opens the newest snapshot of this share at the folder
  let ausExplorer = '';
  $effect(() => {
    const f = qget(router.query, 'share', 'freigabe');
    const p = (qget(router.query, 'path', 'pfad') || '').replace(/^\/+|\/+$/g, '');
    const key = f + '|' + p;
    if (!f || !d?.groups || key === ausExplorer) return;
    const g = d.groups.find((x) => x.name === f);
    if (!g?.snapshots?.length) return;
    ausExplorer = key;
    browse({ snapshot: g.snapshots[0].name, time: g.snapshots[0].time, start: p });
  });
  function browse({ snapshot, time, start = '' }) {
    brStart = start;
    brSnap = snapshot;
    brTime = time;
    brOpen = true;
  }

  // while the changes are being evaluated the progress is polled faster
  const evaluating = $derived(!!d?.groups?.some((g) => g.changes?.running));
  $effect(() => {
    if (!evaluating) return;
    const id = setInterval(() => {
      if (document.visibilityState === 'visible') sn.reload();
    }, 3000);
    return () => clearInterval(id);
  });

  let busy = $state('');
  async function snapNow(g) {
    busy = g;
    try {
      const r = await api('/api/snapshots/create', { method: 'POST', body: { name: g } });
      toast(t('snap.created', { n: r.target }));
      sn.reload();
    } catch (e) {
      toast(e.message, 'error', 10000);
    } finally {
      busy = '';
    }
  }
  async function btrbk() {
    try {
      const r = await api('/api/snapshots/btrbk', { method: 'POST', body: {} });
      openJob(r, 'btrbk run');
    } catch (e) {
      toast(e.message, 'error', 10000);
    }
  }

  const retention = $derived.by(() => {
    const r = d?.retention || '';
    const m = Object.fromEntries([...r.matchAll(/(\d+)\s*([hdwmy])/g)].map((x) => [x[2], x[1]]));
    return m.h || m.d || m.w || m.m ? t('snap.retention.d', { h: m.h || 0, d: m.d || 0, w: m.w || 0, m: m.m || 0 }) : r;
  });
</script>

<div class="page">
  <PageHeader title={t('nav.snapshots')} intro={tz('tz.intro')}>
    <button class="btn small" type="button" onclick={() => sn.reload()}><Icon name="refresh" size={15} />{t('common.refresh')}</button>
    {#if d?.available}
      <button class="btn small primary" type="button" onclick={btrbk}><Icon name="snapshots" size={15} />{t('snap.btrbk')}</button>
    {/if}
  </PageHeader>

  {#if sn.loading}
    <Loading rows={6} />
  {:else if sn.error}
    <ErrorState title={errorText(sn.error, t('snap.title'))} onretry={() => sn.reload()} />
  {:else if !d.available}
    <ErrorState title={t('snap.unavailable')} detail={d.error} onretry={() => sn.reload()} />
  {:else}
    <section class="panel summary" aria-label={tz('tz.summary')}>
      <div>
        <span class="big num">{d.total}</span>
        <span class="muted">{t('snap.title')}</span>
        <span class="muted small">{t('snap.groups', { n: d.groups.length })}</span>
      </div>
      <dl>
        {#if retention}<div><dt>{t('snap.retention')}</dt><dd>{retention}</dd></div>{/if}
        {#if d.timer}
          <div>
            <dt>{t('snap.timer')}</dt>
            <dd>
              {#if !d.timer.found}
                <span class="badge warn">{t('snap.timer.missing', { u: d.timer.unit })}</span>
              {:else if d.timer.active !== 'active'}
                <span class="badge warn">{t('snap.timer.inactive', { u: d.timer.unit })}</span>
              {:else}
                <span title={dateTime(d.timer.last)}>{t('snap.last', { t: relTime(d.timer.last) })}</span>,
                <span title={dateTime(d.timer.next)}>{t('snap.next', { t: relTime(d.timer.next) })}</span>
              {/if}
            </dd>
          </div>
        {/if}
        <div><dt>{t('snap.dir')}</dt><dd><code>{d.dir}</code></dd></div>
      </dl>
    </section>

    {#if !d.groups.length}
      <EmptyState icon="snapshots" title={t('snap.empty')} detail={t('snap.empty.d')} />
    {:else}
      <div class="groups">
        {#each d.groups as g (g.name)}
          <SnapshotGroup {g} {d} busy={busy === g.name} onbrowse={browse} onsnap={snapNow} onreload={() => sn.reload()} />
        {/each}
      </div>
      {#if d.unknown?.length}
        <p class="muted small">{t('snap.unknown', { l: d.unknown.join(', ') })}</p>
      {/if}
      <details class="faecher">
        <summary class="small">{t('fach.titel')}</summary>
        <div class="gruppe" style="padding: var(--a-6)">
          <Faecher zeiten={d.groups.flatMap((g) => (g.snapshots || []).map((x) => x.time))} aufbewahrung={d.retention} />
        </div>
      </details>
      <p class="hint small muted"><Icon name="info" size={15} />{t('snap.restore', { d: d.dir })}</p>
    {/if}
  {/if}
</div>

<SnapshotBrowser bind:open={brOpen} snapshot={brSnap} time={brTime} start={brStart} />

<style>
  .summary {
    display: flex;
    gap: var(--sp-6);
    flex-wrap: wrap;
    align-items: center;
  }
  .summary > div:first-child {
    display: grid;
  }
  .big {
    font-size: var(--fs-2xl);
    font-weight: 700;
    line-height: 1.1;
  }
  dl {
    margin: 0;
    display: grid;
    gap: var(--sp-1);
    font-size: var(--fs-sm);
  }
  dl div {
    display: flex;
    gap: var(--sp-3);
    flex-wrap: wrap;
  }
  dt {
    color: var(--muted);
    min-width: 9em;
  }
  dd {
    margin: 0;
  }
  .hint {
    display: flex;
    gap: var(--sp-2);
    align-items: flex-start;
    margin: 0;
    max-width: 90ch;
  }
  .hint :global(svg) {
    flex: none;
    margin-top: 2px;
  }
  .groups {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: var(--sp-4);
  }
  .faecher summary {
    cursor: pointer;
    color: var(--accent);
    margin-bottom: var(--sp-2);
  }
</style>
