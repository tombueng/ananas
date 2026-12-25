<script>
  // Progress counters of running apps (GET /api/app-progress): e.g. Immich with
  // media, metadata read, faces detected and smart search (CLIP) as bars.
  // Shown only for apps that are installed and whose container runs.
  import Meter from './Meter.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { i18n } from '../lib/i18n.svelte.js';
  import { tk } from '../lib/texte-katalog.js';
  import { num } from '../lib/format.js';

  const daten = resource('/api/app-progress', { interval: 30_000 });
  const apps = $derived(daten.data?.apps || []);
  const label = (c) => (i18n.lang === 'en' && c.label_en ? c.label_en : c.label);
  const fertig = (c) => c.known && c.of && c.percent >= 100;
</script>

{#if apps.length}
  <section class="abschnitt" aria-labelledby="app-fortschritt" data-testid="app-fortschritt">
    <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="app-fortschritt">{tk('kk.fortschritt')}</h2><span class="neben">{tk('kk.fortschritt.neben')}</span></div>
    <div class="gruppe">
      {#each apps as a (a.app)}
        <div class="zeile" data-testid="fortschritt-{a.app}">
          <span>
            <span class="titel">{a.name}</span>
            {#if a.error}<span class="text block leise small">{tk('kk.fortschritt.fehler', { e: a.error })}</span>{/if}
            <span class="zaehler">
              {#each a.counters as c (c.id)}
                <span class="zeile-z" data-testid="zaehler-{a.app}-{c.id}">
                  <span class="name">{label(c)}</span>
                  {#if !c.known}
                    <span class="leise">–</span>
                  {:else if c.of}
                    <Meter value={c.percent} max={100} level="ok" size="sm" label={label(c)} />
                    <span class="wert">{num(c.value)} / {num(c.total)} ({num(c.percent, 1)} %){#if fertig(c)} ✓{/if}</span>
                  {:else}
                    <span class="wert">{num(c.value)}</span>
                  {/if}
                </span>
              {/each}
            </span>
          </span>
        </div>
      {/each}
    </div>
  </section>
{/if}

<style>
  .zaehler {
    display: grid;
    gap: 6px;
    margin-top: 6px;
    min-width: min(100%, 420px);
  }
  .zeile-z {
    display: grid;
    grid-template-columns: minmax(130px, 1fr) minmax(90px, 2fr) minmax(130px, auto);
    align-items: center;
    gap: 10px;
    font-size: var(--t-sm);
  }
  .wert {
    font-variant-numeric: tabular-nums;
    text-align: right;
    white-space: nowrap;
  }
  @media (max-width: 560px) {
    .zeile-z {
      grid-template-columns: 1fr;
      gap: 3px;
    }
    .wert {
      text-align: left;
    }
  }
</style>
