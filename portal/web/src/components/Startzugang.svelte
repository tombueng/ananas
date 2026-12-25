<script>
  // Start passwords of a freshly installed catalogue app. The server hands
  // them out exactly once (not in the job log, not in the audit log), so the
  // dialog only closes after the user confirms that they have kept them.
  import Dialog from './Dialog.svelte';
  import Icon from './Icon.svelte';
  import { toast } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';

  // zugang: {app, credentials: [{name, value, description}]} or null
  let { zugang = $bindable(null), onfertig = () => {} } = $props();

  let offen = $state(false);
  let notiert = $state(false);
  let sichtbar = $state(true);

  $effect(() => {
    if (zugang?.credentials?.length) {
      offen = true;
      notiert = false;
      sichtbar = true;
    }
  });

  const liste = $derived(zugang?.credentials || []);
  const alles = $derived(liste.map((c) => `${c.name}: ${c.value}`).join('\n'));

  async function kopieren(text) {
    try {
      await navigator.clipboard.writeText(text);
    } catch {
      // without a secure context there is no clipboard API
      const feld = Object.assign(document.createElement('textarea'), { value: text });
      feld.style.position = 'fixed';
      feld.style.opacity = '0';
      document.querySelector('dialog[open]')?.append(feld) ?? document.body.append(feld);
      feld.select();
      const ok = document.execCommand('copy');
      feld.remove();
      if (!ok) return toast(t('kat.zugang.nichtkopiert'), 'error', 8000);
    }
    toast(t('common.copied'));
  }

  function speichern() {
    const kopf = t('kat.zugang.datei', { a: zugang?.app || '', h: location.hostname });
    const url = URL.createObjectURL(new Blob([kopf + '\n\n' + alles + '\n'], { type: 'text/plain' }));
    const name = `startpasswort-${(zugang?.app || 'app').toLowerCase().replace(/[^a-z0-9]+/g, '-')}.txt`;
    Object.assign(document.createElement('a'), { href: url, download: name }).click();
    URL.revokeObjectURL(url);
  }

  function fertig() {
    offen = false;
    zugang = null;
    onfertig();
  }
</script>

<Dialog bind:open={offen} fest title={t('kat.zugang.titel', { a: zugang?.app || '' })}>
  <div class="inhalt">
    <div class="hinweis warn">
      <span class="led warn" aria-hidden="true"></span>
      <div>
        <div class="titel">{t('kat.zugang.einmal')}</div>
        <div class="text">{t('kat.zugang.text')}</div>
      </div>
      <span></span>
    </div>

    <ul class="zugaenge">
      {#each liste as c (c.name)}
        <li>
          <div class="was">
            <span class="name">{c.description || c.name}</span>
            {#if c.description}<code class="schluessel">{c.name}</code>{/if}
          </div>
          <div class="wert">
            <code class="passwort" class:verdeckt={!sichtbar} aria-label={sichtbar ? undefined : t('kat.zugang.verdeckt')}>{sichtbar ? c.value : '•'.repeat(Math.min(c.value.length, 20))}</code>
            <button class="btn small" type="button" onclick={() => kopieren(c.value)}><Icon name="copy" size={15} />{t('tfa.codes.kopieren')}</button>
          </div>
        </li>
      {/each}
    </ul>

    <div class="knoepfe">
      <button class="btn ghost small" type="button" onclick={() => (sichtbar = !sichtbar)}>
        <Icon name={sichtbar ? 'eyeOff' : 'eye'} size={15} />{sichtbar ? t('kat.zugang.verbergen') : t('kat.zugang.zeigen')}
      </button>
      {#if liste.length > 1}
        <button class="btn ghost small" type="button" onclick={() => kopieren(alles)}><Icon name="copy" size={15} />{t('kat.zugang.allekopieren')}</button>
      {/if}
      <button class="btn ghost small" type="button" onclick={speichern}><Icon name="archive" size={15} />{t('tfa.codes.laden')}</button>
    </div>

    <label class="haken"><input type="checkbox" bind:checked={notiert} />{t('kat.zugang.ok')}</label>
  </div>

  {#snippet footer()}
    <button class="btn primary" type="button" disabled={!notiert} onclick={fertig}>{t('kat.zugang.weiter')}</button>
  {/snippet}
</Dialog>

<style>
  .inhalt {
    display: grid;
    gap: var(--a-4);
  }
  .zugaenge {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--a-3);
  }
  .zugaenge li {
    display: grid;
    gap: var(--a-2);
    padding: var(--a-4);
    border-radius: var(--r-gruppe);
    background: var(--flaeche-2);
    border: 1px solid var(--linie);
  }
  .was {
    display: flex;
    flex-wrap: wrap;
    gap: 4px var(--a-3);
    align-items: baseline;
  }
  .name {
    font-weight: 600;
  }
  .schluessel {
    font-size: 0.8125rem;
    color: var(--text-2);
  }
  .wert {
    display: flex;
    gap: var(--a-3);
    align-items: center;
    flex-wrap: wrap;
  }
  .passwort {
    flex: 1;
    min-width: 0;
    font-size: 1.125rem;
    letter-spacing: 0.04em;
    overflow-wrap: anywhere;
    user-select: all;
  }
  .passwort.verdeckt {
    user-select: none;
    letter-spacing: 0.12em;
  }
  .knoepfe {
    display: flex;
    gap: var(--a-2);
    flex-wrap: wrap;
  }
  .haken {
    display: flex;
    gap: 10px;
    align-items: center;
    font-weight: 560;
  }
</style>
