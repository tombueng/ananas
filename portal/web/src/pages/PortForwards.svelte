<script>
  // Port forwards of the router (UPnP IGD): what is forwarded to which
  // device, whether a service of this device answers behind it, what should be
  // closed; the wanted forwards from the configuration with switches; DDNS check.
  import PageHeader from '../components/PageHeader.svelte';
  import Icon from '../components/Icon.svelte';
  import Loading from '../components/Loading.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import Toggle from '../components/Toggle.svelte';
  import { api } from '../lib/api.js';
  import { toast } from '../lib/state.svelte.js';
  import { resource } from '../lib/resource.svelte.js';
  import { duration, num } from '../lib/format.js';
  import { t } from '../lib/i18n.svelte.js';
  import { ta } from '../lib/texte-assistenten.js';

  const daten = resource('/api/assistants/port-forwards', { interval: 60_000 });
  const wanted = resource('/api/assistants/port-forwards/managed', { interval: 60_000 });
  const w = $derived(wanted.data);
  const p = $derived(daten.data);
  const freigaben = $derived(p?.forwards || []);
  const zu = $derived(freigaben.filter((f) => f.note === 'closed'));
  const eigene = $derived(freigaben.filter((f) => f.own));
  const mbit = (b) => num(b / 1e6, b < 1e8 ? 1 : 0);
  let dienste = $state(false);

  // end date as YYYY-MM-DD (the end is the start of the following day)
  const datum = (until) => {
    if (!until) return '';
    const d = new Date((until - 1) * 1000);
    return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
  };
  let busy = $state('');
  let bis = $state({});
  const stateLed = { ok: 'ok', missing: 'warn', expired: 'warn', foreign: 'warn', off: 'aus', unknown: 'warn' };
  function stateText(f) {
    if (f.state === 'expired') return ta(f.present ? 'pf.s.expiredNoch.d' : 'pf.s.expired.d');
    return ta('pf.s.' + f.state + '.d', { x: f.other });
  }
  async function aktion(f, pfad, body, meldung) {
    busy = f.name;
    try {
      await api('/api/assistants/port-forwards/' + pfad, { method: 'POST', body: { name: f.name, ...body } });
      toast(ta(meldung, { n: f.name }));
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      busy = '';
      wanted.reload();
      daten.reload();
    }
  }
  const schalten = (f, on) => aktion(f, 'switch', { on }, on ? 'pf.w.angeschaltet' : 'pf.w.ausgeschaltet');
  const erneuern = (f) => aktion(f, 'renew', {}, 'pf.w.erneuert');
  const bisSetzen = (f) => aktion(f, 'switch', { until: bis[f.name] ?? datum(f.until) }, 'pf.w.bisGesetzt');

  function zustand(f) {
    if (!f.own) return { led: 'aus', text: ta('pf.fremdPruefen') };
    if (f.note === 'closed') return { led: 'warn', text: ta('pf.zu') };
    return { led: 'ok', text: f.service ? ta('pf.lauscht', { d: f.service }) : ta('pf.lauschtUnbekannt') };
  }
</script>

<div class="page portfreigaben">
  <PageHeader title={ta('pf.titel')} intro={ta('pf.intro')}>
    <button class="btn small" type="button" onclick={() => { daten.reload(); wanted.reload(); }}><Icon name="refresh" size={15} />{t('common.refresh')}</button>
  </PageHeader>

  {#if daten.loading}
    <Loading rows={5} />
  {:else if daten.error}
    <ErrorState title={daten.error.message} onretry={() => daten.reload()} />
  {:else}
    <div class="panel kopf">
      <dl class="werte">
        <dt>{ta('pf.router')}</dt><dd class="kennung">{p.gateway || '–'}{#if p.interface}<span class="leise"> · {p.interface}</span>{/if}</dd>
        <dt>{ta('pf.extern')}</dt><dd class="kennung">{p.external_ip || '–'}</dd>
        {#if p.line}<dt>{ta('pf.leitung')}</dt><dd>{ta('pf.leitung.wert', { typ: p.line.type, r: mbit(p.line.down), h: mbit(p.line.up) })}</dd>{/if}
      </dl>
    </div>


    {#if w}
      <section class="abschnitt" aria-labelledby="pf-w">
        <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="pf-w">{ta('pf.w.titel')}</h2><span class="neben">{w.forwards.length}</span></div>
        <p class="leise small">{ta('pf.w.intro')}</p>
        {#if !w.enabled}<p class="hinweis-text small">{ta('pf.w.aus')}</p>{/if}
        {#if !w.forwards.length}
          <EmptyState icon="shieldCheck" title={ta('pf.w.keine')} detail={ta('pf.w.keine.d')} />
        {:else}
          <div class="tabelle-rahmen gruppe">
            <table>
              <thead>
                <tr>
                  <th>{ta('pf.w.spalte.name')}</th>
                  <th>{ta('pf.spalte.port')}</th>
                  <th>{ta('pf.w.spalte.bis')}</th>
                  <th>{ta('pf.w.spalte.rest')}</th>
                  <th>{ta('pf.spalte.zustand')}</th>
                  <th></th>
                </tr>
              </thead>
              <tbody>
                {#each w.forwards as f (f.name)}
                  <tr class:warn={f.problem}>
                    <td>
                      <Toggle checked={f.switch} label={f.name} hint={f.description} disabled={!w.enabled || busy === f.name} onchange={(on) => schalten(f, on)} />
                    </td>
                    <td class="num kennung">{f.external}/{f.protocol}<span class="block leise small">{f.target}:{f.internal}</span></td>
                    <td>
                      {#if w.enabled}
                        <span class="bis">
                          <input class="input small" type="date" aria-label={ta('pf.w.spalte.bis')} value={datum(f.until)} oninput={(e) => (bis[f.name] = e.currentTarget.value)} />
                          <button class="btn small ghost" type="button" disabled={busy === f.name} onclick={() => bisSetzen(f)}>{ta('pf.w.bisSetzen')}</button>
                        </span>
                      {:else}{f.until ? datum(f.until) : ta('pf.w.bisLeer')}{/if}
                    </td>
                    <td class="num">{f.present ? (f.remaining_time ? ta('pf.restzeit', { d: duration(f.remaining_time) }) : ta('pf.dauerhaft')) : '–'}</td>
                    <td>
                      <span class="status {stateLed[f.state] === 'warn' ? 'warn' : ''}"><span class="led {stateLed[f.state]}" aria-hidden="true"></span><span class="wort">{ta('pf.s.' + f.state)}</span></span>
                      <span class="block leise small">{stateText(f)}</span>
                    </td>
                    <td><button class="btn small" type="button" disabled={!w.enabled || !f.switch || f.state === 'expired' || busy === f.name} onclick={() => erneuern(f)}><Icon name="refresh" size={15} />{ta('pf.w.erneuern')}</button></td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        {/if}
        {#if w.foreign.length}
          <p class="leise small"><strong>{ta('pf.w.fremd')}:</strong> {w.foreign.map((x) => `${x.external}/${x.protocol} → ${x.target}:${x.internal}`).join(', ')}. {ta('pf.w.fremd.d')}</p>
        {/if}
      </section>

      <section class="abschnitt" aria-labelledby="pf-ddns">
        <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="pf-ddns">{ta('pf.d.titel')}</h2></div>
        <p class="leise small">{ta('pf.d.intro')}</p>
        <div class="panel kopf">
          <dl class="werte">
            <dt>{ta('pf.d.name')}</dt><dd class="kennung">{w.ddns.name || '–'}</dd>
            <dt>{ta('pf.d.wan4')}</dt><dd class="kennung">{w.ddns.wan_ipv4 || '–'}</dd>
            <dt>{ta('pf.d.wan6')}</dt><dd class="kennung">{w.ddns.wan_ipv6 || '–'}</dd>
            <dt>{ta('pf.d.dns')}</dt><dd class="kennung">{[...w.ddns.a, ...w.ddns.aaaa].join(', ') || ta('pf.d.keine')}</dd>
          </dl>
        </div>
        <div class="hinweis {w.ddns.verdict === 'ok' ? '' : 'warn'}" role="status">
          <span class="led {w.ddns.verdict === 'ok' ? 'ok' : 'warn'}" aria-hidden="true"></span>
          <div>
            <div class="titel">{ta('pf.d.v.' + w.ddns.verdict)}</div>
            {#each w.ddns.hints as h (h)}<div class="text">{ta('pf.h.' + h)}</div>{/each}
          </div>
          <span></span>
        </div>
      </section>
    {/if}

    {#if p.error === 'no_gateway'}
      <div class="hinweis warn"><span class="led warn" aria-hidden="true"></span><div class="titel">{ta('pf.keinGateway')}</div><span></span></div>
    {:else if !p.reachable}
      <div class="hinweis warn">
        <span class="led warn" aria-hidden="true"></span>
        <div><div class="titel">{ta('pf.fehler')}</div><div class="text">{ta('pf.fehler.d', { e: p.error })}</div></div>
        <span></span>
      </div>
    {:else}
      {#if zu.length}
        <div class="hinweis warn" role="status">
          <span class="led warn" aria-hidden="true"></span>
          <div><div class="titel">{ta('pf.empfehlung')}</div><div class="text">{ta('pf.empfehlung.d', { n: zu.length })}</div></div>
          <span></span>
        </div>
      {:else if eigene.length}
        <div class="hinweis" role="status"><span class="led ok" aria-hidden="true"></span><div class="titel">{ta('pf.allesGut')}</div><span></span></div>
      {/if}

      <section class="abschnitt" aria-labelledby="pf-l">
        <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="pf-l">{ta('pf.liste')}</h2><span class="neben">{freigaben.length}</span></div>
        {#if !freigaben.length}
          <EmptyState icon="shieldCheck" title={ta('pf.leer')} detail={ta('pf.leer.d')} />
        {:else}
          <div class="tabelle-rahmen gruppe">
            <table>
              <thead>
                <tr>
                  <th>{ta('pf.spalte.port')}</th>
                  <th>{ta('pf.spalte.ziel')}</th>
                  <th>{ta('pf.spalte.was')}</th>
                  <th>{ta('pf.spalte.dauer')}</th>
                  <th>{ta('pf.spalte.zustand')}</th>
                </tr>
              </thead>
              <tbody>
                {#each freigaben as f, i (i)}
                  {@const z = zustand(f)}
                  <tr class:warn={f.note === 'closed'}>
                    <td class="num kennung">{f.external}/{f.protocol}{#if f.remote}<span class="block leise small">{f.remote}</span>{/if}</td>
                    <td>
                      <span class="kennung">{f.target}:{f.internal}</span>
                      <span class="block small">
                        {#if f.own}<span class="etikett blau">{ta('pf.diesesGeraet')}</span>{:else}<span class="etikett">{ta('pf.anderes')}</span>{/if}
                      </span>
                    </td>
                    <td>
                      {f.description || '–'}
                      {#if f.tunnel}<span class="block"><span class="etikett ok">{ta('pf.tunnel')}</span></span>{/if}
                      {#if !f.active}<span class="block leise small">{ta('pf.aus')}</span>{/if}
                    </td>
                    <td class="num">{f.remaining_time ? ta('pf.restzeit', { d: duration(f.remaining_time) }) : ta('pf.dauerhaft')}</td>
                    <td><span class="status {z.led === 'warn' ? 'warn' : ''}"><span class="led {z.led}" aria-hidden="true"></span><span class="wort">{z.text}</span></span></td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        {/if}
        <p class="leise small">{ta('pf.ipv6')}</p>
      </section>
    {/if}

    <section class="abschnitt" aria-labelledby="pf-d">
      <div class="abschnitt-kopf">
        <h2 class="abschnittstitel" id="pf-d">{ta('pf.dienste')}</h2>
        <span class="neben">{p.listening.length}</span>
        <button class="btn small ghost rechts" type="button" aria-expanded={dienste} onclick={() => (dienste = !dienste)}><Icon name="chevron" size={15} />{dienste ? t('common.close') : ta('z.details')}</button>
      </div>
      <p class="leise small">{ta('pf.dienste.d')}</p>
      {#if dienste}
        <div class="tabelle-rahmen gruppe">
          <table>
            <tbody>
              {#each p.listening as l (l.protocol + l.port)}
                <tr>
                  <td class="num kennung">{l.port}/{l.protocol}</td>
                  <td>{l.service || ta('pf.unbekannt')}</td>
                  <td class="leise">{l.local ? ta('pf.nurLokal') : ta('pf.netz')}</td>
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
  .portfreigaben {
    container-type: inline-size;
  }
  .block {
    display: block;
    margin-top: 3px;
  }
  .bis {
    display: inline-flex;
    gap: var(--a-2);
    align-items: center;
  }
  .hinweis-text {
    color: var(--warn-text, inherit);
  }
  .kopf .werte {
    grid-template-columns: max-content 1fr;
  }
  .tabelle-rahmen {
    position: relative;
    overflow-x: auto;
  }
  table {
    width: 100%;
    border-collapse: collapse;
    font-size: var(--t-sm);
  }
  th,
  td {
    text-align: left;
    vertical-align: top;
    padding: 10px var(--a-4);
    border-top: 1px solid var(--linie);
  }
  thead th {
    border-top: 0;
    color: var(--text-3);
    font-weight: 600;
    white-space: nowrap;
  }
  tr.warn td {
    background: var(--warn-weich);
  }
  .status {
    white-space: normal;
  }
  @container (max-width: 700px) {
    thead {
      display: none;
    }
    tr {
      display: grid;
      grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
      border-top: 1px solid var(--linie);
    }
    td {
      border-top: 0;
    }
  }
</style>
