<script>
  // "Trusted devices": browsers that may skip the two-factor code.
  // Own devices on the account page; with `benutzer` the devices of another
  // user in the user management (kompakt = inside the side drawer).
  import Icon from './Icon.svelte';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { toast } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { dateTime, relTime } from '../lib/format.js';

  let { benutzer = '', kompakt = false } = $props();

  let daten = $state(null);
  let fehler = $state('');
  let busy = $state(false);
  const basis = $derived(benutzer ? `/api/accounts/users/${encodeURIComponent(benutzer)}/devices` : '/api/account/devices');

  async function laden() {
    try {
      daten = await api(basis);
      fehler = '';
    } catch (e) {
      fehler = e.message;
    }
  }
  $effect(() => {
    basis;
    laden();
  });

  async function entfernen(g) {
    const ok = await confirm({
      title: t('geraet.entfernen.q', { g: g.label }),
      detail: g.current ? t('geraet.entfernen.dieses') : t('geraet.entfernen.d'),
      confirmLabel: t('geraet.entfernen'),
      danger: true,
    });
    if (!ok) return;
    busy = true;
    try {
      await api(`${basis}/${encodeURIComponent(g.id)}/remove`, { method: 'POST', body: {} });
      toast(t('geraet.entfernt', { g: g.label }));
      await laden();
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      busy = false;
    }
  }
  async function alleEntfernen() {
    const ok = await confirm({
      title: benutzer ? t('geraet.alle.q.fuer', { u: benutzer }) : t('geraet.alle.q'),
      detail: t('geraet.alle.d'),
      confirmLabel: t('geraet.alle'),
      danger: true,
    });
    if (!ok) return;
    busy = true;
    try {
      const r = await api(`${basis}/remove-all`, { method: 'POST', body: {} });
      toast(t('geraet.alle.ok', { n: r.removed }));
      await laden();
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      busy = false;
    }
  }
  const liste = $derived(daten?.devices || []);
</script>

{#if daten?.enabled}
  <section class={kompakt ? 'sec geraete kompakt' : 'gruppe geraete'} aria-labelledby={'vg-t-' + (benutzer || 'ich')}>
    <div class="kopf">
      {#if !kompakt}<span class="app-symbol gehaeuse"><Icon name="shieldCheck" size={22} /></span>{/if}
      <div>
        <svelte:element this={kompakt ? 'h3' : 'h2'} id={'vg-t-' + (benutzer || 'ich')}>{t('geraet.titel')}</svelte:element>
        <p class="muted {kompakt ? 'small' : ''}">{benutzer ? t('geraet.intro.fuer', { u: benutzer, n: daten.days }) : t('geraet.intro', { n: daten.days })}</p>
      </div>
      {#if liste.length > 1}
        <button class="btn danger" type="button" disabled={busy} onclick={alleEntfernen}><Icon name="trash" size={15} />{t('geraet.alle')}</button>
      {/if}
    </div>
    {#if fehler}<p class="err" role="alert"><span class="led fehler" aria-hidden="true"></span>{fehler}</p>{/if}
    {#if !liste.length}
      <p class="leise small">{benutzer ? t('geraet.keine.fuer', { u: benutzer }) : t('geraet.keine')}</p>
    {:else}
      <ul class="liste">
        {#each liste as g (g.id)}
          <li class="zeile">
            <span class="symbol"><Icon name="monitor" size={18} /></span>
            <div class="text">
              <div class="name">
                {g.label}
                {#if g.current}<span class="status ok klein"><span class="led ok" aria-hidden="true"></span><span class="wort">{t('geraet.dieses')}</span></span>{/if}
              </div>
              <dl class="werte small">
                <div><dt>{t('geraet.genutzt')}</dt><dd title={dateTime(g.last_used)}>{relTime(g.last_used)}</dd></div>
                <div><dt>{t('geraet.ip')}</dt><dd class="num">{g.last_ip || '–'}</dd></div>
                <div><dt>{t('geraet.seit')}</dt><dd>{dateTime(g.created)}</dd></div>
                <div><dt>{t('geraet.bis')}</dt><dd>{dateTime(g.expires)}</dd></div>
              </dl>
            </div>
            <button class="btn small" type="button" disabled={busy} onclick={() => entfernen(g)}>{t('geraet.entfernen')}</button>
          </li>
        {/each}
      </ul>
    {/if}
  </section>
{/if}

<style>
  .geraete {
    display: grid;
    gap: var(--a-4);
  }
  .gruppe.geraete {
    padding: var(--a-6);
  }
  /* inside the user drawer: like its other sections */
  .kompakt {
    padding: var(--a-4) 0 var(--a-5);
    border-bottom: 1px solid var(--linie);
    gap: var(--a-3);
  }
  .kompakt h3 {
    font-size: 0.9375rem;
    font-weight: 620;
  }
  .kompakt .zeile {
    grid-template-columns: minmax(0, 1fr) auto;
  }
  .kompakt .symbol {
    display: none;
  }
  .kopf {
    display: grid;
    grid-template-columns: auto 1fr auto;
    gap: var(--a-4);
    align-items: start;
  }
  .kompakt .kopf {
    grid-template-columns: 1fr auto;
  }
  .kopf .btn {
    align-self: center;
  }
  h2 {
    font-stretch: 106%;
    font-size: 1.1875rem;
  }
  .kopf p {
    margin: 2px 0 0;
  }
  .err {
    display: flex;
    gap: 10px;
    align-items: baseline;
    margin: 0;
    color: var(--fehler-text);
    font-weight: 560;
  }
  .liste {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--a-2);
  }
  .zeile {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto;
    gap: var(--a-3);
    align-items: center;
    padding: var(--a-3) var(--a-4);
    border: 1px solid var(--linie);
    border-radius: var(--r-gruppe);
    background: var(--flaeche-2);
  }
  .symbol {
    color: var(--text-3);
    display: grid;
  }
  .name {
    display: flex;
    gap: var(--a-2);
    align-items: center;
    flex-wrap: wrap;
    font-weight: 600;
  }
  .klein {
    font-size: 0.8125rem;
  }
  .werte {
    display: flex;
    flex-wrap: wrap;
    gap: 2px var(--a-5);
    margin: 4px 0 0;
    color: var(--text-2);
  }
  .werte div {
    display: flex;
    gap: 6px;
  }
  .werte dt {
    color: var(--text-3);
  }
  .werte dd {
    margin: 0;
  }
  @container (max-width: 700px) {
    .kopf {
      grid-template-columns: auto 1fr;
    }
    .kopf .btn {
      grid-column: 1 / -1;
      justify-self: start;
    }
    .zeile {
      grid-template-columns: auto minmax(0, 1fr);
    }
    .zeile .btn {
      grid-column: 2;
      justify-self: start;
    }
  }
</style>
