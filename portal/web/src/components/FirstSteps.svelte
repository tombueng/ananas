<script>
  // "Erste Schritte": what should be done once on a new NAS (/api/getting-started),
  // each with one sentence, the result of the check and one button that leads
  // exactly there. Done items are ticked off; hidden items are remembered per
  // user on the server. The card goes away once nothing is open.
  // `schonGemeldet`: links of notices already shown above (not repeated here).
  import Icon from './Icon.svelte';
  import { api } from '../lib/api.js';
  import { t, i18n } from '../lib/i18n.svelte.js';

  let { schonGemeldet = [] } = $props();

  let daten = $state(null);
  let fehlt = $state(false);
  let alle = $state(false);
  let busy = $state(false);

  async function laden(frisch = false) {
    try {
      daten = await api('/api/getting-started' + (frisch ? '?fresh=1' : ''));
    } catch {
      fehlt = true; // server without the checklist: show nothing
    }
  }
  laden();

  const en = $derived(i18n.lang === 'en');
  // items that say the same as a notice shown above the card
  const DOPPELT = { '/backup': ['offsite_backup'], '/snapshots': ['snapshots'] };
  const unterdrueckt = $derived(new Set(schonGemeldet.flatMap((h) => DOPPELT[h] || [])));
  const KNOPF = { totp: 'es.k.einrichten', notifications: 'es.k.kanal', immich: 'es.k.immich', dockge: 'es.k.dockge', arcane: 'es.k.arcane', snapshots: 'es.k.zeitreise', ha_backup: 'es.k.sicherungen' };
  const punkte = $derived(
    (daten?.items || [])
      .filter((p) => !p.hidden && !(unterdrueckt.has(p.id) && !p.done))
      .map((p) => ({
        ...p,
        titel: (en && p.title_en) || p.title,
        satz: (en && p.text_en) || p.text,
        befund: (en && p.hint_en) || p.hint,
        knopf: t(KNOPF[p.id] || (p.external ? 'es.k.oeffnen' : 'es.k.ansehen')),
      })),
  );
  const erledigt = $derived(punkte.filter((p) => p.done));
  const offen = $derived(punkte.filter((p) => !p.done));

  async function ausblenden(ids) {
    busy = true;
    await Promise.all(ids.map((id) => api(`/api/getting-started/${encodeURIComponent(id)}/hide`, { method: 'POST', body: {} }).catch(() => {})));
    await laden();
    busy = false;
  }
</script>

{#if !fehlt && offen.length}
  <section class="erste gruppe" aria-labelledby="es-t">
    <div class="kopf">
      <h2 id="es-t">{t('es.titel')}</h2>
      <span class="stand num">{t('es.stand', { v: erledigt.length, n: punkte.length })}</span>
      <span class="leuchten" aria-hidden="true">
        {#each punkte as p (p.id)}<span class="led {p.done ? 'ok' : p.unknown ? 'aus' : 'warn'}"></span>{/each}
      </span>
      <button class="btn small ghost" type="button" disabled={busy} onclick={() => ausblenden(offen.map((p) => p.id))}>{t('es.alleAusblenden')}</button>
    </div>
    <ol class="liste">
      {#each alle ? offen : offen.slice(0, 3) as p (p.id)}
        <li>
          <span class="led {p.unknown ? 'aus' : 'warn'}" aria-hidden="true"></span>
          <span class="was">
            <b>{p.titel}</b>
            <span>{p.satz}</span>
            {#if p.befund}<span class="befund">{p.befund}</span>{/if}
          </span>
          <span class="tun">
            {#if p.external}
              <a class="btn small primary" href={p.link} target="_blank" rel="noopener noreferrer">{p.knopf}<Icon name="external" size={14} /></a>
            {:else}
              <a class="btn small primary" href={p.link}>{p.knopf}</a>
            {/if}
            <button class="btn small ghost" type="button" disabled={busy} onclick={() => ausblenden([p.id])} title={t('es.ausblenden.h')}>{t('es.ausblenden')}</button>
          </span>
        </li>
      {/each}
    </ol>
    <div class="fuss">
      {#if erledigt.length}<span class="leise"><Icon name="ok" size={14} /> {t('es.schon', { l: erledigt.map((p) => p.titel).join(', ') })}</span>{/if}
      {#if offen.length > 3}
        <button class="knopf-link" type="button" onclick={() => (alle = !alle)}>{alle ? t('es.weniger') : t('es.mehr', { n: offen.length - 3 })}</button>
      {/if}
    </div>
  </section>
{/if}

<style>
  .erste {
    display: grid;
    max-width: 760px;
    margin-top: var(--a-3);
  }
  .kopf {
    display: flex;
    align-items: center;
    gap: var(--a-3);
    padding: 12px var(--a-3) 12px var(--a-5);
    border-bottom: 1px solid var(--linie);
    flex-wrap: wrap;
  }
  h2 {
    font-stretch: 106%;
    font-size: 1rem;
    font-weight: 620;
  }
  .stand {
    color: var(--text-2);
    font-size: 0.875rem;
  }
  .leuchten {
    display: inline-flex;
    gap: 4px;
    margin-right: auto;
  }
  .leuchten .led {
    width: 10px;
    height: 4px;
  }
  .liste {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .liste li {
    display: grid;
    grid-template-columns: 14px minmax(0, 1fr) auto;
    gap: var(--a-4);
    align-items: center;
    padding: 12px var(--a-3) 12px var(--a-5);
    border-top: 1px solid var(--linie);
  }
  .liste li:first-child {
    border-top: 0;
  }
  .was {
    display: grid;
    gap: 2px;
    min-width: 0;
  }
  .was b {
    font-weight: 600;
  }
  .was span {
    font-size: 0.875rem;
    color: var(--text-2);
  }
  .was .befund {
    font-size: var(--t-sm);
    color: var(--text-3);
  }
  .tun {
    display: flex;
    gap: var(--a-1);
    flex-wrap: wrap;
    justify-content: flex-end;
  }
  .fuss {
    display: flex;
    align-items: center;
    gap: var(--a-4);
    padding: 10px var(--a-5);
    border-top: 1px solid var(--linie);
    background: var(--flaeche-2);
    font-size: var(--t-sm);
  }
  .fuss:empty {
    display: none;
  }
  .fuss .leise {
    display: inline-flex;
    gap: 6px;
    align-items: center;
    margin-right: auto;
  }
  .knopf-link {
    border: 0;
    background: none;
    color: var(--taste);
    font: inherit;
    font-weight: 560;
    cursor: pointer;
    padding: 0;
  }
  @container (max-width: 1023px) {
    .liste li {
      grid-template-columns: 14px minmax(0, 1fr);
      padding: 12px var(--a-4);
    }
    .tun {
      grid-column: 2;
      justify-content: flex-start;
    }
    .kopf {
      padding-left: var(--a-4);
    }
  }
</style>
