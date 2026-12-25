<script>
  // Sign-in and security of the own account: two-factor sign-in and the
  // sessions in other browsers.
  import PageHeader from '../components/PageHeader.svelte';
  import ZweiFaktor from '../components/ZweiFaktor.svelte';
  import Passkeys from '../components/Passkeys.svelte';
  import VertrauteGeraete from '../components/TrustedDevices.svelte';
  import Icon from '../components/Icon.svelte';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { app, toast } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';

  let busy = $state(false);
  async function ueberallAbmelden() {
    const ok = await confirm({ title: t('konto.abmelden.q'), detail: t('konto.abmelden.d'), confirmLabel: t('konto.abmelden') });
    if (!ok) return;
    busy = true;
    try {
      const r = await api('/api/account/sessions/end', { method: 'POST', body: {} });
      toast(r.ended ? t('konto.abmelden.ok', { n: r.ended }) : t('konto.abmelden.keine'));
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      busy = false;
    }
  }
</script>

<div class="page">
  <PageHeader title={t('nav.account')} intro={t('konto.intro', { u: app.session?.user || '' })} />
  <ZweiFaktor />
  <Passkeys />
  <VertrauteGeraete />
  <section class="gruppe sitzungen" aria-labelledby="sz-t">
    <div class="kopf">
      <span class="app-symbol gehaeuse"><Icon name="monitor" size={22} /></span>
      <div>
        <h2 id="sz-t">{t('konto.sitzungen')}</h2>
        <p class="muted">{t('konto.sitzungen.d')}</p>
      </div>
      <button class="btn" type="button" disabled={busy} onclick={ueberallAbmelden}><Icon name="logout" size={15} />{t('konto.abmelden')}</button>
    </div>
  </section>
</div>

<style>
  .sitzungen {
    padding: var(--a-6);
  }
  .kopf {
    display: grid;
    grid-template-columns: auto 1fr auto;
    gap: var(--a-4);
    align-items: start;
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
  @container (max-width: 700px) {
    .kopf {
      grid-template-columns: auto 1fr;
    }
    .kopf .btn {
      grid-column: 1 / -1;
      justify-self: start;
    }
  }
</style>
