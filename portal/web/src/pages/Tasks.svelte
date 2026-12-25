<script>
  import Icon from '../components/Icon.svelte';
  import PageHeader from '../components/PageHeader.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import Loading from '../components/Loading.svelte';
  import Toggle from '../components/Toggle.svelte';
  import { resource } from '../lib/resource.svelte.js';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { toast, errorText } from '../lib/state.svelte.js';
  import { t } from '../lib/i18n.svelte.js';
  import { relTime, dateTime } from '../lib/format.js';

  const tasks = resource('/api/tasks', { interval: 15_000 });
  let busy = $state('');

  async function action(task, act) {
    if (act === 'disable') {
      const ok = await confirm({ title: t('task.disable.q', { t: task.timer }), detail: t('task.disable.d'), confirmLabel: t('task.disable'), danger: true });
      if (!ok) {
        tasks.reload();
        return;
      }
    }
    busy = task.timer;
    try {
      await api(`/api/tasks/${encodeURIComponent(task.timer)}/${act}`, { method: 'POST', body: {} });
      toast(t('task.done.' + act, { t: task.timer }));
      setTimeout(() => tasks.reload(), 800);
    } catch (e) {
      toast(e.message, 'error', 8000);
      tasks.reload();
    } finally {
      busy = '';
    }
  }
  function resultBadge(task) {
    if (task.running) return ['info', t('task.running')];
    if (!task.result) return ['', '–'];
    if (task.result === 'success') return ['ok', t('task.ok')];
    return ['danger', t('task.failed', { c: task.exit_status })];
  }
</script>

<div class="page">
  <PageHeader title={t('task.title')} intro={t('task.intro')} />

  {#if tasks.loading}
    <Loading rows={5} />
  {:else if tasks.error}
    <ErrorState title={errorText(tasks.error, t('task.title'))} onretry={() => tasks.reload()} />
  {:else if !tasks.data.tasks.length}
    <EmptyState icon="calendar" title={t('task.empty')} detail={t('task.empty.d')} />
  {:else}
    <ul class="tasks">
      {#each tasks.data.tasks as task (task.timer)}
        {@const [cls, label] = resultBadge(task)}
        <li class="panel task" class:off={task.enabled !== 'enabled'}>
          <div class="main">
            <h2><Icon name="calendar" size={17} />{task.timer.replace(/\.timer$/, '')}</h2>
            <p class="muted small">{task.description || task.unit}</p>
            {#if !task.found}<span class="badge warn">{t('task.missing')}</span>{/if}
          </div>
          <dl class="times small">
            <div><dt>{t('task.last')}</dt><dd title={dateTime(task.last)}>{task.last ? relTime(task.last) : '–'}</dd></div>
            <div><dt>{t('task.next')}</dt><dd title={dateTime(task.next)}>{task.next ? relTime(task.next) : '–'}</dd></div>
            <div><dt>{t('task.result')}</dt><dd><span class="badge {cls}">{label}</span></dd></div>
          </dl>
          <div class="acts">
            <Toggle checked={task.enabled === 'enabled'} label={t('task.enabled')} disabled={!task.found || busy === task.timer}
              onchange={(v) => action(task, v ? 'enable' : 'disable')} />
            <button class="btn small" type="button" disabled={!task.found || busy === task.timer || task.running} onclick={() => action(task, 'run')}>
              <Icon name="play" size={15} />{t('task.run')}
            </button>
            <a class="btn small ghost" href={'/logs?unit=' + encodeURIComponent(task.timer)}><Icon name="logs" size={15} />{t('ct.logs')}</a>
          </div>
        </li>
      {/each}
    </ul>
    <p class="muted small">{t('task.note')}</p>
  {/if}
</div>

<style>
  .tasks {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--sp-2);
  }
  .task {
    display: grid;
    grid-template-columns: minmax(0, 1.4fr) minmax(0, 1.4fr) auto;
    gap: var(--sp-4);
    align-items: center;
    padding: var(--sp-3) var(--sp-4);
  }
  .task.off {
    background: var(--surface-2);
  }
  h2 {
    display: flex;
    gap: var(--sp-2);
    align-items: center;
    font-size: var(--fs-md);
  }
  h2 :global(svg) {
    color: var(--accent);
  }
  .main p {
    margin: 2px 0 0;
  }
  .times {
    margin: 0;
    display: grid;
    grid-template-columns: repeat(3, auto);
    gap: var(--sp-4);
  }
  dt {
    color: var(--muted);
    font-size: var(--fs-xs);
  }
  dd {
    margin: 0;
    font-weight: 600;
  }
  .acts {
    display: flex;
    gap: var(--sp-3);
    align-items: center;
    flex-wrap: wrap;
    justify-content: flex-end;
  }
  @container (max-width: 900px) {
    .task {
      grid-template-columns: 1fr;
    }
    .acts {
      justify-content: flex-start;
    }
  }
</style>
