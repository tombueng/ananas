<script>
  // Backup partner: WireGuard tunnels (wg-*), Kopia jobs (kopia-*.service/
  // .timer with their trace files) and the tunnel helper units. Read only.
  import PageHeader from '../components/PageHeader.svelte';
  import Icon from '../components/Icon.svelte';
  import Loading from '../components/Loading.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { toast } from '../lib/state.svelte.js';
  import { bytes, dateTime, relTime, duration } from '../lib/format.js';
  import { t } from '../lib/i18n.svelte.js';
  import { ta, stufeKey, stufeEtikett, stufeLed } from '../lib/texte-assistenten.js';
  import TunnelZugang from '../components/TunnelAccess.svelte';

  const daten = resource('/api/assistants/backup-partner', { interval: 30_000 });
  const p = $derived(daten.data);
  const jetzt = () => Date.now() / 1000;

  async function kopieren(text) {
    try {
      await navigator.clipboard.writeText(text);
      toast(t('common.copied'));
    } catch {}
  }
  const unitLed = (u) => (u.active === 'failed' ? 'fehler' : u.active === 'active' || u.active === 'activating' ? 'ok' : 'aus');
</script>

<div class="page partner">
  <PageHeader title={ta('sp.titel')} intro={ta('sp.intro')}>
    <button class="btn small" type="button" onclick={() => daten.reload()}><Icon name="refresh" size={15} />{t('common.refresh')}</button>
  </PageHeader>

  {#if daten.loading}
    <Loading rows={5} />
  {:else if daten.error}
    <ErrorState title={daten.error.message} onretry={() => daten.reload()} />
  {:else}
    {#if p.error.length}
      <div class="hinweis warn"><span class="led warn" aria-hidden="true"></span><div class="text">{ta('sp.fehler', { e: p.error.join('; ') })}</div><span></span></div>
    {/if}

    <section class="abschnitt" aria-labelledby="sp-t">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="sp-t">{ta('sp.tunnel')}</h2></div>
      {#if !p.wireguard}
        <p class="leise">{ta('sp.keinWG')}</p>
      {:else if !p.tunnel.length}
        <p class="leise">{ta('sp.keinTunnel')}</p>
      {:else}
        {#each p.tunnel as tun (tun.name)}
          <div class="panel tunnel">
            <div class="kopf">
              <span class="app-symbol gehaeuse"><Icon name="shield" size={20} /></span>
              <div>
                <h3 class="kennung">{tun.name}</h3>
                <span class="leise small">{ta('sp.port', { p: tun.port })}</span>
              </div>
            </div>
            <dl class="werte">
              <dt>{ta('sp.eigenerSchluessel')}</dt>
              <dd class="schluessel"><span class="kennung">{tun.key}</span><button class="btn small ghost" type="button" aria-label={t('common.copy')} onclick={() => kopieren(tun.key)}><Icon name="copy" size={14} /></button></dd>
              <dt>{ta('sp.drossel')}</dt><dd>{tun.throttle || ta('sp.drossel.keine')}</dd>
            </dl>
            {#each tun.peers as peer (peer.key)}
              <div class="peer">
                <div class="peer-kopf">
                  <span class="status {peer.connected ? '' : 'warn'}">
                    <span class="led {peer.connected ? 'ok' : 'warn'}" aria-hidden="true"></span>
                    <span class="wort">{peer.connected ? ta('sp.verbunden') : ta('sp.getrennt', { t: peer.handshake ? duration(jetzt() - peer.handshake) : ta('sp.nie') })}</span>
                  </span>
                  <span class="leise small">{ta('sp.gegenstelle')}</span>
                </div>
                <dl class="werte">
                  <dt>{ta('sp.endpunkt')}</dt><dd class="kennung">{peer.endpoint || ta('sp.endpunkt.keiner')}</dd>
                  <dt>{ta('sp.handschlag')}</dt><dd>{peer.handshake ? relTime(peer.handshake) : ta('sp.nie')}</dd>
                  <dt>{ta('sp.uebertragen')}</dt><dd class="num">{ta('sp.uebertragen.wert', { r: bytes(peer.received), s: bytes(peer.sent) })}</dd>
                  <dt>{ta('sp.netze')}</dt><dd class="kennung">{peer.networks.join(', ') || '–'}</dd>
                  <dt>{ta('sp.schluessel')}</dt><dd class="kennung leise">{peer.key}</dd>
                </dl>
              </div>
            {/each}
          </div>
        {/each}
      {/if}
    </section>

    <TunnelZugang />

    <section class="abschnitt" aria-labelledby="sp-a">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="sp-a">{ta('sp.auftraege')}</h2></div>
      {#if !p.jobs.length}
        <EmptyState icon="archive" title={ta('sp.keineAuftraege')} />
      {:else}
        <div class="gruppe">
          {#each p.jobs as a (a.name)}
            <div class="zeile auftrag">
              <span class="led {stufeLed[a.level]}" aria-hidden="true"></span>
              <span class="mitte">
                <span class="titel kennung">{a.name}</span>
                <span class="text">{a.service?.description || ''}</span>
                <dl class="werte klein">
                  {#if a.running}<dt><Icon name="play" size={14} /></dt><dd>{ta('sp.laeuft', { t: a.service?.start ? dateTime(a.service.start) : '–' })}</dd>{/if}
                  {#if a.service?.active === 'failed'}<dt></dt><dd class="fehlertext">{ta('sp.dienst.failed')} ({a.service.result})</dd>{/if}
                  <dt>{ta('sp.letzter')}</dt><dd>{a.trace.present ? dateTime(a.trace.time) + ' · ' + relTime(a.trace.time) : ta('sp.letzter.nie')}</dd>
                  <dt>{ta('sp.naechster')}</dt><dd>{a.timer?.next ? dateTime(a.timer.next) : '–'}</dd>
                  {#if a.check || a.check_timer}
                    <dt>{ta('sp.stichprobe')}</dt>
                    <dd>{a.sample.present ? relTime(a.sample.time) : ta('sp.letzter.nie')}{#if a.check_timer?.next} · {ta('sp.naechster')}: {dateTime(a.check_timer.next)}{/if}</dd>
                  {/if}
                </dl>
              </span>
              <span class="hinten"><span class="etikett {stufeEtikett[a.level]}">{ta('sp.stufe.' + stufeKey(a.level))}</span></span>
            </div>
          {/each}
        </div>
      {/if}
    </section>

    {#if p.services.length}
      <section class="abschnitt" aria-labelledby="sp-d">
        <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="sp-d">{ta('sp.dienste')}</h2></div>
        <div class="gruppe">
          {#each p.services as d (d.name)}
            <div class="zeile">
              <span class="led {unitLed(d)}" aria-hidden="true"></span>
              <span><span class="titel kennung small">{d.name}</span><span class="text block">{d.description}</span></span>
              <span class="hinten num">{#if d.last}{relTime(d.last)}{/if}{#if d.next} → {relTime(d.next)}{/if}</span>
            </div>
          {/each}
        </div>
      </section>
    {/if}

    <section class="abschnitt" aria-labelledby="sp-h">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="sp-h">{ta('sp.doku')}</h2></div>
      <div class="panel doku">
        <p>{ta('sp.doku.d')}</p>
        <p class="leise">{ta('sp.empfang')}</p>
        <div class="knoepfe">
          <a class="btn" href="/backup"><Icon name="archive" size={16} />{ta('sp.zurSicherung')}</a>
          <a class="btn" href="/help/assistenten#sicherungspartner"><Icon name="help" size={16} />{ta('sp.zurHilfe')}</a>
        </div>
      </div>
    </section>
  {/if}
</div>

<style>
  .partner {
    container-type: inline-size;
  }
  .block {
    display: block;
  }
  .tunnel,
  .doku {
    display: grid;
    gap: var(--a-4);
  }
  .doku p {
    margin: 0;
  }
  .kopf {
    display: flex;
    align-items: center;
    gap: 14px;
  }
  .kopf h3 {
    margin: 0;
    font-size: 1.0625rem;
  }
  .schluessel {
    display: flex;
    align-items: center;
    gap: var(--a-2);
    min-width: 0;
  }
  .schluessel .kennung {
    overflow-wrap: anywhere;
  }
  .peer {
    display: grid;
    gap: var(--a-3);
    padding-top: var(--a-4);
    border-top: 1px solid var(--linie);
  }
  .peer-kopf {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--a-3);
  }
  .auftrag {
    align-items: start;
  }
  .auftrag > .led {
    margin-top: 9px;
  }
  .mitte {
    display: grid;
    gap: 4px;
    min-width: 0;
  }
  .klein {
    margin-top: var(--a-2);
    font-size: var(--t-sm);
    gap: 6px var(--a-4);
  }
  .fehlertext {
    color: var(--fehler-text);
  }
  .knoepfe {
    display: flex;
    flex-wrap: wrap;
    gap: var(--a-2);
  }
  @container (max-width: 640px) {
    .werte {
      grid-template-columns: minmax(0, 1fr);
      gap: 2px;
    }
    .werte dd {
      margin-bottom: var(--a-2);
    }
    .auftrag {
      grid-template-columns: auto minmax(0, 1fr);
    }
    .auftrag .hinten {
      grid-column: 2;
    }
  }
</style>
