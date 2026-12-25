<script>
  import Icon from '../components/Icon.svelte';
  import PageHeader from '../components/PageHeader.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import Loading from '../components/Loading.svelte';
  import Segmented from '../components/Segmented.svelte';
  import ShareEditor from '../components/ShareEditor.svelte';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { toast } from '../lib/state.svelte.js';
  import { resource } from '../lib/resource.svelte.js';
  import { errorText } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { useRouter, qget } from '../lib/router.svelte.js';
  const router = useRouter();
  import { relTime } from '../lib/format.js';
  import { app } from '../lib/state.svelte.js';
  import { ts } from '../lib/texte-sftp.js';

  // tab "SFTP access" (only when [sftp] is switched on); the page is loaded on first use
  const sftpOn = $derived(!!app.meta?.capabilities?.sftp);
  let tab = $state(qget(router.query, 'tab') === 'sftp' ? 'sftp' : 'shares');
  let SftpAccess = $state.raw(null);
  $effect(() => {
    if (tab === 'sftp' && sftpOn && !SftpAccess) import('./SftpAccess.svelte').then((m) => (SftpAccess = m.default));
  });

  const sh = resource('/api/shares', { interval: 15_000 });
  const mg = resource('/api/shares/manage');
  let edOpen = $state(false);
  let edShare = $state(null);
  let migrating = $state(false);
  const managed = $derived(new Set(mg.data?.managed || []));
  // /shares?new=1 from the palette: open the editor once the management is known
  let neuOffen = false;
  $effect(() => {
    if (!neuOffen && qget(router.query, 'new', 'neu') === '1' && mg.data?.migrated) {
      neuOffen = true;
      edit(null);
    }
  });

  function edit(s) {
    edShare = s;
    edOpen = true;
  }
  function changed() {
    sh.reload();
    mg.reload();
  }
  async function migrate() {
    const ok = await confirm({
      title: t('shm.migrate.q'),
      detail: t('shm.migrate.d'),
      items: [t('shm.migrate.i1'), t('shm.migrate.i2', { d: mg.data.shares_dir }), t('shm.migrate.i3'), t('shm.migrate.i4')],
      confirmLabel: t('shm.migrate'),
    });
    if (!ok) return;
    migrating = true;
    try {
      await api('/api/shares/migrate', { method: 'POST', body: {} });
      toast(t('shm.migrated'));
      changed();
    } catch (e) {
      toast(e.message, 'error', 12000);
    } finally {
      migrating = false;
    }
  }
  let q = $state('');
  let showHidden = $state(true);
  let ansicht = $state('alle'); // alle, sichtbar, versteckt

  const all = $derived(sh.data?.shares || []);
  const conns = $derived(sh.data?.status?.connections || []);
  const connCount = $derived(
    conns.reduce((m, c) => {
      m[c.share] = (m[c.share] || 0) + 1;
      return m;
    }, {}),
  );
  const shown = $derived(
    all.filter((s) => {
      if (ansicht === 'sichtbar' && !s.browseable) return false;
      if (ansicht === 'versteckt' && s.browseable) return false;
      if (!q) return true;
      return (s.name + ' ' + (s.comment || '') + ' ' + s.path).toLowerCase().includes(q.toLowerCase());
    }),
  );
  const g = $derived(sh.data?.global || {});
  const versteckt = $derived(all.filter((s) => !s.browseable).length);
  function zustand(s) {
    if (!s.available) return ['fehler', t('sh.disabled')];
    if (connCount[s.name]) return ['ok', t('sh.conns', { n: connCount[s.name] })];
    if (s.read_only) return ['aus', t('sh.ro')];
    return ['ok', t('sh.bereit')];
  }
  function zeile(s) {
    if (managed.has(s.name)) edit(s);
  }

  function who(s) {
    if (s.special === 'homes' || (s.valid_users.length === 1 && s.valid_users[0] === '%S')) return [t('sh.self')];
    if (!s.valid_users.length) return [t('sh.everyone')];
    return s.valid_users.map((u) => (u.startsWith('@') || u.startsWith('+') ? t('sh.group', { g: u.replace(/^[@+&]+/, '') }) : u));
  }
</script>

<div class="page">
  <PageHeader title={t('sh.title')} intro={t('sh.intro')}>
    <a class="btn small" href="/snapshots"><Icon name="snapshots" size={15} />{t('nav.snapshots')}</a>
    {#if mg.data?.migrated && tab === 'shares'}
      <button class="btn small primary" type="button" onclick={() => edit(null)}><Icon name="plus" size={15} />{t('shm.create')}</button>
    {/if}
  </PageHeader>

  {#if sftpOn}
    <div class="reiter"><Segmented bind:value={tab} label={t('sh.title')} options={[['shares', ts('sf.tab.shares')], ['sftp', ts('sf.tab')]]} /></div>
  {/if}

  {#if tab === 'sftp' && sftpOn}
    {#if SftpAccess}<SftpAccess />{:else}<Loading rows={4} />{/if}
  {:else}

  {#if mg.error}
    <div class="hinweis warn">
      <span class="led warn" aria-hidden="true"></span>
      <div><div class="titel">{t('sh.nurLesen')}</div><div class="text">{errorText(mg.error)}</div></div>
      <button class="btn small" type="button" onclick={() => mg.reload()}>{t('common.retry')}</button>
    </div>
  {:else if mg.data && !mg.data.migrated}
    <div class="hinweis blau">
      <span class="led blau" aria-hidden="true"></span>
      <div><div class="titel">{t('shm.setup')}</div><div class="text">{t('shm.setup.d')}</div>
        {#if !mg.data.can_migrate}<div class="text warn-text">{t('shm.setup.blocked', { r: mg.data.reason || '' })}</div>{/if}</div>
      {#if mg.data.can_migrate}
        <button class="btn small primary" type="button" onclick={migrate} disabled={migrating}>{migrating ? t('common.loading') : t('shm.migrate')}</button>
      {:else}<span></span>{/if}
    </div>
  {/if}

  {#if sh.loading}
    <Loading rows={6} />
  {:else if sh.error}
    <ErrorState title={errorText(sh.error, t('sh.title'))} onretry={() => sh.reload()} />
  {:else if !sh.data.available}
    <ErrorState title={t('sh.unavailable')} detail={`${sh.data.config_file}: ${sh.data.error || ''}`} onretry={() => sh.reload()} />
  {:else}
    <section class="abschnitt" aria-labelledby="liste-h">
      <h2 class="sr-only" id="liste-h">{t('sh.list')}</h2>
      <div class="toolbar">
        <input class="input suche" type="search" placeholder={t('sh.filter')} bind:value={q} aria-label={t('sh.filter')} />
        <Segmented bind:value={ansicht} label={t('sh.list')} options={[['alle', t('sh.f.alle', { n: all.length })], ['sichtbar', t('sh.f.sichtbar')], ['versteckt', t('sh.f.versteckt', { n: versteckt })]]} />
        <span class="spacer"></span>
        <button class="btn small ghost" type="button" onclick={() => sh.reload()}><Icon name="refresh" size={15} />{t('common.refresh')}</button>
      </div>
      {#if !all.length}
        <EmptyState icon="shares" title={t('sh.empty')} detail={mg.data?.migrated ? t('sh.empty.d') : ''}>
          {#if mg.data?.migrated}<button class="btn primary" type="button" onclick={() => edit(null)}>{t('shm.create')}</button>{/if}
        </EmptyState>
      {:else if !shown.length}
        <EmptyState icon="search" title={t('sh.nomatch')} />
      {:else}
        <div class="gruppe">
          <table class="table liste">
            <thead>
              <tr>
                <th scope="col">{t('sh.name')}</th>
                <th scope="col">{t('sh.zustand')}</th>
                <th scope="col">{t('sh.access')}</th>
                <th scope="col">{t('sh.schutz')}</th>
                <th scope="col"><span class="sr-only">{t('common.edit')}</span></th>
              </tr>
            </thead>
            <tbody>
              {#each shown as s (s.name)}
                {@const [led, wort] = zustand(s)}
                <tr class:klickbar={managed.has(s.name)} class:aus={!s.available} onclick={() => zeile(s)}>
                  <td data-titel="">
                    <span class="name">{s.special === 'homes' ? `${s.name} (${t('sh.homes')})` : s.name}
                      {#if !s.browseable}<span class="versteckt" title={t('sh.hidden.d')}><Icon name="eyeOff" size={14} /></span>{/if}</span>
                    <span class="unter">{s.comment || ''}{s.comment ? ', ' : ''}<code>{s.path || '~'}</code></span>
                  </td>
                  <td data-titel={t('sh.zustand')}><span class="status {led}"><span class="led {led}" aria-hidden="true"></span><span class="wort">{wort}</span></span></td>
                  <td class="wer" data-titel={t('sh.access')}>{who(s).join(', ')}{#if s.guest_ok} <span class="etikett warn">{t('sh.guest')}</span>{/if}</td>
                  <td data-titel={t('sh.schutz')}>
                    <span class="schutz">
                      {#if s.shadow_copy}<span class="etikett" title={t('sh.shadow.d')}><Icon name="snapshots" size={12} />{t('sh.shadow.kurz')}</span>{/if}
                      {#if s.recycle}<span class="etikett" title={t('sh.recycle.d', { r: s.recycle_repo })}><Icon name="trash" size={12} />{t('sh.recycle')}</span>{/if}
                      {#if s.time_machine}<span class="etikett" title={t('sh.tm.d')}><Icon name="monitor" size={12} />{t('sh.tm')}</span>{/if}
                      {#if s.nfs?.enabled}<span class="etikett" title={t('sh.nfs.d', { c: s.nfs.clients.join(', ') })}><Icon name="shares" size={12} />{t('sh.nfs')}</span>{/if}
                      {#if !s.shadow_copy && !s.recycle && !s.time_machine && !s.nfs?.enabled}<span class="leise">{t('sh.ohneschutz')}</span>{/if}
                    </span>
                  </td>
                  <td class="aktion">
                    {#if managed.has(s.name)}
                      <button class="btn small ghost" type="button" onclick={(e) => { e.stopPropagation(); edit(s); }} aria-label={t('shm.edit', { s: s.name })}>{t('common.edit')}<Icon name="chevron" size={14} /></button>
                    {:else if mg.data?.migrated}
                      <span class="etikett" title={t('sh.fremd.d')}>{t('sh.fremd')}</span>
                    {/if}
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
        {#if g.workgroup || g.netbios_name}
          <p class="leise small">{t('sh.global', { w: g.workgroup || '–', n: g.netbios_name || '–', p: g.min_protocol || 'SMB2_02' })}</p>
        {/if}
      {/if}
    </section>

    <section class="abschnitt" aria-labelledby="conn-h">
      <div class="abschnitt-kopf">
        <h2 class="abschnittstitel" id="conn-h">{t('sh.connected')}</h2>
        {#if sh.data.status.available}<span class="neben">{t('sh.connected.count', { n: conns.length })}</span>{/if}
      </div>
      {#if !sh.data.status.available}
        <div class="hinweis"><span class="led aus" aria-hidden="true"></span><div><div class="titel">{t('sh.status.unavailable')}</div><div class="text">{sh.data.status.error || ''}</div></div><span></span></div>
      {:else if !conns.length}
        <div class="gruppe leer-zeile"><span class="led aus" aria-hidden="true"></span>{t('sh.nobody')}</div>
      {:else}
        <div class="gruppe">
          {#each conns as c, i (i)}
            <div class="zeile verbindung">
              <Icon name="monitor" />
              <span>
                <span class="titel">{c.user || '–'}</span>
                <span class="text kennung"> {c.address || c.machine}{#if c.machine && c.machine !== c.address}{' '}({c.machine}){/if}, {c.protocol || 'SMB'}, {relTime(c.since)}</span>
              </span>
              <span class="hinten">
                <span>{c.share}</span>
                {#if c.encrypted}<span class="etikett ok"><Icon name="lock" size={12} />{t('sh.encrypted')}</span>
                {:else if c.signed}<span class="etikett">{t('sh.signed')}</span>
                {:else}<span class="etikett warn">{t('sh.plain')}</span>{/if}
              </span>
            </div>
          {/each}
        </div>
      {/if}
    </section>
  {/if}
  {/if}
</div>

<ShareEditor bind:open={edOpen} share={edShare} existing={all.map((x) => x.name)} volume={mg.data?.volume || '/volume1'} nfsInstalled={!!sh.data?.nfs_installed} onchanged={changed} />

<style>
  .reiter {
    margin-bottom: var(--a-4);
  }
  .warn-text {
    color: var(--warn-text);
  }
  .suche {
    max-width: 320px;
  }
  .liste .name {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    font-weight: 620;
  }
  .liste .unter {
    display: block;
    font-size: var(--t-sm);
    color: var(--text-3);
    max-width: 46ch;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .liste code {
    font-size: 0.92em;
  }
  .versteckt {
    display: inline-flex;
    color: var(--text-3);
  }
  .wer {
    color: var(--text-2);
    font-size: 0.875rem;
    max-width: 260px;
  }
  .schutz {
    display: flex;
    gap: 6px;
    flex-wrap: wrap;
  }
  .aktion {
    text-align: right;
    white-space: nowrap;
  }
  tr.klickbar {
    cursor: pointer;
  }
  tr.aus td {
    opacity: 0.6;
  }
  .leer-zeile {
    display: flex;
    gap: 12px;
    align-items: center;
    padding: var(--a-4) var(--a-5);
    color: var(--text-2);
  }
  .verbindung :global(svg) {
    color: var(--text-3);
  }
  @container (max-width: 1023px) {
    .suche {
      max-width: none;
      flex-basis: 100%;
    }
    .liste thead {
      display: none;
    }
    .liste,
    .liste tbody,
    .liste tr,
    .liste td {
      display: block;
    }
    .liste tr {
      position: relative;
      padding: 12px var(--a-4);
      border-top: 1px solid var(--linie);
    }
    .liste tr:first-child {
      border-top: 0;
    }
    .liste td {
      border: 0;
      padding: 3px 0;
    }
    .liste td.aktion {
      position: absolute;
      right: 8px;
      top: 8px;
      padding: 0;
    }
    .liste .unter {
      max-width: calc(100% - 90px);
    }
    .wer {
      max-width: none;
    }
    .verbindung .hinten {
      grid-column: 2;
    }
    .verbindung {
      grid-template-columns: auto 1fr;
    }
  }
</style>
