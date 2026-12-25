<script>
  import { icons } from '../lib/icons.js';
  let { name, size = 18, strokeWidth = 1.9, label = '' } = $props();
  const Cmp = $derived(icons[name] || icons.app);
</script>

{#if label}
  <Cmp {size} {strokeWidth} aria-label={label} role="img" />
{:else}
  <Cmp {size} {strokeWidth} aria-hidden="true" focusable="false" />
{/if}
