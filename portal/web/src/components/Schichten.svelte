<script>
  // How the data is stored, from the bottom up: drive, encryption, file
  // system, shares. One stack per large file system.
  import Icon from './Icon.svelte';
  import { t } from '../lib/i18n.svelte.js';
  import { bytes } from '../lib/format.js';

  let { storage, shares = [] } = $props();

  const stapel = $derived(
    (storage?.filesystems || [])
      .filter((f) => f.size > 5e10 && !f.mount.startsWith('/boot'))
      .sort((a, b) => b.size - a.size)
      .map((f) => ({
        fs: f,
        verschluesselt: /^\/dev\/mapper\//.test(f.device || ''),
        freigaben: shares.filter((s) => (s.fs?.device === f.device || s.fs?.mount === f.mount) && !s.per_user).map((s) => s.name),
      })),
  );
  const disk = $derived((storage?.disks || [])[0]);
</script>

{#each stapel.slice(0, 1) as s (s.fs.mount)}
  {@const p = Math.round((100 * s.fs.used) / s.fs.size)}
  <div class="schichten" role="img" aria-label={t('sch.label', { m: s.fs.mount })}>
    <div class="name">{t('sch.freigaben')}</div>
    <div class="schicht freigaben">
      {#each s.freigaben.slice(0, 9) as n (n)}<span class="chip">{n}</span>{/each}
      {#if s.freigaben.length > 9}<span class="chip mehr">+{s.freigaben.length - 9}</span>{/if}
      {#if !s.freigaben.length}<span class="leise">{t('sch.keine')}</span>{/if}
    </div>
    <div class="name">{t('sch.dateisystem')}</div>
    <div class="schicht dateisystem" style:--belegt={p + '%'}>
      <b>{s.fs.fstype === 'btrfs' ? 'Btrfs' : s.fs.fstype}</b>
      <span class="klein num">{t('sch.belegt', { u: bytes(s.fs.used), s: bytes(s.fs.size), p })}</span>
      <span class="rechts klein kennung">{s.fs.mount}</span>
    </div>
    <div class="name">{t('sch.verschluesselung')}</div>
    {#if s.verschluesselt}
      <div class="schicht schloss gehaeuse">
        <Icon name="lock" size={16} /><b>LUKS2</b><span class="klein kennung">{s.fs.device}</span>
        <span class="rechts"><span class="led ok" aria-hidden="true"></span>{t('sch.entsperrt')}</span>
      </div>
    {:else}
      <div class="schicht offen"><span class="led aus" aria-hidden="true"></span><b>{t('sch.unverschluesselt')}</b></div>
    {/if}
    <div class="name">{t('sch.laufwerk')}</div>
    <div class="schicht laufwerk gehaeuse">
      <span class="led {disk?.smart?.passed === false ? 'fehler' : 'ok'}" aria-hidden="true"></span>
      <b>{disk?.model || '–'}</b>
      {#if disk?.bay}<span class="klein">{t('bay.label', { n: disk.bay })}</span>{/if}
      <span class="rechts klein kennung">{disk?.serial || ''}</span>
    </div>
  </div>
{/each}

<style>
  .schichten {
    display: grid;
    grid-template-columns: 120px minmax(0, 1fr);
    gap: 6px var(--a-4);
    align-items: center;
  }
  .name {
    font-size: var(--t-sm);
    color: var(--text-3);
  }
  .schicht {
    display: flex;
    align-items: center;
    gap: 10px;
    min-height: 48px;
    padding: 8px 14px;
    border-radius: 9px;
    font-size: 0.875rem;
    min-width: 0;
    overflow: hidden;
  }
  .schicht b {
    font-weight: 620;
    white-space: nowrap;
  }
  .klein {
    color: var(--text-2);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .rechts {
    margin-left: auto;
    display: flex;
    align-items: center;
    gap: 8px;
    white-space: nowrap;
  }
  .freigaben {
    flex-wrap: wrap;
    gap: 6px;
    background: var(--flaeche-2);
    border: 1px solid var(--linie);
  }
  .chip {
    padding: 3px 9px;
    border-radius: 6px;
    background: color-mix(in srgb, var(--text-2) 14%, var(--flaeche));
    font-size: 12.5px;
    font-weight: 560;
  }
  .chip.mehr {
    color: var(--text-3);
  }
  .dateisystem {
    border: 1px solid var(--linie);
    background: linear-gradient(90deg, color-mix(in srgb, var(--text-2) 22%, var(--flaeche)) var(--belegt), var(--flaeche) var(--belegt));
  }
  .schloss {
    background: repeating-linear-gradient(135deg, #2a2e34 0 8px, #24282d 8px 16px);
    color: #e9ebee;
  }
  .schloss .klein {
    color: #b9c0c8;
  }
  .offen {
    border: 1px dashed var(--linie-2);
    color: var(--text-2);
  }
  .laufwerk {
    background: linear-gradient(180deg, #2a2e34, #17191c);
    color: var(--gehaeuse-text);
  }
  .laufwerk .klein {
    color: var(--gehaeuse-text-2);
  }
  @container (max-width: 700px) {
    .schichten {
      grid-template-columns: minmax(0, 1fr);
    }
    .name {
      margin-top: 6px;
    }
    .rechts {
      display: none;
    }
  }
</style>
