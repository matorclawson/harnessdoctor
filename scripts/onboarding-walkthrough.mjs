// Onboarding walkthrough in a real browser, driven like a person. Build host only.
//
//   ./run server -data "$(mktemp -d)" -owner-secret-file KEY      # fresh, unclaimed
//   KEY=KEY BINARY=$PWD/bin/harnessdoctor SCREENSHOT_DIR=shots node scripts/onboarding-walkthrough.mjs
//
// Needs Playwright, Chromium and tmux; it checks them first. The browser is only clicked and typed
// into; the terminals are the real CLI. It prints clicks and pastes per flow.
import { createRequire } from 'node:module';
import { spawn, execFileSync } from 'node:child_process';
import { accessSync, mkdtempSync, mkdirSync } from 'node:fs';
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
  return { PATH: process.env.PATH, HOME: home, USER: 'walkthrough', HARNESSDOCTOR_CONFIG_DIR: join(home, 'config'), TMUX_TMPDIR: home };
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
  await page.waitForURL('**/sessions', { timeout: 15000 });
  end();

  // 2. Add an owner CLI. 3. Add a collector.
  async function add(flow, choice, env, program = binary) {
    begin(flow);
    await page.goto(origin + '/devices');
    await capture(flow + '-devices');
    await click(choice);
    await page.getByText('Waiting for your terminal').waitFor();
    await capture(flow + '-waiting');
    const command = (await page.locator('.command code').first().innerText()).trim().split(/\s+/);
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
  await add('owner-cli', 'My own CLI for signing in', clean());
  await capture('owner-cli-paired');
  end();

  // The collector pair command registers the running sessions and starts the
  // collector. In the foreground mode it stays attached instead of installing a service.
  // Install as a person would, then pair with the installed command. The server
  // must run from a packaged release so that it can serve the download.
  const host = { ...clean(), HARNESSDOCTOR_SERVICE: 'foreground', HARNESSDOCTOR_NO_PATH_PROMPT: '1' };
  delete host.HARNESSDOCTOR_CONFIG_DIR;
  execFileSync('sh', ['-c', `curl -fsSL ${origin}/install.sh | sh -s -- ${origin}`], { env: host });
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
  const collector = await add('collector', 'Collector on a machine that runs sessions', host, installed);
  await collector.read(/Collector running, (\d+ sessions?)/);
  await page.getByText(/sessions? received ✓/).waitFor({ timeout: 90000 });
  await capture('collector-first-data');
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
  collector.child.kill();
  execFileSync('tmux', ['kill-server'], { env: host });

  await page.goto(origin + '/activity');
  await capture('activity');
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
