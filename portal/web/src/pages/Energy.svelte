<script>
  // Energy control centre: power now and over time, what it is made of, who
  // uses how much (estimate), disks, cost, energy profiles with trial and
  // roll-back, sleep schedules with the checks that would prevent them,
  // Wake-on-LAN, calibration with a plug meter, what the device supports.
  import PageHeader from '../components/PageHeader.svelte';
  import Icon from '../components/Icon.svelte';
  import Loading from '../components/Loading.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import Segmented from '../components/Segmented.svelte';
  import Dialog from '../components/Dialog.svelte';
  import Verlaufskurve from '../components/Verlaufskurve.svelte';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { toast, errorText } from '../lib/state.svelte.js';
  import { resource } from '../lib/resource.svelte.js';
  import { chronikDaten, punkteUrl } from '../lib/chronik.svelte.js';
  import { duration, num } from '../lib/format.js';
  import { te } from '../lib/texte-power.js';
  import { t } from '../lib/i18n.svelte.js';

  const r = resource('/api/power', { interval: 10_000 });
  const sch = resource('/api/power-schedules', { interval: 60_000 });
  const st = $derived(r.data);
  let busy = $state('');
  let problem = $state('');

  const when = (unix) => new Date(unix * 1000).toLocaleString();
  const money = (v) => new Intl.NumberFormat(undefined, { style: 'currency', currency: st?.cost?.currency || 'EUR' }).format(v ?? 0);
  const watts = (v, d = 1) => num(v ?? 0, d) + ' W';

  async function post(path, body, okText) {
    problem = '';
    busy = path;
    try {
      r.data = await api('/api/power/' + path, { method: 'POST', body });
      if (okText) toast(okText, 'ok');
      return true;
    } catch (e) {
      problem = errorText(e);
      toast(problem, 'error', 9000);
      return false;
    } finally {
      busy = '';
    }
  }

  // ---------------------------------------------------------------- history chart
  let range = $state('24h');
  const chart = chronikDaten(
    () => punkteUrl(['power.watts'], Math.floor(Date.now() / 1000) - (range === '24h' ? 86400 : 7 * 86400), 0),
    () => 120_000,
  );
  const kurve = $derived.by(() => {
    const pts = chart.data?.series?.['power.watts'];
    if (!pts?.length) return null;
    const zeiten = pts.map((p) => p[0]);
    const werte = pts.map((p) => p[1]);
    const spitze = Math.max(...pts.map((p) => p[2] ?? p[1]));
    const mittel = werte.reduce((s, v) => s + v, 0) / werte.length;
    return { zeiten, werte, mittel, spitze };
  });

  // ---------------------------------------------------------------- parts, consumers
  function partLabel(p) {
    if (p.id.startsWith('disk:')) return te('pw.part.disk', { n: p.id.slice(5) });
    return te('pw.part.' + p.id);
  }
  const totalParts = $derived(st?.estimate?.total_watts || 1);
  const maxCons = $derived(Math.max(0.01, ...(st?.consumers || []).map((c) => c.watts)));
  function consName(c) {
    if (c.kind === 'idle' || c.kind === 'system' || c.kind === 'other') return te('pw.cons.kind.' + c.kind);
    return c.name;
  }

  // ---------------------------------------------------------------- profiles
  const knobText = (k) => te('pw.knob.' + k);
  const whyText = (k) => te('pw.why.' + k);
  async function apply(p) {
    const trial = st.trial_minutes > 0;
    if (await confirm({ title: te('pw.prof.confirmTitle', { p: profLabel(p) }), detail: te('pw.prof.confirmDetail'), confirmLabel: te('pw.prof.confirmGo') })) {
      await post('profile', { profile: p.name, trial }, te('pw.prof.applied', { p: profLabel(p) }));
    }
  }
  async function reset() {
    if (await confirm({ title: te('pw.prof.resetTitle'), detail: te('pw.prof.resetDetail'), confirmLabel: te('pw.prof.resetGo'), danger: true })) {
      await post('profile/reset', {}, te('pw.prof.resetDone'));
    }
  }
  const profLabel = (p) => (p.builtin ? te('pw.prof.n.' + p.name) : p.label);
  const activeLabel = $derived(st?.profiles?.find((p) => p.name === st.profile.active) ? profLabel(st.profiles.find((p) => p.name === st.profile.active)) : st?.profile?.active || '');

  // ---------------------------------------------------------------- sleep
  let sleepOpen = $state(false);
  let nowOpen = $state(false);
  let neu = $state({ mode: 'suspend', calendar: 'Mon..Sun 23:30', wake: '06:30', label: '', ok: false });
  let preview = $state(null);
  let calError = $state('');
  let calTimer = 0;
  $effect(() => {
    const cal = neu.calendar;
    clearTimeout(calTimer);
    preview = null;
    calError = '';
    if (!sleepOpen || !cal.trim()) return;
    calTimer = setTimeout(async () => {
      try {
        preview = await api('/api/power-schedules/check', { method: 'POST', body: { calendar: cal.trim() } });
      } catch (e) {
        calError = errorText(e);
      }
    }, 400);
  });
  const sleepSchedules = $derived((sch.data?.schedules || []).filter((s) => s.action === 'sleep'));
  async function createSchedule(e) {
    e.preventDefault();
    if (await post('sleep-schedule', { mode: neu.mode, calendar: neu.calendar.trim(), wake: neu.wake, label: neu.label.trim(), confirm: neu.ok }, te('pw.sleep.created'))) {
      sleepOpen = false;
      neu.ok = false;
      sch.reload();
      r.reload();
    }
  }
  async function dropSchedule(s) {
    if (await confirm({ title: te('pw.sleep.deleteTitle'), detail: s.label || s.calendar, confirmLabel: te('pw.sleep.delete'), danger: true })) {
      try {
        await api(`/api/power-schedules/${encodeURIComponent(s.id)}/delete`, { method: 'POST', body: {} });
        toast(te('pw.sleep.deleted'));
        sch.reload();
        r.reload();
      } catch (e) {
        toast(errorText(e), 'error', 8000);
      }
    }
  }
  let nowForm = $state({ minutes: 480, force: false, mode: 'suspend' });
  async function sleepNow(e) {
    e.preventDefault();
    if (await post('sleep', { mode: nowForm.mode, wake_in_minutes: Number(nowForm.minutes), force: nowForm.force, confirm: true }, te('pw.sleep.now.started'))) nowOpen = false;
  }
  function blockerText(b) {
    const p = { n: b.name || '', r: b.reason };
    if (b.kind === 'rtc' || b.kind === 'mode') p.r = whyText(b.reason);
    return te('pw.blk.' + b.kind, p);
  }

  // ---------------------------------------------------------------- wake-on-lan, calibration
  let mac = $state('');
  let bcast = $state('');
  let meter = $state('');
  async function wake(peer) {
    await post('wake', { peer }, te('pw.wol.sent', { n: peer }));
  }
  async function wakeMac(e) {
    e.preventDefault();
    if (await post('wake', { mac: mac.trim(), broadcast: bcast.trim() }, te('pw.wol.sent', { n: mac.trim() }))) mac = '';
  }
  async function calibrate(e) {
    e.preventDefault();
    if (await post('calibrate', { watts: Number(String(meter).replace(',', '.')) }, te('pw.cal.done'))) meter = '';
  }
</script>

<PageHeader title={te('pw.title')} intro={te('pw.intro')}>
  <button class="btn small" type="button" onclick={() => r.reload()}><Icon name="refresh" size={15} />{te('pw.refresh')}</button>
</PageHeader>

{#if r.loading}
  <Loading />
{:else if r.error && !st}
  <ErrorState title={errorText(r.error)} onretry={() => r.reload()} />
{:else if st}
  {#if !st.enabled}
    <div class="hinweis warn" role="status" data-testid="power-off">
      <span class="led warn" aria-hidden="true"></span>
      <div><div class="titel">{te('pw.off.title')}</div><div class="text">{te('pw.off.text')}</div></div>
      <span></span>
    </div>
  {/if}
  {#if problem}<p class="problem" role="alert">{problem}</p>{/if}

  <!-- ============================================================ now -->
  <section class="abschnitt" aria-labelledby="pw-now" data-testid="power-now">
    <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="pw-now">{te('pw.now')}</h2></div>
    <div class="kacheln">
      <div class="panel gross">
        <div class="zahl" data-testid="power-watts">{num(st.estimate.total_watts, 1)}<span class="einheit">W</span></div>
        <span class="badge {st.estimate.accuracy === 'calibrated' ? 'ok' : 'info'}">{te('pw.acc.' + st.estimate.accuracy)}</span>
        <p class="leise small">{st.measurement.valid ? te('pw.window', { s: Math.round(st.measurement.window_seconds) }) : te('pw.noWindow')}</p>
        <p class="leise small">{te('pw.acc.help')}</p>
        {#if st.estimate.meter_idle_watts}<p class="leise small">{te('pw.meter', { m: num(st.estimate.meter_idle_watts, 1), e: num(st.estimate.total_watts, 1) })}</p>{/if}
      </div>
      <div class="panel">
        <h3 class="unter">{te('pw.cost')}</h3>
        <dl class="werte">
          <dt>{te('pw.cost.day')}</dt><dd>{money(st.cost.per_day)}</dd>
          <dt>{te('pw.cost.month')}</dt><dd>{money(st.cost.per_month)}</dd>
          <dt>{te('pw.cost.year')}</dt><dd>{money(st.cost.per_year)}</dd>
          <dt>{te('pw.cost.today')}</dt><dd>{te('pw.cost.todayText', { k: num(st.cost.today_kwh, 2), c: money(st.cost.today_cost), h: num(st.cost.today_hours, 1) })}</dd>
        </dl>
        <p class="leise small">{te('pw.cost.basis', { p: money(st.cost.price_kwh) })}{#if st.cost.co2_kg_year} {te('pw.cost.co2', { k: num(st.cost.co2_kg_year, 0), g: st.cost.co2_grams_per_kwh })}{/if}</p>
      </div>
      <div class="panel">
        <h3 class="unter">{te('pw.cpu')}</h3>
        <div class="zahl klein">{num(st.measurement.cpu_percent, 0)}<span class="einheit">%</span></div>
        <h3 class="unter">{te('pw.net')}</h3>
        <div class="zahl klein">{num(st.measurement.net_kbps, 0)}<span class="einheit">KiB/s</span></div>
      </div>
    </div>
  </section>

  <!-- ============================================================ chart -->
  <section class="abschnitt" aria-labelledby="pw-chart" data-testid="power-chart">
    <div class="abschnitt-kopf">
      <h2 class="abschnittstitel" id="pw-chart">{te('pw.chart')}</h2>
      <span class="rechts"><Segmented bind:value={range} label={te('pw.chart')} size="sm" options={[['24h', te('pw.chart.24h')], ['7d', te('pw.chart.7d')]]} /></span>
    </div>
    <div class="panel">
      {#if kurve}
        <Verlaufskurve zeiten={kurve.zeiten} reihen={[{ name: te('pw.title'), values: kurve.werte, farbe: '--kurve-1', flaeche: true }]} format={(v) => num(v, 1) + ' W'} label={te('pw.chart')} />
        <p class="leise small">{te('pw.chart.avg', { v: watts(kurve.mittel), m: watts(kurve.spitze) })}</p>
      {:else}
        <p class="leise">{te('pw.chart.none')}</p>
      {/if}
    </div>
  </section>

  <!-- ============================================================ parts -->
  <section class="abschnitt" aria-labelledby="pw-parts" data-testid="power-parts">
    <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="pw-parts">{te('pw.parts')}</h2></div>
    <div class="panel">
      <p class="leise small">{te('pw.parts.help')}</p>
      <ul class="balken">
        {#each st.estimate.parts as p (p.id)}
          <li>
            <span class="name">{partLabel(p)}</span>
            <span class="bahn"><span class="fuell {p.source}" style:width="{Math.max(1, (Math.abs(p.watts) / totalParts) * 100)}%"></span></span>
            <span class="num">{watts(p.watts, 2)}</span>
            <span class="leise small quelle">{te('pw.src.' + p.source)}</span>
          </li>
        {/each}
        <li class="summe"><span class="name">{te('pw.parts.total')}</span><span></span><span class="num">{watts(st.estimate.total_watts, 1)}</span><span></span></li>
      </ul>
    </div>
  </section>

  <!-- ============================================================ consumers -->
  <section class="abschnitt" aria-labelledby="pw-cons" data-testid="power-consumers">
    <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="pw-cons">{te('pw.cons')}</h2><span class="neben">{te('pw.window', { s: Math.round(st.measurement.window_seconds) })}</span></div>
    <div class="panel">
      <p class="leise small">{te('pw.cons.help')}</p>
      {#if !st.consumers.length}
        <p class="leise">{te('pw.cons.none')}</p>
      {:else}
        <ul class="balken">
          {#each st.consumers as c (c.id)}
            <li>
              <span class="name">{consName(c)}{#if c.group && c.group !== c.name}<span class="leise small"> ({c.group})</span>{/if}<span class="leise small block">{#if c.kind !== 'idle' && c.kind !== 'system' && c.kind !== 'other'}{te('pw.cons.kind.' + c.kind)}{/if}{#if c.cpu_percent}{c.kind !== 'idle' && c.kind !== 'system' && c.kind !== 'other' ? ' · ' : ''}{te('pw.cons.cpu', { c: num(c.cpu_percent, 1) })}{/if}</span></span>
              <span class="bahn"><span class="fuell schaetzung" style:width="{Math.max(1, (c.watts / maxCons) * 100)}%"></span></span>
              <span class="num">{watts(c.watts, 2)}</span>
              <span class="leise small quelle">{num(c.share, 0)} %</span>
            </li>
          {/each}
        </ul>
      {/if}
    </div>
  </section>

  <!-- ============================================================ disks -->
  <section class="abschnitt" aria-labelledby="pw-disks" data-testid="power-disks">
    <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="pw-disks">{te('pw.disks')}</h2></div>
    <div class="gruppe">
      {#each st.disks as d (d.name)}
        <div class="zeile">
          <span class="led {d.state === 'standby' || d.state === 'sleep' ? 'ok' : d.state === 'active' ? 'aus' : 'warn'}" aria-hidden="true"></span>
          <span>
            <span class="titel">{d.name} <span class="leise small">{d.model || ''}</span></span>
            <span class="text block">
              {d.rotational ? te('pw.disk.hdd') : te('pw.disk.ssd')} ·
              {#if d.state === 'skipped'}{te('pw.disk.usb')}{:else}{d.state === 'active' && !d.rotational ? te('pw.disk.active.ssd') : te('pw.disk.' + d.state)}{#if d.reason && d.state !== 'skipped'} ({te('pw.disk.reason.' + d.reason)}){/if}{#if d.since_change > 0} {te('pw.disk.since', { d: duration(d.since_change) })}{/if}{/if}
              {#if d.standby_seconds_24h > 0} · {te('pw.disk.standby24', { d: duration(d.standby_seconds_24h) })}{/if}
            </span>
          </span>
          <span class="hinten num">{d.state === 'skipped' ? '' : watts(d.watts, 1)}</span>
        </div>
      {/each}
    </div>
    <p class="leise small">{te('pw.disks.help')}</p>
  </section>

  <!-- ============================================================ profiles -->
  <section class="abschnitt" aria-labelledby="pw-prof" data-testid="power-profiles">
    <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="pw-prof">{te('pw.prof')}</h2><span class="neben">{st.profile.active ? activeLabel + ' · ' + te('pw.prof.active') : te('pw.prof.none')}</span></div>
    <p class="leise small">{te('pw.prof.help', { m: st.trial_minutes })}</p>
    {#if st.profile.pending}
      <div class="hinweis warn" role="status" data-testid="power-trial">
        <span class="led warn" aria-hidden="true"></span>
        <div><div class="titel">{te('pw.prof.trial', { p: activeLabel, t: new Date(st.profile.pending_until * 1000).toLocaleTimeString() })}</div></div>
        <span class="knoepfe">
          <button class="btn primary small" type="button" disabled={!!busy} onclick={() => post('profile/confirm', {}, te('pw.prof.confirmed'))}>{te('pw.prof.confirm')}</button>
          <button class="btn small" type="button" disabled={!!busy} onclick={() => post('profile/revert', {}, te('pw.prof.reverted'))}>{te('pw.prof.revert')}</button>
        </span>
      </div>
    {/if}
    {#if st.profile.drift?.length}
      <div class="hinweis warn" role="status"><span class="led warn" aria-hidden="true"></span><div><div class="text">{te('pw.prof.drift', { k: st.profile.drift.map(knobText).join(', ') })}</div></div><span></span></div>
    {/if}
    <div class="karten">
      {#each st.profiles as p (p.name)}
        <div class="panel karte" class:aktiv={p.name === st.profile.active}>
          <div class="kopf">
            <h3 class="unter">{profLabel(p)}</h3>
            {#if p.name === st.profile.active}<span class="badge ok">{te('pw.prof.active')}</span>{/if}
            <span class="leise small">{p.builtin ? te('pw.prof.builtin') : te('pw.prof.custom')}</span>
          </div>
          <ul class="einstellungen">
            {#each p.settings as s (s.knob)}
              <li class:aus={!s.supported}>
                <span>{knobText(s.knob)}</span>
                <span class="num">{s.supported ? s.value : te('pw.prof.unsupported')}</span>
                {#if !s.supported && s.reason}<span class="leise small block">{whyText(s.reason)}</span>{/if}
              </li>
            {/each}
          </ul>
          <button class="btn {p.name === st.profile.active ? '' : 'primary'}" type="button" disabled={!st.enabled || !!busy || st.profile.pending} onclick={() => apply(p)}>{te('pw.prof.apply')}</button>
        </div>
      {/each}
    </div>
    <div class="knoepfe">
      <button class="btn" type="button" disabled={!st.enabled || !!busy || !st.profile.can_revert || st.profile.pending} onclick={() => post('profile/revert', {}, te('pw.prof.reverted'))}>{te('pw.prof.revert')}</button>
      <button class="btn" type="button" disabled={!st.enabled || !!busy} onclick={reset}>{te('pw.prof.reset')}</button>
    </div>
    {#if st.profile.applied?.length}
      <details class="leise small"><summary>{te('pw.prof.applied.items')}</summary>
        <ul class="kompakt">{#each st.profile.applied as a, i (i)}<li><code>{a.knob}</code> {a.target} : {a.old} → {a.new}</li>{/each}</ul>
      </details>
    {/if}
    <p class="leise small">{te('pw.prof.manual')}</p>
  </section>

  <!-- ============================================================ sleep -->
  <section class="abschnitt" aria-labelledby="pw-sleep" data-testid="power-sleep">
    <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="pw-sleep">{te('pw.sleep')}</h2></div>
    <div class="panel">
      <p class="leise small">{te('pw.sleep.help')}</p>
      {#if !st.sleep.enabled}<p class="leise" data-testid="sleep-off">{te('pw.sleep.off')}</p>{/if}
      <p class="small">{te('pw.sleep.can', { v: st.sleep.can_suspend ? te('pw.sleep.yes') : te('pw.sleep.no'), r: st.sleep.rtc_wake ? te('pw.sleep.yes') : te('pw.sleep.no') })}</p>
      <h3 class="unter">{te('pw.sleep.checkTitle')}</h3>
      {#if st.sleep.would_sleep}
        <p class="small"><span class="led ok" aria-hidden="true"></span> {te('pw.sleep.wouldYes')}</p>
      {:else}
        <p class="small"><span class="led warn" aria-hidden="true"></span> {te('pw.sleep.wouldNo')}</p>
        <ul class="kompakt" data-testid="sleep-blockers">
          {#each st.sleep.blockers as b, i (i)}<li>{blockerText(b)}{#if b.hard} <span class="badge warn">{te('pw.blk.hard')}</span>{/if}</li>{/each}
        </ul>
      {/if}
      {#if st.sleep.last}
        <p class="leise small">{te('pw.sleep.last', { r: te('pw.sleep.result.' + st.sleep.last.result), t: when(st.sleep.last.time) })}{#if st.sleep.last.detail} · {st.sleep.last.detail}{/if}</p>
        {#if st.sleep.last.blockers?.length}<ul class="kompakt leise small">{#each st.sleep.last.blockers as b, i (i)}<li>{blockerText(b)}</li>{/each}</ul>{/if}
      {/if}
      {#if st.sleep.post_wake_units?.length}<p class="leise small">{te('pw.sleep.postwake', { u: st.sleep.post_wake_units.join(', ') })}</p>{/if}
      <p class="leise small">{te('pw.sleep.conflicts')}</p>
    </div>

    <h3 class="unter">{te('pw.sleep.schedules')}</h3>
    <div class="gruppe">
      {#each sleepSchedules as s (s.id)}
        <div class="zeile">
          <span class="led {s.active === 'active' ? 'ok' : 'warn'}" aria-hidden="true"></span>
          <span>
            <span class="titel">{s.label || te('pw.sleep.mode.' + s.mode)}</span>
            <span class="text block">{te('pw.sleep.mode.' + s.mode)}, <code>{s.calendar}</code> → {s.wake}{s.next ? ', ' + te('pw.sleep.next', { t: when(s.next) }) : ''}</span>
          </span>
          <span class="hinten"><button class="btn small ghost danger" type="button" onclick={() => dropSchedule(s)}>{te('pw.sleep.delete')}</button></span>
        </div>
      {:else}
        <div class="zeile"><span class="led aus" aria-hidden="true"></span><span class="leise">{te('pw.sleep.none')}</span><span></span></div>
      {/each}
    </div>
    <div class="knoepfe">
      <button class="btn primary" type="button" disabled={!st.enabled || !st.sleep.enabled} onclick={() => (sleepOpen = true)}><Icon name="plus" size={15} />{te('pw.sleep.new')}</button>
      <button class="btn" type="button" disabled={!st.enabled || !st.sleep.enabled || !!busy} onclick={() => (nowOpen = true)}>{te('pw.sleep.now')}</button>
    </div>
  </section>

  <!-- ============================================================ wake-on-lan -->
  <section class="abschnitt" aria-labelledby="pw-wol" data-testid="power-wol">
    <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="pw-wol">{te('pw.wol')}</h2></div>
    <div class="panel">
      <p class="leise small">{te('pw.wol.help')}</p>
      <h3 class="unter">{te('pw.wol.own', { i: st.wol.interface || '–' })}</h3>
      {#if st.wol.note}
        <p class="small">{te('pw.wol.ownNone', { n: whyText(st.wol.note) })}</p>
      {:else}
        <p class="small"><span class="led {st.wol.magic ? 'ok' : 'warn'}" aria-hidden="true"></span> {st.wol.magic ? te('pw.wol.ownOn', { m: st.wol.mac }) : te('pw.wol.ownOff', { c: st.wol.current, m: st.wol.mac })}</p>
        <div class="knoepfe">
          <button class="btn" type="button" disabled={!st.enabled || !!busy} onclick={() => post('wol', { mode: st.wol.magic ? 'd' : 'g' }, te('pw.wol.set'))}>{st.wol.magic ? te('pw.wol.disable') : te('pw.wol.enable')}</button>
        </div>
        <p class="leise small">{te('pw.wol.persist')}</p>
      {/if}
      <h3 class="unter">{te('pw.wol.peers')}</h3>
      {#if !st.peers.length}
        <p class="leise small">{te('pw.wol.peers.none')}</p>
      {:else}
        <div class="gruppe">
          {#each st.peers as p (p.name)}
            <div class="zeile">
              <span class="led {p.reachable === true ? 'ok' : p.reachable === false ? 'aus' : 'warn'}" aria-hidden="true"></span>
              <span><span class="titel">{p.name}</span><span class="text block"><code>{p.mac}</code>{#if p.reachable !== undefined && p.reachable !== null} · {p.reachable ? te('pw.wol.up') : te('pw.wol.down')}{/if}</span></span>
              <span class="hinten"><button class="btn small" type="button" disabled={!st.enabled || !!busy} onclick={() => wake(p.name)}>{te('pw.wol.wake')}</button></span>
            </div>
          {/each}
        </div>
      {/if}
      <h3 class="unter">{te('pw.wol.mac')}</h3>
      <form class="reihe" onsubmit={wakeMac}>
        <label class="feld">MAC<input class="input" bind:value={mac} placeholder="aa:bb:cc:dd:ee:ff" autocomplete="off" spellcheck="false" required /></label>
        <label class="feld">{te('pw.wol.broadcast')}<input class="input" bind:value={bcast} placeholder="192.168.1.255" autocomplete="off" spellcheck="false" /></label>
        <button class="btn" type="submit" disabled={!st.enabled || !!busy}>{te('pw.wol.macGo')}</button>
      </form>
    </div>
  </section>

  <!-- ============================================================ calibration -->
  <section class="abschnitt" aria-labelledby="pw-cal" data-testid="power-calibration">
    <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="pw-cal">{te('pw.cal')}</h2></div>
    <div class="panel">
      <p class="leise small">{te('pw.cal.help')}</p>
      {#if st.estimate.calibrated && st.estimate.calibrated_at}<p class="small">{te('pw.cal.state', { w: num(st.estimate.calibrated_to_watts, 1), t: when(st.estimate.calibrated_at), o: num(st.estimate.offset_watts, 1) })}</p>{/if}
      <form class="reihe" onsubmit={calibrate}>
        <label class="feld">{te('pw.cal.watts')}<input class="input kurz" inputmode="decimal" bind:value={meter} placeholder="9.5" autocomplete="off" required /></label>
        <button class="btn primary" type="submit" disabled={!!busy}>{te('pw.cal.go')}</button>
        {#if st.estimate.calibrated}<button class="btn" type="button" disabled={!!busy} onclick={() => post('calibrate', { watts: 0 }, te('pw.cal.removed'))}>{te('pw.cal.remove')}</button>{/if}
      </form>
    </div>
  </section>

  <!-- ============================================================ capabilities -->
  <section class="abschnitt" aria-labelledby="pw-caps" data-testid="power-caps">
    <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="pw-caps">{te('pw.caps')}</h2></div>
    <div class="gruppe">
      {#each st.capabilities as c (c.knob)}
        <div class="zeile">
          <span class="led {c.supported ? 'ok' : 'aus'}" aria-hidden="true"></span>
          <span>
            <span class="titel">{knobText(c.knob)}</span>
            <span class="text block">
              {#if c.supported}{te('pw.cap.yes')}{#if c.current} · {te('pw.cap.current', { c: c.current })}{/if}{#if c.options?.length} · {te('pw.cap.opts', { o: c.options.join(', ') })}{/if}
              {:else}{te('pw.cap.no')}{#if c.reason} · {whyText(c.reason)}{/if}{/if}
            </span>
          </span>
          <span class="hinten leise">{c.supported ? c.verified : ''}</span>
        </div>
      {/each}
    </div>
    <p class="leise small">{te('pw.caps.help')}</p>
  </section>

  <!-- ============================================================ hints -->
  <section class="abschnitt" aria-labelledby="pw-hints" data-testid="power-hints">
    <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="pw-hints">{te('pw.hints')}</h2></div>
    <div class="gruppe">
      {#each st.hints as h (h.id)}
        <div class="zeile"><span class="led {h.level === 'warn' ? 'warn' : 'blau'}" aria-hidden="true"></span><span class="text">{te('pw.hint.' + h.id, h.params)}</span><span></span></div>
      {/each}
    </div>
    <p class="leise small"><strong>{te('pw.tip.title')}:</strong> {te('pw.tip.text')}</p>
  </section>
{/if}

<Dialog bind:open={sleepOpen} side title={te('pw.sleep.new.title')}>
  <form class="formular" id="sleep-form" onsubmit={createSchedule} novalidate>
    <div class="field">
      <span class="feldname">{te('pw.sleep.mode')}</span>
      <Segmented bind:value={neu.mode} label={te('pw.sleep.mode')} options={[['suspend', te('pw.sleep.mode.suspend')], ['poweroff', te('pw.sleep.mode.poweroff')]]} />
      <span class="leise small">{te('pw.sleep.mode.' + neu.mode + '.h')}</span>
    </div>
    <div class="field">
      <label for="sl-cal">{te('pw.sleep.calendar')}</label>
      <input id="sl-cal" class="input code" bind:value={neu.calendar} autocomplete="off" spellcheck="false" />
      <span class="leise small">{te('pw.sleep.calendar.h')}</span>
      {#if calError}<span class="ferr">{calError}</span>{:else if preview?.next?.length}<ol class="kompakt">{#each preview.next as ts (ts)}<li class="num">{when(ts)}</li>{/each}</ol>{/if}
    </div>
    <div class="field">
      <label for="sl-wake">{te('pw.sleep.wake')}</label>
      <input id="sl-wake" class="input kurz" type="time" bind:value={neu.wake} required />
      <span class="leise small">{te('pw.sleep.wake.h')}</span>
    </div>
    <div class="field">
      <label for="sl-label">{te('pw.sleep.label')}</label>
      <input id="sl-label" class="input" bind:value={neu.label} maxlength="60" />
    </div>
    <label class="haken"><input type="checkbox" bind:checked={neu.ok} /> <span>{te('pw.sleep.confirmBox')}</span></label>
  </form>
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (sleepOpen = false)}>{t('common.cancel')}</button>
    <button class="btn primary" type="submit" form="sleep-form" disabled={!!busy || !neu.ok || !preview || !!calError || !neu.wake}>{te('pw.sleep.create')}</button>
  {/snippet}
</Dialog>

<Dialog bind:open={nowOpen} side title={te('pw.sleep.now.title')}>
  <form class="formular" id="now-form" onsubmit={sleepNow}>
    <div class="field">
      <span class="feldname">{te('pw.sleep.mode')}</span>
      <Segmented bind:value={nowForm.mode} label={te('pw.sleep.mode')} options={[['suspend', te('pw.sleep.mode.suspend')], ['poweroff', te('pw.sleep.mode.poweroff')]]} />
    </div>
    <div class="field">
      <label for="now-min">{te('pw.sleep.now.in')}</label>
      <input id="now-min" class="input kurz" type="number" min="5" max="10080" bind:value={nowForm.minutes} required />
    </div>
    <label class="haken"><input type="checkbox" bind:checked={nowForm.force} /> <span>{te('pw.sleep.now.force')}</span></label>
    <p class="leise small">{te('pw.sleep.help')}</p>
  </form>
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (nowOpen = false)}>{t('common.cancel')}</button>
    <button class="btn danger" type="submit" form="now-form" disabled={!!busy}>{te('pw.sleep.now.go')}</button>
  {/snippet}
</Dialog>

<style>
  .problem {
    color: var(--fehler-text);
  }
  .block {
    display: block;
  }
  .kacheln {
    display: grid;
    gap: var(--a-4);
    grid-template-columns: repeat(auto-fit, minmax(260px, 1fr));
  }
  .gross {
    display: grid;
    gap: var(--a-2);
    align-content: start;
  }
  .zahl {
    font-size: 3rem;
    font-weight: 650;
    font-variant-numeric: tabular-nums;
    line-height: 1.05;
  }
  .zahl.klein {
    font-size: 1.75rem;
  }
  .einheit {
    font-size: 1.125rem;
    font-weight: 500;
    margin-left: 4px;
    color: var(--text-3);
  }
  .unter {
    margin: var(--a-4) 0 var(--a-2);
    font-size: 0.95rem;
  }
  .panel > .unter:first-child {
    margin-top: 0;
  }
  .balken {
    list-style: none;
    margin: var(--a-3) 0 0;
    padding: 0;
    display: grid;
    gap: 10px;
  }
  .balken li {
    display: grid;
    grid-template-columns: minmax(9rem, 16rem) minmax(60px, 1fr) 5.5rem 5rem;
    gap: var(--a-3);
    align-items: center;
  }
  .balken .bahn {
    height: 10px;
    border-radius: 5px;
    background: var(--flaeche-3);
    overflow: hidden;
  }
  .balken .fuell {
    display: block;
    height: 100%;
    border-radius: 5px;
    background: var(--kurve-1, var(--taste));
  }
  .balken .fuell.model,
  .balken .fuell.config {
    background: var(--linie-2, #aaa);
  }
  .balken .fuell.schaetzung {
    background: var(--kurve-2, var(--taste));
  }
  .balken .num,
  .num {
    font-variant-numeric: tabular-nums;
    text-align: right;
  }
  .balken .summe {
    border-top: 1px solid var(--linie);
    padding-top: 8px;
    font-weight: 600;
  }
  .quelle {
    text-align: right;
  }
  @media (max-width: 700px) {
    .balken li {
      grid-template-columns: 1fr auto;
    }
    .balken .bahn,
    .balken .quelle {
      display: none;
    }
  }
  .karten {
    display: grid;
    gap: var(--a-4);
    grid-template-columns: repeat(auto-fit, minmax(250px, 1fr));
    margin: var(--a-3) 0;
  }
  .karte {
    display: grid;
    gap: var(--a-3);
    align-content: start;
  }
  .karte.aktiv {
    outline: 2px solid var(--taste);
  }
  .karte .kopf {
    display: flex;
    gap: var(--a-3);
    align-items: baseline;
    flex-wrap: wrap;
  }
  .karte .kopf h3 {
    margin: 0;
  }
  .einstellungen {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 6px;
    font-size: var(--t-sm);
  }
  .einstellungen li {
    display: flex;
    flex-wrap: wrap;
    justify-content: space-between;
    gap: 2px 8px;
  }
  .einstellungen li.aus {
    color: var(--text-3);
  }
  .knoepfe {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin: var(--a-3) 0;
  }
  .kompakt {
    margin: 4px 0;
    padding-left: 1.3em;
  }
  .reihe {
    display: flex;
    flex-wrap: wrap;
    gap: 12px;
    align-items: flex-end;
  }
  .feld {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 0.85rem;
  }
  .kurz {
    width: 7.5rem;
  }
  .formular {
    display: grid;
    gap: var(--a-5);
  }
  .feldname {
    font-size: 0.875rem;
    font-weight: 600;
  }
  .ferr {
    font-size: var(--t-sm);
    color: var(--fehler-text);
    font-weight: 560;
  }
  .haken {
    display: flex;
    gap: 8px;
    align-items: flex-start;
    font-size: var(--t-sm);
  }
  .field {
    display: grid;
    gap: 6px;
  }
</style>
