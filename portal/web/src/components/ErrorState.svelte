<script>
  import Icon from './Icon.svelte';
  import { t } from '../lib/i18n.svelte.js';
  let { title, detail = '', onretry = null } = $props();
</script>

<div class="err" role="alert">
  <span class="ic"><Icon name="danger" size={20} /></span>
  <div class="body">
    <p class="title">{title}</p>
    {#if detail}<p class="detail">{detail}</p>{/if}
  </div>
  {#if onretry}
    <button class="btn small" type="button" onclick={onretry}><Icon name="refresh" size={15} />{t('common.retry')}</button>
  {/if}
</div>

<style>
  .err {
    display: flex;
    align-items: flex-start;
    gap: var(--sp-3);
    padding: var(--sp-3) var(--sp-4);
    border: 1px solid color-mix(in srgb, var(--danger) 35%, var(--line));
    background: var(--danger-soft);
    border-radius: var(--r-md);
  }
  .ic {
    color: var(--danger);
    padding-top: 2px;
  }
  .body {
    flex: 1;
    min-width: 0;
  }
  .title {
    margin: 0;
    font-weight: 650;
  }
  .detail {
    margin: var(--sp-1) 0 0;
    color: var(--muted);
    font-size: var(--fs-sm);
    overflow-wrap: anywhere;
  }
</style>
