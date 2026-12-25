<script>
  // Large live graph: value axis, time axis ("now" on the right), one or more
  // series (lines, areas or stacked areas). The pointer or the arrow keys
  // move a cursor that reads the values of that moment out loud (aria-live).
  // reihen: [{ name, werte, farbe, flaeche }]; with stapel the series are stacked in order.
  import { punkte, fensterStart, fensterLaenge, xAnteil, max as hoechst } from './diagramm.js';
  import { teilung, taste } from '../../lib/achse.js';
  import { tp } from './texte.js';

  let { zeiten = [], reihen = [], max = null, boden = 1, hoehe = 140, format = (v) => String(v), basis = 10, stapel = false, label = '', hinweis = false } = $props();

  let breite = $state(0);
  let cursor = $state(-1); // index into zeiten
  const links = 50;
  const unten = 20;
  const oben = 8;
  const rechts = 10;

  const t0 = $derived(fensterStart(zeiten));
  const len = $derived(fensterLaenge(zeiten));
  // stacked: sum series on top of each other
  const werteReihen = $derived.by(() => {
    if (!stapel) return reihen.map((r) => ({ ...r, unten: null }));
    const n = zeiten.length;
    const summe = new Array(n).fill(0);
    return reihen.map((r) => {
      const off = n - (r.werte?.length || 0);
      const unterkante = summe.slice();
      const w = new Array(n).fill(null);
      for (let i = 0; i < (r.werte?.length || 0); i++) {
        summe[off + i] += r.werte[i] || 0;
        w[off + i] = summe[off + i];
      }
      return { ...r, werte: w.slice(off), unten: unterkante, echt: r.werte };
    });
  });
  const skala = $derived.by(() => {
    if (max != null) return { hoch: max, werte: [0, 0.25, 0.5, 0.75, 1].map((f) => f * max) };
    const m = Math.max(boden, hoechst(werteReihen));
    return teilung(m * 1.05, 4, basis);
  });
  const w = $derived(Math.max(0, breite - links - rechts));
  const h = $derived(hoehe - oben - unten);
  const px = (t) => links + xAnteil(t, t0, len) * w;
  const py = (v) => oben + h - (Math.min(v, skala.hoch) / skala.hoch) * h;

  const pfade = $derived(
    werteReihen.map((r) => {
      const pts = punkte(zeiten, r.werte);
      if (!pts.length || w <= 0) return { d: '', f: '' };
      const d = pts.map((p, i) => `${i ? 'L' : 'M'}${px(p.t).toFixed(1)} ${py(p.v).toFixed(1)}`).join('');
      let f = '';
      if (r.flaeche || stapel) {
        if (stapel && r.unten) {
          const rueck = pts.map((p) => `L${px(p.t).toFixed(1)} ${py(r.unten[p.i]).toFixed(1)}`).reverse().join('');
          f = `${d}${rueck}Z`;
        } else f = `${d}L${px(pts.at(-1).t).toFixed(1)} ${oben + h}L${px(pts[0].t).toFixed(1)} ${oben + h}Z`;
      }
      return { d, f };
    }),
  );

  const zeitMarken = $derived.by(() => {
    const schritt = len <= 40 ? 10 : len <= 60 ? 15 : 30;
    return Array.from({ length: Math.floor(len / schritt) + 1 }, (_, i) => i * schritt);
  });
  function schnitt(clientX, el) {
    const r = el.getBoundingClientRect();
    const t = t0 + ((clientX - r.left - links) / w) * len;
    let best = -1;
    let bd = Infinity;
    zeiten.forEach((z, i) => {
      const d = Math.abs(z - t);
      if (d < bd) {
        bd = d;
        best = i;
      }
    });
    cursor = best;
  }
  function taste_(e) {
    const n = taste(e.key, cursor, zeiten.length);
    if (n === null) return;
    e.preventDefault();
    cursor = n;
  }
  const ende = $derived(zeiten.at(-1) ?? 0);
  const lese = $derived.by(() => {
    if (cursor < 0 || cursor >= zeiten.length) return null;
    const sek = Math.round(ende - zeiten[cursor]);
    const teile = reihen.map((r) => {
      const off = zeiten.length - (r.werte?.length || 0);
      const v = cursor - off >= 0 ? r.werte?.[cursor - off] : null;
      return { name: r.name, farbe: r.farbe, text: v == null ? '–' : format(v) };
    });
    return { vor: sek === 0 ? tp('g.jetzt') : tp('g.vor', { s: sek }), teile };
  });
  const cx = $derived(cursor >= 0 ? px(zeiten[cursor]) : 0);
  const cpunkte = $derived(
    cursor < 0
      ? []
      : werteReihen
          .map((r) => {
            const off = zeiten.length - (r.werte?.length || 0);
            const v = cursor - off >= 0 ? r.werte?.[cursor - off] : null;
            return v == null ? null : { y: py(v), farbe: r.farbe };
          })
          .filter(Boolean),
  );
</script>

<div class="verlauf" bind:clientWidth={breite}>
  <div class="lese" aria-live="polite">
    {#if lese}
      <span class="zeit">{lese.vor}</span>
      {#each lese.teile as t, i (i)}
        <span class="wert">{#if reihen.length > 1}<i style:background={t.farbe || 'var(--kurve-1)'}></i>{#if t.name}<span class="n">{t.name}</span>{/if}{/if} <b>{t.text}</b></span>
      {/each}
    {:else}
      {#if hinweis}<span class="zeit leise">{tp('g.hinweis')}</span>{/if}
      {#if reihen.length > 1}
        {#each reihen as r, i (i)}
          {#if r.name}<span class="wert"><i style:background={r.farbe || 'var(--kurve-1)'}></i><span class="n">{r.name}</span></span>{/if}
        {/each}
      {/if}
    {/if}
  </div>
  {#if breite > 0}
    <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
    <svg
      width={breite}
      height={hoehe}
      role="img"
      aria-label={label}
      tabindex="0"
      onpointermove={(e) => schnitt(e.clientX, e.currentTarget)}
      onpointerleave={() => (cursor = -1)}
      onkeydown={taste_}
      onblur={() => (cursor = -1)}
    >
      {#each skala.werte as v (v)}
        <line x1={links} x2={links + w} y1={py(v)} y2={py(v)} class="raster" />
        <text x={links - 6} y={py(v) + 3.5} class="achse" text-anchor="end">{format(v)}</text>
      {/each}
      {#each zeitMarken as s (s)}
        <text x={px(t0 + len - s)} y={hoehe - 5} class="achse" text-anchor={s === 0 ? 'end' : s + 0.5 > len ? 'start' : 'middle'}>{s === 0 ? tp('g.jetzt') : '−' + s + ' s'}</text>
      {/each}
      {#each werteReihen.slice().reverse() as r, ri (ri)}
        {@const i = werteReihen.length - 1 - ri}
        {#if pfade[i].f}<path d={pfade[i].f} style:fill={r.farbe || 'var(--kurve-1)'} class="fl" class:dicht={stapel} />{/if}
        {#if pfade[i].d && !stapel}<path d={pfade[i].d} style:stroke={r.farbe || 'var(--kurve-1)'} class="li" />{/if}
      {/each}
      {#if cursor >= 0}
        <line x1={cx} x2={cx} y1={oben} y2={oben + h} class="cursor" />
        {#each cpunkte as p, i (i)}<circle cx={cx} cy={p.y} r="3.5" style:fill={p.farbe || 'var(--kurve-1)'} class="punkt" />{/each}
      {/if}
    </svg>
  {:else}
    <div style:height="{hoehe}px"></div>
  {/if}
</div>

<style>
  .verlauf {
    min-width: 0;
  }
  svg {
    display: block;
    overflow: visible;
    touch-action: pan-y;
    border-radius: 6px;
  }
  svg:focus-visible {
    outline: 2px solid var(--fokus-ring);
    outline-offset: 2px;
  }
  .raster {
    stroke: var(--kurve-raster);
    stroke-width: 1;
  }
  .achse {
    fill: var(--text-3);
    font-size: 10.5px;
    font-variant-numeric: tabular-nums;
  }
  .li {
    fill: none;
    stroke-width: 1.8;
    stroke-linejoin: round;
    stroke-linecap: round;
  }
  .fl {
    opacity: 0.16;
  }
  .fl.dicht {
    opacity: 0.85;
  }
  .cursor {
    stroke: var(--text-3);
    stroke-width: 1;
    stroke-dasharray: 3 3;
  }
  .punkt {
    stroke: var(--flaeche);
    stroke-width: 1.5;
  }
  .lese {
    display: flex;
    flex-wrap: wrap;
    gap: 2px 14px;
    align-items: baseline;
    min-height: 20px;
    padding-left: 50px;
    font-size: var(--t-xs);
    color: var(--text-2);
  }
  .zeit {
    color: var(--text-3);
  }
  .leise {
    font-style: normal;
  }
  .wert {
    display: inline-flex;
    gap: 5px;
    align-items: center;
    font-variant-numeric: tabular-nums;
  }
  .wert i {
    width: 8px;
    height: 8px;
    border-radius: 2px;
    display: inline-block;
  }
  .wert b {
    color: var(--text);
    font-weight: 640;
  }
</style>
