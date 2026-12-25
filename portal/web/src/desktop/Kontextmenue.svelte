<script>
  // Context menu at the pointer (ui.menue = {x, y, items: [{label, icon, run}]}).
  // Arrow keys move, Enter runs, Escape closes.
  import Icon from '../components/Icon.svelte';
  import { ui } from './desktop.svelte.js';

  let el = $state();
  const m = $derived(ui.menue);
  const pos = $derived.by(() => {
    if (!m) return { x: 0, y: 0 };
    const w = 260;
    const h = m.items.length * 36 + 12;
    return { x: Math.min(m.x, innerWidth - w - 8), y: Math.min(m.y, innerHeight - h - 8) };
  });

  $effect(() => {
    if (m && el) queueMicrotask(() => el?.querySelector('button')?.focus());
  });

  function zu() {
    ui.menue = null;
  }
  function run(it) {
    zu();
    it.run();
  }
  function tasten(e) {
    const knoepfe = [...el.querySelectorAll('button')];
    const i = knoepfe.indexOf(document.activeElement);
    if (e.key === 'Escape') zu();
    else if (e.key === 'ArrowDown') knoepfe[(i + 1) % knoepfe.length]?.focus();
    else if (e.key === 'ArrowUp') knoepfe[(i - 1 + knoepfe.length) % knoepfe.length]?.focus();
    else return;
    e.preventDefault();
  }
</script>

{#if m}
  <button class="grund" type="button" tabindex="-1" aria-hidden="true" onclick={zu} oncontextmenu={(e) => (e.preventDefault(), zu())}></button>
  <div class="menue" role="menu" tabindex="-1" bind:this={el} style:left="{pos.x}px" style:top="{pos.y}px" onkeydown={tasten}>
    {#each m.items as it, i (i)}
      {#if it.trenner}
        <hr />
      {:else}
        <button type="button" role="menuitem" onclick={() => run(it)}>
          <Icon name={it.icon || 'app'} size={16} />{it.label}
        </button>
      {/if}
    {/each}
  </div>
{/if}

<style>
  .grund {
    position: fixed;
    inset: 0;
    z-index: 9000;
    border: 0;
    background: transparent;
  }
  .menue {
    position: fixed;
    z-index: 9001;
    width: 260px;
    padding: 6px;
    background: var(--flaeche);
    border: 1px solid var(--linie-2);
    border-radius: 12px;
    box-shadow: var(--tiefe-3);
  }
  button[role='menuitem'] {
    display: flex;
    align-items: center;
    gap: 10px;
    width: 100%;
    min-height: 34px;
    padding: 0 10px;
    border: 0;
    border-radius: 8px;
    background: none;
    color: var(--text);
    font: inherit;
    font-size: var(--t-sm);
    text-align: left;
    cursor: pointer;
  }
  button[role='menuitem']:hover,
  button[role='menuitem']:focus-visible {
    background: var(--taste-weich);
    outline: none;
  }
  hr {
    margin: 4px 6px;
    border: 0;
    border-top: 1px solid var(--linie);
  }
</style>
