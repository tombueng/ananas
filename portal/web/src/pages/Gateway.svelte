<script>
  // Gateway: defaults and an overview of all services (apps, VMs, stacks, addresses).
  import PageHeader from '../components/PageHeader.svelte';
  import Loading from '../components/Loading.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import Access from '../components/Access.svelte';
  import GatewayDirect from '../components/GatewayDirect.svelte';
  import GatewayImport from '../components/GatewayImport.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { api } from '../lib/api.js';
  import { toast, errorText } from '../lib/state.svelte.js';
  import { expandHost } from '../lib/format.js';
  import { tg } from '../lib/texte-gateway.js';

  const gw = resource('/api/gateway', { interval: 30_000 });
  const st = $derived(gw.data);
  let open = $state('');
  let d = $state(null);
  let problem = $state('');
  let adding = $state(false);
  let nid = $state('');
  let nkind = $state('url');
  let vmList = $state(null); // VMs from libvirt for the add dialog
  let nvm = $state('');
  let nTarget = $state('');

  async function loadVms() {
    if (vmList) return;
    try {
      vmList = (await api('/api/gateway/vm-targets')).vms || [];
    } catch (e) {
      vmList = [];
    }
  }
  $effect(() => {
    if (adding && nkind === 'vm') loadVms();
  });
  function pickVm(e) {
    nvm = e.target.value;
    const v = (vmList || []).find((x) => x.id === nvm);
    nid = v ? v.id : '';
    nTarget = v?.suggestions?.[0]?.target || '';
  }

  $effect(() => {
    if (st && !d) d = { ...st.defaults, networks: { ...st.defaults.networks } };
  });

  async function saveDefaults() {
    problem = '';
    try {
      await api('/api/gateway/defaults', { method: 'POST', body: { defaults: { ...d, rate_limit: +d.rate_limit, max_conns: +d.max_conns, timeout_sec: +d.timeout_sec } } });
      toast(tg('gw.saved'), 'ok');
      await gw.reload();
    } catch (e) {
      problem = errorText(e);
    }
  }
  const nets = (s) =>
    [s.networks.lan && tg('gw.nets.lan'), s.networks.tunnel && tg('gw.nets.tunnel'), s.networks.internet && tg('gw.nets.internet'), ...(s.networks.custom || [])]
      .filter(Boolean)
      .join(', ');
</script>

<div class="page">
  <PageHeader title={tg('gw.title')} intro={tg('gw.intro')} />
  {#if gw.loading}
    <Loading rows={4} />
  {:else if gw.error}
    <ErrorState title={tg('gw.title')} detail={gw.error.message} onretry={() => gw.reload()} />
  {:else}
    {#if !st.availability.ok}<p class="leise">{tg('gw.unavailable', { r: st.availability.reason || '' })}</p>{/if}

    <section class="abschnitt">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel">{tg('gw.services')}</h2></div>
      {#if !st.services.length}<p class="leise">{tg('gw.services.none')}</p>{/if}
      <div class="gruppe">
        {#each st.services as s (s.id)}
          <div class="zeile">
            <span class="led {s.active ? 'ok' : 'warn'}" aria-hidden="true"></span>
            <span>
              <span class="titel">{s.name || s.id}</span> <span class="leise small">{tg('gw.kind.' + s.kind)}{s.page_state && s.page_state !== 'running' ? ' · ' + tg('gw.page.' + s.page_state) : ''}</span>
              <span class="text block"><a href={expandHost(s.url)} target="_blank" rel="noopener noreferrer">{expandHost(s.url)}</a> · {nets(s)}</span>
            </span>
            <span class="hinten"><button class="btn small" type="button" onclick={() => (open = open === s.id ? '' : s.id)}>{open === s.id ? tg('gw.access.close') : tg('gw.access.open')}</button></span>
          </div>
          {#if open === s.id}<div class="zeile-zusatz"><Access {gw} kind={s.kind} id={s.id} name={s.name || s.id} /></div>{/if}
        {/each}
      </div>
      <p><button class="btn" type="button" onclick={() => (adding = !adding)}>{tg('gw.add')}</button></p>
      {#if adding}
        <div class="gruppe neu">
          <h3>{tg('gw.add.title')}</h3>
          <label class="feld">{tg('gw.add.id')}<input class="input" bind:value={nid} placeholder="my-service" /></label>
          <label class="feld">
            <select class="input" bind:value={nkind}><option value="url">{tg('gw.kind.url')}</option><option value="stack">{tg('gw.kind.stack')}</option><option value="vm">{tg('gw.kind.vm')}</option></select>
          </label>
          {#if nkind === 'vm' && vmList?.length}
            <label class="feld">{tg('gw.vm.select')}
              <select class="input" value={nvm} onchange={pickVm}>
                <option value="">{tg('gw.vm.select.none')}</option>
                {#each vmList as v (v.id)}<option value={v.id}>{v.name} ({v.state}{v.addresses?.length ? ', ' + v.addresses.join(', ') : ''})</option>{/each}
              </select>
            </label>
          {/if}
          {#if /^[a-z0-9][a-z0-9-]{0,31}$/.test(nid)}
            <Access {gw} kind={nkind} id={nid} name={nid} defaultTarget={nTarget} onchange={() => { adding = false; nid = ''; nvm = ''; nTarget = ''; }} />
          {/if}
        </div>
      {/if}
    </section>

    <GatewayImport {gw} />
    <GatewayDirect />

    <section class="abschnitt">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel">{tg('gw.defaults')}</h2></div>
      {#if d}
        <div class="gruppe neu">
          <label class="feld">{tg('gw.rate')}<input class="input" type="number" min="1" bind:value={d.rate_limit} /></label>
          <label class="feld">{tg('gw.conns')}<input class="input" type="number" min="1" bind:value={d.max_conns} /></label>
          <label class="feld">{tg('gw.upload')}<input class="input" bind:value={d.max_upload} /></label>
          <label class="feld">{tg('gw.timeout')}<input class="input" type="number" min="5" bind:value={d.timeout_sec} /></label>
          <fieldset>
            <legend>{tg('gw.nets')}</legend>
            <label><input type="checkbox" bind:checked={d.networks.lan} />{tg('gw.nets.lan')}</label>
            <label><input type="checkbox" bind:checked={d.networks.tunnel} />{tg('gw.nets.tunnel')}</label>
            <label><input type="checkbox" bind:checked={d.networks.internet} />{tg('gw.nets.internet')}</label>
            <span class="leise small">{tg('gw.nets.def')}</span>
          </fieldset>
          {#if problem}<p class="problem" role="alert">{problem}</p>{/if}
          <p><button class="btn primary" type="button" onclick={saveDefaults}>{tg('gw.defaults.save')}</button></p>
          <p class="leise small">{tg('gw.defaults.lan', { l: st.lan.join(', ') })}<br />{tg('gw.defaults.tunnel', { l: st.tunnel.join(', ') })}<br />{tg('gw.defaults.ipv6')}</p>
        </div>
      {/if}
    </section>

    <section class="abschnitt">
      <div class="abschnitt-kopf"><h2 class="abschnittstitel">{tg('gw.certs')}</h2></div>
      {#if !st.certificates.length}<p class="leise">{tg('gw.certs.none')}</p>{/if}
      <div class="gruppe">
        {#each st.certificates as c (c.path)}
          <div class="zeile">
            <span class="led {c.valid ? 'ok' : 'fehler'}" aria-hidden="true"></span>
            <span>
              <span class="titel">{c.names.join(', ')}</span>
              <span class="text block">{c.valid ? tg('gw.cert.until', { d: new Date(c.not_after).toLocaleDateString() }) : tg('gw.cert.expired')} · {c.path}</span>
            </span>
          </div>
        {/each}
      </div>
    </section>
  {/if}
</div>

<style>
  .block {
    display: block;
  }
  .neu {
    display: grid;
    gap: var(--a-3);
    padding: var(--a-4);
  }
  .zeile-zusatz {
    padding: 0 var(--a-4) var(--a-3);
  }
  label.feld {
    display: grid;
    gap: 3px;
  }
  fieldset {
    display: grid;
    gap: 6px;
    border: 1px solid rgba(128, 128, 128, 0.3);
    border-radius: 10px;
  }
  .problem {
    color: var(--fehler-text);
  }
</style>
