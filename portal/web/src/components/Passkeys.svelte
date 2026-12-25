<script>
  // Passkeys (WebAuthn): add, rename and remove. Shown only when the server has
  // [auth] passkeys on. `pflicht`: the forced set-up screen (group needs a second factor).
  import Icon from './Icon.svelte';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { app, toast } from '../lib/state.svelte.js';
  import { dateTime, relTime } from '../lib/format.js';
  import { createPasskey, passkeysSupported, cancelled } from '../lib/passkey.js';
  import { tp } from '../lib/texte-passkeys.js';

  let { pflicht = false, onfertig = () => {} } = $props();

  let daten = $state(null);
  let fehler = $state('');
  let busy = $state(false);
  let neu = $state(null); // {name} while the form is open
  let umbenennen = $state(null); // {id, name}
  let entf = $state(null); // {p, password}: removal that asks for the password

  const hier = $derived(!!app.meta?.passkeys);
  const liste = $derived(daten?.passkeys || []);

  async function laden() {
    try {
      daten = await api('/api/account/passkeys');
    } catch (e) {
      fehler = e.message;
    }
  }
  laden();

  const fehlerText = (e) =>
    e.code === 'bad_passkey' ? tp('pk.err.bad_passkey')
    : ['password_required', 'totp_required'].includes(e.code) ? tp('pk.err.' + e.code)
    : e.code === 'denied' ? tp('pk.err.denied')
    : e.code === 'conflict' ? tp('pk.err.conflict')
    : tp('pk.err.allgemein', { m: e.message });

  async function anlegen(e) {
    e.preventDefault();
    busy = true;
    fehler = '';
    try {
      const o = await api('/api/account/passkeys/register/start', { method: 'POST', body: neu.password ? { password: neu.password } : {} });
      const body = await createPasskey(o, neu.name.trim() || tp('pk.name.vorgabe'));
      const p = await api('/api/account/passkeys/register/finish', { method: 'POST', body });
      toast(tp('pk.angelegt', { n: p.name }));
      neu = null;
      await laden();
      if (pflicht) onfertig();
    } catch (err) {
      fehler = cancelled(err) ? tp('pk.abgebrochen') : fehlerText(err);
    } finally {
      busy = false;
    }
  }

  async function speichern(e) {
    e.preventDefault();
    busy = true;
    fehler = '';
    try {
      await api(`/api/account/passkeys/${encodeURIComponent(umbenennen.id)}/rename`, { method: 'POST', body: { name: umbenennen.name } });
      umbenennen = null;
      await laden();
    } catch (err) {
      fehler = fehlerText(err);
    } finally {
      busy = false;
    }
  }

  async function entfernen(p) {
    if (daten.password_required) {
      entf = { p, password: '' }; // not a fresh login: the password is asked for inline
      return;
    }
    const ok = await confirm({ title: tp('pk.entfernen.q', { n: p.name }), detail: tp('pk.entfernen.d'), confirmLabel: tp('pk.entfernen'), danger: true });
    if (ok) await loeschen(p, '');
  }
  async function loeschen(p, password) {
    busy = true;
    fehler = '';
    try {
      await api(`/api/account/passkeys/${encodeURIComponent(p.id)}/remove`, { method: 'POST', body: password ? { password } : {} });
      toast(tp('pk.entfernt'));
      entf = null;
      await laden();
    } catch (err) {
      fehler = fehlerText(err);
    } finally {
      busy = false;
    }
  }
</script>

{#if daten?.enabled}
  <section class="gruppe pk" aria-labelledby="pk-t">
    <div class="kopf">
      <span class="app-symbol gehaeuse"><Icon name="key" size={22} /><span class="led {liste.length ? 'ok' : pflicht || daten.required ? 'warn' : 'aus'}"></span></span>
      <div>
        <h2 id="pk-t">{tp('pk.titel')}</h2>
        <p class="muted">{liste.length ? tp('pk.intro.an', { n: liste.length }) : daten.required || pflicht ? tp('pk.pflicht') : tp('pk.aus')}</p>
      </div>
    </div>

    {#if !passkeysSupported()}
      <p class="leise small">{tp('pk.browser.nicht')}</p>
    {:else if !hier}
      <p class="leise small">{tp('pk.hier.nicht', { rp: app.meta?.passkey_rp || '' })}</p>
    {/if}
    {#if fehler}<p class="err" role="alert"><span class="led fehler" aria-hidden="true"></span>{fehler}</p>{/if}

    {#if liste.length}
      <ul class="liste">
        {#each liste as p (p.id)}
          <li class="zeile">
            <span class="symbol"><Icon name="key" size={18} /></span>
            <div class="text">
              {#if umbenennen?.id === p.id}
                <form class="inline" onsubmit={speichern}>
                  <input class="input" aria-label={tp('pk.name')} bind:value={umbenennen.name} maxlength="64" required />
                  <button class="btn primary small" type="submit" disabled={busy || !umbenennen.name.trim()}>{tp('pk.speichern')}</button>
                  <button class="btn small" type="button" onclick={() => (umbenennen = null)}>×</button>
                </form>
              {:else}
                <div class="name">
                  {p.name}
                  {#if p.synced}<span class="marke" title={tp('pk.synced.h')}>{tp('pk.synced')}</span>{/if}
                  {#if p.uv}<span class="marke">{tp('pk.uv')}</span>{/if}
                </div>
              {/if}
              <dl class="werte small">
                <div><dt>{tp('pk.seit')}</dt><dd>{dateTime(p.created)}</dd></div>
                <div><dt>{tp('pk.zuletzt')}</dt><dd title={p.last_used ? dateTime(p.last_used) : ''}>{p.last_used ? relTime(p.last_used) : tp('pk.nie')}</dd></div>
              </dl>
            </div>
            <div class="knoepfe">
              <button class="btn small" type="button" disabled={busy} onclick={() => (umbenennen = { id: p.id, name: p.name })}>{tp('pk.umbenennen')}</button>
              <button class="btn small" type="button" disabled={busy} onclick={() => entfernen(p)}>{tp('pk.entfernen')}</button>
            </div>
          </li>
        {/each}
      </ul>
      {#if liste.length === 1}<p class="leise small">{tp('pk.letzte')}</p>{/if}
    {/if}

    {#if entf}
      <form class="neu" onsubmit={(e) => { e.preventDefault(); loeschen(entf.p, entf.password); }}>
        <div class="field">
          <label for="pk-pw">{tp('pk.entfernen.pw')}</label>
          <input id="pk-pw" class="input" type="password" autocomplete="current-password" bind:value={entf.password} />
          <span class="leise small">{tp('pk.entfernen.q', { n: entf.p.name })} {tp('pk.entfernen.d')}</span>
        </div>
        <button class="btn danger solid" type="submit" disabled={busy || !entf.password}>{tp('pk.entfernen')}</button>
        <button class="btn" type="button" disabled={busy} onclick={() => (entf = null)}>×</button>
      </form>
    {:else if neu}
      <form class="neu" onsubmit={anlegen}>
        <div class="field">
          <label for="pk-name">{tp('pk.name')}</label>
          <input id="pk-name" class="input" bind:value={neu.name} maxlength="64" aria-describedby="pk-name-h" />
          <span class="leise small" id="pk-name-h">{tp('pk.name.h')}</span>
        </div>
        {#if daten.password_required}
          <div class="field">
            <label for="pk-pw2">{tp('pk.entfernen.pw')}</label>
            <input id="pk-pw2" class="input" type="password" autocomplete="current-password" bind:value={neu.password} aria-describedby="pk-pw2-h" />
            <span class="leise small" id="pk-pw2-h">{tp('pk.pw.h')}</span>
          </div>
        {/if}
        <button class="btn primary" type="submit" disabled={busy || (daten.password_required && !neu.password)}>{busy ? tp('pk.warten') : tp('pk.anlegen')}</button>
        <button class="btn" type="button" disabled={busy} onclick={() => (neu = null)}>×</button>
      </form>
    {:else if passkeysSupported() && hier && liste.length < (daten.max || 10)}
      <div><button class="btn primary" type="button" disabled={busy} onclick={() => (neu = { name: '', password: '' })}><Icon name="plus" size={15} />{tp('pk.neu')}</button></div>
    {/if}
  </section>
{/if}

<style>
  .pk {
    display: grid;
    gap: var(--a-5);
    padding: var(--a-6);
  }
  .kopf {
    display: grid;
    grid-template-columns: auto 1fr;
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
  .marke {
    font-size: 0.75rem;
    font-weight: 560;
    padding: 1px 8px;
    border-radius: 999px;
    border: 1px solid var(--linie);
    color: var(--text-2);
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
  .knoepfe,
  .inline {
    display: flex;
    gap: var(--a-2);
    flex-wrap: wrap;
  }
  .neu {
    display: flex;
    gap: var(--a-3);
    align-items: end;
    flex-wrap: wrap;
  }
  @container (max-width: 600px) {
    .zeile {
      grid-template-columns: auto minmax(0, 1fr);
    }
    .knoepfe {
      grid-column: 1 / -1;
    }
  }
</style>
