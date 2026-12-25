<script>
  import Dialog from './Dialog.svelte';
  import { confirmState, settle } from '../lib/confirm.svelte.js';
  import { t } from '../lib/i18n.svelte.js';

  let open = $state(false);
  let typed = $state('');
  let decided = false;

  $effect(() => {
    if (confirmState.open) {
      decided = false;
      typed = '';
      open = true;
    }
  });

  const ok = $derived(!confirmState.typeName || typed === confirmState.typeName);

  function decide(yes) {
    if (yes && !ok) return;
    decided = true;
    open = false;
    settle(yes);
  }
  function onclose() {
    if (!decided) settle(false);
  }
</script>

<Dialog bind:open title={confirmState.title} {onclose}>
  {#if confirmState.detail}<p class="muted">{confirmState.detail}</p>{/if}
  {#if confirmState.items?.length}
    <ul class="items">
      {#each confirmState.items as it, i (i)}<li>{it}</li>{/each}
    </ul>
  {/if}
  {#if confirmState.option}
    <label class="option"><input type="checkbox" bind:checked={confirmState.optionValue} />{confirmState.option}</label>
  {/if}
  {#if confirmState.typeName}
    <div class="field type">
      <label for="confirm-type">{t('common.typeToConfirm', { n: confirmState.typeName })}</label>
      <input id="confirm-type" class="input" bind:value={typed} autocomplete="off" spellcheck="false"
        onkeydown={(e) => e.key === 'Enter' && decide(true)} />
    </div>
  {/if}
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => decide(false)}>{t('common.cancel')}</button>
    <!-- svelte-ignore a11y_autofocus -->
    <button class="btn {confirmState.danger ? 'danger solid' : 'primary'}" type="button" autofocus={!confirmState.typeName} disabled={!ok} onclick={() => decide(true)}>
      {confirmState.confirmLabel}
    </button>
  {/snippet}
</Dialog>

<style>
  .items {
    margin: 0 0 var(--sp-3);
    padding-left: 1.2em;
    font-size: var(--fs-sm);
  }
  .option {
    display: flex;
    gap: 10px;
    align-items: center;
    margin-top: var(--sp-3);
    font-weight: 560;
  }
  .type {
    margin-top: var(--sp-3);
  }
  .type label {
    font-weight: 500;
  }
</style>
