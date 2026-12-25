<script>
  // One window: title bar (drag, double-click maximises, snap to the screen
  // edges), eight resize handles, the page of the app with its own route.
  import { setContext, untrack } from 'svelte';
  import Icon from '../components/Icon.svelte';
  import Loading from '../components/Loading.svelte';
  import { routes } from '../lib/router.svelte.js';
  import { expandHost } from '../lib/format.js';
  import { bereichsLeuchten } from '../lib/lage.svelte.js';
  import { desk, ui, appById, fokussiere, schliesse, minimiere, maximiere, speichern, SETTINGS, TASKLEISTE } from './desktop.svelte.js';
  import { seiten } from './seiten.js';
  import { td } from './texte.js';

  let { f } = $props();

  const app = $derived(appById(f.app));
  const extern = $derived(!!f.url);
  const aktiv = $derived(desk.fokus === f.id);
  const leuchten = $derived(bereichsLeuchten());
  const led = $derived(app?.area ? leuchten[app.area]?.led : 'aus');

  // the window's own route: pages read it through useRouter()
  const route = $state(untrack(() => ({ path: f.path, query: new URLSearchParams(f.search || '') })));
  setContext('fenster-router', route);
  $effect(() => {
    route.path = f.path;
    route.query = new URLSearchParams(f.search || '');
  });

  const seitenKey = $derived.by(() => {
    if (extern) return '';
    if (f.app === 'appearance') return 'appearance';
    if (f.path.startsWith('/help')) return 'help';
    return routes.find((r) => r.path === f.path)?.key || 'dashboard';
  });
  let geladen = $state.raw({});
  let fehler = $state('');
  $effect(() => {
    const k = seitenKey;
    if (!k || geladen[k] || !seiten[k]) return;
    seiten[k]()
      .then((m) => (geladen = { ...geladen, [k]: m.default }))
      .catch((e) => (fehler = e.message));
  });
  const Seite = $derived(geladen[seitenKey]);

  const titel = $derived.by(() => {
    if (extern) return f.name || (app ? td('app.' + f.app) : f.app.slice(4));
    const name = td('app.' + f.app);
    if (f.app === 'settings') {
      const s = SETTINGS.find(([p]) => p === f.path);
      return s ? `${name} · ${td(s[1])}` : name;
    }
    return name;
  });

  // geometry: maximised and snapped windows fill (half) the desktop
  let vw = $state(innerWidth);
  let vh = $state(innerHeight);
  const geo = $derived.by(() => {
    const w = vw;
    const h = vh - TASKLEISTE;
    if (f.max) return { x: 0, y: 0, w, h };
    if (f.snap === 'links') return { x: 0, y: 0, w: Math.round(w / 2), h };
    if (f.snap === 'rechts') return { x: Math.round(w / 2), y: 0, w: w - Math.round(w / 2), h };
    return { x: f.x, y: f.y, w: f.w, h: f.h };
  });

  // ---------------------------------------------------------- drag
  let zug = null;
  function ziehenStart(e) {
    if (e.button !== 0 || e.target.closest('button')) return;
    fokussiere(f.id);
    const g = geo;
    // dragging a maximised window: restore it under the pointer
    if (f.max || f.snap) {
      const anteil = (e.clientX - g.x) / g.w;
      f.max = false;
      f.snap = null;
      f.x = Math.round(e.clientX - f.w * anteil);
      f.y = 0;
    }
    zug = { art: 'ziehen', sx: e.clientX, sy: e.clientY, x: f.x, y: f.y };
    e.currentTarget.setPointerCapture(e.pointerId);
  }
  function groesseStart(e, kante) {
    if (e.button !== 0) return;
    fokussiere(f.id);
    if (f.max || f.snap) {
      Object.assign(f, geo, { max: false, snap: null });
    }
    zug = { art: kante, sx: e.clientX, sy: e.clientY, x: f.x, y: f.y, w: f.w, h: f.h };
    e.currentTarget.setPointerCapture(e.pointerId);
    e.stopPropagation();
  }
  const MIN_W = 380;
  const MIN_H = 260;
  function bewegen(e) {
    if (!zug) return;
    const dx = e.clientX - zug.sx;
    const dy = e.clientY - zug.sy;
    const W = innerWidth;
    const H = innerHeight - TASKLEISTE;
    if (zug.art === 'ziehen') {
      f.x = Math.max(-f.w + 120, Math.min(W - 120, zug.x + dx));
      f.y = Math.max(0, Math.min(H - 36, zug.y + dy));
      ui.snap = e.clientY <= TASKLEISTE + 2 ? 'max' : e.clientX <= 4 ? 'links' : e.clientX >= W - 5 ? 'rechts' : null;
      return;
    }
    const k = zug.art;
    if (k.includes('e')) f.w = Math.max(MIN_W, Math.min(W - zug.x, zug.w + dx));
    if (k.includes('s')) f.h = Math.max(MIN_H, Math.min(H - zug.y, zug.h + dy));
    if (k.includes('w')) {
      const w = Math.max(MIN_W, zug.w - dx);
      f.x = zug.x + zug.w - w;
      f.w = w;
    }
    if (k.includes('n')) {
      const h = Math.max(MIN_H, zug.h - dy);
      const y = Math.max(0, zug.y + zug.h - h);
      f.h = zug.y + zug.h - y;
      f.y = y;
    }
  }
  function ende() {
    if (!zug) return;
    if (zug.art === 'ziehen' && ui.snap) {
      if (ui.snap === 'max') f.max = true;
      else f.snap = ui.snap;
    }
    ui.snap = null;
    zug = null;
    speichern();
  }

  const kanten = ['n', 's', 'e', 'w', 'ne', 'nw', 'se', 'sw'];
</script>

<svelte:window bind:innerWidth={vw} bind:innerHeight={vh} />

<div
  class="fenster"
  class:aktiv
  class:max={f.max || f.snap}
  class:versteckt={f.min}
  style:left="{geo.x}px"
  style:top="{geo.y}px"
  style:width="{geo.w}px"
  style:height="{geo.h}px"
  style:z-index={f.z}
  aria-label={titel}
  role="dialog"
  aria-modal="false"
  onpointerdowncapture={() => desk.fokus !== f.id && fokussiere(f.id)}
  data-fenster={f.id}
>
  <!-- svelte-ignore a11y_no_static_element_interactions (Ziehen mit der Maus; per Tastatur: Alt+Umschalt+Pfeile) -->
  <header class="kopf" onpointerdown={ziehenStart} onpointermove={bewegen} onpointerup={ende} onpointercancel={ende} ondblclick={(e) => !e.target.closest('button') && maximiere(f.id)}>
    <span class="symbol" aria-hidden="true"><Icon name={f.icon || app?.icon || 'app'} size={16} /></span>
    <span class="led {led}" aria-hidden="true"></span>
    <h2 class="titel">{titel}</h2>
    {#if extern}
      <a class="knopf" href={expandHost(f.url)} target="_blank" rel="noopener noreferrer" title={td('menue.neuerTab')} aria-label={td('menue.neuerTab')}><Icon name="external" size={15} /></a>
    {/if}
    <button class="knopf" type="button" onclick={() => minimiere(f.id)} title={td('fenster.min')} aria-label={td('fenster.min')}><span class="strich" aria-hidden="true"></span></button>
    <button class="knopf" type="button" onclick={() => maximiere(f.id)} title={f.max || f.snap ? td('fenster.wieder') : td('fenster.max')} aria-label={f.max || f.snap ? td('fenster.wieder') : td('fenster.max')}>
      <span class="rahmen-symbol" class:doppelt={f.max || f.snap} aria-hidden="true"></span>
    </button>
    <button class="knopf zu" type="button" onclick={() => schliesse(f.id)} title={td('fenster.zu')} aria-label={td('fenster.zu')}><Icon name="close" size={16} /></button>
  </header>

  <div class="koerper" class:mit-leiste={f.app === 'settings'}>
    {#if f.app === 'settings'}
      <nav class="abschnitte" aria-label={td('app.settings')}>
        {#each SETTINGS as [p, label, icon] (p)}
          <a href={p} aria-current={f.path === p ? 'page' : undefined}><Icon name={icon} size={17} />{td(label)}</a>
        {/each}
      </nav>
    {/if}
    <div class="inhalt" class:extern>
      {#if extern}
        {#if !f.embed}<p class="hinweis"><Icon name="info" size={15} />{td('fenster.extern')}</p>{/if}
        <iframe title={titel} src={expandHost(f.url)} referrerpolicy="no-referrer" allow="fullscreen; clipboard-write"></iframe>
      {:else if Seite}
        {#key seitenKey}
          <Seite />
        {/key}
      {:else if fehler}
        <p class="muted">{td('fenster.fehler', { e: fehler })}</p>
        <p><button class="btn" type="button" onclick={() => location.reload()}>{td('fenster.neuladen')}</button></p>
      {:else}
        <Loading rows={6} />
      {/if}
    </div>
  </div>

  {#if !f.max && !f.snap}
    {#each kanten as k (k)}
      <span class="griff {k}" aria-hidden="true" onpointerdown={(e) => groesseStart(e, k)} onpointermove={bewegen} onpointerup={ende} onpointercancel={ende}></span>
    {/each}
  {/if}
</div>

<style>
  .fenster {
    position: absolute;
    display: flex;
    flex-direction: column;
    min-width: 0;
    background: var(--grund);
    border: 1px solid var(--linie-2);
    border-radius: var(--r-app);
    box-shadow: var(--tiefe-2);
    overflow: hidden;
    contain: layout paint;
  }
  .fenster.aktiv {
    box-shadow: var(--tiefe-3);
    border-color: color-mix(in srgb, var(--taste) 45%, var(--linie-2));
  }
  .fenster.max {
    border-radius: 0;
    border-width: 0;
  }
  .fenster.versteckt {
    display: none;
  }
  .kopf {
    flex: none;
    display: flex;
    align-items: center;
    gap: 8px;
    height: 40px;
    padding: 0 6px 0 12px;
    background: var(--fenster-kopf);
    border-bottom: 1px solid var(--linie);
    cursor: default;
    user-select: none;
    touch-action: none;
  }
  .symbol {
    display: grid;
    place-items: center;
    width: 24px;
    height: 24px;
    border-radius: 7px;
    background: var(--gehaeuse-taste);
    color: var(--gehaeuse-text);
  }
  .led {
    width: 7px;
    height: 7px;
  }
  .titel {
    flex: 1;
    min-width: 0;
    margin: 0;
    font-size: var(--t-sm);
    font-weight: 620;
    font-stretch: var(--breit);
    color: var(--text-2);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .aktiv .titel {
    color: var(--text);
  }
  .knopf {
    display: grid;
    place-items: center;
    width: 32px;
    height: 28px;
    border: 0;
    border-radius: 7px;
    background: none;
    color: var(--text-2);
    cursor: pointer;
  }
  .knopf:hover {
    background: var(--flaeche-3);
    color: var(--text);
  }
  .knopf.zu:hover {
    background: var(--fehler-weich);
    color: var(--fehler-text);
  }
  .strich {
    width: 11px;
    height: 1.5px;
    background: currentColor;
    margin-top: 6px;
  }
  .rahmen-symbol {
    width: 10px;
    height: 10px;
    border: 1.5px solid currentColor;
    border-radius: 2px;
  }
  .rahmen-symbol.doppelt {
    width: 8px;
    height: 8px;
    box-shadow: 2px -2px 0 -0.5px var(--fenster-kopf), 3px -3px 0 0 currentColor;
  }
  .koerper {
    flex: 1;
    min-height: 0;
    display: flex;
  }
  .abschnitte {
    flex: none;
    width: 210px;
    padding: 12px 8px;
    border-right: 1px solid var(--linie);
    background: var(--flaeche-2);
    display: grid;
    align-content: start;
    gap: 2px;
    overflow-y: auto;
  }
  .abschnitte a {
    display: flex;
    align-items: center;
    gap: 10px;
    min-height: 36px;
    padding: 0 10px;
    border-radius: 8px;
    color: var(--text-2);
    text-decoration: none;
    font-weight: 540;
    font-size: var(--t-sm);
  }
  .abschnitte a:hover {
    background: var(--flaeche-3);
    color: var(--text);
  }
  .abschnitte a[aria-current] {
    background: var(--taste-weich);
    color: var(--text);
    box-shadow: inset 3px 0 0 var(--taste);
  }
  .inhalt {
    container-type: inline-size;
    flex: 1;
    min-width: 0;
    overflow: auto;
    padding: var(--a-6) var(--a-7) var(--a-8);
    overscroll-behavior: contain;
  }
  .inhalt :global(.page) {
    gap: var(--a-6);
  }
  .inhalt.extern {
    padding: 0;
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }
  .hinweis {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 0;
    padding: 6px 12px;
    font-size: var(--t-xs);
    color: var(--text-3);
    border-bottom: 1px solid var(--linie);
    background: var(--flaeche-2);
  }
  iframe {
    flex: 1;
    width: 100%;
    border: 0;
    background: var(--flaeche);
  }
  .griff {
    position: absolute;
    z-index: 2;
    touch-action: none;
  }
  .griff.n,
  .griff.s {
    left: 10px;
    right: 10px;
    height: 6px;
    cursor: ns-resize;
  }
  .griff.e,
  .griff.w {
    top: 10px;
    bottom: 10px;
    width: 6px;
    cursor: ew-resize;
  }
  .griff.n { top: -3px; }
  .griff.s { bottom: -3px; }
  .griff.e { right: -3px; }
  .griff.w { left: -3px; }
  .griff.ne,
  .griff.nw,
  .griff.se,
  .griff.sw {
    width: 14px;
    height: 14px;
  }
  .griff.ne { top: -3px; right: -3px; cursor: nesw-resize; }
  .griff.sw { bottom: -3px; left: -3px; cursor: nesw-resize; }
  .griff.nw { top: -3px; left: -3px; cursor: nwse-resize; }
  .griff.se { bottom: -3px; right: -3px; cursor: nwse-resize; }
  @media (prefers-reduced-motion: no-preference) {
    .fenster:not(.versteckt) {
      animation: auf var(--bew-mittel) var(--kurve-aus);
    }
  }
  @keyframes auf {
    from {
      opacity: 0;
      transform: scale(0.985);
    }
  }
</style>
