<script>
  // A question with several answers (replace / keep both / skip) and an
  // optional "for all" checkbox. antwort(wert, alle) is called once.
  import Dialog from '../Dialog.svelte';

  let { frage = $bindable(null) } = $props();
  let open = $state(false);
  let alle = $state(false);
  let beantwortet = false;

  $effect(() => {
    if (frage) {
      open = true;
      alle = false;
      beantwortet = false;
    }
  });
  function antworte(wert) {
    if (beantwortet || !frage) return;
    beantwortet = true;
    const f = frage;
    open = false;
    frage = null;
    f.antwort(wert, alle);
  }
</script>

<Dialog bind:open title={frage?.titel || ''} onclose={() => antworte(frage?.abbruch)}>
  {#if frage}
    {#if frage.text}<p class="muted">{frage.text}</p>{/if}
    {#if frage.namen?.length}
      <ul class="namen">
        {#each frage.namen.slice(0, 8) as n, i (i)}<li>{n}</li>{/each}
        {#if frage.namen.length > 8}<li>…</li>{/if}
      </ul>
    {/if}
    {#if frage.alleText}<label class="alle"><input type="checkbox" bind:checked={alle} />{frage.alleText}</label>{/if}
  {/if}
  {#snippet footer()}
    {#each frage?.knoepfe || [] as k, i (i)}
      <button class="btn {k.art || ''}" type="button" onclick={() => antworte(k.wert)}>{k.label}</button>
    {/each}
  {/snippet}
</Dialog>

<style>
  .namen {
    margin: 0 0 var(--a-3);
    padding-left: 1.2em;
    font-size: var(--t-sm);
    overflow-wrap: anywhere;
  }
  .alle {
    display: flex;
    gap: 8px;
    align-items: center;
    font-size: var(--t-sm);
  }
</style>
