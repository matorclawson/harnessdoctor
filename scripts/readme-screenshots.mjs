// Captures the README pictures from a demo instance. Start one with made-up data,
// in a new directory so that nothing stored by an earlier run is shown:
//   bin/harnessdoctor -demo -data "$(mktemp -d)" -listen 127.0.0.1:8899
// then:
//   DOCTOR_URL=http://127.0.0.1:8899 SCREENSHOT_DIR=docs/img node scripts/readme-screenshots.mjs
// It refuses a live instance, so real session names cannot end up in a picture.
import { createRequire } from 'node:module';
import { join } from 'node:path';
const require = createRequire(import.meta.url);
const { chromium } = require(process.env.PLAYWRIGHT_PACKAGE || 'playwright');

const origin = new URL(process.env.DOCTOR_URL || 'http://127.0.0.1:8812').origin;
const out = process.env.SCREENSHOT_DIR || 'docs/img';
const health = await (await fetch(origin + '/api/health')).json();
if (health.demo !== true) throw Error('refusing to capture: this instance is not the demo');

// A headless Mac without a display can lose the browser to its GPU process.
// CHROME_ARGS adds flags, and SCALE changes the pixel density (default 2).
const options = { args: ['--no-sandbox', '--disable-gpu', ...(process.env.CHROME_ARGS || '').split(' ').filter(Boolean)] };
const scale = Number(process.env.SCALE || 2);
if (process.env.CHROME_BIN) options.executablePath = process.env.CHROME_BIN;
// A browser for each color scheme: on a headless Mac, one that has closed a
// context can disconnect when it opens the next. SCHEMES limits the run.
const errors = [];
for (const scheme of (process.env.SCHEMES || 'light dark').split(' ')) {
  const browser = await chromium.launch(options);
  console.log(scheme + ': browser ' + browser.version());
  try {
    const context = await browser.newContext({ viewport: { width: 1280, height: 860 }, deviceScaleFactor: scale, colorScheme: scheme, timezoneId: 'UTC', locale: 'en-US' });
    const page = await context.newPage();
    page.on('pageerror', e => errors.push(e.message));
    const shot = async name => {
      await page.evaluate(() => document.fonts.ready);
      await page.screenshot({ path: join(out, `${name}-${scheme}.png`) });
      console.log('captured ' + name + '-' + scheme);
    };
    await page.goto(origin + '/sessions');
    await page.getByText('24 sessions', { exact: true }).waitFor();
    await shot('sessions');
    await page.goto(origin + '/sessions?status=attention');
    await page.locator('tbody tr').first().waitFor();
    await shot('attention');
    await page.goto(origin + '/sessions');
    await page.getByRole('link', { name: /Context heavy/ }).last().click();
    await page.getByRole('heading', { name: /% of the context window is in use/ }).waitFor();
    await shot('session');
    await page.goto(origin + '/repositories');
    await page.locator('.repo-item').first().click();
    await page.getByRole('heading', { name: 'GitHub activity' }).waitFor();
    await shot('repository');
    if (scheme === 'light') {
      await page.setViewportSize({ width: 390, height: 844 });
      await page.goto(origin + '/sessions');
      await page.getByText('24 sessions', { exact: true }).waitFor();
      await shot('phone');
    }
  } finally {
    await browser.close();
  }
}
if (errors.length) throw Error(errors.join(','));
console.log('PASS README screenshots in ' + out);
