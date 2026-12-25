<script>
  // Native <dialog> (focus trap, Esc, inert background for free).
  // side=true renders it as a drawer from the right. fest=true: neither Esc
  // nor a click beside it closes the dialog (for things shown only once).
  import Icon from './Icon.svelte';
  import { t } from '../lib/i18n.svelte.js';

  let { open = $bindable(false), title = '', side = false, wide = false, fest = false, onclose = null, children, footer, headerExtra } = $props();

  let dlg = $state();
  const id = 'dlg-' + Math.random().toString(36).slice(2, 8);

  $effect(() => {
    if (!dlg) return;
    if (open && !dlg.open) dlg.showModal();
    else if (!open && dlg.open) dlg.close();
  });

  $effect(() => {
    if (!dlg) return;
    // backdrop click closes (the dialog element itself is the backdrop area)
    const onClick = (e) => {
      if (e.target === dlg && !fest) open = false;
    };
    const onCancel = (e) => {
      if (fest) e.preventDefault();
    };
    const onClose = () => {
      // Chrome closes a dialog on a second Esc even if cancel was refused:
      // a fixed dialog that is still meant to be open comes straight back
      if (fest && open) return dlg.showModal();
      open = false;
      onclose?.();
    };
    dlg.addEventListener('click', onClick);
    dlg.addEventListener('close', onClose);
    dlg.addEventListener('cancel', onCancel);
    return () => {
      dlg.removeEventListener('cancel', onCancel);
      dlg.removeEventListener('click', onClick);
      dlg.removeEventListener('close', onClose);
    };
  });
</script>

<dialog bind:this={dlg} class:side class:wide aria-labelledby={id}>
  <div class="frame">
    <header>
      <h2 {id}>{title}</h2>
      {#if headerExtra}{@render headerExtra()}{/if}
      {#if !fest}
        <button class="btn ghost icon small" type="button" onclick={() => (open = false)} aria-label={t('common.close')}>
          <Icon name="close" />
        </button>
      {/if}
    </header>
    <div class="body">
      {#if open}{@render children?.()}{/if}
    </div>
    {#if footer}<footer>{@render footer()}</footer>{/if}
  </div>
</dialog>

<style>
  dialog {
    padding: 0;
    border: 1px solid var(--linie);
    border-radius: var(--r-ebene);
    background: var(--flaeche);
    color: var(--text);
    box-shadow: var(--tiefe-3);
    width: min(500px, calc(100vw - 24px));
    max-height: min(86vh, 780px);
  }
  dialog.wide {
    width: min(940px, calc(100vw - 24px));
  }
  dialog::backdrop {
    background: var(--abdunkeln);
  }
  @media (prefers-reduced-motion: no-preference) {
    dialog[open] {
      animation: pop var(--bew-mittel) var(--kurve-aus);
    }
    dialog.side[open] {
      animation: slide var(--bew-mittel) var(--kurve-aus);
    }
  }
  /* drawer: floats at the right, the page stays visible */
  dialog.side {
    margin: 8px 8px 8px auto;
    height: calc(100dvh - 16px);
    max-height: calc(100dvh - 16px);
    width: min(540px, calc(100vw - 16px));
  }
  @keyframes pop {
    from {
      opacity: 0;
      transform: translateY(6px) scale(0.985);
    }
  }
  @keyframes slide {
    from {
      transform: translateX(28px);
      opacity: 0;
    }
  }
  .frame {
    display: flex;
    flex-direction: column;
    max-height: inherit;
    height: 100%;
  }
  header {
    display: flex;
    align-items: center;
    gap: var(--a-2);
    padding: var(--a-5) var(--a-4) var(--a-4) var(--a-6);
    border-bottom: 1px solid var(--linie);
  }
  header h2 {
    flex: 1;
    font-stretch: var(--breit);
    font-size: 1.3125rem;
    font-weight: 600;
    letter-spacing: -0.015em;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .body {
    padding: var(--a-5) var(--a-6);
    overflow: auto;
    flex: 1;
  }
  footer {
    display: flex;
    justify-content: flex-end;
    flex-wrap: wrap;
    gap: var(--a-2);
    padding: var(--a-4) var(--a-6);
    border-top: 1px solid var(--linie);
    background: var(--flaeche-2);
    border-radius: 0 0 var(--r-ebene) var(--r-ebene);
  }
  @media (max-width: 1023px) {
    dialog.side {
      margin: auto 0 0;
      width: 100%;
      max-width: 100%;
      height: calc(100dvh - 40px);
      border-radius: var(--r-ebene) var(--r-ebene) 0 0;
    }
    footer {
      border-radius: 0;
      padding-bottom: calc(var(--a-4) + env(safe-area-inset-bottom));
    }
  }
</style>
