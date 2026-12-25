<script>
  // Apps (OpenID Connect clients) of the sign-in service: list, create,
  // edit, new secret (shown once), delete.
  import Icon from './Icon.svelte';
  import Dialog from './Dialog.svelte';
  import Toggle from './Toggle.svelte';
  import Segmented from './Segmented.svelte';
  import ErrorState from './ErrorState.svelte';
  import Loading from './Loading.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { toast, errorText } from '../lib/state.svelte.js';
  import { ta } from '../lib/texte-anmeldedienst.js';

  const apps = resource('/api/sign-in-service/clients');
  const konten = resource('/api/accounts');
  // regular accounts that could sign in to apps as normal users (no administrators, no tenant accounts)
  const normale = resource('/api/sign-in-service/standard-users');
  const d = $derived(apps.data);
  let q = $state('');
  const liste = $derived(
    (d?.clients || []).filter((a) => !q || (a.id + ' ' + a.name + ' ' + a.redirect_uris.join(' ')).toLowerCase().includes(q.toLowerCase())),
  );
  const MAX = 50;

  // ---------- checks in the browser (the server checks again) ----------
  const idRe = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/;
  const zeilen = (txt) =>
    txt
      .split('\n')
      .map((s) => s.trim())
      .filter(Boolean);

  function heimnetz(h) {
    h = h.toLowerCase().replace(/\.$/, '');
    if (h.startsWith('[')) {
      const a = h.slice(1, -1);
      return a === '::1' || /^f[cd]/.test(a) || /^fe[89ab]/.test(a);
    }
    const m = h.match(/^(\d+)\.(\d+)\.(\d+)\.(\d+)$/);
    if (m) {
      const a = +m[1];
      const b = +m[2];
      return a === 127 || a === 10 || (a === 172 && b >= 16 && b <= 31) || (a === 192 && b === 168) || (a === 169 && b === 254);
    }
    if (!h.includes('.')) return true;
    return ['.local', '.fritz.box', '.home.arpa', '.internal'].some((s) => h.endsWith(s));
  }

  function uriFehler(u) {
    if (/\s/.test(u)) return 'leerzeichen';
    if (u.includes('#')) return 'fragment';
    const m = u.match(/^([A-Za-z][A-Za-z0-9+.-]*):(.*)$/);
    if (!m) return 'absolut';
    const schema = m[1];
    if (schema !== 'http' && schema !== 'https') {
      if (u.includes('*')) return 'muster';
      return /^[a-z][a-z0-9+.-]*$/.test(schema) && schema.includes('.') ? '' : 'schema';
    }
    const r = u.match(/^https?:\/\/([^/?]*)([^?]*)(\?.*)?$/);
    if (!r || !r[1]) return 'host';
    let host = r[1];
    let port = '';
    if (host.startsWith('[')) {
      const i = host.indexOf(']');
      port = host.slice(i + 2);
      host = host.slice(0, i + 1);
    } else if (host.includes(':')) {
      [host, port] = host.split(':');
    }
    if (!host || host.includes('@')) return 'host';
    if (u.includes('*')) {
      const hostOk = !host.includes('*') || /^\*\.[^*]+\.[^*]+$/.test(host);
      const portOk = !port.includes('*') || port === '*';
      const pfad = r[2];
      const pfadOk = !pfad.includes('*') || (pfad.endsWith('/*') && !pfad.slice(0, -2).includes('*'));
      if (!hostOk || !portOk || !pfadOk || (r[3] || '').includes('*')) return 'muster';
    }
    if (schema === 'http' && !heimnetz(host.startsWith('*.') ? 'a' + host.slice(1) : host)) return 'http';
    return '';
  }

  function listenFehler(liste, pflicht) {
    if (pflicht && !liste.length) return [ta('ad.val.rueck.leer')];
    if (liste.length > MAX) return [ta('ad.val.zuviele', { n: MAX })];
    const out = [];
    liste.forEach((u, i) => {
      const f = uriFehler(u);
      if (f) out.push(ta('ad.val.zeile', { z: i + 1, m: ta('ad.val.' + f) }));
      else if (liste.indexOf(u) !== i) out.push(ta('ad.val.zeile', { z: i + 1, m: ta('ad.val.doppelt') }));
    });
    return out;
  }

  // ---------- dialog ----------
  let offen = $state(false);
  let neu = $state(true);
  let aktuell = $state(null); // the app being edited
  let form = $state({ id: '', name: '', art: 'vertraulich', pkce: false, rueck: '', abmelde: '', gruppen: [], nutzer: '', mfa: 'never', mfaHerkunft: [] });
  let beruehrt = $state({});
  let busy = $state(false);
  let serverFehler = $state(null); // {feld: [text]} of the last server check
  let prueft = $state(false);

  const spec = $derived({
    id: form.id.trim(),
    name: form.name.trim(),
    public: form.art === 'oeffentlich',
    require_pkce: form.art === 'oeffentlich' || form.pkce,
    redirect_uris: zeilen(form.rueck),
    post_logout_redirect_uris: zeilen(form.abmelde),
    allowed_groups: [...form.gruppen],
    allowed_users: zeilen(form.nutzer.replace(/[,;\s]+/g, '\n')),
    mfa: form.mfa,
    mfa_origins: form.mfa === 'from_origins' ? [...form.mfaHerkunft] : [],
  });
  const fehler = $derived({
    id: !spec.id ? ta('ad.val.pflicht') : !idRe.test(spec.id) ? ta('ad.val.id') : neu && d?.clients.some((a) => a.id === spec.id) ? ta('ad.val.id.vergeben') : '',
    name: [...spec.name].length > 64 ? ta('ad.val.name') : '',
    rueck: listenFehler(spec.redirect_uris, true),
    abmelde: listenFehler(spec.post_logout_redirect_uris, false),
  });
  const lokalOk = $derived(!fehler.id && !fehler.name && !fehler.rueck.length && !fehler.abmelde.length);
  const zeigeRueck = $derived(fehler.rueck.length ? fehler.rueck : serverFehler?.redirect_uris || []);
  const zeigeAbmelde = $derived(fehler.abmelde.length ? fehler.abmelde : serverFehler?.post_logout_redirect_uris || []);
  const zeigeSonst = $derived(lokalOk ? [...(serverFehler?.[''] || []), ...(serverFehler?.allowed_groups || []), ...(serverFehler?.allowed_users || []), ...(serverFehler?.mfa || []), ...(serverFehler?.mfa_origins || []), ...(serverFehler?.id || []), ...(serverFehler?.name || [])] : []);
  const ok = $derived(lokalOk && !prueft && serverFehler && !Object.keys(serverFehler).length);

  // the server knows the exact rules: ask it once the input looks right
  $effect(() => {
    const s = JSON.stringify(spec);
    if (!offen || !lokalOk) {
      serverFehler = null;
      return;
    }
    prueft = true;
    const ctl = new AbortController();
    const timer = setTimeout(async () => {
      try {
        const r = await api('/api/sign-in-service/check', { method: 'POST', body: { client: JSON.parse(s) }, signal: ctl.signal });
        const map = {};
        for (const p of r.problems) {
          const text = p.index >= 0 ? ta('ad.val.zeile', { z: p.index + 1, m: p.msg }) : p.msg;
          (map[p.field] ||= []).push(text);
        }
        serverFehler = map;
      } catch (e) {
        if (e.name !== 'AbortError') serverFehler = { '': [e.message] };
      } finally {
        if (!ctl.signal.aborted) prueft = false;
      }
    }, 350);
    return () => {
      clearTimeout(timer);
      ctl.abort();
    };
  });

  const gruppenAuswahl = $derived.by(() => {
    const k = konten.data;
    const namen = (k?.groups || []).filter((g) => !g.system || k.admin_groups.includes(g.name)).map((g) => g.name);
    for (const g of form.gruppen) if (!namen.includes(g)) namen.push(g);
    return namen.sort((a, b) => a.localeCompare(b));
  });
  // normal users (main switch oidc.allow_standard_users): what the lists of the app being edited mean
  const nutzerListe = $derived(zeilen(form.nutzer.replace(/[,;\s]+/g, '\n')));
  const hatNormale = $derived(nutzerListe.length > 0 || form.gruppen.some((g) => !(konten.data?.admin_groups || []).includes(g)));
  const vorschlaege = $derived(
    (normale.data?.users || []).filter((u) => !nutzerListe.some((n) => n.toLowerCase() === u.name)).slice(0, 40),
  );
  function nutzerHinzu(name) {
    form.nutzer = [...nutzerListe, name].join(', ');
  }
  const bekannt = (g) => !konten.data || konten.data.groups.some((x) => x.name === g);

  function oeffnenNeu() {
    neu = true;
    aktuell = null;
    form = { id: '', name: '', art: 'vertraulich', pkce: true, rueck: '', abmelde: '', gruppen: [], nutzer: '', mfa: 'never', mfaHerkunft: [] };
    beruehrt = {};
    serverFehler = null;
    offen = true;
  }
  function oeffnenBearbeiten(a) {
    neu = false;
    aktuell = a;
    form = {
      id: a.id,
      name: a.name,
      art: a.public ? 'oeffentlich' : 'vertraulich',
      pkce: a.require_pkce,
      rueck: a.redirect_uris.join('\n'),
      abmelde: a.post_logout_redirect_uris.join('\n'),
      gruppen: [...a.allowed_groups],
      nutzer: (a.allowed_users || []).join(', '),
      mfa: a.mfa || 'never',
      mfaHerkunft: [...(a.mfa_origins || [])],
    };
    beruehrt = { id: true, name: true, rueck: true, abmelde: true };
    serverFehler = null;
    offen = true;
  }

  // ---------- secret, shown once ----------
  let geheimnis = $state({ offen: false, id: '', name: '', wert: '' });
  function zeigeGeheimnis(r, a) {
    if (r?.secret) geheimnis = { offen: true, id: a.id, name: a.name || a.id, wert: r.secret };
  }
  function geheimnisZu() {
    geheimnis = { offen: false, id: '', name: '', wert: '' };
  }

  function nachAenderung(r) {
    // the secret is shown in its own dialog and never kept in the list data
    const { secret, ...rest } = r;
    apps.data = rest;
    return secret;
  }
  const wirkung = (r) => (r.reloaded || r.mock ? ta('ad.sofort') : ta('ad.neustart'));

  async function speichern() {
    beruehrt = { id: true, name: true, rueck: true, abmelde: true };
    if (!ok || busy) return;
    busy = true;
    const s = { ...spec };
    try {
      const r = neu
        ? await api('/api/sign-in-service/clients', { method: 'POST', body: { client: s } })
        : await api(`/api/sign-in-service/clients/${encodeURIComponent(s.id)}/update`, { method: 'POST', body: { client: s } });
      const secret = nachAenderung(r);
      offen = false;
      toast((neu ? ta('ad.angelegt', { n: s.name || s.id }) : ta('ad.gespeichert', { n: s.name || s.id })) + '. ' + wirkung(r));
      zeigeGeheimnis({ secret }, s);
    } catch (e) {
      toast(errorText(e, ta('ad.titel')) || e.message, 'error', 9000);
    } finally {
      busy = false;
    }
  }

  async function neuesGeheimnis() {
    const a = aktuell;
    const ja = await confirm({ title: ta('ad.geheimnis.q', { n: a.name || a.id }), detail: ta('ad.geheimnis.d'), confirmLabel: ta('ad.geheimnis.neu'), danger: true });
    if (!ja) return;
    busy = true;
    try {
      const r = await api(`/api/sign-in-service/clients/${encodeURIComponent(a.id)}/secret`, { method: 'POST', body: {} });
      const secret = nachAenderung(r);
      offen = false;
      zeigeGeheimnis({ secret }, a);
    } catch (e) {
      toast(errorText(e, ta('ad.titel')) || e.message, 'error', 9000);
    } finally {
      busy = false;
    }
  }

  async function loeschen() {
    const a = aktuell;
    const ja = await confirm({
      title: ta('ad.loeschen.q', { n: a.name || a.id }),
      detail: ta('ad.loeschen.d2', { n: a.name || a.id }),
      confirmLabel: ta('ad.loeschen'),
      danger: true,
      typeName: a.id,
    });
    if (!ja) return;
    busy = true;
    try {
      const r = await api(`/api/sign-in-service/clients/${encodeURIComponent(a.id)}/delete`, { method: 'POST', body: { confirm: a.id } });
      nachAenderung(r);
      offen = false;
      toast(ta('ad.geloescht', { n: a.name || a.id }));
    } catch (e) {
      toast(errorText(e, ta('ad.titel')) || e.message, 'error', 9000);
    } finally {
      busy = false;
    }
  }

  async function kopieren(text, feld) {
    try {
      await navigator.clipboard.writeText(text);
      toast(ta('ad.kopiert'));
    } catch {
      feld?.select();
      toast(ta('ad.kopieren.fehler'), 'error');
    }
  }
  let discoveryFeld = $state();
  let geheimnisFeld = $state();
  let clientFeld = $state();
</script>

{#if apps.loading}
  <Loading rows={5} />
{:else if apps.error}
  <ErrorState title={errorText(apps.error, ta('ad.apps'))} onretry={() => apps.reload()} />
{:else}
  <div class="apps">
    {#if d.mock}
      <div class="hinweis blau"><Icon name="info" size={18} /><span class="text">{ta('ad.demo')}</span><span></span></div>
    {/if}
    {#if !d.enabled}
      <div class="hinweis warn" role="status">
        <Icon name="warn" size={18} />
        <span><span class="titel">{ta('ad.aus')}</span><br /><span class="text">{ta('ad.aus.d')}</span></span><span></span>
      </div>
    {:else if !d.running}
      <div class="hinweis warn" role="status">
        <Icon name="warn" size={18} />
        <span><span class="titel">{ta('ad.laeuft.nicht')}</span><br /><span class="text">{ta('ad.laeuft.nicht.d')}</span></span><span></span>
      </div>
    {/if}
    {#if d.problem}
      <div class="hinweis fehler" role="alert">
        <Icon name="danger" size={18} />
        <span><span class="titel">{ta('ad.problem')}</span><br /><span class="text">{d.problem}</span></span><span></span>
      </div>
    {/if}

    {#if d.enabled}
      <section class="abschnitt" aria-labelledby="anbieter-h">
        <div class="abschnitt-kopf">
          <h2 class="abschnittstitel" id="anbieter-h">{ta('ad.anbieter')}</h2>
        </div>
        <div class="gruppe anbieter">
          <div class="feldzeile">
            <label for="ad-discovery">{ta('ad.discovery')}</label>
            <div class="kopierfeld">
              <input id="ad-discovery" class="input mono" readonly value={d.discovery_url} bind:this={discoveryFeld} onfocus={(e) => e.currentTarget.select()} />
              <button class="btn small" type="button" onclick={() => kopieren(d.discovery_url, discoveryFeld)}><Icon name="copy" size={15} />{ta('ad.kopieren')}</button>
            </div>
            <span class="fhint">{ta('ad.discovery.h')}</span>
          </div>
          <div class="issuer"><span class="leise">{ta('ad.issuer')}</span> <code>{d.issuer}</code></div>
        </div>
      </section>
    {/if}

    {#if d.enabled}
      <section class="abschnitt" aria-labelledby="normal-h">
        <div class="abschnitt-kopf">
          <h2 class="abschnittstitel" id="normal-h">{ta('ad.std.titel')}</h2>
          <span class="werkzeuge"><span class="etikett" class:ok={d.standard_users}>{d.standard_users ? ta('ad.std.an') : ta('ad.std.aus')}</span></span>
        </div>
        <div class="gruppe anbieter">
          <p class="fhint">{ta('ad.std.erkl')}</p>
          {#if d.standard_users}
            <p class="fhint">{ta('ad.std.mfa')}</p>
          {:else}
            <p class="fhint">{ta('ad.std.aus.d')}</p>
          {/if}
        </div>
      </section>
    {/if}

    <section class="abschnitt" aria-labelledby="apps-h">
      <div class="abschnitt-kopf">
        <h2 class="abschnittstitel" id="apps-h">{ta('ad.apps')}</h2>
        <span class="neben">{ta('ad.apps.neben', { n: d.clients.length })}</span>
        <span class="werkzeuge">
          {#if d.clients.length > 5}
            <input class="input suche" type="search" placeholder={ta('ad.suchen')} bind:value={q} aria-label={ta('ad.suchen')} />
          {/if}
          <button class="btn primary small" type="button" onclick={oeffnenNeu} disabled={!!d.problem}><Icon name="plus" size={15} />{ta('ad.neu')}</button>
        </span>
      </div>
      <div class="gruppe">
        {#each liste as a (a.id)}
          <button class="zeile app" type="button" onclick={() => oeffnenBearbeiten(a)} disabled={!!d.problem}>
            <span class="symbol" class:oeffentlich={a.public}><Icon name={a.public ? 'globe' : 'shieldCheck'} size={20} /></span>
            <span class="mitte">
              <span class="titel">{a.name || a.id}<code class="kennung-id">{a.id}</code></span>
              <span class="text">
                {a.public ? ta('ad.oeffentlich') : ta('ad.vertraulich')}{a.require_pkce ? ' · ' + ta('ad.pkce') : ''} ·
                {a.allowed_groups.length ? ta('ad.gruppen.kurz', { g: a.allowed_groups.join(', ') }) : ta('ad.alle')} ·
                {ta('ad.adressen', { n: a.redirect_uris.length })}{#if a.allowed_users?.length} · {ta('ad.nutzer.kurz', { u: a.allowed_users.join(', ') })}{/if}{#if a.mfa && a.mfa !== 'never'} · {a.mfa === 'always' ? ta('ad.mfa.kurz.always') : ta('ad.mfa.kurz.origins', { o: (a.mfa_origins || []).map((x) => ta('ad.herkunft.' + x)).join(', ') })}{/if}
              </span>
            </span>
            <span class="hinten">
              {#if a.standard_access && d.standard_users}<span class="etikett ok" title={ta('ad.std.feld.an')}>{ta('ad.std.etikett')}</span>
              {:else if a.standard_access}<span class="etikett" title={ta('ad.std.feld.aus')}>{ta('ad.std.ohne')}</span>{/if}
              {#if a.patterns}<span class="etikett blau">{ta('ad.muster')}</span>{/if}
              {#if !a.public && !a.secret_ok}<span class="etikett warn">{ta('ad.geheimnis.fehlt')}</span>
              {:else if d.enabled && d.running && !a.active}<span class="etikett warn">{ta('ad.inaktiv')}</span>{/if}
              <Icon name="chevron" size={16} />
            </span>
          </button>
        {:else}
          <div class="zeile leer"><span></span><span class="muted">{q ? ta('ad.keine.filter') : ta('ad.keine')}</span><span></span></div>
        {/each}
      </div>
    </section>
  </div>
{/if}

<Dialog bind:open={offen} side title={neu ? ta('ad.dlg.neu') : ta('ad.dlg.bearbeiten', { n: aktuell?.name || aktuell?.id || '' })}>
  <form class="form" id="ad-form" onsubmit={(e) => (e.preventDefault(), speichern())} novalidate>
    <div class="field">
      <label for="ad-id">{ta('ad.id')}</label>
      <input id="ad-id" class="input mono" bind:value={form.id} readonly={!neu} onblur={() => (beruehrt.id = true)}
        aria-invalid={beruehrt.id && !!fehler.id} aria-describedby="ad-id-h ad-id-e" autocomplete="off" autocapitalize="none" spellcheck="false" placeholder="immich" />
      <span id="ad-id-h" class="fhint">{ta('ad.id.h')}</span>
      <span id="ad-id-e" class="ferr">{beruehrt.id ? fehler.id : ''}</span>
    </div>
    <div class="field">
      <label for="ad-name">{ta('ad.name')}</label>
      <input id="ad-name" class="input" bind:value={form.name} onblur={() => (beruehrt.name = true)} aria-invalid={!!fehler.name}
        aria-describedby="ad-name-h ad-name-e" autocomplete="off" placeholder="Immich" />
      <span id="ad-name-h" class="fhint">{ta('ad.name.h')}</span>
      <span id="ad-name-e" class="ferr">{fehler.name}</span>
    </div>
    <div class="field">
      <span class="label" id="ad-art-l">{ta('ad.art')}</span>
      <div><Segmented bind:value={form.art} label={ta('ad.art')} options={[['vertraulich', ta('ad.vertraulich')], ['oeffentlich', ta('ad.oeffentlich')]]} /></div>
      <span class="fhint">{form.art === 'oeffentlich' ? ta('ad.art.oeffentlich.h') : ta('ad.art.vertraulich.h')}</span>
    </div>
    {#if form.art === 'oeffentlich'}
      <Toggle checked={true} disabled label={ta('ad.pkce.lang')} hint={ta('ad.pkce.h')} />
    {:else}
      <Toggle bind:checked={form.pkce} label={ta('ad.pkce.lang')} hint={ta('ad.pkce.h')} />
    {/if}
    <div class="field">
      <label for="ad-rueck">{ta('ad.rueck')}</label>
      <textarea id="ad-rueck" class="input mono adressen" rows="4" bind:value={form.rueck} onblur={() => (beruehrt.rueck = true)}
        aria-invalid={beruehrt.rueck && zeigeRueck.length > 0} aria-describedby="ad-rueck-h ad-rueck-e" spellcheck="false" autocapitalize="none"
        placeholder="https://app.example.org/auth/callback"></textarea>
      <span id="ad-rueck-h" class="fhint">{ta('ad.rueck.h')}</span>
      <span id="ad-rueck-e" class="ferr">{beruehrt.rueck ? zeigeRueck.join('\n') : ''}</span>
      <details class="muster">
        <summary>{ta('ad.muster')}</summary>
        <p class="fhint">{ta('ad.rueck.muster')}</p>
      </details>
    </div>
    <fieldset class="gruppen">
      <legend>{ta('ad.gruppen')}</legend>
      <span class="fhint">{ta('ad.gruppen.h')}</span>
      {#if d?.standard_users}<span class="fhint">{ta('ad.std.gruppen')}</span>{/if}
      {#each gruppenAuswahl as g (g)}
        <label class="check"><input type="checkbox" value={g} bind:group={form.gruppen} /> {g}
          {#if !bekannt(g)}<span class="etikett warn">{ta('ad.gruppen.unbekannt')}</span>{/if}</label>
      {/each}
    </fieldset>
    <div class="field">
      <label for="ad-nutzer">{ta('ad.nutzer')}</label>
      <input id="ad-nutzer" class="input mono" bind:value={form.nutzer} spellcheck="false" autocapitalize="none" aria-describedby="ad-nutzer-h" />
      <span id="ad-nutzer-h" class="fhint">{ta('ad.nutzer.h')}</span>
      {#if !hatNormale}
        <span class="fhint">{ta('ad.std.feld.leer')}</span>
      {:else if d?.standard_users}
        <span class="fhint">{ta('ad.std.feld.an')}</span>
      {:else}
        <span class="fhint warnung">{ta('ad.std.feld.aus')}</span>
      {/if}
      {#if vorschlaege.length}
        <div class="vorschlaege" role="group" aria-label={ta('ad.std.vorschlag')}>
          <span class="fhint">{ta('ad.std.vorschlag')}:</span>
          {#each vorschlaege as u (u.name)}
            <button class="btn small" type="button" title={u.full_name || ''} onclick={() => nutzerHinzu(u.name)}>{u.name}</button>
          {/each}
          <span class="fhint">{ta('ad.std.vorschlag.h')}</span>
        </div>
      {/if}
    </div>
    <fieldset class="gruppen">
      <legend>{ta('ad.mfa')}</legend>
      <span class="fhint">{ta('ad.mfa.h')}</span>
      {#each ['never', 'from_origins', 'always'] as m (m)}
        <label class="check"><input type="radio" name="ad-mfa" value={m} bind:group={form.mfa} /> {ta('ad.mfa.' + m)}</label>
      {/each}
      {#if form.mfa === 'from_origins'}
        {#each ['lan', 'tunnel', 'internet'] as o (o)}
          <label class="check eingerueckt"><input type="checkbox" value={o} bind:group={form.mfaHerkunft} /> {ta('ad.herkunft.' + o)}</label>
        {/each}
      {/if}
    </fieldset>
    <details class="erweitert" open={!!form.abmelde}>
      <summary>{ta('ad.erweitert')}</summary>
      <div class="field">
        <label for="ad-abmelde">{ta('ad.abmelde')}</label>
        <textarea id="ad-abmelde" class="input mono adressen" rows="2" bind:value={form.abmelde} onblur={() => (beruehrt.abmelde = true)}
          aria-invalid={beruehrt.abmelde && zeigeAbmelde.length > 0} aria-describedby="ad-abmelde-h ad-abmelde-e" spellcheck="false" autocapitalize="none"></textarea>
        <span id="ad-abmelde-h" class="fhint">{ta('ad.abmelde.h')}</span>
        <span id="ad-abmelde-e" class="ferr">{beruehrt.abmelde ? zeigeAbmelde.join('\n') : ''}</span>
      </div>
      {#if aktuell?.claims?.length}
        <p class="fhint"><strong>{ta('ad.claims')}:</strong> {ta('ad.claims.h', { c: aktuell.claims.join(', ') })}</p>
      {/if}
    </details>
    {#if zeigeSonst.length}<p class="ferr" role="alert">{zeigeSonst.join('\n')}</p>{/if}
    {#if prueft && lokalOk}<p class="fhint" aria-live="polite">{ta('ad.pruefen')}</p>{/if}

    {#if !neu && aktuell}
      <section class="sec">
        <h3>{ta('ad.geheimnis')}</h3>
        {#if aktuell.public}
          <p class="fhint">{ta('ad.geheimnis.oeffentlich')}</p>
        {:else}
          {#if !aktuell.secret_ok}<p class="ferr">{ta('ad.geheimnis.fehlt.d')}</p>{/if}
          {#if aktuell.secret_file}<p class="fhint">{ta('ad.geheimnis.datei', { f: aktuell.secret_file })}</p>{/if}
          <p class="fhint">{ta('ad.geheimnis.d')}</p>
          <button class="btn" type="button" onclick={neuesGeheimnis} disabled={busy}><Icon name="key" size={15} />{ta('ad.geheimnis.neu')}</button>
        {/if}
      </section>
      <section class="sec gefahr">
        <h3><span class="led fehler" aria-hidden="true"></span> {ta('ad.loeschen')}</h3>
        <p class="fhint">{ta('ad.loeschen.d')}</p>
        <button class="btn danger" type="button" onclick={loeschen} disabled={busy}><Icon name="trash" size={15} />{ta('ad.loeschen')}</button>
      </section>
    {/if}
  </form>
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (offen = false)}>{ta('ad.abbrechen')}</button>
    <button class="btn primary" type="submit" form="ad-form" disabled={busy || !ok}>{busy ? ta('ad.pruefen') : neu ? ta('ad.anlegen') : ta('ad.speichern')}</button>
  {/snippet}
</Dialog>

<Dialog bind:open={geheimnis.offen} fest title={ta('ad.einmal.titel', { n: geheimnis.name })} onclose={geheimnisZu}>
  <div class="einmal">
    <div class="hinweis warn"><Icon name="key" size={18} /><span class="text">{ta('ad.einmal.text')}</span><span></span></div>
    <div class="field">
      <label for="ad-e-client">{ta('ad.einmal.client')}</label>
      <div class="kopierfeld">
        <input id="ad-e-client" class="input mono" readonly value={geheimnis.id} bind:this={clientFeld} onfocus={(e) => e.currentTarget.select()} />
        <button class="btn small" type="button" onclick={() => kopieren(geheimnis.id, clientFeld)}><Icon name="copy" size={15} />{ta('ad.kopieren')}</button>
      </div>
    </div>
    <div class="field">
      <label for="ad-e-secret">{ta('ad.einmal.secret')}</label>
      <div class="kopierfeld">
        <input id="ad-e-secret" class="input mono" readonly value={geheimnis.wert} bind:this={geheimnisFeld} onfocus={(e) => e.currentTarget.select()}
          autocomplete="off" spellcheck="false" />
        <button class="btn small primary" type="button" onclick={() => kopieren(geheimnis.wert, geheimnisFeld)}><Icon name="copy" size={15} />{ta('ad.kopieren')}</button>
      </div>
    </div>
    {#if d?.discovery_url}
      <div class="field">
        <span class="label">{ta('ad.discovery')}</span>
        <code class="umbruch">{d.discovery_url}</code>
      </div>
    {/if}
    <p class="fhint">{ta('ad.einmal.methode')}</p>
  </div>
  {#snippet footer()}
    <button class="btn primary" type="button" onclick={() => (geheimnis.offen = false)}>{ta('ad.einmal.fertig')}</button>
  {/snippet}
</Dialog>

<style>
  .apps {
    display: grid;
    gap: var(--a-6);
    container-type: inline-size;
  }
  .vorschlaege {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    align-items: center;
  }
  .warnung {
    color: var(--warn, inherit);
  }
  .anbieter {
    display: grid;
    gap: var(--a-3);
    padding: var(--a-4) var(--a-5);
  }
  .feldzeile {
    display: grid;
    gap: 6px;
  }
  .feldzeile label,
  .label {
    font-size: 0.875rem;
    font-weight: 600;
  }
  .kopierfeld {
    display: flex;
    gap: var(--a-2);
    align-items: center;
  }
  .kopierfeld .input {
    flex: 1;
    min-width: 0;
  }
  .mono,
  code {
    font-family: var(--schrift-code);
    font-size: 0.8125rem;
  }
  code {
    color: var(--text-2);
  }
  .umbruch {
    overflow-wrap: anywhere;
  }
  .issuer {
    font-size: var(--t-sm);
    overflow-wrap: anywhere;
  }
  .werkzeuge {
    display: flex;
    gap: var(--a-2);
    align-items: center;
    margin-left: auto;
  }
  .suche {
    width: 220px;
    min-height: 34px;
  }
  .app {
    grid-template-columns: auto minmax(0, 1fr) auto;
    width: 100%;
    border-left: 0;
    border-right: 0;
    border-bottom: 0;
    background: none;
    text-align: left;
    cursor: pointer;
    font: inherit;
    color: inherit;
  }
  .app:first-child {
    border-top: 0;
  }
  .app:hover:not(:disabled) {
    background: var(--flaeche-2);
  }
  .app:disabled {
    cursor: default;
  }
  .symbol {
    display: grid;
    place-items: center;
    width: 40px;
    height: 40px;
    border-radius: var(--r-app);
    background: var(--taste-weich);
    color: var(--taste);
  }
  .symbol.oeffentlich {
    background: var(--flaeche-3);
    color: var(--text-2);
  }
  .mitte {
    display: grid;
    gap: 2px;
    min-width: 0;
  }
  .titel {
    display: flex;
    align-items: baseline;
    gap: 8px;
    flex-wrap: wrap;
  }
  .kennung-id {
    font-weight: 420;
    color: var(--text-3);
  }
  .form {
    display: grid;
    gap: var(--a-4);
    container-type: inline-size;
  }
  .adressen {
    min-height: 92px;
    padding: 8px 12px;
    line-height: 1.5;
    resize: vertical;
    white-space: pre;
    overflow-x: auto;
  }
  .fhint {
    font-size: var(--t-sm);
    color: var(--text-3);
    margin: 0;
  }
  .ferr {
    font-size: var(--t-sm);
    color: var(--fehler-text);
    font-weight: 560;
    white-space: pre-line;
    margin: 0;
  }
  .ferr:empty {
    display: none;
  }
  details > summary {
    cursor: pointer;
    font-size: var(--t-sm);
    font-weight: 600;
    color: var(--text-2);
  }
  details[open] > summary {
    margin-bottom: var(--a-2);
  }
  .erweitert {
    display: grid;
    gap: var(--a-3);
  }
  fieldset.gruppen {
    border: 1px solid var(--linie);
    border-radius: var(--r-gruppe);
    padding: var(--a-2) var(--a-4) var(--a-3);
    margin: 0;
    display: grid;
    gap: 2px;
  }
  legend {
    font-size: 0.9375rem;
    font-weight: 620;
    padding: 0 4px;
  }
  .check {
    display: flex;
    gap: var(--a-2);
    align-items: center;
    min-height: 34px;
  }
  .sec {
    padding-top: var(--a-4);
    border-top: 1px solid var(--linie);
    display: grid;
    gap: var(--a-3);
    justify-items: start;
  }
  .sec h3 {
    font-size: 0.9375rem;
    font-weight: 620;
  }
  .gefahr {
    border: 1px solid color-mix(in srgb, var(--fehler-text) 30%, var(--linie));
    border-radius: var(--r-gruppe);
    padding: var(--a-4) var(--a-5);
  }
  .einmal {
    display: grid;
    gap: var(--a-4);
    container-type: inline-size;
  }
  @container (max-width: 640px) {
    .abschnitt-kopf .werkzeuge {
      width: 100%;
      margin-left: 0;
    }
    .suche {
      flex: 1;
      width: auto;
    }
    .app {
      grid-template-columns: auto minmax(0, 1fr);
    }
    .app .hinten {
      grid-column: 2;
      flex-wrap: wrap;
    }
  }
  @container (max-width: 420px) {
    .kopierfeld {
      flex-wrap: wrap;
    }
    .kopierfeld .input {
      flex-basis: 100%;
    }
  }
</style>
