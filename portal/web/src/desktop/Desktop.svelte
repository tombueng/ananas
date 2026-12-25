<script>
  // The desktop: wallpaper with the pineapple lattice, app icons (column by
  // column from the top left), widgets, windows, taskbar, start menu and the
  // notification sidebar.
  import { onMount, onDestroy } from 'svelte';
  import Icon from '../components/Icon.svelte';
  import { app as appState } from '../lib/state.svelte.js';
  import { api } from '../lib/api.js';
  import { lage, bereichsLeuchten } from '../lib/lage.svelte.js';
  import { inTenant } from '../lib/tenant.svelte.js';
  import Taskleiste from './Taskleiste.svelte';
  import Fenster from './Fenster.svelte';
  import Starter from './Starter.svelte';
  import Mitteilungen from './Mitteilungen.svelte';
  import Widget from './Widget.svelte';
  import Kontextmenue from './Kontextmenue.svelte';
  import { maximiere, minimiere, einrasten, schliesse, starteApp, desk, ui, laden, speichern, alleApps, appById, appFuerPfad, oeffne, oeffneExtern, aufDesktop, anheften, desktopAn, desktopAus, standardWidgets, widgetHinzu, alleMinimieren, einpassen, WIDGETS, WIDGET_BREITE, TASKLEISTE } from './desktop.svelte.js';
  import { td } from './texte.js';

  let { onlogout } = $props();

  laden(appState.session?.user);
  desktopAn();
  onDestroy(desktopAus);

  onMount(() => {
    standardWidgets();
    // deep link (/containers …): open that app
    const app = location.pathname !== '/' ? appFuerPfad(location.pathname) : null;
    if (app) oeffne(app.id, { path: location.pathname, search: location.search });
    else if (desk.fokus) {
      const f = desk.fenster.find((x) => x.id === desk.fokus && !x.min);
      if (!f) desk.fokus = null;
    }
    einpassen();
    // first start: open the initial setup until it is completed or cancelled
    if (!inTenant())
      api('/api/initial-setup')
        .then((d) => {
          const f = d?.progress;
          if (f && !f.completed && !f.aborted && !app) oeffne('setup');
        })
        .catch(() => {});
    const r = () => einpassen();
    addEventListener('resize', r);
    return () => removeEventListener('resize', r);
  });

  // widgets in the same column do not overlap: a widget that grows pushes
  // the ones below it down (stored positions stay as placed)
  let hoehen = $state({});
  let vw = $state(innerWidth);
  const xVon = (w) => Math.max(0, Math.min(w.x, vw - WIDGET_BREITE - 12));
  const anzeige = $derived.by(() => {
    const ws = [...(desk.widgets || [])].sort((a, b) => a.y - b.y);
    const platz = [];
    const out = {};
    for (const w of ws) {
      const h = hoehen[w.id] || 120;
      const x = xVon(w);
      let y = w.y;
      for (let runde = 0; runde < ws.length; runde++) {
        const stoss = platz.find((p) => Math.abs(p.x - x) < WIDGET_BREITE && y < p.y + p.h + 12 && y + h > p.y);
        if (!stoss) break;
        y = stoss.y + stoss.h + 12;
      }
      out[w.id] = { x, y };
      platz.push({ x, y, h });
    }
    return out;
  });
  const hoeheMelden = (id, h) => {
    if (h && hoehen[id] !== h) hoehen = { ...hoehen, [id]: h };
  };

  const apps = $derived(alleApps(lage.apps?.apps));
  const symbole = $derived(desk.symbole.map((id) => apps.find((a) => a.id === id)).filter(Boolean));
  const leuchten = $derived(bereichsLeuchten());
  const name = (a) => (a.extern ? a.name : td('app.' + a.id));

  function starte(a) {
    starteApp(a);
  }

  function symbolMenue(e, a) {
    e.preventDefault();
    e.stopPropagation();
    const gepinnt = desk.angeheftet.includes(a.id);
    ui.menue = {
      x: e.clientX,
      y: e.clientY,
      items: [
        { label: td('menue.oeffnen'), icon: 'app', run: () => starte(a) },
        ...(a.extern ? [{ label: td('menue.neuerTab'), icon: 'external', run: () => oeffneExtern(a) }] : [{ label: gepinnt ? td('menue.loesen') : td('menue.anheften'), icon: 'pin', run: () => anheften(a.id, !gepinnt) }]),
        { trenner: true },
        { label: td('menue.vomDesktop'), icon: 'trash', run: () => aufDesktop(a.id, false) },
      ],
    };
  }
  function desktopMenue(e) {
    if (e.target.closest('.symbol, .widget, .fenster')) return;
    e.preventDefault();
    ui.menue = {
      x: e.clientX,
      y: e.clientY,
      items: [
        { label: td('menue.widgetHinzu'), icon: 'plus', run: () => (ui.galerie = true) },
        { label: td('menue.erscheinung'), icon: 'sun', run: () => oeffne('appearance') },
        { label: td('menue.alleMin'), icon: 'dashboard', run: alleMinimieren },
        { trenner: true },
        { label: td('leiste.start'), icon: 'apps', run: () => (ui.starter = true) },
      ],
    };
  }

  // start menu and sidebar close on a click elsewhere
  function draussen(e) {
    if (!e.target.closest?.('[data-aufklapper]')) {
      ui.starter = false;
      if (!e.target.closest?.('.mitteilungen')) ui.mitteilungen = false;
    }
  }
  function tasten(e) {
    if (e.key === 'Escape') {
      if (ui.menue) ui.menue = null;
      else if (ui.galerie) ui.galerie = false;
      else if (ui.starter) ui.starter = false;
      else if (ui.mitteilungen) ui.mitteilungen = false;
      else return;
      e.preventDefault();
    }
    // Alt+Shift+arrows/W: focused window (maximise, minimise, snap, close)
    const f = desk.fenster.find((x) => x.id === desk.fokus && !x.min);
    if (f && e.altKey && e.shiftKey && !e.ctrlKey) {
      const k = e.key;
      let ok = true;
      if (k === 'ArrowUp') maximiere(f.id, true);
      else if (k === 'ArrowDown') f.max || f.snap ? ((f.max = false), (f.snap = null), speichern()) : minimiere(f.id);
      else if (k === 'ArrowLeft') einrasten(f.id, 'links');
      else if (k === 'ArrowRight') einrasten(f.id, 'rechts');
      else if (e.code === 'KeyW') schliesse(f.id);
      else ok = false;
      if (ok) {
        e.preventDefault();
        return;
      }
    }
    // Alt+Shift+Space: start menu; Alt+Shift+D: show desktop
    if (e.altKey && e.shiftKey && (e.code === 'Space' || e.code === 'KeyD')) {
      e.preventDefault();
      if (e.code === 'Space') ui.starter = !ui.starter;
      else alleMinimieren();
    }
  }

  // store every change of the layout (debounced)
  $effect(() => {
    JSON.stringify(desk);
    speichern();
  });
</script>

<svelte:window onpointerdown={draussen} onkeydown={tasten} bind:innerWidth={vw} />

<div class="desktop" class:muster={desk.muster} style:--taskleiste="{TASKLEISTE}px" oncontextmenu={desktopMenue} role="application" aria-roledescription="Desktop">
  <Taskleiste {onlogout} />

  <main class="flaeche" id="main" tabindex="-1">
    <ul class="symbole" aria-label={td('desk.symbole')}>
      {#each symbole as a (a.id)}
        {@const l = a.extern ? (a.health === 'up' ? 'ok' : a.health === 'down' ? 'warn' : 'aus') : a.area ? leuchten[a.area]?.led : null}
        <li>
          <button class="symbol" type="button" onclick={() => starte(a)} oncontextmenu={(e) => symbolMenue(e, a)}>
            <span class="kachel" class:fremd={a.extern}>
              <Icon name={a.icon} size={26} />
              {#if l && l !== 'ok'}<span class="led {l}" aria-hidden="true"></span>{/if}
            </span>
            <span class="name">{name(a)}</span>
          </button>
        </li>
      {/each}
    </ul>
    {#if !symbole.length && !(desk.widgets || []).length}
      <p class="leer">{td('desk.leer')}</p>
    {/if}

    {#each desk.widgets || [] as w (w.id)}
      <Widget {w} x={anzeige[w.id]?.x ?? w.x} y={anzeige[w.id]?.y ?? w.y} onhoehe={hoeheMelden} />
    {/each}

    {#each desk.fenster as f (f.id)}
      <Fenster {f} />
    {/each}

    {#if ui.snap}
      <div class="einrast {ui.snap}" aria-hidden="true"></div>
    {/if}
  </main>

  <Starter />
  <Mitteilungen />
  <Kontextmenue />

  {#if ui.galerie}
    <button class="dunkel" type="button" tabindex="-1" aria-hidden="true" onclick={() => (ui.galerie = false)}></button>
    <div class="galerie" role="dialog" aria-label={td('w.galerie')}>
      <header>
        <h2>{td('w.galerie')}</h2>
        <button class="zu" type="button" onclick={() => (ui.galerie = false)} aria-label={td('fenster.zu')}><Icon name="close" size={18} /></button>
      </header>
      <div class="w-raster">
        {#each WIDGETS as typ (typ)}
          <button type="button" class="w-wahl" onclick={() => widgetHinzu(typ)}>
            <Icon name={{ clock: 'clock', system: 'activity', hardware: 'fan', storage: 'storage', notices: 'bell', services: 'server', containers: 'containers', network: 'network', backup: 'archive' }[typ]} size={22} />
            <span>{td('w.' + typ)}</span>
          </button>
        {/each}
      </div>
    </div>
  {/if}
</div>

<style>
  .desktop {
    position: fixed;
    inset: 0;
    overflow: hidden;
    background: linear-gradient(170deg, var(--tapete-1), var(--tapete-2));
    color: var(--text);
  }
  /* pineapple skin: two diagonal line sets, strongest top left, fading out */
  .desktop.muster::before {
    content: '';
    position: absolute;
    inset: 0;
    pointer-events: none;
    background:
      repeating-linear-gradient(56deg, transparent 0 33px, color-mix(in srgb, var(--tapete-muster) 22%, transparent) 33px 34px),
      repeating-linear-gradient(-56deg, transparent 0 33px, color-mix(in srgb, var(--tapete-muster) 22%, transparent) 33px 34px);
    mask-image: radial-gradient(120% 90% at 8% 0%, #000 0%, rgba(0, 0, 0, 0.55) 45%, transparent 85%);
  }
  .flaeche {
    position: absolute;
    inset: var(--taskleiste) 0 0 0;
    outline: none;
  }
  .symbole {
    list-style: none;
    margin: 0;
    padding: 16px 12px;
    height: 100%;
    display: grid;
    grid-auto-flow: column;
    grid-template-rows: repeat(auto-fill, 108px);
    grid-auto-columns: 100px;
    gap: 4px;
    align-content: start;
    justify-content: start;
    width: max-content;
  }
  .symbol {
    display: grid;
    justify-items: center;
    align-content: start;
    gap: 7px;
    width: 100px;
    height: 104px;
    padding: 8px 4px 4px;
    border: 0;
    border-radius: 12px;
    background: none;
    color: var(--text);
    font: inherit;
    cursor: pointer;
  }
  .symbol:hover {
    background: color-mix(in srgb, var(--flaeche) 30%, transparent);
  }
  .symbol:focus-visible {
    outline: 2px solid var(--fokus-ring);
    background: color-mix(in srgb, var(--flaeche) 40%, transparent);
  }
  .kachel {
    position: relative;
    display: grid;
    place-items: center;
    width: 54px;
    height: 54px;
    border-radius: 15px;
    background: linear-gradient(160deg, var(--gehaeuse-taste), var(--gehaeuse-2));
    color: var(--gehaeuse-text);
    box-shadow:
      inset 0 1px 0 rgba(255, 255, 255, 0.09),
      0 6px 16px -6px rgba(0, 0, 0, 0.5);
  }
  .kachel.fremd {
    background: linear-gradient(160deg, var(--taste), color-mix(in srgb, var(--taste) 62%, #000));
    color: var(--taste-text);
  }
  .kachel .led {
    position: absolute;
    top: -3px;
    right: -3px;
    width: 10px;
    height: 10px;
    box-shadow: 0 0 0 2px var(--tapete-1);
  }
  .symbol .name {
    max-width: 96px;
    padding: 1px 6px;
    border-radius: 6px;
    font-size: 12.5px;
    font-weight: 560;
    line-height: 1.25;
    text-align: center;
    background: color-mix(in srgb, var(--grund) 72%, transparent);
  }
  .leer {
    position: absolute;
    left: 50%;
    top: 40%;
    transform: translate(-50%, -50%);
    padding: 12px 18px;
    border-radius: 12px;
    background: color-mix(in srgb, var(--flaeche) 85%, transparent);
    color: var(--text-2);
  }
  .einrast {
    position: absolute;
    z-index: 5000;
    border: 2px solid var(--taste);
    border-radius: 12px;
    background: color-mix(in srgb, var(--taste) 14%, transparent);
    pointer-events: none;
    margin: 6px;
  }
  .einrast.max {
    inset: 0;
  }
  .einrast.links {
    inset: 0 50% 0 0;
  }
  .einrast.rechts {
    inset: 0 0 0 50%;
  }
  .dunkel {
    position: fixed;
    inset: 0;
    z-index: 8500;
    border: 0;
    background: var(--abdunkeln);
  }
  .galerie {
    position: fixed;
    z-index: 8501;
    left: 50%;
    top: 50%;
    transform: translate(-50%, -50%);
    width: min(560px, calc(100vw - 32px));
    padding: 16px 18px 20px;
    border-radius: 16px;
    background: var(--flaeche);
    border: 1px solid var(--linie-2);
    box-shadow: var(--tiefe-3);
  }
  .galerie header {
    display: flex;
    align-items: center;
    margin-bottom: 12px;
  }
  .galerie h2 {
    flex: 1;
    margin: 0;
    font-size: var(--t-md);
  }
  .zu {
    display: grid;
    place-items: center;
    width: 34px;
    height: 34px;
    border: 0;
    border-radius: 8px;
    background: none;
    color: var(--text-2);
    cursor: pointer;
  }
  .w-raster {
    display: grid;
    grid-template-columns: repeat(3, 1fr);
    gap: 8px;
  }
  .w-wahl {
    display: grid;
    justify-items: center;
    gap: 8px;
    padding: 16px 8px;
    border: 1px solid var(--linie);
    border-radius: 12px;
    background: var(--flaeche-2);
    color: var(--text);
    font: inherit;
    font-size: var(--t-sm);
    cursor: pointer;
  }
  .w-wahl:hover {
    border-color: var(--taste);
  }
</style>
