<script>
  // Disk limits of tenants (device administrator): the plan for switching btrfs quotas on for the volume
  // (nothing happens before the confirmation), the state per tenant (used / limit / percent, warning from 90 %)
  // and the way back. Honest when a limit is stored but not enforced.
  import Icon from './Icon.svelte';
  import Meter from './Meter.svelte';
  import Loading from './Loading.svelte';
  import ErrorState from './ErrorState.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { toast, errorText } from '../lib/state.svelte.js';
  import { ibytes, num } from '../lib/format.js';
  import { tt } from '../lib/texte-tenants.js';

  let { onchange = () => {} } = $props();
  const res = resource('/api/tenants/quotas');
  const d = $derived(res.data);
  let busy = $state(false);

  async function post(path, okMsg) {
    busy = true;
    try {
      const r = await api('/api/tenants/quotas/' + path, { method: 'POST', body: { confirm: true } });
      toast(okMsg);
      if (r?.warnings?.length) toast(tt('tn.warnings', { w: r.warnings.join('; ') }), 'warn', 9000);
      await res.reload();
      onchange();
    } catch (e) {
      toast(e.message, 'error', 9000);
    } finally {
      busy = false;
    }
  }
  async function enable() {
    const ok = await confirm({ title: tt('qp.enable.q', { m: d.mount }), detail: tt('qp.enable.d') + ' (' + d.enable_command + ')', confirmLabel: tt('qp.enable.go') });
    if (ok) await post('enable', tt('qp.enabled'));
  }
  async function disable() {
    const ok = await confirm({ title: tt('qp.disable.q', { m: d.mount }), detail: tt('qp.disable.d') + ' (' + d.disable_command + ')', confirmLabel: tt('qp.disable.go'), danger: true });
    if (ok) await post('disable', tt('qp.disabled'));
  }
  const level = (s) => (s === 'full' ? 'danger' : s === 'warn' ? 'warn' : 'ok');
</script>

<section class="abschnitt" aria-labelledby="qp-h">
  <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="qp-h">{tt('qp.title')}</h2></div>
  {#if res.loading}
    <Loading rows={3} />
  {:else if res.error}
    <ErrorState title={errorText(res.error, tt('qp.title'))} onretry={() => res.reload()} />
  {:else}
    <p class="leise small">{tt('qp.intro')}</p>
    {#if !d.available}
      <p class="hinweis" role="note"><Icon name="info" size={16} />{tt('qp.na')}</p>
    {:else}
      <p class="status-zeile">
        <span class="status {d.enabled ? '' : 'warn'}"><span class="led {d.enabled ? 'ok' : 'warn'}" aria-hidden="true"></span>
          <span class="wort">{tt(d.enabled ? 'qp.state.on' : 'qp.state.off', { m: d.mount })}</span></span>
      </p>
      {#if d.rescan}<p class="leise small">{tt('qp.rescan')}</p>{/if}
      {#if d.limits_not_enforced > 0 && d.enabled}<p class="leise small">{tt('qp.notenforced', { n: d.limits_not_enforced })}</p>{/if}
      <div class="plan">
        <h3>{tt('qp.plan.title')}</h3>
        <p class="small">{tt('qp.plan.cmd', { c: d.enable_command })}</p>
        <p class="small">{tt('qp.plan.load')}</p>
        <p class="small leise">{tt('qp.plan.undo', { c: d.disable_command })}</p>
        <div class="knoepfe">
          {#if !d.enabled}
            <button class="btn primary small" type="button" onclick={enable} disabled={busy}>{tt('qp.enable')}</button>
          {:else}
            <button class="btn small" type="button" onclick={() => post('sync', tt('qp.synced'))} disabled={busy}>{tt('qp.sync')}</button>
            <button class="btn small ghost" type="button" onclick={disable} disabled={busy}>{tt('qp.disable')}</button>
          {/if}
        </div>
      </div>
    {/if}
    {#if d.tenants.length}
      <div class="gruppe">
        <table class="table quoten">
          <thead>
            <tr>
              <th scope="col">{tt('tn.col.tenant')}</th>
              <th scope="col">{tt('qp.col.limit')}</th>
              <th scope="col">{tt('qp.col.used')}</th>
              <th scope="col">{tt('qp.col.state')}</th>
            </tr>
          </thead>
          <tbody>
            {#each d.tenants as x (x.id)}
              {@const q = x.quota}
              <tr>
                <td data-titel={tt('tn.col.tenant')}>{x.name} <span class="num leise small">{x.id}</span></td>
                <td class="num" data-titel={tt('qp.col.limit')}>{q.disk_gb ? q.disk_gb + ' GB' : tt('tn.unlimited')}</td>
                <td data-titel={tt('qp.col.used')}>
                  {#if q.used_known}
                    <span class="num">{ibytes(q.used)}{#if q.limit} · {num(q.percent, 0)} %{/if}</span>
                    {#if q.limit}<Meter value={q.used} max={q.limit} label={x.name} level={level(q.state)} size="sm" />{/if}
                  {:else}<span class="leise">–</span>{/if}
                </td>
                <td data-titel={tt('qp.col.state')}>
                  <span class="etikett" class:fehler={q.state === 'full'} class:warn={q.state === 'warn'}>{tt('qp.state.' + q.state)}</span>
                  {#if q.enforced}<span class="leise small"> {tt('q.enforced')}</span>{/if}
                  {#if q.disk_gb > 0 && !q.enforced}<span class="leise small"> {tt('q.notenforced', { n: q.disk_gb })}</span>{/if}
                  {#if q.mismatch}<span class="leise small"> {tt('q.mismatch', { n: q.disk_gb })}</span>{/if}
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  {/if}
</section>

<style>
  .plan {
    margin: var(--a-3) 0;
    padding: var(--a-4);
    border: 1px solid var(--linie);
    border-radius: 12px;
    background: var(--flaeche-2);
  }
  .plan h3 {
    margin: 0 0 var(--a-2);
    font-size: var(--t-md, 0.9375rem);
  }
  .knoepfe {
    display: flex;
    gap: var(--a-2);
    margin-top: var(--a-3);
  }
  .status-zeile {
    margin: var(--a-2) 0;
  }
</style>
