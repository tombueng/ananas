<script>
  // App icon from the catalogue (SVG served by the portal); apps without one
  // or a failed load get a tile with the first letter.
  let { id, name = '', size = 36 } = $props();
  let failed = $state(false);
</script>

{#if failed}
  <span class="kachel" style:width="{size}px" style:height="{size}px" style:font-size="{Math.round(size * 0.5)}px" aria-hidden="true">{(name || id).charAt(0).toUpperCase()}</span>
{:else}
  <img src="/api/catalog/{encodeURIComponent(id)}/icon" alt="" width={size} height={size} loading="lazy" decoding="async" onerror={() => (failed = true)} />
{/if}

<style>
  img {
    display: block;
    object-fit: contain;
    flex: none;
  }
  .kachel {
    display: grid;
    place-items: center;
    flex: none;
    border-radius: 10px;
    background: var(--flaeche-3);
    color: var(--text-2);
    font-weight: 600;
  }
</style>
