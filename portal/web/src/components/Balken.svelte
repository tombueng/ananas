<script>
  // Bar chart as plain SVG: one group per category, one bar per series, value
  // axis, values under the pointer and with the arrow keys, categories can be
  // marked (e.g. a failed run).
  // reihen: [{ name, values, farbe: '--kurve-1' }]
  import { teilung, taste } from '../lib/achse.js';
  import { tc } from '../lib/texte-chronik.js';

  let { namen = [], titel = namen, reihen = [], format = (v) => String(v), achse = format, label = '', hoehe = 200, marken = [], zusatz = null, ganz = false } = $props();

  let breite = $state(0);
  let cursor = $state(-1);
  const links = 58;
  const unten = 22;
  const oben = 10;
  const rechts = 4;

  const n = $derived(namen.length);
  const skala = $derived.by(() => {
    let m = 0;
    for (const r of reihen) for (const v of r.values) if (v > m) m = v;
    return teilung(ganz ? Math.max(m, 4) : m);
  });
  const w = $derived(Math.max(0, breite - links - rechts));
  const h = $derived(hoehe - oben - unten);
  const band = $derived(n ? w / n : 0);
  const luecke = $derived(Math.min(band * 0.28, 10));
  const bb = $derived(Math.max(1, (band - luecke) / Math.max(1, reihen.length)));
  const py = (v) => oben + h - (v / skala.hoch) * h;
  // every k-th category gets a label so that they do not overlap
  const jeder = $derived(Math.max(1, Math.ceil(n / Math.max(2, Math.floor(w / 62)))));

  function zeigen(e) {
    const x = e.clientX - e.currentTarget.getBoundingClientRect().left - links;
    cursor = x >= 0 && x < w && band ? Math.floor(x / band) : -1;
  }
  function tasten(e) {
    const i = taste(e.key, cursor, n);
    if (i == null) return;
    if (e.key === 'Escape' && cursor < 0) return;
    e.preventDefault();
    e.stopPropagation();
    cursor = i;
  }
  const text = (i) =>
    `${titel[i]}: ${reihen.map((r) => `${r.name} ${format(r.values[i] ?? 0)}`).join(', ')}${zusatz?.(i) ? ', ' + zusatz(i) : ''}`;
</script>

<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions (Werte mit den Pfeiltasten lesen) -->
<div class="balkenbild" bind:clientWidth={breite} style:height={hoehe + 'px'} tabindex="0" role="group" aria-label={`${label}. ${tc('d.hilfe')}`} onkeydown={tasten} onblur={() => (cursor = -1)}>
  {#if breite && n}
    <svg width={breite} height={hoehe} aria-hidden="true" onpointermove={zeigen} onpointerdown={zeigen} onpointerleave={() => (cursor = -1)}>
      {#each skala.werte as v (v)}
        <line class="raster" x1={links} x2={links + w} y1={py(v)} y2={py(v)} />
        <text class="y" x={links - 8} y={py(v) + 4}>{achse(v)}</text>
      {/each}
      {#if cursor >= 0}<rect class="wahl" x={links + cursor * band} y={oben} width={band} height={h} />{/if}
      {#each namen as name, i (i)}
        {#each reihen as r, k (k)}
          {#if r.values[i] > 0}
            <rect x={links + i * band + luecke / 2 + k * bb} y={Math.min(py(r.values[i]), oben + h - 1.5)} width={Math.max(1, bb - (bb > 4 ? 1 : 0))} height={Math.max(1.5, (r.values[i] / skala.hoch) * h)} fill={`var(${r.farbe || '--kurve-1'})`} />
          {/if}
        {/each}
        {#if marken[i]}<path class="marke" d={`M${links + (i + 0.5) * band} ${oben - 7}l4.5 8h-9z`} />{/if}
        {#if (n - 1 - i) % jeder === 0}<text class="x" x={links + (i + 0.5) * band} y={hoehe - 6} text-anchor={i === n - 1 && band < 40 ? 'end' : 'middle'}>{name}</text>{/if}
      {/each}
    </svg>
    {#if cursor >= 0}
      <div class="tipp" aria-hidden="true" style:left={Math.max(0, Math.min(links + (cursor + 1) * band + 6, breite - 190)) + 'px'}>
        <b>{titel[cursor]}</b>
        {#each reihen as r, k (k)}<span><i style:background={`var(${r.farbe || '--kurve-1'})`}></i>{r.name}: {format(r.values[cursor] ?? 0)}</span>{/each}
        {#if zusatz?.(cursor)}<span>{zusatz(cursor)}</span>{/if}
      </div>
    {/if}
  {/if}
  <span class="sr-only" aria-live="polite">{cursor >= 0 && cursor < n ? text(cursor) : ''}</span>
</div>

<style>
  .balkenbild {
    position: relative;
    width: 100%;
    min-width: 0;
  }
  svg {
    display: block;
    overflow: visible;
    touch-action: pan-y;
  }
  .raster {
    stroke: var(--kurve-raster);
  }
  .wahl {
    fill: var(--text-3);
    fill-opacity: 0.14;
  }
  .marke {
    fill: var(--fehler-text);
  }
  text {
    font: 12px var(--schrift);
    fill: var(--text-3);
    font-variant-numeric: tabular-nums;
  }
  .y {
    text-anchor: end;
  }
  .tipp {
    position: absolute;
    top: 0;
    z-index: 2;
    display: grid;
    gap: 2px;
    width: 184px;
    padding: 8px 10px;
    border-radius: 10px;
    background: var(--flaeche);
    border: 1px solid var(--linie);
    box-shadow: var(--tiefe-2);
    font-size: var(--t-sm);
    font-variant-numeric: tabular-nums;
    pointer-events: none;
  }
  .tipp span {
    display: flex;
    align-items: center;
    gap: 6px;
    color: var(--text-2);
  }
  .tipp i {
    flex: none;
    width: 10px;
    height: 8px;
    border-radius: 2px;
  }
</style>
