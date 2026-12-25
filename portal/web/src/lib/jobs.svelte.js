// Background jobs: the dialog with the live log and the running counter.
import { api } from './api.js';

export const jobView = $state({ open: false, id: '', title: '' });
export const jobsState = $state({ running: 0, list: [] });

let timer = 0;
export async function refreshJobs() {
  try {
    const d = await api('/api/jobs');
    jobsState.list = d.jobs;
    jobsState.running = d.jobs.filter((j) => j.state === 'running').length;
  } catch {}
  // while something runs, keep the progress badges live (every 2 s, only when the tab is visible)
  if (jobsState.running > 0 && !timer) {
    timer = setInterval(() => {
      if (document.visibilityState === 'visible') refreshJobs();
      if (jobsState.running === 0) {
        clearInterval(timer);
        timer = 0;
      }
    }, 2000);
  } else if (jobsState.running === 0 && timer) {
    clearInterval(timer);
    timer = 0;
  }
}

// The newest running job (or one that ended in the last minute) that works on this app
// (compose project = catalogue id; the apps list uses "katalog-<id>").
export function jobFuerApp(id) {
  const k = String(id || '').replace(/^katalog-/, '');
  const jetzt = Date.now() / 1000;
  return (
    jobsState.list
      .filter((j) => j.project === k && (j.state === 'running' || (j.ended && jetzt - j.ended < 60 && j.state !== 'running')))
      .sort((a, b) => b.started - a.started)[0] || null
  );
}

// Opens the live log of a job returned by an action ({job: id}).
export function openJob(ref, title) {
  if (!ref?.job) return;
  jobView.id = ref.job;
  jobView.title = title || '';
  jobView.open = true;
  refreshJobs();
}
