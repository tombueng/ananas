<script>
  // UPS panel (NUT, read only). Renders nothing unless [ups] is enabled.
  import Icon from './Icon.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { duration, num } from '../lib/format.js';

  const r = resource('/api/ups', { interval: 15_000 });
  const u = $derived(r.data);
  const st = $derived(u?.state);
  const level = $derived(!u?.available ? 'warn' : u.shutdown_recommended || st?.status === 'LB' ? 'danger' : u.on_battery ? 'warn' : 'ok');
</script>

{#if u?.enabled}
  <section class="panel" aria-labelledby="ups-h">
    <div class="panel-head">
      <h2 id="ups-h"><Icon name="ups" />{t('ups.title')}</h2>
      <span class="badge {level}"><span class="led {level === 'danger' ? 'fehler' : level}" aria-hidden="true"></span>{u.available ? t('ups.status.' + (st?.status || 'unknown')) : t('ups.unavailable')}</span>
    </div>
    {#if u.available}
      <dl class="ups-grid">
        <div><dt>{t('ups.charge')}</dt><dd class="num">{st?.charge != null ? num(st.charge) + ' %' : '–'}</dd></div>
        <div><dt>{t('ups.runtime')}</dt><dd class="num">{st?.runtime != null ? duration(st.runtime) : '–'}</dd></div>
        <div><dt>{t('ups.load')}</dt><dd class="num">{st?.load != null ? num(st.load) + ' %' : '–'}</dd></div>
        <div><dt>{t('ups.voltage')}</dt><dd class="num">{st?.voltage != null ? num(st.voltage, 0) + ' V' : '–'}</dd></div>
        {#if st?.model}<div class="wide"><dt>{t('ups.model')}</dt><dd>{st.model}</dd></div>{/if}
      </dl>
      {#if u.shutdown_recommended}<p class="small warn-text" role="alert">{t('ups.shutdownDue')}</p>{/if}
    {:else}
      <p class="muted small">{u.error}</p>
    {/if}
    <p class="muted small">{t('ups.intro')}</p>
  </section>
{/if}

<style>
  .ups-grid {
    margin: 0;
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(9rem, 1fr));
    gap: var(--sp-3);
  }
  .ups-grid dt {
    color: var(--muted);
    font-size: var(--fs-sm);
  }
  .ups-grid dd {
    margin: 0;
    font-size: var(--fs-lg, 1.25rem);
  }
  .ups-grid .wide {
    grid-column: 1 / -1;
  }
  .warn-text {
    color: var(--danger, #c0392b);
  }
</style>
