// Takes the documentation screenshots from the demo mode (`nasportal --mock`), which has fixed
// invented data (no real host names, addresses or keys).
//
//   PLAYWRIGHT_CORE=/path/to/node_modules/playwright-core CHROME=/path/to/chrome-headless-shell \
//     node tools/screenshots/screenshots.mjs [--out docs/bilder] [--langs de,en] [--themes dark,light] [--only /files]
//
// Starts its own demo server on 127.0.0.1:5090 (build/nasportal must exist: make build).
import { createRequire } from 'node:module';
import { spawn } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';

const arg = (n, d) => { const i = process.argv.indexOf('--' + n); return i > 0 ? process.argv[i + 1] : d; };
const out = path.resolve(arg('out', 'docs/bilder'));
const langs = arg('langs', 'de,en').split(',');
const themes = arg('themes', 'dark,light').split(',');
const only = arg('only', '') ? arg('only').split(',') : null;
const PORT = 5090, BASE = `http://127.0.0.1:${PORT}`;
const req = createRequire(process.env.PLAYWRIGHT_CORE + '/');
const { chromium } = req(process.env.PLAYWRIGHT_CORE);

const ROUTES = ['/', '/files', '/shares', '/snapshots', '/storage', '/apps', '/containers', '/vms', '/catalog', '/backup', '/protection',
  '/cloud-sync', '/client-backup', '/tenants', '/users', '/hosting', '/gateway', '/sign-in-service', '/account', '/network',
  '/system', '/hardware', '/energy', '/memory', '/resources', '/update-history', '/tasks', '/appearance', '/notifications', '/processes',
  '/logs', '/assistants', '/certificates', '/ports', '/mail', '/firewall', '/backup-partner', '/phone-vpn', '/help'];

// the demo server keeps the desktop settings (theme, language, windows) of the last session, so every
// combination gets a fresh server
let srv;
const stop = () => srv?.kill();
process.on('exit', stop);
async function fresh() {
  stop();
  srv = spawn('build/nasportal', ['--mock', '--https', 'off', '--http', `127.0.0.1:${PORT}`], { stdio: 'ignore' });
  for (let i = 0; i < 50; i++) { try { if ((await fetch(BASE + '/api/meta')).ok) return; } catch {} await new Promise((r) => setTimeout(r, 200)); }
}

const browser = await chromium.launch({ executablePath: process.env.CHROME, args: ['--no-sandbox'] });
let n = 0;
for (const lang of langs) for (const theme of themes) {
  await fresh();
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 1.5, locale: lang });
  await ctx.addInitScript(([l, t]) => { localStorage.setItem('nasportal.lang', l); localStorage.setItem('nasportal.theme', t); }, [lang, theme]);
  const page = await ctx.newPage();
  await page.goto(BASE + '/');
  await page.locator('input[autocomplete="username"], input[type=text]').first().fill('admin');
  await page.locator('input[type=password]').first().fill('admin');
  await page.keyboard.press('Enter');
  await page.waitForTimeout(2500);
  for (const r of ROUTES) {
    if (only && !only.includes(r)) continue;
    await page.goto(BASE + r);
    await page.waitForTimeout(2200);
    // keep only the window of this page (the first start also opens the initial setup)
    await page.evaluate((keep) => {
      const w = [...document.querySelectorAll('.fenster')];
      w.sort((a, b) => (+getComputedStyle(b).zIndex || 0) - (+getComputedStyle(a).zIndex || 0));
      w.slice(keep ? 1 : 0).forEach((x) => x.querySelector('.knopf.zu')?.click());
    }, r !== '/');
    await page.waitForTimeout(500);
    // optional privacy guard: PRIVACY_RE="word1|word2" warns when the demo shows such text
    if (process.env.PRIVACY_RE) {
      const hit = (await page.evaluate(() => document.body.innerText)).match(new RegExp(process.env.PRIVACY_RE, 'i'));
      if (hit) console.warn('PRIVACY HIT', lang, theme, r, hit[0]);
    }
    const dir = path.join(out, lang, theme);
    fs.mkdirSync(dir, { recursive: true });
    const name = (r === '/' ? 'dashboard' : r.slice(1).replaceAll('/', '-')) + '.png';
    await page.screenshot({ path: path.join(dir, name) });
    n++;
  }
  await ctx.close();
}
await browser.close();
stop();
console.log(n, 'screenshots in', out);
