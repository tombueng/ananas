<script>
  import Icon from '../components/Icon.svelte';
  import Markdown from '../components/Markdown.svelte';
  import Loading from '../components/Loading.svelte';
  import { chapters, loadHelp } from '../lib/help.js';
  import { useRouter } from '../lib/router.svelte.js';
  const router = useRouter();
  import { app } from '../lib/state.svelte.js';
  import { t, i18n } from '../lib/i18n.svelte.js';

  const name = $derived(router.path.replace(/^\/help\/?/, '') || 'index');
  let docs = $state({});
  let doc = $state(null);
  let missing = $state(false);

  $effect(() => {
    const lang = i18n.lang;
    Promise.all(chapters.map((c) => loadHelp(c, lang).then((d) => [c, d]))).then((all) => {
      docs = Object.fromEntries(all.filter(([, d]) => d));
    });
  });

  $effect(() => {
    const n = name;
    const lang = i18n.lang;
    doc = null;
    missing = false;
    loadHelp(n, lang).then((d) => {
      doc = d;
      missing = !d;
      if (d && location.hash) queueMicrotask(() => document.getElementById(decodeURIComponent(location.hash.slice(1)))?.scrollIntoView());
    });
  });

  const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform);
</script>

<div class="page help">
  <nav class="toc panel" aria-label={t('help.chapters')}>
    <h2>{t('help.chapters')}</h2>
    <ol>
      {#each chapters as c (c)}
        <li>
          <a href={c === 'index' ? '/help' : '/help/' + c} aria-current={name === c ? 'page' : undefined}>{docs[c]?.title || c}</a>
        </li>
      {/each}
    </ol>
  </nav>

  <article class="panel content">
    {#if missing}
      <h1 tabindex="-1">{t('help.title')}</h1>
      <p class="muted">{t('help.missing')}</p>
    {:else if !doc}
      <Loading rows={6} />
    {:else}
      <h1 tabindex="-1">{doc.title}</h1>
      <Markdown html={doc.html} />
    {/if}

    {#if name === 'index'}
      <h2 class="sub"><Icon name="keyboard" />{t('help.keys')}</h2>
      <table class="table keys">
        <tbody>
          <tr><td><kbd>{isMac ? '⌘' : i18n.lang === 'de' ? 'Strg' : 'Ctrl'}</kbd> + <kbd>K</kbd> {t('common.or')} <kbd>/</kbd></td><td>{t('help.key.palette')}</td></tr>
          <tr><td><kbd>?</kbd></td><td>{t('help.key.help')}</td></tr>
          <tr><td><kbd>g</kbd> <kbd>1</kbd> … <kbd>7</kbd></td><td>{t('help.key.nav')}</td></tr>
          <tr><td><kbd>Esc</kbd></td><td>{t('help.key.close')}</td></tr>
        </tbody>
      </table>
      <h2 class="sub"><Icon name="info" />{t('help.about')}</h2>
      <p>nasportal – {t('help.version', { v: app.meta?.version || '?' })}</p>
      <p class="muted small">{t('help.license')}</p>
    {/if}
  </article>
</div>

<style>
  .help {
    grid-template-columns: 240px minmax(0, 1fr);
    align-items: start;
  }
  .toc {
    position: sticky;
    top: calc(var(--topbar) + 16px);
    padding: var(--sp-4);
  }
  .toc h2 {
    font-size: var(--fs-sm);
    color: var(--muted);
    margin-bottom: var(--sp-2);
  }
  .toc ol {
    margin: 0;
    padding-left: 1.4em;
    display: grid;
    gap: 2px;
  }
  .toc a {
    display: block;
    padding: 4px var(--sp-2);
    border-radius: var(--r-xs);
    text-decoration: none;
    color: var(--ink);
    font-size: var(--fs-sm);
  }
  .toc a:hover {
    background: var(--surface-2);
  }
  .toc a[aria-current='page'] {
    background: var(--accent-soft);
    font-weight: 650;
  }
  .content {
    padding: var(--sp-5) var(--sp-6);
  }
  .content h1 {
    font-size: var(--fs-2xl);
    margin-bottom: var(--sp-4);
  }
  .sub {
    display: flex;
    gap: var(--sp-2);
    align-items: center;
    margin: var(--sp-6) 0 var(--sp-3);
    font-size: var(--fs-lg);
  }
  .keys {
    max-width: 620px;
  }
  .keys td:first-child {
    white-space: nowrap;
    width: 1%;
  }
  @container (max-width: 860px) {
    .help {
      grid-template-columns: 1fr;
    }
    .toc {
      position: static;
    }
    .content {
      padding: var(--sp-4);
    }
  }
</style>
