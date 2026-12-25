<script>
  // Horizontal usage bar; colour follows the level (ok / warn / danger).
  let { value = 0, max = 100, label = '', level = '', size = 'md' } = $props();
  const p = $derived(max > 0 ? Math.max(0, Math.min(100, (100 * value) / max)) : 0);
  const lv = $derived(level || (p >= 95 ? 'danger' : p >= 85 ? 'warn' : 'ok'));
</script>

<div
  class="meter {size} {lv}"
  role="meter"
  aria-label={label}
  aria-valuemin="0"
  aria-valuemax={max}
  aria-valuenow={value}
  aria-valuetext={`${Math.round(p)} %`}
>
  <span style:width={p + '%'}></span>
</div>

<style>
  .meter {
    position: relative;
    height: 8px;
    border-radius: 999px;
    background: var(--flaeche-3);
    overflow: hidden;
  }
  .meter.sm {
    height: 5px;
  }
  .meter.lg {
    height: 12px;
  }
  span {
    position: absolute;
    inset: 0 auto 0 0;
    border-radius: inherit;
    background: var(--text-2);
    transition: width var(--bew-lang) var(--kurve-aus);
  }
  .warn span {
    background: var(--leuchte-bernstein);
  }
  .danger span {
    background: var(--leuchte-rot);
  }
</style>
