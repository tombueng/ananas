<script>
  // Cloud sync: connections (rclone remotes), jobs (folder <-> cloud) and their logs. Every change is checked first
  // (plan dialog = the confirmation), runs as a job and is audited by the helper. Off unless [cloudsync] enabled.
  // No secret is ever shown again: the page only learns which secret fields are stored.
  import Icon from '../components/Icon.svelte';
  import PageHeader from '../components/PageHeader.svelte';
  import Loading from '../components/Loading.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import Dialog from '../components/Dialog.svelte';
  import Segmented from '../components/Segmented.svelte';
  import { api, poll } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { openJob } from '../lib/jobs.svelte.js';
  import { resource } from '../lib/resource.svelte.js';
  import { toast, errorText } from '../lib/state.svelte.js';
  import { bytes, dateTime, duration } from '../lib/format.js';
  import { tcs, hasText } from '../lib/texte-cloudsync.js';

  const res = resource('/api/cloudsync');
  const st = $derived(res.data);
  let busy = $state(false);
  let tab = $state('jobs');

  const anyRunning = $derived(!!st?.jobs?.some((j) => j.state === 'running'));

  // while something runs the page follows it closely
  $effect(() => poll(() => refresh(), anyRunning ? 3000 : 15000));
  async function refresh() {
    await res.reload();
    if (dryOpen && dryName) loadDry(dryName, true);
    if (tab === 'log' && lgJob) loadLog(true);
  }

  // ---------------------------------------------------------------- texts of the helper's codes
  function say(kind, f) {
    const a = {};
    for (const [k, v] of Object.entries(f.args || {})) a[k] = Array.isArray(v) ? v.join(', ') : v;
    if (f.code === 'field_invalid') {
      const [key, ...rest] = String(a.reason || '').split(':');
      a.reason = hasText('fr.' + key) ? tcs('fr.' + key) + (rest.length ? ':' + rest.join(':') : '') : a.reason;
      a.field = fieldName(null, a.field);
    }
    if (f.code === 'field_required' || f.code === 'field_unknown') a.field = fieldName(null, a.field);
    if (kind === 'b' && !hasText('b.' + f.code)) return f.code;
    return tcs(kind + '.' + f.code, a);
  }
  const fieldName = (type, key) => (type && hasText('cs.f.' + type + '.' + key) ? tcs('cs.f.' + type + '.' + key) : hasText('cs.f.' + key) ? tcs('cs.f.' + key) : key);
  const when = (unix) => (unix ? dateTime(unix) : '–');
  const dirName = (d) => tcs('cs.j.dir.' + d);
  const schedText = (s) => (s.kind === 'daily' ? tcs('cs.j.sched.daily', { t: s.time }) : s.kind === 'weekly' ? tcs('cs.j.sched.weekly', { d: tcs('cs.day.' + s.day), t: s.time }) : tcs('cs.j.noschedule'));
  const post = (path, body) => api(path, { method: 'POST', body });

  // ---------------------------------------------------------------- plan, apply (one dialog for everything)
  let plan = $state(null);
  let planOpen = $state(false);
  let planApply = null;

  // propose: ask the helper for a plan; a refused plan shows its first reason, otherwise the plan dialog opens
  async function propose(request, keepOpen = false) {
    busy = true;
    try {
      plan = await post('/api/cloudsync/plan', { request });
      planApply = request;
      if (plan.blockers.length) {
        toast(plan.blockers.map((b) => say('b', b)).join(' '), 'error', 10000);
        return false;
      }
      planOpen = true;
      return true;
    } catch (e) {
      toast(errorText(e), 'error', 9000);
      return false;
    } finally {
      busy = false;
    }
  }

  async function runPlan() {
    const p = plan;
    const request = planApply;
    planOpen = false;
    busy = true;
    try {
      const ref = await post('/api/cloudsync/apply', { request, confirm: p.confirm });
      rfOpen = false;
      wOpen = false;
      clearSecrets();
      openJob(ref, tcs('cs.job'));
      await watch(ref.job);
    } catch (e) {
      toast(errorText(e), 'error', 9000);
    } finally {
      busy = false;
    }
  }

  async function watch(id) {
    for (let i = 0; i < 200; i++) {
      await new Promise((r) => setTimeout(r, 1000));
      try {
        const out = await api('/api/jobs/' + encodeURIComponent(id));
        if (out.job.state === 'running') continue;
        await res.reload();
        toast(out.job.state === 'ok' ? tcs('cs.apply.done') : tcs('cs.apply.failed'), out.job.state === 'ok' ? 'ok' : 'error', out.job.state === 'ok' ? 3500 : 12000);
        return;
      } catch {}
    }
  }

  const act = (action, name) => propose({ action, name });

  async function removeConfirm(kind, name) {
    const ok = await confirm({ title: tcs(kind === 'remote' ? 'cs.r.delete.title' : 'cs.j.delete.title', { n: name }), detail: tcs(kind === 'remote' ? 'cs.r.delete.detail' : 'cs.j.delete.detail'),
      confirmLabel: tcs(kind === 'remote' ? 'cs.r.delete.go' : 'cs.j.delete.go'), danger: true });
    if (ok) act(kind === 'remote' ? 'remote_delete' : 'job_delete', name);
  }

  // ---------------------------------------------------------------- connections
  const TYPES = ['s3', 'b2', 'webdav', 'sftp', 'drive', 'onedrive', 'dropbox'];
  const nameRe = /^[a-z][a-z0-9_-]{1,31}$/;
  let rfOpen = $state(false);
  let rf = $state(null);
  const spec = $derived(rf ? st?.types?.find((x) => x.type === rf.type) : null);
  const authCmd = $derived(rf ? `rclone authorize "${rf.type}"` : '');
  const textareaKinds = ['pem', 'hostkey'];

  function openRemote(r) {
    const type = r?.type || 's3';
    const sp = st.types.find((x) => x.type === type);
    const options = {};
    for (const f of sp.fields) if (!f.secret) options[f.key] = r?.options?.[f.key] ?? (r ? '' : f.default || '');
    rf = { create: !r, type, name: r?.name || '', options, creds: {}, has: r?.has || {}, own: false };
    rfOpen = true;
  }
  function pickType(type) {
    const sp = st.types.find((x) => x.type === type);
    const options = {};
    for (const f of sp.fields) if (!f.secret) options[f.key] = f.default || '';
    rf.type = type;
    rf.options = options;
    rf.creds = {};
  }
  function clearSecrets() {
    if (rf) rf.creds = {};
  }
  // client side look at a pasted token (the helper checks again)
  const tokenCheck = $derived.by(() => {
    const txt = rf?.creds?.token?.trim();
    if (!txt) return null;
    const i = txt.indexOf('{');
    const j = txt.lastIndexOf('}');
    if (i < 0 || j <= i) return { ok: false, why: 'JSON' };
    try {
      const m = JSON.parse(txt.slice(i, j + 1));
      if (!m.access_token) return { ok: false, why: 'access_token' };
      if ((rf.type === 'drive' || rf.type === 'onedrive') && !m.refresh_token) return { ok: false, why: 'refresh_token' };
      return { ok: true };
    } catch {
      return { ok: false, why: 'JSON' };
    }
  });
  const rfNameBad = $derived(rf && rf.create && rf.name !== '' && !nameRe.test(rf.name));
  const rfReady = $derived(rf && nameRe.test(rf.name) && spec?.fields.every((f) => !f.required || (f.secret ? rf.creds[f.key]?.trim() || rf.has[f.key] : (rf.options[f.key] || '').trim())) && (tokenCheck?.ok ?? true));

  function reviewRemote() {
    const options = {};
    for (const f of spec.fields) if (!f.secret) options[f.key] = (rf.options[f.key] || '').trim();
    const credentials = {};
    for (const f of spec.fields) if (f.secret && rf.creds[f.key]?.trim() !== undefined && rf.creds[f.key]?.trim()) credentials[f.key] = f.kind === 'token' || f.kind === 'pem' ? rf.creds[f.key].trim() : rf.creds[f.key];
    return propose({ action: 'remote_save', remote: { name: rf.name, type: rf.type, create: rf.create, options, credentials } });
  }

  let testOpen = $state(false);
  let testName = $state('');
  let testRes = $state(null);
  let testing = $state(false);
  async function testRemote(r) {
    testName = r.name;
    testRes = null;
    testing = true;
    testOpen = true;
    try {
      testRes = await post('/api/cloudsync/test', { name: r.name });
      res.reload();
    } catch (e) {
      testRes = { ok: false, message: errorText(e), entries: [], duration: 0 };
    } finally {
      testing = false;
    }
  }

  // ---------------------------------------------------------------- jobs: wizard
  let wOpen = $state(false);
  let w = $state(null);
  const WSTEPS = 4;
  const offeredShares = $derived((st?.shares || []).filter((s) => s.offered));
  const wRemote = $derived(w ? st?.remotes?.find((r) => r.name === w.remote) : null);
  const bucketStyle = $derived(wRemote?.type === 's3' || wRemote?.type === 'b2');
  const lines = (t) => t.split('\n').map((l) => l.trim()).filter(Boolean);

  function openWizard(j) {
    const d = st.defaults;
    w = {
      step: 1, create: !j, name: j?.name || '', comment: j?.comment || '', direction: j?.direction || 'upload',
      share: j?.share || offeredShares[0]?.name || '', path: j?.path || '', remote: j?.remote || st.remotes[0]?.name || '', rpath: j?.remote_path ?? '',
      include: (j?.include || []).join('\n'), exclude: (j?.exclude || []).join('\n'), maxsize: j?.max_size || '', minage: j?.min_age || '',
      bw: j?.bwlimit || d.bwlimit, transfers: j?.transfers || d.transfers, checkers: j?.checkers || d.checkers,
      pct: j?.max_delete_percent || d.max_delete_percent, files: j?.max_delete_files || d.max_delete_files, backup: j ? j.backup_dir : true,
      kind: j?.schedule?.kind || 'none', time: j?.schedule?.time || '02:30', day: j?.schedule?.day || 'sun',
    };
    if (!j) prefillPath();
    wOpen = true;
  }
  // a new job starts with the bucket of the connection in the cloud path
  function prefillPath() {
    const r = st.remotes.find((x) => x.name === w.remote);
    if (w.create && !w.rpath && r?.bucket) w.rpath = r.bucket + '/';
  }
  const step1Ok = $derived(w && nameRe.test(w.name) && w.share && w.remote && w.direction);
  function jobRequest() {
    return {
      action: 'job_save',
      job: {
        name: w.name, create: w.create, comment: w.comment.trim(), direction: w.direction, share: w.share, path: w.path.trim(),
        remote: w.remote, remote_path: w.rpath.trim(), include: lines(w.include), exclude: lines(w.exclude), max_size: w.maxsize.trim(), min_age: w.minage.trim(),
        bwlimit: w.bw.trim(), transfers: Number(w.transfers), checkers: Number(w.checkers), max_delete_percent: Number(w.pct), max_delete_files: Number(w.files),
        backup_dir: w.backup, schedule: w.kind === 'none' ? { kind: 'none' } : { kind: w.kind, time: w.time, day: w.kind === 'weekly' ? w.day : '' },
      },
    };
  }
  const reviewJob = () => propose(jobRequest());

  // ---------------------------------------------------------------- dry run preview
  let dryOpen = $state(false);
  let dryName = $state('');
  let dryData = $state(null);
  let dryFilter = $state('all');
  const dryJob = $derived(st?.jobs?.find((j) => j.name === dryName));
  async function loadDry(name, quiet = false) {
    try {
      dryData = await api('/api/cloudsync/dryrun?name=' + encodeURIComponent(name));
    } catch (e) {
      if (!quiet) dryData = null;
    }
  }
  async function openDry(j) {
    dryName = j.name;
    dryData = null;
    dryFilter = 'all';
    dryOpen = true;
    await loadDry(j.name);
  }
  const dryFiles = $derived((dryData?.files || []).filter((f) => dryFilter === 'all' || f.kind === dryFilter));
  const dryStale = $derived(dryData && dryJob && !dryJob.dry_fits && dryData.result === 'ok');
  function armFromDry() {
    dryOpen = false;
    act('job_arm', dryName);
  }

  // ---------------------------------------------------------------- log
  let lgJob = $state('');
  let lgRun = $state('');
  let lg = $state(null);
  let lgErr = $state('');
  async function loadLog(quiet = false) {
    if (!lgJob) return;
    try {
      lg = await api('/api/cloudsync/log?name=' + encodeURIComponent(lgJob) + (lgRun ? '&run=' + encodeURIComponent(lgRun) : ''));
      lgErr = '';
    } catch (e) {
      if (!quiet) lgErr = errorText(e);
    }
  }
  $effect(() => {
    if (tab === 'log' && !lgJob && st?.jobs?.length) lgJob = st.jobs[0].name;
  });
  $effect(() => {
    // reload when the job or the run is chosen
    lgJob;
    lgRun;
    if (tab === 'log') loadLog();
  });
  const lvClass = (l) => (/^\S+ ERROR\b/.test(l) ? 'lv-err' : /^\S+ (WARNING|NOTICE)\b/.test(l) ? 'lv-warn' : /^\S+ STATS\b/.test(l) ? 'lv-stats' : '');

  const lastText = (l) => {
    const parts = [tcs('cs.j.res.' + l.result)];
    if (l.result === 'running') return parts[0];
    return parts[0];
  };
  const resClass = (r) => (r === 'ok' ? 'ok' : r === 'running' ? 'blau' : r === 'skipped' ? 'warn' : 'fehler');
  const stateClass = (s) => (s === 'running' ? 'ok' : s === 'disabled' ? 'warn' : 'aus');
  const dayOptions = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun'];
</script>

<div class="cs">
  <PageHeader title={tcs('cs.title')} intro={tcs('cs.intro')} />

  {#if res.loading}
    <Loading rows={4} />
  {:else if res.error}
    <ErrorState title={errorText(res.error, tcs('cs.error'))} onretry={() => res.reload()} />
  {:else if !st.enabled}
    <EmptyState icon="cloud" title={tcs('cs.off.title')} detail={tcs('cs.off.detail')}>
      <pre class="code">{tcs('cs.off.code')}</pre>
    </EmptyState>
  {:else}
    {#if !st.rclone.installed}
      <p class="hinweis warn"><span></span><span class="text">{tcs('cs.rclone.missing')} <code>{st.rclone.hint}</code></span><span></span></p>
    {/if}
    {#if !st.ram_ok}
      <p class="hinweis warn"><span></span><span class="text">{tcs('cs.ram.low', { n: st.ram_mb })}</span><span></span></p>
    {/if}

    <div class="reiter">
      <Segmented bind:value={tab} label={tcs('cs.title')} options={[['jobs', tcs('cs.tab.jobs')], ['remotes', tcs('cs.tab.remotes')], ['log', tcs('cs.tab.log')]]} />
      {#if st.rclone.version}<span class="small leise">{tcs('cs.rclone.version', { v: st.rclone.version })}</span>{/if}
    </div>

    {#if tab === 'remotes'}
      <section class="abschnitt" aria-labelledby="cs-r">
        <div class="abschnitt-kopf">
          <h2 class="abschnittstitel" id="cs-r">{tcs('cs.r.title')}</h2>
          <button class="btn small primary" type="button" disabled={busy || st.remotes.length >= st.limits.remotes} onclick={() => openRemote(null)}><Icon name="plus" size={15} />{tcs('cs.r.add')}</button>
        </div>
        <p class="small leise">{tcs('cs.r.intro')}</p>
        {#if !st.remotes.length}
          <EmptyState icon="cloud" title={tcs('cs.r.none')} detail={tcs('cs.r.none.d')} />
        {:else}
          <ul class="karten">
            {#each st.remotes as r (r.name)}
              <li class="karte panel">
                <div class="kopf">
                  <strong>{r.name}</strong>
                  <span class="etikett">{r.managed ? tcs('cs.type.' + r.type) : r.type}</span>
                </div>
                {#if !r.managed}
                  <p class="small leise">{tcs('cs.r.foreign', { t: r.type })}</p>
                {:else}
                  <p class="small leise meta">
                    {#each Object.entries(r.options).filter(([, v]) => v && !v.includes('\n')) as [k, v] (k)}
                      <span>{fieldName(r.type, k)}: <code>{v}</code></span>
                    {/each}
                    {#each Object.keys(r.has) as k (k)}
                      <span>{fieldName(r.type, k)}: {tcs('cs.r.stored')}</span>
                    {/each}
                  </p>
                {/if}
                <p class="small leise">{r.used_by.length ? tcs('cs.r.used', { jobs: r.used_by.join(', ') }) : tcs('cs.r.unused')}</p>
                {#if r.last_test}
                  <p class="small {r.last_test.ok ? 'leise' : 'warn-text'}">{tcs('cs.r.lasttest', { when: when(r.last_test.time) })}: {r.last_test.ok ? 'OK' : r.last_test.message}</p>
                {/if}
                <div class="aktionen">
                  <button class="btn small" type="button" disabled={busy || !st.rclone.installed} onclick={() => testRemote(r)} aria-label={tcs('cs.r.test.aria', { n: r.name })}>{tcs('cs.r.test')}</button>
                  {#if r.managed}<button class="btn small" type="button" disabled={busy} onclick={() => openRemote(r)} aria-label={tcs('cs.r.edit.aria', { n: r.name })}>{tcs('cs.r.edit')}</button>{/if}
                  <button class="btn small ghost" type="button" disabled={busy} onclick={() => removeConfirm('remote', r.name)} aria-label={tcs('cs.r.delete.aria', { n: r.name })}><Icon name="trash" size={14} />{tcs('cs.r.delete')}</button>
                </div>
              </li>
            {/each}
          </ul>
        {/if}
      </section>
    {:else if tab === 'jobs'}
      <section class="abschnitt" aria-labelledby="cs-j">
        <div class="abschnitt-kopf">
          <h2 class="abschnittstitel" id="cs-j">{tcs('cs.j.title')}</h2>
          <button class="btn small primary" type="button" disabled={busy || !st.remotes.length || st.jobs.length >= st.limits.jobs} onclick={() => openWizard(null)}><Icon name="plus" size={15} />{tcs('cs.j.add')}</button>
        </div>
        {#if !st.remotes.length}<p class="small leise">{tcs('cs.j.needremote')}</p>{/if}
        {#if !st.jobs.length}
          <EmptyState icon="cloud" title={tcs('cs.j.none')} detail={tcs('cs.j.none.d')} />
        {:else}
          <ul class="karten">
            {#each st.jobs as j (j.name)}
              <li class="karte panel">
                <div class="kopf">
                  <strong>{j.name}</strong>
                  <span class="status {stateClass(j.state)}"><span class="led {stateClass(j.state)}" aria-hidden="true"></span><span class="wort">{tcs('cs.j.state.' + j.state)}</span></span>
                  <span class="etikett {j.direction === 'mirror' ? 'warn' : ''}">{dirName(j.direction)}</span>
                  {#if j.comment}<span class="leise small">{j.comment}</span>{/if}
                </div>
                <p class="weg">
                  {#if j.direction === 'download'}<code>{j.target}</code> <span aria-hidden="true">→</span> <code>{j.local}</code>
                  {:else}<code>{j.local}</code> <span aria-hidden="true">→</span> <code>{j.target}</code>{/if}
                </p>
                <p class="small leise">{j.direction === 'upload' ? tcs('cs.j.upload.safe') : j.direction === 'mirror' ? tcs('cs.j.mirror.warn') : tcs('cs.j.download.warn')}</p>
                <p class="small leise meta">
                  <span>{schedText(j.schedule)}</span>
                  {#if j.next}<span>{tcs('cs.j.next', { when: dateTime(Math.floor(new Date(j.next).getTime() / 1000)) })}</span>{/if}
                </p>
                <p class="small meta">
                  <span class="leise">{tcs('cs.j.last')}:</span>
                  {#if j.last}
                    <span class="status {resClass(j.last.result)}"><span class="led {resClass(j.last.result)}" aria-hidden="true"></span><span class="wort">{lastText(j.last)}</span></span>
                    <span class="leise">{tcs('cs.j.last.line', { when: when(j.last.start), dur: duration(j.last.duration_s), bytes: bytes(j.last.bytes), files: j.last.transfers })}</span>
                    {#if j.last.errors}<span class="warn-text">{tcs('cs.j.last.errors', { n: j.last.errors })}</span>{/if}
                    {#if j.last.checksum_errors}<span class="warn-text">{tcs('cs.j.last.sum', { n: j.last.checksum_errors })}</span>{/if}
                  {:else}<span class="leise">{tcs('cs.j.last.never')}</span>{/if}
                </p>
                {#if j.last?.last_error && j.last.result !== 'ok'}<p class="small warn-text">{j.last.last_error}</p>{/if}
                {#each j.problems || [] as p (p.code)}<p class="small warn-text">{tcs('cs.j.problem', { p: say('b', p) })}</p>{/each}
                {#if j.direction === 'mirror' && !j.armed}
                  <p class="hinweis blau"><span></span><span class="text">{j.dry_fits ? tcs('cs.j.dry.when', { when: when(j.dry.time) }) + ' ' : ''}{j.dry_fits ? '' : tcs('cs.j.arm.need')}</span><span></span></p>
                {/if}
                <div class="aktionen">
                  {#if j.state === 'running'}
                    <button class="btn small" type="button" disabled={busy} onclick={() => act('job_cancel', j.name)} aria-label={tcs('cs.j.aria', { a: tcs('cs.j.cancel'), n: j.name })}><Icon name="close" size={14} />{tcs('cs.j.cancel')}</button>
                  {:else}
                    <button class="btn small primary" type="button" disabled={busy || !j.can_run || !st.rclone.installed} onclick={() => act('job_run', j.name)} aria-label={tcs('cs.j.aria', { a: tcs('cs.j.run'), n: j.name })}><Icon name="play" size={14} />{tcs('cs.j.run')}</button>
                    <button class="btn small" type="button" disabled={busy || !st.rclone.installed} onclick={() => act('job_dryrun', j.name)} aria-label={tcs('cs.j.aria', { a: tcs('cs.j.dry'), n: j.name })}>{tcs('cs.j.dry')}</button>
                  {/if}
                  {#if j.dry}
                    <button class="btn small ghost" type="button" onclick={() => openDry(j)} aria-label={tcs('cs.j.aria', { a: tcs('cs.j.preview'), n: j.name })}>{tcs('cs.j.preview')}</button>
                  {/if}
                  {#if j.direction === 'mirror'}
                    {#if j.armed}
                      <button class="btn small" type="button" disabled={busy} onclick={() => act('job_disarm', j.name)} aria-label={tcs('cs.j.aria', { a: tcs('cs.j.disarm'), n: j.name })}>{tcs('cs.j.disarm')}</button>
                    {:else}
                      <button class="btn small" type="button" disabled={busy || !j.dry_fits} title={j.dry_fits ? '' : tcs('cs.j.arm.need')} onclick={() => act('job_arm', j.name)} aria-label={tcs('cs.j.aria', { a: tcs('cs.j.arm'), n: j.name })}>{tcs('cs.j.arm')}</button>
                    {/if}
                  {/if}
                  <button class="btn small" type="button" disabled={busy || j.state === 'running'} onclick={() => openWizard(j)} aria-label={tcs('cs.j.aria', { a: tcs('cs.j.edit'), n: j.name })}>{tcs('cs.j.edit')}</button>
                  <button class="btn small ghost" type="button" disabled={busy} onclick={() => removeConfirm('job', j.name)} aria-label={tcs('cs.j.aria', { a: tcs('cs.j.delete'), n: j.name })}><Icon name="trash" size={14} />{tcs('cs.j.delete')}</button>
                </div>
              </li>
            {/each}
          </ul>
        {/if}
      </section>
    {:else}
      <section class="abschnitt" aria-labelledby="cs-l">
        <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="cs-l">{tcs('cs.l.title')}</h2></div>
        {#if !st.jobs.length}
          <p class="leise">{tcs('cs.l.none')}</p>
        {:else}
          <div class="zeile wahl">
            <div class="gfeld">
              <label for="cs-lj">{tcs('cs.l.job')}</label>
              <select id="cs-lj" class="input" bind:value={lgJob} onchange={() => (lgRun = '')}>
                {#each st.jobs as j (j.name)}<option value={j.name}>{j.name}</option>{/each}
              </select>
            </div>
            <div class="gfeld">
              <label for="cs-lr">{tcs('cs.l.run')}</label>
              <select id="cs-lr" class="input" bind:value={lgRun} disabled={!lg?.runs?.length}>
                <option value="">{lg?.runs?.[0] ? when(lg.runs[0].start) + ' (' + tcs('cs.l.mode.' + lg.runs[0].mode) + ')' : '–'}</option>
                {#each (lg?.runs || []).slice(1) as r (r.id)}<option value={r.id}>{when(r.start)} ({tcs('cs.l.mode.' + r.mode)}, {tcs('cs.j.res.' + r.result)})</option>{/each}
              </select>
            </div>
          </div>
          {#if lgErr}<p class="warn-text">{lgErr}</p>{/if}
          {#if lg?.run}
            <p class="small leise">{tcs('cs.l.mode.' + lg.run.mode)} · {tcs('cs.j.res.' + lg.run.result)} · {duration(lg.run.duration_s)} · {bytes(lg.run.bytes)}</p>
          {/if}
          {#if lg?.running}<p class="small leise">{tcs('cs.l.live')}</p>{/if}
          {#if lg && !lg.runs.length}
            <p class="leise">{tcs('cs.l.none')}</p>
          {:else if lg}
            <pre class="logbox" tabindex="0" aria-label={tcs('cs.l.title')}>{#each lg.lines as l, i (i)}<span class={lvClass(l)}>{l}</span>
{:else}{tcs('cs.l.empty')}{/each}</pre>
            <p class="small leise">{tcs('cs.l.hint')}</p>
          {/if}
        {/if}
      </section>
    {/if}
  {/if}
</div>

<!-- plan -->
<Dialog bind:open={planOpen} title={tcs('cs.plan.title')} wide>
  {#if plan}
    <div class="form">
      <p><strong>{plan.title}</strong></p>
      {#if plan.steps.length}
        <h3>{tcs('cs.plan.steps')}</h3>
        <ul class="liste">{#each plan.steps as s, i (i)}<li>{say('s', s)}</li>{/each}</ul>
      {/if}
      {#if plan.warnings.length}
        <h3>{tcs('cs.plan.warnings')}</h3>
        {#each plan.warnings as f, i (i)}<p class="hinweis warn"><span></span><span class="text">{say('w', f)}</span><span></span></p>{/each}
      {/if}
    </div>
  {/if}
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (planOpen = false)}>{tcs('cs.plan.cancel')}</button>
    <button class="btn primary" type="button" disabled={busy} onclick={runPlan}>{tcs('cs.plan.apply')}</button>
  {/snippet}
</Dialog>

<!-- connection form -->
<Dialog bind:open={rfOpen} title={rf?.create ? tcs('cs.rf.new') : tcs('cs.rf.edit', { n: rf?.name })} wide onclose={clearSecrets}>
  {#if rf && spec}
    <form class="form" autocomplete="off" onsubmit={(e) => { e.preventDefault(); if (rfReady) reviewRemote(); }}>
      <div class="feld">
        <label for="rf-type">{tcs('cs.rf.type')}</label>
        <select id="rf-type" class="input" value={rf.type} disabled={!rf.create} onchange={(e) => pickType(e.currentTarget.value)}>
          {#each TYPES as ty (ty)}<option value={ty}>{tcs('cs.type.' + ty)}</option>{/each}
        </select>
      </div>
      <div class="feld">
        <label for="rf-name">{tcs('cs.rf.name')}</label>
        <input id="rf-name" class="input" bind:value={rf.name} disabled={!rf.create} maxlength="32" autocapitalize="none" spellcheck="false" autocomplete="off" aria-invalid={rfNameBad} />
        <p class="small {rfNameBad ? 'warn-text' : 'leise'}">{rfNameBad ? tcs('cs.rf.name.bad') : tcs('cs.rf.name.d')}</p>
      </div>

      {#if spec.oauth}
        <div class="anleitung">
          <h3>{tcs('cs.oauth.title')}</h3>
          <ol>
            <li>{tcs('cs.oauth.1')}</li>
            <li>{tcs('cs.oauth.2')}<pre class="code">{authCmd}</pre></li>
            <li>{tcs('cs.oauth.3')}</li>
          </ol>
          <p class="small leise">{tcs('cs.oauth.note')}</p>
        </div>
      {/if}

      {#each spec.fields as f (f.key)}
        {#if f.secret || !f.meta || f.key === 'bucket' || f.key === 'host_key'}
          {@const id = 'rf-f-' + f.key}
          {@const lbl = fieldName(rf.type, f.key)}
          <div class="feld">
            <label for={id}>{lbl}{f.required ? ' *' : ''}</label>
            {#if f.kind === 'token'}
              <textarea {id} class="input mono" rows="4" spellcheck="false" autocomplete="off" placeholder={rf.has[f.key] ? tcs('cs.r.stored') : tcs('cs.rf.token.ph')} bind:value={rf.creds[f.key]}></textarea>
              {#if tokenCheck}<p class="small {tokenCheck.ok ? 'leise' : 'warn-text'}">{tokenCheck.ok ? tcs('cs.rf.token.ok') : tcs('cs.rf.token.bad', { why: tokenCheck.why })}</p>{/if}
            {:else if f.secret && textareaKinds.includes(f.kind)}
              <textarea {id} class="input mono" rows="5" spellcheck="false" autocomplete="off" placeholder={rf.has[f.key] ? tcs('cs.r.stored') : ''} bind:value={rf.creds[f.key]}></textarea>
            {:else if f.secret}
              <input {id} class="input" type="password" autocomplete="off" spellcheck="false" placeholder={rf.has[f.key] ? tcs('cs.r.stored') : ''} bind:value={rf.creds[f.key]} />
            {:else if f.kind === 'choice'}
              <select {id} class="input" bind:value={rf.options[f.key]}>
                {#if !f.required}<option value=""></option>{/if}
                {#each f.choices as c (c)}<option value={c}>{c}</option>{/each}
              </select>
            {:else if f.kind === 'hostkey'}
              <textarea {id} class="input mono" rows="3" spellcheck="false" autocomplete="off" placeholder="host ssh-ed25519 AAAA…" bind:value={rf.options[f.key]}></textarea>
            {:else}
              <input {id} class="input" inputmode={f.kind === 'int' ? 'numeric' : undefined} autocapitalize="none" spellcheck="false" autocomplete="off" bind:value={rf.options[f.key]} />
            {/if}
            {#if f.secret && rf.has[f.key] && !rf.create}<p class="small leise">{tcs('cs.rf.keep')}</p>{/if}
            {#if hasText('cs.fh.' + f.key)}<p class="small leise">{tcs('cs.fh.' + f.key)}</p>{/if}
          </div>
        {/if}
      {/each}
      <p class="small leise">{tcs('cs.rf.secret.note')}</p>
    </form>
  {/if}
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (rfOpen = false)}>{tcs('cs.rf.cancel')}</button>
    <button class="btn primary" type="button" disabled={busy || !rfReady} onclick={reviewRemote}>{tcs('cs.rf.save')}</button>
  {/snippet}
</Dialog>

<!-- connection test -->
<Dialog bind:open={testOpen} title={tcs('cs.r.test.title', { n: testName })}>
  {#if testing}
    <Loading rows={2} />
    <p class="small leise" role="status">{tcs('cs.r.testing')}</p>
  {:else if testRes}
    <div class="form" role="status">
      <p class="hinweis {testRes.ok ? 'ok' : 'warn'}"><span></span><span class="text">{testRes.ok ? tcs('cs.r.test.ok', { s: testRes.duration.toFixed(1) }) : tcs('cs.r.test.fail')}</span><span></span></p>
      {#if testRes.message}<pre class="code">{testRes.message}</pre>{/if}
      {#if testRes.ok}
        {#if testRes.entries?.length}
          <p class="small leise">{tcs('cs.r.test.folders')}</p>
          <ul class="liste">{#each testRes.entries as e (e)}<li><code>{e}</code></li>{/each}</ul>
        {:else}<p class="small leise">{tcs('cs.r.test.empty')}</p>{/if}
      {/if}
    </div>
  {/if}
</Dialog>

<!-- job wizard -->
<Dialog bind:open={wOpen} title={w?.create ? tcs('cs.w.new') : tcs('cs.w.edit', { n: w?.name })} wide>
  {#if w}
    <p class="small leise" aria-live="polite">{tcs('cs.w.step', { i: w.step, n: WSTEPS })}: {tcs('cs.w.s' + w.step)}</p>
    <form class="form" autocomplete="off" onsubmit={(e) => { e.preventDefault(); if (w.step < WSTEPS) { if (w.step !== 1 || step1Ok) w.step++; } else reviewJob(); }}>
      {#if w.step === 1}
        <div class="feld">
          <label for="w-name">{tcs('cs.w.name')}</label>
          <input id="w-name" class="input" bind:value={w.name} disabled={!w.create} maxlength="32" autocapitalize="none" spellcheck="false" />
          <p class="small {w.name && !nameRe.test(w.name) ? 'warn-text' : 'leise'}">{tcs('cs.rf.name.d')}</p>
        </div>
        <div class="feld">
          <label for="w-comment">{tcs('cs.w.comment')}</label>
          <input id="w-comment" class="input" maxlength="80" bind:value={w.comment} />
        </div>
        <fieldset class="feld richtung">
          <legend class="label">{tcs('cs.w.direction')}</legend>
          {#each ['upload', 'mirror', 'download'] as d (d)}
            <label class="check"><input type="radio" name="w-dir" value={d} bind:group={w.direction} />
              <span><strong>{dirName(d)}</strong><br /><span class="small {d === 'upload' ? 'leise' : 'warn-text'}">{d === 'upload' ? tcs('cs.j.upload.safe') : d === 'mirror' ? tcs('cs.j.mirror.warn') : tcs('cs.j.download.warn')}</span></span>
            </label>
          {/each}
        </fieldset>
        <div class="zwei">
          <div class="feld">
            <label for="w-share">{tcs('cs.w.share')}</label>
            <select id="w-share" class="input" bind:value={w.share}>
              <option value="">{tcs('cs.w.share.pick')}</option>
              {#each st.shares as s (s.name)}<option value={s.name} disabled={!s.offered}>{s.name}{s.offered ? '' : ' (' + say('b', { code: s.why, args: {} }) + ')'}</option>{/each}
            </select>
          </div>
          <div class="feld">
            <label for="w-path">{tcs('cs.w.path')}</label>
            <input id="w-path" class="input" bind:value={w.path} placeholder={tcs('cs.w.path.ph')} autocapitalize="none" spellcheck="false" />
          </div>
        </div>
        <div class="zwei">
          <div class="feld">
            <label for="w-remote">{tcs('cs.w.remote')}</label>
            <select id="w-remote" class="input" bind:value={w.remote} onchange={prefillPath}>
              {#each st.remotes as r (r.name)}<option value={r.name}>{r.name} ({r.type})</option>{/each}
            </select>
          </div>
          <div class="feld">
            <label for="w-rpath">{tcs('cs.w.rpath')}</label>
            <input id="w-rpath" class="input" bind:value={w.rpath} autocapitalize="none" spellcheck="false" />
            <p class="small leise">{bucketStyle ? tcs('cs.w.rpath.bucket') : tcs('cs.w.rpath.plain')}</p>
          </div>
        </div>
      {:else if w.step === 2}
        <div class="zwei">
          <div class="feld">
            <label for="w-inc">{tcs('cs.w.include')}</label>
            <textarea id="w-inc" class="input mono" rows="3" spellcheck="false" bind:value={w.include}></textarea>
          </div>
          <div class="feld">
            <label for="w-exc">{tcs('cs.w.exclude')}</label>
            <textarea id="w-exc" class="input mono" rows="3" spellcheck="false" bind:value={w.exclude}></textarea>
          </div>
        </div>
        <p class="small leise">{tcs('cs.w.pattern.d')}</p>
        <div class="zwei">
          <div class="feld">
            <label for="w-max">{tcs('cs.w.maxsize')}</label>
            <input id="w-max" class="input" bind:value={w.maxsize} placeholder={tcs('cs.w.maxsize.ph')} spellcheck="false" />
          </div>
          <div class="feld">
            <label for="w-age">{tcs('cs.w.minage')}</label>
            <input id="w-age" class="input" bind:value={w.minage} placeholder={tcs('cs.w.minage.ph')} spellcheck="false" />
          </div>
        </div>
        <div class="feld">
          <label for="w-bw">{tcs('cs.w.bw')}</label>
          <input id="w-bw" class="input mono" bind:value={w.bw} spellcheck="false" />
          <div class="aktionen">
            <button class="btn small ghost" type="button" onclick={() => (w.bw = st.defaults.bwlimit)}>{st.defaults.bwlimit}</button>
            <button class="btn small ghost" type="button" onclick={() => (w.bw = 'off')}>{tcs('cs.w.bw.off')}</button>
          </div>
          <p class="small leise">{tcs('cs.w.bw.d')}</p>
        </div>
        <div class="zwei">
          <div class="feld">
            <label for="w-tr">{tcs('cs.w.transfers')}</label>
            <input id="w-tr" class="input" type="number" min="1" max="8" bind:value={w.transfers} />
          </div>
          <div class="feld">
            <label for="w-ch">{tcs('cs.w.checkers')}</label>
            <input id="w-ch" class="input" type="number" min="1" max="16" bind:value={w.checkers} />
          </div>
        </div>
        <p class="small leise">{tcs('cs.w.parallel.d')}</p>
        {#if w.direction === 'mirror'}
          <fieldset class="feld schutz">
            <legend class="label">{tcs('cs.w.guard')}</legend>
            <p class="small leise">{tcs('cs.w.guard.d')}</p>
            <div class="zwei">
              <div class="feld">
                <label for="w-pct">{tcs('cs.w.delpct')}</label>
                <input id="w-pct" class="input" type="number" min="1" max="100" bind:value={w.pct} />
              </div>
              <div class="feld">
                <label for="w-files">{tcs('cs.w.delfiles')}</label>
                <input id="w-files" class="input" type="number" min="1" max="100000" bind:value={w.files} />
              </div>
            </div>
            <label class="check"><input type="checkbox" bind:checked={w.backup} /><span>{tcs('cs.w.backupdir')}</span></label>
            <p class="hinweis blau"><span></span><span class="text">{tcs('cs.w.dryduty')}</span><span></span></p>
          </fieldset>
        {/if}
      {:else if w.step === 3}
        <fieldset class="feld richtung">
          <legend class="label">{tcs('cs.w.sched')}</legend>
          {#each ['none', 'daily', 'weekly'] as k (k)}
            <label class="check"><input type="radio" name="w-sched" value={k} bind:group={w.kind} /><span>{tcs('cs.w.sched.' + k)}</span></label>
          {/each}
        </fieldset>
        {#if w.kind !== 'none'}
          <div class="zwei">
            <div class="feld">
              <label for="w-time">{tcs('cs.w.time')}</label>
              <input id="w-time" class="input" type="time" bind:value={w.time} />
            </div>
            {#if w.kind === 'weekly'}
              <div class="feld">
                <label for="w-day">{tcs('cs.w.day')}</label>
                <select id="w-day" class="input" bind:value={w.day}>{#each dayOptions as d (d)}<option value={d}>{tcs('cs.day.' + d)}</option>{/each}</select>
              </div>
            {/if}
          </div>
        {/if}
        <p class="small leise">{tcs('cs.w.sched.d')}</p>
      {:else}
        <dl class="summe">
          <dt>{tcs('cs.w.name')}</dt><dd>{w.name}</dd>
          <dt>{tcs('cs.w.direction')}</dt><dd>{dirName(w.direction)}</dd>
          <dt>{w.direction === 'download' ? tcs('cs.w.sum.to') : tcs('cs.w.sum.from')}</dt><dd><code>{w.share}{w.path ? '/' + w.path : ''}</code></dd>
          <dt>{w.direction === 'download' ? tcs('cs.w.sum.from') : tcs('cs.w.sum.to')}</dt><dd><code>{w.remote}:{w.rpath}</code></dd>
          <dt>{tcs('cs.w.include')}</dt><dd>{lines(w.include).join(', ') || tcs('cs.w.sum.none')}</dd>
          <dt>{tcs('cs.w.exclude')}</dt><dd>{lines(w.exclude).join(', ') || tcs('cs.w.sum.none')}</dd>
          <dt>{tcs('cs.w.bw')}</dt><dd><code>{w.bw}</code></dd>
          <dt>{tcs('cs.w.sched')}</dt><dd>{schedText({ kind: w.kind, time: w.time, day: w.day })}</dd>
          {#if w.direction === 'mirror'}<dt>{tcs('cs.w.guard')}</dt><dd>{w.pct} % / {w.files}</dd>{/if}
        </dl>
        {#if w.direction === 'mirror'}<p class="hinweis blau"><span></span><span class="text">{tcs('cs.w.dryduty')}</span><span></span></p>{/if}
        {#if w.direction === 'download'}<p class="hinweis warn"><span></span><span class="text">{tcs('cs.j.download.warn')}</span><span></span></p>{/if}
      {/if}
    </form>
  {/if}
  {#snippet footer()}
    {#if w}
      <button class="btn" type="button" onclick={() => (w.step > 1 ? w.step-- : (wOpen = false))}>{w.step > 1 ? tcs('cs.w.back') : tcs('cs.rf.cancel')}</button>
      {#if w.step < WSTEPS}
        <button class="btn primary" type="button" disabled={w.step === 1 && !step1Ok} onclick={() => w.step++}>{tcs('cs.w.next')}</button>
      {:else}
        <button class="btn primary" type="button" disabled={busy} onclick={reviewJob}>{tcs('cs.w.save')}</button>
      {/if}
    {/if}
  {/snippet}
</Dialog>

<!-- dry run preview -->
<Dialog bind:open={dryOpen} title={tcs('cs.d.title', { n: dryName })} wide>
  {#if !dryData}
    <Loading rows={3} />
  {:else}
    <div class="form">
      <p class="small leise">{tcs('cs.d.intro')} {tcs('cs.j.dry.when', { when: when(dryData.time) })}</p>
      {#if dryJob?.state === 'running'}<p class="hinweis blau" role="status"><span></span><span class="text">{tcs('cs.d.running')}</span><span></span></p>{/if}
      {#if dryData.result !== 'ok'}
        <p class="hinweis warn"><span></span><span class="text">{tcs('cs.d.failed', { e: dryData.error })}</span><span></span></p>
      {:else}
        {#if dryStale}<p class="hinweis warn"><span></span><span class="text">{tcs('cs.d.stale')}</span><span></span></p>{/if}
        <div class="zahlen">
          <div><strong>{dryData.new}</strong><span class="leise small">{tcs('cs.d.new')}</span></div>
          <div><strong>{dryData.changed}</strong><span class="leise small">{tcs('cs.d.changed')}</span></div>
          <div class={dryData.delete ? 'rot' : ''}><strong>{dryData.delete}</strong><span class="leise small">{tcs('cs.d.delete')}</span></div>
        </div>
        <p class="small leise">{tcs('cs.d.bytes', { b: bytes(dryData.bytes) })}</p>
        {#if dryData.direction === 'mirror'}
          <p class="hinweis {dryData.exceeds ? 'warn' : 'blau'}"><span></span><span class="text">{dryData.exceeds ? tcs('cs.d.limit', { m: dryData.max_delete, n: dryData.delete }) : tcs('cs.d.limit.ok', { m: dryData.max_delete })}</span><span></span></p>
        {/if}
        {#if !dryData.new && !dryData.changed && !dryData.delete}
          <p class="leise">{tcs('cs.d.none')}</p>
        {:else}
          <Segmented bind:value={dryFilter} label={tcs('cs.d.title', { n: dryName })} size="sm"
            options={[['all', tcs('cs.d.all')], ['new', tcs('cs.d.new')], ['changed', tcs('cs.d.changed')], ['delete', tcs('cs.d.delete')]]} />
          <div class="panel tabellenpanel scroll">
            <table class="table">
              <thead><tr><th>{tcs('cs.d.col.kind')}</th><th>{tcs('cs.d.col.path')}</th><th>{tcs('cs.d.col.size')}</th></tr></thead>
              <tbody>
                {#each dryFiles as f, i (i)}
                  <tr><td data-titel={tcs('cs.d.col.kind')}><span class="etikett {f.kind === 'delete' ? 'warn' : ''}">{tcs('cs.d.' + f.kind)}</span></td><td data-titel={tcs('cs.d.col.path')}><code>{f.path}</code></td><td data-titel={tcs('cs.d.col.size')}>{bytes(f.size)}</td></tr>
                {/each}
              </tbody>
            </table>
          </div>
          <p class="small leise">{tcs('cs.d.first', { n: 50 })}</p>
        {/if}
      {/if}
    </div>
  {/if}
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (dryOpen = false)}>{tcs('cs.d.close')}</button>
    {#if dryJob && dryJob.direction === 'mirror' && !dryJob.armed && dryJob.dry_fits}
      <button class="btn primary" type="button" disabled={busy} onclick={armFromDry}>{tcs('cs.d.arm')}</button>
    {/if}
  {/snippet}
</Dialog>

<style>
  .cs { display: grid; gap: var(--a-5); }
  .reiter { display: flex; flex-wrap: wrap; gap: var(--a-3); align-items: center; }
  .karten { display: grid; gap: var(--a-3); list-style: none; margin: 0; padding: 0; }
  .karte { display: grid; gap: var(--a-2); }
  .kopf { display: flex; flex-wrap: wrap; gap: var(--a-3); align-items: center; }
  .weg { display: flex; flex-wrap: wrap; gap: var(--a-2); align-items: center; margin: 0; overflow-wrap: anywhere; }
  .meta { display: flex; flex-wrap: wrap; gap: var(--a-1) var(--a-4); margin: 0; }
  .aktionen { display: flex; flex-wrap: wrap; gap: var(--a-2); }
  .warn-text { color: var(--warn-text); }
  .form { display: grid; gap: var(--a-4); }
  .feld { display: grid; gap: var(--a-2); min-width: 0; border: 0; padding: 0; margin: 0; }
  .feld > label:first-child, .label { font-weight: 600; }
  .zwei { display: grid; grid-template-columns: repeat(auto-fit, minmax(14rem, 1fr)); gap: var(--a-4); align-items: start; }
  .check { display: flex; gap: var(--a-3); align-items: flex-start; }
  .richtung { gap: var(--a-3); }
  .schutz { padding: var(--a-3); border: 1px solid var(--linie); border-radius: var(--r-md); }
  .mono { font-family: var(--mono); font-size: 0.8125rem; }
  .code { margin: var(--a-2) 0 0; padding: var(--a-3); border-radius: var(--r-md); background: var(--flaeche-3); font-family: var(--mono); white-space: pre-wrap; overflow-wrap: anywhere; }
  .anleitung { padding: var(--a-3); border-radius: var(--r-md); background: var(--flaeche-2); }
  .anleitung ol { margin: var(--a-2) 0; padding-left: 1.4rem; display: grid; gap: var(--a-2); }
  h3 { margin: 0 0 var(--a-2); font-size: 1rem; }
  .liste { margin: 0; padding-left: 1.2rem; display: grid; gap: var(--a-1); }
  .wahl { display: flex; flex-wrap: wrap; gap: var(--a-4); }
  .gfeld { display: grid; gap: 4px; min-width: 12rem; }
  .logbox { max-height: 28rem; overflow: auto; margin: 0; padding: var(--a-3); border-radius: var(--r-md); background: var(--flaeche-3); font-family: var(--mono); font-size: 0.8125rem; line-height: 1.5; white-space: pre-wrap; overflow-wrap: anywhere; }
  .logbox span { display: block; }
  .lv-err { color: var(--fehler-text); }
  .lv-warn { color: var(--warn-text); }
  .lv-stats { color: var(--text-3); }
  .summe { display: grid; grid-template-columns: max-content 1fr; gap: var(--a-2) var(--a-4); margin: 0; }
  .summe dt { color: var(--text-2); }
  .summe dd { margin: 0; overflow-wrap: anywhere; }
  .zahlen { display: flex; flex-wrap: wrap; gap: var(--a-5); }
  .zahlen div { display: grid; }
  .zahlen strong { font-size: 1.6rem; }
  .zahlen .rot strong { color: var(--fehler-text); }
  .scroll { max-height: 18rem; overflow: auto; }
  @media (max-width: 640px) {
    .aktionen .btn { flex: 1 1 auto; }
    .summe { grid-template-columns: 1fr; }
  }
</style>
