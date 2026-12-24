// Captures every screen for a design review, at desktop and phone widths, light
// and dark, and writes what it can measure about each. It reads a demo instance:
//   bin/harnessdoctor -demo -data "$(mktemp -d)" -listen 127.0.0.1:8899
//   DOCTOR_URL=http://127.0.0.1:8899 SCREENSHOT_DIR=shots node scripts/ui-review.mjs
// With SERVER_URL set to an unclaimed server it also takes the pages shown before
// anyone signs in. It never signs in, so the owner's pages of a server are not taken.
import { createRequire } from 'node:module';
import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
const require = createRequire(import.meta.url);
const { chromium } = require(process.env.PLAYWRIGHT_PACKAGE || 'playwright');

const origin = new URL(process.env.DOCTOR_URL || 'http://127.0.0.1:8812').origin;
const server = process.env.SERVER_URL && new URL(process.env.SERVER_URL).origin;
const out = process.env.SCREENSHOT_DIR || 'shots';
const health = await (await fetch(origin + '/api/health')).json();
if (health.demo !== true) throw Error('refusing to capture: this instance is not the demo');
mkdirSync(out, { recursive: true });

const sessions = (await (await fetch(origin + '/api/sessions')).json()).sessions;
const one = new Map();
for (const s of sessions) if (!one.has(s.State)) one.set(s.State, s.ID);
const session = id => '/sessions/' + encodeURIComponent(id);
const repos = (await (await fetch(origin + '/api/repositories')).json()).Repos;
const repo = repos.find(r => r.Trees?.length);
const encoded = repo.ID.split('/').map(encodeURIComponent).join('/');
const repository = '/repositories/' + encoded;
const worktree = repository + '/worktrees/' + encodeURIComponent(repo.Trees[0].ID);

// Every screen: a name, where it is, and what to do before it is taken.
const screens = [
  ['sessions', '/sessions'],
  ...['attention', 'working', 'idle-ok', 'unknown', 'stopped', 'offline'].map(t => ['sessions-tab-' + t, '/sessions?status=' + t]),
  ['sessions-search', '/sessions?q=claude'],
  ['sessions-no-match', '/sessions?q=no-such-seat'],
  ['sessions-connection-lost', '/sessions', { block: '**/api/watch*' }],
  ...[...one].map(([state, id]) => ['session-' + state, session(id)]),
  ['session-unknown-id', '/sessions/no-such-seat'],
  ['repositories', '/repositories'],
  ['repositories-row-open', '/repositories', { click: '.repotable button.expand' }],
  ['repository', '/repositories', { click: '.repotable button.expand', then: 'a:has-text("Repository page")' }],
  ['worktree', worktree],
  ['settings-general', '/settings?tab=general'],
  ['settings-updates', '/settings?tab=updates'],
  ['start', '/start'],
  ['not-found', '/no-such-page'],
  ['navigation-open', '/sessions', { click: '[aria-label="Open navigation"]', only: 390, viewport: true }],
  // What a screen holds folded away.
  ['session-evidence-open', session([...one.values()][0]), { unfold: true }],
  ['repository-unfolded', repository, { unfold: true }],
  ['repositories-without-sessions', '/repositories', { click: 'text=/no session works in/' }],
];
const signedOut = [
  ['server-sign-in', '/login'],
  ['server-sign-in-code', '/login?method=code'],
  ['server-setup', '/setup'],
];

// What can be counted rather than judged. Run in the page.
const measure = () => {
  const seen = e => { const r = e.getBoundingClientRect(), s = getComputedStyle(e); return r.width > 0 && r.height > 0 && s.visibility !== 'hidden'; };
  const all = [...document.querySelectorAll('body *')].filter(seen);
  const name = e => (e.tagName.toLowerCase() + (e.className && typeof e.className === 'string' ? '.' + e.className.trim().split(/\s+/).join('.') : '') + ' ' + (e.textContent || '').trim().slice(0, 40)).trim();
  const own = e => [...e.childNodes].some(n => n.nodeType === 3 && n.textContent.trim());
  const headings = all.filter(e => /^H[1-3]$/.test(e.tagName)).map(e => e.textContent.trim());
  const controls = all.filter(e => e.matches('button, input:not([type=hidden]), select, a.action'));
  return {
    height: document.documentElement.scrollHeight,
    overflowsSideways: document.documentElement.scrollWidth > innerWidth,
    pastRightEdge: all.filter(e => e.getBoundingClientRect().right > innerWidth + 1 && !e.closest('.tablewrap, .tabs, aside')).slice(0, 5).map(name),
    clippedText: all.filter(e => own(e) && e.scrollWidth > e.clientWidth + 1 && getComputedStyle(e).overflow !== 'visible').slice(0, 8).map(name),
    textUnder12px: all.filter(e => own(e) && parseFloat(getComputedStyle(e).fontSize) < 12).length,
    fontSizes: [...new Set(all.filter(own).map(e => getComputedStyle(e).fontSize))].sort((a, b) => parseFloat(a) - parseFloat(b)),
    controlHeights: [...new Set(controls.map(e => Math.round(e.getBoundingClientRect().height)))].sort((a, b) => a - b),
    smallTargets: controls.concat(all.filter(e => e.matches('a'))).filter(e => e.getBoundingClientRect().height < 24).length,
    repeatedHeadings: headings.filter((h, i) => headings.indexOf(h) !== i),
  };
};

const report = [], errors = [];
let number = 0;
for (const [base, list] of [[origin, screens], ...(server ? [[server, signedOut]] : [])]) {
  for (const [name, path, act = {}] of list) {
    number += 1;
    for (const width of [1440, 390]) {
      if (act.only && act.only !== width) continue;
      for (const scheme of ['light', 'dark']) {
        const browser = await chromium.launch({ args: ['--disable-gpu'], executablePath: process.env.CHROME_BIN || undefined });
        try {
          const page = await browser.newPage({ viewport: { width, height: width === 390 ? 844 : 900 }, colorScheme: scheme, timezoneId: 'UTC', locale: 'en-US' });
          page.on('pageerror', e => errors.push(name + ': ' + e.message));
          if (act.block) await page.route(act.block, r => r.abort());
          const response = await page.goto(base + path);
          await page.waitForTimeout(700);
          if (response.status() === 503) throw Error('the web UI is not built: run make web');
          for (const selector of [act.click, act.then].filter(Boolean)) {
            await page.locator(selector).first().click({ timeout: 5000 });
            await page.waitForTimeout(500);
          }
          if (act.unfold) await page.evaluate(() => document.querySelectorAll('details').forEach(d => { d.open = true; }));
          await page.evaluate(() => document.fonts.ready);
          const file = `${String(number).padStart(2, '0')}-${name}-${width}-${scheme}.png`;
          await page.screenshot({ path: join(out, file), fullPage: !act.viewport });
          report.push({ file, screen: name, path, width, scheme, status: response.status(), ...(await page.evaluate(measure)) });
        } catch (e) {
          errors.push(`${name} ${width} ${scheme}: ${e.message.split('\n')[0]}`);
        } finally {
          await browser.close();
        }
      }
    }
    console.log(number, name);
  }
}
writeFileSync(join(out, 'measurements.json'), JSON.stringify(report, null, 1));
if (errors.length) console.log('PROBLEMS\n' + errors.join('\n'));
console.log(`${report.length} pictures of ${number} screens in ${out}`);
