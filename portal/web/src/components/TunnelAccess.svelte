<script>
  // "Zugriff aus dem Tunnelnetz": how far the other NAS at the end of the
  // backup tunnel reaches into this station (three levels). A change is
  // checked, loaded, and rolled back automatically unless it is confirmed.
  import Icon from './Icon.svelte';
  import Dialog from './Dialog.svelte';
  import Loading from './Loading.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { toast } from '../lib/state.svelte.js';
  import { tz, tunnelFehler } from '../lib/texte-zugang.js';
  import { t } from '../lib/i18n.svelte.js';

  const st = resource('/api/tunnel-access', { interval: 15_000 });
  const hk = resource('/api/origin');
  const d = $derived(st.data);
  const STUFEN = ['backup_only', 'portal_and_apps', 'all'];
  // the texts keep their German suffixes
  const LV = { backup_only: 'nur_sicherung', portal_and_apps: 'portal_und_apps', all: 'alles' };
  const lk = (s) => LV[s] || s;

  let wahl = $state('');
  let dlg = $state(false);
  let vorschau = $state(null);
  let verstanden = $state(false);
  let busy = $state(false);
  // last error in plain words + raw text for the fold-out
  let meldung = $state(null);
  // the token of a change started in this page (never stored anywhere)
  let token = $state('');
  let jetzt = $state(Date.now() / 1000);

  $effect(() => {
    const iv = setInterval(() => (jetzt = Date.now() / 1000), 500);
    return () => clearInterval(iv);
  });
  $effect(() => {
    if (d && !wahl) wahl = d.level;
  });

  const ports = (l) => (l?.length ? l.join(', ') : '');
  const stufeText = (s) =>
    tz('tz.stufe.' + lk(s) + '.d', {
      p: ports(d?.portal_ports),
      a: ports(d?.app_ports) || tz('tz.keine.apps'),
      g: ports(d?.blocked_ports) || tz('tz.gesperrt.keine'),
    });
  const aus = $derived(d?.pending);
  const rest = $derived(aus ? Math.max(0, Math.ceil(aus.deadline - jetzt)) : 0);
  const imTunnel = $derived(hk.data?.class === 'tunnel');
  const hoeher = (s) => STUFEN.indexOf(s) > STUFEN.indexOf(d?.level);

  async function pruefen() {
    meldung = null;
    if (!wahl || wahl === d.level) return;
    busy = true;
    try {
      vorschau = await api('/api/tunnel-access/preview', { method: 'POST', body: { level: wahl } });
      verstanden = !hoeher(wahl);
      dlg = true;
    } catch (e) {
      meldung = tunnelFehler(e);
    } finally {
      busy = false;
    }
  }
  async function anwenden() {
    meldung = null;
    busy = true;
    try {
      const r = await api('/api/tunnel-access/apply', { method: 'POST', body: { level: wahl } });
      token = r.token;
      dlg = false;
      toast(tz('tz.angewendet', { s: tz('tz.stufe.' + lk(wahl)) }));
      await st.reload();
    } catch (e) {
      meldung = tunnelFehler(e);
    } finally {
      busy = false;
    }
  }
  async function bestaetigen() {
    meldung = null;
    busy = true;
    try {
      await api('/api/tunnel-access/confirm', { method: 'POST', body: { id: aus.id, token } });
      toast(tz('tz.bestaetigt', { s: tz('tz.stufe.' + lk(aus.new)) }));
      token = '';
      await st.reload();
    } catch (e) {
      meldung = tunnelFehler(e);
    } finally {
      busy = false;
    }
  }
  async function vorbereiten() {
    meldung = null;
    busy = true;
    try {
      const r = await api('/api/tunnel-access/prepare', { method: 'POST', body: {} });
      toast(r.changed || r.loaded ? tz('tz.np.fertig') : tz('tz.np.fertig.schon'));
      await st.reload();
    } catch (e) {
      meldung = tunnelFehler(e);
    } finally {
      busy = false;
    }
  }
  async function zuruecknehmen() {
    meldung = null;
    const ok = await confirm({ title: tz('tz.zuruecknehmen') + '?', detail: '', confirmLabel: tz('tz.zuruecknehmen'), danger: true });
    if (!ok) return;
    busy = true;
    try {
      await api('/api/tunnel-access/revert', { method: 'POST', body: { id: aus.id } });
      toast(tz('tz.zurueckgenommen'));
      token = '';
      wahl = '';
      await st.reload();
    } catch (e) {
      meldung = tunnelFehler(e);
    } finally {
      busy = false;
    }
  }
</script>

{#snippet technik(text)}
  {#if text}
    <details class="technik"><summary>{tz('tz.technik')}</summary><pre>{text}</pre></details>
  {/if}
{/snippet}
{#snippet fehlerBox()}
  {#if meldung}
    <div class="hinweis fehler" role="alert">
      <span class="led fehler" aria-hidden="true"></span>
      <div class="text">{meldung.text}{@render technik(meldung.technology)}</div>
      <span></span>
    </div>
  {/if}
{/snippet}

<section class="abschnitt" aria-labelledby="tz-t">
  <div class="abschnitt-kopf"><h2 class="abschnittstitel" id="tz-t">{tz('tz.titel')}</h2></div>
  {#if st.loading}
    <Loading rows={3} />
  {:else if st.error}
    <div class="hinweis warn">
      <span class="led warn" aria-hidden="true"></span>
      <div class="text"><strong>{tz('tz.fehler.titel')}</strong><br />{tz('tz.fehler.text')}{@render technik(st.error.message)}</div>
      <span></span>
    </div>
  {:else if d.state === 'not_prepared'}
    <div class="panel tz">
      <h3>{tz('tz.np.titel')}</h3>
      <p>{tz('tz.np.text')}</p>
      {#if d.preparable}
        <p class="small">{tz('tz.np.wirkung')}</p>
        <div class="knoepfe"><button class="btn primary" type="button" disabled={busy} onclick={vorbereiten}>{busy ? tz('tz.np.laeuft') : tz('tz.np.knopf')}</button></div>
      {:else}
        <p class="small">{tz('tz.np.manuell')}</p>
      {/if}
      {@render fehlerBox()}
      {@render technik(d.technology)}
    </div>
  {:else if d.state === 'off'}
    <div class="hinweis blau">
      <span class="led" aria-hidden="true"></span>
      <div class="text"><strong>{tz('tz.aus.titel')}</strong><br />{tz('tz.aus.text')}{@render technik(d.technology)}</div>
      <span></span>
    </div>
  {:else if !d.available}
    <div class="hinweis warn">
      <span class="led warn" aria-hidden="true"></span>
      <div class="text"><strong>{tz('tz.fehler.titel')}</strong><br />{tz('tz.fehler.text')}{@render technik(d.technology)}</div>
      <span></span>
    </div>
  {:else}
    <div class="panel tz">
      <p>{tz('tz.intro')}</p>
      <p class="leise small"><Icon name="shield" size={14} /> {tz('tz.wer', { peer: d.peer || '–' })}</p>

      {#if aus}
        <div class="hinweis warn ausstehend" role="status">
          <span class="led warn" aria-hidden="true"></span>
          <div class="text">
            <strong>{tz('tz.ausstehend.titel')}</strong><br />
            {tz('tz.ausstehend.text', { s: tz('tz.stufe.' + lk(aus.new)), a: tz('tz.stufe.' + lk(aus.old)), z: tz('tz.sek', { n: rest }) })}
            <span class="leise small block">{tz('tz.ausstehend.von', { u: aus.from })}</span>
            {#if aus.class === 'tunnel'}<span class="small block">{tz('tz.dlg.tunnel')}</span>{/if}
            {#if !token}<span class="small block">{tz('tz.ausstehend.ohnetoken')}</span>{/if}
          </div>
          <span class="knoepfe">
            <button class="btn primary small" type="button" disabled={busy || !token} onclick={bestaetigen}><Icon name="ok" size={15} />{tz('tz.bestaetigen')}</button>
            <button class="btn small" type="button" disabled={busy} onclick={zuruecknehmen}>{tz('tz.zuruecknehmen')}</button>
          </span>
        </div>
      {/if}

      <fieldset class="stufen" disabled={!!aus || busy}>
        <legend>{tz('tz.waehlen')}</legend>
        {#each STUFEN as s (s)}
          <label class="stufe" class:aktiv={d.level === s}>
            <input type="radio" name="tunnelstufe" value={s} bind:group={wahl} />
            <span>
              <span class="n">{tz('tz.stufe.' + lk(s))}{#if d.level === s}<span class="etikett blau">{tz('tz.aktuell')}</span>{/if}</span>
              <span class="h">{stufeText(s)}</span>
              {#if d.rules?.[s]}<code class="regeln">{d.rules[s]}</code>{/if}
            </span>
          </label>
        {/each}
      </fieldset>

      <div class="knoepfe">
        <button class="btn primary" type="button" disabled={busy || !!aus || !wahl || wahl === d.level} onclick={pruefen}>{tz('tz.vorschau')}</button>
      </div>
      {@render fehlerBox()}
      <p class="leise small">{tz('tz.datei', { f: d.file, k: d.chain, t: d.table })} · {tz('tz.peer')}: <span class="kennung">{d.peer || '–'}</span></p>
      <p class="leise small">{tz('tz.bleibt')}</p>
    </div>
  {/if}
</section>

<Dialog bind:open={dlg} side title={tz('tz.dlg.titel', { s: tz('tz.stufe.' + lk((vorschau?.level || wahl))) })}>
  {#if vorschau}
    <div class="dlg">
      {#each vorschau.warnings || [] as w (w)}
        <p class="hinweis warn"><span class="led warn" aria-hidden="true"></span><span class="text">{w}</span><span></span></p>
      {/each}
      <p class="small">{tz('tz.dlg.ablauf', { s: vorschau.confirm_seconds })}</p>
      {#if imTunnel}<p class="hinweis blau"><span class="led" aria-hidden="true"></span><span class="text">{tz('tz.dlg.tunnel')}</span><span></span></p>{/if}
      {@render fehlerBox()}
      <h3>{tz('tz.dlg.regeln')}</h3>
      <pre class="regeln-voll">{vorschau.rules}</pre>
      {#if hoeher(vorschau.level)}
        <label class="check"><input type="checkbox" bind:checked={verstanden} /> {tz('tz.dlg.verstanden')}</label>
      {/if}
    </div>
  {/if}
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (dlg = false)}>{t('common.cancel')}</button>
    <button class="btn primary" type="button" disabled={busy || !verstanden} onclick={anwenden}>{tz('tz.dlg.anwenden')}</button>
  {/snippet}
</Dialog>

<style>
  .tz {
    display: grid;
    gap: var(--a-4);
  }
  .stufen {
    border: 1px solid var(--linie);
    border-radius: var(--r-gruppe);
    padding: var(--a-2) var(--a-4);
    margin: 0;
    display: grid;
    gap: 2px;
  }
  .stufen legend {
    font-weight: 620;
    padding: 0 4px;
  }
  .stufe {
    display: flex;
    gap: var(--a-3);
    align-items: flex-start;
    padding: 10px 0;
    border-top: 1px solid var(--linie);
  }
  .stufe:first-of-type {
    border-top: 0;
  }
  .stufe input {
    margin-top: 5px;
  }
  .n {
    display: flex;
    gap: 8px;
    align-items: center;
    font-weight: 620;
  }
  .h {
    display: block;
    color: var(--text-2);
    font-size: var(--t-sm);
  }
  .regeln {
    display: block;
    white-space: pre-wrap;
    margin-top: 4px;
    font-size: var(--t-sm);
    color: var(--text-3);
  }
  .regeln:empty {
    display: none;
  }
  .regeln-voll {
    white-space: pre-wrap;
    font-size: var(--t-sm);
    background: var(--flaeche-2);
    padding: var(--a-3);
    border-radius: var(--r-gruppe);
    overflow: auto;
  }
  .knoepfe {
    display: flex;
    gap: var(--a-2);
    flex-wrap: wrap;
  }
  .dlg {
    display: grid;
    gap: var(--a-3);
  }
  .check {
    display: flex;
    gap: var(--a-2);
    align-items: flex-start;
  }
  .block {
    display: block;
  }
  .technik {
    margin-top: var(--a-2);
    font-size: var(--t-sm);
    color: var(--text-3);
  }
  .technik summary {
    cursor: pointer;
  }
  .technik pre {
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    margin: var(--a-1, 4px) 0 0;
  }
</style>
