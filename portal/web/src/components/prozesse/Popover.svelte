<script>
  // Button with a small panel below it; closes on Escape and outside clicks.
  let { label, icon = null, titel = '', children, rechts = false, aktiv = false } = $props();
  let offen = $state(false);
  let wurzel = $state();
  function aussen(e) {
    if (offen && wurzel && !wurzel.contains(e.target)) offen = false;
  }
</script>

<svelte:window onpointerdown={aussen} />

<span class="pop" bind:this={wurzel} onkeydown={(e) => e.key === 'Escape' && offen && ((offen = false), e.stopPropagation())}>
  <button class="btn small" class:aktiv type="button" aria-haspopup="true" aria-expanded={offen} title={titel} onclick={() => (offen = !offen)}>{#if icon}{@render icon()}{/if}{label}</button>
  {#if offen}
    <div class="panel" class:rechts role="group" aria-label={label}>{@render children()}</div>
  {/if}
</span>

<style>
  .pop {
    position: relative;
    display: inline-block;
  }
  .btn.aktiv {
    border-color: var(--taste);
    background: var(--taste-weich);
  }
  .panel {
    position: absolute;
    z-index: 30;
    top: calc(100% + 6px);
    left: 0;
    min-width: 220px;
    padding: 10px;
    border: 1px solid var(--linie-2);
    border-radius: 12px;
    background: var(--flaeche);
    box-shadow: var(--tiefe-2);
    display: grid;
    gap: 6px;
  }
  .panel.rechts {
    left: auto;
    right: 0;
  }
</style>
