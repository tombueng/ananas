<script>
  // One apt run of the timeline as an expander: every package with its
  // versions, and per package the changelog entries of exactly this update
  // (read locally from /usr/share/doc, with links to the Debian trackers).
  import { api } from '../lib/api.js';
  import { t, i18n } from '../lib/i18n.svelte.js';

  let { ereignis } = $props();
  const p = $derived(ereignis.params || {});
  const pakete = $derived(p.details || []);
  let offen = $state({});
  let logs = $state({});

  const datum = (unix) =>
    new Date(unix * 1000).toLocaleString(i18n.lang === 'en' ? 'en-GB' : 'de-DE', { day: '2-digit', month: '2-digit', year: 'numeric', hour: '2-digit', minute: '2-digit' });
  const schluessel = (x) => `${x.name}:${x.arch || ''}:${x.action}`;

  async function umschalten(x) {
    const k = schluessel(x);
    offen[k] = !offen[k];
    if (!offen[k] || logs[k]) return;
    logs[k] = { laden: true };
    const q = new URLSearchParams({ name: x.name });
    if (x.arch) q.set('arch', x.arch);
    if (x.from) q.set('from', x.from);
    if (x.to) q.set('to', x.to);
    try {
      logs[k] = { daten: await api('/api/packages/changelog?' + q) };
    } catch (err) {
      logs[k] = { fehler: err?.status === 404 ? t('pu.keinlog') : err?.message || String(err) };
    }
  }
</script>

<details class="pu">
  <summary>{ereignis.text}</summary>
  <div class="pu-kopf small leise">
    {#if p.start}{t('pu.lauf', { von: datum(p.start), bis: datum(ereignis.time) })}{/if}
    {#if p.command} · <code>{p.command}</code>{/if}
    {#if p.user} · {t('pu.von', { u: p.user })}{/if}
    · <a href="/update-history?kind=package">{t('pu.verlauf')}</a>
  </div>
  <ul class="pu-liste">
    {#each pakete as x (schluessel(x))}
      {@const k = schluessel(x)}
      <li>
        <div class="pu-zeile">
          <span class="pu-name">{x.name}{#if x.arch && x.arch !== 'all'}<span class="leise">:{x.arch}</span>{/if}</span>
          <span class="pu-art pu-{x.action}">{t('pu.a.' + x.action)}{#if x.auto} · {t('pu.auto')}{/if}</span>
          <span class="pu-ver num">
            {#if x.from && x.to}<span class="leise">{x.from}</span> → <strong>{x.to}</strong>
            {:else if x.to}<strong>{x.to}</strong>
            {:else}<span class="leise">{x.from}</span>{/if}
          </span>
          {#if x.action !== 'remove' && x.action !== 'purge'}
            <button class="btn small" type="button" aria-expanded={!!offen[k]} onclick={() => umschalten(x)}>{offen[k] ? t('pu.zu') : t('pu.auf')}</button>
          {/if}
        </div>
        {#if offen[k]}
          {@const l = logs[k]}
          <div class="pu-log">
            {#if !l || l.laden}
              <p class="leise small">{t('pu.laedt')}</p>
            {:else if l.fehler}
              <p class="leise small">{l.fehler}</p>
            {:else}
              {@const d = l.daten}
              <p class="small leise">
                {t('pu.quelle', { s: d.source || x.name })}
                {#if d.debian}
                  · <a href={`https://tracker.debian.org/pkg/${encodeURIComponent(d.source || x.name)}`} target="_blank" rel="noopener noreferrer">tracker.debian.org</a>
                  · <a href={`https://packages.debian.org/search?keywords=${encodeURIComponent(x.name)}&searchon=names&exact=1`} target="_blank" rel="noopener noreferrer">packages.debian.org</a>
                  {#if d.security}· <a href={`https://security-tracker.debian.org/tracker/source-package/${encodeURIComponent(d.source || x.name)}`} target="_blank" rel="noopener noreferrer">{t('pu.sicherheit')}</a>{/if}
                {/if}
              </p>
              {#if !d.entries.length}
                <p class="leise small">{t('pu.leer')}</p>
              {/if}
              {#each d.entries as e (e.version)}
                <article class="pu-eintrag">
                  <header>
                    <strong class="num">{e.version}</strong>
                    <span class="leise">{e.dist}</span>
                    {#if e.date}<span class="leise">{datum(e.date)}</span>{/if}
                    {#if e.author}<span class="leise">{e.author}</span>{/if}
                  </header>
                  {#if e.cves?.length || e.bugs?.length}
                    <div class="pu-refs">
                      {#each e.cves || [] as c (c)}<a class="pu-cve" href={`https://security-tracker.debian.org/tracker/${c}`} target="_blank" rel="noopener noreferrer">{c}</a>{/each}
                      {#each e.bugs || [] as b (b)}<a href={`https://bugs.debian.org/${b}`} target="_blank" rel="noopener noreferrer">#{b}</a>{/each}
                    </div>
                  {/if}
                  <pre>{e.text}</pre>
                </article>
              {/each}
              {#if !d.complete && d.entries.length}
                <p class="leise small">{t('pu.unvollstaendig', { f: x.from || '?' })}</p>
              {/if}
            {/if}
          </div>
        {/if}
      </li>
    {/each}
  </ul>
</details>

<style>
  .pu summary {
    cursor: pointer;
    color: var(--text-2);
  }
  .pu[open] summary {
    color: var(--text);
  }
  .pu-kopf {
    margin: 6px 0 4px;
  }
  .pu-liste {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 6px;
  }
  .pu-liste > li {
    display: block;
  }
  .pu-zeile {
    display: grid;
    grid-template-columns: minmax(0, 1.2fr) auto minmax(0, 1.6fr) auto;
    gap: 10px;
    align-items: baseline;
  }
  .pu-name {
    font-weight: 620;
    color: var(--text);
    overflow-wrap: anywhere;
  }
  .pu-art {
    font-size: var(--t-xs);
    color: var(--text-2);
  }
  .pu-ver {
    overflow-wrap: anywhere;
  }
  .pu-log {
    margin: 6px 0 6px 12px;
    padding-left: 10px;
    border-left: 2px solid var(--line, rgba(128, 128, 128, 0.3));
    display: grid;
    gap: 8px;
  }
  .pu-eintrag header {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 10px;
    align-items: baseline;
  }
  .pu-refs {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 10px;
    margin-top: 2px;
    font-size: var(--t-xs);
  }
  .pu-cve {
    font-weight: 620;
  }
  .pu-eintrag pre {
    margin: 4px 0 0;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    font-size: var(--t-xs);
    max-height: 22em;
    overflow: auto;
  }
  @media (max-width: 640px) {
    .pu-zeile {
      grid-template-columns: minmax(0, 1fr) auto;
    }
  }
</style>
