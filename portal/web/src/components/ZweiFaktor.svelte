<script>
  // Two-factor sign-in (TOTP): status, set-up with QR code, the one-time view
  // of the recovery codes, and switching it off.
  import Icon from './Icon.svelte';
  import { api } from '../lib/api.js';
  import { app, toast } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { dateTime, vertrauenText } from '../lib/format.js';

  let { pflicht = false, onfertig = () => {} } = $props();

  let status = $state(null);
  let fehler = $state('');
  let einrichtung = $state(null); // {secret, uri, svg, expires}
  let code = $state('');
  let codes = $state([]); // recovery codes, shown once
  let aufbewahrt = $state(false);
  let busy = $state(false);
  let aus = $state({ offen: false, password: '', code: '' });
  // "Trust this device" right at the set-up
  const trustDays = $derived(app.meta?.trust_device_days || 0);
  let vertrauen = $state(true);

  async function laden() {
    try {
      status = await api('/api/account/totp');
    } catch (e) {
      fehler = e.message;
    }
  }
  laden();

  async function starten() {
    busy = true;
    fehler = '';
    try {
      einrichtung = await api('/api/account/totp/start', { method: 'POST', body: {} });
      code = '';
    } catch (e) {
      fehler = e.message;
    } finally {
      busy = false;
    }
  }
  async function bestaetigen(e) {
    e.preventDefault();
    if (!code.trim()) return;
    busy = true;
    fehler = '';
    try {
      const body = { code: code.trim() };
      if (trustDays) body.trust_device = vertrauen;
      const r = await api('/api/account/totp/confirm', { method: 'POST', body });
      codes = r.recovery_codes || [];
      einrichtung = null;
      await laden();
    } catch (e) {
      fehler = e.code === 'denied' ? t('tfa.falsch') : e.code === 'conflict' ? t('tfa.abgelaufen') : e.message;
      code = '';
    } finally {
      busy = false;
    }
  }
  async function abschalten(e) {
    e.preventDefault();
    busy = true;
    fehler = '';
    try {
      await api('/api/account/totp/disable', { method: 'POST', body: { password: aus.password, code: aus.code.trim() } });
      aus = { offen: false, password: '', code: '' };
      toast(t('tfa.aus.ok'));
      await laden();
    } catch (e) {
      fehler = e.code === 'denied' ? t('tfa.aus.falsch') : e.code === 'totp_required' ? t('tfa.aus.pflicht') : e.message;
    } finally {
      busy = false;
    }
  }
  const text = $derived(codes.join('\n'));
  async function kopieren() {
    try {
      await navigator.clipboard.writeText(text);
      toast(t('common.copied'));
    } catch {}
  }
  function herunterladen() {
    const url = URL.createObjectURL(new Blob([t('tfa.datei.kopf', { h: location.hostname }) + '\n\n' + text + '\n'], { type: 'text/plain' }));
    const a = Object.assign(document.createElement('a'), { href: url, download: `wiederherstellungscodes-${location.hostname}.txt` });
    a.click();
    URL.revokeObjectURL(url);
  }
  const gruppiert = (s) => s.replace(/(.{4})/g, '$1 ').trim();
</script>

<section class="gruppe zf" aria-labelledby="zf-t">
  <div class="kopf">
    <span class="app-symbol gehaeuse"><Icon name="key" size={22} /><span class="led {status?.enabled ? 'ok' : pflicht || status?.required ? 'warn' : 'aus'}"></span></span>
    <div>
      <h2 id="zf-t">{t('tfa.titel')}</h2>
      <p class="muted">
        {#if !status}…{:else if status.enabled}{t('tfa.an', { t: dateTime(status.confirmed_at) })}{:else if status.required || pflicht}{t('tfa.pflicht')}{:else}{t('tfa.aus')}{/if}
      </p>
    </div>
    {#if status?.enabled && !codes.length}
      <span class="status ok"><span class="led ok" aria-hidden="true"></span><span class="wort">{t('tfa.aktiv')}</span></span>
    {/if}
  </div>

  {#if fehler}<p class="err" role="alert"><span class="led fehler" aria-hidden="true"></span>{fehler}</p>{/if}

  {#if codes.length}
    <div class="codes-teil">
      <div class="hinweis warn"><span class="led warn" aria-hidden="true"></span><div><div class="titel">{t('tfa.codes.titel')}</div><div class="text">{t('tfa.codes.text')}</div></div><span></span></div>
      <ol class="codes num">
        {#each codes as c (c)}<li><code>{c}</code></li>{/each}
      </ol>
      <div class="knoepfe">
        <button class="btn" type="button" onclick={kopieren}><Icon name="copy" size={15} />{t('tfa.codes.kopieren')}</button>
        <button class="btn" type="button" onclick={herunterladen}><Icon name="archive" size={15} />{t('tfa.codes.laden')}</button>
        <button class="btn" type="button" onclick={() => print()}><Icon name="fileStack" size={15} />{t('tfa.codes.drucken')}</button>
      </div>
      <label class="haken"><input type="checkbox" bind:checked={aufbewahrt} />{t('tfa.codes.ok')}</label>
      <div><button class="btn primary" type="button" disabled={!aufbewahrt} onclick={() => { codes = []; onfertig(); }}>{t('tfa.fertig')}</button></div>
    </div>
  {:else if einrichtung}
    <div class="einrichten">
      <ol class="schritte">
        <li>{t('tfa.s1')}</li>
        <li>{t('tfa.s2')}</li>
        <li>{t('tfa.s3')}</li>
      </ol>
      <div class="qr-zeile">
        <div class="qr">{@html einrichtung.svg}</div>
        <div class="abtippen">
          <span class="leise small">{t('tfa.geheimnis')}</span>
          <code class="geheimnis">{gruppiert(einrichtung.secret)}</code>
          <a class="textlink" href={einrichtung.uri}>{t('tfa.app')}</a>
        </div>
      </div>
      <form class="bestaetigen" onsubmit={bestaetigen}>
        <div class="field">
          <label for="zf-code">{t('tfa.code')}</label>
          <input id="zf-code" class="input code" bind:value={code} autocomplete="one-time-code" inputmode="numeric" maxlength="8" />
        </div>
        <button class="btn primary" type="submit" disabled={busy || !code.trim()}>{t('tfa.bestaetigen')}</button>
        {#if trustDays}
          <div class="vertrauen">
            <label class="haken"><input type="checkbox" bind:checked={vertrauen} aria-describedby="zf-v-h" />{vertrauenText(trustDays)}</label>
            <span class="leise small" id="zf-v-h">{t('geraet.vertrauen.h')}</span>
          </div>
        {/if}
      </form>
      <p class="leise small">{t('tfa.frist', { t: dateTime(einrichtung.expires) })}</p>
    </div>
  {:else if status && !status.enabled}
    <p>{t('tfa.warum')}</p>
    <div><button class="btn primary" type="button" disabled={busy} onclick={starten}><Icon name="plus" size={15} />{t('tfa.start')}</button></div>
  {:else if status?.enabled}
    <dl class="werte">
      <dt>{t('tfa.codes.rest')}</dt><dd class="num">{status.recovery_left}</dd>
    </dl>
    {#if !status.required}
      {#if aus.offen}
        <form class="abschalten" onsubmit={abschalten}>
          <p class="muted">{t('tfa.aus.text')}</p>
          <div class="zwei">
            <div class="field"><label for="zf-pw">{t('login.password')}</label><input id="zf-pw" class="input" type="password" autocomplete="current-password" bind:value={aus.password} /></div>
            <div class="field"><label for="zf-c2">{t('tfa.code')}</label><input id="zf-c2" class="input" autocomplete="one-time-code" bind:value={aus.code} /></div>
          </div>
          <div class="knoepfe">
            <button class="btn" type="button" onclick={() => (aus.offen = false)}>{t('common.cancel')}</button>
            <button class="btn danger solid" type="submit" disabled={busy || !aus.password || !aus.code}>{t('tfa.aus.knopf')}</button>
          </div>
        </form>
      {:else}
        <div><button class="btn danger" type="button" onclick={() => (aus.offen = true)}>{t('tfa.aus.knopf')}</button></div>
      {/if}
    {:else}
      <p class="leise small">{t('tfa.aus.pflicht')}</p>
    {/if}
  {/if}
</section>

<style>
  .zf {
    display: grid;
    gap: var(--a-5);
    padding: var(--a-6);
  }
  .kopf {
    display: grid;
    grid-template-columns: auto 1fr auto;
    gap: var(--a-4);
    align-items: center;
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
  .schritte {
    margin: 0;
    padding-left: 1.3em;
    display: grid;
    gap: 6px;
    color: var(--text-2);
  }
  .einrichten {
    display: grid;
    gap: var(--a-5);
  }
  .qr-zeile {
    display: flex;
    gap: var(--a-6);
    align-items: center;
    flex-wrap: wrap;
  }
  .qr {
    width: 196px;
    padding: 6px;
    border-radius: 14px;
    background: #fff;
    border: 1px solid var(--linie);
  }
  .qr :global(svg) {
    display: block;
    width: 100%;
    height: auto;
  }
  .abtippen {
    display: grid;
    gap: 6px;
  }
  .geheimnis {
    font-size: 1.0625rem;
    letter-spacing: 0.06em;
    padding: 8px 12px;
    border-radius: 8px;
    background: var(--flaeche-2);
    border: 1px solid var(--linie);
    overflow-wrap: anywhere;
  }
  .bestaetigen {
    display: flex;
    gap: var(--a-3);
    align-items: end;
    flex-wrap: wrap;
  }
  .vertrauen {
    flex-basis: 100%;
    display: grid;
    gap: 4px;
  }
  .code {
    width: 180px;
    font-size: 1.25rem;
    letter-spacing: 0.16em;
    font-variant-numeric: tabular-nums;
  }
  .codes-teil {
    display: grid;
    gap: var(--a-4);
  }
  .codes {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 8px var(--a-6);
    margin: 0;
    padding: var(--a-4) var(--a-5) var(--a-4) 2.6em;
    border-radius: var(--r-gruppe);
    background: var(--flaeche-2);
    border: 1px solid var(--linie);
    max-width: 460px;
  }
  .codes code {
    font-size: 1.0625rem;
    letter-spacing: 0.04em;
  }
  .knoepfe {
    display: flex;
    gap: var(--a-2);
    flex-wrap: wrap;
  }
  .haken {
    display: flex;
    gap: 10px;
    align-items: center;
    font-weight: 560;
  }
  .abschalten {
    display: grid;
    gap: var(--a-4);
    max-width: 560px;
  }
  .zwei {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: var(--a-3);
  }
  @media print {
    :global(body *) {
      visibility: hidden;
    }
    .codes,
    .codes :global(*) {
      visibility: visible;
    }
    .codes {
      position: absolute;
      left: 0;
      top: 0;
    }
  }
  @container (max-width: 600px) {
    .zwei,
    .codes {
      grid-template-columns: 1fr;
    }
  }
</style>
