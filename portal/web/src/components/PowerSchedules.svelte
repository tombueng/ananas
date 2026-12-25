<script>
  // Schedules for restart and shutdown (/api/power-schedules). The calendar uses the
  // systemd OnCalendar syntax; while typing, the next three times are shown.
  import Icon from './Icon.svelte';
  import Dialog from './Dialog.svelte';
  import Segmented from './Segmented.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { toast, errorText } from '../lib/state.svelte.js';
  import { lageNeu } from '../lib/lage.svelte.js';
  import { useRouter, qget } from '../lib/router.svelte.js';
  const router = useRouter();
  import { t, i18n, locale } from '../lib/i18n.svelte.js';

  const en = resource('/api/power-schedules');
  let offen = $state(['schedule', 'zeitplan'].includes(qget(router.query, 'new', 'neu')));
  let neu = $state({ action: 'reboot', calendar: 'Sun 04:30', label: '' });
  let vorschau = $state(null);
  let pruefFehler = $state('');
  let busy = $state(false);

  const VORLAGEN = [
    ['Sun 04:30', 'en.v.sonntag'],
    ['*-*-* 03:00', 'en.v.taeglich'],
    ['Mon..Fri 23:00', 'en.v.werktags'],
    ['*-*-01 05:00', 'en.v.monatlich'],
  ];
  const fmt = (ts) => new Date(ts * 1000).toLocaleString(locale(), { weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });

  let timer;
  $effect(() => {
    const cal = neu.calendar.trim();
    if (!offen) return;
    clearTimeout(timer);
    if (!cal) {
      vorschau = null;
      return;
    }
    timer = setTimeout(async () => {
      try {
        vorschau = await api('/api/power-schedules/check', { method: 'POST', body: { calendar: cal } });
        pruefFehler = '';
      } catch (e) {
        vorschau = null;
        pruefFehler = e.message;
      }
    }, 350);
  });

  async function anlegen(e) {
    e.preventDefault();
    if (!vorschau || pruefFehler) return;
    busy = true;
    try {
      await api('/api/power-schedules', { method: 'POST', body: { action: neu.action, calendar: neu.calendar.trim(), label: neu.label.trim() } });
      toast(t('en.angelegt'));
      offen = false;
      neu = { action: 'reboot', calendar: 'Sun 04:30', label: '' };
      en.reload();
      lageNeu('energie');
    } catch (err) {
      toast(err.message, 'error', 8000);
    } finally {
      busy = false;
    }
  }
  const aktion = (s) => (s.action === 'reboot' ? t('en.neustart') : s.action === 'sleep' ? t('en.schlafen') : t('en.aus'));
  async function loeschen(s) {
    const ok = await confirm({ title: t('en.loeschen.q', { l: s.label || s.calendar }), detail: t('en.loeschen.d'), confirmLabel: t('en.loeschen') });
    if (!ok) return;
    try {
      await api(`/api/power-schedules/${encodeURIComponent(s.id)}/delete`, { method: 'POST', body: {} });
      toast(t('en.geloescht'));
      en.reload();
      lageNeu('energie');
    } catch (err) {
      toast(err.message, 'error', 8000);
    }
  }
</script>

<section class="abschnitt" id="power-schedules" aria-labelledby="en-h">
  <div class="abschnitt-kopf">
    <h2 class="abschnittstitel" id="en-h">{t('en.titel')}</h2>
    <span class="neben">{t('en.neben')}</span>
    <button class="btn small rechts" type="button" onclick={() => (offen = true)} disabled={!en.data || en.data.schedules.length >= en.data.max}><Icon name="plus" size={15} />{t('en.neu')}</button>
  </div>
  {#if en.loading}
    <div class="gruppe leer-zeile">…</div>
  {:else if en.error}
    <div class="hinweis fehler"><span class="led fehler" aria-hidden="true"></span><div><div class="titel">{t('en.fehler')}</div><div class="text">{errorText(en.error)}</div></div><span></span></div>
  {:else}
    <div class="gruppe">
      {#each en.data.schedules as s (s.id)}
        <div class="zeile">
          <span class="led {s.active === 'active' ? 'ok' : 'warn'}" aria-hidden="true"></span>
          <span>
            <span class="titel">{s.label || aktion(s)}</span>
            <span class="text block">{aktion(s)}, <code>{s.calendar}</code>{s.action === 'sleep' ? ' → ' + s.wake : ''}{s.next ? ', ' + t('en.naechst', { t: fmt(s.next) }) : ''}</span>
          </span>
          <span class="hinten"><button class="btn small ghost danger" type="button" onclick={() => loeschen(s)}>{t('en.loeschen')}</button></span>
        </div>
      {:else}
        <div class="zeile"><span class="led aus" aria-hidden="true"></span><span class="muted">{t('en.keine')}</span><span></span></div>
      {/each}
      {#if en.data.wake && !en.data.wake.available}
        <div class="zeile wecken"><Icon name="info" size={16} /><span class="text">{(i18n.lang === 'en' && en.data.wake.reason_en) || en.data.wake.reason}</span><span></span></div>
      {/if}
    </div>
  {/if}
</section>

<Dialog bind:open={offen} side title={t('en.neu')}>
  <form class="formular" id="power-form" onsubmit={anlegen} novalidate>
    <div class="field">
      <span class="feldname">{t('en.was')}</span>
      <Segmented bind:value={neu.action} label={t('en.was')} options={[['reboot', t('en.neustart')], ['poweroff', t('en.aus')]]} />
      {#if neu.action === 'poweroff'}<span class="fhint warn">{t('en.aus.h')}</span>{/if}
    </div>
    <div class="field">
      <label for="en-cal">{t('en.wann')}</label>
      <input id="en-cal" class="input code" bind:value={neu.calendar} autocomplete="off" spellcheck="false" aria-invalid={!!pruefFehler} aria-describedby="en-cal-h" />
      <div class="vorlagen">
        {#each VORLAGEN as [cal, key] (cal)}<button type="button" class="vorlage" aria-pressed={neu.calendar === cal} onclick={() => (neu.calendar = cal)}>{t(key)}</button>{/each}
      </div>
      <span class="fhint" id="en-cal-h">{t('en.wann.h')}</span>
      {#if pruefFehler}<span class="ferr">{pruefFehler}</span>{/if}
    </div>
    {#if vorschau}
      <div class="vorschau">
        <span class="feldname">{t('en.vorschau')}</span>
        {#if vorschau.next?.length}
          <ol>{#each vorschau.next as ts (ts)}<li class="num">{fmt(ts)}</li>{/each}</ol>
        {:else}
          <span class="leise">{t('en.nie')}</span>
        {/if}
      </div>
    {/if}
    <div class="field">
      <label for="en-label">{t('en.name')}</label>
      <input id="en-label" class="input" bind:value={neu.label} maxlength="60" placeholder={t('en.name.p')} />
    </div>
  </form>
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (offen = false)}>{t('common.cancel')}</button>
    <button class="btn primary" type="submit" form="power-form" disabled={busy || !vorschau || !!pruefFehler}>{t('en.anlegen')}</button>
  {/snippet}
</Dialog>

<style>
  .block {
    display: block;
  }
  .leer-zeile {
    padding: var(--a-4) var(--a-5);
  }
  .wecken {
    background: var(--flaeche-2);
    min-height: 0;
  }
  .wecken :global(svg) {
    color: var(--text-3);
  }
  .formular {
    display: grid;
    gap: var(--a-5);
  }
  .feldname {
    font-size: 0.875rem;
    font-weight: 600;
  }
  .fhint {
    font-size: var(--t-sm);
    color: var(--text-3);
  }
  .fhint.warn {
    color: var(--warn-text);
  }
  .ferr {
    font-size: var(--t-sm);
    color: var(--fehler-text);
    font-weight: 560;
  }
  .vorlagen {
    display: flex;
    gap: 6px;
    flex-wrap: wrap;
  }
  .vorlage {
    height: 30px;
    padding: 0 10px;
    border: 1px solid var(--linie-2);
    border-radius: 999px;
    background: var(--flaeche);
    color: var(--text-2);
    font-size: var(--t-sm);
    cursor: pointer;
  }
  .vorlage[aria-pressed='true'] {
    border-color: var(--taste);
    color: var(--taste);
    background: var(--taste-weich);
  }
  .vorschau {
    display: grid;
    gap: 6px;
    padding: var(--a-3) var(--a-4);
    border-radius: var(--r-gruppe);
    background: var(--flaeche-2);
    border: 1px solid var(--linie);
  }
  .vorschau ol {
    margin: 0;
    padding-left: 1.3em;
  }
</style>
