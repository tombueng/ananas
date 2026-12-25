<script>
  // "Automatic updates": app updates (ananas-appupdate), Home Assistant, Debian. Shown on the
  // system page. Reading and changing are for administrators; every change asks first.
  import Icon from './Icon.svelte';
  import Segmented from './Segmented.svelte';
  import Toggle from './Toggle.svelte';
  import Loading from './Loading.svelte';
  import ErrorState from './ErrorState.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { openJob, jobsState } from '../lib/jobs.svelte.js';
  import { app, toast, errorText } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { tu } from '../lib/texte-autoupdate.js';
  import { relTime, dateTime } from '../lib/format.js';

  const st = resource('/api/updates/auto', { interval: 60_000 });
  const d = $derived(st.data);
  const docker = $derived(app.meta?.capabilities?.docker !== false);
  let busy = $state(false);
  let rev = $state(0); // re-creates the mode switches after a refused change

  // ---- Home Assistant form ----
  let form = $state({ enabled: true, apps: true, supervisor: true, core: true, os: true, time: '02:30' });
  let formFor = $state('');
  $effect(() => {
    const s = d?.ha?.settings;
    if (!s) return;
    const key = JSON.stringify(s);
    if (key !== formFor) {
      formFor = key;
      form = { enabled: s.enabled, apps: s.apps, supervisor: s.supervisor, core: s.core, os: s.os, time: s.time || '02:30' };
    }
  });
  const timeOk = $derived(/^([01][0-9]|2[0-3]):[0-5][0-9]$/.test(form.time));
  const PARTS = ['apps', 'supervisor', 'core', 'os'];
  const dirty = $derived(!!d?.ha && (form.enabled !== d.ha.settings.enabled || form.time !== (d.ha.settings.time || '02:30') || PARTS.some((p) => form[p] !== d.ha.settings[p])));

  // quicker refresh while an update run is going on, and after a check job ended
  const haRunning = $derived(!!d?.ha?.running);
  $effect(() => {
    if (!haRunning) return;
    const id = setInterval(() => st.reload(), 5000);
    return () => clearInterval(id);
  });
  const checking = $derived(jobsState.list.some((j) => j.kind === 'ha-update-check' && j.state === 'running'));
  let wasChecking = false;
  $effect(() => {
    if (wasChecking && !checking) st.reload();
    wasChecking = checking;
  });

  const modeName = (m) => tu('au.mode.' + m);
  const MODES = $derived([
    ['auto', modeName('auto')],
    ['notify', modeName('notify')],
    ['off', modeName('off')],
  ]);

  async function setMode(p, mode) {
    if (mode === p.mode) return;
    const ok = await confirm({ title: tu('au.mode.q', { n: p.name, m: modeName(mode) }), detail: tu('au.mode.' + mode + '.d') + ' ' + tu('au.change.log'), confirmLabel: tu('au.confirm') });
    if (ok) {
      busy = true;
      try {
        await api(`/api/updates/auto/apps/${encodeURIComponent(p.name)}`, { method: 'PUT', body: { mode, confirm: 'updates.app_mode:' + p.name } });
        toast(tu('au.mode.saved', { n: p.name, m: modeName(mode) }));
      } catch (e) {
        toast(e.message, 'error', 8000);
      } finally {
        busy = false;
      }
    }
    rev++;
    await st.reload();
  }

  const partName = (p) => tu('au.ha.' + p);

  async function saveHA() {
    if (!timeOk || !dirty) return;
    const s = d.ha.settings;
    const items = [];
    if (form.enabled !== s.enabled) items.push(tu(form.enabled ? 'au.ha.item.master.on' : 'au.ha.item.master.off'));
    if (form.time !== (s.time || '02:30')) items.push(tu('au.ha.item.time', { t: form.time }));
    for (const p of PARTS) if (form[p] !== s[p]) items.push(tu(form[p] ? 'au.ha.item.part.on' : 'au.ha.item.part.off', { p: partName(p) }));
    const ok = await confirm({ title: tu('au.ha.save.q'), detail: tu('au.ha.save.d') + ' ' + tu('au.change.log'), items, confirmLabel: tu('au.ha.save') });
    if (!ok) return;
    busy = true;
    try {
      await api('/api/updates/auto/ha', { method: 'PUT', body: { ...form, confirm: 'updates.ha_settings' } });
      toast(tu('au.ha.saved'));
      formFor = '';
      await st.reload();
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      busy = false;
    }
  }

  async function checkHA() {
    busy = true;
    try {
      const ref = await api('/api/updates/auto/ha/check', { method: 'POST', body: {} });
      openJob(ref, tu('au.ha.check.title'));
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      busy = false;
    }
  }

  async function runHA() {
    const on = PARTS.filter((p) => d.ha.settings[p]).map(partName);
    const ok = await confirm({
      title: tu('au.ha.run.q'),
      detail: tu('au.ha.run.d', { p: on.length ? on.join(', ') : tu('au.ha.run.parts') }) + ' ' + tu('au.change.log'),
      confirmLabel: tu('au.ha.run'),
      danger: true,
    });
    if (!ok) return;
    busy = true;
    try {
      await api('/api/updates/auto/ha/run', { method: 'POST', body: { confirm: 'updates.ha_run' } });
      toast(tu('au.ha.run.started'));
      await st.reload();
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      busy = false;
    }
  }

  const resultClass = (r) => ({ current: 'ok', updated: 'ok', check: 'ok', notify_only: 'warn', rolled_back: 'warn', error: 'danger', failed: 'danger', failed_rollback_failed: 'danger', running: 'info' })[r] || '';
  const hhmm = (unix) => (unix ? new Date(unix * 1000).toTimeString().slice(0, 5) : '');
  const hs = $derived(d?.ha?.status);
  // what a finished update run had pending is now installed: only checks and failed runs list it as waiting
  const showPending = $derived(!!hs && (hs.check_only || !['updated', 'current'].includes(hs.result)));
  const lastRun = $derived(hs && !hs.check_only ? hs : hs?.previous || null); // last real run
</script>

<section class="panel" id="auto-updates" aria-labelledby="au-h">
  <div class="panel-head">
    <h2 id="au-h"><Icon name="refresh" />{tu('au.title')}</h2>
    <div class="toolbar"><a class="btn small ghost" href="/update-history"><Icon name="clock" size={15} />{tu('au.history')}</a></div>
  </div>
  <p class="muted small">{tu('au.intro')}</p>

  {#if st.loading}
    <Loading rows={3} />
  {:else if st.error}
    <ErrorState title={errorText(st.error, tu('au.title'))} onretry={() => st.reload()} />
  {:else}
    <!-- ================= apps ================= -->
    {#if docker}
      <div class="part" id="au-apps">
        <h3>{tu('au.apps.title')}</h3>
        {#if !d.apps.available}
          <p class="muted small">{tu('au.apps.missing')}</p>
        {:else}
          <p class="muted small">{tu('au.apps.intro')}</p>
          <p class="hinweis" role="note"><Icon name="shieldCheck" size={16} /><span>{tu('au.apps.safe')}</span></p>
          {#if d.apps.error}<p class="ferr">{tu('au.apps.error', { e: d.apps.error })}</p>{/if}
          <p class="meta small">
            {#if d.apps.as_of}<span>{tu('au.apps.checked', { t: dateTime(d.apps.as_of) })}</span>{/if}
            {#if d.apps.running}<span class="badge info">{tu('au.apps.running')}</span>{/if}
            {#if d.apps.timer.found && d.apps.timer.enabled && d.apps.timer.next}
              <span>{tu('au.next')}: <strong>{dateTime(d.apps.timer.next)}</strong> ({relTime(d.apps.timer.next)})</span>
            {:else if d.apps.timer.found && !d.apps.timer.enabled}
              <span class="badge warn">{tu('au.apps.timer.off')}</span>
            {/if}
          </p>
          {#if d.apps.timer.found && d.apps.timer.enabled && d.apps.timer.next}
            <p class="muted small">{tu('au.apps.timer', { t: hhmm(d.apps.timer.next) })}</p>
          {/if}
          {#if d.apps.projects.length}
            <table class="table">
              <thead><tr><th>{tu('au.col.project')}</th><th>{tu('au.col.mode')}</th><th>{tu('au.col.result')}</th></tr></thead>
              <tbody>
                {#each d.apps.projects as p (p.name)}
                  <tr>
                    <td>
                      <strong>{p.name}</strong>
                      <div class="muted small">{tu('au.source.' + p.source)}</div>
                    </td>
                    <td class="modecell">
                      {#key rev}
                        <Segmented value={p.mode} options={MODES} size="sm" label={tu('au.mode.label', { n: p.name })} onchange={(m) => setMode(p, m)} />
                      {/key}
                      {#if p.mode !== p.last_run_mode}
                        <div class="muted small">{tu('au.mode.next', { m: modeName(p.last_run_mode) })}</div>
                      {/if}
                    </td>
                    <td>
                      <span class="badge {resultClass(p.result)}">{tu('au.result.' + p.result)}</span>
                      {#if p.text}<div class="muted small">{p.text}</div>{/if}
                      {#if p.services?.length}
                        <div class="muted small">{tu('au.pending', { s: p.services.map((x) => x.image || x.service).join(', ') })}</div>
                      {/if}
                    </td>
                  </tr>
                {/each}
              </tbody>
            </table>
          {:else}
            <p class="muted">{tu('au.apps.empty')}</p>
          {/if}
        {/if}
      </div>
    {/if}

    <!-- ================= Home Assistant ================= -->
    {#if d.ha.available}
      <div class="part" id="au-ha">
        <h3>{tu('au.ha.title')}</h3>
        <p class="muted small">{tu('au.ha.intro')}</p>
        <p class="meta small">
          {#if d.ha.running}
            <span class="badge info">{tu('au.ha.running')}</span>
          {:else if hs}
            {#if hs.check_only}
              <span>{tu('au.ha.lastcheck', { t: dateTime(hs.finished || hs.time) })}</span>
            {:else}
              <span>{tu('au.ha.lastrun', { t: dateTime(hs.finished || hs.time), r: tu('au.ha.result.' + hs.result) })}</span>
              <span class="badge {resultClass(hs.result)}">{tu('au.ha.result.' + hs.result)}</span>
            {/if}
          {:else}
            <span>{tu('au.ha.nodata')}</span>
          {/if}
          {#if d.ha.timer.enabled}
            <span>{tu('au.next')}: <strong>{d.ha.timer.next ? dateTime(d.ha.timer.next) : d.ha.time}</strong></span>
          {:else}
            <span class="badge warn">{tu('au.off')}</span>
          {/if}
        </p>
        {#if hs?.check_only && lastRun}
          <p class="muted small">{tu('au.ha.lastrun', { t: dateTime(lastRun.finished || lastRun.time), r: tu('au.ha.result.' + lastRun.result) })}{#if lastRun.backup}{' – '}{tu('au.ha.backup', { b: lastRun.backup })}{/if}</p>
        {:else if hs?.backup}
          <p class="muted small">{tu('au.ha.backup', { b: hs.backup })}</p>
        {/if}
        {#if hs?.error}<p class="ferr">{hs.error}</p>{/if}
        {#if d.ha.error}<p class="ferr">{d.ha.error}</p>{/if}

        {#if hs}
          <div class="cols">
            {#if showPending}
            <div>
              <h4>{tu('au.ha.pending')}</h4>
              {#if hs.pending.length}
                <ul class="plain">
                  {#each hs.pending as it (it.kind + it.name)}
                    <li><span class="badge">{tu('au.ha.kind.' + it.kind)}</span> {it.name} <span class="muted small">{it.from} → {it.to}</span></li>
                  {/each}
                </ul>
              {:else}
                <p class="muted small">{tu('au.ha.pending.none')}</p>
              {/if}
              {#if hs.skipped?.length}
                <h4>{tu('au.ha.skipped')}</h4>
                <ul class="plain">
                  {#each hs.skipped as it (it.kind + it.name)}
                    <li><span class="badge">{tu('au.ha.kind.' + it.kind)}</span> {it.name} <span class="muted small">{it.from} → {it.to}</span></li>
                  {/each}
                </ul>
              {/if}
            </div>
            {/if}
            {#if hs.steps?.length && !hs.check_only}
              <div>
                <h4>{tu('au.ha.steps')}</h4>
                <ul class="plain">
                  {#each hs.steps as s, i (i)}
                    <li>
                      <span class="badge {s.ok ? 'ok' : 'danger'}">{s.ok ? tu('au.ha.step.ok') : tu('au.ha.step.failed')}</span>
                      {s.step === 'backup' || s.step === 'rollback' ? tu('au.ha.step.' + s.step) : tu('au.ha.kind.' + (s.step === 'addon' ? 'addon' : s.step))}
                      {s.name || ''}
                      {#if s.from}<span class="muted small">{s.from} → {s.to}</span>{/if}
                      {#if s.error || s.message}<div class="muted small">{s.error || s.message}</div>{/if}
                    </li>
                  {/each}
                </ul>
              </div>
            {/if}
          </div>
        {/if}

        <form class="haform" onsubmit={(e) => (e.preventDefault(), saveHA())} novalidate>
          <Toggle bind:checked={form.enabled} label={tu('au.ha.master')} hint={tu('au.ha.master.h')} disabled={busy} />
          <fieldset class="parts" disabled={busy || !form.enabled}>
            <legend>{tu('au.ha.parts')}</legend>
            {#each PARTS as p (p)}
              <Toggle bind:checked={form[p]} label={tu('au.ha.' + p)} disabled={busy || !form.enabled} />
            {/each}
          </fieldset>
          <div class="field timefield">
            <label for="au-time">{tu('au.ha.time')}</label>
            <input id="au-time" class="input" type="time" bind:value={form.time} disabled={busy || !form.enabled} aria-invalid={!timeOk} aria-describedby="au-time-h" />
            <span id="au-time-h" class="fhint" class:ferr={!timeOk}>{timeOk ? tu('au.ha.time.h') : tu('au.ha.time.bad')}</span>
          </div>
          <div class="toolbar">
            <button class="btn" type="submit" disabled={busy || !dirty || !timeOk}>{tu('au.ha.save')}</button>
            <button class="btn" type="button" onclick={checkHA} disabled={busy || checking || d.ha.running} title={tu('au.ha.check.h')}><Icon name="refresh" size={15} />{tu('au.ha.check')}</button>
            <button class="btn danger" type="button" onclick={runHA} disabled={busy || d.ha.running || dirty}><Icon name="package" size={15} />{tu('au.ha.run')}</button>
          </div>
        </form>
      </div>
    {/if}

    <!-- ================= Debian ================= -->
    <div class="part" id="au-sys">
      <h3>{tu('au.sys.title')}</h3>
      {#if !d.system.available}
        <p class="muted small">{tu('au.sys.unavailable')}</p>
      {:else}
        <p class="muted small">{tu('au.sys.intro')}</p>
        <dl class="facts">
          <dt>{tu('au.sys.security')}</dt>
          <dd><span class="badge {d.system.security ? 'ok' : 'warn'}">{d.system.security ? tu('au.sys.security.on') : tu('au.sys.security.off')}</span></dd>
          <dt>{tu('au.sys.interval')}</dt>
          <dd>
            {d.system.interval === 'scheduled' ? tu('au.sys.interval.scheduled', { c: d.system.upgrade_timer.calendar || '–' }) : tu('au.sys.interval.' + d.system.interval)}
            {#if d.system.upgrade_timer.next}<span class="muted small"> · {tu('au.next')}: {dateTime(d.system.upgrade_timer.next)}</span>{/if}
          </dd>
          <dt>{tu('au.sys.reboot')}</dt>
          <dd>{d.system.auto_reboot ? tu('au.sys.reboot.on', { t: d.system.reboot_time }) : tu('au.sys.reboot.off')}</dd>
          <dt>{tu('au.sys.origins')}</dt>
          <dd>{d.system.origins.join(', ') || '–'}</dd>
        </dl>
      {/if}
    </div>
  {/if}
</section>

<style>
  .part {
    display: grid;
    gap: var(--a-3);
    padding-top: var(--a-4);
    margin-top: var(--a-4);
    border-top: 1px solid var(--linie);
  }
  h3 {
    margin: 0;
    font-size: 1.0625rem;
  }
  h4 {
    margin: 0 0 var(--a-2);
    font-size: 0.875rem;
  }
  .meta {
    display: flex;
    gap: var(--a-3);
    flex-wrap: wrap;
    align-items: center;
    margin: 0;
  }
  .hinweis {
    display: flex;
    gap: var(--a-2);
    align-items: flex-start;
    margin: 0;
    padding: var(--a-3) var(--a-4);
    border-radius: var(--r-gruppe);
    background: var(--flaeche-2);
    font-size: var(--t-sm);
  }
  .hinweis :global(svg) {
    flex: none;
    margin-top: 2px;
    color: var(--ok);
  }
  .modecell {
    min-width: 270px;
  }
  .cols {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(260px, 1fr));
    gap: var(--a-5);
  }
  ul.plain {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--a-2);
  }
  .haform {
    display: grid;
    gap: var(--a-4);
    max-width: 640px;
  }
  .parts {
    display: grid;
    gap: var(--a-3);
    border: 0;
    margin: 0;
    padding: 0;
  }
  .parts legend {
    font-weight: 600;
    font-size: 0.875rem;
    padding: 0;
    margin-bottom: var(--a-2);
  }
  .timefield {
    width: 200px;
  }
  .fhint {
    font-size: var(--t-sm);
    color: var(--text-3);
  }
  .ferr {
    color: var(--fehler-text);
    font-size: var(--t-sm);
    font-weight: 560;
    margin: 0;
  }
  .facts {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: var(--a-2) var(--a-5);
    margin: 0;
  }
  .facts dt {
    color: var(--text-3);
    font-size: var(--t-sm);
  }
  .facts dd {
    margin: 0;
  }
  @media (max-width: 560px) {
    .facts {
      grid-template-columns: 1fr;
    }
  }
</style>
