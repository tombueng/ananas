<script>
  // SFTP access: a second SSH server offering single shares or folders to accounts of this NAS.
  // Every change is planned and confirmed first, runs as a job and can be undone. Off unless [sftp] enabled.
  // Keys are never shown again, only fingerprints.
  import Icon from '../components/Icon.svelte';
  import Loading from '../components/Loading.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import Dialog from '../components/Dialog.svelte';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { openJob } from '../lib/jobs.svelte.js';
  import { resource } from '../lib/resource.svelte.js';
  import { toast, errorText } from '../lib/state.svelte.js';
  import { dateTime } from '../lib/format.js';
  import { ts } from '../lib/texte-sftp.js';

  const res = resource('/api/sftp', { interval: 15_000 });
  const st = $derived(res.data);
  let busy = $state(false);

  // ---------------------------------------------------------------- texts of the helper's codes
  function say(kind, f) {
    const a = {};
    for (const [k, v] of Object.entries(f.args || {})) a[k] = Array.isArray(v) ? v.join(', ') : v;
    if (f.code === 'account_state' && a.state) a.state = ts('st.' + a.state);
    return ts('sf.' + kind + '.' + f.code, a);
  }
  const whyText = (c) => ts('sf.why.' + c);
  const when = (iso) => (iso ? dateTime(Math.floor(new Date(iso).getTime() / 1000)) : '–');

  // ---------------------------------------------------------------- plan, apply (one dialog for everything)
  let plan = $state(null);
  let planOpen = $state(false);
  let planApply = null;

  async function propose(request, apply) {
    busy = true;
    try {
      plan = await api('/api/sftp/plan', { method: 'POST', body: request });
      planApply = apply;
      if (plan.blockers.length && !formOpen) {
        toast(say('b', plan.blockers[0]), 'error', 9000);
        return false;
      }
      planOpen = true;
      return true;
    } catch (e) {
      toast(errorText(e), 'error', 9000);
      return false;
    } finally {
      busy = false;
    }
  }

  async function run() {
    const p = plan;
    planOpen = false;
    const ok = await confirm({ title: ts('sf.apply.title'), detail: p.title, confirmLabel: ts('sf.plan.apply'), danger: p.warnings.length > 0 });
    if (!ok) return;
    busy = true;
    try {
      const ref = await planApply(p.confirm);
      formOpen = false;
      openJob(ref, ts('sf.job'));
      await watch(ref.job);
    } catch (e) {
      toast(errorText(e), 'error', 9000);
    } finally {
      busy = false;
    }
  }

  async function watch(id) {
    for (let i = 0; i < 400; i++) {
      await new Promise((r) => setTimeout(r, 1200));
      try {
        const out = await api('/api/jobs/' + encodeURIComponent(id));
        if (out.job.state === 'running') continue;
        await res.reload();
        toast(out.job.state === 'ok' ? ts('sf.apply.done') : ts('sf.apply.failed'), out.job.state === 'ok' ? 'ok' : 'error', out.job.state === 'ok' ? 4500 : 12000);
        return;
      } catch {}
    }
  }

  const post = (path, body) => api(path, { method: 'POST', body });

  // service
  function service(action) {
    if (action === 'service_on' && !st.accounts.some((a) => a.state === 'active')) {
      toast(ts('sf.noaccount.start'), 'error', 7000);
      return;
    }
    return propose({ action }, (c) => post('/api/sftp/apply', { request: { action }, confirm: c }));
  }

  // undo
  async function undo() {
    const r = st.revert;
    const ok = await confirm({ title: ts('sf.undo.title'), detail: ts('sf.undo.detail', { t: r.title }), confirmLabel: ts('sf.undo.go'), danger: true });
    if (!ok) return;
    busy = true;
    try {
      const ref = await post('/api/sftp/revert', { confirm: r.title });
      openJob(ref, ts('sf.undo'));
      await watch(ref.job);
    } catch (e) {
      toast(errorText(e), 'error', 9000);
    } finally {
      busy = false;
    }
  }

  // delete
  async function remove(a) {
    const req = { action: 'account_delete', name: a.name };
    busy = true;
    let p;
    try {
      p = await post('/api/sftp/plan', req);
    } catch (e) {
      toast(errorText(e), 'error', 9000);
      return;
    } finally {
      busy = false;
    }
    if (p.blockers.length) return toast(say('b', p.blockers[0]), 'error', 9000);
    const ok = await confirm({ title: ts('sf.delete.title', { n: a.name }), detail: ts('sf.delete.detail'), confirmLabel: ts('sf.delete.go'), danger: true });
    if (!ok) return;
    busy = true;
    try {
      const ref = await post('/api/sftp/accounts/delete', { name: a.name, confirm: p.confirm });
      openJob(ref, ts('sf.job'));
      await watch(ref.job);
    } catch (e) {
      toast(errorText(e), 'error', 9000);
    } finally {
      busy = false;
    }
  }

  // ---------------------------------------------------------------- what an account sees
  let test = $state(null);
  let testOpen = $state(false);
  async function check(a) {
    busy = true;
    try {
      test = { name: a.name, ...(await post('/api/sftp/test', { name: a.name })) };
      testOpen = true;
    } catch (e) {
      toast(errorText(e), 'error', 9000);
    } finally {
      busy = false;
    }
  }

  // ---------------------------------------------------------------- account form
  let formOpen = $state(false);
  let form = $state(null);
  const offered = $derived((st?.shares || []).filter((s) => s.offered));

  function blank() {
    return { create: true, name: st.users[0] || '', comment: '', active: true, expires: '', password: false, newKeys: '', keys: [], remove: {}, grants: [grant()] };
  }
  const grant = () => ({ share: '', path: '', name: '', write: false });
  function open(a) {
    form = a
      ? { create: false, name: a.name, comment: a.comment || '', active: a.active, expires: a.expires || '', password: a.password, newKeys: '', keys: a.keys, remove: {},
          grants: a.grants.length ? a.grants.map((g) => ({ share: g.share, path: g.path || '', name: g.name || '', write: g.write })) : [grant()] }
      : blank();
    formOpen = true;
  }
  const accountBody = () => ({
    name: form.name,
    create: form.create,
    comment: form.comment,
    active: form.active,
    expires: form.expires,
    password: form.password,
    add_keys: form.newKeys.split('\n').map((l) => l.trim()).filter(Boolean),
    remove_keys: Object.keys(form.remove).filter((k) => form.remove[k]),
    grants: form.grants.filter((g) => g.share).map((g) => ({ share: g.share, path: g.path.trim(), name: g.name.trim(), write: g.write })),
  });
  function review() {
    const account = accountBody();
    return propose({ action: 'account_save', account }, (c) => post('/api/sftp/accounts', { account, confirm: c }));
  }
  const addGrant = () => form.grants.push(grant());
  const dropGrant = (i) => form.grants.splice(i, 1);

  // ---------------------------------------------------------------- log
  let log = $state(null);
  let logLoading = $state(false);
  async function loadLog() {
    logLoading = true;
    try {
      log = await api('/api/sftp/log');
    } catch (e) {
      toast(errorText(e), 'error', 9000);
    } finally {
      logLoading = false;
    }
  }

  const svc = $derived.by(() => {
    const s = st?.service;
    if (!s) return ['aus', ts('sf.svc.unknown')];
    switch (s.active) {
      case 'active': return ['ok', ts('sf.svc.running')];
      case 'activating': return ['warn', ts('sf.svc.starting')];
      case 'failed': return ['fehler', ts('sf.svc.failed')];
      case 'inactive': return ['aus', s.desired && !st.accounts.some((a) => a.state === 'active') ? ts('sf.svc.waiting') : ts('sf.svc.stopped')];
    }
    return ['aus', ts('sf.svc.unknown')];
  });
  const stateClass = (s) => (s === 'active' ? 'ok' : s === 'disabled' ? 'aus' : 'warn');
  const hostLabel = $derived(typeof location !== 'undefined' ? location.hostname : 'nas');
</script>

<div class="sftp">
  <p class="leise intro">{ts('sf.intro')}</p>

  {#if res.loading}
    <Loading rows={4} />
  {:else if res.error}
    <ErrorState title={errorText(res.error, ts('sf.error'))} onretry={() => res.reload()} />
  {:else if !st.enabled}
    <EmptyState icon="shield" title={ts('sf.off.title')} detail={ts('sf.off.detail')}>
      <pre class="code">{ts('sf.off.code')}</pre>
    </EmptyState>
  {:else}
    <section class="abschnitt" aria-labelledby="sf-svc">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="sf-svc">{ts('sf.service')}</h2></div>
      <div class="panel stack">
        <div class="zeile">
          <span class="status {svc[0]}"><span class="led {svc[0]}" aria-hidden="true"></span><span class="wort">{svc[1]}</span></span>
          <span class="badge">{ts('sf.port', { p: st.port })}</span>
          {#if st.service.active === 'active' && st.connections >= 0}
            <span class="leise small">{st.connections ? ts('sf.conn.n', { n: st.connections }) : ts('sf.conn.none')}</span>
          {/if}
          <span class="rechts">
            {#if st.service.desired}
              <button class="btn" type="button" disabled={busy} onclick={() => service('service_off')}>{ts('sf.stop')}</button>
            {:else}
              <button class="btn primary" type="button" disabled={busy} onclick={() => service('service_on')}>{ts('sf.start')}</button>
            {/if}
          </span>
        </div>
        <p class="small leise">{ts('sf.separate')} {st.passwords ? ts('sf.passwords.on') : ts('sf.passwords.off')}</p>
        {#if st.host_key}<p class="small leise">{ts('sf.hostkey')} <code>{st.host_key}</code></p>{/if}
        {#each st.findings as f}
          <p class="hinweis warn"><span></span><span class="text">{say('f', f)}</span><span></span></p>
        {/each}
      </div>
    </section>

    <section class="abschnitt" aria-labelledby="sf-expo">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="sf-expo">{ts('sf.expo')}</h2></div>
      <div class="panel stack">
        <p class="hinweis {st.exposure.state === 'forwarded' ? 'warn' : 'blau'}">
          <span></span>
          <span class="text">{ts('sf.expo.' + st.exposure.state, { ext: st.exposure.external, target: st.exposure.target })}</span>
          <span></span>
        </p>
        <p class="small leise">{ts('sf.expo.note', { p: st.port })}</p>
      </div>
    </section>

    <section class="abschnitt" aria-labelledby="sf-acc">
      <div class="abschnitt-kopf">
        <h2 class="abschnittstitel" id="sf-acc">{ts('sf.accounts')}</h2>
        <button class="btn small primary" type="button" disabled={busy} onclick={() => open(null)}><Icon name="plus" size={15} />{ts('sf.accounts.add')}</button>
      </div>
      {#if !st.accounts.length}
        <EmptyState icon="users" title={ts('sf.accounts.none')} detail={ts('sf.accounts.none.d')} />
      {:else}
        <ul class="konten">
          {#each st.accounts as a (a.name)}
            <li class="konto panel">
              <div class="kopf">
                <strong class="kname">{a.name}</strong>
                <span class="status {stateClass(a.state)}"><span class="led {stateClass(a.state)}" aria-hidden="true"></span><span class="wort">{ts('st.' + a.state)}</span></span>
                {#if a.comment}<span class="leise small">{a.comment}</span>{/if}
              </div>
              <ul class="ordner">
                {#each a.mounts as m}
                  <li>
                    <code>{m.name}</code>
                    <span class="etikett {m.mode === 'rw' ? 'warn' : ''}">{m.mode === 'rw' ? ts('sf.rw') : ts('sf.ro')}</span>
                    {#if m.problems?.length}<span class="warn-text small">{say('b', m.problems[0])}</span>{/if}
                  </li>
                {/each}
              </ul>
              <p class="small leise meta">
                <span>{ts('sf.keys.n', { n: a.keys.length })}{a.password ? ', ' + ts('sf.pw') : ''}</span>
                <span>{ts('sf.col.expires')}: {a.expires || ts('sf.never')}</span>
                <span>{ts('sf.col.last')}: {a.last_login ? when(a.last_login) : '–'}</span>
              </p>
              <div class="aktionen">
                <button class="btn small" type="button" disabled={busy} onclick={() => open(a)} aria-label={ts('sf.edit.aria', { n: a.name })}>{ts('sf.edit')}</button>
                <button class="btn small ghost" type="button" disabled={busy} onclick={() => check(a)} aria-label={ts('sf.check.aria', { n: a.name })}>{ts('sf.check')}</button>
                <button class="btn small ghost" type="button" disabled={busy} onclick={() => remove(a)} aria-label={ts('sf.delete.aria', { n: a.name })}><Icon name="trash" size={14} />{ts('sf.delete')}</button>
              </div>
            </li>
          {/each}
        </ul>
      {/if}
      {#if st.revert}
        <div class="leiste">
          <span class="small leise">{ts('sf.undo.last', { t: st.revert.title, u: st.revert.user, time: dateTime(st.revert.time) })}</span>
          <button class="btn" type="button" disabled={busy} onclick={undo}><Icon name="restart" size={15} />{ts('sf.undo')}</button>
        </div>
      {/if}
    </section>

    <section class="abschnitt" aria-labelledby="sf-log">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="sf-log">{ts('sf.log')}</h2></div>
      <p class="small leise">{ts('sf.log.d')} {ts('sf.log.guard')}</p>
      {#if log === null}
        <button class="btn small" type="button" disabled={logLoading} onclick={loadLog}>{ts('sf.log.show')}</button>
      {:else if !log.length}
        <p class="leise">{ts('sf.log.none')}</p>
      {:else}
        <div class="panel tabellenpanel">
          <table class="table">
            <thead><tr><th>{ts('sf.log.col.time')}</th><th>{ts('sf.log.col.result')}</th><th>{ts('sf.log.col.account')}</th><th>{ts('sf.log.col.from')}</th></tr></thead>
            <tbody>
              {#each log as e}
                <tr>
                  <td data-titel={ts('sf.log.col.time')}>{when(e.time)}</td>
                  <td data-titel={ts('sf.log.col.result')}><span class="etikett {e.result === 'accepted' ? '' : 'warn'}">{ts('sf.log.' + e.result)}</span></td>
                  <td data-titel={ts('sf.log.col.account')}><code>{e.account}</code></td>
                  <td data-titel={ts('sf.log.col.from')}><code>{e.ip}</code></td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}
    </section>
  {/if}
</div>

<Dialog bind:open={formOpen} title={form?.create ? ts('sf.form.new') : ts('sf.form.edit', { n: form?.name })} wide>
  {#if form}
    <form class="form" onsubmit={(e) => { e.preventDefault(); review(); }}>
      <div class="feld">
        <label for="sf-user">{ts('sf.form.user')}</label>
        {#if form.create}
          {#if st.users.length}
            <select id="sf-user" class="input" bind:value={form.name}>
              {#each st.users as u (u)}<option value={u}>{u}</option>{/each}
            </select>
          {:else}
            <p class="hinweis warn"><span></span><span class="text">{ts('sf.form.user.none')}</span><span></span></p>
          {/if}
        {:else}
          <input id="sf-user" class="input" value={form.name} disabled />
        {/if}
        <p class="small leise">{ts('sf.form.user.d')}</p>
      </div>

      <div class="feld">
        <label for="sf-comment">{ts('sf.form.comment')}</label>
        <input id="sf-comment" class="input" maxlength="80" bind:value={form.comment} />
      </div>

      <div class="feld">
        <span class="label" id="sf-keys-l">{ts('sf.form.keys')}</span>
        <p class="small leise">{ts('sf.form.keys.d')}</p>
        {#each form.keys as k (k.fingerprint)}
          <label class="check keyzeile">
            <input type="checkbox" bind:checked={form.remove[k.fingerprint]} />
            <span class="keyinfo"><code>{k.fingerprint}</code> <span class="leise small">{k.type}{k.type === 'ssh-rsa' ? ' ' + k.bits : ''}{k.comment ? ', ' + k.comment : ''}</span></span>
            <span class="small {form.remove[k.fingerprint] ? 'warn-text' : 'leise'}">{ts('sf.form.keys.remove')}</span>
          </label>
        {:else}
          {#if !form.create}<p class="leise small">{ts('sf.form.keys.none')}</p>{/if}
        {/each}
        <label for="sf-newkeys" class="small">{ts('sf.form.keys.new')}</label>
        <textarea id="sf-newkeys" class="input mono" rows="3" spellcheck="false" autocomplete="off" placeholder="ssh-ed25519 AAAA…" bind:value={form.newKeys}></textarea>
      </div>

      <div class="feld">
        <span class="label" id="sf-grants-l">{ts('sf.form.grants')}</span>
        <p class="small leise">{ts('sf.form.grants.d')}</p>
        {#each form.grants as g, i}
          <fieldset class="grant">
            <legend class="sr-only">{ts('sf.form.grants')} {i + 1}</legend>
            <div class="gfeld">
              <label for={'sf-g-s' + i}>{ts('sf.form.share')}</label>
              <select id={'sf-g-s' + i} class="input" bind:value={g.share}>
                <option value=""></option>
                {#each st.shares as s (s.name)}
                  <option value={s.name} disabled={!s.offered}>{s.own ? ts('sf.form.homes') : s.name}{s.offered ? '' : ' (' + ts('sf.form.share.no', { why: whyText(s.why) }) + ')'}</option>
                {/each}
              </select>
            </div>
            <div class="gfeld">
              <label for={'sf-g-p' + i}>{ts('sf.form.path')}</label>
              <input id={'sf-g-p' + i} class="input" placeholder={ts('sf.form.path.ph')} autocomplete="off" spellcheck="false" bind:value={g.path} />
            </div>
            <div class="gfeld">
              <label for={'sf-g-n' + i}>{ts('sf.form.name')}</label>
              <input id={'sf-g-n' + i} class="input" placeholder={ts('sf.form.name.ph')} maxlength="40" autocomplete="off" spellcheck="false" bind:value={g.name} />
            </div>
            <div class="gfeld">
              <label for={'sf-g-m' + i}>{ts('sf.form.mode')}</label>
              <select id={'sf-g-m' + i} class="input" value={g.write ? 'rw' : 'ro'} onchange={(e) => (g.write = e.currentTarget.value === 'rw')}>
                <option value="ro">{ts('sf.ro')}</option>
                <option value="rw">{ts('sf.rw')}</option>
              </select>
            </div>
            <button class="btn small ghost gweg" type="button" onclick={() => dropGrant(i)} disabled={form.grants.length < 2} aria-label={ts('sf.form.grant.remove', { n: i + 1 })}><Icon name="trash" size={14} /></button>
          </fieldset>
        {/each}
        <button class="btn small" type="button" onclick={addGrant} disabled={form.grants.length >= st.max.grants}><Icon name="plus" size={14} />{ts('sf.form.grant.add')}</button>
      </div>

      <div class="feld zwei">
        <div>
          <label for="sf-exp">{ts('sf.form.expires')}</label>
          <input id="sf-exp" class="input" type="date" bind:value={form.expires} />
          <p class="small leise">{ts('sf.form.expires.d')}</p>
        </div>
        <div>
          <label class="check"><input type="checkbox" bind:checked={form.active} /> {ts('sf.form.active')}</label>
          <label class="check"><input type="checkbox" bind:checked={form.password} disabled={!st.passwords} /> {ts('sf.form.password')}</label>
          <p class="small leise">{st.passwords ? ts('sf.form.password.d') : ts('sf.form.password.off')}</p>
        </div>
      </div>
      {#if plan?.blockers?.length && !planOpen}
        <ul class="list">{#each plan.blockers as b}<li class="hinweis fehler"><span></span><span class="text">{say('b', b)}</span><span></span></li>{/each}</ul>
      {/if}
      <button type="submit" class="sr-only" tabindex="-1">{ts('sf.form.check')}</button>
    </form>
  {/if}
  {#snippet footer()}
    <button class="btn ghost" type="button" onclick={() => (formOpen = false)}>{ts('sf.form.cancel')}</button>
    <button class="btn primary" type="button" disabled={busy || !form?.name} onclick={review}>{ts('sf.form.check')}</button>
  {/snippet}
</Dialog>

<Dialog bind:open={planOpen} title={ts('sf.plan.title')}>
  {#if plan}
    <div class="form">
      {#if plan.blockers.length}
        <div>
          <h3 class="small">{ts('sf.plan.block')}</h3>
          <ul class="list">{#each plan.blockers as b}<li class="hinweis fehler"><span></span><span class="text">{say('b', b)}</span><span></span></li>{/each}</ul>
        </div>
      {/if}
      {#if plan.steps.length}
        <div>
          <h3 class="small">{ts('sf.plan.steps')}</h3>
          <ul class="list">{#each plan.steps as s}<li>{say('s', s)}</li>{/each}</ul>
        </div>
      {/if}
      {#if plan.mounts?.length}
        <div>
          <h3 class="small">{ts('sf.plan.mounts')}</h3>
          <ul class="list">
            {#each plan.mounts as m}
              <li><code>{m.name || '?'}</code> <span class="etikett {m.mode === 'rw' ? 'warn' : ''}">{m.mode === 'rw' ? ts('sf.rw') : ts('sf.ro')}</span>
                {#if m.access}<span class="leise small">{ts('sf.test.access.' + m.access)}</span>{/if}</li>
            {/each}
          </ul>
        </div>
      {/if}
      {#if plan.warnings.length}
        <div>
          <h3 class="small">{ts('sf.plan.warn')}</h3>
          <ul class="list">{#each plan.warnings as w}<li class="hinweis warn"><span></span><span class="text">{say('w', w)}</span><span></span></li>{/each}</ul>
        </div>
      {/if}
    </div>
  {/if}
  {#snippet footer()}
    <button class="btn ghost" type="button" onclick={() => (planOpen = false)}>{ts('sf.plan.back')}</button>
    <button class="btn primary" type="button" disabled={!plan?.ok || busy} onclick={run}>{ts('sf.plan.apply')}</button>
  {/snippet}
</Dialog>

<Dialog bind:open={testOpen} title={ts('sf.test.title', { n: test?.name })}>
  {#if test}
    <div class="form">
      <p class="small leise">{ts('sf.test.d')}</p>
      {#each test.warnings || [] as w}<p class="hinweis warn"><span></span><span class="text">{say('w', w)}</span><span></span></p>{/each}
      <div class="panel tabellenpanel">
        <table class="table">
          <thead><tr><th>{ts('sf.test.col.name')}</th><th>{ts('sf.test.col.source')}</th><th>{ts('sf.test.col.mode')}</th><th>{ts('sf.test.col.access')}</th></tr></thead>
          <tbody>
            {#each test.mounts || [] as m}
              <tr>
                <td data-titel={ts('sf.test.col.name')}><code>/{m.name}</code></td>
                <td data-titel={ts('sf.test.col.source')}>{#if m.problems?.length}<span class="warn-text">{say('b', m.problems[0])}</span>{:else}<code>{m.source}</code>{/if}</td>
                <td data-titel={ts('sf.test.col.mode')}>{m.mode === 'rw' ? ts('sf.rw') : ts('sf.ro')}</td>
                <td data-titel={ts('sf.test.col.access')}>{m.access ? ts('sf.test.access.' + m.access) : '–'}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
      <p class="small leise">{ts('sf.test.cmd')} <code>sftp -P {st.port} {test.name}@{hostLabel}</code></p>
    </div>
  {/if}
  {#snippet footer()}
    <button class="btn primary" type="button" onclick={() => (testOpen = false)}>{ts('sf.test.close')}</button>
  {/snippet}
</Dialog>

<style>
  .stack {
    display: grid;
    gap: var(--a-3);
    padding: var(--a-5);
  }
  .intro {
    margin: 0 0 var(--a-4);
    max-width: 70ch;
  }
  .zeile {
    display: flex;
    flex-wrap: wrap;
    gap: var(--a-3);
    align-items: center;
  }
  .zeile .rechts {
    margin-left: auto;
  }
  .konten {
    display: grid;
    gap: var(--a-3);
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .konto {
    display: grid;
    gap: var(--a-2);
    padding: var(--a-4) var(--a-5);
  }
  .kopf {
    display: flex;
    flex-wrap: wrap;
    gap: var(--a-3);
    align-items: center;
  }
  .kname {
    font-size: 1.05rem;
  }
  .ordner {
    display: flex;
    flex-wrap: wrap;
    gap: var(--a-2) var(--a-4);
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .ordner li {
    display: inline-flex;
    gap: 6px;
    align-items: center;
  }
  .meta {
    display: flex;
    flex-wrap: wrap;
    gap: var(--a-1) var(--a-4);
    margin: 0;
  }
  .aktionen {
    display: flex;
    flex-wrap: wrap;
    gap: var(--a-2);
  }
  .warn-text {
    color: var(--warn-text);
  }
  .leiste {
    display: flex;
    flex-wrap: wrap;
    gap: var(--a-3);
    align-items: center;
    justify-content: space-between;
    margin-top: var(--a-4);
  }
  .form {
    display: grid;
    gap: var(--a-4);
  }
  .feld {
    display: grid;
    gap: var(--a-2);
  }
  .label,
  .feld > label:first-child {
    font-weight: 600;
  }
  .zwei {
    grid-template-columns: repeat(auto-fit, minmax(14rem, 1fr));
    align-items: start;
  }
  .check {
    display: flex;
    gap: var(--a-3);
    align-items: center;
  }
  .keyzeile {
    flex-wrap: wrap;
  }
  .keyinfo {
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .grant {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(10rem, 1fr)) auto;
    gap: var(--a-3);
    align-items: end;
    margin: 0;
    padding: var(--a-3);
    border: 1px solid var(--linie);
    border-radius: var(--r-md);
  }
  .gfeld {
    display: grid;
    gap: 4px;
    min-width: 0;
  }
  .gfeld label {
    font-size: 0.8125rem;
    color: var(--text-2);
  }
  .mono {
    font-family: var(--mono);
    font-size: 0.8125rem;
  }
  .list {
    display: grid;
    gap: var(--a-2);
    list-style: none;
    margin: 0;
    padding: 0;
  }
  h3 {
    margin: 0 0 var(--a-2);
  }
  .code {
    margin: var(--a-3) 0 0;
    padding: var(--a-3);
    border-radius: var(--r-md);
    background: var(--flaeche-3);
    font-family: var(--mono);
  }
  @media (max-width: 640px) {
    .zeile .rechts {
      margin-left: 0;
      width: 100%;
    }
    .zeile .rechts .btn {
      width: 100%;
    }
    .grant {
      grid-template-columns: minmax(0, 1fr);
    }
    .gweg {
      justify-self: end;
    }
  }
</style>
