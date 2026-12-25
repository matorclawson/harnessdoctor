// A crowded, made-up fleet for looking at the web app: serves the built pages
// (web/out) with 1,040 sessions and 90 repositories held in memory. It reads and
// writes nothing else, so no monitor, account or repository is touched.
//
//   make web && node scripts/seed-stress-fixtures.mjs [port]
//
// The data is the same on every run; only its times are counted from the start.
import {createServer} from 'node:http';
import {createHash} from 'node:crypto';
import {readFile} from 'node:fs/promises';
import {fileURLToPath} from 'node:url';
import {dirname, extname, join, resolve, sep} from 'node:path';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..', 'web', 'out');
const port = Number(process.argv[2] || 8899);
const base = Math.floor(Date.now() / 1000);

let state = 2;
const rand = n => { // mulberry32
  state = (state + 0x6d2b79f5) | 0;
  let t = Math.imul(state ^ (state >>> 15), 1 | state);
  t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
  return Math.floor(((t ^ (t >>> 14)) >>> 0) / 4294967296 * n);
};
const sha = s => createHash('sha256').update(s).digest('hex').slice(0, 40);
const iso = at => new Date(at * 1000).toISOString();
const hex = n => n.toString(16).padStart(24, '0');

const words = 'api billing search index auth queue worker report export import cache mail sync build deploy migrate parser upload image schema audit ledger invoice tenant webhook'.split(' ');
const word = () => words[rand(words.length)];
const odd = ['Evaluación-de-rendimiento', 'Münster-Zahlungsabgleich', '日本語ドキュメント更新', 'naïve-café-façade', 'r2', 'ui', 'qa3'];
function name(i) {
  if (i % 97 === 0) return 'averylongunbrokenidentifier'.repeat(5).slice(0, 130) + '-' + i;
  if (i % 53 === 0) return `very long session name that describes the whole task: ${word()} ${word()} ${word()} ${word()} for the ${word()} team, part ${i}`;
  if (i % 41 === 0) return `${odd[Math.floor(i / 41) % odd.length]}-${i}`;
  if (i % 29 === 0) return 's' + i;
  return `${word()}-${word()}-${i}`;
}

const states = [['working', 'turn.progress'], ['working', 'turn.progress'], ['working', 'turn.progress'], ['idle-ok', 'prompt.ready'], ['idle-ok', 'prompt.ready'],
  ['stale', 'mail.unanswered'], ['waiting-for-approval', 'permission.dialog'], ['context-heavy', 'context.threshold'], ['auth-required', 'auth.prompt'],
  ['quota-exhausted', 'quota.banner'], ['looping', 'progress.unchanged'], ['unknown', 'screen.unrecognized'], ['gone', 'process.exited'], ['offline', 'collector.silent'], ['no-runner', 'runner.missing']];
const clis = ['Claude Code', 'Codex', 'Antigravity', 'Gemini', 'my-own-runner'];
const hosts = ['lab-mini', 'build-01.internal.example', 'eng-uk'];
const models = ['claude-opus-5-5', 'gpt-6-codex', 'gemini-4-pro', '', 'a-model-with-a-remarkably-long-name-2026-12-preview'];

const sessions = [], details = new Map();
for (let i = 0; i < 1040; i++) {
  const id = name(i), last = states[rand(states.length)], age = rand(6 * 86400);
  const history = [], points = [];
  let row, since = 0, was = '';
  for (let j = 0; j < 6; j++) {
    const at = base - age - (5 - j) * 420;
    const [now, rule] = j === 5 ? last : ['working', 'turn.progress'];
    let tokens = 9000 + rand(60000) + j * 4000;
    if (now === 'context-heavy') tokens = 188000;
    let mail = {Unread: 0, Pending: 0, Oldest: 0};
    if (j === 5 && i % 7 === 0) mail = {Unread: rand(40), Pending: rand(9), Oldest: base - 7200};
    if (j === 5 && i % 11 === 0) mail = null;
    if (now !== was) [since, was] = [at, now];
    const hash = hex(i * 31 + j);
    row = {ID: id, CLI: clis[i % clis.length], Host: hosts[i % hosts.length], State: now, Rule: rule, Hash: hash, Since: since, Activity: at, At: at, Window: 200000,
      Usage: {At: at, Tokens: tokens, Model: models[i % models.length], Effort: ['high', 'medium', ''][i % 3], ModelAt: at}, Mail: mail};
    row.FlagSource = rule === 'process.exited' || rule === 'runner.missing' ? 'process table' : rule === 'progress.unchanged' ? 'screen and transcript' : rule === 'mail.unanswered' ? 'mail counts' : rule === 'collector.silent' ? 'collector' : 'screen';
    row.FlagAt = at;
    history.push({At: at, State: now, Rule: rule, Hash: hash});
    points.push({At: at, Tokens: tokens});
  }
  sessions.push(row);
  details.set(id, {Session: row, History: history, Points: points});
}

const repos = [], changes = [];
for (let i = 0; i < 90; i++) {
  let slug = `${['acme', 'globex', 'a-rather-long-organisation-name'][i % 3]}/${words[i % words.length]}-${words[(i * 7 + 3) % words.length]}-${i}`;
  if (i === 4) slug = 'acme/Zahlungsabgleich-für-Münster';
  if (i === 9) slug = 'globex/' + 'monorepo-'.repeat(12) + 'end';
  const count = i % 23 === 5 ? 0 : 100 + rand(40);
  const branches = [];
  for (let j = 0; j < count; j++) {
    const branch = j % 31 === 0 ? `release-preparation-and-hardening/long-running/${'segment-'.repeat(11)}/${j}` : `feature/${word()}-${word()}-${j}`;
    branches.push({Name: branch, Merged: j % 3 !== 0, Unpushed: rand(3) * rand(5)});
  }
  const trees = [], owners = [];
  let head = {SHA: '', At: 0};
  const worktrees = i % 13 === 0 ? 30 : rand(6);
  for (let j = 0; j < worktrees; j++) {
    const dirty = rand(14), branch = branches[j]?.Name || 'main', seat = sessions[(i * 11 + j) % sessions.length].ID;
    const commit = {SHA: sha(slug + branch), At: base - rand(900000)};
    trees.push({ID: sha(`${slug}/${j}`).slice(0, 20), Branch: branch, RemoteBranch: branch, Commit: commit, Sessions: [seat], Dirty: dirty,
      Changes: {Source: Math.floor(dirty / 2), Tests: dirty - Math.floor(dirty / 2)}, Host: hosts[i % 3], Path: `~/code/${slug}/worktrees/${j}`});
    if (!owners.includes(seat)) owners.push(seat);
    if (commit.At > head.At) head = commit;
  }
  const repo = {ID: slug, Name: slug, Slug: slug, Base: 'origin/main', ScannedAt: base - i * 40, GitHubStatus: 'Current', Hosts: [hosts[i % 3], hosts[(i + 1) % 3]],
    Branches: branches.slice(0, 16), Truncated: branches.length > 16, Trees: trees, LocalHead: head, Owners: owners, Worked: owners,
    Summary: {Worktrees: trees.length, Branches: count, Merged: branches.filter(b => b.Merged).length, Pushed: branches.filter(b => !b.Merged && !b.Unpushed).length,
      Unpushed: branches.filter(b => !b.Merged && b.Unpushed).length, Uncounted: 0, LastCommit: head.At, Copies: 1}};
  if (count > 0 && i % 17 !== 3) {
    const open = rand(30), merged = rand(400), made = base - 7200;
    repo.Remote = {At: base - 300, Branches: count, Open: open, Merged: merged, Total: open + merged, PushedAt: base - rand(500000), LastMerge: base - rand(500000),
      DefaultBranch: 'main', Commit: {SHA: sha(slug), At: base - 2700}, Sample: 30, MedianHours: rand(90) + 0.2, P90Hours: 100 + rand(600),
      Latest: {Number: 1000 + i, State: 'OPEN', CreatedAt: iso(made), UpdatedAt: iso(base - 900)},
      OldestOpen: {Number: 3 + i, State: 'OPEN', CreatedAt: iso(base - (i + 1) * 90000), UpdatedAt: iso(base - 900)},
      BranchPR: Object.fromEntries(branches.slice(0, open).map((b, j) => [b.Name, {Number: 1000 + i - j, State: 'OPEN', CreatedAt: iso(made), UpdatedAt: iso(made)}]))};
  }
  if (i % 19 === 7) repo.Failed = 'timeout';
  else if (i % 29 === 11) repo.Retired = 'globex/its-replacement';
  repos.push(repo);
}
for (let i = 0; i < 1200; i++) {
  const r = repos[i % repos.length];
  changes.push({At: base - i * 45, Repo: r.Name, RepoID: r.ID, Detail: `Branch ${words[i % words.length]}-${i} pushed`});
}
const unmapped = sessions.slice(900, 960).map(s => s.ID);
const board = {At: base, Version: 1, Repos: repos, History: changes, Unmapped: unmapped, Why: Object.fromEntries(unmapped.map(id => [id, 'not-a-checkout']))};
const health = {conflicts: null, demo: true, recovery: '', release: '', split: false, stale: null, upgraded: '', version: 'fixture'};
const cursor = sessions.length * 6;

// What the server puts into each built page: the same fields the monitor sends.
function page(path) {
  const data = {route: '', tree: '', repo: '', title: 'Sessions', sessions, cursor, detail: null, repos: board, health};
  const parts = path.split('/').slice(1).map(p => decodeURIComponent(p));
  const id = p => p === '~.' || p === '~..' ? p.slice(1) : p;
  if (path === '/' || path === '/sessions') return ['sessions', data];
  if (['/repositories', '/start', '/settings'].includes(path)) {
    const title = {repositories: 'Repositories', start: 'Get started', settings: 'Settings'}[parts[0]];
    return [parts[0], {...data, route: parts[0], title}];
  }
  if (parts[0] === 'sessions' && parts.length === 2) {
    const detail = details.get(id(parts[1]));
    return detail && ['session-detail', {...data, route: 'session/' + detail.Session.ID, title: detail.Session.ID, detail}];
  }
  if (parts[0] === 'repositories') {
    const at = parts.length > 3 && parts.at(-2) === 'worktrees' ? parts.length - 2 : parts.length;
    const repo = repos.find(r => r.ID === parts.slice(1, at).map(id).join('/'));
    const tree = at < parts.length ? repo?.Trees.find(t => t.ID === id(parts.at(-1))) : null;
    if (!repo || tree === undefined) return null;
    return tree ? ['worktree-detail', {...data, route: 'worktree', repo: repo.ID, tree: tree.ID, title: tree.Branch}]
      : ['repository-detail', {...data, route: 'repository/' + repo.ID, repo: repo.ID, title: repo.Name}];
  }
  return null;
}

const types = {'.css': 'text/css', '.js': 'text/javascript', '.svg': 'image/svg+xml', '.webp': 'image/webp', '.png': 'image/png', '.woff2': 'font/woff2'};
const server = createServer(async (req, res) => {
  const send = (status, type, body) => { res.writeHead(status, {'content-type': type, 'cache-control': 'no-store'}); res.end(body); };
  const json = value => send(200, 'application/json', JSON.stringify(value));
  // A request held open, as the monitor holds one with nothing new to say.
  const later = value => { const t = setTimeout(() => json(value), 25000); res.on('close', () => clearTimeout(t)); };
  try {
    const url = new URL(req.url, 'http://fixture');
    const path = url.pathname;
    if (req.method !== 'GET' && req.method !== 'HEAD') return send(405, 'text/plain', 'read only');
    if (path === '/api/sessions') return json({cursor, sessions});
    if (path.startsWith('/api/sessions/')) {
      const detail = details.get(decodeURIComponent(path.slice('/api/sessions/'.length)));
      return detail ? json(detail) : send(404, 'text/plain', 'no such session');
    }
    if (path === '/api/watch') return later({cursor, changes: []});
    if (path === '/api/repositories') return url.searchParams.has('after') ? later(board) : json(board);
    if (path === '/api/health') return json(health);
    const found = page(path);
    if (found) {
      const [kind, data] = found;
      const shell = await readFile(join(root, kind, 'index.html'), 'utf8');
      // `<` is escaped so that nothing in the data can close the script.
      const inert = `<script type="application/json" id="hd-data">${JSON.stringify(data).replaceAll('<', '\\u003c')}</script>`;
      return send(200, 'text/html; charset=utf-8', shell.replace('<!--HD_DOCUMENT-->', () => inert));
    }
    const file = join(root, decodeURIComponent(path));
    if (!file.startsWith(root + sep) || !types[extname(file)]) return send(404, 'text/plain', '404 page not found');
    send(200, types[extname(file)], await readFile(file));
  } catch (error) {
    send(error.code === 'ENOENT' ? 404 : 500, 'text/plain', error.code === 'ENOENT' ? '404 page not found' : 'fixture error: ' + error.message);
  }
});
server.listen(port, '127.0.0.1', () => console.log(`stress fixture: http://127.0.0.1:${server.address().port}/sessions (${sessions.length} sessions, ${repos.length} repositories)`));
