<script>
  // Viewer of the file explorer: pictures, video, audio, PDF and text (first MiB, never interpreted).
  // What a browser cannot show falls back to download / new tab.
  import Dialog from '../Dialog.svelte';
  import { tx } from '../../lib/texte-explorer.js';
  import { dateiUrl, herunterladen } from '../../lib/explorer.svelte.js';
  import { bytes } from '../../lib/format.js';
  import { sym } from './symbole.js';

  let { open = $bindable(false), freigabe, liste = [], index = $bindable(0) } = $props();

  const z = $derived(liste[index] || null);
  const name = $derived(z?.e?.name || '');
  const url = $derived(z ? dateiUrl(freigabe, z.pfad, '1') : '');

  let voll = $state(false); // picture at actual size (scrollable)
  let zustand = $state('laedt'); // laedt | ok | fehler
  let text = $state('');
  let textInfo = $state('');

  // new file: reset
  $effect(() => {
    z; // dependency
    voll = false;
    zustand = 'laedt';
    text = '';
    textInfo = '';
  });

  // text: load the first MiB
  $effect(() => {
    if (!open || !z || z.a !== 'text') return;
    const ac = new AbortController();
    const mein = z;
    fetch(dateiUrl(freigabe, mein.pfad, 'text'), { signal: ac.signal, credentials: 'same-origin' })
      .then(async (r) => {
        if (!r.ok) throw new Error(String(r.status));
        const roh = await r.text();
        if (roh.includes('\u0000')) {
          textInfo = tx('ex.vs.binaer');
          text = '';
        } else {
          text = roh;
          const g = mein.e.groesse || 0;
          textInfo = g > 1 << 20 ? tx('ex.vs.gekuerzt', { g: bytes(1 << 20), t: bytes(g) }) : '';
        }
        zustand = 'ok';
      })
      .catch((e) => {
        if (e.name !== 'AbortError') zustand = 'fehler';
      });
    return () => ac.abort();
  });

  // the next picture is fetched while this one is looked at
  $effect(() => {
    if (!open) return;
    const n = liste[index + 1];
    if (n && n.a === 'bild' && (n.e.groesse || 0) < 12 << 20) new Image().src = dateiUrl(freigabe, n.pfad, '1');
  });

  const hatVor = $derived(index > 0);
  const hatNach = $derived(index < liste.length - 1);
  const vor = () => hatVor && (index -= 1);
  const nach = () => hatNach && (index += 1);

  function taste(e) {
    if (!open || e.ctrlKey || e.metaKey || e.altKey) return;
    if (e.target instanceof HTMLInputElement || e.target instanceof HTMLTextAreaElement) return;
    if (e.key === 'ArrowLeft') (e.preventDefault(), vor());
    else if (e.key === 'ArrowRight') (e.preventDefault(), nach());
    else if (e.key === 'Home') (e.preventDefault(), (index = 0));
    else if (e.key === 'End') (e.preventDefault(), (index = Math.max(0, liste.length - 1)));
    else if ((e.key === ' ' || e.key === 'f') && z?.a === 'bild') (e.preventDefault(), (voll = !voll));
  }

  // swipe on touch screens
  let startX = 0;
  let startY = 0;
  function beruehrt(e) {
    startX = e.clientX;
    startY = e.clientY;
  }
  function losgelassen(e) {
    if (voll || e.pointerType === 'mouse') return;
    const dx = e.clientX - startX;
    const dy = e.clientY - startY;
    if (Math.abs(dx) > 60 && Math.abs(dx) > 2 * Math.abs(dy)) (dx < 0 ? nach : vor)();
  }
</script>

<svelte:window onkeydown={taste} />

<Dialog bind:open title={name} wide>
  {#snippet headerExtra()}
    <span class="zaehler num" aria-live="polite">{index + 1} / {liste.length}</span>
    <button class="btn ghost icon small" type="button" onclick={vor} disabled={!hatVor} title={tx('ex.vs.vorige')} aria-label={tx('ex.vs.vorige')}><sym.links size={16} /></button>
    <button class="btn ghost icon small" type="button" onclick={nach} disabled={!hatNach} title={tx('ex.vs.naechste')} aria-label={tx('ex.vs.naechste')}><sym.rechts size={16} /></button>
    {#if z}
      <button class="btn ghost icon small" type="button" onclick={() => herunterladen(dateiUrl(freigabe, z.pfad))} title={tx('ex.herunterladen')} aria-label={tx('ex.herunterladen')}><sym.herunterladen size={16} /></button>
      <a class="btn ghost icon small" href={url} target="_blank" rel="noopener" title={tx('ex.vs.neuerTab')} aria-label={tx('ex.vs.neuerTab')}><sym.extern size={16} /></a>
    {/if}
  {/snippet}

  {#if z}
    <div class="buehne" role="presentation" onpointerdown={beruehrt} onpointerup={losgelassen}>
      {#if zustand === 'fehler'}
        <div class="meldung">
          <sym.bild size={40} strokeWidth={1.4} />
          <p>{tx('ex.vs.fehler')}</p>
          <p class="leise">{tx('ex.vs.keine')}</p>
          <div class="knoepfe">
            <button class="btn" type="button" onclick={() => herunterladen(dateiUrl(freigabe, z.pfad))}><sym.herunterladen size={15} />{tx('ex.herunterladen')}</button>
          </div>
        </div>
      {:else if z.a === 'bild'}
        {#key z.pfad}
          <div class="bild" class:voll>
            <button type="button" class="zoom" class:voll onclick={() => (voll = !voll)} aria-label={voll ? tx('ex.vs.einpassen') : tx('ex.vs.originalgroesse')}>
              <img src={url} alt={name} class:voll decoding="async" onload={() => (zustand = 'ok')} onerror={() => (zustand = 'fehler')} />
            </button>
          </div>
        {/key}
        {#if zustand === 'laedt'}<p class="laden leise">{tx('ex.vs.laden')}</p>{/if}
      {:else if z.a === 'video'}
        {#key z.pfad}<!-- svelte-ignore a11y_media_has_caption --><video src={url} controls preload="metadata" onerror={() => (zustand = 'fehler')} onloadedmetadata={() => (zustand = 'ok')}></video>{/key}
      {:else if z.a === 'audio'}
        {#key z.pfad}
          <div class="audio">
            <sym.audio size={56} strokeWidth={1.3} />
            <audio src={url} controls preload="metadata" onerror={() => (zustand = 'fehler')}></audio>
          </div>
        {/key}
      {:else if z.a === 'pdf'}
        {#key z.pfad}<iframe src={url} title={name} class="pdf"></iframe>{/key}
      {:else if z.a === 'text'}
        {#if zustand === 'laedt'}
          <p class="laden leise">{tx('ex.vs.laden')}</p>
        {:else}
          {#if textInfo}<p class="info leise">{textInfo}</p>{/if}
          <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
          {#if text}<pre class="text" tabindex="0">{text}</pre>{/if}
        {/if}
      {:else}
        <div class="meldung"><sym.datei size={40} strokeWidth={1.4} /><p>{tx('ex.vs.keine')}</p></div>
      {/if}
    </div>
  {/if}

  {#snippet footer()}
    <span class="leise fuss">{#if z}{bytes(z.e.groesse || 0)} · {z.pfad}{/if}</span>
  {/snippet}
</Dialog>

<style>
  .zaehler {
    margin-left: auto;
    font-size: var(--t-sm);
    color: var(--text-2);
    white-space: nowrap;
  }
  .buehne {
    position: relative;
    display: grid;
    place-items: center;
    min-height: min(60vh, 520px);
    max-height: 72vh;
    overflow: auto;
    background: var(--flaeche-3);
    border-radius: 8px;
    touch-action: pan-y;
  }
  .bild {
    display: grid;
    place-items: center;
    width: 100%;
    height: 100%;
  }
  .bild.voll {
    place-items: start;
    min-width: max-content;
  }
  .zoom {
    all: unset;
    display: block;
    cursor: zoom-in;
  }
  .zoom:focus-visible {
    outline: 2px solid var(--fokus-ring, currentColor);
    outline-offset: 2px;
  }
  .zoom.voll {
    cursor: zoom-out;
  }
  img {
    max-width: 100%;
    max-height: 70vh;
    object-fit: contain;
    display: block;
  }
  img.voll {
    max-width: none;
    max-height: none;
  }
  video {
    max-width: 100%;
    max-height: 70vh;
    background: #000;
  }
  .audio {
    display: grid;
    gap: var(--a-4);
    place-items: center;
    padding: var(--a-6);
    color: var(--text-2);
  }
  .pdf {
    width: 100%;
    height: 70vh;
    border: 0;
    background: #fff;
  }
  .text {
    margin: 0;
    padding: var(--a-4);
    width: 100%;
    box-sizing: border-box;
    align-self: start;
    font-family: var(--schrift-code);
    font-size: 13px;
    line-height: 1.5;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .info {
    align-self: start;
    margin: var(--a-3) var(--a-4) 0;
    font-size: var(--t-sm);
  }
  .meldung {
    display: grid;
    gap: var(--a-3);
    place-items: center;
    text-align: center;
    padding: var(--a-6);
    color: var(--text-2);
  }
  .meldung p {
    margin: 0;
  }
  .knoepfe {
    display: flex;
    gap: var(--a-3);
  }
  .laden {
    position: absolute;
    inset: auto 0 12px 0;
    text-align: center;
    margin: 0;
  }
  .fuss {
    font-size: var(--t-sm);
    overflow-wrap: anywhere;
  }
</style>
