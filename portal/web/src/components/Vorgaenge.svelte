<script>
  // The jobs tray: running jobs with the tail of their live output, then what
  // finished in the last 24 hours. Opened from the top bar.
  import { jobsState, openJob, refreshJobs } from '../lib/jobs.svelte.js';
  import { api } from '../lib/api.js';
  import { t } from '../lib/i18n.svelte.js';
  import { duration, uhrzeit } from '../lib/format.js';

  let { open = $bindable(false) } = $props();
  let schwanz = $state({});

  const laufend = $derived(jobsState.list.filter((j) => j.state === 'running'));
  const fertig = $derived(
    jobsState.list.filter((j) => j.state !== 'running' && Date.now() / 1000 - (j.ended || j.started) < 86400).slice(0, 6),
  );

  async function nachladen() {
    for (const j of laufend) {
      try {
        const from = Math.max(0, (j.lines || 0) - 5);
        const d = await api(`/api/jobs/${encodeURIComponent(j.id)}?from=${from}`);
        schwanz = { ...schwanz, [j.id]: (d.lines || []).slice(-5) };
      } catch {}
    }
  }
  $effect(() => {
    if (!open) return;
    refreshJobs().then(nachladen);
    const iv = setInterval(() => refreshJobs().then(nachladen), 3000);
    return () => clearInterval(iv);
  });
</script>

{#if open}
  <div class="aufklapper" id="vorgaenge" role="dialog" aria-label={t('jobs.title')}>
    <div class="kopf">
      <h2>{t('jobs.title')}</h2>
      <a class="textlink" href="/logs?tab=jobs" onclick={() => (open = false)}>{t('jobs.all')}</a>
    </div>
    {#if !laufend.length}
      <p class="leer">{t('jobs.none')}</p>
    {/if}
    {#each laufend as j (j.id)}
      <div class="vorgang">
        <div class="vorgang-kopf">
          <span class="led blau pulsieren" aria-hidden="true"></span>
          <span class="titel">{j.title}</span>
          <button class="btn small ghost" type="button" onclick={() => { open = false; openJob({ job: j.id }, j.title); }}>{t('jobs.live')}</button>
        </div>
        <div class="meta num"><span>{j.user || ''}</span><span>{t('jobs.since', { d: duration(Date.now() / 1000 - j.started) })}</span></div>
        <div class="fortschritt laeuft" role="progressbar" aria-label={j.title} aria-busy="true"><i></i></div>
        {#if schwanz[j.id]?.length}
          <pre class="protokoll-fenster" aria-label={t('jobs.output')}>{schwanz[j.id].join('\n')}</pre>
        {/if}
      </div>
    {/each}
    {#if fertig.length}
      <h3 class="erledigt-kopf">{t('jobs.done24')}</h3>
      {#each fertig as j (j.id)}
        <button class="erledigt" type="button" onclick={() => { open = false; openJob({ job: j.id }, j.title); }}>
          <span class="led {j.state === 'ok' ? 'ok' : 'fehler'}" aria-hidden="true"></span>
          <span>{j.title}</span>
          <time class="num">{uhrzeit(j.ended || j.started)}</time>
        </button>
      {/each}
    {/if}
  </div>
{/if}

<style>
  .aufklapper {
    position: fixed;
    top: calc(var(--kopf-hoehe) - 4px);
    right: 24px;
    z-index: 45;
    width: min(440px, calc(100vw - 16px));
    max-height: calc(100dvh - 90px);
    overflow: auto;
    padding-bottom: var(--a-3);
    background: var(--flaeche);
    border: 1px solid var(--linie);
    border-radius: var(--r-ebene);
    box-shadow: var(--tiefe-2);
  }
  @media (prefers-reduced-motion: no-preference) {
    .aufklapper {
      animation: rein var(--bew-mittel) var(--kurve-aus);
    }
  }
  @keyframes rein {
    from {
      transform: translateY(-6px);
      opacity: 0;
    }
  }
  .kopf {
    display: flex;
    align-items: center;
    padding: var(--a-4) var(--a-5) var(--a-3);
  }
  h2 {
    font-stretch: 106%;
    font-size: 1.0625rem;
  }
  .kopf .textlink {
    margin-left: auto;
  }
  .leer {
    padding: 0 var(--a-5);
    color: var(--text-2);
  }
  .vorgang {
    display: grid;
    gap: 10px;
    padding: var(--a-4) var(--a-5);
    border-top: 1px solid var(--linie);
  }
  .vorgang-kopf {
    display: grid;
    grid-template-columns: auto 1fr auto;
    align-items: center;
    gap: 12px;
  }
  .titel {
    font-weight: 600;
  }
  .meta {
    display: flex;
    justify-content: space-between;
    font-size: var(--t-sm);
    color: var(--text-3);
  }
  .fortschritt i {
    width: 40%;
  }
  @media (prefers-reduced-motion: no-preference) {
    .fortschritt.laeuft i {
      animation: wandern 1.6s var(--kurve-aus) infinite;
    }
  }
  @keyframes wandern {
    from {
      transform: translateX(-100%);
    }
    to {
      transform: translateX(260%);
    }
  }
  .protokoll-fenster {
    margin: 0;
    padding: 10px 12px;
    max-height: 132px;
    overflow: auto;
    border-radius: 10px;
    background: var(--gehaeuse-3);
    color: #c9d0d7;
    font: 12px/1.55 var(--schrift-code);
    white-space: pre-wrap;
    word-break: break-all;
  }
  .erledigt-kopf {
    padding: var(--a-4) var(--a-5) var(--a-2);
    border-top: 1px solid var(--linie);
    font-size: 0.9375rem;
  }
  .erledigt {
    display: grid;
    grid-template-columns: auto 1fr auto;
    gap: 12px;
    align-items: center;
    width: 100%;
    padding: 8px var(--a-5);
    border: 0;
    background: none;
    color: var(--text);
    text-align: left;
    font-size: 0.875rem;
    cursor: pointer;
  }
  .erledigt:hover {
    background: var(--flaeche-2);
  }
  time {
    font-size: var(--t-sm);
    color: var(--text-3);
  }
  @media (max-width: 1023px) {
    .aufklapper {
      right: 8px;
    }
  }
</style>
