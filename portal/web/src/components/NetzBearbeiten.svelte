<script>
  // Change address, gateway, DNS, name or MTU of the bridge br0. Every change
  // must be confirmed from the new address within the confirm window, else the
  // NAS goes back to the old settings by itself. Flow: form → preview (diff,
  // warnings) → apply → confirm page at the new address.
  import Icon from './Icon.svelte';
  import Dialog from './Dialog.svelte';
  import Segmented from './Segmented.svelte';
  import { api } from '../lib/api.js';
  import { app, toast } from '../lib/state.svelte.js';
  import { lageNeu } from '../lib/lage.svelte.js';
  import { t } from '../lib/i18n.svelte.js';

  let { open = $bindable(false), daten } = $props();

  let s = $state({ mode: 'static', address: '', gateway: '', dns: '', hostname: '', mtu: 0 });
  let vorschau = $state(null);
  let fehler = $state([]);
  let busy = $state(false);
  let schritt = $state('form'); // form, vorschau

  $effect(() => {
    if (!open || !daten?.current) return;
    const c = daten.current;
    s = { mode: c.mode || 'static', address: c.address || '', gateway: c.gateway || '', dns: (c.dns || []).join(', '), hostname: c.hostname || '', mtu: c.mtu || 0 };
    vorschau = null;
    fehler = [];
    schritt = 'form';
  });

  const body = () => ({
    mode: s.mode,
    address: s.mode === 'static' ? s.address.trim() : '',
    gateway: s.mode === 'static' ? s.gateway.trim() : '',
    dns: s.dns.split(/[\s,]+/).filter(Boolean),
    hostname: s.hostname.trim(),
    mtu: Number(s.mtu) || 0,
  });

  async function pruefen(e) {
    e?.preventDefault();
    busy = true;
    fehler = [];
    try {
      vorschau = await api('/api/network/preview', { method: 'POST', body: body() });
      schritt = 'vorschau';
    } catch (err) {
      fehler = err.body?.errors || err.body?.reasons || (err.message || '').split(/;\s+/);
    } finally {
      busy = false;
    }
  }

  async function anwenden() {
    busy = true;
    try {
      const r = await api('/api/network/apply', { method: 'POST', body: body() });
      const p = r.pending;
      const frag = `#id=${encodeURIComponent(p.id)}&token=${encodeURIComponent(r.token)}&bis=${p.deadline}`;
      // in the mock (and without address change) we confirm from here
      if (app.meta?.mock || !vorschau?.address_change) {
        location.assign('/netzwerk/bestaetigen' + frag);
      } else {
        location.assign(r.confirm_url.replace(/\/$/, '') + '/netzwerk/bestaetigen' + frag);
      }
    } catch (err) {
      toast(err.message, 'error', 10000);
      lageNeu('netz');
    } finally {
      busy = false;
    }
  }
</script>

<Dialog bind:open side title={t('nw.titel')}>
  {#if schritt === 'form'}
    <form class="formular" id="netz-form" onsubmit={pruefen} novalidate>
      <p class="muted">{t('nw.intro', { s: daten?.confirm_seconds || 90 })}</p>
      <div class="field">
        <span class="feldname">{t('nw.modus')}</span>
        <Segmented bind:value={s.mode} label={t('nw.modus')} options={[['static', t('nw.fest')], ['dhcp', t('nw.dhcp')]]} />
        {#if s.mode === 'dhcp'}<span class="fhint warn">{t('nw.dhcp.h')}</span>{/if}
      </div>
      {#if s.mode === 'static'}
        <div class="zwei">
          <div class="field"><label for="nw-a">{t('nw.adresse')}</label><input id="nw-a" class="input kennung" bind:value={s.address} placeholder="192.168.1.52/24" autocomplete="off" spellcheck="false" /><span class="fhint">{t('nw.adresse.h')}</span></div>
          <div class="field"><label for="nw-g">{t('nw.gateway')}</label><input id="nw-g" class="input kennung" bind:value={s.gateway} placeholder="192.168.1.1" autocomplete="off" spellcheck="false" /></div>
        </div>
      {/if}
      <div class="field"><label for="nw-d">{t('nw.dns')}</label><input id="nw-d" class="input kennung" bind:value={s.dns} placeholder="192.168.1.1, 9.9.9.9" autocomplete="off" spellcheck="false" /><span class="fhint">{t('nw.dns.h')}</span></div>
      <div class="zwei">
        <div class="field"><label for="nw-h">{t('nw.name')}</label><input id="nw-h" class="input" bind:value={s.hostname} autocomplete="off" spellcheck="false" /></div>
        <div class="field"><label for="nw-m">MTU</label>
          <select id="nw-m" class="input" bind:value={s.mtu}><option value={0}>{t('nw.mtu.std')}</option><option value={9000}>{t('nw.mtu.jumbo')}</option>{#if s.mtu && s.mtu !== 9000}<option value={s.mtu}>{s.mtu}</option>{/if}</select></div>
      </div>
      {#if daten?.notes?.length}
        <div class="hinweis"><span class="led aus" aria-hidden="true"></span><div class="text">{daten.notes[0]}</div><span></span></div>
      {/if}
      {#if fehler.length}
        <ul class="fehlerliste" role="alert">{#each fehler as f, i (i)}<li><span class="led fehler" aria-hidden="true"></span>{f}</li>{/each}</ul>
      {/if}
    </form>
  {:else if vorschau}
    <div class="formular">
      {#each vorschau.warnings || [] as w, i (i)}
        <div class="hinweis warn"><span class="led warn" aria-hidden="true"></span><div class="text">{w}</div><span></span></div>
      {/each}
      {#if vorschau.new_url && vorschau.address_change}
        <p>{t('nw.neueAdresse')} <b class="kennung">{vorschau.new_url}</b></p>
      {/if}
      <div class="teil">
        <h3>{t('nw.dateien')}</h3>
        {#each vorschau.files.filter((f) => f.changed) as f (f.file)}
          <div class="datei"><code>{f.file}</code>
            <pre class="diff">{#each f.diff.split('\n') as z, i (i)}<span class:plus={z.startsWith('+') && !z.startsWith('+++')} class:minus={z.startsWith('-') && !z.startsWith('---')}>{z}</span>{'\n'}{/each}</pre>
          </div>
        {:else}
          <p class="muted">{t('nw.nichts')}</p>
        {/each}
      </div>
      <ol class="ablauf">
        <li>{t('nw.ablauf1')}</li>
        <li>{t('nw.ablauf2', { s: vorschau.confirm_seconds || 90 })}</li>
        <li>{t('nw.ablauf3')}</li>
      </ol>
    </div>
  {/if}
  {#snippet footer()}
    {#if schritt === 'form'}
      <button class="btn" type="button" onclick={() => (open = false)}>{t('common.cancel')}</button>
      <button class="btn primary" type="submit" form="netz-form" disabled={busy}>{t('nw.vorschau')}</button>
    {:else}
      <button class="btn" type="button" onclick={() => (schritt = 'form')}><Icon name="undo" size={15} />{t('nw.zurueck')}</button>
      <button class="btn primary" type="button" disabled={busy || !vorschau?.files?.some((f) => f.changed)} onclick={anwenden}>{t('nw.anwenden')}</button>
    {/if}
  {/snippet}
</Dialog>

<style>
  .formular {
    display: grid;
    gap: var(--a-5);
  }
  .formular > p {
    margin: 0;
  }
  .feldname {
    font-size: 0.875rem;
    font-weight: 600;
  }
  .zwei {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: var(--a-3);
    align-items: start;
  }
  .fhint {
    font-size: var(--t-sm);
    color: var(--text-3);
  }
  .fhint.warn {
    color: var(--warn-text);
  }
  .fehlerliste {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 6px;
    color: var(--fehler-text);
    font-weight: 560;
    font-size: 0.875rem;
  }
  .fehlerliste li {
    display: flex;
    gap: 10px;
    align-items: baseline;
  }
  .teil {
    display: grid;
    gap: var(--a-3);
  }
  .teil h3 {
    font-size: 0.9375rem;
  }
  .datei {
    display: grid;
    gap: 6px;
  }
  .diff {
    margin: 0;
    max-height: 260px;
    overflow: auto;
    padding: 10px 12px;
    border-radius: 10px;
    background: var(--gehaeuse-3);
    color: #c9d0d7;
    font: 12px/1.55 var(--schrift-code);
  }
  .diff .plus {
    color: #7fe0a6;
  }
  .diff .minus {
    color: #ff9c90;
  }
  .ablauf {
    margin: 0;
    padding-left: 1.3em;
    display: grid;
    gap: 6px;
    color: var(--text-2);
  }
  @container (max-width: 600px) {
    .zwei {
      grid-template-columns: 1fr;
    }
  }
</style>
