<script>
  import Icon from './Icon.svelte';
  import { jobsState, refreshJobs, openJob } from '../lib/jobs.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { dateTime, duration } from '../lib/format.js';

  refreshJobs();
  $effect(() => {
    const iv = setInterval(refreshJobs, 4000);
    return () => clearInterval(iv);
  });
  const cls = (s) => (s === 'ok' ? 'ok' : s === 'failed' ? 'danger' : 'info');
</script>

{#if !jobsState.list.length}
  <p class="muted">{t('job.none')}</p>
{:else}
  <div class="panel wrap">
    <table class="table">
      <thead><tr><th>{t('job.what')}</th><th>{t('audit.user')}</th><th>{t('job.started')}</th><th>{t('job.duration')}</th><th>{t('audit.result')}</th><th></th></tr></thead>
      <tbody>
        {#each jobsState.list as j (j.id)}
          <tr>
            <td><strong>{j.title}</strong><span class="muted small block">{j.kind}</span></td>
            <td class="small">{j.user || '–'}</td>
            <td class="small num">{dateTime(j.started)}</td>
            <td class="small num">{duration((j.ended || Date.now() / 1000) - j.started)}</td>
            <td><span class="badge {cls(j.state)}">{t('job.state.' + j.state)}</span></td>
            <td><button class="btn small" type="button" onclick={() => openJob({ job: j.id }, j.title)}><Icon name="logs" size={14} />{t('job.show')}</button></td>
          </tr>
        {/each}
      </tbody>
    </table>
  </div>
  <p class="muted small">{t('job.note')}</p>
{/if}

<style>
  .wrap {
    overflow-x: auto;
    padding: var(--sp-2) var(--sp-3);
  }
  .block {
    display: block;
  }
</style>
