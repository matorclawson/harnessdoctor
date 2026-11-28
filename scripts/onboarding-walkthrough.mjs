// Onboarding walkthrough in a real browser, driven like a person. Build host only.
//
//   ./run server -data "$(mktemp -d)" -owner-secret-file KEY      # fresh, unclaimed
//   KEY=KEY BINARY=$PWD/bin/harnessdoctor SCREENSHOT_DIR=shots node scripts/onboarding-walkthrough.mjs
//
// Needs Playwright, Chromium and tmux; it checks them first. The browser is only clicked and typed
// into; the terminals are the real CLI. It prints clicks and pastes per flow.
import { createRequire } from 'node:module';
import { spawn, execFileSync } from 'node:child_process';
import { accessSync, mkdtempSync, mkdirSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const require = createRequire(import.meta.url);
// Preflight: say what is missing instead of failing partway with a stack trace.
function need(what, check) {
  try { return check(); } catch { console.error('Preflight failed: ' + what); process.exit(2); }
}
const { chromium } = need('Playwright is not installed (set PLAYWRIGHT_PACKAGE to its path)', () => require(process.env.PLAYWRIGHT_PACKAGE || 'playwright'));
need('tmux is not on PATH', () => execFileSync('tmux', ['-V']));
need('set BINARY to the harnessdoctor binary and KEY to the recovery key file', () => { accessSync(process.env.BINARY); accessSync(process.env.KEY); });
const origin = process.env.DOCTOR_URL || 'http://127.0.0.1:8812';
const binary = process.env.BINARY;
const keyFile = process.env.KEY;
const shots = process.env.SCREENSHOT_DIR || 'shots';
mkdirSync(shots, { recursive: true });

const clean = () => {
  const home = mkdtempSync(join(tmpdir(), 'hd-walk-'));
  // tmux runs what is in a session through SHELL, or the account's own shell.
  // A service account's is often /usr/bin/false, which ends the session at once.
  return { PATH: process.env.PATH, SHELL: '/bin/sh', HOME: home, USER: 'walkthrough', HARNESSDOCTOR_CONFIG_DIR: join(home, 'config'), TMUX_TMPDIR: home };
};
const children = [];
function terminal(args, env, program = binary) {
  const child = spawn(program, args, { env });
  children.push(child);
  let output = '';
  child.stdout.on('data', d => { output += d; });
  child.stderr.on('data', d => { output += d; });
  return {
    child,
    async read(pattern) {
      for (let i = 0; i < 200; i++) {
        const m = output.match(pattern);
        if (m) return m[1] ?? m[0];
        await new Promise(r => setTimeout(r, 100));
      }
      throw Error('terminal never showed ' + pattern + '\n' + output);
    },
    paste(text) { child.stdin.write(text + '\n'); },
    done: new Promise(resolve => child.on('exit', resolve)),
  };
}

const counts = {};
let current;
const begin = name => { current = counts[name] = { clicks: 0, pastesIntoBrowser: 0, pastesIntoTerminal: 0, started: Date.now() }; };
const end = () => { current.seconds = Math.round((Date.now() - current.started) / 1000); delete current.started; };

const browser = await chromium.launch(process.env.CHROME_BIN ? { executablePath: process.env.CHROME_BIN } : {});
const context = await browser.newContext({ viewport: { width: 1440, height: 1000 } });
const page = await context.newPage();
const errors = [];
page.on('pageerror', e => errors.push(e.message));

async function capture(name) {
  for (const width of [1440, 1024, 768, 390]) {
    for (const scheme of ['light', 'dark']) {
      await page.setViewportSize({ width, height: 900 });
      await page.emulateMedia({ colorScheme: scheme });
      // Let the resized page repaint; an immediate shot can repeat stale tiles.
      await page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
      await page.waitForTimeout(200);
      const faults = await page.evaluate(() => {
        const out = [];
        const shown = e => e && getComputedStyle(e).display !== 'none';
        if (!document.querySelector('.shell')) return out;
        if (document.querySelectorAll('header.top').length !== 1) out.push('breadcrumb count');
        if (document.querySelectorAll('.sidefoot').length !== 1) out.push('sidebar footer count');
        if (innerWidth > 800 && shown(document.querySelector('.mobilehead'))) out.push('mobile header at desktop width');
        const steps = [...document.querySelectorAll('.steps li')];
        if (innerWidth >= 1024 && new Set(steps.map(e => e.offsetTop)).size > 1) out.push('stepper wraps');
        // One line of text with its padding is under 40 px.
        if (innerWidth >= 1024 && steps.some(e => e.offsetHeight > 40 || e.scrollWidth > e.clientWidth)) out.push('step label wraps or is clipped');
        return out;
      });
      for (const fault of faults) errors.push(`${fault} on ${name} at ${width}`);
      await page.screenshot({ path: join(shots, `${name}-${width}-${scheme}.png`), fullPage: true });
      if (!await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)) errors.push(`overflow on ${name} at ${width}`);
    }
  }
  await page.setViewportSize({ width: 1440, height: 1000 });
  await page.emulateMedia({ colorScheme: 'light' });
}
const click = async name => { current.clicks++; await page.getByRole('button', { name, exact: true }).click(); };
const webCode = async () => (await page.locator('.bigcode').innerText()).trim();

try {
  // 1. Claim the server.
  begin('claim');
  const claim = terminal(['claim', '--key', keyFile, '--server', origin], clean());
  const link = await claim.read(/(http\S+\/login\?claim=[0-9a-f]+)/);
  current.clicks++; // opening the link
  await page.goto(link);
  await capture('claim-open');
  await click('Show my code');
  await page.locator('.bigcode').waitFor();
  await capture('claim-code');
  current.pastesIntoTerminal++;
  claim.paste(await webCode());
  // The first sign-in offers a username and password.
  await page.getByRole('heading', { name: 'Choose a username and password' }).waitFor({ timeout: 15000 });
  await capture('account-first');
  const password = 'walkthrough ' + Math.random().toString(36).slice(2);
  await page.locator('input[name=username]').fill('owner');
  await page.locator('input[name=password]').fill(password);
  await page.locator('input[name=repeat]').fill(password);
  // With no collector yet, saving it must land on adding one, unprompted.
  await click('Save password');
  await page.waitForURL('**/devices/add/**', { timeout: 15000 });
  await page.getByRole('heading', { name: 'Connect your first machine' }).waitFor();
  await capture('first-run-landing');
  end();

  // finish drives the guided page the browser is already on, with one command.
  async function finish(flow, env, program = binary) {
    await page.getByText('Waiting for your terminal').waitFor();
    await capture(flow + '-waiting');
    const command = (await page.locator('.command code', { hasText: '--slot' }).innerText()).trim().split(/\s+/);
    if (command[0] !== 'harnessdoctor') throw Error('unexpected command ' + command.join(' '));
    current.pastesIntoTerminal++; // the one command
    const cli = terminal(command.slice(1), env, program);
    const code = await cli.read(/Code from your CLI: ([0-9A-Z-]+)/);
    await page.locator('input[name=code]').waitFor();
    await capture(flow + '-connected');
    current.pastesIntoBrowser++;
    await page.locator('input[name=code]').fill(code);
    await click('Check code');
    if (flow === 'owner-cli') {
      await page.getByRole('heading', { name: 'Owner CLI' }).waitFor();
      await capture(flow + '-approve');
      await click('Allow this CLI to sign in browsers');
    }
    await page.locator('.bigcode').waitFor();
    await capture(flow + '-code');
    current.pastesIntoTerminal++;
    cli.paste(await webCode());
    // collector pair keeps running here as the collector itself.
    if (flow !== 'collector' && await cli.done !== 0) throw Error('CLI failed');
    await page.getByRole('heading', { name: 'Paired ✓' }).waitFor({ timeout: 15000 });
    return cli;
  }

  // 2. The first collector, without navigating anywhere by hand. Install as a
  // person would; the server must run from a packaged release to serve it.
  const host = { ...clean(), HARNESSDOCTOR_SERVICE: 'foreground', HARNESSDOCTOR_NO_PATH_PROMPT: '1' };
  delete host.HARNESSDOCTOR_CONFIG_DIR;
  const install = () => execFileSync('sh', ['-c', `{ curl -fsSL ${origin}/install.sh | sh -s -- ${origin}; } 2>&1`], { env: host }).toString();
  const firstInstall = install();
  const installed = join(host.HOME, '.local', 'bin', 'harnessdoctor');
  const repo = join(host.HOME, 'project');
  const git = (...args) => execFileSync('git', ['-C', repo, '-c', 'user.name=walk', '-c', 'user.email=walk@localhost', ...args], { env: host });
  mkdirSync(repo);
  git('init', '-b', 'main');
  git('commit', '--allow-empty', '-m', 'one');
  git('update-ref', 'refs/remotes/origin/main', 'HEAD');
  git('switch', '-c', 'work');
  git('commit', '--allow-empty', '-m', 'two');
  execFileSync('tmux', ['new-session', '-d', '-s', 'walk', '-c', repo], { env: host });
  begin('collector');
  const collector = await finish('collector', host, installed);
  await collector.read(/Collector running, (\d+ sessions?)/);
  await page.getByText(/sessions? received ✓/).waitFor({ timeout: 90000 });
  await capture('collector-first-data');
  // Check code is the only click: nothing was navigated by hand.
  if (current.clicks !== 1) errors.push('first collector took ' + current.clicks + ' clicks, expected 1');
  end();
  // A fresh collector must not report a live session as stopped.
  await page.goto(origin + '/sessions');
  await page.getByText('Session overview').first().waitFor();
  if (await page.getByText('Process stopped').count()) errors.push('a live session is shown as stopped');
  // Same version: the upgrade must find the pairing and change nothing.
  const upgrade = execFileSync(installed, ['upgrade'], { env: host }).toString();
  if (!upgrade.includes('already serving')) errors.push('upgrade: ' + upgrade);
  // Scanning is off until asked for; then the branch question is answered.
  await page.goto(origin + '/repositories');
  await page.getByText('Repository scanning is off').first().waitFor({ timeout: 90000 });
  await capture('repositories-off');
  execFileSync(installed, ['repositories', 'on'], { env: host });
  await page.getByText('2 branches: 1 merged, 0 pushed, 1 unpushed').first().waitFor({ timeout: 200000 });
  await capture('repositories-on');
  // Installing again must say what the existing pairing needs, with real values.
  const secondInstall = install();
  for (const [name, text] of [['installer-first', firstInstall], ['installer-again', secondInstall]]) {
    writeFileSync(join(shots, name + '.txt'), text);
    if (text.includes('https://SERVER')) errors.push(name + ' prints a placeholder');
  }
  if (!secondInstall.includes('existing pairing')) errors.push('reinstall does not mention the pairing');
  collector.child.kill();
  execFileSync('tmux', ['kill-server'], { env: host });
  const terminalFrame = async (name, text) => {
    await page.setContent('<style>:root{color-scheme:light dark}body{margin:0;padding:16px;background:Canvas;color:CanvasText}pre{white-space:pre-wrap;overflow-wrap:anywhere;font:13px/1.6 ui-monospace,monospace}</style><pre></pre>');
    await page.locator('pre').evaluate((e, t) => { e.textContent = t; }, text);
    await capture(name);
  };
  await terminalFrame('installer-first', firstInstall);
  await terminalFrame('installer-again', secondInstall);

  // 3. An owner CLI, added from Devices.
  begin('owner-cli');
  await page.goto(origin + '/devices');
  await capture('owner-cli-devices');
  current.clicks++;
  await page.getByRole('link', { name: 'Add a device', exact: true }).click();
  await capture('add-choose');
  await click('My own CLI for signing in');
  await finish('owner-cli', clean());
  await capture('owner-cli-paired');
  end();

  // 4. A third device whose code from the browser is never used. It expires
  // after ten minutes, so the list can be seen with an expired device.
  // WALK_QUICK=1 skips the wait.
  await page.goto(origin + '/devices/add');
  await click('Collector on a machine that runs sessions');
  await capture('add-collector');
  const words = (await page.locator('.command code', { hasText: '--slot' }).innerText()).trim().split(/\s+/);
  const unfinished = terminal(words.slice(1), clean());
  const half = await unfinished.read(/Code from your CLI: ([0-9A-Z-]+)/);
  await page.locator('input[name=code]').fill(half);
  await click('Check code');
  await page.locator('.bigcode').waitFor();
  unfinished.child.kill();
  if (!process.env.WALK_QUICK) await page.waitForTimeout(605000);
  await page.goto(origin + '/devices');
  if (!process.env.WALK_QUICK) {
    await page.getByText('Show 1 inactive device').click();
    await page.getByText('Expired').waitFor();
  }
  await capture('devices-three');

  await page.goto(origin + '/activity');
  await capture('activity');

  // Sign out, then sign in with the password and come back to the page asked for.
  begin('password');
  await page.goto(origin + '/account');
  await capture('account');
  await click('Sign out');
  await page.locator('input[name=password]').waitFor();
  await capture('sign-in');
  await page.goto(origin + '/devices');
  await page.locator('input[name=username]').fill('owner');
  await page.locator('input[name=password]').fill('not the password');
  await click('Sign in');
  await page.getByText('Wrong username or password.').waitFor();
  await capture('sign-in-wrong');
  await page.locator('input[name=password]').fill(password);
  await click('Sign in');
  await page.waitForURL('**/devices');
  // A session that ends says so. Removing only its cookie stands in for expiry.
  await context.clearCookies({ name: 'hd_owner' });
  await page.goto(origin + '/devices');
  await page.getByText('Your session expired. Sign in again.').waitFor();
  await capture('sign-in-expired');
  await page.getByRole('link', { name: 'Sign in with a code from the CLI' }).click();
  await page.locator('input[name=code]').waitFor();
  await capture('sign-in-code');
  end();
  for (const path of ['/sessions', '/devices']) {
    await page.goto(origin + path);
    await capture(path.slice(1));
  }
  if (errors.length) throw Error(errors.join('\n'));
  console.log(JSON.stringify(counts, null, 2));
  console.log('PASS claim, owner CLI and collector onboarding; screenshots in ' + shots);
} finally {
  for (const child of children) child.kill();
  await browser.close();
}
