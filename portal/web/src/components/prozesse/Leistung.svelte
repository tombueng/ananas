<script>
  // "Leistung": the system overview like the performance tab of the Windows
  // task manager. Four tiles (processor, memory, disks, network) with a live
  // curve each; the selected one opens a large graph and the details.
  import Icon from '../Icon.svelte';
  import Spark from './Spark.svelte';
  import Verlauf from './Verlauf.svelte';
  import { daten, einst } from './store.svelte.js';
  import { tp } from './texte.js';
  import { num, ibytes, rate, bitrate } from '../../lib/format.js';
  import { cpuText, pctText, mhzText, kibText, laufzeit, sensorName, ibKurz } from './fmt.js';

  let { onwaehle = () => {} } = $props();

  const s = $derived(daten.sys);
  const h = $derived(daten.shist);
  const z = $derived(daten.zeiten);
  const tab = $derived(einst.d.leistungTab);
  const waehle = (t) => {
    einst.setze('leistungTab', t);
  };

  const m = $derived(s?.mem);
  const benutzt = $derived(m ? Math.max(0, m.tot - m.frei - m.buf - m.cache) : 0);
  const belegtAnteil = $derived(m?.tot ? (benutzt / m.tot) * 100 : 0);
  const swapBenutzt = $derived(m ? m.st - m.sf : 0);
  const mhz = $derived(s?.mhz?.length ? Math.round(s.mhz.reduce((a, b) => a + b, 0) / s.mhz.length) : 0);
  const mhzMax = $derived(s?.mhz?.length ? Math.max(...s.mhz) : 0);
  const gross = $derived([...daten.rows].sort((a, b) => b.rss - a.rss).slice(0, 6));
  const festplatten = $derived(s?.platten || []);
  const netze = $derived(s?.netz || []);
  const rdSumme = $derived(festplatten.reduce((a, d) => a + d.rd, 0));
  const wrSumme = $derived(festplatten.reduce((a, d) => a + d.wr, 0));
  const rxSumme = $derived(netze.reduce((a, d) => a + d.rx, 0));
  const txSumme = $derived(netze.reduce((a, d) => a + d.tx, 0));
  const summeReihe = (praefix, suffix, liste) => {
    const n = z.length;
    const out = new Array(n).fill(0);
    for (const x of liste) {
      const w = h[praefix + x.n + suffix] || [];
      const off = n - w.length;
      w.forEach((v, i) => (out[off + i] += v || 0));
    }
    return out;
  };
  const rdReihe = $derived(summeReihe('d', 'r', festplatten));
  const wrReihe = $derived(summeReihe('d', 'w', festplatten));
  const rxReihe = $derived(summeReihe('n', 'r', netze));
  const txReihe = $derived(summeReihe('n', 't', netze));
  const stapelBalken = $derived(
    m
      ? [
          { k: 'belegt', v: benutzt, farbe: 'var(--kurve-mem)' },
          { k: 'cache', v: m.cache, farbe: 'color-mix(in srgb, var(--kurve-mem) 42%, var(--flaeche))' },
          { k: 'puffer', v: m.buf, farbe: 'color-mix(in srgb, var(--text-3) 55%, var(--flaeche))' },
          { k: 'frei', v: m.frei, farbe: 'var(--flaeche-3)' },
        ]
      : [],
  );
  const kerne = $derived(s?.kerne || []);
</script>

{#if s}
  <section class="leistung" aria-label={tp('l.titel')}>
    <div class="kacheln" role="tablist" aria-label={tp('l.titel')}>
      <button type="button" role="tab" class="kachel" aria-selected={tab === 'cpu'} onclick={() => waehle('cpu')}>
        <span class="kopf"><Icon name="hardware" size={15} />{tp('l.cpu')}</span>
        <span class="gross num">{pctText(s.cpu, s.cpu < 10 ? 1 : 0)}</span>
        <span class="klein">{mhz ? mhzText(mhz) + ' · ' : ''}{tp('l.kerne', { n: kerne.length })}</span>
        <Spark zeiten={z} reihen={[{ werte: h.cpu, flaeche: true }]} max={100} hoehe={30} />
      </button>
      <button type="button" role="tab" class="kachel" aria-selected={tab === 'mem'} onclick={() => waehle('mem')}>
        <span class="kopf"><Icon name="memory" size={15} />{tp('l.mem')}</span>
        <span class="gross num">{pctText(belegtAnteil)}</span>
        <span class="klein">{kibText(benutzt)} / {kibText(m.tot)}</span>
        <Spark zeiten={z} reihen={[{ werte: h.mem, flaeche: true }]} max={m.tot * 1024} hoehe={30} />
      </button>
      <button type="button" role="tab" class="kachel" aria-selected={tab === 'disk'} onclick={() => waehle('disk')}>
        <span class="kopf"><Icon name="storage" size={15} />{tp('l.disk')}</span>
        <span class="gross num"><span class="pf">↓</span>{rate(rdSumme)}</span>
        <span class="klein num"><span class="pf">↑</span>{rate(wrSumme)}{festplatten.length ? ' · ' + pctText(Math.max(...festplatten.map((d) => d.u))) : ''}</span>
        <Spark zeiten={z} reihen={[{ werte: wrReihe, flaeche: true, farbe: 'var(--kurve-io-2)' }, { werte: rdReihe, farbe: 'var(--kurve-io)' }]} boden={1e6} gemeinsam hoehe={30} />
      </button>
      <button type="button" role="tab" class="kachel" aria-selected={tab === 'net'} onclick={() => waehle('net')}>
        <span class="kopf"><Icon name="network" size={15} />{tp('l.net')}</span>
        <span class="gross num"><span class="pf">↓</span>{rate(rxSumme)}</span>
        <span class="klein num"><span class="pf">↑</span>{rate(txSumme)}</span>
        <Spark zeiten={z} reihen={[{ werte: txReihe, flaeche: true, farbe: 'var(--kurve-net-2)' }, { werte: rxReihe, farbe: 'var(--kurve-net)' }]} boden={1e5} gemeinsam hoehe={30} />
      </button>
    </div>

    <div class="tafel" role="tabpanel">
      {#if tab === 'cpu'}
        <div class="graph">
          <div class="titelzeile"><h3>{tp('l.cpu.t')}</h3><span class="neben">{tp('l.cpu.d', { n: kerne.length })}</span></div>
          <Verlauf zeiten={z} reihen={[{ name: tp('l.cpu'), werte: h.cpu, flaeche: true }]} max={100} format={(v) => pctText(v, v % 1 ? 1 : 0)} hoehe={170} hinweis label={tp('l.cpu.t')} />
          {#if kerne.length > 1}
            <h4>{tp('l.proKern')}</h4>
            <ul class="kerne">
              {#each kerne as k, i (i)}
                <li title="{tp('l.kern', { n: i + 1 })}: {pctText(k, 0)}{s.mhz?.[i] ? ' · ' + mhzText(s.mhz[i]) : ''}">
                  <Spark zeiten={z} reihen={[{ werte: h['k' + i], flaeche: true }]} max={100} hoehe={30} />
                  <span class="kn">{i + 1}</span>
                  <span class="kw num">{num(k, 0)}</span>
                </li>
              {/each}
            </ul>
          {/if}
        </div>
        <dl class="fakten">
          <div><dt>{tp('l.auslastung')}</dt><dd class="num">{pctText(s.cpu, 1)}</dd></div>
          {#if mhz}<div><dt>{tp('l.takt')}</dt><dd class="num">{mhzText(mhz)}{#if kerne.length > 1}<span class="leise"> ({tp('l.bis', { v: mhzText(mhzMax) })})</span>{/if}</dd></div>{/if}
          <div><dt>{tp('l.last')}</dt><dd class="num">{num(s.load[0], 2)} · {num(s.load[1], 2)} · {num(s.load[2], 2)}<span class="leise"> (1/5/15 min)</span></dd></div>
          <div><dt>{tp('l.laufzeit')}</dt><dd>{laufzeit(s.up)}</dd></div>
          <div><dt>{tp('l.prozesse')}</dt><dd class="num">{s.np}</dd></div>
          <div><dt>{tp('l.threads')}</dt><dd class="num">{s.nt}</dd></div>
          <div><dt>{tp('l.container')}</dt><dd class="num">{s.nc}</dd></div>
          <div><dt>{tp('l.vms')}</dt><dd class="num">{s.nv}</dd></div>
          {#each s.temp || [] as t, i (i)}
            <div class="temp">
              <dt>{sensorName(t.n)}</dt>
              <dd class="num">{num(t.v, 0)} °C<span class="tspark"><Spark zeiten={z} reihen={[{ werte: h['t' + i], bereich: true }]} hoehe={16} /></span></dd>
            </div>
          {/each}
        </dl>
      {:else if tab === 'mem'}
        <div class="graph">
          <div class="titelzeile"><h3>{tp('l.mem.t')}</h3><span class="neben">{kibText(m.tot)}</span></div>
          <Verlauf zeiten={z} reihen={[{ name: tp('l.m.belegt'), werte: h.mem, farbe: 'var(--kurve-mem)' }, { name: tp('l.m.cache'), werte: h.cache, farbe: 'color-mix(in srgb, var(--kurve-mem) 42%, var(--flaeche))' }]} stapel max={m.tot * 1024} basis={1024} format={ibKurz} hoehe={170} hinweis label={tp('l.mem.t')} />
          <h4>{tp('l.zusammensetzung')}</h4>
          <div class="balken" role="img" aria-label={stapelBalken.map((b) => tp('l.m.' + b.k) + ' ' + kibText(b.v)).join(', ')}>
            {#each stapelBalken as b (b.k)}
              <span style:width="{(b.v / m.tot) * 100}%" style:background={b.farbe} title="{tp('l.m.' + b.k)}: {kibText(b.v)}"></span>
            {/each}
          </div>
          <ul class="legende">
            {#each stapelBalken as b (b.k)}
              <li><i style:background={b.farbe}></i><span>{tp('l.m.' + b.k)}</span><b class="num">{kibText(b.v)}</b></li>
            {/each}
          </ul>
        </div>
        <div class="seite">
          <dl class="fakten">
            <div><dt>{tp('l.m.verfuegbar')}</dt><dd class="num">{kibText(m.avail)}</dd></div>
            <div><dt>{tp('l.m.gemeinsam')}</dt><dd class="num">{kibText(m.shm)}</dd></div>
            <div>
              <dt>{tp('l.m.swap')}</dt>
              <dd class="num">{m.st ? `${kibText(swapBenutzt)} / ${kibText(m.st)}` : tp('l.m.keinSwap')}</dd>
            </div>
          </dl>
          {#if m.st}<div class="balken swap" aria-hidden="true"><span style:width="{(swapBenutzt / m.st) * 100}%"></span></div>{/if}
          <h4>{tp('l.groessteVerbraucher')}</h4>
          <ol class="gross-liste">
            {#each gross as r (r.pid)}
              <li>
                <button type="button" onclick={() => onwaehle(r.pid)} title={r.besch}>
                  <span class="gn">{r.name}</span>
                  <span class="gb"><span style:width="{(r.rss / (gross[0]?.rss || 1)) * 100}%"></span></span>
                  <span class="gv num">{ibytes(r.rss)}</span>
                </button>
              </li>
            {/each}
          </ol>
        </div>
      {:else if tab === 'disk'}
        <div class="viele">
          {#each festplatten as d (d.n)}
            <div class="gerät">
              <div class="titelzeile"><h3>{d.m || d.n}</h3><span class="neben">{d.n}{d.gr ? ' · ' + ibytes(d.gr, 0).replace('iB', 'B') : ''}</span></div>
              <Verlauf zeiten={z} reihen={[{ name: tp('l.lesen'), werte: h['d' + d.n + 'r'], farbe: 'var(--kurve-io)', flaeche: true }, { name: tp('l.schreiben'), werte: h['d' + d.n + 'w'], farbe: 'var(--kurve-io-2)', flaeche: true }]} boden={1e6} format={(v) => rate(v)} hoehe={140} hinweis label="{tp('l.disk')} {d.n}" />
              <dl class="fakten flach">
                <div><dt>{tp('l.lesen')}</dt><dd class="num">{rate(d.rd)}</dd></div>
                <div><dt>{tp('l.schreiben')}</dt><dd class="num">{rate(d.wr)}</dd></div>
                <div><dt>{tp('l.belegtZeit')}</dt><dd class="num">{pctText(d.u, 0)}<span class="tspark"><Spark zeiten={z} reihen={[{ werte: h['d' + d.n + 'u'], flaeche: true }]} max={100} hoehe={16} /></span></dd></div>
              </dl>
            </div>
          {:else}
            <p class="leer">{tp('l.keineDisk')}</p>
          {/each}
        </div>
      {:else}
        <div class="viele">
          {#each netze as x (x.n)}
            <div class="gerät">
              <div class="titelzeile">
                <h3>{x.n}</h3>
                <span class="neben">{x.a === 'wg' ? tp('l.wg') : tp('l.eth')}{x.mbps ? ' · ' + bitrate(x.mbps * 1e6) : ''} · {x.up ? tp('l.verbunden') : tp('l.getrennt')}</span>
              </div>
              <Verlauf zeiten={z} reihen={[{ name: tp('l.empfangen'), werte: h['n' + x.n + 'r'], farbe: 'var(--kurve-net)', flaeche: true }, { name: tp('l.gesendet'), werte: h['n' + x.n + 't'], farbe: 'var(--kurve-net-2)', flaeche: true }]} boden={1e5} format={(v) => rate(v)} hoehe={140} hinweis label="{tp('l.net')} {x.n}" />
              <dl class="fakten flach">
                <div><dt>{tp('l.empfangen')}</dt><dd class="num">{rate(x.rx)}</dd></div>
                <div><dt>{tp('l.gesendet')}</dt><dd class="num">{rate(x.tx)}</dd></div>
                {#if x.mbps}<div><dt>{tp('l.auslastung')}</dt><dd class="num">{pctText(Math.min(100, (Math.max(x.rx, x.tx) * 8) / (x.mbps * 1e6) * 100), 1)}</dd></div>{/if}
              </dl>
            </div>
          {:else}
            <p class="leer">{tp('l.keinNetz')}</p>
          {/each}
        </div>
      {/if}
    </div>
  </section>
{/if}

<style>
  .leistung {
    display: grid;
    gap: var(--a-3);
    container-type: inline-size;
  }
  .kacheln {
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    gap: var(--a-3);
  }
  .kachel {
    display: grid;
    gap: 2px;
    padding: 10px 12px 8px;
    border: 1px solid var(--linie);
    border-radius: var(--r-gruppe);
    background: var(--flaeche);
    color: var(--text);
    font: inherit;
    text-align: left;
    cursor: pointer;
    min-width: 0;
  }
  .kachel:hover {
    border-color: var(--linie-2);
  }
  .kachel[aria-selected='true'] {
    border-color: var(--taste);
    background: var(--taste-weich);
    box-shadow: inset 0 0 0 1px var(--taste);
  }
  .kachel:focus-visible {
    outline: 2px solid var(--fokus-ring);
    outline-offset: 2px;
  }
  .kopf {
    display: flex;
    align-items: center;
    gap: 6px;
    color: var(--text-2);
    font-size: var(--t-xs);
    font-weight: 620;
    letter-spacing: 0.01em;
  }
  .gross {
    font-size: 1.45rem;
    font-weight: 600;
    font-stretch: var(--schmal);
    line-height: 1.15;
    white-space: nowrap;
  }
  .pf {
    color: var(--text-3);
    font-size: 0.8em;
    margin-right: 3px;
  }
  .klein {
    font-size: var(--t-xs);
    color: var(--text-2);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .kachel :global(.spark) {
    margin-top: 4px;
  }
  .tafel {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(220px, 300px);
    gap: var(--a-5);
    padding: var(--a-4) var(--a-5);
    border: 1px solid var(--linie);
    border-radius: var(--r-gruppe);
    background: var(--flaeche);
  }
  .graph,
  .seite,
  .viele {
    display: grid;
    gap: var(--a-3);
    align-content: start;
    min-width: 0;
  }
  .viele {
    grid-column: 1 / -1;
    grid-template-columns: repeat(auto-fit, minmax(300px, 1fr));
    gap: var(--a-5);
  }
  .gerät {
    display: grid;
    gap: var(--a-3);
    align-content: start;
    min-width: 0;
  }
  h3 {
    font-size: var(--t-base);
    font-weight: 620;
  }
  h4 {
    font-size: var(--t-xs);
    font-weight: 640;
    color: var(--text-2);
    text-transform: none;
    letter-spacing: 0.02em;
    margin-top: var(--a-2);
  }
  .titelzeile {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
    gap: 12px;
    flex-wrap: wrap;
  }
  .neben {
    color: var(--text-2);
    font-size: var(--t-sm);
  }
  .fakten {
    display: grid;
    gap: 0;
    align-content: start;
    margin: 0;
    font-size: var(--t-sm);
  }
  .fakten > div {
    display: flex;
    justify-content: space-between;
    gap: 12px;
    padding: 6px 0;
    border-bottom: 1px solid var(--linie);
  }
  .fakten.flach {
    grid-template-columns: repeat(auto-fit, minmax(110px, 1fr));
    gap: 0 var(--a-4);
  }
  .fakten.flach > div {
    flex-direction: column;
    gap: 0;
    border: 0;
    padding: 2px 0;
  }
  dt {
    color: var(--text-2);
  }
  dd {
    margin: 0;
    text-align: right;
    font-weight: 560;
  }
  .flach dd {
    text-align: left;
  }
  .leise {
    color: var(--text-3);
    font-weight: 400;
  }
  .tspark {
    display: inline-block;
    width: 54px;
    margin-left: 8px;
    vertical-align: middle;
  }
  .kerne {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(88px, 1fr));
    gap: 8px;
  }
  .kerne li {
    position: relative;
    border: 1px solid var(--linie);
    border-radius: 8px;
    padding: 3px 5px 2px;
    background: var(--flaeche-2);
  }
  .kn {
    position: absolute;
    left: 6px;
    top: 2px;
    font-size: 10px;
    color: var(--text-3);
  }
  .kw {
    position: absolute;
    right: 6px;
    top: 2px;
    font-size: 10.5px;
    color: var(--text-2);
    font-weight: 600;
  }
  .kerne :global(.spark) {
    margin-top: 12px;
  }
  .balken {
    display: flex;
    height: 14px;
    border-radius: 7px;
    overflow: hidden;
    background: var(--flaeche-3);
    gap: 1px;
  }
  .balken span {
    display: block;
    min-width: 0;
  }
  .balken.swap {
    height: 6px;
  }
  .balken.swap span {
    background: var(--text-3);
  }
  .legende {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(210px, 1fr));
    gap: 4px 20px;
    font-size: var(--t-sm);
  }
  .legende li {
    display: grid;
    grid-template-columns: 10px 1fr auto;
    gap: 6px;
    align-items: center;
  }
  .legende i {
    width: 10px;
    height: 10px;
    border-radius: 3px;
    border: 1px solid var(--linie-2);
  }
  .gross-liste {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 2px;
  }
  .gross-liste button {
    display: grid;
    grid-template-columns: minmax(0, 1.2fr) minmax(40px, 1fr) auto;
    gap: 8px;
    align-items: center;
    width: 100%;
    padding: 4px 6px;
    border: 0;
    border-radius: 6px;
    background: none;
    color: var(--text);
    font: inherit;
    font-size: var(--t-sm);
    text-align: left;
    cursor: pointer;
  }
  .gross-liste button:hover {
    background: var(--flaeche-3);
  }
  .gn {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .gb {
    height: 5px;
    border-radius: 3px;
    background: var(--flaeche-3);
    overflow: hidden;
  }
  .gb span {
    display: block;
    height: 100%;
    background: var(--kurve-1);
  }
  .gv {
    color: var(--text-2);
  }
  .leer {
    color: var(--text-2);
  }
  @container (max-width: 760px) {
    .tafel {
      grid-template-columns: minmax(0, 1fr);
    }
  }
  @container (max-width: 560px) {
    .kacheln {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
    .tafel {
      padding: var(--a-3);
    }
  }
</style>
