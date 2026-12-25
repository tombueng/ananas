<script>
  // Btrfs quotas per share and per home subvolume (Storage page).
  import Icon from './Icon.svelte';
  import Dialog from './Dialog.svelte';
  import Meter from './Meter.svelte';
  import Loading from './Loading.svelte';
  import ErrorState from './ErrorState.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { toast, errorText } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { tq, parseQuotaSize } from '../lib/texte-quotas.js';
  import { bytes, pct } from '../lib/format.js';

  const q = resource('/api/quotas', { interval: 30_000 });
  const d = $derived(q.data);

  let busy = $state(false);
  let target = $state(null);
  let open = $state(false);
  let form = $state({ size: '', warn: '' });

  const mountsOff = $derived((d?.mounts || []).filter((m) => !m.enabled));
  const rescan = $derived((d?.mounts || []).some((m) => m.rescan));
  const sizeBytes = $derived(parseQuotaSize(form.size));
  const warnOk = $derived(form.warn === '' || (Number.isInteger(Number(form.warn)) && Number(form.warn) >= 1 && Number(form.warn) <= 99));

  async function run(fn) {
    busy = true;
    try {
      await fn();
      await q.reload();
    } catch (e) {
      toast(e.message, 'error', 10000);
    } finally {
      busy = false;
    }
  }

  async function enable(m) {
    const ok = await confirm({ title: tq('q.enable.title', { m: m.mount }), detail: tq('q.enable.detail', { m: m.mount }), confirmLabel: tq('q.enable.go'), danger: true });
    if (!ok) return;
    await run(async () => {
      await api('/api/quotas/enable', { method: 'POST', body: { mount: m.mount, confirm: true } });
      toast(tq('q.enabled', { m: m.mount }));
    });
  }

  function edit(tg) {
    target = tg;
    form = { size: tg.limit ? String(Math.round((tg.limit / 2 ** 30) * 10) / 10) + ' GB' : '', warn: tg.limit ? String(tg.warn_percent) : '' };
    open = true;
  }

  const save = () =>
    run(async () => {
      await api('/api/quotas/limit', { method: 'POST', body: { id: target.id, size: form.size, warn_percent: form.warn === '' ? 0 : Number(form.warn) } });
      open = false;
      toast(tq('q.saved', { n: target.name }));
    });

  async function remove(tg) {
    const ok = await confirm({ title: tq('q.remove.q', { n: tg.name }), detail: tq('q.remove.d'), confirmLabel: tq('q.remove') });
    if (!ok) return;
    await run(async () => {
      await api('/api/quotas/unlimit', { method: 'POST', body: { id: tg.id } });
      toast(tq('q.removed', { n: tg.name }));
    });
  }

  const level = (s) => (s === 'full' ? 'danger' : s === 'warn' ? 'warn' : 'ok');
</script>

<section class="quoten" aria-labelledby="q-t">
  <h2 class="sec" id="q-t">{tq('q.title')}</h2>
  <div class="panel">
    <p class="small muted">{tq('q.intro')}</p>
    {#if q.loading}
      <Loading rows={3} />
    {:else if q.error}
      <ErrorState title={errorText(q.error, tq('q.error'))} onretry={() => q.reload()} />
    {:else if !d.available}
      <ErrorState title={d.error || tq('q.error')} />
    {:else}
      {#each mountsOff as m (m.mount)}
        <div class="off">
          <div>
            <strong>{tq('q.off', { m: m.mount })}</strong>
            <div class="small muted">{tq('q.off.d')}</div>
            {#if m.error}<div class="small err">{m.error}</div>{/if}
          </div>
          <button class="btn small" type="button" disabled={busy} onclick={() => enable(m)}>{tq('q.enable')}</button>
        </div>
      {/each}
      {#if rescan}<p class="small hinweis"><Icon name="info" size={15} /> {tq('q.rescan')}</p>{/if}

      {#if d.targets.length}
        <table class="tabelle">
          <thead>
            <tr><th>{tq('q.col.name')}</th><th class="r">{tq('q.col.used')}</th><th class="r">{tq('q.col.limit')}</th><th>{tq('q.col.share')}</th><th></th></tr>
          </thead>
          <tbody>
            {#each d.targets as tg (tg.id)}
              <tr>
                <td>
                  <strong>{tg.name}</strong>
                  {#if tg.kind === 'home'}<span class="badge">{tq('q.kind.home')}</span>{/if}
                  <div class="small muted mono">{tg.path}</div>
                </td>
                {#if tg.state === 'unavailable'}
                  <td colspan="3" class="small muted">{tq('q.reason.' + tg.reason)}</td>
                  <td></td>
                {:else}
                  <td class="r num">{bytes(tg.used)}</td>
                  <td class="r num">{tg.limit ? bytes(tg.limit) : tq('q.nolimit')}</td>
                  <td class="anteil">
                    {#if tg.limit}
                      <Meter value={tg.used} max={tg.limit} size="sm" label={tg.name} level={level(tg.state)} />
                      <span class="small num">{pct(tg.percent)} <span class="badge {level(tg.state)}">{tq('q.state.' + tg.state)}</span></span>
                    {:else}
                      <span class="small muted">{tq('q.state.nolimit')}</span>
                    {/if}
                  </td>
                  <td class="aktion">
                    <button class="btn small" type="button" disabled={busy} onclick={() => edit(tg)}>{tg.limit ? tq('q.change') : tq('q.set')}</button>
                    {#if tg.limit}<button class="btn small ghost" type="button" disabled={busy} onclick={() => remove(tg)}>{tq('q.remove')}</button>{/if}
                  </td>
                {/if}
              </tr>
            {/each}
          </tbody>
        </table>
      {:else}
        <p class="muted">{tq('q.empty')}</p>
      {/if}

      <p class="small muted">{tq('q.user.note')}</p>
      {#if d.homes_total > 0}
        <p class="small muted">{d.homes_subvolume === 0 ? tq('q.homes.none', { t: d.homes_total }) : tq('q.homes.some', { s: d.homes_subvolume, t: d.homes_total })}</p>
      {/if}
      <p class="small muted">{tq('q.status.file')}</p>
    {/if}
  </div>
</section>

<Dialog bind:open side title={target ? tq('q.dialog.title', { n: target.name }) : ''}>
  {#if target}
    <form class="form" onsubmit={(e) => (e.preventDefault(), sizeBytes === sizeBytes && warnOk && save())} novalidate>
      <p class="small muted">{tq('q.dialog.d', { u: bytes(target.used) })}</p>
      <div class="field">
        <label for="q-size">{tq('q.size')}</label>
        <input id="q-size" class="input" bind:value={form.size} placeholder="500 GB" autocomplete="off" inputmode="decimal" aria-invalid={!!form.size && Number.isNaN(sizeBytes)} />
        <span class="fhint">{tq('q.size.h')}</span>
      </div>
      <div class="field">
        <label for="q-warn">{tq('q.warn')}</label>
        <input id="q-warn" class="input kurz" bind:value={form.warn} placeholder={String(d?.warn_default ?? 90)} inputmode="numeric" aria-invalid={!warnOk} />
        <span class="fhint">{tq('q.warn.h', { d: d?.warn_default ?? 90 })}</span>
      </div>
      {#if !Number.isNaN(sizeBytes) && sizeBytes < target.used}
        <p class="small err" role="alert">{tq('q.below')}</p>
      {/if}
      <div class="knoepfe">
        <button class="btn" type="button" onclick={() => (open = false)}>{t('common.cancel')}</button>
        <button class="btn primary" type="submit" disabled={busy || Number.isNaN(sizeBytes) || !warnOk}>{tq('q.save')}</button>
      </div>
    </form>
  {/if}
</Dialog>

<style>
  .sec {
    font-size: var(--fs-lg);
    margin-top: var(--sp-2);
  }
  .panel {
    display: grid;
    gap: var(--sp-3);
  }
  .off {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: var(--sp-3);
    flex-wrap: wrap;
    padding: var(--sp-3) var(--sp-4);
    border-radius: var(--r-app, 8px);
    box-shadow: inset 0 0 0 1px var(--line);
  }
  .hinweis {
    display: flex;
    gap: var(--sp-2);
    align-items: center;
    margin: 0;
  }
  .tabelle {
    width: 100%;
    border-collapse: collapse;
  }
  @media (max-width: 700px) {
    .tabelle {
      display: block;
      overflow-x: auto;
    }
  }
  .tabelle th,
  .tabelle td {
    text-align: left;
    padding: var(--sp-2) var(--sp-3);
    border-top: 1px solid var(--line);
    vertical-align: middle;
  }
  .tabelle thead th {
    border-top: 0;
    font-size: var(--fs-xs);
    color: var(--muted);
    font-weight: 600;
  }
  .r {
    text-align: right !important;
  }
  .anteil {
    min-width: 11rem;
    display: grid;
    gap: 3px;
  }
  .aktion {
    display: flex;
    gap: var(--sp-2);
    justify-content: flex-end;
    flex-wrap: wrap;
  }
  .mono {
    font-family: var(--mono);
    overflow-wrap: anywhere;
  }
  .err {
    color: var(--danger);
    margin: 0;
  }
  .kurz {
    max-width: 8rem;
  }
  .knoepfe {
    display: flex;
    gap: var(--sp-2);
    flex-wrap: wrap;
  }
</style>
