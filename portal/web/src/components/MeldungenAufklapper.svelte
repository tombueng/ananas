<script>
  // The bell: what needs attention, sorted by light, each with a way to fix it.
  import { meldungen } from '../lib/lage.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { relTime } from '../lib/format.js';

  let { open = $bindable(false) } = $props();
  const liste = $derived(meldungen());
  const led = (l) => (l === 'danger' ? 'fehler' : l === 'warn' ? 'warn' : 'blau');
</script>

{#if open}
  <div class="aufklapper" id="meldungen" role="dialog" aria-label={t('mel.title')}>
    <div class="kopf">
      <h2>{t('mel.title')}</h2>
      <a class="textlink" href="/notifications" onclick={() => (open = false)}>{t('mel.settings')}</a>
    </div>
    {#if !liste.length}
      <div class="ruhe"><span class="led ok" aria-hidden="true"></span>{t('mel.none')}</div>
    {/if}
    {#each liste.slice(0, 8) as m, i (i)}
      <a class="meldung" href={m.href} onclick={() => (open = false)}>
        <span class="led {led(m.level)}" aria-hidden="true"></span>
        <span class="titel">{m.title}</span>
        {#if m.detail}<span class="text">{m.detail}</span>{/if}
        {#if m.action}<span class="tun">{m.action}</span>{/if}
        {#if m.since}<span class="seit num">{t('mel.since', { t: relTime(Date.parse(m.since) / 1000) })}</span>{/if}
      </a>
    {/each}
  </div>
{/if}

<style>
  .aufklapper {
    position: fixed;
    top: calc(var(--kopf-hoehe) - 4px);
    right: 24px;
    z-index: 45;
    width: min(420px, calc(100vw - 16px));
    max-height: calc(100dvh - 90px);
    overflow: auto;
    padding-bottom: var(--a-2);
    background: var(--flaeche);
    border: 1px solid var(--linie);
    border-radius: var(--r-ebene);
    box-shadow: var(--tiefe-2);
  }
  @media (prefers-reduced-motion: no-preference) {
    .aufklapper {
      animation: rein var(--bew-mittel) var(--kurve-aus);
    }
  }
  @keyframes rein {
    from {
      transform: translateY(-6px);
      opacity: 0;
    }
  }
  .kopf {
    display: flex;
    align-items: center;
    padding: var(--a-4) var(--a-5) var(--a-3);
  }
  h2 {
    font-stretch: 106%;
    font-size: 1.0625rem;
  }
  .kopf .textlink {
    margin-left: auto;
  }
  .ruhe {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: var(--a-2) var(--a-5) var(--a-4);
    color: var(--text-2);
  }
  .meldung {
    display: grid;
    grid-template-columns: 14px 1fr;
    gap: 4px 12px;
    padding: 14px var(--a-5);
    border-top: 1px solid var(--linie);
    color: var(--text);
    text-decoration: none;
  }
  .meldung:hover {
    background: var(--flaeche-2);
    color: var(--text);
  }
  .meldung .led {
    margin-top: 7px;
  }
  .titel {
    font-weight: 600;
  }
  .text,
  .tun,
  .seit {
    grid-column: 2;
    font-size: var(--t-sm);
    color: var(--text-2);
  }
  .tun {
    color: var(--taste);
    font-weight: 560;
  }
  .seit {
    color: var(--text-3);
  }
  @media (max-width: 1023px) {
    .aufklapper {
      right: 8px;
    }
  }
</style>
