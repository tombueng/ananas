<script>
  // Upload queue: one line per file or folder with progress, cancel.
  import { tx } from '../../lib/texte-explorer.js';
  import { bytes } from '../../lib/format.js';
  import { hoch, abbrechen, alleAbbrechen, erledigteWeg, join } from '../../lib/explorer.svelte.js';
  import { sym } from './symbole.js';

  const fertig = $derived(hoch.liste.filter((p) => p.status !== 'wartet' && p.status !== 'laeuft').length);
  const aktiv = $derived(hoch.liste.length - fertig);
  const summe = $derived.by(() => {
    let g = 0;
    let l = 0;
    for (const p of hoch.liste) {
      if (p.art !== 'datei') continue;
      g += p.groesse;
      l += p.status === 'fertig' ? p.groesse : p.geladen;
    }
    return g ? (l / g) * 100 : 100;
  });
  const statusText = { wartet: 'ex.up.wartet', fertig: 'ex.up.fertig', fehler: 'ex.up.fehler', abgebrochen: 'ex.up.abgebrochen', uebersprungen: 'ex.up.uebersprungen' };
</script>

{#if hoch.offen && hoch.liste.length}
  <section class="uebertragungen" aria-label={tx('ex.up.titel')}>
    <header>
      <sym.hochladen size={16} />
      <h3>{tx('ex.up.titel')}</h3>
      <span class="leise num">{tx('ex.up.status', { f: fertig, n: hoch.liste.length })}</span>
      {#if aktiv}
        <button class="btn ghost small" type="button" onclick={alleAbbrechen}>{tx('ex.up.alleAbbrechen')}</button>
      {:else}
        <button class="btn ghost small" type="button" onclick={erledigteWeg}>{tx('ex.up.leeren')}</button>
      {/if}
      <button class="btn ghost icon small" type="button" onclick={() => (hoch.offen = false)} aria-label={tx('ex.up.zu')} title={tx('ex.up.zu')}><sym.zu size={16} /></button>
    </header>
    <div class="fortschritt" role="progressbar" aria-valuemin="0" aria-valuemax="100" aria-valuenow={Math.round(summe)}><i style:width="{summe}%"></i></div>
    <ul>
      {#each hoch.liste as p (p.id)}
        <li class={p.status}>
          {#if p.art === 'ordner'}<sym.ordner size={15} />{:else}<sym.datei size={15} />{/if}
          <span class="name" title={'/' + join(p.freigabe, join(p.pfad, p.name))}>{p.name}</span>
          {#if p.status === 'laeuft' && p.art === 'datei'}
            <span class="balken"><i style:width="{p.groesse ? (p.geladen / p.groesse) * 100 : 100}%"></i></span>
            <span class="num leise">{bytes(p.geladen)} / {bytes(p.groesse)}</span>
          {:else if p.status === 'fehler'}
            <span class="fehler" title={p.fehler}>{tx('ex.up.fehler')}: {p.fehler}</span>
          {:else if p.status !== 'laeuft'}
            <span class="leise">{tx(statusText[p.status])}</span>
          {/if}
          {#if p.status === 'laeuft' || p.status === 'wartet'}
            <button class="btn ghost icon small" type="button" onclick={() => abbrechen(p.id)} aria-label="{tx('ex.up.abbrechen')}: {p.name}" title={tx('ex.up.abbrechen')}><sym.zu size={14} /></button>
          {:else if p.status === 'fertig'}
            <span class="ok"><sym.ok size={15} /></span>
          {/if}
        </li>
      {/each}
    </ul>
  </section>
{/if}

<style>
  .uebertragungen {
    position: absolute;
    right: 12px;
    bottom: 44px;
    z-index: 5;
    width: min(420px, calc(100% - 24px));
    max-height: min(360px, 60%);
    display: flex;
    flex-direction: column;
    border: 1px solid var(--linie-2);
    border-radius: var(--r-ebene);
    background: var(--flaeche);
    box-shadow: var(--tiefe-3);
    overflow: hidden;
  }
  header {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 6px 6px 12px;
    border-bottom: 1px solid var(--linie);
    background: var(--flaeche-2);
  }
  h3 {
    margin: 0;
    font-size: var(--t-sm);
    font-weight: 620;
  }
  header .num {
    flex: 1;
    font-size: var(--t-xs);
  }
  .fortschritt {
    border-radius: 0;
    height: 3px;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 4px 6px;
    overflow: auto;
  }
  li {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 32px;
    font-size: var(--t-xs);
  }
  li :global(svg) {
    flex: none;
    color: var(--text-3);
  }
  .name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: var(--t-sm);
  }
  .balken {
    width: 80px;
    flex: none;
    height: 6px;
  }
  .balken i {
    background: var(--taste);
  }
  .fehler {
    color: var(--fehler-text);
    max-width: 55%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .ok :global(svg) {
    color: var(--ok-text);
  }
  li.abgebrochen .name,
  li.uebersprungen .name {
    opacity: 0.6;
  }
</style>
