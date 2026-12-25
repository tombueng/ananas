<script>
  import Icon from '../components/Icon.svelte';
  import PageHeader from '../components/PageHeader.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import Loading from '../components/Loading.svelte';
  import Energie from '../components/PowerSchedules.svelte';
  import AutoUpdates from '../components/AutoUpdates.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { openJob, jobsState } from '../lib/jobs.svelte.js';
  import { toast, errorText } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { relTime, dateTime } from '../lib/format.js';

  const upd = resource('/api/updates');
  // /system#power-schedules or #restart from the rail or the palette
  $effect(() => {
    if (location.hash) setTimeout(() => document.getElementById({ energie: 'power-schedules', neustart: 'restart' }[location.hash.slice(1)] || location.hash.slice(1))?.scrollIntoView({ block: 'start' }), 300);
  });
  const settings = resource('/api/system/settings');
  let time = $state('');
  let busy = $state(false);

  $effect(() => {
    if (settings.data?.reboot?.time && !time) time = settings.data.reboot.time;
  });
  const timeErr = $derived(time && !/^([01][0-9]|2[0-3]):[0-5][0-9]$/.test(time) ? t('val.time') : '');
  const upgrading = $derived(jobsState.list.some((j) => j.kind === 'upgrade' && j.state === 'running'));

  async function upgrade() {
    const u = upd.data;
    const ok = await confirm({
      title: t('sys.upgrade.q'),
      detail: t('sys.upgrade.d', { n: u?.count ?? '?' }),
      items: (u?.packages || []).slice(0, 12).map((p) => `${p.name} ${p.from || ''} → ${p.to}`),
      confirmLabel: t('sys.upgrade'),
    });
    if (!ok) return;
    busy = true;
    try {
      const r = await api('/api/system/upgrade', { method: 'POST', body: {} });
      openJob(r, t('sys.upgrade'));
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      busy = false;
    }
  }

  async function saveTime() {
    if (timeErr || !time) return;
    busy = true;
    try {
      await api('/api/system/reboot-time', { method: 'POST', body: { time } });
      toast(t('sys.time.saved', { t: time }));
      settings.reload();
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      busy = false;
    }
  }

  async function power(action) {
    let items = [];
    try {
      const [vms, cts] = await Promise.all([api('/api/vms'), api('/api/containers')]);
      items = [
        ...(vms.vms || []).filter((v) => v.state === 'running').map((v) => t('sys.power.vm', { v: v.name })),
        ...(cts.containers || []).filter((c) => c.state === 'running').map((c) => t('sys.power.ct', { c: c.name })),
      ];
    } catch {}
    const ok = await confirm({
      title: t('sys.' + action + '.q'),
      detail: t('sys.' + action + '.d') + (items.length ? ' ' + t('sys.power.affected', { n: items.length }) : ''),
      items: items.slice(0, 15),
      confirmLabel: t('sys.' + action),
      danger: true,
    });
    if (!ok) return;
    try {
      await api('/api/system/power', { method: 'POST', body: { action } });
      toast(t('sys.' + action + '.done'), 'warn', 15000);
    } catch (e) {
      toast(e.message, 'error', 8000);
    }
  }
</script>

<div class="page">
  <PageHeader title={t('sys.title')} intro={t('sys.intro')} />

  <section class="panel" aria-labelledby="upd-h">
    <div class="panel-head">
      <h2 id="upd-h"><Icon name="package" />{t('upd.title')}</h2>
      <div class="toolbar">
        <a class="btn small ghost" href="/update-history"><Icon name="clock" size={15} />{t('nav.updatehistory')}</a>
        <button class="btn small" type="button" onclick={() => upd.reload('/api/updates?refresh=1')}><Icon name="refresh" size={15} />{t('upd.check')}</button>
        <button class="btn primary small" type="button" onclick={upgrade} disabled={busy || upgrading || !upd.data?.available}>
          <Icon name="package" size={15} />{upgrading ? t('sys.upgrading') : t('sys.upgrade')}
        </button>
      </div>
    </div>
    {#if upd.loading}
      <Loading rows={3} />
    {:else if upd.error}
      <ErrorState title={errorText(upd.error, t('upd.title'))} onretry={() => upd.reload()} />
    {:else}
      {@const u = upd.data}
      <p class="lead">
        {#if !u.available}<span class="muted">{u.error}</span>
        {:else if u.count === 0}<Icon name="shieldCheck" size={17} /> {t('dash.noUpdates')}
        {:else}<strong>{t('dash.updatesAvail', { n: u.count })}</strong>
          {#if u.security}<span class="badge warn">{t('upd.security')}: {u.security}</span>{/if}{/if}
        {#if u.reboot_required}<span class="badge danger">{t('upd.reboot')}</span>{/if}
        <span class="muted small">{t('upd.checked', { t: relTime(u.checked_at) })}</span>
      </p>
      {#if u.count}
        <table class="table">
          <thead><tr><th>{t('upd.package')}</th><th>{t('sys.installed')}</th><th>{t('upd.version')}</th><th>{t('sys.source')}</th></tr></thead>
          <tbody>
            {#each u.packages as p (p.name)}
              <tr>
                <td>{p.name} {#if p.security}<span class="badge warn">{t('upd.security')}</span>{/if}</td>
                <td class="num small muted">{p.from || '–'}</td>
                <td class="num small">{p.to}</td>
                <td class="small muted">{p.suite}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      {/if}
      {#if u.unattended}
        <p class="muted small">{t('dash.lastAuto')}: {dateTime(u.unattended.last_run)} – {t('upd.result.' + u.unattended.result)}</p>
      {/if}
      <p class="muted small">{t('sys.upgrade.note')}</p>
    {/if}
  </section>

  <AutoUpdates />

  <section class="panel" aria-labelledby="rb-h">
    <div class="panel-head"><h2 id="rb-h"><Icon name="clock" />{t('sys.autoreboot')}</h2></div>
    {#if settings.data}
      {@const r = settings.data.reboot}
      {#if r.error}
        <ErrorState title={t('sys.autoreboot.unavailable')} detail={`${r.file}: ${r.error}`} />
      {:else}
        <p class="muted small">{r.auto_reboot ? t('sys.autoreboot.on') : t('sys.autoreboot.off')} <code>{r.file}</code></p>
        <form class="timeform" onsubmit={(e) => (e.preventDefault(), saveTime())} novalidate>
          <div class="field">
            <label for="rt">{t('sys.autoreboot.time')}</label>
            <input id="rt" class="input" type="time" bind:value={time} aria-invalid={!!timeErr} aria-describedby="rt-e" />
            <span id="rt-e" class="ferr">{timeErr}</span>
          </div>
          <button class="btn" type="submit" disabled={busy || !!timeErr || time === r.time}>{t('common.save')}</button>
        </form>
      {/if}
    {/if}
  </section>

  <Energie />

  <section class="panel" id="restart" aria-labelledby="pw-h">
    <div class="panel-head"><h2 id="pw-h"><Icon name="power" />{t('sys.power')}</h2></div>
    <p class="muted small">{t('sys.power.intro')}</p>
    <div class="toolbar">
      <button class="btn" type="button" onclick={() => power('reboot')}><Icon name="restart" size={15} />{t('sys.reboot')}</button>
      <button class="btn danger" type="button" onclick={() => power('poweroff')}><Icon name="power" size={15} />{t('sys.poweroff')}</button>
    </div>
  </section>
</div>

<style>
  .lead {
    display: flex;
    gap: var(--sp-2);
    align-items: center;
    flex-wrap: wrap;
  }
  .lead :global(svg) {
    color: var(--ok);
  }
  .timeform {
    display: flex;
    gap: var(--sp-3);
    align-items: flex-end;
  }
  .timeform .field {
    width: 160px;
  }
  .ferr {
    font-size: var(--fs-xs);
    color: var(--danger);
  }
  .ferr:empty {
    display: none;
  }
</style>
