import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { checksOf, inFlight, lastInFlight, recordKind, snapshot } from '../../templates/starters/agentic-engineering/module/scripts/in-flight.mjs';
import { githubOrigin, history } from '../../templates/starters/agentic-engineering/module/scripts/history.mjs';
import { Refused, catFile, graphRead } from '../../templates/starters/agentic-engineering/module/scripts/lib/git.mjs';
import { drift, summarize } from '../../templates/starters/agentic-engineering/module/scripts/drift.mjs';
import { show } from '../../templates/starters/agentic-engineering/module/scripts/show.mjs';
import { setupGaps, status } from '../../templates/starters/agentic-engineering/module/scripts/status.mjs';

// Hermetic Git, and no gh on PATH so pull-request reads degrade instead of reaching the network.
// On Windows, Git's cmd folder holds git.exe and no gh or rzm.
const windows = process.platform === 'win32';
const gitPath = execFileSync(windows ? 'where' : 'sh', windows ? ['git'] : ['-c', 'command -v git']).toString().split(/\r?\n/)[0].trim();
const bin = mkdtempSync(join(tmpdir(), 'ae-bin-'));
if (!windows) symlinkSync(gitPath, join(bin, 'git'));
process.env.PATH = windows ? dirname(gitPath) : bin;
const shellStubs = windows && 'the fake gh and rzm are shell scripts';
process.env.GIT_CONFIG_GLOBAL = '/dev/null';
process.env.GIT_CONFIG_NOSYSTEM = '1';
process.on('exit', () => rmSync(bin, { recursive: true, force: true }));

const moduleDir = join(dirname(fileURLToPath(import.meta.url)), '../../templates/starters/agentic-engineering/module');

const effort = (id, status, extra = '') => `---\ntype: EffortNote\nid: ${id}\nname: Effort ${id}\nstatus: ${status}\n---\n# ${id}\n\n## Stories In Scope (Frozen)\n\n- SPEC-0001.US1\n${extra}`;

function repo(t) {
  const root = mkdtempSync(join(tmpdir(), 'ae-read-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  let clock = Date.parse('2026-11-01T12:00:00Z');
  const git = (...args) => execFileSync('git', ['-c', 'user.name=Test', '-c', 'user.email=test@example.com', '-c', 'commit.gpgsign=false', ...args], { cwd: root }).toString();
  const write = (path, text) => {
    mkdirSync(dirname(join(root, path)), { recursive: true });
    writeFileSync(join(root, path), text);
  };
  const commit = message => {
    clock += 60 * 60 * 1000;
    const date = new Date(clock).toISOString();
    git('add', '-A');
    execFileSync('git', ['-c', 'user.name=Test', '-c', 'user.email=test@example.com', '-c', 'commit.gpgsign=false', 'commit', '-q', '-m', message],
      { cwd: root, env: { ...process.env, GIT_AUTHOR_DATE: date, GIT_COMMITTER_DATE: date } });
  };
  git('init', '-q', '-b', 'main');
  return { root, git, write, commit };
}

test('in-flight reports only unlanded record content, ignoring squash-merged branches and older versions', async t => {
  const { root, git, write, commit } = repo(t);
  write('docs/efforts/README.md', '# Efforts\n');
  write('docs/efforts/a.md', effort('EFF-A', 'active'));
  write('docs/specs/product/s.md', '---\nid: SPEC-0001\nspec-status: active\n---\n# Spec one\n');
  commit('start');
  const start = git('rev-parse', 'HEAD').trim();

  git('checkout', '-q', '-b', 'old', start);
  write('docs/efforts/a.md', effort('EFF-A', 'active', '\nAn older draft.\n'));
  commit('older draft');

  git('checkout', '-q', '-b', 'feat', start);
  write('docs/efforts/a.md', effort('EFF-A', 'complete'));
  write('docs/efforts/b.md', effort('EFF-B', 'complete'));
  commit('finish');

  // Squash-merge feat: main gets the same content in a new commit.
  git('checkout', '-q', 'main');
  write('docs/efforts/a.md', effort('EFF-A', 'complete'));
  write('docs/efforts/b.md', effort('EFF-B', 'complete'));
  commit('feat: finish the work (#12)');

  git('checkout', '-q', '-b', 'new');
  write('docs/efforts/c.md', effort('EFF-C', 'planned'));
  write('docs/efforts/ws/c-effort.html', '<script type="application/json" id="rhizome-metadata">{"id":"EFF-W","status":"active","name":"Workspace"}</script>');
  commit('plan c');

  git('checkout', '-q', '-b', 'late', start);
  write('docs/efforts/a.md', effort('EFF-A', 'active', '\nA later change.\n'));
  commit('later change');
  git('checkout', '-q', 'main');

  const first = await inFlight(root);
  assert.deepEqual(first.read, { git: true, gh: false, reason: 'gh not found' });
  assert.equal(first.defaultBranch, 'main');
  assert.deepEqual(first.refs.map(r => r.name), ['late', 'new']);
  const [late, fresh] = first.refs;
  assert.deepEqual(late.efforts.map(e => [e.path, e.change, e.status, e.defaultStatus]), [['docs/efforts/a.md', 'modified', 'active', 'complete']]);
  assert.deepEqual(fresh.efforts.map(e => [e.path, e.change, e.id, e.status]).sort(),
    [['docs/efforts/c.md', 'added', 'EFF-C', 'planned'], ['docs/efforts/ws/c-effort.html', 'added', 'EFF-W', 'active']]);
  assert.deepEqual(fresh.efforts.find(e => e.id === 'EFF-C').stories, ['SPEC-0001-US1']);
  assert.deepEqual([first.staleCount, first.stale.map(r => [r.name, r.paths])], [1, [['old', 1]]], 'an older version is counted, not dropped');

  const cached = await inFlight(root);
  assert.equal(cached.scanned.read, 0, 'second read uses the tip cache');
  assert.deepEqual(cached.refs, first.refs);
  const file = join(root, '.rhizome', 'cache', 'agentic-engineering', 'in-flight.json');
  const saved = JSON.parse(readFileSync(file, 'utf8'));
  writeFileSync(file, JSON.stringify({ ...saved, version: saved.version - 1 }));
  assert.ok((await inFlight(root)).scanned.read > 0, 'records an older version parsed are parsed again');

  git('checkout', '-q', '-b', 'merged', 'main');
  write('docs/efforts/m.md', effort('EFF-M', 'complete'));
  commit('merged work');
  git('checkout', '-q', 'main');
  git('-c', 'user.name=Test', '-c', 'user.email=test@example.com', 'merge', '-q', '--no-ff', '-m', 'Merge pull request #15 from team/merged', 'merged');
  git('branch', '-q', '-D', 'merged');

  const h = history(root);
  assert.equal(h.efforts['docs/efforts/b.md'].pr, 12);
  assert.equal(h.efforts['docs/efforts/m.md'].pr, 15, 'a merge commit names its pull request');
  assert.equal(h.efforts['docs/efforts/a.md'].subject, 'start');
  assert.equal(h.efforts['docs/efforts/README.md'], undefined);
  assert.deepEqual([h.efforts['docs/efforts/a.md'].date, h.efforts['docs/efforts/a.md'].bulk], [null, 'the root commit'], 'a root commit dates nothing');
  assert.equal(typeof h.efforts['docs/efforts/b.md'].date, 'string');
  assert.deepEqual(['a', 'b', 'm'].map(x => h.onDefault[`docs/efforts/${x}.md`].status), ['complete', 'complete', 'complete'], 'the default tip\'s copy');
  assert.deepEqual(h.onDefault['docs/efforts/a.md'].stories, ['SPEC-0001-US1']);
  assert.equal(h.onDefault['docs/efforts/c.md'], undefined, 'a branch-only effort is not on the default tip');

  assert.match(show(root, { ref: 'new', path: 'docs/efforts/c.md' }).text, /id: EFF-C/);
  const newTip = git('rev-parse', 'new').trim();
  assert.match(show(root, { ref: `detached@${newTip.slice(0, 8)}`, path: 'docs/efforts/c.md' }).text, /id: EFF-C/, 'the name in-flight gives a detached worktree');
  const objects = catFile(root, ['main:docs/no such file.md', 'main:docs/efforts/a.md']);
  assert.equal(objects.get('main:docs/no such file.md'), null);
  assert.match(objects.get('main:docs/efforts/a.md').data.toString(), /id: EFF-A/, 'a missing name with spaces does not shift later objects');
  for (const input of [{ ref: 'new', path: 'docs/../x.md' }, { ref: 'new', path: 'README.md' }, { ref: '--all', path: 'docs/efforts/c.md' },
    { ref: 'nope', path: 'docs/efforts/c.md' }, { ref: 'main', path: 'docs/efforts/c.md' }, { ref: 'new' }]) {
    assert.throws(() => show(root, input), Refused, JSON.stringify(input));
  }
});

test('in-flight: merge commits land, paths compare separately, and pull-request heads win over a stale local branch', { skip: shellStubs }, async t => {
  const { root, git, write, commit } = repo(t);
  write('docs/efforts/a.md', effort('EFF-A', 'active'));
  commit('start');
  // A branch merges main into itself, resolving a conflict, then lands through a merge commit.
  git('checkout', '-q', '-b', 'merged');
  write('docs/efforts/a.md', effort('EFF-A', 'complete', '\nBranch line.\n'));
  commit('close on branch');
  git('checkout', '-q', 'main');
  write('docs/efforts/a.md', effort('EFF-A', 'active', '\nMain line.\n'));
  commit('main edit');
  git('checkout', '-q', 'merged');
  try { git('merge', '-q', 'main'); } catch {}
  write('docs/efforts/a.md', effort('EFF-A', 'complete', '\nBranch line.\nMain line.\n'));
  git('-c', 'user.name=Test', '-c', 'user.email=test@example.com', 'commit', '-q', '-am', 'resolve');
  git('checkout', '-q', 'main');
  git('-c', 'user.name=Test', '-c', 'user.email=test@example.com', 'merge', '-q', '--no-ff', '-m', 'Merge pull request #3 from team/merged', 'merged');
  // A new record whose content once existed at another path is still new at its own path.
  git('checkout', '-q', '-b', 'copy', 'main');
  write('docs/efforts/d.md', effort('EFF-A', 'active'));
  commit('copy an old version');
  // A local branch left at main's tip while its pull request has moved on.
  git('checkout', '-q', '-b', 'race', 'main');
  write('docs/efforts/r.md', effort('EFF-R', 'planned'));
  commit('race work');
  const raceHead = git('rev-parse', 'HEAD').trim();
  git('checkout', '-q', 'main');
  git('branch', '-q', '-f', 'race', 'main');
  writeFileSync(join(bin, 'gh'), `#!/bin/sh\necho '${JSON.stringify([
    { number: 9, title: 'Race', url: 'u9', state: 'OPEN', headRefName: 'race', headRefOid: raceHead, isCrossRepository: false, isDraft: false, statusCheckRollup: [] },
    { number: 10, title: 'Fork', url: 'u10', state: 'OPEN', headRefName: 'main', headRefOid: 'f'.repeat(40), isCrossRepository: true, headRepositoryOwner: { login: 'someone' }, isDraft: false, statusCheckRollup: [] },
  ])}'\n`);
  chmodSync(join(bin, 'gh'), 0o755);
  t.after(() => rmSync(join(bin, 'gh'), { force: true }));

  const result = await inFlight(root);
  assert.deepEqual(result.refs.map(r => r.name).sort(), ['copy', 'race', 'someone:main']);
  assert.deepEqual(result.refs.find(r => r.name === 'copy').efforts.map(e => [e.path, e.change]), [['docs/efforts/d.md', 'added']]);
  assert.deepEqual(result.refs.find(r => r.name === 'race').efforts.map(e => e.path), ['docs/efforts/r.md']);
  assert.equal(result.refs.find(r => r.name === 'someone:main').unread, 'head commit not fetched');
  assert.deepEqual(result.stale, []);
  assert.equal(history(root).efforts['docs/efforts/a.md'].subject, 'start');
});

test('history: a commit that adds or closes many efforts at once dates none of them', t => {
  const { root, write, commit } = repo(t);
  write('docs/efforts/a.md', effort('EFF-A', 'active'));
  commit('start');
  for (let i = 0; i < 6; i++) write(`docs/efforts/i${i}.md`, effort(`EFF-I${i}`, 'complete'));
  commit('import (#3)');
  write('docs/efforts/a.md', effort('EFF-A', 'complete'));
  commit('close a (#4)');
  const h = history(root);
  assert.deepEqual([h.efforts['docs/efforts/i0.md'].date, h.efforts['docs/efforts/i0.md'].bulk, h.efforts['docs/efforts/i0.md'].pr], [null, 'a commit that added 6 effort records', 3]);
  assert.equal(h.closures['docs/efforts/i0.md'].bulk, 'a commit that closed 6 effort records');
  assert.equal(typeof h.closures['docs/efforts/a.md'].date, 'string', 'a one-effort closure keeps its date');
});

test('history: only a commit that changes the parsed status to complete is a closure', t => {
  const { root, write, commit } = repo(t);
  write('docs/efforts/a.md', effort('EFF-A', 'active'));
  const entry = 'docs/efforts/w/2026-12-01-10-00-effort.html';
  const meta = json => `<script type="application/json" id="rhizome-metadata">${json}</script>`;
  write(entry, meta('{"id":"EFF-W","status":"active"}'));
  commit('start');
  write('docs/efforts/a.md', effort('EFF-A', 'complete'));
  write(entry, meta('{"id":"EFF-W","status":"complete"}'));
  commit('close both (#4)');
  write('docs/efforts/a.md', effort('EFF-A', 'complete').replace('status: complete', 'status: "complete"'));
  write(entry, meta('{"id":"EFF-W","status":"complete","pull-requests":["#4"]}'));
  commit('requote and record (#5)');
  const h = history(root);
  assert.deepEqual([h.closures['docs/efforts/a.md'].pr, h.closures[entry].pr], [4, 4]);
});

const fakeGh = (t, prs) => {
  writeFileSync(join(bin, 'gh'), `#!/bin/sh\necho '${JSON.stringify(prs)}'\n`);
  chmodSync(join(bin, 'gh'), 0o755);
  t.after(() => rmSync(join(bin, 'gh'), { force: true }));
};
const pr = (number, headRefName, headRefOid) => ({ number, title: `PR ${number}`, url: `u${number}`, state: 'OPEN', headRefName, headRefOid, isCrossRepository: false, isDraft: false, statusCheckRollup: [] });

test('in-flight: an unrelated merge does not stale a branch, and an open pull request is never stale', { skip: shellStubs }, async t => {
  const { root, git, write, commit } = repo(t);
  write('docs/efforts/a.md', effort('EFF-A', 'active'));
  write('docs/specs/s.md', '---\nid: SPEC-0001\n---\n# S\n');
  commit('start');
  git('checkout', '-q', '-b', 'unrelated');
  write('docs/specs/s.md', '---\nid: SPEC-0001\n---\n# S, revised\n');
  commit('unrelated spec edit');
  git('checkout', '-q', '-b', 'older', 'main');
  write('docs/efforts/a.md', effort('EFF-A', 'active', '\nAn edit older than main\'s.\n'));
  commit('older edit');
  git('checkout', '-q', 'main');
  write('docs/efforts/a.md', effort('EFF-A', 'active', '\nMain line.\n'));
  commit('main edit');
  git('checkout', '-q', '-b', 'later');
  write('docs/efforts/a.md', effort('EFF-A', 'complete', '\nMain line.\nClosed later.\n'));
  commit('close after main');
  git('checkout', '-q', 'main');
  // The merge diff against `unrelated` lists a.md, which main changed; main's own diff does not.
  git('-c', 'user.name=Test', '-c', 'user.email=test@example.com', 'merge', '-q', '--no-ff', '-m', 'Merge pull request #4 from team/unrelated', 'unrelated');

  const quiet = await inFlight(root);
  assert.deepEqual(quiet.refs.map(r => r.name), ['later'], 'the unmerged closure stays in flight');
  assert.deepEqual(quiet.stale.map(r => r.name), ['older']);

  fakeGh(t, [pr(5, 'older', git('rev-parse', 'older').trim())]);
  const withPr = await inFlight(root);
  assert.deepEqual(withPr.refs.map(r => r.name).sort(), ['later', 'older'], 'an open pull request keeps its changes in flight');
  assert.equal(withPr.staleCount, 0);
});

test('in-flight: an unfetched pull-request head is unread, never read from a local branch', { skip: shellStubs }, async t => {
  const { root, git, write, commit } = repo(t);
  write('docs/efforts/a.md', effort('EFF-A', 'active'));
  commit('start');
  const start = git('rev-parse', 'HEAD').trim();
  git('branch', '-q', 'parked');
  git('checkout', '-q', '-b', 'local');
  write('docs/efforts/a.md', effort('EFF-A', 'complete'));
  commit('local copy');
  git('checkout', '-q', 'main');
  write('docs/efforts/n.md', effort('EFF-N', 'planned'));
  commit('unpushed');
  // origin/main is behind local main: the unpushed effort is not on the default branch yet.
  git('update-ref', 'refs/remotes/origin/main', start);
  fakeGh(t, [pr(6, 'parked', 'e'.repeat(40)), pr(7, 'local', 'd'.repeat(40))]);

  const result = await inFlight(root);
  assert.equal(result.defaultRef, 'origin/main');
  const byName = Object.fromEntries(result.refs.map(r => [r.name, r]));
  assert.deepEqual(Object.keys(byName).sort(), ['local', 'main', 'parked']);
  for (const name of ['parked', 'local']) assert.deepEqual([byName[name].unread, byName[name].efforts], ['head commit not fetched', []], name);
  assert.deepEqual(byName.main.efforts.map(e => [e.path, e.change]), [['docs/efforts/n.md', 'added']]);

  const s = await status(root);
  assert.deepEqual(s.inFlight.pullRequests.map(p => [p.number, p.unread ?? null]).sort(), [[6, 'head commit not fetched'], [7, 'head commit not fetched']]);
  // No rzm on PATH: the graph is unread, so its counts are unknown rather than zero.
  assert.equal(s.read.graph, false);
  assert.deepEqual(s.counts, { efforts: null, positions: null, owed: null, drift: null, upkeep: null });
  assert.deepEqual(['decision', 'owed', 'landed-open', 'settle'].map(k => s.needsYou.counts[k]), [null, null, null, null]);
  assert.equal(s.needsYou.counts['merge-ready'], 0, 'pull-request signals were read');
});

/** A fake rzm whose code-mode call returns these effort rows and, unless given, no action items. */
const fakeRzm = (t, efforts, owed = { ok: true, payload: { data: { actionItem: [] } } }) => {
  const body = { ok: true, result: { graph: { ok: true, payload: { data: { effort: efforts } } }, user: { ok: false }, extra: [owed] } };
  writeFileSync(join(bin, 'body.json'), JSON.stringify(body));
  writeFileSync(join(bin, 'rzm'), `#!/bin/sh\nexec /bin/cat '${join(bin, 'body.json')}'\n`);
  chmodSync(join(bin, 'rzm'), 0o755);
  t.after(() => rmSync(join(bin, 'rzm'), { force: true }));
};

test('status narrows what needs you to the configured Person, and to no one else when none resolves', { skip: shellStubs }, async t => {
  const { root, write, commit } = repo(t);
  write('docs/decisions/log.md', '# Log\n');
  commit('start');
  const decision = (who, name) => ({ status: 'proposed', by: { displayName: name, ref: { notePath: `people/${who}.md` } }, title: `${name} decides`, ref: { ref: `docs/decisions/log.md#${who}`, notePath: 'docs/decisions/log.md', typeName: 'Decision' } });
  // Runs the action's own code against rzm's answers: show reports the configured ref and looks nothing up.
  const answer = async (validated, failure) => {
    const host = `const rows = ${JSON.stringify({ decision: [decision('ann', 'Ann Lee'), decision('bob', 'Bob Ray')], actionItem: [] })};
      const { ref, ...found } = ${JSON.stringify(validated)};
      const rzm = {
        ontologyQuery: async () => ({ ok: true, payload: { data: rows } }),
        currentUser: async ({ action }) => (${failure ?? 'null'}) ?? ({ ok: true, payload: action === 'validate' || !ref ? { ref, ...found } : { configured: true, ref, found: false } }),
      };
      const arg = name => process.argv[process.argv.indexOf(name) + 1];
      const run = Object.getPrototypeOf(async () => {}).constructor;
      new run('rzm', 'input', arg('--code'))(rzm, JSON.parse(arg('--input'))).then(result => console.log(JSON.stringify({ ok: true, result })));`;
    writeFileSync(join(bin, 'host.cjs'), host);
    writeFileSync(join(bin, 'rzm'), `#!/bin/sh\nexec '${process.execPath}' '${join(bin, 'host.cjs')}' "$@"\n`);
    chmodSync(join(bin, 'rzm'), 0o755);
    const s = await status(root);
    assert.equal(s.read.graph, true, s.read.graphReason);
    return { user: s.user, waiting: s.needsYou.rows.map(r => r.title) };
  };
  t.after(() => rmSync(join(bin, 'rzm'), { force: true }));
  const everyone = ['Ann Lee decides', 'Bob Ray decides'];

  assert.deepEqual(await answer({ configured: true, ref: 'people/ann.md', found: true, path: 'people/ann.md', title: 'Ann Lee', typeName: 'Person' }),
    { user: { name: 'Ann Lee', path: 'people/ann.md', filtered: true }, waiting: ['Ann Lee decides'] });
  for (const [validated, reason] of [
    [{ configured: false, found: false, errorCode: 'missing_current_user', error: 'current user is not configured' }, 'current user is not configured'],
    [{ configured: true, ref: 'people/gone.md', found: false, errorCode: 'unresolved_current_user', error: 'ref did not resolve' }, 'ref did not resolve'],
    [{ configured: true, ref: 'docs/glossary.md', found: true, path: 'docs/glossary.md', title: 'Glossary', errorCode: 'current_user_not_person', error: 'ref is not a Person' }, 'ref is not a Person'],
  ]) {
    assert.deepEqual(await answer(validated), { user: { name: null, path: null, filtered: false, reason }, waiting: everyone }, reason);
  }
  // A lookup that fails or never answers costs the user, not the graph read.
  for (const [failure, reason] of [
    [`{ ok: false, payload: null, stderr: '{"error":"read current user: bad yaml"}\\n', diagnostic: { error: 'read current user: bad yaml' } }`, 'read current user: bad yaml'],
    [`await Promise.reject(new Error('call deadline exceeded'))`, 'call deadline exceeded'],
  ]) {
    assert.deepEqual(await answer({ configured: true, ref: 'people/ann.md' }, failure), { user: { name: null, path: null, filtered: false, reason }, waiting: everyone }, reason);
  }
});

test('one incomplete record leaves its rows readable, and a query that did not run says why', { skip: shellStubs }, async t => {
  const { root, write, commit } = repo(t);
  write('docs/efforts/a.md', effort('EFF-A', 'complete'));
  commit('start');
  const answer = async owed => {
    fakeRzm(t, [{ id: 'EFF-A', name: 'Effort EFF-A', status: 'complete', ref: { notePath: 'docs/efforts/a.md', typeName: 'EffortNote' } }], owed);
    const { read, counts } = await status(root);
    return { graph: read.graph, owed: read.owed, reason: read.owedReason, count: counts.owed };
  };
  const item = (title, rest) => ({ content: `- [ ] #action-item ${title}`, done: false, ref: { notePath: 'docs/efforts/a.md' }, ...rest });
  const missing = 'required relation ActionItem.assignee is missing';
  assert.deepEqual(await answer({ ok: false, payload: { data: { actionItem: [item('Watch it'), item('Try it', { assignee: { displayName: 'Ann Lee' } })] }, errors: [{ message: missing, path: ['actionItem', 'assignee'] }] } }),
    { graph: true, owed: true, reason: `1 value is missing or invalid in the records read: ${missing}`, count: 2 });
  assert.deepEqual(await answer({ ok: false, payload: { data: null, errors: [{ message: 'Cannot query field "actionItem" on type "Query".' }] } }),
    { graph: true, owed: false, reason: 'owed checks not read (graph query: Cannot query field "actionItem" on type "Query".); the action-items add-on may be off', count: null });
  assert.deepEqual(await answer({ ok: false, payload: { data: {}, errors: [{ message: 'database is busy', path: ['actionItem'] }] } }),
    { graph: true, owed: false, reason: 'owed checks not read (graph query: database is busy)', count: null }, 'a root that failed is not an empty list');
});

test('drift reads an effort from its file when the graph was not read, and never denies one on disk', { skip: shellStubs }, async t => {
  const { root, write, commit } = repo(t);
  write('docs/specs/s.md', '---\ntype: TechnicalSpec\nid: SPEC-0001\n---\n\n### US1\n\n- id:: ^SPEC-0001-US1\n- summary:: First\n- status:: ready\n');
  const governed = status => effort('EFF-A', status).replace('name:', 'governing-specs: ["[[docs/specs/s.md|SPEC-0001]]"]\nname:');
  write('docs/efforts/a.md', governed('active'));
  commit('start');
  // Closed by hand, without settling its story.
  write('docs/efforts/a.md', governed('complete'));
  commit('close a (#4)');
  writeFileSync(join(bin, 'rzm'), '#!/bin/sh\necho \'{"ok":false,"error":{"message":"call deadline exceeded"}}\'\n', { mode: 0o755 });
  t.after(() => rmSync(join(bin, 'rzm'), { force: true }));
  for (const name of ['EFF-A', 'docs/efforts/a.md']) {
    const d = await drift(root, { effort: name });
    assert.deepEqual([d.read.graph, d.read.graphReason], [false, 'code mode: call deadline exceeded']);
    assert.match(d.read.source, /the graph was not read/);
    assert.equal(d.derived.gates[0].detail, '1 story, 1 spec');
    assert.deepEqual([d.effort.path, d.authored.status, d.owed], ['docs/efforts/a.md', 'complete', null]);
    assert.deepEqual(d.stories.map(s => [s.id, s.authored, s.derived, s.agrees]), [['SPEC-0001-US1', 'ready', 'delivered', false]]);
  }
  await assert.rejects(drift(root, { effort: 'EFF-NONE' }), e => e instanceof Refused && /^the graph was not read \(code mode: call deadline exceeded\)/.test(e.message));
  const whole = await drift(root);
  assert.deepEqual([whole.read.graph, whole.grid, whole.statusByPosition, whole.upkeep], [false, null, null, null]);
  fakeRzm(t, []);
  await assert.rejects(drift(root, { effort: 'EFF-A' }), /docs\/efforts\/a\.md is on disk but not in the graph yet; run rzm index/);
  await assert.rejects(drift(root, { effort: 'EFF-NONE' }), /^Error: no effort with id or path EFF-NONE$/);
});

test('graphRead reads inline results and results rzm spilled to a file', { skip: shellStubs }, async t => {
  const result = { graph: { ok: true, payload: { data: { effort: [{ id: 'EFF-S' }] }, extensions: { typedRoots: { effort: { total: 1 } } } } }, user: { ok: true, payload: { configured: true } }, extra: [{ ok: true, payload: { data: { actionItem: [] } } }] };
  const dir = mkdtempSync(join(tmpdir(), 'ae-spill-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const spill = join(dir, 'spill.json');
  const prevRzm = process.env.RZM;
  t.after(() => { if (prevRzm === undefined) delete process.env.RZM; else process.env.RZM = prevRzm; });
  for (const [name, body] of [['inline', { ok: true, result }], ['spilled', { ok: true, spilled: true, outputFile: spill, outputBytes: 1, outputLines: 1, hint: '' }]]) {
    writeFileSync(spill, JSON.stringify({ ok: true, result, diagnostics: ['warn'], timing: { startupMs: 1, scriptMs: 1 } }, null, 2));
    writeFileSync(join(dir, 'body.json'), JSON.stringify(body));
    writeFileSync(join(dir, 'rzm'), `#!/bin/sh\nexec /bin/cat '${join(dir, 'body.json')}'\n`);
    chmodSync(join(dir, 'rzm'), 0o755);
    process.env.RZM = join(dir, 'rzm');
    const read = await graphRead(dir, '{ effort { id } }', ['{ actionItem { id } }']);
    assert.equal(read.reason, null, name);
    assert.deepEqual(read.data, { effort: [{ id: 'EFF-S' }] }, name);
    assert.deepEqual(read.typedRoots, { effort: { total: 1 } }, name);
    assert.deepEqual(read.user, { configured: true }, name);
    assert.deepEqual(read.extra.map(e => e.data), [{ actionItem: [] }], name);
  }
  assert.equal(existsSync(spill), false, 'the spill file is removed once read');
  writeFileSync(join(dir, 'body.json'), JSON.stringify({ ok: true, spilled: true, outputFile: join(dir, 'missing.json') }));
  assert.match((await graphRead(dir, '{ effort { id } }')).reason, /spilled result not read/);

  // S1/S10: a failed spill still reads error details and cleans up its file; read-only dir cleanup never throws.
  const failSpill = join(dir, 'fail-spill.json');
  writeFileSync(failSpill, JSON.stringify({ ok: false, error: { message: 'full spilled error' } }));
  writeFileSync(join(dir, 'body.json'), JSON.stringify({ ok: false, spilled: true, outputFile: failSpill, error: { message: 'short' } }));
  assert.equal((await graphRead(dir, '{ effort { id } }')).reason, 'code mode: full spilled error');
  assert.equal(existsSync(failSpill), false, 'failed spill file is cleaned up');

  const lockedDir = join(dir, 'locked');
  mkdirSync(lockedDir);
  const lockedSpill = join(lockedDir, 'spill.json');
  writeFileSync(lockedSpill, JSON.stringify(result));
  chmodSync(lockedDir, 0o555);
  try {
    writeFileSync(join(dir, 'body.json'), JSON.stringify({ ok: true, spilled: true, outputFile: lockedSpill, outputBytes: 1, outputLines: 1, hint: '' }));
    const lockedRead = await graphRead(dir, '{ effort { id } }', ['{ actionItem { id } }']);
    assert.equal(lockedRead.reason, null, 'best-effort cleanup failure must not fail a valid read');
    assert.deepEqual(lockedRead.data, { effort: [{ id: 'EFF-S' }] });
  } finally {
    chmodSync(lockedDir, 0o755);
  }
});

test('status suggests no close for a branch copy older than the default branch\'s closure', { skip: shellStubs }, async t => {
  const { root, git, write, commit } = repo(t);
  write('docs/efforts/e.md', effort('EFF-E', 'active'));
  commit('start');
  git('checkout', '-q', '-b', 'old');
  write('docs/efforts/e.md', effort('EFF-E', 'active', '\nA draft before closing.\n'));
  commit('draft');
  git('checkout', '-q', 'main');
  write('docs/efforts/e.md', effort('EFF-E', 'complete'));
  commit('close on main');
  git('checkout', '-q', 'old');
  fakeGh(t, [pr(9, 'old', git('rev-parse', 'old').trim())]);
  fakeRzm(t, [{ id: 'EFF-E', name: 'Effort EFF-E', status: 'complete', ref: { notePath: 'docs/efforts/e.md', typeName: 'EffortNote' } }]);

  const s = await status(root);
  assert.equal(s.read.graph, true);
  assert.equal(s.counts.positions['in-review'], undefined, 'the model ignores the stale copy');
  assert.deepEqual(s.branch.efforts, []);
  assert.notEqual(s.suggested.route, 'close');
});

test('a later commit that leaves the effort record alone does not reopen an effort the default branch closed', { skip: shellStubs }, async t => {
  const { root, git, write, commit } = repo(t);
  write('docs/efforts/e.md', effort('EFF-E', 'active'));
  commit('start');
  git('checkout', '-q', '-b', 'old');
  write('docs/efforts/e.md', effort('EFF-E', 'active', '\nA draft before closing.\n'));
  commit('draft');
  git('checkout', '-q', 'main');
  write('docs/efforts/e.md', effort('EFF-E', 'complete'));
  commit('close on main');
  git('checkout', '-q', 'old');
  write('README.md', '# Readme\n');
  commit('readme only, after the closure');
  fakeGh(t, [pr(9, 'old', git('rev-parse', 'old').trim())]);
  fakeRzm(t, [{ id: 'EFF-E', name: 'Effort EFF-E', status: 'complete', ref: { notePath: 'docs/efforts/e.md', typeName: 'EffortNote' } }]);

  const s = await status(root);
  assert.equal(s.counts.positions['in-review'], undefined, 'the branch copy is still the one from before the closure');
  assert.deepEqual(s.branch.efforts, []);
});

test('status reads this checkout at HEAD when its pull request is at an older commit', { skip: shellStubs }, async t => {
  const { root, git, write, commit } = repo(t);
  write('docs/efforts/README.md', '# Efforts\n');
  commit('start');
  git('checkout', '-q', '-b', 'feat');
  const approved = '\n## Plan Approval\n\nApproved by Drew in chat on 2026-12-01.\n';
  write('docs/efforts/e.md', effort('EFF-E', 'active', approved));
  commit('open the effort');
  const pushed = git('rev-parse', 'HEAD').trim();
  write('docs/efforts/e.md', effort('EFF-E', 'complete', approved));
  commit('close it, not pushed yet');
  fakeGh(t, [{ ...pr(8, 'feat', pushed), reviewDecision: 'APPROVED', statusCheckRollup: [{ __typename: 'CheckRun', status: 'COMPLETED', conclusion: 'SUCCESS' }] }]);
  fakeRzm(t, [{ id: 'EFF-E', name: 'Effort EFF-E', status: 'complete', ref: { notePath: 'docs/efforts/e.md', typeName: 'EffortNote' } }]);

  const feat = (await inFlight(root)).refs.filter(r => r.name === 'feat');
  assert.deepEqual(feat.find(r => r.pr)?.efforts.map(e => e.status), ['active'], 'the pull request is read at its head');
  assert.deepEqual(feat.find(r => !r.pr)?.efforts.map(e => e.status), ['complete'], 'the local branch keeps its own tip');
  const s = await status(root);
  assert.deepEqual([s.branch.efforts[0].branchStatus, s.branch.pr?.number, s.suggested.route], ['complete', 8, 'review']);
  assert.equal(s.branch.pr?.headTip, pushed);
  assert.deepEqual([s.branch.pr?.checks, s.branch.pr?.reviewDecision], ['passing', 'APPROVED'], 'the pushed commit passed');
  const { checks, review } = s.branch.efforts[0].gates;
  assert.deepEqual([checks, review], [null, null], 'which says nothing about the commit here');
  assert.match(s.suggested.reason, new RegExp(`open at ${pushed.slice(0, 8)}, not this checkout`));
});

test('status sends an unapproved plan to plan, and never works from an archived effort', { skip: shellStubs }, async t => {
  const { root, git, write, commit } = repo(t);
  write('docs/efforts/README.md', '# Efforts\n');
  commit('start');
  git('checkout', '-q', '-b', 'feat');
  for (const [state, words, implement, plan] of [['active', 'Approval pending.', false, true], ['active', 'Approved by Drew.', true, false], ['archived', 'Approved by Drew.', false, false]]) {
    write('docs/efforts/e.md', effort('EFF-E', state, `\n## Plan Approval\n\n${words}\n`));
    commit(`${state}: ${words}`);
    const { route } = (await status(root)).suggested;
    assert.deepEqual([route === 'implement', route === 'plan'], [implement, plan], `${state}: ${words}`);
  }
});

test('status lists no records for a checkout whose HEAD changes none, while its pull request does', { skip: shellStubs }, async t => {
  const { root, git, write, commit } = repo(t);
  write('docs/efforts/README.md', '# Efforts\n');
  commit('start');
  git('checkout', '-q', '-b', 'feat');
  write('docs/efforts/e.md', effort('EFF-E', 'active'));
  commit('open the effort');
  const pushed = git('rev-parse', 'HEAD').trim();
  git('rm', '-q', 'docs/efforts/e.md');
  commit('drop it locally, not pushed yet');
  fakeGh(t, [pr(8, 'feat', pushed)]);

  const s = await status(root);
  assert.deepEqual(s.branch.efforts, [], 'the pull request head is not this checkout');
  assert.equal(s.branch.pr?.number, 8, 'the branch still names its pull request');
  assert.ok(s.elsewhere.some(e => e.path === 'docs/efforts/e.md'), 'the pull request\'s effort is listed as elsewhere');
});

test('in-flight counts stale refs and lists the newest ten unless asked for all', async t => {
  const { root, git, write, commit } = repo(t);
  write('docs/efforts/a.md', effort('EFF-A', 'active'));
  commit('start');
  for (let i = 0; i < 12; i++) {
    git('checkout', '-q', '-b', `old-${String(i).padStart(2, '0')}`, 'main');
    write('docs/efforts/a.md', effort('EFF-A', 'active', `\nDraft ${i}.\n`));
    commit(`draft ${i}`);
    git('checkout', '-q', 'main');
  }
  write('docs/efforts/a.md', effort('EFF-A', 'complete'));
  commit('main moves on');
  const capped = await inFlight(root);
  assert.equal(capped.staleCount, 12);
  assert.deepEqual(capped.stale.map(r => r.name), Array.from({ length: 10 }, (_, i) => `old-${String(11 - i).padStart(2, '0')}`));
  assert.ok(capped.stale.every(r => r.paths === 1 && !r.changes));
  const all = await inFlight(root, { stale: true });
  assert.equal(all.stale.length, 12);
  assert.deepEqual(all.stale[0].changes.map(c => c.path), ['docs/efforts/a.md']);
});

test('in-flight reads a branch-only workspace\'s scope from its selected material at the same commit', async t => {
  const { root, git, write, commit } = repo(t);
  write('docs/efforts/a.md', effort('EFF-A', 'active'));
  commit('start');
  git('checkout', '-q', '-b', 'ws');
  write('docs/efforts/ws/2026-12-01-10-00-effort.html', '<script type="application/json" id="rhizome-metadata">{"id":"EFF-W","status":"active","frozen-scope":"[[docs/efforts/ws/materials/frozen.md]]"}</script>');
  write('docs/efforts/ws/materials/frozen.md', '# Frozen\n\n## Stories In Scope (Frozen)\n\n[[docs/specs/s.md#^SPEC-0001-US2|Story B, not SPEC-0001-US3]]\n- SPEC-0001.US4\n');
  commit('workspace');
  git('checkout', '-q', 'main');
  const [ws] = (await inFlight(root)).refs;
  assert.deepEqual([ws.efforts[0].id, ws.efforts[0].stories, ws.efforts[0].textStories], ['EFF-W', ['SPEC-0001-US2', 'SPEC-0001-US4'], ['SPEC-0001-US4']]);
});

test('a workspace\'s closure checklist comes from its work log, on a branch and on the default branch', async t => {
  const { root, git, write, commit } = repo(t);
  write('docs/efforts/a.md', effort('EFF-A', 'active'));
  commit('start');
  git('checkout', '-q', '-b', 'ws');
  const entry = 'docs/efforts/ws/2026-12-01-10-00-effort.html';
  write(entry, '<script type="application/json" id="rhizome-metadata">{"id":"EFF-W","status":"active","work-log":"docs/efforts/ws/work-log.md"}</script>');
  write('docs/efforts/ws/work-log.md', '# Log\n\n## Closure Checklist\n\n- [x] Gates\n- [ ] Docs\n');
  commit('workspace');
  git('checkout', '-q', 'main');
  const [ws] = (await inFlight(root)).refs;
  assert.deepEqual(ws.efforts[0].closure, { checked: 1, unchecked: 1 });
  git('merge', '-q', '--no-ff', '-m', 'Merge pull request #7 from ws', 'ws');
  assert.deepEqual(history(root).onDefault[entry].closure, { checked: 1, unchecked: 1 });
});

test('status routes by this branch\'s own plan approval and reads unclear prose as not approved', async t => {
  const { root, git, write, commit } = repo(t);
  write('docs/efforts/README.md', '# Efforts\n');
  commit('start');
  git('checkout', '-q', '-b', 'declined');
  write('docs/efforts/e.md', effort('EFF-E', 'active', '\n## Plan Approval\n\nDrew declined this revision and asked for a new plan.\n'));
  commit('declined plan');
  git('checkout', '-q', '-b', 'approved');
  write('docs/efforts/e.md', effort('EFF-E', 'active', '\n## Plan Approval\n\nApproved by Drew in chat on 2026-12-01.\n'));
  commit('approved elsewhere');
  git('checkout', '-q', 'declined');
  const s = await status(root);
  assert.deepEqual([s.branch.name, s.branch.efforts[0].gates.approval, s.suggested.route], ['declined', false, 'plan']);
  assert.match(s.suggested.reason, /read its Plan Approval section before implementing/);
  git('checkout', '-q', 'approved');
  assert.equal((await status(root)).suggested.route, 'implement');
});

test('history: origin on GitHub gives the repository page; no origin or another host gives none', t => {
  const { root, git, write, commit } = repo(t);
  write('docs/efforts/a.md', effort('EFF-A', 'complete'));
  commit('start');
  assert.equal(history(root).github, null);
  for (const [i, [url, page]] of [
    ['git@github.com:team/proj.git', 'https://github.com/team/proj'],
    ['https://github.com/team/proj.git', 'https://github.com/team/proj'],
    ['https://token@github.com/team/proj', 'https://github.com/team/proj'],
    ['ssh://git@github.com/team/proj.js.git', 'https://github.com/team/proj.js'],
    ['https://gitlab.com/team/proj.git', null],
  ].entries()) {
    git('remote', i ? 'set-url' : 'add', 'origin', url);
    assert.equal(githubOrigin(root), page, url);
  }
  assert.equal(history(root).github, null);
});

/** What read() answers, and the subcommand of every Git process it starts. */
function gitRuns(t, read) {
  const dir = mkdtempSync(join(tmpdir(), 'ae-trace-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const file = join(dir, 'trace');
  writeFileSync(file, '');
  process.env.GIT_TRACE = file;
  try {
    const answer = read();
    return { answer, ran: [...readFileSync(file, 'utf8').matchAll(/built-in: git (\S+)/g)].map(m => m[1]) };
  } finally {
    delete process.env.GIT_TRACE;
  }
}

test('in-flight: the last answer is the one the newest whole read gave, without reading GitHub again', { skip: shellStubs }, async t => {
  const { root, git, write, commit } = repo(t);
  write('docs/efforts/a.md', effort('EFF-A', 'active'));
  commit('start');
  git('checkout', '-q', '-b', 'work');
  write('docs/efforts/b.md', effort('EFF-B', 'active'));
  commit('work');
  assert.equal(lastInFlight(root), null, 'nothing has been read yet');
  fakeGh(t, [pr(5, 'work', git('rev-parse', 'work').trim())]);
  const fresh = await inFlight(root);
  rmSync(join(bin, 'gh'));
  const { answer: last, ran } = gitRuns(t, () => lastInFlight(root));
  assert.deepEqual(ran, [], 'it runs no Git');
  assert.deepEqual(last, JSON.parse(JSON.stringify(fresh)));
  assert.equal(last.refs[0].pr.number, 5);
  await inFlight(root, { stale: true });
  assert.equal(lastInFlight(root).refs[0].pr.number, 5, 'a read that lists every stale ref is another answer');
  await inFlight(root);
  assert.equal(lastInFlight(root).refs[0].pr, null, 'the next read replaces it');

  const file = join(root, '.rhizome', 'cache', 'agentic-engineering', 'in-flight-last.json');
  const saved = JSON.parse(readFileSync(file, 'utf8'));
  writeFileSync(file, JSON.stringify({ ...saved, version: saved.version - 1 }));
  assert.equal(lastInFlight(root), null, 'an older version\'s answer is not shown');
});

test('history: an answer is kept until the default tip, a tag, a replaced object, or origin changes, and never for a shallow clone', t => {
  const { root, git, write, commit } = repo(t);
  write('README.md', '# Repo\n');
  commit('start');
  write('docs/efforts/a.md', effort('EFF-A', 'active'));
  commit('feat: a (#1)');
  const file = join(root, '.rhizome', 'cache', 'agentic-engineering', 'history.json');
  const mark = () => {
    const saved = JSON.parse(readFileSync(file, 'utf8'));
    writeFileSync(file, JSON.stringify({ ...saved, answer: { ...saved.answer, kept: true } }));
  };
  const first = history(root);
  assert.deepEqual(JSON.parse(readFileSync(file, 'utf8')).answer, JSON.parse(JSON.stringify(first)));
  mark();
  const { answer, ran } = gitRuns(t, () => history(root));
  assert.equal(answer.kept, true, 'unchanged Git gives the kept answer');
  assert.ok(ran.includes('for-each-ref'));
  assert.deepEqual(ran.filter(x => ['log', 'ls-tree', 'cat-file'].includes(x)), [], 'it reads no commit, tree, or blob');

  write('docs/efforts/b.md', effort('EFF-B', 'active'));
  commit('feat: b (#2)');
  assert.equal(history(root).efforts['docs/efforts/b.md'].pr, 2, 'a new default tip is read');
  mark();
  git('tag', 'v1.0.0');
  assert.deepEqual(history(root).tags.map(x => x.name), ['v1.0.0'], 'a new tag is read');
  mark();
  const tip = git('rev-parse', 'HEAD').trim();
  git('replace', tip, git('commit-tree', '-p', 'HEAD^', '-m', 'feat: b (#9)', 'HEAD^{tree}').trim());
  assert.equal(history(root).efforts['docs/efforts/b.md'].pr, 9, 'a replaced commit is read');
  git('replace', '-d', tip);
  history(root);
  mark();
  git('remote', 'add', 'origin', 'https://github.com/team/proj.git');
  assert.equal(history(root).github, 'https://github.com/team/proj', 'a new origin is read');

  const shallow = join(root, 'shallow');
  git('clone', '-q', '--depth', '1', `file://${root}`, shallow);
  assert.equal(history(shallow).efforts['docs/efforts/a.md'].pr, 2, 'the boundary commit is all it has');
  execFileSync('git', ['fetch', '-q', '--unshallow'], { cwd: shallow });
  assert.equal(history(shallow).efforts['docs/efforts/a.md'].pr, 1);
});

test('reads degrade with a reason outside a Git repository', async t => {
  const root = mkdtempSync(join(tmpdir(), 'ae-none-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  assert.equal((await inFlight(root)).read.reason, 'not a Git repository');
  assert.equal(history(root).read.reason, 'not a Git repository');
  assert.throws(() => show(root, { ref: 'main', path: 'docs/x.md' }), Refused);
  assert.deepEqual(setupGaps(root).map(g => [g.file, g.line]), [['docs/engineering/quality-gates.md', null], ['docs/engineering/review-and-approval.md', null]]);
});

test('status answers in a repository with no commits yet', async t => {
  const root = mkdtempSync(join(tmpdir(), 'ae-unborn-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  execFileSync('git', ['init', '-q', '-b', 'main'], { cwd: root });
  const s = await status(root);
  assert.deepEqual([s.branch.name, s.branch.head, s.read.git], ['main', null, false]);
  assert.match(s.read.liveReason, /no default branch found/);
  assert.match(s.suggested.reason, /What is waiting is unknown: the graph was not read/);
});

test('record kinds, snapshots, check rollups, and setup gaps', t => {
  assert.equal(recordKind('docs/efforts/x.md'), 'effort');
  assert.equal(recordKind('docs/efforts/README.md'), null);
  assert.equal(recordKind('docs/efforts/ws/x-effort.html'), 'effort');
  assert.equal(recordKind('docs/efforts/ws/notes.md'), null);
  assert.equal(recordKind('docs/specs/a/b/c.md'), 'spec');
  assert.equal(recordKind('docs/specs/README.md'), null);

  const s = snapshot('docs/efforts/x.md', `${effort('EFF-X', 'active')}\n## Closure Checklist\n\n- [x] Done\n- [ ] Not yet\n\n- [ ] Click through #action-item\n`);
  assert.deepEqual([s.id, s.status, s.closure, s.openActionItems, s.planApprovalSection], ['EFF-X', 'active', { checked: 1, unchecked: 2 }, 1, false]);
  assert.equal(snapshot('docs/efforts/x.md', `${effort('EFF-X', 'active')}\n## Plan Approval\n\nApproved by Ada in chat on 2026-12-01.\n`).planApprovalSection, true);
  assert.deepEqual(snapshot('docs/efforts/y.md', '---\ngoverning-specs: ["[[docs/specs/a|SPEC-0143]]", "[[docs/specs/b.md]]"]\n---\n').governingSpecs, ['SPEC-0143', 'docs/specs/b.md']);
  assert.equal(snapshot('docs/specs/x.md', '---\nid: SPEC-9\nspec-status: draft\n---\n# Title here\n').title, 'Title here');

  assert.equal(checksOf([]), 'none');
  assert.equal(checksOf([{ status: 'COMPLETED', conclusion: 'SUCCESS' }]), 'passing');
  assert.equal(checksOf([{ status: 'IN_PROGRESS' }, { status: 'COMPLETED', conclusion: 'SUCCESS' }]), 'pending');
  assert.equal(checksOf([{ status: 'IN_PROGRESS' }, { state: 'FAILURE' }]), 'failing');

  const root = mkdtempSync(join(tmpdir(), 'ae-gaps-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  mkdirSync(join(root, 'docs/engineering'), { recursive: true });
  writeFileSync(join(root, 'docs/engineering/quality-gates.md'), '# Gates\n\nSee [testing](testing-policy.md).\n\n| Fast | `[lint command]` |\n| Full | `make check` |\n');
  writeFileSync(join(root, 'docs/engineering/review-and-approval.md'), '# Review\n\n| Automated review | `[review tool or command]` | `greptile` |\n');
  assert.deepEqual(setupGaps(root).map(g => [g.file.split('/').pop(), g.line, g.text]), [['quality-gates.md', 5, '[lint command]'], ['review-and-approval.md', 3, '[review tool or command]']]);
});

test('a whole-corpus drift gives counts, drift ids, and the first rows of each Upkeep kind', () => {
  const ids = n => Array.from({ length: n }, (_, i) => `SPEC-1-US${i + 1}`);
  const rows = n => ids(n).map(key => ({ kind: 'k', key }));
  const cells = { draft: { open: ids(2), 'in-flight': [], delivered: ids(12) }, ready: { open: [], 'in-flight': [], delivered: [] }, satisfied: { open: [], 'in-flight': [], delivered: [] } };
  const out = summarize({ read: { graph: true }, statusByPosition: {}, grid: { rows: [], cols: [], cells, drift: [['draft', 'delivered']], total: 14 }, upkeep: { drift: rows(12), unclosed: rows(3), recordGaps: [] } });
  assert.equal(out.grid.cells, undefined);
  assert.deepEqual(out.grid.counts.draft, { open: 2, 'in-flight': 0, delivered: 12 });
  assert.deepEqual(out.grid.driftIds, { 'draft→delivered': ids(12) });
  assert.deepEqual(out.upkeep.counts, { drift: 12, unclosed: 3, recordGaps: 0 });
  assert.deepEqual([out.upkeep.drift.length, out.upkeep.unclosed.length], [10, 3]);
  assert.match(out.upkeep.more, /pass full: true/);
});

test('read actions run when started through a symbolic link', t => {
  const dir = mkdtempSync(join(tmpdir(), 'ae-link-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  symlinkSync(moduleDir, join(dir, 'module'));
  for (const script of ['history', 'in-flight', 'status', 'drift', 'show']) {
    // Each answers or refuses (show without input refuses); before the fix each exited 0 silently.
    const r = spawnSync(process.execPath, [join(dir, 'module/scripts', `${script}.mjs`)], { cwd: dir, input: '', encoding: 'utf8', env: { ...process.env, RZM: '/nonexistent' } });
    assert.ok((r.stdout + r.stderr).trim(), `${script} printed nothing (exit ${r.status})`);
  }
});
