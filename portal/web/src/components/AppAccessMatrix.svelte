<script>
  // Read-only matrix: which portal account may use which sign-in app, and
  // where a second factor is demanded although the account has none.
  import Loading from './Loading.svelte';
  import ErrorState from './ErrorState.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { ta } from '../lib/texte-anmeldedienst.js';

  const m = resource('/api/app-access');
  const d = $derived(m.data);
  const mfaText = (a) => (a.mfa === 'always' ? ta('ad.mfa.kurz.always') : a.mfa === 'from_origins' ? ta('ad.mfa.kurz.origins', { o: (a.mfa_origins || []).map((x) => ta('ad.herkunft.' + x)).join(', ') }) : '');
</script>

{#if m.loading}
  <Loading rows={4} />
{:else if m.error}
  <ErrorState title={ta('ad.matrix.fehler')} detail={m.error.message} onretry={() => m.reload()} />
{:else if d}
  <p class="leise">{ta('ad.matrix.intro')}</p>
  <div class="tabelle" role="region" aria-label={ta('ad.matrix.titel')} tabindex="0">
    <table>
      <thead>
        <tr>
          <th scope="col">{ta('ad.matrix.benutzer')}</th>
          {#each d.apps as a (a.id)}
            <th scope="col">{a.name || a.id}{#if mfaText(a)}<span class="klein leise block">{mfaText(a)}</span>{/if}</th>
          {/each}
        </tr>
      </thead>
      <tbody>
        {#each d.users as u (u.user)}
          <tr>
            <th scope="row">{u.user}<span class="klein leise block">{u.totp ? ta('ad.matrix.code') : ta('ad.matrix.keincode')}{#if u.standard} · {ta('ad.matrix.normal')}{/if}</span></th>
            {#each d.apps as a (a.id)}
              <td class:ja={u.allowed[a.id]} class:warn={u.no_mfa.includes(a.id)}>
                {#if u.allowed[a.id]}<span aria-label={ta('ad.matrix.darf')}>✓</span>{#if u.no_mfa.includes(a.id)} <span class="klein">{ta('ad.matrix.ohnecode')}</span>{/if}{:else}<span class="leise" aria-label={ta('ad.matrix.darfnicht')}>–</span>{/if}
              </td>
            {/each}
          </tr>
        {/each}
      </tbody>
    </table>
  </div>
{/if}

<style>
  .tabelle { overflow: auto; border: 1px solid var(--linie); border-radius: 8px; }
  table { border-collapse: collapse; width: 100%; font-size: var(--t-sm); }
  th, td { padding: var(--a-2) var(--a-3); text-align: left; border-bottom: 1px solid var(--linie); vertical-align: top; }
  thead th { position: sticky; top: 0; background: var(--flaeche-2, inherit); }
  td.ja { color: var(--ok, inherit); }
  td.warn { color: var(--warn, inherit); }
  .block { display: block; font-weight: 400; }
  .klein { font-size: 0.85em; }
</style>
