// Initial-setup wizard: the API speaks English (steps language, name, timezone,
// mail, restart, certificate, backup, done; statuses open, done, skipped); the
// wizard pages keep their own step names (they are also text keys). These
// helpers translate in both directions.
const STEP = { language: 'sprache', name: 'name', timezone: 'zeitzone', mail: 'mail', restart: 'neustart', certificate: 'zertifikat', backup: 'sicherung', done: 'fertig' };
const STATUS = { open: 'offen', done: 'erledigt', skipped: 'uebersprungen' };
const rev = (o) => Object.fromEntries(Object.entries(o).map(([k, v]) => [v, k]));
const STEP_OUT = rev(STEP);
const STATUS_OUT = rev(STATUS);
export const stepOut = (s) => STEP_OUT[s] || s;
export const statusOut = (s) => STATUS_OUT[s] || s;
export const SETUP_PATH = { sprache: 'language', name: 'name', zeitzone: 'timezone', neustart: 'restart' };

function progressIn(p) {
  if (!p) return p;
  const schritte = {};
  for (const [k, v] of Object.entries(p.steps || {})) schritte[STEP[k] || k] = { ...v, status: STATUS[v.status] || v.status };
  return { ...p, schritte };
}
function valuesIn(v) {
  if (!v) return v;
  const r = v.restart || {};
  return {
    titel: v.title, sprache: v.language, hostname: v.hostname, timezone: v.timezone,
    neustart: { zeit: r.time, present: r.present, quelle: r.source, datei: r.file, automatisch: r.automatic },
  };
}
// GET /api/initial-setup and the POST answers {progress, values, result}
export function setupIn(d) {
  if (!d) return d;
  const out = { ...d };
  if (d.steps) out.schritte = d.steps.map((s) => STEP[s] || s);
  if (d.progress) out.progress = progressIn(d.progress);
  if (d.values) out.werte = valuesIn(d.values);
  return out;
}
