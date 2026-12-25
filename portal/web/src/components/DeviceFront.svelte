<script>
  // Front view of the NAS as a drawing. The four lights and the trays show
  // the live state reported by ds218plus-hw; each tray links to the storage
  // page. With `einschalten` the lights come on like at power-up.
  import { t } from '../lib/i18n.svelte.js';
  import { temp } from '../lib/format.js';

  let { hardware = null, disks = [], lanUp = true, scale = null, width = 216, model = 'DS218+', einschalten = false } = $props();

  const breite = $derived(scale ? Math.round(scale * 120) : width);
  const st = $derived(hardware?.state || null);
  const bayState = (n) => (st ? st.bays?.[String(n)] || 'off' : 'unknown');
  const statusLed = $derived(!hardware?.available || !st ? 'aus' : hardware.stale || st.status === 'warn' ? 'warn' : 'ok');

  function diskOf(n) {
    return disks.find((d) => d.bay === n) || null;
  }
  function bayTemp(n) {
    if (!st) return diskOf(n)?.temp ?? null;
    return st.disk_temps?.['ata' + n] ?? diskOf(n)?.temp ?? null;
  }
  function ledClass(s) {
    return { green: 'ok', dark: 'ok flackern', orange: 'warn', off: 'aus', unknown: 'aus' }[s] || 'aus';
  }
  function belegt(n) {
    const s = bayState(n);
    return s !== 'off' && s !== 'unknown' ? true : !!diskOf(n);
  }
  function bayLabel(n) {
    const s = bayState(n);
    const d = diskOf(n);
    const parts = [t('bay.label', { n }), t('bay.' + (s === 'unknown' ? 'off' : s))];
    if (d?.model) parts.push(d.model);
    const tt = bayTemp(n);
    if (tt != null && s !== 'off') parts.push(temp(tt));
    return parts.join(', ');
  }
  const leds = $derived([
    ['status', 'STATUS', statusLed],
    ['lan', 'LAN', lanUp ? 'ok' : 'aus'],
    ['disk1', 'DISK 1', ledClass(bayState(1))],
    ['disk2', 'DISK 2', ledClass(bayState(2))],
  ]);
  const schlitze = Array.from({ length: 22 }, (_, i) => 44 + i * 8.4);
</script>

<figure class="geraet" class:einschalten style:width={breite + 'px'} aria-label={t('device.label', { m: model })}>
  <svg viewBox="0 0 204 300" role="img" aria-label={leds.map(([, n, z]) => `${n} ${t('led.' + z.split(' ')[0])}`).join(', ')}>
    <defs>
      <linearGradient id="gf-gehaeuse" x1="0" y1="0" x2=".35" y2="1">
        <stop offset="0" stop-color="#30353b" /><stop offset=".55" stop-color="#1c1f23" /><stop offset="1" stop-color="#15171a" />
      </linearGradient>
      <linearGradient id="gf-schacht" x1="0" y1="0" x2="0" y2="1">
        <stop offset="0" stop-color="#25292e" /><stop offset="1" stop-color="#1a1d20" />
      </linearGradient>
      <radialGradient id="gf-taster" cx=".5" cy=".35" r=".7">
        <stop offset="0" stop-color="#2d3238" /><stop offset="1" stop-color="#121416" />
      </radialGradient>
    </defs>
    <rect x="2" y="2" width="200" height="296" rx="16" fill="url(#gf-gehaeuse)" />
    <rect class="rand" x="2.5" y="2.5" width="199" height="295" rx="15.5" fill="none" />
    <path d="M18 3h168" stroke="rgba(255,255,255,.14)" />
    {#each leds as [id, name, z], i (id)}
      <g class="g-led {z}" data-led={id}><rect x="21" y={34 + i * 36} width="18" height="6.5" rx="3.25" /></g>
      <text x="30" y={51 + i * 36} text-anchor="middle">{name}</text>
    {/each}
    <rect x="19" y="214" width="22" height="9" rx="2" fill="#0c0d0f" stroke="#3a3f45" stroke-width=".8" />
    <rect x="23" y="217" width="14" height="3" rx="1" fill="#2f5fd0" opacity=".8" />
    <circle cx="30" cy="262" r="12.5" fill="url(#gf-taster)" stroke="#0b0c0e" />
    <circle class="ring" cx="30" cy="262" r="7.6" />
    {#each [1, 2] as n (n)}
      {@const x = n === 1 ? 66 : 134}
      {@const voll = belegt(n)}
      <a class="g-schacht" href={`/storage#bay-${n}`} aria-label={bayLabel(n)}>
        <rect class="schacht" class:leer={!voll} {x} y="14" width="60" height="272" rx="7" />
        <text x={x + 9} y="32" class="nr">{n}</text>
        {#each schlitze as y (y)}<rect x={x + 11} {y} width="38" height="3.2" rx="1.6" class="schlitz" opacity={voll ? 1 : 0.55} />{/each}
        <rect x={x + 8} y="244" width="44" height="30" rx="5" class="riegel" />
        <text x={x + 30} y="263.5" text-anchor="middle" class="riegel-text">{voll ? (bayTemp(n) != null ? temp(bayTemp(n)) : '') : t('bay.off')}</text>
      </a>
    {/each}
  </svg>
</figure>

<style>
  .geraet {
    position: relative;
    margin: 0;
    flex: none;
  }
  .geraet::after {
    content: '';
    position: absolute;
    left: 8%;
    right: 8%;
    bottom: -14px;
    height: 22px;
    border-radius: 50%;
    background: radial-gradient(closest-side, rgba(0, 0, 0, 0.32), transparent);
    z-index: -1;
  }
  :global(:root[data-theme='dark']) .geraet::after {
    background: radial-gradient(closest-side, rgba(0, 0, 0, 0.7), transparent);
  }
  svg {
    display: block;
    width: 100%;
    height: auto;
    overflow: visible;
  }
  .rand {
    stroke: rgba(255, 255, 255, 0.09);
  }
  :global(:root[data-theme='dark']) .rand {
    stroke: rgba(255, 255, 255, 0.16);
  }
  text {
    font-family: var(--schrift);
    font-stretch: 76%;
    font-weight: 600;
    font-size: 7.4px;
    letter-spacing: 0.09em;
    fill: #8d959d;
  }
  .nr {
    font-size: 9px;
    fill: #6d757d;
    letter-spacing: 0;
  }
  .schacht {
    fill: url(#gf-schacht);
    stroke: #383d44;
    stroke-width: 0.8;
  }
  .schacht.leer {
    fill: #191b1e;
  }
  .schlitz {
    fill: #0d0e10;
  }
  .riegel {
    fill: #2a2e33;
    stroke: #3b4047;
    stroke-width: 0.8;
  }
  .riegel-text {
    font-size: 9px;
    font-stretch: 78%;
    letter-spacing: 0.02em;
    fill: #b9c0c7;
    font-variant-numeric: tabular-nums;
  }
  .g-schacht:hover .schacht,
  .g-schacht:focus-visible .schacht {
    stroke: #8fa9ff;
    stroke-width: 1.4;
  }
  .g-schacht:focus-visible {
    outline: none;
  }
  .g-led {
    --c: #383d43;
  }
  .g-led rect {
    fill: var(--c);
  }
  .g-led.ok {
    --c: var(--leuchte-gruen);
  }
  .g-led.warn {
    --c: var(--leuchte-bernstein);
  }
  .g-led.fehler {
    --c: var(--leuchte-rot);
  }
  .g-led:not(.aus) rect {
    filter: drop-shadow(0 0 2px var(--c)) drop-shadow(0 0 6px color-mix(in srgb, var(--c) 60%, transparent));
  }
  .ring {
    fill: none;
    stroke: var(--leuchte-blau);
    stroke-width: 2.4;
    filter: drop-shadow(0 0 3px var(--leuchte-blau));
  }
  @media (prefers-reduced-motion: no-preference) {
    .g-led.flackern {
      animation: led-flackern 1.1s steps(1, end) infinite;
    }
    .einschalten .ring {
      animation: an-ring 500ms var(--kurve-aus) both;
    }
    .einschalten [data-led='status'] {
      animation: an-status 900ms steps(1, end) 260ms both;
    }
    .einschalten [data-led='lan'] {
      animation: an-led 260ms var(--kurve-leuchte) 720ms both;
    }
    .einschalten [data-led='disk1'] {
      animation: an-led 260ms var(--kurve-leuchte) 860ms both;
    }
    .einschalten [data-led='disk1'].flackern {
      animation:
        an-led 260ms var(--kurve-leuchte) 860ms both,
        led-flackern 1.1s steps(1, end) 1.2s infinite;
    }
  }
  @keyframes an-ring {
    from {
      opacity: 0;
    }
  }
  @keyframes an-led {
    from {
      opacity: 0;
    }
  }
  @keyframes an-status {
    0% { opacity: 0; }
    15% { opacity: 1; }
    30% { opacity: 0.15; }
    45% { opacity: 1; }
    60% { opacity: 0.15; }
    75%, 100% { opacity: 1; }
  }
</style>
