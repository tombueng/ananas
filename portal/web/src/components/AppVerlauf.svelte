<script>
  // Resource use of one catalogue app from the history service: series
  // app.<id>.cpu / .mem / .net_rx / .net_tx / .io_read / .io_write (one
  // measurement per minute, summed over the containers of the app).
  // modus 'spark': two small curves (processor, memory) for the app row;
  // modus 'detail': range buttons and one chart per quantity.
  import Verlaufskurve from './Verlaufskurve.svelte';
  import Segmented from './Segmented.svelte';
  import { chronikDaten, punkteUrl } from '../lib/chronik.svelte.js';
  import { tc } from '../lib/texte-chronik.js';
  import { tk } from '../lib/texte-katalog.js';
  import { num, rate, ibytes } from '../lib/format.js';

  let { id, modus = 'spark' } = $props();

  const SEK = { '1h': 3600, '24h': 86400, '7d': 7 * 86400 };
  let bereich = $state('24h');
  const spanne = $derived(modus === 'spark' ? 3 * 3600 : SEK[bereich]);
  const NAMEN = ['cpu', 'mem', 'net_rx', 'net_tx', 'io_read', 'io_write'];
  const serie = (n) => `app.${id}.${n}`;

  const daten = chronikDaten(
    () => punkteUrl((modus === 'spark' ? ['cpu', 'mem'] : NAMEN).map(serie), Math.floor(Date.now() / 1000) - spanne, 0),
    () => (modus === 'spark' ? 120_000 : 60_000),
  );
  const fehlt = $derived(daten.data?.available === false || !!daten.error);
  const reihenDaten = (n) => daten.data?.series?.[serie(n)] || [];
  const hat = $derived(NAMEN.some((n) => reihenDaten(n).length > 0));

  // common time grid for the detail charts
  const gitter = $derived.by(() => {
    const s = daten.data?.step || 60;
    const bis = Math.floor(Date.now() / 1000 / s) * s;
    const start = Math.ceil((Date.now() / 1000 - spanne) / s) * s;
    const n = Math.max(0, Math.min(3000, Math.floor((bis - start) / s) + 1));
    return { s, start, n, zeiten: Array.from({ length: n }, (_, i) => start + i * s) };
  });
  function werte(n) {
    const g = gitter;
    const a = Array(g.n).fill(null);
    for (const p of reihenDaten(n)) {
      const i = Math.round((p[0] - g.start) / g.s);
      if (i >= 0 && i < g.n) a[i] = p[1];
    }
    return a;
  }
  const letzter = (n) => reihenDaten(n).at(-1)?.[1] ?? null;

  // spark path in a 100 x 24 box
  function pfad(n) {
    const p = reihenDaten(n);
    if (p.length < 2) return '';
    const t0 = Date.now() / 1000 - spanne;
    const hi = Math.max(...p.map((x) => x[1]), n === 'cpu' ? 5 : 1) * 1.08;
    const lo = n === 'mem' ? Math.min(...p.map((x) => x[1])) * 0.9 : 0;
    return p.map((x, i) => `${i ? 'L' : 'M'}${(Math.max(0, (x[0] - t0) / spanne) * 100).toFixed(1)} ${(23 - ((x[1] - lo) / (hi - lo || 1)) * 21).toFixed(1)}`).join('');
  }

  const tafeln = $derived([
    { id: 'cpu', name: tk('kk.verlauf.cpu'), reihen: [{ name: tk('kk.verlauf.cpu'), values: werte('cpu'), farbe: '--kurve-cpu' }], format: (v) => num(v, 1) + ' %', basis: 10 },
    { id: 'mem', name: tk('kk.verlauf.mem'), reihen: [{ name: tk('kk.verlauf.mem'), values: werte('mem'), farbe: '--kurve-mem' }], format: (v) => ibytes(v, 1), basis: 1024 },
    { id: 'net', name: tk('kk.verlauf.netz'), reihen: [{ name: tk('kk.verlauf.rx'), values: werte('net_rx'), farbe: '--kurve-net' }, { name: tk('kk.verlauf.tx'), values: werte('net_tx'), farbe: '--kurve-net-2', strich: '5 4' }], format: (v) => rate(v), basis: 10 },
    { id: 'io', name: tk('kk.verlauf.platte'), reihen: [{ name: tk('kk.verlauf.lesen'), values: werte('io_read'), farbe: '--kurve-io' }, { name: tk('kk.verlauf.schreiben'), values: werte('io_write'), farbe: '--kurve-io-2', strich: '5 4' }], format: (v) => rate(v), basis: 10 },
  ]);
</script>

{#if modus === 'spark'}
  {#if hat}
    <span class="spark-paar" data-testid="verlauf-{id}">
      {#each [['cpu', 'kk.verlauf.cpu', (v) => num(v, 1) + ' %'], ['mem', 'kk.verlauf.mem', (v) => ibytes(v, 0)]] as [n, text, f] (n)}
        {@const p = pfad(n)}
        <span class="spark-teil" title="{tk(text)}: {letzter(n) == null ? '–' : f(letzter(n))}">
          <svg viewBox="0 0 100 24" preserveAspectRatio="none" role="img" aria-label="{tk(text)}: {letzter(n) == null ? '–' : f(letzter(n))}">
            <line x1="0" x2="100" y1="23.5" y2="23.5" class="grund" />
            {#if p}<path d={p} class="li {n}" />{/if}
          </svg>
          <span class="leise small">{tk(text)} {letzter(n) == null ? '–' : f(letzter(n))}</span>
        </span>
      {/each}
    </span>
  {/if}
{:else}
  <div class="verlauf" data-testid="verlauf-detail-{id}">
    <div class="kopf">
      <Segmented bind:value={bereich} label={tk('kk.verlauf.bereich')} size="sm" options={['1h', '24h', '7d'].map((k) => [k, tc('l.r.' + k)])} />
    </div>
    {#if fehlt}
      <p class="leise small">{tk('kk.verlauf.fehlt')}</p>
    {:else if !daten.loading && !hat}
      <p class="leise small">{tk('kk.verlauf.nichts')}</p>
    {:else if hat}
      <div class="tafeln">
        {#each tafeln as k (k.id)}
          <div class="tafel">
            <div class="titel small">{k.name}</div>
            <Verlaufskurve zeiten={gitter.zeiten} reihen={k.reihen} format={k.format} basis={k.basis} hoehe={130} label={tk('kk.verlauf.titel', { a: id }) + ': ' + k.name} />
          </div>
        {/each}
      </div>
    {/if}
  </div>
{/if}

<style>
  .spark-paar {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 18px;
    margin-top: 4px;
  }
  .spark-teil {
    display: inline-flex;
    align-items: center;
    gap: 8px;
  }
  svg {
    width: 84px;
    height: 20px;
    overflow: visible;
  }
  .grund {
    stroke: var(--kurve-raster);
    stroke-width: 1;
    vector-effect: non-scaling-stroke;
  }
  .li {
    fill: none;
    stroke: var(--kurve-cpu);
    stroke-width: 1.4;
    stroke-linejoin: round;
    stroke-linecap: round;
    vector-effect: non-scaling-stroke;
  }
  .li.mem {
    stroke: var(--kurve-mem);
  }
  .small {
    font-size: var(--t-sm);
  }
  .verlauf {
    display: grid;
    gap: var(--a-3);
    padding: 0 var(--a-4) var(--a-3);
  }
  .tafeln {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(280px, 1fr));
    gap: var(--a-4);
  }
  .titel {
    font-weight: 600;
    margin-bottom: 2px;
  }
</style>
