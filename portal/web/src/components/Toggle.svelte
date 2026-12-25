<script>
  // Switch with a visible label; role=switch for screen readers.
  let { checked = $bindable(false), label, hint = '', disabled = false, onchange = null } = $props();
  const id = 'sw-' + Math.random().toString(36).slice(2, 8);
</script>

<div class="toggle" class:disabled>
  <button {id} type="button" role="switch" aria-checked={checked} aria-labelledby={id + '-l'} aria-describedby={hint ? id + '-h' : undefined} {disabled}
    onclick={() => {
      checked = !checked;
      onchange?.(checked);
    }}>
    <span class="knob"></span>
  </button>
  <label for={id}>
    <span class="l" id={id + '-l'}>{label}</span>
    {#if hint}<span class="h" id={id + '-h'}>{hint}</span>{/if}
  </label>
</div>

<style>
  .toggle {
    display: flex;
    gap: var(--a-3);
    align-items: flex-start;
  }
  button {
    position: relative;
    flex: none;
    width: 42px;
    height: 26px;
    border-radius: 13px;
    border: 0;
    background: var(--linie-2);
    cursor: pointer;
    padding: 0;
    transition: background var(--bew-mittel) var(--kurve-aus);
  }
  button[aria-checked='true'] {
    background: var(--taste);
  }
  .knob {
    position: absolute;
    top: 3px;
    left: 3px;
    width: 20px;
    height: 20px;
    border-radius: 50%;
    background: #fff;
    box-shadow: 0 1px 3px rgba(0, 0, 0, 0.3);
    transition: transform var(--bew-mittel) var(--kurve-aus);
  }
  button[aria-checked='true'] .knob {
    transform: translateX(16px);
  }
  :global(:root[data-theme='dark']) button[aria-checked='true'] .knob {
    background: var(--taste-text);
  }
  label {
    display: grid;
    gap: 2px;
    cursor: pointer;
    padding-top: 2px;
  }
  .l {
    font-weight: 600;
    font-size: 0.9375rem;
  }
  .h {
    font-size: var(--t-sm);
    color: var(--text-3);
  }
  .disabled {
    opacity: 0.5;
  }
</style>
