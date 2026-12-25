<script>
  // One share: the points in time, newest first, each with what changed since the one before.
  import Icon from './Icon.svelte';
  import ChangeDetail from './ChangeDetail.svelte';
  import { api } from '../lib/api.js';
  import { toast } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { relTime, num } from '../lib/format.js';
  import { tz } from '../lib/texte-zeitreise.js';
  import { whenText, exactTime, parts, barOf, netText, flagKnown } from '../lib/zeitreise.js';

  let { g, d, busy = false, onbrowse, onsnap, onreload } = $props();

  const FIRST = 12;
  let openName = $state('');
  let all = $state(false);
  let retrying = $state(false);

  const rows = $derived(g.snapshots || []);
  const shown = $derived(all ? rows : rows.slice(0, FIRST));
  const maxTotal = $derived(Math.max(0, ...rows.map((s) => (s.change?.created || 0) + (s.change?.modified || 0) + (s.change?.deleted || 0))));
  const ch = $derived(g.changes);
  const evaluating = $derived(ch && ch.computed < ch.total && ch.computed + ch.failed < ch.total);

  const flagsOf = (s) => (s.change?.flags || []).filter(flagKnown);
  const real = (c) => (c.created || 0) + (c.modified || 0) + (c.deleted || 0) + (c.renamed || 0) > 0;

  function toggle(s, i) {
    if (s.change?.state !== 'ready') return;
    openName = openName === s.name ? '' : s.name;
  }
  const previous = (i) => rows[i + 1];

  async function retry() {
    retrying = true;
    try {
      await api('/api/snapshots/changes/compute', { method: 'POST', body: { group: g.name } });
      onreload?.();
    } catch (e) {
      toast(e.message, 'error', 10000);
    } finally {
      retrying = false;
    }
  }

  // Piecewise time axis: the last day gets as much room as the half year behind it,
  // so the thinning of the retention becomes visible.
  const breaks = [0, 24, 336, 1440, 4400]; // hours: now, 1 d, 2 wk, 2 mo, 6 mo
  const stops = [0, 30, 60, 82, 100]; // percent
  function pos(unix) {
    const h = Math.max(0, (Date.now() / 1000 - unix) / 3600);
    for (let i = 1; i < breaks.length; i++) {
      if (h <= breaks[i]) return stops[i - 1] + ((h - breaks[i - 1]) / (breaks[i] - breaks[i - 1])) * (stops[i] - stops[i - 1]);
    }
    return 100;
  }
  const axis = [
    ['snap.now', 0],
    ['snap.axis.d', 30],
    ['snap.axis.w', 60],
    ['snap.axis.m', 82],
    ['snap.axis.end', 100],
  ];
</script>

<section class="group panel" class:stale={g.stale} aria-labelledby={'g-' + g.name}>
  <div class="g-head">
    <h2 id={'g-' + g.name}><Icon name="folder" size={18} />{g.name}</h2>
    {#if g.stale}<span class="badge warn" title={t('snap.stale.d', { h: d.max_age_hours })}>{t('snap.stale')}</span>{/if}
    <span class="spacer"></span>
    <span class="muted small">{tz('tz.group.sub', { n: num(g.count), t: relTime(g.newest) })}</span>
  </div>
  <div class="g-acts">
    <button class="btn small" type="button" onclick={() => onbrowse({ snapshot: g.snapshots[0].name, time: g.snapshots[0].time, start: '' })}><Icon name="folder" size={14} />{t('snap.browseNewest')}</button>
    <button class="btn small ghost" type="button" disabled={busy} onclick={() => onsnap(g.name)}><Icon name="camera" size={14} />{t('snap.takeNow')}</button>
  </div>
  {#if g.stale}<p class="small warn-text">{t('snap.stale.d', { h: d.max_age_hours })}</p>{/if}

  {#if evaluating}
    <p class="progress small" role="status">
      <progress max={ch.total} value={ch.computed} aria-label={tz('tz.group.progress', { done: ch.computed, total: ch.total })}></progress>
      <span>{tz('tz.group.progress', { done: ch.computed, total: ch.total })}</span>
    </p>
  {/if}
  {#if ch?.failed}
    <p class="small warn-text">
      <Icon name="warn" size={14} />{tz('tz.group.failed', { n: ch.failed })}
      <button class="btn small ghost" type="button" disabled={retrying} onclick={retry}>{tz('tz.group.retry')}</button>
    </p>
  {/if}

  <ol class="rows">
    {#each shown as s, i (s.name)}
      {@const c = s.change}
      {@const fl = flagsOf(s)}
      {@const bar = c?.state === 'ready' ? barOf(c, maxTotal) : null}
      {@const isOpen = openName === s.name}
      <li class="row" class:flagged={fl.length > 0} class:open={isOpen}>
        <div class="line">
          <button
            type="button"
            class="main"
            aria-expanded={c?.state === 'ready' ? isOpen : undefined}
            aria-controls={c?.state === 'ready' ? 'd-' + s.name : undefined}
            aria-disabled={c?.state !== 'ready'}
            onclick={() => toggle(s, i)}
          >
            <span class="chev" class:turn={isOpen} class:dim={c?.state !== 'ready'}><Icon name="chevron" size={16} /></span>
            <span class="when">
              <strong>{whenText(s.time)}</strong>
              <span class="abs small muted">{exactTime(s.time)} · {relTime(s.time)}</span>
            </span>
            <span class="sum">
              {#if !c}
                <span class="muted small">{tz('tz.row.noinfo')}</span>
              {:else if c.state === 'oldest'}
                <span class="muted small">{tz('tz.row.oldest')}</span>
              {:else if c.state === 'failed'}
                <span class="small warn-text"><Icon name="warn" size={13} /> {tz('tz.row.failed')}</span>
              {:else if c.state === 'running'}
                <span class="muted small pulse">{tz('tz.row.pending')}</span>
              {:else if c.state === 'pending'}
                <span class="muted small">{tz('tz.row.waiting')}</span>
              {:else}
                {#if real(c)}
                  <span class="chips">
                    {#each parts(c, { partial: c.partial, bytes: { removed: c.removed } }) as p (p.kind)}
                      <span class="pchip {p.kind}"><Icon name={p.icon} size={12} />{p.text}</span>
                    {/each}
                    {#if netText({ bytes: { delta: c.added - c.removed } })}<span class="net small muted">{netText({ bytes: { delta: c.added - c.removed } })}</span>{/if}
                  </span>
                {:else}
                  <span class="none small">
                    <Icon name="ok" size={13} />
                    {c.metadata_only ? tz('tz.row.nochange.meta', { n: num(c.metadata_only) }) : tz('tz.row.nochange')}
                  </span>
                {/if}
                {#each fl as f (f)}
                  <span class="warnchip"><Icon name="warn" size={13} />{tz('tz.flag.' + f)}</span>
                {/each}
              {/if}
            </span>
            {#if bar}
              <span class="bar" aria-hidden="true">
                <span class="seg created" style:width={bar.created + '%'}></span><span class="seg modified" style:width={bar.modified + '%'}></span><span class="seg deleted" style:width={bar.deleted + '%'}></span>
              </span>
            {/if}
          </button>
          <button class="btn ghost small ord" type="button" onclick={() => onbrowse({ snapshot: s.name, time: s.time, start: '' })} aria-label={t('snapb.title', { s: s.name })} title={t('snapb.title', { s: s.name })}>
            <Icon name="folder" size={14} />
          </button>
        </div>
        {#if isOpen && previous(i)}
          <div id={'d-' + s.name}>
            <ChangeDetail
              group={g.name}
              to={s.name}
              from={previous(i).name}
              fromTime={previous(i).time}
              toTime={s.time}
              {onbrowse}
            />
          </div>
        {/if}
      </li>
    {/each}
  </ol>
  {#if rows.length > FIRST}
    <button class="btn small ghost" type="button" onclick={() => (all = !all)}>{all ? tz('tz.showLess') : tz('tz.showAll', { n: rows.length })}</button>
  {/if}

  <details class="axis-box">
    <summary class="small">{tz('tz.group.timeline')}</summary>
    <div class="timeline" role="img" aria-label={t('snap.timeline', { g: g.name, n: g.count, t: relTime(g.newest) })}>
      <div class="track">
        {#each g.snapshots as s, i (s.name)}
          <span class="tick" class:first={i === 0} style:left={`${pos(s.time)}%`}></span>
        {/each}
      </div>
      <div class="axis" aria-hidden="true">
        {#each axis as [k, p] (k)}<span style:left={`${p}%`}>{t(k)}</span>{/each}
      </div>
    </div>
  </details>
</section>

<style>
  .group {
    display: grid;
    gap: var(--sp-2);
    align-content: start;
  }
  .group.stale {
    border-color: color-mix(in srgb, var(--warn) 50%, var(--line));
  }
  .g-head {
    display: flex;
    align-items: center;
    gap: var(--sp-2);
    flex-wrap: wrap;
  }
  .g-head h2 {
    display: flex;
    align-items: center;
    gap: var(--sp-2);
    font-size: var(--fs-md);
  }
  .g-head h2 :global(svg) {
    color: var(--accent);
  }
  .g-acts {
    display: flex;
    gap: var(--sp-2);
    flex-wrap: wrap;
  }
  .warn-text {
    color: var(--warn);
    display: flex;
    align-items: center;
    gap: var(--sp-2);
    flex-wrap: wrap;
    margin: 0;
  }
  .progress {
    display: flex;
    align-items: center;
    gap: var(--sp-3);
    margin: 0;
    color: var(--muted);
  }
  progress {
    width: 9em;
    height: 8px;
    accent-color: var(--taste);
  }
  .rows {
    list-style: none;
    margin: 0;
    padding: 0;
    border: 1px solid var(--linie);
    border-radius: 10px;
    overflow: hidden;
    background: var(--flaeche);
  }
  .row {
    border-bottom: 1px solid var(--linie);
  }
  .row:last-child {
    border-bottom: 0;
  }
  .row.flagged {
    background: color-mix(in srgb, var(--warn-weich) 70%, var(--flaeche));
    box-shadow: inset 4px 0 0 var(--warn-text);
  }
  .row.open {
    background: var(--flaeche-2);
  }
  .line {
    display: flex;
    align-items: stretch;
  }
  .main {
    flex: 1;
    min-width: 0;
    display: grid;
    grid-template-columns: 1.4em 12.5em minmax(0, 1fr) 5.5em;
    gap: var(--sp-3);
    align-items: center;
    min-height: 52px;
    padding: 6px var(--sp-3);
    border: 0;
    background: none;
    color: inherit;
    font: inherit;
    text-align: left;
    cursor: pointer;
  }
  .main[aria-disabled='true'] {
    cursor: default;
  }
  .main:hover:not([aria-disabled='true']) {
    background: color-mix(in srgb, var(--taste) 6%, transparent);
  }
  .main:focus-visible,
  .ord:focus-visible {
    outline: 2px solid var(--focus);
    outline-offset: -2px;
  }
  .ord {
    align-self: center;
    margin-right: var(--sp-2);
  }
  .chev {
    display: inline-grid;
    transition: transform 0.15s;
  }
  .chev.turn {
    transform: rotate(90deg);
  }
  .chev.dim {
    opacity: 0.25;
  }
  .when {
    display: grid;
  }
  .abs {
    white-space: nowrap;
  }
  .sum {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--sp-1) var(--sp-2);
    min-width: 0;
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: var(--sp-1);
    align-items: center;
  }
  .pchip {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    height: 24px;
    padding: 0 9px;
    border-radius: 999px;
    background: var(--flaeche-3);
    font-size: var(--fs-sm);
    font-weight: 560;
    white-space: nowrap;
  }
  .pchip.created :global(svg) {
    color: var(--ok-text);
  }
  .pchip.modified :global(svg) {
    color: var(--taste);
  }
  .pchip.deleted :global(svg) {
    color: var(--fehler-text);
  }
  .none {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    color: var(--text-2);
  }
  .none :global(svg) {
    color: var(--ok-text);
  }
  .warnchip {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    padding: 2px 9px;
    border-radius: 999px;
    background: var(--warn-weich);
    color: var(--warn-text);
    border: 1px solid color-mix(in srgb, var(--warn-text) 40%, transparent);
    font-size: var(--fs-sm);
    font-weight: 650;
  }
  .bar {
    display: flex;
    height: 8px;
    border-radius: 4px;
    overflow: hidden;
    background: var(--flaeche-3);
  }
  .seg.created {
    background: var(--ok-text);
  }
  .seg.modified {
    background: var(--taste);
  }
  .seg.deleted {
    background: var(--fehler-text);
  }
  .bar {
    justify-self: stretch;
    width: auto;
  }
  .pulse {
    animation: pulse 1.6s ease-in-out infinite;
  }
  @keyframes pulse {
    50% {
      opacity: 0.45;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .pulse {
      animation: none;
    }
    .chev {
      transition: none;
    }
  }
  .axis-box summary {
    cursor: pointer;
    color: var(--accent);
  }
  .timeline {
    margin: var(--sp-3) 4px var(--sp-2);
  }
  .track {
    position: relative;
    height: 22px;
    border-bottom: 1px solid var(--line-strong);
  }
  .tick {
    position: absolute;
    bottom: 0;
    width: 2px;
    height: 14px;
    margin-left: -1px;
    border-radius: 1px;
    background: var(--accent);
    opacity: 0.75;
  }
  .tick.first {
    height: 22px;
    opacity: 1;
  }
  .stale .tick {
    background: var(--warn);
  }
  .axis {
    position: relative;
    height: 1.4em;
    font-size: var(--fs-xs);
    color: var(--muted);
  }
  .axis span {
    position: absolute;
    top: 2px;
    transform: translateX(-50%);
    white-space: nowrap;
  }
  .axis span:first-child {
    transform: none;
  }
  .axis span:last-child {
    transform: translateX(-100%);
  }
  @container (max-width: 700px) {
    .main {
      grid-template-columns: 1.4em minmax(0, 1fr);
      grid-template-areas:
        'chev when'
        '. sum'
        '. bar';
      row-gap: 4px;
    }
    .chev {
      grid-area: chev;
    }
    .when {
      grid-area: when;
    }
    .sum {
      grid-area: sum;
    }
    .bar {
      grid-area: bar;
      width: 60%;
    }
  }
</style>
