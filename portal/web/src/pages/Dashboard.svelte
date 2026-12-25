<script>
  // Overview: the device with live lights, the state in one sentence, what is
  // running and what waits, the instrument band, the last 24 hours, the areas
  // and the app launcher. Shared data comes from the Lage store.
  import { getMigrated } from '../lib/storage.js';
  import Icon from '../components/Icon.svelte';
  import DeviceFront from '../components/DeviceFront.svelte';
  import Tagesspur from '../components/Tagesspur.svelte';
  import ErsteSchritte from '../components/FirstSteps.svelte';
  import PaketUpdate from '../components/PaketUpdate.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { live } from '../lib/live.svelte.js';
  import { app } from '../lib/state.svelte.js';
  import { t, i18n } from '../lib/i18n.svelte.js';
  import { lage, meldungen, bereichsLeuchten, alleGeladen } from '../lib/lage.svelte.js';
  import { td } from '../desktop/texte.js';
  import { jobsState, openJob } from '../lib/jobs.svelte.js';
  import { bytes, ibytes, rate, temp, relTime, expandHost, num, duration } from '../lib/format.js';

  const usvR = resource('/api/ups', { interval: 30_000 });
  const usv = $derived(usvR.data?.enabled ? usvR.data : null);
  const powerR = resource('/api/power', { interval: 60_000 });
  const pw = $derived(powerR.data?.estimate ? powerR.data : null);
  const ereignisse = resource('/api/events?range=24h', { interval: 120_000 });
  const verlauf = resource('/api/history?metric=cpu,mem,net,temp,fan&range=24h', { interval: 300_000 });

  // the power-up sequence plays once per browser session
  let einschalten = $state(false);
  try {
    if (!getMigrated(sessionStorage, 'nasportal.enabled', 'nasportal.eingeschaltet')) {
      sessionStorage.setItem('nasportal.enabled', '1');
      einschalten = true;
      app.einschalten = true;
      setTimeout(() => (app.einschalten = false), 3200);
    }
  } catch {}

  const info = $derived(live.system?.info);
  const s = $derived(live.sample);
  const hw = $derived(live.hardware);
  const cpu = $derived(s?.cpu ?? info?.cpu ?? null);
  const memUsed = $derived(s?.mem_used ?? info?.mem?.used ?? null);
  const memTotal = $derived(s?.mem_total ?? info?.mem?.total ?? null);
  const netz = $derived.by(() => {
    let rx = 0;
    let tx = 0;
    for (const v of Object.values(s?.net || {})) {
      rx += v.rx;
      tx += v.tx;
    }
    return { rx, tx };
  });
  const lanUp = $derived(info ? info.interfaces?.some((i) => i.up && i.addrs?.length) : true);
  const lan = $derived(info?.interfaces?.find((i) => i.up && i.addrs?.length));
  const ssdTemp = $derived(Object.values(hw?.state?.disk_temps || {})[0] ?? lage.storage?.disks?.[0]?.temp ?? null);

  const liste = $derived(meldungen());
  const ernst = $derived(liste.filter((m) => m.level === 'danger' || m.level === 'warn'));
  const fertig = $derived(alleGeladen());
  const leuchten = $derived(bereichsLeuchten());
  const laufend = $derived(jobsState.list.filter((j) => j.state === 'running'));

  const aussage = $derived.by(() => {
    if (!fertig) return t('lage.pruefen');
    const f = liste.filter((m) => m.level === 'danger').length;
    if (f) return t('lage.stoerung', { n: f });
    const w = liste.filter((m) => m.level === 'warn').length;
    if (w) return t('lage.hinweis', { n: w });
    return t('lage.ok');
  });

  const appsUp = $derived((lage.apps?.apps || []).filter((a) => a.category !== 'system' && a.health?.state === 'up').map((a) => a.name));
  const appsDown = $derived((lage.apps?.apps || []).filter((a) => a.health?.state === 'down').map((a) => a.name));
  const neuesterSnap = $derived(Math.max(0, ...(lage.snapshots?.groups || []).map((g) => g.newest)));
  const smartOk = $derived((lage.storage?.disks || []).every((d) => d.smart?.passed !== false));
  const freigaben = $derived((lage.shares?.shares || []).filter((x) => x.available !== false && !x.per_user).length);

  function aufzaehlen(namen) {
    if (namen.length <= 1) return namen.join('');
    return namen.slice(0, -1).join(', ') + ' ' + t('common.and') + ' ' + namen.at(-1);
  }
  const satz = $derived.by(() => {
    const teile = [];
    if (appsUp.length) teile.push(t('lage.satz.apps', { a: aufzaehlen(appsUp.slice(0, 3)), n: appsUp.length }));
    if (appsDown.length) teile.push(t('lage.satz.down', { a: aufzaehlen(appsDown), n: appsDown.length }));
    if (neuesterSnap) teile.push(t('lage.satz.snap', { t: relTime(neuesterSnap).replace(/^vor /, '') }));
    if (lage.storage?.disks?.length) teile.push(smartOk ? t('lage.satz.ssd', { t: temp(ssdTemp) }) : t('lage.satz.ssdbad'));
    return teile.join(' ');
  });

  // sparklines from the 24-hour history
  function reihe(...namen) {
    const ser = verlauf.data?.series || {};
    const listen = namen.map((n) => ser[n] || []).filter((l) => l.length);
    if (!listen.length) return [];
    return listen[0].map((pt, i) => [pt[0], listen.reduce((a, l) => (l[i]?.[1] == null ? a : (a ?? 0) + l[i][1]), null)]);
  }
  const netzNamen = $derived(Object.keys(verlauf.data?.series || {}).filter((n) => n.startsWith('net.')));
  const tempName = $derived(Object.keys(verlauf.data?.series || {}).find((n) => n.startsWith('temp.') && n !== 'temp.cpu'));
  function funke(pts, max) {
    const werte = pts.filter((p) => p[1] != null);
    if (werte.length < 2) return '';
    const lo = max == null ? Math.min(...werte.map((p) => p[1])) * 0.9 : 0;
    const hi = max ?? Math.max(...werte.map((p) => p[1])) * 1.05;
    const n = pts.length - 1;
    let d = '';
    let auf = false;
    pts.forEach((p, i) => {
      if (p[1] == null) return (auf = false);
      d += `${auf ? 'L' : 'M'}${((i / n) * 100).toFixed(1)} ${(34 - ((p[1] - lo) / Math.max(1e-9, hi - lo)) * 30).toFixed(1)} `;
      auf = true;
    });
    return d;
  }
  const anzeigen = $derived([
    { href: '/resources', name: t('dash.cpu'), zusatz: info?.cores ? t('dash.cores', { n: info.cores }) : '', wert: num(cpu), einheit: '%', d: funke(reihe('cpu'), 100) },
    { href: '/resources', name: t('dash.mem'), zusatz: memTotal ? t('dash.of', { v: ibytes(memTotal, 0) }) : '', wert: memUsed == null ? '–' : num(memUsed / 2 ** 30, 1), einheit: 'GiB', d: funke(reihe('mem'), memTotal) },
    { href: '/resources', name: netz.rx >= netz.tx ? t('dash.netRx') : t('dash.netTx'), zusatz: lan?.speed_mbps ? t('dash.link', { n: lan.speed_mbps >= 1000 ? lan.speed_mbps / 1000 + ' Gbit/s' : lan.speed_mbps + ' Mbit/s' }) : '', wert: rate(Math.max(netz.rx, netz.tx)).split(' ')[0], einheit: rate(Math.max(netz.rx, netz.tx)).split(' ')[1] || '', d: funke(reihe(...netzNamen)) },
    { href: '/storage', name: t('dash.ssd'), zusatz: hw?.state?.cpu_temp != null ? t('dash.cpuTemp', { t: temp(hw.state.cpu_temp) }) : '', wert: ssdTemp == null ? '–' : num(ssdTemp), einheit: '°C', d: funke(reihe(tempName)) },
    { href: '/hardware', name: t('hw.fan'), zusatz: hw?.state ? (hw.fan_manual ? t('hw.fan.manual') : t('hw.fan.auto')) : '', wert: hw?.state?.fan_percent != null ? num(hw.state.fan_percent) : '–', einheit: '%', d: funke(reihe('fan'), 100) },
  ]);

  const snapZeiten = $derived((lage.snapshots?.groups || []).flatMap((g) => (g.snapshots || []).map((x) => x.time)));
  const bis = $derived(ereignisse.data?.to || Math.floor(Date.now() / 1000));
  const von = $derived(ereignisse.data?.from || bis - 86400);
  const tagesliste = $derived(
    (ereignisse.data?.events || [])
      .filter((e) => e.kind !== 'login')
      .slice(0, 6)
      .reverse(),
  );
  const ledVon = (l) => (l === 'critical' ? 'fehler' : l === 'warn' ? 'warn' : 'ok');

  // one line per area
  const fs = $derived((lage.storage?.filesystems || []).filter((f) => f.size > 5e10).sort((a, b) => b.size - a.size)[0]);
  const disk = $derived(lage.storage?.disks?.[0]);
  const ct = $derived(lage.containers?.containers || []);
  const vmsLaufen = $derived((lage.vms?.vms || []).filter((v) => v.state === 'running').length);
  const upd = $derived(lage.updates);
  // backup line: what the outgoing jobs do, then what comes in
  const sicherungText = $derived.by(() => {
    const jobs = lage.chronik?.jobs || [];
    const raus = jobs.map((a) => {
      const z = a.destination?.name || a.destination?.target || '?';
      if (a.state === 'running') return td('w.sichert', { z, p: a.current?.source_no ? td('w.quelle', { n: a.current.source_no, m: a.current.sources }) : '' }) + '.';
      if (a.state === 'paused') return td('w.pausiert', { z, t: relTime(a.paused_since) }) + '.';
      if (a.state === 'error') return td('w.fehlgeschlagen', { z }) + '.';
      return (a.last_success ? td('w.gesichert', { z, t: relTime(a.last_success) }) : td('w.nochNie', { z })) + '.';
    });
    const rein = (lage.sicherung?.receive || []).map((r) => t('dash.b.empfang', { n: r.name, t: r.last_change ? relTime(r.last_change) : '–' }));
    if (!raus.length && lage.sicherung && !lage.sicherung.send?.configured) rein.push(t('dash.b.sendetnicht'));
    return [...raus, ...rein].join(' ') || t('dash.b.sicherung');
  });
  const bereichZeilen = $derived([
    { id: 'dateien', href: '/shares', text: t('dash.b.dateien', { n: freigaben, v: lage.shares?.status?.sessions ?? 0 }) },
    { id: 'speicher', href: '/storage', text: fs ? t('dash.b.speicher', { u: bytes(fs.used), s: bytes(fs.size) }) + (disk?.smart?.wear_used_percent != null ? ' ' + t('dash.b.wear', { n: 100 - disk.smart.wear_used_percent }) : '') : '', balken: fs ? (100 * fs.used) / fs.size : null },
    { id: 'apps', href: '/apps', text: t('dash.b.apps', { a: (lage.apps?.apps || []).length, c: ct.filter((c) => c.state === 'running').length, v: vmsLaufen }) },
    { id: 'sicherung', href: '/backup', text: sicherungText },
    { id: 'zugang', href: '/users', text: t('dash.b.zugang') },
    { id: 'netzwerk', href: '/network', text: lan ? t('dash.b.netz', { ip: (lan.addrs?.[0] || '').replace(/\/\d+$/, ''), s: lan.speed_mbps >= 1000 ? lan.speed_mbps / 1000 + ' Gbit/s' : (lan.speed_mbps || '?') + ' Mbit/s' }) : t('dash.b.netzaus') },
    { id: 'system', href: '/system', text: info ? `${info.os?.replace(/ GNU\/Linux/, '').replace(/\s*\(.*\)/, '')}. ${upd?.count ? t('dash.b.updates', { n: upd.count }) : t('dash.noUpdates')}` : '' },
  ]);

  const appListe = $derived((lage.apps?.apps || []).filter((a) => a.url));
  const appIcon = { home: 'home', container: 'layers', settings: 'sliders', terminal: 'terminal', image: 'images', file: 'fileStack', 'file-text': 'fileStack', radio: 'radio', archive: 'archive' };
</script>

<div class="page uebersicht">
  <section class="lage" class:ohne-geraet={app.meta?.hardware === false} class:einschalten aria-labelledby="zustand">
    {#if app.meta?.hardware !== false}
      <DeviceFront hardware={hw} disks={lage.storage?.disks || []} {lanUp} width={216} model={app.meta?.model} {einschalten} />
    {/if}
    <div class="lage-text">
      <div class="frontblende gehaeuse" aria-hidden="true">
        <span><span class="led {leuchten.uebersicht.led}"></span>Status</span>
        <span><span class="led {lanUp ? 'ok' : 'aus'}"></span>LAN</span>
        {#if app.meta?.hardware !== false}
          <span><span class="led {hw?.state?.bays?.['1'] === 'dark' ? 'ok flackern' : hw?.state?.bays?.['1'] === 'orange' ? 'warn' : hw?.state?.bays?.['1'] ? 'ok' : 'aus'}"></span>Disk 1</span>
          <span><span class="led {hw?.state?.bays?.['2'] && hw.state.bays['2'] !== 'off' ? 'ok' : 'aus'}"></span>Disk 2</span>
        {/if}
        <span class="taster"></span>
      </div>
      <h1 class="aussage" id="zustand" tabindex="-1">{aussage}</h1>
      {#if satz}<p class="einleitung">{satz}</p>{/if}
      <ErsteSchritte schonGemeldet={ernst.map((m) => m.href)} />
      {#if laufend.length || ernst.length}
        <div class="lage-zeilen">
          {#each laufend.slice(0, 2) as j (j.id)}
            <div class="lage-zeile" role="status">
              <span class="led blau pulsieren" aria-hidden="true"></span>
              <div>
                <div class="titel">{j.title}</div>
                <div class="text num">{t('jobs.since', { d: duration(Date.now() / 1000 - j.started) })}{j.user ? ', ' + j.user : ''}</div>
              </div>
              <button class="btn small ghost" type="button" onclick={() => openJob({ job: j.id }, j.title)}>{t('jobs.live')}</button>
            </div>
          {/each}
          {#each ernst.slice(0, 3) as m, i (i)}
            <div class="lage-zeile">
              <span class="led {m.level === 'danger' ? 'fehler' : 'warn'}" aria-hidden="true"></span>
              <div>
                <div class="titel">{m.title}</div>
                {#if m.detail || m.action}<div class="text">{m.detail}{m.detail && m.action ? '. ' : ''}{m.action || ''}</div>{/if}
              </div>
              <a class="btn small primary" href={m.href}>{t('lage.ansehen')}</a>
            </div>
          {/each}
        </div>
      {/if}
    </div>
  </section>

  {#if usv}
    <a class="usv-zeile" href="/hardware">
      <span class="led {!usv.available ? 'warn' : usv.shutdown_recommended || usv.low_battery ? 'fehler' : usv.on_battery ? 'warn' : 'ok'}" aria-hidden="true"></span>
      {#if usv.available}
        {t('ups.line', { s: t('ups.status.' + (usv.state?.status || 'unknown')), c: usv.state?.charge != null ? num(usv.state.charge) : '–', r: usv.state?.runtime != null ? duration(usv.state.runtime) : '–' })}
      {:else}
        {t('ups.title')}: {t('ups.unavailable')}
      {/if}
    </a>
  {/if}

  {#if pw}
    <a class="usv-zeile" href="/energy" data-testid="power-line">
      <span class="led ok" aria-hidden="true"></span>
      {t('pw.line', { w: num(pw.estimate.total_watts, 1), c: new Intl.NumberFormat(undefined, { style: 'currency', currency: pw.cost.currency }).format(pw.cost.per_day), a: t('pw.acc.' + pw.estimate.accuracy) })}
    </a>
  {/if}

  <section class="anzeigen" aria-label={t('dash.jetzt')}>
    {#each anzeigen as a (a.name)}
      <a class="anzeige" href={a.href}>
        <span class="bezeichnung">{a.name} <span class="zusatz">{a.zusatz}</span></span>
        <span class="messwert">{a.wert}<span class="einheit">{a.einheit}</span></span>
        <svg class="funke" viewBox="0 0 100 36" preserveAspectRatio="none" aria-hidden="true">
          {#if a.d}<path class="linie" d={a.d} />{/if}
        </svg>
      </a>
    {/each}
  </section>

  <section class="abschnitt" aria-labelledby="tag-t">
    <div class="abschnitt-kopf">
      <h2 class="abschnittstitel" id="tag-t">{t('dash.tag')}</h2>
      <span class="neben">{t('dash.tag.neben')}</span>
      <a class="rechts textlink" href="/logs">{t('dash.tag.alle')}</a>
    </div>
    <Tagesspur {von} {bis} ereignisse={ereignisse.data?.events || []} vorgaenge={jobsState.list} snapshots={snapZeiten} netz={reihe(...netzNamen)} {einschalten} />
    {#if tagesliste.length}
      <ol class="tagesliste">
        {#each tagesliste as e, i (i)}
          <li><span class="led {ledVon(e.level)}" aria-hidden="true"></span><time class="num" datetime={new Date(e.time * 1000).toISOString()}>{#if new Date(e.time * 1000).toDateString() !== new Date().toDateString()}<span class="tag">{t('zeit.gestern')}</span>{/if}{new Date(e.time * 1000).toLocaleTimeString(i18n.lang === 'en' ? 'en-GB' : 'de-DE', { hour: '2-digit', minute: '2-digit' })}</time>{#if e.kind === 'update' && e.params?.details?.length}<PaketUpdate ereignis={e} />{:else}<span>{e.text}</span>{/if}</li>
        {/each}
      </ol>
    {:else if ereignisse.error}
      <p class="leise small">{t('dash.tag.fehler')}</p>
    {/if}
  </section>

  <div class="spalten">
    <section class="abschnitt" aria-labelledby="bereiche-t">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="bereiche-t">{t('dash.bereiche')}</h2></div>
      <div class="gruppe">
        {#each bereichZeilen as b (b.id)}
          <a class="zeile bereich" href={b.href}>
            <span class="led {leuchten[b.id].led}" class:pulsieren={leuchten[b.id].puls} aria-hidden="true"></span>
            <span class="mitte">
              <span class="titel">{t('area.' + b.id)}</span>
              <span class="text num">{b.text}</span>
              {#if b.balken != null}<span class="balken duenn" aria-hidden="true"><i style:width={b.balken + '%'}></i></span>{/if}
            </span>
            <span class="hinten"><Icon name="chevron" size={16} /></span>
          </a>
        {/each}
      </div>
    </section>

    <section class="abschnitt apps" aria-labelledby="apps-t">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="apps-t">{t('dash.apps')}</h2><a class="rechts textlink" href="/apps">{t('dash.apps.alle')}</a></div>
      <div class="gruppe apps-raster">
        {#each appListe.slice(0, 8) as a (a.id)}
          <a class="app" href={expandHost(a.url)} target="_blank" rel="noopener" title={expandHost(a.url)}>
            <span class="app-symbol gehaeuse">
              <Icon name={appIcon[a.icon] || a.icon || 'app'} size={22} />
              <span class="led {a.health?.state === 'up' ? 'ok' : a.health?.state === 'down' ? 'warn' : 'aus'}"></span>
            </span>
            <span class="app-text">
              <b>{a.name}</b>
              <span class="adresse">{(i18n.lang === 'en' && a.description_en) || a.description || expandHost(a.url).replace(/^https?:\/\//, '').replace(/\/$/, '')}</span>
            </span>
          </a>
        {/each}
      </div>
    </section>
  </div>
</div>

<style>
  .uebersicht {
    gap: var(--a-8) !important;
  }
  .lage {
    display: grid;
    grid-template-columns: 216px minmax(0, 1fr);
    gap: var(--a-9);
    align-items: center;
    padding-top: var(--a-2);
  }
  .lage.ohne-geraet {
    grid-template-columns: minmax(0, 1fr);
  }
  .lage-text {
    display: grid;
    gap: var(--a-4);
    min-width: 0;
  }
  .lage-text .frontblende {
    display: none;
  }
  .einleitung {
    font-size: 1.1875rem;
    line-height: 1.45;
    color: var(--text-2);
    max-width: 58ch;
    margin: 0;
    text-wrap: pretty;
  }
  .lage-zeilen {
    margin-top: var(--a-3);
    max-width: 760px;
    border-radius: var(--r-gruppe);
    overflow: hidden;
    border: 1px solid var(--linie);
    background: var(--flaeche);
    box-shadow: var(--kante-oben);
  }
  .lage-zeile {
    display: grid;
    grid-template-columns: 22px minmax(0, 1fr) auto;
    gap: var(--a-4);
    align-items: center;
    padding: 14px var(--a-5);
  }
  .lage-zeile + .lage-zeile {
    border-top: 1px solid var(--linie);
  }
  .lage-zeile .titel {
    font-weight: 620;
  }
  .lage-zeile .text {
    font-size: 0.875rem;
    color: var(--text-2);
  }

  .usv-zeile {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: var(--a-3, 8px) 0;
    color: inherit;
    text-decoration: none;
    font-size: var(--fs-sm);
  }
  .anzeigen {
    display: grid;
    grid-template-columns: repeat(5, minmax(0, 1fr));
    border-top: 1px solid var(--linie);
    border-bottom: 1px solid var(--linie);
  }
  .anzeige {
    display: grid;
    gap: 6px;
    padding: var(--a-5) var(--a-5) var(--a-4);
    border-left: 1px solid var(--linie);
    color: inherit;
    text-decoration: none;
    min-width: 0;
  }
  .anzeige:first-child {
    border-left: 0;
    padding-left: 0;
  }
  .anzeige:hover .bezeichnung {
    color: var(--taste);
  }
  .bezeichnung {
    display: flex;
    justify-content: space-between;
    gap: 8px;
    font-size: var(--t-sm);
    color: var(--text-3);
    white-space: nowrap;
  }
  .zusatz {
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .anzeige .messwert {
    font-size: 2.5rem;
    color: var(--text);
  }
  .funke {
    width: 100%;
    height: 36px;
    overflow: visible;
  }
  .funke .linie {
    fill: none;
    stroke: var(--kurve-2);
    stroke-width: 1.5;
    vector-effect: non-scaling-stroke;
  }

  .tagesliste {
    list-style: none;
    margin: var(--a-3) 0 0;
    padding: 0;
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 10px var(--a-8);
  }
  .tagesliste li {
    display: grid;
    grid-template-columns: 14px 64px minmax(0, 1fr);
    gap: 12px;
    align-items: baseline;
    color: var(--text-2);
  }
  .tagesliste .led {
    transform: translateY(-2px);
  }
  .tagesliste time {
    color: var(--text);
    font-weight: 620;
    text-align: right;
  }
  .tagesliste time .tag {
    display: block;
    font-size: var(--t-xs);
    font-weight: 500;
    color: var(--text-3);
    line-height: 1.1;
  }

  .spalten {
    display: grid;
    grid-template-columns: minmax(0, 7fr) minmax(0, 5fr);
    gap: var(--a-6) var(--a-7);
  }
  .bereich .led {
    width: 16px;
  }
  .bereich .mitte {
    display: grid;
    gap: 6px;
    min-width: 0;
  }
  .bereich .titel {
    font-stretch: 104%;
  }
  .bereich .balken {
    max-width: 260px;
    height: 5px;
  }
  .apps-raster {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .app {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    gap: 14px;
    align-items: center;
    padding: 14px var(--a-5);
    color: inherit;
    text-decoration: none;
    border-top: 1px solid var(--linie);
  }
  .app:nth-child(-n + 2) {
    border-top: 0;
  }
  .app:nth-child(2n) {
    border-left: 1px solid var(--linie);
  }
  .app:hover {
    background: var(--flaeche-2);
    color: inherit;
  }
  .app b {
    display: block;
    font-weight: 620;
  }
  .app-text {
    min-width: 0;
  }
  .adresse {
    display: block;
    font-size: var(--t-sm);
    color: var(--text-3);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  @media (prefers-reduced-motion: no-preference) {
    .einschalten .lage-text > :global(*) {
      animation: text-an 600ms var(--kurve-aus) both;
    }
    .einschalten .lage-text > :global(:nth-child(2)) {
      animation-delay: 1000ms;
    }
    .einschalten .lage-text > :global(:nth-child(3)) {
      animation-delay: 1120ms;
    }
    .einschalten .lage-text > :global(:nth-child(4)) {
      animation-delay: 1240ms;
    }
  }
  @keyframes text-an {
    from {
      opacity: 0;
      transform: translateY(10px);
    }
  }

  @container (max-width: 1200px) {
    .anzeigen {
      grid-template-columns: repeat(3, minmax(0, 1fr));
    }
    .anzeige:nth-child(4) {
      border-left: 0;
      padding-left: 0;
    }
    .anzeige:nth-child(n + 4) {
      border-top: 1px solid var(--linie);
    }
  }
  @container (max-width: 1023px) {
    .uebersicht {
      gap: var(--a-7) !important;
    }
    .lage {
      grid-template-columns: 1fr;
      gap: var(--a-4);
    }
    .lage > :global(.geraet) {
      display: none;
    }
    .lage-text .frontblende {
      display: inline-flex;
      justify-self: start;
    }
    .einleitung {
      font-size: 1.0625rem;
    }
    .lage-zeile {
      grid-template-columns: 22px minmax(0, 1fr);
      padding: 14px var(--a-4);
    }
    .lage-zeile > :global(.btn) {
      grid-column: 2;
      justify-self: start;
    }
    .anzeigen {
      grid-template-columns: repeat(2, minmax(0, 1fr));
      border: 0;
    }
    .anzeige,
    .anzeige:nth-child(4) {
      padding: var(--a-4) 0;
      border-left: 0;
      border-top: 1px solid var(--linie);
    }
    .anzeige:nth-child(2n) {
      padding-left: var(--a-4);
      border-left: 1px solid var(--linie);
    }
    .anzeige:nth-child(5) {
      display: none;
    }
    .anzeige .messwert {
      font-size: 2.125rem;
    }
    .tagesliste {
      grid-template-columns: 1fr;
    }
    .spalten {
      grid-template-columns: minmax(0, 1fr);
    }
    .apps {
      order: -1;
    }
    .apps-raster {
      grid-template-columns: repeat(4, minmax(0, 1fr));
      padding: 6px 0;
    }
    .app,
    .app:nth-child(-n + 2),
    .app:nth-child(2n) {
      border: 0;
      grid-template-columns: 1fr;
      justify-items: center;
      text-align: center;
      gap: 8px;
      padding: 10px 2px;
    }
    .app b {
      font-size: 12.5px;
      font-weight: 560;
      line-height: 1.25;
      max-width: 100%;
      overflow: hidden;
      text-overflow: ellipsis;
      display: -webkit-box;
      -webkit-line-clamp: 2;
      -webkit-box-orient: vertical;
    }
    .adresse,
    .bereich .balken {
      display: none;
    }
  }
  @container (max-width: 430px) {
    .apps-raster {
      grid-template-columns: repeat(3, minmax(0, 1fr));
    }
  }
</style>
