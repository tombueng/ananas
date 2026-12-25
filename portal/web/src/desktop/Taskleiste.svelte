<script>
  // Taskbar at the top: Start, pinned apps and open windows (one button per
  // app, status light: blue = focused, light = open), search, background
  // tasks, notifications, clock, account menu.
  import Icon from '../components/Icon.svelte';
  import { app as appState } from '../lib/state.svelte.js';
  import { live } from '../lib/live.svelte.js';
  import { meldungen } from '../lib/lage.svelte.js';
  import { jobsState } from '../lib/jobs.svelte.js';
  import { i18n, setLang, locale } from '../lib/i18n.svelte.js';
  import { desk, ui, appById, umschalten, fokussiere, minimiere, schliesse, anheften, aufDesktop, oeffne, setAnsicht } from './desktop.svelte.js';
  import { td } from './texte.js';

  let { onlogout } = $props();

  let jetzt = $state(new Date());
  $effect(() => {
    const iv = setInterval(() => (jetzt = new Date()), 15_000);
    return () => clearInterval(iv);
  });

  const zahl = $derived(meldungen().filter((m) => m.level !== 'info').length);
  const schlimm = $derived(meldungen().some((m) => m.level === 'danger'));

  // pinned apps first, then open windows of other apps
  const knoepfe = $derived.by(() => {
    const ids = [...desk.angeheftet];
    for (const f of [...desk.fenster].sort((a, b) => a.id.localeCompare(b.id, undefined, { numeric: true }))) if (!ids.includes(f.app)) ids.push(f.app);
    return ids.map((id) => {
      const f = desk.fenster.find((x) => x.app === id);
      const a = appById(id);
      return { id, f, icon: f?.icon || a?.icon || 'app', name: f?.name || (a ? td('app.' + id) : id.replace(/^ext:/, '')), extern: !a };
    });
  });

  function klick(k) {
    if (k.f) {
      if (desk.fokus === k.f.id && !k.f.min) minimiere(k.f.id);
      else fokussiere(k.f.id);
    } else umschalten(k.id);
  }
  function menue(e, k) {
    e.preventDefault();
    const gepinnt = desk.angeheftet.includes(k.id);
    ui.menue = {
      x: e.clientX,
      y: e.clientY,
      items: [
        ...(k.f ? [] : [{ label: td('menue.oeffnen'), icon: 'app', run: () => oeffne(k.id) }]),
        ...(k.extern ? [] : [{ label: gepinnt ? td('menue.loesen') : td('menue.anheften'), icon: 'pin', run: () => anheften(k.id, !gepinnt) }]),
        ...(k.extern ? [] : [{ label: desk.symbole.includes(k.id) ? td('menue.vomDesktop') : td('menue.aufDesktop'), icon: 'dashboard', run: () => aufDesktop(k.id, !desk.symbole.includes(k.id)) }]),
        ...(k.f ? [{ trenner: true }, { label: td('fenster.zu'), icon: 'close', run: () => schliesse(k.f.id) }] : []),
      ],
    };
  }

  let ichOffen = $state(false);
  function draussen(e) {
    if (ichOffen && !e.target.closest('.ich-rahmen')) ichOffen = false;
  }
</script>

<svelte:window onclick={draussen} />

<header class="taskleiste">
  <button class="start" type="button" class:an={ui.starter} aria-expanded={ui.starter} aria-label={td('leiste.start')} title={td('leiste.start')} data-aufklapper onclick={() => ((ui.starter = !ui.starter), (ui.mitteilungen = false))}>
    <img src="/ananas.svg" alt="" width="26" height="26" />
    <span class="name">{live.system?.title || appState.meta?.title || 'AnaNAS'}</span>
  </button>

  <nav class="apps" aria-label={td('leiste.offen')}>
    {#each knoepfe as k (k.id)}
      {@const offen = !!k.f}
      {@const vorne = offen && desk.fokus === k.f.id && !k.f.min}
      <button type="button" class="app" class:offen class:vorne onclick={() => klick(k)} oncontextmenu={(e) => menue(e, k)} title={k.name} aria-label={k.name} aria-pressed={vorne}>
        <Icon name={k.icon} size={19} />
        {#if offen}<span class="name">{k.name}</span>{/if}
        <span class="marke" aria-hidden="true"></span>
      </button>
    {/each}
  </nav>

  <div class="rechts">
    <button class="taste" type="button" onclick={() => (appState.paletteOpen = true)} aria-label={td('leiste.suche')} title={td('leiste.suche')} aria-keyshortcuts="Control+K">
      <Icon name="search" size={18} />
    </button>
    {#if jobsState.running}
      <span class="taste jobs" title={td('leiste.vorgaenge', { n: jobsState.running })}>
        <span class="led blau pulsieren" aria-hidden="true"></span><span class="num">{jobsState.running}</span>
        <span class="sr-only">{td('leiste.vorgaenge', { n: jobsState.running })}</span>
      </span>
    {/if}
    <button class="taste" type="button" data-aufklapper aria-expanded={ui.mitteilungen} onclick={() => ((ui.mitteilungen = !ui.mitteilungen), (ui.starter = false))} aria-label={td('leiste.mitteilungen', { n: zahl })} title={td('leiste.mitteilungen', { n: zahl })}>
      <Icon name="bell" size={18} />
      {#if zahl}<span class="blase num" class:rot={schlimm}>{zahl}</span>{/if}
    </button>
    <time class="uhr num" datetime={jetzt.toISOString()}>
      <b>{jetzt.toLocaleTimeString(locale(), { hour: '2-digit', minute: '2-digit' })}</b>
      <span>{jetzt.toLocaleDateString(locale(), { weekday: 'short', day: '2-digit', month: '2-digit' })}</span>
    </time>
    <div class="ich-rahmen">
      <button class="ich" type="button" aria-expanded={ichOffen} onclick={() => (ichOffen = !ichOffen)} aria-label={td('leiste.ich', { u: appState.session?.user })}>
        {(appState.session?.user || '?').slice(0, 1).toUpperCase()}
      </button>
      {#if ichOffen}
        <div class="ich-menue" role="menu">
          <p class="wer"><b>{appState.session?.user}</b></p>
          <button type="button" role="menuitem" onclick={() => ((ichOffen = false), oeffne('account'))}><Icon name="key" size={16} />{td('ich.konto')}</button>
          <button type="button" role="menuitem" onclick={() => ((ichOffen = false), oeffne('appearance'))}><Icon name="sun" size={16} />{td('menue.erscheinung')}</button>
          <button type="button" role="menuitem" onclick={() => ((ichOffen = false), setLang(i18n.lang === 'de' ? 'en' : 'de'))}><Icon name="globe" size={16} />{td('ich.sprache')}</button>
          <button type="button" role="menuitem" onclick={() => ((ichOffen = false), setAnsicht('klassisch'))}><Icon name="layers" size={16} />{td('ich.klassisch')}</button>
          <button type="button" role="menuitem" onclick={() => ((ichOffen = false), (appState.helpOpen = true))}><Icon name="help" size={16} />{td('ich.hilfe')}</button>
          <button type="button" role="menuitem" onclick={onlogout}><Icon name="logout" size={16} />{td('ich.abmelden')}</button>
        </div>
      {/if}
    </div>
  </div>
</header>

<style>
  .taskleiste {
    position: fixed;
    inset: 0 0 auto 0;
    z-index: 6000;
    height: 46px;
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 0 8px;
    background: linear-gradient(180deg, var(--gehaeuse-1), var(--gehaeuse-2));
    box-shadow:
      0 1px 0 var(--gehaeuse-linie),
      0 8px 24px -14px rgba(0, 0, 0, 0.6);
    color: var(--gehaeuse-text);
  }
  button {
    font: inherit;
    color: inherit;
  }
  .start {
    display: flex;
    align-items: center;
    gap: 8px;
    height: 36px;
    padding: 0 12px 0 6px;
    border: 0;
    border-radius: 10px;
    background: none;
    cursor: pointer;
  }
  .start:hover,
  .start.an {
    background: var(--gehaeuse-taste);
  }
  .start img {
    display: block;
  }
  .start .name {
    font-weight: 650;
    font-stretch: var(--breit);
    font-size: var(--t-sm);
    white-space: nowrap;
  }
  .apps {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 2px;
    padding-left: 8px;
    margin-left: 4px;
    border-left: 1px solid var(--gehaeuse-linie);
    overflow: hidden;
  }
  .app {
    position: relative;
    flex: none;
    display: flex;
    align-items: center;
    gap: 8px;
    height: 36px;
    max-width: 200px;
    padding: 0 10px;
    border: 0;
    border-radius: 9px;
    background: none;
    color: var(--gehaeuse-text-2);
    cursor: pointer;
  }
  .app:hover {
    background: var(--gehaeuse-taste);
    color: var(--gehaeuse-text);
  }
  .app.vorne {
    background: var(--gehaeuse-taste);
    color: var(--gehaeuse-text);
  }
  .app .name {
    font-size: var(--t-sm);
    font-weight: 540;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .marke {
    position: absolute;
    left: 50%;
    bottom: 1px;
    width: 0;
    height: 3px;
    border-radius: 2px;
    transform: translateX(-50%);
    background: var(--gehaeuse-text-2);
    transition: width var(--bew-kurz) var(--kurve-aus);
  }
  .app.offen .marke {
    width: 6px;
  }
  .app.vorne .marke {
    width: 18px;
    background: var(--leuchte-blau);
    box-shadow: 0 0 8px var(--leuchte-blau);
  }
  .rechts {
    display: flex;
    align-items: center;
    gap: 2px;
  }
  .taste {
    position: relative;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
    min-width: 36px;
    height: 36px;
    padding: 0 8px;
    border: 0;
    border-radius: 9px;
    background: none;
    color: var(--gehaeuse-text-2);
    cursor: pointer;
  }
  button.taste:hover,
  button.taste[aria-expanded='true'] {
    background: var(--gehaeuse-taste);
    color: var(--gehaeuse-text);
  }
  .jobs {
    cursor: default;
    font-size: var(--t-sm);
  }
  .blase {
    position: absolute;
    top: 3px;
    right: 2px;
    min-width: 16px;
    height: 16px;
    padding: 0 4px;
    border-radius: 8px;
    background: var(--leuchte-bernstein);
    color: #2a1a00;
    font: 700 10.5px/16px var(--schrift);
    text-align: center;
  }
  .blase.rot {
    background: var(--leuchte-rot);
    color: #fff;
  }
  .uhr {
    display: grid;
    justify-items: end;
    padding: 0 10px;
    line-height: 1.1;
  }
  .uhr b {
    font-size: var(--t-sm);
    font-weight: 620;
  }
  .uhr span {
    font-size: 11px;
    color: var(--gehaeuse-text-3);
  }
  .ich-rahmen {
    position: relative;
  }
  .ich {
    width: 32px;
    height: 32px;
    border: 0;
    border-radius: 50%;
    background: var(--taste);
    color: var(--taste-text);
    font-weight: 680;
    cursor: pointer;
  }
  .ich-menue {
    position: absolute;
    right: 0;
    top: 42px;
    width: 240px;
    padding: 6px;
    background: var(--flaeche);
    color: var(--text);
    border: 1px solid var(--linie-2);
    border-radius: 12px;
    box-shadow: var(--tiefe-3);
  }
  .wer {
    margin: 0 0 4px;
    padding: 8px 10px;
    border-bottom: 1px solid var(--linie);
  }
  .ich-menue button {
    display: flex;
    align-items: center;
    gap: 10px;
    width: 100%;
    min-height: 36px;
    padding: 0 10px;
    border: 0;
    border-radius: 8px;
    background: none;
    text-align: left;
    cursor: pointer;
    font-size: var(--t-sm);
  }
  .ich-menue button:hover {
    background: var(--flaeche-3);
  }
  @media (max-width: 1200px) {
    .app .name {
      display: none;
    }
  }
</style>
