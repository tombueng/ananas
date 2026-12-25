<script>
  // File manager: FileBrowser Quantum runs on its own port behind the portal
  // login. The page opens it in a new tab. The portal's CSP (connect-src and
  // frame-src 'self') allows neither a reachability probe nor embedding.
  import PageHeader from '../components/PageHeader.svelte';
  import Icon from '../components/Icon.svelte';
  import { lage } from '../lib/lage.svelte.js';
  import { t } from '../lib/i18n.svelte.js';

  const host = location.hostname.includes(':') ? `[${location.hostname}]` : location.hostname;
  const ziel = `https://${host}:5003/`;

  const freigaben = $derived((lage.shares?.shares || []).filter((s) => s.available !== false && s.browseable !== false && !s.per_user).slice(0, 8));
</script>

<div class="page">
  <PageHeader title={t('nav.files')} intro={t('dat.intro')}>
    <a class="btn primary" href={ziel} target="_blank" rel="noopener"><Icon name="external" size={16} />{t('dat.oeffnen')}</a>
  </PageHeader>

  <div class="hinweis">
    <span class="symbol" aria-hidden="true"><Icon name="folderOpen" size={18} /></span>
    <div>
      <div class="titel">{t('dat.da')}</div>
      <div class="text">{t('dat.app')} <span class="kennung">{ziel}</span></div>
    </div>
    <span></span>
  </div>

  <section class="abschnitt" aria-labelledby="dat-f">
    <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="dat-f">{t('dat.freigaben')}</h2><a class="rechts textlink" href="/shares">{t('dat.verwalten')}</a></div>
    <div class="gruppe raster">
      {#if !freigaben.length}<p class="leer-text">{t('dat.keine')}</p>{/if}
      {#each freigaben as s (s.name)}
        <a class="ordner" href={ziel} target="_blank" rel="noopener">
          <Icon name="folder" size={22} />
          <span><b>{s.name}</b><span class="leise small">{s.comment || s.path}</span></span>
          <Icon name="external" size={15} />
        </a>
      {/each}
    </div>
  </section>
  <div class="gruppe wege">
    <a class="zeile" href="/snapshots"><Icon name="snapshots" /><span><span class="titel">{t('nav.snapshots')}</span><span class="text block">{t('dat.zeitreise')}</span></span><Icon name="chevron" size={16} /></a>
    <a class="zeile" href="/shares"><Icon name="shares" /><span><span class="titel">{t('nav.shares')}</span><span class="text block">{t('dat.smb', { h: host })}</span></span><Icon name="chevron" size={16} /></a>
  </div>
</div>

<style>
  .symbol {
    display: grid;
    place-items: center;
    color: var(--text-2);
  }
  .raster {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(240px, 1fr));
  }
  .ordner {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto;
    gap: 12px;
    align-items: center;
    padding: 14px var(--a-5);
    border-bottom: 1px solid var(--linie);
    border-right: 1px solid var(--linie);
    margin: 0 -1px -1px 0;
    color: var(--text);
    text-decoration: none;
  }
  .ordner :global(svg) {
    color: var(--text-3);
  }
  .ordner:hover {
    background: var(--flaeche-2);
    color: var(--text);
  }
  .ordner b {
    display: block;
    font-weight: 600;
  }
  .ordner span span {
    display: block;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .block {
    display: block;
  }
  .leer-text {
    margin: 0;
    padding: var(--a-4) var(--a-5);
    color: var(--text-2);
  }
  .wege :global(svg) {
    color: var(--text-3);
  }
</style>
