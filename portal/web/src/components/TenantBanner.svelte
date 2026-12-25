<script>
  // Shown while a device administrator acts inside a tenant: which tenant, and
  // the way back. Fixed at the top edge so it is never hidden by a window.
  import Icon from './Icon.svelte';
  import { app, toast } from '../lib/state.svelte.js';
  import { isActing, leaveTenant } from '../lib/tenant.svelte.js';
  import { tt } from '../lib/texte-tenants.js';

  // top: below the taskbar (desktop) or the header bar (classic view)
  let { top = '0px' } = $props();
  const sc = $derived(app.session?.scope);
  let busy = $state(false);
  async function back() {
    busy = true;
    try {
      await leaveTenant();
    } catch (e) {
      toast(e.message, 'error', 8000);
      busy = false;
    }
  }
</script>

{#if isActing()}
  <div class="tenant-banner" role="status" style:top={top}>
    <Icon name="users" size={16} />
    <span><b>{tt('tn.banner', { n: sc.tenant_name || sc.tenant })}</b> <span class="d">{tt('tn.banner.d')}</span></span>
    <button class="btn small" type="button" onclick={back} disabled={busy}><Icon name="undo" size={14} />{tt('tn.banner.back')}</button>
  </div>
{/if}

<style>
  .tenant-banner {
    position: fixed;
    left: 50%;
    transform: translateX(-50%);
    z-index: 900;
    display: flex;
    align-items: center;
    gap: var(--a-3);
    max-width: min(920px, calc(100vw - 16px));
    padding: 6px 8px 6px 14px;
    border: 1px solid color-mix(in srgb, var(--warn, #b7791f) 55%, var(--linie));
    border-radius: 12px;
    background: color-mix(in srgb, var(--warn, #b7791f) 16%, var(--flaeche));
    color: var(--text);
    box-shadow: 0 6px 18px rgba(0, 0, 0, 0.22);
    font-size: var(--t-sm);
  }
  .d {
    color: var(--text-2);
  }
  @media (max-width: 760px) {
    .d {
      display: none;
    }
  }
</style>
