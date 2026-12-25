<script>
  // Sign-in service (built-in OpenID Connect provider): tab "Users" is the
  // users and groups page, tab "Apps" the registered apps (clients).
  import PageHeader from '../components/PageHeader.svelte';
  import Segmented from '../components/Segmented.svelte';
  import AnmeldeApps from '../components/SignInApps.svelte';
  import Users from './Users.svelte';
  import AppAccessMatrix from '../components/AppAccessMatrix.svelte';
  import { ta } from '../lib/texte-anmeldedienst.js';
  import { useRouter } from '../lib/router.svelte.js';
  const router = useRouter();

  let reiter = $state(router.query.get('tab') === 'apps' ? 'apps' : router.query.get('tab') === 'access' ? 'access' : 'benutzer');
</script>

<div class="page anmeldedienst">
  <PageHeader title={ta('ad.titel')} intro={ta('ad.intro')} />
  <div>
    <Segmented bind:value={reiter} label={ta('ad.reiter')} options={[['benutzer', ta('ad.reiter.benutzer')], ['apps', ta('ad.reiter.apps')], ['access', ta('ad.reiter.access')]]} />
  </div>
  {#if reiter === 'apps'}
    <AnmeldeApps />
  {:else if reiter === 'access'}
    <AppAccessMatrix />
  {:else}
    <Users eingebettet />
  {/if}
</div>
