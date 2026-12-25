<script>
  // Initial setup: language, device name, time zone, mail, maintenance
  // window, certificate, backup partner, summary. Every step can be opened
  // on its own, skipped and repeated; progress is stored on the server.
  import PageHeader from '../components/PageHeader.svelte';
  import Icon from '../components/Icon.svelte';
  import Loading from '../components/Loading.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import Toggle from '../components/Toggle.svelte';
  import { setupIn, stepOut, statusOut, SETUP_PATH } from '../lib/setup-wire.js';
  import { api } from '../lib/api.js';
  import { toast } from '../lib/state.svelte.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { navigate, useRouter } from '../lib/router.svelte.js';
  import { i18n, setLang, t } from '../lib/i18n.svelte.js';
  import { dateTime, relTime } from '../lib/format.js';
  import { ta, stufeLed } from '../lib/texte-assistenten.js';

  const router = useRouter();
  let ee = $state(null);
  let fehler = $state(null);
  let aktiv = $state('');
  let busy = $state(false);

  async function laden() {
    try {
      ee = setupIn(await api('/api/initial-setup'));
      fehler = null;
      if (!aktiv) {
        const q = (router.query?.get?.('step') ?? router.query?.get?.('schritt'));
        aktiv = ee.schritte.includes(q) ? q : ee.schritte.find((s) => ee.progress.schritte[s].status === 'offen') || 'fertig';
      }
    } catch (e) {
      fehler = e;
    }
  }
  laden();

  const schritte = $derived(ee?.schritte || []);
  const index = $derived(schritte.indexOf(aktiv));
  const status = (s) => ee?.progress.schritte[s]?.status || 'offen';

  function weiter() {
    if (index >= 0 && index < schritte.length - 1) aktiv = schritte[index + 1];
  }
  function zurueck() {
    if (index > 0) aktiv = schritte[index - 1];
  }
  function neuladenNachNeustart(erg) {
    if (erg?.restart || erg?.neustart) {
      toast(ta('ee.neustart'), 'ok', 9000);
      setTimeout(() => location.reload(), 9000);
    }
  }
  async function markieren(schritt, st, dann = true) {
    busy = true;
    try {
      const d = setupIn(await api('/api/initial-setup/step', { method: 'POST', body: { step: stepOut(schritt), status: statusOut(st) } }));
      ee.progress = d.progress;
      if (dann) weiter();
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      busy = false;
    }
  }
  async function setzen(pfad, wert) {
    busy = true;
    try {
      const d = setupIn(await api('/api/initial-setup/' + (SETUP_PATH[pfad] || pfad), { method: 'POST', body: { value: wert } }));
      ee.progress = d.progress;
      ee.werte = d.werte;
      toast(ta('ee.gespeichert'));
      neuladenNachNeustart(d.result);
      weiter();
      return true;
    } catch (e) {
      toast(e.message, 'error', 8000);
      return false;
    } finally {
      busy = false;
    }
  }

  // ---- language
  let sprache = $state(i18n.lang);
  let vorgabe = $state(false);
  async function spracheSpeichern() {
    await setLang(sprache);
    if (vorgabe && ee.werte.sprache !== sprache) await setzen('sprache', sprache);
    else await markieren('sprache', 'erledigt');
  }

  // ---- name
  let titel = $state('');
  $effect(() => {
    if (ee && !titel) titel = ee.werte.titel || ee.werte.hostname || '';
  });

  // ---- time zone
  let zonen = $state([]);
  let zone = $state('');
  $effect(() => {
    if (aktiv === 'zeitzone' && !zonen.length) {
      api('/api/initial-setup/timezones')
        .then((d) => (zonen = d.zones))
        .catch(() => {});
    }
    if (ee && !zone) zone = ee.werte.timezone || 'Europe/Berlin';
  });

  // ---- mail (nasmelder channel)
  let melder = $state(null);
  let mailPass = $state('');
  let empfaenger = $state('');
  let testet = $state(false);
  $effect(() => {
    if ((aktiv === 'mail' || aktiv === 'fertig') && melder === null) {
      melder = false;
      api('/api/notifications/settings')
        .then((d) => {
          melder = d;
          empfaenger = (d.channels?.mail?.to || []).join(', ');
        })
        .catch(() => (melder = { available: false }));
    }
  });
  async function mailSpeichern() {
    busy = true;
    try {
      const body = structuredClone($state.snapshot(melder.channels));
      body.mail.to = empfaenger.split(/[,\s]+/).filter(Boolean);
      if (mailPass) body.mail.password = mailPass;
      const d = await api('/api/notifications/settings', { method: 'POST', body });
      melder = d;
      mailPass = '';
      busy = false;
      await markieren('mail', 'erledigt');
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      busy = false;
    }
  }
  async function mailTesten() {
    testet = true;
    try {
      const d = await api('/api/notifications/test', { method: 'POST', body: { channel: 'mail' } });
      toast(d.ok ? ta('ee.mail.testOk') : ta('ee.mail.testFehler', { o: d.output || '' }), d.ok ? 'ok' : 'error', 8000);
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      testet = false;
    }
  }

  // ---- maintenance window
  let zeit = $state('');
  $effect(() => {
    if (ee && !zeit) zeit = ee.werte.neustart.zeit || '03:30';
  });

  // ---- certificate and backup partner (summaries)
  let zert = $state(null);
  let partner = $state(null);
  $effect(() => {
    if ((aktiv === 'zertifikat' || aktiv === 'fertig') && zert === null) {
      zert = false;
      api('/api/assistants/certificates')
        .then((d) => (zert = d))
        .catch(() => (zert = { certificates: [] }));
    }
    if ((aktiv === 'sicherung' || aktiv === 'fertig') && partner === null) {
      partner = false;
      api('/api/assistants/backup-partner')
        .then((d) => (partner = d))
        .catch(() => (partner = { tunnel: [], jobs: [] }));
    }
  });
  const portalZert = $derived(zert?.certificates?.find((z) => z.source === 'portal') || null);

  // ---- whole flow
  async function spaeter() {
    try {
      await api('/api/initial-setup/cancel', { method: 'POST', body: {} });
    } catch {}
    navigate('/assistants');
  }
  async function vonVorn() {
    if (!(await confirm({ title: ta('ee.neu.t'), detail: ta('ee.neu.d'), confirmLabel: ta('ee.neu') }))) return;
    const d = await api('/api/initial-setup/reset', { method: 'POST', body: {} });
    ee.progress = d.progress;
    aktiv = schritte[0];
  }
  async function abschliessen() {
    await markieren('fertig', 'erledigt', false);
    toast(ta('ee.fertig.ok'));
    navigate('/');
  }

  function wertVon(s) {
    const w = ee.werte;
    switch (s) {
      case 'sprache':
        return i18n.lang === 'en' ? 'English' : 'Deutsch';
      case 'name':
        return w.titel || w.hostname;
      case 'zeitzone':
        return w.timezone || '–';
      case 'mail':
        return melder?.channels?.mail?.enabled ? (melder.channels.mail.to || []).join(', ') || melder.channels.mail.host : '–';
      case 'neustart':
        return w.neustart.zeit || '–';
      case 'zertifikat':
        return portalZert ? `${portalZert.name} · ${portalZert.days} d` : '–';
      case 'sicherung':
        return partner ? ta('ee.sich.stand', { t: partner.tunnel.length, a: partner.jobs.length }) : '–';
    }
    return '';
  }
</script>

<div class="page ersteinrichtung">
  <PageHeader title={ta('ee.titel')} intro={ta('ee.intro')}>
    <button class="btn small ghost" type="button" onclick={vonVorn} disabled={!ee}><Icon name="undo" size={15} />{ta('ee.neu')}</button>
    <button class="btn small" type="button" onclick={spaeter}>{ta('ee.spaeter')}</button>
  </PageHeader>

  {#if fehler}
    <ErrorState title={fehler.message} onretry={laden} />
  {:else if !ee}
    <Loading rows={6} />
  {:else}
    <div class="hinweis warn sicherung"><span class="led warn" aria-hidden="true"></span><div class="text">{ta('ee.backup')}</div><span></span></div>
    <div class="ablauf">
      <nav class="liste" aria-label={ta('ee.titel')}>
        <ol>
          {#each schritte as s, i (s)}
            <li>
              <button type="button" class="eintrag" class:aktiv={aktiv === s} aria-current={aktiv === s ? 'step' : undefined} onclick={() => (aktiv = s)}>
                <span class="nr num" data-status={status(s)} aria-hidden="true">{#if status(s) === 'erledigt'}<Icon name="ok" size={15} />{:else}{i + 1}{/if}</span>
                <span class="name">{ta('ee.s.' + s)}</span>
                <span class="sr-only">({ta('ee.status.' + status(s))})</span>
              </button>
            </li>
          {/each}
        </ol>
        {#if ee.progress.completed}<p class="leise small">{ta('ee.abgeschlossen', { t: relTime(ee.progress.completed) })}</p>{/if}
      </nav>

      <section class="panel schritt" aria-labelledby="ee-h">
        <div class="kopf">
          <span class="leise small">{ta('ee.schritt', { i: index + 1, n: schritte.length })}</span>
          <h2 id="ee-h" tabindex="-1">{ta('ee.s.' + aktiv)}</h2>
          {#if status(aktiv) !== 'offen'}<span class="etikett {status(aktiv) === 'erledigt' ? 'ok' : ''}">{ta('ee.status.' + status(aktiv))}</span>{/if}
        </div>

        {#if aktiv === 'sprache'}
          <p class="muted">{ta('ee.sprache.d')}</p>
          <div class="sprachen" role="radiogroup" aria-label={ta('ee.s.sprache')}>
            {#each [['en', 'English'], ['de', 'Deutsch']] as [code, name] (code)}
              <label class="wahl" class:gewaehlt={sprache === code}><input type="radio" name="sprache" value={code} bind:group={sprache} /><span>{name}</span></label>
            {/each}
          </div>
          <Toggle bind:checked={vorgabe} label={ta('ee.sprache.vorgabe')} />
          <div class="knoepfe">
            <button class="btn ghost" type="button" disabled={busy} onclick={() => markieren('sprache', 'uebersprungen')}>{ta('ee.ueberspringen')}</button>
            <button class="btn primary" type="button" disabled={busy} onclick={spracheSpeichern}>{ta('ee.speichernWeiter')}</button>
          </div>
        {:else if aktiv === 'name'}
          <p class="muted">{ta('ee.name.d')}</p>
          <form class="formular" onsubmit={(e) => { e.preventDefault(); setzen('name', titel.trim()); }}>
            <div class="field">
              <label for="ee-titel">{ta('ee.name.label')}</label>
              <input id="ee-titel" class="input" maxlength="40" bind:value={titel} autocomplete="off" required />
              <span class="leise small">{ta('ee.name.host', { h: ee.werte.hostname })}</span>
            </div>
            <div class="knoepfe">
              <button class="btn ghost" type="button" onclick={zurueck}>{ta('ee.zurueck')}</button>
              <button class="btn ghost" type="button" disabled={busy} onclick={() => markieren('name', 'uebersprungen')}>{ta('ee.ueberspringen')}</button>
              <button class="btn primary" type="submit" disabled={busy || !titel.trim()}>{ta('ee.speichernWeiter')}</button>
            </div>
          </form>
        {:else if aktiv === 'zeitzone'}
          <p class="muted">{ta('ee.zone.d')}</p>
          <form class="formular" onsubmit={(e) => { e.preventDefault(); setzen('zeitzone', zone); }}>
            <div class="field">
              <label for="ee-zone">{ta('ee.zone.label')}</label>
              <select id="ee-zone" class="input" bind:value={zone}>
                {#if !zonen.includes(zone)}<option value={zone}>{zone}</option>{/if}
                {#each zonen as z (z)}<option value={z}>{z}</option>{/each}
              </select>
              <span class="leise small">{ta('ee.zone.jetzt', { z: ee.werte.timezone || '–' })}</span>
            </div>
            <div class="knoepfe">
              <button class="btn ghost" type="button" onclick={zurueck}>{ta('ee.zurueck')}</button>
              <button class="btn ghost" type="button" disabled={busy} onclick={() => markieren('zeitzone', 'uebersprungen')}>{ta('ee.ueberspringen')}</button>
              <button class="btn primary" type="submit" disabled={busy || !zone}>{ta('ee.speichernWeiter')}</button>
            </div>
          </form>
        {:else if aktiv === 'mail'}
          <p class="muted">{ta('ee.mail.d')}</p>
          {#if !melder}
            <Loading rows={3} />
          {:else if !melder.available}
            <p>{ta('ee.mail.keinPulse')}</p>
            <div class="knoepfe">
              <button class="btn ghost" type="button" onclick={zurueck}>{ta('ee.zurueck')}</button>
              <button class="btn primary" type="button" disabled={busy} onclick={() => markieren('mail', 'uebersprungen')}>{ta('ee.weiter')}</button>
            </div>
          {:else}
            {@const m = melder.channels.mail}
            <form class="formular" onsubmit={(e) => { e.preventDefault(); mailSpeichern(); }}>
              <Toggle bind:checked={m.enabled} label={ta('ee.mail.an')} />
              <div class="zwei">
                <div class="field"><label for="ee-host">{t('mel.mail.host')}</label><input id="ee-host" class="input" bind:value={m.host} placeholder="smtp.example.org" /></div>
                <div class="field"><label for="ee-port">{t('mel.mail.port')}</label><input id="ee-port" class="input num" type="number" min="1" max="65535" bind:value={m.port} /></div>
              </div>
              <div class="field"><label for="ee-sec">{t('mel.mail.sicherheit')}</label>
                <select id="ee-sec" class="input" bind:value={m.security}><option value="starttls">STARTTLS</option><option value="tls">TLS</option><option value="none">{t('mel.mail.ohne')}</option><option value="">{t('mel.mail.auto')}</option></select></div>
              <div class="zwei">
                <div class="field"><label for="ee-user">{t('mel.mail.user')}</label><input id="ee-user" class="input" autocomplete="off" bind:value={m.username} /></div>
                <div class="field"><label for="ee-pass">{t('login.password')}</label><input id="ee-pass" class="input" type="password" autocomplete="new-password" bind:value={mailPass} placeholder={m.password_set ? t('mel.gesetzt') : ''} /></div>
              </div>
              <div class="field"><label for="ee-from">{t('mel.mail.von')}</label><input id="ee-from" class="input" bind:value={m.from} /></div>
              <div class="field"><label for="ee-to">{t('mel.mail.an')}</label><input id="ee-to" class="input" bind:value={empfaenger} /><span class="leise small">{t('mel.mail.an.d')}</span></div>
              <p class="leise small">{ta('ee.mail.mehr')} <a class="textlink" href="/notifications">{t('nav.notifications')}</a></p>
              <div class="knoepfe">
                <button class="btn ghost" type="button" onclick={zurueck}>{ta('ee.zurueck')}</button>
                <button class="btn ghost" type="button" disabled={busy} onclick={() => markieren('mail', 'uebersprungen')}>{ta('ee.ueberspringen')}</button>
                <button class="btn" type="button" disabled={testet || !m.enabled} onclick={mailTesten}>{ta('ee.mail.test')}</button>
                <button class="btn primary" type="submit" disabled={busy}>{ta('ee.speichernWeiter')}</button>
              </div>
            </form>
          {/if}
        {:else if aktiv === 'neustart'}
          <p class="muted">{ta('ee.neustart.d')}</p>
          {#if !ee.werte.neustart.present}
            <p>{ta('ee.neustart.keinApt')}</p>
            <div class="knoepfe">
              <button class="btn ghost" type="button" onclick={zurueck}>{ta('ee.zurueck')}</button>
              <button class="btn primary" type="button" disabled={busy} onclick={() => markieren('neustart', 'uebersprungen')}>{ta('ee.weiter')}</button>
            </div>
          {:else}
            <form class="formular" onsubmit={(e) => { e.preventDefault(); setzen('neustart', zeit); }}>
              <div class="field schmal">
                <label for="ee-zeit">{ta('ee.neustart.label')}</label>
                <input id="ee-zeit" class="input num" type="time" step="60" bind:value={zeit} required />
                <span class="leise small">{ee.werte.neustart.zeit ? ta('ee.neustart.quelle', { z: ee.werte.neustart.zeit, f: ee.werte.neustart.source }) : ta('ee.neustart.keine')}</span>
              </div>
              <div class="knoepfe">
                <button class="btn ghost" type="button" onclick={zurueck}>{ta('ee.zurueck')}</button>
                <button class="btn ghost" type="button" disabled={busy} onclick={() => markieren('neustart', 'uebersprungen')}>{ta('ee.ueberspringen')}</button>
                <button class="btn primary" type="submit" disabled={busy || !/^\d\d:\d\d$/.test(zeit)}>{ta('ee.speichernWeiter')}</button>
              </div>
            </form>
          {/if}
        {:else if aktiv === 'zertifikat'}
          <p class="muted">{ta('ee.zert.d')}</p>
          {#if !zert}
            <Loading rows={2} />
          {:else if portalZert}
            <div class="zusammen">
              <span class="led {stufeLed[portalZert.level] || 'aus'}" aria-hidden="true"></span>
              <div>
                <div class="titel">{ta('ee.zert.portal')}: {portalZert.name || portalZert.file}</div>
                {#if portalZert.present}<div class="leise small">{portalZert.issuer} · {ta('z.bis', { d: dateTime(portalZert.to) })}{#if portalZert.self_signed} · {ta('z.selbst')}{/if}</div>{/if}
              </div>
            </div>
          {/if}
          <div class="knoepfe">
            <button class="btn ghost" type="button" onclick={zurueck}>{ta('ee.zurueck')}</button>
            <a class="btn" href="/certificates"><Icon name="shieldCheck" size={16} />{ta('ee.zert.oeffnen')}</a>
            <button class="btn ghost" type="button" disabled={busy} onclick={() => markieren('zertifikat', 'uebersprungen')}>{ta('ee.ueberspringen')}</button>
            <button class="btn primary" type="button" disabled={busy} onclick={() => markieren('zertifikat', 'erledigt')}>{ta('ee.passt')}</button>
          </div>
        {:else if aktiv === 'sicherung'}
          <p class="muted">{ta('ee.sich.d')}</p>
          {#if !partner}
            <Loading rows={2} />
          {:else}
            <div class="zusammen">
              <span class="led {partner.tunnel.length || partner.jobs.length ? 'ok' : 'aus'}" aria-hidden="true"></span>
              <div class="titel">{ta('ee.sich.stand', { t: partner.tunnel.length, a: partner.jobs.length })}</div>
            </div>
          {/if}
          <div class="knoepfe">
            <button class="btn ghost" type="button" onclick={zurueck}>{ta('ee.zurueck')}</button>
            <a class="btn" href="/backup-partner"><Icon name="archive" size={16} />{ta('ee.sich.oeffnen')}</a>
            <button class="btn ghost" type="button" disabled={busy} onclick={() => markieren('sicherung', 'uebersprungen')}>{ta('ee.ueberspringen')}</button>
            <button class="btn primary" type="button" disabled={busy} onclick={() => markieren('sicherung', 'erledigt')}>{ta('ee.passt')}</button>
          </div>
        {:else if aktiv === 'fertig'}
          <p class="muted">{ta('ee.fertig.d')}</p>
          <dl class="uebersicht">
            {#each schritte.filter((s) => s !== 'fertig') as s (s)}
              <div class="zeile-ue">
                <dt><button type="button" class="textlink" onclick={() => (aktiv = s)}>{ta('ee.s.' + s)}</button></dt>
                <dd>{wertVon(s)}</dd>
                <dd><span class="etikett {status(s) === 'erledigt' ? 'ok' : status(s) === 'uebersprungen' ? '' : 'warn'}">{ta('ee.status.' + status(s))}</span></dd>
              </div>
            {/each}
          </dl>
          <div class="knoepfe">
            <button class="btn ghost" type="button" onclick={zurueck}>{ta('ee.zurueck')}</button>
            <button class="btn primary" type="button" disabled={busy} onclick={abschliessen}><Icon name="ok" size={16} />{ta('ee.fertig.knopf')}</button>
          </div>
        {/if}
      </section>
    </div>
  {/if}
</div>

<style>
  .ersteinrichtung {
    container-type: inline-size;
  }
  .sicherung {
    margin-bottom: var(--a-4);
  }
  .ablauf {
    display: grid;
    grid-template-columns: minmax(200px, 240px) minmax(0, 1fr);
    gap: var(--a-6);
    align-items: start;
  }
  .liste ol {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 2px;
  }
  .eintrag {
    display: flex;
    align-items: center;
    gap: var(--a-3);
    width: 100%;
    padding: 8px 10px;
    border: 0;
    border-radius: var(--r-bedien);
    background: transparent;
    color: var(--text);
    font: inherit;
    text-align: left;
    cursor: pointer;
  }
  .eintrag:hover {
    background: var(--flaeche-2);
  }
  .eintrag.aktiv {
    background: var(--taste-weich);
    font-weight: 620;
  }
  .eintrag:focus-visible {
    outline: 2px solid var(--focus);
    outline-offset: 1px;
  }
  .nr {
    display: grid;
    place-items: center;
    flex: none;
    width: 26px;
    height: 26px;
    border-radius: 50%;
    background: var(--flaeche-3);
    font-size: var(--t-sm);
    font-weight: 650;
  }
  .nr[data-status='erledigt'] {
    background: var(--ok-weich);
    color: var(--ok-text);
  }
  .nr[data-status='uebersprungen'] {
    background: transparent;
    box-shadow: 0 0 0 1.5px var(--text-3) inset;
    color: var(--text-3);
  }
  .aktiv .nr {
    background: var(--taste);
    color: var(--taste-text);
  }
  .schritt {
    display: grid;
    gap: var(--a-5);
    max-width: 760px;
  }
  .schritt p {
    margin: 0;
  }
  .kopf {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: var(--a-2) var(--a-3);
  }
  .kopf > span:first-child {
    flex-basis: 100%;
  }
  .kopf h2 {
    margin: 0;
    font-size: 1.375rem;
    font-stretch: var(--breit);
  }
  .formular {
    display: grid;
    gap: var(--a-4);
  }
  .zwei {
    display: grid;
    grid-template-columns: 2fr 1fr;
    gap: var(--a-3);
  }
  .schmal {
    max-width: 220px;
  }
  .sprachen {
    display: flex;
    gap: var(--a-3);
    flex-wrap: wrap;
  }
  .wahl {
    display: inline-flex;
    align-items: center;
    gap: var(--a-2);
    padding: 12px 18px;
    border: 1px solid var(--linie-2);
    border-radius: var(--r-bedien);
    cursor: pointer;
    font-weight: 560;
  }
  .wahl.gewaehlt {
    border-color: var(--taste);
    box-shadow: 0 0 0 1px var(--taste);
  }
  .knoepfe {
    display: flex;
    flex-wrap: wrap;
    justify-content: flex-end;
    gap: var(--a-2);
  }
  .knoepfe > :first-child {
    margin-right: auto;
  }
  .zusammen {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    gap: var(--a-3);
    align-items: center;
  }
  .zusammen .titel {
    font-weight: 600;
  }
  .uebersicht {
    margin: 0;
    display: grid;
  }
  .zeile-ue {
    display: grid;
    grid-template-columns: minmax(140px, 200px) minmax(0, 1fr) auto;
    gap: var(--a-3);
    align-items: center;
    padding: 10px 0;
    border-top: 1px solid var(--linie);
  }
  .zeile-ue:first-child {
    border-top: 0;
  }
  .zeile-ue dd {
    margin: 0;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .zeile-ue .textlink {
    border: 0;
    background: none;
    padding: 0;
    color: var(--taste);
    font: inherit;
    font-weight: 600;
    cursor: pointer;
  }
  @container (max-width: 760px) {
    .ablauf {
      grid-template-columns: minmax(0, 1fr);
    }
    .liste ol {
      position: relative; /* holds the absolutely placed sr-only texts inside the scroller */
      display: flex;
      overflow-x: auto;
      gap: var(--a-1);
    }
    .eintrag .name {
      white-space: nowrap;
    }
    .zwei {
      grid-template-columns: minmax(0, 1fr);
    }
    .zeile-ue {
      grid-template-columns: minmax(0, 1fr) auto;
    }
    .zeile-ue dd:nth-of-type(1) {
      grid-column: 1 / -1;
      grid-row: 2;
      color: var(--text-2);
    }
  }
</style>
