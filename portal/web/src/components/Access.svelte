<script>
  // Access ("Zugang") of one service behind the gateway – shared by the catalogue
  // (apps), the VM page and the gateway page. The gateway data come from the
  // parent (resource('/api/gateway')); changes go to /api/gateway/….
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { toast, errorText } from '../lib/state.svelte.js';
  import { expandHost } from '../lib/format.js';
  import { tg } from '../lib/texte-gateway.js';

  // kind: app | vm | stack | url; id: catalogue id, vm-<name>, …; defaultTarget only for new non-app services
  let { gw, kind, id, name, defaultTarget = '', onchange = () => {} } = $props();

  const state = $derived(gw?.data);
  const service = $derived((state?.services || []).find((s) => s.id === id));
  const avail = $derived(state?.availability);

  let f = $state(null); // the form
  let busy = $state('');
  let preview = $state('');
  let checks = $state(null);
  let problem = $state('');

  function fromService(s) {
    return {
      mode: s.mode || 'port',
      port: s.port || 0,
      host: s.host || state?.host || '',
      target: s.target,
      scheme: s.scheme || 'http',
      lan: s.networks?.lan ?? true,
      tunnel: !!s.networks?.tunnel,
      internet: !!s.networks?.internet,
      custom: (s.networks?.custom || []).join('\n'),
      auth: !!s.auth,
      rate_limit: s.rate_limit || 0,
      max_conns: s.max_conns || 0,
      max_upload: s.max_upload || '',
      timeout_sec: s.timeout_sec || 0,
      error_text: s.error_text || '',
      block_direct: !!s.block_direct,
      block_ports: (s.block_ports || []).join(' '),
    };
  }
  $effect(() => {
    // (re)load the form when the stored service changes
    if (service) f = fromService(service);
    else if (state && kind !== 'app') {
      const d = state.defaults?.networks || { lan: true };
      f = fromService({ target: defaultTarget, port: 0, networks: d, mode: 'port', scheme: 'http' });
    } else f = null;
  });

  const body = () => ({
    kind,
    id,
    name,
    target: f.target,
    scheme: f.scheme,
    mode: f.mode,
    port: Number(f.port) || 0,
    host: f.host,
    certificate: service?.certificate || 'auto',
    networks: { lan: f.lan, tunnel: f.tunnel, internet: f.internet, custom: f.custom.split(/\s+/).filter(Boolean) },
    auth: f.auth,
    rate_limit: Number(f.rate_limit) || 0,
    max_conns: Number(f.max_conns) || 0,
    max_upload: f.max_upload,
    timeout_sec: Number(f.timeout_sec) || 0,
    error_text: f.error_text,
    block_direct: kind !== 'app' && !!f.block_direct,
    block_ports: (f.block_ports || '').split(/\s+/).map(Number).filter((n) => n > 0),
    enabled: true,
  });

  // VM proposals from libvirt (address + web port), loaded on demand
  let vmTargets = $state(null);
  async function loadVmTargets() {
    problem = '';
    try {
      vmTargets = ((await api('/api/gateway/vm-targets')).vms || []).find((v) => v.id === id) || { suggestions: [] };
    } catch (e) {
      problem = errorText(e);
    }
  }
  function pickSuggestion(e) {
    const sug = vmTargets?.suggestions?.[Number(e.target.value)];
    if (sug) {
      f.target = sug.target;
      f.scheme = sug.scheme;
    }
  }

  async function save(confirmLockout = false) {
    problem = '';
    if (f && !f.lan && !f.internet && !confirmLockout) {
      const ok = await confirm({ title: tg('gw.nets.lockout.title'), detail: tg('gw.nets.lockout.text', { a: name }), danger: true, confirmLabel: tg('gw.save') });
      if (!ok) return;
      confirmLockout = true;
    }
    busy = 'save';
    try {
      const svc = f ? body() : { kind, id, name, networks: { lan: true }, enabled: true, scheme: 'http', mode: 'port', certificate: 'auto' };
      await api('/api/gateway/services', { method: 'POST', body: { service: svc, confirm_lockout: confirmLockout } });
      toast(tg('gw.saved'), 'ok');
      preview = '';
      await gw.reload();
      onchange();
    } catch (e) {
      problem = errorText(e);
    } finally {
      busy = '';
    }
  }

  async function showPreview() {
    problem = '';
    busy = 'preview';
    try {
      const r = await api('/api/gateway/preview', { method: 'POST', body: { service: body() } });
      preview = r.config;
    } catch (e) {
      problem = errorText(e);
    } finally {
      busy = '';
    }
  }

  async function test() {
    busy = 'test';
    checks = null;
    try {
      const r = await api(`/api/gateway/services/${encodeURIComponent(id)}/test`, { method: 'POST', body: {} });
      checks = r.checks || [];
    } catch (e) {
      problem = errorText(e);
    } finally {
      busy = '';
    }
  }

  async function remove() {
    const ok = await confirm({
      title: tg('gw.off.confirm', { a: name }),
      detail: kind === 'app' ? tg('gw.off.confirm.app') : tg('gw.off.confirm.other'),
      confirmLabel: tg('gw.off'),
    });
    if (!ok) return;
    busy = 'remove';
    try {
      await api(`/api/gateway/services/${encodeURIComponent(id)}/remove`, { method: 'POST', body: {} });
      await gw.reload();
      onchange();
    } catch (e) {
      problem = errorText(e);
    } finally {
      busy = '';
    }
  }

  const certText = $derived.by(() => {
    const c = service?.cert;
    if (!c) return '';
    return c.valid ? tg('gw.cert.until', { d: new Date(c.not_after).toLocaleDateString() }) : tg('gw.cert.expired');
  });
</script>

<div class="zugang" data-testid="access-{id}">
  {#if gw?.loading}
    <p class="leise small">…</p>
  {:else if gw?.error}
    <p class="problem">{gw.error.message}</p>
  {:else if state && !avail?.ok}
    <p class="leise">{tg('gw.unavailable', { r: avail?.reason || '' })}</p>
  {:else if state}
    {#if service}
      <p class="adresse">
        <span class="led {service.active ? 'ok' : 'warn'}" aria-hidden="true"></span>
        <a href={expandHost(service.url)} target="_blank" rel="noopener noreferrer">{expandHost(service.url)}</a>
        <span class="leise small">{service.active ? tg('gw.state.active') : tg('gw.state.inactive')}{service.page_state ? ' · ' + tg('gw.page.state') + ': ' + tg('gw.page.' + service.page_state) : ''}{certText ? ' · ' + tg('gw.cert.state', { s: certText }) : ''}</span>
      </p>
    {:else if kind === 'app'}
      <p class="leise">{tg('gw.off.app')}</p>
      <div class="knoepfe">
        <button class="btn primary" type="button" disabled={!!busy} onclick={() => save(true)}>{busy === 'save' ? '…' : tg('gw.on')}</button>
      </div>
    {:else}
      <p class="leise">{tg('gw.off.other')}</p>
    {/if}
    {#if problem && !f}<p class="problem" role="alert">{problem}</p>{/if}

    {#if f && (service || kind !== 'app')}
      <div class="raster">
        <fieldset>
          <legend>{tg('gw.mode')}</legend>
          <label><input type="radio" bind:group={f.mode} value="port" />{tg('gw.mode.port')}</label>
          <label><input type="radio" bind:group={f.mode} value="host" disabled={kind === 'app'} />{tg('gw.mode.host')}</label>
          {#if kind === 'app'}<span class="leise small">{tg('gw.mode.host.app')}</span>{/if}
          {#if f.mode === 'port'}
            <label class="feld">{tg('gw.port')}<input class="input" type="number" min="1" max="65535" bind:value={f.port} disabled={kind === 'app'} /></label>
          {:else}
            <label class="feld">{tg('gw.host')}<input class="input" bind:value={f.host} /></label>
          {/if}
          {#if kind !== 'app'}
            <label class="feld">{kind === 'vm' ? tg('gw.target.vm') : tg('gw.target')}<input class="input" bind:value={f.target} placeholder="192.168.1.147:8123" /></label>
            {#if kind === 'vm'}
              {#if !vmTargets}
                <button class="btn small" type="button" onclick={loadVmTargets}>{tg('gw.vm.pick')}</button>
              {:else if !vmTargets.suggestions?.length}
                <span class="leise small">{vmTargets.state && vmTargets.state !== 'running' ? tg('gw.vm.off') : tg('gw.vm.pick.none')}</span>
              {:else}
                <select class="input" onchange={pickSuggestion} aria-label={tg('gw.vm.pick')}>
                  <option value="">{tg('gw.vm.choose')}</option>
                  {#each vmTargets.suggestions as sg, i (sg.target)}<option value={i}>{tg('gw.vm.suggest', { t: sg.target, s: sg.scheme, o: sg.open ? tg('gw.vm.open') : '' })}</option>{/each}
                </select>
              {/if}
            {/if}
            <label class="feld">{tg('gw.scheme')}
              <select class="input" bind:value={f.scheme}><option value="http">http</option><option value="https">https</option></select>
            </label>
          {/if}
        </fieldset>

        <fieldset>
          <legend>{tg('gw.nets')}</legend>
          <label><input type="checkbox" bind:checked={f.lan} />{tg('gw.nets.lan')}</label>
          <label><input type="checkbox" bind:checked={f.tunnel} />{tg('gw.nets.tunnel')}</label>
          <label><input type="checkbox" bind:checked={f.internet} />{tg('gw.nets.internet')}</label>
          <label class="feld">{tg('gw.nets.custom')}<textarea class="input" rows="2" bind:value={f.custom}></textarea></label>
          <label><input type="checkbox" bind:checked={f.auth} />{tg('gw.auth')}</label>
          {#if kind !== 'app'}
            <label><input type="checkbox" bind:checked={f.block_direct} />{tg('gw.block')}</label>
            {#if f.block_direct}<label class="feld">{tg('gw.block.ports')}<input class="input" bind:value={f.block_ports} placeholder="8123" /></label>{/if}
          {/if}
        </fieldset>

        <fieldset>
          <legend>{tg('gw.limits')}</legend>
          <label class="feld">{tg('gw.rate')}<input class="input" type="number" min="0" bind:value={f.rate_limit} placeholder={state.defaults.rate_limit} /></label>
          <label class="feld">{tg('gw.conns')}<input class="input" type="number" min="0" bind:value={f.max_conns} placeholder={state.defaults.max_conns} /></label>
          <label class="feld">{tg('gw.upload')}<input class="input" bind:value={f.max_upload} placeholder={state.defaults.max_upload} /></label>
          <label class="feld">{tg('gw.timeout')}<input class="input" type="number" min="0" bind:value={f.timeout_sec} placeholder={state.defaults.timeout_sec} /></label>
          <label class="feld">{tg('gw.errtext')}<input class="input" bind:value={f.error_text} /></label>
        </fieldset>
      </div>
      {#if kind === 'vm'}<p class="leise small">{tg('gw.hint.vm')}</p>{/if}
      {#if problem}<p class="problem" role="alert">{problem}</p>{/if}
      <div class="knoepfe">
        <button class="btn primary" type="button" disabled={!!busy} onclick={() => save()}>{tg('gw.save')}</button>
        <button class="btn" type="button" disabled={!!busy} onclick={showPreview}>{tg('gw.preview')}</button>
        {#if service}
          <button class="btn" type="button" disabled={!!busy} onclick={test}>{busy === 'test' ? tg('gw.test.running') : tg('gw.test')}</button>
          <button class="btn ghost danger" type="button" disabled={!!busy} onclick={remove}>{tg('gw.off')}</button>
        {/if}
      </div>
      {#if checks}
        <ul class="pruefungen">
          {#each checks as c (c.name)}<li><span class="led {c.ok ? 'ok' : 'fehler'}" aria-hidden="true"></span><b>{c.name}</b> {c.text}</li>{/each}
        </ul>
      {/if}
      {#if preview}<pre class="vorschau">{preview}</pre>{/if}
    {/if}
  {/if}
</div>

<style>
  .zugang {
    display: grid;
    gap: var(--a-3);
    padding: var(--a-3) 0;
    font-size: var(--t-sm);
  }
  .adresse {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin: 0;
  }
  .raster {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(240px, 1fr));
    gap: var(--a-4);
  }
  fieldset {
    display: grid;
    gap: 6px;
    align-content: start;
    margin: 0;
    padding: var(--a-3);
    border: 1px solid rgba(128, 128, 128, 0.3);
    border-radius: 10px;
  }
  legend {
    padding: 0 6px;
    font-weight: 600;
  }
  label {
    display: flex;
    gap: 8px;
    align-items: center;
  }
  label.feld {
    display: grid;
    gap: 3px;
  }
  .knoepfe {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .problem {
    margin: 0;
    color: var(--fehler-text);
  }
  .pruefungen {
    margin: 0;
    padding: 0;
    list-style: none;
    display: grid;
    gap: 3px;
  }
  .vorschau {
    max-height: 320px;
    overflow: auto;
    margin: 0;
    padding: 10px 12px;
    border-radius: 8px;
    background: var(--flaeche-3);
    font-size: 0.75rem;
  }
</style>
