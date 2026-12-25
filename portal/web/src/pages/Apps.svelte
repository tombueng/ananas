<script>
  import Icon from '../components/Icon.svelte';
  import PageHeader from '../components/PageHeader.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import Loading from '../components/Loading.svelte';
  import Fortschritt from '../components/Fortschritt.svelte';
  import { jobFuerApp, jobsState } from '../lib/jobs.svelte.js';
  import Segmented from '../components/Segmented.svelte';
  import { lage } from '../lib/lage.svelte.js';
  import { resource } from '../lib/resource.svelte.js';
  import { t, i18n } from '../lib/i18n.svelte.js';
  import { expandHost } from '../lib/format.js';
  import { errorText } from '../lib/state.svelte.js';

  const apps = resource('/api/apps', { interval: 30_000 });
  let q = $state('');
  let cat = $state('');

  const list = $derived(apps.data?.apps || []);
  const cats = $derived([...new Set(list.map((a) => a.category || 'other'))]);
  const shown = $derived(
    list.filter((a) => {
      if (cat && (a.category || 'other') !== cat) return false;
      if (!q) return true;
      const s = (a.name + ' ' + a.description + ' ' + (a.description_en || '')).toLowerCase();
      return s.includes(q.toLowerCase());
    }),
  );
  const appIcon = { home: 'home', container: 'layers', settings: 'sliders', terminal: 'terminal', image: 'images', file: 'fileStack', 'file-text': 'fileStack', radio: 'radio', archive: 'archive' };
  // containers that belong to an app (same compose project or name prefix)
  function container(a) {
    const cs = lage.containers?.containers || [];
    const id = a.id.replace(/-.*$/, '');
    return cs.filter((c) => c.project === a.id || c.project === id || c.name === a.id || c.name.startsWith(id + '_') || c.name.startsWith(id + '-'));
  }
  const desc = (a) => (i18n.lang === 'en' && a.description_en ? a.description_en : a.description);
  const catLabel = (c) => {
    const k = 'apps.cat.' + c;
    const v = t(k);
    return v === k ? c : v;
  };
</script>

<div class="page">
  <PageHeader title={t('apps.title')} intro={t('apps.intro')}>
    <a class="btn small" href="/containers"><Icon name="containers" size={15} />{t('nav.containers')}</a>
    <a class="btn small primary" href="/catalog"><Icon name="plus" size={15} />{t('apps.katalog')}</a>
  </PageHeader>

  <div class="toolbar">
    <input class="input search" type="search" placeholder={t('apps.filter')} bind:value={q} aria-label={t('apps.filter')} />
    {#if cats.length > 1}
      <Segmented bind:value={cat} label={t('apps.kategorie')} options={[['', t('common.all')], ...cats.map((c) => [c, catLabel(c)])]} />
    {/if}
  </div>

  {#if apps.loading}
    <Loading rows={4} />
  {:else if apps.error}
    <ErrorState title={errorText(apps.error, t('apps.title'))} onretry={() => apps.reload()} />
  {:else if !list.length}
    <EmptyState icon="apps" title={t('apps.empty')} detail={t('apps.empty.d')}>
      <a class="btn primary" href="/catalog">{t('apps.katalog')}</a>
    </EmptyState>
  {:else if !shown.length}
    <EmptyState icon="search" title={t('apps.nomatch')} />
  {:else}
    <div class="gruppe raster">
      {#each shown as a (a.id)}
        {@const cs = container(a)}
        {@const zl = a.health.state === 'up' ? 'ok' : a.health.state === 'down' ? 'warn' : 'aus'}
        {@const job = jobsState.list && jobFuerApp(a.id)}
        <article class="kachel">
          <div class="kopf">
            <span class="app-symbol gehaeuse"><Icon name={appIcon[a.icon] || a.icon} size={22} /><span class="led {zl}"></span></span>
            <div class="namen">
              <h2>{a.name}</h2>
              <span class="adresse kennung">{expandHost(a.url).replace(/^https?:\/\//, '').replace(/\/$/, '')}</span>
            </div>
            <a class="btn small" href={expandHost(a.url)} target="_blank" rel="noopener noreferrer" aria-label={t('apps.oeffnen', { a: a.name })}><Icon name="external" size={15} />{t('apps.open')}</a>
          </div>
          <p class="desc">{desc(a)}</p>
          {#if job}<div class="job"><Fortschritt {job} /></div>{/if}
          <div class="fuss">
            <span class="status {zl}" title={a.health.error || ''}>
              <span class="led {zl}" aria-hidden="true"></span>
              <span class="wort">{t('apps.' + a.health.state)}</span>
            </span>
            {#if a.health.state === 'up' && a.health.latency_ms != null}<span class="leise num">{t('apps.latency', { ms: a.health.latency_ms })}</span>{/if}
            {#if a.health.state === 'down' && a.health.error}<span class="fehler" title={a.health.error}>{a.health.error}</span>{/if}
            {#if cs.length}<a class="textlink rechts" href={'/containers?q=' + encodeURIComponent(cs[0].project || cs[0].name)}>{t('apps.container', { n: cs.length })}</a>{/if}
          </div>
        </article>
      {/each}
    </div>
    <div class="hinweis">
      <span class="led aus" aria-hidden="true"></span>
      <div><div class="titel">{t('apps.mehr')}</div><div class="text">{t('apps.mehr.d')}</div></div>
      <a class="btn small" href="/catalog">{t('apps.katalog')}</a>
    </div>
  {/if}
</div>

<style>
  .search {
    width: 260px;
    min-height: 36px;
  }
  .raster {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(320px, 1fr));
  }
  .kachel {
    display: grid;
    gap: var(--a-3);
    align-content: start;
    padding: var(--a-5);
    border-right: 1px solid var(--linie);
    border-bottom: 1px solid var(--linie);
    margin: 0 -1px -1px 0;
  }
  .kopf {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto;
    gap: 14px;
    align-items: center;
  }
  .namen {
    min-width: 0;
  }
  h2 {
    font-stretch: 104%;
    font-size: 1.0625rem;
    font-weight: 620;
  }
  .adresse {
    display: block;
    font-size: var(--t-sm);
    color: var(--text-3);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .job {
    margin: var(--a-2) 0;
  }
  .desc {
    margin: 0;
    color: var(--text-2);
    font-size: 0.9375rem;
  }
  .fuss {
    display: flex;
    align-items: center;
    gap: 6px var(--a-4);
    flex-wrap: wrap;
    font-size: var(--t-sm);
  }
  .fuss .fehler {
    color: var(--text-3);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    max-width: 100%;
  }
  .rechts {
    margin-left: auto;
  }
  @container (max-width: 1023px) {
    .search {
      width: 100%;
    }
    .raster {
      grid-template-columns: 1fr;
    }
  }
</style>
