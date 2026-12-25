<script>
  // Start menu: every app (system apps and the configured app tiles), with
  // search. Right-click or the ⋯ key: pin, desktop icon, open in a window.
  import Icon from '../components/Icon.svelte';
  import { i18n } from '../lib/i18n.svelte.js';
  import { lage } from '../lib/lage.svelte.js';
  import { starteApp, desk, ui, alleApps, oeffne, oeffneExtern, anheften, aufDesktop } from './desktop.svelte.js';
  import { td } from './texte.js';

  let q = $state('');
  let suche = $state();
  const apps = $derived(alleApps(lage.apps?.apps));
  const name = (a) => (a.extern ? a.name : td('app.' + a.id));
  const passend = $derived.by(() => {
    const s = q.trim().toLowerCase();
    if (!s) return apps;
    return apps.filter((a) => (name(a) + ' ' + (a.description || '') + ' ' + (a.description_en || '') + ' ' + a.id).toLowerCase().includes(s));
  });
  const system = $derived(passend.filter((a) => !a.extern));
  const extern = $derived(passend.filter((a) => a.extern));

  $effect(() => {
    if (ui.starter) {
      q = '';
      queueMicrotask(() => suche?.focus());
    }
  });

  export function starte(a) {
    starteApp(a);
  }

  function menue(e, a) {
    e.preventDefault();
    const r = e.currentTarget.getBoundingClientRect?.();
    const x = e.clientX || r?.right || 0;
    const y = e.clientY || r?.bottom || 0;
    const gepinnt = desk.angeheftet.includes(a.id);
    const aufD = desk.symbole.includes(a.id);
    ui.menue = {
      x,
      y,
      items: [
        { label: td('menue.oeffnen'), icon: 'app', run: () => starte(a) },
        ...(a.extern ? [{ label: td('menue.neuerTab'), icon: 'external', run: () => oeffneExtern(a) }, { label: i18n.lang === 'de' ? 'Im Fenster öffnen' : 'Open in a window', icon: 'monitor', run: () => oeffneExtern(a, { fenster: true }) }] : []),
        { trenner: true },
        { label: gepinnt ? td('menue.loesen') : td('menue.anheften'), icon: 'pin', run: () => anheften(a.id, !gepinnt) },
        { label: aufD ? td('menue.vomDesktop') : td('menue.aufDesktop'), icon: 'dashboard', run: () => aufDesktop(a.id, !aufD) },
      ],
    };
  }

  function tasten(e) {
    if (e.key === 'Escape') {
      ui.starter = false;
      e.preventDefault();
    } else if (e.key === 'Enter' && e.target === suche && passend[0]) {
      starte(passend[0]);
    }
  }
</script>

{#if ui.starter}
  <div class="starter" role="dialog" aria-label={td('leiste.start')} tabindex="-1" onkeydown={tasten} data-aufklapper>
    <label class="suche">
      <Icon name="search" size={18} />
      <input bind:this={suche} bind:value={q} type="search" placeholder={td('start.suchen')} aria-label={td('start.suchen')} autocomplete="off" />
    </label>
    <div class="liste">
      {#if system.length}
        <h2>{td('start.system')}</h2>
        <div class="raster">
          {#each system as a (a.id)}
            <button type="button" class="kachel" onclick={() => starte(a)} oncontextmenu={(e) => menue(e, a)}>
              <span class="symbol"><Icon name={a.icon} size={22} /></span>
              <span class="name">{name(a)}</span>
            </button>
          {/each}
        </div>
      {/if}
      {#if extern.length}
        <h2>{td('start.apps')}</h2>
        <div class="raster">
          {#each extern as a (a.id)}
            <button type="button" class="kachel" onclick={() => starte(a)} oncontextmenu={(e) => menue(e, a)} title={i18n.lang === 'de' ? a.description : a.description_en || a.description}>
              <span class="symbol fremd"><Icon name={a.icon} size={22} /><span class="led {a.health === 'up' ? 'ok' : a.health === 'down' ? 'warn' : 'aus'}"></span></span>
              <span class="name">{a.name}</span>
            </button>
          {/each}
        </div>
      {/if}
      {#if !passend.length}
        <p class="leer">{td('start.keine', { q })}</p>
      {/if}
    </div>
  </div>
{/if}

<style>
  .starter {
    position: fixed;
    top: 52px;
    left: 8px;
    z-index: 8000;
    width: min(640px, calc(100vw - 16px));
    max-height: calc(100dvh - 70px);
    display: flex;
    flex-direction: column;
    background: color-mix(in srgb, var(--flaeche) 96%, transparent);
    backdrop-filter: blur(18px);
    border: 1px solid var(--linie-2);
    border-radius: 16px;
    box-shadow: var(--tiefe-3);
    overflow: hidden;
  }
  .suche {
    display: flex;
    align-items: center;
    gap: 10px;
    margin: 14px 14px 6px;
    padding: 0 12px;
    height: 44px;
    border: 1px solid var(--linie-feld);
    border-radius: 10px;
    background: var(--grund);
    color: var(--text-3);
  }
  .suche:focus-within {
    outline: 2px solid var(--fokus-ring, var(--taste));
    outline-offset: 1px;
  }
  .suche input {
    flex: 1;
    border: 0;
    background: none;
    color: var(--text);
    font: inherit;
    font-size: var(--t-md);
    outline: none;
  }
  .liste {
    overflow-y: auto;
    padding: 4px 14px 16px;
  }
  h2 {
    margin: 14px 4px 8px;
    font-size: var(--t-xs);
    font-weight: 650;
    color: var(--text-3);
    letter-spacing: 0.02em;
  }
  .raster {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(104px, 1fr));
    gap: 4px;
  }
  .kachel {
    display: grid;
    justify-items: center;
    gap: 8px;
    padding: 12px 6px 10px;
    border: 0;
    border-radius: 12px;
    background: none;
    color: var(--text);
    font: inherit;
    cursor: pointer;
  }
  .kachel:hover,
  .kachel:focus-visible {
    background: var(--flaeche-3);
  }
  .symbol {
    position: relative;
    display: grid;
    place-items: center;
    width: 48px;
    height: 48px;
    border-radius: 13px;
    background: linear-gradient(160deg, var(--gehaeuse-taste), var(--gehaeuse-2));
    color: var(--gehaeuse-text);
    box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.08), 0 2px 6px rgba(0, 0, 0, 0.18);
  }
  .symbol.fremd {
    background: linear-gradient(160deg, var(--taste), color-mix(in srgb, var(--taste) 60%, #000));
    color: var(--taste-text);
  }
  .symbol .led {
    position: absolute;
    right: -2px;
    top: -2px;
    width: 9px;
    height: 9px;
    box-shadow: 0 0 0 2px var(--flaeche);
  }
  .name {
    font-size: var(--t-xs);
    font-weight: 540;
    text-align: center;
    line-height: 1.25;
  }
  .leer {
    padding: 20px 4px;
    color: var(--text-2);
  }
</style>
