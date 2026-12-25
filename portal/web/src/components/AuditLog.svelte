<script>
  // Change log (/var/log/nasportal/audit.log): who changed what, when, with which result.
  import Icon from './Icon.svelte';
  import ErrorState from './ErrorState.svelte';
  import Loading from './Loading.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { dateTime } from '../lib/format.js';
  import { openJob } from '../lib/jobs.svelte.js';

  const log = resource('/api/audit?lines=500', { interval: 20_000 });
  let q = $state('');
  let onlyErr = $state(false);
  const entries = $derived(
    [...(log.data?.entries || [])]
      .reverse()
      .filter((e) => (!onlyErr || e.result !== 'ok') && (!q || JSON.stringify(e).toLowerCase().includes(q.toLowerCase()))),
  );
  function params(p) {
    if (!p) return '';
    return Object.entries(p)
      .map(([k, v]) => `${k}=${typeof v === 'object' ? JSON.stringify(v) : v}`)
      .join('  ');
  }
  // old action names still found in older log entries
  const legacyAuditActions = {
    'tunnel.vorschau': 'tunnel.preview', 'tunnel.anwenden': 'tunnel.apply', 'tunnel.bestaetigen': 'tunnel.confirm',
    'tunnel.zurueck': 'tunnel.revert', 'tunnel.vorbereiten': 'tunnel.prepare', 'tunnelzugang.rollback': 'tunnel.rollback',
    'herkunft.setzen': 'origin.set', 'herkunft.vorgabe': 'origin.default', 'herkunft.zuruecksetzen': 'origin.reset',
    'herkunft.abgelehnt': 'origin.rejected', 'herkunft.sitzung_beendet': 'origin.session_ended', 'herkunft.audit': 'origin.audit',
    'herkunft.json': 'origin.json', 'geraet.entfernt': 'device.removed', 'geraet.vertraut': 'device.trusted',
    'geraet.genutzt': 'device.used', 'geraet.audit': 'device.audit', 'katalog.install': 'catalog.install',
    'katalog.remove': 'catalog.remove', 'katalog.list': 'catalog.list', 'katalog.nachlauf': 'catalog.postrun',
    'katalog.anpassung': 'catalog.customization', 'datei.loeschen': 'file.delete', 'datei.verschieben': 'file.move',
    'datei.umbenennen': 'file.rename', 'datei.schreiben': 'file.write', 'datei.ordner': 'file.folder', 'datei.kopieren': 'file.copy',
    'sicherung.pause': 'backup.pause', 'sicherung.status': 'backup.status', 'sicherung.lauf': 'backup.run',
    'einrichtung.json': 'getting_started.json',
  };
  const label = (raw) => {
    const a = legacyAuditActions[raw] || raw;
    const k = 'audit.' + a;
    const s = t(k);
    return s === a.split('.').pop() ? raw : s;
  };
</script>

<div class="toolbar">
  <input class="input filter" type="search" placeholder={t('log.filter')} bind:value={q} aria-label={t('log.filter')} />
  <label class="small check"><input type="checkbox" bind:checked={onlyErr} />{t('audit.onlyErrors')}</label>
  <span class="spacer"></span>
  <button class="btn small" type="button" onclick={() => log.reload()}><Icon name="refresh" size={15} />{t('common.refresh')}</button>
</div>
{#if log.loading}
  <Loading rows={6} />
{:else if log.error}
  <ErrorState title={log.error.message} onretry={() => log.reload()} />
{:else if !entries.length}
  <p class="muted">{t('audit.empty')}</p>
{:else}
  <div class="panel wrap">
    <table class="table">
      <thead><tr><th>{t('audit.time')}</th><th>{t('audit.user')}</th><th>{t('audit.action')}</th><th>{t('audit.params')}</th><th>{t('audit.result')}</th></tr></thead>
      <tbody>
        {#each entries as e, i (i)}
          <tr class:err={e.result !== 'ok'}>
            <td class="small num nowrap">{dateTime(Date.parse(e.time) / 1000)}</td>
            <td class="small">{e.user || '–'}<span class="muted ip">{e.ip}</span></td>
            <td class="small"><strong>{label(e.action)}</strong><span class="muted code">{e.action}</span></td>
            <td class="small params"><code>{params(e.params)}</code></td>
            <td class="small">
              {#if e.result === 'ok'}<span class="badge ok">{t('audit.ok')}</span>{:else}<span class="badge danger" title={e.error}>{t('audit.error')}</span><span class="errtext">{e.error}</span>{/if}
              {#if e.job}<button class="btn ghost small" type="button" onclick={() => openJob({ job: e.job }, label(e.action))}>{t('audit.job')}</button>{/if}
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  </div>
{/if}

<style>
  .filter {
    flex: 1;
    max-width: 360px;
    min-height: 36px;
  }
  .check {
    display: flex;
    gap: var(--sp-2);
    align-items: center;
  }
  .wrap {
    overflow-x: auto;
    padding: var(--sp-2) var(--sp-3);
    margin-top: var(--sp-3);
  }
  .nowrap {
    white-space: nowrap;
  }
  .ip,
  .code {
    display: block;
    font-size: var(--fs-xs);
  }
  .params code {
    font-size: var(--fs-xs);
    overflow-wrap: anywhere;
  }
  tr.err td {
    background: var(--danger-soft);
  }
  .errtext {
    display: block;
    font-size: var(--fs-xs);
    color: var(--danger);
    max-width: 40ch;
  }
</style>
