<script>
  // Context menu of the explorer: opens at the pointer (or the focused
  // entry), stays inside the window, arrow keys move, Enter runs, Esc closes.
  import { tick } from 'svelte';

  let { x, y, punkte, label = '', onclose } = $props();
  let el = $state();
  let pos = $state({ x: 0, y: 0 });

  $effect(() => {
    if (!el) return;
    const r = el.getBoundingClientRect();
    pos = { x: Math.max(4, Math.min(x, innerWidth - r.width - 4)), y: Math.max(4, Math.min(y, innerHeight - r.height - 4)) };
    tick().then(() => el?.querySelector('button:not(:disabled)')?.focus());
  });
  $effect(() => {
    const weg = (e) => {
      if (el && !el.contains(e.target)) onclose();
    };
    const zu = () => onclose();
    addEventListener('pointerdown', weg, true);
    addEventListener('blur', zu);
    addEventListener('resize', zu);
    return () => {
      removeEventListener('pointerdown', weg, true);
      removeEventListener('blur', zu);
      removeEventListener('resize', zu);
    };
  });

  function taste(e) {
    const knoepfe = [...el.querySelectorAll('button:not(:disabled)')];
    const i = knoepfe.indexOf(document.activeElement);
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      const n = knoepfe.length;
      knoepfe[(i + (e.key === 'ArrowDown' ? 1 : n - 1) + n) % n]?.focus();
    } else if (e.key === 'Home' || e.key === 'End') {
      e.preventDefault();
      knoepfe[e.key === 'Home' ? 0 : knoepfe.length - 1]?.focus();
    } else if (e.key === 'Escape' || e.key === 'Tab') {
      e.preventDefault();
      onclose(true);
    }
  }
  // Inside a desktop window a transformed ancestor makes position:fixed relative to the window
  // (the menu then sat beside the pointer and was clipped): move it to <body>.
  function nachBody(node) {
    document.body.appendChild(node);
    return { destroy: () => node.remove() };
  }
  function waehle(p) {
    onclose(true);
    p.aktion();
  }
</script>

<div class="menue" use:nachBody bind:this={el} role="menu" aria-label={label} tabindex="-1" style:left="{pos.x}px" style:top="{pos.y}px" onkeydown={taste} oncontextmenu={(e) => e.preventDefault()}>
  {#each punkte as p, i (i)}
    {#if p.trenner}
      <div class="trenner" role="separator"></div>
    {:else}
      {@const S = p.icon}
      <button type="button" role="menuitem" class:gefahr={p.gefahr} disabled={p.aus} onclick={() => waehle(p)}>
        <span class="ic">{#if S}<S size={15} aria-hidden="true" />{/if}</span>
        <span class="lbl">{p.label}</span>
        {#if p.kurz}<kbd>{p.kurz}</kbd>{/if}
      </button>
    {/if}
  {/each}
</div>

<style>
  .menue {
    position: fixed;
    z-index: 2000;
    min-width: 220px;
    max-width: 320px;
    padding: 5px;
    border: 1px solid var(--linie-2);
    border-radius: var(--r-ebene);
    background: var(--flaeche);
    box-shadow: var(--tiefe-3);
    outline: none;
  }
  button {
    display: flex;
    align-items: center;
    gap: 10px;
    width: 100%;
    min-height: 32px;
    padding: 0 10px;
    border: 0;
    border-radius: 7px;
    background: none;
    color: var(--text);
    font: inherit;
    font-size: var(--t-sm);
    text-align: left;
    cursor: pointer;
  }
  button:hover,
  button:focus-visible {
    background: var(--taste-weich);
    outline: none;
  }
  button:disabled {
    opacity: 0.45;
    cursor: default;
    background: none;
  }
  button.gefahr {
    color: var(--fehler-text);
  }
  .ic {
    display: grid;
    place-items: center;
    width: 16px;
    color: var(--text-3);
  }
  .gefahr .ic {
    color: inherit;
  }
  .lbl {
    flex: 1;
  }
  kbd {
    font-size: var(--t-xs);
    color: var(--text-3);
    background: none;
    border: 0;
    padding: 0;
  }
  .trenner {
    height: 1px;
    margin: 4px 6px;
    background: var(--linie);
  }
  @media (pointer: coarse) {
    button {
      min-height: 42px;
    }
  }
</style>
