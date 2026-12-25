<script>
  // "Errors and warnings of the last 24 hours per service" (computed by the server from journald, kept
  // for 60 s). A click on a service opens its log filtered to warnings and errors.
  import ErrorState from '../ErrorState.svelte';
  import Loading from '../Loading.svelte';
  import { resource } from '../../lib/resource.svelte.js';
  import { errorText } from '../../lib/state.svelte.js';
  import { num } from '../../lib/format.js';
  import { tl } from '../../lib/texte-logs.js';
  import { stamp } from './util.js';

  let { onpick, utc = false } = $props();
  const ov = resource('/api/logs/overview', { interval: 60_000 });
  let open = $state(true);
  const items = $derived(ov.data?.items || []);
</script>

<section class="abschnitt" aria-labelledby="lg-ov">
  <div class="abschnitt-kopf">
    <h2 class="abschnittstitel" id="lg-ov">{tl('lg.ov.title')}</h2>
    {#if ov.data}
      <span class="small leise">{tl('lg.ov.total', { e: num(ov.data.errors), w: num(ov.data.warnings) })}</span>
    {/if}
    <button class="btn small ghost" type="button" aria-expanded={open} aria-controls="lg-ov-body" onclick={() => (open = !open)}>
      {open ? tl('lg.ov.hide') : tl('lg.ov.show')}
    </button>
  </div>
  <div id="lg-ov-body" hidden={!open}>
    {#if ov.loading}
      <Loading rows={3} />
    {:else if ov.error}
      <ErrorState title={errorText(ov.error, tl('lg.error'))} onretry={() => ov.reload()} />
    {:else if !items.length}
      <p class="panel leer">{tl('lg.ov.none')}</p>
    {:else}
      <div class="panel tabellenpanel">
        <table class="table">
          <thead>
            <tr>
              <th>{tl('lg.ov.service')}</th>
              <th class="num">{tl('lg.ov.errors')}</th>
              <th class="num">{tl('lg.ov.warnings')}</th>
              <th class="last">{tl('lg.ov.last')}</th>
            </tr>
          </thead>
          <tbody>
            {#each items as it (it.name)}
              <tr>
                <td>
                  {#if it.src}
                    <button class="link" type="button" title={tl('lg.ov.open', { n: it.name })} onclick={() => onpick(it.src)}>{it.name}</button>
                  {:else}
                    {it.name}
                  {/if}
                </td>
                <td class="num">{#if it.errors}<span class="badge danger">{num(it.errors)}</span>{:else}<span class="leise">0</span>{/if}</td>
                <td class="num">{#if it.warnings}<span class="badge warn">{num(it.warnings)}</span>{:else}<span class="leise">0</span>{/if}</td>
                <td class="last"><time class="leise small" datetime={new Date(it.last.t).toISOString()}>{stamp(it.last.t, utc)}</time> <span class="msg">{it.last.msg}</span></td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
      {#if ov.data.capped}<p class="small leise">{tl('lg.ov.capped')}</p>{/if}
    {/if}
  </div>
</section>

<style>
  .abschnitt-kopf {
    display: flex;
    align-items: center;
    gap: var(--a-3);
    flex-wrap: wrap;
  }
  .abschnitt-kopf .btn {
    margin-left: auto;
  }
  .leer {
    padding: var(--a-4);
  }
  .link {
    border: 0;
    background: none;
    padding: 0;
    color: var(--taste, inherit);
    font: inherit;
    font-weight: 600;
    text-align: left;
    cursor: pointer;
    text-decoration: underline;
    text-underline-offset: 2px;
  }
  .last {
    max-width: 38rem;
  }
  .msg {
    display: block;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-family: var(--mono);
    font-size: 0.8125rem;
  }
  @media (max-width: 640px) {
    .last {
      display: none;
    }
  }
</style>
