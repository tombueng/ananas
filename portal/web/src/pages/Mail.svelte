<script>
  // E-mail: readiness check for a mail server on this line (read only), recommended next step and,
  // once Stalwart is installed from the catalogue, the DNS records to copy and a guide for sending
  // through a relay. Nothing here writes to the router, to DNS or to the mail server.
  import PageHeader from '../components/PageHeader.svelte';
  import Icon from '../components/Icon.svelte';
  import Loading from '../components/Loading.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import { api } from '../lib/api.js';
  import { resource } from '../lib/resource.svelte.js';
  import { toast, errorText } from '../lib/state.svelte.js';
  import { navigate } from '../lib/router.svelte.js';
  import { tml, hasText } from '../lib/texte-mail.js';

  const APP = 'stalwart';
  const catalog = resource('/api/catalog', { interval: 30_000 });
  const app = $derived((catalog.data?.apps || []).find((a) => a.id === APP));

  let domain = $state('');
  let selector = $state('');
  let busy = $state(false);
  let error = $state(null);
  let rep = $state(null);

  async function run(e) {
    e?.preventDefault();
    if (!domain.trim() || busy) return;
    busy = true;
    error = null;
    try {
      const q = new URLSearchParams({ domain: domain.trim() });
      if (selector.trim()) q.set('selector', selector.trim());
      rep = await api('/api/mail/check?' + q);
    } catch (err) {
      error = err;
    }
    busy = false;
  }

  const LEVEL_ICON = { ok: 'ok', info: 'info', warn: 'warn', error: 'danger' };
  const GROUPS = ['dns', 'reverse', 'port25', 'blocklist', 'summary'];
  const groups = $derived(
    GROUPS.map((g) => ({ id: g, items: (rep?.findings || []).filter((f) => f.group === g) })).filter((g) => g.items.length),
  );

  const REASONS = { timeout: 'ml.r.timeout', refused: 'ml.r.refused', unreachable: 'ml.r.unreachable', dns: 'ml.r.dns' };
  function say(f) {
    const a = {};
    for (const [k, v] of Object.entries(f.args || {})) a[k] = Array.isArray(v) ? v.join(', ') : v;
    if (f.code.startsWith('out25_') && a.reason) a.reason = tml(REASONS[a.reason] || a.reason);
    if (f.code === 'dnsbl_unknown') a.reason = a.reason === 'no_wan' ? tml('ml.r.no_wan') : a.reason === 'refused' ? tml('ml.r.refused_list') : a.reason || '';
    if (f.code === 'dnsbl_unknown' && !a.list) a.list = '–';
    if (a.error === '') a.error = '?';
    let s = tml('ml.f.' + f.code, a);
    if (/^ptr6?_other$/.test(f.code) && f.args?.generic) s += ' ' + tml('ml.f.generic');
    return s;
  }

  const v = $derived(rep?.verdict);
  const steps = $derived((v?.receive_missing || []).map((m) => tml('ml.v.miss.' + m)).join('; '));
  const why = $derived((v?.send_direct_why || []).map((w) => (hasText('ml.why.' + w) ? tml('ml.why.' + w) : w)).join(', '));
  const nextKey = $derived(!v ? '' : v.send_direct === 'possible' ? 'direct' : v.send_direct === 'unknown' ? 'unclear' : 'relay');

  const installed = $derived(!!app?.installed);
  const lan = $derived(location.hostname);

  async function copy(text) {
    try {
      await navigator.clipboard.writeText(text);
      toast(tml('ml.rec.copied'));
    } catch {
      toast(text, 'ok', 12000);
    }
  }
</script>

<div class="page mail">
  <PageHeader title={tml('ml.title')} intro={tml('ml.intro')} />
  <p class="hinweis blau"><Icon name="info" size={16} /><span class="text">{tml('ml.sep')}</span><span></span></p>

  <section class="abschnitt" aria-labelledby="ml-form">
    <form class="panel stack" onsubmit={run}>
      <div class="field">
        <label for="ml-domain" id="ml-form"><strong>{tml('ml.form.domain')}</strong></label>
        <input id="ml-domain" class="input" type="text" inputmode="url" autocomplete="off" autocapitalize="off" spellcheck="false"
          placeholder={tml('ml.form.domain.ph')} bind:value={domain} aria-describedby="ml-domain-d" />
        <span id="ml-domain-d" class="small leise">{tml('ml.form.domain.d')}</span>
      </div>
      <details>
        <summary class="small">{tml('ml.form.selector')}</summary>
        <div class="field">
          <input id="ml-sel" class="input" type="text" autocomplete="off" autocapitalize="off" spellcheck="false" bind:value={selector} aria-label={tml('ml.form.selector')} />
          <span class="small leise">{tml('ml.form.selector.d')}</span>
        </div>
      </details>
      <div class="row">
        <button class="btn primary" type="submit" disabled={busy || !domain.trim()}>{tml('ml.form.run')}</button>
        {#if busy}<span class="small leise" role="status">{tml('ml.form.running')}</span>{/if}
      </div>
    </form>
  </section>

  {#if busy && !rep}
    <Loading rows={4} />
  {:else if error}
    <ErrorState title={errorText(error, tml('ml.error'))} onretry={run} />
  {:else if !rep}
    <p class="leise">{tml('ml.empty')}</p>
  {/if}

  {#if rep && !error}
    <section class="abschnitt" aria-labelledby="ml-verdict" aria-busy={busy}>
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="ml-verdict">{tml('ml.verdict')} · <code>{rep.domain}</code></h2></div>
      <div class="cards">
        <div class="panel card">
          <h3>{tml('ml.v.receive')}</h3>
          <p class="state {v.receive === 'possible' ? 'ok' : v.receive === 'unknown' ? 'info' : 'warn'}">
            <Icon name={v.receive === 'possible' ? 'ok' : v.receive === 'unknown' ? 'info' : 'warn'} size={18} />
            <span>{tml('ml.v.receive.' + v.receive, { steps })}</span>
          </p>
        </div>
        <div class="panel card">
          <h3>{tml('ml.v.send')}</h3>
          <p class="state {v.send_direct === 'possible' ? 'ok' : v.send_direct === 'unknown' ? 'info' : 'warn'}">
            <Icon name={v.send_direct === 'possible' ? 'ok' : v.send_direct === 'unknown' ? 'info' : 'danger'} size={18} />
            <span>{tml('ml.v.send.' + v.send_direct)}</span>
          </p>
          {#if why}<p class="small leise">{tml('ml.v.why', { why })}</p>{/if}
        </div>
        <div class="panel card">
          <h3>{tml('ml.v.relay')}</h3>
          <p class="state {v.relay === 'recommended' ? 'ok' : 'info'}">
            <Icon name={v.relay === 'recommended' ? 'ok' : 'info'} size={18} />
            <span>{tml('ml.v.relay.' + v.relay)}</span>
          </p>
        </div>
      </div>
    </section>

    {#each groups as g (g.id)}
      <section class="abschnitt" aria-labelledby={'ml-g-' + g.id}>
        <div class="abschnitt-kopf"><h2 class="abschnittstitel" id={'ml-g-' + g.id}>{tml('ml.g.' + g.id)}</h2></div>
        <ul class="panel findings">
          {#each g.items as f, i (g.id + f.code + i)}
            <li class="f {f.level}">
              <Icon name={LEVEL_ICON[f.level] || 'info'} size={18} />
              <span class="lv">{tml('ml.lv.' + f.level)}</span>
              <span class="tx">{say(f)}</span>
            </li>
          {/each}
        </ul>
      </section>
    {/each}

    <section class="abschnitt" aria-labelledby="ml-next">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="ml-next">{tml('ml.next')}</h2></div>
      <div class="panel stack">
        <p class="strong">{tml('ml.next.' + nextKey)}</p>
        <p class="small leise">{tml('ml.next.' + nextKey + '.d')}</p>
        {#if !installed}
          <p class="small">{tml('ml.next.install')}</p>
          <p class="small leise">{tml('ml.next.install.d')}</p>
          {#if app && app.runs_here === false}
            <p class="hinweis warn"><Icon name="warn" size={16} /><span class="text">{tml('ml.noarch')}</span><span></span></p>
          {:else}
            <div class="row">
              <button class="btn primary" type="button" onclick={() => navigate('/catalog?q=' + APP)}><Icon name="package" size={15} />{tml('ml.install')}</button>
            </div>
          {/if}
        {:else}
          <p class="state ok"><Icon name="ok" size={18} /><span>{tml('ml.app.installed')} {app.running > 0 ? tml('ml.app.running') : tml('ml.app.stopped')}</span></p>
          <div class="row">
            <button class="btn" type="button" onclick={() => navigate('/catalog?q=' + APP)}>{tml('ml.app.manage')}</button>
          </div>
        {/if}
      </div>
    </section>
  {/if}

  {#if installed}
    <section class="abschnitt" aria-labelledby="ml-rec">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="ml-rec">{tml('ml.rec')}</h2></div>
      <div class="panel stack">
        {#if !rep}
          <p class="leise">{tml('ml.rec.none')}</p>
        {:else}
          <p class="small leise">{tml('ml.rec.d', { domain: rep.domain })}</p>
          <ul class="recs">
            {#each rep.records as r (r.purpose)}
              <li class="rec">
                <div class="rh">
                  <span class="state {r.present ? 'ok' : 'warn'}"><Icon name={r.present ? 'ok' : 'warn'} size={16} /><strong>{r.type}</strong> · {r.present ? tml('ml.rec.present') : tml('ml.rec.missing')}</span>
                </div>
                <dl class="kv">
                  <dt>{tml('ml.rec.name')}</dt>
                  <dd><code>{r.name}</code></dd>
                  <dt>{tml('ml.rec.value')}</dt>
                  <dd>{#if r.value}<code>{r.value}</code>{:else}<span class="leise">–</span>{/if}</dd>
                </dl>
                <p class="small leise">{tml('ml.rec.' + r.purpose)}</p>
                {#if r.alt}<p class="small leise">{tml('ml.rec.spf.alt', { alt: r.alt })}</p>{/if}
                {#if r.needs}<p class="small"><Icon name="info" size={14} /> {tml('ml.rec.needs.' + r.needs)}</p>{/if}
                {#if r.value}
                  <button class="btn small" type="button" onclick={() => copy(r.value)}><Icon name="copy" size={14} />{tml('ml.rec.copy')}</button>
                {/if}
              </li>
            {/each}
          </ul>
        {/if}
      </div>
    </section>

    <section class="abschnitt" aria-labelledby="ml-relay">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="ml-relay">{tml('ml.relay')}</h2></div>
      <div class="panel stack">
        <p class="small leise">{tml('ml.relay.d')}</p>
        <ol class="steps">
          {#each [1, 2, 3, 4, 5, 6, 7, 8] as n (n)}
            <li>{tml('ml.relay.s' + n, { host: rep?.host || 'mail.' + (rep?.domain || domain.trim() || 'example.org'), domain: rep?.domain || domain.trim() || 'example.org', lan })}</li>
          {/each}
        </ol>
        <p class="small"><a href="https://stalw.art/docs" target="_blank" rel="noopener noreferrer">{tml('ml.relay.docs')} <Icon name="external" size={13} /></a></p>
      </div>
    </section>
  {/if}
</div>

<style>
  .stack {
    display: grid;
    gap: var(--a-3);
    padding: var(--a-5);
  }
  .field {
    display: grid;
    gap: var(--a-2);
  }
  .row {
    display: flex;
    gap: var(--a-3);
    align-items: center;
    flex-wrap: wrap;
  }
  .cards {
    display: grid;
    gap: var(--a-4);
    grid-template-columns: repeat(auto-fit, minmax(min(100%, 16rem), 1fr));
  }
  .card {
    display: grid;
    gap: var(--a-2);
    padding: var(--a-5);
    align-content: start;
  }
  .card h3 {
    font-size: var(--t-md, 1rem);
    font-weight: 620;
  }
  .state {
    display: flex;
    gap: var(--a-2);
    align-items: flex-start;
  }
  .state :global(svg) {
    flex: none;
    margin-top: 0.15em;
  }
  .state.ok {
    color: var(--ok-text);
  }
  .state.warn {
    color: var(--warn-text);
  }
  .findings {
    list-style: none;
    margin: 0;
    padding: var(--a-3) var(--a-5);
    display: grid;
    gap: var(--a-3);
  }
  .f {
    display: grid;
    grid-template-columns: auto auto minmax(0, 1fr);
    gap: var(--a-3);
    align-items: start;
  }
  .f .lv {
    font-size: 0.75rem;
    font-weight: 620;
    text-transform: uppercase;
    letter-spacing: 0.04em;
    min-width: 5.5rem;
  }
  .f .tx {
    overflow-wrap: anywhere;
  }
  .f.ok {
    color: var(--ok-text);
  }
  .f.warn {
    color: var(--warn-text);
  }
  .f.error {
    color: var(--fehler-text);
  }
  .f.ok .tx,
  .f.warn .tx,
  .f.error .tx {
    color: var(--text);
  }
  @media (max-width: 36rem) {
    .f {
      grid-template-columns: auto minmax(0, 1fr);
    }
    .f .lv {
      min-width: 0;
    }
    .f .tx {
      grid-column: 1 / -1;
    }
  }
  .recs {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--a-4);
  }
  .rec {
    display: grid;
    gap: var(--a-2);
    padding: var(--a-4);
    border: 1px solid var(--linie);
    border-radius: var(--r-gruppe);
    justify-items: start;
  }
  .kv {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    gap: var(--a-1) var(--a-4);
    margin: 0;
    width: 100%;
  }
  .kv dt {
    color: var(--text-2);
    font-size: 0.8rem;
  }
  .kv dd {
    margin: 0;
    overflow-wrap: anywhere;
  }
  .steps {
    margin: 0;
    padding-left: 1.4rem;
    display: grid;
    gap: var(--a-3);
  }
  code {
    overflow-wrap: anywhere;
  }
</style>
