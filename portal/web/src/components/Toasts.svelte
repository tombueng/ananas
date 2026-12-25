<script>
  import Icon from './Icon.svelte';
  import { toasts, dismiss } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
</script>

<div class="toasts gehaeuse" role="status" aria-live="polite">
  {#each toasts as m (m.id)}
    <div class="toast {m.kind}">
      <span class="led {m.kind === 'error' ? 'fehler' : m.kind === 'warn' ? 'warn' : 'ok'}" aria-hidden="true"></span>
      <span class="msg">{m.msg}</span>
      <button class="btn ghost icon small" type="button" onclick={() => dismiss(m.id)} aria-label={t('common.close')}>
        <Icon name="close" size={15} />
      </button>
    </div>
  {/each}
</div>

<style>
  .toasts {
    position: fixed;
    right: var(--a-6);
    bottom: var(--a-6);
    z-index: 70;
    display: grid;
    gap: var(--a-2);
    width: min(400px, calc(100vw - 32px));
  }
  .toast {
    display: flex;
    align-items: center;
    gap: var(--a-3);
    padding: 10px 8px 10px 16px;
    border-radius: var(--r-gruppe);
    background: var(--gehaeuse-2);
    color: var(--gehaeuse-text);
    box-shadow: var(--tiefe-2);
  }
  @media (prefers-reduced-motion: no-preference) {
    .toast {
      animation: rise var(--bew-lang) var(--kurve-aus);
    }
  }
  .msg {
    flex: 1;
    font-size: 0.9375rem;
  }
  .toast .btn {
    color: var(--gehaeuse-text-2);
  }
  .toast .btn:hover {
    background: rgba(255, 255, 255, 0.08);
    color: #fff;
  }
  @keyframes rise {
    from {
      opacity: 0;
      transform: translateY(12px);
    }
  }
  @media (max-width: 1023px) {
    .toasts {
      right: 16px;
      bottom: calc(86px + env(safe-area-inset-bottom));
    }
  }
</style>
