<script>
  // "The last 24 hours": what the NAS did while nobody was looking. Lanes for
  // system events, jobs, snapshots and warnings, the network load underneath,
  // a blue line at "now". Draws itself from left to right when `einschalten`.
  import { t, locale } from '../lib/i18n.svelte.js';
  import { uhrzeit } from '../lib/format.js';

  let { von, bis, ereignisse = [], vorgaenge = [], snapshots = [], netz = [], einschalten = false } = $props();

  const spanne = $derived(Math.max(1, bis - von));
  const x = (ts) => Math.min(100, Math.max(0, ((ts - von) / spanne) * 100));
  const p = (v) => v.toFixed(2) + '%';
  const led = (l) => (l === 'critical' ? 'fehler' : l === 'warn' ? 'warn' : 'ok');

  const system = $derived(ereignisse.filter((e) => ['restart', 'update', 'change', 'backup'].includes(e.kind) && e.time >= von));
  const warnungen = $derived(ereignisse.filter((e) => e.kind === 'warning' && e.time >= von));
  const ticks = $derived([...new Set(snapshots.filter((s) => s >= von && s <= bis))]);

  const netzMax = $derived(Math.max(1e6, ...netz.map((v) => v[1] || 0)));
  const pfad = $derived.by(() => {
    if (netz.length < 2) return '';
    let d = '';
    let auf = false;
    for (const [ts, v] of netz) {
      if (v == null) {
        auf = false;
        continue;
      }
      d += `${auf ? 'L' : 'M'}${(x(ts) * 10).toFixed(1)} ${(60 - (v / netzMax) * 52).toFixed(1)} `;
      auf = true;
    }
    return d;
  });
  const flaeche = $derived(pfad ? `${pfad} L1000 60 L${(x(netz.find((v) => v[1] != null)?.[0] ?? von) * 10).toFixed(1)} 60Z` : '');

  // axis: hours and the day name at midnight, set without collisions. The
  // label widths are estimated from their length; "now" sits at the right end
  // and pushes neighbours out.
  let achsenBreite = $state(0);
  const jetztText = $derived(t('spur.jetzt', { t: uhrzeit(bis) }));
  const breiteVon = (s, fett) => s.length * (fett ? 7.2 : 6.6) + 4;
  const achse = $derived.by(() => {
    const kandidaten = [];
    const start = new Date(von * 1000);
    start.setMinutes(0, 0, 0);
    for (let ts = start.getTime() / 1000 + 3600; ts < bis; ts += 3600) {
      const h = new Date(ts * 1000).getHours();
      if (h === 0) kandidaten.push({ ts, text: new Intl.DateTimeFormat(locale(), { day: 'numeric', month: 'short' }).format(new Date(ts * 1000)), tag: true, rang: 0 });
      else if (h % 3 === 0) kandidaten.push({ ts, text: uhrzeit(ts), rang: h % 6 ? 2 : 1 });
    }
    if (!achsenBreite) return kandidaten.filter((k) => k.rang < 2);
    const rechts = achsenBreite - breiteVon(jetztText, true) - 10; // room left of "now"
    const gesetzt = [];
    // place the day name first, then 6-hour marks, then 3-hour marks
    for (const rang of [0, 1, 2]) {
      for (const k of kandidaten.filter((x) => x.rang === rang)) {
        const mitte = (x(k.ts) / 100) * achsenBreite;
        const halb = breiteVon(k.text, k.tag) / 2;
        if (mitte - halb < 0 || mitte + halb > rechts) continue;
        if (gesetzt.some((g) => Math.abs(g.mitte - mitte) < g.halb + halb + 10)) continue;
        gesetzt.push({ ...k, mitte, halb });
      }
    }
    return gesetzt.sort((a, b) => a.ts - b.ts);
  });
  const titel = (e) => `${uhrzeit(e.time)} ${e.text}`;
</script>

<div class="spuren" class:einschalten aria-hidden="true">
  <div class="name">{t('spur.system')}</div>
  <div class="spur">
    {#each system as e, i (i)}
      <span class="punkt" style:left={p(x(e.time))} title={titel(e)}><span class="led {led(e.level)}"></span></span>
    {/each}
  </div>
  <div class="name">{t('spur.vorgaenge')}</div>
  <div class="spur">
    {#each vorgaenge.filter((j) => (j.ended || bis) >= von) as j (j.id)}
      <span
        class="balken {j.state === 'running' ? 'blau' : j.state === 'ok' ? 'ok' : 'fehler'}"
        style:left={p(x(j.started))}
        style:width={p(Math.max(0.6, x(j.ended || bis) - x(j.started)))}
        title={`${uhrzeit(j.started)} ${j.title}`}
      ></span>
    {/each}
  </div>
  <div class="name">{t('spur.snapshots')}</div>
  <div class="spur">
    {#each ticks as ts (ts)}
      <span class="punkt tick" style:left={p(x(ts))} title={`${uhrzeit(ts)} ${t('spur.snapshot')}`}><span class="led ok"></span></span>
    {/each}
  </div>
  {#if warnungen.length}
    <div class="name">{t('spur.warnungen')}</div>
    <div class="spur">
      {#each warnungen as e, i (i)}
        <span class="punkt" style:left={p(x(e.time))} title={titel(e)}><span class="led {led(e.level)}"></span></span>
      {/each}
    </div>
  {/if}
  <div class="name">{t('spur.netz')}</div>
  <div class="spur netz">
    {#if pfad}
      <svg viewBox="0 0 1000 60" preserveAspectRatio="none">
        <path class="flaeche" d={flaeche} />
        <path class="linie" d={pfad} />
      </svg>
    {/if}
  </div>
  <div class="achse" bind:clientWidth={achsenBreite}>
    {#each achse as a (a.ts)}
      <span class:tag={a.tag} style:left={p(x(a.ts))}>{a.text}</span>
    {/each}
    <span class="jetzt-text">{jetztText}</span>
  </div>
  <div class="jetzt"></div>
</div>

<style>
  .spuren {
    position: relative;
    display: grid;
    grid-template-columns: 104px minmax(0, 1fr);
  }
  .name {
    display: flex;
    align-items: center;
    height: 34px;
    font-size: var(--t-sm);
    color: var(--text-3);
  }
  .spur {
    position: relative;
    height: 34px;
    border-top: 1px dashed var(--kurve-raster);
  }
  .spur:nth-child(2) {
    border-top: 0;
  }
  .spur.netz {
    height: 60px;
    border-top: 0;
  }
  .spur.netz svg {
    position: absolute;
    inset: 4px 0 0;
    width: 100%;
    height: calc(100% - 4px);
  }
  .flaeche {
    fill: color-mix(in srgb, var(--kurve-2) 16%, transparent);
  }
  .linie {
    fill: none;
    stroke: var(--kurve-2);
    stroke-width: 1.4;
    vector-effect: non-scaling-stroke;
  }
  .punkt {
    position: absolute;
    top: 50%;
    transform: translate(-50%, -50%);
    padding: 6px 2px;
  }
  .punkt .led {
    display: block;
    width: 6px;
    height: 13px;
  }
  .balken {
    position: absolute;
    top: 11px;
    height: 12px;
    border-radius: 6px;
    min-width: 6px;
  }
  .balken.ok {
    background: color-mix(in srgb, var(--leuchte-gruen) 70%, transparent);
  }
  .balken.fehler {
    background: color-mix(in srgb, var(--leuchte-rot) 75%, transparent);
  }
  .balken.blau {
    background: linear-gradient(90deg, color-mix(in srgb, var(--leuchte-blau) 50%, transparent), var(--leuchte-blau));
  }
  .achse {
    grid-column: 2;
    position: relative;
    height: 22px;
    border-top: 1px solid var(--linie-2);
  }
  .achse span {
    position: absolute;
    top: 5px;
    transform: translateX(-50%);
    font-size: var(--t-xs);
    color: var(--text-3);
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .achse .tag {
    font-weight: 620;
    color: var(--text-2);
  }
  .achse .jetzt-text {
    left: auto;
    right: 0;
    transform: none;
    color: var(--taste);
    font-weight: 620;
  }
  .jetzt {
    position: absolute;
    right: 0;
    top: -6px;
    bottom: 22px;
    width: 2px;
    margin-right: -1px;
    background: var(--taste);
    border-radius: 2px;
  }
  .jetzt::before {
    content: '';
    position: absolute;
    left: -4px;
    top: -4px;
    width: 10px;
    height: 10px;
    border-radius: 50%;
    background: var(--taste);
    box-shadow: 0 0 0 4px color-mix(in srgb, var(--taste) 22%, transparent);
  }
  @media (prefers-reduced-motion: no-preference) {
    .einschalten .spur {
      animation: zeichnen 1300ms var(--kurve-aus) 1300ms both;
    }
    .einschalten .jetzt {
      animation: auftauchen 400ms var(--kurve-aus) 2500ms both;
    }
  }
  @keyframes zeichnen {
    from {
      clip-path: inset(0 100% 0 0);
    }
    to {
      clip-path: inset(0 0 0 0);
    }
  }
  @keyframes auftauchen {
    from {
      opacity: 0;
    }
  }
  @container (max-width: 1023px) {
    .spuren {
      grid-template-columns: 0 minmax(0, 1fr);
    }
    .name {
      visibility: hidden;
    }
  }
</style>
