<script>
  // A desktop widget. Drag anywhere on it to move (snaps to 8 px); the ×
  // removes it. Data comes from the live stream and the shared „Lage“.
  import Icon from '../components/Icon.svelte';
  import { live } from '../lib/live.svelte.js';
  import { lage, meldungen } from '../lib/lage.svelte.js';
  import { navigate } from '../lib/router.svelte.js';
  import { locale } from '../lib/i18n.svelte.js';
  import { bytes, rate, duration, relTime } from '../lib/format.js';
  import { widgetWeg, speichern, WIDGET_BREITE, TASKLEISTE } from './desktop.svelte.js';
  import { td } from './texte.js';

  let { w, x = w.x, y = w.y, onhoehe } = $props();
  let hoehe = $state(0);
  $effect(() => onhoehe?.(w.id, hoehe));

  // ---------------------------------------------------------- drag
  let zug = null;
  let gezogen = $state(false);
  function start(e) {
    if (e.button !== 0 || e.target.closest('button, a')) return;
    zug = { sx: e.clientX, sy: e.clientY, x, y };
    gezogen = false;
    e.currentTarget.setPointerCapture(e.pointerId);
  }
  function bewegen(e) {
    if (!zug) return;
    const dx = e.clientX - zug.sx;
    const dy = e.clientY - zug.sy;
    if (!gezogen && Math.abs(dx) + Math.abs(dy) < 5) return;
    gezogen = true;
    w.x = Math.round(Math.max(0, Math.min(innerWidth - WIDGET_BREITE, zug.x + dx)) / 8) * 8;
    w.y = Math.round(Math.max(0, Math.min(innerHeight - TASKLEISTE - 60, zug.y + dy)) / 8) * 8;
  }
  function ende() {
    if (zug && gezogen) speichern();
    zug = null;
  }
  function tasten(e) {
    const s = e.shiftKey ? 64 : 8;
    const d = { ArrowLeft: [-s, 0], ArrowRight: [s, 0], ArrowUp: [0, -s], ArrowDown: [0, s] }[e.key];
    if (!d || e.target !== e.currentTarget) return;
    e.preventDefault();
    w.x = Math.max(0, Math.min(innerWidth - WIDGET_BREITE, w.x + d[0]));
    w.y = Math.max(0, w.y + d[1]);
    speichern();
  }

  // ---------------------------------------------------------- data
  let jetzt = $state(new Date());
  $effect(() => {
    if (w.typ !== 'clock') return;
    const iv = setInterval(() => (jetzt = new Date()), 10_000);
    return () => clearInterval(iv);
  });
  const s = $derived(live.sample);
  const info = $derived(live.system?.info);
  const cpu = $derived(s?.cpu ?? info?.cpu ?? null);
  const memAnteil = $derived(s ? (s.mem_used / s.mem_total) * 100 : info ? (info.mem.used / info.mem.total) * 100 : null);
  const hw = $derived(live.hardware?.state);

  function linie(werte, max = 100) {
    const v = werte.slice(-60);
    if (v.length < 2) return '';
    const m = Math.max(max, ...v);
    return v.map((x, i) => `${(i / (v.length - 1)) * 100},${30 - (x / m) * 28}`).join(' ');
  }

  const dateisysteme = $derived(
    (lage.storage?.filesystems || [])
      .filter((x) => x.size > 1e9 && !/^\/(boot|efi|run|snap)/.test(x.mount))
      .sort((a, b) => b.size - a.size)
      .slice(0, 3),
  );
  const dienste = $derived(lage.services?.services || []);
  const ausgefallen = $derived(dienste.filter((d) => d.active === 'failed'));
  const container = $derived(lage.containers?.containers || []);
  const laufend = $derived(container.filter((c) => c.state === 'running').length);
  const mel = $derived(meldungen());
  const netz = $derived.by(() => {
    const h = live.history;
    return { rx: h.rx.at(-1) ?? 0, tx: h.tx.at(-1) ?? 0, rxL: linie(h.rx, 1), txL: linie(h.tx, 1) };
  });
  const sich = $derived(lage.sicherung);
  const jobs = $derived(lage.chronik?.jobs || []);
  const jobLed = (a) => (a.state === 'running' ? 'blau pulsieren' : a.state === 'error' ? 'fehler' : a.last_success ? 'ok' : 'warn');
  const jobText = (a) => {
    const z = a.destination?.name || a.destination?.target || '?';
    if (a.state === 'running') return td('w.sichert', { z, p: a.current?.source_no ? td('w.quelle', { n: a.current.source_no, m: a.current.sources }) : '' });
    if (a.state === 'error') return td('w.fehlgeschlagen', { z });
    return a.last_success ? td('w.gesichert', { z, t: relTime(a.last_success) }) : td('w.nochNie', { z });
  };

  const titel = $derived(td('w.' + w.typ));
  const ziel = { system: '/resources', hardware: '/hardware', storage: '/storage', services: '/system', containers: '/containers', notices: '/notifications', network: '/network', backup: '/backup' };
</script>

<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions (Verschieben mit Maus oder Pfeiltasten) -->
<section
  class="widget {w.typ}"
  style:left="{x}px"
  style:top="{y}px"
  bind:clientHeight={hoehe}
  style:width="{WIDGET_BREITE}px"
  aria-label={titel}
  tabindex="0"
  title={td('w.verschieben', { w: titel })}
  onpointerdown={start}
  onpointermove={bewegen}
  onpointerup={ende}
  onpointercancel={ende}
  onkeydown={tasten}
>
  <button class="weg" type="button" onclick={() => widgetWeg(w.id)} aria-label={td('w.entfernen', { w: titel })}><Icon name="close" size={14} /></button>

  {#if w.typ === 'clock'}
    <p class="zeit num">{jetzt.toLocaleTimeString(locale(), { hour: '2-digit', minute: '2-digit' })}</p>
    <p class="datum">{jetzt.toLocaleDateString(locale(), { weekday: 'long', day: 'numeric', month: 'long' })}</p>
    {#if info}<p class="leise">{live.system?.title || info.hostname} · {duration(info.uptime)}</p>{/if}
  {:else}
    <header>
      <h3>{titel}</h3>
      {#if ziel[w.typ]}<button class="mehr" type="button" onclick={() => navigate(ziel[w.typ])} aria-label={td('menue.mehr', { a: titel })}><Icon name="chevron" size={15} /></button>{/if}
    </header>

    {#if w.typ === 'system'}
      <div class="paar">
        <div><span class="gross num">{cpu == null ? '–' : Math.round(cpu)}<small>%</small></span><span class="leise">{td('w.cpu')}</span></div>
        <div><span class="gross num">{memAnteil == null ? '–' : Math.round(memAnteil)}<small>%</small></span><span class="leise">{td('w.mem')}</span></div>
      </div>
      <svg class="spur" viewBox="0 0 100 30" preserveAspectRatio="none" aria-hidden="true"><polyline points={linie(live.history.cpu)} /></svg>
    {:else if w.typ === 'hardware'}
      {#if hw}
        <ul class="messwerte">
          {#if hw.cpu_temp != null}<li><span>CPU</span><b class="num">{Math.round(hw.cpu_temp)} °C</b></li>{/if}
          {#each Object.entries(hw.disk_temps || {}) as [k, v] (k)}<li><span>{k}</span><b class="num">{Math.round(v)} °C</b></li>{/each}
          {#if hw.fan_percent != null}<li><span><Icon name="fan" size={14} /></span><b class="num">{td('w.luefter', { p: hw.fan_percent })}</b></li>{/if}
        </ul>
      {:else}<p class="leise">{td('w.ohneDaten')}</p>{/if}
    {:else if w.typ === 'storage'}
      {#each dateisysteme as x (x.mount)}
        {@const p = (x.used / x.size) * 100}
        <div class="balken-zeile">
          <span class="mount" title={x.mount}>{x.mount.startsWith('/srv/dev-disk') ? '/volume1' : x.mount}</span><span class="leise num">{td('w.frei', { f: bytes(x.avail) })}</span>
          <span class="balken" class:warn={p >= 85}><span style:width="{p}%"></span></span>
        </div>
      {:else}<p class="leise">{td('w.ohneDaten')}</p>{/each}
    {:else if w.typ === 'services'}
      {#if ausgefallen.length}
        <p class="zeile"><span class="led fehler"></span>{td('w.fehler', { n: ausgefallen.length })}</p>
        <ul class="namen">{#each ausgefallen.slice(0, 4) as d (d.unit)}<li>{d.unit}</li>{/each}</ul>
      {:else if dienste.length}
        <p class="zeile"><span class="led ok"></span>{td('w.alleOk')}</p>
      {:else}<p class="leise">{td('w.ohneDaten')}</p>{/if}
    {:else if w.typ === 'containers'}
      <div class="paar">
        <div><span class="gross num">{laufend}</span><span class="leise">{td('w.laufen', { n: laufend })}</span></div>
        <div><span class="gross num">{container.length - laufend}</span><span class="leise">{td('w.gestoppt', { n: container.length - laufend })}</span></div>
      </div>
    {:else if w.typ === 'notices'}
      {#if mel.length}
        <ul class="namen">
          {#each mel.slice(0, 4) as m, i (i)}
            <li><span class="led {m.level === 'danger' ? 'fehler' : m.level === 'warn' ? 'warn' : 'ok'}"></span>{m.title}</li>
          {/each}
        </ul>
      {:else}<p class="zeile"><span class="led ok"></span>{td('w.keineMeldung')}</p>{/if}
    {:else if w.typ === 'network'}
      <div class="paar">
        <div><span class="mittel num">↓ {rate(netz.rx)}</span></div>
        <div><span class="mittel num">↑ {rate(netz.tx)}</span></div>
      </div>
      <svg class="spur" viewBox="0 0 100 30" preserveAspectRatio="none" aria-hidden="true"><polyline points={netz.rxL} /><polyline class="zwei" points={netz.txL} /></svg>
    {:else if w.typ === 'backup'}
      {#if sich}
        <ul class="namen">
          {#each sich.receive || [] as r (r.name)}
            <li><span class="led {r.present ? 'ok' : 'warn'}"></span>{td('w.empfang', { n: r.name })}{#if r.last_change}<span class="leise"> · {new Date(r.last_change * 1000).toLocaleDateString(locale())}</span>{/if}</li>
          {/each}
          {#each jobs as a (a.name)}
            <li><span class="led {jobLed(a)}"></span>{jobText(a)}</li>
          {:else}
            <li><span class="led {sich.send?.configured ? 'ok' : 'aus'}"></span>{td('w.senden')}{#if !sich.send?.configured}<span class="leise"> · {td('w.nichtEingerichtet')}</span>{/if}</li>
          {/each}
        </ul>
      {:else}<p class="leise">{td('w.ohneDaten')}</p>{/if}
    {/if}
  {/if}
</section>

<style>
  .widget {
    position: absolute;
    padding: 14px 16px 16px;
    border-radius: 16px;
    background: color-mix(in srgb, var(--flaeche) 86%, transparent);
    backdrop-filter: blur(14px) saturate(1.1);
    border: 1px solid color-mix(in srgb, var(--linie-2) 70%, transparent);
    box-shadow: var(--tiefe-1);
    color: var(--text);
    cursor: grab;
    user-select: none;
    touch-action: none;
  }
  .widget:active {
    cursor: grabbing;
  }
  .widget:focus-visible {
    outline: 2px solid var(--fokus-ring);
    outline-offset: 2px;
  }
  .weg {
    position: absolute;
    top: 8px;
    right: 8px;
    display: grid;
    place-items: center;
    width: 24px;
    height: 24px;
    border: 0;
    border-radius: 6px;
    background: var(--flaeche-3);
    color: var(--text-2);
    cursor: pointer;
    opacity: 0;
    transition: opacity var(--bew-kurz);
  }
  .widget:hover .weg,
  .widget:focus-within .weg {
    opacity: 1;
  }
  header {
    display: flex;
    align-items: center;
    gap: 6px;
    margin: 0 28px 10px 0;
  }
  h3 {
    flex: 1;
    margin: 0;
    font-size: var(--t-sm);
    font-weight: 620;
    color: var(--text-2);
  }
  .mehr {
    display: grid;
    place-items: center;
    width: 24px;
    height: 24px;
    border: 0;
    border-radius: 6px;
    background: none;
    color: var(--text-3);
    cursor: pointer;
  }
  .mehr:hover {
    background: var(--flaeche-3);
    color: var(--text);
  }
  .clock {
    padding-top: 10px;
  }
  .zeit {
    margin: 0;
    font-size: 3rem;
    line-height: 1;
    font-weight: 560;
    font-stretch: var(--breit);
    letter-spacing: -0.02em;
  }
  .datum {
    margin: 6px 0 2px;
    font-weight: 560;
  }
  .leise {
    color: var(--text-3);
    font-size: var(--t-sm);
  }
  p.leise {
    margin: 0;
  }
  .paar {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 12px;
  }
  .paar > div {
    display: grid;
  }
  .gross {
    font-size: 2rem;
    font-weight: 580;
    font-stretch: var(--breit);
    line-height: 1.05;
  }
  .gross small {
    font-size: 0.55em;
    margin-left: 2px;
    color: var(--text-3);
  }
  .mittel {
    font-size: 1.15rem;
    font-weight: 580;
  }
  .spur {
    display: block;
    width: 100%;
    height: 34px;
    margin-top: 10px;
  }
  .spur polyline {
    fill: none;
    stroke: var(--kurve-1);
    stroke-width: 1.6;
    vector-effect: non-scaling-stroke;
  }
  .spur polyline.zwei {
    stroke: var(--text-3);
  }
  .messwerte,
  .namen {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 6px;
  }
  .messwerte li {
    display: flex;
    justify-content: space-between;
    color: var(--text-2);
  }
  .messwerte b {
    color: var(--text);
    font-weight: 600;
  }
  .namen li,
  .zeile {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 0;
    font-size: var(--t-sm);
    min-width: 0;
  }
  .namen li {
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
  }
  .led {
    flex: none;
  }
  .balken-zeile {
    display: grid;
    grid-template-columns: 1fr auto;
    gap: 4px 8px;
    margin-bottom: 10px;
    font-size: var(--t-sm);
  }
  .mount {
    font-weight: 560;
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
  }
  .balken {
    grid-column: 1 / -1;
    height: 6px;
    border-radius: 3px;
    background: var(--flaeche-3);
    overflow: hidden;
  }
  .balken span {
    display: block;
    height: 100%;
    background: var(--kurve-1);
    border-radius: 3px;
  }
  .balken.warn span {
    background: var(--leuchte-bernstein);
  }
</style>
