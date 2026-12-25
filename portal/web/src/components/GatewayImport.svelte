<script>
  // Read-only scan of the existing nginx sites; "take over" is a separate,
  // deliberate step that creates a gateway service (the files are not touched).
  import { api } from '../lib/api.js';
  import { toast, errorText } from '../lib/state.svelte.js';
  import { tg } from '../lib/texte-gateway.js';

  let { gw } = $props();
  let list = $state(null);
  let busy = $state('');
  let problem = $state('');
  let ports = $state({}); // file -> chosen HTTPS port

  async function scan() {
    problem = '';
    busy = 'scan';
    try {
      list = (await api('/api/gateway/import')).candidates || [];
      ports = Object.fromEntries(list.filter((c) => c.importable).map((c) => [c.file, c.suggested_port || c.service.port]));
    } catch (e) {
      problem = errorText(e);
    } finally {
      busy = '';
    }
  }

  async function take(c) {
    problem = '';
    busy = c.file;
    try {
      const svc = { ...c.service, port: Number(ports[c.file]) || c.service.port };
      await api('/api/gateway/services', { method: 'POST', body: { service: svc } });
      toast(tg('gw.import.taken', { a: svc.name || svc.id }), 'ok');
      await gw.reload();
      await scan();
    } catch (e) {
      problem = errorText(e);
    } finally {
      busy = '';
    }
  }
</script>

<section class="abschnitt" data-testid="gateway-import">
  <div class="abschnitt-kopf"><h2 class="abschnittstitel">{tg('gw.import.title')}</h2></div>
  <p class="leise small">{tg('gw.import.intro')}</p>
  <p><button class="btn" type="button" disabled={!!busy} onclick={scan}>{busy === 'scan' ? tg('gw.import.scanning') : tg('gw.import.scan')}</button></p>
  {#if problem}<p class="problem" role="alert">{problem}</p>{/if}
  {#if list}
    {#if !list.length}<p class="leise">{tg('gw.import.none')}</p>{/if}
    <div class="gruppe">
      {#each list as c (c.file)}
        <div class="zeile">
          <span class="led {c.importable && !c.already ? 'ok' : 'warn'}" aria-hidden="true"></span>
          <span>
            <span class="titel">{c.importable ? c.service.name : c.file}</span>
            <span class="text block">
              {tg('gw.import.file', { f: c.file })} · :{c.listen.join(', :')}{c.server_names.length ? ' · ' + c.server_names.join(', ') : ''}
              {#if c.importable} · {tg('gw.import.id', { i: c.service.id })} · {tg('gw.import.target', { t: c.service.target })}{/if}
            </span>
            {#each c.notes || [] as n}<span class="leise small block">{n}</span>{/each}
            {#if c.conflict}<span class="leise small block">{c.conflict}</span>{/if}
          </span>
          <span class="hinten">
            {#if c.already}
              <span class="leise small">{tg('gw.import.already')}</span>
            {:else if c.importable}
              <label class="feld">{tg('gw.import.port')}<input class="input port" type="number" min="1" max="65535" bind:value={ports[c.file]} /></label>
              <button class="btn small" type="button" disabled={!!busy} onclick={() => take(c)}>{tg('gw.import.take')}</button>
            {:else}
              <span class="leise small">{tg('gw.import.not')}</span>
            {/if}
          </span>
        </div>
      {/each}
    </div>
  {/if}
</section>

<style>
  .block {
    display: block;
  }
  .port {
    width: 6.5rem;
  }
  .hinten {
    display: flex;
    gap: 8px;
    align-items: end;
  }
  label.feld {
    display: grid;
    gap: 3px;
    font-size: var(--t-sm);
  }
  .problem {
    color: var(--fehler-text);
  }
</style>
