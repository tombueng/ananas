<script>
  // Firewall with automatic ban after failed attempts: state, current bans,
  // manual ban/lift, event log, rules for the automatic bans, preview of the
  // nft rules, activation with an automatic fall-back and the emergency switch.
  import PageHeader from '../components/PageHeader.svelte';
  import Icon from '../components/Icon.svelte';
  import Loading from '../components/Loading.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import Toggle from '../components/Toggle.svelte';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { toast, errorText } from '../lib/state.svelte.js';
  import { resource } from '../lib/resource.svelte.js';
  import { duration } from '../lib/format.js';
  import { tf } from '../lib/texte-guard.js';

  const r = resource('/api/guard', { interval: 10_000 });
  const st = $derived(r.data);
  let busy = $state('');
  let problem = $state('');
  let form = $state(null);
  let formFor = '';
  let banAddr = $state('');
  let banMin = $state(60);
  let banReason = $state('');

  // the form follows the stored settings until it has been edited
  $effect(() => {
    if (st && JSON.stringify(st.settings) !== formFor) {
      formFor = JSON.stringify(st.settings);
      form = { ...st.settings };
    }
  });

  const state = $derived(!st ? 'off' : st.pending ? 'pending' : st.loaded ? 'active' : st.enabled ? 'offline' : 'off');
  const led = { active: 'ok', pending: 'warn', offline: 'warn', off: 'aus' };
  const when = (iso) => new Date(iso).toLocaleString();

  async function post(path, body, ok, key = path) {
    problem = '';
    busy = key;
    try {
      r.data = await api('/api/guard/' + path, { method: 'POST', body });
      if (ok) toast(ok, 'ok');
    } catch (e) {
      problem = errorText(e);
    } finally {
      busy = '';
    }
  }

  async function activate() {
    if (await confirm({ title: tf('fw.activate.title'), detail: tf('fw.activate.detail'), danger: true, confirmLabel: tf('fw.activate.go') })) {
      await post('apply', {}, tf('fw.activated'));
    }
  }
  async function panic() {
    if (await confirm({ title: tf('fw.panic.title'), detail: tf('fw.panic.detail'), danger: true, confirmLabel: tf('fw.panic.go') })) {
      await post('off', {}, tf('fw.off'));
    }
  }
  async function unban(b) {
    if (await confirm({ title: tf('fw.unban.title', { a: b.addr }), detail: tf('fw.unban.detail'), confirmLabel: tf('fw.unban.go') })) {
      await post('unban', { addr: b.addr, confirm: true }, tf('fw.unbanned', { a: b.addr }), 'unban:' + b.addr);
    }
  }
  async function ban() {
    const a = banAddr.trim();
    if (!a) return;
    const m = Number(banMin) || 60;
    if (await confirm({ title: tf('fw.ban.confirm.title', { a, m }), detail: tf('fw.ban.confirm.detail'), danger: true, confirmLabel: tf('fw.ban.confirm.go') })) {
      await post('ban', { addr: a, minutes: m, reason: banReason, confirm: true }, tf('fw.banned', { a }), 'ban');
      if (!problem) {
        banAddr = '';
        banReason = '';
      }
    }
  }
  async function save() {
    const n = (v) => Number(v) || 0;
    const s = { ...form, threshold: n(form.threshold), ssh_threshold: n(form.ssh_threshold), window_minutes: n(form.window_minutes), ban_minutes: n(form.ban_minutes), max_ban_hours: n(form.max_ban_hours) };
    await post('settings', { settings: s }, tf('fw.set.saved'));
  }
  const dirty = $derived(form && st && JSON.stringify(form) !== JSON.stringify(st.settings));
</script>

<div class="page firewall">
  <PageHeader title={tf('fw.title')} intro={tf('fw.intro')}>
    <button class="btn small" type="button" onclick={() => r.reload()}><Icon name="refresh" size={15} />{tf('fw.refresh')}</button>
  </PageHeader>

  {#if r.loading && !st}
    <Loading rows={5} />
  {:else if r.error && !st}
    <ErrorState title={r.error.message} onretry={() => r.reload()} />
  {:else if st}
    <section class="abschnitt" aria-labelledby="fw-state" data-testid="firewall-state">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="fw-state">{tf('fw.state')}</h2></div>
      <div class="hinweis {state === 'active' || state === 'off' ? '' : 'warn'}" role="status">
        <span class="led {led[state]}" aria-hidden="true"></span>
        <div>
          <div class="titel">{tf('fw.s.' + state)}</div>
          <div class="text">
            {#if state === 'pending'}{tf('fw.s.pending.d', { t: new Date(st.deadline).toLocaleTimeString() })}{:else if state === 'active'}{tf('fw.s.active.d', { t: st.table })}{:else}{tf('fw.s.' + state + '.d')}{/if}
          </div>
        </div>
        <span></span>
      </div>
      {#if problem}<p class="problem" role="alert">{problem}</p>{/if}
      <div class="knoepfe">
        {#if st.pending}
          <button class="btn primary" type="button" disabled={!!busy} onclick={() => post('confirm', {}, tf('fw.confirmed'))}>{tf('fw.confirm')}</button>
          <button class="btn" type="button" disabled={!!busy} onclick={() => post('revert', {}, tf('fw.reverted'))}>{tf('fw.revert')}</button>
        {:else if state === 'off' || state === 'offline'}
          <button class="btn primary" type="button" disabled={!!busy} onclick={activate}>{tf('fw.activate')}</button>
        {/if}
        {#if state !== 'off' || st.enabled}
          <button class="btn danger" type="button" disabled={!!busy} onclick={panic}>{tf('fw.panic')}</button>
        {/if}
      </div>
      <p class="leise small">{tf('fw.exempt', { p: st.exempt_ports.join(', ') })}</p>
    </section>

    <section class="abschnitt" aria-labelledby="fw-bans" data-testid="firewall-bans">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="fw-bans">{tf('fw.bans')}</h2><span class="neben">{st.bans.length}</span></div>
      {#if !st.bans.length}
        <EmptyState icon="shieldCheck" title={tf('fw.bans.none')} />
      {:else}
        <div class="tabelle-rahmen gruppe">
          <table class="table">
            <thead>
              <tr>
                <th>{tf('fw.col.addr')}</th>
                <th>{tf('fw.col.reason')}</th>
                <th>{tf('fw.col.source')}</th>
                <th>{tf('fw.col.rest')}</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              {#each st.bans as b (b.addr)}
                <tr>
                  <td class="kennung">{b.addr}<span class="block leise small">{tf('fw.col.since')} {when(b.since)}</span></td>
                  <td>{b.reason}{#if b.offence > 1}<span class="block leise small">{tf('fw.offence', { n: b.offence })}</span>{/if}</td>
                  <td>{b.manual ? tf('fw.manual') : b.source}</td>
                  <td class="num">{duration(b.remaining_seconds)}</td>
                  <td><button class="btn small" type="button" disabled={!!busy} onclick={() => unban(b)}>{tf('fw.unban')}</button></td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}

      <h3 class="unterzeile">{tf('fw.ban.title')}</h3>
      <form class="zeile" onsubmit={(e) => { e.preventDefault(); ban(); }}>
        <label class="feld">{tf('fw.ban.addr')}<input class="input" bind:value={banAddr} autocomplete="off" spellcheck="false" placeholder="203.0.113.7" required /><span class="leise small">{tf('fw.ban.addr.h')}</span></label>
        <label class="feld">{tf('fw.ban.min')}<input class="input kurz" type="number" min="1" max="43200" bind:value={banMin} /></label>
        <label class="feld">{tf('fw.ban.reason')}<input class="input" maxlength="80" bind:value={banReason} /></label>
        <button class="btn" type="submit" disabled={!!busy || state === 'off' || state === 'offline'}>{tf('fw.ban.go')}</button>
      </form>
      {#if state === 'off' || state === 'offline'}<p class="leise small">{tf('fw.need.active')}</p>{/if}
    </section>

    <section class="abschnitt" aria-labelledby="fw-set" data-testid="firewall-settings">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="fw-set">{tf('fw.settings')}</h2></div>
      {#if form}
        <div class="schalter">
          <Toggle bind:checked={form.login} label={tf('fw.set.login')} hint={tf('fw.set.login.h')} />
          <Toggle bind:checked={form.ssh} label={tf('fw.set.ssh')} hint={tf('fw.set.ssh.h')} />
          <Toggle checked={false} disabled label={tf('fw.set.gateway')} hint={tf('fw.set.gateway.h')} />
        </div>
        <div class="zeile">
          <label class="feld">{tf('fw.set.threshold')}<input class="input kurz" type="number" min="1" max="100" bind:value={form.threshold} /></label>
          <label class="feld">{tf('fw.set.ssh_threshold')}<input class="input kurz" type="number" min="1" max="1000" bind:value={form.ssh_threshold} /></label>
          <label class="feld">{tf('fw.set.window')}<input class="input kurz" type="number" min="1" max="10080" bind:value={form.window_minutes} /></label>
          <label class="feld">{tf('fw.set.ban')}<input class="input kurz" type="number" min="1" max="10080" bind:value={form.ban_minutes} /></label>
          <label class="feld">{tf('fw.set.max')}<input class="input kurz" type="number" min="1" max="720" bind:value={form.max_ban_hours} /></label>
        </div>
        <p class="leise small">{tf('fw.set.note')}</p>
        <div class="knoepfe"><button class="btn primary" type="button" disabled={!!busy || !dirty} onclick={save}>{tf('fw.set.save')}</button></div>
      {/if}
      <h3 class="unterzeile">{tf('fw.never')}</h3>
      <p class="leise small">{tf('fw.never.d')}</p>
      <p class="kennung">{st.never_ban.join(', ')}</p>
    </section>

    <section class="abschnitt" aria-labelledby="fw-ev" data-testid="firewall-events">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="fw-ev">{tf('fw.events')}</h2></div>
      {#if !st.events.length}
        <p class="leise">{tf('fw.events.none')}</p>
      {:else}
        <ul class="ereignisse">
          {#each st.events as e, i (i)}
            <li>
              <span class="zeit leise small">{when(e.time)}</span>
              <span class="art">{tf('fw.ev.' + e.kind)}</span>
              {#if e.addr}<span class="kennung">{e.addr}</span>{/if}
              {#if e.detail}<span class="leise small">{e.detail}</span>{/if}
              {#if e.actor}<span class="leise small">· {e.actor}</span>{/if}
            </li>
          {/each}
        </ul>
      {/if}
    </section>

    <section class="abschnitt" aria-labelledby="fw-rules">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="fw-rules">{tf('fw.rules')}</h2></div>
      <p class="leise small">{tf('fw.rules.d')}</p>
      <details>
        <summary>{st.table}</summary>
        <pre class="vorschau">{st.rules}</pre>
      </details>
    </section>
  {/if}
</div>

<style>
  .block {
    display: block;
  }
  .knoepfe {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin: 10px 0;
  }
  .problem {
    color: var(--fehler-text);
  }
  .zeile {
    display: flex;
    flex-wrap: wrap;
    gap: 12px;
    align-items: flex-end;
    margin: 8px 0;
  }
  .feld {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 0.85rem;
  }
  .kurz {
    width: 7rem;
  }
  .schalter {
    display: grid;
    gap: 10px;
    margin-bottom: 12px;
  }
  .unterzeile {
    margin: 18px 0 6px;
    font-size: 0.95rem;
  }
  .ereignisse {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 4px;
  }
  .ereignisse li {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 10px;
    align-items: baseline;
  }
  .zeit {
    min-width: 11rem;
  }
  .art {
    font-weight: 600;
  }
  .vorschau {
    max-height: 320px;
    overflow: auto;
    padding: 10px 12px;
    border-radius: 8px;
    background: var(--flaeche-3);
    font-size: 0.75rem;
  }
</style>
