<script>
  // Storage manager (Storage page): disk manager, new volume, replace a
  // disk of a degraded RAID1, reduce to fewer disks. Reading is free for
  // administrators; every destructive step shows its commands and asks for the
  // disk name and serial number typed in.
  import Icon from './Icon.svelte';
  import Loading from './Loading.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { api, poll } from '../lib/api.js';
  import { confirm, confirmState } from '../lib/confirm.svelte.js';
  import { openJob, jobsState, refreshJobs } from '../lib/jobs.svelte.js';
  import { toast } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { tsm, findingText } from '../lib/texte-storagemanager.js';
  import { bytes } from '../lib/format.js';

  const status = resource('/api/storage-assistant', { interval: 30_000 });
  const st = $derived(status.data);
  const enabled = $derived(!!st?.enabled);

  let disks = $state(null);
  let error = $state('');
  let busy = $state(false);
  let mode = $state('disks');

  async function loadDisks() {
    try {
      disks = await api('/api/storage-assistant/disks');
      error = '';
    } catch (e) {
      error = e.message;
      if (e.status === 503) disks = null;
    }
  }
  $effect(() => {
    if (enabled) return poll(() => loadDisks(), 30_000);
  });
  $effect(() => {
    if (enabled) {
      loadDisks();
      refreshJobs();
    }
  });

  const post = (name, body) => api('/api/storage-assistant/' + name, { method: 'POST', body });
  const confirmOption = () => !!confirmState.optionValue;

  async function guarded(fn) {
    busy = true;
    try {
      await fn();
    } catch (e) {
      toast(e.message, 'error', 12000);
    } finally {
      busy = false;
      await Promise.all([loadDisks(), status.reload(), refreshJobs()]);
    }
  }

  // ---- a running job of the assistant (volume, replace, reduce, balance) ----
  const runningJob = $derived(jobsState.list.find((j) => j.kind?.startsWith('storage-') && j.state === 'running'));
  $effect(() => {
    if (runningJob) return poll(() => refreshJobs(), 3000);
  });
  async function cancelJob() {
    const ok = await confirm({ title: tsm('sm.job.cancel.q'), detail: tsm('sm.job.cancel.d'), confirmLabel: tsm('sm.job.cancel'), danger: true });
    if (!ok) return;
    await guarded(async () => {
      await post('cancel', {});
      toast(tsm('sm.job.cancelled'));
    });
  }

  // ---- plan display ----
  let plan = $state(null);
  let planKind = $state(''); // wipe, gpt, partition, volume, replace, shrink
  let planOpts = $state({});
  function closePlan() {
    plan = null;
    planKind = '';
  }
  async function showPlan(kind, url, opts = {}) {
    try {
      plan = await api(url);
      planKind = kind;
      planOpts = opts;
    } catch (e) {
      plan = null;
      toast(e.message, 'error', 10000);
    }
  }

  // ---- disk actions ----
  let partForm = $state({ disk: '', size: 0, type: 'linux', name: '' });
  const diskQuery = (op, dev, extra = '') => `/api/storage-assistant/disk-plan?op=${op}&device=${encodeURIComponent(dev)}${extra}`;
  const partQuery = () =>
    `&part_type=${encodeURIComponent(partForm.type)}&name=${encodeURIComponent(partForm.name)}&size_mib=${Math.max(0, Math.floor(Number(partForm.size) || 0))}`;

  function planDisk(op, dev) {
    if (op === 'partition') {
      partForm.disk = dev;
      if (!partForm.name) partForm.name = 'data';
      return showPlan('partition', diskQuery(op, dev, partQuery()), { device: dev });
    }
    partForm.disk = '';
    return showPlan(op, diskQuery(op, dev), { device: dev });
  }

  async function runDiskOp() {
    if (!plan) return;
    const op = planKind;
    const ok = await confirm({
      title: tsm('sm.' + op + '.title', { d: plan.device }),
      detail: tsm('sm.' + op + '.detail'),
      confirmLabel: tsm('sm.' + op + '.go'),
      danger: true,
      typeName: plan.confirm,
    });
    if (!ok) return;
    const body = { op, device: plan.device, confirm: plan.confirm };
    if (op === 'partition') Object.assign(body, { part_type: partForm.type, name: partForm.name, size_mib: Math.max(0, Math.floor(Number(partForm.size) || 0)) });
    await guarded(async () => {
      await post('disk-op', body);
      toast(tsm('sm.done'));
      closePlan();
    });
  }

  // ---- new volume ----
  let vol = $state({ profile: 'single', devices: [], encrypt: true, label: 'volume2', mount: '/srv/volume2' });
  const freshDisks = $derived((disks?.disks || []).filter((d) => d.new_volume));
  function toggleDev(path, on) {
    vol.devices = on ? [...vol.devices, path] : vol.devices.filter((x) => x !== path);
  }
  const volQuery = () =>
    `/api/storage-assistant/volume-plan?profile=${vol.profile}&devices=${vol.devices.map(encodeURIComponent).join(',')}&encrypt=${vol.encrypt ? 1 : 0}&label=${encodeURIComponent(vol.label)}&mount=${encodeURIComponent(vol.mount)}`;

  async function createVolume() {
    if (!plan) return;
    const ok = await confirm({
      title: tsm('sm.vol.title', { l: vol.label, n: vol.devices.length }),
      detail: tsm('sm.vol.detail'),
      confirmLabel: tsm('sm.vol.go'),
      danger: true,
      typeName: plan.confirm,
    });
    if (!ok) return;
    await guarded(async () => {
      const ref = await post('volume-create', { profile: vol.profile, devices: vol.devices, encrypt: vol.encrypt, label: vol.label, mount: vol.mount, confirm: plan.confirm });
      toast(tsm('sm.vol.started'));
      openJob(ref, tsm('sm.mode.volume'));
      closePlan();
    });
  }

  // ---- replace ----
  let rep = $state({ device: '', devid: 0 });
  const missing = $derived((st?.devices || []).filter((d) => d.missing && d.id > 0));
  const repCandidates = $derived((disks?.disks || []).filter((d) => !d.locked && (d.fresh || d.children?.some((c) => c.part_label === 'daten2'))));
  const stepDone = (id) => plan?.steps?.find((s) => s.id === id)?.done;
  const repQuery = () => `/api/storage-assistant/replace-plan?device=${encodeURIComponent(rep.device)}&devid=${rep.devid || 0}`;

  async function prepareReplacement() {
    if (!plan) return;
    const ok = await confirm({ title: tsm('sm.rep.prepare.title', { d: plan.device }), detail: tsm('sm.rep.prepare.detail'), confirmLabel: tsm('sm.rep.prepare.go'), danger: true, typeName: plan.confirm });
    if (!ok) return;
    await guarded(async () => {
      await post('replace-prepare', { device: plan.device, confirm: plan.confirm });
      toast(tsm('sm.done'));
      await showPlan('replace', repQuery());
    });
  }
  async function startReplacement() {
    if (!plan) return;
    const ok = await confirm({
      title: tsm('sm.rep.title', { d: plan.device }),
      detail: tsm('sm.rep.detail'),
      confirmLabel: tsm('sm.rep.go'),
      danger: true,
      typeName: plan.confirm,
      option: plan.need_backup_confirm ? tsm('sm.backup.need') : '',
    });
    if (!ok) return;
    const cb = plan.need_backup_confirm ? confirmOption() : false;
    if (plan.need_backup_confirm && !cb) {
      toast(tsm('sm.backup.confirm'), 'error', 8000);
      return;
    }
    await guarded(async () => {
      const ref = await post('replace', { device: plan.device, devid: rep.devid || 0, confirm: plan.confirm, confirm_backup: cb });
      toast(tsm('sm.rep.started'));
      openJob(ref, tsm('sm.mode.replace'));
      closePlan();
    });
  }

  // ---- reduce ----
  let shr = $state({ remove: '' });
  const present = $derived((st?.devices || []).filter((d) => !d.missing));
  const shrQuery = () => `/api/storage-assistant/shrink-plan?remove=${encodeURIComponent(shr.remove)}`;
  async function startShrink() {
    if (!plan) return;
    const ok = await confirm({
      title: tsm('sm.shr.title', { d: shr.remove }),
      detail: tsm('sm.shr.detail'),
      confirmLabel: tsm('sm.shr.go'),
      danger: true,
      typeName: plan.confirm,
      option: plan.need_backup_confirm ? tsm('sm.backup.need') : '',
    });
    if (!ok) return;
    const cb = plan.need_backup_confirm ? confirmOption() : false;
    if (plan.need_backup_confirm && !cb) {
      toast(tsm('sm.backup.confirm'), 'error', 8000);
      return;
    }
    await guarded(async () => {
      const ref = await post('shrink', { remove: shr.remove, confirm: plan.confirm, confirm_backup: cb });
      toast(tsm('sm.shr.started'));
      openJob(ref, tsm('sm.mode.shrink'));
      closePlan();
    });
  }

  function setMode(m) {
    mode = m;
    closePlan();
  }
  async function copy(text) {
    try {
      await navigator.clipboard.writeText(text);
      toast(t('common.copied'));
    } catch {}
  }
  const lockText = (c) => {
    const s = tsm('sm.lock.' + c);
    return s.startsWith('sm.lock.') ? c : s;
  };
  const flat = (node, depth = 0) => [{ n: node, depth }, ...(node.children || []).flatMap((c) => flat(c, depth + 1))];
</script>

{#snippet planView(p)}
  <div class="plan">
    <h3 class="sub">{tsm('sm.plan.title', { a: tsm('sm.mode.' + (planKind === 'wipe' || planKind === 'gpt' || planKind === 'partition' ? 'disks' : planKind)), d: p.device || p.mount || '' })}</h3>
    {#if p.model || p.size}
      <p class="small muted">{tsm('sm.plan.disk', { m: p.model || '–', s: bytes(p.size), n: p.serial || '–' })}</p>
    {/if}
    {#if p.devices?.length}
      <ul class="small muted">{#each p.devices as dv (dv.device)}<li class="mono">{dv.device} · {dv.model} · {bytes(dv.size)} · {dv.serial}</li>{/each}</ul>
    {/if}
    {#if p.signatures?.length}
      <p class="small"><strong>{tsm('sm.plan.signatures')}:</strong> {p.signatures.map((s) => `${s.device}: ${s.type}${s.label ? ' "' + s.label + '"' : ''} @${s.offset}`).join('; ')}</p>
    {/if}
    {#if p.blockers?.length}
      <div class="alert danger" role="alert">
        <Icon name="danger" size={18} />
        <div><strong>{tsm('sm.plan.blockers')}</strong><ul>{#each p.blockers as f, i (i)}<li>{findingText(f)}</li>{/each}</ul></div>
      </div>
    {/if}
    {#if p.warnings?.length}
      <div class="alert warn">
        <Icon name="warn" size={18} />
        <div><strong>{tsm('sm.plan.warnings')}</strong><ul>{#each p.warnings as f, i (i)}<li>{findingText(f)}</li>{/each}</ul></div>
      </div>
    {/if}
    <h4 class="sub2">{tsm('sm.plan.steps')}</h4>
    <ol class="steps">
      {#each p.steps || [] as s (s.id)}
        <li class:done={s.done}>
          <div>
            {tsm('sm.step.' + s.id)}
            {#if s.done}<span class="badge ok">{tsm('sm.step.done')}</span>{/if}
            {#if s.manual}<span class="badge info">{tsm('sm.step.manual')}</span>{/if}
            {#if s.destructive && !s.done}<span class="badge warn">{tsm('sm.step.destructive')}</span>{/if}
          </div>
          {#each s.commands || [] as c, i (i)}<code class="cmd">{c}</code>{/each}
        </li>
      {/each}
    </ol>
    {#if p.proposals?.length}
      <div class="box">
        <strong>{tsm('sm.vol.proposals')}</strong>
        <div class="small muted">{tsm('sm.vol.proposals.d')}</div>
        {#each p.proposals as pr, i (i)}
          <div class="code"><code>{pr.line}</code><button class="btn small ghost" type="button" onclick={() => copy(pr.line)}><Icon name="copy" size={14} /> {tsm('sm.copy')}</button></div>
        {/each}
      </div>
    {/if}
    <p class="small muted">{tsm('sm.plan.confirm', { c: p.confirm || '' })}</p>
  </div>
{/snippet}

<section class="mgr" aria-labelledby="sm-t">
  <h2 class="sec" id="sm-t">{tsm('sm.title')}</h2>
  <div class="panel">
    <p class="small muted">{tsm('sm.intro')}</p>
    {#if status.loading}
      <Loading rows={2} />
    {:else if !enabled}
      <div class="box"><strong>{tsm('sm.off')}</strong></div>
    {:else}
      {#if runningJob}
        <div class="box">
          <strong>{tsm('sm.job.running', { t: runningJob.title })}</strong>
          <div class="row">
            <button class="btn small" type="button" onclick={() => openJob({ job: runningJob.id }, runningJob.title)}>{tsm('sm.job.log')}</button>
            <button class="btn small" type="button" disabled={busy} onclick={cancelJob}>{tsm('sm.job.cancel')}</button>
          </div>
        </div>
      {/if}
      {#if error}<p class="small err" role="alert">{tsm('sm.error')} {error}</p>{/if}

      <div class="row" role="tablist">
        {#each ['disks', 'volume', 'replace', 'shrink'] as m (m)}
          <button class="btn small" class:solid={mode === m} type="button" role="tab" aria-selected={mode === m} onclick={() => setMode(m)}>{tsm('sm.mode.' + m)}</button>
        {/each}
        <button class="btn small ghost" type="button" onclick={loadDisks}><Icon name="refresh" size={14} /> {tsm('sm.refresh')}</button>
      </div>

      {#if mode === 'disks'}
        {#if !disks?.disks?.length}
          <p class="muted small">{tsm('sm.none')}</p>
        {:else}
          <table class="tabelle">
            <thead>
              <tr><th>{tsm('sm.col.disk')}</th><th>{tsm('sm.col.serial')}</th><th class="r">{tsm('sm.col.size')}</th><th>{tsm('sm.col.content')}</th><th class="r">{tsm('sm.col.used')}</th><th>{tsm('sm.col.mount')}</th><th>{tsm('sm.col.state')}</th></tr>
            </thead>
            <tbody>
              {#each disks.disks as d (d.path)}
                {#each flat(d) as { n, depth }, i (n.path)}
                  <tr class:locked={d.locked} class:child={depth > 0}>
                    <td class="mono" style="padding-left: {0.75 + depth * 1.25}rem">{n.path}{#if depth === 0}<div class="small muted">{n.model}</div>{/if}</td>
                    <td class="mono">{depth === 0 ? n.serial || '–' : ''}</td>
                    <td class="r num">{bytes(n.size)}</td>
                    <td class="small">
                      {#each n.signatures as sg (sg)}<span class="badge info">{sg}</span> {/each}
                      {#if n.label}"{n.label}"{/if}
                      {#if depth > 0 && n.part_label}<span class="muted">{n.part_label}</span>{/if}
                    </td>
                    <td class="r num">{n.used ? bytes(n.used) : ''}</td>
                    <td class="mono small">{n.mounts.join(', ')}</td>
                    <td class="small">
                      {#if depth === 0}
                        <span class="badge {d.locked ? 'danger' : d.role === 'free' ? 'ok' : 'info'}">{tsm('sm.role.' + d.role)}</span>
                        {#if d.locked}<div class="muted">{tsm('sm.locked')}: {d.lock_reasons.map(lockText).join('; ')}</div>{/if}
                      {/if}
                    </td>
                  </tr>
                {/each}
                {#if d.actions.length}
                  <tr class="actions">
                    <td colspan="7">
                      <div class="row">
                        {#each d.actions as a (a)}
                          <button class="btn small" type="button" disabled={busy} onclick={() => planDisk(a, d.path)}>{tsm('sm.action.' + a)}</button>
                        {/each}
                      </div>
                    </td>
                  </tr>
                {/if}
              {/each}
            </tbody>
          </table>
        {/if}
        {#if partForm.disk && planKind === 'partition'}
          <div class="form">
            <label>{tsm('sm.part.size')} <input type="number" min="0" bind:value={partForm.size} /></label>
            <label>{tsm('sm.part.type')}
              <select bind:value={partForm.type}>
                {#each ['linux', 'luks', 'efi', 'swap'] as ty (ty)}<option value={ty}>{tsm('sm.part.type.' + ty)}</option>{/each}
              </select>
            </label>
            <label>{tsm('sm.part.name')} <input type="text" maxlength="36" bind:value={partForm.name} /></label>
            <button class="btn small" type="button" disabled={busy} onclick={() => planDisk('partition', partForm.disk)}>{tsm('sm.part.show')}</button>
          </div>
        {/if}
        {#if plan && ['wipe', 'gpt', 'partition'].includes(planKind)}
          {@render planView(plan)}
          <div class="row">
            <button class="btn danger solid" type="button" disabled={busy || !plan.allowed} onclick={runDiskOp}>{tsm('sm.action.' + planKind)}</button>
            <button class="btn" type="button" onclick={closePlan}>{tsm('sm.plan.close')}</button>
          </div>
        {/if}
      {/if}

      {#if mode === 'volume'}
        <p class="small muted">{tsm('sm.vol.intro')}</p>
        <div class="form">
          <label>{tsm('sm.vol.profile')}
            <select bind:value={vol.profile} onchange={closePlan}>
              {#each ['single', 'raid1', 'raid10'] as p (p)}<option value={p}>{tsm('sm.vol.profile.' + p)}</option>{/each}
            </select>
          </label>
          <label>{tsm('sm.vol.label')} <input type="text" maxlength="16" bind:value={vol.label} oninput={() => (vol.mount = '/srv/' + vol.label)} /></label>
          <label>{tsm('sm.vol.mount')} <input type="text" bind:value={vol.mount} /></label>
          <label class="check"><input type="checkbox" bind:checked={vol.encrypt} onchange={closePlan} /> {tsm('sm.vol.encrypt')}</label>
        </div>
        <fieldset class="disks">
          <legend class="small">{tsm('sm.vol.disks')}</legend>
          {#if !freshDisks.length}
            <p class="small muted">{tsm('sm.vol.nodisks')}</p>
          {/if}
          {#each freshDisks as d (d.path)}
            <label class="check">
              <input type="checkbox" checked={vol.devices.includes(d.path)} onchange={(e) => (toggleDev(d.path, e.currentTarget.checked), closePlan())} />
              <span class="mono">{d.path}</span> <span class="small muted">{d.model} · {bytes(d.size)} · {d.serial}</span>
            </label>
          {/each}
        </fieldset>
        <div class="row">
          <button class="btn" type="button" disabled={busy || !vol.devices.length} onclick={() => showPlan('volume', volQuery())}>{tsm('sm.vol.show')}</button>
        </div>
        {#if plan && planKind === 'volume'}
          {@render planView(plan)}
          <div class="row">
            <button class="btn danger solid" type="button" disabled={busy || !plan.allowed || !!runningJob} onclick={createVolume}>{tsm('sm.vol.create')}</button>
          </div>
        {/if}
      {/if}

      {#if mode === 'replace'}
        <p class="small muted">{tsm('sm.rep.intro')}</p>
        {#if !st?.degraded}
          <p class="small">{tsm('sm.rep.notdegraded')}</p>
        {:else}
          <div class="form">
            <label>{tsm('sm.rep.devid')}
              <select bind:value={rep.devid} onchange={closePlan}>
                {#each missing as d (d.id)}<option value={d.id}>{d.id} · {bytes(d.size)}</option>{/each}
              </select>
            </label>
            <label>{tsm('sm.rep.disk')}
              <select bind:value={rep.device} onchange={closePlan}>
                <option value="">–</option>
                {#each repCandidates as d (d.path)}<option value={d.path}>{d.path} · {bytes(d.size)} · {d.serial}</option>{/each}
              </select>
            </label>
            <button class="btn small" type="button" disabled={busy || !rep.device} onclick={() => showPlan('replace', repQuery())}>{tsm('sm.rep.show')}</button>
          </div>
          {#if plan && planKind === 'replace'}
            {@render planView(plan)}
            {#if st?.prepared?.crypttab_line && stepDone('partition') && !stepDone('crypttab')}
              <div class="box">
                <div class="small">{tsm('sm.rep.crypttab')}</div>
                <div class="code"><code>{st.prepared.crypttab_line}</code><button class="btn small ghost" type="button" onclick={() => copy(st.prepared.crypttab_line)}><Icon name="copy" size={14} /> {tsm('sm.copy')}</button></div>
              </div>
            {/if}
            <div class="row">
              {#if !stepDone('partition')}
                <button class="btn danger solid" type="button" disabled={busy || !plan.allowed} onclick={prepareReplacement}>{tsm('sm.rep.prepare')}</button>
              {:else}
                <button class="btn danger solid" type="button" disabled={busy || !plan.allowed || !stepDone('crypttab') || !!runningJob} onclick={startReplacement}>{tsm('sm.rep.start')}</button>
              {/if}
            </div>
          {/if}
        {/if}
      {/if}

      {#if mode === 'shrink'}
        <p class="small muted">{tsm('sm.shr.intro')}</p>
        {#if present.length < 2 || st?.degraded}
          <p class="small">{tsm('sm.shr.none')}</p>
        {:else}
          <div class="form">
            <label>{tsm('sm.shr.device')}
              <select bind:value={shr.remove} onchange={closePlan}>
                <option value="">–</option>
                {#each present as d (d.path)}<option value={d.path}>{d.path} · {bytes(d.size)}</option>{/each}
              </select>
            </label>
            <button class="btn small" type="button" disabled={busy || !shr.remove} onclick={() => showPlan('shrink', shrQuery())}>{tsm('sm.shr.show')}</button>
          </div>
          {#if plan && planKind === 'shrink'}
            {@render planView(plan)}
            <div class="row">
              <button class="btn danger solid" type="button" disabled={busy || !plan.allowed || !!runningJob} onclick={startShrink}>{tsm('sm.shr.start')}</button>
            </div>
          {/if}
        {/if}
      {/if}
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
  .tabelle th,
  .tabelle td {
    text-align: left;
    padding: var(--sp-2) var(--sp-3);
    border-top: 1px solid var(--line);
    vertical-align: top;
  }
  .tabelle thead th {
    border-top: 0;
    font-size: var(--fs-xs);
    color: var(--muted);
    font-weight: 600;
  }
  .tabelle tr.child td {
    border-top-style: dotted;
  }
  .tabelle tr.actions td {
    border-top: 0;
    padding-top: 0;
  }
  .locked {
    opacity: 0.8;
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
  .tabelle td:first-child {
    min-width: 9rem;
  }
  .tabelle td:last-child {
    min-width: 9rem;
  }
  .err {
    color: var(--danger);
    margin: 0;
  }
  .row {
    display: flex;
    gap: var(--sp-2);
    flex-wrap: wrap;
    align-items: center;
  }
  .form {
    display: flex;
    gap: var(--sp-3);
    flex-wrap: wrap;
    align-items: flex-end;
  }
  .form label {
    display: grid;
    gap: 2px;
    font-size: var(--fs-sm);
  }
  .check {
    display: flex !important;
    gap: var(--sp-2);
    align-items: center;
  }
  .disks {
    border: 1px solid var(--line);
    border-radius: var(--r-app, 8px);
    display: grid;
    gap: var(--sp-2);
    padding: var(--sp-3);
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
