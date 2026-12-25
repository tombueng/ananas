<script>
  import { getMigrated } from './lib/storage.js';
  import Icon from './components/Icon.svelte';
  import Toasts from './components/Toasts.svelte';
  import ConfirmHost from './components/ConfirmHost.svelte';
  import JobDialog from './components/JobDialog.svelte';
  import { jobsState, refreshJobs, openJob } from './lib/jobs.svelte.js';
  import NetzBestaetigen from './pages/NetzBestaetigen.svelte';
  import { lage, lageNeu } from './lib/lage.svelte.js';
  import Loading from './components/Loading.svelte';
  import Dashboard from './pages/Dashboard.svelte';
  import { api, setUnauthorizedHandler } from './lib/api.js';
  import { app, toast, markActivity, recentlyActive } from './lib/state.svelte.js';
  import { live, connect, disconnect, loadSystem, setLogoutHandler } from './lib/live.svelte.js';
  import { t, i18n, setLang, initLang, ensureSeiten } from './lib/i18n.svelte.js';
  import { theme, cycleTheme, initTheme } from './lib/theme.svelte.js';
  import { routes, router, current, navigate, initRouter, bereiche, areaStart } from './lib/router.svelte.js';
  import Leiste from './components/Leiste.svelte';
  import Vorgaenge from './components/Vorgaenge.svelte';
  import MeldungenAufklapper from './components/MeldungenAufklapper.svelte';
  import { lageStarten, lageStoppen, meldungen, bereichsLeuchten } from './lib/lage.svelte.js';
  import Desktop from './desktop/Desktop.svelte';
  import { ansicht, ansichtInit, setAnsicht } from './desktop/desktop.svelte.js';
  import { td } from './desktop/texte.js';
  import TenantBanner from './components/TenantBanner.svelte';
  import { inTenant, tenantPages } from './lib/tenant.svelte.js';
  import { sichtbareBereiche } from './lib/router.svelte.js';

  // The overview is in the main bundle; every other page is loaded on first use.
  const loaders = {
    apps: () => import('./pages/Apps.svelte'),
    hardware: () => import('./pages/Hardware.svelte'),
    energy: () => import('./pages/Energy.svelte'),
    containers: () => import('./pages/Containers.svelte'),
    vms: () => import('./pages/VMs.svelte'),
    storage: () => import('./pages/Storage.svelte'),
    shares: () => import('./pages/Shares.svelte'),
    snapshots: () => import('./pages/Snapshots.svelte'),
    network: () => import('./pages/Network.svelte'),
    logs: () => import('./pages/Logs.svelte'),
    users: () => import('./pages/Users.svelte'),
    tenants: () => import('./pages/Tenants.svelte'),
    myusers: () => import('./pages/MyUsers.svelte'),
    tasks: () => import('./pages/Tasks.svelte'),
    system: () => import('./pages/System.svelte'),
    help: () => import('./pages/Help.svelte'),
    files: () => import('./pages/Explorer.svelte'),
    backup: () => import('./pages/Backup.svelte'),
    resources: () => import('./pages/Resources.svelte'),
    updatehistory: () => import('./pages/UpdateHistory.svelte'),
    chronik: () => import('./pages/HistoryStorage.svelte'),
    catalog: () => import('./pages/Catalog.svelte'),
    notifications: () => import('./pages/Notifications.svelte'),
    account: () => import('./pages/Account.svelte'),
    appearance: () => import('./desktop/Erscheinung.svelte'),
    processes: () => import('./pages/Prozesse.svelte'),
    anmeldedienst: () => import('./pages/SignInService.svelte'),
    gateway: () => import('./pages/Gateway.svelte'),
    hosting: () => import('./pages/Hosting.svelte'),
    memory: () => import('./pages/Memory.svelte'),
    mail: () => import('./pages/Mail.svelte'),
    cloudsync: () => import('./pages/CloudSync.svelte'),
    assistants: () => import('./pages/Assistants.svelte'),
    setup: () => import('./pages/InitialSetup.svelte'),
    certificates: () => import('./pages/Certificates.svelte'),
    ports: () => import('./pages/PortForwards.svelte'),
    firewall: () => import('./pages/Firewall.svelte'),
    clientbackup: () => import('./pages/ClientBackup.svelte'),
    protection: () => import('./pages/Protection.svelte'),
    backuppartner: () => import('./pages/BackupPartner.svelte'),
    phonevpn: () => import('./pages/PhoneVpn.svelte'),
  };
  // Rarely used overlays are fetched on first use, not with the first page.
  let HelpDrawer = $state.raw(null);
  let Palette = $state.raw(null);
  $effect(() => {
    if (app.helpOpen && !HelpDrawer) import('./components/HelpDrawer.svelte').then((m) => (HelpDrawer = m.default));
  });
  $effect(() => {
    if (app.paletteOpen && !Palette) import('./components/Palette.svelte').then((m) => (Palette = m.default));
  });

  let loaded = $state.raw({ dashboard: Dashboard });
  let loadError = $state('');

  let ready = $state(false);
  let mainEl = $state();
  const route = $derived(current());
  const Page = $derived(loaded[route.key]);

  $effect(() => {
    const key = route.key;
    if (loaded[key] || !loaders[key]) return;
    loadError = '';
    Promise.all([loaders[key](), i18n.lang === 'de' ? ensureSeiten() : 0])
      .then(([m]) => (loaded = { ...loaded, [key]: m.default }))
      .catch((e) => (loadError = e.message));
  });

  async function boot() {
    initRouter();
    try {
      app.meta = await api('/api/meta');
    } catch {
      app.meta = { title: 'NAS', theme: 'auto', language: 'de', model: 'DS218+' };
    }
    initTheme(app.meta.theme);
    initLang(app.meta.language);
    ansichtInit();
    try {
      app.session = await api('/api/session');
      if (await followTarget()) return;
      startSession();
    } catch {
      app.session = null;
    }
    ready = true;
  }
  boot();

  // /login?target=https://<this host>:<port>/… – back to the app that sent us here
  // (also the single sign-on: target = …/oidc/authorize?…)
  async function followTarget() {
    if (location.pathname !== '/login') return false;
    const sp = new URLSearchParams(location.search);
    const ziel = sp.get('target') ?? sp.get('ziel');
    if (ziel && app.session?.totp_setup_required) zielMerken(ziel);
    else if (ziel && (await zielFolgen(ziel))) return true;
    navigate('/', { replace: true });
    return false;
  }

  // The server checks the target (same host, https, or the OIDC issuer).
  async function zielFolgen(ziel) {
    try {
      const d = await api('/api/auth/target?target=' + encodeURIComponent(ziel));
      location.replace(d.redirect);
      return true;
    } catch {
      return false;
    }
  }

  // Users who must set up two-factor login first come back to the app
  // afterwards: the target waits in sessionStorage (this tab only).
  const ZIEL_KEY = 'nasportal.target';
  function zielMerken(ziel) {
    try {
      sessionStorage.setItem(ZIEL_KEY, ziel);
    } catch {}
  }
  function gemerktesZiel() {
    try {
      const z = getMigrated(sessionStorage, ZIEL_KEY, 'nasportal.ziel');
      sessionStorage.removeItem(ZIEL_KEY);
      return z;
    } catch {
      return null;
    }
  }

  function startSession() {
    app.sessionMessage = '';
    if (app.session?.totp_setup_required) return; // only the 2FA set-up is allowed
    // a tenant scope has no system data: nothing to poll, nothing to stream
    if (inTenant()) return;
    loadSystem().catch(() => {});
    connect();
    lageStarten();
  }

  function onlogin(s) {
    if (s.redirect) {
      location.replace(s.redirect);
      return;
    }
    if (s.totp_setup_required && location.pathname === '/login') {
      const sp = new URLSearchParams(location.search);
      const ziel = sp.get('target') ?? sp.get('ziel');
      if (ziel) zielMerken(ziel);
    }
    if (location.pathname === '/login') navigate('/', { replace: true });
    app.session = s;
    markActivity();
    startSession();
    if (s.factor === 'recovery') toast(t('login.recoveryLeft', { n: s.recovery_left ?? 0 }), 'warn', 12000);
  }

  async function einrichtungFertig() {
    app.session = { ...app.session, totp_setup_required: false };
    const ziel = gemerktesZiel();
    if (ziel && (await zielFolgen(ziel))) return;
    startSession();
  }

  // Session gone (timeout or ended by the server): back to sign-in, saying why.
  function expired(err) {
    if (!app.session) return;
    disconnect();
    lageStoppen();
    app.session = null;
    app.helpOpen = false;
    app.paletteOpen = false;
    app.sessionMessage = /session ended/i.test(err?.message || '') ? t('login.beendet') : t('login.expired');
  }
  setUnauthorizedHandler(expired);
  setLogoutHandler(expired);

  async function logout() {
    try {
      await api('/api/logout', { method: 'POST' });
    } catch {}
    disconnect();
    lageStoppen();
    app.session = null;
    live.system = null;
  }

  $effect(() => {
    if (!app.session || app.session.totp_setup_required || inTenant()) return;
    refreshJobs();
    const iv = setInterval(() => document.visibilityState === 'visible' && refreshJobs(), 10_000);
    return () => clearInterval(iv);
  });

  // user activity keeps the session alive; polling alone does not
  $effect(() => {
    if (!app.session) return;
    const mark = () => markActivity();
    addEventListener('pointerdown', mark, { passive: true });
    addEventListener('keydown', mark);
    const iv = setInterval(() => {
      if (recentlyActive()) api('/api/session').catch((e) => e.status === 401 && expired(e));
    }, 60_000);
    return () => {
      removeEventListener('pointerdown', mark);
      removeEventListener('keydown', mark);
      clearInterval(iv);
    };
  });

  let firstNav = true;
  $effect(() => {
    const label = t(route.label);
    document.title = `${label} – ${app.meta?.title || 'NAS'}`;
    router.path;
    app.navOpen = false;
    offen = '';
    if (firstNav) {
      firstNav = false;
      return;
    }
    if (desktopModus) return;
    queueMicrotask(() => {
      scrollTo({ top: 0 });
      mainEl?.querySelector('h1')?.focus({ preventScroll: true });
    });
  });

  const desktopModus = $derived(ansicht.modus === 'desktop' && ansicht.breit);

  // a tenant scope has only a few pages: everything else (also "/") leads to "My users"
  $effect(() => {
    if (app.session && inTenant() && !tenantPages().includes(route.key)) navigate('/my-users', { replace: true });
  });

  let gPending = false;
  function onkeydown(e) {
    if (!app.session) return;
    if (e.key === 'Escape' && (app.navOpen || offen)) {
      app.navOpen = false;
      offen = '';
      return;
    }
    const tag = e.target?.tagName;
    const typing = tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || e.target?.isContentEditable;
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
      e.preventDefault();
      app.paletteOpen = true;
      return;
    }
    if (typing || e.ctrlKey || e.metaKey || e.altKey || document.querySelector('dialog[open]')) return;
    if (e.key === '/') {
      e.preventDefault();
      app.paletteOpen = true;
    } else if (e.key === '?') {
      e.preventDefault();
      app.helpOpen = true;
    } else if (e.key === 'g') {
      gPending = true;
      setTimeout(() => (gPending = false), 1200);
    } else if (gPending && /^[0-9]$/.test(e.key)) {
      gPending = false;
      const r = routes[e.key === '0' ? 9 : +e.key - 1];
      if (r) navigate(r.path);
    }
  }

  async function hw(command) {
    try {
      await api('/api/hardware', { method: 'POST', body: { command } });
      toast(command === 'beep' ? t('hw.beep.done') : t('hw.ledtest.done'));
    } catch (err) {
      toast(err.message, 'error');
    }
  }

  let logUnits = $state([]);
  $effect(() => {
    if (app.paletteOpen && app.session && !logUnits.length) {
      api('/api/logs')
        .then((d) => (logUnits = d.units || []))
        .catch(() => {});
    }
  });

  const commands = $derived(inTenant() ? [
    { icon: theme.effective === 'dark' ? 'sun' : 'moon', label: t('pal.theme'), run: cycleTheme },
    { icon: 'globe', label: t('pal.lang'), run: () => setLang(i18n.lang === 'de' ? 'en' : 'de') },
    { icon: 'help', label: t('top.help'), run: () => (app.helpOpen = true) },
    { icon: 'logout', label: t('pal.logout'), run: logout },
  ] : [
    { icon: theme.effective === 'dark' ? 'sun' : 'moon', label: t('pal.theme'), run: cycleTheme },
    { icon: 'sun', label: td('menue.erscheinung'), run: () => navigate('/appearance') },
    { icon: 'globe', label: t('pal.lang'), run: () => setLang(i18n.lang === 'de' ? 'en' : 'de') },
    { icon: 'led', label: t('pal.ledtest'), run: () => hw('led-test') },
    { icon: 'beep', label: t('pal.beep'), run: () => hw('beep') },
    { icon: 'help', label: t('top.help'), run: () => (app.helpOpen = true) },
    { icon: 'plus', label: t('pal.freigabe'), run: () => navigate('/shares?new=1') },
    { icon: 'user', label: t('pal.benutzer'), run: () => navigate('/users?new=1') },
    { icon: 'snapshots', label: t('pal.snapshots'), run: snapshotsJetzt },
    { icon: 'package', label: t('pal.images'), run: imagesPruefen },
    { icon: 'clock', label: t('pal.zeitplan'), run: () => navigate('/system?new=schedule#power-schedules') },
    { icon: 'sliders', label: t('pal.netz'), run: () => navigate('/network?edit=1') },
    { icon: 'key', label: t('pal.totp'), run: () => navigate('/account') },
    { icon: 'bell', label: t('pal.melder'), run: () => navigate('/notifications') },
    { icon: 'ok', label: t('pal.erste'), run: ersteSchritteZeigen },
    { icon: 'logout', label: t('pal.logout'), run: logout },
    ...logUnits.map((u) => ({ icon: 'logs', label: t('pal.logs', { u: u.replace(/\.service$/, '') }), run: () => navigate('/logs?unit=' + encodeURIComponent(u)) })),
  ]);

  async function snapshotsJetzt() {
    try {
      const r = await api('/api/snapshots/btrbk', { method: 'POST', body: {} });
      openJob(r, t('pal.snapshots'));
    } catch (e) {
      toast(e.message, 'error', 8000);
    }
  }
  async function imagesPruefen() {
    try {
      await api('/api/updates/images/check', { method: 'POST', body: {} });
      toast(t('pal.images.laeuft'));
      navigate('/containers');
    } catch (e) {
      toast(e.message, 'error', 8000);
    }
  }
  async function ersteSchritteZeigen() {
    try {
      const d = await api('/api/getting-started');
      await Promise.all((d.items || []).filter((p) => p.hidden).map((p) => api(`/api/getting-started/${encodeURIComponent(p.id)}/show`, { method: 'POST', body: {} })));
    } catch {}
    if (router.path === '/') location.reload();
    else navigate('/');
  }

  const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform);

  let offen = $state('');
  const zahlMeldungen = $derived(meldungen().filter((m) => m.level !== 'info').length);
  const leuchten = $derived(bereichsLeuchten());
  function umschalten(name) {
    offen = offen === name ? '' : name;
  }
  function draussen(e) {
    if (!offen) return;
    if (e.target.closest?.('.aufklapper, [data-aufklapper]')) return;
    offen = '';
  }
  const unten = $derived(['uebersicht', 'dateien', 'apps', 'system'].filter((id) => sichtbareBereiche().some((b) => b.id === id)));

  // a network change waits for confirmation: show it on every page
  const netzOffen = $derived(lage.netz?.pending || null);
  let uhr = $state(Date.now() / 1000);
  $effect(() => {
    if (!netzOffen) return;
    const iv = setInterval(() => {
      uhr = Date.now() / 1000;
      if (uhr > netzOffen.deadline + 5) lageNeu('netz');
    }, 1000);
    return () => clearInterval(iv);
  });
  async function netzZuruecknehmen() {
    try {
      await api('/api/network/revert', { method: 'POST', body: { id: netzOffen.id } });
      toast(t('nw.zurueckgenommen'));
    } catch (e) {
      toast(e.message, 'error', 8000);
    }
    lageNeu('netz');
  }
</script>

<svelte:window {onkeydown} onclick={draussen} />

{#if router.path === '/netzwerk/bestaetigen'}
  <NetzBestaetigen />
{:else if !ready}
  <div class="boot" aria-busy="true"></div>
{:else if !app.session}
  {#await import('./pages/Login.svelte') then m}
    <m.default {onlogin} />
  {/await}
{:else if app.session.totp_setup_required}
  <main class="nur-einrichtung">
    <div class="innen">
      <div class="frontblende gehaeuse" aria-hidden="true"><span><span class="led warn"></span>Status</span><span><span class="led ok"></span>LAN</span><span class="taster"></span></div>
      <h1>{t('tfa.pflicht.titel')}</h1>
      <p class="muted">{t('tfa.pflicht.text', { u: app.session.user })}</p>
      {#await Promise.all([import('./components/ZweiFaktor.svelte'), import('./components/Passkeys.svelte')]) then [zf, pk]}
        <zf.default pflicht onfertig={einrichtungFertig} />
        <pk.default pflicht onfertig={einrichtungFertig} />
      {/await}
      <button class="btn ghost" type="button" onclick={logout}><Icon name="logout" size={16} />{t('top.logout')}</button>
    </div>
  </main>
{:else if router.path === '/quick'}
  {#await import('./pages/Quick.svelte') then m}
    <m.default {logout} />
  {/await}
{:else if desktopModus}
  <a class="skip-link" href="#main">{t('app.skip')}</a>
  <Desktop onlogout={logout} />
  {#if HelpDrawer}<HelpDrawer bind:open={app.helpOpen} />{/if}
  {#if Palette}<Palette bind:open={app.paletteOpen} {commands} />{/if}
  <JobDialog />
  <ConfirmHost />
{:else}
  <a class="skip-link" href="#main">{t('app.skip')}</a>
  <div class="rahmen">
    <Leiste />

    <div class="haupt">
      <header class="kopf">
        <a class="kopf-mobil" href="/">
          <span class="led {leuchten.uebersicht.led}" aria-hidden="true"></span>{live.system?.title || app.meta?.title}
        </a>
        <button class="suchfeld" type="button" onclick={() => (app.paletteOpen = true)} aria-keyshortcuts="Control+K">
          <Icon name="search" size={18} />
          <span class="label">{t('top.searchLong')}</span>
          <span class="tasten"><kbd>{isMac ? '⌘' : i18n.lang === 'de' ? 'Strg' : 'Ctrl'}</kbd><kbd>K</kbd></span>
        </button>
        {#if app.meta?.mock}
          <span class="etikett warn demo" title={t('top.mock.title')}>{t('top.mock')}</span>
        {/if}
        <span class="spacer"></span>
        <button class="kopf-knopf nur-mobil" type="button" onclick={() => (app.paletteOpen = true)} aria-label={t('top.search')}>
          <Icon name="search" />
        </button>
        <button
          class="kopf-knopf"
          type="button"
          data-aufklapper
          aria-expanded={offen === 'vorgaenge'}
          aria-controls="vorgaenge"
          onclick={() => umschalten('vorgaenge')}
          title={t('job.runningTitle')}
        >
          <span class="led {jobsState.running ? 'blau pulsieren' : 'aus'}" aria-hidden="true"></span>
          <span class="lang">{jobsState.running ? t('jobs.count', { n: jobsState.running }) : t('jobs.title')}</span>
          <span class="sr-only nur-mobil-text">{t('jobs.count', { n: jobsState.running })}</span>
        </button>
        <button
          class="kopf-knopf"
          type="button"
          data-aufklapper
          aria-expanded={offen === 'meldungen'}
          aria-controls="meldungen"
          onclick={() => umschalten('meldungen')}
          aria-label={t('mel.button', { n: zahlMeldungen })}
        >
          <Icon name="bell" />
          {#if zahlMeldungen}<span class="blase num">{zahlMeldungen}</span>{/if}
        </button>
        <button class="kopf-knopf" type="button" onclick={cycleTheme} aria-label={t('top.theme')} title={t('top.theme')}>
          <Icon name={theme.mode === 'auto' ? 'auto' : theme.effective === 'dark' ? 'moon' : 'sun'} />
        </button>
        <button class="kopf-knopf nur-desktop" type="button" onclick={() => (app.helpOpen = true)} aria-label={t('top.help')} aria-keyshortcuts="?">
          <Icon name="help" />
        </button>
        <div class="ich-rahmen">
          <button class="ich" type="button" data-aufklapper aria-expanded={offen === 'ich'} onclick={() => umschalten('ich')} aria-label={t('top.account', { u: app.session.user })}>
            {(app.session.user || '?').slice(0, 1).toUpperCase()}
          </button>
          {#if offen === 'ich'}
            <div class="aufklapper ich-menue" role="menu">
              <p class="wer"><b>{app.session.user}</b><span>{t('top.signedIn')}</span></p>
              <a role="menuitem" href="/account" onclick={() => (offen = '')}>
                <Icon name="key" size={16} />{t('nav.account')}
              </a>
              <button type="button" role="menuitem" onclick={() => { setLang(i18n.lang === 'de' ? 'en' : 'de'); offen = ''; }}>
                <Icon name="globe" size={16} />{i18n.lang === 'de' ? 'English' : 'Deutsch'}
              </button>
              <button type="button" role="menuitem" onclick={() => { app.helpOpen = true; offen = ''; }}>
                <Icon name="help" size={16} />{t('nav.help')}
              </button>
              {#if ansicht.breit}
                <button type="button" role="menuitem" onclick={() => { offen = ''; setAnsicht('desktop'); }}>
                  <Icon name="dashboard" size={16} />{td('ersch.desktop')}
                </button>
              {/if}
              <button type="button" role="menuitem" onclick={logout}>
                <Icon name="logout" size={16} />{t('top.logout')}
              </button>
            </div>
          {/if}
        </div>
      </header>

      {#if netzOffen}
        <div class="netz-wartet" role="status">
          <span class="led warn pulsieren" aria-hidden="true"></span>
          <span>{t('nw.wartet', { a: netzOffen.new_address || '', s: Math.max(0, Math.round(netzOffen.deadline - uhr)) })}</span>
          <button class="btn small" type="button" onclick={netzZuruecknehmen}>{t('nw.zuruecknehmen')}</button>
        </div>
      {/if}
      <main id="main" bind:this={mainEl} tabindex="-1">
        {#key route.key}
          {#if Page}
            <Page />
          {:else if loadError}
            <p class="muted">{t('err.network')} {loadError}</p>
          {:else}
            <Loading rows={6} />
          {/if}
        {/key}
      </main>
    </div>
  </div>

  <nav class="unterleiste gehaeuse" aria-label={t('nav.main')}>
    {#each unten as id (id)}
      {@const b = bereiche.find((x) => x.id === id)}
      <a href={areaStart(id)} aria-current={route.area === id ? 'page' : undefined}>
        <span class="led {leuchten[id].led}" class:pulsieren={leuchten[id].puls} aria-hidden="true"></span>
        <Icon name={id === 'uebersicht' ? 'gauge' : id === 'dateien' ? 'folderOpen' : id === 'apps' ? 'blocks' : 'sliders'} size={22} />
        <span>{t(b.label)}</span>
      </a>
    {/each}
    <button type="button" class:aktiv={app.navOpen || !unten.includes(route.area)} onclick={() => (app.navOpen = !app.navOpen)} aria-expanded={app.navOpen}>
      <span class="led {['speicher', 'sicherung', 'zugang', 'netzwerk'].map((x) => leuchten[x].led).includes('warn') ? 'warn' : 'ok'}" aria-hidden="true"></span>
      <Icon name="menu" size={22} />
      <span>{t('nav.more')}</span>
    </button>
  </nav>
  {#if app.navOpen}
    <button class="blatt-grund" type="button" tabindex="-1" aria-hidden="true" onclick={() => (app.navOpen = false)}></button>
    <div class="blatt gehaeuse" role="dialog" aria-label={t('nav.main')}>
      {#each sichtbareBereiche() as b (b.id)}
        <a href={areaStart(b.id)} aria-current={route.area === b.id ? 'page' : undefined}>
          <span class="led {leuchten[b.id].led}" aria-hidden="true"></span>{t(b.label)}
        </a>
      {/each}
    </div>
  {/if}

  <Vorgaenge open={offen === 'vorgaenge'} />
  <MeldungenAufklapper open={offen === 'meldungen'} />
  {#if HelpDrawer}<HelpDrawer bind:open={app.helpOpen} />{/if}
  {#if Palette}<Palette bind:open={app.paletteOpen} {commands} />{/if}
  <JobDialog />
  <ConfirmHost />
{/if}
{#if app.session?.scope?.acting}<TenantBanner top={desktopModus ? '46px' : 'var(--kopf-hoehe, 56px)'} />{/if}
<Toasts />

<style>
  .boot {
    min-height: 100dvh;
    background: var(--grund);
  }
  .nur-einrichtung {
    min-height: 100dvh;
    display: grid;
    justify-items: center;
    padding: var(--a-9) var(--a-4);
  }
  .nur-einrichtung .innen {
    width: 100%;
    max-width: 720px;
    display: grid;
    gap: var(--a-4);
    align-content: start;
  }
  .nur-einrichtung .frontblende {
    justify-self: start;
  }
  .nur-einrichtung .btn.ghost {
    justify-self: start;
  }
  .rahmen {
    /* pages query width via @container: the whole window, or the app window on the desktop */
    container-type: inline-size;
    display: grid;
    grid-template-columns: var(--leiste-breite) minmax(0, 1fr);
    min-height: 100dvh;
  }
  .haupt {
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .kopf {
    position: sticky;
    top: 0;
    z-index: 20;
    display: flex;
    align-items: center;
    gap: var(--a-2);
    height: var(--kopf-hoehe);
    padding: 0 var(--a-6) 0 var(--a-8);
    background: color-mix(in srgb, var(--grund) 94%, transparent);
    border-bottom: 1px solid var(--linie);
  }
  .kopf-mobil {
    display: none;
  }
  .suchfeld {
    display: flex;
    align-items: center;
    gap: 10px;
    flex: 1;
    max-width: 520px;
    height: 40px;
    padding: 0 8px 0 12px;
    border: 1px solid var(--linie);
    border-radius: var(--r-bedien);
    background: var(--flaeche);
    color: var(--text-3);
    cursor: text;
    text-align: left;
    font-size: 0.9375rem;
  }
  .suchfeld:hover {
    border-color: var(--linie-2);
  }
  .suchfeld .label {
    flex: 1;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .tasten {
    display: flex;
    gap: 3px;
  }
  .demo {
    margin-left: var(--a-2);
  }
  .kopf-knopf {
    position: relative;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 8px;
    height: 40px;
    min-width: 40px;
    padding: 0 12px;
    border: 1px solid transparent;
    border-radius: var(--r-bedien);
    background: none;
    color: var(--text-2);
    cursor: pointer;
    font-size: 0.875rem;
    font-weight: 520;
  }
  .kopf-knopf:hover {
    background: var(--flaeche-3);
    color: var(--text);
  }
  .kopf-knopf[aria-expanded='true'] {
    background: var(--flaeche);
    border-color: var(--linie);
    color: var(--text);
  }
  .blase {
    position: absolute;
    top: 5px;
    right: 5px;
    min-width: 16px;
    height: 16px;
    padding: 0 4px;
    border-radius: 8px;
    background: var(--leuchte-bernstein);
    color: #2a1a00;
    font: 700 10.5px/16px var(--schrift);
    text-align: center;
    box-shadow: 0 0 0 2px var(--grund);
  }
  .nur-mobil {
    display: none;
  }
  .ich-rahmen {
    position: relative;
  }
  .ich {
    width: 36px;
    height: 36px;
    margin-left: 4px;
    border: 0;
    border-radius: 50%;
    cursor: pointer;
    background: var(--gehaeuse-taste);
    color: #fff;
    font-weight: 620;
    font-stretch: var(--breit);
  }
  .ich-menue {
    position: absolute;
    right: 0;
    top: 46px;
    z-index: 45;
    width: 240px;
    padding: 6px;
    background: var(--flaeche);
    border: 1px solid var(--linie);
    border-radius: var(--r-gruppe);
    box-shadow: var(--tiefe-2);
  }
  .ich-menue .wer {
    display: grid;
    padding: 8px 10px 10px;
    margin: 0 0 4px;
    border-bottom: 1px solid var(--linie);
  }
  .ich-menue .wer span {
    font-size: var(--t-sm);
    color: var(--text-3);
  }
  .ich-menue a,
  .ich-menue button {
    display: flex;
    align-items: center;
    gap: 10px;
    width: 100%;
    min-height: 38px;
    padding: 0 10px;
    border: 0;
    border-radius: 8px;
    background: none;
    color: var(--text);
    text-align: left;
    cursor: pointer;
  }
  .ich-menue a {
    text-decoration: none;
  }
  .ich-menue a:hover,
  .ich-menue button:hover {
    background: var(--flaeche-3);
  }
  main {
    width: 100%;
    max-width: calc(var(--inhalt-max) + 2 * var(--a-8));
    padding: var(--a-7) var(--a-8) var(--a-10);
    outline: none;
  }
  main :global(h1:focus) {
    outline: none;
  }
  main :global(.page) {
    gap: var(--a-7);
  }
  .unterleiste,
  .blatt,
  .blatt-grund {
    display: none;
  }
  .netz-wartet {
    display: flex;
    align-items: center;
    gap: var(--a-3);
    padding: 10px var(--a-8);
    background: var(--warn-weich);
    border-bottom: 1px solid color-mix(in srgb, var(--warn-text) 25%, transparent);
    font-weight: 560;
    font-variant-numeric: tabular-nums;
  }
  .netz-wartet .btn {
    margin-left: auto;
  }

  @media (max-width: 1023px) {
    .rahmen {
      grid-template-columns: minmax(0, 1fr);
    }
    .rahmen :global(.leiste) {
      display: none;
    }
    .kopf {
      padding: 0 var(--a-2) 0 var(--a-4);
      gap: 2px;
    }
    .kopf-mobil {
      display: flex;
      align-items: center;
      gap: 10px;
      margin-right: auto;
      font-stretch: var(--breit);
      font-weight: 620;
      font-size: 1rem;
      color: var(--text);
      text-decoration: none;
      overflow: hidden;
      white-space: nowrap;
    }
    .suchfeld,
    .demo,
    .nur-desktop,
    .spacer,
    .kopf-knopf .lang {
      display: none;
    }
    .nur-mobil {
      display: inline-flex;
    }
    main {
      padding: var(--a-5) var(--a-4) calc(96px + env(safe-area-inset-bottom));
    }
    .unterleiste {
      position: fixed;
      left: 0;
      right: 0;
      bottom: 0;
      z-index: 30;
      display: grid;
      grid-template-columns: repeat(5, 1fr);
      padding: 6px 6px calc(6px + env(safe-area-inset-bottom));
      background: linear-gradient(180deg, var(--gehaeuse-1), var(--gehaeuse-2));
      box-shadow:
        0 -1px 0 var(--gehaeuse-linie),
        0 -10px 30px -12px rgba(0, 0, 0, 0.35);
    }
    .unterleiste a,
    .unterleiste button {
      display: grid;
      justify-items: center;
      align-content: center;
      gap: 5px;
      min-height: 58px;
      border: 0;
      border-radius: 12px;
      background: none;
      color: var(--gehaeuse-text-3);
      text-decoration: none;
      font: 560 11.5px/1.2 var(--schrift);
      cursor: pointer;
    }
    .unterleiste .led {
      width: 12px;
      height: 4px;
    }
    .unterleiste a[aria-current],
    .unterleiste button.aktiv {
      color: #fff;
      background: var(--gehaeuse-taste);
      box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.06);
    }
    .blatt-grund {
      display: block;
      position: fixed;
      inset: 0;
      z-index: 28;
      border: 0;
      background: var(--abdunkeln);
    }
    .blatt {
      position: fixed;
      left: 8px;
      right: 8px;
      bottom: calc(80px + env(safe-area-inset-bottom));
      z-index: 29;
      display: grid;
      grid-template-columns: 1fr 1fr;
      gap: 4px;
      padding: 8px;
      border-radius: var(--r-ebene);
      background: linear-gradient(180deg, var(--gehaeuse-1), var(--gehaeuse-2));
      box-shadow: var(--tiefe-3);
    }
    .blatt a {
      display: flex;
      align-items: center;
      gap: 12px;
      min-height: 48px;
      padding: 0 14px;
      border-radius: 10px;
      color: var(--gehaeuse-text-2);
      text-decoration: none;
      font-weight: 520;
    }
    .blatt a[aria-current] {
      color: #fff;
      background: var(--gehaeuse-taste);
    }
  }
</style>
