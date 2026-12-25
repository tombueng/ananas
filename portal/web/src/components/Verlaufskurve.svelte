<script>
  // History chart as plain SVG: one line per series, gaps where nothing was measured,
  // optional limit line (value or per-point `grenzen`), cursor read-out by pointer or arrow keys.
  // reihen: [{ name, values, farbe: '--kurve-cpu' (token), flaeche, strich, spitzen }]
  // warnung: value from which the line is drawn in the warning colour.
  import { locale } from '../lib/i18n.svelte.js';
  import { teilung, taste } from '../lib/achse.js';
  import { tc } from '../lib/texte-chronik.js';

  let { zeiten = [], reihen = [], max = null, hoehe = 180, format = (v) => String(v), label = '', grenze = null, grenzen = null, basis = 10, warnung = null } = $props();

  let breite = $state(0);
  let cursor = $state(-1);
  const links = 56;
  const unten = 22;
  const oben = 8;
  const rechts = 8;

  const n = $derived(zeiten.length);
  const skala = $derived.by(() => {
    if (max != null) return { hoch: max, werte: [0, 0.25, 0.5, 0.75, 1].map((f) => f * max) };
    let m = 0;
    for (const r of reihen) for (const v of r.values) if (v != null && v > m) m = v;
    return teilung(Math.max(m, grenze ?? 0, ...(grenzen || []).filter((g) => g != null), 1), 4, basis);
  });
  const hoch = $derived(skala.hoch);
  const w = $derived(Math.max(0, breite - links - rechts));
  const h = $derived(hoehe - oben - unten);
  const px = (i) => links + (n > 1 ? (i / (n - 1)) * w : 0);
  const py = (v) => oben + h - (Math.min(v, hoch) / hoch) * h;

  function pfad(werte) {
    let d = '';
    let auf = false;
    werte.forEach((v, i) => {
      if (v == null) return (auf = false);
      d += `${auf ? 'L' : 'M'}${px(i).toFixed(1)} ${py(v).toFixed(1)}`;
      auf = true;
    });
    return d;
  }
  // limit as steps: horizontal until the value changes
  function stufen(werte) {
    let d = '';
    let vor = null;
    werte.forEach((v, i) => {
      if (v == null) return (vor = null);
      d += vor == null ? `M${px(i).toFixed(1)} ${py(v).toFixed(1)}` : vor !== v ? `L${px(i).toFixed(1)} ${py(vor).toFixed(1)}L${px(i).toFixed(1)} ${py(v).toFixed(1)}` : '';
      vor = v;
      if (i === werte.length - 1) d += `L${px(i).toFixed(1)} ${py(v).toFixed(1)}`;
    });
    return d;
  }
  // the parts of a line at or above the warning value (own path, drawn over the line); a segment
  // runs between the points where the line crosses the value, so a short peak stays visible
  function ueber(werte) {
    if (warnung == null) return '';
    let d = '';
    let auf = false;
    werte.forEach((v, i) => {
      if (v == null || v < warnung) {
        auf = false;
        return;
      }
      if (!auf) {
        const vor = werte[i - 1];
        if (vor != null && vor < warnung && v > vor) {
          const f = (warnung - vor) / (v - vor);
          d += `M${px(i - 1 + f).toFixed(1)} ${py(warnung).toFixed(1)}L`;
        } else d += 'M';
      } else d += 'L';
      d += `${px(i).toFixed(1)} ${py(v).toFixed(1)}`;
      auf = true;
      const nach = werte[i + 1];
      if (nach != null && nach < warnung) {
        const f = (v - warnung) / (v - nach);
        d += `L${px(i + f).toFixed(1)} ${py(warnung).toFixed(1)}`;
      }
    });
    return d;
  }
  const hochWert = (v) => warnung != null && v != null && v >= warnung;
  function flaeche(werte) {
    // close each connected segment down to the axis
    let d = '';
    let start = -1;
    const zu = (bis) => (d += `L${px(bis).toFixed(1)} ${oben + h}L${px(start).toFixed(1)} ${oben + h}Z`);
    werte.forEach((v, i) => {
      if (v == null) {
        if (start >= 0) zu(i - 1);
        start = -1;
        return;
      }
      d += `${start < 0 ? 'M' : 'L'}${px(i).toFixed(1)} ${py(v).toFixed(1)}`;
      if (start < 0) start = i;
    });
    if (start >= 0) zu(werte.length - 1);
    return d;
  }
  const yTicks = $derived(skala.werte);
  const xTicks = $derived.by(() => {
    if (n < 2 || !w) return [];
    const spanne = zeiten[n - 1] - zeiten[0];
    const fmt = new Intl.DateTimeFormat(locale(), spanne > 100 * 86400 ? { month: 'short', year: '2-digit' } : spanne > 2 * 86400 ? { day: 'numeric', month: 'short' } : { hour: '2-digit', minute: '2-digit' });
    const anzahl = Math.max(2, Math.min(7, Math.floor(w / 110)));
    return Array.from({ length: anzahl }, (_, k) => {
      const i = Math.round((k / (anzahl - 1)) * (n - 1));
      return { i, text: fmt.format(new Date(zeiten[i] * 1000)) };
    });
  });
  const farbe = (r) => `var(${r.farbe || '--kurve-2'})`;

  function bewegen(e) {
    const r = e.currentTarget.getBoundingClientRect();
    const x = e.clientX - r.left - links;
    cursor = n > 1 && x >= 0 && x <= w ? Math.round((x / w) * (n - 1)) : -1;
  }
  const zeitText = (i) => new Date(zeiten[i] * 1000).toLocaleString(locale(), { day: 'numeric', month: 'short', year: zeiten[n - 1] - zeiten[0] > 100 * 86400 ? 'numeric' : undefined, hour: '2-digit', minute: '2-digit' });
  function tasten(e) {
    const i = taste(e.key, cursor, n);
    if (i == null || (e.key === 'Escape' && cursor < 0)) return;
    e.preventDefault();
    e.stopPropagation();
    cursor = i;
  }
  const wert = (r, i) => {
    if (r.values[i] == null) return '–';
    const s = r.spitzen?.[i];
    return format(r.values[i]) + (hochWert(r.values[i]) ? ` – ${tc('l.hoch')}` : '') + (s != null && format(s) !== format(r.values[i]) ? ` (${tc('l.max', { v: format(s) })})` : '');
  };
</script>

<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions (Werte mit den Pfeiltasten lesen) -->
<div class="kurve" bind:clientWidth={breite} style:height={hoehe + 'px'} tabindex="0" role="group" aria-label={`${label}. ${tc('d.hilfe')}`} onkeydown={tasten} onblur={() => (cursor = -1)}>
  <span class="sr-only" aria-live="polite">{cursor >= 0 && cursor < n ? `${zeitText(cursor)}: ${reihen.map((r) => `${r.name} ${wert(r, cursor)}`).join(', ')}` : ''}</span>
  {#if breite}
    <svg width={breite} height={hoehe} aria-hidden="true" onpointermove={bewegen} onpointerleave={() => (cursor = -1)}>
      {#each yTicks as v, k (k)}
        <line class="raster" x1={links} x2={links + w} y1={py(v)} y2={py(v)} />
        <text class="y" x={links - 8} y={py(v) + 4}>{format(v)}</text>
      {/each}
      {#each xTicks as tk (tk.i)}
        <text class="x" x={px(tk.i)} y={hoehe - 6} text-anchor={tk.i === 0 ? 'start' : tk.i === n - 1 ? 'end' : 'middle'}>{tk.text}</text>
      {/each}
      {#if grenze != null && grenze < hoch}
        <line class="grenze" x1={links} x2={links + w} y1={py(grenze)} y2={py(grenze)} />
      {/if}
      {#if grenzen}
        <path class="grenze" d={stufen(grenzen)} fill="none" />
      {/if}
      {#each reihen as r, k (k)}
        {#if r.flaeche !== false}<path d={flaeche(r.values)} fill={farbe(r)} fill-opacity="0.12" />{/if}
        <path d={pfad(r.values)} fill="none" stroke={farbe(r)} stroke-width="1.6" stroke-linejoin="round" stroke-dasharray={r.strich || null} />
        {#if warnung != null && r.warnen !== false}<path class="ueber" d={ueber(r.values)} fill="none" stroke="var(--kurve-warn)" stroke-width="2.4" stroke-linejoin="round" />{/if}
      {/each}
      {#if cursor >= 0}
        <line class="cursor" x1={px(cursor)} x2={px(cursor)} y1={oben} y2={oben + h} />
        {#each reihen as r, k (k)}
          {#if r.values[cursor] != null}<circle cx={px(cursor)} cy={py(r.values[cursor])} r="3.5" fill={hochWert(r.values[cursor]) ? 'var(--kurve-warn)' : farbe(r)} />{/if}
        {/each}
      {/if}
    </svg>
    {#if cursor >= 0 && cursor < n}
      <div class="tipp" aria-hidden="true" style:left={Math.max(0, Math.min(px(cursor) + 12, breite - 200)) + 'px'}>
        <b>{zeitText(cursor)}</b>
        {#each reihen as r, k (k)}<span><i style:background={farbe(r)}></i>{r.name}: {wert(r, cursor)}</span>{/each}
      </div>
    {/if}
  {/if}
</div>

<style>
  .kurve {
    position: relative;
    width: 100%;
  }
  svg {
    display: block;
    overflow: visible;
  }
  .raster {
    stroke: var(--kurve-raster);
  }
  .grenze {
    stroke: var(--leuchte-bernstein);
    stroke-width: 1.4;
    stroke-dasharray: 5 4;
  }
  .cursor {
    stroke: var(--text-3);
    stroke-dasharray: 2 3;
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
    display: grid;
    gap: 2px;
    min-width: 150px;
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
    width: 10px;
    height: 3px;
    border-radius: 2px;
  }
</style>
