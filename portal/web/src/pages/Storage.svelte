<script>
  import Icon from '../components/Icon.svelte';
  import PageHeader from '../components/PageHeader.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import Loading from '../components/Loading.svelte';
  import Meter from '../components/Meter.svelte';
  import Schichten from '../components/Schichten.svelte';
  import Quotas from '../components/Quotas.svelte';
  import StorageAssistant from '../components/StorageAssistant.svelte';
  import StorageManager from '../components/StorageManager.svelte';
  import { lage } from '../lib/lage.svelte.js';
  import { resource } from '../lib/resource.svelte.js';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { openJob } from '../lib/jobs.svelte.js';
  import { toast } from '../lib/state.svelte.js';
  import { errorText } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { bytes, num, temp, relTime, pct } from '../lib/format.js';

  const st = resource('/api/storage', { interval: 60_000 });

  // jump to #bay-N once the data is there
  $effect(() => {
    if (st.data && location.hash) {
      queueMicrotask(() => document.getElementById(location.hash.slice(1))?.scrollIntoView({ block: 'start' }));
    }
  });

  function smartBadge(s) {
    if (!s) return ['', t('st.smart.unknown')];
    if (s.passed === true) return ['ok', t('st.smart.ok')];
    if (s.passed === false) return ['danger', t('st.smart.failed')];
    if (s.standby) return ['', t('st.smart.standby')];
    return ['', t('st.smart.unknown')];
  }
  const years = (h) => (h ? num(h / 8766, 1) : '–');
  let busy = $state('');

  async function post(path, body, okMsg, key) {
    busy = key;
    try {
      const r = await api(path, { method: 'POST', body });
      if (okMsg) toast(okMsg);
      if (r?.job) openJob(r, 'fstrim');
      setTimeout(() => st.reload(), 600);
    } catch (e) {
      toast(e.message, 'error', 10000);
    } finally {
      busy = '';
    }
  }
  async function smartTest(d, kind) {
    const ok = await confirm({ title: t('stm.smart.q', { k: t('stm.smart.' + kind), d: d.path }), detail: t('stm.smart.' + kind + '.d'), confirmLabel: t('stm.smart.start') });
    if (ok) post('/api/storage/smart-test', { device: d.path, kind }, t('stm.smart.started'), 'smart' + d.name);
  }
  async function scrub(f, action) {
    if (action === 'start') {
      const ok = await confirm({ title: t('stm.scrub.q', { m: f.mount }), detail: t('stm.scrub.d'), confirmLabel: t('stm.scrub.start') });
      if (!ok) return;
    }
    post('/api/storage/scrub', { mount: f.mount, action }, action === 'start' ? t('stm.scrub.started') : t('stm.scrub.canceled'), 'scrub' + f.mount);
  }
  // refresh while a scrub or self test is running
  $effect(() => {
    const running = st.data?.filesystems?.some((f) => f.scrub?.running) || st.data?.disks?.some((d) => d.smart?.self_test?.running);
    if (!running) return;
    const iv = setInterval(() => st.reload(), 5000);
    return () => clearInterval(iv);
  });
</script>

<div class="page">
  <PageHeader title={t('st.title')} intro={t('st.intro')}>
    <button class="btn small" type="button" onclick={() => st.reload()}><Icon name="refresh" size={15} />{t('common.refresh')}</button>
    <button class="btn small" type="button" disabled={busy === 'fstrim'} onclick={() => post('/api/storage/fstrim', {}, '', 'fstrim')} title={t('stm.fstrim.d')}>
      {t('stm.fstrim')}
    </button>
  </PageHeader>

  {#if st.loading}
    <Loading rows={6} />
  {:else if st.error}
    <ErrorState title={errorText(st.error, t('st.title'))} onretry={() => st.reload()} />
  {:else}
    {#each st.data.errors || [] as e, i (i)}
      <ErrorState title={e} />
    {/each}

    {#if st.data.filesystems?.length}
      <section class="abschnitt" aria-labelledby="sch-t">
        <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="sch-t">{t('sch.titel')}</h2><span class="neben">{t('sch.neben')}</span></div>
        <div class="gruppe" style="padding: var(--a-5) var(--a-6)"><Schichten storage={st.data} shares={lage.shares?.shares || []} /></div>
      </section>
    {/if}

    <h2 class="sec">{t('st.disks')}</h2>
    {#if !st.data.disks.length}
      <EmptyState icon="storage" title={t('st.empty.disks')} />
    {:else}
      <div class="disks">
        {#each st.data.disks as d (d.name)}
          {@const [cls, label] = smartBadge(d.smart)}
          {@const s = d.smart}
          <section class="panel disk" id={d.bay ? `bay-${d.bay}` : `disk-${d.name}`} aria-labelledby={`h-${d.name}`}>
            <div class="d-head">
              <span class="where small muted">{d.bay ? t('st.bay', { n: d.bay }) : t('st.noBay')} <code>{d.path}</code></span>
              <h3 id={`h-${d.name}`}>{d.model || d.name}</h3>
              <div class="badges">
                <span class="badge {cls}">{label}</span>
                <span class="badge">{d.rotational ? t('st.hdd') : t('st.ssd')}</span>
              </div>
            </div>
            <dl class="facts">
              <div><dt>{t('st.size')}</dt><dd class="num">{bytes(d.size)}</dd></div>
              <div><dt>{t('st.temp')}</dt><dd class="num">{temp(d.temp)}</dd></div>
              <div><dt>{t('st.hours')}</dt><dd class="num">{s?.power_on_hours ? `${num(s.power_on_hours)} h` : '–'} <span class="muted small">{s?.power_on_hours ? t('st.years', { n: years(s.power_on_hours) }) : ''}</span></dd></div>
              <div><dt>{t('st.cycles')}</dt><dd class="num">{s?.power_cycles ? num(s.power_cycles) : '–'}</dd></div>
              <div>
                <dt>{t('st.sectors')}</dt>
                <dd class="num">{s?.available ? num((s.reallocated || 0) + (s.pending || 0) + (s.uncorrectable || 0)) : '–'}</dd>
              </div>
              {#if s?.wear_used_percent != null}
                <div class="wear">
                  <dt>{t('st.wear')}</dt>
                  <dd>
                    <span class="num">{pct(s.wear_used_percent)}</span>
                    <Meter value={s.wear_used_percent} max={100} size="sm" label={t('st.wear')} level={s.wear_used_percent >= 90 ? 'danger' : s.wear_used_percent >= 80 ? 'warn' : 'ok'} />
                  </dd>
                </div>
              {/if}
              <div><dt>{t('st.serial')}</dt><dd class="mono">{d.serial || '–'}</dd></div>
              <div><dt>{t('st.firmware')}</dt><dd class="mono">{d.firmware || '–'}</dd></div>
            </dl>
            {#if s?.error}<p class="small err">{s.error}</p>{/if}
            {#if s?.checked}<p class="small muted checked">{t('st.checked', { t: relTime(s.checked) })}</p>{/if}
            <div class="selftest">
              <span class="small"><strong>{t('stm.smart')}</strong>
                {#if s?.self_test?.running}
                  <span class="badge info">{t('stm.smart.running', { p: s.self_test.remaining })}</span>
                {:else if s?.self_test?.last_type}
                  <span class="muted">{s.self_test.last_type}: {s.self_test.last_status}</span>
                  {#if s.self_test.last_passed === false}<span class="badge danger">{t('st.smart.failed')}</span>{/if}
                {:else}
                  <span class="muted">{t('stm.smart.none')}</span>
                {/if}
              </span>
              <span class="spacer"></span>
              <button class="btn small" type="button" disabled={!!s?.self_test?.running || busy === 'smart' + d.name || s?.standby} onclick={() => smartTest(d, 'short')}>{t('stm.smart.short')}</button>
              <button class="btn small" type="button" disabled={!!s?.self_test?.running || busy === 'smart' + d.name || s?.standby} onclick={() => smartTest(d, 'long')}>{t('stm.smart.long')}</button>
            </div>
          </section>
        {/each}
      </div>
    {/if}

    <h2 class="sec">{t('st.filesystems')}</h2>
    {#if !st.data.filesystems.length}
      <EmptyState icon="storage" title={t('st.empty.fs')} />
    {:else}
      <div class="panel fs-panel">
        <ul class="fs">
          {#each st.data.filesystems as f (f.mount)}
            {@const p = f.size ? (100 * f.used) / f.size : 0}
            <li>
              <div class="fs-top">
                <span class="mount">{f.mount}</span>
                <span class="badge">{f.fstype}</span>
                <span class="dev small muted">{f.device}</span>
                <span class="spacer"></span>
                <span class="num small"><strong>{pct(p)}</strong> {t('st.used')}</span>
              </div>
              <Meter value={f.used} max={f.size} size="lg" label={f.mount} />
              <div class="fs-bottom small muted num">
                <span>{t('st.of', { u: bytes(f.used), s: bytes(f.size) })}</span>
                <span>{bytes(f.avail)} {t('st.free')}</span>
              </div>
              {#if f.scrub}
                <div class="scrub small">
                  <span><strong>{t('stm.scrub')}</strong>
                    {#if f.scrub.running}
                      <span class="badge info">{t('stm.scrub.running')}</span> <span class="num">{f.scrub.progress}</span>
                    {:else if f.scrub.status === 'none'}
                      <span class="muted">{t('stm.scrub.never')}</span>
                    {:else if f.scrub.status}
                      <span class="muted">{t('stm.scrub.last', { s: f.scrub.started || '–', d: f.scrub.duration || '–' })}</span>
                      <span class="badge {f.scrub.errors?.includes('no errors') ? 'ok' : 'danger'}">{f.scrub.errors || f.scrub.status}</span>
                    {/if}
                  </span>
                  <span class="spacer"></span>
                  {#if f.scrub.running}
                    <button class="btn small" type="button" disabled={busy === 'scrub' + f.mount} onclick={() => scrub(f, 'cancel')}>{t('stm.scrub.cancel')}</button>
                  {:else}
                    <button class="btn small" type="button" disabled={busy === 'scrub' + f.mount} onclick={() => scrub(f, 'start')}>{t('stm.scrub.start')}</button>
                  {/if}
                </div>
              {/if}
              {#if f.btrfs}
                <p class="small muted btrfs num">
                  {t('st.btrfs', { d: num(f.btrfs.data_ratio, 1), m: num(f.btrfs.metadata_ratio, 1), u: bytes(f.btrfs.unallocated) })}
                </p>
              {/if}
            </li>
          {/each}
        </ul>
      </div>
    {/if}

    <StorageAssistant />

    <StorageManager />

    <Quotas />
  {/if}
</div>

<style>
  .sec {
    font-size: var(--fs-lg);
    margin-top: var(--sp-2);
  }
  .disks {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(420px, 1fr));
    gap: var(--sp-3);
  }
  .disk {
    scroll-margin-top: calc(var(--topbar) + 16px);
  }
  .d-head {
    display: grid;
    gap: 2px;
    margin-bottom: var(--sp-3);
  }
  .d-head h3 {
    font-size: var(--fs-lg);
  }
  .where code {
    margin-left: var(--sp-1);
  }
  .badges {
    display: flex;
    gap: var(--sp-2);
    margin-top: var(--sp-1);
  }
  .facts {
    margin: 0;
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: var(--sp-3) var(--sp-5);
  }
  .facts dt {
    font-size: var(--fs-xs);
    color: var(--muted);
  }
  .facts dd {
    margin: 0;
    font-weight: 600;
  }
  .wear dd {
    display: grid;
    gap: 4px;
  }
  .mono {
    font-family: var(--mono);
    font-size: var(--fs-sm);
    overflow-wrap: anywhere;
  }
  .err {
    color: var(--danger);
    margin: var(--sp-3) 0 0;
  }
  .checked {
    margin: var(--sp-3) 0 0;
  }
  .fs {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
  }
  .fs li {
    display: grid;
    gap: 6px;
    padding: var(--sp-3) 0;
    border-bottom: 1px solid var(--line);
  }
  .fs li:first-child {
    padding-top: 0;
  }
  .fs li:last-child {
    border-bottom: 0;
    padding-bottom: 0;
  }
  .fs-top {
    display: flex;
    align-items: center;
    gap: var(--sp-2);
    flex-wrap: wrap;
  }
  .mount {
    font-weight: 650;
    overflow-wrap: anywhere;
  }
  .fs-bottom {
    display: flex;
    justify-content: space-between;
    gap: var(--sp-3);
  }
  .selftest,
  .scrub {
    display: flex;
    gap: var(--sp-2);
    align-items: center;
    flex-wrap: wrap;
    margin-top: var(--sp-3);
    padding-top: var(--sp-2);
    border-top: 1px solid var(--line);
  }
  .scrub {
    border-top: 0;
    margin-top: var(--sp-1);
    padding-top: 0;
  }
  .btrfs {
    margin: 0;
  }
  @container (max-width: 600px) {
    .disks {
      grid-template-columns: 1fr;
    }
  }
</style>
