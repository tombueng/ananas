<script>
  // Performance history: processor, memory, network, drives, temperatures,
  // fill levels and the largest services from 1 hour to 1 year. The data
  // comes from the history service; without it the portal's own history of
  // the last 30 days is shown.
  import PageHeader from '../components/PageHeader.svelte';
  import Segmented from '../components/Segmented.svelte';
  import Icon from '../components/Icon.svelte';
  import Loading from '../components/Loading.svelte';
  import LeistungChronik from '../components/LeistungChronik.svelte';
  import LeistungAlt from '../components/LeistungAlt.svelte';
  import { chronikDaten } from '../lib/chronik.svelte.js';
  import { tc } from '../lib/texte-chronik.js';
  import { t } from '../lib/i18n.svelte.js';

  let bereich = $state('24h');
  const serien = chronikDaten('/api/chronik/series', () => 300_000);
  const da = $derived(serien.data && serien.data.available !== false && Array.isArray(serien.data.series));
  const optionen = $derived(['1h', '24h', '7d', '30d', ...(da || serien.loading ? ['1y'] : [])].map((k) => [k, tc('l.r.' + k)]));
  const wirksam = $derived(!da && bereich === '1y' ? '30d' : bereich);
</script>

<div class="page">
  <PageHeader title={t('nav.resources')} intro={tc('l.intro')}>
    <Segmented bind:value={bereich} label={tc('l.zeitraum')} options={optionen} />
    <a class="btn ghost small" href="/history-storage"><Icon name="database" size={16} />{tc('l.aufbewahrung')}</a>
  </PageHeader>

  {#if serien.loading}
    <Loading rows={6} />
  {:else if da}
    {#key bereich}
      <LeistungChronik {bereich} serien={serien.data.series} />
    {/key}
  {:else}
    {#if serien.data?.available === false}
      <div class="hinweis" role="status">
        <span class="led aus" aria-hidden="true"></span>
        <div><div class="titel">{tc('fehlt.titel')}</div><div class="text">{tc('fehlt.' + serien.data.reason)} {tc('fehlt.leistung')}</div></div>
        <span></span>
      </div>
    {/if}
    <LeistungAlt bereich={wirksam} />
  {/if}
</div>
