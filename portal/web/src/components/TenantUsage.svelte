<script>
  // Storage of the own tenant: used / limit with a bar. Says honestly when the limit is stored but not
  // enforced (disk quotas off on this device). Data: GET /api/tenant/usage (the numbers of the own tenant only).
  import Meter from './Meter.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { ibytes, num } from '../lib/format.js';
  import { tt } from '../lib/texte-tenants.js';

  let { compact = false } = $props();
  const res = resource('/api/tenant/usage');
  const q = $derived(res.data?.quota);
  const known = $derived(q?.used_known);
  const hint = $derived.by(() => {
    if (!q) return '';
    if (q.state === 'full') return tt('q.full');
    if (q.state === 'warn') return tt('q.warn', { p: num(q.percent, 0) });
    if (q.disk_gb > 0 && !q.enforced) {
      if (q.reason === 'quota_disabled') return tt('q.notenforced', { n: q.disk_gb });
      if (q.reason === 'no_data') return tt('q.nodata', { n: q.disk_gb });
      return tt('q.notsub', { n: q.disk_gb });
    }
    if (q.mismatch) return tt('q.mismatch', { n: q.disk_gb });
    if (q.rescan) return tt('q.rescan');
    return '';
  });
</script>

{#if q}
  <div class="speicher" class:compact data-state={q.state}>
    <div class="kopf">
      <span class="leise small">{tt('q.title')}</span>
      <b class="num">
        {#if known && q.limit}{tt('q.of', { u: ibytes(q.used), l: ibytes(q.limit) })}
        {:else if known}{tt('q.used', { u: ibytes(q.used) })}
        {:else if q.disk_gb}{q.disk_gb} GB
        {:else}{tt('q.nolimit')}{/if}
      </b>
    </div>
    {#if known && q.limit}
      <Meter value={q.used} max={q.limit} label={tt('q.title')} level={q.state === 'full' ? 'danger' : q.state === 'warn' ? 'warn' : 'ok'} size="sm" />
    {/if}
    {#if hint}<span class="hinweis-klein" class:warn={q.state === 'warn' || q.state === 'full'} role="note">{hint}</span>{/if}
    {#if !known && !q.disk_gb && !hint}<span class="leise small">{tt('q.unknown')}</span>{/if}
  </div>
{/if}

<style>
  .speicher {
    display: grid;
    gap: 4px;
    min-width: 0;
  }
  .kopf {
    display: flex;
    flex-direction: column;
  }
  .compact .kopf {
    flex-direction: row;
    gap: 8px;
    align-items: baseline;
  }
  .hinweis-klein {
    font-size: var(--t-sm, 0.8125rem);
    color: var(--text-2);
  }
  .hinweis-klein.warn {
    color: var(--warn, #b7791f);
    font-weight: 560;
  }
</style>
