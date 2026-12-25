<script>
  // Screen of a VM with noVNC over /api/vms/{name}/vnc. noVNC (MPL-2.0) is a
  // separate chunk that the browser loads only when the screen is opened.
  import Icon from './Icon.svelte';
  import { t } from '../lib/i18n.svelte.js';

  let { name, onclose = () => {} } = $props();
  let flaeche = $state();
  let rahmen = $state();
  let zustand = $state('laedt'); // laedt, verbinde, offen, zu, fehler
  let grund = $state('');
  let passwort = $state('');
  let braucht = $state(false);
  let rfb = null;

  $effect(() => {
    let weg = false;
    (async () => {
      try {
        const { default: RFB } = await import('../vendor/novnc/core/rfb.js');
        if (weg) return;
        zustand = 'verbinde';
        const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
        rfb = new RFB(flaeche, `${proto}//${location.host}/api/vms/${encodeURIComponent(name)}/vnc`, { wsProtocols: ['binary'] });
        rfb.scaleViewport = true;
        rfb.background = '#0f1113';
        rfb.addEventListener('connect', () => (zustand = 'offen'));
        rfb.addEventListener('disconnect', (e) => {
          zustand = e.detail?.clean ? 'zu' : 'fehler';
          grund = e.detail?.clean ? '' : t('vnc.abbruch');
        });
        rfb.addEventListener('credentialsrequired', () => (braucht = true));
        rfb.addEventListener('securityfailure', (e) => {
          zustand = 'fehler';
          grund = e.detail?.reason || t('vnc.sicherheit');
        });
      } catch (e) {
        zustand = 'fehler';
        grund = e.message;
      }
    })();
    return () => {
      weg = true;
      try {
        rfb?.disconnect();
      } catch {}
      rfb = null;
    };
  });

  function anmelden(e) {
    e.preventDefault();
    rfb?.sendCredentials({ password: passwort });
    passwort = '';
    braucht = false;
  }
  function vollbild() {
    rahmen?.requestFullscreen?.();
  }
</script>

<div class="vnc gehaeuse" bind:this={rahmen}>
  <div class="leiste-v">
    <span class="led {zustand === 'offen' ? 'ok' : zustand === 'fehler' ? 'fehler' : zustand === 'zu' ? 'aus' : 'blau pulsieren'}" aria-hidden="true"></span>
    <span>{t('vnc.titel', { v: name })}</span>
    <span class="zustand">{grund || t('vnc.z.' + zustand)}</span>
    <button class="btn small ghost" type="button" disabled={zustand !== 'offen'} onclick={() => rfb?.sendCtrlAltDel()}>Strg Alt Entf</button>
    <button class="btn small ghost" type="button" onclick={vollbild} aria-label={t('vnc.vollbild')}><Icon name="monitor" size={15} /></button>
    <button class="btn small ghost" type="button" onclick={onclose}>{t('common.close')}</button>
  </div>
  <div class="bild" bind:this={flaeche} aria-label={t('vnc.bild', { v: name })}></div>
  {#if braucht}
    <form class="passwort" onsubmit={anmelden}>
      <label for="vnc-pw">{t('vnc.passwort')}</label>
      <input id="vnc-pw" class="input" type="password" bind:value={passwort} autocomplete="off" />
      <button class="btn primary small" type="submit">{t('vnc.verbinden')}</button>
    </form>
  {/if}
</div>

<style>
  .vnc {
    position: relative;
    display: grid;
    grid-template-rows: auto minmax(0, 1fr);
    border-radius: var(--r-gruppe);
    overflow: hidden;
    color: var(--gehaeuse-text);
    background: var(--gehaeuse-3);
    box-shadow: inset 0 0 0 1px var(--gehaeuse-linie);
  }
  .vnc:fullscreen {
    border-radius: 0;
  }
  .leiste-v {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 6px 8px 6px 14px;
    border-bottom: 1px solid var(--gehaeuse-linie);
    font-size: 0.875rem;
  }
  .zustand {
    margin-right: auto;
    color: var(--gehaeuse-text-3);
    font-size: var(--t-sm);
  }
  .leiste-v .btn {
    color: var(--gehaeuse-text-2);
  }
  .leiste-v .btn:hover {
    background: rgba(255, 255, 255, 0.08);
    color: #fff;
  }
  .bild {
    min-height: 420px;
    aspect-ratio: 16 / 10;
    width: 100%;
  }
  .vnc:fullscreen .bild {
    aspect-ratio: auto;
    height: 100%;
  }
  .passwort {
    position: absolute;
    left: 50%;
    top: 50%;
    transform: translate(-50%, -50%);
    display: grid;
    gap: 8px;
    padding: var(--a-5);
    border-radius: var(--r-gruppe);
    background: var(--gehaeuse-2);
    box-shadow: var(--tiefe-3);
  }
</style>
