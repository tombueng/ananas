<script>
  // Quick status for the phone (/quick): one column, the traffic light, the
  // backup, the storage, the last 24 hours of warnings and the UPS. Uses the
  // shared Lage store and the existing APIs; nothing of its own on the server.
  import Icon from '../components/Icon.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { app } from '../lib/state.svelte.js';
  import { i18n } from '../lib/i18n.svelte.js';
  import { lage, lageNeu, meldungen, alleGeladen } from '../lib/lage.svelte.js';
  import { vorText, wannText, zielName, auftragLage } from '../lib/chronik.svelte.js';
  import { bytes, duration, num } from '../lib/format.js';

  let { logout = () => {} } = $props();

  const de = {
    title: 'Schnellstatus',
    full: 'Ganze Oberfläche',
    refresh: 'Aktualisieren',
    refreshing: 'Aktualisiere …',
    ok: 'Alles in Ordnung',
    warn: 'Aufmerksamkeit nötig',
    danger: 'Störung',
    load: 'Lädt …',
    look: 'Ansehen',
    backup: 'Sicherung',
    nobackup: 'Keine Sicherung eingerichtet.',
    running: 'Sichert nach {z}, noch etwa {r}.',
    runningNoEta: 'Sichert nach {z}, Restzeit unbekannt.',
    paused: 'Sicherung nach {z} pausiert.',
    failed: 'Sicherung nach {z} fehlgeschlagen.',
    done: 'Sicherung nach {z}: zuletzt {t}.',
    never: 'Sicherung nach {z}: noch nie erfolgreich.',
    next: 'Nächster Lauf {w}.',
    storage: 'Speicherplatz',
    storageLine: '{u} von {s} belegt',
    pulse: 'Meldungen der letzten 24 Stunden',
    nopulse: 'Keine Warnungen.',
    ups: 'USV',
    upsLine: '{s}, {c} % geladen',
    updated: 'Stand {t}',
  };
  const en = {
    title: 'Quick status',
    full: 'Full interface',
    refresh: 'Refresh',
    refreshing: 'Refreshing …',
    ok: 'Everything is fine',
    warn: 'Needs attention',
    danger: 'Fault',
    load: 'Loading …',
    look: 'View',
    backup: 'Backup',
    nobackup: 'No backup set up.',
    running: 'Backing up to {z}, about {r} left.',
    runningNoEta: 'Backing up to {z}, time left unknown.',
    paused: 'Backup to {z} is paused.',
    failed: 'Backup to {z} failed.',
    done: 'Backup to {z}: last {t}.',
    never: 'Backup to {z}: never completed.',
    next: 'Next run {w}.',
    storage: 'Storage',
    storageLine: '{u} of {s} used',
    pulse: 'Notices of the last 24 hours',
    nopulse: 'No warnings.',
    ups: 'UPS',
    upsLine: '{s}, {c} % charged',
    updated: 'As of {t}',
  };
  const q = (k, p) => {
    let s = (i18n.lang === 'en' ? en : de)[k] ?? k;
    if (p) s = s.replace(/\{(\w+)\}/g, (m, n) => (p[n] !== undefined ? p[n] : m));
    return s;
  };

  const events = resource('/api/events?range=24h', { interval: 120_000 });
  const upsR = resource('/api/ups', { interval: 60_000 });
  const ups = $derived(upsR.data?.enabled ? upsR.data : null);
  let busy = $state(false);
  let stand = $state(Date.now());

  async function refresh() {
    busy = true;
    try {
      await Promise.all([lageNeu(), events.reload(), upsR.reload()]);
      stand = Date.now();
    } finally {
      busy = false;
    }
  }

  const notices = $derived(meldungen().filter((m) => m.level === 'danger' || m.level === 'warn'));
  const state = $derived(notices.some((m) => m.level === 'danger') ? 'danger' : notices.length ? 'warn' : 'ok');
  const ledOf = { ok: 'ok', warn: 'warn', danger: 'fehler' };
  const ready = $derived(alleGeladen());

  const jobs = $derived(lage.chronik?.jobs || []);
  const jetzt = $derived(Math.floor(stand / 1000));
  function jobLine(a) {
    const z = zielName(a);
    const s = auftragLage(a, jetzt);
    if (a.state === 'running') {
      const r = a.total?.remaining_s || a.rate?.remaining_s_rough;
      return r ? q('running', { z, r: duration(r) }) : q('runningNoEta', { z });
    }
    if (a.state === 'paused') return q('paused', { z });
    if (s === 'fehler') return q('failed', { z });
    if (!a.last_success) return q('never', { z });
    return q('done', { z, t: vorText(a.last_success) }) + (a.next ? ' ' + q('next', { w: wannText(a.next) }) : '');
  }
  const jobLed = (a) => ({ laeuft: 'blau', ok: 'ok', fehler: 'fehler', pausiert: 'aus' })[auftragLage(a, jetzt)] || 'warn';

  const fs = $derived((lage.storage?.filesystems || []).filter((f) => f.size > 5e10).sort((a, b) => b.size - a.size)[0]);
  const fsPct = $derived(fs ? Math.round((100 * fs.used) / fs.size) : 0);

  const pulse = $derived((events.data?.events || []).filter((e) => e.level === 'warn' || e.level === 'critical').slice(0, 8));
  const clock = (ts) => new Date(ts * 1000).toLocaleTimeString(i18n.lang === 'en' ? 'en-GB' : 'de-DE', { hour: '2-digit', minute: '2-digit' });
</script>

<main class="quick">
  <header>
    <h1>{app.meta?.title || 'NAS'}</h1>
    <a href="/" class="btn small ghost">{q('full')}</a>
  </header>

  <section class="gross" class:warn={state === 'warn'} class:danger={state === 'danger'} aria-live="polite">
    <span class="led {ready ? ledOf[state] : 'aus'}" aria-hidden="true"></span>
    <b>{ready ? q(state) : q('load')}</b>
  </section>
  {#each notices.slice(0, 4) as m, i (i)}
    <a class="zeile" href={m.href}>
      <span class="led {m.level === 'danger' ? 'fehler' : 'warn'}" aria-hidden="true"></span>
      <span class="mitte"><span class="titel">{m.title}</span>{#if m.detail}<span class="text">{m.detail}</span>{/if}</span>
      <Icon name="chevron" size={16} />
    </a>
  {/each}

  <section aria-labelledby="q-backup">
    <h2 id="q-backup">{q('backup')}</h2>
    {#each jobs as a (a.name)}
      <p class="zeile"><span class="led {jobLed(a)}" aria-hidden="true"></span><span class="mitte"><span class="text">{jobLine(a)}</span></span></p>
    {:else}
      <p class="leise">{q('nobackup')}</p>
    {/each}
  </section>

  <section aria-labelledby="q-storage">
    <h2 id="q-storage">{q('storage')}</h2>
    {#if fs}
      <p class="num">{q('storageLine', { u: bytes(fs.used), s: bytes(fs.size) })} ({num(fsPct)} %)</p>
      <span class="balken duenn" aria-hidden="true"><i style:width={fsPct + '%'}></i></span>
    {:else}
      <p class="leise">{q('load')}</p>
    {/if}
  </section>

  {#if ups}
    <section aria-labelledby="q-ups">
      <h2 id="q-ups">{q('ups')}</h2>
      <p class="num">{q('upsLine', { s: ups.state?.status || '?', c: ups.state?.charge != null ? num(ups.state.charge) : '–' })}</p>
    </section>
  {/if}

  <section aria-labelledby="q-pulse">
    <h2 id="q-pulse">{q('pulse')}</h2>
    {#each pulse as e, i (i)}
      <p class="zeile"><span class="led {e.level === 'critical' ? 'fehler' : 'warn'}" aria-hidden="true"></span><span class="mitte"><span class="text"><time class="num">{clock(e.time)}</time> {e.text}</span></span></p>
    {:else}
      <p class="leise">{events.error ? '–' : q('nopulse')}</p>
    {/each}
  </section>

  <footer>
    <button class="btn primary" type="button" onclick={refresh} disabled={busy}><Icon name="refresh" size={16} />{busy ? q('refreshing') : q('refresh')}</button>
    <span class="leise small">{q('updated', { t: clock(stand / 1000) })}</span>
    <button class="btn ghost" type="button" onclick={logout}><Icon name="logout" size={16} /></button>
  </footer>
</main>

<style>
  .quick {
    max-width: 32rem;
    margin: 0 auto;
    padding: max(var(--a-4), env(safe-area-inset-top)) var(--a-4) max(var(--a-6), env(safe-area-inset-bottom));
    display: grid;
    gap: var(--a-3);
  }
  header,
  footer {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--a-3);
  }
  h1 {
    font-size: var(--fs-lg, 1.25rem);
    margin: 0;
  }
  h2 {
    font-size: var(--fs-sm);
    color: var(--text-2);
    margin: var(--a-3) 0 var(--a-1);
    font-weight: 600;
  }
  .gross {
    display: flex;
    align-items: center;
    gap: var(--a-3);
    padding: var(--a-4);
    border-radius: var(--r-3, 12px);
    background: var(--ok-weich);
    color: var(--ok-text);
    font-size: 1.25rem;
  }
  .gross.warn {
    background: var(--warn-weich);
    color: var(--warn-text);
  }
  .gross.danger {
    background: var(--fehler-weich);
    color: var(--fehler-text);
  }
  .gross .led {
    width: 1.1rem;
    height: 1.1rem;
  }
  .zeile {
    display: flex;
    align-items: center;
    gap: var(--a-3);
    padding: var(--a-2) 0;
    margin: 0;
    color: inherit;
    text-decoration: none;
    min-height: 44px;
  }
  .mitte {
    flex: 1;
    display: grid;
    min-width: 0;
  }
  .titel {
    font-weight: 600;
  }
  .text {
    color: var(--text-2);
    overflow-wrap: anywhere;
  }
  .balken {
    display: block;
    height: 6px;
    border-radius: 3px;
    background: var(--flaeche-3);
    overflow: hidden;
  }
  .balken i {
    display: block;
    height: 100%;
    background: var(--taste);
  }
  footer {
    margin-top: var(--a-4);
  }
  .btn {
    min-height: 44px;
  }
</style>
