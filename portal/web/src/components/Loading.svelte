<script>
  import { t } from '../lib/i18n.svelte.js';
  let { rows = 3 } = $props();
</script>

<div class="loading" aria-busy="true" aria-live="polite">
  <span class="sr-only">{t('common.loading')}</span>
  {#each Array(rows) as _, i (i)}
    <div class="bar" style:width={`${90 - i * 17}%`}></div>
  {/each}
</div>

<style>
  .loading {
    display: grid;
    gap: 10px;
    padding: var(--sp-2) 0;
  }
  .bar {
    height: 12px;
    border-radius: 6px;
    background: linear-gradient(90deg, var(--surface-3), var(--surface-2), var(--surface-3));
    background-size: 200% 100%;
    animation: shimmer 1.4s linear infinite;
  }
  @keyframes shimmer {
    to {
      background-position: -200% 0;
    }
  }
</style>
