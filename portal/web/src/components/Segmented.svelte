<script>
  // Small radio group rendered as segmented buttons.
  let { value = $bindable(''), options = [], label = '', size = 'md', onchange = null } = $props();
</script>

<div class="seg {size}" role="radiogroup" aria-label={label}>
  {#each options as [v, text, cls] (v)}
    <button type="button" role="radio" aria-checked={value === v} class={value === v ? cls || '' : ''}
      onclick={() => {
        value = v;
        onchange?.(v);
      }}>{text}</button>
  {/each}
</div>

<style>
  .seg {
    display: inline-flex;
    flex-wrap: wrap;
    gap: 2px;
    padding: 3px;
    border-radius: 10px;
    background: var(--flaeche-3);
  }
  button {
    min-height: 30px;
    padding: 0 12px;
    border: 0;
    border-radius: 7px;
    background: none;
    color: var(--text-2);
    font: inherit;
    font-size: 0.8125rem;
    font-weight: 560;
    cursor: pointer;
    white-space: nowrap;
  }
  .sm button {
    min-height: 26px;
    padding: 0 9px;
    font-size: var(--t-xs);
  }
  button:hover {
    color: var(--text);
  }
  button[aria-checked='true'] {
    background: var(--flaeche);
    color: var(--text);
    box-shadow: var(--tiefe-1);
  }
  button[aria-checked='true'].danger {
    color: var(--fehler-text);
  }
  button[aria-checked='true'].ok {
    color: var(--ok-text);
  }
</style>
