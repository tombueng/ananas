<script>
  // Resource history of the portal itself (/api/history): processor, memory,
  // network, disk, temperatures and fan over 1 hour to 30 days. Shown while the
  // history service is not available.
  import Verlaufskurve from './Verlaufskurve.svelte';
  import Loading from './Loading.svelte';
  import ErrorState from './ErrorState.svelte';
  import EmptyState from './EmptyState.svelte';
  import { api } from '../lib/api.js';
  import { live } from '../lib/live.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { num, rate, ibytes } from '../lib/format.js';

  let { bereich = '24h' } = $props();
  let daten = $state.raw(null);
  let fehler = $state(null);
  let laedt = $state(true);

  async function laden() {
    laedt = true;
    try {
      daten = await api(`/api/history?metric=cpu,mem,net,disk,temp,fan&range=${bereich}`);
      fehler = null;
    } catch (e) {
      fehler = e;
    } finally {
      laedt = false;
    }
  }
  $effect(() => {
    bereich;
    laden();
    const iv = setInterval(() => document.visibilityState === 'visible' && laden(), 60_000);
    return () => clearInterval(iv);
  });

  const ser = $derived(daten?.series || {});
  const zeiten = $derived((Object.values(ser)[0] || []).map((p) => p[0]));
  const werte = (name) => (ser[name] || []).map((p) => p[1]);
  const namen = (pre) => Object.keys(ser).filter((n) => n.startsWith(pre)).sort();
  const spitze = (vals) => Math.max(...vals.filter((v) => v != null), 0);
  const schnitt = (vals) => {
    const v = vals.filter((x) => x != null);
    return v.length ? v.reduce((a, b) => a + b, 0) / v.length : null;
  };
  const memTotal = $derived(live.system?.info?.mem?.total ?? null);

  const tafeln = $derived.by(() => {
    if (!daten) return [];
    const out = [];
    const cpu = werte('cpu');
    out.push({ id: 'cpu', name: t('dash.cpu'), reihen: [{ name: t('dash.cpu'), values: cpu, farbe: '--kurve-cpu' }], max: 100, format: (v) => num(v) + ' %', zahl: num(schnitt(cpu)), einheit: '%', neben: t('res.spitze', { v: num(spitze(cpu)) + ' %' }) });
    const mem = werte('mem');
    out.push({ id: 'mem', name: t('dash.mem'), reihen: [{ name: t('dash.mem'), values: mem, farbe: '--kurve-mem' }], max: memTotal, format: (v) => ibytes(v, 0), zahl: num((schnitt(mem) || 0) / 2 ** 30, 1), einheit: 'GiB', neben: memTotal ? t('dash.of', { v: ibytes(memTotal, 0) }) : '' });
    const rx = namen('net.').filter((n) => n.endsWith('.rx'));
    const tx = namen('net.').filter((n) => n.endsWith('.tx'));
    if (rx.length) {
      const summe = (liste) => zeiten.map((_, i) => liste.reduce((a, n) => (ser[n][i]?.[1] == null ? a : (a ?? 0) + ser[n][i][1]), null));
      const r = summe(rx);
      const s = summe(tx);
      out.push({ id: 'net', name: t('res.netz'), reihen: [{ name: t('dash.rx'), values: r, farbe: '--kurve-net' }, { name: t('dash.tx'), values: s, farbe: '--kurve-net-2', strich: '5 4' }], format: (v) => rate(v), zahl: rate(spitze(r)).split(' ')[0], einheit: rate(spitze(r)).split(' ')[1], neben: t('res.spitzeRx') });
    }
    const dr = namen('disk.').filter((n) => n.endsWith('.read'));
    const dw = namen('disk.').filter((n) => n.endsWith('.write'));
    if (dr.length) {
      out.push({ id: 'disk', name: t('res.disk'), reihen: [...dr.map((n) => ({ name: n.split('.')[1] + ' ' + t('res.lesen'), values: werte(n), farbe: '--kurve-io' })), ...dw.map((n) => ({ name: n.split('.')[1] + ' ' + t('res.schreiben'), values: werte(n), farbe: '--kurve-io-2', strich: '5 4' }))], format: (v) => rate(v), zahl: rate(spitze(werte(dw[0] || dr[0]))).split(' ')[0], einheit: rate(spitze(werte(dw[0] || dr[0]))).split(' ')[1], neben: t('res.spitzeW') });
    }
    const temps = namen('temp.');
    if (temps.length) {
      const c = werte('temp.cpu');
      out.push({ id: 'temp', name: t('res.temp'), reihen: temps.map((n, i) => ({ name: n === 'temp.cpu' ? t('dash.cpu') : n.split('.')[1], values: werte(n), farbe: '--kurve-temp', strich: i ? '5 4' : null, flaeche: false })), max: 90, grenze: 75, format: (v) => num(v) + ' °C', zahl: num(spitze(c.length ? c : werte(temps[0]))), einheit: '°C', neben: t('res.spitzeT') });
    }
    if (ser.fan) out.push({ id: 'fan', name: t('hw.fan'), reihen: [{ name: t('hw.fan'), values: werte('fan'), farbe: '--kurve-fan' }], max: 100, format: (v) => num(v) + ' %', zahl: num(schnitt(werte('fan'))), einheit: '%', neben: t('res.schnitt') });
    return out;
  });
</script>

<div class="alt">
  {#if fehler && !daten}
    <ErrorState title={t('res.fehler')} detail={fehler.message} />
  {:else if !daten}
    <Loading rows={6} />
  {:else}
    {#if !tafeln.length || !zeiten.length}
      <EmptyState icon="activity" title={t('res.leer')} detail={t('res.leer.d')} />
    {/if}
    <div class="tafeln" class:laedt>
      {#each tafeln as k (k.id)}
        <section class="gruppe tafel" aria-labelledby={'r-' + k.id}>
          <div class="kopf">
            <h2 id={'r-' + k.id} class="abschnittstitel">{k.name}</h2>
            <span class="messwert">{k.zahl}<span class="einheit">{k.einheit}</span></span>
            <span class="neben">{k.neben}</span>
          </div>
          <Verlaufskurve {zeiten} reihen={k.reihen} max={k.max} format={k.format} grenze={k.grenze} label={k.name} />
          {#if k.reihen.length > 1}
            <div class="legende">
              {#each k.reihen as r, i (i)}<span><i style:background={`var(${r.farbe})`}></i>{r.name}</span>{/each}
            </div>
          {/if}
        </section>
      {/each}
    </div>
    <p class="leise small">{t('res.fuss', { s: Math.round((daten.resolution || 60) / 60) })}</p>
  {/if}
</div>

<style>
  .tafeln {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: var(--a-5);
    transition: opacity var(--bew-mittel);
  }
  .tafeln.laedt {
    opacity: 0.6;
  }
  .tafel {
    padding: var(--a-5) var(--a-5) var(--a-4);
    display: grid;
    gap: var(--a-3);
  }
  .kopf {
    display: flex;
    align-items: baseline;
    gap: var(--a-3);
    flex-wrap: wrap;
  }
  .kopf .messwert {
    margin-left: auto;
    font-size: 1.75rem;
  }
  .kopf .neben {
    flex-basis: 100%;
    font-size: var(--t-sm);
    color: var(--text-3);
    text-align: right;
    margin-top: -6px;
  }
  .legende {
    display: flex;
    gap: var(--a-5);
    font-size: var(--t-sm);
    color: var(--text-2);
  }
  .legende span {
    display: inline-flex;
    align-items: center;
    gap: 8px;
  }
  .legende i {
    width: 14px;
    height: 3px;
    border-radius: 2px;
  }
  @container (max-width: 1100px) {
    .tafeln {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
