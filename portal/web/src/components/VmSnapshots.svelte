<script>
  // Snapshots and clone of one VM (internal qcow2 snapshots of a stopped VM).
  import Icon from './Icon.svelte';
  import Dialog from './Dialog.svelte';
  import Toggle from './Toggle.svelte';
  import Loading from './Loading.svelte';
  import ErrorState from './ErrorState.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { openJob } from '../lib/jobs.svelte.js';
  import { toast, errorText } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { tv } from '../lib/texte-vmsnap.js';
  import { dateTime } from '../lib/format.js';

  let { name, onchanged = () => {} } = $props();

  const base = $derived(`/api/vms/${encodeURIComponent(name)}`);
  const info = resource(`/api/vms/${encodeURIComponent(name)}/snapshots`, { interval: 10_000 });
  const d = $derived(info.data);
  const stopped = $derived(d?.state === 'shut off');

  let busy = $state(false);
  let createOpen = $state(false);
  let cloneOpen = $state(false);
  let restoreSnap = $state(null);
  let form = $state({ name: '', description: '' });
  let cloneName = $state('');
  let auto = $state(false);
  let keep = $state(3);
  let settingsFor = $state(''); // snapshot of the server values the form was filled from

  $effect(() => {
    if (!d) return;
    const key = JSON.stringify(d.settings);
    if (key !== settingsFor) {
      settingsFor = key;
      auto = d.settings.auto_before_stop;
      keep = d.settings.keep;
    }
  });

  function stamp() {
    const n = new Date();
    const p = (x) => String(x).padStart(2, '0');
    return `snap-${n.getFullYear()}${p(n.getMonth() + 1)}${p(n.getDate())}-${p(n.getHours())}${p(n.getMinutes())}`;
  }
  function openCreate() {
    form = { name: stamp(), description: '' };
    createOpen = true;
  }
  const nameOk = $derived(/^[A-Za-z0-9][A-Za-z0-9_.+-]{0,63}$/.test(form.name));
  const cloneOk = $derived(/^[A-Za-z0-9][A-Za-z0-9_.+-]{0,63}$/.test(cloneName) && cloneName !== name);

  async function run(fn) {
    busy = true;
    try {
      await fn();
      await info.reload();
      onchanged();
    } catch (err) {
      toast(err.message, 'error', 8000);
    } finally {
      busy = false;
    }
  }

  const create = () =>
    run(async () => {
      await api(`${base}/snapshots`, { method: 'POST', body: { name: form.name, description: form.description } });
      createOpen = false;
      toast(tv('vs.created', { n: form.name }));
    });

  async function del(s) {
    const ok = await confirm({ title: tv('vs.delete.confirm', { n: s.name }), detail: tv('vs.delete.confirm.d'), confirmLabel: tv('vs.delete'), danger: true });
    if (!ok) return;
    await run(async () => {
      await api(`${base}/snapshots/${encodeURIComponent(s.name)}`, { method: 'DELETE' });
      toast(tv('vs.deleted', { n: s.name }));
    });
  }

  const saveSettings = () =>
    run(async () => {
      await api(`${base}/snapshot-settings`, { method: 'PUT', body: { auto_before_stop: auto, keep: Number(keep) } });
      toast(tv('vs.settings.saved'));
    });

  const clone = () =>
    run(async () => {
      const ref = await api(`${base}/clone`, { method: 'POST', body: { name: cloneName } });
      cloneOpen = false;
      toast(tv('vs.clone.started', { v: name }));
      openJob(ref, tv('vs.clone.title', { v: name }));
    });

  async function copyCommands() {
    try {
      await navigator.clipboard.writeText(restoreSnap.revert_commands.join('\n'));
      toast(t('common.copied'));
    } catch {}
  }
</script>

<div class="vs" aria-label={tv('vs.title')}>
  {#if info.loading}
    <Loading rows={2} />
  {:else if info.error}
    <ErrorState title={errorText(info.error, tv('vs.title'))} onretry={() => info.reload()} />
  {:else}
    <p class="leise small">{tv('vs.intro')}</p>

    {#if !d.supported}
      <p class="hinweis" role="note">
        <Icon name="info" size={16} />
        <span>{tv('vs.unsupported', { d: d.reason === 'no_disk' ? tv('vs.unsupported.no_disk') : d.reason_detail })}</span>
      </p>
    {/if}

    <div class="kopfzeile">
      <h3>{tv('vs.title')}</h3>
      <div class="knoepfe">
        {#if d.supported}
          <button class="btn small primary" type="button" disabled={busy || !stopped} title={stopped ? '' : tv('vs.create.running')} onclick={openCreate}><Icon name="plus" size={15} />{tv('vs.create')}</button>
        {/if}
        <button class="btn small" type="button" disabled={busy || !d.can_clone} title={d.can_clone ? '' : d.clone_reason === 'no_tool' ? tv('vs.clone.no_tool') : tv('vs.clone.running')}
          onclick={() => { cloneName = ''; cloneOpen = true; }}><Icon name="copy" size={15} />{tv('vs.clone')}</button>
      </div>
    </div>
    {#if d.supported && !stopped}<p class="leise small">{tv('vs.create.running')}</p>{/if}

    {#if d.snapshots.length}
      <ul class="liste">
        {#each d.snapshots as s (s.name)}
          <li>
            <div class="info">
              <strong>{s.name}</strong>
              {#if s.auto}<span class="marke">{tv('vs.auto')}</span>{/if}
              {#if s.external}<span class="marke warn" title={tv('vs.external.h')}>{tv('vs.external')}</span>{/if}
              <span class="leise small">{dateTime(s.created)}</span>
              {#if s.description}<span class="leise small">{s.description}</span>{/if}
            </div>
            <div class="knoepfe">
              {#if s.revert_commands?.length}
                <button class="btn small ghost" type="button" onclick={() => (restoreSnap = s)}><Icon name="snapshots" size={15} />{tv('vs.restore')}</button>
              {/if}
              {#if !s.external}
                <button class="btn small ghost danger" type="button" disabled={busy || !stopped} title={stopped ? '' : tv('vs.delete.running')} onclick={() => del(s)}><Icon name="trash" size={15} />{tv('vs.delete')}</button>
              {/if}
            </div>
          </li>
        {/each}
      </ul>
    {:else if d.supported}
      <p class="leise">{tv('vs.empty')}</p>
    {/if}

    {#if d.supported}
      <form class="einstellung" onsubmit={(e) => (e.preventDefault(), saveSettings())}>
        <h3>{tv('vs.auto.title')}</h3>
        <Toggle bind:checked={auto} label={tv('vs.auto.label')} hint={tv('vs.auto.hint')} disabled={busy} />
        <div class="field">
          <label for={'keep-' + name}>{tv('vs.keep')}</label>
          <input id={'keep-' + name} class="input kurz" type="number" min="1" max="20" bind:value={keep} />
          <span class="fhint">{tv('vs.keep.h')}</span>
        </div>
        <div><button class="btn small" type="submit" disabled={busy || (auto === d.settings.auto_before_stop && Number(keep) === d.settings.keep)}>{t('common.save')}</button></div>
      </form>
    {/if}
  {/if}
</div>

<Dialog bind:open={createOpen} side title={tv('vs.create')}>
  <form class="form" onsubmit={(e) => (e.preventDefault(), nameOk && create())} novalidate>
    <p class="leise small">{tv('vs.create.d')}</p>
    <div class="field">
      <label for="vs-name">{tv('vs.name')}</label>
      <input id="vs-name" class="input" bind:value={form.name} autocomplete="off" autocapitalize="none" spellcheck="false" aria-invalid={!nameOk} />
      <span class="fhint">{tv('vs.name.h')}</span>
    </div>
    <div class="field">
      <label for="vs-desc">{tv('vs.desc')}</label>
      <input id="vs-desc" class="input" bind:value={form.description} maxlength="200" autocomplete="off" />
    </div>
    <div class="knoepfe">
      <button class="btn" type="button" onclick={() => (createOpen = false)}>{t('common.cancel')}</button>
      <button class="btn primary" type="submit" disabled={busy || !nameOk}>{tv('vs.create')}</button>
    </div>
  </form>
</Dialog>

<Dialog bind:open={cloneOpen} side title={tv('vs.clone.title', { v: name })}>
  <form class="form" onsubmit={(e) => (e.preventDefault(), cloneOk && clone())} novalidate>
    <p class="leise small">{tv('vs.clone.d')}</p>
    <div class="field">
      <label for="vs-clone">{tv('vs.clone.name')}</label>
      <input id="vs-clone" class="input" bind:value={cloneName} autocomplete="off" autocapitalize="none" spellcheck="false" aria-invalid={!!cloneName && !cloneOk} />
      <span class="fhint">{tv('vs.name.h')}</span>
    </div>
    <div class="knoepfe">
      <button class="btn" type="button" onclick={() => (cloneOpen = false)}>{t('common.cancel')}</button>
      <button class="btn primary" type="submit" disabled={busy || !cloneOk}>{tv('vs.clone.start')}</button>
    </div>
  </form>
</Dialog>

<Dialog open={!!restoreSnap} side title={restoreSnap ? tv('vs.restore.title', { n: restoreSnap.name }) : ''} onclose={() => (restoreSnap = null)}>
  {#if restoreSnap}
    <p class="hinweis warnung" role="alert"><Icon name="info" size={16} /><span>{tv('vs.restore.warn')}</span></p>
    <p class="small">{tv('vs.restore.steps')}</p>
    <pre class="befehle"><code>{restoreSnap.revert_commands.join('\n')}</code></pre>
    <div class="knoepfe">
      <button class="btn" type="button" onclick={copyCommands}><Icon name="copy" size={15} />{tv('vs.restore.copy')}</button>
      <button class="btn primary" type="button" onclick={() => (restoreSnap = null)}>{t('common.close')}</button>
    </div>
  {/if}
</Dialog>

<style>
  .vs {
    display: grid;
    gap: var(--a-4);
    padding: var(--a-4) var(--a-5);
    border-radius: var(--r-gruppe);
    box-shadow: inset 0 0 0 1px var(--linie);
  }
  h3 {
    margin: 0;
    font-size: var(--t-md, 1rem);
  }
  .kopfzeile {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: var(--a-3);
    flex-wrap: wrap;
  }
  .knoepfe {
    display: flex;
    gap: var(--a-2);
    flex-wrap: wrap;
  }
  .liste {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--a-2);
  }
  .liste li {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: var(--a-3);
    flex-wrap: wrap;
    padding: var(--a-3) 0;
    border-top: 1px solid var(--linie);
  }
  .info {
    display: flex;
    gap: var(--a-3);
    align-items: baseline;
    flex-wrap: wrap;
    min-width: 0;
  }
  .marke {
    padding: 0 var(--a-2);
    border-radius: var(--r-app);
    box-shadow: inset 0 0 0 1px var(--linie);
    font-size: var(--t-sm);
  }
  .marke.warn {
    color: var(--warn, inherit);
  }
  .hinweis {
    display: flex;
    gap: var(--a-3);
    align-items: flex-start;
    margin: 0;
    padding: var(--a-3) var(--a-4);
    border-radius: var(--r-app);
    box-shadow: inset 0 0 0 1px var(--linie);
  }
  .hinweis.warnung {
    box-shadow: inset 0 0 0 1px var(--warn, var(--linie));
  }
  .einstellung {
    display: grid;
    gap: var(--a-3);
    padding-top: var(--a-3);
    border-top: 1px solid var(--linie);
  }
  .kurz {
    max-width: 8rem;
  }
  .befehle {
    margin: 0;
    padding: var(--a-3) var(--a-4);
    overflow-x: auto;
    border-radius: var(--r-app);
    box-shadow: inset 0 0 0 1px var(--linie);
    font-size: var(--t-sm);
  }
</style>
