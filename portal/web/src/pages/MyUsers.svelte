<script>
  // "My users": the tenant administrator manages the people of the own tenant
  // (also a sysadmin who entered it). Every member sees the tenant and can
  // change the own password. The server enforces everything again.
  import Icon from '../components/Icon.svelte';
  import PageHeader from '../components/PageHeader.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import Loading from '../components/Loading.svelte';
  import Dialog from '../components/Dialog.svelte';
  import Toggle from '../components/Toggle.svelte';
  import ZweiFaktor from '../components/ZweiFaktor.svelte';
  import Segmented from '../components/Segmented.svelte';
  import TenantUsage from '../components/TenantUsage.svelte';
  import TenantActivity from '../components/TenantActivity.svelte';
  import TenantApps from '../components/TenantApps.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { toast, errorText, app } from '../lib/state.svelte.js';
  import { isActing } from '../lib/tenant.svelte.js';
  import { tt } from '../lib/texte-tenants.js';
  import { t } from '../lib/i18n.svelte.js';

  const info = resource('/api/tenant');
  const me = $derived(info.data);
  const isAdmin = $derived(me?.role === 'admin' && me.permissions.includes('users'));
  // the user list exists for administrators only
  const lst = resource('/api/tenant/users');
  const d = $derived(lst.data);
  const minPw = $derived(d?.min_password || 10);
  const prefix = $derived(me?.tenant?.id || '');

  const PERMS = ['hosting', 'files', 'apps', 'users'];
  // tabs of a tenant administrator: users, activity, apps
  let tab = $state('users');
  const userRe = /^[a-z][a-z0-9_-]{1,23}$/;
  let busy = $state(false);

  const permText = (u) => (u.role === 'admin' ? tt('my.perm.all') : u.permissions.length ? u.permissions.map((p) => tt('my.perm.' + p)).join(', ') : tt('my.perm.none'));
  const reloadAll = () => Promise.all([info.reload(), lst.reload()]);
  const full = $derived(!!d && d.limits.users > 0 && d.users.length >= d.limits.users);

  // ---------- create ----------
  let createOpen = $state(false);
  let nu = $state(blank());
  let touched = $state({});
  function blank() {
    return { name: '', full_name: '', password: '', password2: '', role: 'user', permissions: ['files'] };
  }
  const errs = $derived({
    name: !userRe.test(nu.name) ? tt('val.user') : d?.users.some((u) => u.name === nu.name) ? t('val.exists') : '',
    full_name: /[:,]/.test(nu.full_name) ? t('val.fullname') : '',
    password: nu.password.length < minPw ? tt('val.pw', { n: minPw }) : '',
    password2: nu.password2 !== nu.password ? t('val.mismatch') : '',
  });
  const createOk = $derived(Object.values(errs).every((e) => !e));
  function openCreate() {
    nu = blank();
    touched = {};
    createOpen = true;
  }
  async function create() {
    touched = { name: true, full_name: true, password: true, password2: true };
    if (!createOk) return;
    busy = true;
    try {
      await api('/api/tenant/users', { method: 'POST', body: { name: nu.name, full_name: nu.full_name, password: nu.password, role: nu.role, permissions: nu.role === 'admin' ? [] : nu.permissions } });
      toast(tt('my.created', { u: nu.name, l: prefix + '.' + nu.name }), 'ok', 9000);
      createOpen = false;
      reloadAll();
    } catch (e) {
      toast(e.message, 'error', 9000);
    } finally {
      busy = false;
    }
  }

  // ---------- edit ----------
  let editOpen = $state(false);
  let cur = $state(null);
  let ed = $state({ full_name: '', role: 'user', permissions: [] });
  let pw = $state({ a: '', b: '' });
  let pwTouched = $state(false);
  let delHome = $state(false);
  const pwErr = $derived(pw.a.length < minPw ? tt('val.pw', { n: minPw }) : pw.b !== pw.a ? t('val.mismatch') : '');
  function openEdit(u) {
    cur = u;
    ed = { full_name: u.full_name || '', role: u.role, permissions: [...u.permissions] };
    pw = { a: '', b: '' };
    pwTouched = false;
    delHome = false;
    editOpen = true;
  }
  const enc = (u) => encodeURIComponent(u.name);
  async function patch(body, okMsg) {
    busy = true;
    try {
      await api('/api/tenant/users/' + enc(cur), { method: 'PATCH', body });
      toast(okMsg);
      await reloadAll();
      cur = d?.users.find((u) => u.name === cur.name) || null;
      if (!cur) editOpen = false;
    } catch (e) {
      toast(e.message, 'error', 9000);
    } finally {
      busy = false;
    }
  }
  const save = () => patch({ full_name: ed.full_name, role: ed.role, permissions: ed.role === 'admin' ? [] : ed.permissions }, tt('my.saved', { u: cur.name }));
  async function toggleOff() {
    if (!cur.disabled) {
      const ok = await confirm({ title: tt('my.off.title') + ': ' + cur.name, detail: tt('my.off.d'), confirmLabel: tt('my.off.go'), danger: true });
      if (!ok) return;
    }
    await patch({ disabled: !cur.disabled }, cur.disabled ? tt('my.on.done', { u: cur.name }) : tt('my.off.done', { u: cur.name }));
  }
  async function setPassword() {
    pwTouched = true;
    if (pwErr) return;
    busy = true;
    try {
      await api('/api/tenant/users/' + enc(cur) + '/password', { method: 'POST', body: { password: pw.a } });
      toast(tt('my.pw.done', { u: cur.name }));
      pw = { a: '', b: '' };
      pwTouched = false;
    } catch (e) {
      toast(e.message, 'error', 9000);
    } finally {
      busy = false;
    }
  }
  async function resetSecondFactor() {
    const name = cur.name;
    const ok = await confirm({ title: tt('my.mfa.reset.q', { u: name }), detail: tt('my.mfa.reset.d'), confirmLabel: tt('my.mfa.reset.go'), danger: true });
    if (!ok) return;
    busy = true;
    try {
      await api('/api/tenant/users/' + enc(cur) + '/second-factor/reset', { method: 'POST', body: {} });
      toast(tt('my.mfa.reset.done', { u: name }));
      await reloadAll();
      cur = d?.users.find((u) => u.name === name) || cur;
    } catch (e) {
      toast(e.message, 'error', 9000);
    } finally {
      busy = false;
    }
  }
  async function remove() {
    const name = cur.name;
    const ok = await confirm({ title: tt('my.del.q', { u: name }), detail: tt('my.del.detail'), confirmLabel: tt('my.del.go'), danger: true, typeName: name });
    if (!ok) return;
    busy = true;
    try {
      await api('/api/tenant/users/' + enc(cur) + '?confirm=' + encodeURIComponent(name) + (delHome ? '&delete_home=1' : ''), { method: 'DELETE' });
      toast(tt('my.del.done', { u: name }));
      editOpen = false;
      reloadAll();
    } catch (e) {
      toast(e.message, 'error', 9000);
    } finally {
      busy = false;
    }
  }

  // ---------- own password ----------
  let own = $state({ cur: '', a: '', b: '' });
  let ownTouched = $state(false);
  const ownErr = $derived(own.a.length < minPw ? tt('val.pw', { n: minPw }) : own.b !== own.a ? t('val.mismatch') : '');
  async function changeOwn() {
    ownTouched = true;
    if (ownErr || !own.cur) return;
    busy = true;
    try {
      await api('/api/tenant/password', { method: 'POST', body: { current: own.cur, password: own.a } });
      toast(tt('my.account.done'));
      own = { cur: '', a: '', b: '' };
      ownTouched = false;
    } catch (e) {
      toast(e.message, 'error', 9000);
    } finally {
      busy = false;
    }
  }
</script>

{#snippet knoepfe()}
  {#if isAdmin}
    <button class="btn primary small" type="button" onclick={openCreate} disabled={!d || full}><Icon name="plus" size={15} />{tt('my.create')}</button>
  {/if}
{/snippet}

<div class="page">
  <PageHeader title={tt('my.title')} intro={me ? tt(isAdmin ? 'my.intro' : 'my.intro.user', { n: me.tenant.name }) : ''}>{@render knoepfe()}</PageHeader>

  {#if info.loading}
    <Loading rows={5} />
  {:else if info.error}
    <ErrorState title={info.error.status === 400 ? tt('my.none') : errorText(info.error, tt('my.title'))} onretry={() => reloadAll()} />
  {:else}
    {#if isActing()}
      <p class="hinweis" role="note"><Icon name="info" size={16} />{tt('my.acting')}</p>
    {/if}

    <section class="abschnitt" aria-labelledby="mandant-h">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="mandant-h">{tt('my.tenant.title')}</h2></div>
      <div class="gruppe kacheln">
        <div><span class="leise small">{tt('my.tenant.title')}</span><b>{me.tenant.name}</b><span class="num leise small">{me.tenant.id}</span></div>
        <div><span class="leise small">{tt('my.tenant.role')}</span><b>{tt('tn.role.' + me.role)}</b></div>
        <div><span class="leise small">{tt('my.tenant.folder')}</span><b class="num">{me.folder}</b></div>
        <div><TenantUsage /></div>
      </div>
    </section>

    {#if isAdmin}
      <Segmented bind:value={tab} label={tt('my.title')} options={[['users', tt('my.tab.users')], ['activity', tt('my.tab.activity')], ['apps', tt('my.tab.apps')]]} />
    {/if}
    {#if isAdmin && tab === 'activity'}
      <TenantActivity />
    {:else if isAdmin && tab === 'apps'}
      <TenantApps />
    {:else if isAdmin}
      {#if lst.loading}
        <Loading rows={4} />
      {:else if lst.error}
        <ErrorState title={tt('my.error')} detail={lst.error.message} onretry={() => lst.reload()} />
      {:else}
        <section class="abschnitt" aria-labelledby="nutzer-h">
          <div class="abschnitt-kopf">
            <h2 class="abschnittstitel" id="nutzer-h">{tt('tn.users.title')}</h2>
            <span class="neben">{d.limits.users ? tt('my.limit', { n: d.users.length, m: d.limits.users }) : tt('my.limit.free', { n: d.users.length })}</span>
          </div>
          {#if full}<p class="leise small">{tt('my.limit.full')}</p>{/if}
          {#if d.users.length}
            <div class="gruppe">
              {#each d.users as u (u.user)}
                <button class="zeile konto" class:gesperrt={u.disabled} type="button" onclick={() => openEdit(u)}>
                  <span class="avatar" class:admin={u.role === 'admin'}>{(u.full_name || u.name).slice(0, 1).toUpperCase()}</span>
                  <span class="mitte">
                    <span class="titel">{u.name}{#if u.full_name}<span class="voll"> {u.full_name}</span>{/if}
                      {#if u.me}<span class="etikett blau">{tt('my.me')}</span>{/if}</span>
                    <span class="text">{tt('tn.role.' + u.role)} · {permText(u)}{#if u.second_factor} · {tt('my.mfa.on')}{/if}</span>
                  </span>
                  <span class="hinten">
                    {#if u.disabled}<span class="status fehler"><span class="led fehler" aria-hidden="true"></span><span class="wort">{tt('my.status.disabled')}</span></span>
                    {:else}<span class="status"><span class="led ok" aria-hidden="true"></span><span class="wort">{tt('my.status.active')}</span></span>{/if}
                    <span class="num leise">{u.user}</span>
                    <Icon name="chevron" size={16} />
                  </span>
                </button>
              {/each}
            </div>
          {:else}
            <EmptyState icon="user" title={tt('my.empty')} detail={tt('tn.users.none')} />
          {/if}
        </section>
      {/if}
    {/if}

    <section class="abschnitt" aria-labelledby="konto-h">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="konto-h">{tt('my.account.title')}</h2></div>
      {#if !isActing()}
        <div class="panel">
          <p class="muted small">{tt('my.account.d')}</p>
          <form class="form eigenes" onsubmit={(e) => (e.preventDefault(), changeOwn())} novalidate>
            <div class="field">
              <label for="my-cur">{tt('my.account.cur')}</label>
              <input id="my-cur" class="input" type="password" bind:value={own.cur} autocomplete="current-password" />
            </div>
            <div class="field">
              <label for="my-a">{tt('my.account.new')}</label>
              <input id="my-a" class="input" type="password" bind:value={own.a} autocomplete="new-password" aria-invalid={ownTouched && !!ownErr} aria-describedby="my-a-e" />
            </div>
            <div class="field">
              <label for="my-b">{tt('my.f.pw2')}</label>
              <input id="my-b" class="input" type="password" bind:value={own.b} autocomplete="new-password" />
              <span id="my-a-e" class="ferr">{ownTouched ? ownErr : ''}</span>
            </div>
            <div><button class="btn" type="submit" disabled={busy || !own.cur || !own.a}>{tt('my.account.go')}</button></div>
          </form>
        </div>
        <h3 class="unter">{tt('my.tfa')}</h3>
        <ZweiFaktor />
      {/if}
    </section>
  {/if}
</div>

<Dialog bind:open={createOpen} side title={tt('my.create.title')}>
  <form class="form" id="my-create" onsubmit={(e) => (e.preventDefault(), create())} novalidate>
    <div class="field">
      <label for="nu-name">{tt('my.f.name')}</label>
      <input id="nu-name" class="input" bind:value={nu.name} onblur={() => (touched.name = true)} aria-invalid={touched.name && !!errs.name}
        aria-describedby="nu-name-e nu-name-h" autocomplete="off" autocapitalize="none" spellcheck="false" />
      <span id="nu-name-h" class="fhint">{tt('my.f.name.h', { p: prefix })}</span>
      <span id="nu-name-e" class="ferr">{touched.name ? errs.name : ''}</span>
    </div>
    <div class="field">
      <label for="nu-full">{tt('my.f.full')}</label>
      <input id="nu-full" class="input" bind:value={nu.full_name} aria-invalid={!!errs.full_name} aria-describedby="nu-full-e" />
      <span id="nu-full-e" class="ferr">{errs.full_name}</span>
    </div>
    <div class="field">
      <label for="nu-pw">{tt('my.f.pw')}</label>
      <input id="nu-pw" class="input" type="password" bind:value={nu.password} onblur={() => (touched.password = true)} autocomplete="new-password"
        aria-invalid={touched.password && !!errs.password} aria-describedby="nu-pw-e nu-pw-h" />
      <span id="nu-pw-h" class="fhint">{tt('my.f.pw.h', { n: minPw })}</span>
      <span id="nu-pw-e" class="ferr">{touched.password ? errs.password : ''}</span>
    </div>
    <div class="field">
      <label for="nu-pw2">{tt('my.f.pw2')}</label>
      <input id="nu-pw2" class="input" type="password" bind:value={nu.password2} onblur={() => (touched.password2 = true)} autocomplete="new-password"
        aria-invalid={touched.password2 && !!errs.password2} aria-describedby="nu-pw2-e" />
      <span id="nu-pw2-e" class="ferr">{touched.password2 ? errs.password2 : ''}</span>
    </div>
    <fieldset class="rolle">
      <legend>{tt('my.f.role')}</legend>
      <label class="check"><input type="radio" value="user" bind:group={nu.role} /> {tt('tn.role.user')}</label>
      <label class="check"><input type="radio" value="admin" bind:group={nu.role} /> {tt('tn.role.admin')}</label>
      <span class="fhint">{tt('my.role.h')}</span>
    </fieldset>
    {#if nu.role === 'user'}
      <fieldset class="rolle">
        <legend>{tt('my.f.perm')}</legend>
        {#each PERMS as p (p)}
          <label class="check"><input type="checkbox" value={p} bind:group={nu.permissions} /> {tt('my.perm.' + p)}</label>
        {/each}
        <span class="fhint">{tt('my.perm.h')}</span>
      </fieldset>
    {/if}
  </form>
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (createOpen = false)}>{tt('tn.cancel')}</button>
    <button class="btn primary" type="submit" form="my-create" disabled={busy}>{busy ? t('common.loading') : tt('my.create.go')}</button>
  {/snippet}
</Dialog>

<Dialog bind:open={editOpen} side title={cur ? tt('my.edit.title', { u: cur.name }) : ''}>
  {#if cur}
    <p class="muted small"><span class="num">{cur.user}</span></p>
    <section class="sec">
      <div class="field">
        <label for="ed-full">{tt('my.f.full')}</label>
        <input id="ed-full" class="input" bind:value={ed.full_name} />
      </div>
      <fieldset class="rolle">
        <legend>{tt('my.f.role')}</legend>
        <label class="check"><input type="radio" value="user" bind:group={ed.role} disabled={cur.me} /> {tt('tn.role.user')}</label>
        <label class="check"><input type="radio" value="admin" bind:group={ed.role} disabled={cur.me} /> {tt('tn.role.admin')}</label>
        {#if cur.me}<span class="fhint">{tt('my.role.self')}</span>{:else}<span class="fhint">{tt('my.role.h')}</span>{/if}
      </fieldset>
      {#if ed.role === 'user'}
        <fieldset class="rolle">
          <legend>{tt('my.f.perm')}</legend>
          {#each PERMS as p (p)}
            <label class="check"><input type="checkbox" value={p} bind:group={ed.permissions} /> {tt('my.perm.' + p)}</label>
          {/each}
          <span class="fhint">{tt('my.perm.h')}</span>
        </fieldset>
      {/if}
      <div><button class="btn primary" type="button" onclick={save} disabled={busy}>{tt('my.save')}</button></div>
    </section>
    {#if !cur.me}
    <section class="sec">
      <h3>{tt('my.pw.title')}</h3>
      <p class="muted small">{tt('my.pw.d')}</p>
      <form class="form" onsubmit={(e) => (e.preventDefault(), setPassword())} novalidate>
        <input class="input" type="password" bind:value={pw.a} placeholder={tt('my.f.pw')} aria-label={tt('my.f.pw')} autocomplete="new-password" />
        <input class="input" type="password" bind:value={pw.b} placeholder={tt('my.f.pw2')} aria-label={tt('my.f.pw2')} autocomplete="new-password"
          aria-invalid={pwTouched && !!pwErr} aria-describedby="pw-e" />
        <span id="pw-e" class="ferr">{pwTouched ? pwErr : ''}</span>
        <div><button class="btn" type="submit" disabled={busy || !pw.a}>{tt('my.pw.go')}</button></div>
      </form>
    </section>
    {/if}
    {#if cur.second_factor && !cur.me}
      <section class="sec">
        <h3>{tt('my.mfa.reset')}</h3>
        <p class="muted small">{tt('my.mfa.reset.d')}</p>
        <button class="btn" type="button" onclick={resetSecondFactor} disabled={busy}><Icon name="lock" size={15} />{tt('my.mfa.reset')}</button>
      </section>
    {/if}
    <section class="sec">
      <h3>{tt('my.off.title')}</h3>
      <p class="muted small">{tt('my.off.d')}</p>
      <button class="btn {cur.disabled ? '' : 'danger'}" type="button" onclick={toggleOff} disabled={busy || cur.me}>
        <Icon name="lock" size={15} />{cur.disabled ? tt('my.on.go') : tt('my.off.go')}
      </button>
      {#if cur.me}<p class="fhint">{tt('my.off.self')}</p>{/if}
    </section>
    <section class="sec danger-zone">
      <h3><span class="led fehler" aria-hidden="true"></span> {tt('my.del.title')}</h3>
      <p class="muted small">{tt('my.del.d')}</p>
      <label class="check"><input type="checkbox" bind:checked={delHome} /> {tt('my.del.home')}</label>
      <button class="btn danger" type="button" onclick={remove} disabled={busy || cur.me}>{tt('my.del.go')}</button>
      {#if cur.me}<p class="fhint">{tt('my.del.self')}</p>{/if}
    </section>
  {/if}
</Dialog>

<style>
  .hinweis {
    display: flex;
    gap: 8px;
    align-items: center;
    margin: 0;
    padding: var(--a-3) var(--a-4);
    border: 1px solid var(--linie);
    border-radius: var(--r-gruppe);
    background: var(--flaeche-2);
    font-size: var(--t-sm);
  }
  .kacheln {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(190px, 1fr));
  }
  .kacheln > div {
    display: grid;
    gap: 2px;
    padding: var(--a-4) var(--a-5);
    border-left: 1px solid var(--linie);
    min-width: 0;
  }
  .kacheln > div:first-child {
    border-left: 0;
  }
  .kacheln b {
    overflow-wrap: anywhere;
  }
  .konto {
    grid-template-columns: auto minmax(0, 1fr) auto;
    width: 100%;
    border-left: 0;
    border-right: 0;
    border-bottom: 0;
    background: none;
    text-align: left;
    cursor: pointer;
    font: inherit;
    color: inherit;
  }
  .konto:first-child {
    border-top: 0;
  }
  .konto:hover {
    background: var(--flaeche-2);
  }
  .avatar {
    display: grid;
    place-items: center;
    width: 40px;
    height: 40px;
    border-radius: 50%;
    background: var(--flaeche-3);
    color: var(--text-2);
    font-stretch: var(--breit);
    font-weight: 620;
  }
  .avatar.admin {
    background: var(--gehaeuse-taste);
    color: #fff;
  }
  .mitte {
    display: grid;
    gap: 2px;
    min-width: 0;
  }
  .titel {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .voll {
    font-weight: 420;
    color: var(--text-2);
  }
  .gesperrt .titel,
  .gesperrt .avatar {
    opacity: 0.6;
  }
  .rolle {
    border: 1px solid var(--linie);
    border-radius: var(--r-gruppe);
    padding: var(--a-3) var(--a-4);
    display: grid;
    gap: var(--a-2);
  }
  .rolle legend {
    font-weight: 600;
    padding: 0 6px;
  }
  .eigenes {
    max-width: 420px;
  }
  .unter {
    margin: var(--a-5) 0 var(--a-2);
  }
</style>
