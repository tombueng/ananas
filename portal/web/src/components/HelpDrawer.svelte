<script>
  // Context help: renders docs/benutzerhandbuch/<page>.md in a side drawer.
  import Dialog from './Dialog.svelte';
  import Markdown from './Markdown.svelte';
  import { t, i18n } from '../lib/i18n.svelte.js';
  import { loadHelp } from '../lib/help.js';
  import { ansicht, desk } from '../desktop/desktop.svelte.js';
  import { current, router } from '../lib/router.svelte.js';

  let { open = $bindable(false) } = $props();
  let doc = $state(null);
  let missing = $state(false);
  const route0 = $derived(current());
  // desktop without an active window: help for the desktop instead of the overview
  const route = $derived(ansicht.modus === 'desktop' && ansicht.breit && !desk.fokus ? { ...route0, help: 'desktop', label: 'nav.desktop' } : route0);

  $effect(() => {
    if (!open) return;
    const name = route.help;
    const lang = i18n.lang;
    doc = null;
    missing = false;
    loadHelp(name, lang)
      .then((d) => {
        doc = d;
        missing = !d;
      })
      .catch(() => (missing = true));
  });

  // following a link inside the help closes the drawer
  let lastPath = router.path;
  $effect(() => {
    if (router.path !== lastPath) {
      lastPath = router.path;
      open = false;
    }
  });
</script>

<Dialog bind:open side title={doc?.title || t('help.drawer', { p: t(route.label) })}>
  {#if missing}
    <p class="muted">{t('help.missing')}</p>
  {:else if doc}
    <Markdown html={doc.html} />
  {/if}
  {#snippet footer()}
    <a class="btn" href={'/help/' + route.help}>{t('help.full')}</a>
  {/snippet}
</Dialog>
