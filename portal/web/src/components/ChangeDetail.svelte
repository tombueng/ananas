<script>
  // What changed between two backup points: where (folders), what (flat list of files), and
  // getting files back. Opens directly below the row of the point in time.
  import { untrack } from 'svelte';
  import Icon from './Icon.svelte';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { openJob } from '../lib/jobs.svelte.js';
  import { toast } from '../lib/state.svelte.js';
  import { bytes, num, dateTime } from '../lib/format.js';
  import { tz } from '../lib/texte-zeitreise.js';
  import { whenText, parts, sentence, splitPath, parentOf, flagKnown } from '../lib/zeitreise.js';

  let { group, to, from, fromTime = 0, toTime = 0, onbrowse } = $props();
  let summary = $state(null);

  const FIRST = 100;
  const STEP = 200;
  let kind = $state('');
  let dir = $state('');
  let search = $state('');
  let items = $state([]);
  let total = $state(0);
  let baseTotal = $state(null);
  let loading = $state(true);
  let more = $state(false);
  let err = $state('');
  let busy = $state(false);
  let seq = 0;

  const c = $derived(summary?.counts || { created: 0, modified: 0, deleted: 0, renamed: 0, metadata_only: 0 });
  const chips = [
    ['', 'tz.f.all'],
    ['created', 'tz.f.created'],
    ['modified', 'tz.f.modified'],
    ['deleted', 'tz.f.deleted'],
    ['renamed', 'tz.f.renamed'],
  ];
  const countOf = (k) => (k === '' ? null : k === 'created' ? c.created : k === 'modified' ? c.modified : k === 'deleted' ? c.deleted : c.renamed);
  const icon = { created: 'plus', modified: 'refresh', deleted: 'trash', renamed: 'external' };
  const real = $derived(c.created + c.modified + c.deleted + c.renamed + (c.dirs_created || 0) + (c.dirs_deleted || 0));

  async function load(reset) {
    const mine = ++seq;
    if (reset) {
      loading = true;
      items = [];
    } else {
      more = true;
    }
    err = '';
    const off = reset ? 0 : items.length;
    const p = new URLSearchParams({ offset: String(off), limit: String(reset ? FIRST : STEP) });
    if (kind) p.set('kind', kind);
    if (dir) p.set('dir', dir);
    if (search.trim()) p.set('q', search.trim());
    try {
      const r = await api(`/api/snapshots/changes/${encodeURIComponent(to)}?${p}`);
      if (mine !== seq) return;
      summary = r.summary;
      items = reset ? r.items : [...items, ...r.items];
      total = r.total;
      if (!kind && !dir && !search.trim()) baseTotal = r.total;
    } catch (e) {
      if (mine !== seq) return;
      err = e.status === 409 ? tz('tz.d.busy') : tz('tz.d.error', { e: e.message });
    } finally {
      if (mine === seq) {
        loading = false;
        more = false;
      }
    }
  }

  $effect(() => {
    to;
    untrack(() => load(true));
  });

  function setKind(k) {
    kind = k;
    load(true);
  }
  function setDir(d) {
    dir = dir === d ? '' : d;
    load(true);
  }
  let timer;
  function onSearch() {
    clearTimeout(timer);
    timer = setTimeout(() => load(true), 300);
  }
  $effect(() => () => clearTimeout(timer));

  // restore (the existing function: a copy next to the original, nothing is overwritten)
  async function restore(it) {
    const deleted = it.kind === 'deleted';
    const name = splitPath(it.from || it.path)[1];
    const ok = await confirm({
      title: tz(deleted ? 'tz.a.restore.q.deleted' : 'tz.a.restore.q.modified', { n: name }),
      detail: tz(deleted ? 'tz.a.restore.d.deleted' : 'tz.a.restore.d.modified', { d: dateTime(fromTime), g: group }),
      confirmLabel: tz(deleted ? 'tz.a.restore.deleted' : it.kind === 'modified' ? 'tz.a.restore.modified' : 'tz.a.restore.renamed'),
    });
    if (!ok) return;
    busy = true;
    try {
      const r = await api('/api/snapshots/restore', { method: 'POST', body: { snapshot: from, path: it.from || it.path } });
      openJob(r, name);
    } catch (e) {
      toast(e.message, 'error', 10000);
    } finally {
      busy = false;
    }
  }

  function browse(it) {
    const here = it.type === 'dir' ? it.path : parentOf(it.path);
    if (it.kind === 'deleted') onbrowse?.({ snapshot: from, time: fromTime, start: here });
    else onbrowse?.({ snapshot: to, time: toTime, start: here });
  }

  // ignored entries
  let metaOpen = $state(false);
  let meta = $state(null);
  let metaErr = $state('');
  async function toggleMeta() {
    metaOpen = !metaOpen;
    if (metaOpen && !meta) {
      try {
        meta = await api(`/api/snapshots/changes/${encodeURIComponent(to)}?kind=meta&limit=200`);
      } catch (e) {
        metaErr = e.message;
      }
    }
  }

  const sizeText = (it) => {
    if (it.type === 'dir') return tz(it.inexact ? 'tz.item.folder.min' : 'tz.item.folder', { n: num(it.files || 0), s: bytes(it.bytes || 0) });
    if (it.kind === 'modified' && it.before && it.after) return `${bytes(it.before.size)} → ${bytes(it.after.size)}`;
    return bytes((it.after || it.before)?.size ?? 0);
  };
  const dateOf = (it) => (it.after || it.before)?.mtime || 0;
  const rest = $derived(Math.max(0, total - items.length));
  const shown = $derived(baseTotal ?? items.length);
</script>

<div class="detail" role="region" aria-label={tz('tz.d.since', { when: whenText(fromTime) })}>
  {#if !summary}
    {#if err}
      <p class="error" role="alert">{err} <button class="btn small" type="button" onclick={() => load(true)}>{tz('tz.d.retry')}</button></p>
    {:else}
      <p class="muted">{tz('tz.d.loading')}</p>
    {/if}
  {:else}
  <div class="head">
    <h3>{tz('tz.d.since', { when: whenText(fromTime) })}</h3>
    {#if real}
      <p class="plain">{tz('tz.d.plain', { s: sentence(c, summary) })}</p>
    {:else}
      <p class="plain">{tz('tz.d.nothing')}</p>
    {/if}
    {#if c.dirs_created || c.dirs_deleted}
      <p class="muted small">{tz('tz.d.dirs', { c: num(c.dirs_created || 0), d: num(c.dirs_deleted || 0) })}</p>
    {/if}
  </div>

  {#each (summary.flags || []).filter(flagKnown) as f (f)}
    <div class="flag" role="note">
      <Icon name="warn" size={18} />
      <div><strong>{tz('tz.flag.' + f)}</strong><span>{tz('tz.flag.' + f + '.d')}</span></div>
    </div>
  {/each}

  {#if summary.top?.length}
    <section aria-labelledby={'w-' + to}>
      <h4 id={'w-' + to}>{tz('tz.d.where')}</h4>
      <p class="muted small">{tz('tz.d.where.hint')}</p>
      <ul class="where">
        {#each summary.top as t (t.dir)}
          <li>
            <button type="button" class="wbtn" class:on={dir === t.dir} aria-pressed={dir === t.dir} onclick={() => setDir(t.dir)}>
              <Icon name="folder" size={15} />
              <span class="wname">{t.dir === '.' ? tz('tz.d.root') : t.dir}</span>
              <span class="wnum small">
                {#each parts({ created: t.created, modified: t.modified, deleted: t.deleted, renamed: t.renamed }, null) as p, i (p.kind)}{i ? ' · ' : ''}{p.text}{/each}
                · {bytes(t.bytes)}
              </span>
            </button>
          </li>
        {/each}
      </ul>
    </section>
  {/if}

  {#if real}
    <section aria-labelledby={'f-' + to}>
      <h4 id={'f-' + to}>{tz('tz.d.what')}</h4>
      <div class="tools">
        <div class="chips" role="group" aria-label={tz('tz.f.kind')}>
          {#each chips as [k, label] (k)}
            {@const n = countOf(k)}
            {#if k === '' || n}
              <button type="button" class="chip" aria-pressed={kind === k} onclick={() => setKind(k)}>
                {#if k}<Icon name={icon[k]} size={13} />{/if}{tz(label)}{#if n} <span class="num">{num(n)}</span>{/if}
              </button>
            {/if}
          {/each}
        </div>
        <input type="search" class="find" placeholder={tz('tz.f.search')} aria-label={tz('tz.f.search')} bind:value={search} oninput={onSearch} />
      </div>
      {#if dir}
        <p class="dirfilter">
          <Icon name="folder" size={14} />
          <span>{tz('tz.f.dir', { d: dir === '.' ? tz('tz.d.root') : dir })}</span>
          <button type="button" class="btn ghost small" onclick={() => setDir(dir)}><Icon name="close" size={13} />{tz('tz.f.dir.clear')}</button>
        </p>
      {/if}

      {#if err}
        <p class="error" role="alert">{err} <button class="btn small" type="button" onclick={() => load(true)}>{tz('tz.d.retry')}</button></p>
      {:else if loading}
        <p class="muted">{tz('tz.d.loading')}</p>
      {:else if !items.length}
        <p class="muted">{tz('tz.f.empty')}</p>
      {:else}
        <ul class="files">
          {#each items as it, i (it.kind + '|' + it.path + '|' + i)}
            {@const [d, n] = splitPath(it.path)}
            <li class="file {it.kind}">
              <span class="kind"><Icon name={it.type === 'dir' ? 'folder' : icon[it.kind]} size={15} /><span>{tz('tz.k.' + it.kind)}</span></span>
              <span class="path" title={it.path}>
                <span class="dirpart">{d}</span><strong>{n}</strong>
                {#if it.from}<span class="from small muted">{tz('tz.item.from', { p: it.from })}</span>{/if}
              </span>
              <span class="size num small">{sizeText(it)}</span>
              <span class="date small muted" title={it.before && it.after ? dateTime(it.before.mtime) + ' → ' + dateTime(it.after.mtime) : ''}>{dateOf(it) ? dateTime(dateOf(it)) : ''}</span>
              <span class="acts">
                {#if it.kind !== 'created' && !it.bad_name}
                  <button class="btn small" type="button" disabled={busy} onclick={() => restore(it)}>
                    <Icon name="undo" size={13} />{tz(it.kind === 'deleted' ? 'tz.a.restore.deleted' : it.kind === 'modified' ? 'tz.a.restore.modified' : 'tz.a.restore.renamed')}
                  </button>
                {/if}
                <button class="btn ghost small" type="button" onclick={() => browse(it)}><Icon name="folder" size={13} />{tz('tz.a.browse')}</button>
                {#if it.bad_name}<span class="small muted">{tz('tz.item.badname')}</span>{/if}
              </span>
            </li>
          {/each}
        </ul>
        {#if rest > 0}
          <button class="btn small more" type="button" disabled={more} onclick={() => load(false)}>
            {tz('tz.more', { n: num(rest), m: Math.min(rest, STEP) })}
          </button>
        {/if}
        {#if summary.truncated > 0 && !dir && !kind && !search.trim() && rest === 0}
          <p class="muted small"><Icon name="info" size={14} /> {tz('tz.truncated', { shown: num(shown), all: num(shown + summary.truncated) })}</p>
        {/if}
      {/if}
    </section>
  {/if}

  {#if c.metadata_only > 0}
    <div class="metabox">
      <p class="metaline">
        <Icon name="info" size={14} />
        <span>{tz('tz.meta', { n: c.metadata_only })}</span>
        <button type="button" class="btn ghost small" aria-expanded={metaOpen} onclick={toggleMeta}>{tz(metaOpen ? 'tz.meta.hide' : 'tz.meta.show')}</button>
      </p>
      {#if metaOpen}
        {#if metaErr}
          <p class="error">{metaErr}</p>
        {:else if !meta}
          <p class="muted small">{tz('tz.d.loading')}</p>
        {:else}
          <ul class="metalist small">
            {#each meta.items as m (m.path)}
              <li><span class="path">{m.path}</span>{#if m.note}<span class="muted"> – {tz('tz.meta.same')}</span>{/if}</li>
            {/each}
          </ul>
          {#if c.metadata_only > meta.items.length}<p class="muted small">{tz('tz.meta.more', { n: num(c.metadata_only - meta.items.length) })}</p>{/if}
        {/if}
      {/if}
    </div>
  {/if}

  <p class="foot">
    <button class="btn small" type="button" onclick={() => onbrowse?.({ snapshot: to, time: toTime, start: '' })}><Icon name="folder" size={14} />{tz('tz.d.browse', { when: whenText(toTime) })}</button>
    <span class="muted small">{tz('tz.d.browse.hint')}</span>
  </p>
  {/if}
</div>

<style>
  .detail {
    display: grid;
    gap: var(--sp-3);
    padding: var(--sp-4);
    background: var(--flaeche-2);
    border-top: 1px solid var(--linie);
    border-bottom: 1px solid var(--linie);
  }
  h3 {
    margin: 0;
    font-size: var(--fs-md);
  }
  h4 {
    margin: 0 0 var(--sp-1);
    font-size: var(--fs-sm);
    text-transform: none;
  }
  .plain {
    margin: var(--sp-1) 0 0;
    font-weight: 560;
  }
  p {
    margin: 0;
  }
  .flag {
    display: flex;
    gap: var(--sp-3);
    padding: var(--sp-3);
    border-radius: var(--r-xs, 8px);
    background: var(--warn-weich);
    color: var(--warn-text);
    border: 1px solid color-mix(in srgb, var(--warn-text) 30%, transparent);
  }
  .flag :global(svg) {
    flex: none;
    margin-top: 2px;
  }
  .flag div {
    display: grid;
    gap: 2px;
  }
  .flag span {
    color: var(--text);
    font-size: var(--fs-sm);
  }
  .where {
    list-style: none;
    margin: var(--sp-2) 0 0;
    padding: 0;
    display: grid;
    gap: var(--sp-1);
  }
  .wbtn {
    width: 100%;
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: var(--sp-1) var(--sp-3);
    min-height: 40px;
    padding: 6px var(--sp-3);
    border: 1px solid var(--linie);
    border-radius: 8px;
    background: var(--flaeche);
    color: inherit;
    font: inherit;
    text-align: left;
    cursor: pointer;
  }
  .wbtn:hover {
    border-color: var(--taste);
  }
  .wbtn.on {
    border-color: var(--taste);
    background: var(--taste-weich);
  }
  .wbtn :global(svg) {
    align-self: center;
    color: var(--text-2);
    flex: none;
  }
  .wname {
    font-weight: 600;
    overflow-wrap: anywhere;
  }
  .wnum {
    color: var(--text-2);
  }
  .tools {
    display: flex;
    flex-wrap: wrap;
    gap: var(--sp-2) var(--sp-3);
    align-items: center;
    margin: var(--sp-2) 0;
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: var(--sp-1);
  }
  .chip {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    min-height: 32px;
    padding: 0 12px;
    border: 1px solid var(--linie-2);
    border-radius: 999px;
    background: var(--flaeche);
    color: var(--text);
    font: inherit;
    font-size: var(--fs-sm);
    cursor: pointer;
  }
  .chip[aria-pressed='true'] {
    background: var(--taste);
    border-color: var(--taste);
    color: var(--taste-text);
    font-weight: 600;
  }
  .find {
    flex: 1 1 14em;
    max-width: 24em;
    min-height: 34px;
  }
  .dirfilter {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--sp-2);
    font-size: var(--fs-sm);
    margin-bottom: var(--sp-2);
  }
  .files {
    list-style: none;
    margin: 0;
    padding: 0;
    border: 1px solid var(--linie);
    border-radius: 8px;
    background: var(--flaeche);
    overflow: hidden;
  }
  .file {
    display: grid;
    grid-template-columns: 6.5em minmax(0, 1fr) auto;
    grid-template-areas:
      'kind path size'
      'date date acts';
    gap: var(--sp-1) var(--sp-3);
    align-items: center;
    padding: 6px var(--sp-3);
    border-bottom: 1px solid var(--linie);
    min-height: 44px;
  }
  .file:last-child {
    border-bottom: 0;
  }
  .kind {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: var(--fs-xs);
    font-weight: 600;
  }
  .created .kind {
    color: var(--ok-text);
  }
  .modified .kind {
    color: var(--taste);
  }
  .deleted .kind {
    color: var(--fehler-text);
  }
  .renamed .kind {
    color: var(--text-2);
  }
  .deleted .path strong {
    text-decoration: line-through;
    text-decoration-thickness: 1px;
  }
  .path {
    overflow-wrap: anywhere;
    min-width: 0;
  }
  .dirpart {
    color: var(--text-2);
  }
  .from {
    display: block;
  }
  .size,
  .date {
    white-space: nowrap;
  }
  .acts {
    display: flex;
    flex-wrap: wrap;
    gap: var(--sp-1);
    justify-content: flex-end;
  }
  .more {
    margin-top: var(--sp-2);
  }
  .metabox {
    border-top: 1px dashed var(--linie-2);
    padding-top: var(--sp-2);
    color: var(--text-2);
  }
  .metaline {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--sp-2);
    font-size: var(--fs-sm);
  }
  .metalist {
    list-style: none;
    margin: var(--sp-2) 0 0;
    padding: 0;
    max-height: 220px;
    overflow: auto;
  }
  .metalist li {
    padding: 2px 0;
    overflow-wrap: anywhere;
  }
  .foot {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--sp-3);
  }
  .error {
    color: var(--fehler-text);
  }
  .kind {
    grid-area: kind;
  }
  .path {
    grid-area: path;
  }
  .size {
    grid-area: size;
    text-align: right;
  }
  .date {
    grid-area: date;
  }
  .acts {
    grid-area: acts;
  }
</style>
