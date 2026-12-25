<script>
  // Assistants: tiles for the guided pages with a short status each, and the
  // initial setup with its progress.
  import { setupIn } from '../lib/setup-wire.js';
  import PageHeader from '../components/PageHeader.svelte';
  import Icon from '../components/Icon.svelte';
  import { api } from '../lib/api.js';
  import { relTime } from '../lib/format.js';
  import { ta, stufeLed, schlechteste } from '../lib/texte-assistenten.js';

  let ee = $state(null);
  let zert = $state(null);
  let ports = $state(null);
  let partner = $state(null);
  const holen = (pfad, set) => api(pfad).then(set).catch(() => set(false));
  holen('/api/initial-setup', (d) => (ee = d && setupIn(d)));
  holen('/api/assistants/certificates', (d) => (zert = d));
  holen('/api/assistants/backup-partner', (d) => (partner = d));
  holen('/api/assistants/port-forwards', (d) => (ports = d));

  const eeStand = $derived.by(() => {
    if (!ee) return null;
    const s = ee.progress.schritte;
    const ids = ee.schritte.filter((x) => x !== 'fertig');
    return { v: ids.filter((x) => s[x].status !== 'offen').length, n: ids.length, fertig: ee.progress.completed };
  });

  const kacheln = $derived([
    {
      href: '/certificates',
      icon: 'shieldCheck',
      titel: ta('as.z.titel'),
      text: ta('as.z.text'),
      ...(() => {
        if (zert === null) return { led: 'aus', stand: ta('as.laedt') };
        if (!zert) return { led: 'aus', stand: '' };
        const a = zert.certificates.filter((z) => !z.inactive && z.present);
        if (!a.length) return { led: 'aus', stand: ta('as.z.stand0') };
        return { led: stufeLed[schlechteste(a.map((z) => z.level))], stand: ta('as.z.stand', { n: a.length, d: Math.min(...a.map((z) => z.days)) }) };
      })(),
    },
    {
      href: '/ports',
      icon: 'router',
      titel: ta('as.pf.titel'),
      text: ta('as.pf.text'),
      ...(() => {
        if (ports === null) return { led: 'aus', stand: ta('as.laedt') };
        if (!ports || !ports.reachable) return { led: 'aus', stand: ta('pf.fehler') };
        const zu = ports.forwards.filter((f) => f.note === 'closed').length;
        return { led: zu ? 'warn' : 'ok', stand: ta('as.pf.stand', { n: ports.forwards.length, z: zu }) };
      })(),
    },
    {
      href: '/backup-partner',
      icon: 'archive',
      titel: ta('as.sp.titel'),
      text: ta('as.sp.text'),
      ...(() => {
        if (partner === null) return { led: 'aus', stand: ta('as.laedt') };
        if (!partner) return { led: 'aus', stand: '' };
        const n = partner.tunnel.length + partner.jobs.length;
        if (!n) return { led: 'aus', stand: ta('as.sp.stand0') };
        const getrennt = partner.tunnel.some((t) => t.peers.some((p) => !p.connected));
        const stufe = schlechteste(partner.jobs.map((a) => a.level));
        return { led: getrennt ? 'warn' : stufeLed[stufe], stand: ta('as.sp.stand', { t: partner.tunnel.length, a: partner.jobs.length }) };
      })(),
    },
    { href: '/phone-vpn', icon: 'globe', titel: ta('as.hv.titel'), text: ta('as.hv.text'), led: 'blau', stand: ta('as.hv.stand') },
  ]);
</script>

<div class="page assistenten">
  <PageHeader title={ta('as.titel')} intro={ta('as.intro')} />

  <section class="panel einrichtung" aria-labelledby="as-ee">
    <span class="app-symbol gehaeuse"><Icon name="sliders" size={22} /></span>
    <div class="ee-text">
      <h2 id="as-ee">{ta('as.ee.titel')}</h2>
      <p class="muted">{ta('as.ee.text')}</p>
      {#if eeStand}
        <div class="stand">
          <div class="fortschritt" role="progressbar" aria-valuemin="0" aria-valuemax={eeStand.n} aria-valuenow={eeStand.v} aria-label={ta('as.ee.titel')}>
            <i style="width: {(eeStand.v / eeStand.n) * 100}%"></i>
          </div>
          <span class="leise small num">{eeStand.fertig ? ta('as.ee.fertig', { t: relTime(eeStand.fertig) }) : ta('as.ee.stand', { v: eeStand.v, n: eeStand.n })}</span>
        </div>
      {/if}
    </div>
    <a class="btn primary" href="/setup">
      {eeStand?.fertig ? ta('as.ee.wieder') : eeStand?.v ? ta('as.ee.weiter') : ta('as.ee.start')}<Icon name="chevron" size={15} />
    </a>
  </section>

  <div class="kacheln">
    {#each kacheln as k (k.href)}
      <a class="gruppe kachel" href={k.href}>
        <span class="app-symbol gehaeuse"><Icon name={k.icon} size={20} /></span>
        <span class="k-text">
          <span class="k-titel">{k.titel}</span>
          <span class="muted small">{k.text}</span>
        </span>
        <span class="k-stand small"><span class="led {k.led}" aria-hidden="true"></span>{k.stand}</span>
      </a>
    {/each}
  </div>
</div>

<style>
  .assistenten {
    container-type: inline-size;
  }
  .einrichtung {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto;
    gap: var(--a-5);
    align-items: center;
  }
  .ee-text {
    display: grid;
    gap: var(--a-2);
  }
  .ee-text h2 {
    margin: 0;
    font-size: 1.125rem;
  }
  .ee-text p {
    margin: 0;
  }
  .stand {
    display: grid;
    grid-template-columns: minmax(80px, 240px) auto;
    gap: var(--a-3);
    align-items: center;
  }
  .kacheln {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: var(--a-4);
  }
  .kachel {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    grid-template-rows: 1fr auto;
    gap: var(--a-3) var(--a-4);
    padding: var(--a-5);
    color: inherit;
    text-decoration: none;
    transition: background var(--bew-kurz);
  }
  .kachel:hover {
    background: var(--flaeche-2);
    color: inherit;
  }
  .kachel:focus-visible {
    outline: 2px solid var(--focus);
    outline-offset: 2px;
  }
  .k-text {
    display: grid;
    gap: 4px;
    align-content: start;
  }
  .k-titel {
    font-weight: 650;
    font-size: 1.0625rem;
  }
  .k-stand {
    grid-column: 2;
    display: flex;
    align-items: center;
    gap: var(--a-2);
    color: var(--text-2);
  }
  @container (max-width: 720px) {
    .kacheln {
      grid-template-columns: minmax(0, 1fr);
    }
    .einrichtung {
      grid-template-columns: auto minmax(0, 1fr);
    }
    .einrichtung > .btn {
      grid-column: 1 / -1;
      justify-self: start;
    }
  }
</style>
