<script>
  // Update history (/api/chronik/updates): what was installed when, and how
  // old the version was at that moment.
  import PageHeader from '../components/PageHeader.svelte';
  import Segmented from '../components/Segmented.svelte';
  import Balken from '../components/Balken.svelte';
  import Loading from '../components/Loading.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import ChronikFehlt from '../components/ChronikFehlt.svelte';
  import { chronikDaten } from '../lib/chronik.svelte.js';
  import { tc } from '../lib/texte-chronik.js';
  import { t, locale } from '../lib/i18n.svelte.js';
  import { errorText } from '../lib/state.svelte.js';
  import { num, dateTime } from '../lib/format.js';
  import { useRouter, qget } from '../lib/router.svelte.js';

  const router = useRouter();
  const LIMIT = 2000;
  const TAGE = { 30: 30, 90: 90, 365: 365, alle: 0 };

  let zeitraum = $state('365');
  let art = $state(['package', 'app'].includes(qget(router.query, 'kind', 'art')) ? qget(router.query, 'kind', 'art') : ['paket'].includes(router.query.get('art')) ? 'package' : 'alle');
  let wie = $state('alle');
  let suche = $state('');
  let zeigen = $state(50);

  const daten = chronikDaten(() => {
    const q = new URLSearchParams({ limit: String(LIMIT) });
    if (TAGE[zeitraum]) q.set('from', String(Math.floor(Date.now() / 86400000 - TAGE[zeitraum]) * 86400));
    return '/api/chronik/updates?' + q;
  }, () => 300_000);

  const alle = $derived(daten.data?.entries || []);
  const gefiltert = $derived(art !== 'alle' || wie !== 'alle' || suche.trim() !== '');
  const liste = $derived.by(() => {
    const s = suche.trim().toLowerCase();
    return alle.filter((e) => (art === 'alle' || (e.kind === 'package' ? 'paket' : e.kind) === art) && (wie === 'alle' || e.auto === (wie === 'auto')) && (!s || (e.name || '').toLowerCase().includes(s)));
  });
  const verzug = (e) => (e.delay_s != null ? e.delay_s : e.published ? Math.max(0, e.t - e.published) : null);
  const median = (v) => {
    if (!v.length) return 0;
    const s = [...v].sort((a, b) => a - b);
    return s.length % 2 ? s[(s.length - 1) / 2] : (s[s.length / 2 - 1] + s[s.length / 2]) / 2;
  };
  const monatVon = (unix) => {
    const d = new Date(unix * 1000);
    return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}`;
  };

  // without a filter the service's numbers (they cover everything), with a
  // filter the numbers of the entries shown
  const statistik = $derived.by(() => {
    const s = daten.data?.statistics;
    if (!gefiltert && s) return { anzahl: s.count, median: s.delay_median_s, max: s.delay_max_s, monate: (s.per_month || []).map((x) => ({ monat: x.month, anzahl: x.count, verzug_median_s: x.delay_median_s })).sort((a, b) => a.monat.localeCompare(b.monat)) };
    const alleV = liste.map(verzug).filter((v) => v);
    const m = new Map();
    for (const e of liste) {
      const k = monatVon(e.t);
      const x = m.get(k) || { monat: k, anzahl: 0, v: [] };
      x.anzahl++;
      if (verzug(e)) x.v.push(verzug(e));
      m.set(k, x);
    }
    return { anzahl: liste.length, median: median(alleV), max: Math.max(0, ...alleV), monate: [...m.values()].sort((a, b) => a.monat.localeCompare(b.monat)).map((x) => ({ monat: x.monat, anzahl: x.anzahl, verzug_median_s: median(x.v) })) };
  });

  // the last 12 months at most, without gaps
  const monate = $derived.by(() => {
    const m = statistik.monate;
    if (!m.length) return [];
    const nach = new Map(m.map((x) => [x.monat, x]));
    const out = [];
    let [j, mo] = m[0].monat.split('-').map(Number);
    const ende = monatVon(Date.now() / 1000);
    for (let i = 0; i < 240; i++) {
      const k = `${j}-${String(mo).padStart(2, '0')}`;
      out.push(nach.get(k) || { monat: k, anzahl: 0, verzug_median_s: 0 });
      if (k >= ende) break;
      if (++mo > 12) {
        mo = 1;
        j++;
      }
    }
    return out.slice(-13);
  });
  // the first month and every January carry the year
  const kurz = (m, i) => monatText(m.monat, i === 0 || m.monat.endsWith('-01') ? { month: 'short', year: '2-digit' } : { month: 'short' });
  const monatText = (k, o) => {
    const [j, m] = k.split('-').map(Number);
    return new Date(j, m - 1, 1).toLocaleDateString(locale(), o);
  };

  function dauer(s) {
    if (s == null) return '–';
    if (s < 3600) return tc('u.minuten', { n: num(Math.max(1, s / 60)) });
    if (s < 48 * 3600) return tc('u.stunden', { n: num(s / 3600) });
    return tc('u.tageLang', { n: Math.round(s / 86400) });
  }
  const aktion = (a) => {
    const k = 'u.a.' + String(a || '').toLowerCase();
    return tc(k) === k ? a || '' : tc(k);
  };
  const tag = (unix) => (unix ? new Date(unix * 1000).toLocaleDateString(locale(), { dateStyle: 'medium' }) : '–');

  $effect(() => {
    zeitraum, art, wie, suche;
    zeigen = 50;
  });
</script>

<div class="page">
  <PageHeader title={t('nav.updatehistory')} intro={tc('u.intro')}>
    <Segmented bind:value={zeitraum} label={tc('u.zeitraum')} options={Object.keys(TAGE).map((k) => [k, tc('u.r.' + k)])} />
  </PageHeader>

  {#if daten.loading}
    <Loading rows={6} />
  {:else if daten.data?.available === false}
    <ChronikFehlt grund={daten.data.reason} folge={tc('fehlt.updates')} />
  {:else if !daten.data}
    <ErrorState title={tc('fehler.laden')} detail={errorText(daten.error)} onretry={() => daten.reload()} />
  {:else}
    <div class="filter">
      <Segmented bind:value={art} label={tc('u.art')} options={[['alle', tc('u.art.alle')], ['paket', tc('u.art.paket')], ['app', tc('u.art.app')]]} />
      <Segmented bind:value={wie} label={tc('u.wie')} options={[['alle', tc('u.wie.alle')], ['auto', tc('u.wie.auto')], ['hand', tc('u.wie.hand')]]} />
      <input class="input" type="search" bind:value={suche} placeholder={tc('u.suche')} aria-label={tc('u.suche')} />
    </div>

    <dl class="stat">
      <div class="gruppe"><dt>{tc('u.anzahl')}</dt><dd class="messwert">{num(statistik.anzahl)}</dd></div>
      <div class="gruppe"><dt>{tc('u.median')}</dt><dd class="messwert">{statistik.median ? dauer(statistik.median) : '–'}</dd><dd class="leise small">{tc('u.median.d')}</dd></div>
      <div class="gruppe"><dt>{tc('u.max')}</dt><dd class="messwert">{statistik.max ? dauer(statistik.max) : '–'}</dd></div>
    </dl>

    {#if monate.length}
      <div class="bilder">
        <section class="gruppe bild" aria-labelledby="um-a">
          <h2 class="abschnittstitel" id="um-a">{tc('u.monat.anzahl')}</h2>
          <Balken ganz namen={monate.map(kurz)} titel={monate.map((m) => monatText(m.monat, { month: 'long', year: 'numeric' }))}
            reihen={[{ name: tc('u.anzahl'), values: monate.map((m) => m.anzahl), farbe: '--kurve-1' }]} format={(v) => num(v)} label={tc('u.monat.anzahl')} />
        </section>
        <section class="gruppe bild" aria-labelledby="um-v">
          <h2 class="abschnittstitel" id="um-v">{tc('u.monat.verzug')}</h2>
          <Balken namen={monate.map(kurz)} titel={monate.map((m) => monatText(m.monat, { month: 'long', year: 'numeric' }))}
            reihen={[{ name: tc('u.monat.verzugName'), values: monate.map((m) => m.verzug_median_s / 86400), farbe: '--kurve-2' }]}
            format={(v) => tc('u.tage', { v: num(v, 1) })} achse={(v) => num(v, v % 1 ? 1 : 0)} label={tc('u.monat.verzug')} />
        </section>
      </div>
    {/if}

    <section class="abschnitt" aria-labelledby="ul-t">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="ul-t">{tc('u.liste')}</h2></div>
      {#if liste.length}
        <div class="gruppe">
          <table class="table verlauf">
            <thead><tr><th scope="col">{tc('u.wann')}</th><th scope="col">{tc('u.was')}</th><th scope="col">{tc('u.version')}</th><th scope="col">{tc('u.veroeffentlicht')}</th><th scope="col">{tc('u.verzug')}</th><th scope="col">{tc('u.auto')}</th></tr></thead>
            <tbody>
              {#each liste.slice(0, zeigen) as e, i (e.t + ':' + e.kind + ':' + e.name + ':' + i)}
                <tr>
                  <td class="num wann">{dateTime(e.t)}</td>
                  <td class="was">
                    <b>{e.name}</b>
                    <span class="etikett {e.kind === 'app' ? 'blau' : ''}">{tc(e.kind === 'app' ? 'u.app' : 'u.paket')}</span>
                    <span class="leise small">{aktion(e.action)}</span>
                    {#if e.result && e.result !== 'ok'}<span class="etikett {e.result === 'reported_only' ? 'warn' : 'fehler'}">{tc('u.e.' + ({ reported_only: 'nur_gemeldet', error: 'fehler', rolled_back: 'zurueckgerollt' }[e.result] || e.result))}</span>{/if}
                  </td>
                  <td class="kennung version" data-titel={tc('u.version')}>{#if e.old && e.new}<span>{e.old}</span> <span aria-hidden="true">→</span><span class="sr-only">→</span> <b>{e.new}</b>{:else}{e.new || e.old || '–'}{/if}</td>
                  <td class="num" data-titel={tc('u.veroeffentlicht')}>{tag(e.published)}</td>
                  <td class="num nowrap" data-titel={tc('u.verzug')}>{e.published || e.delay_s ? dauer(verzug(e)) : '–'}</td>
                  <td data-titel={tc('u.auto')}>{e.auto ? tc('u.ja') : tc('u.nein')}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
        {#if liste.length > zeigen}<div><button class="btn" type="button" onclick={() => (zeigen += 100)}>{tc('u.mehr', { n: num(liste.length - zeigen) })}</button></div>{/if}
      {:else}
        <EmptyState icon="clock" title={tc('u.leer')} detail={tc('u.leer.d')} />
      {/if}
      {#if daten.data.statistics?.count > alle.length && alle.length}<p class="leise small">{tc(gefiltert ? 'u.gekuerzt.filter' : 'u.gekuerzt', { n: num(alle.length) })}</p>{/if}
      <p class="leise small">{tc('u.erkl')}</p>
    </section>
  {/if}
</div>

<style>
  .filter {
    display: flex;
    flex-wrap: wrap;
    gap: var(--a-3);
    align-items: center;
  }
  .filter .input {
    flex: 1 1 200px;
    max-width: 320px;
  }
  .stat {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: var(--a-4);
    margin: 0;
  }
  .stat > div {
    display: grid;
    gap: 4px;
    align-content: start;
    padding: var(--a-4) var(--a-5);
  }
  dt {
    color: var(--text-3);
    font-size: var(--t-sm);
  }
  dd {
    margin: 0;
  }
  .stat .messwert {
    font-size: 2rem;
  }
  .bilder {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: var(--a-5);
  }
  .bild {
    display: grid;
    gap: var(--a-3);
    padding: var(--a-4) var(--a-5);
    overflow: visible;
  }
  .was b {
    margin-right: var(--a-2);
    overflow-wrap: anywhere;
  }
  .was span {
    margin-right: var(--a-2);
  }
  .version {
    overflow-wrap: anywhere;
    font-size: var(--t-sm);
  }
  .wann,
  .nowrap {
    white-space: nowrap;
  }
  p {
    margin: 0;
  }
  @container (max-width: 1023px) {
    .bilder {
      grid-template-columns: minmax(0, 1fr);
    }
  }
  @container (max-width: 760px) {
    .stat {
      grid-template-columns: minmax(0, 1fr);
    }
    .filter .input {
      max-width: none;
    }
    .verlauf,
    .verlauf tbody {
      display: block;
    }
    .verlauf thead {
      display: none;
    }
    .verlauf tr {
      display: grid;
      gap: 2px;
      padding: var(--a-3) var(--a-4);
      border-bottom: 1px solid var(--linie);
    }
    .verlauf tr:last-child {
      border-bottom: 0;
    }
    .verlauf td {
      border: 0;
      padding: 0;
    }
    .verlauf .was {
      grid-row: 1;
    }
    .wann {
      color: var(--text-3);
      font-size: var(--t-sm);
    }
  }
</style>
