import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { chmodSync, mkdirSync, mkdtempSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { checksOf, inFlight, recordKind, snapshot } from '../../templates/starters/agentic-engineering/module/scripts/in-flight.mjs';
import { history } from '../../templates/starters/agentic-engineering/module/scripts/history.mjs';
import { Refused, catFile } from '../../templates/starters/agentic-engineering/module/scripts/lib/git.mjs';
import { show } from '../../templates/starters/agentic-engineering/module/scripts/show.mjs';
import { setupGaps, status } from '../../templates/starters/agentic-engineering/module/scripts/status.mjs';

// Hermetic Git, and no gh on PATH so pull-request reads degrade instead of reaching the network.
const gitPath = execFileSync('sh', ['-c', 'command -v git']).toString().trim();
const bin = mkdtempSync(join(tmpdir(), 'ae-bin-'));
symlinkSync(gitPath, join(bin, 'git'));
process.env.PATH = bin;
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
  assert.deepEqual(first.stale.map(r => [r.name, r.changes.map(c => c.path)]), [['old', ['docs/efforts/a.md']]], 'an older version is reported, not dropped');

  const cached = await inFlight(root);
  assert.equal(cached.scanned.read, 0, 'second read uses the tip cache');
  assert.deepEqual(cached.refs, first.refs);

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

test('in-flight: merge commits land, paths compare separately, and pull-request heads win over a stale local branch', async t => {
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
  assert.ok(s.suggested.reason);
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
