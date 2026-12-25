<script>
  import Icon from '../components/Icon.svelte';
  import PageHeader from '../components/PageHeader.svelte';
  import DeviceFront from '../components/DeviceFront.svelte';
  import UpsPanel from '../components/UpsPanel.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import { api } from '../lib/api.js';
  import { live } from '../lib/live.svelte.js';
  import { app, toast } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { temp, pct } from '../lib/format.js';

  // initial state if the SSE stream has not delivered yet
  if (!live.hardware) {
    api('/api/hardware')
      .then((h) => {
        if (!live.hardware) live.hardware = h;
      })
      .catch(() => {});
  }

  const hw = $derived(live.hardware);
  const st = $derived(hw?.state);
  const lanUp = $derived(live.system?.info?.interfaces?.some((i) => i.up && i.addrs?.length) ?? true);

  let mode = $state(null); // 'auto' | 'manual' — user choice, null = follow device
  let speed = $state(40);
  let busy = $state('');
  const effMode = $derived(mode ?? (hw?.fan_manual ? 'manual' : 'auto'));

  $effect(() => {
    if (hw?.fan_manual && st?.fan_percent && mode === null) speed = st.fan_percent;
  });

  function level(v, warn, danger) {
    if (v == null) return '';
    return v >= danger ? 'danger' : v >= warn ? 'warn' : 'ok';
  }

  async function send(command, value) {
    busy = command;
    try {
      await api('/api/hardware', { method: 'POST', body: value ? { command, value } : { command } });
      if (command === 'fan') toast(t('hw.fan.applied', { v: value }));
      else if (command === 'auto') toast(t('hw.fan.autoSet'));
      else if (command === 'beep') toast(t('hw.beep.done'));
      else toast(t('hw.ledtest.done'));
      if (command === 'fan' || command === 'auto') mode = null;
    } catch (err) {
      toast(err.status === 409 ? t('hw.busy') : err.message, 'error', 7000);
    } finally {
      busy = '';
    }
  }

  function chooseAuto() {
    mode = 'auto';
    if (hw?.fan_manual) send('auto');
  }
</script>

<div class="page">
  <PageHeader title={t('hw.title')} intro={t('hw.intro')} />

  {#if hw && !hw.available}
    <ErrorState title={t('hw.unavailable')} detail={`${t('hw.unavailable.d')} (${hw.error || ''})`} />
  {:else if hw?.stale}
    <ErrorState title={t('hw.stale')} detail={t('alert.hw.stale.d', { s: Math.round(hw.age) })} />
  {/if}

  <div class="layout">
    <section class="panel device" aria-label={t('dash.device')}>
      <DeviceFront hardware={hw} {lanUp} scale={2.5} model={app.meta?.model} />
      <dl class="meta">
        <div><dt>{t('hw.status')}</dt><dd><span class="badge {st?.status === 'warn' ? 'warn' : st ? 'ok' : ''}">{st ? t('hw.status.' + (st.status === 'warn' ? 'warn' : 'ok')) : '–'}</span></dd></div>
        {#if hw?.available}<div><dt>{t('hw.updated')}</dt><dd class="num">{t('hw.lastUpdate', { s: Math.round(hw.age) })}</dd></div>{/if}
      </dl>
    </section>

    <div class="side">
      <UpsPanel />

      <section class="panel" aria-labelledby="temps-h">
        <div class="panel-head"><h2 id="temps-h"><Icon name="temp" />{t('st.temp')}</h2></div>
        <div class="temps">
          <div class="tcard {level(st?.cpu_temp, 75, 85)}">
            <span class="tl">{t('hw.cpuTemp')}</span>
            <span class="tv num">{temp(st?.cpu_temp)}</span>
          </div>
          {#each Object.entries(st?.disk_temps || {}) as [port, v] (port)}
            <div class="tcard {level(v, 50, 55)}">
              <span class="tl">{t('hw.diskTemp', { d: st.disks?.[port] || port })}</span>
              <span class="tv num">{temp(v)}</span>
            </div>
          {/each}
        </div>
      </section>

      <section class="panel" aria-labelledby="fan-h">
        <div class="panel-head">
          <h2 id="fan-h"><Icon name="fan" />{t('hw.fan')}</h2>
          <span class="badge info num">{t('hw.fan.now', { v: st?.fan_percent ?? '–' })}</span>
        </div>
        <fieldset class="modes" disabled={!hw?.available}>
          <legend class="sr-only">{t('hw.fan')}</legend>
          <label class="mode" class:sel={effMode === 'auto'}>
            <input type="radio" name="fan" value="auto" checked={effMode === 'auto'} onchange={chooseAuto} />
            <span><strong>{t('hw.fan.auto')}</strong><span class="muted small">{t('hw.fan.auto.d')}</span></span>
          </label>
          <label class="mode" class:sel={effMode === 'manual'}>
            <input type="radio" name="fan" value="manual" checked={effMode === 'manual'} onchange={() => (mode = 'manual')} />
            <span><strong>{t('hw.fan.manual')}</strong><span class="muted small">{t('hw.fan.manual.d')}</span></span>
          </label>
        </fieldset>
        {#if effMode === 'manual'}
          <div class="speed">
            <label for="speed">{t('hw.fan.speed')}</label>
            <input id="speed" type="range" min="15" max="99" step="1" bind:value={speed} aria-valuetext={pct(speed)} />
            <output for="speed" class="num">{pct(speed)}</output>
            <button class="btn primary" type="button" disabled={!!busy || !hw?.available} onclick={() => send('fan', +speed)}>
              {t('hw.fan.apply')}
            </button>
          </div>
        {/if}
      </section>

      <section class="panel" aria-labelledby="sig-h">
        <div class="panel-head"><h2 id="sig-h"><Icon name="led" />{t('hw.signals')}</h2></div>
        <div class="signals">
          <div>
            <button class="btn" type="button" disabled={!!busy || !hw?.available} onclick={() => send('led-test')}>
              <Icon name="led" size={16} />{t('hw.ledtest')}
            </button>
            <p class="muted small">{t('hw.ledtest.d')}</p>
          </div>
          <div>
            <button class="btn" type="button" disabled={!!busy || !hw?.available} onclick={() => send('beep')}>
              <Icon name="beep" size={16} />{t('hw.beep')}
            </button>
            <p class="muted small">{t('hw.beep.d')}</p>
          </div>
        </div>
      </section>
    </div>
  </div>
</div>

<style>
  .layout {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    gap: var(--sp-4);
    align-items: start;
  }
  .device {
    display: grid;
    justify-items: center;
    gap: var(--sp-4);
    padding: var(--sp-6);
    background: radial-gradient(90% 70% at 50% 35%, var(--surface-2), var(--surface) 70%);
  }
  .meta {
    margin: 0;
    display: grid;
    gap: var(--sp-2);
    width: 100%;
    font-size: var(--fs-sm);
  }
  .meta div {
    display: flex;
    justify-content: space-between;
    gap: var(--sp-3);
  }
  .meta dt {
    color: var(--muted);
  }
  .meta dd {
    margin: 0;
  }
  .side {
    display: grid;
    gap: var(--sp-4);
  }
  .temps {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(150px, 1fr));
    gap: var(--sp-3);
  }
  .tcard {
    display: grid;
    padding: var(--sp-3) var(--sp-4);
    border-radius: var(--r-sm);
    background: var(--surface-2);
    border-left: 3px solid var(--line-strong);
  }
  .tcard.ok {
    border-left-color: var(--ok);
  }
  .tcard.warn {
    border-left-color: var(--warn);
  }
  .tcard.danger {
    border-left-color: var(--danger);
  }
  .tl {
    color: var(--muted);
    font-size: var(--fs-sm);
  }
  .tv {
    font-size: var(--fs-2xl);
    font-weight: 700;
    line-height: 1.2;
  }
  .modes {
    border: 0;
    margin: 0;
    padding: 0;
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: var(--sp-3);
  }
  .mode {
    display: flex;
    gap: var(--sp-3);
    align-items: flex-start;
    padding: var(--sp-3) var(--sp-4);
    border: 1px solid var(--line-strong);
    border-radius: var(--r-sm);
    cursor: pointer;
  }
  .mode.sel {
    border-color: var(--accent);
    background: var(--accent-soft);
  }
  .mode input {
    margin-top: 4px;
    accent-color: var(--accent);
  }
  .mode > span {
    display: grid;
    gap: 2px;
  }
  .speed {
    display: grid;
    grid-template-columns: auto 1fr auto auto;
    gap: var(--sp-3);
    align-items: center;
    margin-top: var(--sp-4);
  }
  .speed label {
    font-weight: 600;
    font-size: var(--fs-sm);
  }
  .speed input {
    accent-color: var(--accent);
    width: 100%;
  }
  output {
    min-width: 3.5em;
    text-align: right;
    font-weight: 650;
  }
  .signals {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: var(--sp-4);
  }
  .signals p {
    margin: var(--sp-2) 0 0;
  }
  @container (max-width: 1000px) {
    .layout {
      grid-template-columns: 1fr;
    }
  }
  @container (max-width: 600px) {
    .modes,
    .signals {
      grid-template-columns: 1fr;
    }
    .speed {
      grid-template-columns: 1fr auto;
    }
    .speed label {
      grid-column: 1 / -1;
    }
    .speed .btn {
      grid-column: 1 / -1;
    }
  }
</style>
