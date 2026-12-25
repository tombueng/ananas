<script>
  // Log centre: logs of the system, containers, websites, sign-ins and the change log in one viewer
  // (components/logs/Center), the health of the logs and the journald limits (Health), the change log and
  // the background jobs. A tenant account sees only the logs of its own websites.
  import PageHeader from '../components/PageHeader.svelte';
  import Segmented from '../components/Segmented.svelte';
  import AuditLog from '../components/AuditLog.svelte';
  import JobList from '../components/JobList.svelte';
  import Center from '../components/logs/Center.svelte';
  import Health from '../components/logs/Health.svelte';
  import { useRouter } from '../lib/router.svelte.js';
  import { inTenant } from '../lib/tenant.svelte.js';
  import { tl } from '../lib/texte-logs.js';

  const router = useRouter();
  const tenant = inTenant();
  let tab = $state(tenant ? 'logs' : router.query.get('tab') === 'journal' ? 'logs' : router.query.get('tab') || 'logs');
  // a palette command can open a service while the page is open
  const unit = $derived(router.query.get('unit') || '');
</script>

<div class="page">
  <PageHeader title={tl('lg.title')} intro={tenant ? tl('lg.intro.tenant') : tl('lg.intro')} />
  {#if !tenant}
    <div>
      <Segmented bind:value={tab} label={tl('lg.title')} options={[['logs', tl('lg.tab.logs')], ['health', tl('lg.tab.health')], ['audit', tl('lg.tab.changes')], ['jobs', tl('lg.tab.jobs')]]} />
    </div>
  {/if}

  {#if tab === 'audit' && !tenant}
    <AuditLog />
  {:else if tab === 'jobs' && !tenant}
    <JobList />
  {:else if tab === 'health' && !tenant}
    <Health />
  {:else}
    <Center base={tenant ? '/api/hosting/logs' : '/api/logs'} admin={!tenant} {unit} />
  {/if}
</div>
