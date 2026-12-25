<script>
  // Browse a snapshot and restore files or folders next to the original.
  import Dialog from './Dialog.svelte';
  import Icon from './Icon.svelte';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { openJob } from '../lib/jobs.svelte.js';
  import { toast } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { bytes, dateTime } from '../lib/format.js';
  import { tz } from '../lib/texte-zeitreise.js';

  let { open = $bindable(false), snapshot = '', time = 0, start = '' } = $props();
  let path = $state('');
  let listing = $state(null);
  let err = $state('');
  let loading = $state(false);

  let seq = 0;
  async function load(p) {
    const mine = ++seq; // a slow answer for an earlier folder must not replace the newer one
    loading = true;
    err = '';
    try {
      const l = await api(`/api/snapshots/browse?snapshot=${encodeURIComponent(snapshot)}&path=${encodeURIComponent(p)}`);
      if (mine !== seq) return;
      listing = l;
      path = p;
    } catch (e) {
      if (mine !== seq) return;
      err = e.message;
      path = p;
    } finally {
      if (mine === seq) loading = false;
    }
  }
  $effect(() => {
    if (open && snapshot) {
      listing = null;
      load(start || '');
    }
  });

  const crumbs = $derived(path ? path.split('/') : []);
  const join = (a, b) => (a ? a + '/' + b : b);

  async function restore(e) {
    const rel = join(path, e.name);
    const where = listing.live_path ? listing.live_path + (path ? '/' + path : '') : '';
    const ok = await confirm({
      title: t('snapb.restore.q', { n: e.name }),
      detail: t('snapb.restore.d', { w: where || '–', d: dateTime(time) }),
      confirmLabel: t('snapb.restore'),
    });
    if (!ok) return;
    try {
      const r = await api('/api/snapshots/restore', { method: 'POST', body: { snapshot, path: rel } });
      toast(t('snapb.restoring', { t: r.target }));
      openJob(r, t('snapb.restore.job', { n: e.name }));
    } catch (x) {
      toast(x.message, 'error', 10000);
    }
  }
</script>

<Dialog bind:open side wide title={t('snapb.title', { s: snapshot })}>
  <nav class="crumbs" aria-label={t('snapb.path')}>
    <button type="button" class="crumb" onclick={() => load('')} aria-current={path === '' ? 'location' : undefined}><Icon name="snapshots" size={14} /> {snapshot}</button>
    {#each crumbs as c, i (i)}
      <span aria-hidden="true">/</span>
      <button type="button" class="crumb" onclick={() => load(crumbs.slice(0, i + 1).join('/'))} aria-current={i === crumbs.length - 1 ? 'location' : undefined}>{c}</button>
    {/each}
  </nav>
  <p class="muted small">{tz('tz.b.hint', { d: dateTime(time) })} {tz('tz.b.restorehint')}</p>
  {#if err}
    <p class="ferr" role="alert">{tz('tz.b.error', { e: err })} <button class="btn small" type="button" onclick={() => load(path)}>{tz('tz.b.retry')}</button></p>
  {:else if !listing || loading}
    <p class="muted">{t('common.loading')}</p>
  {:else if !listing.entries.length}
    <p class="muted">{listing.subvolume ? tz('tz.b.subvol') : listing.skipped ? '' : tz('tz.b.empty')}</p>
    {#if listing.warning}<p class="ferr" role="alert">{tz('tz.b.warning', { w: listing.warning })}</p>{/if}
  {:else}
    <table class="table">
      <thead><tr><th>{t('snapb.name')}</th><th>{t('st.size')}</th><th>{t('snapb.changed')}</th><th><span class="sr-only">{t('snapb.restore')}</span></th></tr></thead>
      <tbody>
        {#each listing.entries as e (e.name)}
          <tr>
            <td class="name">
              {#if e.type === 'dir'}
                <button type="button" class="link" onclick={() => load(join(path, e.name))}><Icon name="folder" size={15} /> {e.name}</button>
                {#if e.subvolume}<span class="small muted"> ({tz('tz.b.subvol.mark')})</span>{/if}
              {:else}
                <span><Icon name={e.type === 'link' ? 'external' : 'file-text'} size={15} /> {e.name}</span>
              {/if}
            </td>
            <td class="num small">{e.type === 'file' ? bytes(e.size) : ''}</td>
            <td class="small muted">{dateTime(e.mtime)}</td>
            <td class="act"><button class="btn small" type="button" onclick={() => restore(e)}><Icon name="snapshots" size={14} />{t('snapb.restore')}</button></td>
          </tr>
        {/each}
      </tbody>
    </table>
    {#if listing.truncated}<p class="muted small">{t('snapb.truncated')}</p>{/if}
    {#if listing.warning}<p class="ferr" role="alert">{tz('tz.b.warning', { w: listing.warning })}</p>{/if}
  {/if}
</Dialog>

<style>
  .crumbs {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
    align-items: center;
    margin-bottom: var(--sp-2);
    font-size: var(--fs-sm);
  }
  .crumb,
  .link {
    border: 0;
    background: none;
    color: var(--accent);
    font: inherit;
    cursor: pointer;
    padding: 2px 4px;
    border-radius: var(--r-xs);
  }
  .crumb[aria-current] {
    color: var(--ink);
    font-weight: 650;
  }
  .link {
    padding: 0;
    text-align: left;
  }
  .name :global(svg) {
    vertical-align: -2px;
    color: var(--muted);
  }
  .act {
    text-align: right;
    white-space: nowrap;
  }
  .ferr {
    color: var(--danger);
  }
</style>
