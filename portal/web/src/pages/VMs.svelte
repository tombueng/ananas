<script>
  import Icon from '../components/Icon.svelte';
  import PageHeader from '../components/PageHeader.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import Loading from '../components/Loading.svelte';
  import Access from '../components/Access.svelte';
  import { tg } from '../lib/texte-gateway.js';
  import VmSnapshots from '../components/VmSnapshots.svelte';
  import { tv } from '../lib/texte-vmsnap.js';
  import SerielleKonsole from '../components/SerielleKonsole.svelte';
  import VncBildschirm from '../components/VncBildschirm.svelte';
  import HaosAssistent from '../components/HaosAssistent.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { toast, errorText } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { ibytes, expandHost } from '../lib/format.js';

  const vms = resource('/api/vms', { interval: 5_000 });
  let pending = $state({});
  const gw = resource('/api/gateway', { interval: 60_000 });
  let zugang = $state(''); // name of the VM with the access panel open
  let snapOpen = $state(''); // name of the VM with the snapshot panel open
  let konsole = $state(''); // name of the VM with the serial console open
  let bildschirm = $state(''); // name of the VM with the screen open
  let haosOffen = $state(false);

  const cockpit = $derived(vms.data?.cockpit_url ? expandHost(vms.data.cockpit_url) : '');
  function consoleUrl(v) {
    if (!cockpit) return '';
    return /\/machines\/?$/.test(cockpit) ? `${cockpit.replace(/\/$/, '')}#vm?name=${encodeURIComponent(v.name)}&connection=system` : cockpit;
  }
  function vmState(s) {
    const k = 'vm.state.' + s;
    const v = t(k);
    return v === k ? s : v;
  }
  function stateClass(s) {
    return { running: 'ok', 'in shutdown': 'warn', paused: 'warn', crashed: 'danger' }[s] || '';
  }

  async function act(v, action) {
    if (action !== 'start') {
      const ok = await confirm({
        title: t('vm.confirm.' + action, { v: v.name }),
        detail: t('vm.confirm.' + action + '.d'),
        confirmLabel: t('vm.' + action),
        danger: action === 'shutdown',
      });
      if (!ok) return;
    }
    pending = { ...pending, [v.name]: true };
    try {
      await api(`/api/vms/${encodeURIComponent(v.name)}/${action}`, { method: 'POST' });
      toast(t('vm.done.' + action, { v: v.name }));
      await vms.reload();
    } catch (err) {
      toast(err.message, 'error', 8000);
    } finally {
      const { [v.name]: _, ...rest } = pending;
      pending = rest;
    }
  }
</script>

<div class="page">
  <PageHeader title={t('vm.title')} intro={t('vm.intro')}>
    <button class="btn small" type="button" onclick={() => (haosOffen = true)}><Icon name="plus" size={15} />{tv('vh.title')}</button>
    {#if cockpit}
      <a class="btn small" href={cockpit} target="_blank" rel="noopener noreferrer"><Icon name="external" size={15} />{t('vm.openCockpit')}</a>
    {/if}
  </PageHeader>

  {#if vms.loading}
    <Loading rows={3} />
  {:else if vms.error}
    <ErrorState title={errorText(vms.error, t('vm.title'))} onretry={() => vms.reload()} />
  {:else if !vms.data.available}
    <EmptyState icon="vms" title={t('vm.unavailable')} detail={`${t('vm.unavailable.d').replace(/\.$/, '')}. ${vms.data.error || ''}`}>
      <button class="btn" type="button" onclick={() => vms.reload()}><Icon name="refresh" size={15} />{t('common.retry')}</button>
    </EmptyState>
  {:else if !vms.data.vms.length}
    <EmptyState icon="vms" title={t('vm.empty')} detail={t('vm.empty.d')}>
      <button class="btn primary" type="button" onclick={() => (haosOffen = true)}>{tv('vh.title')}</button>
      {#if cockpit}<a class="btn" href={cockpit} target="_blank" rel="noopener noreferrer">{t('vm.openCockpit')}</a>{/if}
    </EmptyState>
  {:else}
    {#each vms.data.vms as v (v.name)}
      {@const l = v.state === 'running' ? 'ok' : v.state === 'crashed' ? 'fehler' : v.state === 'shut off' ? 'aus' : 'warn'}
      <section class="gruppe vm" aria-labelledby={'vm-' + v.name}>
        <div class="kopf">
          <span class="screen gehaeuse" aria-hidden="true"><Icon name="monitor" size={24} strokeWidth={1.6} /><span class="led {l}"></span></span>
          <div class="namen">
            <h2 id={'vm-' + v.name}>{v.name}</h2>
            <span class="status {l === 'fehler' ? 'fehler' : l}"><span class="wort">{vmState(v.state)}</span></span>{#if v.autostart}<span class="leise">, {t('vm.autostart')}</span>{/if}
          </div>
          <div class="werte-k">
            <span><span class="messwert">{v.vcpus}</span><span class="leise small">{t('vm.kerne')}</span></span>
            <span><span class="messwert">{ibytes(v.max_memory_kib * 1024, 0).split(' ')[0]}<span class="einheit">{ibytes(v.max_memory_kib * 1024, 0).split(' ')[1]}</span></span><span class="leise small">{t('vm.ram')}</span></span>
          </div>
          <div class="actions">
            {#if pending[v.name]}
              <span class="leise small" aria-live="polite">{t('common.loading')}</span>
            {:else if v.state === 'running'}
              <button class="btn small" type="button" onclick={() => act(v, 'reboot')}><Icon name="restart" size={15} />{t('vm.reboot')}</button>
              <button class="btn small ghost danger" type="button" onclick={() => act(v, 'shutdown')}><Icon name="power" size={15} />{t('vm.shutdown')}</button>
            {:else if v.state === 'shut off' || v.state === 'crashed'}
              <button class="btn small primary" type="button" onclick={() => act(v, 'start')}><Icon name="play" size={15} />{t('vm.start')}</button>
            {/if}
          </div>
        </div>

        {#if bildschirm === v.name && v.state === 'running'}
          <VncBildschirm name={v.name} onclose={() => (bildschirm = '')} />
        {:else if konsole === v.name && v.state === 'running'}
          <SerielleKonsole name={v.name} onclose={() => (konsole = '')} />
        {:else}
          <div class="konsole-platz gehaeuse" class:klein={v.state !== 'running'}>
            {#if v.state === 'running'}
              <Icon name="monitor" size={30} strokeWidth={1.4} />
              <div class="knoepfe">
                <button class="btn primary" type="button" onclick={() => { bildschirm = v.name; konsole = ''; }}>{t('vnc.oeffnen')}</button>
                <button class="btn" type="button" onclick={() => { konsole = v.name; bildschirm = ''; }}><Icon name="terminal" size={15} />{t('kon.knopf')}</button>
                {#if consoleUrl(v)}<a class="btn ghost" href={consoleUrl(v)} target="_blank" rel="noopener noreferrer"><Icon name="external" size={15} />Cockpit</a>{/if}
              </div>
              <p>{t('vnc.hinweis')}</p>
            {:else}
              <span class="led aus" aria-hidden="true"></span>
              <p>{t('vnc.aus', { v: v.name })}</p>
            {/if}
          </div>
        {/if}
        <div class="zugang-kopf">
          <button class="btn small ghost" type="button" aria-expanded={zugang === v.name} onclick={() => (zugang = zugang === v.name ? '' : v.name)}>{zugang === v.name ? tg('gw.access.close') : tg('gw.access.open')}</button>
          <button class="btn small ghost" type="button" aria-expanded={snapOpen === v.name} onclick={() => (snapOpen = snapOpen === v.name ? '' : v.name)}><Icon name="snapshots" size={15} />{snapOpen === v.name ? tv('vs.close') : tv('vs.open')}</button>
        </div>
        {#if snapOpen === v.name}<VmSnapshots name={v.name} onchanged={() => vms.reload()} />{/if}
        {#if zugang === v.name}<Access {gw} kind="vm" id={'vm-' + v.name} name={v.name} />{/if}
      </section>
    {/each}
  {/if}
</div>

<HaosAssistent bind:open={haosOffen} onstarted={() => setTimeout(() => vms.reload(), 3000)} />

<style>
  .vm {
    display: grid;
    gap: var(--a-5);
    padding: var(--a-5) var(--a-6) var(--a-6);
  }
  .kopf {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto auto;
    gap: var(--a-5);
    align-items: center;
  }
  .screen {
    position: relative;
    display: grid;
    place-items: center;
    width: 64px;
    height: 48px;
    border-radius: var(--r-app);
    background: linear-gradient(160deg, #33383f, #1b1e22 70%);
    color: #eef0f2;
  }
  .screen .led {
    position: absolute;
    right: -4px;
    top: -3px;
    width: 12px;
    height: 5px;
  }
  .namen h2 {
    font-stretch: var(--breit);
    font-size: 1.375rem;
    font-weight: 600;
    letter-spacing: -0.015em;
  }
  .werte-k {
    display: flex;
    gap: var(--a-6);
  }
  .werte-k > span {
    display: grid;
    gap: 2px;
  }
  .werte-k .messwert {
    font-size: 1.75rem;
  }
  .zugang-kopf {
    display: flex;
    gap: var(--a-2);
    flex-wrap: wrap;
  }
  .actions {
    display: flex;
    gap: var(--a-2);
    flex-wrap: wrap;
    justify-content: flex-end;
  }
  .konsole-platz {
    display: grid;
    place-items: center;
    align-content: center;
    gap: var(--a-4);
    min-height: 300px;
    padding: var(--a-7);
    border-radius: var(--r-gruppe);
    color: var(--gehaeuse-text-2);
    background:
      radial-gradient(120% 80% at 30% 0%, rgba(255, 255, 255, 0.05), transparent 60%),
      var(--gehaeuse-3);
    box-shadow: inset 0 0 0 1px var(--gehaeuse-linie);
    text-align: center;
  }
  .konsole-platz.klein {
    min-height: 0;
    padding: var(--a-4) var(--a-5);
    grid-auto-flow: column;
    justify-content: start;
    gap: var(--a-3);
  }
  .konsole-platz p {
    margin: 0;
    max-width: 52ch;
    font-size: var(--t-sm);
  }
  .knoepfe {
    display: flex;
    gap: var(--a-2);
    flex-wrap: wrap;
    justify-content: center;
  }
  .konsole-platz .btn:not(.primary) {
    background: var(--gehaeuse-taste);
    color: var(--gehaeuse-text);
    border-color: var(--gehaeuse-linie);
  }
  @container (max-width: 1023px) {
    .vm {
      padding: var(--a-4);
    }
    .kopf {
      grid-template-columns: auto minmax(0, 1fr);
    }
    .werte-k,
    .actions {
      grid-column: 1 / -1;
      justify-content: flex-start;
    }
    .konsole-platz {
      min-height: 220px;
      padding: var(--a-5);
    }
  }
</style>
