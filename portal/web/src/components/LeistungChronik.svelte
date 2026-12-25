<script>
  // Performance history from the history service: processor, memory, network,
  // drives, temperatures, fill levels and the largest services and
  // containers, for 1 hour up to 1 year.
  import Verlaufskurve from './Verlaufskurve.svelte';
  import Loading from './Loading.svelte';
  import ErrorState from './ErrorState.svelte';
  import EmptyState from './EmptyState.svelte';
  import { chronikDaten, punkteUrl } from '../lib/chronik.svelte.js';
  import { api, poll } from '../lib/api.js';
  import { tc } from '../lib/texte-chronik.js';
  import { t } from '../lib/i18n.svelte.js';
  import { errorText } from '../lib/state.svelte.js';
  import { live } from '../lib/live.svelte.js';
  import { num, rate, ibytes, bytes } from '../lib/format.js';

  let { bereich = '24h', serien = [] } = $props();

  const SEK = { '1h': 3600, '24h': 86400, '7d': 7 * 86400, '30d': 30 * 86400, '1y': 365 * 86400 };
  const namen = $derived(serien.map((s) => s.name));
  const hat = (re) => namen.filter((n) => re.test(n)).sort();

  // everything except the processes in one request
  const grund = $derived([...hat(/^sys\./), ...hat(/^net\./), ...hat(/^disk\./), ...hat(/^fs\./), ...hat(/^vm\./)]);
  let von = $state(Math.floor(Date.now() / 1000));
  const haupt = chronikDaten(
    () => {
      if (!grund.length) return null;
      von = Math.floor(Date.now() / 1000) - SEK[bereich];
      return punkteUrl(grund.slice(0, 100), von, 0);
    },
    () => 60_000,
  );

  // processes: many series, asked in chunks
  const procNamen = $derived(hat(/^proc\./));
  let proc = $state.raw(null);
  let procFehler = $state(null);
  async function procLaden() {
    const liste = procNamen;
    if (!liste.length) {
      proc = { step: 60, series: {} };
      return;
    }
    const v = Math.floor(Date.now() / 1000) - SEK[bereich];
    try {
      const teile = [];
      for (let i = 0; i < liste.length; i += 40) teile.push(liste.slice(i, i + 40));
      const antworten = await Promise.all(teile.map((c) => api(punkteUrl(c, v, 0))));
      proc = { step: antworten[0]?.step || 60, series: Object.assign({}, ...antworten.map((a) => a.series || {})) };
      procFehler = null;
    } catch (e) {
      procFehler = e;
    }
  }
  $effect(() => {
    bereich;
    procNamen;
    procLaden();
    return poll(procLaden, 60_000);
  });

  // fan speed comes from the portal's own history (up to 30 days)
  let luefter = $state.raw(null);
  $effect(() => {
    if (bereich === '1y') {
      luefter = null;
      return;
    }
    let aktuell = true;
    api(`/api/history?metric=fan&range=${bereich}`)
      .then((d) => aktuell && (luefter = d.series?.fan?.length ? d.series.fan : null))
      .catch(() => aktuell && (luefter = null));
    return () => (aktuell = false);
  });

  // ---------------- values on a common time grid
  function raster(daten, v) {
    const s = daten?.step || 60;
    const bis = Math.floor(Date.now() / 1000 / s) * s;
    const start = Math.ceil(v / s) * s;
    const n = Math.max(0, Math.min(3000, Math.floor((bis - start) / s) + 1));
    return { s, start, n, zeiten: Array.from({ length: n }, (_, i) => start + i * s) };
  }
  function spalten(daten, r, name) {
    const mittel = Array(r.n).fill(null);
    const spitze = Array(r.n).fill(null);
    for (const p of daten?.series?.[name] || []) {
      const i = Math.round((p[0] - r.start) / r.s);
      if (i >= 0 && i < r.n) {
        mittel[i] = p[1];
        spitze[i] = p[2] ?? p[1];
      }
    }
    return { mittel, spitze };
  }
  const rs = $derived(raster(haupt.data, von));
  const w = (name) => spalten(haupt.data, rs, name);
  const gueltig = (a) => a.filter((x) => x != null);
  const schnitt = (a) => {
    const g = gueltig(a);
    return g.length ? g.reduce((s, x) => s + x, 0) / g.length : null;
  };
  const hoechst = (a) => Math.max(0, ...gueltig(a));
  const letzter = (a) => gueltig(a).at(-1) ?? null;
  const ms = (m, s) => `${tc('l.schnitt', { v: m })} · ${tc('l.spitze', { v: s })}`;
  const summe = (a, b) => a.map((x, i) => (x == null && b[i] == null ? null : (x ?? 0) + (b[i] ?? 0)));
  const zahlEinheit = (text) => {
    const i = text.lastIndexOf(' ');
    return i < 0 ? [text, ''] : [text.slice(0, i), text.slice(i + 1)];
  };

  const tafeln = $derived.by(() => {
    if (!haupt.data) return [];
    const out = [];
    const reihe = (name, wert, farbe, extra = {}) => ({ name, values: wert.mittel, spitzen: wert.spitze, farbe, ...extra });
    if (namen.includes('sys.cpu')) {
      const c = w('sys.cpu');
      const l = namen.includes('sys.load1') ? w('sys.load1') : null;
      out.push({ id: 'cpu', name: tc('l.cpu'), reihen: [reihe(tc('l.cpu'), c, '--kurve-cpu')], max: 100, warnung: 90, format: (v) => num(v) + ' %', zahl: num(schnitt(c.mittel)), einheit: '%',
        neben: ms(num(schnitt(c.mittel)) + ' %', num(hoechst(c.spitze)) + ' %') + (l ? ` · ${tc('l.last')} ${num(schnitt(l.mittel), 2)}` : '') });
    }
    if (namen.includes('sys.mem_used')) {
      const m = w('sys.mem_used');
      const total = live.system?.info?.mem?.total ?? null;
      const reihen = [reihe(tc('l.belegt'), m, '--kurve-mem')];
      if (namen.includes('sys.swap')) reihen.push(reihe(tc('l.swap'), w('sys.swap'), '--kurve-mem-2', { flaeche: false, strich: '5 4', warnen: false }));
      const [z, e] = zahlEinheit(ibytes(schnitt(m.mittel) || 0));
      out.push({ id: 'mem', name: tc('l.mem'), reihen, max: total, warnung: total ? 0.9 * total : null, basis: 1024, format: (v) => ibytes(v, 1), zahl: z, einheit: e, neben: (total ? t('dash.of', { v: ibytes(total, 0) }) + ' · ' : '') + tc('l.spitze', { v: ibytes(hoechst(m.spitze)) }) });
    }
    // network: one panel per interface
    const ifs = [...new Set(hat(/^net\..+\.(rx|tx)$/).map((n) => n.match(/^net\.(.+)\.(rx|tx)$/)[1]))];
    for (const i of ifs) {
      const rx = namen.includes(`net.${i}.rx`) ? w(`net.${i}.rx`) : null;
      const tx = namen.includes(`net.${i}.tx`) ? w(`net.${i}.tx`) : null;
      const [z, e] = zahlEinheit(rate(schnitt(summe(rx?.mittel || [], tx?.mittel || [])) || 0));
      out.push({ id: 'net-' + i, name: tc('l.netz', { i }), reihen: [rx && reihe(tc('l.rx'), rx, '--kurve-net'), tx && reihe(tc('l.tx'), tx, '--kurve-net-2', { strich: '5 4' })].filter(Boolean), format: (v) => rate(v), zahl: z, einheit: e,
        neben: ms(rate(schnitt(summe(rx?.mittel || [], tx?.mittel || [])) || 0), rate(Math.max(hoechst(rx?.spitze || []), hoechst(tx?.spitze || [])))) });
    }
    // drives
    const platten = [...new Set(hat(/^disk\..+\.(read|write)$/).map((n) => n.match(/^disk\.(.+)\.(read|write)$/)[1]))];
    for (const d of platten) {
      const r = namen.includes(`disk.${d}.read`) ? w(`disk.${d}.read`) : null;
      const s = namen.includes(`disk.${d}.write`) ? w(`disk.${d}.write`) : null;
      const [z, e] = zahlEinheit(rate(schnitt(summe(r?.mittel || [], s?.mittel || [])) || 0));
      out.push({ id: 'disk-' + d, name: tc('l.platte', { d }), reihen: [r && reihe(tc('l.lesen'), r, '--kurve-io'), s && reihe(tc('l.schreiben'), s, '--kurve-io-2', { strich: '5 4' })].filter(Boolean), format: (v) => rate(v), zahl: z, einheit: e,
        neben: ms(rate(schnitt(summe(r?.mittel || [], s?.mittel || [])) || 0), rate(Math.max(hoechst(r?.spitze || []), hoechst(s?.spitze || [])))) });
    }
    // temperatures
    const temps = hat(/^sys\..*temp/);
    if (temps.length) {
      const reihen = temps.map((n, i) => {
        const platte = n.match(/^sys\.disk\.(.+)\.temp$/);
        return reihe(n === 'sys.temp.cpu' ? tc('l.cpu') : platte ? tc('l.temp.platte', { d: platte[1] }) : n.replace(/^sys\./, ''), w(n), '--kurve-temp', { flaeche: false, strich: i > 1 ? '2 3' : i ? '5 4' : null });
      });
      const c = reihen[0];
      out.push({ id: 'temp', name: tc('l.temp'), reihen, max: 90, grenze: 75, warnung: 0.9 * 75, format: (v) => num(v) + ' °C', zahl: num(hoechst(c.spitzen)), einheit: '°C', neben: ms(num(schnitt(c.values)) + ' °C', num(hoechst(c.spitzen)) + ' °C') });
    }
    // VMs: memory given to the VM next to what the guest really uses (balloon statistics);
    // without guest data only the assigned memory is drawn and the panel says so
    const vms = [...new Set(hat(/^vm\..+\.mem_(assigned|rss|used)$/).map((n) => n.match(/^vm\.(.+)\.mem_(assigned|rss|used)$/)[1]))];
    for (const v of vms) {
      const has = (k) => namen.includes(`vm.${v}.mem_${k}`);
      const zug = has('assigned') ? w(`vm.${v}.mem_assigned`) : null;
      const gen = has('used') ? w(`vm.${v}.mem_used`) : null;
      const rss = has('rss') ? w(`vm.${v}.mem_rss`) : null;
      const hauptReihe = gen || zug || rss;
      const reihen = [
        gen && reihe(tc('l.vm.genutzt'), gen, '--kurve-mem'),
        zug && reihe(tc('l.vm.zugewiesen'), zug, '--kurve-mem-2', { flaeche: false, strich: '5 4', warnen: false }),
        // the host side of the qemu process only when the guest sends no statistics: then it is all there is besides "assigned"
        !gen && rss && reihe(tc('l.vm.host'), rss, '--kurve-mem', { flaeche: !zug }),
      ].filter(Boolean);
      const jetzt = letzter(hauptReihe.mittel);
      const [z, e] = zahlEinheit(ibytes(jetzt || 0));
      const total = zug ? hoechst(zug.mittel) : null;
      out.push({ id: 'vm-' + v, name: tc('l.vm.mem', { n: v }), reihen, max: total || null, warnung: gen && total ? 0.9 * total : null, basis: 1024, format: (x) => ibytes(x, 1), zahl: z, einheit: e,
        neben: (gen ? tc('l.vm.neben.gast', { v: ibytes(jetzt || 0) }) : tc('l.vm.neben.keine')) + (total ? ' · ' + tc('l.vm.neben.zug', { v: ibytes(total, 0) }) : '') });
    }
    // fill levels
    const dateisysteme = [...new Set(hat(/^fs\..+\.(used|free)$/).map((n) => n.match(/^fs\.(.+)\.(used|free)$/)[1]))];
    for (const f of dateisysteme) {
      const b = w(`fs.${f}.used`);
      const fr = namen.includes(`fs.${f}.free`) ? w(`fs.${f}.free`) : null;
      const gesamt = fr ? Math.max(0, ...b.mittel.map((x, i) => (x != null && fr.mittel[i] != null ? x + fr.mittel[i] : 0))) : null;
      const jetzt = letzter(b.mittel);
      out.push({ id: 'fs-' + f, name: tc('l.fs', { n: f === 'root' ? tc('l.fs.system') : f }), reihen: [reihe(tc('l.belegt'), b, '--kurve-io')], max: gesamt || null, warnung: gesamt ? 0.9 * gesamt : null, format: (v) => bytes(v, 0), zahl: gesamt && jetzt != null ? num((100 * jetzt) / gesamt) : '–', einheit: '%',
        neben: gesamt && jetzt != null ? tc('l.fs.von', { v: bytes(jetzt), g: bytes(gesamt) }) : '' });
    }
    return out;
  });
  const lueftertafel = $derived.by(() => {
    if (!luefter) return null;
    const v = luefter.map((p) => p[1]);
    return { id: 'fan', name: t('hw.fan'), zeiten: luefter.map((p) => p[0]), reihen: [{ name: t('hw.fan'), values: v, farbe: '--kurve-fan' }], max: 100, format: (x) => num(x) + ' %', zahl: num(schnitt(v)), einheit: '%', neben: tc('l.schnitt', { v: num(schnitt(v)) + ' %' }) };
  });

  // ---------------- processes
  const prs = $derived(proc ? raster(proc, Math.floor(Date.now() / 1000) - SEK[bereich]) : null);
  const prozesse = $derived.by(() => {
    if (!proc || !prs) return [];
    const m = new Map();
    for (const n of Object.keys(proc.series)) {
      const x = n.match(/^proc\.(.+)\.(cpu|mem)$/);
      if (!x) continue;
      const e = m.get(x[1]) || { name: x[1] };
      const sp = spalten(proc, prs, n);
      e[x[2]] = sp.mittel;
      e[x[2] + 'Max'] = hoechst(sp.spitze);
      e[x[2] + 'Mittel'] = schnitt(sp.mittel) ?? 0;
      m.set(x[1], e);
    }
    return [...m.values()];
  });
  let sortiert = $state('cpu');
  let alle = $state(false);
  let gewaehlt = $state('');
  const rang = $derived([...prozesse].sort((a, b) => (b[sortiert + 'Mittel'] ?? 0) - (a[sortiert + 'Mittel'] ?? 0)));
  const sichtbar = $derived(alle ? rang : rang.slice(0, 8));
  const detail = $derived(rang.find((p) => p.name === gewaehlt) || rang[0]);
  function funke(werte) {
    const g = gueltig(werte || []);
    if (g.length < 2) return '';
    const hoch = Math.max(...g, 1e-9);
    const n = werte.length;
    return werte.map((v, i) => (v == null ? null : `${((i / (n - 1)) * 100).toFixed(1)},${(28 - (v / hoch) * 26).toFixed(1)}`)).filter(Boolean).join(' ');
  }
  const stufe = (s) => (s < 3600 ? tc('l.min', { n: Math.round(s / 60) }) : s < 86400 ? tc('l.std', { n: Math.round(s / 3600) }) : tc('l.tag', { n: Math.round(s / 86400) }));
</script>

<div class="leistung">
  {#if haupt.loading && !haupt.data}
    <Loading rows={6} />
  {:else if haupt.error && !haupt.data}
    <ErrorState title={tc('fehler.laden')} detail={errorText(haupt.error)} onretry={() => haupt.reload()} />
  {:else}
    {#if !tafeln.length || !rs.n}
      <EmptyState icon="activity" title={t('res.leer')} detail={t('res.leer.d')} />
    {/if}
    <div class="tafeln">
      {#each [...tafeln, ...(lueftertafel ? [lueftertafel] : [])] as k (k.id)}
        <section class="gruppe tafel" aria-labelledby={'r-' + k.id}>
          <div class="kopf">
            <h2 id={'r-' + k.id} class="abschnittstitel">{k.name}</h2>
            <span class="messwert">{k.zahl}<span class="einheit">{k.einheit}</span></span>
            <span class="neben">{k.neben}</span>
          </div>
          <Verlaufskurve zeiten={k.zeiten || rs.zeiten} reihen={k.reihen} max={k.max} format={k.format} grenze={k.grenze} warnung={k.warnung} basis={k.basis} label={k.name} />
          {#if k.reihen.length > 1}
            <div class="legende">
              {#each k.reihen as r, i (i)}<span><i style:background={r.strich ? `repeating-linear-gradient(90deg, var(${r.farbe}) 0 5px, transparent 5px 8px)` : `var(${r.farbe})`}></i>{r.name}</span>{/each}
            </div>
          {/if}
        </section>
      {/each}
    </div>

    <section class="abschnitt" aria-labelledby="pr-t">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="pr-t">{tc('l.prozesse')}</h2><span class="neben">{tc('l.prozesse.d')}</span></div>
      {#if procFehler && !proc}
        <ErrorState title={tc('fehler.laden')} detail={errorText(procFehler)} onretry={procLaden} />
      {:else if !proc}
        <Loading rows={4} />
      {:else if !rang.length}
        <EmptyState icon="memory" title={tc('l.p.leer')} />
      {:else}
        <div class="sortieren"><span class="leise small" id="pr-s">{tc('l.p.sort')}</span>
          <div class="seg" role="radiogroup" aria-labelledby="pr-s">
            {#each [['cpu', 'l.p.nachCpu'], ['mem', 'l.p.nachMem']] as [k, l] (k)}
              <button type="button" role="radio" aria-checked={sortiert === k} onclick={() => (sortiert = k)}>{tc(l)}</button>
            {/each}
          </div>
        </div>
        <div class="gruppe">
          <table class="table prozesse">
            <thead><tr><th scope="col">{tc('l.p.name')}</th><th scope="col" class="r">{tc('l.p.cpu')}</th><th scope="col" class="r">{tc('l.p.cpuMax')}</th><th scope="col" class="r">{tc('l.p.mem')}</th><th scope="col" class="r">{tc('l.p.memMax')}</th><th scope="col"><span class="sr-only">{tc('l.cpu')}</span></th></tr></thead>
            <tbody>
              {#each sichtbar as p (p.name)}
                <tr class:gewaehlt={detail?.name === p.name}>
                  <th scope="row"><button type="button" class="wahl" aria-pressed={detail?.name === p.name} onclick={() => (gewaehlt = p.name)}>{p.name}</button></th>
                  <td class="r num" data-titel={tc('l.p.cpu')}>{num(p.cpuMittel ?? 0, 1)} %</td>
                  <td class="r num" data-titel={tc('l.p.cpuMax')}>{num(p.cpuMax ?? 0, 1)} %</td>
                  <td class="r num" data-titel={tc('l.p.mem')}>{ibytes(p.memMittel ?? 0)}</td>
                  <td class="r num" data-titel={tc('l.p.memMax')}>{ibytes(p.memMax ?? 0)}</td>
                  <td class="funke" aria-hidden="true"><svg viewBox="0 0 100 30" preserveAspectRatio="none"><polyline points={funke(p[sortiert])} class:mem={sortiert === 'mem'} /></svg></td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
        {#if !alle && rang.length > 8}<div><button class="btn small" type="button" onclick={() => (alle = true)}>{tc('l.p.alle', { n: rang.length })}</button></div>{/if}
        {#if detail}
          <div class="tafeln">
            <section class="gruppe tafel" aria-labelledby="pd-cpu">
              <div class="kopf"><h3 id="pd-cpu" class="abschnittstitel">{detail.name}: {tc('l.cpu')}</h3><span class="messwert">{num(detail.cpuMittel ?? 0, 1)}<span class="einheit">%</span></span><span class="neben">{tc('l.spitze', { v: num(detail.cpuMax ?? 0, 1) + ' %' })}</span></div>
              <Verlaufskurve zeiten={prs.zeiten} reihen={[{ name: tc('l.cpu'), values: detail.cpu || [], farbe: '--kurve-cpu' }]} format={(v) => num(v, 1) + ' %'} label={`${detail.name}: ${tc('l.cpu')}`} />
            </section>
            <section class="gruppe tafel" aria-labelledby="pd-mem">
              <div class="kopf"><h3 id="pd-mem" class="abschnittstitel">{detail.name}: {tc('l.mem')}</h3><span class="messwert">{ibytes(detail.memMittel ?? 0).split(' ')[0]}<span class="einheit">{ibytes(detail.memMittel ?? 0).split(' ')[1]}</span></span><span class="neben">{tc('l.spitze', { v: ibytes(detail.memMax ?? 0) })}</span></div>
              <Verlaufskurve zeiten={prs.zeiten} reihen={[{ name: tc('l.mem'), values: detail.mem || [], farbe: '--kurve-mem' }]} format={(v) => ibytes(v)} basis={1024} label={`${detail.name}: ${tc('l.mem')}`} />
              {#if detail.name.startsWith('vm-')}<p class="leise small">{tc('l.vm.proc')}</p>{/if}
            </section>
          </div>
        {/if}
      {/if}
    </section>
    <p class="leise small">{tc('l.fuss', { s: stufe(haupt.data?.step || 60) })}</p>
  {/if}
</div>

<style>
  .leistung {
    display: grid;
    gap: var(--a-5);
  }
  .tafeln {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: var(--a-5);
  }
  .tafel {
    padding: var(--a-5) var(--a-5) var(--a-4);
    display: grid;
    gap: var(--a-3);
    overflow: visible;
  }
  .kopf {
    display: flex;
    align-items: baseline;
    gap: var(--a-3);
    flex-wrap: wrap;
  }
  .kopf h2,
  .kopf h3 {
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .kopf .messwert {
    margin-left: auto;
    font-size: 1.75rem;
  }
  .kopf .neben {
    flex-basis: 100%;
    font-size: var(--t-sm);
    color: var(--text-3);
    text-align: right;
    margin-top: -6px;
  }
  .legende {
    display: flex;
    flex-wrap: wrap;
    gap: var(--a-2) var(--a-5);
    font-size: var(--t-sm);
    color: var(--text-2);
  }
  .legende span {
    display: inline-flex;
    align-items: center;
    gap: 8px;
  }
  .legende i {
    width: 18px;
    height: 3px;
    border-radius: 2px;
  }
  p {
    margin: 0;
  }
  .sortieren {
    display: flex;
    align-items: center;
    gap: var(--a-3);
  }
  .seg {
    display: inline-flex;
    gap: 2px;
    padding: 3px;
    border-radius: 10px;
    background: var(--flaeche-3);
  }
  .seg button {
    min-height: 28px;
    padding: 0 12px;
    border: 0;
    border-radius: 7px;
    background: none;
    color: var(--text-2);
    font-size: 0.8125rem;
    font-weight: 560;
    cursor: pointer;
  }
  .seg button[aria-checked='true'] {
    background: var(--flaeche);
    color: var(--text);
    box-shadow: var(--tiefe-1);
  }
  .r {
    text-align: right;
  }
  .wahl {
    border: 0;
    background: none;
    padding: 0;
    color: var(--text);
    font-weight: 600;
    cursor: pointer;
    text-align: left;
    overflow-wrap: anywhere;
  }
  .wahl:hover {
    text-decoration: underline;
  }
  .prozesse th[scope='row'] {
    text-align: left;
    font-weight: 600;
    background: none;
    padding: 11px var(--a-4);
    border-bottom: 1px solid var(--linie);
  }
  tr.gewaehlt {
    background: var(--taste-weich);
  }
  .funke {
    width: 110px;
  }
  .funke svg {
    display: block;
    width: 100px;
    height: 28px;
  }
  .funke polyline {
    fill: none;
    stroke: var(--kurve-cpu);
    stroke-width: 1.5;
    vector-effect: non-scaling-stroke;
  }
  .funke polyline.mem {
    stroke: var(--kurve-mem);
  }
  @container (max-width: 1100px) {
    .tafeln {
      grid-template-columns: minmax(0, 1fr);
    }
  }
  @container (max-width: 700px) {
    .prozesse,
    .prozesse tbody {
      display: block;
    }
    .prozesse thead {
      display: none;
    }
    .prozesse tr {
      display: flex;
      flex-wrap: wrap;
      gap: 2px var(--a-4);
      padding: var(--a-3) var(--a-4);
      border-bottom: 1px solid var(--linie);
    }
    .prozesse th[scope='row'] {
      flex-basis: 100%;
      padding: 0;
      border: 0;
    }
    .prozesse td {
      padding: 0;
      border: 0;
      text-align: left;
      font-size: var(--t-sm);
    }
    .funke {
      display: none;
    }
  }
</style>
