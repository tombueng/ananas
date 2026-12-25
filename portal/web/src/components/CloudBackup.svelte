<script>
  // Cloud backup: second Kopia target (S3, SFTP, rclone) with a three-step wizard. Admins only.
  // Credentials live only in this form and are wiped when the wizard closes.
  import Icon from './Icon.svelte';
  import Dialog from './Dialog.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { api } from '../lib/api.js';
  import { confirm, confirmState } from '../lib/confirm.svelte.js';
  import { toast } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { tcl } from '../lib/texte-cloudbackup.js';
  import { bytes, relTime } from '../lib/format.js';

  let { onchanged = () => {} } = $props();

  const daten = resource('/api/cloud-backup', { interval: 60_000 });
  const d = $derived(daten.data);
  const DAYS = ['sun', 'mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'daily'];
  const S3 = ['s3', 'b2', 'wasabi', 'minio'];

  let busy = $state(false);
  let open = $state(false);
  let step = $state(1);
  let form = $state(blank());
  let creds = $state({ access_key: '', secret_key: '', repo_password: '', host_key: '' });
  let test = $state(null);
  let sizes = $state({});
  let measuring = $state(false);
  let secret = $state(null); // generated repository password, shown once
  let finished = $state('');

  function blank() {
    return { provider: 's3', endpoint: '', bucket: '', prefix: '', region: '', user: '', path: '', remote: '', sources: [], day: 'sun', time: '03:00', throttle_mbit: 20 };
  }
  function wipe() {
    creds = { access_key: '', secret_key: '', repo_password: '', host_key: '' };
    test = null;
    sizes = {};
    step = 1;
  }
  function begin() {
    const s = d.settings || d.defaults || {};
    form = { ...blank(), ...s, sources: [...(s.sources || [])], throttle_mbit: s.throttle_mbit || 20 };
    if (!form.provider) form.provider = 's3';
    // an old prefix is shown without the trailing slash it was stored with
    form.prefix = (form.prefix || '').replace(/\/$/, '');
    wipe();
    finished = '';
    open = true;
  }
  function close() {
    open = false;
    wipe();
  }

  const isS3 = $derived(S3.includes(form.provider));
  const bucketOk = $derived(/^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$/.test(form.bucket) && !/\.\.|\.-|-\./.test(form.bucket));
  const hostOk = (v) => v === '' || /^(https:\/\/)?[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?(:[0-9]{1,5})?\/?$/.test(v);
  const httpEndpoint = $derived(/^http:\/\//i.test(form.endpoint));
  const prefixOk = $derived(form.prefix === '' || (/^[A-Za-z0-9][A-Za-z0-9._/-]{0,198}$/.test(form.prefix) && !form.prefix.includes('..') && !form.prefix.includes('//')));
  const targetOk = $derived.by(() => {
    if (httpEndpoint || !hostOk(form.endpoint)) return false;
    if (isS3) {
      const needRegion = (form.provider === 'b2' || form.provider === 'wasabi') && !form.endpoint;
      const needEndpoint = form.provider === 'minio' && !form.endpoint;
      return bucketOk && prefixOk && !needRegion && !needEndpoint && creds.access_key.length >= 4 && creds.secret_key.length >= 8;
    }
    if (form.provider === 'sftp') return !!form.endpoint && /^[a-z_][a-z0-9_-]{0,31}$/.test(form.user) && /^\/?[A-Za-z0-9._/-]{1,200}$/.test(form.path) && creds.host_key.trim().length > 10;
    return /^[A-Za-z0-9_][A-Za-z0-9_.-]{0,40}:[A-Za-z0-9._/-]{0,200}$/.test(form.remote);
  });

  function settings() {
    const s = { ...form, throttle_mbit: +form.throttle_mbit };
    if (isS3) Object.assign(s, { user: '', path: '', remote: '' });
    return s;
  }
  function credentials() {
    return { access_key: isS3 ? creds.access_key : '', secret_key: isS3 ? creds.secret_key : '', repo_password: creds.repo_password, host_key: form.provider === 'sftp' ? creds.host_key : '' };
  }

  async function runTest() {
    busy = true;
    test = null;
    try {
      test = await api('/api/cloud-backup/test', { method: 'POST', body: { settings: { ...settings(), sources: [] }, credentials: credentials() } });
    } catch (e) {
      test = { result: 'other', detail: e.message };
    } finally {
      busy = false;
    }
  }
  const connectable = $derived(test && ['new', 'existing'].includes(test.result));

  async function measure() {
    if (!form.sources.length) return;
    measuring = true;
    try {
      const r = await api('/api/cloud-backup/sizes', { method: 'POST', body: { paths: form.sources } });
      sizes = Object.fromEntries(r.map((x) => [x.path, x]));
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      measuring = false;
    }
  }
  const knownSize = (p) => sizes[p] || (d?.sizes || []).find((x) => x.path === p);
  const total = $derived(form.sources.reduce((a, p) => a + (knownSize(p)?.known ? knownSize(p).bytes : 0), 0));
  const anyUnknown = $derived(form.sources.some((p) => !knownSize(p)?.known));
  function toggle(p) {
    form.sources = form.sources.includes(p) ? form.sources.filter((x) => x !== p) : [...form.sources, p];
  }
  const planOk = $derived(form.sources.length > 0 && /^([01][0-9]|2[0-3]):[0-5][0-9]$/.test(form.time) && Number.isInteger(+form.throttle_mbit) && +form.throttle_mbit >= 1 && +form.throttle_mbit <= 10000);

  async function create() {
    busy = true;
    try {
      const r = await api('/api/cloud-backup/setup', { method: 'POST', body: { settings: settings(), credentials: credentials(), mode: '' } });
      finished = tcl('cl.done.' + r.state);
      const pw = r.repo_password || '';
      wipe();
      open = false;
      toast(finished);
      if (pw) secret = pw;
      await daten.reload();
      onchanged();
    } catch (e) {
      toast(e.message, 'error', 12000);
    } finally {
      busy = false;
    }
  }
  async function copy(text) {
    try {
      await navigator.clipboard.writeText(text);
      toast(tcl('cl.copied'));
    } catch {}
  }
  function closeSecret() {
    secret = null; // the password is gone from the page
  }

  async function runNow() {
    busy = true;
    try {
      await api('/api/cloud-backup/run', { method: 'POST', body: {} });
      toast(tcl('cl.runnow.started'));
      onchanged();
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      busy = false;
    }
  }
  async function disable() {
    const ok = await confirm({ title: tcl('cl.disable.q'), detail: tcl('cl.disable.d'), confirmLabel: tcl('cl.disable'), danger: true, option: tcl('cl.disable.forget') });
    if (!ok) return;
    const forget = confirmState.optionValue;
    busy = true;
    try {
      await api('/api/cloud-backup/disable', { method: 'POST', body: { forget } });
      toast(tcl('cl.disabled'));
      await daten.reload();
      onchanged();
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      busy = false;
    }
  }

  const targetText = (s) => (s.provider === 'sftp' ? `sftp://${s.user}@${s.endpoint}${s.path}` : s.provider === 'rclone' ? s.remote : `${s.endpoint}/${s.bucket}${s.prefix ? '/' + s.prefix : ''}`);
  const dayText = (x) => tcl('cl.day.' + x);
</script>

{#if daten.error?.status === 403 || daten.error?.status === 401}
  <!-- not an administrator: no block -->
{:else if d}
  <section class="abschnitt" aria-labelledby="cl-t" data-testid="cloud-backup">
    <div class="abschnitt-kopf">
      <h2 class="abschnittstitel" id="cl-t">{tcl('cl.title')}</h2>
      <span class="neben">{d.enabled ? '' : tcl('cl.off')}</span>
    </div>
    {#if !d.enabled}
      <div class="hinweis blau"><span class="led aus" aria-hidden="true"></span><div class="text"><div class="small">{tcl('cl.off.d')}</div></div><span></span></div>
    {:else}
      {#if !d.script_found}<div class="hinweis warn"><span class="led warn" aria-hidden="true"></span><div class="text">{tcl('cl.noscript', { p: '/usr/lib/ananas/ananas-cloud-backup' })}</div><span></span></div>{/if}
      {#if !d.kopia_found}<div class="hinweis warn"><span class="led warn" aria-hidden="true"></span><div class="text">{tcl('cl.nokopia')}</div><span></span></div>{/if}
      <div class="panel cl">
        <p class="small leise">{tcl('cl.intro')}</p>
        {#if d.configured && d.settings}
          <dl class="werte">
            <dt>{tcl('cl.target')}</dt><dd class="mono">{d.settings.label || d.settings.provider}: {targetText(d.settings)}</dd>
            <dt>{tcl('cl.sources')}</dt><dd class="mono">{(d.settings.sources || []).join(', ')}</dd>
            <dt>{tcl('cl.plan')}</dt><dd>{tcl('cl.plan.v', { d: dayText(d.settings.day), t: d.settings.time, m: d.settings.throttle_mbit })}{#if d.paused} <span class="etikett warn">{tcl('cl.paused')}</span>{/if}</dd>
            <dt>{tcl('cl.last')}</dt>
            <dd>
              {#if d.last_run}<span class="led {d.last_run.ok ? 'ok' : 'fehler'}" aria-hidden="true"></span> {tcl(d.last_run.ok ? 'cl.last.ok' : 'cl.last.failed', { t: relTime(d.last_run.end) })}{:else}{tcl('cl.last.none')}{/if}
              <span class="small leise"> {tcl('cl.progress')}</span>
            </dd>
          </dl>
          <p class="small leise">{d.credentials_stored ? tcl('cl.creds.stored') : ''} {d.password_stored ? tcl('cl.pw.stored') : ''}</p>
          <div class="knoepfe">
            <button class="btn small primary" type="button" disabled={busy} onclick={runNow}><Icon name="play" size={15} />{tcl('cl.runnow')}</button>
            <button class="btn small" type="button" disabled={busy} onclick={begin}>{tcl('cl.change')}</button>
            <button class="btn small ghost danger" type="button" disabled={busy} onclick={disable}>{tcl('cl.disable')}</button>
          </div>
        {:else}
          <p>{tcl('cl.none')}</p>
          <div class="knoepfe"><button class="btn primary" type="button" disabled={busy || !d.script_found || !d.kopia_found} onclick={begin}>{tcl('cl.start')}</button></div>
        {/if}
      </div>
    {/if}
  </section>
{/if}

<Dialog bind:open wide fest title={tcl('cl.title')} onclose={wipe}>
  <p class="small leise">{tcl('cl.step', { n: step })} · {tcl('cl.s' + step)}</p>
  {#if step === 1}
    <form class="form" onsubmit={(e) => e.preventDefault()} autocomplete="off" novalidate>
      <div class="field">
        <label for="cl-p">{tcl('cl.provider')}</label>
        <select id="cl-p" class="input" bind:value={form.provider} onchange={() => (test = null)}>
          {#each d?.providers || [] as p (p)}<option value={p}>{tcl('cl.p.' + p)}</option>{/each}
        </select>
      </div>
      {#if isS3}
        <div class="field">
          <label for="cl-e">{tcl('cl.endpoint')}</label>
          <input id="cl-e" class="input" bind:value={form.endpoint} placeholder={form.provider === 'b2' ? 's3.us-west-004.backblazeb2.com' : form.provider === 'wasabi' ? 's3.eu-central-1.wasabisys.com' : form.provider === 'minio' ? 'minio.example.org:9000' : 's3.amazonaws.com'} autocapitalize="none" spellcheck="false" aria-invalid={httpEndpoint || !hostOk(form.endpoint)} />
          <span class="fhint">{tcl('cl.endpoint.h')}</span>
        </div>
        <div class="field">
          <label for="cl-b">{tcl('cl.bucket')}</label>
          <input id="cl-b" class="input" bind:value={form.bucket} autocapitalize="none" spellcheck="false" aria-invalid={!!form.bucket && !bucketOk} />
          <span class="fhint">{tcl('cl.bucket.h')}</span>
        </div>
        <div class="zwei">
          <div class="field">
            <label for="cl-pf">{tcl('cl.prefix')}</label>
            <input id="cl-pf" class="input" bind:value={form.prefix} autocapitalize="none" spellcheck="false" aria-invalid={!prefixOk} />
            <span class="fhint">{tcl('cl.prefix.h')}</span>
          </div>
          <div class="field">
            <label for="cl-r">{tcl('cl.region')}</label>
            <input id="cl-r" class="input" bind:value={form.region} autocapitalize="none" spellcheck="false" />
            <span class="fhint">{tcl('cl.region.h')}</span>
          </div>
        </div>
        <div class="zwei">
          <div class="field">
            <label for="cl-ak">{tcl('cl.access')}</label>
            <input id="cl-ak" class="input mono" bind:value={creds.access_key} autocomplete="off" autocapitalize="none" spellcheck="false" />
          </div>
          <div class="field">
            <label for="cl-sk">{tcl('cl.secret')}</label>
            <input id="cl-sk" class="input mono" type="password" bind:value={creds.secret_key} autocomplete="new-password" spellcheck="false" />
          </div>
        </div>
        <p class="small leise">{tcl('cl.creds.h')}</p>
      {:else if form.provider === 'sftp'}
        <div class="field"><label for="cl-e">{tcl('cl.endpoint')}</label><input id="cl-e" class="input" bind:value={form.endpoint} placeholder="backup.example.org:22" autocapitalize="none" spellcheck="false" /></div>
        <div class="zwei">
          <div class="field"><label for="cl-u">{tcl('cl.sftp.user')}</label><input id="cl-u" class="input" bind:value={form.user} autocapitalize="none" spellcheck="false" /></div>
          <div class="field"><label for="cl-pa">{tcl('cl.sftp.path')}</label><input id="cl-pa" class="input" bind:value={form.path} placeholder="/kopia" autocapitalize="none" spellcheck="false" /></div>
        </div>
        <div class="field">
          <label for="cl-hk">{tcl('cl.sftp.hostkey')}</label>
          <textarea id="cl-hk" class="input mono" rows="3" bind:value={creds.host_key} spellcheck="false"></textarea>
          <span class="fhint">{tcl('cl.sftp.hostkey.h')}</span>
        </div>
      {:else}
        <div class="field">
          <label for="cl-rc">{tcl('cl.rclone.remote')}</label>
          <input id="cl-rc" class="input" bind:value={form.remote} placeholder="gdrive:ananas" autocapitalize="none" spellcheck="false" />
          <span class="fhint">{tcl('cl.rclone.h')}</span>
        </div>
      {/if}
      {#if test && ['password_needed', 'wrong_password', 'existing'].includes(test.result)}
        <div class="field">
          <label for="cl-rp">{tcl('cl.repopw')}</label>
          <input id="cl-rp" class="input mono" type="password" bind:value={creds.repo_password} autocomplete="new-password" spellcheck="false" />
          <span class="fhint">{tcl('cl.repopw.h')}</span>
        </div>
      {/if}
      {#if httpEndpoint}<p class="hinweis warn" role="alert"><Icon name="info" size={16} /><span>{tcl('cl.endpoint.h')}</span></p>{/if}
      <div class="knoepfe">
        <button class="btn" type="button" disabled={busy || !targetOk} onclick={runTest}>{busy ? tcl('cl.testing') : tcl('cl.test')}</button>
        <button class="btn primary" type="button" disabled={busy || !connectable} onclick={() => (step = 2)}>{tcl('cl.next')}</button>
        <button class="btn ghost" type="button" onclick={close}>{t('common.cancel')}</button>
      </div>
      {#if test}
        <p class="hinweis {connectable ? 'ok' : 'warn'}" role="status" data-testid="cloud-test-result"><span class="led {connectable ? 'ok' : 'warn'}" aria-hidden="true"></span><span>{tcl('cl.res.' + test.result)}{#if test.detail && !connectable} <span class="small leise mono">{test.detail}</span>{/if}</span></p>
        {#if test.public_key}
          <p class="small">{tcl('cl.sftp.key')}</p>
          <pre class="skript"><code>{test.public_key}</code></pre>
          <button class="btn small" type="button" onclick={() => copy(test.public_key)}><Icon name="copy" size={14} />{tcl('cl.pw.copy')}</button>
        {/if}
      {/if}
    </form>
  {:else if step === 2}
    <form class="form" onsubmit={(e) => e.preventDefault()}>
      <p class="small">{tcl('cl.sources.h')}</p>
      {#if !d?.candidates?.length}<p class="leise">{tcl('cl.sources.none')}</p>{/if}
      <ul class="quellen">
        {#each d?.candidates || [] as p (p)}
          <li>
            <label><input type="checkbox" checked={form.sources.includes(p)} onchange={() => toggle(p)} /> <span class="mono">{p}</span></label>
            <span class="num leise">{knownSize(p) ? (knownSize(p).known ? bytes(knownSize(p).bytes) : tcl('cl.sizes.unknown')) : ''}</span>
          </li>
        {/each}
      </ul>
      <div class="knoepfe">
        <button class="btn small" type="button" disabled={measuring || !form.sources.length} onclick={measure}>{measuring ? tcl('cl.sizes.busy') : tcl('cl.sizes')}</button>
        {#if form.sources.length}<span class="small">{tcl('cl.sizes.total', { s: bytes(total) + (anyUnknown ? ' +' : '') })}</span>{/if}
      </div>
      <p class="small leise">{tcl('cl.sizes.note')}</p>
      <div class="zwei drei">
        <div class="field">
          <label for="cl-d">{tcl('cl.day')}</label>
          <select id="cl-d" class="input" bind:value={form.day}>{#each DAYS as x (x)}<option value={x}>{dayText(x)}</option>{/each}</select>
        </div>
        <div class="field"><label for="cl-t2">{tcl('cl.time')}</label><input id="cl-t2" class="input kurz" bind:value={form.time} maxlength="5" placeholder="03:00" /></div>
        <div class="field"><label for="cl-th">{tcl('cl.throttle')}</label><input id="cl-th" class="input kurz" type="number" min="1" max="10000" bind:value={form.throttle_mbit} /></div>
      </div>
      <span class="fhint">{tcl('cl.throttle.h')}</span>
      <div class="knoepfe">
        <button class="btn" type="button" onclick={() => (step = 1)}>{tcl('cl.back')}</button>
        <button class="btn primary" type="button" disabled={!planOk} onclick={() => (step = 3)}>{tcl('cl.next')}</button>
      </div>
    </form>
  {:else}
    <h3>{tcl('cl.review')}</h3>
    <dl class="werte">
      <dt>{tcl('cl.target')}</dt><dd class="mono">{targetText(form)}</dd>
      <dt>{tcl('cl.sources')}</dt><dd class="mono">{form.sources.join(', ')}{#if total} <span class="leise">({bytes(total)}{anyUnknown ? ' +' : ''})</span>{/if}</dd>
      <dt>{tcl('cl.plan')}</dt><dd>{tcl('cl.plan.v', { d: dayText(form.day), t: form.time, m: form.throttle_mbit })}</dd>
    </dl>
    <p class="small">{tcl('cl.review.enc')}</p>
    <p class="small">{tcl('cl.review.sizes')}</p>
    <p class="hinweis warn" role="note"><Icon name="info" size={16} /><span>{tcl('cl.review.pw')}</span></p>
    <div class="knoepfe">
      <button class="btn" type="button" disabled={busy} onclick={() => (step = 2)}>{tcl('cl.back')}</button>
      <button class="btn primary" type="button" disabled={busy} onclick={create}>{busy ? tcl('cl.working') : test?.result === 'new' ? tcl('cl.create') : tcl('cl.connect')}</button>
    </div>
  {/if}
</Dialog>

<Dialog open={!!secret} side fest title={tcl('cl.pw.title')}>
  {#if secret}
    <p class="hinweis warn" role="alert"><Icon name="info" size={16} /><span>{tcl('cl.pw.once')}</span></p>
    <p class="geheimnis mono" data-testid="cloud-repo-password">{secret}</p>
    <p class="small leise">{tcl('cl.restore')}</p>
    <div class="knoepfe">
      <button class="btn" type="button" onclick={() => copy(secret)}><Icon name="copy" size={15} />{tcl('cl.pw.copy')}</button>
      <button class="btn primary" type="button" onclick={closeSecret}>{tcl('cl.pw.done')}</button>
    </div>
  {/if}
</Dialog>

<style>
  .cl {
    display: grid;
    gap: var(--a-3);
  }
  .knoepfe {
    display: flex;
    gap: var(--a-2);
    flex-wrap: wrap;
    margin-block: var(--a-3);
  }
  .zwei {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: var(--a-4);
  }
  .zwei.drei {
    grid-template-columns: 1fr 1fr 1fr;
  }
  .quellen {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--a-2);
    max-height: 18rem;
    overflow: auto;
  }
  .quellen li {
    display: flex;
    justify-content: space-between;
    gap: var(--a-3);
  }
  .geheimnis {
    font-size: 1.25rem;
    letter-spacing: 0.04em;
    padding: var(--a-3);
    border-radius: var(--r-app);
    box-shadow: inset 0 0 0 1px var(--linie);
    user-select: all;
    overflow-wrap: anywhere;
  }
  .skript {
    padding: var(--a-3);
    border-radius: var(--r-app);
    box-shadow: inset 0 0 0 1px var(--linie);
    font-size: var(--t-sm);
    overflow: auto;
  }
  @media (max-width: 640px) {
    .zwei,
    .zwei.drei {
      grid-template-columns: 1fr;
    }
  }
</style>
