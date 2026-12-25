<script>
  // PC backup: Kopia repository server for Windows, Mac and Linux PCs.
  // Administrators only. Devices, server switch, setup scripts, retention.
  import PageHeader from '../components/PageHeader.svelte';
  import Icon from '../components/Icon.svelte';
  import Dialog from '../components/Dialog.svelte';
  import Loading from '../components/Loading.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { api } from '../lib/api.js';
  import { confirm, confirmState } from '../lib/confirm.svelte.js';
  import { toast, errorText } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { tcb } from '../lib/texte-clientbackup.js';
  import { bytes, relTime, dateTime } from '../lib/format.js';

  const daten = resource('/api/client-backup', { interval: 30_000 });
  const d = $derived(daten.data);
  const stale = $derived((d?.devices || []).filter((x) => x.state === 'stale'));

  let busy = $state(false);
  async function run(fn) {
    busy = true;
    try {
      await fn();
      await daten.reload();
    } catch (e) {
      toast(e.message, 'error', 10000);
    } finally {
      busy = false;
    }
  }

  async function copy(text) {
    try {
      await navigator.clipboard.writeText(text);
      toast(tcb('cb.copied'));
    } catch {}
  }

  // ---- repository and server ----
  async function createRepo() {
    const ok = await confirm({ title: tcb('cb.repo.create.q'), detail: tcb('cb.repo.create.d', { d: d.repo_dir }), confirmLabel: tcb('cb.repo.create') });
    if (!ok) return;
    await run(async () => {
      await api('/api/client-backup/init', { method: 'POST', body: {} });
      toast(tcb('cb.repo.created'));
    });
  }
  async function startServer() {
    await run(async () => {
      await api('/api/client-backup/server', { method: 'POST', body: { action: 'start' } });
      toast(tcb('cb.server.started'));
    });
  }
  async function stopServer() {
    const ok = await confirm({ title: tcb('cb.server.stop.q'), detail: tcb('cb.server.stop.d'), confirmLabel: tcb('cb.server.stop') });
    if (!ok) return;
    await run(async () => {
      await api('/api/client-backup/server', { method: 'POST', body: { action: 'stop' } });
      toast(tcb('cb.server.stopped.t'));
    });
  }

  // ---- add device, password shown once ----
  let addOpen = $state(false);
  let form = $state({ name: '', os: '' });
  const nameOk = $derived(/^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$/.test(form.name));
  let secret = $state(null); // { device, password }
  let secretOpen = $state(false);

  async function add() {
    await run(async () => {
      const r = await api('/api/client-backup/devices', { method: 'POST', body: { name: form.name, os: form.os } });
      addOpen = false;
      form = { name: '', os: '' };
      showSecret(r);
    });
  }
  function showSecret(r) {
    secret = r;
    secretOpen = true;
  }
  function closeSecret(next) {
    const dev = secret?.device;
    secretOpen = false;
    secret = null; // the password is gone from the page
    if (next && dev) openSetup(dev);
  }

  // ---- device actions ----
  async function newPassword(dev) {
    await run(async () => showSecret(await api(`/api/client-backup/devices/${encodeURIComponent(dev.name)}/password`, { method: 'POST', body: {} })));
  }
  async function lock(dev) {
    const ok = await confirm({ title: tcb('cb.lock.q', { n: dev.name }), detail: tcb('cb.lock.d'), confirmLabel: tcb('cb.lock'), danger: true });
    if (!ok) return;
    await run(async () => {
      await api(`/api/client-backup/devices/${encodeURIComponent(dev.name)}/lock`, { method: 'POST', body: {} });
      toast(tcb('cb.locked.t', { n: dev.name }));
    });
  }
  async function remove(dev) {
    const ok = await confirm({ title: tcb('cb.delete.q', { n: dev.name }), detail: tcb('cb.delete.d'), confirmLabel: tcb('cb.delete'), danger: true, typeName: dev.name, option: tcb('cb.delete.snaps') });
    if (!ok) return;
    const withSnaps = confirmState.optionValue;
    await run(async () => {
      await api(`/api/client-backup/devices/${encodeURIComponent(dev.name)}/delete`, { method: 'POST', body: { confirm: dev.name, delete_snapshots: withSnaps } });
      toast(tcb('cb.deleted', { n: dev.name }));
    });
  }

  // ---- setup script ----
  let setupDev = $state(null);
  let setupOs = $state('windows');
  let setup = $state(null);
  let setupErr = $state('');
  async function openSetup(dev) {
    setupDev = dev;
    setupOs = dev.os || 'windows';
    await loadSetup();
  }
  async function loadSetup() {
    setup = null;
    setupErr = '';
    try {
      setup = await api(`/api/client-backup/devices/${encodeURIComponent(setupDev.name)}/setup?os=${setupOs}`);
    } catch (e) {
      setupErr = e.message;
    }
  }
  function pick(os) {
    setupOs = os;
    loadSetup();
  }
  function download() {
    const url = URL.createObjectURL(new Blob([setup.script], { type: 'text/plain' }));
    const a = document.createElement('a');
    a.href = url;
    a.download = setup.filename;
    a.click();
    URL.revokeObjectURL(url);
  }

  // ---- retention ----
  let keep = $state(null);
  $effect(() => {
    if (d?.retention && keep === null) keep = { ...d.retention };
  });
  const keepOk = $derived(keep && Number.isInteger(+keep.daily) && +keep.daily >= 1 && +keep.daily <= 3650 && Number.isInteger(+keep.weekly) && +keep.weekly >= 0 && +keep.weekly <= 520 && Number.isInteger(+keep.monthly) && +keep.monthly >= 0 && +keep.monthly <= 240);
  const saveKeep = () =>
    run(async () => {
      await api('/api/client-backup/retention', { method: 'PUT', body: { daily: +keep.daily, weekly: +keep.weekly, monthly: +keep.monthly } });
      toast(tcb('cb.keep.saved'));
    });

  const led = (s) => (s === 'ok' ? 'ok' : s === 'stale' ? 'warn' : 'aus');
  const stateTitle = (x) => (x.state !== 'stale' ? '' : x.last_snapshot ? tcb('cb.state.stale.d', { n: x.age_days, s: d.stale_days }) : tcb('cb.state.stale.never', { s: d.stale_days }));
</script>

<div class="page pcs">
  <PageHeader title={tcb('cb.title')} intro={tcb('cb.intro')}>
    <button class="btn small" type="button" onclick={() => daten.reload()}><Icon name="refresh" size={15} />{t('common.refresh')}</button>
  </PageHeader>

  {#if daten.loading}
    <Loading rows={4} />
  {:else if daten.error}
    <ErrorState title={errorText(daten.error, tcb('cb.error'))} onretry={() => daten.reload()} />
  {:else if !d.enabled}
    <div class="hinweis blau"><span class="led aus" aria-hidden="true"></span><div class="text"><strong>{tcb('cb.off')}</strong><div class="small">{tcb('cb.off.d')}</div></div><span></span></div>
  {:else}
    {#if d.error}<div class="hinweis warn"><span class="led warn" aria-hidden="true"></span><div class="text">{d.error}</div><span></span></div>{/if}
    {#if !d.kopia_found}<div class="hinweis warn"><span class="led warn" aria-hidden="true"></span><div class="text">{tcb('cb.nokopia', { p: '/usr/bin/kopia' })}</div><span></span></div>{/if}
    {#if stale.length}
      <div class="hinweis warn" role="status"><span class="led warn" aria-hidden="true"></span><div class="text">{tcb('cb.stale.banner', { n: stale.length, names: stale.map((x) => x.name).join(', ') })}</div><span></span></div>
    {/if}

    {#if !d.repo_ready}
      <section class="abschnitt" aria-labelledby="cb-r">
        <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="cb-r">{tcb('cb.repo')}</h2></div>
        <div class="panel">
          <p>{tcb('cb.repo.none', { d: d.repo_dir })}</p>
          <button class="btn primary" type="button" disabled={busy || !d.kopia_found} onclick={createRepo}>{tcb('cb.repo.create')}</button>
        </div>
      </section>
    {:else}
      <section class="abschnitt" aria-labelledby="cb-s">
        <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="cb-s">{tcb('cb.server')}</h2><span class="neben mono">{tcb('cb.repo.ready', { d: d.repo_dir })}</span></div>
        <div class="panel">
          <p class="small leise">{tcb('cb.server.intro')}</p>
          <div class="serverzeile">
            <span class="led {d.server.running ? 'ok' : 'aus'}" aria-hidden="true"></span>
            <strong>{d.server.running ? tcb('cb.server.running') : tcb('cb.server.stopped')}</strong>
            {#if d.server.running}
              <button class="btn small" type="button" disabled={busy} onclick={stopServer}><Icon name="stop" size={15} />{tcb('cb.server.stop')}</button>
            {:else}
              <button class="btn small primary" type="button" disabled={busy} onclick={startServer}><Icon name="play" size={15} />{tcb('cb.server.start')}</button>
            {/if}
          </div>
          <dl class="werte">
            <dt>{tcb('cb.server.url')}</dt>
            <dd class="mono">{d.server.url}<button class="btn small ghost" type="button" aria-label={t('common.copy')} onclick={() => copy(d.server.url)}><Icon name="copy" size={14} /></button></dd>
            <dt>{tcb('cb.server.fp')}</dt>
            <dd class="mono fp">
              {#if d.server.fingerprint}
                {d.server.fingerprint}<button class="btn small ghost" type="button" aria-label={t('common.copy')} onclick={() => copy(d.server.fingerprint)}><Icon name="copy" size={14} /></button>
              {:else}<span class="leise">{tcb('cb.server.nofp')}</span>{/if}
            </dd>
            <dt></dt>
            <dd class="small leise">{tcb('cb.server.listen', { l: d.server.listen, p: d.server.port })}</dd>
          </dl>
        </div>
      </section>

      <section class="abschnitt" aria-labelledby="cb-d">
        <div class="abschnitt-kopf">
          <h2 class="abschnittstitel" id="cb-d">{tcb('cb.devices')}</h2>
          <button class="btn small primary" type="button" disabled={busy} onclick={() => (addOpen = true)}><Icon name="plus" size={15} />{tcb('cb.add')}</button>
        </div>
        {#if !d.devices.length}
          <p class="leise">{tcb('cb.devices.none')}</p>
        {:else}
          <div class="panel tabellenpanel">
            <table class="table">
              <thead>
                <tr><th>{tcb('cb.col.name')}</th><th>{tcb('cb.col.last')}</th><th class="r">{tcb('cb.col.size')}</th><th class="r">{tcb('cb.col.snaps')}</th><th>{tcb('cb.col.state')}</th><th></th></tr>
              </thead>
              <tbody>
                {#each d.devices as x (x.name)}
                  <tr>
                    <td>
                      <strong>{x.name}</strong>
                      {#if x.os}<span class="badge">{tcb('cb.os.' + x.os)}</span>{/if}
                      <div class="small leise mono">{x.user}</div>
                    </td>
                    <td title={x.last_snapshot ? dateTime(x.last_snapshot) : ''}>{x.last_snapshot ? relTime(x.last_snapshot) : tcb('cb.never')}</td>
                    <td class="r num">{x.size ? bytes(x.size) : '–'}</td>
                    <td class="r num">{x.snapshots}</td>
                    <td title={stateTitle(x)}><span class="led {led(x.state)}" aria-hidden="true"></span> {tcb('cb.state.' + x.state)}</td>
                    <td class="aktion">
                      {#if x.locked}
                        <button class="btn small" type="button" disabled={busy} onclick={() => newPassword(x)}>{tcb('cb.unlock')}</button>
                      {:else}
                        <button class="btn small" type="button" disabled={busy} onclick={() => openSetup(x)}>{tcb('cb.setup')}</button>
                        <button class="btn small ghost" type="button" disabled={busy} onclick={() => newPassword(x)}>{tcb('cb.password')}</button>
                        <button class="btn small ghost" type="button" disabled={busy} onclick={() => lock(x)}>{tcb('cb.lock')}</button>
                      {/if}
                      <button class="btn small ghost danger" type="button" disabled={busy} onclick={() => remove(x)}><Icon name="trash" size={14} />{tcb('cb.delete')}</button>
                    </td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        {/if}
        <p class="small leise">{tcb('cb.stale.note', { n: d.stale_days })}</p>
      </section>

      <section class="abschnitt" aria-labelledby="cb-k">
        <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="cb-k">{tcb('cb.retention')}</h2></div>
        {#if keep}
          <form class="panel aufbewahrung" onsubmit={(e) => (e.preventDefault(), keepOk && saveKeep())}>
            <p class="small leise">{tcb('cb.retention.d')}</p>
            <div class="felder">
              <div class="field"><label for="cb-kd">{tcb('cb.keep.daily')}</label><input id="cb-kd" class="input kurz" type="number" min="1" max="3650" bind:value={keep.daily} /></div>
              <div class="field"><label for="cb-kw">{tcb('cb.keep.weekly')}</label><input id="cb-kw" class="input kurz" type="number" min="0" max="520" bind:value={keep.weekly} /></div>
              <div class="field"><label for="cb-km">{tcb('cb.keep.monthly')}</label><input id="cb-km" class="input kurz" type="number" min="0" max="240" bind:value={keep.monthly} /></div>
            </div>
            <div><button class="btn small" type="submit" disabled={busy || !keepOk}>{tcb('cb.keep.save')}</button></div>
          </form>
        {/if}
      </section>
    {/if}
  {/if}
</div>

<Dialog bind:open={addOpen} side title={tcb('cb.add')}>
  <form class="form" onsubmit={(e) => (e.preventDefault(), nameOk && add())} novalidate>
    <p class="leise small">{tcb('cb.add.d')}</p>
    <div class="field">
      <label for="cb-name">{tcb('cb.name')}</label>
      <input id="cb-name" class="input" maxlength="32" bind:value={form.name} autocomplete="off" autocapitalize="none" spellcheck="false" aria-invalid={!!form.name && !nameOk} />
      <span class="fhint">{tcb('cb.name.h')}</span>
    </div>
    <div class="field">
      <label for="cb-os">{tcb('cb.os')}</label>
      <select id="cb-os" class="input" bind:value={form.os}>
        <option value="">{tcb('cb.os.any')}</option>
        <option value="windows">{tcb('cb.os.windows')}</option>
        <option value="macos">{tcb('cb.os.macos')}</option>
        <option value="linux">{tcb('cb.os.linux')}</option>
      </select>
    </div>
    <div class="knoepfe">
      <button class="btn" type="button" onclick={() => (addOpen = false)}>{t('common.cancel')}</button>
      <button class="btn primary" type="submit" disabled={busy || !nameOk}>{tcb('cb.add')}</button>
    </div>
  </form>
</Dialog>

<Dialog bind:open={secretOpen} side fest title={secret ? tcb('cb.pw.title', { n: secret.device.name }) : ''}>
  {#if secret}
    <p class="hinweis warn" role="alert"><Icon name="info" size={16} /><span>{tcb('cb.pw.once')}</span></p>
    <p class="geheimnis mono" data-testid="device-password">{secret.password}</p>
    <div class="knoepfe">
      <button class="btn" type="button" onclick={() => copy(secret.password)}><Icon name="copy" size={15} />{tcb('cb.pw.copy')}</button>
      <button class="btn" type="button" onclick={() => closeSecret(false)}>{tcb('cb.pw.done')}</button>
      <button class="btn primary" type="button" onclick={() => closeSecret(true)}>{tcb('cb.pw.next')}</button>
    </div>
  {/if}
</Dialog>

<Dialog open={!!setupDev} wide title={setupDev ? tcb('cb.setup.title', { n: setupDev.name }) : ''} onclose={() => ((setupDev = null), (setup = null))}>
  {#if setupDev}
    <p class="small">{tcb('cb.setup.intro')}</p>
    <div class="systeme" role="radiogroup" aria-label={tcb('cb.os')}>
      {#each ['windows', 'macos', 'linux'] as os (os)}
        <button type="button" role="radio" aria-checked={setupOs === os} class="btn small {setupOs === os ? 'primary' : ''}" onclick={() => pick(os)}>{tcb('cb.os.' + os)}</button>
      {/each}
    </div>
    {#if setupErr}
      <p class="hinweis warn"><Icon name="info" size={16} /><span>{setupErr}</span></p>
      <p class="small leise">{tcb('cb.setup.nofp')}</p>
    {:else if setup}
      <p class="small">{tcb('cb.setup.how.' + setupOs, { f: setup.filename })}</p>
      <pre class="skript"><code>{setup.script}</code></pre>
      <div class="knoepfe">
        <button class="btn" type="button" onclick={() => copy(setup.script)}><Icon name="copy" size={15} />{tcb('cb.setup.copy')}</button>
        <button class="btn" type="button" onclick={download}>{tcb('cb.setup.download')}</button>
      </div>
      <p class="small leise">{tcb('cb.setup.pm')}</p>
      <p class="small leise">{tcb('cb.setup.restore')}</p>
    {:else}
      <Loading rows={3} />
    {/if}
  {/if}
</Dialog>

<style>
  .tabellenpanel {
    overflow-x: auto;
  }
  .serverzeile {
    display: flex;
    align-items: center;
    gap: var(--a-3);
    flex-wrap: wrap;
    margin-block: var(--a-3);
  }
  .werte {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: var(--a-2) var(--a-4);
    margin: 0;
  }
  .werte dd {
    margin: 0;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .fp {
    font-size: var(--t-sm);
  }
  .aktion {
    text-align: right;
  }
  .aktion .btn {
    margin-left: var(--a-1);
    margin-bottom: var(--a-1);
  }
  .felder {
    display: flex;
    gap: var(--a-4);
    flex-wrap: wrap;
  }
  .aufbewahrung {
    display: grid;
    gap: var(--a-3);
  }
  .knoepfe {
    display: flex;
    gap: var(--a-2);
    flex-wrap: wrap;
    margin-block: var(--a-3);
  }
  .geheimnis {
    font-size: 1.25rem;
    letter-spacing: 0.04em;
    padding: var(--a-3);
    border-radius: var(--r-app);
    box-shadow: inset 0 0 0 1px var(--linie);
    user-select: all;
    overflow-wrap: anywhere;
  }
  .systeme {
    display: flex;
    gap: var(--a-2);
    margin-block: var(--a-3);
  }
  .skript {
    max-height: 22rem;
    overflow: auto;
    padding: var(--a-3);
    border-radius: var(--r-app);
    box-shadow: inset 0 0 0 1px var(--linie);
    font-size: var(--t-sm);
  }
</style>
