<script>
  // Small progress bar of a background job: phase (download / installation …), step n of m, seconds.
  // For badges on apps and for the job dialog. The bar shows the finished steps; the running
  // step is a moving stripe, because a pull cannot say how far it is.
  import { t } from '../lib/i18n.svelte.js';

  let { job, kompakt = true } = $props();
  const laeuft = $derived(job?.state === 'running');
  const fehler = $derived(job?.state === 'failed');
  const prozent = $derived(job?.state === 'ok' ? 100 : Math.min(100, Math.max(0, job?.progress || 0)));
  const phase = $derived(
    job?.state === 'ok' ? t('job.phase.fertig') : fehler ? t('job.phase.fehler') : job?.step_name || t('job.phase.' + (job?.phase || 'run')),
  );
  const zusatz = $derived(
    laeuft && job?.steps > 1 ? `${job.step}/${job.steps}` + (job.seconds ? ` · ${job.seconds} s` : '') : laeuft && job?.seconds ? `${job.seconds} s` : '',
  );
</script>

{#if job}
  <span class="fortschritt" class:kompakt class:fehler class:ok={job.state === 'ok'}>
    <span class="kopf"><span class="phase">{phase}</span>{#if zusatz}<span class="zusatz num">{zusatz}</span>{/if}</span>
    <span class="spur" role="progressbar" aria-valuemin="0" aria-valuemax="100" aria-valuenow={Math.round(prozent)} aria-label={phase}>
      <span class="fuellung" style:width={prozent + '%'}></span>
      {#if laeuft}<span class="streifen" style:left={prozent + '%'}></span>{/if}
    </span>
  </span>
{/if}

<style>
  .fortschritt {
    display: grid;
    gap: 3px;
    min-width: 7.5em;
    font-size: var(--t-sm);
    color: var(--text-2);
  }
  .kompakt {
    font-size: 12px;
  }
  .kopf {
    display: flex;
    justify-content: space-between;
    gap: 8px;
    white-space: nowrap;
  }
  .phase {
    font-weight: 600;
    color: var(--text);
  }
  .spur {
    position: relative;
    display: block;
    height: 6px;
    border-radius: 99px;
    background: var(--flaeche-3);
    overflow: hidden;
  }
  .fuellung {
    position: absolute;
    inset: 0 auto 0 0;
    background: var(--taste);
    border-radius: 99px;
    transition: width 0.4s ease;
  }
  .ok .fuellung {
    background: var(--ok, #2f9e44);
  }
  .fehler .fuellung {
    background: var(--danger);
  }
  .streifen {
    position: absolute;
    top: 0;
    bottom: 0;
    width: 40%;
    max-width: calc(100% - var(--links, 0%));
    background: linear-gradient(90deg, transparent, color-mix(in srgb, var(--taste) 55%, transparent), transparent);
    animation: wandern 1.4s ease-in-out infinite;
  }
  @keyframes wandern {
    0% {
      transform: translateX(-60%);
      opacity: 0.2;
    }
    50% {
      opacity: 1;
    }
    100% {
      transform: translateX(120%);
      opacity: 0.2;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .streifen {
      animation: none;
      opacity: 0.6;
    }
    .fuellung {
      transition: none;
    }
  }
</style>
