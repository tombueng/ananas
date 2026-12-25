<script>
  // Rendered help text. The HTML comes from our own Markdown renderer,
  // which escapes all input (see lib/help.js).
  let { html = '' } = $props();
</script>

<div class="md">{@html html}</div>

<style>
  .md {
    max-width: 72ch;
    line-height: 1.6;
  }
  .md :global(h2) {
    font-size: var(--fs-lg);
    margin: var(--sp-5) 0 var(--sp-2);
  }
  .md :global(h3) {
    font-size: var(--fs-md);
    margin: var(--sp-4) 0 var(--sp-2);
  }
  .md :global(h2:first-child),
  .md :global(h3:first-child) {
    margin-top: 0;
  }
  .md :global(ul),
  .md :global(ol) {
    padding-left: 1.3em;
    margin: 0 0 var(--sp-3);
  }
  .md :global(li) {
    margin: 0.2em 0;
  }
  .md :global(code) {
    background: var(--surface-3);
    padding: 0.05em 0.35em;
    border-radius: var(--r-xs);
    overflow-wrap: anywhere;
  }
  .md :global(pre) {
    background: var(--surface-2);
    border: 1px solid var(--line);
    padding: var(--sp-3);
    border-radius: var(--r-sm);
    overflow: auto;
  }
  .md :global(pre code) {
    background: none;
    padding: 0;
  }
  .md :global(.table-wrap) {
    overflow-x: auto;
    margin: 0 0 var(--sp-3);
  }
  .md :global(table) {
    border-collapse: collapse;
    font-size: var(--fs-sm);
  }
  .md :global(th),
  .md :global(td) {
    border-bottom: 1px solid var(--line);
    padding: var(--sp-1) var(--sp-3) var(--sp-1) 0;
    text-align: left;
    vertical-align: top;
  }
  .md :global(.adm) {
    border-left: 3px solid var(--accent);
    background: var(--accent-soft);
    padding: var(--sp-2) var(--sp-4);
    border-radius: 0 var(--r-sm) var(--r-sm) 0;
    margin: 0 0 var(--sp-3);
  }
  .md :global(.adm.warning),
  .md :global(.adm.caution) {
    border-color: var(--warn);
    background: var(--warn-soft);
  }
  .md :global(.adm.danger) {
    border-color: var(--danger);
    background: var(--danger-soft);
  }
  .md :global(.adm.tip) {
    border-color: var(--ok);
    background: var(--ok-soft);
  }
  .md :global(.adm-title) {
    font-weight: 650;
    margin-bottom: var(--sp-1);
  }
  .md :global(.adm p:last-child) {
    margin-bottom: 0;
  }
  .md :global(blockquote) {
    margin: 0 0 var(--sp-3);
    padding-left: var(--sp-4);
    border-left: 3px solid var(--line-strong);
    color: var(--muted);
  }
</style>
