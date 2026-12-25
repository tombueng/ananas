<script>
  // "Block direct access to VMs": rules from the services with the switch on,
  // loaded with an automatic fall-back; the page confirms or reverts.
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { toast, errorText } from '../lib/state.svelte.js';
  import { resource } from '../lib/resource.svelte.js';
  import { tg } from '../lib/texte-gateway.js';

  const r = resource('/api/gateway/direct-block', { interval: 10_000 });
  const st = $derived(r.data);
  let busy = $state(false);
  let problem = $state('');

  async function act(action, msg) {
    problem = '';
    busy = true;
    try {
      await api(`/api/gateway/direct-block/${action}`, { method: 'POST', body: {} });
      toast(tg(msg), 'ok');
      await r.reload();
    } catch (e) {
      problem = errorText(e);
    } finally {
      busy = false;
    }
  }
  async function apply() {
    const ok = await confirm({ title: tg('gw.direct.confirm.title'), detail: tg('gw.direct.confirm.text'), danger: true, confirmLabel: tg('gw.direct.apply') });
    if (ok) await act('apply', 'gw.direct.applied');
  }
</script>

<section class="abschnitt" data-testid="gateway-direct">
  <div class="abschnitt-kopf"><h2 class="abschnittstitel">{tg('gw.direct.title')}</h2></div>
  <p class="leise small">{tg('gw.direct.intro')}</p>
  {#if r.error}
    <p class="problem" role="alert">{r.error.message}</p>
  {:else if st}
    {#if !st.blocked.length && !st.pending && !st.loaded}
      <p class="leise">{tg('gw.direct.none')}</p>
    {:else}
      <p>{tg('gw.direct.blocked', { l: st.blocked.join(', ') || '–' })}</p>
      <p class="leise small">
        {#if st.pending}{tg('gw.direct.pending', { t: new Date(st.deadline).toLocaleTimeString() })}{:else if st.loaded}{tg('gw.direct.loaded')}{:else}{tg('gw.direct.notloaded')}{/if}
      </p>
      <details>
        <summary>{tg('gw.direct.rules')}</summary>
        <pre class="vorschau">{st.rules}</pre>
      </details>
      {#if problem}<p class="problem" role="alert">{problem}</p>{/if}
      <div class="knoepfe">
        {#if st.pending}
          <button class="btn primary" type="button" disabled={busy} onclick={() => act('confirm', 'gw.direct.confirmed')}>{tg('gw.direct.confirm')}</button>
        {:else}
          <button class="btn primary" type="button" disabled={busy} onclick={apply}>{tg('gw.direct.apply')}</button>
        {/if}
        {#if st.pending || st.loaded}
          <button class="btn" type="button" disabled={busy} onclick={() => act('revert', 'gw.direct.reverted')}>{tg('gw.direct.revert')}</button>
        {/if}
      </div>
    {/if}
  {/if}
</section>

<style>
  .knoepfe {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .problem {
    color: var(--fehler-text);
  }
  .vorschau {
    max-height: 260px;
    overflow: auto;
    padding: 10px 12px;
    border-radius: 8px;
    background: var(--flaeche-3);
    font-size: 0.75rem;
  }
</style>
