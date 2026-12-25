<script>
  // The compartments of the retention policy ("24h 14d 8w 6m"): one slot per
  // kept snapshot, filled where one exists. Shows at a glance what is there
  // and what is still filling up.
  import { t, locale } from '../lib/i18n.svelte.js';

  let { zeiten = [], aufbewahrung = '24h 14d 8w 6m' } = $props();

  const H = 3600;
  const stufen = $derived.by(() => {
    const anzahl = { h: 24, d: 14, w: 8, m: 6 };
    for (const teil of (aufbewahrung || '').split(/\s+/)) {
      const m = teil.match(/^(\d+)([hdwm])$/);
      if (m) anzahl[m[2]] = +m[1];
    }
    const jetzt = Date.now() / 1000;
    const out = [];
    let start = 0; // hours ago where this compartment begins
    for (const [k, laenge, name] of [['m', 30 * 24, 'fach.m'], ['w', 7 * 24, 'fach.w'], ['d', 24, 'fach.d'], ['h', 1, 'fach.h']].reverse()) {
      const n = anzahl[k];
      const plaetze = [];
      for (let i = 0; i < n; i++) {
        const bis = jetzt - (start + i * laenge) * H;
        const von = bis - laenge * H;
        const treffer = zeiten.filter((z) => z > von && z <= bis);
        plaetze.unshift({ voll: treffer.length > 0, zeit: treffer.length ? Math.max(...treffer) : 0 });
      }
      out.unshift({ k, name, n, plaetze, voll: plaetze.filter((p) => p.voll).length });
      start += n * laenge;
    }
    return out;
  });
  const fmt = (z) => new Date(z * 1000).toLocaleString(locale(), { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
</script>

<div class="faecher" style:grid-template-columns={stufen.map((s) => s.n + 'fr').join(' ')}>
  {#each stufen as s (s.k)}
    <div class="fach" class:fuellt={!s.voll}>
      <div class="kopf"><b>{t(s.name, { n: s.n })}</b><span class="num">{t('fach.von', { v: s.voll, n: s.n })}</span></div>
      <div class="plaetze" style:grid-template-columns={`repeat(${s.n}, 1fr)`} aria-hidden="true">
        {#each s.plaetze as p, i (i)}
          <span class="platz" class:voll={p.voll} title={p.voll ? fmt(p.zeit) : ''}></span>
        {/each}
      </div>
    </div>
  {/each}
</div>

<style>
  .faecher {
    display: grid;
    gap: var(--a-3);
    align-items: end;
  }
  .fach {
    display: grid;
    gap: 10px;
    min-width: 0;
  }
  .kopf {
    display: flex;
    justify-content: space-between;
    gap: 8px;
    font-size: var(--t-sm);
    white-space: nowrap;
  }
  .kopf b {
    font-weight: 620;
  }
  .kopf span {
    color: var(--text-3);
  }
  .plaetze {
    display: grid;
    gap: 4px;
    align-items: center;
    height: 44px;
    padding: 0 8px;
    border-radius: 12px;
    background: var(--flaeche-2);
    border: 1px solid var(--linie);
  }
  .fuellt .plaetze {
    background:
      repeating-linear-gradient(135deg, transparent 0 6px, color-mix(in srgb, var(--flaeche-3) 70%, transparent) 6px 7px),
      var(--flaeche-2);
  }
  .platz {
    justify-self: center;
    width: 100%;
    max-width: 12px;
    height: 22px;
    border-radius: 6px;
    box-shadow: inset 0 0 0 1.5px var(--linie-2);
  }
  .platz.voll {
    --c: var(--leuchte-gruen);
    background: var(--c);
    box-shadow:
      0 0 0 1px var(--leuchte-ring) inset,
      0 0 0 3px color-mix(in srgb, var(--c) calc(var(--leuchte-hof) * 100%), transparent);
  }
  @container (max-width: 1023px) {
    .faecher {
      grid-template-columns: 1fr !important;
    }
    .fach:nth-child(1) {
      order: 4;
    }
    .fach:nth-child(2) {
      order: 3;
    }
    .fach:nth-child(3) {
      order: 2;
    }
    .fach:nth-child(4) {
      order: 1;
    }
    .plaetze {
      gap: 3px;
      padding: 0 6px;
    }
  }
</style>
