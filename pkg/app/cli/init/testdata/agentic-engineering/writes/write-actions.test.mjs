// Write actions against a temporary copy of testdata/agentic-engineering/mixed.
import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { cpSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync, chmodSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { after, test } from 'node:test';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const initDir = join(here, '..', '..', '..');
const starter = join(initDir, 'templates', 'starters', 'agentic-engineering');
const scripts = join(starter, 'module', 'scripts');
const fixture = join(initDir, '..', '..', '..', '..', 'testdata', 'agentic-engineering', 'mixed');
const NOW = '2026-12-04T15:30:00Z';
const SPEC = 'docs/specs/experience/harbor-booking.md';
const PLANNED = 'docs/efforts/2026-11-09-10-01-harbor.md';
const roots = [];
after(() => { for (const root of roots) rmSync(root, { recursive: true, force: true }); });

function repo({ gitInit = false } = {}) {
  const root = mkdtempSync(join(tmpdir(), 'ae-writes-'));
  roots.push(root);
  cpSync(fixture, root, { recursive: true });
  // The browser suite's effort with stories left to settle; these tests seed their own candidates.
  rmSync(join(root, 'docs/efforts/2026-11-09-10-05-harbor.md'));
  mkdirSync(join(root, 'docs/efforts/templates'), { recursive: true });
  cpSync(join(starter, 'repo/docs/efforts/templates/effort.md.template'), join(root, 'docs/efforts/templates/effort.md.template'));
  // A stand-in for `rzm agent next-id`: EFF-<stamp> from the prospective file name.
  const fake = join(root, '.fake-rzm');
  writeFileSync(fake, `#!/bin/sh\nfor a; do p="$a"; done\nb=$(basename "$p" .md)\necho "{\\"next\\":\\"EFF-$(echo "$b" | cut -c1-16)\\"}"\n`);
  chmodSync(fake, 0o755);
  if (gitInit) {
    sh(root, 'init', '-q', '-b', 'main');
    sh(root, 'add', '-A');
    sh(root, 'commit', '-q', '-m', 'seed (#1)');
  }
  return root;
}

function sh(root, ...args) {
  return execFileSync('git', ['-c', 'user.name=Test', '-c', 'user.email=test@example.com', '-c', 'commit.gpgsign=false', '-c', 'core.autocrlf=false', ...args], { cwd: root, encoding: 'utf8' });
}

function action(root, name, input, now = NOW) {
  const result = spawnSync(process.execPath, [join(scripts, `write-${name}.mjs`)], {
    cwd: root, input: JSON.stringify(input), encoding: 'utf8',
    env: { ...process.env, AE_WRITE_NOW: now, RZM: join(root, '.fake-rzm') },
  });
  const out = { status: result.status, stderr: result.stderr.trim() };
  if (result.status === 0) out.json = JSON.parse(result.stdout);
  return out;
}

const read = (root, path) => readFileSync(join(root, path), 'utf8');
const ok = (r) => { assert.equal(r.status, 0, r.stderr); return r.json; };
/** Preview, then apply with the preview's plan. */
const apply = (root, name, input) => ok(action(root, name, { ...input, 'dry-run': false, plan: ok(action(root, name, input)).plan }));

test('effort-new previews, applies exactly the preview, and refuses a second create', { skip: process.platform === 'win32' && 'the fake rzm is a shell script' }, () => {
  const root = repo();
  const input = { title: 'Recover saved itineraries', summary: 'Deliver story C', specs: ['SPEC-9001'], stories: ['SPEC-9001-US3'] };
  const preview = ok(action(root, 'effort-new', input));
  assert.equal(preview.dryRun, true);
  assert.equal(preview.edits.length, 1);
  const created = preview.edits[0];
  assert.match(created.path, /^docs\/efforts\/\d{4}-\d{2}-\d{2}-\d{2}-\d{2}-recover-saved-itineraries\.md$/);
  assert.equal(preview.id, `EFF-${created.path.slice(13, 29)}`);
  assert.ok(!existsSync(join(root, created.path)), 'dry-run writes nothing');
  const body = created.after;
  assert.match(body, /^status: planned$/m);
  assert.match(body, new RegExp(`^id: "${preview.id}"$`, 'm'));
  assert.match(body, /^created-at: "2026-12-04T15:30:00Z"$/m);
  assert.match(body, /^governing-specs: \["\[\[docs\/specs\/experience\/harbor-booking\|SPEC-9001\]\]"\]$/m);
  assert.match(body, /- \[\[docs\/specs\/experience\/harbor-booking#\^SPEC-9001-US3\|SPEC-9001-US3\]\]: Passenger outcome C/);
  assert.doesNotMatch(body, /plan-approved-by/);
  assert.doesNotMatch(body, /\{\{/);

  const applied = ok(action(root, 'effort-new', { ...input, 'dry-run': false, plan: preview.plan }));
  assert.deepEqual(applied.edits, preview.edits);
  assert.equal(read(root, created.path), created.after);

  const again = action(root, 'effort-new', { ...input, 'dry-run': false });
  assert.equal(again.status, 2);
  assert.match(again.stderr, /already exists/);
});

test('an apply reuses the preview\'s clock, so a later clock still matches the plan', { skip: process.platform === 'win32' && 'the fake rzm is a shell script' }, () => {
  const LATER = '2026-12-05T09:45:12Z';
  const root = repo();
  const input = { title: 'Later apply', summary: 'Clock moves between preview and apply', stories: ['SPEC-9001-US3'] };
  const preview = ok(action(root, 'effort-new', input));
  const applied = ok(action(root, 'effort-new', { ...input, 'dry-run': false, plan: preview.plan }, LATER));
  assert.deepEqual(applied.edits, preview.edits);
  assert.match(read(root, preview.edits[0].path), /^created-at: "2026-12-04T15:30:00Z"$/m);

  const close = { effort: 'EFF-2026-11-09-10-01', 'carry-forward': 'Moved to an owed check by the lead' };
  const closePreview = ok(action(root, 'effort-close', close));
  ok(action(root, 'effort-close', { ...close, 'dry-run': false, plan: closePreview.plan }, LATER));
  assert.match(read(root, PLANNED), /^closed-at: "2026-12-04T15:30:00Z"$/m);

  const huge = action(root, 'decision-record', { target: PLANNED, title: 'Board by row', status: 'proposed', 'dry-run': false, plan: `abc.${'9'.repeat(20)}` });
  assert.deepEqual([huge.status, /files changed since the preview/.test(huge.stderr)], [2, true], 'a malformed plan refuses, not throws');
  const noPlan = action(root, 'decision-record', { target: PLANNED, title: 'Board by row', status: 'proposed', 'dry-run': false });
  assert.equal(noPlan.status, 2);
  assert.match(noPlan.stderr, /needs the plan from a preview/);
});

test('effort-new refuses unknown records and adds a story\'s spec to the spec set', { skip: process.platform === 'win32' && 'the fake rzm is a shell script' }, () => {
  const root = repo();
  const refused = ok(action(root, 'effort-new', { title: 'X', summary: 'Y', specs: ['SPEC-0000'], stories: ['SPEC-9001-US99'] }));
  assert.deepEqual(refused.edits, []);
  assert.deepEqual(refused.refused, ['no spec found for SPEC-0000', 'no user story found for SPEC-9001-US99']);
  const applyRefused = action(root, 'effort-new', { title: '', summary: 'Y', 'dry-run': false });
  assert.equal(applyRefused.status, 2);
  assert.match(applyRefused.stderr, /title is required/);
  const implied = ok(action(root, 'effort-new', { title: 'Story only', summary: 'Y', stories: ['^SPEC-9001-US2'] }));
  assert.match(implied.edits[0].after, /governing-specs: \["\[\[docs\/specs\/experience\/harbor-booking\|SPEC-9001\]\]"\]/);
  assert.match(implied.notes[0], /added to the spec set because SPEC-9001-US2/);
});

test('effort-close refuses until delivery, closure items, and owed checks are accounted for', () => {
  const root = repo();
  const refusals = ok(action(root, 'effort-close', { effort: 'EFF-2026-11-09-10-01', satisfy: ['SPEC-9001-US2'] })).refused;
  assert.equal(refusals.length, 2);
  assert.match(refusals[0], /1 closure item\(s\) unchecked: Inspect the installed experience\./);
  assert.match(refusals[1], /SPEC-9001-US2 is not frozen into/);

  const effort = read(root, PLANNED)
    .replace('No runtime delivery acceptance is claimed.', '')
    .replace('## Status', '## Owed Checks\n\n- [ ] Click through the booking flow #action-item\n  due:: 2026-12-10\n- [ ] Soak for three days #action-item\n  assignee:: [[Pat Lee]]\n\n## Status');
  writeFileSync(join(root, PLANNED), effort);
  const more = action(root, 'effort-close', { effort: PLANNED, 'carry-forward': 'deferred by the lead', 'dry-run': false });
  assert.equal(more.status, 2);
  assert.match(more.stderr, /Actual Delivered is empty/);
  assert.match(more.stderr, /owed check without assignee:: \(line \d+\): Click through the booking flow #action-item/);
  assert.doesNotMatch(more.stderr, /Soak/);
  assert.equal(read(root, PLANNED), effort, 'a refused apply writes nothing');

  const workspace = ok(action(root, 'effort-close', { effort: 'docs/efforts/harbor-explicit/work-log.md' }));
  assert.match(workspace.refused[0], /closes Markdown EffortNote records/);
  const archived = ok(action(root, 'effort-close', { effort: 'EFF-2026-11-09-10-04' }));
  assert.match(archived.refused[0], /archived/);
});

test('effort-close applies minimal edits, flips only named frozen stories, and is idempotent', () => {
  const root = repo();
  const spec = read(root, SPEC);
  const effort = read(root, PLANNED);
  const input = { effort: 'EFF-2026-11-09-10-01', satisfy: ['SPEC-9001-US1'], 'pull-requests': ['#12'], 'carry-forward': 'Moved to an owed check by the lead' };
  const preview = ok(action(root, 'effort-close', input));
  assert.equal(preview.refused, undefined);
  assert.deepEqual(preview.edits.map((e) => [e.path, e.before ?? null, e.after]), [
    [SPEC, '- status:: ready', '- status:: satisfied'],
    [PLANNED, null, '\nCarried forward on 2026-12-04: Moved to an owed check by the lead'],
    [PLANNED, null, 'pull-requests: ["#12"]'],
    [PLANNED, null, 'closed-at: "2026-12-04T15:30:00Z"'],
    [PLANNED, 'status: planned', 'status: complete'],
  ]);
  assert.equal(read(root, SPEC), spec, 'dry-run writes nothing');

  const stale = action(root, 'effort-close', { ...input, 'dry-run': false, plan: 'not-the-preview' });
  assert.equal(stale.status, 2);
  assert.match(stale.stderr, /files changed since the preview/);

  ok(action(root, 'effort-close', { ...input, 'dry-run': false, plan: preview.plan }));
  assert.equal(read(root, SPEC), spec.replace(/(### US1[\s\S]*?- status:: )ready/, '$1satisfied'));
  assert.equal(read(root, PLANNED), effort
    .replace('status: planned', 'status: complete')
    .replace('governing-specs: ["[[docs/specs/experience/harbor-booking.md]]"]\n', '$&pull-requests: ["#12"]\nclosed-at: "2026-12-04T15:30:00Z"\n')
    .replace('- [ ] Inspect the installed experience.\n', '$&\nCarried forward on 2026-12-04: Moved to an owed check by the lead\n'));
  assert.doesNotMatch(read(root, PLANNED), /plan-approved-by/);

  const rerun = ok(action(root, 'effort-close', { ...input, 'dry-run': false }));
  assert.deepEqual(rerun.edits, []);
  assert.match(rerun.notes[0], /already closed/);
  assert.deepEqual(ok(action(root, 'effort-close', { effort: input.effort, 'pull-requests': ['12', '#12'] })).edits, [], '12 and #12 are the recorded #12');
  assert.deepEqual(ok(action(root, 'effort-close', { effort: input.effort, 'pull-requests': ['13', '#13'] })).edits.map((e) => e.after), ['pull-requests: ["#12","#13"]']);
});

test('settle lists stories frozen into landed complete efforts and flips them', () => {
  const root = repo({ gitInit: true });
  const complete = 'docs/efforts/2026-11-09-10-03-harbor.md';
  writeFileSync(join(root, complete), read(root, complete).replace('|Satisfied story D]]', '|Satisfied story D]]\n- [[docs/specs/experience/harbor-booking.md#^SPEC-9001-US3|Story C]]'));
  sh(root, 'commit', '-q', '-am', 'Freeze story C (#7)');
  // Complete only on a branch: not landed, so not listed.
  sh(root, 'checkout', '-q', '-b', 'feature');
  const active = 'docs/efforts/2026-11-09-10-02-harbor.md';
  writeFileSync(join(root, active), read(root, active).replace('status: active', 'status: complete'));
  sh(root, 'commit', '-q', '-am', 'close on branch');

  const preview = ok(action(root, 'settle', {}));
  assert.deepEqual(preview.read, { git: true, defaultBranch: 'main' });
  assert.equal(preview.stories.length, 1);
  const [row] = preview.stories;
  assert.equal(row.story, 'SPEC-9001-US3');
  assert.equal(row.status, 'ready');
  assert.equal(row.efforts[0].id, 'EFF-2026-11-09-10-03');
  assert.match(row.efforts[0].landed, /^[0-9a-f]{12}$/);
  assert.deepEqual([row.efforts[0].pullRequests, row.efforts[0].prSource], [[], 'unknown'], 'the root commit that seeded every record delivered none of them');
  assert.deepEqual(preview.edits.map((e) => e.after), ['- status:: satisfied']);

  assert.deepEqual(ok(action(root, 'settle', { stories: ['SPEC-9001-US1'] })).edits, []);
  ok(action(root, 'settle', { 'dry-run': false, plan: preview.plan }));
  assert.match(read(root, SPEC), /### US3[\s\S]*?- status:: satisfied/);
  assert.deepEqual(ok(action(root, 'settle', {})).stories, []);
});

test('a whole-corpus settle lists a capped sample beside counts and no plan; the full preview\'s plan applies every edit', () => {
  const root = repo({ gitInit: true });
  const complete = 'docs/efforts/2026-11-09-10-03-harbor.md';
  const ns = Array.from({ length: 22 }, (_, i) => i + 10);
  writeFileSync(join(root, SPEC), read(root, SPEC) + ns.map((n) => `\n### US${n} - Story ${n}\n\n- id:: ^SPEC-9001-US${n}\n- status:: ready\n`).join(''));
  writeFileSync(join(root, complete), read(root, complete).replace('|Satisfied story D]]', `|Satisfied story D]]\n${ns.map((n) => `- [[${SPEC}#^SPEC-9001-US${n}|US${n}]]`).join('\n')}`));
  sh(root, 'commit', '-q', '-am', 'Freeze 22 stories (#9)');

  const preview = ok(action(root, 'settle', {}));
  assert.deepEqual([preview.stories.length, preview.edits.length, preview.plan], [20, 20, null], 'a capped preview issues no token');
  assert.deepEqual(preview.counts, { stories: 22, link: 22, text: 0, edits: 22, bySpec: { [SPEC]: 22 } });
  assert.match(preview.notes.join('\n'), /showing 20 of 22 stories and 20 of 22 edits; pass full: true/);
  const full = ok(action(root, 'settle', { full: true }));
  assert.deepEqual([full.stories.length, full.edits.length], [22, 22]);
  assert.match(full.plan, /^[0-9a-f]{16}\.\d+$/);
  assert.equal(ok(action(root, 'settle', { stories: ns.map((n) => `SPEC-9001-US${n}`) })).stories.length, 22, 'naming stories lists them all');
  assert.equal(action(root, 'settle', { 'dry-run': false }).status, 2, 'no token, no apply');
  ok(action(root, 'settle', { 'dry-run': false, plan: full.plan }));
  assert.equal((read(root, SPEC).match(/- status:: satisfied/g) ?? []).length, 23, 'all 22 flipped, beside the satisfied US4');
});

test('settle refuses without landing evidence', () => {
  const root = repo();
  const result = ok(action(root, 'settle', {}));
  assert.deepEqual(result.edits, []);
  assert.match(result.refused[0], /landing evidence not read \(not a Git repository\)/);
});

test('settle reads frozen scope from the default branch with the model\'s reader', () => {
  const root = repo({ gitInit: true });
  const complete = 'docs/efforts/2026-11-09-10-03-harbor.md';
  const link = (n, label) => `[[docs/specs/experience/harbor-booking.md#^SPEC-9001-US${n}|${label}]]`;
  // Landed: a plain-text id counts; a link after an exclusion line does not.
  writeFileSync(join(root, complete), read(root, complete).replace(`${link(4, 'Satisfied story D')}`, `${link(4, 'Satisfied story D')}\n- SPEC-9001.US3 - recover itineraries\n\nExplicitly excluded:\n- ${link(1, 'Story A')}`));
  sh(root, 'commit', '-q', '-am', 'Freeze story C (#7)');
  // Only on a branch, committed and in the working copy: never settled.
  sh(root, 'checkout', '-q', '-b', 'feature');
  writeFileSync(join(root, complete), read(root, complete).replace('- SPEC-9001.US3', `- ${link(2, 'Story B')}\n- SPEC-9001.US3`));
  sh(root, 'commit', '-q', '-am', 'widen scope on a branch');

  const preview = ok(action(root, 'settle', {}));
  assert.deepEqual(preview.stories.map((r) => [r.story, r.evidence]), [['SPEC-9001-US3', 'text']]);
  assert.deepEqual(preview.edits, [], 'a plain-text id is listed, not flipped in bulk');
  assert.match(preview.notes.join('\n'), /frozen only as plain-text ids and not flipped; name them in stories to settle them: SPEC-9001-US3/);
  assert.deepEqual(ok(action(root, 'settle', { stories: ['SPEC-9001.US3'] })).edits.map((e) => e.after), ['- status:: satisfied'], 'naming it settles it');
  assert.deepEqual(ok(action(root, 'settle', { effort: complete })).stories.map((r) => r.story), ['SPEC-9001-US3']);
  assert.deepEqual(ok(action(root, 'settle', { effort: `[[${complete.replace(/\.md$/, '')}|the harbor effort]]` })).stories.map((r) => r.story), ['SPEC-9001-US3'], 'a wikilink names the effort');
  assert.match(ok(action(root, 'settle', { effort: 'EFF-NOPE' })).refused[0], /no effort on main matches EFF-NOPE/);

  writeFileSync(join(root, PLANNED), read(root, PLANNED).replace(link(1, 'Story A'), `Explicitly excluded:\n${link(1, 'Story A')}`));
  const close = ok(action(root, 'effort-close', { effort: PLANNED, satisfy: ['SPEC-9001-US1'], 'carry-forward': 'x' }));
  assert.match(close.refused.at(-1), /SPEC-9001-US1 is not frozen into/);
});

test('decision-record appends items, creates the section, supersedes, and stays idempotent', () => {
  const root = repo();
  const spec = read(root, SPEC);
  const first = { target: 'SPEC-9001', title: 'Keep itineraries local-first', status: 'accepted', by: 'Pat Lee', question: 'Where do saved itineraries live?', why: 'Offline recovery matters\nmore than sync' };
  const preview = ok(action(root, 'decision-record', first));
  assert.equal(preview.edits[0].after, '\n## Decisions\n\n- Keep itineraries local-first\n  status:: accepted\n  decided:: 2026-12-04\n  by:: Pat Lee\n  question:: Where do saved itineraries live?\n  why:: Offline recovery matters more than sync');
  apply(root, 'decision-record', first);
  assert.equal(read(root, SPEC), `${spec}${preview.edits[0].after}\n`);

  const second = { target: SPEC, title: 'Sync itineraries through the account', status: 'accepted', by: 'Pat Lee', supersedes: 'Keep itineraries local-first' };
  const replaced = apply(root, 'decision-record', second);
  assert.deepEqual(replaced.edits.map((e) => e.after), ['  status:: superseded', '- Sync itineraries through the account\n  status:: accepted\n  decided:: 2026-12-04\n  by:: Pat Lee\n  supersedes:: Keep itineraries local-first']);
  assert.match(read(root, SPEC), /why:: Offline recovery matters more than sync\n- Sync itineraries/);

  assert.deepEqual(ok(action(root, 'decision-record', { ...second, 'dry-run': false })).edits, [], 'an apply with nothing to do needs no plan');
  const proposed = ok(action(root, 'decision-record', { target: PLANNED, title: 'Pick a boarding order', status: 'proposed', question: 'Families first?' }));
  assert.doesNotMatch(proposed.edits[0].after, /decided::/);
  const refused = ok(action(root, 'decision-record', { target: PLANNED, title: 'Ship it', status: 'accepted' }));
  assert.deepEqual(refused.refused, ['an accepted decision needs by: the person who decided']);
});

test('decision-record ignores example items in fenced code and HTML comments', () => {
  const root = repo();
  writeFileSync(join(root, SPEC), `${read(root, SPEC)}\n## Decisions\n\nThe format:\n\n\`\`\`md\n- Use tabs\n  status:: proposed\n\`\`\`\n<!--\n- Use spaces\n  status:: accepted\n-->\n`);
  const accepted = ok(action(root, 'decision-record', { target: SPEC, title: 'Use tabs', status: 'accepted', by: 'Pat Lee' }));
  assert.deepEqual(accepted.edits.map((e) => e.after.trim()), ['- Use tabs\n  status:: accepted\n  decided:: 2026-12-04\n  by:: Pat Lee'], 'the fenced example is not the proposal');
  const proposed = ok(action(root, 'decision-record', { target: SPEC, title: 'Use spaces', status: 'proposed' }));
  assert.deepEqual([proposed.notes ?? [], proposed.edits.map((e) => e.after.trim())], [[], ['- Use spaces\n  status:: proposed']], 'a commented example is not already recorded');
});

test('write actions refuse records outside their folders and the repository', { skip: process.platform === 'win32' && 'symlinks need privileges' }, () => {
  const root = repo();
  const outside = mkdtempSync(join(tmpdir(), 'ae-outside-'));
  roots.push(outside);
  const stray = read(root, PLANNED).replace('EFF-2026-11-09-10-01', 'EFF-OUTSIDE');
  mkdirSync(join(outside, 'docs/efforts'), { recursive: true });
  writeFileSync(join(outside, 'docs/efforts/stray.md'), stray);
  symlinkSync(join(outside, 'docs/efforts/stray.md'), join(root, 'docs/efforts/linked.md'));
  symlinkSync(join(outside, 'docs/efforts'), join(root, 'docs/specs/linked'));
  writeFileSync(join(root, 'notes.md'), read(root, PLANNED));
  const relativeOut = `${join('..', outside.split('/').pop(), 'docs/efforts/stray.md')}`;
  for (const target of [relativeOut, join(outside, 'docs/efforts/stray.md'), 'docs/efforts/linked.md', 'docs/specs/linked/stray.md', 'notes.md', 'docs/efforts/../../notes.md', 'EFF-OUTSIDE']) {
    const result = ok(action(root, 'decision-record', { target, title: 'Escape', status: 'proposed' }));
    assert.deepEqual(result.edits, [], target);
    assert.match(result.refused[0], /no spec, effort, or decision log found/, target);
    assert.match(ok(action(root, 'effort-close', { effort: target, 'carry-forward': 'x' })).refused[0], /no effort found/, target);
  }
  assert.equal(readFileSync(join(outside, 'docs/efforts/stray.md'), 'utf8'), stray);
});

test('decision-record appends after prose in an existing Decisions section', () => {
  const root = repo();
  writeFileSync(join(root, PLANNED), read(root, PLANNED).replace('## Status', '## Decisions\n\nThe lead chose the harbor route in chat.\n\n## Status'));
  const result = apply(root, 'decision-record', { target: PLANNED, title: 'Board by row', status: 'proposed' });
  assert.equal(result.edits[0].after, '\n- Board by row\n  status:: proposed');
  assert.match(read(root, PLANNED), /chose the harbor route in chat\.\n\n- Board by row\n  status:: proposed\n\n## Status/);
});

test('effort-close needs a named owner and its own carry-forward note', () => {
  const root = repo();
  const base = read(root, PLANNED).replace('- [ ] Inspect the installed experience.', '- [ ] Inspect the installed experience; nothing carried forward.')
    .replace('## Status', '## Owed Checks\n\n- [ ] Soak for three days #action-item\n  assignee::\n  due:: 2026-12-10\n\n## Status');
  writeFileSync(join(root, PLANNED), base);
  const refused = ok(action(root, 'effort-close', { effort: PLANNED })).refused;
  assert.ok(refused.some((r) => /closure item\(s\) unchecked/.test(r)), 'wording inside an item is not a carry-forward note');
  assert.ok(refused.some((r) => /owed check without assignee/.test(r)), 'a blank assignee is no owner');

  writeFileSync(join(root, PLANNED), base.replace('  assignee::\n', '  assignee:: [[Pat Lee]]\n')
    .replace('nothing carried forward.\n', 'nothing carried forward.\nCarried forward on 2026-12-01: deferred by Pat Lee\n'));
  assert.equal(ok(action(root, 'effort-close', { effort: PLANNED })).refused, undefined, 'an existing note covers the unchecked item');
  const again = ok(action(root, 'effort-close', { effort: PLANNED, 'carry-forward': 'deferred by Pat Lee' }));
  assert.ok(!again.edits.some((e) => /Carried forward/.test(e.after)), 'the same reason is not recorded twice');
  const fresh = ok(action(root, 'effort-close', { effort: PLANNED, 'carry-forward': 'soak moved to release week by Pat Lee' }));
  assert.ok(fresh.edits.some((e) => /Carried forward on 2026-12-04: soak moved/.test(e.after)), 'a new reason is recorded');

  writeFileSync(join(root, SPEC), read(root, SPEC).replace(/(### US1[\s\S]*?- status::) ready/, '$1'));
  const blank = ok(action(root, 'effort-close', { effort: PLANNED, satisfy: ['SPEC-9001.US1'] }));
  assert.ok(blank.edits.some((e) => e.before === '- status::' && e.after === '- status:: satisfied'), 'a blank story status is set, not skipped');
});

test('decision-record reads nested fields and path-typed logs, and accepts a proposal in place', () => {
  const root = repo();
  mkdirSync(join(root, 'docs/decisions'), { recursive: true });
  const log = 'docs/decisions/platform.md';
  writeFileSync(join(root, log), '---\nsummary: "Platform calls"\n---\n# Platform\n\n## Decisions\n\n- **D1 - One queue** Use one queue.\n  - status:: accepted\n  - decided:: 2026-11-01\n- **D2 - Keep SQLite** No status recorded.\n- **D3 - Pick a region**\n  - status:: proposed\n  - question:: Which region?\n');
  writeFileSync(join(root, 'docs/decisions/README.md'), '---\nsummary: "Hub"\n---\n# Decisions\n');
  assert.match(ok(action(root, 'decision-record', { target: 'docs/decisions/README.md', title: 'X', status: 'proposed' })).refused[0], /untyped/, 'the README is the hub, not a log');

  const two = apply(root, 'decision-record', { target: log, title: 'D4 - Two queues', status: 'accepted', by: 'Pat Lee', supersedes: 'D1 - One queue' });
  assert.deepEqual([two.edits[0].before, two.edits[0].after], ['  - status:: accepted', '  - status:: superseded']);
  const postgres = apply(root, 'decision-record', { target: log, title: 'D5 - Postgres', status: 'accepted', by: 'Pat Lee', supersedes: '**D2 - Keep SQLite**' });
  assert.equal(postgres.edits[0].after, '  status:: superseded', 'a decision without a status reads as accepted');

  const accepted = apply(root, 'decision-record', { target: log, title: 'D3 - Pick a region', status: 'accepted', by: 'Pat Lee', why: 'Latency' });
  assert.deepEqual(accepted.edits.map((e) => e.after), ['  - status:: accepted', '  - decided:: 2026-12-04\n  - by:: Pat Lee\n  - why:: Latency']);
  assert.deepEqual(ok(action(root, 'decision-record', { target: log, title: '**D3 - Pick a region**', status: 'accepted', by: 'Pat Lee', 'dry-run': false })).edits, [], 'an accepted repeat is a no-op');
  assert.match(read(root, log), /- \*\*D3 - Pick a region\*\*\n {2}- status:: accepted\n {2}- question:: Which region\?\n {2}- decided:: 2026-12-04/);
});

test('a write that fails on its second file leaves the first untouched', { skip: (process.platform === 'win32' || process.getuid?.() === 0) && 'needs a non-root POSIX user' }, () => {
  const root = repo();
  const input = { effort: 'EFF-2026-11-09-10-01', satisfy: ['SPEC-9001-US1'], 'carry-forward': 'deferred by the lead' };
  const preview = ok(action(root, 'effort-close', input));
  assert.deepEqual([...new Set(preview.edits.map((e) => e.path))].sort(), [PLANNED, SPEC].sort());
  const effort = read(root, PLANNED);
  const specDir = join(root, dirname(SPEC));
  chmodSync(specDir, 0o555);
  try {
    const result = action(root, 'effort-close', { ...input, 'dry-run': false, plan: preview.plan });
    assert.equal(result.status, 2);
    assert.match(result.stderr, /nothing was written/);
  } finally {
    chmodSync(specDir, 0o755);
  }
  assert.equal(read(root, PLANNED), effort);
});

test('a link label, a duplicate frozen section, or a range never selects a story', () => {
  const root = repo({ gitInit: true });
  // Closure: the frozen link targets US1 and its label mentions US2.
  writeFileSync(join(root, PLANNED), read(root, PLANNED).replace('|Story A]]', '|Story A, after SPEC-9001-US2]]'));
  const close = ok(action(root, 'effort-close', { effort: PLANNED, satisfy: ['SPEC-9001-US2'], 'carry-forward': 'x' }));
  assert.match(close.refused.at(-1), /SPEC-9001-US2 is not frozen into/);

  // Settlement: a complete workspace with two frozen story sections, and a complete note naming a range.
  const entry = 'docs/efforts/harbor-duplicate/2026-11-09-11-05-effort.html';
  writeFileSync(join(root, entry), read(root, entry).replace('"status": "active"', '"status": "complete"'));
  const complete = 'docs/efforts/2026-11-09-10-03-harbor.md';
  writeFileSync(join(root, complete), read(root, complete).replace('|Satisfied story D]]', '|Satisfied story D]]\n\nAll of SPEC-9001 (`^SPEC-9001-US1` through `^SPEC-9001-US3`).'));
  sh(root, 'commit', '-q', '-am', 'close the duplicate workspace (#8)');
  const preview = ok(action(root, 'settle', {}));
  assert.deepEqual(preview.stories, [], 'neither duplicate section nor a range endpoint is read');
  assert.match(preview.notes.join('\n'), /EFF-2026-11-09-11-05: frozen scope not read \(2 Stories In Scope \(Frozen\) sections; neither is read\)/);
  assert.match(preview.notes.join('\n'), /EFF-2026-11-09-10-03 names a story range/);
  writeFileSync(join(root, PLANNED), read(root, PLANNED).replace('## Plan Approval', '## Stories In Scope (Frozen)\n\n[[docs/specs/experience/harbor-booking.md#^SPEC-9001-US2|Story B]]\n\n## Plan Approval'));
  assert.match(ok(action(root, 'effort-close', { effort: PLANNED, satisfy: ['SPEC-9001-US1'], 'carry-forward': 'x' })).refused.at(-1), /more than one Stories In Scope \(Frozen\) section/);
});

test('settle cites the delivering pull request, never one that only added a planned effort', () => {
  const root = repo({ gitInit: true });
  writeFileSync(join(root, PLANNED), read(root, PLANNED).replace('status: planned', 'status: complete'));
  sh(root, 'commit', '-q', '-am', 'Close the harbor effort (#7)');
  const closed = ok(action(root, 'settle', {}));
  const [row] = closed.stories;
  assert.deepEqual([row.story, row.efforts[0].pullRequests, row.efforts[0].prSource], ['SPEC-9001-US1', ['#7'], 'closure']);
  assert.notEqual(row.efforts[0].landed, row.efforts[0].closed, 'landed in the seed commit, closed later');
  assert.match(closed.edits[0].summary, /delivered by EFF-2026-11-09-10-01 \(closed in #7\)/);

  writeFileSync(join(root, PLANNED), read(root, PLANNED).replace('No runtime delivery acceptance is claimed.', 'Delivered in #5 and [#6](https://example.test/o/r/pull/6); see ^SPEC-9001-US1.'));
  sh(root, 'commit', '-q', '-am', 'Record delivery (#8)');
  assert.deepEqual(ok(action(root, 'settle', {})).stories[0].efforts[0].pullRequests, ['#5', '#6'], 'Actual Delivered names them');

  writeFileSync(join(root, PLANNED), read(root, PLANNED).replace('status: complete', 'status: complete\npull-requests: ["41"]'));
  sh(root, 'commit', '-q', '-am', 'Record pull requests');
  const recorded = ok(action(root, 'settle', {})).stories[0].efforts[0];
  assert.deepEqual([recorded.pullRequests, recorded.prSource], [['#41'], 'recorded']);

  // A complete effort whose closing commit names no pull request says so.
  const direct = repo({ gitInit: true });
  writeFileSync(join(direct, PLANNED), read(direct, PLANNED).replace('status: planned', 'status: complete'));
  sh(direct, 'commit', '-q', '-am', 'close directly');
  const unknown = ok(action(direct, 'settle', {}));
  assert.deepEqual(unknown.stories[0].efforts[0].prSource, 'unknown');
  assert.match(unknown.edits[0].summary, /\(pull request unknown\)/);
});

test('write actions refuse a record folder that is itself a link out of the repository', { skip: process.platform === 'win32' && 'symlinks need privileges' }, () => {
  const root = repo();
  const outside = mkdtempSync(join(tmpdir(), 'ae-outside-'));
  roots.push(outside);
  cpSync(join(root, 'docs'), join(outside, 'docs'), { recursive: true });
  rmSync(join(root, 'docs/efforts'), { recursive: true });
  rmSync(join(root, 'docs/specs'), { recursive: true });
  symlinkSync(join(outside, 'docs/efforts'), join(root, 'docs/efforts'));
  symlinkSync(join(outside, 'docs/specs'), join(root, 'docs/specs'));
  const before = read(root, PLANNED);
  assert.match(ok(action(root, 'effort-close', { effort: 'EFF-2026-11-09-10-01', 'carry-forward': 'deferred by the lead' })).refused[0], /no effort found/, 'id lookup');
  assert.match(ok(action(root, 'decision-record', { target: 'SPEC-9001', title: 'Escape', status: 'proposed' })).refused[0], /no spec, effort, or decision log found/);
  const created = ok(action(root, 'effort-new', { title: 'Escape', summary: 'Y', stories: ['SPEC-9001-US1'] }));
  assert.deepEqual(created.edits, []);
  assert.match(created.refused.join('; '), /no user story found for SPEC-9001-US1/, 'story index enumeration');
  assert.equal(readFileSync(join(outside, PLANNED), 'utf8'), before);
});

test('effort-close needs a carry-forward that gives a reason, and an owed check\'s own assignee', () => {
  const root = repo();
  const base = read(root, PLANNED).replace('- [ ] Inspect the installed experience.', '- [ ] Inspect the installed experience.\nCarried forward:');
  writeFileSync(join(root, PLANNED), base);
  assert.ok(ok(action(root, 'effort-close', { effort: PLANNED })).refused.some((r) => /closure item\(s\) unchecked/.test(r)), 'a bare label waives nothing');
  assert.match(ok(action(root, 'effort-close', { effort: PLANNED, 'carry-forward': 'n/a' })).refused.join(), /gives no reason/);

  writeFileSync(join(root, PLANNED), base.replace('Carried forward:', 'Carried forward: deferred to release week by Pat Lee')
    .replace('## Status', '## Owed Checks\n\n- [ ] Click through the booking flow #action-item\n  - [ ] Record the result #action-item\n    assignee:: [[Pat Lee]]\n\n## Status'));
  const refused = ok(action(root, 'effort-close', { effort: PLANNED })).refused;
  assert.deepEqual(refused.map((r) => r.replace(/\(line \d+\)/, '')), ['owed check without assignee:: : Click through the booking flow #action-item'], 'a nested item\'s assignee is its own');
});

test('accepting a proposal applies the decider\'s fields and shows what they replace', () => {
  const root = repo();
  writeFileSync(join(root, PLANNED), read(root, PLANNED).replace('## Status', '## Decisions\n\n- Board by row\n  status:: proposed\n  decided::\n  why:: Lower cost\n\n## Status'));
  const accepted = apply(root, 'decision-record', { target: PLANNED, title: 'Board by row', status: 'accepted', by: '[[Pat Lee]]', why: 'Accessibility is required' });
  assert.deepEqual(accepted.edits.map((e) => [e.before ?? null, e.after]), [
    ['  status:: proposed', '  status:: accepted'],
    ['  decided::', '  decided:: 2026-12-04'],
    ['  why:: Lower cost', '  why:: Accessibility is required'],
    [null, '  by:: [[Pat Lee]]'],
  ]);
  assert.match(read(root, PLANNED), /- Board by row\n {2}status:: accepted\n {2}decided:: 2026-12-04\n {2}why:: Accessibility is required\n {2}by:: \[\[Pat Lee\]\]/);
  assert.match(ok(action(root, 'decision-record', { target: PLANNED, title: 'Pick a gate', status: 'proposed', by: 'Pat Lee' })).notes[0], /plain text, not a \[\[Person\]\] link/);
});

test('effort-new refuses when the template has no section for the stories it was asked to freeze', { skip: process.platform === 'win32' && 'the fake rzm is a shell script' }, () => {
  const root = repo();
  const template = 'docs/efforts/templates/effort.md.template';
  writeFileSync(join(root, template), read(root, template).replace('## Stories In Scope (Frozen)', '## Scope'));
  const input = { title: 'Lost scope', summary: 'Y', stories: ['SPEC-9001-US3'] };
  const r = ok(action(root, 'effort-new', input));
  assert.deepEqual(r.edits, []);
  assert.match(r.refused[0], /no "## Stories In Scope \(Frozen\)" section, so the 1 selected link\(s\) cannot be frozen/);
  assert.equal(action(root, 'effort-new', { ...input, 'dry-run': false, plan: r.plan }).status, 2, 'nothing applies');
});

test('effort-close reads numbered and plus task items as closure items, and skips fenced examples', () => {
  const root = repo();
  writeFileSync(join(root, PLANNED), read(root, PLANNED).replace('- [ ] Inspect the installed experience.',
    '```md\n- [ ] An example in a fence.\n```\n1. [ ] Inspect the installed experience.\n+ [x] Tag the release.'));
  const refused = ok(action(root, 'effort-close', { effort: PLANNED })).refused;
  assert.ok(refused.includes('1 closure item(s) unchecked: Inspect the installed experience.; check them or pass carry-forward with the reason and authority'), refused.join('\n'));
});

test('write actions refuse the whole write set when source ownership marks a path read-only', () => {
  const root = repo();
  const spec = read(root, SPEC);
  const decision = { target: 'SPEC-9001', title: 'Keep itineraries local-first', status: 'proposed' };
  mkdirSync(join(root, '.rhizome'), { recursive: true });
  writeFileSync(join(root, '.rhizome/source-ownership.yml'), 'sources:\n  - owner: Product team\n    reason: Specs are edited in the product tracker.\n    paths:\n      - docs/specs/**\n');
  const preview = ok(action(root, 'decision-record', decision));
  assert.deepEqual(preview.refused, [`${SPEC} is read-only (Product team): Specs are edited in the product tracker.`]);
  const applied = action(root, 'decision-record', { ...decision, 'dry-run': false, plan: preview.plan });
  assert.equal(applied.status, 2);
  assert.match(applied.stderr, /read-only \(Product team\)/);
  assert.equal(read(root, SPEC), spec);

  writeFileSync(join(root, '.rhizome/source-ownership.yml'), 'sources:\n  - owner: Product team\n');
  assert.match(ok(action(root, 'decision-record', decision)).refused[0], /source ownership/, 'an unreadable declaration refuses writes');
  writeFileSync(join(root, '.rhizome/source-ownership.yml'), 'sources:\n  - owner: Ops\n    reason: Runbooks live elsewhere.\n    paths: [docs/runbooks/**]\n');
  assert.equal(ok(action(root, 'decision-record', decision)).refused, undefined, 'paths owned elsewhere leave records writable');
});

test('write actions read a CRLF note and write it back as CRLF', () => {
  const root = repo();
  writeFileSync(join(root, PLANNED), read(root, PLANNED).replace(/\r?\n/g, '\r\n'));
  apply(root, 'decision-record', { target: PLANNED, title: 'Board by row', status: 'proposed' });
  apply(root, 'effort-close', { effort: PLANNED, 'carry-forward': 'deferred by Pat Lee' });
  const after = read(root, PLANNED);
  assert.doesNotMatch(after, /[^\r]\n/, 'every line still ends in CRLF');
  assert.match(after, /\r\n## Decisions\r\n\r\n- Board by row\r\n {2}status:: proposed\r\n/);
  assert.match(after, /^status: complete\r$/m);
});

test('id lists accept commas, and a comma in a link label is part of the label', { skip: process.platform === 'win32' && 'the fake rzm is a shell script' }, () => {
  const root = repo();
  const input = { title: 'Two stories', summary: 'Both.' };
  const { edits, refused } = ok(action(root, 'effort-new', { ...input, stories: ['SPEC-9001-US1,SPEC-9001-US3'] }));
  assert.equal(refused, undefined);
  assert.match(edits[0].after, /#\^SPEC-9001-US1\|[\s\S]*#\^SPEC-9001-US3\|/);
  const labelled = '[[docs/specs/experience/harbor-booking.md#^SPEC-9001-US1|Find, then book]],[[docs/specs/experience/harbor-booking.md#^SPEC-9001-US3|Pay, or leave]]';
  assert.equal(ok(action(root, 'effort-new', { ...input, stories: labelled })).edits[0].after, edits[0].after);

  const path = 'docs/specs/experience/search, ranking.md';
  writeFileSync(join(root, path), read(root, SPEC).replaceAll('SPEC-9001', 'SPEC-9002'));
  const byId = ok(action(root, 'effort-new', { ...input, specs: ['SPEC-9001,SPEC-9002'] }));
  assert.match(byId.edits[0].after, /search, ranking\|SPEC-9002/);
  const byPath = ok(action(root, 'effort-new', { ...input, specs: [SPEC, path] }));
  assert.deepEqual(byPath.edits, byId.edits);
});

test('effort-close names each frozen story it leaves unsettled, in the preview and after applying', () => {
  const root = repo();
  const input = { effort: 'EFF-2026-11-09-10-01', 'carry-forward': 'Moved to an owed check by the lead' };
  const note = /^1 frozen story stays unsettled: SPEC-9001-US1 \(ready\)\. .*--satisfy SPEC-9001-US1;/;
  const preview = ok(action(root, 'effort-close', input));
  assert.match(preview.notes.join('\n'), note);
  const applied = ok(action(root, 'effort-close', { ...input, 'dry-run': false, plan: preview.plan }));
  assert.match(applied.notes.join('\n'), note);
  assert.deepEqual(applied.frozenNotSatisfied, ['SPEC-9001-US1']);
  assert.match(read(root, SPEC), /### US1[\s\S]*?- status:: ready/, 'nothing is settled unasked');
  assert.equal(ok(action(root, 'effort-close', { ...input, satisfy: 'SPEC-9001-US1' })).notes, undefined);

  const effort = applied.effort.path;
  writeFileSync(join(root, effort), read(root, effort).replace(/(## Stories In Scope \(Frozen\)\n)/, '$1\n- SPEC-9001-US99\n'));
  const missing = ok(action(root, 'effort-close', input));
  assert.deepEqual(missing.frozenNotSatisfied, ['SPEC-9001-US1', 'SPEC-9001-US99']);
  assert.match(missing.notes.join('\n'), /1 frozen story is in no spec here: SPEC-9001-US99\./);
});
