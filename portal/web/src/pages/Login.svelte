<script>
  import Icon from '../components/Icon.svelte';
  import DeviceFront from '../components/DeviceFront.svelte';
  import { api } from '../lib/api.js';
  import { app } from '../lib/state.svelte.js';
  import { t, i18n, setLang } from '../lib/i18n.svelte.js';
  import { theme, cycleTheme } from '../lib/theme.svelte.js';
  import { vertrauenText } from '../lib/format.js';
  import { getPasskey, passkeysSupported, cancelled } from '../lib/passkey.js';
  import { tp } from '../lib/texte-passkeys.js';

  let { onlogin } = $props();

  let username = $state('');
  let password = $state('');
  let show = $state(false);
  let busy = $state(false);
  let error = $state('');
  let caps = $state(false);
  let userInput = $state();
  // second step: one-time code from the authenticator app (or a recovery code)
  let ticket = $state('');
  let warte = $state(''); // note while an automatic retry is pending
  let code = $state('');
  let codeInput = $state();
  // "Trust this device": offered when the server allows it
  let trustDays = $state(0);
  let vertrauen = $state(true);
  // "Stay signed in": offered when the server allows it, sent with both steps
  const bleibenTage = $derived(app.meta?.remember_days || 0);
  let bleiben = $state(true);
  // passkeys (WebAuthn): offered when the server allows them on this address and the browser can
  let methods = $state(['totp']); // second factors of the account after the password
  let pkRp = $state('');
  const pkAnbieten = $derived(!!app.meta?.passkeys && passkeysSupported());

  $effect(() => {
    if (ticket) codeInput?.focus();
    else userInput?.focus();
  });

  const ziel = () => (location.pathname === '/login' ? (new URLSearchParams(location.search).get('target') ?? new URLSearchParams(location.search).get('ziel')) : '');

  function fehlerText(err) {
    if (err.network) return t('login.err.network');
    if (err.code === 'ratelimit') {
      const s = err.body?.retry_after ?? 60;
      if (s <= 5) return t('login.err.gleichzeitig');
      return s >= 120 ? t('login.err.ratelimit.min', { n: Math.ceil(s / 60) }) : t('login.err.ratelimit', { s });
    }
    if (['bad_credentials', 'bad_code', 'ticket_invalid'].includes(err.code)) return t('login.err.' + err.code);
    if (['bad_passkey', 'passkey_needs_uv'].includes(err.code)) return tp('pk.login.err.' + err.code);
    return t('login.err.unavailable', { msg: err.message });
  }

  async function zweiterSchritt(e) {
    e.preventDefault();
    if (busy || !code.trim()) return;
    error = '';
    busy = true;
    try {
      const body = { ticket, code: code.trim() };
      if (ziel()) body.target = ziel();
      if (trustDays) body.trust_device = vertrauen;
      if (bleibenTage) body.remember = bleiben;
      const s = await api('/api/login/totp', { method: 'POST', body });
      onlogin(s);
    } catch (err) {
      error = fehlerText(err);
      code = '';
      if (err.code === 'ticket_invalid') ticket = '';
    } finally {
      busy = false;
    }
  }

  // sign in with a passkey: without a ticket it replaces the password (the user name is optional),
  // with the ticket of the password step it is the second factor
  async function passkeyAnmelden() {
    if (busy) return;
    error = '';
    busy = true;
    try {
      const start = ticket ? { ticket } : username.trim() ? { username: username.trim() } : {};
      const o = await api('/api/login/passkey/start', { method: 'POST', body: start });
      const body = await getPasskey(o);
      if (ticket) body.ticket = ticket;
      if (ziel()) body.target = ziel();
      if (bleibenTage) body.remember = bleiben;
      onlogin(await api('/api/login/passkey/finish', { method: 'POST', body }));
    } catch (err) {
      error = cancelled(err) ? tp('pk.login.err.abgebrochen') : fehlerText(err);
      if (err.code === 'ticket_invalid') ticket = '';
    } finally {
      busy = false;
    }
  }

  async function submit(e) {
    e.preventDefault();
    if (busy) return;
    error = '';
    busy = true;
    try {
      await anmelden(true);
    } finally {
      busy = false;
      warte = '';
    }
  }

  async function anmelden(wiederholen) {
    try {
      const body = { username: username.trim(), password };
      // /login?target=… (nginx auth_request for other apps): the server decides whether the target is safe
      if (ziel()) body.target = ziel();
      if (bleibenTage) body.remember = bleiben;
      const s = await api('/api/login', { method: 'POST', body });
      password = '';
      if (s.totp_required) {
        ticket = s.ticket;
        methods = s.methods || ['totp'];
        pkRp = s.passkey_rp || '';
        code = '';
        trustDays = s.trust_days || 0;
        vertrauen = true;
        return;
      }
      onlogin(s);
    } catch (err) {
      // only two sign-ins are checked at the same time: wait briefly and send once more
      const sek = err.body?.retry_after ?? 60;
      if (wiederholen && err.code === 'ratelimit' && sek <= 5) {
        warte = t('login.warte');
        await new Promise((r) => setTimeout(r, sek * 1000));
        warte = '';
        return anmelden(false);
      }
      error = fehlerText(err);
      password = '';
    }
  }

  function keyState(e) {
    caps = e.getModifierState?.('CapsLock') ?? false;
  }
</script>

<div class="login">
  <section class="buehne gehaeuse" aria-hidden="true">
    {#if app.meta?.hardware !== false}
      <DeviceFront width={200} model={app.meta?.model || 'DS218+'} hardware={{ available: true, state: { status: 'ok', bays: { '1': 'green', '2': 'off' } } }} lanUp={true} />
    {/if}
    <p class="name">{app.meta?.title || 'NAS'}</p>
    <p class="modell">{app.meta?.model || ''}</p>
  </section>

  <main class="formular">
    <div class="ecke">
      <button class="btn ghost small" type="button" onclick={() => setLang(i18n.lang === 'de' ? 'en' : 'de')} aria-label={t('top.language')}>
        {i18n.lang === 'de' ? 'EN' : 'DE'}
      </button>
      <button class="btn ghost icon small" type="button" onclick={cycleTheme} aria-label={`${t('top.theme')}: ${t('theme.' + theme.mode)}`}>
        <Icon name={theme.mode === 'auto' ? 'auto' : theme.mode === 'dark' ? 'moon' : 'sun'} />
      </button>
    </div>
    <div class="innen">
      <div class="frontblende gehaeuse mobil" aria-hidden="true"><span><span class="led ok"></span>Status</span><span><span class="led ok"></span>LAN</span><span class="taster"></span></div>
      <p class="host mobil">{app.meta?.title || 'NAS'}</p>
      <h1>{t('login.title')}</h1>
      <p class="muted">{t('login.hint')}</p>

      {#if app.sessionMessage}
        <p class="hinweis warn note" role="status"><span class="led warn" aria-hidden="true"></span><span>{app.sessionMessage}</span></p>
      {/if}

      {#if ticket}
        <form onsubmit={zweiterSchritt} novalidate>
          {#if methods.includes('totp')}
            <p class="schritt"><span class="led blau pulsieren" aria-hidden="true"></span>{t('login.totp.hint', { u: username.trim() })}</p>
            <div class="field">
              <label for="c">{t('login.totp.code')}</label>
              <input id="c" class="input code" bind:this={codeInput} bind:value={code} autocomplete="one-time-code" inputmode="text" autocapitalize="none" spellcheck="false" maxlength="24" required
                aria-invalid={error ? 'true' : undefined} aria-describedby="c-h {error ? 'fehler' : ''}" />
              <span class="leise small" id="c-h">{t('login.totp.recovery')}</span>
            </div>
            {#if trustDays}
              <div class="vertrauen">
                <label class="haken"><input type="checkbox" bind:checked={vertrauen} aria-describedby="v-h" />{vertrauenText(trustDays)}</label>
                <span class="leise small" id="v-h">{t('geraet.vertrauen.h')}</span>
              </div>
            {/if}
          {:else if methods.includes('passkey')}
            <p class="schritt"><span class="led blau pulsieren" aria-hidden="true"></span>{tp('pk.login.zweit.h', { u: username.trim() })}</p>
          {:else}
            <p class="schritt"><span class="led warn" aria-hidden="true"></span>{tp('pk.login.zweit.hier', { u: username.trim(), rp: pkRp })}</p>
          {/if}
          {#if error}<p class="err" id="fehler" role="alert"><span class="led fehler" aria-hidden="true"></span><span>{error}</span></p>{/if}
          {#if methods.includes('totp')}
            <button class="btn primary big" type="submit" disabled={busy || !code.trim()}>{busy ? t('login.busy') : t('login.totp.submit')}</button>
          {/if}
          {#if methods.includes('passkey') && pkAnbieten}
            <button class={methods.includes('totp') ? 'btn big' : 'btn primary big'} type="button" disabled={busy} onclick={passkeyAnmelden}><Icon name="key" size={16} />{busy ? tp('pk.login.warten') : tp('pk.login.zweit')}</button>
          {/if}
          <button class="btn ghost" type="button" onclick={() => { ticket = ''; error = ''; }}>{t('login.totp.back')}</button>
        </form>
      {:else}
      <form onsubmit={submit} novalidate>
        <div class="field">
          <label for="u">{t('login.user')}</label>
          <input id="u" class="input" bind:this={userInput} bind:value={username} autocomplete="username" autocapitalize="none" spellcheck="false" required />
        </div>
        <div class="field">
          <label for="p">{t('login.password')}</label>
          <div class="pw">
            <input
              id="p"
              class="input"
              type={show ? 'text' : 'password'}
              bind:value={password}
              autocomplete="current-password"
              required
              onkeydown={keyState}
              onkeyup={keyState}
              aria-invalid={error ? 'true' : undefined}
              aria-describedby={[caps ? 'caps' : '', error ? 'fehler' : ''].filter(Boolean).join(' ') || undefined}
            />
            <button class="btn ghost icon small" type="button" onclick={() => (show = !show)} aria-label={show ? t('login.hide') : t('login.show')} aria-pressed={show}>
              <Icon name={show ? 'eyeOff' : 'eye'} size={17} />
            </button>
          </div>
          {#if caps}<p id="caps" class="caps">{t('login.capslock')}</p>{/if}
        </div>
        {#if bleibenTage}
          <div class="vertrauen">
            <label class="haken"><input type="checkbox" bind:checked={bleiben} aria-describedby="b-h" />{t('login.bleiben')}</label>
            <span class="leise small" id="b-h">{t('login.bleiben.h', { n: bleibenTage })}</span>
          </div>
        {/if}
        {#if warte}<p class="hinweis warn note" role="status"><span class="led warn" aria-hidden="true"></span><span>{warte}</span></p>{/if}
        {#if error}<p class="err" id="fehler" role="alert"><span class="led fehler" aria-hidden="true"></span><span>{error}</span></p>{/if}
        <button class="btn primary big" type="submit" disabled={busy || !username || !password}>
          {busy ? t('login.busy') : t('login.submit')}
        </button>
        {#if pkAnbieten}
          <button class="btn big" type="button" disabled={busy} onclick={passkeyAnmelden} aria-describedby="pk-h"><Icon name="key" size={16} />{tp('pk.login')}</button>
          <span class="leise small" id="pk-h">{tp('pk.login.h')}</span>
        {/if}
      </form>
      {/if}
      {#if app.meta?.mock}<p class="mock small">{t('login.mock')}</p>{/if}
    </div>
  </main>
</div>

<style>
  .login {
    min-height: 100dvh;
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    background: var(--grund);
  }
  .buehne {
    display: grid;
    place-content: center;
    justify-items: center;
    gap: 6px;
    padding: var(--a-8);
    color: var(--gehaeuse-text);
    background:
      radial-gradient(70% 60% at 50% 40%, rgba(255, 255, 255, 0.06), transparent 70%),
      linear-gradient(180deg, var(--gehaeuse-1), var(--gehaeuse-2));
  }
  .buehne .name {
    margin: var(--a-7) 0 0;
    font-stretch: var(--breit);
    font-size: 1.75rem;
    font-weight: 600;
    letter-spacing: -0.02em;
  }
  .buehne .modell {
    margin: 0;
    color: var(--gehaeuse-text-3);
  }
  .formular {
    position: relative;
    display: grid;
    place-items: center;
    padding: var(--a-8) var(--a-6);
  }
  .ecke {
    position: absolute;
    top: var(--a-3);
    right: var(--a-3);
    display: flex;
    gap: var(--a-1);
  }
  .innen {
    width: 100%;
    max-width: 380px;
  }
  .mobil {
    display: none;
  }
  h1 {
    font-size: 2.25rem;
    margin-bottom: var(--a-2);
  }
  form {
    display: grid;
    gap: var(--a-4);
    margin-top: var(--a-6);
  }
  .pw {
    position: relative;
  }
  .pw .input {
    padding-right: 44px;
  }
  .pw .btn {
    position: absolute;
    right: 4px;
    top: 4px;
  }
  .caps {
    margin: 0;
    font-size: var(--t-sm);
    color: var(--warn-text);
  }
  .err {
    display: flex;
    gap: 10px;
    align-items: baseline;
    margin: 0;
    color: var(--fehler-text);
    font-size: 0.875rem;
    font-weight: 560;
  }
  .big {
    min-height: 46px;
    font-size: var(--t-base);
  }
  .note {
    margin: var(--a-4) 0 0;
    grid-template-columns: auto 1fr;
    font-size: 0.875rem;
  }
  .schritt {
    display: flex;
    gap: 10px;
    align-items: baseline;
    margin: 0;
    color: var(--text-2);
  }
  .code {
    font-size: 1.375rem;
    letter-spacing: 0.18em;
    font-variant-numeric: tabular-nums;
    min-height: 52px;
  }
  .vertrauen {
    display: grid;
    gap: 4px;
  }
  .haken {
    display: flex;
    gap: 10px;
    align-items: center;
    min-height: 36px;
    font-weight: 560;
  }
  .mock {
    margin: var(--a-5) 0 0;
    color: var(--text-3);
  }
  @media (max-width: 860px) {
    .login {
      grid-template-columns: 1fr;
    }
    .buehne {
      display: none;
    }
    .mobil {
      display: inline-flex;
    }
    .host.mobil {
      display: block;
      margin: var(--a-5) 0 var(--a-1);
      font-stretch: var(--breit);
      font-weight: 620;
      font-size: 1.125rem;
    }
    .formular {
      place-items: start center;
      padding-top: 72px;
    }
  }
</style>
