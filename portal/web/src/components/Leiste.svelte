<script>
  // The rail is the device: always on dark chassis, one status light per area,
  // the blue power key at the bottom. The active area unfolds its pages.
  import { sichtbareBereiche, areaStart, areaPages, current } from '../lib/router.svelte.js';
  import { bereichsLeuchten, lage } from '../lib/lage.svelte.js';
  import { live } from '../lib/live.svelte.js';
  import { app } from '../lib/state.svelte.js';
  import { t, locale } from '../lib/i18n.svelte.js';
  import { duration } from '../lib/format.js';

  const route = $derived(current());
  const naechst = (ts) => new Date(ts * 1000).toLocaleString(locale(), { weekday: 'short', hour: '2-digit', minute: '2-digit' });
  const leuchten = $derived(bereichsLeuchten());
  const info = $derived(live.system?.info);
  const kernel = $derived(info?.kernel?.replace(/\+.*$/, '').replace(/-amd64$/, ''));
  const os = $derived(info?.os?.replace(/ GNU\/Linux/, '').replace(/\s*\(.*\)/, ''));
</script>

<aside class="leiste gehaeuse" class:einschalten={app.einschalten} aria-label={t('nav.main')}>
  <a class="kennzeichen" href="/">
    <span class="led {leuchten.uebersicht.led} gross" aria-hidden="true"></span>
    <b>{live.system?.title || app.meta?.title || 'NAS'}</b>
    <span>{app.meta?.model || ''}{app.meta?.location ? ' ' + t('rail.in', { o: app.meta.location }) : ''}</span>
  </a>

  <nav>
    {#each sichtbareBereiche() as b, i (b.id)}
      {@const l = leuchten[b.id]}
      {@const aktiv = route.area === b.id}
      <a
        class="nav-taste"
        href={areaStart(b.id)}
        aria-current={aktiv ? 'page' : undefined}
        title={l.titel ? t(l.titel) : undefined}
      >
        <span class="led {l.led}" class:pulsieren={l.puls} style:--i={i} aria-hidden="true"></span>
        <span>{t(b.label)}{#if l.led !== 'ok'}<span class="sr-only">, {t('led.wort.' + l.led)}</span>{/if}</span>
        {#if l.zahl}<span class="zaehler num" aria-label={t('rail.offen', { n: l.zahl })}>{l.zahl}</span>{:else}<span></span>{/if}
      </a>
      {#if aktiv && areaPages(b.id).length > 1}
        <div class="nav-unter">
          {#each areaPages(b.id) as r (r.key)}
            <a href={r.path} aria-current={route.key === r.key ? 'page' : undefined}>{t(r.label)}</a>
          {/each}
        </div>
      {/if}
    {/each}
  </nav>

  <div class="fuss">
    <a class="ein-aus" href="/system#restart">
      <span class="taster" aria-hidden="true"></span>
      <span>{t('rail.power')}</span>
    </a>
    <div class="systemzeile">
      {#if os}{os}{#if kernel}, Kernel {kernel}{/if}<br />{/if}
      nasportal {app.meta?.version || ''}
      {#if info?.uptime}<br />{t('rail.uptime', { d: duration(live.sample?.uptime ?? info.uptime) })}{/if}
      {#if lage.energie?.next}<br />{t(lage.energie.next.action === 'poweroff' ? 'rail.naechstAus' : 'rail.naechstNeu', { t: naechst(lage.energie.next.time) })}{/if}
      <br /><span class="verbindung" class:an={live.connected}><span class="led {live.connected ? 'ok' : 'aus'}" aria-hidden="true"></span>{live.connected ? t('rail.live') : t('top.offline')}</span>
    </div>
  </div>
</aside>

<style>
  .leiste {
    position: sticky;
    top: 0;
    height: 100dvh;
    z-index: 30;
    display: flex;
    flex-direction: column;
    gap: var(--a-6);
    padding: var(--a-5) var(--a-3) var(--a-4);
    color: var(--gehaeuse-text);
    background:
      radial-gradient(140% 50% at 0% 0%, rgba(255, 255, 255, 0.05), transparent 60%),
      linear-gradient(180deg, var(--gehaeuse-1), var(--gehaeuse-2) 34%, var(--gehaeuse-2));
    box-shadow: inset -1px 0 0 var(--gehaeuse-linie);
    overflow-y: auto;
    scrollbar-width: thin;
  }
  .leiste :global(:focus-visible) {
    outline-color: #8fa9ff;
  }
  .kennzeichen {
    display: grid;
    grid-template-columns: auto 1fr;
    align-items: center;
    gap: 2px 12px;
    padding: 4px 10px 0;
    text-decoration: none;
    color: inherit;
  }
  .kennzeichen .led {
    grid-row: span 2;
    width: 18px;
    height: 7px;
  }
  .kennzeichen b {
    font-stretch: var(--breit);
    font-size: 1.0625rem;
    font-weight: 620;
    letter-spacing: -0.015em;
    line-height: 1.2;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .kennzeichen span:last-child {
    grid-column: 2;
    font-size: var(--t-sm);
    color: var(--gehaeuse-text-3);
  }
  nav {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .nav-taste {
    display: grid;
    grid-template-columns: 26px 1fr auto;
    align-items: center;
    min-height: 40px;
    padding: 0 10px 0 8px;
    border-radius: var(--r-bedien);
    color: var(--gehaeuse-text-2);
    text-decoration: none;
    font-size: 0.9375rem;
    font-weight: 500;
    transition:
      background var(--bew-kurz) var(--kurve-aus),
      color var(--bew-kurz) var(--kurve-aus);
  }
  .nav-taste .led {
    justify-self: center;
  }
  .nav-taste:hover {
    color: var(--gehaeuse-text);
    background: rgba(255, 255, 255, 0.04);
  }
  .nav-taste[aria-current] {
    color: #fff;
    background: linear-gradient(180deg, color-mix(in srgb, var(--gehaeuse-taste), #fff 4%), var(--gehaeuse-taste));
    box-shadow:
      inset 0 1px 0 rgba(255, 255, 255, 0.07),
      0 1px 0 rgba(0, 0, 0, 0.45),
      0 2px 8px -2px rgba(0, 0, 0, 0.5);
  }
  .zaehler {
    font-size: var(--t-xs);
    font-weight: 600;
    color: var(--gehaeuse-text-2);
  }
  .nav-unter {
    display: flex;
    flex-direction: column;
    margin: 2px 0 8px 26px;
    padding-left: 8px;
  }
  .nav-unter a {
    position: relative;
    display: flex;
    align-items: center;
    min-height: 34px;
    padding: 0 10px;
    border-radius: 6px;
    color: var(--gehaeuse-text-3);
    text-decoration: none;
    font-size: 0.875rem;
  }
  .nav-unter a:hover {
    color: var(--gehaeuse-text);
    background: rgba(255, 255, 255, 0.035);
  }
  .nav-unter a[aria-current] {
    color: #fff;
    font-weight: 560;
  }
  .nav-unter a[aria-current]::before {
    content: '';
    position: absolute;
    left: -7px;
    top: 50%;
    width: 3px;
    height: 14px;
    margin-top: -7px;
    border-radius: 2px;
    background: var(--leuchte-blau);
    box-shadow: 0 0 8px var(--leuchte-blau);
  }
  .fuss {
    margin-top: auto;
    display: grid;
    gap: var(--a-3);
    padding: 0 6px;
  }
  .ein-aus {
    display: grid;
    grid-template-columns: auto 1fr;
    align-items: center;
    gap: 12px;
    padding: 8px;
    border-radius: var(--r-bedien);
    color: var(--gehaeuse-text-2);
    text-decoration: none;
    font-size: 0.875rem;
    line-height: 1.3;
  }
  .ein-aus:hover {
    background: rgba(255, 255, 255, 0.04);
    color: var(--gehaeuse-text);
  }
  .taster {
    position: relative;
    width: 30px;
    height: 30px;
    border-radius: 50%;
    background: radial-gradient(circle at 50% 35%, #2a2f35, #16181b);
    box-shadow:
      0 0 0 1px rgba(0, 0, 0, 0.5),
      inset 0 1px 0 rgba(255, 255, 255, 0.08);
  }
  .taster::after {
    content: '';
    position: absolute;
    inset: 6px;
    border-radius: 50%;
    border: 2px solid var(--leuchte-blau);
    box-shadow:
      0 0 6px var(--leuchte-blau),
      inset 0 0 4px rgba(77, 128, 255, 0.6);
  }
  .systemzeile {
    font-size: var(--t-xs);
    color: var(--gehaeuse-text-3);
    line-height: 1.55;
    padding: 0 8px;
  }
  @media (prefers-reduced-motion: no-preference) {
    .einschalten .kennzeichen .led {
      animation: leuchte-an 300ms var(--kurve-leuchte) 300ms both;
    }
    .einschalten .nav-taste .led {
      animation: leuchte-an 300ms var(--kurve-leuchte) calc(940ms + var(--i) * 50ms) both;
    }
  }
  @keyframes leuchte-an {
    from {
      opacity: 0;
      transform: scale(0.6);
    }
  }
  .verbindung {
    display: inline-flex;
    align-items: center;
    gap: 7px;
    margin-top: 4px;
  }
  .verbindung .led {
    width: 10px;
    height: 4px;
  }
</style>
