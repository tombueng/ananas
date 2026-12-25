<script>
  // Tiny live curve (sparkline) without axes: one or two series over the
  // last two minutes. Pure SVG, scales with the container.
  // reihen: [{ werte, farbe, flaeche }]; max: fixed top value or null (automatic, at least `boden`)
  import { punkte, fensterStart, fensterLaenge, xAnteil } from './diagramm.js';

  // reihen: [{ werte, farbe, flaeche, boden, bereich }]
  //   boden: smallest top value of this series' own scale; bereich: scale from the
  //   series' minimum to its maximum (for values that hardly move, e.g. memory)
  let { zeiten = [], reihen = [], max = null, boden = 1, hoehe = 24, label = '', gemeinsam = false } = $props();
  const H = 24;
  const t0 = $derived(fensterStart(zeiten));
  const len = $derived(fensterLaenge(zeiten));
  const geteilt = $derived(Math.max(boden, ...reihen.flatMap((r) => (r.werte || []).map((v) => v ?? 0))) * 1.08);
  const pfade = $derived(
    reihen.map((r) => {
      const pts = punkte(zeiten, r.werte);
      if (!pts.length) return { d: '', f: '' };
      const vs = pts.map((p) => p.v ?? 0);
      let lo = 0;
      let hi = max ?? (gemeinsam ? geteilt : Math.max(r.boden ?? boden, ...vs) * 1.08);
      if (r.bereich) {
        lo = Math.min(...vs);
        hi = Math.max(...vs);
        const mind = Math.max(hi * 0.04, 1);
        if (hi - lo < mind) {
          const mitte = (hi + lo) / 2;
          lo = mitte - mind / 2;
          hi = mitte + mind / 2;
        }
      }
      const xy = pts.map((p) => [xAnteil(p.t, t0, len) * 100, H - 1 - (Math.min(Math.max((p.v ?? 0) - lo, 0) / (hi - lo || 1), 1)) * (H - 3)]);
      const d = xy.map(([x, y], i) => `${i ? 'L' : 'M'}${x.toFixed(1)} ${y.toFixed(1)}`).join('');
      const f = `${d}L${xy.at(-1)[0].toFixed(1)} ${H}L${xy[0][0].toFixed(1)} ${H}Z`;
      return { d, f };
    }),
  );
</script>

<svg class="spark" viewBox="0 0 100 {H}" preserveAspectRatio="none" style:height="{hoehe}px" role={label ? 'img' : undefined} aria-label={label || undefined} aria-hidden={label ? undefined : 'true'}>
  <line x1="0" x2="100" y1={H - 0.5} y2={H - 0.5} class="grund" />
  {#each reihen as r, i (i)}
    {#if r.flaeche && pfade[i].f}<path d={pfade[i].f} style:fill={r.farbe || 'var(--kurve-1)'} class="fl" />{/if}
    {#if pfade[i].d}<path d={pfade[i].d} style:stroke={r.farbe || 'var(--kurve-1)'} class="li" />{/if}
  {/each}
</svg>

<style>
  .spark {
    display: block;
    width: 100%;
    overflow: visible;
  }
  .grund {
    stroke: var(--kurve-raster);
    stroke-width: 1;
    vector-effect: non-scaling-stroke;
  }
  .li {
    fill: none;
    stroke-width: 1.4;
    stroke-linejoin: round;
    stroke-linecap: round;
    vector-effect: non-scaling-stroke;
  }
  .fl {
    opacity: 0.2;
    stroke: none;
  }
</style>
