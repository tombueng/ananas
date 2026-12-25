<script>
  import Icon from './Icon.svelte';
  let { icon = 'info', title, detail = '', children } = $props();
</script>

<div class="empty">
  <span class="ic"><Icon name={icon} size={22} /></span>
  <div>
    <p class="title">{title}</p>
    {#if detail}<p class="detail">{detail}</p>{/if}
    {#if children}<div class="actions">{@render children()}</div>{/if}
  </div>
</div>

<style>
  .empty {
    display: flex;
    gap: var(--a-4);
    align-items: flex-start;
    padding: var(--a-6);
    border: 1px dashed var(--linie-2);
    border-radius: var(--r-gruppe);
    background: var(--flaeche);
  }
  .ic {
    display: grid;
    place-items: center;
    width: 44px;
    height: 44px;
    border-radius: var(--r-app);
    background: linear-gradient(160deg, #33383f, #1b1e22 70%);
    color: #eef0f2;
    flex: none;
  }
  .title {
    font-stretch: 106%;
    font-size: 1.0625rem;
    font-weight: 620;
    margin: 0 0 var(--a-1);
  }
  .detail {
    color: var(--text-2);
    margin: 0;
    max-width: 62ch;
  }
  .actions {
    margin-top: var(--a-4);
    display: flex;
    gap: var(--a-2);
    flex-wrap: wrap;
  }
</style>
