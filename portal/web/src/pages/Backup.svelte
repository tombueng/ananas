<script>
  // Backup. On top the outgoing jobs as the history service sees them
  // (/api/chronik/backups): what is happening, from where to where, since
  // when, how far. Below the incoming backups (/api/backup): receiving
  // sites write over SFTP into their own folder, protected by snapshots.
  import PageHeader from '../components/PageHeader.svelte';
  import Icon from '../components/Icon.svelte';
  import Loading from '../components/Loading.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { lage } from '../lib/lage.svelte.js';
  import { live } from '../lib/live.svelte.js';
  import { app, errorText } from '../lib/state.svelte.js';
  import { t, i18n } from '../lib/i18n.svelte.js';
  import { relTime, bytes, num, dateTime } from '../lib/format.js';
  import SicherungsAuftrag from '../components/BackupJob.svelte';
  import ChronikFehlt from '../components/ChronikFehlt.svelte';
  import CloudBackup from '../components/CloudBackup.svelte';
  import { chronikDaten, auftragLage } from '../lib/chronik.svelte.js';
  import { tp } from '../lib/texte-protection.js';
  import { tc } from '../lib/texte-chronik.js';

  const sich = resource('/api/backup', { interval: 60_000 });
  const name = $derived(live.system?.title || app.meta?.title || 'NAS');
  const empfang = $derived(sich.data?.receive || []);
  const senden = $derived(sich.data?.send);
  const snaps = $derived(lage.snapshots);
  const neuester = $derived(Math.max(0, ...(snaps?.groups || []).map((g) => g.newest)));
  const zustand = (r) => (!r.present || r.errors?.length ? 'fehler' : r.snapshots?.stale ? 'warn' : 'ok');
  // outgoing jobs; asked every few seconds while one runs
  let schnell = $state(false);
  const chronik = chronikDaten('/api/chronik/backups', () => (schnell ? 5_000 : 30_000));
  const auftraege = $derived(chronik.data?.jobs || []);
  $effect(() => {
    schnell = auftraege.some((a) => a.state === 'running');
  });
  // running first, then what needs attention
  const RANG = { laeuft: 0, pausiert: 1, fehler: 2, nie: 3, alt: 4, ok: 5 };
  const sortiert = $derived([...auftraege].sort((a, b) => RANG[auftragLage(a)] - RANG[auftragLage(b)]));
  const jetzt = $derived(chronik.stand || Date.now() / 1000);
  const aussen = $derived(auftraege.some((a) => a.last_success) ? true : !!senden?.configured);
  const ohneChronik = $derived(chronik.data?.available === false);
  const nurVerbunden = (r) => r.last_login && r.last_change && r.last_login.time > r.last_change + 600;
</script>

<div class="page">
  <PageHeader title={t('nav.backup')} intro={t('sich.intro')} />

  {#if chronik.loading}
    <Loading rows={4} />
  {:else if ohneChronik}
    <ChronikFehlt grund={chronik.data.reason} folge={tc('fehlt.sicherung')} />
  {:else if !chronik.data}
    <ErrorState title={tc('fehler.laden')} detail={errorText(chronik.error)} onretry={() => chronik.reload()} />
  {:else}
    {#if chronik.error}
      <div class="hinweis warn" role="status"><span class="led warn" aria-hidden="true"></span><div><div class="text">{tc('veraltet', { t: dateTime(Math.floor(chronik.stand)) })} {errorText(chronik.error)}</div></div><span></span></div>
    {/if}
    {#each sortiert as a (a.name)}
      <SicherungsAuftrag {a} {jetzt} geaendert={() => chronik.reload()} />
    {:else}
      <EmptyState icon="archive" title={tc('s.keine')} detail={tc('s.keine.d')} />
    {/each}
  {/if}

  <CloudBackup onchanged={() => chronik.reload()} />

  {#if sich.loading}
    <Loading rows={4} />
  {:else if sich.error}
    <ErrorState title={t('sich.fehler')} detail={errorText(sich.error)} onretry={() => sich.reload()} />
  {:else}
    {#if ohneChronik}
    <section class="gruppe orte" aria-label={t('sich.orte')}>
      <div class="ort">
        <div class="ort-kopf"><span class="led ok" aria-hidden="true"></span><h2>{name}</h2></div>
        <p class="leise">{t('sich.hier')}</p>
      </div>
      <div class="leitungen">
        {#each empfang as r (r.name)}
          <div class="leitung nach-links">
            <div class="beschriftung">
              <b>{t('sich.empfang', { n: r.name })}</b>
              <span class="num">{r.last_change ? t('sich.zuletzt', { t: relTime(r.last_change) }) : t('sich.nochnie')}</span>
            </div>
            <div class="bahn" class:warn={zustand(r) !== 'ok'} aria-hidden="true"><span class="pfeil"></span><span class="led {zustand(r)}"></span></div>
          </div>
        {/each}
        <div class="leitung nach-rechts" class:fehlt={!senden?.configured}>
          <div class="bahn" aria-hidden="true"><span class="pfeil"></span><span class="led {senden?.configured ? 'ok' : 'warn'}"></span></div>
          <div class="beschriftung">
            <b>{senden?.configured ? t('sich.sendet', { n: name }) : t('sich.fehlt', { n: name })}</b>
            <span>{senden?.configured ? '' : (i18n.lang === 'en' ? senden?.note_en : senden?.note) || t('sich.fehlt.d')}</span>
          </div>
        </div>
      </div>
      <div class="ort fern">
        <div class="ort-kopf"><span class="led {empfang.length ? 'ok' : 'aus'}" aria-hidden="true"></span><h2>{empfang[0]?.name || t('sich.gegenstelle')}</h2></div>
        <p class="leise">{empfang[0]?.last_login ? t('sich.meldet', { t: relTime(empfang[0].last_login.time) }) : t('sich.gegenstelle.d')}</p>
      </div>
    </section>

    {/if}
    {#if empfang.length && !ohneChronik}
      <div class="abschnitt-kopf eingehend"><h2 class="abschnittstitel">{tc('e.titel')}</h2><span class="neben">{tc('e.d')}</span></div>
    {/if}

    {#each empfang as r (r.name)}
      <section class="abschnitt" aria-labelledby={'emp-' + r.name}>
        <div class="abschnitt-kopf">
          <h2 class="abschnittstitel" id={'emp-' + r.name}>{t('sich.empfang.titel', { n: r.name })}</h2>
          <span class="neben kennung">{r.path}</span>
        </div>
        {#if r.errors?.length}
          <div class="hinweis fehler"><span class="led fehler" aria-hidden="true"></span><div><div class="titel">{t('sich.probleme')}</div><div class="text">{r.errors.join('; ')}</div></div><span></span></div>
        {:else if nurVerbunden(r)}
          <div class="hinweis"><span class="led aus" aria-hidden="true"></span><div><div class="titel">{t('sich.nurverbunden')}</div><div class="text">{t('sich.nurverbunden.d', { a: relTime(r.last_login.time), b: relTime(r.last_change) })}</div></div><span></span></div>
        {/if}
        <div class="gruppe werte-raster">
          <div class="anzeige-k">
            <span class="leise small">{t('sich.groesse')}</span>
            <span class="messwert">{r.size == null ? '–' : bytes(r.size).split(' ')[0]}<span class="einheit">{r.size == null ? '' : bytes(r.size).split(' ')[1]}</span></span>
            <span class="leise small num">{r.files != null ? t('sich.dateien', { n: num(r.files) }) : ''}{r.measuring ? ', ' + t('sich.misst') : ''}</span>
          </div>
          <dl class="werte">
            <dt>{t('sich.geschrieben')}</dt><dd title={dateTime(r.last_change)}>{r.last_change ? relTime(r.last_change) : t('sich.nochnie')}</dd>
            <dt>{t('sich.anmeldung')}</dt><dd>{#if r.last_login}<span title={dateTime(r.last_login.time)}>{relTime(r.last_login.time)}</span>, <span class="kennung">{r.last_login.ip}</span>, {r.last_login.method === 'publickey' ? t('sich.schluessel.art') : r.last_login.method}{:else}{t('sich.keine')}{/if}</dd>
            <dt>{t('sich.konto')}</dt><dd><span class="kennung">{r.account}</span>, {t('sich.schluessel', { n: r.keys })}</dd>
            <dt>{t('sich.schutz')}</dt><dd>{#if r.snapshots?.count}{t('sich.schutz.d', { n: r.snapshots.count, s: r.snapshots.share, t: relTime(r.snapshots.newest) })}{#if r.snapshots.stale} <span class="etikett warn">{t('snap.stale')}</span>{/if}{:else}<span class="etikett warn">{t('sich.schutz.keine')}</span>{/if}</dd>
          </dl>
        </div>
      </section>
    {/each}

    <section class="abschnitt" aria-labelledby="regel-t">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="regel-t">{t('sich.regel')}</h2><span class="neben">{t('sich.regel.d')}</span></div>
      <div class="gruppe regel">
        <div>
          <h3><span class="led ok" aria-hidden="true"></span>{t('sich.original')}</h3>
          <p>{t('sich.original.d')}</p>
        </div>
        <div>
          <h3><span class="led {snaps?.available ? 'ok' : 'aus'}" aria-hidden="true"></span>{t('nav.snapshots')}</h3>
          <p>{snaps?.available ? t('sich.snaps.d', { n: snaps.groups.length, r: snaps.retention, t: relTime(neuester) }) : t('sich.snaps.aus')}</p>
        </div>
        <div>
          <h3><span class="led {aussen ? 'ok' : 'warn'}" aria-hidden="true"></span>{t('sich.aussen')}</h3>
          <p>{aussen ? t('sich.aussen.ok') : auftraege.length ? t('sich.aussen.unfertig') : t('sich.aussen.d')}</p>
        </div>
      </div>
    </section>

    <section class="abschnitt" aria-labelledby="schutz-t">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="schutz-t">{tp('pr.title')}</h2></div>
      <div class="gruppe">
        <a class="zeile" href="/protection"><Icon name="shieldCheck" /><span><span class="titel">{tp('pr.link')}</span><span class="text block">{tp('pr.link.d')}</span></span><Icon name="chevron" size={16} /></a>
      </div>
    </section>

    <section class="abschnitt" aria-labelledby="zurueck-t">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="zurueck-t">{t('sich.zurueck')}</h2></div>
      <div class="gruppe">
        <a class="zeile" href="/snapshots"><Icon name="snapshots" /><span><span class="titel">{t('sich.zurueck.zeit')}</span><span class="text block">{t('sich.zurueck.zeit.d')}</span></span><Icon name="chevron" size={16} /></a>
        <div class="zeile"><Icon name="pin" /><span><span class="titel">{t('sich.zurueck.fern')}</span><span class="text block">{aussen ? t('sich.zurueck.fern.da') : t('sich.zurueck.fern.d')}</span></span>{#if aussen}<span></span>{:else}<span class="etikett">{t('sich.bald')}</span>{/if}</div>
      </div>
    </section>
  {/if}
</div>

<style>
  .eingehend {
    margin-bottom: calc(-1 * var(--a-3));
  }
  .orte {
    display: grid;
    grid-template-columns: minmax(200px, 1fr) minmax(280px, 1.5fr) minmax(200px, 1fr);
    align-items: center;
    padding: var(--a-7);
  }
  .ort {
    display: grid;
    gap: 6px;
    padding: var(--a-5);
    border-radius: var(--r-gruppe);
    border: 1px solid var(--linie);
    background: var(--flaeche);
    box-shadow: var(--kante-oben);
  }
  .ort.fern {
    border-style: dashed;
    background: transparent;
    box-shadow: none;
  }
  .ort-kopf {
    display: flex;
    align-items: center;
    gap: 10px;
  }
  .ort h2 {
    font-stretch: var(--breit);
    font-size: 1.5rem;
    font-weight: 600;
    letter-spacing: -0.02em;
  }
  .ort p {
    margin: 0;
    font-size: 0.9375rem;
  }
  .leitungen {
    display: grid;
    gap: var(--a-7);
  }
  .leitung {
    display: grid;
    gap: 8px;
  }
  .bahn {
    position: relative;
    height: 12px;
  }
  .bahn::before {
    content: '';
    position: absolute;
    left: 0;
    right: 0;
    top: 50%;
    height: 2px;
    margin-top: -1px;
    background: var(--leuchte-gruen);
  }
  .bahn.warn::before {
    background: var(--leuchte-bernstein);
  }
  .fehlt .bahn::before {
    background: repeating-linear-gradient(90deg, var(--leuchte-bernstein) 0 8px, transparent 8px 14px);
  }
  .pfeil {
    position: absolute;
    top: 50%;
    width: 10px;
    height: 10px;
    margin-top: -5px;
    border-top: 2px solid;
    border-left: 2px solid;
  }
  .nach-links .pfeil {
    left: 2px;
    transform: rotate(-45deg);
    color: var(--leuchte-gruen);
  }
  .nach-rechts .pfeil {
    right: 2px;
    transform: rotate(135deg);
    color: var(--leuchte-bernstein);
  }
  .nach-rechts:not(.fehlt) .pfeil {
    color: var(--leuchte-gruen);
  }
  .bahn .led {
    position: absolute;
    left: 50%;
    margin-left: -7px;
  }
  .beschriftung {
    display: grid;
    justify-items: center;
    text-align: center;
    gap: 2px;
    padding: 0 var(--a-4);
  }
  .beschriftung b {
    font-weight: 620;
  }
  .beschriftung span {
    font-size: var(--t-sm);
    color: var(--text-3);
  }
  .werte-raster {
    display: grid;
    grid-template-columns: 240px 1fr;
    gap: var(--a-7);
    padding: var(--a-5) var(--a-6);
    align-items: center;
  }
  .anzeige-k {
    display: grid;
    gap: 6px;
  }
  .anzeige-k .messwert {
    font-size: 2.75rem;
  }
  .regel {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
  .regel > div {
    padding: var(--a-5) var(--a-6);
    border-left: 1px solid var(--linie);
  }
  .regel > div:first-child {
    border-left: 0;
  }
  .regel h3 {
    display: flex;
    align-items: center;
    gap: 10px;
    margin-bottom: 8px;
  }
  .regel p {
    margin: 0;
    color: var(--text-2);
    font-size: 0.9375rem;
  }
  .block {
    display: block;
  }
  .zeile :global(svg) {
    color: var(--text-3);
  }
  @container (max-width: 1023px) {
    .orte {
      grid-template-columns: 1fr;
      gap: var(--a-5);
      padding: var(--a-4);
    }
    .werte-raster {
      grid-template-columns: 1fr;
      gap: var(--a-4);
      padding: var(--a-4);
    }
    .regel {
      grid-template-columns: 1fr;
    }
    .regel > div {
      border-left: 0;
      border-top: 1px solid var(--linie);
      padding: var(--a-4);
    }
    .regel > div:first-child {
      border-top: 0;
    }
  }
</style>
