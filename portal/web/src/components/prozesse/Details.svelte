<script>
  // Side panel for the selected process or group: description, large live
  // graphs, all details and the actions.
  import Icon from '../Icon.svelte';
  import Verlauf from './Verlauf.svelte';
  import { daten } from './store.svelte.js';
  import { api } from '../../lib/api.js';
  import { locale } from '../../lib/i18n.svelte.js';
  import { toast } from '../../lib/state.svelte.js';
  import { tp } from './texte.js';
  import { vorfahren, nachkommen, detailIn } from './modell.js';
  import { cpuText, ramText, ioText, datumZeit, laufzeit, zustandName, pctText, ibytes, rate, num, ibKurz } from './fmt.js';
  import { beenden, beendbar, einheit, einheitVerwaltbar, containerNeu, prioritaet, zurVmSeite, zuDenContainern } from './aktionen.js';

  let { ziel, onzu, onwaehle } = $props();

  const pid = $derived(ziel.typ === 'proz' ? ziel.pid : 0);
  const aktuell = $derived(pid ? daten.byPid.get(pid) : null);
  let zuletzt = $state.raw(null);
  $effect(() => {
    if (aktuell) zuletzt = aktuell;
  });
  $effect(() => {
    // another process: forget the old one
    pid;
    zuletzt = daten.byPid.get(pid) || null;
  });
  const r = $derived(aktuell || (zuletzt?.pid === pid ? zuletzt : null));
  const beendet = $derived(!!pid && !aktuell);
  const gruppeInfo = $derived(r ? daten.gruppen.get(r.gid) : ziel.typ === 'gruppe' ? daten.gruppen.get(ziel.gid) : null);

  const hist = $derived(pid ? daten.phist.get(pid) : daten.ghist.get(ziel.gid));
  const z = $derived(daten.zeiten);
  const memTotal = $derived((daten.sys?.mem?.tot || 1) * 1024);
  const mitglieder = $derived(ziel.typ === 'gruppe' ? daten.rows.filter((x) => x.gid === ziel.gid).sort((a, b) => b.cpu - a.cpu || b.rss - a.rss) : []);
  const gsum = $derived(ziel.typ === 'gruppe' ? daten.gsum.get(ziel.gid) : null);
  const eltern = $derived(r ? vorfahren(daten.byPid, r).slice(0, 5) : []);
  const kinder = $derived(r ? daten.rows.filter((x) => x.ppid === r.pid).sort((a, b) => b.cpu - a.cpu) : []);
  const alleKinder = $derived(r ? nachkommen(daten.rows, r.pid).length : 0);
  const vmName = $derived((r?.gid || ziel.gid || '').startsWith('a:v:') ? (r?.gid || ziel.gid).slice(4) : '');

  // details from the server (files, connections, memory details)
  let det = $state.raw(null);
  let detFehler = $state(null);
  $effect(() => {
    const p = pid;
    det = null;
    detFehler = null;
    if (!p) return;
    let aus = false;
    const hole = async () => {
      if (document.visibilityState !== 'visible' || daten.pausiert) return;
      try {
        const d = detailIn(await api('/api/processes/' + p));
        if (!aus) {
          det = d;
          detFehler = null;
        }
      } catch (e) {
        if (!aus) detFehler = e;
      }
    };
    hole();
    const iv = setInterval(hole, 5000);
    return () => {
      aus = true;
      clearInterval(iv);
    };
  });

  let nice = $state(0);
  $effect(() => {
    nice = r?.nice ?? 0;
  });
  let dateienOffen = $state(false);
  let netzOffen = $state(true);

  async function kopiere(text) {
    try {
      await navigator.clipboard.writeText(text);
      toast(tp('d.kopiert'));
    } catch {}
  }
  const quelleText = (q) => tp('q.' + q);
  const nicheOptionen = [-5, 0, 5, 10, 15, 19];
  const niceName = (n) => (n < 0 ? tp('d.nice.hoch') : n === 0 ? tp('d.nice.normal') : n < 10 ? tp('d.nice.leicht') : tp('d.nice.niedrig'));
  const containerIds = $derived([...new Set((ziel.typ === 'gruppe' ? mitglieder : r ? [r] : []).map((x) => x.container).filter(Boolean))]);
  const gruppenEinheit = $derived(ziel.typ === 'gruppe' && ziel.gid.startsWith('s:') ? ziel.gid.slice(2) : '');
  const sek = () => Date.now() / 1000;
  const statusFelder = [
    ['VmRSS', 'd.s.rss'],
    ['RssAnon', 'd.s.anon'],
    ['RssFile', 'd.s.datei'],
    ['RssShmem', 'd.s.shm'],
    ['VmSwap', 'd.s.swap'],
    ['VmPeak', 'd.s.peak'],
    ['voluntary_ctxt_switches', 'd.s.freiw'],
    ['nonvoluntary_ctxt_switches', 'd.s.erzw'],
  ];
  const statusWert = (k, v) => v.replace(/ kB$/, ' KiB').replace(/^(\d+) KiB$/, (m, n) => (k.startsWith('V') || k.startsWith('R') ? ibytes(Number(n) * 1024) : m));
</script>

<aside class="details" aria-label={tp('d.titel')}>
  <header>
    <button class="btn ghost small zurueck" type="button" onclick={onzu}><Icon name="chevron" size={15} />{tp('d.zurueck')}</button>
    <button class="btn ghost small icon schliessen" type="button" onclick={onzu} aria-label={tp('d.schliessen')} title={tp('d.schliessen')}><Icon name="close" size={16} /></button>
  </header>

  {#if ziel.typ === 'proz' && !r}
    <p class="beendet">{tp('d.unbekannt', { p: pid })}</p>
  {:else}
    <div class="kopf">
      <h2>{ziel.typ === 'proz' ? r.name : gruppeInfo?.n || ziel.gid}</h2>
      <p class="unter">
        {#if ziel.typ === 'proz'}
          <span class="code">{r.comm}</span> · PID {r.pid} · {zustandName(r.zustand)}
        {:else}
          {tp('k.' + (gruppeInfo?.k || 's'))} · {tp('k.n', { n: mitglieder.length })}
        {/if}
      </p>
      {#if beendet}<p class="beendet">{tp('d.beendet')}</p>{/if}
      <p class="besch">{ziel.typ === 'proz' ? r.besch : gruppeInfo?.b || ''}</p>
      {#if ziel.typ === 'proz'}<span class="herkunft" title={tp('q.hinweis')}>{quelleText(r.quelle)}</span>{/if}
    </div>

    <div class="aktionen" role="group" aria-label={tp('d.aktionen')}>
      {#if ziel.typ === 'proz' && r && !beendet}
        {#if beendbar(r) && !vmName}
          <button class="btn small" type="button" onclick={() => beenden(r, 'term')}><Icon name="stop" size={14} />{tp('a.beenden')}</button>
          <button class="btn small danger" type="button" onclick={() => beenden(r, 'kill')}><Icon name="close" size={14} />{tp('a.kill')}</button>
        {:else if !vmName}
          <span class="leise klein">{tp('a.geschuetzt')}</span>
        {/if}
      {/if}
      {#if (ziel.typ === 'proz' ? r?.einheit : gruppenEinheit) && einheitVerwaltbar(ziel.typ === 'proz' ? r.einheit : gruppenEinheit)}
        {@const u = ziel.typ === 'proz' ? r.einheit : gruppenEinheit}
        {@const an = ziel.typ === 'proz' ? u.replace(/\.service$/, '') : gruppeInfo?.n || u}
        <button class="btn small" type="button" onclick={() => einheit(u, an, 'restart')}><Icon name="restart" size={14} />{tp('a.einheit.restart')}</button>
        <button class="btn small danger" type="button" onclick={() => einheit(u, an, 'stop')}><Icon name="power" size={14} />{tp('a.einheit.stop')}</button>
      {/if}
      {#if containerIds.length}
        <button class="btn small" type="button" onclick={() => containerNeu(containerIds, ziel.typ === 'proz' ? r.cname || r.container : gruppeInfo?.n)}><Icon name="restart" size={14} />{tp('a.container')}</button>
        <button class="btn ghost small" type="button" onclick={zuDenContainern}><Icon name="containers" size={14} />{tp('a.zuContainern')}</button>
      {/if}
      {#if vmName}
        <button class="btn small" type="button" onclick={zurVmSeite}><Icon name="vms" size={14} />{tp('a.zurVm', { n: vmName })}</button>
      {/if}
    </div>
    {#if vmName}<p class="leise klein">{tp('a.vmHinweis')}</p>{/if}

    <div class="graphen">
      <section>
        <div class="gk"><h3>{tp('c.cpu')}</h3><b class="num">{cpuText(ziel.typ === 'proz' ? r.cpu : gsum?.cpu)}</b></div>
        <Verlauf zeiten={z} reihen={[{ name: tp('c.cpu'), werte: hist?.cpu, flaeche: true }]} boden={500} format={(v) => cpuText(v, v < 1000 ? 1 : 0)} hoehe={110} label={tp('c.cpu')} />
      </section>
      <section>
        <div class="gk"><h3>{tp('c.rss')}</h3><b class="num">{ramText(ziel.typ === 'proz' ? r.rss : gsum?.rss)}<span class="leise"> · {pctText(((ziel.typ === 'proz' ? r.rss : gsum?.rss) / memTotal) * 100, 1)}</span></b></div>
        <Verlauf zeiten={z} reihen={[{ name: tp('c.rss'), werte: hist?.rss, flaeche: true }]} boden={64 << 20} basis={1024} format={ibKurz} hoehe={110} label={tp('c.rss')} />
      </section>
      <section>
        <div class="gk"><h3>{tp('d.io')}</h3><b class="num">↓ {ioText(ziel.typ === 'proz' ? r.rd : gsum?.rd)} · ↑ {ioText(ziel.typ === 'proz' ? r.wr : gsum?.wr)}</b></div>
        <Verlauf zeiten={z} reihen={[{ name: tp('c.rd'), werte: hist?.rd, farbe: 'var(--kurve-1)', flaeche: true }, { name: tp('c.wr'), werte: hist?.wr, farbe: 'var(--kurve-2)', flaeche: true }]} boden={1e5} format={(v) => rate(v)} hoehe={110} label={tp('d.io')} />
        {#if !daten.io}<p class="leise klein">{tp('d.ioFehlt')}</p>{/if}
      </section>
      <section>
        <div class="gk"><h3>{ziel.typ === 'proz' ? tp('c.thr') : tp('d.prozesse')}</h3><b class="num">{ziel.typ === 'proz' ? r.thr : gsum?.n}</b></div>
        <Verlauf zeiten={z} reihen={[{ name: ziel.typ === 'proz' ? tp('c.thr') : tp('d.prozesse'), werte: ziel.typ === 'proz' ? hist?.thr : hist?.n, flaeche: true }]} boden={4} format={(v) => num(v)} hoehe={110} label={tp('c.thr')} />
      </section>
    </div>

    {#if ziel.typ === 'gruppe'}
      <section class="block">
        <h3>{tp('d.mitglieder')}</h3>
        <ul class="mitglieder">
          {#each mitglieder.slice(0, 80) as m (m.pid)}
            <li>
              <button type="button" onclick={() => onwaehle(m.pid)}>
                <span class="mn">{m.name}</span>
                <span class="mv num">{cpuText(m.cpu)}</span>
                <span class="mv num">{ramText(m.rss)}</span>
              </button>
            </li>
          {/each}
        </ul>
      </section>
    {:else if r}
      <section class="block">
        <h3>{tp('d.angaben')}</h3>
        <dl class="angaben">
          <div class="breit">
            <dt>{tp('d.befehl')}</dt>
            <dd>
              <code class="befehl">{det?.args?.join(' ') || r.befehl || '–'}</code>
              {#if r.befehl}<button class="btn ghost small icon" type="button" onclick={() => kopiere(det?.args?.join(' ') || r.befehl)} aria-label={tp('d.kopieren')} title={tp('d.kopieren')}><Icon name="copy" size={14} /></button>{/if}
            </dd>
          </div>
          {#if det?.exe}<div class="breit"><dt>{tp('d.programm')}</dt><dd><code>{det.exe}</code></dd></div>{/if}
          {#if det?.cwd}<div class="breit"><dt>{tp('d.ordner')}</dt><dd><code>{det.cwd}</code></dd></div>{/if}
          <div><dt>{tp('c.nutzer')}</dt><dd>{r.nutzer || '–'}</dd></div>
          <div><dt>{tp('d.gestartet')}</dt><dd>{datumZeit(r.start)}</dd></div>
          <div><dt>{tp('d.laeuftSeit')}</dt><dd>{laufzeit(sek() - r.start)}</dd></div>
          <div><dt>{tp('c.zustand')}</dt><dd>{zustandName(r.zustand)}</dd></div>
          <div><dt>{tp('c.fds')}</dt><dd class="num">{r.fds >= 0 ? r.fds : '–'}</dd></div>
          <div class="breit nice">
            <dt>{tp('d.prioritaet')}</dt>
            <dd>
              <select bind:value={nice} aria-label={tp('d.prioritaet')} disabled={!beendbar(r) || beendet}>
                {#each [...new Set([...nicheOptionen, r.nice])].sort((a, b) => a - b) as n (n)}
                  <option value={n}>{n > 0 ? '+' + n : n} · {niceName(n)}</option>
                {/each}
              </select>
              <button class="btn small" type="button" disabled={nice === r.nice || !beendbar(r) || beendet} onclick={() => prioritaet(r, nice)}>{tp('d.anwenden')}</button>
              <span class="leise klein">{tp('d.nice.hinweis')}</span>
            </dd>
          </div>
          {#if r.einheit}<div><dt>{tp('d.einheit')}</dt><dd><code>{r.einheit}</code></dd></div>{/if}
          {#if r.container}
            <div class="breit">
              <dt>{tp('d.container')}</dt>
              <dd>{r.cname || r.container}{#if r.dienst} <span class="leise">· {tp('d.dienst')} {r.dienst}</span>{/if}<br /><code class="klein">{r.image}</code></dd>
            </div>
          {/if}
          {#if vmName}<div><dt>{tp('d.vm')}</dt><dd>{vmName}</dd></div>{/if}
          <div class="breit"><dt>{tp('d.gruppe')}</dt><dd>{gruppeInfo?.n || r.gid}</dd></div>
          {#if r.cgroup}<div class="breit"><dt>{tp('d.cgroup')}</dt><dd><code class="klein">{r.cgroup}</code></dd></div>{/if}
          {#each statusFelder as [k, tk] (k)}
            {#if det?.status?.[k]}<div><dt>{tp(tk)}</dt><dd class="num">{statusWert(k, det.status[k])}</dd></div>{/if}
          {/each}
        </dl>
      </section>

      <section class="block">
        <h3>{tp('d.verwandte')}</h3>
        <dl class="angaben">
          <div class="breit">
            <dt>{tp('d.eltern')}</dt>
            <dd>
              {#each eltern as e, i (e.pid)}
                {#if i}<span class="leise"> ← </span>{/if}<button class="link" type="button" onclick={() => onwaehle(e.pid)}>{e.name}</button>
              {:else}–{/each}
            </dd>
          </div>
          <div class="breit">
            <dt>{tp('d.kinder')} {#if alleKinder > kinder.length}<span class="leise">({alleKinder})</span>{/if}</dt>
            <dd>
              {#each kinder.slice(0, 20) as k, i (k.pid)}
                {#if i}<span class="leise">, </span>{/if}<button class="link" type="button" onclick={() => onwaehle(k.pid)}>{k.name}</button>
              {:else}–{/each}
              {#if kinder.length > 20}<span class="leise"> … +{kinder.length - 20}</span>{/if}
            </dd>
          </div>
        </dl>
      </section>

      <section class="block">
        <h3>{tp('d.netz')} {#if det?.netz}<span class="leise">({det.netz.length})</span>{/if}</h3>
        {#if det?.restricted}
          <p class="leise klein">{tp('d.eingeschraenkt')}</p>
        {:else if det?.netz?.length}
          <table class="mini">
            <thead><tr><th>{tp('d.proto')}</th><th>{tp('d.lokal')}</th><th>{tp('d.fern')}</th><th>{tp('d.zustand')}</th></tr></thead>
            <tbody>
              {#each det.netz.slice(0, 60) as v, i (i)}
                <tr><td>{v.p}</td><td class="num">{v.l}</td><td class="num">{v.f || ''}</td><td>{v.s || ''}</td></tr>
              {/each}
            </tbody>
          </table>
        {:else}
          <p class="leise klein">{det ? tp('d.keineNetz') : tp('d.laedt')}</p>
        {/if}
      </section>

      <section class="block">
        <h3><button class="auf" type="button" aria-expanded={dateienOffen} onclick={() => (dateienOffen = !dateienOffen)}><span class:drehen={dateienOffen}><Icon name="chevron" size={14} /></span>{tp('d.dateien')} {#if det}<span class="leise">({det.file_count || 0})</span>{/if}</button></h3>
        {#if dateienOffen}
          {#if det?.restricted}
            <p class="leise klein">{tp('d.eingeschraenkt')}</p>
          {:else if det?.dateien?.length}
            <ul class="dateien">
              {#each det.dateien as f (f.fd)}
                <li><span class="fd num">{f.fd}</span><code>{f.z}</code></li>
              {/each}
            </ul>
          {:else}
            <p class="leise klein">{det ? tp('d.keineDateien') : tp('d.laedt')}</p>
          {/if}
        {/if}
      </section>
      {#if detFehler && !det}<p class="leise klein">{detFehler.message}</p>{/if}
    {/if}
  {/if}
</aside>

<style>
  .details {
    display: grid;
    gap: var(--a-4);
    align-content: start;
    min-width: 0;
    padding: var(--a-4);
    border: 1px solid var(--linie);
    border-radius: var(--r-gruppe);
    background: var(--flaeche);
  }
  header {
    display: flex;
    justify-content: flex-end;
    margin: -4px -4px -8px;
  }
  .zurueck {
    display: none;
    margin-right: auto;
  }
  .zurueck :global(svg) {
    transform: rotate(180deg);
  }
  .kopf {
    display: grid;
    gap: 4px;
  }
  @container (max-width: 860px) {
    .zurueck {
      display: inline-flex;
    }
    .schliessen {
      display: none;
    }
  }
  h2 {
    font-size: var(--t-lg);
    font-weight: 640;
    line-height: 1.2;
    font-stretch: var(--breit);
    word-break: break-word;
  }
  .unter {
    color: var(--text-2);
    font-size: var(--t-sm);
  }
  .code,
  code {
    font-family: var(--schrift-code);
    font-size: 12px;
    word-break: break-all;
  }
  .besch {
    margin-top: 4px;
    font-size: var(--t-base);
    line-height: 1.45;
  }
  .herkunft {
    justify-self: start;
    margin-top: 2px;
    padding: 1px 8px;
    border-radius: 999px;
    background: var(--flaeche-3);
    color: var(--text-2);
    font-size: 11px;
  }
  .beendet {
    padding: 6px 10px;
    border-radius: 8px;
    background: var(--warn-weich);
    color: var(--warn-text);
    font-size: var(--t-sm);
  }
  .graphen {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(250px, 1fr));
    gap: var(--a-4) var(--a-5);
  }
  .graphen section {
    min-width: 0;
  }
  .gk {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
    gap: 8px;
    margin-bottom: 2px;
  }
  h3 {
    font-size: var(--t-xs);
    font-weight: 660;
    color: var(--text-2);
    letter-spacing: 0.02em;
  }
  .gk b {
    font-size: var(--t-base);
    font-weight: 620;
  }
  .leise {
    color: var(--text-3);
    font-weight: 400;
  }
  .klein {
    font-size: var(--t-xs);
  }
  .aktionen {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    align-items: center;
  }
  .btn :global(svg) {
    margin-right: 5px;
  }
  .block {
    display: grid;
    gap: 6px;
    padding-top: var(--a-3);
    border-top: 1px solid var(--linie);
  }
  .angaben {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(190px, 1fr));
    gap: 0 var(--a-5);
    margin: 0;
    font-size: var(--t-sm);
  }
  .angaben > div {
    display: grid;
    gap: 1px;
    padding: 6px 0;
    border-bottom: 1px solid var(--linie);
    min-width: 0;
  }
  .angaben .breit {
    grid-column: 1 / -1;
  }
  dt {
    color: var(--text-2);
    font-size: var(--t-xs);
  }
  dd {
    margin: 0;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .befehl {
    white-space: pre-wrap;
  }
  .nice dd {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    align-items: center;
  }
  select {
    min-height: 30px;
    border: 1px solid var(--linie-feld);
    border-radius: 7px;
    background: var(--flaeche);
    color: var(--text);
    font: inherit;
    padding: 0 8px;
  }
  .link {
    border: 0;
    background: none;
    padding: 0;
    color: var(--link);
    font: inherit;
    cursor: pointer;
    text-decoration: underline;
    text-underline-offset: 2px;
  }
  .mitglieder,
  .dateien {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    font-size: var(--t-sm);
    max-height: 320px;
    overflow: auto;
  }
  .mitglieder button {
    display: grid;
    grid-template-columns: 1fr auto auto;
    gap: 12px;
    width: 100%;
    padding: 5px 6px;
    border: 0;
    border-radius: 6px;
    background: none;
    color: var(--text);
    font: inherit;
    text-align: left;
    cursor: pointer;
  }
  .mitglieder button:hover {
    background: var(--flaeche-3);
  }
  .mv {
    color: var(--text-2);
    min-width: 62px;
    text-align: right;
  }
  .mn {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .dateien li {
    display: flex;
    gap: 10px;
    padding: 2px 0;
    border-bottom: 1px solid var(--linie);
  }
  .fd {
    flex: none;
    width: 28px;
    color: var(--text-3);
    text-align: right;
  }
  .auf {
    display: inline-flex;
    gap: 4px;
    align-items: center;
    padding: 0;
    border: 0;
    background: none;
    color: inherit;
    font: inherit;
    cursor: pointer;
  }
  .auf span:first-child {
    display: inline-grid;
    transition: transform var(--bew-kurz);
  }
  .drehen {
    transform: rotate(90deg);
  }
  table.mini {
    width: 100%;
    border-collapse: collapse;
    font-size: var(--t-xs);
  }
  .mini th {
    text-align: left;
    color: var(--text-2);
    font-weight: 600;
    padding: 3px 6px 3px 0;
  }
  .mini td {
    padding: 3px 6px 3px 0;
    border-top: 1px solid var(--linie);
    overflow-wrap: anywhere;
  }
</style>
