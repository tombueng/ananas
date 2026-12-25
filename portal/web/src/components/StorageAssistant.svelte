<script>
  // Storage assistant: second disk in bay 2 and btrfs RAID1 (Storage page).
  // Reading is free; every destructive step asks for "<device> <serial>" typed in.
  import Icon from './Icon.svelte';
  import Meter from './Meter.svelte';
  import Loading from './Loading.svelte';
  import ErrorState from './ErrorState.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { api, poll } from '../lib/api.js';
  import { confirm, confirmState } from '../lib/confirm.svelte.js';
  import { openJob } from '../lib/jobs.svelte.js';
  import { toast, errorText } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { tsa } from '../lib/texte-storageassistant.js';
  import { bytes, relTime } from '../lib/format.js';

  const sa = resource('/api/storage-assistant', { interval: 30_000 });
  const d = $derived(sa.data);

  let busy = $state(false);
  let plan = $state(null);
  let planDisk = $state('');

  // a running conversion is polled faster
  $effect(() => {
    if (d?.stage === 'balancing') return poll(() => sa.reload(), 5000);
  });

  // the plan follows the selected or prepared disk
  const usable = $derived((d?.candidates || []).filter((c) => c.eligible));
  const disk = $derived(planDisk || d?.prepared?.device || (usable.length === 1 ? usable[0].path : ''));

  async function guarded(fn) {
    busy = true;
    try {
      await fn();
    } catch (e) {
      toast(e.message, 'error', 12000);
    } finally {
      busy = false;
      await sa.reload();
      if (plan && disk) loadPlan(true);
    }
  }

  async function loadPlan(quiet = false) {
    if (!disk) return;
    try {
      plan = await api('/api/storage-assistant/plan?device=' + encodeURIComponent(disk));
    } catch (e) {
      plan = null;
      if (!quiet) toast(e.message, 'error', 10000);
    }
  }

  const post = (name, body) => api('/api/storage-assistant/' + name, { method: 'POST', body });

  const smartTest = () =>
    guarded(async () => {
      await post('smart-test', { device: disk });
      toast(tsa('sa.smart.started'), 'info', 8000);
    });

  async function prepare() {
    if (!plan) return;
    const ok = await confirm({
      title: tsa('sa.prepare.title', { d: plan.device }),
      detail: tsa('sa.prepare.detail', { n: plan.serial }),
      confirmLabel: tsa('sa.prepare.go'),
      danger: true,
      typeName: plan.confirm,
    });
    if (!ok) return;
    await guarded(async () => {
      await post('prepare', { device: plan.device, confirm: plan.confirm });
      toast(tsa('sa.prepared', { d: plan.device, m: plan.model }));
    });
  }

  // add and convert in one go: the window with two unmirrored devices stays short
  async function addAndConvert() {
    if (!plan) return;
    const ok = await confirm({
      title: tsa('sa.add.title', { d: plan.device }),
      detail: tsa('sa.add.detail'),
      confirmLabel: tsa('sa.add.go'),
      danger: true,
      typeName: plan.confirm,
      option: plan.need_backup_confirm ? tsa('sa.add.backup') : '',
    });
    if (!ok) return;
    const cb = plan.need_backup_confirm ? confirmOption() : false;
    if (plan.need_backup_confirm && !cb) {
      toast(tsa('sa.add.backup.need'), 'error', 8000);
      return;
    }
    await guarded(async () => {
      await post('add', { device: plan.device, confirm: plan.confirm, confirm_backup: cb });
      toast(tsa('sa.added'));
      const ref = await post('balance', { device: plan.device, confirm: plan.confirm, confirm_backup: cb });
      toast(tsa('sa.balance.started'));
      openJob(ref, tsa('sa.balance'));
    });
  }

  async function startBalance() {
    if (!plan) return;
    const ok = await confirm({
      title: tsa('sa.balance.title'),
      detail: tsa('sa.balance.detail'),
      confirmLabel: tsa('sa.balance.go'),
      danger: true,
      typeName: plan.confirm,
      option: plan.need_backup_confirm ? tsa('sa.add.backup') : '',
    });
    if (!ok) return;
    const cb = plan.need_backup_confirm ? confirmOption() : false;
    if (plan.need_backup_confirm && !cb) {
      toast(tsa('sa.add.backup.need'), 'error', 8000);
      return;
    }
    await guarded(async () => {
      const ref = await post('balance', { device: plan.device, confirm: plan.confirm, confirm_backup: cb });
      toast(tsa('sa.balance.started'));
      openJob(ref, tsa('sa.balance'));
    });
  }

  async function cancel() {
    const ok = await confirm({ title: tsa('sa.balance.cancel.q'), detail: tsa('sa.balance.cancel.d'), confirmLabel: tsa('sa.balance.cancel') });
    if (!ok) return;
    await guarded(async () => {
      await post('cancel', {});
      toast(tsa('sa.balance.cancelled'));
    });
  }

  // the checkbox state of the confirmation dialog
  const confirmOption = () => !!confirmState.optionValue;

  const profile = (l) => (l && l.length ? l.join(' + ') : '–');
  const errText = (e) => tsa('sa.errors.detail', { w: e.write_io, r: e.read_io, f: e.flush, c: e.corruption, g: e.generation });
  // disk problems have their own wording; everything else is a plan finding
  const findingText = (f) => {
    const r = tsa('sa.reason.' + f.code);
    return r.startsWith('sa.reason.') ? tsa('sa.code.' + f.code, { d: f.detail }) : r;
  };
  const crypttabLine = $derived(d?.prepared?.crypttab_line || '');
  const level = (l) => (l === 'critical' ? 'danger' : l === 'warning' ? 'warn' : l === 'info' ? 'info' : 'ok');
  async function copy(text) {
    try {
      await navigator.clipboard.writeText(text);
      toast(t('common.copied'));
    } catch {}
  }
</script>

<section class="raid" aria-labelledby="sa-t">
  <h2 class="sec" id="sa-t">{tsa('sa.title')}</h2>
  <div class="panel">
    <p class="small muted">{tsa('sa.intro')}</p>
    {#if sa.loading}
      <Loading rows={3} />
    {:else if sa.error}
      <ErrorState title={errorText(sa.error, tsa('sa.error'))} onretry={() => sa.reload()} />
    {:else}
      {#if !d.enabled}
        <div class="box">
          <strong>{tsa('sa.off')}</strong>
          <div class="small muted">{tsa('sa.off.d')}</div>
        </div>
      {/if}

      {#if d.error && !d.available}
        <p class="small err" role="alert">{d.error}</p>
      {/if}

      {#if d.available}
        <div class="head">
          <strong>{tsa('sa.volume', { m: d.mount })}</strong>
          <span class="badge {level(d.level)}">{tsa('sa.stage.' + d.stage)}</span>
        </div>
        <p class="small muted profiles">
          {tsa('sa.profiles')}: {tsa('sa.profile.data')} <strong>{profile(d.profiles.data)}</strong> ·
          {tsa('sa.profile.metadata')} <strong>{profile(d.profiles.metadata)}</strong> ·
          {tsa('sa.profile.system')} <strong>{profile(d.profiles.system)}</strong>
        </p>

        {#if d.degraded}
          <div class="alert danger" role="alert">
            <Icon name="danger" size={18} />
            <div><strong>{tsa('sa.degraded', { n: d.missing })}</strong><div class="small">{tsa('sa.degraded.d')}</div></div>
          </div>
        {:else if d.stage === 'ready_to_balance'}
          <div class="alert warn" role="alert"><Icon name="warn" size={18} /><div>{tsa('sa.unmirrored')}</div></div>
        {:else if d.redundant}
          <p class="small ok"><Icon name="ok" size={15} /> {tsa('sa.redundant')}</p>
        {:else if d.devices.length === 1}
          <p class="small muted">{tsa('sa.single')}</p>
        {/if}
        {#if d.errors > 0}
          <div class="alert warn" role="alert"><Icon name="warn" size={18} /><div>{tsa('sa.errors', { n: d.errors })}</div></div>
        {/if}

        <table class="tabelle">
          <caption class="small muted">{tsa('sa.devices')}</caption>
          <thead>
            <tr><th>{tsa('sa.col.id')}</th><th>{tsa('sa.col.path')}</th><th class="r">{tsa('sa.col.size')}</th><th class="r">{tsa('sa.col.used')}</th><th>{tsa('sa.col.errors')}</th></tr>
          </thead>
          <tbody>
            {#each d.devices as dv, i (i)}
              <tr>
                <td class="num">{dv.id || '–'}</td>
                <td class="mono">{dv.path}{#if dv.missing} <span class="badge danger">{tsa('sa.missing')}</span>{/if}</td>
                <td class="r num">{bytes(dv.size)}</td>
                <td class="r num">{bytes(dv.used)}</td>
                <td class="small">
                  {#if dv.errors.write_io + dv.errors.read_io + dv.errors.flush + dv.errors.corruption + dv.errors.generation > 0}
                    <span class="err">{errText(dv.errors)}</span>
                  {:else}<span class="muted">{tsa('sa.errors.none')}</span>{/if}
                </td>
              </tr>
            {/each}
          </tbody>
        </table>

        {#if d.stage === 'balancing'}
          <div class="box">
            <strong>{tsa('sa.balance')}</strong>
            <Meter value={d.balance.percent} max={100} label={tsa('sa.balance')} level="ok" />
            <div class="small num">
              {#if d.balance.paused}{tsa('sa.balance.paused')}{:else}{tsa('sa.balance.progress', { d: d.balance.done, t: d.balance.total, p: Math.round(d.balance.percent) })}{/if}
            </div>
            <div class="row">
              {#if d.job}<button class="btn small" type="button" onclick={() => openJob({ job: d.job }, tsa('sa.balance'))}>{tsa('sa.balance.log')}</button>{/if}
              {#if d.enabled}<button class="btn small" type="button" disabled={busy} onclick={cancel}>{tsa('sa.balance.cancel')}</button>{/if}
            </div>
          </div>
        {/if}

        {#if d.stage === 'done'}
          <p class="small ok"><Icon name="ok" size={15} /> {tsa('sa.done', { n: d.devices.length })}</p>
          <p class="small muted">{tsa('sa.done.next')}</p>
        {/if}

        {#if d.enabled && d.stage !== 'done' && d.stage !== 'balancing'}
          <div class="assistant">
            {#if d.backup}
              <p class="small {d.backup.fresh ? '' : 'err'}">
                <strong>{tsa('sa.backup')}:</strong>
                {#if !d.backup.known}{tsa('sa.backup.unknown')}
                {:else if d.backup.fresh}{tsa('sa.backup.fresh', { t: relTime(d.backup.last_ok), j: d.backup.job })}
                {:else}{tsa('sa.backup.stale', { t: relTime(d.backup.last_ok), j: d.backup.job, m: d.backup.max_hours })}{/if}
                {#if d.backup.latest_snapshot}{tsa('sa.backup.snapshot', { t: relTime(d.backup.latest_snapshot) })}{/if}
              </p>
            {/if}

            {#if d.stage === 'no_disk' || d.stage === 'ready_to_prepare' || d.stage === 'ready_to_add'}
              <h3 class="sub">{tsa('sa.disks')}</h3>
              {#if !d.candidates.length}
                <p class="muted small">{tsa('sa.disks.none')}</p>
              {:else}
                <table class="tabelle">
                  <thead><tr><th></th><th>{tsa('sa.col.disk')}</th><th>{tsa('sa.col.serial')}</th><th class="r">{tsa('sa.col.size')}</th><th>{tsa('sa.col.state')}</th></tr></thead>
                  <tbody>
                    {#each d.candidates as c (c.path)}
                      {@const isPrep = d.prepared?.device === c.path}
                      <tr class:dim={!c.eligible && !isPrep}>
                        <td>
                          <input type="radio" name="sa-disk" aria-label={c.path} checked={disk === c.path} disabled={!c.eligible && !isPrep}
                            onchange={() => ((planDisk = c.path), (plan = null))} />
                        </td>
                        <td><span class="mono">{c.path}</span><div class="small muted">{c.model}</div></td>
                        <td class="mono">{c.serial || '–'}</td>
                        <td class="r num">{bytes(c.size)}</td>
                        <td class="small">
                          {#if isPrep}<span class="badge info">{tsa('sa.disk.prepared')}</span>
                          {:else if c.eligible}<span class="badge ok">{tsa('sa.disk.ok')}</span>
                          {:else}{c.reasons.map((r) => tsa('sa.reason.' + r)).join(', ')}{/if}
                        </td>
                      </tr>
                    {/each}
                  </tbody>
                </table>
              {/if}
            {/if}

            {#if d.stage === 'ready_to_add' && d.prepared}
              <div class="box">
                <strong>{tsa('sa.crypttab.title')}</strong>
                <div class="small muted">{tsa('sa.crypttab.d')}</div>
                <div class="code"><code>{crypttabLine}</code><button class="btn small ghost" type="button" onclick={() => copy(crypttabLine)}><Icon name="copy" size={14} /> {t('common.copy')}</button></div>
                <div class="small {d.prepared.in_crypttab ? 'ok' : 'err'}">{d.prepared.in_crypttab ? tsa('sa.crypttab.ok') : tsa('sa.crypttab.wait')}</div>
                {#if d.prepared.keyslots}<div class="small muted">{tsa('sa.keyslots', { n: d.prepared.keyslots })}</div>{/if}
              </div>
            {/if}

            {#if disk && (d.stage === 'ready_to_prepare' || d.stage === 'ready_to_add' || d.stage === 'ready_to_balance')}
              <div class="row">
                <button class="btn" type="button" disabled={busy} onclick={() => loadPlan()}>{tsa('sa.plan.show')}</button>
                {#if d.stage === 'ready_to_prepare'}
                  <button class="btn" type="button" disabled={busy} onclick={smartTest}>{tsa('sa.smart.run')}</button>
                {/if}
              </div>
            {/if}

            {#if plan}
              <div class="plan">
                <h3 class="sub">{tsa('sa.plan.title', { d: plan.device })}</h3>
                <p class="small muted">{tsa('sa.plan.disk', { m: plan.model, s: bytes(plan.size), n: plan.serial })}</p>
                {#if plan.smart}
                  <p class="small muted">{tsa('sa.smart.result', { s: plan.smart.self_test?.running ? tsa('sa.smart.running') : plan.smart.self_test?.last_passed ? tsa('sa.smart.lastok') : plan.smart.passed ? tsa('sa.smart.passed') : '–' })}</p>
                {/if}
                {#if plan.blockers?.length}
                  <div class="alert danger" role="alert">
                    <Icon name="danger" size={18} />
                    <div><strong>{tsa('sa.plan.blockers')}</strong>
                      <ul>{#each plan.blockers as f, i (i)}<li>{findingText(f)}</li>{/each}</ul>
                    </div>
                  </div>
                {/if}
                {#if plan.warnings?.length}
                  <div class="alert warn">
                    <Icon name="warn" size={18} />
                    <div><strong>{tsa('sa.plan.warnings')}</strong>
                      <ul>{#each plan.warnings as f, i (i)}<li>{findingText(f)}</li>{/each}</ul>
                    </div>
                  </div>
                {/if}
                <h4 class="sub2">{tsa('sa.plan.steps')}</h4>
                <ol class="steps">
                  {#each plan.steps as s (s.id)}
                    <li class:done={s.done}>
                      <div>
                        {tsa('sa.step.' + s.id)}
                        {#if s.done}<span class="badge ok">{tsa('sa.step.done')}</span>{/if}
                        {#if s.manual}<span class="badge info">{tsa('sa.step.manual')}</span>{/if}
                        {#if s.destructive && !s.done}<span class="badge warn">{tsa('sa.step.destructive')}</span>{/if}
                      </div>
                      {#each s.commands || [] as c, i (i)}<code class="cmd">{c}</code>{/each}
                    </li>
                  {/each}
                </ol>
                <p class="small muted">{tsa('sa.plan.confirm', { c: plan.confirm })}</p>
                <div class="row">
                  {#if d.stage === 'ready_to_prepare'}
                    <button class="btn danger solid" type="button" disabled={busy || !plan.allowed} onclick={prepare}>{tsa('sa.prepare')}</button>
                  {:else if d.stage === 'ready_to_add'}
                    <button class="btn danger solid" type="button" disabled={busy || !plan.allowed || !d.prepared?.in_crypttab} onclick={addAndConvert}>{tsa('sa.add')}</button>
                  {:else if d.stage === 'ready_to_balance'}
                    <button class="btn danger solid" type="button" disabled={busy || !plan.allowed} onclick={startBalance}>{tsa('sa.balance.start')}</button>
                  {/if}
                </div>
              </div>
            {/if}
          </div>
        {/if}
      {/if}
      <p class="small muted">{tsa('sa.pulse')}</p>
    {/if}
  </div>
</section>

<style>
  .sec {
    font-size: var(--fs-lg);
    margin-top: var(--sp-2);
  }
  .panel {
    display: grid;
    gap: var(--sp-3);
  }
  .head {
    display: flex;
    gap: var(--sp-3);
    align-items: center;
    flex-wrap: wrap;
  }
  .profiles {
    margin: 0;
  }
  .box {
    display: grid;
    gap: var(--sp-2);
    padding: var(--sp-3) var(--sp-4);
    border-radius: var(--r-app, 8px);
    box-shadow: inset 0 0 0 1px var(--line);
  }
  .alert {
    display: flex;
    gap: var(--sp-3);
    align-items: flex-start;
    padding: var(--sp-3) var(--sp-4);
    border-radius: var(--r-app, 8px);
    box-shadow: inset 0 0 0 1px var(--line);
  }
  .alert.danger {
    color: var(--danger);
    box-shadow: inset 0 0 0 1px var(--danger);
  }
  .alert.warn {
    box-shadow: inset 0 0 0 1px var(--warn, var(--line));
  }
  .alert ul {
    margin: var(--sp-1) 0 0;
    padding-left: 1.2em;
    font-size: var(--fs-sm);
    color: var(--text);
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
  .tabelle caption {
    text-align: left;
    padding-bottom: var(--sp-1);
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
  .dim {
    opacity: 0.6;
  }
  .r {
    text-align: right !important;
  }
  .mono {
    font-family: var(--mono);
    overflow-wrap: break-word;
  }
  .tabelle td.num {
    white-space: nowrap;
  }
  .err {
    color: var(--danger);
    margin: 0;
  }
  .ok {
    color: var(--ok, inherit);
  }
  .row {
    display: flex;
    gap: var(--sp-2);
    flex-wrap: wrap;
  }
  .assistant {
    display: grid;
    gap: var(--sp-3);
    padding-top: var(--sp-2);
    border-top: 1px solid var(--line);
  }
  .sub {
    font-size: var(--fs-md, 1rem);
    margin: 0;
  }
  .sub2 {
    font-size: var(--fs-sm);
    margin: var(--sp-2) 0 0;
  }
  .plan {
    display: grid;
    gap: var(--sp-3);
  }
  .steps {
    margin: 0;
    padding-left: 1.4em;
    display: grid;
    gap: var(--sp-2);
  }
  .steps li.done {
    opacity: 0.65;
  }
  .cmd,
  .code code {
    display: block;
    font-family: var(--mono);
    font-size: var(--fs-xs);
    overflow-wrap: anywhere;
    white-space: pre-wrap;
    padding: 2px 6px;
    margin-top: 2px;
    border-radius: 4px;
    background: var(--flaeche-3);
  }
  .code {
    display: flex;
    gap: var(--sp-2);
    align-items: center;
    flex-wrap: wrap;
  }
</style>
