<script>
  // Serial console of a VM over WebSocket (/api/vms/{name}/serial). Plain text
  // without a terminal library: escape sequences are removed, input goes out
  // line by line. Enough to log in on ttyS0 and look around.
  import { t } from '../lib/i18n.svelte.js';

  let { name, onclose = () => {} } = $props();
  let text = $state('');
  let zeile = $state('');
  let zustand = $state('verbinde'); // verbinde, offen, zu
  let grund = $state('');
  let box = $state();
  let ws = null;

  const ESC = /\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b[()][0-9A-Za-z]|\x1b[=>]|\r(?!\n)|\x07/g;
  function anhaengen(s) {
    text = (text + s.replace(ESC, '')).slice(-60000);
    queueMicrotask(() => box && (box.scrollTop = box.scrollHeight));
  }

  $effect(() => {
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    ws = new WebSocket(`${proto}//${location.host}/api/vms/${encodeURIComponent(name)}/serial`);
    ws.binaryType = 'arraybuffer';
    const dec = new TextDecoder();
    ws.onopen = () => {
      zustand = 'offen';
      ws.send('\r');
    };
    ws.onmessage = (e) => anhaengen(typeof e.data === 'string' ? e.data : dec.decode(e.data, { stream: true }));
    ws.onclose = (e) => {
      zustand = 'zu';
      grund = e.code === 4001 ? t('kon.abgelaufen') : e.code === 1006 ? t('kon.weg') : '';
    };
    return () => ws?.close();
  });

  function senden(e) {
    e.preventDefault();
    if (ws?.readyState === 1) ws.send(zeile + '\r');
    zeile = '';
  }
  function taste(k) {
    if (ws?.readyState === 1) ws.send(k);
  }
</script>

<div class="konsole gehaeuse">
  <div class="leiste-k">
    <span class="led {zustand === 'offen' ? 'ok' : zustand === 'verbinde' ? 'blau pulsieren' : 'aus'}" aria-hidden="true"></span>
    <span>{t('kon.titel', { v: name })}</span>
    <span class="zustand">{zustand === 'offen' ? t('kon.offen') : zustand === 'verbinde' ? t('kon.verbinde') : grund || t('kon.zu')}</span>
    <button class="btn small ghost" type="button" onclick={() => taste('\x03')} title="Strg+C">Strg C</button>
    <button class="btn small ghost" type="button" onclick={onclose}>{t('common.close')}</button>
  </div>
  <pre bind:this={box} aria-live="polite" aria-label={t('kon.ausgabe')}>{text || ' '}</pre>
  <form onsubmit={senden}>
    <span aria-hidden="true">›</span>
    <input bind:value={zeile} aria-label={t('kon.eingabe')} autocomplete="off" autocapitalize="none" spellcheck="false" disabled={zustand !== 'offen'} />
    <button class="btn small" type="submit" disabled={zustand !== 'offen'}>{t('kon.senden')}</button>
  </form>
</div>

<style>
  .konsole {
    grid-column: 1 / -1;
    display: grid;
    border-radius: var(--r-gruppe);
    overflow: hidden;
    color: var(--gehaeuse-text);
    background: var(--gehaeuse-3);
    box-shadow: inset 0 0 0 1px var(--gehaeuse-linie);
  }
  .leiste-k {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 6px 8px 6px 14px;
    border-bottom: 1px solid var(--gehaeuse-linie);
    font-size: 0.875rem;
  }
  .zustand {
    margin-right: auto;
    color: var(--gehaeuse-text-3);
    font-size: var(--t-sm);
  }
  .leiste-k .btn {
    color: var(--gehaeuse-text-2);
  }
  .leiste-k .btn:hover {
    background: rgba(255, 255, 255, 0.08);
    color: #fff;
  }
  pre {
    margin: 0;
    height: 320px;
    overflow: auto;
    padding: 12px 14px;
    font: 13px/1.5 var(--schrift-code);
    color: #d5dbe1;
    white-space: pre-wrap;
    word-break: break-all;
  }
  form {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 8px 8px 14px;
    border-top: 1px solid var(--gehaeuse-linie);
    font-family: var(--schrift-code);
  }
  input {
    flex: 1;
    min-width: 0;
    height: 34px;
    padding: 0 10px;
    border: 1px solid var(--gehaeuse-linie);
    border-radius: 7px;
    background: #0b0c0e;
    color: #e6eaee;
    font: 13px var(--schrift-code);
  }
  input:focus {
    outline: 2px solid #8fa9ff;
    outline-offset: 0;
  }
</style>
