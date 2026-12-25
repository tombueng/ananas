<script>
  // One outgoing backup job (/api/chronik/backups): who backs up from
  // where to where, since when, what is running, how far it is, and the
  // last 30 days.
  import { untrack } from 'svelte';
  import Balken from './Balken.svelte';
  import Verlaufskurve from './Verlaufskurve.svelte';
  import { chronikDaten, gleicheQuelle, wannText, vorText, tagVor, auftragLage, zielName, pauseLang } from '../lib/chronik.svelte.js';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { toast } from '../lib/state.svelte.js';
  import { tc } from '../lib/texte-chronik.js';
  import { locale } from '../lib/i18n.svelte.js';
  import { bytes, num, rate, bitrate, duration, dateTime } from '../lib/format.js';

  let { a, jetzt = Date.now() / 1000, geaendert = () => {} } = $props();

  const id = $derived('auftrag-' + a.name);
  const lage = $derived(auftragLage(a, jetzt));
  const host = $derived(a.from?.host || '?');
  const ziel = $derived(zielName(a));
  const ordner = $derived(a.from?.folders || []);
  const laeuft = $derived(a.state === 'running');
  const pausiert = $derived(a.state === 'paused');
  const lang = $derived(pauseLang(a, jetzt));
  const x = $derived(laeuft || pausiert ? a.current : null);
  const led = $derived({ laeuft: 'blau', ok: 'ok', alt: 'warn', fehler: 'fehler', nie: 'warn', pausiert: lang ? 'warn' : 'aus' }[lage]);

  const kopf = $derived.by(() => {
    const p = { h: host, z: ziel };
    if (lage === 'pausiert') return tc('s.kopf.pausiert', p);
    if (lage === 'laeuft') return tc(a.first_backup ? 's.kopf.erst' : 's.kopf.laeuft', p);
    if (lage === 'alt') return tc('s.kopf.alt', { ...p, t: vorText(a.last_success) });
    return tc('s.kopf.' + lage, p);
  });
  const unterzeile = $derived.by(() => {
    if (pausiert) return tc('s.pause.seit', { w: wannText(a.paused_since), r: vorText(a.paused_since) });
    if (laeuft) return a.start ? tc('s.begonnen', { w: wannText(a.start), r: vorText(a.start) }) : tc('s.beginnUnbekannt');
    const teile = [];
    if (a.last_success) teile.push(`${tc('s.erfolg')}: ${wannText(a.last_success)} (${vorText(a.last_success)})`);
    if (a.next) teile.push(tc('s.naechster', { w: wannText(a.next) }));
    return teile.join(' · ');
  });

  const dauer = (s) => (s == null ? '–' : s < 60 ? tc('l.sek', { n: num(s) }) : duration(s));

  const gesehen = $derived((x?.read_b || 0) + (x?.unchanged_b || 0));
  const proz = $derived(x?.percent > 0 ? Math.min(100, x.percent) : x?.estimated_b ? Math.min(99, (100 * gesehen) / x.estimated_b) : null);
  const standAlt = $derived(x?.as_of ? jetzt - x.as_of > 300 : false);
  const ges = $derived(a.total || {});
  const gesProz = $derived(ges.expected_b > 0 ? Math.min(99, (100 * (ges.processed_b || 0)) / ges.expected_b) : null);

  // ---------------- amount, speed and limit
  const neu = $derived('pass' in ges);
  const dg = $derived(!!ges.pass);
  const bb = $derived(a.bandwidth);
  const tp = $derived(a.rate);
  const gesichert = $derived(ges.backed_up_b ?? ges.processed_b ?? 0);
  const groesseDa = $derived(ges.expected_b > 0 && ges.expected_complete !== false);
  const quellenMitGroesse = $derived((a.sources || []).filter((q) => q.size_b != null).length);
  const zeigeMenge = $derived(neu && (dg || bb?.interface || ges.expected_b > 0));
  const gedrosselt = $derived(bb?.throttle_bit_s != null);
  const zp = $derived(bb?.schedule);
  const tempoText = (v) => (v == null ? tc('m.t.keine') : rate(v));
  const restS = $derived(tp?.remaining_s_rough);
  const drosselText = $derived.by(() => {
    if (!bb || !bb.interface) return tc('m.drossel.ohne');
    if (!bb.present || !bb.known) return tc('m.drossel.unbekannt');
    if (gedrosselt) {
      const p = { r: bitrate(bb.throttle_bit_s), p: bb.share_percent, b: rate(bb.throttle_bit_s / 8) };
      if (zp && zp.night_share !== zp.day_share) return tc('m.drossel', { ...p, n: zp.night_share === bb.share_percent ? zp.day_share : zp.night_share, v: zp.night_from, w: zp.night_to });
      return tc('m.drossel.gleich', p);
    }
    return bb.unthrottled_reason === 'lan' ? tc('m.drossel.lan') : tc('m.drossel.keine', { i: bb.interface });
  });
  const prioText = $derived.by(() => {
    const art = bb?.priority?.kind;
    if (!bb || !bb.known || art === 'unknown') return tc('m.prio.unbekannt');
    if (art === 'classes') return tc('m.prio.klassen', { i: bb.interface, q: bb.priority.qdisc });
    if (gedrosselt) return tc('m.prio.drossel', { p: bb.share_percent });
    return bb.unthrottled_reason === 'lan' ? tc('m.prio.lan') : tc('m.prio.offen');
  });
  // curve of the last 24 hours on an even time grid (gaps stay empty)
  const kurve = $derived.by(() => {
    const v = a.rate_history;
    const p = v?.points || [];
    if (!p.length) return null;
    const st = v.step || 300;
    const t0 = Math.floor(v.from / st) * st + st;
    const n = Math.max(2, Math.floor(v.to / st) - Math.floor(v.from / st));
    const mittel = Array(n).fill(null);
    const spitze = Array(n).fill(null);
    for (const [t, m, x] of p) {
      const i = Math.round((t - t0) / st);
      if (i >= 0 && i < n) [mittel[i], spitze[i]] = [m, x];
    }
    const zeiten = Array.from({ length: n }, (_, i) => t0 + i * st);
    // the limit by the schedule (changes between day and night), if the service sends it
    let grenzen = null;
    const gv = bb?.limit_history;
    if (gv?.length) grenzen = zeiten.map((t) => (gv.findLast(([ab]) => ab <= t) ?? gv[0])[1] / 8);
    return { zeiten, mittel, spitze, grenzen };
  });
  const grenzeBps = $derived(gedrosselt ? bb.throttle_bit_s / 8 : null);

  // source states of the history service -> local names (CSS classes, text keys)
  const QZ = { done: 'fertig', running: 'laeuft', halted: 'pausiert', open: 'wartet' };
  const quellen = $derived.by(() => {
    if (!laeuft && !pausiert) return [];
    const fertig = [...(a.finished_sources || [])];
    let laufend = !!x?.source;
    const liste = ordner.map((o) => {
      if (laufend && gleicheQuelle(o, x.source)) {
        laufend = false;
        return { name: o, stand: pausiert ? 'pausiert' : 'laeuft', d: x };
      }
      const i = fertig.findIndex((f) => gleicheQuelle(o, f.source));
      if (i >= 0) return { name: o, stand: 'fertig', d: fertig.splice(i, 1)[0] };
      return { name: o, stand: 'wartet', d: null };
    });
    // sources the service names but the folder list does not
    for (const f of fertig) liste.push({ name: f.source, stand: 'fertig', d: f });
    if (laufend) liste.push({ name: x.source, stand: pausiert ? 'pausiert' : 'laeuft', d: x });
    return liste;
  });
  const fertigZahl = $derived(quellen.filter((q) => q.stand === 'fertig').length);

  // ---------------- last 30 days
  const tage = $derived((a.days || []).filter((d) => d.day >= tagVor(29)));
  const tagVon = (n) => (a.days || []).find((d) => d.day === tagVor(n));
  const summe = $derived(tage.reduce((s, d) => ({ neu: s.neu + (d.new_b || 0), hoch: s.hoch + (d.uploaded_b || 0), runs: s.runs + (d.runs || 0), error: s.error + (d.error || 0) }), { neu: 0, hoch: 0, runs: 0, error: 0 }));
  const zahlen = $derived([
    ['h.gestern', tagVon(1)],
    ['h.vorgestern', tagVon(2)],
    ['h.monat', { new_b: summe.neu, uploaded_b: summe.hoch, runs: summe.runs, error: summe.error }],
  ]);
  const datum = (tag, o) => {
    const [j, m, d] = tag.split('-').map(Number);
    return new Date(j, m - 1, d).toLocaleDateString(locale(), o);
  };
  const reihen = $derived([
    { name: tc('h.neu'), values: tage.map((d) => d.new_b || 0), farbe: '--kurve-2' },
    { name: tc('h.hoch'), values: tage.map((d) => d.uploaded_b || 0), farbe: '--kurve-1' },
  ]);
  const tagZusatz = (i) => {
    const d = tage[i];
    if (!d) return '';
    if (d.error) return tc('h.fehler', { n: d.error });
    return d.runs ? tc('h.laeufe', { n: d.runs }) : tc('h.keinLauf');
  };

  // ---------------- list of runs (backup.run events)
  const von = Math.floor(Date.now() / 1000) - 31 * 86400;
  const verlauf = chronikDaten(`/api/chronik/events?kind=backup.run&from=${von}&limit=1000`, () => 300_000);
  let letzteEnde = a.last_run?.end;
  $effect(() => {
    const e = a.last_run?.end;
    if (e === letzteEnde) return;
    letzteEnde = e;
    untrack(() => verlauf.reload());
  });
  const laeufe = $derived.by(() => {
    const liste = [];
    for (const e of verlauf.data?.events || []) {
      const l = e.data;
      if (!l || (l.job && l.job !== a.name)) continue;
      let gelesen = 0, unver = 0, hoch = 0;
      for (const q of l.sources || []) {
        gelesen += q.read_b || 0;
        unver += q.unchanged_b || 0;
        hoch += q.uploaded_b || 0;
      }
      liste.push({ t: l.start || e.t, new_b: gelesen, uploaded_b: hoch, total_b: gelesen + unver, duration_s: l.end && l.start ? l.end - l.start : undefined, rc: l.rc || 0 });
    }
    // failed days the events do not cover any more
    for (const d of tage) {
      if (d.error && !liste.some((r) => r.rc && tagText(r.t) === d.day)) liste.push({ t: Date.parse(d.day + 'T12:00:00') / 1000, nurTag: d.day, rc: -1 });
    }
    return liste.sort((p, q) => q.t - p.t);
  });
  function tagText(unix) {
    const d = new Date(unix * 1000);
    return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
  }
  let alleLaeufe = $state(false);

  // ---------------- pause and resume (administrators; the portal checks)
  let arbeitet = $state(false);
  async function pausieren() {
    const ok = await confirm({
      title: tc('s.pause.bestaetigen.titel', { z: ziel }),
      detail: tc(laeuft ? 's.pause.bestaetigen.laeuft' : 's.pause.bestaetigen.wartet'),
      confirmLabel: tc('s.pause.knopf'),
    });
    if (ok) await schalte('pause', tc('s.pause.paused', { z: ziel }));
  }
  const fortsetzen = () => schalte('resume', tc(a.current ? 's.pause.resumed.laeuft' : 's.pause.resumed', { z: ziel }));
  async function schalte(aktion, meldung) {
    arbeitet = true;
    try {
      await api(`/api/backup/${encodeURIComponent(a.name)}/${aktion}`, { method: 'POST' });
      toast(meldung);
      geaendert();
      setTimeout(geaendert, 3000);
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      arbeitet = false;
    }
  }
</script>

<section class="gruppe auftrag" class:laeuft class:pausiert aria-labelledby={id}>
  <header class="kopf" class:laeuft class:pausiert class:lang>
    <div class="zeichen"><span class="led {led}" class:pulsieren={laeuft} aria-hidden="true"></span></div>
    <div class="aussagen">
      <h2 id={id}>{kopf}</h2>
      {#if unterzeile}<p class="unter">{unterzeile}</p>{/if}
      <p class="marken">
        <span class="etikett {lage === 'laeuft' ? 'blau' : lage === 'ok' ? 'ok' : lage === 'fehler' ? 'fehler' : lage === 'pausiert' && !lang ? '' : 'warn'}">{tc('s.z.' + (lage === 'alt' || lage === 'ok' ? 'wartet' : lage))}</span>
        {#if a.first_backup}<span class="etikett warn">{tc('s.erst')}</span>{/if}
        <span class="leise small">{tc('s.auftrag', { n: a.name })}</span>
      </p>
      {#if a.first_backup}<p class="leise small">{tc('s.erst.d')}</p>{/if}
    </div>
    <div class="knoepfe">
      {#if pausiert}
        <button class="btn primary" type="button" disabled={arbeitet} onclick={fortsetzen}>{tc('s.pause.fortsetzen')}</button>
      {:else}
        <button class="btn" type="button" disabled={arbeitet} onclick={pausieren}>{tc('s.pause.knopf')}</button>
      {/if}
    </div>
  </header>

  {#if pausiert}
    <div class="teil pause-teil">
      <div class="hinweis {lang ? 'warn' : ''}" role="status">
        <span class="led {lang ? 'warn' : 'aus'}" aria-hidden="true"></span>
        <div>
          <div class="titel">{tc('s.pause.titel')}</div>
          <div class="text">{tc('s.pause.d')}{lang ? ' ' + tc('s.pause.lang') : ''}</div>
        </div>
        <span></span>
      </div>
      {#if x?.source}
        <p class="small">{tc('s.pause.stand', { n: x.source_no || fertigZahl + 1, m: x.sources || quellen.length, q: x.source, t: x.as_of ? wannText(x.as_of) : '–' })}{#if a.start}{' '}{tc('s.pause.lauf', { w: wannText(a.start) })}{/if}</p>
        <dl class="zahlen">
          <div><dt>{tc('s.durchgesehen')}</dt><dd>{bytes(gesehen)}</dd></div>
          <div><dt>{tc('s.neu')}</dt><dd>{bytes(x.read_b || 0)}</dd></div>
          <div><dt>{tc('s.uebertragen')}</dt><dd>{bytes(x.uploaded_b || 0)}</dd></div>
          {#if ges.expected_b && !neu}<div><dt>{tc('s.gesamt')}</dt><dd>{tc('s.gesamt.von', { v: bytes(ges.processed_b || 0), g: bytes(ges.expected_b) })}</dd></div>{/if}
        </dl>
      {/if}
    </div>
  {/if}

  {#if zeigeMenge}
    <section class="teil menge" aria-labelledby={id + '-menge'}>
      <h3 id={id + '-menge'}>{tc('m.titel')}</h3>
      {#if dg}
        <p class="satz">
          {#if groesseDa}
            <b>{tc('m.gesichert', { v: bytes(gesichert), g: bytes(ges.expected_b), p: num(ges.percent ?? 0, ges.percent < 10 ? 1 : 0) })}</b>
          {:else if ges.expected_b > 0}
            <b>{tc('m.gesichert.teil', { v: bytes(gesichert), n: quellenMitGroesse, m: ges.sources_total })}</b>
          {:else}
            <b>{tc('m.gesichert.ohne', { v: bytes(gesichert) })}</b>
          {/if}
        </p>
        {#if groesseDa}
          <div class="fortschritt dick" role="progressbar" aria-label={tc('s.gesamt')} aria-valuemin="0" aria-valuemax="100" aria-valuenow={Math.round(ges.percent ?? 0)}><i style:width={(ges.percent ?? 0) + '%'}></i></div>
          <p>
            {#if ges.to_transfer_b_estimated != null}
              {tc(ges.new_share_assumed ? 'm.offen.max' : 'm.offen', { a: bytes(ges.open_b), b: bytes(ges.to_transfer_b_estimated) })}
            {:else if ges.open_b > 0}
              {tc('m.offen.ohne', { a: bytes(ges.open_b) })}
            {:else}
              {tc('m.offen.nichts')}
            {/if}
          </p>
        {/if}
        <p>{tc('m.hoch', { c: bytes(ges.uploaded_b || 0) })}</p>
        <dl class="zahlen tempo">
          <div title={tc('m.t.mittel.d')}><dt>{tc('m.t.mittel')}</dt><dd>{tempoText(tp?.mean_bps)}</dd></div>
          <div title={tc('m.t.aktuell.d')}><dt>{tc(pausiert ? 'm.t.aktuell.pause' : 'm.t.aktuell')}</dt><dd>{tempoText(tp?.current_bps)}</dd></div>
          <div title={tc('m.t.spitze.d')}><dt>{tc('m.t.spitze')}</dt><dd>{tempoText(tp?.peak_bps)}</dd></div>
          {#if restS}<div title={tc('m.t.rest.d')}><dt>{tc(pausiert ? 'm.t.rest.pause' : 'm.t.rest')}</dt><dd>{tc('s.ca', { d: dauer(restS) })}</dd></div>{/if}
        </dl>
        {#if ges.to_transfer_b_estimated != null}<p class="leise small">{tc(ges.new_share_assumed ? 'm.offen.basis.max' : 'm.offen.basis')}</p>{/if}
      {:else if ges.expected_b > 0}
        <p>{tc('m.gross', { g: bytes(ges.expected_b) })}</p>
      {/if}
      <p class="bb"><span class="led {gedrosselt ? 'blau' : bb?.known ? 'aus' : 'warn'}" aria-hidden="true"></span>{drosselText}</p>
      <p class="bb"><span class="led {bb?.priority?.kind === 'classes' || !bb?.known || bb?.priority?.kind === 'unknown' ? 'aus' : gedrosselt || bb?.unthrottled_reason === 'lan' ? 'aus' : 'warn'}" aria-hidden="true"></span>{prioText}</p>
      {#if dg && bb?.interface}
        <div class="kurve-block">
          <h4>{tc('m.verlauf')}</h4>
          {#if kurve}
            <Verlaufskurve
              zeiten={kurve.zeiten}
              reihen={[{ name: tc('m.verlauf.rate'), values: kurve.mittel, spitzen: kurve.spitze, farbe: '--kurve-1' }]}
              format={(v) => rate(v)}
              grenze={kurve.grenzen ? null : grenzeBps}
              grenzen={kurve.grenzen}
              hoehe={170}
              label={tc('m.verlauf.label', { i: bb.interface })}
            />
            <div class="legende">
              <span><i style:background="var(--kurve-1)"></i>{tc('m.verlauf.rate')}</span>
              {#if gedrosselt}<span><i class="grenzlinie"></i>{tc('m.verlauf.grenze', { r: bitrate(bb.throttle_bit_s) })}</span>{/if}
            </div>
            <p class="leise small">{tc('m.verlauf.hinweis', { i: bb.interface })}</p>
          {:else}
            <p class="leise small">{tc('m.verlauf.leer')}</p>
          {/if}
        </div>
      {/if}
    </section>
  {/if}

  <div class="weg">
    <div class="ort">
      <span class="leise small">{tc('s.von')}</span>
      <b>{host}</b>
      {#if ordner.length === 1}
        <span class="kennung small">{ordner[0]}</span>
      {:else if ordner.length}
        <details>
          <summary>{tc('s.ordner', { n: ordner.length })}</summary>
          <ul>{#each ordner as o (o)}<li class="kennung">{o}</li>{/each}</ul>
        </details>
      {/if}
    </div>
    <div class="pfeil" class:fliesst={laeuft} class:gestoert={lage === 'fehler' || lage === 'nie'} aria-hidden="true"><span></span></div>
    <div class="ort">
      <span class="leise small">{tc('s.nach')}</span>
      <b>{ziel}</b>
      {#if a.destination?.target && a.destination.target !== ziel}<span class="leise small kennung">{tc('s.adresse', { a: a.destination.target })}</span>{/if}
    </div>
  </div>

  {#if laeuft}
    <div class="teil jetzt">
      {#if x?.source}
        <div class="jetzt-kopf">
          <h3>{tc('s.jetzt', { n: x.source_no || fertigZahl + 1, m: x.sources || quellen.length })}</h3>
          <span class="kennung quelle">{x.source}</span>
          {#if proz != null}<span class="messwert gross">{num(proz, 0)}<span class="einheit">%</span></span>{/if}
        </div>
        <div class="fortschritt dick" class:unbestimmt={proz == null} role="progressbar" aria-label={tc('s.quelleBalken')} aria-valuemin="0" aria-valuemax="100" aria-valuenow={proz == null ? undefined : Math.round(proz)} aria-valuetext={proz == null ? tc('s.prozent.unbekannt') : undefined}>
          <i style:width={proz == null ? '30%' : proz + '%'}></i>
        </div>
        <dl class="zahlen">
          <div><dt>{tc('s.durchgesehen')}</dt><dd>{x.estimated_b ? tc('s.von_ca', { v: bytes(gesehen), g: bytes(x.estimated_b) }) : bytes(gesehen)}</dd></div>
          <div><dt>{tc('s.neu')}</dt><dd>{bytes(x.read_b || 0)}</dd></div>
          <div><dt>{tc('s.uebertragen')}</dt><dd>{bytes(x.uploaded_b || 0)}</dd></div>
          <div><dt>{tc('s.tempo')}</dt><dd>{x.rate_bps ? rate(x.rate_bps) : tc('s.unbekannt')}</dd></div>
          <div><dt>{tc('s.rest')}</dt><dd>{x.remaining_s ? dauer(x.remaining_s) : tc('s.unbekannt')}</dd></div>
        </dl>
        {#if standAlt}
          <p class="alt"><span class="led warn" aria-hidden="true"></span>{tc('s.standAlt', { t: wannText(x.as_of) })}</p>
        {:else if x.as_of}
          <p class="leise small">{tc('s.stand', { t: new Date(x.as_of * 1000).toLocaleTimeString(locale()) })}</p>
        {/if}
      {:else}
        <p>{tc('s.vorbereitung')}</p>
      {/if}

      {#if !neu}
      <div class="gesamt">
        <div class="jetzt-kopf">
          <h3>{tc('s.gesamt')}</h3>
          {#if gesProz != null}<span class="leise">{tc('s.gesamt.proz', { p: num(gesProz, 0) })}</span>{/if}
        </div>
        {#if gesProz != null}
          <div class="fortschritt" role="progressbar" aria-label={tc('s.gesamt')} aria-valuemin="0" aria-valuemax="100" aria-valuenow={Math.round(gesProz)}><i style:width={gesProz + '%'}></i></div>
          <p class="small">{tc('s.gesamt.von', { v: bytes(ges.processed_b || 0), g: bytes(ges.expected_b) })} · {tc('s.gesamt.hoch', { v: bytes(ges.uploaded_b || 0) })} <span class="leise">{tc('s.gesamt.basis')}</span></p>
          {#if ges.remaining_s}<p class="small" title={tc('s.gesamt.rest.d')}>{tc('s.gesamt.rest')}: <b>{tc('s.ca', { d: dauer(ges.remaining_s) })}</b> <span class="leise">{tc('s.gesamt.rest.d')}</span></p>{/if}
        {:else}
          <p class="small">{tc('s.gesamt.ohne', { v: bytes(ges.processed_b || 0) })} · {tc('s.gesamt.hoch', { v: bytes(ges.uploaded_b || 0) })}</p>
        {/if}
      </div>
      {/if}
    </div>
  {/if}

  {#if lage === 'fehler'}
    <div class="teil">
      <div class="hinweis fehler">
        <span class="led fehler" aria-hidden="true"></span>
        <div><div class="titel">{tc('s.fehler.titel')}</div><div class="text">{tc('s.fehler.d', { n: a.name })}</div></div>
        <a class="btn small" href={'/logs?unit=' + encodeURIComponent(`kopia-${a.name}.service`)}>{tc('s.protokoll')}</a>
      </div>
    </div>
  {/if}

  <div class="teil">
    <dl class="zahlen">
      <div><dt>{tc('s.erfolg')}</dt><dd title={a.last_success ? dateTime(a.last_success) : undefined}>{a.last_success ? `${wannText(a.last_success)}` : tc('s.nie')}</dd></div>
      <div>
        <dt>{tc('s.letzterLauf')}</dt>
        <dd>
          {#if a.last_run?.start}
            {a.last_run.rc
              ? tc('s.lauf.fehler', { rc: a.last_run.rc, d: dauer(a.last_run.end - a.last_run.start) })
              : tc('s.lauf.ok', { d: dauer(a.last_run.end - a.last_run.start), u: bytes(a.last_run.uploaded_b || 0) })}
          {:else}{tc('s.nie')}{/if}
        </dd>
      </div>
      {#if a.last_run?.total_b}<div><dt>{tc('s.lauf.groesse')}</dt><dd>{bytes(a.last_run.total_b)}</dd></div>{/if}
      <div><dt>{tc('s.naechsterTermin')}</dt><dd>{a.next ? wannText(a.next) : pausiert ? tc('s.termin.pause') : tc('s.keinTermin')}</dd></div>
    </dl>
  </div>

  {#if dg && a.sources?.length}
    <details class="teil quellen" open>
      <summary><h3>{tc('s.quellen')}</h3> <span class="leise small">{tc('s.quellen.d', { f: ges.sources_done, n: ges.sources_total })}</span></summary>
      <table class="liste">
        <thead><tr><th scope="col">{tc('s.q.quelle')}</th><th scope="col">{tc('s.q.zustand')}</th><th scope="col" class="r">{tc('m.q.groesse')}</th><th scope="col" class="r">{tc('m.q.anteil')}</th><th scope="col" class="r">{tc('s.q.hoch')}</th></tr></thead>
        <tbody>
          {#each a.sources as q (q.path)}
            <tr class={QZ[q.state]}>
              <th scope="row" class="kennung" title={q.path}>{q.source}</th>
              <td><span class="led {q.state === 'done' ? 'ok' : q.state === 'running' ? 'blau pulsieren' : q.state === 'halted' ? 'warn' : 'aus'}" aria-hidden="true"></span> {tc(q.state === 'open' ? 'm.q.offen' : 's.q.' + QZ[q.state])}</td>
              <td class="r" data-titel={tc('m.q.groesse')} title={q.size_from === 'last_run' ? tc('m.q.letzter') : undefined}>{q.size_b != null ? (q.size_from === 'estimated' || q.size_from === 'kopia' || q.size_from === 'last_run' ? tc('s.ca', { d: bytes(q.size_b) }) : bytes(q.size_b)) : tc('m.q.ermittelt')}</td>
              <td class="r anteil" data-titel={tc('m.q.anteil')}>
                {#if q.percent != null}
                  <span class="mini" aria-hidden="true"><i style:width={q.percent + '%'}></i></span> {num(q.percent, q.percent > 0 && q.percent < 10 ? 1 : 0)} %
                {/if}
              </td>
              <td class="r" data-titel={q.state === 'open' ? '' : tc('s.q.hoch')}>{q.state === 'open' ? '' : bytes(q.uploaded_b || 0)}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </details>
  {:else if (laeuft || (pausiert && x)) && quellen.length}
    <details class="teil quellen" open>
      <summary><h3>{tc('s.quellen')}</h3> <span class="leise small">{tc('s.quellen.d', { f: fertigZahl, n: quellen.length })}</span></summary>
      <table class="liste">
        <thead><tr><th scope="col">{tc('s.q.quelle')}</th><th scope="col">{tc('s.q.zustand')}</th><th scope="col" class="r">{tc('s.q.durchgesehen')}</th><th scope="col" class="r">{tc('s.q.hoch')}</th><th scope="col" class="r">{tc('s.q.dateien')}</th><th scope="col" class="r">{tc('s.q.dauer')}</th></tr></thead>
        <tbody>
          {#each quellen as q (q.name)}
            <tr class={q.stand}>
              <th scope="row" class="kennung">{q.name}</th>
              <td><span class="led {q.stand === 'fertig' ? 'ok' : q.stand === 'laeuft' ? 'blau pulsieren' : q.stand === 'pausiert' ? 'warn' : 'aus'}" aria-hidden="true"></span> {tc('s.q.' + q.stand)}</td>
              <td class="r" data-titel={q.d ? tc('s.q.durchgesehen') : ''}>{q.d ? bytes((q.d.read_b || 0) + (q.d.unchanged_b || 0)) : ''}</td>
              <td class="r" data-titel={q.d ? tc('s.q.hoch') : ''}>{q.d ? bytes(q.d.uploaded_b || 0) : ''}</td>
              <td class="r" data-titel={q.d?.files ? tc('s.q.dateien') : ''}>{q.d?.files ? num(q.d.files) : ''}</td>
              <td class="r" data-titel={q.d?.seconds ? tc('s.q.dauer') : ''}>{q.d?.seconds ? dauer(q.d.seconds) : ''}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </details>
  {/if}

  <div class="teil verlauf">
    <div class="abschnitt-kopf"><h3>{tc('h.titel')}</h3><span class="neben">{tc('h.d', { z: ziel })}</span></div>
    <dl class="tage">
      {#each zahlen as [name, d] (name)}
        <div>
          <dt>{tc(name)}</dt>
          {#if d && (d.runs || d.new_b || d.uploaded_b)}
            <dd><span class="messwert">{bytes(d.new_b || 0).split(' ')[0]}<span class="einheit">{bytes(d.new_b || 0).split(' ')[1]} {tc('h.neu').toLowerCase()}</span></span>
              <span class="small">{tc('h.uebertragen', { v: bytes(d.uploaded_b || 0) })}{#if d.error}{' · '}<span class="rot">{tc('h.fehler', { n: d.error })}</span>{/if}</span></dd>
          {:else}
            <dd><span class="messwert">–</span><span class="small">{tc('h.keinLauf')}</span></dd>
          {/if}
        </div>
      {/each}
    </dl>
    <Balken
      namen={tage.map((d) => datum(d.day, { day: 'numeric', month: 'numeric' }))}
      titel={tage.map((d) => datum(d.day, { weekday: 'short', day: 'numeric', month: 'long' }))}
      {reihen}
      format={(v) => bytes(v)}
      achse={(v) => bytes(v, v % 1e9 && v >= 1e9 ? 1 : 0)}
      marken={tage.map((d) => d.error > 0)}
      zusatz={tagZusatz}
      label={tc('h.diagramm', { n: a.name })}
    />
    <div class="legende">
      {#each reihen as r (r.name)}<span><i style:background={`var(${r.farbe})`}></i>{r.name}</span>{/each}
      {#if summe.error}<span><b class="dreieck" aria-hidden="true">▲</b>{tc('d.markiert')}</span>{/if}
    </div>

    <details class="laeufe">
      <summary><h3>{tc('h.liste')}</h3> <span class="leise small">{tc('h.summe', { n: summe.runs, f: summe.error })}</span></summary>
      {#if laeufe.length}
        <table class="liste">
          <thead><tr><th scope="col">{tc('h.wann')}</th><th scope="col" class="r">{tc('h.dauer')}</th><th scope="col" class="r">{tc('h.neu')}</th><th scope="col" class="r">{tc('h.hoch')}</th><th scope="col" class="r">{tc('h.gesamt')}</th><th scope="col">{tc('h.ergebnis')}</th></tr></thead>
          <tbody>
            {#each alleLaeufe ? laeufe : laeufe.slice(0, 10) as r (r.t)}
              <tr>
                <th scope="row">{r.nurTag ? datum(r.nurTag, { weekday: 'short', day: 'numeric', month: 'short' }) : wannText(r.t)}</th>
                <td class="r" data-titel={tc('h.dauer')}>{r.duration_s != null ? dauer(r.duration_s) : '–'}</td>
                <td class="r" data-titel={tc('h.neu')}>{r.new_b != null ? bytes(r.new_b) : '–'}</td>
                <td class="r" data-titel={tc('h.hoch')}>{r.uploaded_b != null ? bytes(r.uploaded_b) : '–'}</td>
                <td class="r" data-titel={tc('h.gesamt')}>{r.total_b ? bytes(r.total_b) : '–'}</td>
                <td><span class="etikett {r.rc ? 'fehler' : 'ok'}">{r.rc ? tc('h.schief') : tc('h.ok')}</span></td>
              </tr>
            {/each}
          </tbody>
        </table>
        {#if !alleLaeufe && laeufe.length > 10}<button class="btn small" type="button" onclick={() => (alleLaeufe = true)}>{tc('h.mehr', { n: laeufe.length })}</button>{/if}
      {:else}
        <p class="leise small">{tc('h.liste.leer')}</p>
      {/if}
    </details>
  </div>
</section>

<style>
  .auftrag {
    display: flex;
    flex-direction: column;
  }
  .auftrag > :global(*) {
    order: 3;
  }
  .auftrag > .kopf {
    order: 0;
  }
  .auftrag > .pause-teil {
    order: 0;
  }
  .auftrag > .menge {
    order: 1;
  }
  .auftrag > .weg {
    order: 1;
  }
  .auftrag > .jetzt {
    order: 2;
  }
  .kopf {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto;
    gap: var(--a-4);
    padding: var(--a-6) var(--a-6) var(--a-4);
  }
  .kopf.laeuft {
    background: var(--taste-weich);
  }
  .zeichen .led {
    width: 22px;
    height: 9px;
    margin-top: 12px;
  }
  .aussagen {
    display: grid;
    gap: 6px;
  }
  .aussagen h2 {
    font-stretch: var(--breit);
    font-size: 1.5rem;
    font-weight: 600;
    letter-spacing: -0.018em;
    text-wrap: balance;
    overflow-wrap: anywhere;
  }
  .aussagen p {
    margin: 0;
  }
  .unter {
    font-size: var(--t-md);
  }
  .marken {
    display: flex;
    flex-wrap: wrap;
    gap: var(--a-2);
    align-items: center;
  }
  .knoepfe {
    align-self: start;
  }
  .kopf.pausiert.lang {
    background: var(--warn-weich, transparent);
  }
  .kopf.laeuft .leise {
    color: var(--text-2);
  }
  .kopf.laeuft .etikett.blau {
    background: var(--flaeche);
  }
  .weg {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(48px, 0.5fr) minmax(0, 1fr);
    align-items: center;
    gap: var(--a-3);
    padding: var(--a-4) var(--a-6);
    border-top: 1px solid var(--linie);
  }
  .ort {
    display: grid;
    gap: 2px;
    align-content: start;
    padding: var(--a-3) var(--a-4);
    border: 1px solid var(--linie);
    border-radius: var(--r-bedien);
    background: var(--flaeche-2);
    overflow-wrap: anywhere;
    align-self: stretch;
  }
  .ort b {
    font-size: var(--t-md);
  }
  .ort summary {
    cursor: pointer;
    font-size: var(--t-sm);
    color: var(--link, var(--taste));
  }
  .ort ul {
    margin: var(--a-2) 0 0;
    padding: 0;
    list-style: none;
    font-size: var(--t-sm);
  }
  .pfeil {
    position: relative;
    height: 14px;
  }
  .pfeil::before {
    content: '';
    position: absolute;
    left: 0;
    right: 4px;
    top: 6px;
    height: 2px;
    background: var(--text-3);
  }
  .pfeil span {
    position: absolute;
    right: 3px;
    top: 2px;
    width: 10px;
    height: 10px;
    border-top: 2px solid var(--text-3);
    border-right: 2px solid var(--text-3);
    transform: rotate(45deg);
  }
  .pfeil.fliesst::before {
    height: 3px;
    background: repeating-linear-gradient(90deg, var(--taste) 0 10px, transparent 10px 16px);
  }
  .pfeil.fliesst span {
    border-color: var(--taste);
  }
  .pfeil.gestoert::before {
    background: repeating-linear-gradient(90deg, var(--leuchte-bernstein) 0 8px, transparent 8px 14px);
  }
  @media (prefers-reduced-motion: no-preference) {
    .pfeil.fliesst::before {
      animation: fliessen 0.8s linear infinite;
    }
  }
  @keyframes fliessen {
    to {
      background-position-x: 16px;
    }
  }
  .teil {
    display: grid;
    gap: var(--a-3);
    padding: var(--a-5) var(--a-6);
    border-top: 1px solid var(--linie);
    min-width: 0;
  }
  .teil p {
    margin: 0;
  }
  details.teil {
    display: block;
  }
  .jetzt-kopf {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: var(--a-2) var(--a-3);
  }
  .quelle {
    font-weight: 600;
    overflow-wrap: anywhere;
  }
  .gross {
    margin-left: auto;
    font-size: 2.25rem;
  }
  .fortschritt.dick {
    height: 14px;
  }
  .fortschritt > i {
    display: block;
    transition: width var(--bew-lang) var(--kurve-aus);
  }
  @media (prefers-reduced-motion: no-preference) {
    .unbestimmt > i {
      animation: suchen 1.8s ease-in-out infinite alternate;
    }
  }
  @keyframes suchen {
    to {
      margin-left: 70%;
    }
  }
  .zahlen {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(150px, 1fr));
    gap: var(--a-3) var(--a-5);
    margin: 0;
  }
  dt {
    color: var(--text-3);
    font-size: var(--t-sm);
  }
  dd {
    margin: 0;
    font-variant-numeric: tabular-nums;
    overflow-wrap: anywhere;
  }
  .jetzt .zahlen dd {
    font-size: var(--t-md);
    font-weight: 600;
  }
  .alt {
    display: flex;
    gap: var(--a-3);
    align-items: center;
    color: var(--warn-text);
  }
  .gesamt {
    display: grid;
    gap: var(--a-2);
    padding-top: var(--a-3);
    border-top: 1px dashed var(--linie-2);
  }
  summary {
    cursor: pointer;
  }
  summary h3 {
    display: inline;
    margin-right: var(--a-2);
  }
  table.liste {
    width: 100%;
    margin-top: var(--a-3);
    border-collapse: collapse;
    font-size: 0.875rem;
    font-variant-numeric: tabular-nums;
  }
  .liste th,
  .liste td {
    text-align: left;
    padding: 6px var(--a-3) 6px 0;
    border-bottom: 1px solid var(--linie);
    vertical-align: baseline;
    overflow-wrap: anywhere;
  }
  .liste thead th {
    color: var(--text-3);
    font-size: var(--t-sm);
    font-weight: 600;
  }
  .liste tbody th {
    font-weight: 500;
  }
  .liste .r {
    text-align: right;
  }
  .liste td .led {
    margin-right: 4px;
  }
  tr.laeuft {
    background: var(--taste-weich);
  }
  tr.wartet {
    color: var(--text-3);
  }
  .anteil {
    white-space: nowrap;
  }
  .mini {
    display: inline-block;
    width: 56px;
    height: 6px;
    margin-right: 4px;
    border-radius: 3px;
    background: var(--linie);
    vertical-align: middle;
    overflow: hidden;
  }
  .mini i {
    display: block;
    height: 100%;
    background: var(--taste);
  }
  .menge p {
    max-width: 78ch;
  }
  .menge .satz {
    font-size: var(--t-lg, 1.125rem);
  }
  .menge .zahlen.tempo dd {
    font-size: var(--t-md);
    font-weight: 600;
  }
  .bb {
    display: flex;
    gap: var(--a-3);
    align-items: baseline;
  }
  .bb .led {
    flex: none;
    transform: translateY(1px);
  }
  .kurve-block {
    display: grid;
    gap: var(--a-2);
    padding-top: var(--a-3);
    border-top: 1px dashed var(--linie-2);
  }
  .kurve-block h4 {
    margin: 0;
    font-size: var(--t-md);
  }
  .grenzlinie {
    height: 0 !important;
    width: 16px !important;
    border-top: 2px dashed var(--leuchte-bernstein);
    border-radius: 0 !important;
  }
  .laeufe .btn {
    margin-top: var(--a-3);
  }
  .tage {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: var(--a-3);
    margin: 0;
  }
  .tage > div {
    padding: var(--a-3) var(--a-4);
    border: 1px solid var(--linie);
    border-radius: var(--r-bedien);
  }
  .tage dd {
    display: grid;
    gap: 4px;
  }
  .tage .messwert {
    font-size: 1.875rem;
  }
  .tage .small {
    color: var(--text-2);
  }
  .rot {
    color: var(--fehler-text);
  }
  .legende {
    display: flex;
    flex-wrap: wrap;
    gap: var(--a-2) var(--a-5);
    font-size: var(--t-sm);
    color: var(--text-2);
  }
  .legende span {
    display: inline-flex;
    align-items: center;
    gap: 8px;
  }
  .legende i {
    width: 10px;
    height: 10px;
    border-radius: 2px;
  }
  .dreieck {
    color: var(--fehler-text);
    font-size: 0.7rem;
  }
  @container (max-width: 700px) {
    .kopf,
    .weg,
    .teil {
      padding-left: var(--a-4);
      padding-right: var(--a-4);
    }
    .aussagen h2 {
      font-size: 1.25rem;
    }
    .kopf {
      grid-template-columns: auto minmax(0, 1fr);
    }
    .knoepfe {
      grid-column: 1 / -1;
    }
    .weg {
      grid-template-columns: minmax(0, 1fr);
      gap: var(--a-2);
    }
    /* on a phone the progress comes before the folders */
    .auftrag.laeuft > .weg {
      order: 3;
    }
    .auftrag.laeuft > .jetzt {
      order: 2;
    }
    .pfeil {
      justify-self: center;
      width: 40px;
      transform: rotate(90deg);
    }
    .tage {
      grid-template-columns: minmax(0, 1fr);
    }
    .zahlen {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
    /* tables as cards */
    table.liste,
    .liste tbody {
      display: block;
    }
    .liste thead {
      display: none;
    }
    .liste tr {
      display: flex;
      flex-wrap: wrap;
      gap: 2px var(--a-4);
      padding: var(--a-2) 0;
      border-bottom: 1px solid var(--linie);
    }
    .liste th,
    .liste td {
      border: 0;
      padding: 0;
    }
    .liste tbody th {
      flex-basis: 100%;
      font-weight: 600;
    }
    .liste td:empty {
      display: none;
    }
    .liste td[data-titel]:not([data-titel=''])::before {
      content: attr(data-titel) ': ';
      color: var(--text-3);
    }
  }
</style>
