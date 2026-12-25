<script>
  // Notification sidebar on the right: notices of Pulse (or the portal's own
  // checks) and the background tasks. Folds away; Escape closes.
  import Icon from '../components/Icon.svelte';
  import { meldungen } from '../lib/lage.svelte.js';
  import { jobsState, openJob } from '../lib/jobs.svelte.js';
  import { navigate } from '../lib/router.svelte.js';
  import { locale } from '../lib/i18n.svelte.js';
  import { ui } from './desktop.svelte.js';
  import { td } from './texte.js';

  const liste = $derived(meldungen());
  const jobs = $derived(jobsState.list || []);
  let el = $state();

  $effect(() => {
    if (ui.mitteilungen) queueMicrotask(() => el?.querySelector('h2')?.focus());
  });

  function oeffnen(href) {
    ui.mitteilungen = false;
    navigate(href || '/notifications');
  }
  const seit = (s) => {
    if (!s) return '';
    const d = new Date(typeof s === 'number' ? s * 1000 : s);
    return isNaN(d) ? '' : d.toLocaleString(locale(), { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' });
  };
</script>

<aside class="mitteilungen" class:offen={ui.mitteilungen} aria-hidden={!ui.mitteilungen} inert={!ui.mitteilungen} bind:this={el} data-aufklapper onkeydown={(e) => e.key === 'Escape' && (ui.mitteilungen = false)}>
  <header>
    <h2 tabindex="-1">{td('mit.titel')}</h2>
    <button class="zu" type="button" onclick={() => (ui.mitteilungen = false)} aria-label={td('mit.zu')}><Icon name="close" size={18} /></button>
  </header>
  <div class="rolle">
    {#if liste.length}
      <ul class="karten">
        {#each liste as m, i (i)}
          <li class="karte {m.level}">
            <span class="led {m.level === 'danger' ? 'fehler' : m.level === 'warn' ? 'warn' : 'ok'}" aria-hidden="true"></span>
            <div>
              <p class="stufe">{td('mit.stufe.' + m.level)}{#if seit(m.since)} · {seit(m.since)}{/if}</p>
              <h3>{m.title}</h3>
              {#if m.detail}<p class="detail">{m.detail}</p>{/if}
              <button class="btn small" type="button" onclick={() => oeffnen(m.href)}>{td('menue.oeffnen')}</button>
            </div>
          </li>
        {/each}
      </ul>
    {:else}
      <p class="ruhig"><Icon name="ok" size={18} />{td('mit.leer')}</p>
    {/if}

    <h2 class="zwischen">{td('mit.vorgaenge')}</h2>
    {#if jobs.length}
      <ul class="jobs">
        {#each jobs.slice(0, 8) as j (j.id)}
          <li>
            <button type="button" onclick={() => openJob(j, j.title || j.kind)}>
              <span class="led {j.state === 'running' ? 'blau pulsieren' : j.state === 'failed' ? 'fehler' : 'ok'}" aria-hidden="true"></span>
              <span class="jt">{j.title || j.kind || j.id}</span>
            </button>
          </li>
        {/each}
      </ul>
    {:else}
      <p class="ruhig klein">{td('mit.keineVorgaenge')}</p>
    {/if}
    <button class="btn ghost alle" type="button" onclick={() => oeffnen('/notifications')}><Icon name="bell" size={16} />{td('mit.alle')}</button>
  </div>
</aside>

<style>
  .mitteilungen {
    position: fixed;
    top: 46px;
    right: 0;
    bottom: 0;
    z-index: 7000;
    width: 380px;
    max-width: 100vw;
    display: flex;
    flex-direction: column;
    background: color-mix(in srgb, var(--flaeche) 97%, transparent);
    backdrop-filter: blur(18px);
    border-left: 1px solid var(--linie-2);
    box-shadow: var(--tiefe-3);
    transform: translateX(105%);
    visibility: hidden;
    transition:
      transform var(--bew-mittel) var(--kurve-aus),
      visibility 0s linear var(--bew-mittel);
  }
  .mitteilungen.offen {
    transform: none;
    visibility: visible;
    transition: transform var(--bew-mittel) var(--kurve-aus);
  }
  @media (prefers-reduced-motion: reduce) {
    .mitteilungen,
    .mitteilungen.offen {
      transition: none;
    }
  }
  header {
    display: flex;
    align-items: center;
    padding: 14px 12px 10px 20px;
  }
  h2 {
    flex: 1;
    margin: 0;
    font-size: var(--t-md);
    font-weight: 660;
    font-stretch: var(--breit);
    outline: none;
  }
  .zu {
    display: grid;
    place-items: center;
    width: 34px;
    height: 34px;
    border: 0;
    border-radius: 8px;
    background: none;
    color: var(--text-2);
    cursor: pointer;
  }
  .zu:hover {
    background: var(--flaeche-3);
  }
  .rolle {
    flex: 1;
    overflow-y: auto;
    padding: 0 16px 24px;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 8px;
  }
  .karte {
    display: grid;
    grid-template-columns: 12px 1fr;
    gap: 10px;
    padding: 12px 14px;
    border: 1px solid var(--linie);
    border-radius: 12px;
    background: var(--flaeche);
  }
  .karte.danger {
    border-color: color-mix(in srgb, var(--fehler-text) 40%, var(--linie));
  }
  .karte .led {
    margin-top: 5px;
  }
  .stufe {
    margin: 0;
    font-size: var(--t-xs);
    color: var(--text-3);
  }
  h3 {
    margin: 2px 0 4px;
    font-size: var(--t-sm);
    font-weight: 620;
  }
  .detail {
    margin: 0 0 8px;
    font-size: var(--t-sm);
    color: var(--text-2);
    display: -webkit-box;
    -webkit-line-clamp: 3;
    line-clamp: 3;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
  .ruhig {
    display: flex;
    align-items: center;
    gap: 8px;
    color: var(--text-2);
    margin: 4px 0;
  }
  .ruhig.klein {
    font-size: var(--t-sm);
  }
  .zwischen {
    margin: 22px 0 8px;
    font-size: var(--t-sm);
  }
  .jobs button {
    display: flex;
    align-items: center;
    gap: 10px;
    width: 100%;
    padding: 8px 10px;
    border: 1px solid var(--linie);
    border-radius: 10px;
    background: var(--flaeche);
    color: var(--text);
    font: inherit;
    font-size: var(--t-sm);
    text-align: left;
    cursor: pointer;
  }
  .jt {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .alle {
    margin-top: 18px;
  }
</style>
