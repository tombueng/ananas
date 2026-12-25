<script>
  // The process table: categories, groups and processes as one tree (or flat
  // list, or parent/child tree), a live curve in every row.
  import Icon from '../Icon.svelte';
  import Spark from './Spark.svelte';
  import { daten } from './store.svelte.js';
  import { tp } from './texte.js';
  import { cpuText, ramText, ioText, kurzDatum, zustandName, pctText } from './fmt.js';
  import { num } from '../../lib/format.js';

  let { items = [], spalten = [], sort, onsort, auswahl = '', onwaehle, ontoggle, modus = 'gruppiert', io = true } = $props();

  const SPALTEN = {
    verlauf: { t: 'c.verlauf', klasse: 'verlauf', sort: 'cpu', rang: 1 },
    cpu: { t: 'c.cpu', klasse: 'zahl cpu', sort: 'cpu', rang: 0 },
    rss: { t: 'c.rss', klasse: 'zahl rss', sort: 'rss', rang: 0 },
    ramp: { t: 'c.ramp', klasse: 'zahl', sort: 'ramp', rang: 2 },
    thr: { t: 'c.thr', klasse: 'zahl', sort: 'thr', rang: 3 },
    rd: { t: 'c.rd', klasse: 'zahl', sort: 'rd', rang: 2 },
    wr: { t: 'c.wr', klasse: 'zahl', sort: 'wr', rang: 2 },
    fds: { t: 'c.fds', klasse: 'zahl', sort: 'fds', rang: 3 },
    start: { t: 'c.start', klasse: 'text', sort: 'start', rang: 3 },
    nutzer: { t: 'c.nutzer', klasse: 'text', sort: 'nutzer', rang: 2 },
    pid: { t: 'c.pid', klasse: 'zahl', sort: 'pid', rang: 3 },
    zustand: { t: 'c.zustand', klasse: 'text', sort: 'zustand', rang: 3 },
  };
  const sp = $derived(spalten.filter((k) => SPALTEN[k]));
  const memTotal = $derived((daten.sys?.mem?.tot || 1) * 1024);
  const z = $derived(daten.zeiten);

  // text of the secondary line
  const zweit = (it) => {
    if (it.typ === 'gruppe') return it.info?.b || '';
    if (it.typ !== 'proz') return '';
    // inside a group the description of the group is not repeated: the command line says more
    if (modus === 'gruppiert' && daten.gruppen.get(it.r.gid)?.b && it.r.besch.startsWith(daten.gruppen.get(it.r.gid).b.slice(0, 40))) return it.r.befehl;
    return it.r.besch;
  };
  const code = (it) => it.typ === 'proz' && modus === 'gruppiert' && zweit(it) === it.r.befehl;
  const wert = (it, k) => {
    const r = it.typ === 'proz' ? it.r : it;
    switch (k) {
      case 'cpu':
        return cpuText(r.cpu);
      case 'rss':
        return ramText(r.rss);
      case 'ramp':
        return r.rss ? pctText((r.rss / memTotal) * 100, 1) : '–';
      case 'thr':
        return num(r.thr);
      case 'rd':
        return io ? ioText(r.rd) : '–';
      case 'wr':
        return io ? ioText(r.wr) : '–';
      case 'fds':
        return io && r.fds >= 0 ? num(r.fds) : '–';
      case 'start':
        return it.typ === 'proz' ? kurzDatum(r.start) : r.start < Infinity ? kurzDatum(r.start) : '';
      case 'nutzer':
        return it.typ === 'proz' ? r.nutzer : '';
      case 'pid':
        return it.typ === 'proz' ? String(r.pid) : '';
      case 'zustand':
        return it.typ === 'proz' ? zustandName(r.zustand) : '';
    }
    return '';
  };
  const verlauf = (it) => (it.typ === 'proz' ? daten.phist.get(it.r.pid) : it.typ === 'gruppe' ? daten.ghist.get(it.gid) : null);
  function taste(e, it) {
    const zeilen = [...e.currentTarget.closest('tbody').querySelectorAll('tr[tabindex]')];
    const i = zeilen.indexOf(e.currentTarget);
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      zeilen[Math.max(0, Math.min(zeilen.length - 1, i + (e.key === 'ArrowDown' ? 1 : -1)))]?.focus();
    } else if ((e.key === 'ArrowRight' && !it.offen && it.kinder) || (e.key === 'ArrowLeft' && it.offen && it.kinder)) {
      e.preventDefault();
      ontoggle(it);
    } else if (e.key === 'Enter' || e.key === ' ') {
      if (e.target !== e.currentTarget) return;
      e.preventDefault();
      if (it.typ === 'kat') ontoggle(it);
      else onwaehle(it);
    }
  }
  const cpuBreite = (c) => Math.min(100, (c / 100) * (daten.sys?.kerne?.length || 1));
</script>

<div class="rahmen">
  <table class="liste" class:flach={modus !== 'gruppiert'}>
    <thead>
      <tr>
        <th class="name" aria-sort={sort.feld === 'name' ? (sort.ab ? 'descending' : 'ascending') : 'none'}>
          <button type="button" onclick={() => onsort('name')}>{tp('c.name')}{#if sort.feld === 'name'}<span aria-hidden="true">{sort.ab ? ' ▾' : ' ▴'}</span>{/if}</button>
        </th>
        {#each sp as k (k)}
          {@const d = SPALTEN[k]}
          <th class="{d.klasse} r{d.rang} s-{k}" aria-sort={sort.feld === d.sort ? (sort.ab ? 'descending' : 'ascending') : 'none'}>
            <button type="button" onclick={() => onsort(d.sort)}>{tp(d.t)}{#if sort.feld === d.sort}<span aria-hidden="true">{sort.ab ? ' ▾' : ' ▴'}</span>{/if}</button>
          </th>
        {/each}
      </tr>
    </thead>
    <tbody>
      {#each items as it (it.id)}
        {@const sel = auswahl === it.id}
        {@const v = verlauf(it)}
        <tr
          class="{it.typ} t{it.tiefe}"
          class:unter={it.typ === 'proz' && modus === 'gruppiert'}
          class:sel
          class:ruhig={it.typ === 'proz' && it.r.cpu < 5 && !it.r.rd && !it.r.wr}
          tabindex="0"
          aria-selected={sel}
          aria-level={it.tiefe + 1}
          aria-expanded={it.kinder ? !!it.offen : undefined}
          onclick={() => (it.typ === 'kat' ? ontoggle(it) : onwaehle(it))}
          onkeydown={(e) => taste(e, it)}
        >
          <td class="name" style:--ein="{it.tiefe * 18}px">
            <span class="zelle">
              {#if it.kinder}
                <button class="pfeil" class:auf={it.offen} type="button" tabindex="-1" aria-label={it.offen ? tp('l.zuklappen') : tp('l.aufklappen')} onclick={(e) => { e.stopPropagation(); ontoggle(it); }}><Icon name="chevron" size={14} /></button>
              {:else}<span class="pfeil leer"></span>{/if}
              {#if it.typ === 'gruppe'}<span class="ikon"><Icon name={it.info?.i || 'server'} size={15} /></span>{/if}
              <span class="namen">
                {#if it.typ === 'kat'}
                  <span class="zeile1"><b class="katname">{tp('k.' + it.kat)}</b><span class="leise">{tp('k.n', { n: it.n })}</span></span>
                {:else}
                  <span class="zeile1">
                    <b class="n">{it.typ === 'proz' ? it.r.name : it.name}</b>
                    {#if it.typ === 'proz' && it.r.comm !== it.r.name}<span class="roh">{it.r.comm}</span>{/if}
                    {#if it.typ === 'gruppe'}<span class="leise">{tp('k.n', { n: it.n })}</span>{/if}
                  </span>
                  {#if zweit(it)}<span class="zeile2" class:code={code(it)}>{zweit(it)}</span>{/if}
                {/if}
              </span>
            </span>
          </td>
          {#each sp as k (k)}
            {@const d = SPALTEN[k]}
            <td class="{d.klasse} r{d.rang} s-{k}">
              {#if k === 'verlauf'}
                {#if v}
                  <Spark zeiten={z} reihen={[{ werte: v.rss, farbe: 'var(--kurve-2)', bereich: true }, { werte: v.cpu, flaeche: true, boden: it.typ === 'proz' ? 100 : 200 }]} hoehe={24} />
                {/if}
              {:else if k === 'cpu'}
                <span class="bal" style:--w="{cpuBreite(it.typ === 'proz' ? it.r.cpu : it.cpu)}%"></span>
                <span class="num">{wert(it, k)}</span>
              {:else if k === 'rss'}
                <span class="bal grau" style:--w="{Math.min(100, ((it.typ === 'proz' ? it.r.rss : it.rss) / memTotal) * 400)}%"></span>
                <span class="num">{wert(it, k)}</span>
              {:else}
                <span class="num">{wert(it, k)}</span>
              {/if}
            </td>
          {/each}
        </tr>
      {/each}
    </tbody>
  </table>
  {#if !items.length}<p class="leer">{tp('c.keine')}</p>{/if}
</div>

<style>
  .rahmen {
    min-width: 0;
    border: 1px solid var(--linie);
    border-radius: var(--r-gruppe);
    background: var(--flaeche);
    container-type: inline-size;
  }
  table {
    width: 100%;
    border-collapse: separate;
    border-spacing: 0;
    font-size: var(--t-sm);
  }
  thead th {
    position: sticky;
    top: 0;
    z-index: 2;
    background: var(--flaeche-2);
    border-bottom: 1px solid var(--linie);
    padding: 0;
    text-align: left;
  }
  thead th:first-child {
    border-top-left-radius: var(--r-gruppe);
  }
  thead th:last-child {
    border-top-right-radius: var(--r-gruppe);
  }
  thead button {
    width: 100%;
    padding: 8px 10px;
    border: 0;
    background: none;
    color: var(--text-2);
    font: inherit;
    font-size: var(--t-xs);
    font-weight: 640;
    text-align: inherit;
    cursor: pointer;
    white-space: nowrap;
  }
  thead button:hover {
    color: var(--text);
  }
  th.zahl,
  td.zahl {
    text-align: right;
  }
  td {
    padding: 0 10px;
    height: 46px;
    border-bottom: 1px solid var(--linie);
    vertical-align: middle;
    white-space: nowrap;
    position: relative;
  }
  tr.proz td,
  tr.proz {
    height: 44px;
  }
  tr.kat td {
    height: 36px;
    background: var(--flaeche-2);
  }
  tr.gruppe td {
    background: color-mix(in srgb, var(--flaeche-2) 55%, var(--flaeche));
  }
  tr {
    cursor: pointer;
  }
  tbody tr:hover td {
    background: var(--flaeche-3);
  }
  tbody tr:focus-visible {
    outline: 2px solid var(--fokus-ring);
    outline-offset: -2px;
  }
  tr.sel td {
    background: var(--taste-weich);
  }
  tr.sel td.name {
    box-shadow: inset 3px 0 0 var(--taste);
  }
  tr.ruhig .n {
    font-weight: 540;
  }
  td.name {
    white-space: normal;
    width: 100%;
    max-width: 0;
    min-width: 200px;
    padding-left: calc(6px + var(--ein, 0px));
  }
  .zelle {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }
  .pfeil {
    flex: none;
    display: inline-grid;
    place-items: center;
    width: 22px;
    height: 22px;
    padding: 0;
    border: 0;
    border-radius: 5px;
    background: none;
    color: var(--text-3);
    cursor: pointer;
    transition: transform var(--bew-kurz) var(--kurve-aus);
  }
  .pfeil.auf {
    transform: rotate(90deg);
  }
  .pfeil:hover {
    background: var(--flaeche-3);
    color: var(--text);
  }
  .pfeil.leer {
    cursor: default;
  }
  .ikon {
    flex: none;
    display: grid;
    place-items: center;
    width: 24px;
    height: 24px;
    border-radius: 7px;
    background: var(--flaeche-3);
    color: var(--text-2);
  }
  .namen {
    display: grid;
    min-width: 0;
    line-height: 1.3;
  }
  .zeile1 {
    display: flex;
    align-items: baseline;
    gap: 8px;
    min-width: 0;
  }
  .n {
    font-weight: 620;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .roh {
    flex: none;
    font-family: var(--schrift-code);
    font-size: 11px;
    color: var(--text-3);
    max-width: 20ch;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .zeile2.code {
    font-family: var(--schrift-code);
    font-size: 11px;
    color: var(--text-3);
  }
  tr.unter td.name {
    padding-left: calc(36px + var(--ein, 0px));
  }
  .zeile2 {
    color: var(--text-2);
    font-size: var(--t-xs);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .katname {
    font-size: var(--t-xs);
    letter-spacing: 0.06em;
    text-transform: uppercase;
    font-weight: 700;
    color: var(--text-2);
  }
  .leise {
    color: var(--text-3);
    font-size: var(--t-xs);
    font-weight: 400;
    white-space: nowrap;
  }
  td.verlauf {
    width: 112px;
    min-width: 96px;
    padding-top: 0;
    padding-bottom: 0;
  }
  th.cpu,
  td.cpu,
  th.rss,
  td.rss {
    min-width: 86px;
  }
  td.cpu .num,
  td.rss .num {
    position: relative;
  }
  .bal {
    position: absolute;
    left: 10px;
    right: 10px;
    bottom: 7px;
    height: 3px;
    border-radius: 2px;
    background: linear-gradient(90deg, var(--kurve-1) var(--w), transparent var(--w));
    opacity: 0.85;
  }
  .bal.grau {
    background: linear-gradient(90deg, var(--text-3) var(--w), transparent var(--w));
    opacity: 0.6;
  }
  tr.kat .bal,
  tr.kat td.verlauf :global(.spark) {
    display: none;
  }
  .leer {
    padding: var(--a-5);
    color: var(--text-2);
  }
  /* narrow: fewer columns */
  @container (max-width: 900px) {
    .r3 {
      display: none;
    }
  }
  @container (max-width: 700px) {
    .r2 {
      display: none;
    }
  }
  @container (max-width: 520px) {
    .r1,
    .r2,
    .r3 {
      display: none;
    }
    td.name {
      min-width: 0;
    }
    td {
      padding: 0 8px;
    }
  }
</style>
