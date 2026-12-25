<script>
  // Notifications (nasmelder): what the checks see right now and where the
  // NAS sends a message when something needs attention (ntfy, mail).
  import PageHeader from '../components/PageHeader.svelte';
  import Icon from '../components/Icon.svelte';
  import Loading from '../components/Loading.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import Toggle from '../components/Toggle.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { api } from '../lib/api.js';
  import { toast } from '../lib/state.svelte.js';
  import { lageNeu } from '../lib/lage.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { relTime } from '../lib/format.js';

  const zustand = resource('/api/notifications', { interval: 60_000 });
  const einst = resource('/api/notifications/settings');

  let kanaele = $state(null);
  let ntfyToken = $state('');
  let mailPass = $state('');
  let empfaenger = $state('');
  let speichert = $state(false);
  let testet = $state('');

  $effect(() => {
    if (einst.data?.channels && !kanaele) {
      kanaele = $state.snapshot(einst.data.channels);
      empfaenger = (kanaele.mail.to || []).join(', ');
    }
  });

  const led = (l) => (l === 'critical' ? 'fehler' : l === 'warn' ? 'warn' : l === 'info' ? 'blau' : 'ok');
  const sortiert = $derived(
    [...(zustand.data?.checks || [])].sort((a, b) => ({ critical: 0, warn: 1, info: 2, ok: 3 })[a.level] - ({ critical: 0, warn: 1, info: 2, ok: 3 })[b.level]),
  );
  const hängt = $derived(zustand.data?.available && zustand.data.age > 900);

  async function speichern() {
    speichert = true;
    try {
      const body = structuredClone($state.snapshot(kanaele));
      body.mail.to = empfaenger.split(/[,\s]+/).filter(Boolean);
      if (ntfyToken) body.ntfy.token = ntfyToken;
      if (mailPass) body.mail.password = mailPass;
      const d = await api('/api/notifications/settings', { method: 'POST', body });
      kanaele = structuredClone(d.channels);
      ntfyToken = '';
      mailPass = '';
      toast(t('mel.gespeichert'));
      lageNeu('meldungen');
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      speichert = false;
    }
  }
  async function testen(channel) {
    testet = channel;
    try {
      const d = await api('/api/notifications/test', { method: 'POST', body: { channel } });
      toast(d.ok ? t('mel.test.ok', { c: channel }) : t('mel.test.fehler', { o: d.output || '' }), d.ok ? 'ok' : 'error', 8000);
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      testet = '';
    }
  }
</script>

<div class="page">
  <PageHeader title={t('nav.notifications')} intro={t('mel.intro')} />

  {#if zustand.loading}
    <Loading rows={4} />
  {:else if zustand.error}
    <ErrorState title={t('mel.fehler')} detail={zustand.error.message} onretry={() => zustand.reload()} />
  {:else if !zustand.data.available}
    <EmptyState icon="bell" title={t('mel.aus')} detail={zustand.data.error || ''} />
  {:else}
    {#if hängt}
      <div class="hinweis warn"><span class="led warn" aria-hidden="true"></span><div><div class="titel">{t('mel.haengt')}</div><div class="text">{t('mel.haengt.d', { t: relTime(Date.parse(zustand.data.generated) / 1000) })}</div></div><span></span></div>
    {/if}
    <section class="abschnitt" aria-labelledby="mel-p">
      <div class="abschnitt-kopf">
        <h2 class="abschnittstitel" id="mel-p">{t('mel.pruefungen')}</h2>
        <span class="neben">{t('mel.zuletzt', { t: relTime(Date.parse(zustand.data.generated) / 1000) })}</span>
      </div>
      <div class="gruppe">
        {#each sortiert as c (c.key)}
          <div class="zeile pruefung">
            <span class="led {led(c.level)}" aria-hidden="true"></span>
            <span>
              <span class="titel">{c.title}</span>
              {#if c.text}<span class="text block">{c.text}</span>{/if}
              {#if c.action && c.level !== 'ok'}<span class="tun block">{c.action}</span>{/if}
              {#if c.log && c.level !== 'ok'}
                <details class="protokoll">
                  <summary>{t('mel.log')}</summary>
                  <pre>{c.log}</pre>
                </details>
              {/if}
            </span>
            <span class="hinten"><span class="etikett">{c.check_label}</span>{#if c.level !== 'ok' && c.since}<span class="num">{t('mel.since', { t: relTime(Date.parse(c.since) / 1000) })}</span>{/if}</span>
          </div>
        {/each}
      </div>
    </section>
  {/if}

  {#if kanaele}
    <section class="abschnitt" aria-labelledby="mel-k">
      <div class="abschnitt-kopf">
        <h2 class="abschnittstitel" id="mel-k">{t('mel.wohin')}</h2>
        {#if zustand.data?.notify}<span class="neben">{t('mel.regel', { l: zustand.data.notify.min_level, q: zustand.data.notify.quiet_hours || '–' })}</span>{/if}
      </div>
      <div class="kanaele">
        <form class="gruppe kanal" onsubmit={(e) => { e.preventDefault(); speichern(); }}>
          <div class="kanal-kopf">
            <span class="app-symbol gehaeuse"><Icon name="bell" size={20} /></span>
            <div><h3>ntfy</h3><p class="leise small">{t('mel.ntfy.d')}</p></div>
            <Toggle bind:checked={kanaele.ntfy.enabled} label={t('mel.an')} />
          </div>
          <div class="field"><label for="n-url">{t('mel.ntfy.url')}</label><input id="n-url" class="input" bind:value={kanaele.ntfy.url} placeholder="https://ntfy.sh" /></div>
          <div class="field"><label for="n-topic">{t('mel.ntfy.topic')}</label><input id="n-topic" class="input kennung" bind:value={kanaele.ntfy.topic} /></div>
          <div class="field"><label for="n-token">{t('mel.ntfy.token')}</label><input id="n-token" class="input" type="password" autocomplete="new-password" bind:value={ntfyToken} placeholder={kanaele.ntfy.token_set ? t('mel.gesetzt') : t('mel.optional')} /></div>
          <div class="knoepfe">
            <button class="btn" type="button" disabled={!!testet} onclick={() => testen('ntfy')}>{testet === 'ntfy' ? t('mel.testet') : t('mel.test')}</button>
            <button class="btn primary" type="submit" disabled={speichert}>{t('common.save')}</button>
          </div>
        </form>
        <form class="gruppe kanal" onsubmit={(e) => { e.preventDefault(); speichern(); }}>
          <div class="kanal-kopf">
            <span class="app-symbol gehaeuse"><Icon name="fileStack" size={20} /></span>
            <div><h3>{t('mel.mail')}</h3><p class="leise small">{t('mel.mail.d')}</p></div>
            <Toggle bind:checked={kanaele.mail.enabled} label={t('mel.an')} />
          </div>
          <div class="zwei">
            <div class="field"><label for="m-host">{t('mel.mail.host')}</label><input id="m-host" class="input" bind:value={kanaele.mail.host} /></div>
            <div class="field"><label for="m-port">{t('mel.mail.port')}</label><input id="m-port" class="input num" type="number" min="1" max="65535" bind:value={kanaele.mail.port} /></div>
          </div>
          <div class="field"><label for="m-sec">{t('mel.mail.sicherheit')}</label>
            <select id="m-sec" class="input" bind:value={kanaele.mail.security}><option value="starttls">STARTTLS</option><option value="tls">TLS</option><option value="none">{t('mel.mail.ohne')}</option><option value="">{t('mel.mail.auto')}</option></select></div>
          <div class="zwei">
            <div class="field"><label for="m-user">{t('mel.mail.user')}</label><input id="m-user" class="input" autocomplete="off" bind:value={kanaele.mail.username} /></div>
            <div class="field"><label for="m-pass">{t('login.password')}</label><input id="m-pass" class="input" type="password" autocomplete="new-password" bind:value={mailPass} placeholder={kanaele.mail.password_set ? t('mel.gesetzt') : ''} /></div>
          </div>
          <div class="field"><label for="m-from">{t('mel.mail.von')}</label><input id="m-from" class="input" bind:value={kanaele.mail.from} /></div>
          <div class="field"><label for="m-to">{t('mel.mail.an')}</label><input id="m-to" class="input" bind:value={empfaenger} /><span class="leise small">{t('mel.mail.an.d')}</span></div>
          <div class="knoepfe">
            <button class="btn" type="button" disabled={!!testet} onclick={() => testen('mail')}>{testet === 'mail' ? t('mel.testet') : t('mel.test')}</button>
            <button class="btn primary" type="submit" disabled={speichert}>{t('common.save')}</button>
          </div>
        </form>
      </div>
    </section>
  {:else if einst.error}
    <ErrorState title={t('mel.einst.fehler')} detail={einst.error.message} />
  {/if}

  {#await import('../components/PushDevice.svelte') then m}
    {@const PushDevice = m.default}
    <PushDevice />
  {/await}
</div>

<style>
  .block {
    display: block;
  }
  .pruefung {
    align-items: start;
  }
  .pruefung .led {
    margin-top: 8px;
  }
  .tun {
    font-size: var(--t-sm);
    color: var(--taste);
    font-weight: 560;
  }
  .protokoll {
    margin-top: var(--a-2);
    font-size: var(--t-sm);
  }
  .protokoll summary {
    cursor: pointer;
    color: var(--text-2);
  }
  .protokoll pre {
    margin: var(--a-2) 0 0;
    padding: var(--a-3);
    background: var(--flaeche-3);
    border-radius: 6px;
    font-family: var(--schrift-code);
    font-size: 12px;
    line-height: 1.45;
    white-space: pre-wrap;
    word-break: break-all;
    max-height: 18em;
    overflow: auto;
  }
  .kanaele {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: var(--a-5);
    align-items: start;
  }
  .kanal {
    display: grid;
    gap: var(--a-4);
    padding: var(--a-5) var(--a-6) var(--a-6);
  }
  .kanal-kopf {
    display: grid;
    grid-template-columns: auto 1fr auto;
    gap: 14px;
    align-items: center;
  }
  .kanal-kopf h3 {
    font-stretch: 106%;
    font-size: 1.0625rem;
  }
  .kanal-kopf p {
    margin: 0;
  }
  .zwei {
    display: grid;
    grid-template-columns: 2fr 1fr;
    gap: var(--a-3);
  }
  .knoepfe {
    display: flex;
    justify-content: flex-end;
    gap: var(--a-2);
  }
  @container (max-width: 1100px) {
    .kanaele {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
