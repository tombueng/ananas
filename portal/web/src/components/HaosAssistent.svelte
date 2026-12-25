<script>
  // Assistant: creates a Home Assistant OS virtual machine (download of the official image, libvirt definition, start).
  import Icon from './Icon.svelte';
  import Dialog from './Dialog.svelte';
  import Loading from './Loading.svelte';
  import { api } from '../lib/api.js';
  import { openJob } from '../lib/jobs.svelte.js';
  import { toast, errorText } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { tv } from '../lib/texte-vmsnap.js';
  import { ibytes } from '../lib/format.js';

  let { open = $bindable(false), onstarted = () => {} } = $props();

  let info = $state(null);
  let fehler = $state('');
  let busy = $state(false);
  let name = $state('');
  let mem = $state(2048);
  let cpus = $state(2);
  let bridge = $state('');

  $effect(() => {
    if (!open) return;
    info = null;
    fehler = '';
    api('/api/vm-haos')
      .then((i) => {
        info = i;
        name = i.name;
        mem = i.memory_mb;
        cpus = i.cpus;
        bridge = i.bridge || '';
      })
      .catch((e) => (fehler = errorText(e, tv('vh.title'))));
  });

  const nameOk = $derived(/^[A-Za-z0-9][A-Za-z0-9_.+-]{0,63}$/.test(name));
  const ok = $derived(info?.available && nameOk && mem >= 1024 && mem <= 32768 && cpus >= 1 && cpus <= 16 && bridge);

  async function start() {
    busy = true;
    try {
      const ref = await api('/api/vm-haos', { method: 'POST', body: { name, memory_mb: Number(mem), cpus: Number(cpus), bridge } });
      open = false;
      toast(tv('vh.started', { v: name }));
      openJob(ref, tv('vh.job', { v: name }));
      onstarted();
    } catch (e) {
      toast(errorText(e, tv('vh.title')), 'error', 8000);
    } finally {
      busy = false;
    }
  }
</script>

<Dialog bind:open side title={tv('vh.title')}>
  {#if fehler}
    <p class="hinweis warnung" role="alert"><Icon name="info" size={16} /><span>{fehler}</span></p>
  {:else if !info}
    <Loading rows={3} />
  {:else}
    <form class="form" onsubmit={(e) => (e.preventDefault(), ok && start())} novalidate>
      <p class="leise small">{tv('vh.intro')}</p>
      {#if info.existing?.length}
        <p class="hinweis" role="note"><Icon name="info" size={16} /><span>{tv('vh.existing', { v: info.existing.join(', ') })}</span></p>
      {/if}
      {#if !info.available}
        <div class="hinweis warnung" role="alert">
          <Icon name="info" size={16} />
          <span>{tv('vh.unavailable')}<br />{#each info.reasons as r}{r}<br />{/each}</span>
        </div>
      {/if}
      <div class="field">
        <label for="vh-name">{tv('vh.name')}</label>
        <input id="vh-name" class="input" bind:value={name} autocomplete="off" autocapitalize="none" spellcheck="false" aria-invalid={!nameOk} />
        <span class="fhint">{tv('vs.name.h')}</span>
      </div>
      <div class="zwei">
        <div class="field">
          <label for="vh-mem">{tv('vh.mem')}</label>
          <input id="vh-mem" class="input" type="number" min="1024" max="32768" step="256" bind:value={mem} />
        </div>
        <div class="field">
          <label for="vh-cpu">{tv('vh.cpu')}</label>
          <input id="vh-cpu" class="input" type="number" min="1" max="16" bind:value={cpus} />
        </div>
      </div>
      <div class="field">
        <label for="vh-br">{tv('vh.bridge')}</label>
        <select id="vh-br" class="input" bind:value={bridge}>
          {#each info.bridges as b}<option value={b}>{b}</option>{/each}
        </select>
        <span class="fhint">{tv('vh.bridge.h')}</span>
      </div>
      <dl class="fakten small">
        <dt>{tv('vh.version')}</dt>
        <dd>{info.version || tv('vh.version.none')}</dd>
        <dt>{tv('vh.dir')}</dt>
        <dd><code>{info.dir}</code> ({tv('vh.free', { f: ibytes(info.free_bytes, 0) })})</dd>
      </dl>
      <p class="leise small">{tv('vh.after')}</p>
      <div class="knoepfe">
        <button class="btn" type="button" onclick={() => (open = false)}>{t('common.cancel')}</button>
        <button class="btn primary" type="submit" disabled={busy || !ok}>{tv('vh.start')}</button>
      </div>
    </form>
  {/if}
</Dialog>

<style>
  .zwei {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: var(--a-3);
  }
  .fakten {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: var(--a-1) var(--a-3);
    margin: 0;
  }
  .fakten dd {
    margin: 0;
  }
</style>
