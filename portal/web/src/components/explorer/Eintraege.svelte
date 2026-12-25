<script>
  // Folder content as a list (columns, sortable) or as tiles. Mouse:
  // click, Ctrl/Shift-click, double-click, right-click, drag and drop.
  // Keyboard (the whole view is one listbox): arrows, Home/End, Enter,
  // Delete (Shift: permanently), F2, Ctrl+A/C/X/V, Backspace, letters jump.
  import { tick, untrack } from 'svelte';
  import { tx } from '../../lib/texte-explorer.js';
  import { locale } from '../../lib/i18n.svelte.js';
  import { bytes } from '../../lib/format.js';
  import { dateiUrl, endung } from '../../lib/explorer.svelte.js';
  import { sym } from './symbole.js';
  import Vorschau from './Vorschau.svelte';

  let {
    zeilen,
    modus = 'liste',
    freigabe,
    sortierung,
    auswahl,
    fokus = $bindable(''),
    umbenennen = '',
    mitOrdner = false,
    leer = '',
    aktionen,
  } = $props();

  const SCHRITT = 200;
  let anzahl = $state(SCHRITT);
  let anker = '';
  let liste = $state();
  let ende = $state();

  // a new folder starts at the top again
  $effect(() => {
    zeilen;
    untrack(() => {
      anzahl = SCHRITT;
    });
  });
  // more rows when the end comes into view
  $effect(() => {
    if (!ende) return;
    const io = new IntersectionObserver((e) => {
      if (e.some((x) => x.isIntersecting)) anzahl += SCHRITT;
    });
    io.observe(ende);
    return () => io.disconnect();
  });
  const sichtbar = $derived(zeilen.slice(0, anzahl));
  const index = $derived(zeilen.findIndex((z) => z.pfad === fokus));
  const idVon = (p) => 'ex-' + Array.from(p).reduce((h, c) => (Math.imul(h, 31) + c.charCodeAt(0)) | 0, 7).toString(36);

  function auswaehlen(z, ev) {
    if (ev?.ctrlKey || ev?.metaKey) {
      if (auswahl.has(z.pfad)) auswahl.delete(z.pfad);
      else auswahl.add(z.pfad);
      anker = z.pfad;
    } else if (ev?.shiftKey && anker) {
      bereich(anker, z.pfad);
    } else {
      auswahl.clear();
      auswahl.add(z.pfad);
      anker = z.pfad;
    }
    fokus = z.pfad;
  }
  function bereich(von, bis) {
    const a = zeilen.findIndex((z) => z.pfad === von);
    const b = zeilen.findIndex((z) => z.pfad === bis);
    if (a < 0 || b < 0) return;
    auswahl.clear();
    for (let i = Math.min(a, b); i <= Math.max(a, b); i++) auswahl.add(zeilen[i].pfad);
  }

  async function zeige(i) {
    if (i >= anzahl) anzahl = i + SCHRITT;
    await tick();
    liste?.querySelector(`[data-i="${i}"]`)?.scrollIntoView({ block: 'nearest' });
  }

  // columns of the tile view (for up and down)
  function spalten() {
    if (modus !== 'kacheln' || !liste) return 1;
    const k = liste.querySelectorAll('[data-i]');
    if (k.length < 2) return 1;
    const top = k[0].offsetTop;
    let n = 0;
    for (const x of k) {
      if (x.offsetTop !== top) break;
      n++;
    }
    return Math.max(1, n);
  }

  let tippen = '';
  let tippZeit = 0;
  function taste(ev) {
    if (umbenennen || ev.target.closest('input')) return;
    const n = zeilen.length;
    const strg = ev.ctrlKey || ev.metaKey;
    let ziel = -1;
    const i = index;
    switch (ev.key) {
      case 'ArrowDown':
        ziel = i < 0 ? 0 : Math.min(n - 1, i + (modus === 'kacheln' ? spalten() : 1));
        break;
      case 'ArrowUp':
        if (ev.altKey) {
          aktionen.hoch();
          ev.preventDefault();
          return;
        }
        ziel = i < 0 ? 0 : Math.max(0, i - (modus === 'kacheln' ? spalten() : 1));
        break;
      case 'ArrowRight':
        if (ev.altKey) {
          aktionen.vor();
          ev.preventDefault();
          return;
        }
        if (modus === 'kacheln') ziel = Math.min(n - 1, i + 1);
        break;
      case 'ArrowLeft':
        if (ev.altKey) {
          aktionen.zurueck();
          ev.preventDefault();
          return;
        }
        if (modus === 'kacheln') ziel = Math.max(0, i - 1);
        break;
      case 'Home':
        ziel = 0;
        break;
      case 'End':
        ziel = n - 1;
        break;
      case 'PageDown':
        ziel = Math.min(n - 1, Math.max(0, i) + 10);
        break;
      case 'PageUp':
        ziel = Math.max(0, i - 10);
        break;
      case 'Enter':
        if (i >= 0) aktionen.oeffnen(zeilen[i]);
        ev.preventDefault();
        return;
      case ' ':
        if (i >= 0) {
          const p = zeilen[i].pfad;
          if (strg && auswahl.has(p)) auswahl.delete(p);
          else auswahl.add(p);
          anker = p;
        }
        ev.preventDefault();
        return;
      case 'Delete':
        aktionen.loeschen(ev.shiftKey);
        ev.preventDefault();
        return;
      case 'F2':
        if (i >= 0) aktionen.umbenennen(zeilen[i]);
        ev.preventDefault();
        return;
      case 'Backspace':
        aktionen.hoch();
        ev.preventDefault();
        return;
      case 'Escape':
        if (auswahl.size) {
          auswahl.clear();
          ev.preventDefault();
        }
        return;
      case 'ContextMenu':
      case 'F10':
        if (ev.key === 'F10' && !ev.shiftKey) return;
        menueTaste();
        ev.preventDefault();
        return;
    }
    if (strg && !ev.altKey) {
      const k = ev.key.toLowerCase();
      if (k === 'a') {
        for (const z of zeilen) auswahl.add(z.pfad);
      } else if (k === 'c') aktionen.kopieren();
      else if (k === 'x') aktionen.ausschneiden();
      else if (k === 'v') aktionen.einfuegen();
      else return;
      ev.preventDefault();
      return;
    }
    if (ziel < 0 && ev.key.length === 1 && !ev.altKey && !strg && n) {
      // type ahead: jump to the next name starting with the typed letters
      const jetzt = Date.now();
      tippen = jetzt - tippZeit > 800 ? ev.key.toLowerCase() : tippen + ev.key.toLowerCase();
      tippZeit = jetzt;
      const start = tippen.length > 1 ? Math.max(0, i) : i + 1;
      for (let k = 0; k < n; k++) {
        const z = zeilen[(start + k) % n];
        if (z.e.name.toLowerCase().startsWith(tippen)) {
          ziel = (start + k) % n;
          break;
        }
      }
      if (ziel < 0) return;
      ev.preventDefault();
      auswahl.clear();
      auswahl.add(zeilen[ziel].pfad);
      anker = zeilen[ziel].pfad;
      fokus = zeilen[ziel].pfad;
      zeige(ziel);
      return;
    }
    if (ziel < 0 || ziel >= n) return;
    ev.preventDefault();
    const z = zeilen[ziel];
    if (ev.shiftKey) {
      if (!anker) anker = fokus || z.pfad;
      bereich(anker, z.pfad);
    } else if (!strg) {
      auswahl.clear();
      auswahl.add(z.pfad);
      anker = z.pfad;
    }
    fokus = z.pfad;
    zeige(ziel);
  }

  function menueTaste() {
    const i = index;
    const el = i >= 0 ? liste?.querySelector(`[data-i="${i}"]`) : null;
    const r = (el || liste).getBoundingClientRect();
    if (i >= 0 && !auswahl.has(zeilen[i].pfad)) auswaehlen(zeilen[i]);
    aktionen.menue(i >= 0 ? zeilen[i] : null, r.left + 24, r.top + Math.min(r.height, 28));
  }

  function rechtsklick(z, ev) {
    ev.preventDefault();
    ev.stopPropagation();
    if (z && !auswahl.has(z.pfad)) auswaehlen(z);
    if (!z) auswahl.clear();
    aktionen.menue(z, ev.clientX, ev.clientY);
  }

  // ---------------------------------------------------------- drag and drop
  const MIME = 'application/x-ananas-explorer';
  let ueber = $state('');
  function ziehStart(z, ev) {
    if (umbenennen) return ev.preventDefault();
    if (!auswahl.has(z.pfad)) auswaehlen(z);
    const pfade = zeilen.filter((x) => auswahl.has(x.pfad)).map((x) => x.pfad);
    ev.dataTransfer.setData(MIME, JSON.stringify({ freigabe, pfade }));
    ev.dataTransfer.effectAllowed = 'copyMove';
  }
  function ziehUeber(z, ev) {
    if (z.a !== 'ordner' || z.e.broken) return;
    const t = ev.dataTransfer?.types || [];
    if (!t.includes(MIME) && !t.includes('Files')) return;
    if (t.includes(MIME) && auswahl.has(z.pfad)) return;
    ev.preventDefault();
    ev.stopPropagation();
    ev.dataTransfer.dropEffect = t.includes('Files') || ev.ctrlKey ? 'copy' : 'move';
    ueber = z.pfad;
  }
  function ablegen(z, ev) {
    ueber = '';
    const t = ev.dataTransfer?.types || [];
    if (z.a !== 'ordner') return;
    ev.preventDefault();
    ev.stopPropagation();
    if (t.includes(MIME)) {
      try {
        const d = JSON.parse(ev.dataTransfer.getData(MIME));
        aktionen.ablegenIntern(d, z.pfad, ev.ctrlKey);
      } catch {}
    } else if (t.includes('Files')) aktionen.ablegenDateien(ev.dataTransfer, z.pfad);
  }

  // ---------------------------------------------------------- texts
  const fmt = $derived(new Intl.DateTimeFormat(locale(), { dateStyle: 'short', timeStyle: 'short' }));
  const zeit = (u) => (u ? fmt.format(new Date(u * 1000)) : '');
  function typText(z) {
    if (z.a === 'ordner') return z.e.typ === 'l' ? tx('ex.typ.link') : tx('ex.typ.ordner');
    if (z.e.typ === 'l') return tx('ex.typ.link');
    if (z.e.typ === 's') return tx('ex.typ.sonst');
    const x = endung(z.e.name);
    return x ? tx('ex.typ.datei', { e: x.toUpperCase() }) : tx('ex.typ.dateiOhne');
  }
  const rechte = (e) => (e.readable && e.schreibbar ? tx('ex.r.schreiben') : e.readable ? tx('ex.r.lesen') : tx('ex.r.keine'));
  function titel(z) {
    if (z.e.broken) return tx('ex.kaputt');
    if (z.a === 'aussen') return tx('ex.link.aussen');
    return z.e.name;
  }

  // inline rename: the name without its extension is selected
  function feld(el, z) {
    el.value = z.e.name;
    el.focus();
    const p = z.a === 'ordner' ? -1 : z.e.name.lastIndexOf('.');
    el.setSelectionRange(0, p > 0 ? p : z.e.name.length);
    let erledigt = false;
    const fertig = (wert) => {
      if (erledigt) return;
      erledigt = true;
      aktionen.umbenennenFertig(z, wert);
      tick().then(() => liste?.focus());
    };
    const onkey = (ev) => {
      ev.stopPropagation();
      if (ev.key === 'Enter') fertig(el.value.trim());
      else if (ev.key === 'Escape') fertig(null);
    };
    const onblur = () => fertig(el.value.trim());
    el.addEventListener('keydown', onkey);
    el.addEventListener('blur', onblur);
    return { destroy: () => (el.removeEventListener('keydown', onkey), el.removeEventListener('blur', onblur)) };
  }

  const spaltenListe = $derived([
    ['name', 'ex.sp.name'],
    ...(mitOrdner ? [['ordner', 'ex.sp.ordner']] : []),
    ['groesse', 'ex.sp.groesse'],
    ['zeit', 'ex.sp.zeit'],
    ['typ', 'ex.sp.typ'],
    ['rechte', 'ex.sp.rechte'],
  ]);
  // thumbnails come from the server (JPEG, PNG, GIF, WebP, BMP up to 32 MB); everything else keeps its symbol
  const MINI_ENDUNGEN = new Set(['jpg', 'jpeg', 'png', 'gif', 'webp', 'bmp']);
  const vorschauBild = (z) => z.a === 'bild' && z.e.readable && z.e.groesse > 0 && z.e.groesse <= 32 << 20 && z.e.typ === 'f' && MINI_ENDUNGEN.has(endung(z.e.name));
</script>

<div class="rahmen {modus}" class:mitOrdner oncontextmenu={(e) => rechtsklick(null, e)} role="presentation">
  {#if modus === 'liste'}
    <div class="kopf" role="presentation">
      {#each spaltenListe as [f, label] (f)}
        <span class="sp {f}" aria-sort={sortierung.feld === f ? (sortierung.ab ? 'descending' : 'ascending') : undefined}>
          {#if f === 'rechte' || f === 'ordner'}
            {tx(label)}
          {:else}
            <button type="button" onclick={() => aktionen.sortiere(f)}>
              {tx(label)}{#if sortierung.feld === f}<span aria-hidden="true">{sortierung.ab ? ' ▾' : ' ▴'}</span>{/if}
            </button>
          {/if}
        </span>
      {/each}
    </div>
  {/if}
  <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
  <div
    class="eintraege"
    bind:this={liste}
    role="listbox"
    tabindex="0"
    aria-label={tx('ex.dateien')}
    aria-multiselectable="true"
    aria-activedescendant={index >= 0 ? idVon(zeilen[index].pfad) : undefined}
    onkeydown={taste}
    onclick={(e) => e.target === e.currentTarget && auswahl.clear()}
    onfocus={() => !fokus && zeilen.length && (fokus = zeilen[0].pfad)}
  >
    {#each sichtbar as z, i (z.pfad)}
      {@const S = z.sym}
      <!-- svelte-ignore a11y_click_events_have_key_events (die Tastatur bedient die ganze Liste, aria-activedescendant) -->
      <div
        id={idVon(z.pfad)}
        tabindex="-1"
        class="eintrag"
        class:gewaehlt={auswahl.has(z.pfad)}
        class:fokus={fokus === z.pfad}
        class:ueber={ueber === z.pfad}
        class:matt={z.e.broken || z.a === 'aussen' || (z.a === 'ordner' && !z.e.readable) || z.e.name.startsWith('.')}
        class:ausgeschnitten={aktionen.ausgeschnitten(z.pfad)}
        role="option"
        aria-selected={auswahl.has(z.pfad)}
        data-i={i}
        title={titel(z)}
        draggable={!z.e.broken && umbenennen !== z.pfad}
        onclick={(e) => (auswaehlen(z, e), liste.focus({ preventScroll: true }))}
        ondblclick={() => aktionen.oeffnen(z)}
        oncontextmenu={(e) => rechtsklick(z, e)}
        ondragstart={(e) => ziehStart(z, e)}
        ondragover={(e) => ziehUeber(z, e)}
        ondragleave={() => ueber === z.pfad && (ueber = '')}
        ondrop={(e) => ablegen(z, e)}
      >
        <span class="name">
          {#if modus === 'kacheln' && vorschauBild(z)}
            {#key z.pfad + ':' + z.e.zeit + ':' + z.e.groesse}
              <Vorschau url={dateiUrl(freigabe, z.pfad, 'klein')} Sym={S} />
            {/key}
          {:else}
            <span class="sym a-{z.a}" class:pk={z.papierkorb}><S size={modus === 'kacheln' ? 40 : 18} strokeWidth={1.7} aria-hidden="true" /></span>
          {/if}
          {#if umbenennen === z.pfad}
            <input class="umbenennen" use:feld={z} aria-label={tx('ex.umbenennen')} spellcheck="false" autocomplete="off" onclick={(e) => e.stopPropagation()} ondblclick={(e) => e.stopPropagation()} />
          {:else}
            <span class="text">{z.papierkorb ? `${z.e.name} · ${tx('ex.papierkorb')}` : z.e.name}</span>
          {/if}
        </span>
        {#if modus === 'liste'}
          {#if mitOrdner}<span class="ort leise">{z.e.ordner || '/'}</span>{/if}
          <span class="groesse num">{z.a === 'ordner' || z.e.typ === 's' || z.a === 'aussen' ? '' : bytes(z.e.groesse)}</span>
          <span class="zeit num">{zeit(z.e.zeit)}</span>
          <span class="typ">{typText(z)}</span>
          <span class="rechte" class:nurlesen={z.e.readable && !z.e.schreibbar} class:keine={!z.e.readable}>
            {#if !z.e.readable || !z.e.schreibbar}<sym.schloss size={13} aria-hidden="true" />{/if}{rechte(z.e)}
          </span>
        {:else}
          <span class="unter leise">{z.a === 'ordner' ? typText(z) : bytes(z.e.groesse)}</span>
        {/if}
      </div>
    {/each}
    {#if zeilen.length > anzahl}<div class="ende" bind:this={ende} aria-hidden="true"></div>{/if}
    {#if !zeilen.length && leer}<p class="leer" role="presentation">{leer}</p>{/if}
  </div>
</div>

<style>
  .rahmen {
    display: flex;
    flex-direction: column;
    min-height: 0;
    flex: 1;
    container-type: inline-size;
  }
  .kopf,
  .eintrag {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 92px 140px 128px 150px;
    align-items: center;
    gap: 0 var(--a-3);
  }
  .mitOrdner .kopf,
  .mitOrdner.liste .eintrag {
    grid-template-columns: minmax(0, 1fr) minmax(0, 0.7fr) 92px 140px 128px 150px;
  }
  .kopf {
    flex: none;
    padding: 0 var(--a-4) 0 calc(var(--a-4) + 2px);
    min-height: 34px;
    border-bottom: 1px solid var(--linie);
    background: var(--flaeche-2);
    font-size: var(--t-xs);
    font-weight: 600;
    color: var(--text-3);
  }
  .kopf button {
    border: 0;
    background: none;
    padding: 6px 0;
    font: inherit;
    color: inherit;
    cursor: pointer;
  }
  .kopf button:hover {
    color: var(--text);
  }
  .sp.groesse,
  .groesse {
    text-align: right;
  }
  .eintraege {
    flex: 1;
    min-height: 0;
    overflow: auto;
    padding: 4px;
    outline: none;
    overscroll-behavior: contain;
  }
  .eintraege:focus-visible {
    box-shadow: inset 0 0 0 2px var(--taste);
    border-radius: var(--r-gruppe);
  }
  .eintrag {
    position: relative;
    padding: 0 var(--a-4) 0 var(--a-4);
    min-height: 36px;
    border-radius: 7px;
    font-size: var(--t-sm);
    cursor: default;
    user-select: none;
    color: var(--text);
  }
  .eintrag:focus {
    outline: none;
  }
  .eintrag:hover {
    background: var(--flaeche-2);
  }
  .eintrag.gewaehlt {
    background: var(--taste-weich);
  }
  .eintrag.fokus {
    box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--taste) 60%, transparent);
  }
  .eintraege:focus-visible .eintrag.fokus {
    box-shadow: inset 0 0 0 2px var(--taste);
  }
  .eintrag.ueber {
    background: var(--taste-weich);
    box-shadow: inset 0 0 0 2px var(--taste);
  }
  .eintrag.matt .text,
  .eintrag.ausgeschnitten {
    opacity: 0.6;
  }
  .name {
    display: flex;
    align-items: center;
    gap: 10px;
    min-width: 0;
  }
  .text {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .sym {
    display: grid;
    place-items: center;
    flex: none;
    color: var(--text-3);
  }
  .sym.a-ordner {
    color: var(--taste);
  }
  .sym.pk {
    color: var(--text-2);
  }
  .sym.a-bild,
  .sym.a-video {
    color: var(--ok-text);
  }
  .sym.a-pdf,
  .sym.a-archiv {
    color: var(--fehler-text);
  }
  .sym.a-audio {
    color: var(--warn-text);
  }
  .ort,
  .typ,
  .zeit,
  .rechte,
  .groesse {
    color: var(--text-2);
    font-size: var(--t-xs);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .rechte {
    display: flex;
    align-items: center;
    gap: 4px;
  }
  .rechte.nurlesen {
    color: var(--warn-text);
  }
  .rechte.keine {
    color: var(--fehler-text);
  }
  .umbenennen {
    flex: 1;
    min-width: 0;
    height: 28px;
    padding: 0 8px;
    border: 1px solid var(--taste);
    border-radius: 6px;
    background: var(--flaeche);
    color: var(--text);
    font: inherit;
    outline: none;
    box-shadow: 0 0 0 3px color-mix(in srgb, var(--taste) 24%, transparent);
  }
  .leer {
    grid-column: 1 / -1;
    margin: 0;
    padding: var(--a-7) var(--a-5);
    text-align: center;
    color: var(--text-2);
  }
  .ende {
    height: 1px;
  }

  /* ---------- tiles ---------- */
  .kacheln .eintraege {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(118px, 1fr));
    /* rows follow their content; with auto rows a grid taller than its window squeezed the rows until the tiles overlapped */
    grid-auto-rows: max-content;
    align-content: start;
    gap: 6px;
    padding: 8px;
  }
  .kacheln .eintrag {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 2px;
    min-height: 0;
    padding: 10px 6px 8px;
    text-align: center;
  }
  .kacheln .name {
    flex-direction: column;
    gap: 6px;
    width: 100%;
  }
  .kacheln .text {
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
    white-space: normal;
    overflow-wrap: anywhere;
    font-size: var(--t-xs);
    line-height: 1.3;
  }
  .kacheln .sym {
    width: 100%;
    height: 64px;
  }
  .unter {
    font-size: 0.6875rem;
    color: var(--text-3);
  }
  .kacheln .umbenennen {
    width: 100%;
    flex: none;
    text-align: center;
  }

  /* ---------- narrow windows ---------- */
  @container (max-width: 760px) {
    .kopf,
    .eintrag,
    .mitOrdner .kopf,
    .mitOrdner.liste .eintrag {
      grid-template-columns: minmax(0, 1fr) 84px 128px;
    }
    .sp.typ,
    .sp.rechte,
    .sp.ordner,
    .liste .typ,
    .liste .rechte,
    .liste .ort {
      display: none;
    }
  }
  @container (max-width: 480px) {
    .kopf,
    .eintrag,
    .mitOrdner .kopf,
    .mitOrdner.liste .eintrag {
      grid-template-columns: minmax(0, 1fr) 76px;
    }
    .sp.zeit,
    .liste .zeit {
      display: none;
    }
  }
  @media (pointer: coarse) {
    .liste .eintrag {
      min-height: 44px;
    }
  }
</style>
