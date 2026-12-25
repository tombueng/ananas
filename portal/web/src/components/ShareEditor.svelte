<script>
  // Drawer to create or edit a share: settings, permissions (POSIX ACL), removal.
  import Dialog from './Dialog.svelte';
  import Icon from './Icon.svelte';
  import Toggle from './Toggle.svelte';
  import Segmented from './Segmented.svelte';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { openJob } from '../lib/jobs.svelte.js';
  import { toast } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';

  let { open = $bindable(false), share = null, existing = [], volume = '/volume1', nfsInstalled = true, onchanged } = $props();

  const creating = $derived(!share);
  let tab = $state('settings');
  let spec = $state({ name: '', comment: '', browseable: true, read_only: false, recycle: true, shadow_copy: true, valid_users: [] });
  let acl = $state([]);
  let aclLoaded = $state(false);
  let aclErr = $state('');
  let recursive = $state(false);
  let accounts = $state(null);
  let busy = $state(false);
  let touched = $state(false);
  let addSel = $state('');
  // Time Machine quota (number + unit) and NFS export, both off by default
  let tmNum = $state('');
  let tmUnit = $state('T');
  let nfsOn = $state(false);
  let nfsClients = $state('');
  let nfsRO = $state(true); // read only is the default for a new export
  let nfsConfirm = $state(false); // write access needs an explicit confirmation
  let nfsSquash = $state(false); // map every client user to one account (all_squash)
  let nfsAnonUid = $state('');
  let nfsAnonGid = $state('');
  let nfsWas = $state(false); // an export exists: switching it off must be sent
  let preview = $state(null);
  let previewErr = $state('');

  $effect(() => {
    if (!open) return;
    tab = 'settings';
    touched = false;
    recursive = false;
    aclErr = '';
    preview = null;
    previewErr = '';
    if (share) {
      spec = {
        name: share.name, comment: share.comment || '', browseable: share.browseable, read_only: share.read_only,
        recycle: share.recycle, shadow_copy: share.shadow_copy, valid_users: [...share.valid_users],
        time_machine: !!share.time_machine,
      };
      const m = /^(\d+)([GT])$/.exec(share.time_machine_max_size || '');
      tmNum = m ? m[1] : '';
      tmUnit = m ? m[2] : 'T';
      nfsWas = !!share.nfs?.enabled;
      nfsOn = nfsWas;
      nfsClients = (share.nfs?.clients || []).join('\n');
      nfsRO = share.nfs?.enabled ? !!share.nfs?.read_only : true;
      nfsConfirm = !!share.nfs?.enabled && !share.nfs?.read_only; // an existing rw export keeps working
      nfsSquash = !!share.nfs?.all_squash;
      nfsAnonUid = share.nfs?.anon_uid ? String(share.nfs.anon_uid) : '';
      nfsAnonGid = share.nfs?.anon_gid ? String(share.nfs.anon_gid) : '';
    } else {
      spec = { name: '', comment: '', browseable: true, read_only: false, recycle: true, shadow_copy: true, valid_users: [], time_machine: false };
      tmNum = '';
      tmUnit = 'T';
      nfsWas = nfsOn = nfsConfirm = nfsSquash = false;
      nfsAnonUid = nfsAnonGid = '';
      nfsRO = true;
      nfsClients = '';
      acl = [
        { type: 'group', name: 'administrators', perm: 'rw' },
        { type: 'group', name: 'users', perm: 'rw' },
      ];
      aclLoaded = true;
    }
    api('/api/accounts').then((d) => (accounts = d)).catch(() => {});
    if (share) loadACL();
  });

  async function loadACL() {
    aclLoaded = false;
    try {
      const d = await api(`/api/shares/${encodeURIComponent(share.name)}/acl`);
      acl = d.entries;
      aclLoaded = true;
    } catch (e) {
      aclErr = e.message;
    }
  }

  const nameRe = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$/;
  const reserved = ['global', 'homes', 'printers', 'print$', 'ipc$'];
  const nameErr = $derived(
    !creating ? '' : !spec.name ? t('val.required') : !nameRe.test(spec.name) || spec.name.endsWith('.') ? t('val.sharename')
      : reserved.includes(spec.name.toLowerCase()) ? t('val.reserved')
      : existing.some((n) => n.toLowerCase() === spec.name.toLowerCase()) ? t('val.exists') : '',
  );
  const commentErr = $derived(spec.comment.length > 200 || /[\n\r]/.test(spec.comment) || /\\$/.test(spec.comment.trim()) ? t('val.comment') : '');
  const tmErr = $derived(spec.time_machine && tmNum !== '' && !/^[1-9]\d{0,6}$/.test(tmNum) ? t('shm.tm.size.err') : '');
  const clientList = $derived(nfsClients.split(/[\s,]+/).filter(Boolean));
  const cidrRe = /^(\d{1,3}(\.\d{1,3}){3}\/\d{1,2}|[0-9A-Fa-f:]+:[0-9A-Fa-f:]*\/\d{1,3})$/;
  const nfsErr = $derived(
    !nfsOn ? '' : !clientList.length ? t('shm.nfs.err.clients')
      : clientList.some((c) => !cidrRe.test(c)) ? t('shm.nfs.err.format', { c: clientList.find((c) => !cidrRe.test(c)) })
      : nfsSquash && [nfsAnonUid, nfsAnonGid].some((v) => v !== '' && !(/^\d{1,5}$/.test(v) && Number(v) >= 1 && Number(v) <= 65534)) ? t('shm.nfs.err.anon')
      : !nfsRO && !nfsConfirm ? t('shm.nfs.err.rw') : '',
  );
  // networks wider than /16 (IPv4) get a warning, not an error
  const nfsWide = $derived(nfsOn && clientList.some((c) => /^\d+(\.\d+){3}\/(\d+)$/.test(c) && Number(c.split('/')[1]) < 16));
  // the spec as sent to the helper; nfs only when the switch is or was on
  function payload() {
    const o = { ...spec, time_machine_max_size: spec.time_machine && tmNum ? tmNum + tmUnit : '' };
    if (nfsOn || nfsWas) o.nfs = { enabled: nfsOn, clients: nfsOn ? clientList : [], read_only: nfsRO, confirm_rw: nfsOn && !nfsRO && nfsConfirm };
    if (nfsOn && nfsSquash) Object.assign(o.nfs, { all_squash: true, anon_uid: Number(nfsAnonUid) || 0, anon_gid: Number(nfsAnonGid) || 0 });
    return o;
  }
  async function showPreview() {
    touched = true;
    previewErr = '';
    if (nameErr || commentErr || tmErr || nfsErr) return;
    busy = true;
    try {
      preview = await api(`/api/shares/${encodeURIComponent(spec.name)}/preview`, { method: 'POST', body: { spec: payload() } });
    } catch (e) {
      preview = null;
      previewErr = e.message;
    } finally {
      busy = false;
    }
  }
  const principals = $derived.by(() => {
    if (!accounts) return [];
    return [
      ...accounts.groups.filter((g) => !g.system || accounts.assignable.includes(g.name)).map((g) => ['group', g.name]),
      ...accounts.users.map((u) => ['user', u.name]),
    ];
  });
  const vuOptions = $derived(principals.map(([ty, n]) => (ty === 'group' ? '@' + n : n)));

  function addVU(v) {
    if (v && !spec.valid_users.includes(v)) spec.valid_users = [...spec.valid_users, v];
  }
  function addACL() {
    if (!addSel) return;
    const [type, name] = addSel.split(':');
    if (!acl.some((e) => e.type === type && e.name === name)) acl = [...acl, { type, name, perm: 'r' }];
    addSel = '';
  }

  async function saveSettings() {
    touched = true;
    if (nameErr || commentErr || tmErr || nfsErr) return;
    busy = true;
    try {
      if (creating) {
        await api('/api/shares/create', { method: 'POST', body: { spec: payload(), acl } });
        toast(t('shm.created', { s: spec.name }));
      } else {
        await api(`/api/shares/${encodeURIComponent(spec.name)}/update`, { method: 'POST', body: { spec: payload() } });
        toast(t('shm.saved', { s: spec.name }));
      }
      open = false;
      onchanged?.();
    } catch (e) {
      toast(e.message, 'error', 10000);
    } finally {
      busy = false;
    }
  }

  async function saveACL() {
    if (recursive) {
      const ok = await confirm({ title: t('shm.acl.rec.q', { s: share.name }), detail: t('shm.acl.rec.d', { p: share.path }), confirmLabel: t('shm.acl.apply') });
      if (!ok) return;
    }
    busy = true;
    try {
      const r = await api(`/api/shares/${encodeURIComponent(share.name)}/acl`, { method: 'POST', body: { acl, recursive } });
      toast(t('shm.acl.saved', { s: share.name }));
      if (r?.job) openJob(r, t('shm.acl.job', { s: share.name }));
      loadACL();
    } catch (e) {
      toast(e.message, 'error', 10000);
    } finally {
      busy = false;
    }
  }

  async function removeShare() {
    const ok = await confirm({ title: t('shm.remove.q', { s: share.name }), detail: t('shm.remove.d', { p: share.path }), confirmLabel: t('shm.remove'), danger: true });
    if (!ok) return;
    busy = true;
    try {
      await api(`/api/shares/${encodeURIComponent(share.name)}/remove`, { method: 'POST', body: {} });
      toast(t('shm.removed', { s: share.name }));
      onchanged?.();
      tab = 'remove';
      removed = true;
    } catch (e) {
      toast(e.message, 'error', 10000);
    } finally {
      busy = false;
    }
  }
  let removed = $state(false);
  $effect(() => {
    if (open) removed = false;
  });

  async function deleteData() {
    const ok = await confirm({
      title: t('shm.delete.q', { p: share.path }),
      detail: t('shm.delete.d'),
      confirmLabel: t('shm.delete'),
      danger: true,
      typeName: share.name,
    });
    if (!ok) return;
    busy = true;
    try {
      await api(`/api/shares/${encodeURIComponent(share.name)}/delete-data`, { method: 'POST', body: { confirm: share.name } });
      toast(t('shm.deleted', { p: share.path }));
      open = false;
      onchanged?.();
    } catch (e) {
      toast(e.message, 'error', 10000);
    } finally {
      busy = false;
    }
  }
  const protectedShare = $derived(share && ['home', 'homes'].includes(share.name.toLowerCase()));
</script>

<Dialog bind:open side wide title={creating ? t('shm.create') : t('shm.edit', { s: share?.name })}>
  {#if !creating}
    <div class="tabs">
      <Segmented bind:value={tab} label={t('shm.edit', { s: share?.name })} options={[['settings', t('shm.tab.settings')], ['acl', t('shm.tab.acl')], ['remove', t('shm.tab.remove')]]} />
    </div>
  {/if}

  {#if tab === 'settings'}
    <form class="form" id="share-form" onsubmit={(e) => (e.preventDefault(), saveSettings())} novalidate>
      {#if creating}
        <div class="field">
          <label for="sh-name">{t('shm.name')}</label>
          <input id="sh-name" class="input" bind:value={spec.name} aria-invalid={touched && !!nameErr} aria-describedby="sh-name-h sh-name-e" autocomplete="off" spellcheck="false" />
          <span id="sh-name-h" class="fhint">{t('shm.name.h', { p: volume + '/' + (spec.name || '…') })}</span>
          <span id="sh-name-e" class="ferr">{touched || spec.name ? nameErr : ''}</span>
        </div>
      {:else}
        <p class="muted small">{t('sh.path')}: <code>{share.path}</code></p>
      {/if}
      <div class="field">
        <label for="sh-comment">{t('shm.comment')}</label>
        <input id="sh-comment" class="input" bind:value={spec.comment} aria-invalid={!!commentErr} aria-describedby="sh-comment-e" />
        <span id="sh-comment-e" class="ferr">{commentErr}</span>
      </div>
      <section class="teil">
        <h3>{t('shm.teil.schutz')}</h3>
        <Toggle bind:checked={spec.shadow_copy} label={t('sh.shadow')} hint={t('shm.shadow.h')} />
        <Toggle bind:checked={spec.recycle} label={t('sh.recycle')} hint={t('shm.recycle.h')} />
      </section>
      <section class="teil">
        <h3>{t('shm.teil.sicht')}</h3>
        <Toggle bind:checked={spec.browseable} label={t('shm.browseable')} hint={t('shm.browseable.h')} />
        <Toggle bind:checked={spec.read_only} label={t('shm.readonly')} hint={t('shm.readonly.h')} />
      </section>
      <section class="teil">
        <h3>{t('shm.teil.tm')}</h3>
        <Toggle bind:checked={spec.time_machine} label={t('shm.tm')} hint={t('shm.tm.h')} />
        {#if spec.time_machine}
          <p class="fhint">{t('shm.tm.avahi')}</p>
          <div class="field">
            <label for="sh-tm-max">{t('shm.tm.max')}</label>
            <div class="addrow">
              <input id="sh-tm-max" class="input" inputmode="numeric" bind:value={tmNum} aria-invalid={!!tmErr} aria-describedby="sh-tm-e" autocomplete="off" />
              <select class="input" bind:value={tmUnit} aria-label={t('shm.tm.max')}>
                <option value="G">{t('shm.tm.unit.G')}</option>
                <option value="T">{t('shm.tm.unit.T')}</option>
              </select>
            </div>
            <span class="fhint">{t('shm.tm.max.h')}</span>
            <span id="sh-tm-e" class="ferr">{tmErr}</span>
          </div>
        {/if}
      </section>
      <section class="teil">
        <h3>{t('shm.teil.nfs')}</h3>
        <Toggle bind:checked={nfsOn} label={t('shm.nfs')} hint={t('shm.nfs.h')} />
        {#if nfsOn && !nfsInstalled}
          <p class="ferr">{t('shm.nfs.missing')}</p>
        {/if}
        {#if nfsOn}
          <div class="field">
            <label for="sh-nfs-clients">{t('shm.nfs.clients')}</label>
            <textarea id="sh-nfs-clients" class="input" rows="3" bind:value={nfsClients} aria-invalid={!!nfsErr} aria-describedby="sh-nfs-e" spellcheck="false" placeholder="192.168.1.0/24"></textarea>
            <span class="fhint">{t('shm.nfs.clients.h')}</span>
            <span id="sh-nfs-e" class="ferr">{nfsErr}</span>
          </div>
          <Toggle bind:checked={nfsRO} label={t('shm.nfs.ro')} />
          <p class="ferr">{t('shm.nfs.warn')}</p>
          {#if nfsWide}<p class="ferr">{t('shm.nfs.wide')}</p>{/if}
          <Toggle bind:checked={nfsSquash} label={t('shm.nfs.squash')} />
          {#if nfsSquash}
            <span class="fhint">{t('shm.nfs.squash.h')}</span>
            <div class="field">
              <label for="sh-nfs-uid">{t('shm.nfs.anonuid')}</label>
              <input id="sh-nfs-uid" class="input" inputmode="numeric" bind:value={nfsAnonUid} placeholder="65534" />
            </div>
            <div class="field">
              <label for="sh-nfs-gid">{t('shm.nfs.anongid')}</label>
              <input id="sh-nfs-gid" class="input" inputmode="numeric" bind:value={nfsAnonGid} placeholder="65534" />
            </div>
          {/if}
          {#if !nfsRO}
            <label><input type="checkbox" bind:checked={nfsConfirm} /> {t('shm.nfs.rw.confirm')}</label>
          {/if}
          <p class="fhint">{t('shm.nfs.v4')}</p>
        {/if}
      </section>
      <section class="teil">
        <h3>{t('shm.validusers')}</h3>
        <p class="fhint">{t('shm.validusers.h')}</p>
        <div class="chips">
          {#each spec.valid_users as v (v)}
            <span class="chip"><Icon name={v.startsWith('@') ? 'users' : 'user'} size={13} />{v.startsWith('@') ? t('sh.group', { g: v.slice(1) }) : v}
              <button type="button" class="x" aria-label={t('shm.removeEntry', { e: v })} onclick={() => (spec.valid_users = spec.valid_users.filter((x) => x !== v))}><Icon name="close" size={12} /></button>
            </span>
          {:else}
            <span class="muted small">{t('sh.everyone')}</span>
          {/each}
        </div>
        <select class="input" aria-label={t('shm.addUser')} onchange={(e) => (addVU(e.currentTarget.value), (e.currentTarget.value = ''))}>
          <option value="">{t('shm.addUser')}</option>
          {#each vuOptions.filter((v) => !spec.valid_users.includes(v)) as v (v)}<option value={v}>{v.startsWith('@') ? t('sh.group', { g: v.slice(1) }) : v}</option>{/each}
        </select>
      </section>
      {#if creating}
        <fieldset>
          <legend>{t('shm.tab.acl')}</legend>
          {@render aclTable()}
        </fieldset>
      {/if}
      <section class="teil">
        <div>
          <button class="btn small" type="button" onclick={() => (preview ? (preview = null) : showPreview())} disabled={busy}>{preview ? t('shm.preview.hide') : t('shm.preview')}</button>
        </div>
        {#if previewErr}<p class="ferr">{previewErr}</p>{/if}
        {#if preview}
          <p class="fhint">{t('shm.preview.note')}</p>
          <h4>{t('shm.preview.smb')}</h4>
          <pre class="vorschau">{preview.smb}</pre>
          {#if preview.nfs}
            <h4>{t('shm.preview.nfs')} <code>{preview.nfs_file}</code></h4>
            <pre class="vorschau">{preview.nfs}</pre>
            {#if preview.nfs_missing}<p class="ferr">{t('shm.nfs.missing')}</p>{/if}
          {/if}
        {/if}
      </section>
    </form>
  {:else if tab === 'acl'}
    <p class="muted small">{t('shm.acl.intro', { p: share.path })}</p>
    {#if aclErr}
      <p class="ferr">{aclErr}</p>
    {:else if !aclLoaded}
      <p class="muted">{t('common.loading')}</p>
    {:else}
      {@render aclTable()}
      <label class="check"><input type="checkbox" bind:checked={recursive} /> {t('shm.acl.recursive')}</label>
      <p class="fhint">{t('shm.acl.recursive.h')}</p>
    {/if}
  {:else}
    {#if protectedShare}
      <p class="muted">{t('shm.protected')}</p>
    {:else if !removed}
      <section class="danger-zone">
        <h3><span class="led warn" aria-hidden="true"></span>{t('shm.remove')}</h3>
        <p class="muted small">{t('shm.remove.intro')}</p>
        <button class="btn danger" type="button" disabled={busy} onclick={removeShare}>{t('shm.remove')}</button>
      </section>
    {:else}
      <section class="danger-zone">
        <h3><span class="led fehler" aria-hidden="true"></span>{t('shm.delete')}</h3>
        <p class="muted small">{t('shm.delete.intro', { p: share.path })}</p>
        <button class="btn danger solid" type="button" disabled={busy} onclick={deleteData}>{t('shm.delete')}</button>
      </section>
    {/if}
  {/if}

  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (open = false)}>{t('common.close')}</button>
    {#if tab === 'settings'}
      <button class="btn primary" type="submit" form="share-form" disabled={busy}>{creating ? t('shm.create') : t('shm.speichern')}</button>
    {:else if tab === 'acl'}
      <button class="btn primary" type="button" onclick={saveACL} disabled={busy || !aclLoaded}>{t('shm.acl.apply')}</button>
    {/if}
  {/snippet}
</Dialog>

{#snippet aclTable()}
  <table class="table acl">
    <thead><tr><th>{t('shm.acl.who')}</th><th>{t('shm.acl.perm')}</th><th><span class="sr-only">{t('shm.removeEntry', { e: '' })}</span></th></tr></thead>
    <tbody>
      {#each acl as e, i (e.type + e.name)}
        <tr>
          <td><Icon name={e.type === 'group' ? 'users' : 'user'} size={14} /> {e.type === 'group' ? t('sh.group', { g: e.name }) : e.name}</td>
          <td>
            <Segmented size="sm" bind:value={acl[i].perm} label={e.name}
              options={[['rw', t('shm.perm.rw'), 'ok'], ['r', t('shm.perm.r')], ['none', t('shm.perm.none'), 'danger']]} />
          </td>
          <td class="x-cell"><button type="button" class="btn ghost icon small" aria-label={t('shm.removeEntry', { e: e.name })} onclick={() => (acl = acl.filter((_, j) => j !== i))}><Icon name="close" size={14} /></button></td>
        </tr>
      {:else}
        <tr><td colspan="3" class="muted small">{t('shm.acl.empty')}</td></tr>
      {/each}
    </tbody>
  </table>
  <div class="addrow">
    <select class="input" bind:value={addSel} aria-label={t('shm.acl.add')}>
      <option value="">{t('shm.acl.add')}</option>
      {#each principals.filter(([ty, n]) => !acl.some((x) => x.type === ty && x.name === n)) as [ty, n] (ty + n)}
        <option value={ty + ':' + n}>{ty === 'group' ? t('sh.group', { g: n }) : n}</option>
      {/each}
    </select>
    <button class="btn small" type="button" onclick={addACL} disabled={!addSel}>{t('shm.acl.addBtn')}</button>
  </div>
  <p class="fhint">{t('shm.acl.h')}</p>
{/snippet}

<style>
  .vorschau {
    margin: 0;
    padding: var(--a-3);
    overflow: auto;
    font-size: var(--t-sm);
    background: var(--flaeche-2, rgba(127, 127, 127, 0.1));
    border-radius: 8px;
    white-space: pre;
  }
  .teil h4 {
    margin: 0;
    font-size: var(--t-sm);
    font-weight: 600;
  }
  .tabs {
    margin-bottom: var(--a-5);
  }
  .form {
    display: grid;
    gap: var(--a-6);
  }
  .teil {
    display: grid;
    gap: var(--a-4);
  }
  .teil h3,
  fieldset legend {
    font-size: 0.9375rem;
    font-weight: 620;
  }
  fieldset {
    border: 0;
    padding: 0;
    margin: 0;
    display: grid;
    gap: var(--a-3);
  }
  .fhint {
    margin: 0;
    font-size: var(--t-sm);
    color: var(--text-3);
  }
  .ferr {
    font-size: var(--t-sm);
    color: var(--fehler-text);
    font-weight: 560;
  }
  .ferr:empty {
    display: none;
  }
  .chips {
    display: flex;
    gap: 6px;
    flex-wrap: wrap;
  }
  .chip {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 3px 3px 3px 10px;
    border-radius: 999px;
    background: var(--flaeche-3);
    font-size: 0.875rem;
    font-weight: 560;
  }
  .chip :global(svg) {
    color: var(--text-3);
  }
  .x {
    display: grid;
    place-items: center;
    width: 24px;
    height: 24px;
    border: 0;
    border-radius: 50%;
    background: transparent;
    color: var(--text-3);
    cursor: pointer;
  }
  .x:hover {
    background: var(--flaeche);
    color: var(--text);
  }
  .acl {
    border: 1px solid var(--linie);
    border-radius: var(--r-gruppe);
    overflow: hidden;
  }
  .acl td {
    vertical-align: middle;
  }
  .acl td :global(svg) {
    vertical-align: -2px;
    color: var(--text-3);
  }
  .x-cell {
    width: 1%;
  }
  .addrow {
    display: flex;
    gap: var(--a-2);
    margin-top: var(--a-3);
  }
  .addrow select {
    max-width: 300px;
  }
  .check {
    display: flex;
    gap: var(--a-2);
    align-items: center;
    margin-top: var(--a-4);
    font-weight: 560;
  }
  .danger-zone {
    border: 1px solid color-mix(in srgb, var(--fehler-text) 30%, var(--linie));
    border-radius: var(--r-gruppe);
    padding: var(--a-4) var(--a-5);
    display: grid;
    gap: var(--a-2);
    justify-items: start;
    margin-bottom: var(--a-4);
  }
  .danger-zone h3 {
    display: flex;
    align-items: center;
    gap: 10px;
    font-size: 0.9375rem;
  }
</style>
