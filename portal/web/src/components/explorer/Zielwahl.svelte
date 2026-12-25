<script>
  // Destination of "move to" / "copy to": a small folder browser over all
  // shared folders the user may open.
  import Dialog from '../Dialog.svelte';
  import { api } from '../../lib/api.js';
  import { tx, fehlerText } from '../../lib/texte-explorer.js';
  import { listeUrl, exIn, join, art } from '../../lib/explorer.svelte.js';
  import { sym } from './symbole.js';

  let { open = $bindable(false), freigaben, start, titel, knopf, onwahl } = $props();

  let f = $state('');
  let p = $state('');
  let ordner = $state.raw([]);
  let schreibbar = $state(false);
  let fehler = $state('');
  let laedt = $state(false);

  $effect(() => {
    if (open) {
      f = start.freigabe;
      p = start.pfad;
    }
  });
  $effect(() => {
    const ff = f;
    const pp = p;
    if (!open || !ff) return;
    let aktiv = true;
    laedt = true;
    fehler = '';
    api(listeUrl(ff, pp))
      .then((d0) => {
        const d = exIn(d0);
        if (!aktiv) return;
        ordner = d.eintraege
          .filter((e) => art(e) === 'ordner' && e.readable && !e.broken && !e.name.startsWith('.'))
          .map((e) => e.name)
          .sort((a, b) => a.localeCompare(b, undefined, { numeric: true, sensitivity: 'base' }));
        schreibbar = d.schreibbar;
      })
      .catch((e) => {
        if (!aktiv) return;
        ordner = [];
        schreibbar = false;
        fehler = fehlerText(e);
      })
      .finally(() => aktiv && (laedt = false));
    return () => (aktiv = false);
  });
  const teile = $derived(p ? p.split('/') : []);
</script>

<Dialog bind:open title={titel}>
  <div class="zw">
    <label class="field">
      <span class="sr-only">{tx('ex.freigaben')}</span>
      <select class="input" bind:value={f} onchange={() => (p = '')}>
        {#each freigaben as fr (fr.name)}<option value={fr.name}>{fr.name}</option>{/each}
      </select>
    </label>
    <nav class="krumen" aria-label={tx('ex.pfad')}>
      <button type="button" onclick={() => (p = '')}><sym.freigabe size={14} />{f}</button>
      {#each teile as t, i (i)}
        <span aria-hidden="true">›</span>
        <button type="button" onclick={() => (p = teile.slice(0, i + 1).join('/'))}>{t}</button>
      {/each}
    </nav>
    <div class="liste" aria-busy={laedt}>
      {#if fehler}
        <p class="hinweis fehler">{fehler}</p>
      {:else if !ordner.length && !laedt}
        <p class="leise">{tx('ex.ziel.keineOrdner')}</p>
      {/if}
      {#each ordner as o (o)}
        <button type="button" class="ordner" ondblclick={() => (p = join(p, o))} onclick={() => (p = join(p, o))}>
          <sym.ordner size={17} />{o}
        </button>
      {/each}
    </div>
  </div>
  {#snippet footer()}
    {#if !schreibbar && !laedt && !fehler}<span class="etikett warn links">{tx('ex.nurLesen')}</span>{/if}
    <button class="btn" type="button" onclick={() => (open = false)}>{tx('ex.up.abbrechen')}</button>
    <button class="btn primary" type="button" disabled={!schreibbar || laedt} onclick={() => ((open = false), onwahl({ freigabe: f, pfad: p }))}>{knopf}</button>
  {/snippet}
</Dialog>

<style>
  .zw {
    display: grid;
    gap: var(--a-3);
  }
  .krumen {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px;
    font-size: var(--t-sm);
    color: var(--text-3);
  }
  .krumen button {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    border: 0;
    background: none;
    padding: 3px 6px;
    border-radius: 6px;
    color: var(--text);
    font: inherit;
    cursor: pointer;
  }
  .krumen button:hover {
    background: var(--flaeche-3);
  }
  .liste {
    display: grid;
    align-content: start;
    gap: 2px;
    height: 280px;
    overflow: auto;
    padding: 4px;
    border: 1px solid var(--linie);
    border-radius: var(--r-sm);
    background: var(--flaeche-2);
  }
  .liste p {
    margin: var(--a-3);
  }
  .ordner {
    display: flex;
    align-items: center;
    gap: 10px;
    min-height: 34px;
    padding: 0 10px;
    border: 0;
    border-radius: 7px;
    background: none;
    color: var(--text);
    font: inherit;
    font-size: var(--t-sm);
    text-align: left;
    cursor: pointer;
  }
  .ordner :global(svg) {
    color: var(--taste);
    flex: none;
  }
  .ordner:hover,
  .ordner:focus-visible {
    background: var(--taste-weich);
  }
  .links {
    margin-right: auto;
  }
</style>
