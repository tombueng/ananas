<script>
  // Confirmation page for a network change, opened at the NEW address without
  // a session: /netzwerk/bestaetigen#id=…&token=…&bis=<deadline>. Reaching this
  // page proves the new address works; it confirms once the new settings had
  // a few seconds to take effect. Without confirmation the NAS goes back.
  import DeviceFront from '../components/DeviceFront.svelte';
  import { api } from '../lib/api.js';
  import { app } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';

  const p = new URLSearchParams(location.hash.slice(1));
  const id = p.get('id') || '';
  const token = p.get('token') || '';
  const bis = Number(p.get('bis')) || 0;
  // the token must not stay in the address bar or the history
  history.replaceState(null, '', location.pathname);
  document.title = t('nb.titel');

  let jetzt = $state(Date.now() / 1000);
  let zustand = $state(id && token ? 'warten' : 'kaputt'); // warten, sendet, ok, fehler, zuspaet, kaputt
  let fehler = $state('');
  const rest = $derived(Math.max(0, Math.round(bis - jetzt)));
  const frueh = $derived(bis - jetzt > 78); // the new settings become active ~3 s after applying

  $effect(() => {
    const iv = setInterval(() => (jetzt = Date.now() / 1000), 250);
    return () => clearInterval(iv);
  });
  $effect(() => {
    if (zustand === 'warten' && !frueh) bestaetigen();
    if ((zustand === 'warten' || zustand === 'fehler') && rest === 0) zustand = 'zuspaet';
  });

  async function bestaetigen() {
    zustand = 'sendet';
    try {
      await api('/api/network/confirm', { method: 'POST', body: { id, token } });
      zustand = 'ok';
    } catch (e) {
      if (e.status === 409) zustand = 'zuspaet';
      else if (e.status === 404) {
        zustand = 'fehler';
        fehler = t('nb.weg');
      } else {
        zustand = 'fehler';
        fehler = e.message;
      }
    }
  }
  const mmss = (s) => `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
</script>

<main class="bestaetigen">
  <div class="innen">
    {#if app.meta?.hardware !== false}
      <DeviceFront width={120} model={app.meta?.model || 'DS218+'} hardware={{ available: true, state: { status: zustand === 'ok' ? 'ok' : 'warn', bays: { '1': 'green', '2': 'off' } } }} lanUp={zustand !== 'zuspaet'} />
    {/if}
    <div class="text">
      <p class="adresse kennung">{location.host}</p>
      {#if zustand === 'ok'}
        <h1>{t('nb.ok')}</h1>
        <p>{t('nb.ok.d')}</p>
        <a class="btn primary" href="/">{t('nb.anmelden')}</a>
      {:else if zustand === 'zuspaet'}
        <h1>{t('nb.zuspaet')}</h1>
        <p>{t('nb.zuspaet.d')}</p>
      {:else if zustand === 'kaputt'}
        <h1>{t('nb.kaputt')}</h1>
        <p>{t('nb.kaputt.d')}</p>
      {:else}
        <h1>{zustand === 'fehler' ? t('nb.fehler') : t('nb.titel')}</h1>
        <p class="uhr messwert num" aria-live="off">{mmss(rest)}</p>
        <p>{zustand === 'fehler' ? fehler : frueh ? t('nb.wartet') : t('nb.sendet')}</p>
        {#if zustand === 'fehler'}
          <button class="btn primary" type="button" onclick={bestaetigen}>{t('nb.nochmal')}</button>
        {/if}
      {/if}
    </div>
  </div>
</main>

<style>
  .bestaetigen {
    min-height: 100dvh;
    display: grid;
    place-items: center;
    padding: var(--a-6);
    background: var(--grund);
  }
  .innen {
    display: flex;
    gap: var(--a-8);
    align-items: center;
    max-width: 640px;
  }
  .text {
    display: grid;
    gap: var(--a-3);
    justify-items: start;
  }
  .text p {
    margin: 0;
    color: var(--text-2);
  }
  h1 {
    font-size: 2rem;
  }
  .adresse {
    font-size: var(--t-sm);
  }
  .uhr {
    font-size: 4rem;
    color: var(--text) !important;
  }
  @media (max-width: 600px) {
    .innen {
      flex-direction: column;
      gap: var(--a-5);
    }
  }
</style>
