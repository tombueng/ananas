<script>
  // Task manager: a live view of what runs on the NAS. Performance overview
  // (processor, memory, disks, network), process tree with groups, flat list
  // or parent/child tree, a live curve per process and group, and a detail
  // panel with large graphs and the actions. Nothing is recorded: the curves
  // exist only in this browser tab for the last two minutes.
  import Icon from '../components/Icon.svelte';
  import PageHeader from '../components/PageHeader.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import Loading from '../components/Loading.svelte';
  import Segmented from '../components/Segmented.svelte';
  import Popover from '../components/prozesse/Popover.svelte';
  import Leistung from '../components/prozesse/Leistung.svelte';
  import Liste from '../components/prozesse/Liste.svelte';
  import Details from '../components/prozesse/Details.svelte';
  import { daten, einst } from '../components/prozesse/store.svelte.js';
  import { baue, SORT_ABSTEIGEND } from '../components/prozesse/modell.js';
  import { tp } from '../components/prozesse/texte.js';
  import { cpuText, ramText } from '../components/prozesse/fmt.js';
  import { app } from '../lib/state.svelte.js';
  import { locale } from '../lib/i18n.svelte.js';

  let wurzel = $state();
  let q = $state('');
  let ziel = $state(null); // {typ:'proz', pid, id} | {typ:'gruppe', gid, id}

  $effect(() => daten.start(() => !!wurzel && wurzel.getClientRects().length > 0));
  $effect(() => {
    einst.d.rate;
    if (daten.bereit) daten.setzeRate();
  });

  const e = $derived(einst.d);
  const zu = $derived(new Set(e.offen));
  const ich = $derived(app.session?.user || '');
  const ergebnis = $derived.by(() => {
    daten.tick;
    return baue({
      rows: daten.rows,
      gruppen: daten.gruppen,
      modus: e.modus,
      suche: q,
      nurAktiv: e.nurAktiv,
      nurMeine: e.nurMeine,
      ich,
      kernel: e.kernel,
      kategorie: e.kategorie,
      sort: e.sort,
      zu,
      locale: locale(),
    });
  });

  function sortiere(feld) {
    const s = e.sort;
    einst.setze('sort', { feld, ab: s.feld === feld ? !s.ab : SORT_ABSTEIGEND[feld] ?? false });
  }
  function toggle(it) {
    const key = it.typ === 'kat' ? it.id : it.typ === 'gruppe' ? 'o:' + it.id : 't:' + it.r.pid;
    const set = new Set(e.offen);
    set.has(key) ? set.delete(key) : set.add(key);
    einst.setze('offen', [...set]);
  }
  function waehle(it) {
    ziel = it.typ === 'proz' ? { typ: 'proz', pid: it.r.pid, id: it.id } : { typ: 'gruppe', gid: it.gid, id: it.id };
  }
  const waehlePid = (pid) => (ziel = { typ: 'proz', pid, id: 'p' + pid });
  function alleZu() {
    const set = new Set(e.offen.filter((k) => !k.startsWith('o:')));
    if (e.modus === 'baum') daten.rows.forEach((r) => set.add('t:' + r.pid));
    einst.setze('offen', [...set]);
  }
  function alleAuf() {
    const set = new Set();
    if (e.modus === 'gruppiert') for (const g of daten.gruppen.keys()) set.add('o:g:' + g);
    einst.setze('offen', [...set]);
  }
  const SPALTEN = ['verlauf', 'cpu', 'rss', 'ramp', 'thr', 'rd', 'wr', 'fds', 'start', 'nutzer', 'pid', 'zustand'];
  function spalteUm(k) {
    const s = new Set(e.spalten);
    s.has(k) ? s.delete(k) : s.add(k);
    einst.setze('spalten', SPALTEN.filter((x) => s.has(x)));
  }
  const modi = $derived([
    ['gruppiert', tp('m.gruppiert')],
    ['liste', tp('m.liste')],
    ['baum', tp('m.baum')],
  ]);
  const raten = [1, 2, 5, 10];
  const filterAktiv = $derived(e.nurAktiv || e.nurMeine || e.kernel || e.kategorie !== 'alle');
  const ausgewaehlt = $derived(ziel ? ziel.id : '');
</script>

<div class="page prozesse" class:detail={!!ziel} bind:this={wurzel}>
  <PageHeader title={tp('titel')} intro={tp('intro')}>
    <label class="rate">
      <span class="sr-only">{tp('t.rate')}</span>
      <select value={e.rate} onchange={(ev) => einst.setze('rate', Number(ev.currentTarget.value))} title={tp('t.rateHinweis')}>
        {#each raten as r (r)}<option value={r}>{tp('t.alle', { s: r })}</option>{/each}
      </select>
    </label>
    <button class="btn small" type="button" onclick={() => daten.pause(!daten.pausiert)} aria-pressed={daten.pausiert}>
      <Icon name={daten.pausiert ? 'play' : 'stop'} size={15} />{daten.pausiert ? tp('t.weiter') : tp('t.pause')}
    </button>
  </PageHeader>

  {#if !daten.bereit && !daten.fehler}
    <Loading rows={8} />
  {:else if daten.fehler && !daten.bereit}
    <ErrorState title={daten.fehler.message} onretry={() => daten.jetzt()} />
  {:else}
    {#if daten.fehler}<p class="warnung" role="status">{tp('t.verbindung')}</p>{/if}
    <section class="leistungsblock">
      <div class="lkopf">
        <button type="button" class="titel" aria-expanded={e.leistung} onclick={() => einst.setze('leistung', !e.leistung)}>
          <span class="pf" class:auf={e.leistung}><Icon name="chevron" size={15} /></span>{tp('l.titel')}
        </button>
        {#if daten.pausiert}<span class="etikett warn">{tp('t.pausiert')}</span>{/if}
        {#if !e.leistung && daten.sys}
          <span class="kurz num">{tp('l.kurz', { c: Math.round(daten.sys.cpu), m: Math.round(((daten.sys.mem.tot - daten.sys.mem.frei - daten.sys.mem.buf - daten.sys.mem.cache) / daten.sys.mem.tot) * 100) })}</span>
        {/if}
      </div>
      {#if e.leistung}<Leistung onwaehle={waehlePid} />{/if}
    </section>

    <div class="werkzeug">
      <label class="suche"><Icon name="search" size={16} /><input type="search" bind:value={q} placeholder={tp('t.suchen')} aria-label={tp('t.suchen')} /></label>
      <Segmented value={e.modus} options={modi} label={tp('m.titel')} size="sm" onchange={(v) => einst.setze('modus', v)} />
      <Popover label={tp('t.filter')} aktiv={filterAktiv} titel={tp('t.filter')}>
        {#snippet icon()}<Icon name="funnel" size={14} />{/snippet}
        <label class="chk"><input type="checkbox" checked={e.nurAktiv} onchange={(ev) => einst.setze('nurAktiv', ev.currentTarget.checked)} />{tp('f.aktiv')}</label>
        <label class="chk"><input type="checkbox" checked={e.nurMeine} onchange={(ev) => einst.setze('nurMeine', ev.currentTarget.checked)} />{tp('f.meine', { n: ich })}</label>
        <label class="chk"><input type="checkbox" checked={e.kernel} onchange={(ev) => einst.setze('kernel', ev.currentTarget.checked)} />{tp('f.kernel')}</label>
        <label class="feld">{tp('f.gruppe')}
          <select value={e.kategorie} onchange={(ev) => einst.setze('kategorie', ev.currentTarget.value)}>
            <option value="alle">{tp('f.alle')}</option>
            {#each ['a', 's', 'u', 'k'] as k (k)}<option value={k}>{tp('k.' + k)}</option>{/each}
          </select>
        </label>
      </Popover>
      <Popover label={tp('t.spalten')} titel={tp('t.spalten')} rechts>
        {#snippet icon()}<Icon name="sliders" size={14} />{/snippet}
        {#each SPALTEN as k (k)}
          <label class="chk"><input type="checkbox" checked={e.spalten.includes(k)} onchange={() => spalteUm(k)} />{tp('c.' + k)}</label>
        {/each}
      </Popover>
      {#if e.modus !== 'liste'}
        <button class="btn ghost small" type="button" onclick={alleAuf} hidden={e.modus !== 'gruppiert'}>{tp('t.alleAuf')}</button>
        <button class="btn ghost small" type="button" onclick={alleZu}>{tp('t.alleZu')}</button>
      {/if}
      <span class="summe num">{tp('t.summe', { n: ergebnis.anzahl, c: cpuText(ergebnis.summe.cpu), r: ramText(ergebnis.summe.rss) })}</span>
    </div>

    <div class="arbeit" class:mit={!!ziel}>
      <div class="liste">
        <Liste items={ergebnis.items} spalten={e.spalten} sort={e.sort} onsort={sortiere} auswahl={ausgewaehlt} onwaehle={waehle} ontoggle={toggle} modus={e.modus} io={daten.io} />
      </div>
      {#if ziel}
        <div class="seite">
          <Details {ziel} onzu={() => (ziel = null)} onwaehle={waehlePid} />
        </div>
      {/if}
    </div>
  {/if}
</div>

<style>
  .page.prozesse {
    container-type: inline-size;
    gap: var(--a-4);
  }
  .rate select,
  .feld select {
    min-height: 30px;
    border: 1px solid var(--linie-feld);
    border-radius: 7px;
    background: var(--flaeche);
    color: var(--text);
    font: inherit;
    font-size: var(--t-sm);
    padding: 0 8px;
  }
  .warnung {
    padding: 6px 12px;
    border-radius: 8px;
    background: var(--warn-weich);
    color: var(--warn-text);
    font-size: var(--t-sm);
  }
  .leistungsblock {
    display: grid;
    gap: var(--a-2);
  }
  .lkopf {
    display: flex;
    align-items: center;
    gap: 12px;
  }
  .titel {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 2px 4px 2px 0;
    border: 0;
    background: none;
    color: var(--text);
    font: inherit;
    font-weight: 640;
    cursor: pointer;
  }
  .pf {
    display: inline-grid;
    transition: transform var(--bew-kurz);
  }
  .pf.auf {
    transform: rotate(90deg);
  }
  .kurz {
    color: var(--text-2);
    font-size: var(--t-sm);
  }
  .werkzeug {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 10px;
  }
  .suche {
    display: flex;
    align-items: center;
    gap: 8px;
    flex: 1 1 260px;
    max-width: 420px;
    height: 36px;
    padding: 0 10px;
    border: 1px solid var(--linie-feld);
    border-radius: var(--r-bedien);
    background: var(--flaeche);
    color: var(--text-3);
  }
  .suche input {
    flex: 1;
    min-width: 0;
    border: 0;
    background: none;
    color: var(--text);
    font: inherit;
    outline: none;
  }
  .suche:focus-within {
    outline: 2px solid var(--fokus-ring);
  }
  .chk {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: var(--t-sm);
    white-space: nowrap;
  }
  .feld {
    display: grid;
    gap: 4px;
    font-size: var(--t-xs);
    color: var(--text-2);
  }
  .summe {
    margin-left: auto;
    color: var(--text-2);
    font-size: var(--t-sm);
  }
  .arbeit {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: var(--a-4);
    align-items: start;
  }
  .arbeit.mit {
    grid-template-columns: minmax(0, 1fr) minmax(360px, 440px);
  }
  .seite {
    position: sticky;
    top: 8px;
    max-height: calc(100vh - 24px);
    overflow: auto;
    border-radius: var(--r-gruppe);
  }
  @container (max-width: 1060px) {
    .arbeit.mit {
      grid-template-columns: minmax(0, 1fr) minmax(330px, 380px);
    }
  }
  @container (max-width: 860px) {
    .arbeit.mit {
      grid-template-columns: minmax(0, 1fr);
    }
    .arbeit.mit .liste {
      display: none;
    }
    .seite {
      position: static;
      max-height: none;
    }
    .detail .werkzeug,
    .detail .leistungsblock {
      display: none;
    }
  }
  @container (max-width: 560px) {
    .summe {
      margin-left: 0;
      width: 100%;
    }
  }
</style>
