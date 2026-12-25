<script>
  // The history service cannot be used: say why and what helps (no error).
  import EmptyState from './EmptyState.svelte';
  import { tc } from '../lib/texte-chronik.js';
  let { grund = 'missing', folge = '' } = $props();
  const gruende = ['off', 'missing', 'denied', 'unreachable'];
</script>

<div class="fehlt" role="status">
  <EmptyState icon="info" title={tc('fehlt.titel')} detail={tc('fehlt.' + (gruende.includes(grund) ? grund : 'unreachable'))}>
    {#if folge}<p>{folge}</p>{/if}
  </EmptyState>
</div>

<style>
  .fehlt {
    overflow-wrap: anywhere;
  }
  p {
    margin: 0;
    color: var(--text-2);
  }
</style>
