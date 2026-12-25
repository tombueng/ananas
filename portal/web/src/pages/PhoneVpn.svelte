<script>
  // Phone VPN: step-by-step guide for WireGuard in the FRITZ!Box (QR code
  // for the phone). Nothing is changed on the router; the ticks are kept in
  // this browser.
  import { getMigrated } from '../lib/storage.js';
  import PageHeader from '../components/PageHeader.svelte';
  import Icon from '../components/Icon.svelte';
  import { api } from '../lib/api.js';
  import { ta } from '../lib/texte-assistenten.js';

  const KEY = 'ananas.phonevpn.v1';
  const SCHRITTE = ['s1', 's2', 's3', 's4', 's5', 's6'];
  let erledigt = $state(laden());
  function laden() {
    try {
      return JSON.parse(getMigrated(localStorage, KEY, 'ananas.handyvpn.v1') || '{}') || {};
    } catch {
      return {};
    }
  }
  $effect(() => {
    try {
      localStorage.setItem(KEY, JSON.stringify(erledigt));
    } catch {}
  });

  // gateway and public address for the links (read only, cached on the server)
  let netz = $state(null);
  api('/api/assistants/port-forwards')
    .then((d) => (netz = d))
    .catch(() => {});
  const fritz = $derived(netz?.gateway ? `http://${netz.gateway}` : 'http://fritz.box');
  // seen from the phone: the LAN address instead of localhost
  const portal = $derived(
    /^(localhost|127\.|\[?::1)/.test(location.hostname) && netz?.own_ips?.length ? `${location.protocol}//${netz.own_ips[0]}${location.port ? ':' + location.port : ''}` : location.origin,
  );
  const aktuell = $derived(SCHRITTE.find((s) => !erledigt[s]) || '');
</script>

<div class="page handyvpn">
  <PageHeader title={ta('hv.titel')} intro={ta('hv.intro')}>
    <button class="btn small ghost" type="button" onclick={() => (erledigt = {})}><Icon name="undo" size={15} />{ta('hv.zuruecksetzen')}</button>
  </PageHeader>

  <ol class="schritte">
    {#each SCHRITTE as s, i (s)}
      <li class="panel schritt" class:fertig={erledigt[s]} class:aktuell={aktuell === s} aria-current={aktuell === s ? 'step' : undefined}>
        <span class="nr num" aria-hidden="true">{#if erledigt[s]}<Icon name="ok" size={18} />{:else}{i + 1}{/if}</span>
        <div class="inhalt">
          <h2>{ta(`hv.${s}.t`)}</h2>
          <p>{ta(`hv.${s}.d`)}</p>
          {#if s === 's1'}
            <a class="btn small" href={fritz} target="_blank" rel="noopener noreferrer"><Icon name="router" size={15} />{ta('hv.s1.k', { u: fritz.replace('http://', '') })}<Icon name="external" size={13} /></a>
          {:else if s === 's4'}
            <a class="btn small" href="https://www.wireguard.com/install/" target="_blank" rel="noopener noreferrer"><Icon name="package" size={15} />{ta('hv.s4.k')}<Icon name="external" size={13} /></a>
          {:else if s === 's6'}
            <p class="kennung portal">{portal}</p>
            <p class="leise small">{ta('hv.s6.h')}</p>
          {/if}
        </div>
        <label class="haken"><input type="checkbox" bind:checked={erledigt[s]} />{ta('hv.erledigt')}</label>
      </li>
    {/each}
  </ol>

  {#if netz?.external_ip}<p class="leise small">{ta('hv.extern', { ip: netz.external_ip })}</p>{/if}
  <div class="hinweis blau"><span class="led blau" aria-hidden="true"></span><div class="text">{ta('hv.sicher')}</div><span></span></div>
</div>

<style>
  .handyvpn {
    container-type: inline-size;
  }
  .schritte {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--a-3);
    max-width: 860px;
  }
  .schritt {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto;
    gap: var(--a-4);
    align-items: start;
  }
  .schritt.aktuell {
    border-color: var(--taste);
    box-shadow: 0 0 0 1px var(--taste);
  }
  .schritt.fertig .inhalt {
    color: var(--text-2);
  }
  .nr {
    display: grid;
    place-items: center;
    width: 32px;
    height: 32px;
    border-radius: 50%;
    background: var(--flaeche-3);
    font-weight: 650;
  }
  .fertig .nr {
    background: var(--ok-weich);
    color: var(--ok-text);
  }
  .aktuell .nr {
    background: var(--taste);
    color: var(--taste-text);
  }
  .inhalt {
    display: grid;
    gap: var(--a-2);
    justify-items: start;
  }
  .inhalt h2 {
    margin: 0;
    font-size: 1.0625rem;
  }
  .inhalt p {
    margin: 0;
  }
  .portal {
    font-size: var(--t-md);
    font-weight: 600;
  }
  .haken {
    display: inline-flex;
    align-items: center;
    gap: var(--a-2);
    font-size: var(--t-sm);
    white-space: nowrap;
    cursor: pointer;
  }
  @container (max-width: 560px) {
    .schritt {
      grid-template-columns: auto minmax(0, 1fr);
    }
    .haken {
      grid-column: 2;
    }
  }
</style>
