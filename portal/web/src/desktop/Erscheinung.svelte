<script>
  // Appearance: 20 themes (each a small desktop in its colours), follow the
  // system, wallpaper pattern, desktop or classic layout.
  import Icon from '../components/Icon.svelte';
  import { THEMES, tokens, STANDARD } from '../lib/themes.js';
  import { theme, setTheme } from '../lib/theme.svelte.js';
  import { desk, ansicht, setAnsicht, speichern } from './desktop.svelte.js';
  import { td } from './texte.js';

  const hell = THEMES.filter((x) => x.base === 'light');
  const dunkel = THEMES.filter((x) => x.base === 'dark');
  const vorschau = (th) => {
    const v = tokens(th);
    return `--v-grund:${v.grund};--v-flaeche:${v.flaeche};--v-linie:${v['linie-2']};--v-text:${v.text};--v-text2:${v['text-2']};--v-taste:${v.taste};--v-leiste:${v['gehaeuse-2']};--v-t1:${v['tapete-1']};--v-t2:${v['tapete-2']};--v-muster:${v['tapete-muster']}`;
  };
</script>

<div class="page erscheinung">
  <header class="kopf">
    <h1 tabindex="-1">{td('ersch.titel')}</h1>
    <p class="muted">{td('ersch.text')}</p>
  </header>

  <button class="auto" class:gewaehlt={theme.mode === 'auto'} type="button" aria-pressed={theme.mode === 'auto'} onclick={() => (setTheme('auto'), speichern())}>
    <span class="paar" aria-hidden="true">
      <span class="mini" style={vorschau(THEMES.find((x) => x.id === STANDARD.light))}><span class="leiste"></span><span class="fen"></span></span>
      <span class="mini" style={vorschau(THEMES.find((x) => x.id === STANDARD.dark))}><span class="leiste"></span><span class="fen"></span></span>
    </span>
    <span><b>{td('ersch.auto')}</b><span class="muted">{td('ersch.auto.text')}</span></span>
    {#if theme.mode === 'auto'}<span class="etikett ok">{td('ersch.aktiv')}</span>{/if}
  </button>

  {#each [[td('ersch.dunkel'), dunkel], [td('ersch.hell'), hell]] as [titel, liste] (titel)}
    <section>
      <h2>{titel}</h2>
      <div class="raster">
        {#each liste as th (th.id)}
          {@const an = theme.mode === th.id || (theme.mode !== 'auto' && theme.id === th.id)}
          <button class="karte" class:gewaehlt={an} type="button" aria-pressed={an} onclick={() => (setTheme(th.id), speichern())}>
            <span class="mini" style={vorschau(th)} aria-hidden="true">
              <span class="leiste"></span>
              <span class="fen"><span class="z1"></span><span class="z2"></span><span class="knopf"></span></span>
            </span>
            <span class="name">{th.name}{#if an}<Icon name="ok" size={15} />{/if}</span>
          </button>
        {/each}
      </div>
    </section>
  {/each}

  <section class="optionen">
    <label class="schalter">
      <input type="checkbox" bind:checked={desk.muster} onchange={speichern} />
      <span>{td('ersch.muster')}</span>
    </label>
    <fieldset>
      <legend>{td('ersch.ansicht')}</legend>
      <label><input type="radio" name="ansicht" checked={ansicht.modus === 'desktop'} onchange={() => setAnsicht('desktop')} />{td('ersch.desktop')}</label>
      <label><input type="radio" name="ansicht" checked={ansicht.modus === 'klassisch'} onchange={() => setAnsicht('klassisch')} />{td('ersch.klassisch')}</label>
    </fieldset>
  </section>
</div>

<style>
  .erscheinung {
    display: grid;
    gap: var(--a-6);
  }
  .kopf h1 {
    margin: 0 0 4px;
  }
  h2 {
    margin: 0 0 10px;
    font-size: var(--t-md);
  }
  .raster {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(168px, 1fr));
    gap: 12px;
  }
  .karte,
  .auto {
    display: grid;
    gap: 8px;
    padding: 8px;
    border: 1px solid var(--linie);
    border-radius: 14px;
    background: var(--flaeche);
    color: var(--text);
    font: inherit;
    text-align: left;
    cursor: pointer;
  }
  .karte:hover,
  .auto:hover {
    border-color: var(--linie-feld);
  }
  .gewaehlt {
    border-color: var(--taste);
    box-shadow: 0 0 0 1px var(--taste);
  }
  .auto {
    grid-template-columns: auto 1fr auto;
    align-items: center;
    gap: 16px;
    padding: 12px 16px;
  }
  .auto > span:nth-child(2) {
    display: grid;
    gap: 2px;
  }
  .paar {
    display: flex;
    gap: 6px;
  }
  .paar .mini {
    width: 84px;
    height: 54px;
  }
  .name {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 0 4px 2px;
    font-weight: 560;
    font-size: var(--t-sm);
  }
  .mini {
    position: relative;
    display: block;
    height: 96px;
    border-radius: 9px;
    overflow: hidden;
    background:
      repeating-linear-gradient(45deg, transparent 0 9px, color-mix(in srgb, var(--v-muster) 18%, transparent) 9px 10px),
      repeating-linear-gradient(-45deg, transparent 0 9px, color-mix(in srgb, var(--v-muster) 18%, transparent) 9px 10px),
      linear-gradient(180deg, var(--v-t1), var(--v-t2));
  }
  .mini .leiste {
    position: absolute;
    inset: 0 0 auto 0;
    height: 12%;
    background: var(--v-leiste);
  }
  .mini .fen {
    position: absolute;
    left: 14%;
    top: 24%;
    width: 64%;
    height: 62%;
    border-radius: 5px;
    background: var(--v-flaeche);
    border: 1px solid var(--v-linie);
    box-shadow: 0 6px 14px rgba(0, 0, 0, 0.25);
  }
  .fen .z1,
  .fen .z2,
  .fen .knopf {
    position: absolute;
    left: 10%;
    height: 7%;
    border-radius: 2px;
  }
  .fen .z1 {
    top: 18%;
    width: 60%;
    background: var(--v-text);
  }
  .fen .z2 {
    top: 36%;
    width: 44%;
    background: var(--v-text2);
  }
  .fen .knopf {
    top: 64%;
    width: 30%;
    height: 16%;
    border-radius: 3px;
    background: var(--v-taste);
  }
  .optionen {
    display: grid;
    gap: var(--a-4);
  }
  .schalter,
  fieldset label {
    display: flex;
    align-items: center;
    gap: 10px;
    min-height: 32px;
  }
  fieldset {
    border: 1px solid var(--linie);
    border-radius: 12px;
    padding: 10px 14px 12px;
    margin: 0;
  }
  legend {
    padding: 0 6px;
    font-weight: 600;
  }
</style>
