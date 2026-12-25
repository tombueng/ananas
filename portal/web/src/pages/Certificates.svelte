<script>
  // Certificates: every certificate the device uses (portal, nginx, Cockpit,
  // Let's Encrypt), expiry levels 30/14/7 days, monitoring by Pulse, Let's
  // Encrypt renewal, own certificate for the portal, DNS validation guide.
  import PageHeader from '../components/PageHeader.svelte';
  import Icon from '../components/Icon.svelte';
  import Loading from '../components/Loading.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { api } from '../lib/api.js';
  import { app, toast } from '../lib/state.svelte.js';
  import { confirm, confirmState } from '../lib/confirm.svelte.js';
  import { openJob } from '../lib/jobs.svelte.js';
  import { dateTime, relTime } from '../lib/format.js';
  import { t } from '../lib/i18n.svelte.js';
  import { ta, stufeLed, stufeEtikett, stufeKey, schlechteste } from '../lib/texte-assistenten.js';

  const daten = resource('/api/assistants/certificates');
  const u = $derived(daten.data);
  const liste = $derived(u?.certificates || []);
  const aktive = $derived(liste.filter((z) => !z.inactive));
  const probleme = $derived(aktive.filter((z) => z.present && z.level !== 'ok'));
  const gesamt = $derived(schlechteste(aktive.map((z) => z.level)));

  // ---- monitoring by Pulse
  let abgewaehlt = $state({});
  const vorschlag = $derived(liste.filter((z) => z.present && !z.monitored && !z.inactive));
  const gewaehlt = $derived(vorschlag.filter((z) => !abgewaehlt[z.file]).map((z) => z.file));
  let ueberwacht = $state(false);
  async function ueberwachen() {
    ueberwacht = true;
    try {
      const n = gewaehlt.length;
      daten.data = await api('/api/assistants/certificates/watch', { method: 'POST', body: { files: gewaehlt } });
      toast(ta('z.ue.ok', { n }));
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      ueberwacht = false;
    }
  }

  // ---- Let's Encrypt
  async function erneuern(c) {
    const ok = await confirm({ title: ta('z.le.erneuern.t', { n: c.name }), detail: ta('z.le.erneuern.d'), confirmLabel: ta('z.le.erneuern'), option: ta('z.le.erzwingen') });
    if (!ok) return;
    try {
      const ref = await api('/api/assistants/certificates/renew', { method: 'POST', body: { name: c.name, enforce: !!confirmState.optionValue } });
      openJob(ref, ta('z.le.job', { n: c.name }));
    } catch (e) {
      toast(e.message, 'error', 8000);
    }
  }
  function methode(c, le) {
    if (c.authenticator === 'webroot') return le.hook_port80 ? ta('z.le.httpUpnp') : ta('z.le.http', { w: c.webroot || '–' });
    if (c.authenticator?.startsWith('dns')) return ta('z.le.dns', { a: c.authenticator });
    return c.authenticator || '–';
  }

  // ---- own certificate
  let certText = $state('');
  let keyText = $state('');
  let pruefung = $state(null);
  let prueft = $state(false);
  let spielt = $state(false);
  let ergebnis = $state(null);
  async function pruefen() {
    prueft = true;
    ergebnis = null;
    try {
      pruefung = await api('/api/assistants/certificates/check', { method: 'POST', body: { certificate: certText, key: keyText } });
    } catch (e) {
      toast(e.message, 'error', 8000);
    } finally {
      prueft = false;
    }
  }
  async function einspielen() {
    if (!(await confirm({ title: ta('z.up.einspielen.t'), detail: ta('z.up.einspielen.d'), confirmLabel: ta('z.up.einspielen') }))) return;
    spielt = true;
    try {
      ergebnis = await api('/api/assistants/certificates/install', { method: 'POST', body: { certificate: certText, key: keyText } });
      certText = keyText = '';
      pruefung = null;
      daten.reload();
      if (ergebnis.restart) setTimeout(() => location.reload(), 9000);
    } catch (e) {
      if (e.body?.check) pruefung = e.body.check;
      toast(e.message, 'error', 8000);
    } finally {
      spielt = false;
    }
  }
  async function dateiLesen(ev, ziel) {
    const f = ev.currentTarget.files?.[0];
    if (!f || f.size > 64 * 1024) return;
    const text = await f.text();
    if (ziel === 'cert') certText = text;
    else keyText = text;
    pruefung = null;
  }
  async function beispiel() {
    try {
      const b = await api('/api/assistants/certificates/example');
      certText = b.certificate;
      keyText = b.key;
      pruefung = null;
    } catch (e) {
      toast(e.message, 'error');
    }
  }
  const problemText = (p) => ta('z.p.' + p.code, { d: /^\d{4}-\d\d-\d\dT/.test(p.detail || '') ? dateTime(Date.parse(p.detail) / 1000) : p.detail || '' });

  // ---- DNS validation
  let dnsName = $state('');
  let dnsZiel = $state('');
  let dns = $state(null);
  let dnsLaeuft = $state(false);
  $effect(() => {
    if (!dnsName && u) dnsName = u.letsencrypt?.certificates?.[0]?.name || (location.hostname.includes('.') && !/^[\d.]+$/.test(location.hostname) ? location.hostname : '');
  });
  async function dnsPruefen() {
    dnsLaeuft = true;
    try {
      const q = new URLSearchParams({ name: dnsName.trim() });
      if (dnsZiel.trim()) q.set('target', dnsZiel.trim());
      dns = await api('/api/assistants/dns?' + q);
    } catch (e) {
      dns = null;
      toast(e.message, 'error', 8000);
    } finally {
      dnsLaeuft = false;
    }
  }
  async function kopieren(text) {
    try {
      await navigator.clipboard.writeText(text);
      toast(t('common.copied'));
    } catch {}
  }

  function ablauf(z) {
    if (z.days < 0) return ta('z.abgelaufenSeit', { t: relTime(z.to) });
    return ta('z.tage', { n: z.days });
  }
  let offen = $state({});
</script>

<div class="page zertifikate">
  <PageHeader title={ta('z.titel')} intro={ta('z.intro')}>
    <button class="btn small" type="button" onclick={() => daten.reload()}><Icon name="refresh" size={15} />{t('common.refresh')}</button>
  </PageHeader>

  {#if daten.loading}
    <Loading rows={5} />
  {:else if daten.error}
    <ErrorState title={daten.error.message} onretry={() => daten.reload()} />
  {:else}
    {#if probleme.length}
      <div class="hinweis {gesamt === 'notice' ? 'blau' : gesamt === 'warning' ? 'warn' : 'fehler'}" role="status">
        <span class="led {stufeLed[gesamt]}" aria-hidden="true"></span>
        <div><div class="titel">{ta('z.problem', { n: probleme.length })}</div><div class="text">{ta('z.problem.d')}</div></div>
        <span></span>
      </div>
    {:else if aktive.length}
      <div class="hinweis" role="status">
        <span class="led ok" aria-hidden="true"></span>
        <div><div class="titel">{ta('z.alleGut')}</div></div>
        <span></span>
      </div>
    {/if}

    <section class="abschnitt" aria-labelledby="z-liste">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="z-liste">{ta('z.liste')}</h2></div>
      {#if !liste.length}
        <EmptyState icon="shield" title={ta('z.leer')} detail={ta('z.leer.d')} />
      {:else}
        <div class="gruppe">
          {#each liste as z (z.id)}
            <div class="zeile zert" class:inaktiv={z.inactive}>
              <span class="led {z.inactive ? 'aus' : stufeLed[z.level]}" aria-hidden="true"></span>
              <span class="mitte">
                <span class="kopfzeile">
                  <span class="titel">{z.present ? z.name || z.names[0] || '–' : z.file.split('/').pop()}</span>
                  <span class="etikett">{ta('z.quelle.' + z.source)}</span>
                  {#if z.letsencrypt}<span class="etikett blau">{ta('z.le')}</span>{/if}
                  {#if z.self_signed}<span class="etikett">{ta('z.selbst')}</span>{/if}
                  {#if z.inactive}<span class="etikett">{ta('z.inaktiv')}</span>{/if}
                </span>
                {#if z.present}
                  <span class="text block">{z.issuer} · {ta('z.bis', { d: dateTime(z.to) })}</span>
                {:else}
                  <span class="text block fehlertext">{z.error === 'missing' ? ta('z.fehlt') : ta('z.unlesbar', { e: z.error })}</span>
                {/if}
                {#if z.usage.length}<span class="verw">{#each z.usage as v (v)}<span class="kennung">{v}</span>{/each}</span>{/if}
                {#if offen[z.id]}
                  <dl class="werte details">
                    <dt>{ta('z.datei')}</dt><dd class="kennung">{z.file}</dd>
                    {#if z.key}<dt>{ta('z.schluessel')}</dt><dd class="kennung">{z.key}</dd>{/if}
                    {#if z.present}
                      <dt>{ta('z.namen')}</dt><dd>{z.names.join(', ') || '–'}</dd>
                      <dt>{ta('z.typ')}</dt><dd>{z.key_type}</dd>
                      <dt>{ta('z.kette')}</dt><dd class="num">{z.chain}</dd>
                      <dt>{ta('z.fingerabdruck')}</dt><dd class="kennung fp">{z.fingerprint}</dd>
                    {/if}
                  </dl>
                {/if}
              </span>
              <span class="hinten rechts">
                {#if z.present && !z.inactive}
                  <span class="etikett {stufeEtikett[z.level]}" title={ta('stufe.' + stufeKey(z.level))}>{ablauf(z)}</span>
                {/if}
                {#if u.pulse.present && z.present}
                  {#if z.monitored}
                    <span class="ue" title={ta('z.ueberwacht')}><Icon name="shieldCheck" size={16} label={ta('z.ueberwacht')} /></span>
                  {:else if !z.inactive}
                    <label class="ue waehlen" title={ta('z.ue.waehlen')}><input type="checkbox" checked={!abgewaehlt[z.file]} onchange={(e) => (abgewaehlt[z.file] = !e.currentTarget.checked)} aria-label={ta('z.ue.waehlen') + ': ' + z.file} /></label>
                  {/if}
                {/if}
                <button class="btn small ghost" type="button" aria-expanded={!!offen[z.id]} onclick={() => (offen[z.id] = !offen[z.id])}>{ta('z.details')}</button>
              </span>
            </div>
          {/each}
        </div>
      {/if}
    </section>

    <section class="abschnitt" aria-labelledby="z-ue">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="z-ue">{ta('z.ue.titel')}</h2></div>
      {#if !u.pulse.present}
        <p class="leise">{ta('z.ue.keinPulse')}</p>
      {:else}
        <div class="panel ueberwachung">
          <p>{ta('z.ue.text', { w: u.pulse.warn_days, k: u.pulse.critical_days })}</p>
          {#if u.pulse.error}<p class="fehlertext">{u.pulse.error}</p>{/if}
          {#if !u.pulse.active}<p class="leise">{ta('z.ue.aus')}</p>{/if}
          {#if vorschlag.length}
            <div class="knoepfe">
              <span>{ta('z.ue.vorschlag', { n: vorschlag.length })}</span>
              <button class="btn primary" type="button" disabled={!gewaehlt.length || ueberwacht} onclick={ueberwachen}><Icon name="shieldCheck" size={16} />{ta('z.ue.knopf', { n: gewaehlt.length })}</button>
            </div>
          {/if}
        </div>
      {/if}
    </section>

    <section class="abschnitt" aria-labelledby="z-le">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="z-le">{ta('z.le.titel')}</h2></div>
      {#if !u.letsencrypt.present || !u.letsencrypt.certificates.length}
        <div class="panel"><p><b>{ta('z.le.nicht')}</b></p><p class="leise">{ta('z.le.nicht.d')}</p></div>
      {:else}
        {#if !u.letsencrypt.certbot}<p class="fehlertext">{ta('z.le.keinCertbot')}</p>{/if}
        {#each u.letsencrypt.certificates as c (c.name)}
          <div class="panel le">
            <div class="le-kopf">
              <span class="led {stufeLed[c.level]}" aria-hidden="true"></span>
              <h3>{c.name}</h3>
              {#if c.staging}<span class="etikett warn">{ta('z.le.staging')}</span>{/if}
              <button class="btn small" type="button" disabled={!u.letsencrypt.certbot} onclick={() => erneuern(c)}><Icon name="refresh" size={15} />{ta('z.le.erneuern')}</button>
            </div>
            <dl class="werte">
              <dt>{ta('z.namen')}</dt><dd>{c.domains.join(', ') || '–'}</dd>
              <dt>{ta('z.bis', { d: '' }).trim()}</dt><dd>{c.to ? dateTime(c.to) + ' · ' + ablauf(c) : c.error}</dd>
              <dt>{ta('z.le.methode')}</dt><dd>{methode(c, u.letsencrypt)}</dd>
              <dt>{ta('z.le.lauf')}</dt>
              <dd>
                {#if u.letsencrypt.run}
                  <span class="status {u.letsencrypt.run.ok ? '' : 'fehler'}"><span class="led {u.letsencrypt.run.ok ? 'ok' : 'fehler'}" aria-hidden="true"></span><span class="wort">{u.letsencrypt.run.ok ? ta('z.le.laufOk', { t: relTime(u.letsencrypt.run.time) }) : ta('z.le.laufFehler', { t: relTime(u.letsencrypt.run.time) })}</span></span>
                  {#if u.letsencrypt.run.message}<span class="block leise small">{u.letsencrypt.run.message}</span>{/if}
                {:else}{ta('z.le.laufUnbekannt')}{/if}
              </dd>
            </dl>
            <p class="leise small">{ta('z.le.auto')}{#if u.le_deployed}{' '}{ta('z.le.verteilt')}{/if}</p>
          </div>
        {/each}
      {/if}
    </section>

    <section class="abschnitt" aria-labelledby="z-up">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="z-up">{ta('z.up.titel')}</h2></div>
      <div class="panel upload">
        <p class="muted">{ta('z.up.text')}</p>
        {#if ergebnis}
          <div class="hinweis" role="status">
            <span class="led ok" aria-hidden="true"></span>
            <div>
              <div class="titel">{ta('z.up.fertig', { f: ergebnis.file })}</div>
              {#if ergebnis.restart}<div class="text">{ta('z.up.neustart')}</div>{/if}
              {#if ergebnis.backup}<div class="text kennung">{ta('z.up.sicherung', { d: ergebnis.backup })}</div>{/if}
            </div>
            <span></span>
          </div>
          {#if ergebnis.le_deployed}<div class="hinweis warn"><span class="led warn" aria-hidden="true"></span><div class="text">{ta('z.up.leWarnung')}</div><span></span></div>{/if}
        {/if}
        <div class="zwei">
          <div class="field">
            <label for="z-cert">{ta('z.up.cert')}</label>
            <textarea id="z-cert" class="input pem" rows="8" spellcheck="false" autocomplete="off" bind:value={certText} oninput={() => (pruefung = null)} placeholder="-----BEGIN CERTIFICATE-----"></textarea>
            <label class="datei btn small ghost"><Icon name="fileStack" size={15} />{ta('z.up.datei')}<input type="file" accept=".pem,.crt,.cer,.txt" onchange={(e) => dateiLesen(e, 'cert')} /></label>
          </div>
          <div class="field">
            <label for="z-key">{ta('z.up.key')}</label>
            <textarea id="z-key" class="input pem" rows="8" spellcheck="false" autocomplete="off" bind:value={keyText} oninput={() => (pruefung = null)} placeholder="-----BEGIN PRIVATE KEY-----"></textarea>
            <span class="leise small">{ta('z.up.key.d')}</span>
            <label class="datei btn small ghost"><Icon name="key" size={15} />{ta('z.up.datei')}<input type="file" accept=".pem,.key,.txt" onchange={(e) => dateiLesen(e, 'key')} /></label>
          </div>
        </div>
        <div class="knoepfe">
          {#if app.meta?.mock}<button class="btn ghost" type="button" onclick={beispiel}>{ta('z.up.beispiel')}</button>{/if}
          <button class="btn" type="button" disabled={!certText.trim() || prueft} onclick={pruefen}>{ta('z.up.pruefen')}</button>
          <button class="btn primary" type="button" disabled={!pruefung?.ok || spielt} onclick={einspielen}>{ta('z.up.einspielen')}</button>
        </div>
        {#if pruefung}
          <div class="ergebnis" aria-live="polite">
            <h3>{ta('z.up.ergebnis')}</h3>
            <p class="status {pruefung.ok ? '' : 'fehler'}"><span class="led {pruefung.ok ? 'ok' : 'fehler'}" aria-hidden="true"></span><span class="wort">{pruefung.ok ? ta('z.up.ok') : ta('z.up.nichtOk')}</span></p>
            {#if pruefung.certificate}
              <dl class="werte">
                <dt>{ta('z.namen')}</dt><dd>{pruefung.certificate.names.join(', ') || '–'}</dd>
                <dt>{ta('z.aussteller')}</dt><dd>{pruefung.certificate.issuer}</dd>
                <dt>{ta('z.bis', { d: '' }).trim()}</dt><dd>{dateTime(pruefung.certificate.to)} · {ablauf(pruefung.certificate)}</dd>
                <dt>{ta('z.typ')}</dt><dd>{pruefung.certificate.key_type}</dd>
                <dt>{ta('z.kette')}</dt>
                <dd><ol class="kette">{#each pruefung.chain as g, i (i)}<li>{g.name} <span class="leise">← {g.issuer}</span></li>{/each}</ol></dd>
                {#if pruefung.trusted}<dt></dt><dd>{ta('z.up.vertraut')}</dd>{/if}
              </dl>
            {/if}
            {#if pruefung.problems.length}
              <ul class="probleme">
                {#each pruefung.problems as p, i (i)}
                  <li class:fehler={p.error}><Icon name={p.error ? 'danger' : 'warn'} size={16} />{problemText(p)}</li>
                {/each}
              </ul>
            {/if}
          </div>
        {/if}
      </div>
    </section>

    <section class="abschnitt" aria-labelledby="z-dns">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="z-dns">{ta('z.dns.titel')}</h2></div>
      <div class="panel dns">
        <p class="muted">{ta('z.dns.text')}</p>
        <ol class="schritte">
          <li>{ta('z.dns.s1')}</li>
          <li>
            {ta('z.dns.s2')}
            <div class="tabelle-rahmen">
              <table class="eintrag">
                <thead><tr><th>{ta('z.dns.eintrag')}</th><th>{ta('z.dns.typ')}</th><th>{ta('z.dns.wert')}</th><th><span class="sr-only">{t('common.copy')}</span></th></tr></thead>
                <tbody>
                  <tr>
                    <td class="kennung">_acme-challenge.{dnsName || '<name>'}</td>
                    <td>CNAME</td>
                    <td class="kennung">{dnsZiel || ta('z.dns.deinZiel')}</td>
                    <td><button class="btn small ghost" type="button" onclick={() => kopieren(`_acme-challenge.${dnsName} CNAME ${dnsZiel}`)} aria-label={t('common.copy')}><Icon name="copy" size={15} /></button></td>
                  </tr>
                </tbody>
              </table>
            </div>
          </li>
          <li>
            {ta('z.dns.s3')}
            <form class="dns-form" onsubmit={(e) => { e.preventDefault(); dnsPruefen(); }}>
              <div class="field"><label for="dns-name">{ta('z.dns.name')}</label><input id="dns-name" class="input kennung" bind:value={dnsName} placeholder="nas.example.org" autocomplete="off" /></div>
              <div class="field"><label for="dns-ziel">{ta('z.dns.ziel')}</label><input id="dns-ziel" class="input kennung" bind:value={dnsZiel} placeholder="…auth.acme-dns.io" autocomplete="off" /></div>
              <button class="btn" type="submit" disabled={!dnsName.trim() || dnsLaeuft}>{ta('z.dns.pruefen')}</button>
            </form>
            {#if dns}
              <p class="status {dns.matches ? '' : 'warn'}" aria-live="polite">
                <span class="led {dns.matches ? 'ok' : 'warn'}" aria-hidden="true"></span>
                <span class="wort">
                  {#if dns.matches}{ta('z.dns.passt')}
                  {:else if dns.cname}{ta('z.dns.anders', { c: dns.cname })}
                  {:else if dns.error && dns.error !== 'not_found'}{ta('z.dns.fehler', { e: dns.error })}
                  {:else}{ta('z.dns.fehlt')}{/if}
                </span>
              </p>
              {#if dns.cname}<p class="kennung small">{dns.entry} → {dns.cname}</p>{/if}
              {#if dns.txt.length}<p class="small">{ta('z.dns.txt')}: <span class="kennung">{dns.txt.join(', ')}</span></p>{/if}
            {/if}
          </li>
          <li>{ta('z.dns.s4')} <a class="textlink" href="/help/assistenten#dns-bestaetigung-ohne-offenen-port">{t('nav.help')}</a></li>
        </ol>
      </div>
    </section>
  {/if}
</div>

<style>
  .zertifikate {
    container-type: inline-size;
  }
  .block {
    display: block;
  }
  .zert {
    align-items: start;
  }
  .zert > .led {
    margin-top: 9px;
  }
  .zert.inaktiv .titel {
    color: var(--text-2);
  }
  .mitte {
    display: grid;
    gap: 4px;
    min-width: 0;
  }
  .kopfzeile {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--a-2);
  }
  .verw {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 10px;
    font-size: var(--t-xs);
    color: var(--text-3);
  }
  .details {
    margin-top: var(--a-2);
    font-size: var(--t-sm);
  }
  .fp {
    font-size: var(--t-xs);
    word-break: break-all;
  }
  .rechts {
    flex-wrap: wrap;
    justify-content: flex-end;
  }
  .ue {
    display: inline-flex;
    color: var(--ok-text);
  }
  .ue.waehlen {
    padding: 4px;
    cursor: pointer;
  }
  .fehlertext {
    color: var(--fehler-text);
  }
  .panel p {
    margin: 0;
  }
  .ueberwachung,
  .upload,
  .dns,
  .le {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: var(--a-4);
  }
  .knoepfe {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: flex-end;
    gap: var(--a-3);
  }
  .knoepfe > span {
    margin-right: auto;
  }
  .le-kopf {
    display: flex;
    align-items: center;
    gap: var(--a-3);
    flex-wrap: wrap;
  }
  .le-kopf h3 {
    font-size: 1.0625rem;
    margin: 0;
    margin-right: auto;
  }
  .zwei {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: var(--a-4);
  }
  .pem {
    min-height: 9rem;
    padding: 10px 12px;
    font-family: var(--schrift-code);
    font-size: var(--t-xs);
    resize: vertical;
  }
  .datei {
    justify-self: start;
    position: relative;
    cursor: pointer;
  }
  .datei input {
    position: absolute;
    inset: 0;
    opacity: 0;
    cursor: pointer;
  }
  .ergebnis {
    display: grid;
    gap: var(--a-3);
    padding-top: var(--a-4);
    border-top: 1px solid var(--linie);
  }
  .ergebnis h3 {
    font-size: 1rem;
    margin: 0;
  }
  .kette {
    margin: 0;
    padding-left: 1.2em;
  }
  .probleme {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--a-2);
  }
  .probleme li {
    display: flex;
    gap: var(--a-2);
    align-items: start;
    color: var(--warn-text);
  }
  .probleme li.fehler {
    color: var(--fehler-text);
  }
  .probleme :global(svg) {
    flex: none;
    margin-top: 2px;
  }
  .schritte {
    margin: 0;
    padding-left: 1.4em;
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: var(--a-4);
  }
  .schritte li > :global(*) {
    margin-top: var(--a-2);
  }
  .tabelle-rahmen {
    position: relative;
    overflow-x: auto;
  }
  .eintrag {
    border-collapse: collapse;
    font-size: var(--t-sm);
    width: 100%;
  }
  .eintrag th,
  .eintrag td {
    text-align: left;
    padding: 6px 10px;
    border-bottom: 1px solid var(--linie);
  }
  .eintrag th {
    color: var(--text-3);
    font-weight: 600;
  }
  .dns-form {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) auto;
    gap: var(--a-3);
    align-items: end;
  }
  @container (max-width: 760px) {
    .zwei,
    .dns-form {
      grid-template-columns: minmax(0, 1fr);
    }
    .zert {
      grid-template-columns: auto minmax(0, 1fr);
    }
    .zert .rechts {
      grid-column: 2;
      justify-content: flex-start;
    }
  }
</style>
