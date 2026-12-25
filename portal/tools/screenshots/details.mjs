// Detail and dialog screenshots from the demo mode (`nasportal --mock`), complementing screenshots.mjs.
//
//   PLAYWRIGHT_CORE=... CHROME=... node tools/screenshots/details.mjs [--out docs/bilder] [--langs de,en] [--themes dark,light]
//
// Output: docs/bilder/<lang>/<theme>/detail-<name>.png (convert with zu-webp.py afterwards).
import { createRequire } from 'node:module';
import { spawn } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';

const arg = (n, d) => { const i = process.argv.indexOf('--' + n); return i > 0 ? process.argv[i + 1] : d; };
const out = path.resolve(arg('out', 'docs/bilder'));
const langs = arg('langs', 'de,en').split(',');
const themes = arg('themes', 'dark,light').split(',');
const PORT = 5091, BASE = `http://127.0.0.1:${PORT}`;
const req = createRequire(process.env.PLAYWRIGHT_CORE + '/');
const { chromium } = req(process.env.PLAYWRIGHT_CORE);

// labels per language (taken from the UI texts)
const L = {
  de: { haos: 'Home-Assistant-VM anlegen', haosStart: 'Anlegen und starten', neu: 'Neuer Agent', tabs: { auth: 'Anmeldung', folders: 'Ordner', rights: 'Rechte', conn: 'Verbindungen', behav: 'Verhalten' }, start: 'Speichern und starten', install: 'Installieren', mehr: 'Mehr erfahren', close: 'Schließen' },
  en: { haos: 'Create Home Assistant VM', haosStart: 'Create and start', neu: 'New agent', tabs: { auth: 'Sign-in', folders: 'Folders', rights: 'Rights', conn: 'Connections', behav: 'Behaviour' }, start: 'Save and start', install: 'Install', mehr: 'Read more', close: 'Close' },
};

let srv;
const stop = () => srv?.kill();
process.on('exit', stop);
async function fresh() {
  stop();
  srv = spawn('build/nasportal', ['--mock', '--https', 'off', '--http', `127.0.0.1:${PORT}`], { stdio: 'ignore' });
  for (let i = 0; i < 50; i++) { try { if ((await fetch(BASE + '/api/meta')).ok) return; } catch {} await new Promise((r) => setTimeout(r, 200)); }
}
const closeOthers = (page) => page.evaluate(() => {
  const w = [...document.querySelectorAll('.fenster')];
  w.sort((a, b) => (+getComputedStyle(b).zIndex || 0) - (+getComputedStyle(a).zIndex || 0));
  w.slice(1).forEach((x) => x.querySelector('.knopf.zu')?.click());
});

const browser = await chromium.launch({ executablePath: process.env.CHROME, args: ['--no-sandbox'] });
let n = 0;
for (const lang of langs) for (const theme of themes) {
  await fresh();
  const l = L[lang];
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 1.5, locale: lang });
  await ctx.addInitScript(([a, b]) => { localStorage.setItem('nasportal.lang', a); localStorage.setItem('nasportal.theme', b); }, [lang, theme]);
  const page = await ctx.newPage();
  const dir = path.join(out, lang, theme);
  fs.mkdirSync(dir, { recursive: true });
  const shot = async (name) => { await page.waitForTimeout(600); await page.screenshot({ path: path.join(dir, `detail-${name}.png`) }); n++; };
  const tryClick = async (loc) => { try { await loc.first().click({ timeout: 4000 }); await page.waitForTimeout(500); return true; } catch (e) { console.warn('click failed:', lang, theme, String(loc), e.message.split('\n')[0]); return false; } };

  await page.goto(BASE + '/');
  await page.locator('input[autocomplete="username"], input[type=text]').first().fill('admin');
  await page.locator('input[type=password]').first().fill('admin');
  await page.keyboard.press('Enter');
  await page.waitForTimeout(2500);

  // vms: Home Assistant OS assistant, then its job
  await page.goto(BASE + '/vms'); await page.waitForTimeout(2200); await closeOthers(page); await page.waitForTimeout(400);
  if (await tryClick(page.getByRole('button', { name: l.haos }))) {
    await shot('vm-haos');
    if (await tryClick(page.getByRole('button', { name: l.haosStart }))) { await page.waitForTimeout(3500); await shot('vm-haos-laeuft'); await page.keyboard.press('Escape'); }
  }

  // catalog: details of an app
  await page.goto(BASE + '/catalog'); await page.waitForTimeout(2200); await closeOthers(page); await page.waitForTimeout(400);
  if (await tryClick(page.getByRole('button', { name: l.install }))) { await page.waitForTimeout(800); await shot('katalog-installieren'); }
  await page.keyboard.press('Escape'); await page.waitForTimeout(600);
  if (await tryClick(page.getByRole('button', { name: l.mehr }))) await shot('katalog-mehr');

  await ctx.close();
}
await browser.close();
stop();
console.log(n, 'detail screenshots in', out);
