<script>
  import Icon from '../components/Icon.svelte';
  import PageHeader from '../components/PageHeader.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import Loading from '../components/Loading.svelte';
  import NetzBearbeiten from '../components/NetzBearbeiten.svelte';
  import { useRouter, qget } from '../lib/router.svelte.js';
  const router = useRouter();
  import { resource } from '../lib/resource.svelte.js';
  import { live } from '../lib/live.svelte.js';
  import { errorText } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { bytes, rate } from '../lib/format.js';

  const net = resource('/api/network', { interval: 30_000 });
  const einst = resource('/api/network/settings', { interval: 30_000 });
  let bearbeiten = $state(qget(router.query, 'edit', 'bearbeiten') === '1');
  const n = $derived(net.data);

  const isLinkLocal = (a) => a.toLowerCase().startsWith('fe80:');
  function stateClass(s) {
    return s === 'up' ? 'ok' : s === 'down' || s === 'lowerlayerdown' ? '' : 'warn';
  }
  function speed(mbps) {
    if (!mbps) return '–';
    return mbps >= 1000 ? `${mbps / 1000} Gbit/s` : `${mbps} Mbit/s`;
  }
  function label(prefix, v) {
    const k = prefix + v;
    const s = t(k);
    return s === v ? v : s;
  }
</script>

<NetzBearbeiten bind:open={bearbeiten} daten={einst.data} />

<div class="page">
  <PageHeader title={t('net.title')} intro={t('net.intro')}>
    <button class="btn small" type="button" onclick={() => net.reload()}><Icon name="refresh" size={15} />{t('common.refresh')}</button>
    {#if einst.data?.editable}
      <button class="btn small primary" type="button" disabled={!!einst.data.pending} onclick={() => (bearbeiten = true)}><Icon name="sliders" size={15} />{t('nw.bearbeiten')}</button>
    {/if}
  </PageHeader>

  {#if einst.data && !einst.data.editable}
    <div class="hinweis"><span class="led aus" aria-hidden="true"></span><div><div class="titel">{t('nw.nichtBearbeitbar')}</div><div class="text">{einst.data.reason || ''}</div></div><span></span></div>
  {:else if einst.error}
    <p class="note"><Icon name="info" size={16} />{t('net.readonly')}</p>
  {/if}

  {#if net.loading}
    <Loading rows={6} />
  {:else if net.error}
    <ErrorState title={errorText(net.error, t('net.title'))} onretry={() => net.reload()} />
  {:else}
    <section class="panel">
      <dl class="overview">
        <div><dt><Icon name="server" size={16} />{t('net.hostname')}</dt><dd>{n.hostname || '–'}</dd></div>
        <div>
          <dt><Icon name="router" size={16} />{t('net.gateway')}</dt>
          <dd>{#if n.gateway4}<span class="num">{n.gateway4.gateway}</span> <span class="muted small">{t('net.via', { d: n.gateway4.dev })}</span>{:else}{t('net.none')}{/if}</dd>
        </div>
        <div>
          <dt><Icon name="router" size={16} />{t('net.gateway6')}</dt>
          <dd>{#if n.gateway6}<span class="num addr">{n.gateway6.gateway}</span> <span class="muted small">{t('net.via', { d: n.gateway6.dev })}</span>{:else}{t('net.none')}{/if}</dd>
        </div>
        <div>
          <dt><Icon name="globe" size={16} />{t('net.dns')}</dt>
          <dd>
            {#if n.dns.resolver === 'systemd-resolved'}
              {t('net.dns.resolved', { u: n.dns.upstream?.join(', ') || '–' })}
            {:else}
              <span class="num addr">{n.dns.servers.join(', ') || t('net.none')}</span>
            {/if}
          </dd>
        </div>
        {#if n.dns.search?.length}
          <div><dt><Icon name="search" size={16} />{t('net.search')}</dt><dd>{n.dns.search.join(', ')}</dd></div>
        {/if}
      </dl>
    </section>

    <h2 class="sec">{t('net.interfaces')}</h2>
    <ul class="ifaces">
      {#each n.interfaces as i (i.name)}
        {@const r = live.sample?.net?.[i.name]}
        <li class="panel iface" class:port={i.master}>
          <div class="i-head">
            <span class="i-ic"><Icon name={i.kind === 'bridge' ? 'network' : i.master ? 'cable' : 'port'} size={20} /></span>
            <h3>{i.name}</h3>
            <span class="badge">{label('net.kind.', i.kind)}</span>
            <span class="badge {stateClass(i.state)}"><span class="dot"></span>{label('net.state.', i.state)}</span>
          </div>
          {#if i.master}
            <p class="small muted">{t('net.master', { b: i.master })}. {t('net.master.d', { b: i.master })}</p>
          {/if}
          <dl class="facts">
            {#if i.ipv4.length || !i.master}
              <div class="wide">
                <dt>{t('net.ipv4')}</dt>
                <dd class="num">{i.ipv4.join(', ') || t('net.noaddr')}</dd>
              </div>
            {/if}
            {#if i.ipv6.length}
              <div class="wide">
                <dt>{t('net.ipv6')}</dt>
                <dd>
                  <ul class="addrs">
                    {#each i.ipv6 as a (a)}<li class="num addr">{a}{#if isLinkLocal(a)}<span class="muted small ll">({t('net.linklocal')})</span>{/if}</li>{/each}
                  </ul>
                </dd>
              </div>
            {/if}
            {#if i.ports?.length}<div><dt>{t('net.ports')}</dt><dd>{i.ports.join(', ')}</dd></div>{/if}
            <div><dt>{t('net.speed')}</dt><dd class="num">{speed(i.speed_mbps)}</dd></div>
            <div><dt>{t('net.mac')}</dt><dd class="num mono">{i.mac || '–'}</dd></div>
            <div><dt>{t('net.mtu')}</dt><dd class="num">{i.mtu || '–'}</dd></div>
            <div>
              <dt>{t('net.traffic')}</dt>
              <dd class="num">↓ {bytes(i.rx_bytes)} ↑ {bytes(i.tx_bytes)}</dd>
            </div>
            {#if r}
              <div><dt>{t('net.live')}</dt><dd class="num">↓ {rate(r.rx)} ↑ {rate(r.tx)}</dd></div>
            {/if}
            {#if i.network_file}<div class="wide"><dt>{t('net.file')}</dt><dd><code>{i.network_file}</code></dd></div>{/if}
          </dl>
        </li>
      {/each}
    </ul>
  {/if}
</div>

<style>
  .note {
    display: flex;
    gap: var(--sp-2);
    align-items: flex-start;
    margin: 0;
    padding: var(--sp-2) var(--sp-3);
    border-radius: var(--r-sm);
    background: var(--accent-soft);
    font-size: var(--fs-sm);
    max-width: 90ch;
  }
  .note :global(svg) {
    flex: none;
    margin-top: 3px;
    color: var(--accent);
  }
  .overview {
    margin: 0;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(240px, 1fr));
    gap: var(--sp-4) var(--sp-5);
  }
  .overview dt {
    display: flex;
    gap: var(--sp-2);
    align-items: center;
    color: var(--muted);
    font-size: var(--fs-sm);
  }
  .overview dd {
    margin: 2px 0 0 24px;
    font-weight: 600;
  }
  .addr {
    overflow-wrap: anywhere;
  }
  .sec {
    font-size: var(--fs-lg);
    margin-top: var(--sp-2);
  }
  .ifaces {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(380px, 1fr));
    gap: var(--sp-3);
  }
  .iface.port {
    background: var(--surface-2);
  }
  .i-head {
    display: flex;
    align-items: center;
    gap: var(--sp-2);
    flex-wrap: wrap;
    margin-bottom: var(--sp-2);
  }
  .i-ic {
    display: grid;
    place-items: center;
    width: 34px;
    height: 34px;
    border-radius: var(--r-sm);
    background: var(--accent-soft);
    color: var(--accent);
  }
  h3 {
    font-size: var(--fs-lg);
    margin-right: var(--sp-1);
  }
  .facts {
    margin: var(--sp-2) 0 0;
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: var(--sp-3) var(--sp-4);
    font-size: var(--fs-sm);
  }
  .facts .wide {
    grid-column: 1 / -1;
  }
  .facts dt {
    font-size: var(--fs-xs);
    color: var(--muted);
  }
  .facts dd {
    margin: 0;
    font-weight: 600;
  }
  .mono {
    font-family: var(--mono);
    font-weight: 500;
  }
  .ll {
    margin-left: var(--sp-2);
    font-weight: 400;
  }
  .addrs {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  @container (max-width: 480px) {
    .ifaces {
      grid-template-columns: 1fr;
    }
  }
</style>
