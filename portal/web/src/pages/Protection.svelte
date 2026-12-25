<script>
  // Protection overview: what is protected how? One row per share, app, VM,
  // the configuration and every PC, with the state of each target. Read only;
  // the links lead to the pages where things are set up.
  import PageHeader from '../components/PageHeader.svelte';
  import Icon from '../components/Icon.svelte';
  import Loading from '../components/Loading.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { errorText } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { tp } from '../lib/texte-protection.js';
  import { bytes, relTime, dateTime, duration } from '../lib/format.js';

  const daten = resource('/api/protection', { interval: 60_000 });
  const d = $derived(daten.data);

  let nurProbleme = $state(false);
  let offen = $state({});
  const items = $derived((d?.items || []).filter((i) => !nurProbleme || i.state !== 'ok'));

  const led = (s) => (s === 'ok' ? 'ok' : s === 'warn' ? 'warn' : s === 'error' || s === 'unprotected' ? 'fehler' : 'aus');
  const hintLed = (l) => (l === 'error' ? 'fehler' : l === 'warn' ? 'warn' : 'info');

  // arguments of a hint to display values
  function hintText(h) {
    const a = h.args || {};
    const p = { ...a };
    if (a.age_s !== undefined) p.age = duration(a.age_s);
    if (a.time !== undefined) p.time = dateTime(a.time);
    if (a.since !== undefined) p.since = a.since ? dateTime(a.since) : '–';
    if (a.reason !== undefined) p.reason = a.detail || tp('pr.reason.' + a.reason);
    if (a.error === undefined || a.error === '') p.error = '';
    return tp('pr.hint.' + h.code, p).trim();
  }

  // most important hint of an item (hints arrive worst first)
  // (the general "no copy" note only when nothing more specific is known)
  const topHint = (i) => {
    const hs = i.hints || [];
    return hs.find((h) => h.level !== 'info' && h.code !== 'not_protected') || hs.find((h) => h.code === 'not_protected') || hs[0];
  };
  const kindName = (i) => (i.kind === 'config' ? tp('pr.name.config') : i.name);

  function targetTitle(i, x) {
    const parts = [tp('pr.t.' + x.id), tp('pr.state.' + x.state)];
    if (x.method) parts.push(tp('pr.method.' + x.method));
    if (x.partial) parts.push(tp('pr.partial'));
    if (x.job) parts.push(tp('pr.job', { j: x.job }));
    if (x.last_success) parts.push(dateTime(x.last_success));
    return parts.join(' · ');
  }

  function retentionParts(r) {
    const out = [];
    for (const k of ['latest', 'hourly', 'daily', 'weekly', 'monthly', 'annual']) if (r[k]) out.push(tp('pr.r.' + k, { n: r[k] }));
    if (r.count) out.push(tp('pr.r.count', { n: r.count }));
    return out.join(', ');
  }

  const restoreText = (r) => tp('pr.t.restore', { r: tp('pr.t.restore.' + r.result, { t: relTime(r.time) }) });
  const toggle = (id) => (offen = { ...offen, [id]: !offen[id] });
</script>

<div class="page schutz">
  <PageHeader title={tp('pr.title')} intro={tp('pr.intro')}>
    <button class="btn small" type="button" onclick={() => daten.reload()}><Icon name="refresh" size={15} />{t('common.refresh')}</button>
  </PageHeader>

  {#if daten.loading}
    <Loading rows={5} />
  {:else if daten.error}
    <ErrorState title={errorText(daten.error, tp('pr.error'))} onretry={() => daten.reload()} />
  {:else}
    <div class="hinweis {d.state === 'ok' ? '' : d.state === 'warn' ? 'warn' : 'fehler'}" role="status">
      <span class="led {led(d.state)}" aria-hidden="true"></span>
      <div class="text"><strong>{tp('pr.all.' + d.state)}</strong></div>
      <span></span>
    </div>
    {#each d.notes || [] as n}
      <div class="hinweis warn"><span class="led warn" aria-hidden="true"></span><div class="text">{hintText(n)}</div><span></span></div>
    {/each}

    <div class="zaehler" aria-label={tp('pr.items')}>
      {#each ['ok', 'warn', 'error', 'unprotected'] as s}
        <div class="zahl {s}">
          <span class="led {led(s)}" aria-hidden="true"></span>
          <strong>{d.summary[s]}</strong>
          <span class="leise">{tp('pr.sum.' + s)}</span>
        </div>
      {/each}
    </div>

    <section class="abschnitt" aria-labelledby="pr-t">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="pr-t">{tp('pr.targets')}</h2></div>
      <div class="ziele">
        {#each d.targets as x (x.id)}
          <div class="panel ziel">
            <div class="kopf">
              <span class="led {led(x.state)}" aria-hidden="true"></span>
              <h3>{tp('pr.t.' + x.id)}</h3>
            </div>
            <p class="small leise">{tp('pr.t.' + x.id + '.d')}</p>
            {#if x.configured}
              <p class="small">
                {tp('pr.state.' + x.state)}
                {#if x.last_success}· {tp('pr.t.last', { t: relTime(x.last_success) })}{/if}
                · {tp('pr.t.items', { n: x.items })}
              </p>
              {#if x.restore_test}<p class="small leise">{restoreText(x.restore_test)}</p>{/if}
              {#each x.hints || [] as h}<p class="small hinweis-zeile"><span class="led {hintLed(h.level)}" aria-hidden="true"></span>{hintText(h)}</p>{/each}
              <a class="btn small ghost" href={x.link}>{tp('pr.t.open')}</a>
            {:else}
              <p class="small"><span class="badge">{tp('pr.t.notset')}</span></p>
              <a class="btn small" href={x.link}>{tp('pr.t.setup')}</a>
            {/if}
          </div>
        {/each}
      </div>
    </section>

    <section class="abschnitt" aria-labelledby="pr-i">
      <div class="abschnitt-kopf">
        <h2 class="abschnittstitel" id="pr-i">{tp('pr.items')}</h2>
        <label class="filter small"><input type="checkbox" bind:checked={nurProbleme} /> {tp('pr.sum.warn')} / {tp('pr.sum.error')} / {tp('pr.sum.unprotected')}</label>
      </div>
      <p class="small leise">{tp('pr.items.d')}</p>
      {#if !items.length}
        <p class="leise">{tp('pr.empty')}</p>
      {:else}
        <div class="panel tabellenpanel">
          <table class="table">
            <thead>
              <tr>
                <th>{tp('pr.col.name')}</th>
                {#each d.targets as x (x.id)}<th class="m">{tp('pr.t.' + x.id)}</th>{/each}
                <th>{tp('pr.col.last')}</th>
                <th>{tp('pr.col.state')}</th>
              </tr>
            </thead>
            <tbody>
              {#each items as i (i.id)}
                {@const th = topHint(i)}
                <tr class="reihe {i.state}" onclick={() => toggle(i.id)} onkeydown={(e) => (e.key === 'Enter' || e.key === ' ') && (e.preventDefault(), toggle(i.id))} tabindex="0" aria-expanded={!!offen[i.id]}>
                  <td>
                    <strong>{kindName(i)}</strong> <span class="badge">{tp('pr.kind.' + i.kind)}</span>
                    {#if th}<div class="small leise">{hintText(th)}</div>{/if}
                  </td>
                  {#each i.targets as x (x.id)}
                    <td class="m" title={targetTitle(i, x)}>
                      {#if x.state === 'none'}<span class="leise" aria-label={tp('pr.state.none')}>–</span>{:else}<span class="led {led(x.state)}" aria-hidden="true"></span><span class="sr-only">{tp('pr.state.' + x.state)}</span>{#if x.partial}<span class="small leise">~</span>{/if}{/if}
                    </td>
                  {/each}
                  <td title={i.last_success ? dateTime(i.last_success) : ''}>{i.last_success ? relTime(i.last_success) : tp('pr.never')}</td>
                  <td class="zst"><span class="led {led(i.state)}" aria-hidden="true"></span> {tp('pr.state.' + i.state)}</td>
                </tr>
                {#if offen[i.id]}
                  <tr class="detail">
                    <td colspan={d.targets.length + 3}>
                      <div class="einzel">
                        {#if i.path}<div class="small leise mono">{tp('pr.path', { p: i.path })}</div>{/if}
                        {#each i.targets.filter((x) => x.state !== 'none') as x (x.id)}
                          <div class="small"><span class="led {led(x.state)}" aria-hidden="true"></span> <strong>{tp('pr.t.' + x.id)}</strong>: {x.method ? tp('pr.method.' + x.method) : ''}{x.partial ? ' (' + tp('pr.partial') + ')' : ''}{x.job ? ' · ' + tp('pr.job', { j: x.job }) : ''}{x.last_success ? ' · ' + dateTime(x.last_success) : ''}{#if x.restore_test} · {restoreText(x.restore_test)}{/if}</div>
                        {/each}
                        {#if i.dump}
                          <div class="small"><span class="led {led(i.dump.state)}" aria-hidden="true"></span> <strong>{tp('pr.dump')}</strong>: {i.dump.last_success ? dateTime(i.dump.last_success) + (i.dump.size_b ? ' · ' + bytes(i.dump.size_b) : '') : tp('pr.dump.none')}</div>
                        {/if}
                        {#each i.hints || [] as h}
                          <div class="small hinweis-zeile"><span class="led {hintLed(h.level)}" aria-hidden="true"></span>{hintText(h)}</div>
                        {/each}
                        <div><a class="btn small" href={i.link} onclick={(e) => e.stopPropagation()}>{tp('pr.fix', { p: tp('pr.page.' + i.kind) })}</a></div>
                      </div>
                    </td>
                  </tr>
                {/if}
              {/each}
            </tbody>
          </table>
        </div>
      {/if}
    </section>

    <section class="abschnitt" aria-labelledby="pr-r">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="pr-r">{tp('pr.retention')}</h2></div>
      <p class="small leise">{tp('pr.retention.d')}</p>
      {#if d.retention.length}
        <div class="panel tabellenpanel">
          <table class="table">
            <tbody>
              {#each d.retention as r (r.scope + (r.scopes || []).join())}
                <tr>
                  <td><strong>{tp('pr.r.' + r.scope, { v: (r.scopes || []).join(', ') })}</strong>
                    <div class="small leise">{r.source === 'setup' ? tp('pr.r.setup.src') : tp('pr.r.config.src')}</div></td>
                  <td>{retentionParts(r)}{#if r.rule}<div class="small leise mono">{r.rule}</div>{/if}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}
    </section>
  {/if}
</div>

<style>
  .zaehler {
    display: flex;
    flex-wrap: wrap;
    gap: var(--a-4);
  }
  .zahl {
    display: flex;
    align-items: center;
    gap: var(--a-2);
    padding: var(--a-3) var(--a-5);
    border: 1px solid var(--linie);
    border-radius: var(--r-gruppe);
    background: var(--flaeche);
  }
  .zahl strong {
    font-size: 1.25rem;
    font-variant-numeric: tabular-nums;
  }
  .ziele {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(230px, 1fr));
    gap: var(--a-4);
  }
  .ziel {
    display: grid;
    gap: var(--a-2);
    align-content: start;
  }
  .ziel :global(.btn) {
    justify-self: start;
  }
  .ziel .kopf {
    display: flex;
    align-items: center;
    gap: var(--a-2);
  }
  .ziel h3 {
    font-size: 1rem;
    font-weight: 620;
  }
  .zst {
    white-space: nowrap;
  }
  .m {
    text-align: center;
    white-space: nowrap;
  }
  .reihe {
    cursor: pointer;
  }
  .reihe:hover,
  .reihe:focus-visible {
    background: var(--flaeche-2, var(--flaeche));
  }
  .detail td {
    background: var(--flaeche);
  }
  .einzel {
    display: grid;
    gap: var(--a-2);
    padding: var(--a-2) 0;
  }
  .einzel .led {
    margin-right: 6px;
  }
  .hinweis-zeile {
    display: flex;
    align-items: baseline;
    gap: var(--a-2);
  }
  .filter {
    display: inline-flex;
    gap: var(--a-2);
    align-items: center;
  }
</style>
