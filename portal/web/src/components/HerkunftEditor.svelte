<script>
  // "Sign in allowed from": which networks (home network, tunnel, internet)
  // and which fixed addresses a user may sign in from. Warns before the
  // user takes away the network he is using himself; the server refuses it
  // as well (and keeps the home network for at least one administrator).
  import Icon from './Icon.svelte';
  import { tz, KLASSEN } from '../lib/texte-zugang.js';

  // regel: {allowed: [], exceptions: []} or null (no rule yet = everywhere)
  // jetzt: {klasse, adresse} of the own session; ich: this is the own account
  let { regel = null, benutzer = '', ich = false, jetzt = null, busy = false, onsave, vorgabe = false } = $props();

  const alle = $derived(regel == null);
  let allowed = $state({ lan: true, tunnel: true, internet: true });
  let text = $state('');
  let vorher = '';

  // reload the form when another user (or a saved rule) arrives
  $effect(() => {
    const key = JSON.stringify([benutzer, regel]);
    if (key === vorher) return;
    vorher = key;
    allowed = { lan: !regel || regel.allowed.includes('lan'), tunnel: !regel || regel.allowed.includes('tunnel'), internet: !regel || regel.allowed.includes('internet') };
    text = (regel?.exceptions || []).join('\n');
  });

  const zeilen = $derived(text.split('\n').map((z) => z.trim()).filter(Boolean));
  const v4 = /^(\d{1,3}\.){3}\d{1,3}(\/\d{1,2})?$/;
  const v6 = /^[0-9a-fA-F:.]*:[0-9a-fA-F:.]*(\/\d{1,3})?$/;
  const istNetz = (z) => v4.test(z) || v6.test(z);
  const falsch = $derived(zeilen.find((z) => !istNetz(z)));
  const neu = $derived({ allowed: KLASSEN.filter((k) => allowed[k]), exceptions: zeilen });
  const leer = $derived(neu.allowed.length === 0 && neu.exceptions.length === 0);

  // would this account still be allowed from where the user sits? (only
  // decided here when there are no fixed addresses; the server decides otherwise)
  const aussperrung = $derived(!vorgabe && ich && jetzt && !leer && !allowed[jetzt.class] && neu.exceptions.length === 0);
  const geaendert = $derived(JSON.stringify(neu) !== JSON.stringify({ allowed: regel?.allowed ?? KLASSEN, exceptions: regel?.exceptions ?? [] }) || alle);
  const kannSpeichern = $derived(!busy && !leer && !falsch && !aussperrung);
  const idp = 'he-' + Math.random().toString(36).slice(2, 7);
</script>

<div class="he">
  {#if jetzt}
    <p class="jetzt"><Icon name="globe" size={15} /> {tz('hz.jetzt.' + jetzt.class, { a: jetzt.address })}</p>
  {/if}
  {#if alle && !vorgabe}
    <p class="hinweis blau"><span class="led" aria-hidden="true"></span><span class="text">{tz('hz.alle.d')}</span><span></span></p>
  {/if}
  <fieldset>
    <legend class="sr-only">{tz('hz.titel')}</legend>
    {#each KLASSEN as k (k)}
      <label class="zeile-k">
        <input type="checkbox" bind:checked={allowed[k]} disabled={busy} />
        <span>
          <span class="n">{tz('hz.' + k)}</span>
          <span class="h">{tz('hz.' + k + '.h')}</span>
        </span>
      </label>
    {/each}
  </fieldset>
  <div class="field">
    <label for="{idp}-a">{tz('hz.ausnahmen')}</label>
    <textarea id="{idp}-a" class="input" rows="2" bind:value={text} spellcheck="false" autocomplete="off" placeholder="203.0.113.0/24" aria-describedby="{idp}-h {idp}-e" disabled={busy}></textarea>
    <span id="{idp}-h" class="fhint">{tz('hz.ausnahmen.h')}</span>
    <span id="{idp}-e" class="ferr">{falsch ? tz('hz.ausnahmen.fehler', { z: falsch }) : ''}</span>
  </div>
  {#if leer}<p class="hinweis warn"><span class="led warn" aria-hidden="true"></span><span class="text">{tz('hz.warn.keine')}</span><span></span></p>{/if}
  {#if aussperrung}<p class="hinweis fehler"><span class="led fehler" aria-hidden="true"></span><span class="text">{tz('hz.warn.selbst', { k: tz('hz.' + jetzt.class) })}</span><span></span></p>{/if}
  {#if allowed.internet && !vorgabe}<p class="fhint warnhint">{tz('hz.warn.internet')}</p>{/if}
  <div>
    <button class="btn primary" type="button" disabled={!kannSpeichern || (!geaendert && !alle)} onclick={() => onsave?.(neu)}>{tz('hz.speichern')}</button>
  </div>
  {#if !vorgabe && benutzer}<p class="fhint">{tz('hz.notfall', { u: benutzer })}</p>{/if}
</div>

<style>
  .he {
    display: grid;
    gap: var(--a-3);
    width: 100%;
  }
  fieldset {
    border: 1px solid var(--linie);
    border-radius: var(--r-gruppe);
    padding: var(--a-2) var(--a-4);
    margin: 0;
    display: grid;
    gap: 2px;
  }
  .zeile-k {
    display: flex;
    gap: var(--a-3);
    align-items: flex-start;
    padding: 6px 0;
  }
  .zeile-k input {
    margin-top: 4px;
  }
  .n {
    display: block;
    font-weight: 600;
  }
  .h,
  .fhint {
    display: block;
    font-size: var(--t-sm);
    color: var(--text-3);
  }
  .warnhint {
    color: var(--warn-text, var(--text-2));
  }
  .ferr {
    font-size: var(--t-sm);
    color: var(--fehler-text);
    font-weight: 560;
  }
  .ferr:empty {
    display: none;
  }
  .jetzt {
    display: flex;
    gap: 6px;
    align-items: center;
    color: var(--text-2);
    font-size: var(--t-sm);
  }
  textarea {
    width: 100%;
    font-family: var(--mono);
    resize: vertical;
  }
</style>
