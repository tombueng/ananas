<script>
  import Icon from '../components/Icon.svelte';
  import PageHeader from '../components/PageHeader.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import Loading from '../components/Loading.svelte';
  import Dialog from '../components/Dialog.svelte';
  import Toggle from '../components/Toggle.svelte';
  import VertrauteGeraete from '../components/TrustedDevices.svelte';
  import HerkunftEditor from '../components/HerkunftEditor.svelte';
  import { tz, KLASSEN, herkunftFehler } from '../lib/texte-zugang.js';
  import { resource } from '../lib/resource.svelte.js';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { openJob } from '../lib/jobs.svelte.js';
  import { toast, errorText } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { useRouter, qget } from '../lib/router.svelte.js';
  const router = useRouter();
  // eingebettet: shown as a tab of another page (sign-in service) – no own page header
  let { eingebettet = false } = $props();

  const acc = resource('/api/accounts');
  // network class and address of this very browser (sign-in origin)
  const hk = resource('/api/origin');
  const jetzt = $derived(hk.data ? { class: hk.data.class, address: hk.data.address } : null);
  let q = $state('');
  let herkunftFilter = $state('');

  const d = $derived(acc.data);
  // a user without a saved rule may sign in from everywhere
  const darf = (u, k) => !u.origin || u.origin.allowed.includes(k);
  const users = $derived(
    (d?.users || [])
      .filter((u) => !q || (u.name + ' ' + (u.full_name || '')).toLowerCase().includes(q.toLowerCase()))
      .filter((u) => !herkunftFilter || (herkunftFilter === 'keine' ? !u.origin : darf(u, herkunftFilter))),
  );
  const herkunftKurz = (u) => (u.origin ? u.origin.allowed.map((k) => tz('hz.kurz.' + k)).join(', ') : tz('hz.alle.kurz'));
  const vorgabeText = $derived(
    d?.origin_default
      ? d.origin_default.allowed.map((k) => tz('hz.' + k)).join(', ') + (d.origin_default.exceptions.length ? ' + ' + tz('hz.vorgabe.ausnahmen') : '')
      : '',
  );
  const nameRe = /^[a-z_][a-z0-9_-]{0,31}$/;

  // ---------- create ----------
  let createOpen = $state(false);
  let nu = $state({ name: '', full_name: '', password: '', password2: '', groups: [], ssh: false });
  let busy = $state(false);
  let touched = $state({});
  const exists = (n) => d?.users.some((u) => u.name === n) || d?.groups.some((g) => g.name === n);
  const errs = $derived({
    name: !nu.name ? t('val.required') : !nameRe.test(nu.name) ? t('val.username') : exists(nu.name) ? t('val.exists') : '',
    full_name: /[:,]/.test(nu.full_name) ? t('val.fullname') : '',
    password: nu.password.length < (d?.min_password || 10) ? t('val.password', { n: d?.min_password || 10 }) : '',
    password2: nu.password2 !== nu.password ? t('val.mismatch') : '',
  });
  const createOk = $derived(!errs.name && !errs.full_name && !errs.password && !errs.password2);

  // /users?new=1 from the palette
  let neuOffen = false;
  $effect(() => {
    if (!neuOffen && qget(router.query, 'new', 'neu') === '1' && d?.available) {
      neuOffen = true;
      openCreate();
    }
  });
  function openCreate() {
    nu = { name: '', full_name: '', password: '', password2: '', groups: [], ssh: false };
    touched = {};
    createOpen = true;
  }
  async function create() {
    touched = { name: true, full_name: true, password: true, password2: true };
    if (!createOk) return;
    busy = true;
    try {
      await api('/api/accounts/users', { method: 'POST', body: { name: nu.name, full_name: nu.full_name, password: nu.password, groups: nu.groups, ssh: nu.ssh } });
      toast(t('usr.created', { u: nu.name }));
      createOpen = false;
      acc.reload();
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      busy = false;
    }
  }

  // ---------- edit ----------
  let editOpen = $state(false);
  let cur = $state(null);
  let pw = $state({ a: '', b: '' });
  let groups = $state([]);
  let pwTouched = $state(false);
  const pwErr = $derived(pw.a.length < (d?.min_password || 10) ? t('val.password', { n: d?.min_password || 10 }) : pw.b !== pw.a ? t('val.mismatch') : '');
  const isMe = $derived(cur && d && cur.name === d.me);

  function openEdit(u) {
    cur = u;
    pw = { a: '', b: '' };
    pwTouched = false;
    groups = u.groups.filter((g) => d.assignable.includes(g) && g !== 'users');
    editOpen = true;
  }
  async function act(path, body, okMsg) {
    busy = true;
    try {
      const r = await api(`/api/accounts/users/${encodeURIComponent(cur.name)}/${path}`, { method: 'POST', body });
      toast(okMsg);
      await acc.reload();
      cur = acc.data.users.find((u) => u.name === cur.name) || null;
      if (!cur) editOpen = false;
      return r;
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      busy = false;
    }
  }
  async function setPassword() {
    pwTouched = true;
    if (pwErr) return;
    await act('password', { password: pw.a }, t('usr.pwSet', { u: cur.name }));
    pw = { a: '', b: '' };
    pwTouched = false;
  }
  async function saveGroups() {
    await act('groups', { groups }, t('usr.groupsSaved', { u: cur.name }));
  }
  async function toggleLock() {
    if (!cur.locked) {
      const ok = await confirm({ title: t('usr.lock.q', { u: cur.name }), detail: t('usr.lock.d'), confirmLabel: t('usr.lock'), danger: true });
      if (!ok) return;
    }
    await act('lock', { lock: !cur.locked }, cur.locked ? t('usr.unlocked', { u: cur.name }) : t('usr.locked', { u: cur.name }));
  }
  async function saveHerkunft(rule) {
    busy = true;
    try {
      await api(`/api/accounts/users/${encodeURIComponent(cur.name)}/origin`, { method: 'POST', body: rule });
      toast(tz('hz.gespeichert', { u: cur.name }));
      await acc.reload();
      cur = acc.data.users.find((u) => u.name === cur.name) || null;
      hk.reload();
    } catch (e) {
      toast(herkunftFehler(e), 'error', 8000);
    } finally {
      busy = false;
    }
  }
  // default for new users
  let vorgabeOpen = $state(false);
  async function saveVorgabe(rule) {
    busy = true;
    try {
      await api('/api/accounts/origin-default', { method: 'POST', body: rule });
      toast(tz('hz.vorgabe.gespeichert'));
      vorgabeOpen = false;
      await acc.reload();
    } catch (e) {
      toast(herkunftFehler(e), 'error', 8000);
    } finally {
      busy = false;
    }
  }
  async function setSSH(v) {
    await act('ssh', { ssh: v }, v ? t('usr.sshOn', { u: cur.name }) : t('usr.sshOff', { u: cur.name }));
  }
  let delHome = $state(false);
  async function remove() {
    const name = cur.name;
    const ok = await confirm({
      title: t('usr.delete.q', { u: name }),
      detail: delHome ? t('usr.delete.dHome', { h: d.home_base + '/' + name }) : t('usr.delete.d', { h: d.home_base + '/' + name }),
      confirmLabel: t('usr.delete'),
      danger: true,
      typeName: name,
    });
    if (!ok) return;
    const r = await act('delete', { confirm: name, delete_home: delHome }, t('usr.deleted', { u: name }));
    editOpen = false;
    if (r?.job) openJob(r, t('usr.deleteHome', { u: name }));
  }

  // ---------- groups ----------
  let newGroup = $state('');
  const groupErr = $derived(newGroup && (!nameRe.test(newGroup) ? t('val.username') : exists(newGroup) ? t('val.exists') : ''));
  async function createGroup() {
    if (!newGroup || groupErr) return;
    try {
      await api('/api/accounts/groups', { method: 'POST', body: { name: newGroup } });
      toast(t('grp.created', { g: newGroup }));
      newGroup = '';
      acc.reload();
    } catch (e) {
      toast(e.message, 'error', 8000);
    }
  }
  async function deleteGroup(g) {
    const ok = await confirm({ title: t('grp.delete.q', { g: g.name }), detail: t('grp.delete.d', { n: g.members.length }), confirmLabel: t('grp.delete'), danger: true });
    if (!ok) return;
    try {
      await api(`/api/accounts/groups/${encodeURIComponent(g.name)}/delete`, { method: 'POST', body: {} });
      toast(t('grp.deleted', { g: g.name }));
      acc.reload();
    } catch (e) {
      toast(e.message, 'error', 8000);
    }
  }
</script>

{#snippet knoepfe()}
  <a class="btn small" href="/account"><Icon name="key" size={15} />{t('nav.account')}</a>
  <button class="btn primary small" type="button" onclick={openCreate} disabled={!d?.available}><Icon name="plus" size={15} />{t('usr.create')}</button>
{/snippet}

<div class="page">
  {#if eingebettet}
    <div class="toolbar eingebettet">{@render knoepfe()}</div>
  {:else}
    <PageHeader title={t('usr.title')} intro={t('usr.intro')}>{@render knoepfe()}</PageHeader>
  {/if}

  {#if acc.loading}
    <Loading rows={6} />
  {:else if acc.error}
    <ErrorState title={errorText(acc.error, t('usr.title'))} onretry={() => acc.reload()} />
  {:else if !d.available}
    <ErrorState title={t('usr.unavailable')} detail={d.error} onretry={() => acc.reload()} />
  {:else}
    <section class="abschnitt" aria-labelledby="konten-h">
      <div class="abschnitt-kopf">
        <h2 class="abschnittstitel" id="konten-h">{t('usr.tab.users')}</h2>
        <span class="neben">{t('usr.anzahl', { n: d.users.length, a: d.users.filter((u) => u.admin).length })}</span>
        <select class="input herkunft-filter" bind:value={herkunftFilter} aria-label={tz('hz.filter')}>
          <option value="">{tz('hz.filter.alle')}</option>
          {#each KLASSEN as k (k)}<option value={k}>{tz('hz.filter.' + k)}</option>{/each}
          <option value="keine">{tz('hz.filter.keine')}</option>
        </select>
        <input class="input suche rechts" type="search" placeholder={t('usr.filter')} bind:value={q} aria-label={t('usr.filter')} />
      </div>
      {#if jetzt}
        <p class="leise small jetzt-zeile"><Icon name="globe" size={14} /> {tz('hz.jetzt.' + jetzt.class, { a: jetzt.address })}</p>
      {/if}
      <div class="gruppe">
        {#each users as u (u.name)}
          <button class="zeile konto" class:gesperrt={u.locked} type="button" onclick={() => openEdit(u)}>
            <span class="avatar" class:admin={u.admin}>{(u.full_name || u.name).slice(0, 1).toUpperCase()}</span>
            <span class="mitte">
              <span class="titel">{u.name}{#if u.full_name && u.full_name !== u.name}<span class="voll"> {u.full_name}</span>{/if}
                {#if u.name === d.me}<span class="etikett blau">{t('usr.me')}</span>{/if}</span>
              <span class="text">
                {u.admin ? t('usr.rolle.admin') : t('usr.rolle.normal')}{u.groups.filter((g) => g !== 'users' && !d.admin_groups.includes(g)).length ? ', ' + t('usr.inGruppen', { g: u.groups.filter((g) => g !== 'users' && !d.admin_groups.includes(g)).join(', ') }) : ''}
              </span>
            </span>
            <span class="hinten">
              {#if u.locked}<span class="status fehler"><span class="led fehler" aria-hidden="true"></span><span class="wort">{t('usr.lockedBadge')}</span></span>
              {:else}
                {#if u.no_password}<span class="etikett warn">{t('usr.nopass')}</span>{/if}
                {#if !u.samba}<span class="etikett warn">{t('usr.nosamba')}</span>{:else if u.samba_disabled}<span class="etikett warn">{t('usr.sambaOff')}</span>{/if}
                <span class="wege">{t('usr.weg.passwort')}{u.ssh ? ', SSH' : ''}</span>
                <span class="etikett herkunft" class:blau={u.origin} class:warn={!u.origin} title={tz('hz.spalte')}>{herkunftKurz(u)}{#if u.origin?.exceptions.length}{' '}{tz('hz.ausnahmen.kurz', { n: u.origin.exceptions.length })}{/if}</span>
              {/if}
              <span class="num leise">UID {u.uid}</span>
              <Icon name="chevron" size={16} />
            </span>
          </button>
        {:else}
          <div class="zeile"><span></span><span class="muted">{t('usr.keine')}</span><span></span></div>
        {/each}
      </div>
      <p class="leise small">{t('usr.note', { b: d.home_base })}</p>
      <div class="vorgabe">
        <div>
          <strong>{tz('hz.vorgabe')}</strong>
          <span class="leise small block">{tz('hz.vorgabe.d')}</span>
          <span class="small block">{tz('hz.vorgabe.aktuell', { l: vorgabeText })}</span>
        </div>
        <button class="btn small" type="button" onclick={() => (vorgabeOpen = true)}>{tz('hz.vorgabe.aendern')}</button>
      </div>
    </section>

    <section class="abschnitt" id="gruppen" aria-labelledby="gruppen-h">
      <div class="abschnitt-kopf">
        <h2 class="abschnittstitel" id="gruppen-h">{t('usr.tab.groups')}</h2>
        <span class="neben">{t('grp.neben')}</span>
      </div>
      <div class="gruppe">
        <table class="table gruppen">
          <thead><tr><th scope="col">{t('grp.name')}</th><th scope="col">{t('grp.members')}</th><th scope="col" class="r">GID</th><th scope="col"><span class="sr-only">{t('grp.delete')}</span></th></tr></thead>
          <tbody>
            {#each d.groups as g (g.name)}
              <tr>
                <td data-titel=""><span class="gname">{g.name}</span>
                  {#if d.admin_groups.includes(g.name)}<span class="etikett blau">{t('usr.admin')}</span>{/if}
                  {#if g.system}<span class="etikett">{t('grp.system')}</span>{/if}</td>
                <td class="mitglieder" data-titel={t('grp.members')}>{g.name === 'users' ? t('grp.allUsers') : g.members.join(', ') || '–'}</td>
                <td class="r num leise" data-titel="GID">{g.gid}</td>
                <td class="act">
                  {#if g.protected}
                    <span class="leise small" title={t('grp.protected.d')}><Icon name="lock" size={13} /> {t('grp.protected')}</span>
                  {:else}
                    <button class="btn small ghost danger" type="button" onclick={() => deleteGroup(g)}>{t('grp.delete')}</button>
                  {/if}
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
        <form class="newgroup" onsubmit={(e) => (e.preventDefault(), createGroup())}>
          <div class="field">
            <label for="ng">{t('grp.new')}</label>
            <input id="ng" class="input" bind:value={newGroup} aria-invalid={!!groupErr} aria-describedby="ng-e" autocomplete="off" placeholder="familie" />
            <span id="ng-e" class="ferr">{groupErr || ''}</span>
          </div>
          <button class="btn" type="submit" disabled={!newGroup || !!groupErr}><Icon name="plus" size={15} />{t('grp.create')}</button>
        </form>
      </div>
    </section>
  {/if}
</div>

<Dialog bind:open={createOpen} side title={t('usr.create')}>
  <form class="form" id="create-user" onsubmit={(e) => (e.preventDefault(), create())} novalidate>
    <div class="field">
      <label for="nu-name">{t('usr.name')}</label>
      <input id="nu-name" class="input" bind:value={nu.name} onblur={() => (touched.name = true)} aria-invalid={touched.name && !!errs.name}
        aria-describedby="nu-name-e nu-name-h" autocomplete="off" autocapitalize="none" spellcheck="false" />
      <span id="nu-name-h" class="fhint">{t('usr.name.h', { u: d?.next_uid })}</span>
      <span id="nu-name-e" class="ferr">{touched.name ? errs.name : ''}</span>
    </div>
    <div class="field">
      <label for="nu-full">{t('usr.fullname')}</label>
      <input id="nu-full" class="input" bind:value={nu.full_name} onblur={() => (touched.full_name = true)} aria-invalid={!!errs.full_name} aria-describedby="nu-full-e" />
      <span id="nu-full-e" class="ferr">{errs.full_name}</span>
    </div>
    <div class="field">
      <label for="nu-pw">{t('usr.password')}</label>
      <input id="nu-pw" class="input" type="password" bind:value={nu.password} onblur={() => (touched.password = true)} autocomplete="new-password"
        aria-invalid={touched.password && !!errs.password} aria-describedby="nu-pw-e nu-pw-h" />
      <span id="nu-pw-h" class="fhint">{t('usr.password.h')}</span>
      <span id="nu-pw-e" class="ferr">{touched.password ? errs.password : ''}</span>
    </div>
    <div class="field">
      <label for="nu-pw2">{t('usr.password2')}</label>
      <input id="nu-pw2" class="input" type="password" bind:value={nu.password2} onblur={() => (touched.password2 = true)} autocomplete="new-password"
        aria-invalid={touched.password2 && !!errs.password2} aria-describedby="nu-pw2-e" />
      <span id="nu-pw2-e" class="ferr">{touched.password2 ? errs.password2 : ''}</span>
    </div>
    <fieldset class="groups">
      <legend>{t('usr.groups')}</legend>
      {#each (d?.assignable || []).filter((g) => g !== 'users') as g (g)}
        <label class="check"><input type="checkbox" value={g} bind:group={nu.groups} /> {g}
          {#if d.admin_groups.includes(g)}<span class="muted small">{t('usr.grantsAdmin')}</span>{/if}</label>
      {/each}
    </fieldset>
    <Toggle bind:checked={nu.ssh} label={t('usr.ssh')} hint={t('usr.ssh.h')} />
  </form>
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (createOpen = false)}>{t('common.cancel')}</button>
    <button class="btn primary" type="submit" form="create-user" disabled={busy}>{busy ? t('common.loading') : t('usr.create')}</button>
  {/snippet}
</Dialog>

<Dialog bind:open={editOpen} side title={cur ? t('usr.edit', { u: cur.name }) : ''}>
  {#if cur}
    <section class="sec">
      <h3>{t('usr.password')}</h3>
      <form class="form" onsubmit={(e) => (e.preventDefault(), setPassword())} novalidate>
        <input class="input" type="password" bind:value={pw.a} placeholder={t('usr.password')} aria-label={t('usr.password')} autocomplete="new-password" />
        <input class="input" type="password" bind:value={pw.b} placeholder={t('usr.password2')} aria-label={t('usr.password2')} autocomplete="new-password"
          aria-invalid={pwTouched && !!pwErr} aria-describedby="pw-e" />
        <span id="pw-e" class="ferr">{pwTouched ? pwErr : ''}</span>
        <span class="fhint">{t('usr.password.both')}</span>
        <div><button class="btn" type="submit" disabled={busy || !pw.a}>{t('usr.setPassword')}</button></div>
      </form>
    </section>
    <section class="sec">
      <h3>{t('usr.groups')}</h3>
      <fieldset class="groups">
        <legend class="sr-only">{t('usr.groups')}</legend>
        {#each d.assignable.filter((g) => g !== 'users') as g (g)}
          <label class="check"><input type="checkbox" value={g} bind:group={groups} /> {g}
            {#if d.admin_groups.includes(g)}<span class="muted small">{t('usr.grantsAdmin')}</span>{/if}</label>
        {/each}
      </fieldset>
      <button class="btn" type="button" onclick={saveGroups} disabled={busy}>{t('usr.saveGroups')}</button>
      {#if isMe}<p class="fhint">{t('usr.selfAdmin')}</p>{/if}
    </section>
    <section class="sec">
      <h3>{tz('hz.titel')}</h3>
      <p class="muted small">{tz('hz.intro')}</p>
      {#key cur.name + JSON.stringify(cur.origin)}
        <HerkunftEditor regel={cur.origin || null} benutzer={cur.name} ich={isMe} {jetzt} {busy} onsave={saveHerkunft} />
      {/key}
    </section>
    <section class="sec">
      <h3>{t('usr.access')}</h3>
      <Toggle checked={cur.ssh} label={t('usr.ssh')} hint={t('usr.ssh.h')} disabled={busy} onchange={setSSH} />
    </section>
    {#key cur.name}<VertrauteGeraete benutzer={cur.name} kompakt />{/key}
    <section class="sec">
      <h3>{cur.locked ? t('usr.unlock') : t('usr.lock')}</h3>
      <p class="muted small">{cur.locked ? t('usr.unlock.d') : t('usr.lock.d')}</p>
      <button class="btn {cur.locked ? '' : 'danger'}" type="button" onclick={toggleLock} disabled={busy || isMe}>
        <Icon name="lock" size={15} />{cur.locked ? t('usr.unlock') : t('usr.lock')}
      </button>
      {#if isMe}<p class="fhint">{t('usr.selfLock')}</p>{/if}
    </section>
    <section class="sec danger-zone">
      <h3><span class="led fehler" aria-hidden="true"></span> {t('usr.delete')}</h3>
      <p class="muted small">{t('usr.delete.intro', { h: d.home_base + '/' + cur.name })}</p>
      <label class="check"><input type="checkbox" bind:checked={delHome} /> {t('usr.deleteHome.opt')}</label>
      <button class="btn danger" type="button" onclick={remove} disabled={busy || isMe}>{t('usr.delete')}</button>
    </section>
  {/if}
</Dialog>

<Dialog bind:open={vorgabeOpen} side title={tz('hz.vorgabe')}>
  <p class="muted small">{tz('hz.vorgabe.d')}</p>
  {#if vorgabeOpen && d?.origin_default}
    <HerkunftEditor vorgabe regel={d.origin_default} {busy} {jetzt} onsave={saveVorgabe} />
  {/if}
</Dialog>

<style>
  .herkunft-filter {
    width: auto;
    min-height: 36px;
  }
  .jetzt-zeile {
    display: flex;
    gap: 6px;
    align-items: center;
    margin: 0 0 var(--a-2);
  }
  .vorgabe {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: var(--a-4);
    padding: var(--a-4) var(--a-5);
    border-top: 1px solid var(--linie);
    background: var(--flaeche-2);
  }
  .block {
    display: block;
  }
  .eingebettet {
    justify-content: flex-end;
  }
  .suche {
    width: 240px;
    min-height: 36px;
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
  .wege {
    color: var(--text-2);
  }
  .gname {
    font-weight: 620;
    margin-right: 6px;
  }
  .mitglieder {
    color: var(--text-2);
  }
  .r {
    text-align: right;
  }
  .act {
    text-align: right;
    white-space: nowrap;
  }
  .newgroup {
    display: flex;
    gap: var(--a-3);
    align-items: flex-end;
    padding: var(--a-4) var(--a-5);
    border-top: 1px solid var(--linie);
    background: var(--flaeche-2);
  }
  .newgroup .field {
    flex: 1;
    max-width: 320px;
  }
  .form {
    display: grid;
    gap: var(--a-4);
  }
  .fhint {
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
  fieldset.groups {
    border: 1px solid var(--linie);
    border-radius: var(--r-gruppe);
    padding: var(--a-2) var(--a-4);
    margin: 0 0 var(--a-3);
    display: grid;
    gap: 2px;
  }
  legend {
    font-size: 0.9375rem;
    font-weight: 620;
    padding: 0 4px;
  }
  .check {
    display: flex;
    gap: var(--a-2);
    align-items: center;
    min-height: 36px;
  }
  .sec {
    padding: var(--a-4) 0 var(--a-5);
    border-bottom: 1px solid var(--linie);
    display: grid;
    gap: var(--a-3);
    justify-items: start;
  }
  .sec:first-child {
    padding-top: 0;
  }
  .sec:last-child {
    border-bottom: 0;
  }
  .sec h3 {
    font-size: 0.9375rem;
    font-weight: 620;
  }
  .sec .form,
  .sec fieldset {
    width: 100%;
  }
  .danger-zone {
    border: 1px solid color-mix(in srgb, var(--fehler-text) 30%, var(--linie)) !important;
    border-radius: var(--r-gruppe);
    padding: var(--a-4) var(--a-5) !important;
  }
  @container (max-width: 1023px) {
    .suche {
      width: 100%;
      margin-left: 0;
    }
    .konto {
      grid-template-columns: auto minmax(0, 1fr);
    }
    .konto .hinten {
      grid-column: 2;
      flex-wrap: wrap;
    }
    .gruppen thead {
      display: none;
    }
    .gruppen,
    .gruppen tbody,
    .gruppen tr,
    .gruppen td {
      display: block;
    }
    .gruppen tr {
      position: relative;
      padding: 10px var(--a-4);
      border-top: 1px solid var(--linie);
    }
    .gruppen tr:first-child {
      border-top: 0;
    }
    .gruppen td {
      border: 0;
      padding: 2px 0;
      text-align: left;
    }
    .gruppen td.act {
      position: absolute;
      right: 8px;
      top: 6px;
    }
    .newgroup {
      flex-wrap: wrap;
    }
  }
</style>
