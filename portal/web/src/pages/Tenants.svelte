<script>
  // Tenants (device administrator): list with users, limits and status; create,
  // edit, delete, and "Enter" (act as the tenant's administrator).
  import Icon from '../components/Icon.svelte';
  import PageHeader from '../components/PageHeader.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import Loading from '../components/Loading.svelte';
  import Dialog from '../components/Dialog.svelte';
  import Toggle from '../components/Toggle.svelte';
  import TenantQuotaPlan from '../components/TenantQuotaPlan.svelte';
  import TenantActivity from '../components/TenantActivity.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { toast, errorText } from '../lib/state.svelte.js';
  import { enterTenant } from '../lib/tenant.svelte.js';
  import { tt } from '../lib/texte-tenants.js';
  import { t } from '../lib/i18n.svelte.js';

  const res = resource('/api/tenants');
  const d = $derived(res.data);
  let q = $state('');
  let busy = $state(false);

  const list = $derived(
    (d?.tenants || []).filter((x) => !q || (x.id + ' ' + x.name).toLowerCase().includes(q.toLowerCase())),
  );
  const totalUsers = $derived((d?.tenants || []).reduce((n, x) => n + x.users.length, 0));
  const admins = (x) => x.users.filter((u) => u.role === 'admin').map((u) => u.name);

  // limits as short chips; 0 = unlimited and not shown
  function chips(l) {
    const out = [];
    if (l.disk_gb) out.push(tt('tn.lim.disk', { n: l.disk_gb }));
    if (l.ram_mb) out.push(tt('tn.lim.ram', { n: l.ram_mb }));
    if (l.cpu_percent) out.push(tt('tn.lim.cpu', { n: l.cpu_percent }));
    if (l.sites) out.push(tt('tn.lim.sites', { n: l.sites }));
    if (l.apps) out.push(tt('tn.lim.apps', { n: l.apps }));
    return out;
  }

  // ---------- create / edit ----------
  const idRe = /^[a-z][a-z0-9-]{1,23}$/;
  const userRe = /^[a-z][a-z0-9_-]{1,23}$/;
  const num = (v) => /^\d{1,7}$/.test(String(v ?? '').trim());
  let open = $state(false);
  let editing = $state(null); // tenant being edited; null = create
  let f = $state(blank());
  let withAdmin = $state(true);
  let touched = $state({});

  function blank() {
    return { id: '', name: '', users: '0', disk_gb: '0', ram_mb: '0', cpu_percent: '0', sites: '0', apps: '0', disabled: false,
      admin: { name: '', full_name: '', password: '' } };
  }
  const errs = $derived({
    id: editing ? '' : !idRe.test(f.id) || f.id.endsWith('-') || f.id.includes('--') ? tt('val.id') : d?.tenants.some((x) => x.id === f.id) ? tt('val.idTaken') : '',
    name: !f.name.trim() || f.name.length > 64 ? tt('val.name') : '',
    users: num(f.users) ? '' : tt('val.num'),
    disk_gb: num(f.disk_gb) ? '' : tt('val.num'),
    ram_mb: num(f.ram_mb) ? '' : tt('val.num'),
    cpu_percent: num(f.cpu_percent) ? '' : tt('val.num'),
    sites: num(f.sites) ? '' : tt('val.num'),
    apps: num(f.apps) ? '' : tt('val.num'),
    adminName: !editing && withAdmin && !userRe.test(f.admin.name) ? tt('val.user') : '',
    adminPw: !editing && withAdmin && f.admin.password.length < 10 ? tt('val.pw', { n: 10 }) : '',
  });
  const formOk = $derived(Object.values(errs).every((e) => !e));

  function openCreate() {
    editing = null;
    f = blank();
    withAdmin = true;
    touched = {};
    open = true;
  }
  function openEdit(x) {
    editing = x;
    const l = x.limits;
    f = { id: x.id, name: x.name, users: String(l.users), disk_gb: String(l.disk_gb), ram_mb: String(l.ram_mb),
      cpu_percent: String(l.cpu_percent), sites: String(l.sites), apps: String(l.apps), disabled: x.disabled, admin: blank().admin };
    touched = {};
    open = true;
  }
  const limitsBody = () => ({ users: +f.users, sites: +f.sites, apps: +f.apps, ram_mb: +f.ram_mb, disk_gb: +f.disk_gb, cpu_percent: +f.cpu_percent });
  function notes(r) {
    if (r?.warnings?.length) toast(tt('tn.warnings', { w: r.warnings.join('; ') }), 'warn', 9000);
  }
  async function save() {
    touched = { id: true, name: true, adminName: true, adminPw: true };
    if (!formOk) return;
    busy = true;
    try {
      if (editing) {
        const r = await api('/api/tenants/' + encodeURIComponent(editing.id), { method: 'PATCH', body: { name: f.name.trim(), limits: limitsBody(), disabled: f.disabled } });
        toast(tt('tn.saved', { n: f.name.trim() }));
        notes(r);
      } else {
        const body = { id: f.id, name: f.name.trim(), limits: limitsBody() };
        if (withAdmin) body.admin = { name: f.admin.name, full_name: f.admin.full_name, password: f.admin.password };
        const r = await api('/api/tenants', { method: 'POST', body });
        toast(tt('tn.created', { n: f.name.trim() }));
        notes(r);
      }
      open = false;
      res.reload();
    } catch (e) {
      toast(e.message, 'error', 9000);
      res.reload();
    } finally {
      busy = false;
    }
  }

  async function enter(x) {
    const ok = await confirm({ title: tt('tn.enter.title', { n: x.name }), detail: tt('tn.enter.hint'), confirmLabel: tt('tn.enter') });
    if (!ok) return;
    try {
      await enterTenant(x.id);
    } catch (e) {
      toast(e.message, 'error', 8000);
    }
  }

  async function remove() {
    const x = editing;
    if (x.users.length) {
      toast(tt('tn.delete.users', { n: x.users.length }), 'error', 9000);
      return;
    }
    const ok = await confirm({ title: tt('tn.delete.q', { n: x.name }), detail: tt('tn.delete.detail', { p: x.folder }), confirmLabel: tt('tn.delete'), danger: true, typeName: x.id });
    if (!ok) return;
    busy = true;
    try {
      const r = await api('/api/tenants/' + encodeURIComponent(x.id) + '?confirm=' + encodeURIComponent(x.id), { method: 'DELETE' });
      toast(tt('tn.deleted', { n: x.name }));
      notes(r);
      open = false;
      res.reload();
    } catch (e) {
      toast(e.message, 'error', 9000);
    } finally {
      busy = false;
    }
  }
</script>

<div class="page">
  <PageHeader title={tt('tn.title')} intro={tt('tn.intro')}>
    <button class="btn primary small" type="button" onclick={openCreate} disabled={!d}><Icon name="plus" size={15} />{tt('tn.create')}</button>
  </PageHeader>

  {#if res.loading}
    <Loading rows={5} />
  {:else if res.error}
    {#if res.error.status === 404}
      <ErrorState title={tt('tn.unavailable')} detail={tt('tn.unavailable.d')} onretry={() => res.reload()} />
    {:else}
      <ErrorState title={errorText(res.error, tt('tn.load'))} onretry={() => res.reload()} />
    {/if}
  {:else if !d.tenants.length}
    <EmptyState icon="users" title={tt('tn.empty.title')} detail={tt('tn.empty.detail')}>
      <button class="btn primary" type="button" onclick={openCreate}><Icon name="plus" size={15} />{tt('tn.create')}</button>
    </EmptyState>
  {:else}
    <section class="abschnitt" aria-labelledby="mandanten-h">
      <div class="abschnitt-kopf">
        <h2 class="abschnittstitel" id="mandanten-h">{tt('tn.title')}</h2>
        <span class="neben">{tt('tn.summary', { n: d.tenants.length, u: totalUsers })}</span>
        <input class="input suche rechts" type="search" placeholder={tt('tn.filter')} bind:value={q} aria-label={tt('tn.filter')} />
      </div>
      <div class="gruppe">
        <table class="table mandanten">
          <thead>
            <tr>
              <th scope="col">{tt('tn.col.tenant')}</th>
              <th scope="col">{tt('tn.col.users')}</th>
              <th scope="col">{tt('tn.col.limits')}</th>
              <th scope="col">{tt('tn.col.status')}</th>
              <th scope="col"><span class="sr-only">{tt('tn.edit')}</span></th>
            </tr>
          </thead>
          <tbody>
            {#each list as x (x.id)}
              {@const a = admins(x)}
              {@const c = chips(x.limits)}
              <tr class:gesperrt={x.disabled}>
                <td data-titel={tt('tn.col.tenant')}>
                  <button class="name" type="button" onclick={() => openEdit(x)}>
                    <span class="avatar"><Icon name="users" size={18} /></span>
                    <span class="mitte">
                      <span class="titel">{x.name}<span class="id num">{x.id}</span></span>
                      <span class="text leise small">{a.length ? tt('tn.admins', { a: a.join(', ') }) : tt('tn.noadmin')}</span>
                    </span>
                  </button>
                </td>
                <td class="num" data-titel={tt('tn.col.users')}>
                  {x.limits.users ? tt('tn.users.of', { n: x.users.length, m: x.limits.users }) : tt('tn.users.n', { n: x.users.length })}
                </td>
                <td data-titel={tt('tn.col.limits')}>
                  {#if c.length}
                    <span class="chips">{#each c as w (w)}<span class="etikett">{w}</span>{/each}</span>
                  {:else}
                    <span class="leise small">{tt('tn.lim.none')}</span>
                  {/if}
                </td>
                <td data-titel={tt('tn.col.status')}>
                  {#if x.disabled}
                    <span class="status fehler"><span class="led fehler" aria-hidden="true"></span><span class="wort">{tt('tn.status.disabled')}</span></span>
                  {:else}
                    <span class="status"><span class="led ok" aria-hidden="true"></span><span class="wort">{tt('tn.status.active')}</span></span>
                  {/if}
                </td>
                <td class="act r">
                  <button class="btn small" type="button" onclick={() => enter(x)}><Icon name="external" size={14} />{tt('tn.enter')}</button>
                  <button class="btn small ghost" type="button" onclick={() => openEdit(x)}>{tt('tn.edit')}</button>
                </td>
              </tr>
            {:else}
              <tr><td colspan="5" class="leise">{tt('tn.none.match')}</td></tr>
            {/each}
          </tbody>
        </table>
      </div>
      <p class="leise small">{tt('tn.f.later')}</p>
    </section>
    <TenantQuotaPlan onchange={() => res.reload()} />
    <TenantActivity system tenants={d.tenants} />
  {/if}
</div>

<Dialog bind:open side title={editing ? tt('tn.edit.title', { n: editing.name }) : tt('tn.new.title')}>
  <form class="form" id="tenant-form" onsubmit={(e) => (e.preventDefault(), save())} novalidate>
    {#if !editing}
      <div class="field">
        <label for="tn-id">{tt('tn.f.id')}</label>
        <input id="tn-id" class="input" bind:value={f.id} onblur={() => (touched.id = true)} aria-invalid={touched.id && !!errs.id}
          aria-describedby="tn-id-e tn-id-h" autocomplete="off" autocapitalize="none" spellcheck="false" />
        <span id="tn-id-h" class="fhint">{tt('tn.f.id.h', { id: f.id || 'meier' })}</span>
        <span id="tn-id-e" class="ferr">{touched.id ? errs.id : ''}</span>
      </div>
    {:else}
      <p class="muted small"><b class="num">{editing.id}</b> · {tt('tn.folder', { p: editing.folder })}</p>
    {/if}
    <div class="field">
      <label for="tn-name">{tt('tn.f.name')}</label>
      <input id="tn-name" class="input" bind:value={f.name} onblur={() => (touched.name = true)} aria-invalid={touched.name && !!errs.name} aria-describedby="tn-name-e tn-name-h" />
      <span id="tn-name-h" class="fhint">{tt('tn.f.name.h')}</span>
      <span id="tn-name-e" class="ferr">{touched.name ? errs.name : ''}</span>
    </div>

    <fieldset class="limits">
      <legend>{tt('tn.f.limits')}</legend>
      <p class="fhint">{tt('tn.f.limits.h')}</p>
      <div class="raster">
        {#each [['users', 'tn.f.users'], ['disk_gb', 'tn.f.disk'], ['ram_mb', 'tn.f.ram'], ['cpu_percent', 'tn.f.cpu'], ['sites', 'tn.f.sites'], ['apps', 'tn.f.apps']] as [k, label] (k)}
          <div class="field">
            <label for={'tn-' + k}>{tt(label)}</label>
            <input id={'tn-' + k} class="input" inputmode="numeric" bind:value={f[k]} aria-invalid={!!errs[k]} aria-describedby={'tn-' + k + '-e'} />
            <span id={'tn-' + k + '-e'} class="ferr">{errs[k]}</span>
          </div>
        {/each}
      </div>
      <p class="fhint">{tt('tn.f.disk.h')} {tt('tn.f.cpu.h')}</p>
    </fieldset>

    {#if editing}
      <Toggle bind:checked={f.disabled} label={tt('tn.f.disabled')} hint={tt('tn.f.disabled.h')} />
      <section class="sec">
        <h3>{tt('tn.users.title')}</h3>
        {#if editing.users.length}
          <ul class="nutzer">
            {#each editing.users as u (u.user)}
              <li>
                <span class="num">{u.user}</span>
                {#if u.full_name}<span class="leise">{u.full_name}</span>{/if}
                <span class="etikett" class:blau={u.role === 'admin'}>{tt('tn.role.' + u.role)}</span>
                {#if u.disabled}<span class="etikett fehler">{tt('tn.status.disabled')}</span>{/if}
              </li>
            {/each}
          </ul>
        {:else}
          <p class="muted small">{tt('tn.users.none')}</p>
        {/if}
      </section>
    {:else}
      <Toggle bind:checked={withAdmin} label={tt('tn.f.admin')} hint={tt('tn.f.admin.h')} />
      {#if withAdmin}
        <div class="field">
          <label for="tn-an">{tt('tn.f.admin.name')}</label>
          <input id="tn-an" class="input" bind:value={f.admin.name} onblur={() => (touched.adminName = true)} aria-invalid={touched.adminName && !!errs.adminName}
            aria-describedby="tn-an-e tn-an-h" autocomplete="off" autocapitalize="none" spellcheck="false" />
          <span id="tn-an-h" class="fhint">{tt('tn.f.admin.name.h', { id: f.id || 'meier', name: f.admin.name || 'anna' })}</span>
          <span id="tn-an-e" class="ferr">{touched.adminName ? errs.adminName : ''}</span>
        </div>
        <div class="field">
          <label for="tn-af">{tt('tn.f.admin.full')}</label>
          <input id="tn-af" class="input" bind:value={f.admin.full_name} />
        </div>
        <div class="field">
          <label for="tn-ap">{tt('tn.f.admin.pw')}</label>
          <input id="tn-ap" class="input" type="password" bind:value={f.admin.password} onblur={() => (touched.adminPw = true)} autocomplete="new-password"
            aria-invalid={touched.adminPw && !!errs.adminPw} aria-describedby="tn-ap-e" />
          <span id="tn-ap-e" class="ferr">{touched.adminPw ? errs.adminPw : ''}</span>
        </div>
      {/if}
    {/if}

    {#if editing}
      <section class="sec danger-zone">
        <h3><span class="led fehler" aria-hidden="true"></span> {tt('tn.delete')}</h3>
        <p class="muted small">{tt('tn.delete.d', { p: editing.folder })}</p>
        <button class="btn danger" type="button" onclick={remove} disabled={busy}>{tt('tn.delete')}</button>
      </section>
    {/if}
  </form>
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (open = false)}>{tt('tn.cancel')}</button>
    <button class="btn primary" type="submit" form="tenant-form" disabled={busy}>{busy ? t('common.loading') : editing ? tt('tn.save') : tt('tn.create.go')}</button>
  {/snippet}
</Dialog>

<style>
  .suche {
    width: 240px;
    min-height: 36px;
  }
  .mandanten td {
    vertical-align: middle;
  }
  .name {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    gap: var(--a-3);
    align-items: center;
    background: none;
    border: 0;
    padding: 0;
    text-align: left;
    font: inherit;
    color: inherit;
    cursor: pointer;
  }
  .avatar {
    display: grid;
    place-items: center;
    width: 38px;
    height: 38px;
    border-radius: 50%;
    background: var(--flaeche-3);
    color: var(--text-2);
  }
  .mitte {
    display: grid;
    gap: 2px;
    min-width: 0;
  }
  .titel {
    display: flex;
    gap: 8px;
    align-items: baseline;
    font-weight: 600;
    flex-wrap: wrap;
  }
  .id {
    font-weight: 420;
    color: var(--text-3);
    font-size: var(--t-sm);
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .act {
    white-space: nowrap;
  }
  .gesperrt .name {
    opacity: 0.6;
  }
  .limits {
    border: 1px solid var(--linie);
    border-radius: var(--r-gruppe);
    padding: var(--a-3) var(--a-4) var(--a-4);
    display: grid;
    gap: var(--a-2);
  }
  .limits legend {
    font-weight: 600;
    padding: 0 6px;
  }
  .raster {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: var(--a-3);
  }
  .nutzer {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 6px;
  }
  .nutzer li {
    display: flex;
    gap: 8px;
    align-items: center;
    flex-wrap: wrap;
  }
  @container (max-width: 760px) {
    .suche {
      width: 100%;
    }
  }
</style>
