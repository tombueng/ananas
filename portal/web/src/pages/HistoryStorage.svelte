<script>
  // Storage of the history: retention limits, space used and the tokens
  // other apps write with.
  import PageHeader from '../components/PageHeader.svelte';
  import Meter from '../components/Meter.svelte';
  import Icon from '../components/Icon.svelte';
  import Loading from '../components/Loading.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import ChronikFehlt from '../components/ChronikFehlt.svelte';
  import { chronikDaten } from '../lib/chronik.svelte.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { api } from '../lib/api.js';
  import { tc } from '../lib/texte-chronik.js';
  import { t } from '../lib/i18n.svelte.js';
  import { toast, errorText } from '../lib/state.svelte.js';
  import { ibytes, num, dateTime, relTime } from '../lib/format.js';

  const GiB = 2 ** 30;
  const stand = chronikDaten('/api/chronik/retention', () => 60_000);
  const tokens = chronikDaten('/api/chronik/tokens', () => 120_000);
  const d = $derived(stand.data);
  const liste = $derived((tokens.data?.tokens || []).map((x) => (typeof x === 'string' ? { name: x } : x)));

  // the form follows the stored values until the user types
  let tage = $state(null);
  let groesse = $state(null);
  let geaendert = $state(false);
  let speichert = $state(false);
  $effect(() => {
    if (!d?.max_age_days || geaendert) return;
    tage = d.max_age_days;
    groesse = Math.round((d.max_size_bytes / GiB) * 10) / 10;
  });

  async function speichern(e) {
    e.preventDefault();
    const bytes = Math.round(groesse * GiB);
    if (!Number.isInteger(tage) || tage < 1 || tage > 3650 || !(groesse >= 0.1 && groesse <= 1024)) {
      toast(tc('a.ungueltig'), 'error');
      return;
    }
    if (tage < d.max_age_days || bytes < d.used_bytes) {
      if (!(await confirm({ title: tc('a.kuerzen.titel'), detail: tc('a.kuerzen.d'), confirmLabel: tc('a.kuerzen.ok'), danger: true }))) return;
    }
    speichert = true;
    try {
      await api('/api/chronik/retention', { method: 'PUT', body: { max_age_days: tage, max_size_bytes: bytes } });
      toast(tc('a.gespeichert'));
      await stand.reload();
      geaendert = false;
    } catch (err) {
      toast(errorText(err), 'error', 8000);
    } finally {
      speichert = false;
    }
  }

  // ---------------- tokens
  let name = $state('');
  let neu = $state(null); // {name, token}: shown once
  async function anlegen(e) {
    e.preventDefault();
    try {
      neu = await api('/api/chronik/tokens', { method: 'POST', body: { name: name.trim() } });
      name = '';
      tokens.reload();
    } catch (err) {
      toast(errorText(err), 'error', 8000);
    }
  }
  async function loeschen(n) {
    if (!(await confirm({ title: tc('a.tokens.loeschen.titel', { n }), detail: tc('a.tokens.loeschen.d'), confirmLabel: tc('a.tokens.loeschen'), danger: true }))) return;
    try {
      await api('/api/chronik/tokens', { method: 'DELETE', body: { name: n } });
      toast(tc('a.tokens.geloescht', { n }));
      if (neu?.name === n) neu = null;
      tokens.reload();
    } catch (err) {
      toast(errorText(err), 'error', 8000);
    }
  }
  async function kopieren(text) {
    try {
      await navigator.clipboard.writeText(text);
      toast(t('common.copied'));
    } catch {}
  }
  const beispiel = $derived(`curl -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \\\n  -d '{"punkte":[{"serie":"app.${neu?.name || liste[0]?.name || 'name'}.value","wert":1.5}]}' \\\n  http://127.0.0.1:8790/v1/punkte`);
</script>

<div class="page">
  <PageHeader title={t('nav.chronik')} intro={tc('a.intro')} />

  {#if stand.loading}
    <Loading rows={4} />
  {:else if d?.available === false}
    <ChronikFehlt grund={d.reason} folge={tc('fehlt.speicher')} />
  {:else if !d}
    <ErrorState title={tc('fehler.laden')} detail={errorText(stand.error)} onretry={() => stand.reload()} />
  {:else}
    <section class="gruppe teil" aria-labelledby="a-belegt">
      <h2 class="abschnittstitel" id="a-belegt">{tc('a.belegt')}</h2>
      <p class="gross"><span class="messwert">{ibytes(d.used_bytes)}</span> <span class="leise">{tc('a.vonGrenze', { g: ibytes(d.max_size_bytes) })}</span></p>
      <Meter value={d.used_bytes} max={d.max_size_bytes} label={tc('a.belegt')} size="lg" />
      <dl class="werte">
        <dt>{tc('a.aeltester')}</dt><dd>{d.oldest ? `${dateTime(d.oldest)} (${relTime(d.oldest)})` : '–'}</dd>
        <dt>{tc('a.punkte')}</dt><dd>{num(d.points)}</dd>
        <dt>{tc('a.ereignisse')}</dt><dd>{num(d.events)}</dd>
      </dl>
    </section>

    <form class="gruppe teil" onsubmit={speichern} aria-labelledby="a-grenzen" novalidate>
      <h2 class="abschnittstitel" id="a-grenzen">{tc('a.grenzen')}</h2>
      <div class="felder">
        <div class="field">
          <label for="a-tage">{tc('a.alter')}</label>
          <input id="a-tage" class="input" type="number" min="1" max="3650" step="1" bind:value={tage} oninput={() => (geaendert = true)} aria-describedby="a-tage-h" />
          <span class="leise small" id="a-tage-h">{tc('a.alter.d')}</span>
        </div>
        <div class="field">
          <label for="a-gib">{tc('a.groesse')}</label>
          <input id="a-gib" class="input" type="number" min="0.1" max="1024" step="0.1" bind:value={groesse} oninput={() => (geaendert = true)} aria-describedby="a-gib-h" />
          <span class="leise small" id="a-gib-h">{tc('a.groesse.d')}</span>
        </div>
      </div>
      <div><button class="btn primary" type="submit" disabled={!geaendert || speichert}>{tc('a.speichern')}</button></div>
    </form>

    <section class="gruppe teil" aria-labelledby="a-tokens">
      <h2 class="abschnittstitel" id="a-tokens">{tc('a.tokens')}</h2>
      <p class="leise small">{tc('a.tokens.d')}</p>
      {#if tokens.error && !tokens.data}
        <ErrorState title={tc('fehler.laden')} detail={errorText(tokens.error)} onretry={() => tokens.reload()} />
      {:else if liste.length}
        <ul class="tokens">
          {#each liste as x (x.name)}
            <li>
              <Icon name="key" size={16} />
              <span class="kennung name">{x.name}</span>
              <span class="leise small">{x.created || x.angelegt ? tc('a.tokens.erstellt', { t: relTime(x.created || x.angelegt) }) : ''}</span>
              <button class="btn small danger" type="button" onclick={() => loeschen(x.name)} aria-label={`${tc('a.tokens.loeschen')}: ${x.name}`}>{tc('a.tokens.loeschen')}</button>
            </li>
          {/each}
        </ul>
      {:else}
        <p class="leise">{tc('a.tokens.leer')}</p>
      {/if}

      {#if neu?.token}
        <div class="hinweis blau" role="status">
          <Icon name="key" />
          <div>
            <div class="titel">{tc('a.tokens.zeigen', { n: neu.name })}</div>
            <code class="geheim">{neu.token}</code>
          </div>
          <div class="toolbar">
            <button class="btn small" type="button" onclick={() => kopieren(neu.token)}><Icon name="copy" size={15} />{t('common.copy')}</button>
            <button class="btn small ghost" type="button" onclick={() => (neu = null)}>{tc('a.tokens.fertig')}</button>
          </div>
        </div>
      {/if}

      <form class="anlegen" onsubmit={anlegen}>
        <div class="field">
          <label for="a-name">{tc('a.tokens.name')}</label>
          <input id="a-name" class="input" bind:value={name} maxlength="32" pattern="[a-z0-9][a-z0-9_\-]*" autocomplete="off" autocapitalize="none" spellcheck="false" required aria-describedby="a-name-h" />
          <span class="leise small" id="a-name-h">{tc('a.tokens.name.d')}</span>
        </div>
        <button class="btn" type="submit" disabled={!name.trim()}><Icon name="plus" size={16} />{tc('a.tokens.neu')}</button>
      </form>
      <div class="field">
        <span class="leise small">{tc('a.tokens.beispiel')}</span>
        <pre>{beispiel}</pre>
      </div>
    </section>
  {/if}
</div>

<style>
  .teil {
    display: grid;
    gap: var(--a-4);
    padding: var(--a-5) var(--a-6);
  }
  p {
    margin: 0;
  }
  .gross .messwert {
    font-size: 2.25rem;
  }
  .felder {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 320px));
    gap: var(--a-5);
    align-items: start;
  }
  .tokens {
    margin: 0;
    padding: 0;
    list-style: none;
  }
  .tokens li {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto auto;
    gap: var(--a-3);
    align-items: center;
    padding: var(--a-2) 0;
    border-top: 1px solid var(--linie);
  }
  .name {
    font-weight: 600;
    overflow-wrap: anywhere;
  }
  .geheim {
    display: block;
    margin-top: 4px;
    overflow-wrap: anywhere;
    user-select: all;
  }
  .anlegen {
    display: flex;
    flex-wrap: wrap;
    gap: var(--a-3);
    align-items: center;
  }
  .anlegen .field {
    flex: 0 1 320px;
  }
  pre {
    margin: 0;
    padding: var(--a-3);
    overflow-x: auto;
    border-radius: var(--r-bedien);
    background: var(--flaeche-3);
    min-width: 0;
  }
  .field {
    min-width: 0;
  }
  @container (max-width: 700px) {
    .teil {
      padding: var(--a-4);
    }
    .felder {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
