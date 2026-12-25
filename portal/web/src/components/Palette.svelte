<script>
  // Command palette (Ctrl+K): pages, apps and commands in one search field.
  import Icon from './Icon.svelte';
  import { t } from '../lib/i18n.svelte.js';
  import { sichtbareRoutes, navigate } from '../lib/router.svelte.js';
  import { api } from '../lib/api.js';
  import { expandHost } from '../lib/format.js';

  let { open = $bindable(false), commands = [] } = $props();

  let dlg = $state();
  let input = $state();
  let q = $state('');
  let active = $state(0);
  let apps = $state([]);

  $effect(() => {
    if (!dlg) return;
    if (open && !dlg.open) {
      q = '';
      active = 0;
      dlg.showModal();
      queueMicrotask(() => input?.focus());
      api('/api/apps')
        .then((d) => (apps = d.apps || []))
        .catch(() => {});
    } else if (!open && dlg.open) dlg.close();
  });

  $effect(() => {
    if (!dlg) return;
    const onClose = () => (open = false);
    const onClick = (e) => {
      if (e.target === dlg) open = false;
    };
    dlg.addEventListener('close', onClose);
    dlg.addEventListener('click', onClick);
    return () => {
      dlg.removeEventListener('close', onClose);
      dlg.removeEventListener('click', onClick);
    };
  });

  function score(text, query) {
    if (!query) return 1;
    const s = text.toLowerCase();
    const qq = query.toLowerCase();
    if (s.startsWith(qq)) return 3;
    if (s.includes(qq)) return 2;
    let i = 0;
    for (const ch of s) if (ch === qq[i]) i++;
    return i === qq.length ? 1 : 0;
  }

  const items = $derived.by(() => {
    const all = [
      ...sichtbareRoutes().map((r) => ({ group: 'pal.pages', icon: r.icon, label: t(r.label), run: () => navigate(r.path) })),
      ...apps.map((a) => ({
        group: 'pal.apps',
        icon: a.icon,
        label: a.name,
        hint: a.description,
        run: () => window.open(expandHost(a.url), '_blank', 'noopener,noreferrer'),
      })),
      ...commands.map((c) => ({ group: 'pal.actions', ...c })),
    ];
    return all
      .map((it) => ({ ...it, s: Math.max(score(it.label, q), it.hint ? score(it.hint, q) - 1 : 0) }))
      .filter((it) => it.s > 0)
      .sort((a, b) => (q ? b.s - a.s : 0));
  });

  $effect(() => {
    items;
    if (active >= items.length) active = Math.max(0, items.length - 1);
  });

  function run(it) {
    open = false;
    it.run();
  }

  function onkeydown(e) {
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      active = (active + 1) % Math.max(items.length, 1);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      active = (active - 1 + items.length) % Math.max(items.length, 1);
    } else if (e.key === 'Enter' && items[active]) {
      e.preventDefault();
      run(items[active]);
    }
  }
</script>

<dialog bind:this={dlg} class="palette" aria-label={t('top.search')}>
  <div class="search">
    <Icon name="search" />
    <input
      bind:this={input}
      bind:value={q}
      {onkeydown}
      oninput={() => (active = 0)}
      type="text"
      role="combobox"
      aria-expanded="true"
      aria-controls="pal-list"
      aria-activedescendant={items[active] ? `pal-${active}` : undefined}
      aria-autocomplete="list"
      placeholder={t('pal.placeholder')}
      autocomplete="off"
      spellcheck="false"
    />
    <kbd>Esc</kbd>
  </div>
  <ul id="pal-list" role="listbox" aria-label={t('top.search')}>
    {#each items as it, i (it.group + it.label + i)}
      {#if i === 0 || items[i - 1].group !== it.group}
        <li class="group" role="presentation">{t(it.group)}</li>
      {/if}
      <li
        id={`pal-${i}`}
        role="option"
        aria-selected={i === active}
        class:active={i === active}
        onpointermove={() => (active = i)}
        onclick={() => run(it)}
        onkeydown={() => {}}
        tabindex="-1"
      >
        <Icon name={it.icon} size={17} />
        <span class="label">{it.label}</span>
        {#if it.hint}<span class="hint">{it.hint}</span>{/if}
      </li>
    {:else}
      <li class="none" role="presentation">{t('pal.empty')}</li>
    {/each}
  </ul>
  <p class="foot">{t('pal.hint')}</p>
</dialog>

<style>
  .palette {
    margin: 11vh auto auto;
    padding: 0;
    width: min(660px, calc(100vw - 24px));
    border: 1px solid var(--line);
    border-radius: var(--r-ebene);
    overflow: hidden;
    background: var(--surface);
    color: var(--ink);
    box-shadow: var(--tiefe-3);
  }
  .palette::backdrop {
    background: var(--overlay);
  }
  .search {
    display: flex;
    align-items: center;
    gap: var(--sp-3);
    padding: 0 var(--sp-4);
    border-bottom: 1px solid var(--line);
    color: var(--muted);
  }
  input {
    flex: 1;
    height: 60px;
    border: 0;
    background: transparent;
    color: var(--ink);
    font: inherit;
    font-size: var(--fs-lg);
    outline: none;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: var(--sp-2);
    max-height: min(52vh, 440px);
    overflow: auto;
  }
  .group {
    padding: var(--sp-2) var(--sp-3) var(--sp-1);
    font-size: var(--fs-xs);
    font-weight: 650;
    color: var(--muted);
  }
  [role='option'] {
    display: flex;
    align-items: center;
    gap: var(--sp-3);
    padding: var(--sp-2) var(--sp-3);
    border-radius: 10px;
    cursor: pointer;
    min-height: 44px;
  }
  [role='option'].active {
    background: var(--accent-soft);
    color: var(--ink);
  }
  [role='option'].active :global(svg) {
    color: var(--accent);
  }
  .label {
    font-weight: 600;
  }
  .hint {
    color: var(--muted);
    font-size: var(--fs-sm);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .none {
    padding: var(--sp-4);
    color: var(--muted);
  }
  .foot {
    margin: 0;
    padding: var(--sp-2) var(--sp-4);
    border-top: 1px solid var(--line);
    font-size: var(--fs-xs);
    color: var(--muted);
    background: var(--surface-2);
  }
</style>
