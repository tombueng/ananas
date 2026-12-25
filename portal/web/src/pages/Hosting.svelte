<script>
  // Websites: one small container per site (static, PHP, Python, Node, Java) with
  // its own network, limits, domains and automatic updates. List "My websites",
  // a detail drawer with tabs, and the wizard "New website".
  import Icon from '../components/Icon.svelte';
  import PageHeader from '../components/PageHeader.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import Loading from '../components/Loading.svelte';
  import Dialog from '../components/Dialog.svelte';
  import Toggle from '../components/Toggle.svelte';
  import Meter from '../components/Meter.svelte';
  import Segmented from '../components/Segmented.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { api } from '../lib/api.js';
  import { confirm, confirmState } from '../lib/confirm.svelte.js';
  import { openJob } from '../lib/jobs.svelte.js';
  import { toast, errorText, app } from '../lib/state.svelte.js';
  import { th } from '../lib/texte-hosting.js';
  import { relTime, bytes, dateTime } from '../lib/format.js';
  import { inTenant } from '../lib/tenant.svelte.js';

  const res = resource('/api/hosting/sites', { interval: 8000 });
  const rts = resource('/api/hosting/runtimes');
  const d = $derived(res.data);
  const sites = $derived(d?.sites || []);
  const runtimes = $derived(rts.data?.runtimes || d?.runtimes || []);
  const tenantScope = $derived(inTenant());

  let q = $state('');
  let filter = $state('all');
  let busy = $state(false);

  const ts = (s) => (s ? Date.parse(s) / 1000 : 0);
  const rtName = (id) => runtimes.find((r) => r.id === id)?.name || id;
  const status = (x) => x.live?.status || x.state;
  function led(x) {
    switch (status(x)) {
      case 'running': return 'ok';
      case 'starting': case 'creating': case 'updating': case 'deleting': return 'blau';
      case 'unhealthy': return 'warn';
      case 'stopped': return 'aus';
      default: return 'fehler';
    }
  }
  const problem = (x) => ['unhealthy', 'missing', 'failed'].includes(status(x)) || x.update?.result === 'failed' || x.disk_over;
  const shown = $derived(
    sites.filter((x) => {
      if (filter === 'running' && status(x) !== 'running') return false;
      if (filter === 'stopped' && status(x) !== 'stopped') return false;
      if (filter === 'problem' && !problem(x)) return false;
      if (!q) return true;
      return (x.id + ' ' + x.name + ' ' + (x.domains || []).join(' ') + ' ' + x.runtime).toLowerCase().includes(q.toLowerCase());
    }),
  );
  const running = $derived(sites.filter((x) => status(x) === 'running').length);
  const reservedRam = $derived(sites.reduce((n, x) => n + x.limits.ram_mb + (x.runtime === 'php' ? 64 : 0), 0));
  const reservedCpu = $derived(Math.round(sites.reduce((n, x) => n + x.limits.cpus * 100 + (x.runtime === 'php' ? 25 : 0), 0)));
  const lim = $derived(d?.use?.limits);

  function updText(x) {
    if (x.state === 'updating') return th('ho.st.updating');
    const r = x.update?.result;
    if (!r) return th('ho.up.none');
    return th('ho.up.' + r);
  }
  const updLevel = (x) => (x.update?.result === 'failed' ? 'fehler' : x.update?.result ? 'ok' : '');

  // after a change the list is reloaded a few times while the job works
  function refreshSoon() {
    for (const ms of [1200, 3500, 8000, 16000]) setTimeout(() => res.reload(), ms);
  }

  // ---------- actions ----------
  async function act(x, action, extra = {}) {
    if (action === 'stop' || action === 'restart') {
      const ok = await confirm({ title: th('ho.' + action + '.q', { n: x.name }), detail: th('ho.' + action + '.d'), confirmLabel: th('ho.a.' + action), danger: action === 'stop' });
      if (!ok) return;
    }
    busy = true;
    try {
      const r = await api(`/api/hosting/sites/${encodeURIComponent(x.id)}/${action}`, { method: 'POST', body: extra });
      openJob(r, th('ho.job.' + action, { n: x.id }));
      refreshSoon();
    } catch (e) {
      toast(e.message, 'error', 9000);
    } finally {
      busy = false;
    }
  }
  async function updateNow(x) {
    const ok = await confirm({ title: th('ho.update.q', { n: x.name }), detail: th('ho.update.d'), confirmLabel: th('ho.a.update'), option: th('ho.update.force') });
    if (!ok) return;
    await act(x, 'update', { force: !!confirmState.optionValue });
  }
  async function patch(x, body) {
    busy = true;
    try {
      const r = await api('/api/hosting/sites/' + encodeURIComponent(x.id), { method: 'PATCH', body });
      toast(th('ho.saved', { n: x.name }));
      openJob(r, th('ho.job.save', { n: x.id }));
      refreshSoon();
      return true;
    } catch (e) {
      toast(e.message, 'error', 10000);
      return false;
    } finally {
      busy = false;
    }
  }
  async function remove(x) {
    const ok = await confirm({ title: th('ho.delete.q', { n: x.name }), detail: th('ho.delete.detail'), confirmLabel: th('ho.delete'), danger: true, typeName: x.id, option: th('ho.delete.data') });
    if (!ok) return;
    const data = !!confirmState.optionValue;
    busy = true;
    try {
      const r = await api('/api/hosting/sites/' + encodeURIComponent(x.id) + '?confirm=' + encodeURIComponent(x.id) + (data ? '&delete_data=1' : ''), { method: 'DELETE' });
      toast(th('ho.deleted', { n: x.name }));
      openJob(r, th('ho.job.delete', { n: x.id }));
      detailOpen = false;
      refreshSoon();
    } catch (e) {
      toast(e.message, 'error', 9000);
    } finally {
      busy = false;
    }
  }
  async function copy(text) {
    try {
      await navigator.clipboard.writeText(text);
      toast(th('ho.copied'));
    } catch {}
  }

  // ---------- detail drawer ----------
  let detailOpen = $state(false);
  let sel = $state('');
  let tab = $state('overview');
  const site = $derived(sites.find((x) => x.id === sel));
  const tabs = $derived([
    ['overview', th('ho.t.overview')], ['domains', th('ho.t.domains')], ['runtime', th('ho.t.runtime')], ['cron', th('ho.t.cron')], ['files', th('ho.t.files')],
    ...(d?.databases?.enabled ? [['databases', th('ho.t.databases')]] : []), ...(d?.sftp?.enabled ? [['access', th('ho.t.access')]] : []),
    ['logs', th('ho.t.logs')], ['resources', th('ho.t.resources')], ['updates', th('ho.t.updates')],
  ]);

  // forms (copies of the site; saved with PATCH; "dirty" = differs from the site)
  let fDomains = $state([]);
  let fPublic = $state(false);
  let newDomain = $state('');
  let fVersion = $state('');
  let fEntry = $state('');
  let fEnv = $state([]);
  let showEnv = $state(false);
  let fRam = $state('');
  let fCpus = $state('');
  let fDisk = $state('');
  let fFrom = $state('03:00');
  let fTo = $state('05:00');
  let fOwnWindow = $state(false);
  let fCron = $state([]);

  function resetForms(x) {
    if (!x) return;
    fCron = (x.cron || []).map((j) => ({ ...j }));
    fDomains = [...(x.domains || [])];
    fPublic = !!x.public;
    newDomain = '';
    fVersion = x.version;
    fEntry = x.entry || '';
    fEnv = Object.entries(x.env || {}).sort().map(([k, v]) => ({ k, v }));
    showEnv = false;
    fRam = String(x.limits.ram_mb);
    fCpus = String(x.limits.cpus);
    fDisk = String(x.limits.disk_mb);
    fOwnWindow = !!x.update_window;
    [fFrom, fTo] = (x.update_window || x.window || '03:00-05:00').split('-');
  }
  function openDetail(x, t = 'overview') {
    sel = x.id;
    tab = t;
    resetForms(x);
    detailOpen = true;
  }
  function setTab(t) {
    tab = t;
    resetForms(site);
  }

  // domains
  const domRe = /^(?=.{1,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{1,23}$/;
  const domErr = $derived(!newDomain.trim() ? '' : !domRe.test(newDomain.trim().toLowerCase()) ? th('ho.d.invalid') : fDomains.includes(newDomain.trim().toLowerCase()) ? th('ho.d.dup') : '');
  function addDomain() {
    const v = newDomain.trim().toLowerCase();
    if (!v || domErr) return;
    fDomains = [...fDomains, v];
    newDomain = '';
  }
  const domDirty = $derived(site && (fDomains.join(',') !== (site.domains || []).join(',') || fPublic !== !!site.public));
  const certInfo = (name) => site?.domain_info?.find((i) => i.name === name)?.tls;
  async function saveDomains() {
    if (newDomain.trim() && !domErr) addDomain();
    if (await patch(site, { domains: fDomains, public: fPublic })) toast(th('ho.d.saved'));
  }

  // ---------- domain assistant: check and certificate ----------
  // dnsSeen keeps the DNS result of the last check per domain for the status line.
  let dnsSeen = $state({});
  let dc = $state({ open: false, domain: '', loading: false, rep: null, err: '', email: '', busy: false });
  const enc = encodeURIComponent;
  const emailOk = (v) => /^[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$/.test(v) && v.length <= 254;
  async function checkDomain(dom) {
    dc = { open: true, domain: dom, loading: true, rep: null, err: '', email: '', busy: false };
    try {
      dc.rep = await api(`/api/hosting/sites/${enc(site.id)}/domains/${enc(dom)}/check`);
      dnsSeen[dom] = dc.rep.dns;
    } catch (e) {
      dc.err = e.message;
    } finally {
      dc.loading = false;
    }
  }
  // findings carry codes and arguments; arrays are shown as lists
  const flat = (a) => Object.fromEntries(Object.entries(a || {}).map(([k, v]) => [k, Array.isArray(v) ? v.join(', ') : v ?? '']));
  const fText = (f) => th('ho.dc.f.' + f.code, flat(f.args));
  const fLed = (l) => (l === 'ok' ? 'ok' : l === 'error' ? 'fehler' : l === 'warn' ? 'warn' : 'blau');
  const needEmailValue = $derived(dc.rep?.need_email && !emailOk(dc.email.trim()));
  async function requestCert(test) {
    const dom = dc.domain;
    if (!test) {
      const ok = await confirm({ title: th('ho.dc.real.q', { d: dom }), detail: th('ho.dc.real.d'), confirmLabel: th('ho.dc.real'), typeName: dom });
      if (!ok) return;
    }
    dc.busy = true;
    try {
      const body = { test, confirm: test ? '' : dom };
      if (dc.rep?.need_email) body.email = dc.email.trim();
      const r = await api(`/api/hosting/sites/${enc(site.id)}/domains/${enc(dom)}/certificate`, { method: 'POST', body });
      openJob(r, th(test ? 'ho.job.certtest' : 'ho.job.cert', { d: dom }));
      dc.open = false;
      refreshSoon();
    } catch (e) {
      toast(e.message, 'error', 10000);
    } finally {
      dc.busy = false;
    }
  }

  // ---------- cron ----------
  const PRESETS = [
    ['*/5 * * * *', 'ho.c.p.5min'], ['*/15 * * * *', 'ho.c.p.15min'], ['@hourly', 'ho.c.p.hourly'], ['30 3 * * *', 'ho.c.p.night'],
    ['@daily', 'ho.c.p.daily'], ['@weekly', 'ho.c.p.weekly'], ['@monthly', 'ho.c.p.monthly'],
  ];
  const schedRe = /^(@(hourly|daily|midnight|weekly|monthly|yearly|annually)|([0-9*/,-]+\s+){4}[0-9*/,-]+)$/i;
  const cronRowErr = (j) =>
    !schedRe.test(j.schedule.trim()) ? th('ho.c.bad.schedule') : !j.command.trim() ? th('ho.c.bad.empty') : [...j.command].length > 500 ? th('ho.c.bad.long') : /[\x00-\x08\x0a-\x1f\x7f]/.test(j.command) ? th('ho.c.bad.ctrl') : j.timeout_seconds && (j.timeout_seconds < 5 || j.timeout_seconds > 3600) ? th('ho.c.bad.timeout') : '';
  const cronBody = $derived(fCron.map((j) => ({ id: j.id || undefined, schedule: j.schedule.trim(), command: j.command.trim(), enabled: !!j.enabled, timeout_seconds: j.timeout_seconds ? +j.timeout_seconds : undefined })));
  const cronDirty = $derived(
    site && JSON.stringify(cronBody.map((j) => [j.id || '', j.schedule, j.command, j.enabled, j.timeout_seconds || 0])) !== JSON.stringify((site.cron || []).map((j) => [j.id, j.schedule, j.command, !!j.enabled, j.timeout_seconds || 0])),
  );
  const cronOk = $derived(fCron.every((j) => !cronRowErr(j)));
  function addCron() {
    fCron = [...fCron, { id: '', schedule: '30 3 * * *', command: '', enabled: true, timeout_seconds: 0 }];
  }
  async function saveCron() {
    if (await patch(site, { cron: cronBody })) toast(th('ho.c.saved'));
  }
  async function runCron(j) {
    busy = true;
    try {
      const r = await api(`/api/hosting/sites/${enc(site.id)}/cron/${enc(j.id)}/run`, { method: 'POST', body: {} });
      openJob(r, th('ho.job.cron', { n: site.id }));
      setTimeout(loadRuns, 1500);
      setTimeout(loadRuns, 5000);
    } catch (e) {
      toast(e.message, 'error', 9000);
    } finally {
      busy = false;
    }
  }
  let runs = $state([]);
  let runsErr = $state('');
  async function loadRuns() {
    if (!sel) return;
    try {
      runs = (await api(`/api/hosting/sites/${enc(sel)}/cron`)).runs || [];
      runsErr = '';
    } catch (e) {
      runsErr = e.message;
    }
  }
  $effect(() => {
    if (!detailOpen || tab !== 'cron' || !sel) return;
    loadRuns();
    const iv = setInterval(loadRuns, 15000);
    return () => clearInterval(iv);
  });
  const cronCmd = (id) => (site?.cron || []).find((j) => j.id === id)?.command || id;
  const runLevel = (r) => (r.status === 'ok' ? 'ok' : r.status === 'skipped' ? '' : 'fehler');

  // runtime / environment
  const envReserved = /^(PATH|HOME|USER|PORT|TMPDIR|PWD|SHELL|HOSTNAME|LD_.*|HOSTING_.*|NODE_OPTIONS|JAVA_TOOL_OPTIONS|PYTHONPATH|NODE_PATH)$/i;
  const envErr = (row) => (!row.k ? '' : !/^[A-Za-z_][A-Za-z0-9_]{0,63}$/.test(row.k) ? th('ho.r.env.bad') : envReserved.test(row.k) ? th('ho.r.env.reserved') : '');
  const envObj = $derived(Object.fromEntries(fEnv.filter((r) => r.k).map((r) => [r.k, r.v])));
  const rtDef = $derived(runtimes.find((r) => r.id === site?.runtime));
  const rtDirty = $derived(
    site && (fVersion !== site.version || fEntry !== (site.entry || '') || JSON.stringify(Object.entries(envObj).sort()) !== JSON.stringify(Object.entries(site.env || {}).sort())),
  );
  const rtOk = $derived(fEnv.every((r) => !envErr(r)));
  async function saveRuntime() {
    const ok = await confirm({ title: th('ho.r.apply.q', { n: site.name }), detail: th('ho.r.apply.d'), confirmLabel: th('ho.r.apply') });
    if (!ok) return;
    await patch(site, { version: fVersion, entry: fEntry, env: envObj });
  }

  // resources
  const numOk = (v, lo, hi) => /^\d+(\.\d+)?$/.test(String(v)) && +v >= lo && +v <= hi;
  const limOk = $derived(numOk(fRam, 32, 65536) && numOk(fCpus, 0.1, 16) && numOk(fDisk, 16, 100000000));
  const limDirty = $derived(site && (+fRam !== site.limits.ram_mb || +fCpus !== site.limits.cpus || +fDisk !== site.limits.disk_mb));
  async function saveLimits() {
    const ok = await confirm({ title: th('ho.r.apply.q', { n: site.name }), detail: th('ho.r.apply.d'), confirmLabel: th('ho.r.apply') });
    if (!ok) return;
    await patch(site, { limits: { ram_mb: +fRam, cpus: +fCpus, disk_mb: +fDisk } });
  }

  // update window
  const winVal = $derived(fOwnWindow ? fFrom + '-' + fTo : '');
  const winDirty = $derived(site && winVal !== (site.update_window || ''));
  const winOk = $derived(
    !fOwnWindow ||
      (/^\d\d:\d\d$/.test(fFrom) && /^\d\d:\d\d$/.test(fTo) && ((m) => m >= 30 && m < 1440)((((+fTo.slice(0, 2) * 60 + +fTo.slice(3)) - (+fFrom.slice(0, 2) * 60 + +fFrom.slice(3))) + 1440) % 1440)),
  );
  async function saveWindow() {
    await patch(site, { update_window: winVal });
  }

  // live numbers and logs
  let stats = $state(null);
  let statsErr = $state('');
  async function loadStats() {
    if (!site) return;
    try {
      stats = await api(`/api/hosting/sites/${encodeURIComponent(site.id)}/stats`);
      statsErr = '';
    } catch (e) {
      stats = null;
      statsErr = e.message;
    }
  }
  $effect(() => {
    if (!detailOpen || tab !== 'resources' || !sel) return;
    loadStats();
    const iv = setInterval(loadStats, 5000);
    return () => clearInterval(iv);
  });
  let logLines = $state([]);
  let logTail = $state(200);
  let logFollow = $state(false);
  let logErr = $state('');
  let pre = $state();
  async function loadLogs() {
    if (!sel) return;
    try {
      const r = await api(`/api/hosting/sites/${encodeURIComponent(sel)}/logs?tail=${logTail}`);
      logLines = r.lines;
      logErr = '';
      queueMicrotask(() => pre && (pre.scrollTop = pre.scrollHeight));
    } catch (e) {
      logErr = e.message;
    }
  }
  $effect(() => {
    if (!detailOpen || tab !== 'logs' || !sel) return;
    loadLogs();
    if (!logFollow) return;
    const iv = setInterval(loadLogs, 5000);
    return () => clearInterval(iv);
  });

  // ---------- wizard ----------
  const SIZES = { small: [128, 0.25], medium: [256, 0.5], large: [512, 1], xl: [1024, 2] };
  const blank = () => ({ step: 1, name: '', id: '', idTouched: false, runtime: 'static', version: '', domain: '', public: false, template: 'welcome', size: 'medium', tenant: '' });
  let wizOpen = $state(false);
  let w = $state(blank());
  let tenantList = $state([]);
  const slug = (s) => s.toLowerCase().normalize('NFD').replace(/[\u0300-\u036f]/g, '').replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').replace(/^[^a-z]+/, '').slice(0, 32).replace(/-+$/, '');
  $effect(() => {
    if (!w.idTouched) w.id = slug(w.name);
  });
  const idRe = /^[a-z][a-z0-9-]{1,31}$/;
  const idErr = $derived(!w.id ? '' : !idRe.test(w.id) || w.id.endsWith('-') || w.id.includes('--') ? th('ho.w.id.bad') : sites.some((x) => x.id === w.id) ? th('ho.w.id.taken') : '');
  const wDomErr = $derived(w.domain && !domRe.test(w.domain.trim().toLowerCase()) ? th('ho.d.invalid') : '');
  const stepOk = $derived(w.step === 1 ? !!w.name.trim() && !!w.id && !idErr : w.step === 3 ? !wDomErr : true);
  const wRt = $derived(runtimes.find((r) => r.id === w.runtime));
  async function openWizard() {
    w = blank();
    wizOpen = true;
    if (d?.all && app.meta?.capabilities?.tenants) {
      try {
        tenantList = (await api('/api/tenants')).tenants || [];
      } catch {
        tenantList = [];
      }
    }
  }
  function pickRuntime(id) {
    w.runtime = id;
    w.version = runtimes.find((r) => r.id === id)?.default || '';
  }
  async function createSite() {
    const [ram, cpus] = SIZES[w.size];
    const body = { id: w.id, name: w.name.trim(), runtime: w.runtime, version: w.version || wRt?.default, template: w.template, public: w.public,
      domains: w.domain.trim() ? [w.domain.trim().toLowerCase()] : [], limits: { ram_mb: ram, cpus } };
    if (w.tenant) body.tenant = w.tenant;
    busy = true;
    try {
      const r = await api('/api/hosting/sites', { method: 'POST', body });
      toast(th('ho.w.created', { n: body.name }));
      openJob(r, th('ho.job.create', { n: body.id }));
      wizOpen = false;
      refreshSoon();
      res.reload();
    } catch (e) {
      toast(e.message, 'error', 10000);
    } finally {
      busy = false;
    }
  }

  // ---------- databases ----------
  // One shared server per engine; every database has its own user. The password is shown once, on request.
  let dbSt = $state(null);
  let dbErr = $state('');
  let dbName = $state('');
  let dbEngine = $state('mariadb');
  let cred = $state({ open: false, c: null });
  const dbNameRe = /^[a-z][a-z0-9_]{0,30}$/;
  const dbFull = $derived(site ? site.id.replaceAll('-', '_') + '_' + dbName : '');
  const dbNameErr = $derived(
    !dbName ? '' : !dbNameRe.test(dbName) ? th('ho.db.bad') : dbFull.length > 63 ? th('ho.db.long') : (site?.databases || []).some((x) => x.name === dbName) ? th('ho.db.dup') : '',
  );
  const engineOf = (id) => (d?.databases?.engines || []).find((e) => e.id === id);
  const engLed = (st) => (st === 'running' ? 'ok' : st === 'starting' ? 'blau' : st === 'unhealthy' ? 'warn' : 'aus');
  async function loadDb() {
    if (!sel) return;
    try {
      dbSt = await api(`/api/hosting/sites/${enc(sel)}/databases`);
      dbErr = '';
    } catch (e) {
      dbErr = e.message;
    }
  }
  $effect(() => {
    if (!detailOpen || tab !== 'databases' || !sel) return;
    loadDb();
    const iv = setInterval(loadDb, 10000);
    return () => clearInterval(iv);
  });
  // an action on a database: start the job, then look again a few times (and reload the list)
  async function dbCall(url, opts, title) {
    busy = true;
    try {
      const r = await api(url, opts);
      openJob(r, title);
      for (const ms of [1500, 4000, 9000, 20000]) setTimeout(() => { loadDb(); res.reload(); }, ms);
      return true;
    } catch (e) {
      toast(e.message, 'error', 10000);
      return false;
    } finally {
      busy = false;
    }
  }
  async function createDb() {
    if (!dbName || dbNameErr) return;
    if (await dbCall(`/api/hosting/sites/${enc(site.id)}/databases`, { method: 'POST', body: { name: dbName, engine: dbEngine } }, th('ho.job.dbcreate', { n: dbFull }))) dbName = '';
  }
  async function resetDbPw(x) {
    const ok = await confirm({ title: th('ho.db.reset.q', { n: x.full }), detail: th('ho.db.reset.d'), confirmLabel: th('ho.db.reset'), danger: true });
    if (ok) await dbCall(`/api/hosting/sites/${enc(site.id)}/databases/${enc(x.name)}/password`, { method: 'POST', body: {} }, th('ho.job.dbpw', { n: x.full }));
  }
  async function dumpDb(x) {
    await dbCall(`/api/hosting/sites/${enc(site.id)}/databases/${enc(x.name)}/dump`, { method: 'POST', body: {} }, th('ho.job.dbdump', { n: x.full }));
  }
  async function deleteDb(x) {
    const ok = await confirm({ title: th('ho.db.del.q', { n: x.full }), detail: th('ho.db.del.d'), confirmLabel: th('ho.db.del'), danger: true, typeName: x.full, option: th('ho.db.del.dump') });
    if (!ok) return;
    const dump = !!confirmState.optionValue;
    await dbCall(`/api/hosting/sites/${enc(site.id)}/databases/${enc(x.name)}?confirm=${enc(x.full)}${dump ? '&dump=1' : ''}`, { method: 'DELETE' }, th('ho.job.dbdel', { n: x.full }));
  }
  async function revealDb(x) {
    try {
      cred = { open: true, c: await api(`/api/hosting/sites/${enc(site.id)}/databases/${enc(x.name)}/reveal`, { method: 'POST', body: {} }) };
      loadDb();
    } catch (e) {
      toast(e.message, 'error', 9000);
      loadDb();
    }
  }
  function closeCred() {
    cred = { open: false, c: null }; // the password is gone with the dialog
  }
  const sizeText = (n) => (n < 0 ? '–' : bytes(n));

  // ---------- file access (SFTP) ----------
  let sf = $state(null);
  let sfErr = $state('');
  let sfLog = $state([]);
  let acc = $state({ label: '', keys: '', password: '' });
  let accEdit = $state(null); // { label, keys, password, clear }
  const labelRe = /^[a-z][a-z0-9-]{0,23}$/;
  const accErr = $derived(
    !acc.label ? '' : !labelRe.test(acc.label) || acc.label.endsWith('-') ? th('ho.ac.bad') : (site?.sftp || []).some((x) => x.label === acc.label) ? th('ho.ac.dup') : (site.id + '.' + acc.label).length > 48 ? th('ho.ac.long') : '',
  );
  const keyLines = (t) => t.split('\n').map((l) => l.trim()).filter(Boolean);
  const keyLook = (l) => /^ssh-(ed25519|rsa) [A-Za-z0-9+/=]{20,}( .*)?$/.test(l);
  const keysErr = (t) => (keyLines(t).some((l) => !keyLook(l)) ? th('ho.ac.keys.bad') : '');
  async function loadSf() {
    if (!sel) return;
    try {
      sf = await api(`/api/hosting/sites/${enc(sel)}/sftp`);
      sfErr = '';
      sfLog = (await api(`/api/hosting/sites/${enc(sel)}/sftp/log`)).entries || [];
    } catch (e) {
      sfErr = e.message;
    }
  }
  $effect(() => {
    if (!detailOpen || tab !== 'access' || !sel) return;
    loadSf();
    const iv = setInterval(loadSf, 15000);
    return () => clearInterval(iv);
  });
  async function sfCall(url, opts, title) {
    busy = true;
    try {
      const r = await api(url, opts);
      openJob(r, title);
      for (const ms of [1500, 5000, 12000, 30000]) setTimeout(() => { loadSf(); res.reload(); }, ms);
      return true;
    } catch (e) {
      toast(e.message, 'error', 10000);
      return false;
    } finally {
      busy = false;
    }
  }
  async function createAccount() {
    const body = { account: acc.label, keys: keyLines(acc.keys) };
    if (acc.password) body.password = acc.password;
    if (await sfCall(`/api/hosting/sites/${enc(site.id)}/sftp/accounts`, { method: 'POST', body }, th('ho.job.ac', { n: site.id + '.' + acc.label }))) acc = { label: '', keys: '', password: '' };
  }
  function editAccount(a) {
    accEdit = { label: a.label, keys: (a.keys || []).map((k) => k.key + (k.comment ? ' ' + k.comment : '')).join('\n'), password: '', clear: false };
  }
  async function saveAccount() {
    const e = accEdit;
    const body = { keys: keyLines(e.keys) };
    if (e.password) body.password = e.password;
    if (e.clear) body.clear_password = true;
    if (await sfCall(`/api/hosting/sites/${enc(site.id)}/sftp/accounts/${enc(e.label)}`, { method: 'PUT', body }, th('ho.job.ac', { n: site.id + '.' + e.label }))) accEdit = null;
  }
  async function deleteAccount(a) {
    const ok = await confirm({ title: th('ho.ac.del.q', { n: a.login }), detail: th('ho.ac.del.d'), confirmLabel: th('ho.ac.del'), danger: true });
    if (ok) await sfCall(`/api/hosting/sites/${enc(site.id)}/sftp/accounts/${enc(a.label)}`, { method: 'DELETE' }, th('ho.job.ac', { n: a.login }));
  }
  const sfState = $derived(d?.sftp?.state || 'none');
  const sfHost = typeof location !== 'undefined' ? location.hostname : 'nas';
  const dateOf = (s) => (s ? dateTime(ts(s)) : '–');
</script>

<div class="page">
  <PageHeader title={th('ho.title')} intro={tenantScope ? th('ho.intro.tenant') : th('ho.intro')}>
    <button class="btn primary small" type="button" onclick={openWizard} disabled={!d}><Icon name="plus" size={15} />{th('ho.new')}</button>
  </PageHeader>

  {#if res.loading}
    <Loading rows={5} />
  {:else if res.error}
    {#if res.error.status === 404}
      <ErrorState title={th('ho.unavailable')} detail={th('ho.unavailable.d')} onretry={() => res.reload()} />
    {:else}
      <ErrorState title={errorText(res.error, th('ho.load'))} onretry={() => res.reload()} />
    {/if}
  {:else}
    {#if d.gateway && !d.gateway.ok}
      <p class="hinweis warn"><Icon name="warn" size={16} />{th('ho.nogw', { w: d.gateway.why || '–' })}</p>
    {/if}

    {#if d.databases?.enabled || d.sftp?.enabled}
      <div class="dienste" aria-label={th('ho.srv.title')}>
        {#each d.databases?.enabled ? d.databases.engines : [] as e (e.id)}
          <div class="dienst">
            <span class="led {engLed(e.state)}" aria-hidden="true"></span>
            <span class="mitte"><span class="titel">{th('ho.srv.db', { n: e.name })}</span>
              <span class="small leise">{th('ho.srv.' + e.state)}{#if e.state === 'running' && e.mem_mb} · {th('ho.ram', { a: Math.round(e.mem_mb), b: e.ram_limit_mb })}{:else} · {th('ho.srv.limit', { b: e.ram_limit_mb })}{/if} · {th('ho.srv.dbs', { n: e.databases })}</span></span>
          </div>
        {/each}
        {#if d.sftp?.enabled}
          <div class="dienst">
            <span class="led {engLed(d.sftp.state)}" aria-hidden="true"></span>
            <span class="mitte"><span class="titel">{th('ho.srv.sftp')}</span>
              <span class="small leise">{th('ho.srv.' + d.sftp.state)} · {th('ho.srv.port', { p: d.sftp.port })} · {th('ho.srv.accounts', { n: d.sftp.accounts })}</span></span>
          </div>
        {/if}
      </div>
    {/if}

    {#if sites.length}
      <div class="kacheln" aria-label={th('ho.title')}>
        <div class="kachel">
          <span class="k-label">{th('ho.sum.sites')}</span>
          <span class="k-wert num">{sites.length}</span>
          <span class="k-sub">{th('ho.sum.running', { n: running })}{#if d.use?.limits.sites} · {th('ho.sum.of', { n: d.use.limits.sites })}{/if}</span>
        </div>
        <div class="kachel">
          <span class="k-label">{th('ho.sum.ram')}</span>
          <span class="k-wert num">{reservedRam}<span class="k-einheit"> MB</span></span>
          {#if lim?.ram_mb}<Meter size="sm" value={reservedRam} max={lim.ram_mb} label={th('ho.sum.ram')} />{/if}
          <span class="k-sub">{lim?.ram_mb ? th('ho.sum.of', { n: lim.ram_mb + ' MB' }) : th('ho.sum.unlimited')}</span>
        </div>
        <div class="kachel">
          <span class="k-label">{th('ho.sum.cpu')}</span>
          <span class="k-wert num">{reservedCpu}<span class="k-einheit"> %</span></span>
          {#if lim?.cpu_percent}<Meter size="sm" value={reservedCpu} max={lim.cpu_percent} label={th('ho.sum.cpu')} />{/if}
          <span class="k-sub">{lim?.cpu_percent ? th('ho.sum.of', { n: lim.cpu_percent + ' %' }) : th('ho.sum.unlimited')}</span>
        </div>
        <div class="kachel">
          <span class="k-label">{th('ho.sum.window')}</span>
          <span class="k-wert num">{d.update_window}</span>
          <span class="k-sub">{th('ho.sum.window.v')}</span>
        </div>
      </div>
    {/if}

    {#if !sites.length}
      <EmptyState icon="globe" title={th('ho.empty.title')} detail={th('ho.empty.detail')}>
        <button class="btn primary" type="button" onclick={openWizard}><Icon name="plus" size={15} />{th('ho.new')}</button>
      </EmptyState>
    {:else}
      <section class="abschnitt" aria-labelledby="ho-h">
        <div class="abschnitt-kopf">
          <h2 class="abschnittstitel" id="ho-h">{tenantScope ? th('ho.title') : th('ho.title')}</h2>
          <Segmented bind:value={filter} label={th('ho.filter')} size="sm" options={[['all', th('ho.f.all')], ['running', th('ho.f.running')], ['stopped', th('ho.f.stopped')], ['problem', th('ho.f.problem')]]} />
          <input class="input suche rechts" type="search" placeholder={th('ho.filter')} bind:value={q} aria-label={th('ho.filter')} />
          <button class="btn small ghost" type="button" onclick={() => res.reload()}><Icon name="refresh" size={15} />{th('ho.refresh')}</button>
        </div>
        <div class="gruppe">
          <table class="table seiten">
            <thead>
              <tr>
                <th scope="col">{th('ho.col.site')}</th>
                {#if d.all}<th scope="col">{th('ho.col.tenant')}</th>{/if}
                <th scope="col">{th('ho.col.runtime')}</th>
                <th scope="col">{th('ho.col.res')}</th>
                <th scope="col">{th('ho.col.disk')}</th>
                <th scope="col">{th('ho.col.activity')}</th>
                <th scope="col">{th('ho.col.update')}</th>
                <th scope="col"><span class="sr-only">{th('ho.col.actions')}</span></th>
              </tr>
            </thead>
            <tbody>
              {#each shown as x (x.id)}
                {@const l = led(x)}
                {@const ramMax = x.limits.ram_mb + (x.runtime === 'php' ? 64 : 0)}
                {@const cpuMax = Math.round(x.limits.cpus * 100 + (x.runtime === 'php' ? 25 : 0))}
                <tr>
                  <td data-titel={th('ho.col.site')}>
                    <button class="name" type="button" onclick={() => openDetail(x)} aria-label={th('ho.a.details') + ': ' + x.name}>
                      <span class="status {l}"><span class="led {l}" aria-hidden="true"></span></span>
                      <span class="mitte">
                        <span class="titel">{x.name}<span class="id num">{x.id}</span></span>
                        <span class="small leise">{th('ho.st.' + status(x))}{#if x.domains?.length} · {x.domains[0]}{#if x.domains.length > 1} +{x.domains.length - 1}{/if}{:else} · {th('ho.noDomain')}{/if}</span>
                      </span>
                    </button>
                  </td>
                  {#if d.all}<td data-titel={th('ho.col.tenant')}><span class="etikett">{x.tenant === 'system' ? th('ho.device') : x.tenant}</span></td>{/if}
                  <td data-titel={th('ho.col.runtime')}><span class="etikett blau">{x.runtime} {x.version}</span></td>
                  <td data-titel={th('ho.col.res')}><div class="res">
                    {#if x.usage}
                      <Meter size="sm" value={x.usage.mem_mb} max={ramMax} label={th('ho.s.mem')} />
                      <span class="small leise num">{th('ho.ram', { a: Math.round(x.usage.mem_mb), b: ramMax })}</span>
                      <Meter size="sm" value={x.usage.cpu_percent} max={cpuMax} label={th('ho.s.cpu')} />
                      <span class="small leise num">{th('ho.cpu', { a: Math.round(x.usage.cpu_percent), b: cpuMax })}</span>
                    {:else}
                      <span class="small leise">{th('ho.nores')}</span>
                    {/if}
                  </div></td>
                  <td data-titel={th('ho.col.disk')}><div class="res">
                    <Meter size="sm" value={x.disk_used_mb} max={x.limits.disk_mb} label={th('ho.col.disk')} />
                    <span class="small leise num">{th('ho.disk', { a: x.disk_used_mb, b: x.limits.disk_mb })}</span>
                  </div></td>
                  <td class="small" data-titel={th('ho.col.activity')}>{x.last_activity ? relTime(x.last_activity) : th('ho.never')}</td>
                  <td data-titel={th('ho.col.update')}>
                    <span class="etikett {updLevel(x)}">{updText(x)}</span>
                    {#if x.update?.last_check}<span class="small leise upd">{th('ho.up.checked', { t: relTime(ts(x.update.last_check)) })}</span>{/if}
                  </td>
                  <td class="act r">
                    {#if status(x) === 'running' || status(x) === 'starting' || status(x) === 'unhealthy'}
                      <button class="btn small ghost" type="button" disabled={busy} onclick={() => act(x, 'restart')} title={th('ho.a.restart')} aria-label={th('ho.a.restart') + ': ' + x.name}><Icon name="restart" size={15} /></button>
                      <button class="btn small ghost danger" type="button" disabled={busy} onclick={() => act(x, 'stop')} title={th('ho.a.stop')} aria-label={th('ho.a.stop') + ': ' + x.name}><Icon name="stop" size={15} /></button>
                    {:else if status(x) === 'stopped' || status(x) === 'failed' || status(x) === 'missing'}
                      <button class="btn small" type="button" disabled={busy} onclick={() => act(x, 'start')}><Icon name="play" size={15} />{th('ho.a.start')}</button>
                    {/if}
                    {#if x.url}
                      <a class="btn small ghost" href={x.url} target="_blank" rel="noopener noreferrer" title={th('ho.a.open')} aria-label={th('ho.a.open') + ': ' + x.name}><Icon name="external" size={15} /></a>
                    {/if}
                    <button class="btn small" type="button" onclick={() => openDetail(x)}>{th('ho.a.details')}</button>
                  </td>
                </tr>
              {:else}
                <tr><td colspan={d.all ? 8 : 7} class="leise">{th('ho.nomatch')}</td></tr>
              {/each}
            </tbody>
          </table>
        </div>
      </section>
    {/if}
  {/if}
</div>

<!-- ============ detail drawer ============ -->
<Dialog bind:open={detailOpen} side wide title={site ? site.name : ''}>
  {#if site}
    {@const l = led(site)}
    <div class="kopfzeile">
      <span class="status {l}"><span class="led {l}" aria-hidden="true"></span><span class="wort">{th('ho.st.' + status(site))}</span></span>
      <span class="etikett blau">{rtName(site.runtime)} {site.version}</span>
      <span class="id num leise">{site.id}</span>
      <span class="spacer"></span>
      {#if site.url}<a class="btn small" href={site.url} target="_blank" rel="noopener noreferrer"><Icon name="external" size={14} />{th('ho.a.open')}</a>{/if}
    </div>
    <div class="tabs">
      <Segmented value={tab} label={th('ho.title')} options={tabs} onchange={setTab} />
    </div>

    {#if tab === 'overview'}
      <dl class="daten">
        <dt>{th('ho.o.status')}</dt>
        <dd><span class="status {l}"><span class="led {l}" aria-hidden="true"></span><span class="wort">{th('ho.st.' + status(site))}</span></span>
          {#if site.live?.detail}<span class="small leise"> · {site.live.detail}</span>{/if}</dd>
        {#if site.error}<dt>{th('ho.o.error')}</dt><dd class="fehlertext">{site.error}</dd>{/if}
        <dt>{th('ho.o.address')}</dt>
        <dd>{#if site.domains?.length}{#each site.domains as dom (dom)}<span class="dom"><a href={'https://' + dom} target="_blank" rel="noopener noreferrer">{dom}</a></span>{/each}{:else}<span class="leise">{th('ho.noDomain')}</span>{/if}</dd>
        <dt>{th('ho.o.gateway')}</dt>
        <dd>{#if site.gateway?.ok}{th('ho.o.gw.ok', { n: site.domains.length })}{:else if site.gateway?.error}<span class="fehlertext">{th('ho.o.gw.err', { e: site.gateway.error })}</span>{:else}{th('ho.o.gw.none')}{/if}</dd>
        <dt>{th('ho.o.runtime')}</dt><dd>{rtName(site.runtime)} {site.version}<span class="small leise"> · {th('ho.r.image', { i: Object.values(site.images || {}).join(' + ') })}</span></dd>
        <dt>{th('ho.o.container')}</dt><dd class="num">{(site.live?.containers || []).join(', ') || '–'}</dd>
        {#if d.all}<dt>{th('ho.o.tenant')}</dt><dd>{site.tenant === 'system' ? th('ho.device') : site.tenant}</dd>{/if}
        <dt>{th('ho.o.owner')}</dt><dd class="num">{site.owner}</dd>
        <dt>{th('ho.o.folder')}</dt><dd class="num pfad">{site.folder} <button class="btn small ghost" type="button" onclick={() => copy(site.folder)}><Icon name="copy" size={13} /></button></dd>
        <dt>{th('ho.o.created')}</dt><dd>{dateOf(site.created)}</dd>
      </dl>
      <div class="aktionen">
        {#if ['running', 'starting', 'unhealthy'].includes(status(site))}
          <button class="btn" type="button" disabled={busy} onclick={() => act(site, 'restart')}><Icon name="restart" size={15} />{th('ho.a.restart')}</button>
          <button class="btn danger" type="button" disabled={busy} onclick={() => act(site, 'stop')}><Icon name="stop" size={15} />{th('ho.a.stop')}</button>
        {:else if ['stopped', 'failed', 'missing'].includes(status(site))}
          <button class="btn primary" type="button" disabled={busy} onclick={() => act(site, 'start')}><Icon name="play" size={15} />{th('ho.a.start')}</button>
        {/if}
        <button class="btn" type="button" disabled={busy || ['creating', 'updating', 'deleting'].includes(site.state)} onclick={() => updateNow(site)}><Icon name="refresh" size={15} />{th('ho.a.update')}</button>
      </div>
      <section class="sec danger-zone">
        <h3><span class="led fehler" aria-hidden="true"></span> {th('ho.danger')}</h3>
        <p class="muted small">{th('ho.danger.d')}</p>
        <button class="btn danger" type="button" disabled={busy} onclick={() => remove(site)}>{th('ho.delete')}</button>
      </section>

    {:else if tab === 'domains'}
      <p class="muted small">{th('ho.d.intro')}</p>
      <h3 class="h3">{th('ho.d.list')}</h3>
      {#if fDomains.length}
        <ul class="domliste">
          {#each fDomains as dom (dom)}
            {@const c = certInfo(dom)}
            {@const saved = site.domains.includes(dom)}
            {@const inf = site.domain_info?.find((i) => i.name === dom)}
            <li class="domzeile">
              <div class="domkopf">
                <span class="num dname">{dom}</span>
                <span class="spacer"></span>
                {#if inf?.outside}<span class="etikett warn" title={th('ho.d.outside.t')}>{th('ho.d.outside')}</span>{/if}
                {#if saved}
                  <button class="btn small" type="button" disabled={busy} onclick={() => checkDomain(dom)}><Icon name="search" size={14} />{th('ho.dc.check')}</button>
                  <button class="btn small primary" type="button" disabled={busy || c?.ok} title={c?.ok ? th('ho.dc.covered.t') : ''} onclick={() => checkDomain(dom)}><Icon name="shield" size={14} />{th('ho.dc.get')}</button>
                {/if}
                <button class="btn small ghost danger" type="button" onclick={() => (fDomains = fDomains.filter((x) => x !== dom))}>{th('ho.d.remove')}</button>
              </div>
              {#if saved}
                <div class="domstatus" aria-label={th('ho.dc.status')}>
                  <span class="etikett {dnsSeen[dom] === 'ok' || dnsSeen[dom] === 'cname' ? 'ok' : dnsSeen[dom] === 'mismatch' || dnsSeen[dom] === 'none' ? 'fehler' : ''}">{th('ho.dc.dns.' + (dnsSeen[dom] || 'unchecked'))}</span>
                  {#if c?.ok}<span class="etikett ok">{th('ho.d.tls.ok', { d: c.expires ? dateTime(ts(c.expires)).split(',')[0] : '' })}</span>
                  {:else}<span class="etikett warn">{th('ho.d.tls.no')}</span>{/if}
                  {#if inf?.vhost}<span class="etikett ok">{th('ho.dc.vhost.ok')}</span>{:else}<span class="etikett">{th('ho.dc.vhost.no')}</span>{/if}
                </div>
              {:else}
                <p class="small leise">{th('ho.dc.unsaved')}</p>
              {/if}
            </li>
          {/each}
        </ul>
      {:else}
        <p class="muted">{th('ho.d.none')}</p>
      {/if}
      <div class="field">
        <label for="ho-dom">{th('ho.d.add')}</label>
        <div class="zeile">
          <input id="ho-dom" class="input" bind:value={newDomain} placeholder={th('ho.d.add.ph')} autocomplete="off" autocapitalize="none" spellcheck="false"
            aria-invalid={!!domErr} aria-describedby="ho-dom-e" onkeydown={(e) => e.key === 'Enter' && (e.preventDefault(), addDomain())} />
          <button class="btn" type="button" onclick={addDomain} disabled={!newDomain.trim() || !!domErr}><Icon name="plus" size={15} />{th('ho.d.add')}</button>
        </div>
        <span id="ho-dom-e" class="ferr">{domErr}</span>
        {#if d.domain_suffixes?.length}<span class="fhint">{th('ho.d.suffix', { s: d.domain_suffixes.join(', ') })}</span>{/if}
      </div>
      <Toggle bind:checked={fPublic} label={th('ho.d.public')} hint={th('ho.d.public.h')} />
      <p class="muted small">{th('ho.d.dns')}</p>
      <p class="muted small">{th('ho.dc.wildcard')}</p>
      <p class="small"><a href="/certificates">{th('ho.d.certs')}</a></p>
      <div class="speichern"><button class="btn primary" type="button" disabled={busy || !(domDirty || (newDomain.trim() && !domErr))} onclick={saveDomains}>{th('ho.save')}</button></div>

    {:else if tab === 'runtime'}
      <p class="muted small">{th('ho.r.' + site.runtime)}</p>
      <div class="field">
        <label for="ho-ver">{th('ho.r.version')}</label>
        <select id="ho-ver" class="input" bind:value={fVersion}>
          {#each rtDef?.versions || [site.version] as v (v)}<option value={v}>{v}</option>{/each}
        </select>
        <span class="fhint">{th('ho.r.version.h')}</span>
      </div>
      {#if rtDef?.entry_help}
        <div class="field">
          <label for="ho-entry">{th('ho.r.entry')}</label>
          <input id="ho-entry" class="input" bind:value={fEntry} placeholder={rtDef.entry_help} autocomplete="off" spellcheck="false" />
          <span class="fhint">{th('ho.r.entry.h')}</span>
        </div>
      {/if}
      <h3 class="h3">{th('ho.r.env')}</h3>
      <p class="muted small">{th('ho.r.env.h')}</p>
      <div class="env">
        {#each fEnv as row, i (i)}
          <div class="envrow">
            <input class="input num" bind:value={row.k} placeholder={th('ho.r.env.name')} aria-label={th('ho.r.env.name')} aria-invalid={!!envErr(row)} autocomplete="off" autocapitalize="none" spellcheck="false" />
            <input class="input num" type={showEnv ? 'text' : 'password'} bind:value={row.v} placeholder={th('ho.r.env.value')} aria-label={th('ho.r.env.value')} autocomplete="off" />
            <button class="btn small ghost danger" type="button" onclick={() => (fEnv = fEnv.filter((_, j) => j !== i))} aria-label={th('ho.d.remove')}><Icon name="trash" size={14} /></button>
            {#if envErr(row)}<span class="ferr envfehler">{envErr(row)}</span>{/if}
          </div>
        {/each}
      </div>
      <div class="zeile">
        <button class="btn small" type="button" onclick={() => (fEnv = [...fEnv, { k: '', v: '' }])}><Icon name="plus" size={14} />{th('ho.r.env.add')}</button>
        <label class="small leise"><input type="checkbox" bind:checked={showEnv} /> {th('ho.r.show')}</label>
      </div>
      <div class="speichern"><button class="btn primary" type="button" disabled={busy || !rtDirty || !rtOk} onclick={saveRuntime}>{th('ho.r.apply')}</button></div>

    {:else if tab === 'cron'}
      <p class="muted small">{th('ho.c.intro')}</p>
      {#if !['running'].includes(site.state)}<p class="hinweis warn small">{th('ho.c.notrunning')}</p>{/if}
      {#if fCron.length}
        <ul class="cronliste">
          {#each fCron as j, i (i)}
            {@const err = cronRowErr(j)}
            <li class="cronzeile">
              <div class="zeile">
                <label class="small"><input type="checkbox" bind:checked={j.enabled} /> {th('ho.c.enabled')}</label>
                <input class="input num" bind:value={j.schedule} aria-label={th('ho.c.schedule')} placeholder="*/15 * * * *" autocomplete="off" autocapitalize="none" spellcheck="false" aria-invalid={!schedRe.test(j.schedule.trim())} />
                <select class="input vorgabe" aria-label={th('ho.c.preset')} value="" onchange={(e) => { if (e.currentTarget.value) j.schedule = e.currentTarget.value; e.currentTarget.value = ''; }}>
                  <option value="">{th('ho.c.preset')}</option>
                  {#each PRESETS as [v, k] (v)}<option value={v}>{th(k)}</option>{/each}
                </select>
              </div>
              <div class="zeile">
                <input class="input num" bind:value={j.command} aria-label={th('ho.c.command')} placeholder={th('ho.c.command.ph')} autocomplete="off" autocapitalize="none" spellcheck="false" maxlength="500" />
              </div>
              <div class="zeile">
                <label class="small leise">{th('ho.c.timeout')} <input class="input num kurz" inputmode="numeric" placeholder="300" bind:value={j.timeout_seconds} aria-label={th('ho.c.timeout')} /></label>
                <span class="spacer"></span>
                {#if j.id}
                  <button class="btn small" type="button" disabled={busy || cronDirty || site.state !== 'running'} title={cronDirty ? th('ho.c.savefirst') : ''} onclick={() => runCron(j)}><Icon name="play" size={14} />{th('ho.c.run')}</button>
                {/if}
                <button class="btn small ghost danger" type="button" onclick={() => (fCron = fCron.filter((_, k) => k !== i))} aria-label={th('ho.d.remove')}><Icon name="trash" size={14} /></button>
              </div>
              {#if err}<span class="ferr">{err}</span>{/if}
            </li>
          {/each}
        </ul>
      {:else}
        <p class="muted">{th('ho.c.none')}</p>
      {/if}
      <div class="zeile">
        <button class="btn small" type="button" disabled={fCron.length >= 20} onclick={addCron}><Icon name="plus" size={14} />{th('ho.c.add')}</button>
      </div>
      <p class="muted small">{th('ho.c.hint')}</p>
      <div class="speichern"><button class="btn primary" type="button" disabled={busy || !cronDirty || !cronOk} onclick={saveCron}>{th('ho.save')}</button></div>
      <h3 class="h3">{th('ho.c.history')}</h3>
      {#if runsErr}
        <ErrorState title={runsErr} onretry={loadRuns} />
      {:else if !runs.length}
        <p class="muted">{th('ho.c.history.none')}</p>
      {:else}
        <ul class="laeufe">
          {#each runs as r, i (i)}
            <li>
              <details>
                <summary>
                  <span class="etikett {runLevel(r)}">{th('ho.c.st.' + r.status)}</span>
                  <span class="num small">{dateOf(r.started)}</span>
                  <span class="small leise">{r.trigger === 'manual' ? th('ho.c.manual') : th('ho.c.scheduled')}</span>
                  <span class="small cmd">{cronCmd(r.job)}</span>
                  {#if r.count > 1}<span class="small leise">× {r.count}</span>{/if}
                </summary>
                <p class="small leise">{r.error ? r.error + ' · ' : ''}{th('ho.c.took', { s: r.seconds })}{r.status === 'failed' ? ' · ' + th('ho.c.exit', { c: r.exit_code }) : ''}</p>
                {#if r.output?.length}<!-- svelte-ignore a11y_no_noninteractive_tabindex --><pre class="log kurzlog" tabindex="0" aria-label={th('ho.c.output')}>{r.output.join('\n')}</pre>{:else}<p class="small leise">{th('ho.c.nooutput')}</p>{/if}
              </details>
            </li>
          {/each}
        </ul>
      {/if}

    {:else if tab === 'files'}
      <p class="muted small">{th('ho.fi.intro')}</p>
      <dl class="daten">
        <dt>{th('ho.fi.folder')}</dt>
        <dd class="num pfad">{site.folder} <button class="btn small ghost" type="button" onclick={() => copy(site.folder)}><Icon name="copy" size={13} />{th('ho.copy')}</button></dd>
        {#each ['www', 'data', 'logs'] as sub (sub)}
          <dt class="num">{th('ho.fi.' + sub)}</dt>
          <dd><span class="num pfad">{site.folder}/{sub}</span><br /><span class="small leise">{th('ho.fi.' + sub + '.d')}</span></dd>
        {/each}
        <dt>{th('ho.fi.disk')}</dt>
        <dd>
          <Meter size="sm" value={site.disk_used_mb} max={site.limits.disk_mb} label={th('ho.fi.disk')} />
          <span class="small num">{th('ho.disk', { a: site.disk_used_mb, b: site.limits.disk_mb })}{site.disk_partial ? ' …' : ''}</span>
          {#if site.disk_over}<span class="etikett fehler">{th('ho.s.over')}</span>{/if}
        </dd>
      </dl>
      {#if !tenantScope}<p><a class="btn" href="/files"><Icon name="folderOpen" size={15} />{th('ho.fi.manager')}</a></p>{/if}
      {#if d.sftp?.enabled}
        <p class="muted small">{th('ho.fi.sftp.on')} <button class="btn small ghost" type="button" onclick={() => setTab('access')}>{th('ho.t.access')}</button></p>
      {:else}
        <p class="muted small">{th('ho.fi.sftp')}</p>
      {/if}

    {:else if tab === 'databases'}
      <p class="muted small">{th('ho.db.intro')}</p>
      {#if site.runtime === 'static'}
        <p class="hinweis warn small">{th('ho.db.static')}</p>
      {/if}
      {#if dbErr}
        <ErrorState title={dbErr} onretry={loadDb} />
      {:else if !dbSt}
        <Loading rows={2} />
      {:else}
        {#if dbSt.databases.length}
          <ul class="dblist">
            {#each dbSt.databases as x (x.name)}
              {@const eng = engineOf(x.engine)}
              <li class="dbkarte">
                <div class="zeile">
                  <strong class="num">{x.full}</strong>
                  <span class="etikett blau">{eng?.name || x.engine}</span>
                  {#if x.state !== 'ready'}<span class="etikett">{th('ho.db.st.' + x.state)}</span>{/if}
                  <span class="spacer"></span>
                  <span class="small leise">{th('ho.db.size', { s: sizeText(x.size_bytes) })}</span>
                </div>
                <dl class="daten klein">
                  <dt>{th('ho.db.host')}</dt><dd class="num">{x.host}:{x.port}</dd>
                  <dt>{th('ho.db.user')}</dt><dd class="num">{x.user}</dd>
                  <dt>{th('ho.db.lastdump')}</dt><dd>{x.last_dump ? dateOf(x.last_dump) : th('ho.db.nodump')}</dd>
                  <dt>{th('ho.db.pw')}</dt>
                  <dd>
                    {#if x.revealable}
                      <button class="btn small primary" type="button" onclick={() => revealDb(x)}><Icon name="key" size={14} />{th('ho.db.reveal')}</button>
                    {:else}
                      <span class="leise small">{th('ho.db.pw.hidden')}</span>
                    {/if}
                  </dd>
                </dl>
                <div class="zeile">
                  <button class="btn small" type="button" disabled={busy || x.state !== 'ready'} onclick={() => dumpDb(x)}><Icon name="archive" size={14} />{th('ho.db.dump')}</button>
                  <button class="btn small" type="button" disabled={busy || x.state !== 'ready'} onclick={() => resetDbPw(x)}><Icon name="key" size={14} />{th('ho.db.reset')}</button>
                  <span class="spacer"></span>
                  <button class="btn small ghost danger" type="button" disabled={busy || x.state !== 'ready'} onclick={() => deleteDb(x)}><Icon name="trash" size={14} />{th('ho.db.del')}</button>
                </div>
              </li>
            {/each}
          </ul>
          {#if dbSt.env.length}
            <p class="muted small">{th('ho.db.env')} <span class="num">{dbSt.env.filter((k) => /^DB_[A-Z]+$/.test(k)).join(', ')}</span></p>
          {/if}
        {:else}
          <p class="muted">{th('ho.db.none')}</p>
        {/if}
        {#if site.runtime !== 'static' && dbSt.databases.length < dbSt.max_databases}
          <h3 class="h3">{th('ho.db.new')}</h3>
          <div class="zeile">
            <input class="input num" bind:value={dbName} aria-label={th('ho.db.name')} placeholder={th('ho.db.name.ph')} maxlength="31" autocomplete="off" autocapitalize="none" spellcheck="false" aria-invalid={!!dbNameErr} />
            <select class="input vorgabe" bind:value={dbEngine} aria-label={th('ho.db.engine')}>
              {#each d.databases.engines as e (e.id)}<option value={e.id}>{e.name}</option>{/each}
            </select>
            <button class="btn primary" type="button" disabled={busy || !dbName || !!dbNameErr} onclick={createDb}><Icon name="plus" size={15} />{th('ho.db.create')}</button>
          </div>
          {#if dbNameErr}<span class="ferr">{dbNameErr}</span>{:else if dbName}<span class="small leise">{th('ho.db.will', { n: dbFull })}</span>{/if}
        {/if}
        <h3 class="h3">{th('ho.db.dumps')}</h3>
        <p class="muted small">{th('ho.db.dumps.d', { n: dbSt.dumps_kept })} <span class="num pfad">{dbSt.dump_dir}</span></p>
        {#if dbSt.dumps.length}
          <ul class="laeufe">
            {#each dbSt.dumps as f (f.name)}
              <li class="zeile"><span class="num small">{f.name}</span><span class="spacer"></span><span class="small leise">{bytes(f.size)} · {dateOf(f.time)}</span></li>
            {/each}
          </ul>
        {/if}
        <p class="muted small">{th('ho.db.limits')}</p>
      {/if}

    {:else if tab === 'access'}
      <p class="muted small">{th('ho.ac.intro')}</p>
      {#if sfErr}
        <ErrorState title={sfErr} onretry={loadSf} />
      {:else if !sf}
        <Loading rows={2} />
      {:else}
        <p class="hinweis" role="status"><Icon name="info" size={16} />{th('ho.ac.lan')}</p>
        <p>
          {#if sf.exposure?.state === 'forwarded'}<span class="etikett warn">{th('ho.ac.exp.forwarded', { p: sf.exposure.external })}</span>
          {:else if sf.exposure?.state === 'other_device'}<span class="etikett">{th('ho.ac.exp.other', { t: sf.exposure.target })}</span>
          {:else if sf.exposure?.state === 'not_forwarded'}<span class="etikett ok">{th('ho.ac.exp.not')}</span>
          {:else}<span class="etikett">{th('ho.ac.exp.unknown')}</span>{/if}
        </p>
        <dl class="daten">
          <dt>{th('ho.ac.server')}</dt>
          <dd><span class="status {engLed(sf.state)}"><span class="led {engLed(sf.state)}" aria-hidden="true"></span><span class="wort">{th('ho.srv.' + sf.state)}</span></span> · {th('ho.srv.port', { p: sf.port })}</dd>
          {#if sf.host_key}<dt>{th('ho.ac.hostkey')}</dt><dd class="num pfad">{sf.host_key}</dd>{/if}
          <dt>{th('ho.ac.sees')}</dt><dd class="small">{th('ho.ac.sees.d')}</dd>
          <dt>{th('ho.ac.login')}</dt><dd class="num pfad">sftp -P {sf.port} {th('ho.ac.login.ph')}@{sfHost}</dd>
        </dl>
        <h3 class="h3">{th('ho.ac.accounts')}</h3>
        {#if sf.accounts.length}
          <ul class="dblist">
            {#each sf.accounts as a (a.label)}
              <li class="dbkarte">
                <div class="zeile">
                  <strong class="num">{a.login}</strong>
                  <span class="etikett blau">{th('ho.ac.nkeys', { n: a.keys.length })}</span>
                  {#if a.password}<span class="etikett">{th('ho.ac.haspw')}</span>{/if}
                  <span class="spacer"></span>
                  <button class="btn small" type="button" disabled={busy} onclick={() => (accEdit?.label === a.label ? (accEdit = null) : editAccount(a))}>{th('ho.ac.edit')}</button>
                  <button class="btn small ghost danger" type="button" disabled={busy} onclick={() => deleteAccount(a)} aria-label={th('ho.ac.del') + ': ' + a.login}><Icon name="trash" size={14} /></button>
                </div>
                {#each a.keys as k (k.fingerprint)}
                  <span class="small leise num">{k.type} {k.bits} · {k.fingerprint}{k.comment ? ' · ' + k.comment : ''}</span>
                {/each}
                {#if accEdit?.label === a.label}
                  <div class="field">
                    <label for="ac-edit-keys">{th('ho.ac.keys')}</label>
                    <textarea id="ac-edit-keys" class="input num" rows="4" bind:value={accEdit.keys} spellcheck="false" autocapitalize="none" placeholder="ssh-ed25519 AAAA… name"></textarea>
                    <span class="fhint">{th('ho.ac.keys.h')}</span>
                    {#if keysErr(accEdit.keys)}<span class="ferr">{keysErr(accEdit.keys)}</span>{/if}
                  </div>
                  {#if sf.passwords}
                    <div class="field">
                      <label for="ac-edit-pw">{th('ho.ac.pw')}</label>
                      <input id="ac-edit-pw" class="input" type="password" autocomplete="new-password" bind:value={accEdit.password} minlength="12" />
                      {#if a.password}<label class="small"><input type="checkbox" bind:checked={accEdit.clear} /> {th('ho.ac.pw.clear')}</label>{/if}
                    </div>
                  {/if}
                  <div class="speichern"><button class="btn primary" type="button" disabled={busy || !!keysErr(accEdit.keys) || (!keyLines(accEdit.keys).length && !accEdit.password && !(a.password && !accEdit.clear))} onclick={saveAccount}>{th('ho.save')}</button></div>
                {/if}
              </li>
            {/each}
          </ul>
        {:else}
          <p class="muted">{th('ho.ac.none')}</p>
        {/if}
        {#if sf.accounts.length < sf.max_accounts}
          <h3 class="h3">{th('ho.ac.new')}</h3>
          <div class="field">
            <label for="ac-label">{th('ho.ac.name')}</label>
            <input id="ac-label" class="input num" bind:value={acc.label} placeholder={th('ho.ac.name.ph')} maxlength="24" autocomplete="off" autocapitalize="none" spellcheck="false" aria-invalid={!!accErr} />
            {#if accErr}<span class="ferr">{accErr}</span>{:else if acc.label}<span class="small leise">{th('ho.ac.will', { n: site.id + '.' + acc.label })}</span>{/if}
          </div>
          <div class="field">
            <label for="ac-keys">{th('ho.ac.keys')}</label>
            <textarea id="ac-keys" class="input num" rows="3" bind:value={acc.keys} spellcheck="false" autocapitalize="none" placeholder="ssh-ed25519 AAAA… name"></textarea>
            <span class="fhint">{th('ho.ac.keys.h')}</span>
            {#if keysErr(acc.keys)}<span class="ferr">{keysErr(acc.keys)}</span>{/if}
          </div>
          {#if sf.passwords}
            <div class="field">
              <label for="ac-pw">{th('ho.ac.pw')}</label>
              <input id="ac-pw" class="input" type="password" autocomplete="new-password" bind:value={acc.password} minlength="12" />
              <span class="fhint">{th('ho.ac.pw.h')}</span>
            </div>
          {:else}
            <p class="muted small">{th('ho.ac.nopw')}</p>
          {/if}
          <div class="speichern"><button class="btn primary" type="button" disabled={busy || !acc.label || !!accErr || !!keysErr(acc.keys) || (!keyLines(acc.keys).length && !acc.password)} onclick={createAccount}><Icon name="plus" size={15} />{th('ho.ac.create')}</button></div>
        {/if}
        <h3 class="h3">{th('ho.ac.log')}</h3>
        {#if !sfLog.length}
          <p class="muted">{th('ho.ac.log.none')}</p>
        {:else}
          <ul class="laeufe">
            {#each sfLog as e, i (i)}
              <li class="zeile">
                <span class="etikett {e.result === 'accepted' ? 'ok' : 'fehler'}">{th('ho.ac.r.' + e.result)}</span>
                <span class="num small">{e.account || '–'}</span>
                <span class="small leise num">{e.ip}{e.method ? ' · ' + e.method : ''}</span>
                <span class="spacer"></span>
                <span class="small leise">{e.time ? dateTime(ts(e.time)) : ''}</span>
              </li>
            {/each}
          </ul>
        {/if}
        <p class="muted small">{th('ho.ac.guard')}</p>
      {/if}

    {:else if tab === 'logs'}
      <div class="zeile">
        <label class="small muted">{th('ho.l.lines')}
          <select class="input" bind:value={logTail} onchange={loadLogs}>{#each [100, 200, 500, 1000] as n (n)}<option value={n}>{n}</option>{/each}</select>
        </label>
        <label class="small"><input type="checkbox" bind:checked={logFollow} /> {th('ho.l.follow')}</label>
        <span class="spacer"></span>
        <button class="btn small" type="button" onclick={loadLogs}><Icon name="refresh" size={14} />{th('ho.refresh')}</button>
        <button class="btn small" type="button" onclick={() => copy(logLines.join('\n'))}><Icon name="copy" size={14} />{th('ho.copy')}</button>
      </div>
      {#if logErr}
        <ErrorState title={logErr} onretry={loadLogs} />
      {:else if !logLines.length}
        <p class="muted">{th('ho.l.empty')}</p>
      {:else}
        <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
        <pre class="log" bind:this={pre} tabindex="0" aria-label={th('ho.t.logs')}>{logLines.join('\n')}</pre>
      {/if}

    {:else if tab === 'resources'}
      <h3 class="h3">{th('ho.s.live')}</h3>
      {#if stats}
        <div class="live">
          <div><span class="k-label">{th('ho.s.cpu')}</span><span class="k-wert num">{stats.cpu_percent.toFixed(1)}<span class="k-einheit"> %</span></span>
            <Meter size="sm" value={stats.cpu_percent} max={site.limits.cpus * 100 + (site.runtime === 'php' ? 25 : 0)} label={th('ho.s.cpu')} /></div>
          <div><span class="k-label">{th('ho.s.mem')}</span><span class="k-wert num">{Math.round(stats.mem_mb)}<span class="k-einheit"> MB</span></span>
            <Meter size="sm" value={stats.mem_mb} max={site.limits.ram_mb + (site.runtime === 'php' ? 64 : 0)} label={th('ho.s.mem')} /></div>
          <div><span class="k-label">{th('ho.s.net')}</span><span class="small num">↓ {bytes(stats.net_rx)} ↑ {bytes(stats.net_tx)}</span></div>
          <div><span class="k-label">{th('ho.s.pids')}</span><span class="k-wert num">{stats.pids}</span></div>
        </div>
      {:else}
        <p class="muted small">{statsErr || th('ho.s.notrunning')}</p>
      {/if}
      <h3 class="h3">{th('ho.s.limits')}</h3>
      <p class="muted small">{th('ho.s.limits.h')}</p>
      <div class="raster">
        <div class="field"><label for="ho-ram">{th('ho.s.ram')}</label>
          <input id="ho-ram" class="input num" inputmode="numeric" bind:value={fRam} aria-invalid={!numOk(fRam, 32, 65536)} />
          {#if !numOk(fRam, 32, 65536)}<span class="ferr">{th('ho.s.invalid')} (32–65536)</span>{/if}</div>
        <div class="field"><label for="ho-cpu">{th('ho.s.cpus')}</label>
          <input id="ho-cpu" class="input num" inputmode="decimal" bind:value={fCpus} aria-invalid={!numOk(fCpus, 0.1, 16)} />
          {#if !numOk(fCpus, 0.1, 16)}<span class="ferr">{th('ho.s.invalid')} (0.1–16)</span>{/if}</div>
        <div class="field"><label for="ho-disk">{th('ho.s.disk')}</label>
          <input id="ho-disk" class="input num" inputmode="numeric" bind:value={fDisk} aria-invalid={!numOk(fDisk, 16, 100000000)} />
          <span class="fhint">{th('ho.s.disk.h')}</span></div>
      </div>
      {#if d.use && (d.use.limits.ram_mb || d.use.limits.cpu_percent)}
        <p class="muted small">{th('ho.s.tenant', { ram: d.use.limits.ram_mb ? d.use.limits.ram_mb + ' MB' : '∞', cpu: d.use.limits.cpu_percent ? d.use.limits.cpu_percent + ' %' : '∞' })}</p>
      {/if}
      <div class="speichern"><button class="btn primary" type="button" disabled={busy || !limDirty || !limOk} onclick={saveLimits}>{th('ho.r.apply')}</button></div>

    {:else if tab === 'updates'}
      <p class="muted small">{th('ho.u.intro')}</p>
      <dl class="daten">
        <dt>{th('ho.u.result')}</dt>
        <dd><span class="etikett {updLevel(site)}">{updText(site)}</span></dd>
        <dt>{th('ho.u.last')}</dt><dd>{dateOf(site.update?.last_check)}</dd>
        <dt>{th('ho.u.lastup')}</dt><dd>{dateOf(site.update?.last_update)}</dd>
        {#if site.update?.error}<dt>{th('ho.u.err')}</dt><dd class="fehlertext">{site.update.error}</dd>{/if}
        <dt>{th('ho.u.images')}</dt>
        <dd>{#each Object.entries(site.images || {}) as [svc, ref] (svc)}<div class="num small">{ref}{#if site.update?.images?.[svc]} <span class="leise">{site.update.images[svc].slice(7, 19)}</span>{/if}</div>{/each}</dd>
      </dl>
      <h3 class="h3">{th('ho.u.window')}</h3>
      <Toggle bind:checked={fOwnWindow} label={fOwnWindow ? th('ho.u.window') : th('ho.u.default')} hint={th('ho.u.window.h', { w: d.update_window })} />
      {#if fOwnWindow}
        <div class="zeile">
          <label class="small">{th('ho.u.from')} <input class="input num" type="time" bind:value={fFrom} /></label>
          <label class="small">{th('ho.u.to')} <input class="input num" type="time" bind:value={fTo} /></label>
        </div>
        {#if !winOk}<span class="ferr">{th('ho.u.window.h', { w: d.update_window })}</span>{/if}
      {/if}
      <div class="speichern">
        <button class="btn" type="button" disabled={busy || !winDirty || !winOk} onclick={saveWindow}>{th('ho.save')}</button>
        <button class="btn primary" type="button" disabled={busy || ['creating', 'updating', 'deleting'].includes(site.state)} onclick={() => updateNow(site)}><Icon name="refresh" size={15} />{th('ho.u.now')}</button>
      </div>
      <section class="sec">
        <h3>{th('ho.u.rolling')}</h3>
        <p class="muted small">{th('ho.u.rolling.d')}</p>
      </section>
    {/if}
  {:else}
    <p class="muted">–</p>
  {/if}
</Dialog>

<!-- ============ domain assistant ============ -->
<Dialog bind:open={dc.open} wide title={th('ho.dc.title', { d: dc.domain })}>
  {#if dc.loading}
    <Loading label={th('ho.dc.checking')} />
  {:else if dc.err}
    <ErrorState title={dc.err} onretry={() => checkDomain(dc.domain)} />
  {:else if dc.rep}
    {@const rep = dc.rep}
    <p class="muted small">{th('ho.dc.intro')}</p>
    <p class="hinweis {rep.covered ? '' : rep.ready ? '' : 'warn'}" role="status">
      <span class="led {rep.covered ? 'ok' : rep.ready ? 'ok' : 'warn'}" aria-hidden="true"></span>
      {#if rep.covered}{th('ho.dc.s.covered', { d: rep.expires ? dateTime(ts(rep.expires)).split(',')[0] : '' })}
      {:else if rep.ready}{th('ho.dc.s.ready')}
      {:else}{th('ho.dc.s.blocked')}{/if}
    </p>
    <ul class="befunde">
      {#each rep.findings as f, i (i)}
        <li><span class="led {fLed(f.level)}" aria-hidden="true"></span><span class="sr-only">{th('ho.dc.lv.' + f.level)}: </span><span>{fText(f)}</span></li>
      {/each}
    </ul>
    {#if rep.need_email}
      <div class="field">
        <label for="dc-mail">{th('ho.dc.email')}</label>
        <input id="dc-mail" class="input" type="email" bind:value={dc.email} autocomplete="email" aria-invalid={dc.email !== '' && !emailOk(dc.email.trim())} />
        <span class="fhint">{th('ho.dc.email.h')}</span>
      </div>
    {/if}
    <p class="muted small">{th('ho.dc.plan')}</p>
    <p class="muted small">{th('ho.dc.limits')}</p>
  {/if}
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (dc.open = false)}>{th('ho.close')}</button>
    <button class="btn" type="button" onclick={() => checkDomain(dc.domain)} disabled={dc.loading || dc.busy}><Icon name="refresh" size={14} />{th('ho.dc.again')}</button>
    {#if dc.rep && !dc.rep.covered}
      <button class="btn" type="button" disabled={!dc.rep.ready || needEmailValue || dc.busy} onclick={() => requestCert(true)}>{th('ho.dc.test')}</button>
      <button class="btn primary" type="button" disabled={!dc.rep.ready || needEmailValue || dc.busy} onclick={() => requestCert(false)}>{th('ho.dc.get')}</button>
    {:else if dc.rep && dc.rep.covered && !dc.rep.vhost}
      <button class="btn primary" type="button" disabled={dc.busy} onclick={() => requestCert(false)}>{th('ho.dc.publish')}</button>
    {/if}
  {/snippet}
</Dialog>

<!-- ============ wizard ============ -->
<Dialog bind:open={cred.open} title={th('ho.cred.title')} onclose={closeCred}>
  {#if cred.c}
    <p class="hinweis warn" role="alert"><Icon name="warn" size={16} />{th('ho.cred.once')}</p>
    <dl class="daten">
      <dt>{th('ho.db.host')}</dt><dd class="num">{cred.c.host}</dd>
      <dt>{th('ho.cred.port')}</dt><dd class="num">{cred.c.port}</dd>
      <dt>{th('ho.cred.db')}</dt><dd class="num">{cred.c.database}</dd>
      <dt>{th('ho.db.user')}</dt><dd class="num">{cred.c.user}</dd>
      <dt>{th('ho.db.pw')}</dt>
      <dd class="num pfad">{cred.c.password} <button class="btn small ghost" type="button" onclick={() => copy(cred.c.password)}><Icon name="copy" size={13} />{th('ho.copy')}</button></dd>
    </dl>
    <p class="muted small">{th('ho.cred.env')}</p>
  {/if}
  {#snippet footer()}
    <button class="btn primary" type="button" onclick={() => { cred.open = false; closeCred(); }}>{th('ho.close')}</button>
  {/snippet}
</Dialog>

<Dialog bind:open={wizOpen} side title={th('ho.w.title')}>
  <p class="muted small">{th('ho.w.step', { n: w.step, m: 3 })}: <b>{th('ho.w.s' + w.step)}</b></p>
  {#if w.step === 1}
    <div class="field">
      <label for="w-name">{th('ho.w.name')}</label>
      <input id="w-name" class="input" bind:value={w.name} autocomplete="off" />
      <span class="fhint">{th('ho.w.name.h')}</span>
    </div>
    <div class="field">
      <label for="w-id">{th('ho.w.id')}</label>
      <input id="w-id" class="input num" bind:value={w.id} oninput={() => (w.idTouched = true)} autocomplete="off" autocapitalize="none" spellcheck="false" aria-invalid={!!idErr} aria-describedby="w-id-e" />
      <span class="fhint">{th('ho.w.id.h', { id: w.id || 'blog' })}</span>
      <span id="w-id-e" class="ferr">{idErr}</span>
    </div>
    {#if d?.all && tenantList.length}
      <div class="field">
        <label for="w-tenant">{th('ho.w.tenant')}</label>
        <select id="w-tenant" class="input" bind:value={w.tenant}>
          <option value="">{th('ho.w.tenant.sys')}</option>
          {#each tenantList as tn (tn.id)}<option value={tn.id}>{tn.name} ({tn.id})</option>{/each}
        </select>
      </div>
    {/if}
  {:else if w.step === 2}
    <div class="rtliste" role="radiogroup" aria-label={th('ho.w.rt')}>
      {#each runtimes as r (r.id)}
        <button type="button" role="radio" aria-checked={w.runtime === r.id} class="rt" class:aktiv={w.runtime === r.id} onclick={() => pickRuntime(r.id)}>
          <span class="rt-t">{th('ho.w.rt.' + r.id)}</span>
          <span class="rt-d small">{th('ho.w.rt.' + r.id + '.d')}</span>
        </button>
      {/each}
    </div>
    <div class="field">
      <label for="w-ver">{th('ho.w.version')}</label>
      <select id="w-ver" class="input" value={w.version || wRt?.default} onchange={(e) => (w.version = e.currentTarget.value)}>
        {#each wRt?.versions || [] as v (v)}<option value={v}>{v}{v === wRt?.default ? ' *' : ''}</option>{/each}
      </select>
      {#if wRt?.images}<span class="fhint num">{wRt.images[w.version || wRt.default]}</span>{/if}
    </div>
    <div class="field">
      <label for="w-tpl">{th('ho.w.template')}</label>
      <select id="w-tpl" class="input" bind:value={w.template}>
        <option value="welcome">{th('ho.w.tpl.welcome')}</option>
        <option value="empty">{th('ho.w.tpl.empty')}</option>
      </select>
    </div>
  {:else}
    <div class="field">
      <label for="w-dom">{th('ho.w.domain')}</label>
      <input id="w-dom" class="input" bind:value={w.domain} placeholder="www.example.org" autocomplete="off" autocapitalize="none" spellcheck="false" aria-invalid={!!wDomErr} aria-describedby="w-dom-e" />
      <span class="fhint">{th('ho.w.domain.h')}</span>
      <span id="w-dom-e" class="ferr">{wDomErr}</span>
      {#if d?.domain_suffixes?.length}<span class="fhint">{th('ho.d.suffix', { s: d.domain_suffixes.join(', ') })}</span>{/if}
    </div>
    <Toggle bind:checked={w.public} label={th('ho.w.public')} hint={th('ho.w.public.h')} />
    <div class="field">
      <label for="w-size">{th('ho.w.size')}</label>
      <select id="w-size" class="input" bind:value={w.size}>
        {#each Object.keys(SIZES) as s (s)}<option value={s}>{th('ho.w.size.' + s)}</option>{/each}
      </select>
    </div>
    <p class="muted small">{th('ho.u.window.h', { w: d?.update_window || '' })}</p>
  {/if}
  {#snippet footer()}
    {#if w.step > 1}<button class="btn" type="button" onclick={() => (w.step -= 1)}>{th('ho.w.back')}</button>{/if}
    <span class="spacer"></span>
    <button class="btn" type="button" onclick={() => (wizOpen = false)}>{th('ho.cancel')}</button>
    {#if w.step < 3}
      <button class="btn primary" type="button" disabled={!stepOk} onclick={() => { if (w.step === 1 && !w.version) pickRuntime(w.runtime); w.step += 1; }}>{th('ho.w.next')}</button>
    {:else}
      <button class="btn primary" type="button" disabled={!stepOk || busy} onclick={createSite}>{th('ho.w.create')}</button>
    {/if}
  {/snippet}
</Dialog>

<style>
  .suche {
    width: 220px;
    min-height: 36px;
  }
  .hinweis {
    display: flex;
    gap: 8px;
    align-items: center;
    padding: 10px var(--a-4);
    border-radius: var(--r-gruppe);
    background: var(--flaeche-2);
    border: 1px solid var(--linie);
    margin: 0;
  }
  .hinweis.warn {
    border-color: color-mix(in srgb, var(--leuchte-bernstein) 55%, var(--linie));
  }
  .kacheln {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(190px, 1fr));
    gap: var(--a-3);
  }
  .kachel {
    display: grid;
    gap: 4px;
    align-content: start;
    padding: var(--a-3) var(--a-4);
    border: 1px solid var(--linie);
    border-radius: var(--r-gruppe);
    background: var(--flaeche-2);
  }
  .k-label {
    font-size: var(--t-sm);
    color: var(--text-2);
  }
  .k-wert {
    font-size: 1.5rem;
    font-weight: 620;
    line-height: 1.15;
  }
  .k-einheit {
    font-size: 0.55em;
    font-weight: 420;
    color: var(--text-2);
  }
  .k-sub {
    font-size: var(--t-sm);
    color: var(--text-3);
  }
  .seiten td {
    vertical-align: middle;
  }
  .name {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    gap: var(--a-3);
    align-items: center;
    background: none;
    border: 0;
    padding: 0;
    text-align: left;
    font: inherit;
    color: inherit;
    cursor: pointer;
  }
  .mitte {
    display: grid;
    gap: 2px;
    min-width: 0;
  }
  .titel {
    display: flex;
    gap: 8px;
    align-items: baseline;
    font-weight: 600;
    flex-wrap: wrap;
  }
  .id {
    font-weight: 420;
    color: var(--text-3);
    font-size: var(--t-sm);
  }
  .res {
    min-width: 150px;
    display: grid;
    gap: 3px;
  }
  .upd {
    display: block;
  }
  .act {
    white-space: nowrap;
  }
  .dienste {
    display: flex;
    flex-wrap: wrap;
    gap: var(--a-3);
    margin-bottom: var(--a-4);
  }
  .dienst {
    display: flex;
    gap: var(--a-3);
    align-items: center;
    padding: var(--a-3) var(--a-4);
    border: 1px solid var(--linie);
    border-radius: var(--r-gruppe);
    min-width: 220px;
  }
  .dblist {
    list-style: none;
    padding: 0;
    margin: 0 0 var(--a-4);
    display: grid;
    gap: var(--a-3);
  }
  .dbkarte {
    border: 1px solid var(--linie);
    border-radius: var(--r-gruppe);
    padding: var(--a-3) var(--a-4);
    display: grid;
    gap: 6px;
  }
  .daten.klein {
    margin: 0;
    gap: 4px var(--a-4);
  }
  textarea.input {
    width: 100%;
    resize: vertical;
    font-family: inherit;
  }
  .kopfzeile {
    display: flex;
    gap: var(--a-3);
    align-items: center;
    flex-wrap: wrap;
    margin-bottom: var(--a-3);
  }
  .tabs {
    margin-bottom: var(--a-4);
    overflow-x: auto;
  }
  .daten {
    display: grid;
    grid-template-columns: minmax(110px, 160px) minmax(0, 1fr);
    gap: 8px var(--a-4);
    margin: 0 0 var(--a-4);
  }
  .daten dt {
    color: var(--text-2);
  }
  .daten dd {
    margin: 0;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .pfad {
    font-size: var(--t-sm);
  }
  .dom + .dom::before {
    content: ', ';
  }
  .fehlertext {
    color: var(--leuchte-rot);
  }
  .aktionen,
  .zeile,
  .speichern {
    display: flex;
    gap: var(--a-3);
    align-items: center;
    flex-wrap: wrap;
  }
  .aktionen {
    margin-bottom: var(--a-4);
  }
  .speichern {
    margin-top: var(--a-4);
    justify-content: flex-end;
  }
  .zeile .input {
    flex: 1;
    min-width: 160px;
  }
  .h3 {
    margin: var(--a-4) 0 var(--a-2);
    font-size: var(--t-md, 1rem);
  }
  .domliste {
    list-style: none;
    margin: 0 0 var(--a-3);
    padding: 0;
    display: grid;
    gap: 8px;
  }
  .domliste li {
    display: flex;
    gap: var(--a-3);
    align-items: center;
    flex-wrap: wrap;
  }
  .dname {
    font-weight: 600;
  }
  .env {
    display: grid;
    gap: 8px;
    margin-bottom: var(--a-3);
  }
  .envrow {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1.4fr) auto;
    gap: 8px;
    align-items: center;
  }
  .envfehler {
    grid-column: 1 / -1;
  }
  .raster {
    align-items: start;
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(150px, 1fr));
    gap: var(--a-3);
  }
  .live {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(150px, 1fr));
    gap: var(--a-4);
  }
  .live > div {
    display: grid;
    gap: 4px;
    align-content: start;
  }
  .log {
    margin: var(--a-3) 0 0;
    max-height: 52vh;
    overflow: auto;
    padding: var(--a-3);
    border-radius: var(--r-gruppe);
    background: var(--flaeche-3);
    font: 12px/1.45 var(--mono, ui-monospace, monospace);
    white-space: pre-wrap;
    word-break: break-all;
  }
  .domzeile {
    display: grid;
    gap: 6px;
    width: 100%;
    padding-bottom: 8px;
    border-bottom: 1px solid var(--linie);
  }
  .domkopf,
  .domstatus {
    display: flex;
    gap: var(--a-2, 8px);
    align-items: center;
    flex-wrap: wrap;
  }
  .befunde {
    list-style: none;
    margin: 0 0 var(--a-4);
    padding: 0;
    display: grid;
    gap: 8px;
  }
  .befunde li {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    gap: 8px;
    align-items: baseline;
  }
  .cronliste,
  .laeufe {
    list-style: none;
    margin: 0 0 var(--a-3);
    padding: 0;
    display: grid;
    gap: var(--a-3);
  }
  .cronzeile {
    display: grid;
    gap: 8px;
    padding: var(--a-3);
    border: 1px solid var(--linie);
    border-radius: var(--r-gruppe);
    background: var(--flaeche-2);
  }
  .vorgabe {
    flex: 0 1 190px;
    min-width: 130px;
  }
  .kurz {
    width: 90px;
    min-width: 0;
    flex: 0 0 auto;
  }
  .laeufe summary {
    display: flex;
    gap: 8px;
    align-items: baseline;
    flex-wrap: wrap;
    cursor: pointer;
  }
  .cmd {
    font-family: var(--mono, ui-monospace, monospace);
    overflow-wrap: anywhere;
  }
  .kurzlog {
    max-height: 240px;
  }
  .rtliste {
    display: grid;
    gap: 8px;
    margin-bottom: var(--a-4);
  }
  .rt {
    display: grid;
    gap: 2px;
    text-align: left;
    padding: 10px var(--a-4);
    border: 1px solid var(--linie);
    border-radius: var(--r-gruppe);
    background: var(--flaeche-2);
    color: inherit;
    font: inherit;
    cursor: pointer;
  }
  .rt.aktiv {
    border-color: var(--text-2);
    background: var(--flaeche-3);
  }
  .rt-t {
    font-weight: 600;
  }
  .rt-d {
    color: var(--text-2);
  }
  @container (max-width: 760px) {
    .suche {
      width: 100%;
    }
  }
</style>
