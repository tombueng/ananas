<script>
  // Apps for tenants: the short list of catalogue apps that are safe to run for a tenant (tenant_ok in the
  // template). Installing them per tenant is not available yet; the page says so and shows the tenant's limits.
  import Icon from './Icon.svelte';
  import Loading from './Loading.svelte';
  import ErrorState from './ErrorState.svelte';
  import EmptyState from './EmptyState.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { errorText } from '../lib/state.svelte.js';
  import { i18n } from '../lib/i18n.svelte.js';
  import { ibytes } from '../lib/format.js';
  import { tt } from '../lib/texte-tenants.js';

  const res = resource('/api/tenant/apps');
  const d = $derived(res.data);
  const desc = (a) => (i18n.lang === 'de' ? a.description : a.description_en || a.description);
  const limitText = $derived(
    d && (d.limits.apps || d.limits.ram_mb)
      ? tt('ta.limits', { a: d.limits.apps || '∞', r: d.limits.ram_mb ? ibytes(d.limits.ram_mb * 1048576) : '∞' })
      : tt('ta.limits.none'),
  );
</script>

<section class="abschnitt" aria-labelledby="ta-h">
  <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="ta-h">{tt('ta.title')}</h2></div>
  {#if res.loading}
    <Loading rows={4} />
  {:else if res.error}
    <ErrorState title={errorText(res.error, tt('ta.title'))} onretry={() => res.reload()} />
  {:else}
    <p class="leise small">{tt('ta.intro')}</p>
    {#if !d.install_available}
      <p class="hinweis" role="note"><Icon name="info" size={16} /><span><b>{tt('ta.pending.title')}</b> {tt('ta.pending.d')}</span></p>
    {/if}
    <p class="leise small">{limitText}</p>
    {#if d.apps.length}
      <div class="gruppe">
        {#each d.apps as a (a.id)}
          <div class="zeile">
            <span class="mitte">
              <span class="titel">{a.name} <span class="etikett">{a.category}</span></span>
              <span class="text">{desc(a)}</span>
            </span>
            <span class="hinten">
              <span class="leise small">{tt('ta.ram', { n: a.memory_mb })}</span>
              {#if a.runs_here}<span class="etikett blau">{tt('ta.status.available')}</span>{:else}<span class="etikett fehler">{tt('ta.noarch')}</span>{/if}
            </span>
          </div>
        {/each}
      </div>
    {:else}
      <EmptyState icon="apps" title={tt('ta.empty')} />
    {/if}
  {/if}
</section>
