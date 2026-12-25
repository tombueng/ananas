<script>
  import Icon from './Icon.svelte';
  import { app } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  let { title, intro = '', children } = $props();
</script>

<header class="ph">
  <div class="txt">
    <h1 tabindex="-1">{title}</h1>
    {#if intro}<p class="page-intro">{intro}</p>{/if}
  </div>
  <div class="toolbar">
    {#if children}{@render children()}{/if}
    <button class="btn ghost small" type="button" onclick={() => (app.helpOpen = true)}>
      <Icon name="help" size={16} />{t('nav.help')}
    </button>
  </div>
</header>

<style>
  .ph {
    display: flex;
    justify-content: space-between;
    align-items: flex-end;
    gap: var(--a-5);
    flex-wrap: wrap;
  }
  .txt {
    display: grid;
    gap: var(--a-2);
    min-width: 0;
    max-width: 72ch;
  }
  h1 {
    font-stretch: var(--breit);
    font-size: var(--t-xl);
    font-weight: 600;
    letter-spacing: -0.022em;
  }
  @container (max-width: 1023px) {
    h1 {
      font-size: 1.625rem;
    }
  }
</style>
