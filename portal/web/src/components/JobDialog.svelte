<script>
  // Live output of a background job (SSE /api/jobs/{id}/events).
  import Dialog from './Dialog.svelte';
  import Icon from './Icon.svelte';
  import Fortschritt from './Fortschritt.svelte';
  import { jobView, refreshJobs } from '../lib/jobs.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { toast } from '../lib/state.svelte.js';

  let lines = $state([]);
  let job = $state(null);
  let box = $state();
  let follow = $state(true);
  let logOffen = $state(false);

  $effect(() => {
    if (!jobView.open || !jobView.id) return;
    lines = [];
    job = null;
    logOffen = false;
    const es = new EventSource(`/api/jobs/${encodeURIComponent(jobView.id)}/events`);
    es.addEventListener('lines', (e) => {
      const d = JSON.parse(e.data);
      lines = [...lines, ...d.lines.filter((l) => !l.startsWith('##step ') && !l.startsWith('##schritt '))].slice(-5000);
      if (follow) queueMicrotask(() => box && (box.scrollTop = box.scrollHeight));
    });
    es.addEventListener('job', (e) => (job = JSON.parse(e.data)));
    es.addEventListener('done', (e) => {
      const d = JSON.parse(e.data);
      if (d.state) job = d;
      es.close();
      refreshJobs();
    });
    es.onerror = () => es.close();
    return () => es.close();
  });

  function onscroll() {
    if (!box) return;
    follow = box.scrollTop + box.clientHeight >= box.scrollHeight - 30;
  }
  async function copy() {
    try {
      await navigator.clipboard.writeText(lines.join('\n'));
      toast(t('common.copied'));
    } catch {}
  }
  const stateCls = $derived(job?.state === 'ok' ? 'ok' : job?.state === 'failed' ? 'danger' : 'info');
  // failed: the log opens by itself, the reason is in it
  $effect(() => {
    if (job?.state === 'failed') logOffen = true;
  });
  const letzte = $derived([...lines].reverse().find((l) => l.trim() && !l.startsWith('$ ')) || '');
  const dauer = $derived(job ? Math.max(0, (job.ended || Math.floor(Date.now() / 1000)) - job.started) : 0);
</script>

<Dialog bind:open={jobView.open} wide title={jobView.title || job?.title || t('job.title')}>
  {#snippet headerExtra()}
    {#if job}
      <span class="badge {stateCls}" role="status">
        {#if job.state === 'running'}<span class="spin" aria-hidden="true"></span>{/if}
        {t('job.state.' + job.state)}
      </span>
    {/if}
  {/snippet}
  {#if job}
    <div class="stand">
      <Fortschritt {job} kompakt={false} />
      <p class="meta small muted">
        {#if job.state === 'running'}{t('job.laeuft', { s: dauer })}{:else if job.state === 'ok'}{t('job.fertigIn', { s: dauer })}{:else}{t('job.fehlgeschlagen')}{/if}
        {#if job.state === 'running' && letzte}<span class="letzte" title={letzte}>· {letzte}</span>{/if}
      </p>
    </div>
  {:else}
    <p class="muted">{t('job.waiting')}</p>
  {/if}
  {#if job?.state === 'failed' && job.error}<p class="err small">{job.error}</p>{/if}
  <details class="protokoll" bind:open={logOffen}>
    <summary>{t('job.protokoll')}<span class="num muted"> · {t('job.zeilen', { n: lines.length })}</span></summary>
    <!-- Scrollable output must be reachable by keyboard (WCAG 2.1.1). -->
    <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
    <pre class="log" bind:this={box} {onscroll} tabindex="0" aria-live="off" aria-label={t('job.output')}>{lines.join('\n') || t('job.waiting')}</pre>
  </details>
  {#snippet footer()}
    <span class="small muted grow">{t('job.background')}</span>
    <button class="btn" type="button" onclick={copy}><Icon name="copy" size={15} />{t('common.copy')}</button>
    <button class="btn primary" type="button" onclick={() => (jobView.open = false)}>{t('common.close')}</button>
  {/snippet}
</Dialog>

<style>
  .stand {
    display: grid;
    gap: var(--sp-2);
    padding: var(--sp-3) 0;
  }
  .meta {
    margin: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .letzte {
    font-family: var(--schrift-code);
  }
  .protokoll {
    margin-top: var(--sp-2);
  }
  .protokoll summary {
    cursor: pointer;
    font-size: var(--t-sm);
    padding: var(--sp-1) 0;
  }
  .log {
    margin: var(--sp-2) 0 0;
    height: min(46vh, 420px);
    overflow: auto;
    padding: var(--sp-3);
    background: #0f1318;
    color: #d7dee6;
    border-radius: var(--r-sm);
    font-size: 12.5px;
    line-height: 1.45;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .err {
    color: var(--danger);
    margin: var(--sp-2) 0 0;
  }
  .grow {
    flex: 1;
    align-self: center;
  }
  .spin {
    width: 10px;
    height: 10px;
    border-radius: 50%;
    border: 2px solid currentColor;
    border-right-color: transparent;
    animation: spin 0.8s linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
</style>
