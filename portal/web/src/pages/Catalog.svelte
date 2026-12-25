<script>
  import AppIcon from '../components/AppIcon.svelte';
  // App catalogue: checked apps that run on this NAS. Install pulls the image
  // and starts the stack as a job; remove keeps the data unless asked.
  import PageHeader from '../components/PageHeader.svelte';
  import Icon from '../components/Icon.svelte';
  import Loading from '../components/Loading.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import Startzugang from '../components/Startzugang.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { api } from '../lib/api.js';
  import { confirm, confirmState } from '../lib/confirm.svelte.js';
  import { openJob, jobFuerApp } from '../lib/jobs.svelte.js';
  import Fortschritt from '../components/Fortschritt.svelte';
  import AppVerlauf from '../components/AppVerlauf.svelte';
  import AppProgress from '../components/AppProgress.svelte';
  import Access from '../components/Access.svelte';
  import { tg } from '../lib/texte-gateway.js';
  import { toast } from '../lib/state.svelte.js';
  import { useRouter } from '../lib/router.svelte.js';
  import { t, i18n } from '../lib/i18n.svelte.js';
  import { tk } from '../lib/texte-katalog.js';
  import { expandHost, num, ibytes } from '../lib/format.js';

  const katalog = resource('/api/catalog', { interval: 30_000 });
  // /catalog?q=name opens the list already filtered (links from other pages)
  const route = useRouter();
  let filter = $state(route.query?.get('q') || '');
  let kategorie = $state('');

  const apps = $derived(katalog.data?.apps || []);
  const kategorien = $derived([...new Set(apps.map((a) => a.category))].sort());
  const sichtbar = $derived(
    apps.filter((a) => (!kategorie || a.category === kategorie) && (!filter || (a.name + ' ' + a.description + ' ' + (a.description_en || '') + ' ' + (a.synology ? 'synology ' + a.synology : '')).toLowerCase().includes(filter.toLowerCase()))),
  );
  const installiert = $derived(sichtbar.filter((a) => a.installed));
  const verfuegbar = $derived(sichtbar.filter((a) => !a.installed));
  const symbol = { Medien: 'video', Dateien: 'folder', Netzwerk: 'network', Haushalt: 'home', Werkzeuge: 'sliders', Sicherheit: 'lock', System: 'settings' };
  let mehr = $state({});
  // apps without a web interface (game servers): ports instead of a link, no gateway
  const dienst = (a) => !!a.service;
  const portText = (p) => `${p.port}/${p.proto.toUpperCase()}`;
  const portHinweis = (p) => (i18n.lang === 'en' && p.hint_en ? p.hint_en : p.hint) || '';
  // texts that mention the app gateway get a short explanation and a link to the help
  const nenntGateway = (text) => /app[- ]gateway/i.test(text || '');
  const langtext = (a) => (i18n.lang === 'en' && a.long_description_en ? a.long_description_en : a.long_description) || '';
  const beschreibung = (a) => (i18n.lang === 'en' && a.description_en ? a.description_en : a.description);
  const hinweis = (a) => {
    if (ssoSup(a) === 'ja' && katalog.data?.sso_available && (a.notice_sso || a.notice_sso_en)) {
      return i18n.lang === 'en' && a.notice_sso_en ? a.notice_sso_en : a.notice_sso;
    }
    return i18n.lang === 'en' && a.notice_en ? a.notice_en : a.notice;
  };
  // answers of the API are English (yes|manual|no, active|local|incomplete|none|manual, already|skipped|error);
  // the texts and styles here still use the German suffixes
  const SSO_SUP = { yes: 'ja', manual: 'manuell', no: 'nein' };
  const SSO_ST = { active: 'aktiv', local: 'lokal', incomplete: 'unvollstaendig', none: 'keine', manual: 'manuell' };
  const STEP_ST = { already: 'schon', skipped: 'uebersprungen', error: 'fehler', ok: 'ok' };
  const ssoSup = (a) => SSO_SUP[a.sso_support] || a.sso_support;
  const keinSso = (a) => (i18n.lang === 'en' && a.no_sso_en ? a.no_sso_en : a.no_sso);
  const ssoZustand = (a) => SSO_ST[a.customization?.sso] || (ssoSup(a) === 'nein' ? 'keine' : ssoSup(a) === 'manuell' ? 'manuell' : 'offen');
  const ssoText = (a) => {
    const z = ssoZustand(a);
    // the server copies the German no_sso text into the state: then take the language-aware catalog text
    if (z === 'keine' || z === 'manuell') return a.customization?.text && a.customization.text !== a.no_sso ? a.customization.text : keinSso(a);
    return a.customization?.text || '';
  };
  const ssoLed = { aktiv: 'ok', lokal: 'aus', unvollstaendig: 'warn', keine: 'aus', manuell: 'aus', offen: 'aus' };
  // architecture: apps the device cannot run are greyed out with the reason
  const archNein = (a) => a.runs_here === false;
  const archGrund = (a) => tk('kk.arch.nicht', { a: (a.arch || []).join(', '), h: katalog.data?.host_arch || '?' });
  // backup line: dump + exclusions as the template says; last dump of the installed app
  function sicherungText(a) {
    const b = a.backup;
    if (!b) return tk('kk.sich.dateien');
    const teile = [];
    if (b.dump_command) teile.push(tk('kk.sich.dump', { f: b.dump_file }));
    if (b.exclude?.length) teile.push(tk('kk.sich.aus', { n: b.exclude.length }));
    if (b.quiesce === 'stop') teile.push(tk('kk.sich.stop'));
    else if (b.quiesce === 'snapshot') teile.push(tk('kk.sich.snapshot'));
    return teile.join(tk('kk.sich.und')) || tk('kk.sich.dateien');
  }
  function dumpText(a) {
    const d = a.backup?.last_dump;
    if (!a.backup?.dump_command) return '';
    if (!d) return tk('kk.sich.noch');
    if (!d.ok) return tk('kk.sich.fehler', { e: d.error || '?' });
    if (d.skipped) return tk('kk.sich.uebersprungen', { e: d.error || '?' });
    return tk('kk.sich.letzter', { z: zeit(d.time), g: ibytes(d.size_b, 1) });
  }
  let verlauf_offen = $state({});
  const zeit = (z) => (z ? new Date(z * 1000).toLocaleString(i18n.lang === 'en' ? 'en-GB' : 'de-DE') : '');
  const gw = resource('/api/gateway', { interval: 60_000 });
  let zugang_offen = $state({});
  let protokoll = $state({});
  const adresse = (a) => expandHost(`${a.web_scheme || 'http'}://{host}:${a.web_port}${a.web_path || '/'}`);

  // start passwords from the install answer: shown once, then the job
  let zugang = $state(null);
  let wartenderJob = null;

  async function installieren(a) {
    const ok = await confirm({
      title: t('kat.install.titel', { a: a.name }),
      detail: hinweis(a) || t('kat.install.text'),
      items: [
        t('kat.install.ordner', { d: `${katalog.data.apps_dir}/${a.id}` }),
        t('kat.install.ram', { n: num(a.memory_mb) }),
        t('kat.install.ports', { p: (a.ports || []).join(', ') || '–' }),
        t('kat.install.lizenz', { l: a.license }),
      ],
      confirmLabel: t('kat.install', { a: a.name }),
    });
    if (!ok) return;
    try {
      const ref = await api(`/api/catalog/${encodeURIComponent(a.id)}/install`, { method: 'POST', body: { accept_notice: !!a.needs_ack } });
      if (ref?.credentials?.length) {
        wartenderJob = [ref, t('kat.install.job', { a: a.name })];
        zugang = { app: a.name, credentials: ref.credentials };
      } else openJob(ref, t('kat.install.job', { a: a.name }));
      katalog.reload();
    } catch (e) {
      toast(e.message, 'error', 8000);
    }
  }

  async function anpassen(a) {
    const ok = await confirm({
      title: tk('kk.nochmal.titel', { a: a.name }),
      detail: tk('kk.nochmal.text'),
      option: ssoSup(a) === 'ja' && katalog.data?.sso_available ? tk('kk.lokalAus') : '',
      confirmLabel: tk('kk.nochmal'),
    });
    if (!ok) return;
    try {
      const body = {};
      if (confirmState.optionValue) body.local_off = true;
      const ref = await api(`/api/catalog/${encodeURIComponent(a.id)}/customization`, { method: 'POST', body });
      openJob(ref, tk('kk.nochmal.job', { a: a.name }));
      katalog.reload();
    } catch (e) {
      toast(e.message, 'error', 8000);
    }
  }

  async function datenLoeschen(a) {
    const ok = await confirm({
      title: tk('kk.daten.titel', { a: a.name }),
      detail: tk('kk.daten.text', { d: a.dir || `${katalog.data.apps_dir}/${a.id}` }),
      confirmLabel: tk('kk.daten.bestaetigen'),
      danger: true,
      typeName: a.id,
    });
    if (!ok) return;
    try {
      const ref = await api(`/api/catalog/${encodeURIComponent(a.id)}/remove`, { method: 'POST', body: { delete_data: true, confirm: a.id, remove_image: false } });
      openJob(ref, tk('kk.daten.job', { a: a.name }));
      katalog.reload();
    } catch (e) {
      toast(e.message, 'error', 8000);
    }
  }

  async function reparieren(a) {
    try {
      const ref = await api(`/api/catalog/${encodeURIComponent(a.id)}/repair`, { method: 'POST', body: {} });
      openJob(ref, t('kat.repair.job', { a: a.name }));
      katalog.reload();
    } catch (e) {
      toast(e.message, 'error', 8000);
    }
  }

  async function entfernen(a) {
    const ok = await confirm({
      title: t('kat.remove.titel', { a: a.name }),
      detail: t('kat.remove.text'),
      option: t('kat.remove.image'),
      confirmLabel: t('kat.remove'),
    });
    if (!ok) return;
    try {
      const ref = await api(`/api/catalog/${encodeURIComponent(a.id)}/remove`, { method: 'POST', body: { delete_data: false, remove_image: confirmState.optionValue } });
      openJob(ref, t('kat.remove.job', { a: a.name }));
      katalog.reload();
    } catch (e) {
      toast(e.message, 'error', 8000);
    }
  }
</script>

<div class="page">
  <PageHeader title={t('nav.catalog')} intro={t('kat.intro')} />

  {#if katalog.loading}
    <Loading rows={6} />
  {:else if katalog.error}
    <ErrorState title={t('kat.fehler')} detail={katalog.error.message} onretry={() => katalog.reload()} />
  {:else if !katalog.data.available}
    <EmptyState icon="package" title={t('kat.aus')} detail={katalog.data.error || ''} />
  {:else}
    <div class="toolbar">
      <input class="input suche" type="search" placeholder={t('kat.suchen')} aria-label={t('kat.suchen')} bind:value={filter} />
      <div class="segment" role="group" aria-label={t('kat.kategorie')}>
        <button type="button" aria-pressed={!kategorie} onclick={() => (kategorie = '')}>{t('kat.alle')}</button>
        {#each kategorien as k (k)}<button type="button" aria-pressed={kategorie === k} onclick={() => (kategorie = k)}>{k}</button>{/each}
      </div>
    </div>

    <AppProgress />

    {#if installiert.length}
      <section class="abschnitt" aria-labelledby="kat-inst">
        <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="kat-inst">{t('kat.installiert')}</h2></div>
        <div class="gruppe">
          {#each installiert as a (a.id)}
            <div class="zeile">
              <span class="app-symbol gehaeuse"><AppIcon id={a.id} name={a.name} size={30} /><span class="led {a.running ? 'ok' : 'warn'}"></span></span>
              <span>
                <span class="titel">{a.name}</span>
                <span class="text block">{t('kat.laeuft', { r: a.running, c: a.containers })}</span>
                {#if a.running < Math.max(a.containers, 1) && !jobFuerApp(a.id)}
                  <span class="text block fehlertext" data-testid="defekt-{a.id}">{a.containers ? t('kat.defekt.teil') : t('kat.defekt.keiner')}</span>
                {/if}
                {#if jobFuerApp(a.id)}<Fortschritt job={jobFuerApp(a.id)} />{/if}
                {#if a.synology}<span class="text block leise small">{tk('kk.ersatz', { s: a.synology })}</span>{/if}
                {#if dienst(a)}
                  <span class="text block dienst" data-testid="dienst-{a.id}">
                    <b>{tk('kk.dienst.ports')}:</b>
                    {#each a.service.ports as p, i (p.proto + p.port)}{i ? ', ' : ''}<span class="kennung">{portText(p)}</span>{/each}
                    <span class="leise">({tk('kk.dienst.frei')})</span>
                  </span>
                {/if}
                <span class="text block anmeldung" data-testid="anmeldung-{a.id}">
                  <span class="led {ssoLed[ssoZustand(a)]}" aria-hidden="true"></span>
                  <b>{tk('kk.login')}:</b> {tk('kk.sso.' + ssoZustand(a))}{#if ssoZustand(a) === 'aktiv'}{#if a.customization?.registration_off}, {tk('kk.reg.aus')}{/if}, {a.customization?.local_off ? tk('kk.lokal.aus') : tk('kk.lokal.bleibt')}{:else if ssoText(a)}{' '}({ssoText(a)}){#if nenntGateway(ssoText(a))}{' '}<a class="textlink gw-hilfe" href="/help/gateway" title={tk('kk.gw.erklaerung')}>{tk('kk.gw.was')}</a>{/if}{/if}
                </span>
                <span class="text block anmeldung" data-testid="sicherung-{a.id}">
                  <span class="led {a.backup?.last_dump && !a.backup.last_dump.ok ? 'warn' : 'aus'}" aria-hidden="true"></span>
                  <b>{tk('kk.sich')}:</b> {sicherungText(a)}{#if dumpText(a)}{" "}<span class="leise">({dumpText(a)})</span>{/if}
                </span>
                {#if a.running}<AppVerlauf id={a.id} />{/if}
                {#if a.customization}
                  <button class="textlink protokoll-knopf" type="button" aria-expanded={!!protokoll[a.id]} onclick={() => (protokoll[a.id] = !protokoll[a.id])}>
                    {protokoll[a.id] ? tk('kk.protokoll.zu') : tk('kk.protokoll')}
                  </button>
                  {#if protokoll[a.id]}
                    <div class="protokoll">
                      <p class="leise small">{a.customization.time ? tk('kk.zeit', { z: zeit(a.customization.time) }) : tk('kk.nie')}</p>
                      {#if a.customization.steps?.length}
                        <ul>
                          {#each a.customization.steps as sc, i (i)}
                            <li><span class="led {STEP_ST[sc.status] === 'fehler' ? 'fehler' : sc.status === 'ok' ? 'ok' : 'aus'}" aria-hidden="true"></span>{sc.name}: {tk('kk.schritt.' + STEP_ST[sc.status])}{sc.text ? ' – ' + sc.text : ''}</li>
                          {/each}
                        </ul>
                      {/if}
                      {#if a.customization.protocol?.length}<pre class="kennung">{a.customization.protocol.join('\n')}</pre>{/if}
                    </div>
                  {/if}
                {/if}
              </span>
              <span class="hinten">
                {#if !dienst(a) && (a.customization || ssoSup(a))}
                  <button class="btn small ghost" type="button" onclick={() => anpassen(a)}>{tk('kk.nochmal')}</button>
                {/if}
                {#if dienst(a)}
                  <a class="btn small" href="/ports"><Icon name="router" size={15} />{tk('kk.dienst.frei.link')}</a>
                {:else}
                  <a class="btn small" href={a.https_url || adresse(a)} target="_blank" rel="noopener"><Icon name="external" size={15} />{t('apps.open')}</a>
                {/if}
                <button class="btn small ghost" type="button" aria-expanded={!!verlauf_offen[a.id]} onclick={() => (verlauf_offen[a.id] = !verlauf_offen[a.id])}>{verlauf_offen[a.id] ? tk('kk.verlauf.zu') : tk('kk.verlauf')}</button>
                {#if !dienst(a)}
                  <button class="btn small ghost" type="button" aria-expanded={!!zugang_offen[a.id]} onclick={() => (zugang_offen[a.id] = !zugang_offen[a.id])}>{zugang_offen[a.id] ? tg('gw.access.close') : tg('gw.access.open')}</button>
                {/if}
                {#if a.running < Math.max(a.containers, 1) && !jobFuerApp(a.id)}
                  <button class="btn small primary" type="button" data-testid="reparieren-{a.id}" onclick={() => reparieren(a)}>{t('kat.repair')}</button>
                {/if}
                <button class="btn small ghost danger" type="button" onclick={() => entfernen(a)}>{t('kat.remove')}</button>
              </span>
            </div>
            {#if verlauf_offen[a.id]}<div class="zugang-zeile"><AppVerlauf id={a.id} modus="detail" /></div>{/if}
            {#if zugang_offen[a.id] && !dienst(a)}<div class="zugang-zeile"><Access {gw} kind="app" id={a.id} name={a.name} onchange={() => katalog.reload()} /></div>{/if}
          {/each}
        </div>
      </section>
    {/if}

    <section class="abschnitt" aria-labelledby="kat-verf">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="kat-verf">{t('kat.verfuegbar')}</h2><span class="neben">{t('kat.logos')}</span></div>
      {#if !verfuegbar.length}<p class="leise">{filter || kategorie ? t('kat.nichtsGefunden') : t('kat.alleDa')}</p>{/if}
      <div class="raster">
        {#each verfuegbar as a (a.id)}
          <article class="gruppe karte" class:grau={archNein(a)} data-testid="karte-{a.id}">
            <div class="karte-kopf">
              <span class="app-symbol gehaeuse"><AppIcon id={a.id} name={a.name} size={30} /></span>
              <div>
                <h3>{a.name}</h3>
                <span class="leise small">{a.category}, {a.license}</span>
              </div>
            </div>
            <p class="beschreibung">{beschreibung(a)}</p>
            {#if langtext(a)}
              <button class="textlink" type="button" aria-expanded={!!mehr[a.id]} onclick={() => (mehr[a.id] = !mehr[a.id])}>{mehr[a.id] ? t('kat.weniger') : t('kat.mehr')}</button>
              {#if mehr[a.id]}<div class="langtext">{#each langtext(a).split(/\n\s*\n/) as absatz}<p>{absatz}</p>{/each}</div>{/if}
            {/if}
            {#if jobFuerApp(a.id)}<Fortschritt job={jobFuerApp(a.id)} />{/if}
            {#if a.synology}<p class="ersatz small leise" data-testid="ersatz-{a.id}">{tk('kk.ersatz', { s: a.synology })}</p>{/if}
            <dl class="werte klein">
              <dt>{t('kat.ram')}</dt><dd>{num(a.memory_mb)} MB</dd>
              {#if dienst(a)}
                <dt>{tk('kk.dienst.ports')}</dt><dd class="kennung" data-testid="ports-{a.id}">{a.service.ports.map(portText).join(', ')}</dd>
              {:else}
                <dt>{t('kat.adresse')}</dt><dd class="kennung">:{a.web_port}</dd>
              {/if}
            </dl>
            {#if dienst(a)}
              <ul class="dienst-ports" data-testid="dienst-{a.id}">
                {#each a.service.ports as p (p.proto + p.port)}
                  <li><span class="kennung">{portText(p)}</span>{#if portHinweis(p)}{' – '}{portHinweis(p)}{/if}</li>
                {/each}
              </ul>
              <p class="konflikt"><span class="led warn" aria-hidden="true"></span>{tk('kk.dienst.frei')}. <a class="textlink" href="/ports">{tk('kk.dienst.frei.link')}</a></p>
              <p class="konflikt leise">{tk('kk.dienst.keinWeb')}</p>
            {/if}
            {#if archNein(a)}
              <p class="konflikt" data-testid="arch-nein-{a.id}"><span class="led warn" aria-hidden="true"></span>{archGrund(a)}</p>
            {:else if a.arch?.length}
              <p class="konflikt leise" title={tk('kk.arch.titel')}>{tk('kk.arch.liste', { a: a.arch.join(', ') })}</p>
            {/if}
            {#if a.conflicts?.length}
              <p class="konflikt"><span class="led warn" aria-hidden="true"></span>{a.conflicts[0]}</p>
            {:else if a.data_present}
              <p class="konflikt"><span class="led aus" aria-hidden="true"></span>{t('kat.daten')}</p>
            {/if}
            {#if ssoSup(a)}
              <p class="konflikt" title={ssoSup(a) === 'ja' ? '' : keinSso(a)}>
                <span class="led {ssoSup(a) === 'ja' && katalog.data.sso_available ? 'ok' : 'aus'}" aria-hidden="true"></span>
                {ssoSup(a) === 'ja' ? (katalog.data.sso_available ? tk('kk.moeglich') : tk('kk.moeglich.aus')) : ssoSup(a) === 'nein' ? tk('kk.keine') : tk('kk.manuell')}
                {#if ssoSup(a) !== 'ja' && nenntGateway(keinSso(a))}<a class="textlink gw-hilfe" href="/help/gateway" title={tk('kk.gw.erklaerung')}>{tk('kk.gw.was')}</a>{/if}
              </p>
            {/if}
            <div class="fuss">
              <a class="textlink" href={a.homepage} target="_blank" rel="noopener">{t('kat.web')}</a>
              <span class="fuss-knoepfe">
                {#if a.data_present && !a.installed && !a.conflicts?.length}
                  <button class="btn small ghost danger" type="button" onclick={() => datenLoeschen(a)}>{tk('kk.daten.loeschen')}</button>
                {/if}
                <button class="btn small primary" type="button" disabled={a.conflicts?.length > 0 || archNein(a)} title={archNein(a) ? archGrund(a) : undefined} onclick={() => installieren(a)}><Icon name="plus" size={15} />{t('kat.install.kurz')}</button>
              </span>
            </div>
          </article>
        {/each}
      </div>
    </section>
  {/if}
</div>

<Startzugang
  bind:zugang
  onfertig={() => {
    if (wartenderJob) openJob(...wartenderJob);
    wartenderJob = null;
  }}
/>

<style>
  .fehlertext {
    color: var(--fehler-text);
  }
  .suche {
    max-width: 300px;
  }
  .segment {
    display: inline-flex;
    flex-wrap: wrap;
    padding: 3px;
    gap: 2px;
    border-radius: 10px;
    background: var(--flaeche-3);
  }
  .segment button {
    height: 32px;
    padding: 0 12px;
    border: 0;
    border-radius: 7px;
    background: none;
    cursor: pointer;
    color: var(--text-2);
    font-size: 0.8125rem;
    font-weight: 560;
  }
  .segment button[aria-pressed='true'] {
    background: var(--flaeche);
    color: var(--text);
    box-shadow: var(--tiefe-1);
  }
  .block {
    display: block;
  }
  .raster {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(280px, 1fr));
    gap: var(--a-4);
  }
  .karte {
    display: grid;
    gap: var(--a-3);
    align-content: start;
    padding: var(--a-5);
  }
  .karte-kopf {
    display: flex;
    align-items: center;
    gap: 14px;
  }
  .karte h3 {
    font-stretch: 106%;
    font-size: 1.0625rem;
  }
  .ersatz {
    margin: 0;
  }
  .grau {
    background: var(--flaeche-2, var(--flaeche));
  }
  .grau .karte-kopf,
  .grau .beschreibung,
  .grau .werte {
    opacity: 0.55;
  }
  .beschreibung {
    margin: 0;
    color: var(--text-2);
    font-size: 0.9375rem;
  }
  .klein {
    font-size: 0.875rem;
    gap: 4px 16px;
  }
  .konflikt {
    display: flex;
    gap: 10px;
    align-items: center;
    margin: 0;
    font-size: var(--t-sm);
    color: var(--text-2);
  }
  .anmeldung {
    display: block;
  }
  .anmeldung .led {
    margin-right: 6px;
  }
  .protokoll-knopf {
    margin-top: 4px;
    border: 0;
    background: none;
    padding: 0;
    cursor: pointer;
    font-size: var(--t-sm);
  }
  .protokoll {
    margin-top: 6px;
    font-size: var(--t-sm);
  }
  .protokoll ul {
    margin: 4px 0;
    padding-left: 0;
    list-style: none;
  }
  .protokoll pre {
    max-height: 220px;
    overflow: auto;
    margin: 6px 0 0;
    padding: 8px 10px;
    border-radius: 8px;
    background: var(--flaeche-3);
    white-space: pre-wrap;
    font-size: 0.75rem;
  }
  .dienst-ports {
    margin: 0;
    padding: 0;
    list-style: none;
    font-size: var(--t-sm);
    color: var(--text-2);
  }
  .gw-hilfe {
    font-size: var(--t-sm);
    white-space: nowrap;
  }
  .zugang-zeile {
    padding: 0 var(--a-4) var(--a-3);
  }
  .fuss-knoepfe {
    display: inline-flex;
    gap: 8px;
  }
  .fuss {
    display: flex;
    align-items: center;
    justify-content: space-between;
    margin-top: var(--a-2);
  }
  .langtext p {
    margin: 0 0 var(--a-2);
    font-size: var(--t-sm);
    color: var(--text-2);
    line-height: 1.5;
  }
  /* narrow windows: buttons move below the text so it keeps a usable width */
  @container (max-width: 760px) {
    .zeile {
      grid-template-columns: auto minmax(0, 1fr);
    }
    .zeile .hinten {
      grid-column: 1 / -1;
      flex-wrap: wrap;
    }
  }
  @media (max-width: 760px) {
    .zeile {
      grid-template-columns: auto minmax(0, 1fr);
    }
    .zeile .hinten {
      grid-column: 1 / -1;
      flex-wrap: wrap;
    }
  }
</style>
