// Run with: node --test pkg/app/cli/init/testdata/agentic-engineering/model.test.mjs
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { stageSummary, stages } from '../../templates/starters/agentic-engineering/module/views/delivery/lib/answers.mjs';
import * as m from '../../templates/starters/agentic-engineering/module/views/delivery/lib/model.mjs';

const NOW = '2026-12-04T12:00:00Z';
const ref = (path, typeName) => ({ ref: path, notePath: path, typeName });
const node = (path, frag) => ({ ref: `${path}#${frag}`, notePath: path, typeName: null });

// Spec A has three stories. EFF-1 landed complete (froze US1, US2); EFF-2 is open on the default branch;
// EFF-3 exists only on a branch with an open PR; EFF-4 is complete with an owed check.
const DATA = {
  specLike: [
    { id: 'SPEC-0001', specStatus: 'active', lastUpdated: '2026-11-01', title: 'Booking', ref: ref('docs/specs/booking.md', 'ProductSpec') },
    { id: 'SPEC-0002', specStatus: 'active', lastUpdated: null, title: 'Empty', ref: ref('docs/specs/empty.md', 'TechnicalSpec') },
  ],
  userStory: [
    { id: 'SPEC-0001-US2', status: 'draft', title: 'US2 - Change', ref: ref('docs/specs/booking.md') },
    { id: 'SPEC-0001-US1', status: 'ready', title: 'US1 - Book', ref: ref('docs/specs/booking.md') },
    { id: 'SPEC-0001-US3', status: 'ready', title: 'US3 - Cancel', ref: ref('docs/specs/booking.md') },
    { id: 'SPEC-0001-US4', status: 'satisfied', title: 'US4 - Old', ref: ref('docs/specs/booking.md') },
  ],
  effort: [
    { id: 'EFF-1', name: 'Book', status: 'complete', createdAt: '2026-11-02T10:00:00Z', planApprovedBy: 'Ada', pullRequests: [],
      closedAt: null, owner: null, followsUp: null, governingSpecs: [{ id: 'SPEC-0001' }], title: 'Book', ref: ref('docs/efforts/e1.md', 'EffortNote'),
      storiesInScopeFrozen: { content: '- [[booking#^SPEC-0001-US1|SPEC-0001.US1]]\n  - [[booking#^SPEC-0001-US1-AC1|AC1]]\n- `SPEC-0001.US2`\n\nExplicitly excluded:\n- SPEC-0001.US3' },
      closureChecklist: { content: '- [x] Gates\n- [x] Docs' }, planApproval: null },
    { id: 'EFF-2', name: 'Open one', status: 'active', createdAt: '2026-11-20T10:00:00Z', planApprovedBy: null, pullRequests: [], closedAt: null,
      owner: { displayName: 'Ada', ref: ref('people/Ada.md') }, followsUp: { id: 'EFF-1' }, governingSpecs: [], title: 'Open one',
      ref: ref('docs/efforts/e2.md', 'EffortNote'), storiesInScopeFrozen: null, closureChecklist: null, planApproval: { content: 'Approved by Ada in chat.' } },
    { id: 'EFF-4', name: 'Owed', status: 'complete', createdAt: '2026-10-01T10:00:00Z', planApprovedBy: null, pullRequests: ['41'], closedAt: null,
      owner: null, followsUp: null, governingSpecs: [{ id: 'SPEC-0002' }], title: 'Owed', ref: ref('docs/efforts/e4.md', 'EffortNote'),
      storiesInScopeFrozen: { content: 'None.' }, closureChecklist: { content: '- [ ] Release note' }, planApproval: null },
  ],
  decision: [
    { status: 'proposed', decided: null, question: 'Which queue?', by: { displayName: 'Ada', ref: ref('people/Ada.md') }, title: '**D1 - One queue** Use one queue.', ref: node('docs/specs/booking.md', 'item-1') },
    { status: null, decided: null, question: null, by: null, title: 'Plain prose decision. More text.', ref: node('docs/specs/booking.md', 'item-2') },
    { status: 'proposed', decided: null, question: null, by: { displayName: 'Bo', ref: ref('people/Bo.md') }, title: 'Bo decides', ref: node('docs/efforts/e1.md', 'item-3') },
  ],
  actionItem: [
    { done: false, due: null, assignee: { displayName: 'Ada', ref: ref('people/Ada.md') }, title: '**Click-through**: try the booking flow', ref: node('docs/efforts/e4.md', 'item-9') },
    { done: true, due: null, assignee: null, title: 'done thing', ref: node('docs/efforts/e1.md', 'item-8') },
    { done: false, due: null, assignee: null, title: 'not in an effort', ref: node('docs/meetings/x.md', 'item-7') },
  ],
};

const LIVE = {
  read: { git: true, gh: true, reason: null }, defaultBranch: 'main',
  refs: [
    { name: 'feature/cancel', kinds: ['branch', 'pr'], tip: 'abc', tipDate: '2026-12-03T10:00:00Z', worktree: null,
      pr: { number: 7, url: 'https://example.test/pr/7', state: 'OPEN', isDraft: false, checks: 'passing', reviewDecision: 'APPROVED', mergeable: 'MERGEABLE' },
      efforts: [{ path: 'docs/efforts/e3.md', change: 'added', id: 'EFF-3', name: 'Cancel', status: 'complete', stories: ['SPEC-0001-US3'], closure: { checked: 2, unchecked: 0 }, openActionItems: 0 }],
      specs: [] },
    { name: 'old/idea', kinds: ['branch'], tip: 'def', tipDate: '2026-11-01T10:00:00Z', worktree: null, pr: null,
      efforts: [{ path: 'docs/efforts/e5.md', change: 'added', id: 'EFF-5', name: 'Idea', status: 'planned', stories: [] }], specs: [] },
  ],
};

const HISTORY = {
  read: { git: true, reason: null }, defaultBranch: 'main',
  efforts: { 'docs/efforts/e1.md': { sha: '111', date: '2026-11-03T09:00:00Z', pr: 12 }, 'docs/efforts/e2.md': { sha: '222', date: '2026-11-20T11:00:00Z', pr: null },
    'docs/efforts/e4.md': { sha: '444', date: '2026-10-02T09:00:00Z', pr: null } },
  tags: [{ name: 'v1.0.0', date: '2026-11-10T00:00:00Z', release: true }, { name: 'nightly', date: '2026-12-01T00:00:00Z', release: false }],
};

const full = () => m.buildContext(m.normalizePortfolio(DATA), LIVE, HISTORY, { now: NOW });
const bare = () => m.buildContext(m.normalizePortfolio(DATA), null, null, { now: NOW });
const effort = (ctx, id) => ctx.efforts.find(e => e.id === id);
const story = (ctx, id) => ctx.portfolio.stories.find(s => s.id === id);

test('an action item labelled in bold keeps its words and its kind', () => {
  // The index titles such an item with its label alone; the checkbox line holds the check.
  const { actionItems: [a] } = m.normalizePortfolio({ actionItem: [{ title: 'Click-through', done: false,
    content: '- [ ] **Click-through**: Walk the booking flow #action-item assignee:: [[Ann]]\n  due:: 2026-11-20' }] });
  assert.equal(a.title, '**Click-through**: Walk the booking flow');
  assert.equal(a.kind, 'Click-through');
  assert.equal(m.normalizePortfolio({ actionItem: [{ title: 'Run the soak' }] }).actionItems[0].title, 'Run the soak');
});

test('helpers parse frozen scope, checklists, kinds, headings, and frontmatter', () => {
  assert.deepEqual(m.frozenStoryIds(DATA.effort[0].storiesInScopeFrozen.content), ['SPEC-0001-US1', 'SPEC-0001-US2']);
  assert.deepEqual(m.checklistCounts('- [x] a\n- [ ] b\n  - [X] c'), { checked: 2, unchecked: 1 });
  assert.equal(m.owedKind('**Click-through**: try it'), 'Click-through');
  assert.equal(m.owedKind('try it'), 'check');
  assert.equal(m.decisionHeading('**D1 - One queue** Use one queue.'), 'D1 - One queue');
  assert.equal(m.decisionHeading('Plain prose decision. More text.'), 'Plain prose decision.');
  assert.deepEqual(m.parseFrontmatter('---\nid: EFF-1\nstatus: "complete"\ngoverning-specs: ["[[a]]", "[[b]]"]\nlist:\n  - x\n  - y\nempty:\n---\n# T'),
    { id: 'EFF-1', status: 'complete', 'governing-specs': ['[[a]]', '[[b]]'], list: ['x', 'y'], empty: null });
  assert.equal(m.sectionText('# T\n## Scope\nwide\n## Plan\nsteps', 'Scope'), 'wide');
  assert.equal(m.sectionText('# T', 'Scope'), null);
  assert.ok(m.personMatches(null, 'Ada'));
  assert.ok(m.personMatches({ name: 'Ada', path: 'people/Ada.md' }, 'people/ada.md'));
  assert.ok(!m.personMatches({ name: 'Bo', path: null }, 'Ada'));
});

test('PORTFOLIO_QUERY stays within the typed-root page limit and names every root', () => {
  for (const [query, roots] of [[m.PORTFOLIO_QUERY, m.PORTFOLIO_ROOTS], [m.ACTION_ITEMS_QUERY, m.ACTION_ITEMS_ROOTS]]) {
    for (const [, n] of query.matchAll(/first: (\d+)/g)) assert.ok(Number(n) <= 5000, n);
    for (const root of roots) assert.match(query, new RegExp(`\\b${root}\\(first:`));
  }
  assert.doesNotMatch(m.PORTFOLIO_QUERY, /actionItem/, 'the optional add-on cannot fail the portfolio read');
});

test('without the action-items read, owed checks are unread rather than zero', () => {
  const { actionItem, ...rest } = DATA;
  const ctx = m.buildContext(m.normalizePortfolio(rest), LIVE, HISTORY, { now: NOW, owedReason: 'owed checks not read (add-on off)' });
  assert.equal(ctx.portfolio.efforts.length, 3, 'the portfolio still reads');
  const owed = m.needsYou(ctx).checkedSignals.find(s => s.signal === 'owed');
  assert.deepEqual([owed.read, owed.reason], [false, 'owed checks not read (add-on off)']);
  assert.equal(m.gateTrack(effort(ctx, 'EFF-4'), ctx).find(g => g.key === 'owed').state, 'unknown');
});

test('normalizePortfolio keeps summaries and defaults decision status to accepted', () => {
  const p = m.normalizePortfolio(DATA);
  assert.equal(p.specs[0].kind, 'ProductSpec');
  assert.deepEqual(p.stories.map(s => [s.specId, s.n]).slice(0, 2), [['SPEC-0001', 2], ['SPEC-0001', 1]]);
  assert.equal(p.efforts[1].planApprovalSection, true);
  assert.deepEqual(p.efforts[1].owner, { name: 'Ada', path: 'people/Ada.md' });
  assert.equal(p.efforts[1].followsUp, 'EFF-1');
  assert.deepEqual(p.efforts[0].closure, { checked: 2, unchecked: 0 });
  assert.deepEqual(p.decisions.map(d => d.status), ['proposed', 'accepted', 'proposed']);
  assert.equal(p.actionItems[0].kind, 'Click-through');
  const workspace = m.normalizePortfolio({ effort: [{ id: 'EFF-W', status: 'complete', ref: ref('docs/efforts/w/x-effort.html', 'EffortWorkspace'),
    frozenScope: { storiesInScopeFrozen: { content: '[[s#^SPEC-0001-US1|A]]' }, closureChecklist: { content: '- [ ] Ship' }, planApproval: null } }] }).efforts[0];
  assert.deepEqual([workspace.form, workspace.frozenStories, workspace.closure], ['workspace', ['SPEC-0001-US1'], { checked: 0, unchecked: 1 }], 'a workspace reads its selected frozen-scope material');
  const logged = m.normalizePortfolio({ effort: [
    { id: 'EFF-L', status: 'complete', ref: ref('docs/efforts/l/x-effort.html', 'EffortWorkspace'), workLog: { closureChecklist: { content: '- [x] Gates\n- [ ] Docs' } } },
    { id: 'EFF-M', status: 'complete', ref: ref('docs/efforts/m/x-effort.html', 'EffortWorkspace'), workLog: { closureChecklist: { content: '- [x] Gates' } },
      frozenScope: { storiesInScopeFrozen: { content: '[[s#^SPEC-0001-US1|A]]' }, closureChecklist: { content: '- [ ] Stale copy' }, planApproval: null } },
  ] }).efforts;
  assert.deepEqual(logged.map(e => [e.frozenStories, e.closure]), [[[], { checked: 1, unchecked: 1 }], [['SPEC-0001-US1'], { checked: 1, unchecked: 0 }]],
    'a workspace reads its closure checklist from its work log, and frozen membership from its frozen scope');
  assert.match(m.PORTFOLIO_QUERY, /workLog \{ closureChecklist \{ content \}/);
  assert.deepEqual(m.normalizePortfolio(null), { specs: [], stories: [], efforts: [], decisions: [], actionItems: [], owedRead: false });
});

test('sections and checklists skip fenced examples and HTML comments', () => {
  const note = [
    '## Stories In Scope (Frozen)', '', '- SPEC-0001.US1', '~~~md', '## Not a heading', '~~~', '- SPEC-0001.US2', '',
    '## Execution Notes', '', '```md', '## Stories In Scope (Frozen)', '', '- [[s#^SPEC-0001-US9|example]]', '```', '<!--', '## Closure Checklist', '-->', '',
    '## Closure Checklist', '', '- [x] Gates', '~~~', '```', '- [ ] Fenced example', '~~~', '<!-- - [ ] Commented example -->', '- [ ] Docs <!-- why -->',
  ].join('\n');
  assert.equal(m.sectionTexts(note, 'Stories In Scope (Frozen)').length, 1, 'a fenced heading is not a second section');
  assert.deepEqual(m.frozenStoryIds(m.sectionText(note, 'Stories In Scope (Frozen)')), ['SPEC-0001-US1', 'SPEC-0001-US2'], 'a fenced heading does not end the section');
  assert.equal(m.sectionTexts(note, 'Closure Checklist').length, 1, 'a commented heading is not a section');
  assert.deepEqual(m.checklistCounts(m.sectionText(note, 'Closure Checklist')), { checked: 1, unchecked: 1 });
});

test('a comment opener inside inline code does not hide later sections', () => {
  const note = ['## Execution Notes', '', 'Handle the `<!--` token and ``a ` <!-- b``.', '', '## Closure Checklist', '', '- [ ] Docs'].join('\n');
  assert.deepEqual(m.checklistCounts(m.sectionText(note, 'Closure Checklist')), { checked: 0, unchecked: 1 });
  assert.deepEqual(m.proseLines(['a `x` <!-- hidden --> b']), ['a `x`  b'], 'a real comment after a code span is still hidden');
});

test('effortPosition places each effort by evidence, first match wins', () => {
  const ctx = full();
  const key = id => m.effortPosition(effort(ctx, id), ctx);
  assert.equal(key('EFF-3').key, 'in-review');
  assert.match(key('EFF-3').reason, /PR #7 is open/);
  assert.equal(key('EFF-5').key, 'on-branch');
  assert.equal(key('EFF-5').label, 'On a branch, quiet');
  assert.equal(key('EFF-2').key, 'landed-open');
  assert.equal(key('EFF-4').key, 'checks-owed');
  assert.equal(key('EFF-1').key, 'to-settle');
  assert.match(key('EFF-1').reason, /2 frozen stories not satisfied/);
});

test('a landed effort edited on an open-PR branch is in review, and done when nothing is open', () => {
  const live = { ...LIVE, refs: [{ ...LIVE.refs[0], efforts: [{ path: 'docs/efforts/e1.md', change: 'modified', id: 'EFF-1', name: 'Book', status: 'complete', stories: ['SPEC-0001-US1'] }] }] };
  const ctx = m.buildContext(m.normalizePortfolio(DATA), live, HISTORY, { now: NOW });
  assert.equal(m.effortPosition(effort(ctx, 'EFF-1'), ctx).key, 'in-review');
  assert.match(m.effortPosition(effort(ctx, 'EFF-1'), ctx).reason, /different on main/);
  const settled = structuredClone(DATA);
  settled.userStory.forEach(s => { s.status = 'satisfied'; });
  const done = m.buildContext(m.normalizePortfolio(settled), null, null, { now: NOW });
  assert.equal(m.effortPosition(effort(done, 'EFF-1'), done).key, 'done');
});

test('the index is on the default branch only where Git agrees', () => {
  // The index serves a feature branch: EFF-6 is new there, EFF-7 is uncommitted, and EFF-1 was closed there.
  const data = structuredClone(DATA);
  data.effort.push({ ...data.effort[1], id: 'EFF-6', name: 'New on branch', status: 'active', ref: ref('docs/efforts/e6.md', 'EffortNote'), followsUp: null, owner: null });
  data.effort.push({ ...data.effort[1], id: 'EFF-7', name: 'Uncommitted', status: 'complete', ref: ref('docs/efforts/e7.md', 'EffortNote'), followsUp: null, owner: null });
  data.effort[1].status = 'complete';
  const live = { read: { git: true, gh: true, reason: null }, defaultBranch: 'main', refs: [{ name: 'feat', kinds: ['branch', 'worktree'], tip: 'f', tipDate: '2026-12-03T10:00:00Z', worktree: '/w', pr: null,
    efforts: [{ path: 'docs/efforts/e6.md', change: 'added', id: 'EFF-6', name: 'New on branch', status: 'active', stories: [] },
      { path: 'docs/efforts/e2.md', change: 'modified', id: 'EFF-2', name: 'Open one', status: 'complete', defaultStatus: 'active', stories: [] }], specs: [] }] };
  const ctx = m.buildContext(m.normalizePortfolio(data), live, HISTORY, { now: NOW });
  assert.deepEqual(['EFF-6', 'EFF-7', 'EFF-2'].map(id => effort(ctx, id).onDefault), [false, false, true]);
  assert.equal(m.effortPosition(effort(ctx, 'EFF-7'), ctx).key, 'on-branch');
  assert.equal(m.statusOnDefault(effort(ctx, 'EFF-2'), ctx), 'active', 'the default branch status, not the served branch\'s');
  assert.equal(m.statusOnDefault(effort(ctx, 'EFF-6'), ctx), null);
  const shipped = m.cadence(ctx).weeks.flatMap(w => w.efforts.map(e => e.id));
  assert.deepEqual(shipped.sort(), ['EFF-1', 'EFF-4'], 'branch-only and branch-closed efforts have not shipped');
  assert.ok(!m.releaseWindow(ctx).efforts.some(e => ['EFF-6', 'EFF-7'].includes(e.id)));
  const branchOnly = { ...live, refs: [{ ...live.refs[0], efforts: [{ path: 'docs/efforts/e8.md', change: 'added', id: 'EFF-8', name: 'Spec by path', status: 'active', stories: [], governingSpecs: ['docs/specs/empty.md'] }] }] };
  const byPath = m.buildContext(m.normalizePortfolio(DATA), branchOnly, HISTORY, { now: NOW });
  assert.deepEqual(m.ledgerRows(byPath).find(r => r.id === 'SPEC-0002').efforts.map(e => e.id), ['EFF-4', 'EFF-8'], 'a branch snapshot\'s spec path resolves to its id');
  const u = m.upkeep(ctx);
  assert.ok(![...u.unclosed, ...u.recordGaps].some(r => /e[67]\.md/.test(r.path)), 'unmerged efforts are not record gaps');
});

test('storyState derives delivery from frozen scope', () => {
  const ctx = full();
  const state = id => m.storyState(story(ctx, id), ctx);
  assert.equal(state('SPEC-0001-US1').key, 'delivered');
  assert.equal(state('SPEC-0001-US2').key, 'delivered');
  assert.equal(state('SPEC-0001-US3').key, 'in-flight');
  assert.match(state('SPEC-0001-US3').reason, /EFF-3, in review/);
  assert.equal(state('SPEC-0001-US4').key, 'satisfied');
  assert.match(state('SPEC-0001-US4').reason, /no effort recorded/);
  const b = bare();
  assert.equal(m.storyState(story(b, 'SPEC-0001-US3'), b).key, 'ready');
});

test('needsYou ranks fixed-priority signals and filters by user', () => {
  const ctx = full();
  const all = m.needsYou(ctx);
  assert.deepEqual(all.rows.map(r => r.signal), ['merge-ready', 'decision', 'decision', 'owed', 'landed-open', 'quiet-branch', 'settle']);
  assert.equal(all.hidden, 0);
  assert.equal(all.rows[3].title, 'try the booking flow');
  assert.match(all.rows[3].reason, /overdue/);
  assert.ok(all.rows.every(r => r.request.route && r.request.text && r.target));
  const ada = m.needsYou(ctx, { user: 'Ada' });
  assert.equal(ada.rows.filter(r => r.signal === 'decision').length, 1);
  assert.equal(ada.checkedSignals.length, 7);
  assert.ok(ada.checkedSignals.every(s => s.read));
});

test('needsYou rolls a long signal into one row that opens its list, and reports what it could not read', () => {
  const many = structuredClone(DATA);
  for (let i = 0; i < 10; i++) many.decision.push({ status: 'proposed', title: `Q${i}`, by: null, ref: node('docs/specs/booking.md', `q${i}`) });
  const ctx = m.buildContext(m.normalizePortfolio(many), null, null, { now: NOW });
  const out = m.needsYou(ctx);
  const decisions = out.rows.filter(r => r.signal === 'decision');
  assert.deepEqual(decisions.map(r => [r.title, r.count, r.target.list]), [['12 decisions waiting on you', 12, 'decisions']]);
  assert.match(decisions[0].reason, /, and 9 more\.$/);
  assert.equal(out.checkedSignals.find(s => s.signal === 'decision').count, 12, 'counts are items, not rows');
  assert.ok(out.rows.length <= m.NEEDS_YOU_LIMIT);
  const merge = out.checkedSignals.find(s => s.signal === 'merge-ready');
  assert.equal(merge.read, false);
  assert.equal(out.checkedSignals.find(s => s.signal === 'quiet-branch').reason, 'branch state not read');
});

test('needsYou groups an effort\'s owed checks into one row', () => {
  const data = structuredClone(DATA);
  data.actionItem.push({ done: false, due: null, assignee: null, title: '**Live run**: book on a real account', ref: node('docs/efforts/e4.md', 'item-11') });
  const ctx = m.buildContext(m.normalizePortfolio(data), LIVE, HISTORY, { now: NOW });
  const owed = m.needsYou(ctx).rows.filter(r => r.signal === 'owed');
  assert.equal(owed.length, 1);
  assert.equal(owed[0].title, effort(ctx, 'EFF-4').name);
  assert.match(owed[0].reason, /^2 checks owed for EFF-4, 2 overdue: 1 click-through, 1 live run\.$/);
  assert.equal(owed[0].count, 2);
});

test('blocked pull requests name the blocking fact', () => {
  const live = structuredClone(LIVE);
  Object.assign(live.refs[0].pr, { isDraft: true, checks: 'failing' });
  live.refs[0].efforts[0].status = 'active';
  const ctx = m.buildContext(m.normalizePortfolio(DATA), live, HISTORY, { now: NOW });
  const row = m.needsYou(ctx).rows.find(r => r.signal === 'pr-blocked');
  assert.match(row.reason, /draft, checks are failing, the effort is not closed on the branch/);
  assert.equal(row.request.route, 'close');
});

test('degraded reads: no git, no gh', () => {
  const noGh = { read: { git: true, gh: false, reason: 'gh not found' }, defaultBranch: 'main', refs: [{ ...LIVE.refs[1], tipDate: '2026-12-03T00:00:00Z' }] };
  const ctx = m.buildContext(m.normalizePortfolio(DATA), noGh, null, { now: NOW });
  const pos = m.effortPosition(effort(ctx, 'EFF-5'), ctx);
  assert.equal(pos.label, 'On a branch');
  assert.match(pos.reason, /pull request state not read \(gh not found\)/);
  const gates = Object.fromEntries(m.gateTrack(effort(ctx, 'EFF-5'), ctx).map(g => [g.key, g.state]));
  assert.equal(gates.pr, 'unknown');
  assert.equal(gates.checks, 'unknown');
  const b = bare();
  assert.equal(b.reads.git, false);
  assert.equal(b.reads.liveReason, 'branch state not read');
  assert.equal(m.effortPosition(effort(b, 'EFF-1'), b).key, 'to-settle');
  assert.equal(b.efforts.length, 3, 'branch-only efforts need the live read');
});

test('gateTrack marks evidence as filled, hollow, or unknown', () => {
  const ctx = full();
  const marks = id => Object.fromEntries(m.gateTrack(effort(ctx, id), ctx).map(g => [g.key, g.state]));
  assert.deepEqual(marks('EFF-3'), { scope: 'filled', approval: 'hollow', closed: 'filled', pr: 'filled', checks: 'filled', review: 'filled', landed: 'hollow', owed: 'filled' });
  const e1 = marks('EFF-1');
  assert.equal(e1.landed, 'filled');
  assert.equal(e1.pr, 'filled');
  assert.equal(e1.checks, 'unknown');
  assert.equal(marks('EFF-2').approval, 'filled');
  assert.equal(marks('EFF-4').owed, 'hollow');
});

test('a planned effort on the default branch has not landed, so its next step is not to close it', () => {
  const data = { ...DATA, effort: DATA.effort.map(e => e.id === 'EFF-2' ? { ...e, status: 'planned' } : e) };
  const ctx = m.buildContext(m.normalizePortfolio(data), null, null, { now: NOW });
  const e = effort(ctx, 'EFF-2');
  assert.deepEqual([m.effortPosition(e, ctx).key, m.effortPosition(e, ctx).label], ['landed-open', 'Planned']);
  assert.equal(m.gateTrack(e, ctx).find(g => g.key === 'landed').detail, 'Not yet');
  const frozen = { ...e, frozenStories: ['SPEC-0001-US3'] };
  assert.equal(stageSummary(stages(m.gateTrack(frozen, ctx))).next, 'start the work');
  // The same holds for a branch whose own copy is still planned.
  const live = structuredClone(LIVE);
  live.refs[0].efforts[0].status = 'planned';
  const branch = m.buildContext(m.normalizePortfolio(DATA), live, null, { now: NOW });
  assert.equal(m.gateTrack(effort(branch, 'EFF-3'), branch).find(g => g.key === 'closed').next, 'start the work');
});

test('a draft pull request is marked ready before it lands', () => {
  const live = structuredClone(LIVE);
  const next = () => {
    const ctx = m.buildContext(m.normalizePortfolio(DATA), live, null, { now: NOW });
    return stageSummary(stages(m.gateTrack(effort(ctx, 'EFF-3'), ctx))).next;
  };
  live.refs[0].efforts[0].planApprovedBy = 'Ada';
  assert.equal(next(), 'land it');
  live.refs[0].pr.isDraft = true;
  assert.equal(next(), 'mark it ready for review');
});

test('ledgerRows, driftGrid, cadence, upkeep, and releaseWindow read the whole corpus', () => {
  const ctx = full();
  const rows = m.ledgerRows(ctx);
  assert.deepEqual(rows[0].stories.map(s => [s.id, s.state.key]),
    [['SPEC-0001-US1', 'delivered'], ['SPEC-0001-US2', 'delivered'], ['SPEC-0001-US3', 'in-flight'], ['SPEC-0001-US4', 'satisfied']]);
  assert.deepEqual(rows[0].efforts.map(e => [e.id, e.source]), [['EFF-1', 'git'], ['EFF-3', 'branch']]);
  assert.equal(rows[0].open, 3);
  assert.deepEqual(rows[1].stories, []);

  const grid = m.driftGrid(ctx);
  assert.deepEqual(grid.cells.ready, { open: [], 'in-flight': ['SPEC-0001-US3'], delivered: ['SPEC-0001-US1'] });
  assert.deepEqual(grid.drift, [['draft', 'delivered'], ['ready', 'delivered']]);

  const c = m.cadence(ctx);
  assert.equal(c.landed, 2);
  assert.equal(c.enough, false);
  assert.equal(c.weeks[0].start, '2026-09-28');
  assert.ok(c.weeks.every((w, i) => i === 0 || w.start > c.weeks[i - 1].start));
  assert.deepEqual(c.tags, [{ name: 'v1.0.0', date: '2026-11-10T00:00:00Z' }]);

  const u = m.upkeep(ctx);
  assert.deepEqual(u.drift.map(r => r.key), ['SPEC-0001-US2', 'SPEC-0001-US1']);
  assert.deepEqual(u.unclosed.map(r => r.kind), ['landed-open', 'closure-unchecked']);
  assert.deepEqual(u.recordGaps.map(r => r.kind), ['no-frozen-scope']);

  const w = m.releaseWindow(ctx);
  assert.equal(w.basis, 'tag');
  assert.equal(w.tag, 'v1.0.0');
  assert.deepEqual(w.efforts.map(e => e.id), ['EFF-2']);
  const noTags = m.releaseWindow(m.buildContext(m.normalizePortfolio(DATA), null, null, { now: '2026-11-25T00:00:00Z' }));
  assert.equal(noTags.basis, 'days');
  assert.deepEqual(noTags.efforts.map(e => e.id), ['EFF-2']);
});

test('a branch-only effort reaches its spec through a bare-basename link or a story new on the branch', () => {
  const branchEffort = (path, extra) => ({ name: `feature/${path}`, kinds: ['branch'], tip: 'f00', tipDate: '2026-12-02T10:00:00Z', worktree: null, pr: null, specs: [],
    efforts: [{ path, change: 'added', id: path, name: path, status: 'active', stories: [], ...extra }] });
  const live = { ...LIVE, refs: [branchEffort('docs/efforts/basename.md', { governingSpecs: ['booking.md'] }), branchEffort('docs/efforts/new-story.md', { stories: ['SPEC-0002-US1'] })] };
  const rows = m.ledgerRows(m.buildContext(m.normalizePortfolio(DATA), live, HISTORY, { now: NOW }));
  assert.ok(rows[0].efforts.some(e => e.id === 'docs/efforts/basename.md'), '[[booking]] resolves to SPEC-0001');
  assert.ok(rows[1].efforts.some(e => e.id === 'docs/efforts/new-story.md'), 'SPEC-0002-US1 is new on the branch');
});

test('evidence edge cases: approval text, gates, grid precedence, dates, and owners', () => {
  assert.ok(m.approvalStated('Approved by Ada on 2026-12-01: "go ahead".'));
  for (const none of ['No approver recorded.', '<!-- guidance -->', '', 'Pending review.', '- not yet approved']) assert.ok(!m.approvalStated(none), none);
  assert.equal(m.owedKind('**  **: blank kind'), 'check');

  const data = structuredClone(DATA);
  data.effort[1].planApproval = { content: 'No approver recorded.' };
  data.effort[2].pullRequests = ['#41'];
  data.actionItem[0].assignee = null;
  data.actionItem[0].due = '2026-12-04';
  // EFF-9 landed complete and froze US3, which EFF-3 also carries on an open-PR branch.
  data.effort.push({ ...data.effort[0], id: 'EFF-9', name: 'Also US3', ref: ref('docs/efforts/e9.md', 'EffortNote'), closedAt: '2026-11-25T10:00:00Z',
    storiesInScopeFrozen: { content: '- SPEC-0001.US3' } });
  const history = structuredClone(HISTORY);
  history.efforts['docs/efforts/e9.md'] = { sha: '999', date: '2026-11-01T09:00:00Z', pr: 20 };
  const live = structuredClone(LIVE);
  live.refs[0].pr.reviewDecision = null;
  live.refs[1].tipDate = '2026-11-27T12:00:00Z';
  const ctx = m.buildContext(m.normalizePortfolio(data), live, history, { now: NOW });
  const gates = id => Object.fromEntries(m.gateTrack(effort(ctx, id), ctx).map(g => [g.key, [g.state, g.detail]]));

  assert.deepEqual(gates('EFF-2').approval, ['hollow', 'Not recorded'], 'a heading that says no approver is not an approval');
  assert.deepEqual(gates('EFF-4').pr, ['filled', '#41']);
  assert.deepEqual(gates('EFF-3').review, ['filled', 'Not required']);
  assert.deepEqual(gates('EFF-5').checks, ['hollow', 'No pull request'], 'gh read and no pull request is not unknown');
  assert.equal(m.effortPosition(effort(ctx, 'EFF-5'), ctx).label, 'On a branch, quiet', 'quiet from the seventh day');

  assert.equal(m.storyState(story(ctx, 'SPEC-0001-US3'), ctx).key, 'delivered');
  assert.ok(m.driftGrid(ctx).cells.ready.delivered.includes('SPEC-0001-US3'), 'the grid agrees with storyState');

  const owed = m.needsYou(ctx).rows.find(r => r.signal === 'owed');
  assert.doesNotMatch(owed.reason, /overdue/, 'due today is not overdue');
  assert.deepEqual(m.upkeep(ctx).recordGaps.filter(g => g.kind.startsWith('owed')).map(g => [g.kind, g.path]), [['owed-no-assignee', 'docs/efforts/e4.md']], 'one gap per unassigned check');
  assert.deepEqual(m.ledgerRows(ctx)[0].efforts.find(e => e.id === 'EFF-9'), { id: 'EFF-9', name: 'Also US3', path: 'docs/efforts/e9.md', position: 'to-settle', date: '2026-11-25T10:00:00Z', source: 'closed-at' });
});

test('owedChecks lists open checks in efforts, overdue first, with authored or inferred kinds', () => {
  assert.deepEqual(m.owedKindOf('**Soak**: two days'), { kind: 'Soak', inferred: false });
  assert.deepEqual(m.owedKindOf('Click through the packaged app'), { kind: 'click-through', inferred: true });
  assert.deepEqual(m.owedKindOf('Tidy the README'), { kind: 'check', inferred: false });

  const data = structuredClone(DATA);
  data.actionItem.push({ done: false, due: '2026-12-20', assignee: null, title: 'Install on a clean machine', ref: node('docs/efforts/e1.md', 'item-10') });
  const ctx = m.buildContext(m.normalizePortfolio(data), null, HISTORY, { now: NOW });
  const rows = m.owedChecks(ctx);
  assert.deepEqual(rows.map(r => [r.effort.id, r.kind, r.inferred, r.overdue]), [['EFF-4', 'Click-through', false, true], ['EFF-1', 'install', true, false]]);
  assert.equal(rows[0].text, 'try the booking flow');
  assert.equal(rows[0].landedAt, '2026-10-02T09:00:00Z');
  assert.equal(rows[1].pr, '#12');
  assert.deepEqual(m.owedChecks(ctx, { user: 'people/Bo.md' }).map(r => r.effort.id), ['EFF-1'], 'unassigned checks stay visible to everyone');

  const gaps = m.upkeep(ctx).recordGaps.filter(g => g.kind === 'owed-no-assignee' && g.key === 'docs/efforts/e1.md#item-10');
  assert.deepEqual(gaps.map(g => [g.path, g.fix.route]), [['docs/efforts/e1.md', 'settle']]);
});

test('reviewRounds reads a review ledger table leniently', () => {
  const md = '## Review Ledger\n\n| Round | Reviewer | Score | Findings | Head |\n|---|---|---|---|---|\n| 1 | Sol | 6.6/10 | 4 open | abc1234 |\n| 2 | Opus | 7.9/10 | 1 open | def5678 |\n';
  const r = m.reviewRounds(md);
  assert.equal(r.scored, true);
  assert.deepEqual(r.rounds.map(x => [x.round, x.reviewer, x.score, x.max, x.head]), [['1', 'Sol', 6.6, 10, 'abc1234'], ['2', 'Opus', 7.9, 10, 'def5678']]);
  assert.equal(m.reviewRounds('| Round | Verdict |\n|---|---|\n| 1 | approve |').scored, false);
  assert.deepEqual(m.reviewRounds('No table here.'), { rounds: [], scored: false });
});

test('frozen scope reads link targets and plain-id entries, not labels, prose, comments, examples, or ranges', () => {
  const read = text => m.readFrozenScope(text);
  assert.deepEqual(read('- [[s#^SPEC-1-US2|SPEC-1-US2]] (depends on SPEC-1-US7, which is not part of this effort)').stories, [{ id: 'SPEC-1-US2', evidence: 'link' }]);
  assert.deepEqual(m.frozenStoryIds('[[docs/specs/h.md#^SPEC-9001-US1|Story A, see SPEC-9001-US2]]'), ['SPEC-9001-US1'], 'a link label is not scope');
  assert.deepEqual(read('<!-- e.g. - SPEC-1.US9 -->\n```\n- SPEC-1.US8\n```\n- SPEC-1.US3 - title\n- [[s#^SPEC-1-US4-AC1|AC1]]\n- [x](spec.md#%5ESPEC-1-US5)\n- `SPEC-1.US6`: thing\n- SPEC-1.US10 (phase 1)'),
    { stories: [{ id: 'SPEC-1-US3', evidence: 'text' }, { id: 'SPEC-1-US5', evidence: 'link' }, { id: 'SPEC-1-US6', evidence: 'text' }], ranges: [] });
  const range = 'All eleven stories of SPEC-0126 (`^SPEC-0126-US1` through `^SPEC-0126-US11`).';
  assert.deepEqual(read(range), { stories: [], ranges: [range] }, 'a range is not read as its endpoints');
  assert.deepEqual(read('- SPEC-0131 US1–US3.').ranges, ['- SPEC-0131 US1–US3.']);

  const data = structuredClone(DATA);
  data.effort[0].storiesInScopeFrozen.content = `${range}\n- SPEC-0001.US2 - change`;
  const ctx = m.buildContext(m.normalizePortfolio(data), null, HISTORY, { now: NOW });
  assert.deepEqual(effort(ctx, 'EFF-1').frozenTextOnly, ['SPEC-0001-US2']);
  assert.equal(m.storyState(story(ctx, 'SPEC-0001-US1'), ctx).key, 'ready', 'a range endpoint is not delivered');
  assert.match(m.storyState(story(ctx, 'SPEC-0001-US2'), ctx).reason, /EFF-1 as a plain-text id/);
  assert.deepEqual(m.upkeep(ctx).recordGaps.filter(g => g.kind === 'scope-range').map(g => g.path), ['docs/efforts/e1.md']);
});

test('one landed-delivery rule: a branch rewording a complete effort keeps its stories delivered, and Git\'s default copy decides', () => {
  // EFF-1 is complete on main; an open-PR branch only rewords it.
  const live = { ...LIVE, refs: [{ ...LIVE.refs[0], efforts: [{ path: 'docs/efforts/e1.md', change: 'modified', id: 'EFF-1', name: 'Book', status: 'complete', defaultStatus: 'complete', stories: ['SPEC-0001-US1', 'SPEC-0001-US2'] }] }] };
  const ctx = m.buildContext(m.normalizePortfolio(DATA), live, HISTORY, { now: NOW });
  assert.equal(m.effortPosition(effort(ctx, 'EFF-1'), ctx).key, 'in-review');
  assert.equal(m.storyState(story(ctx, 'SPEC-0001-US1'), ctx).key, 'delivered');
  assert.ok(m.driftGrid(ctx).cells.ready.delivered.includes('SPEC-0001-US1'));

  // The index serves an uncommitted closure of EFF-2 that freezes US3; Git's default copy is still active.
  const data = structuredClone(DATA);
  data.effort[1].status = 'complete';
  data.effort[1].storiesInScopeFrozen = { content: '- [[booking#^SPEC-0001-US3|Cancel]]' };
  const history = { ...structuredClone(HISTORY), onDefault: {
    'docs/efforts/e1.md': { status: 'complete', stories: ['SPEC-0001-US1', 'SPEC-0001-US2'], textStories: ['SPEC-0001-US2'] },
    'docs/efforts/e2.md': { status: 'active', stories: [] }, 'docs/efforts/e4.md': { status: 'complete', stories: [] } } };
  const dirty = m.buildContext(m.normalizePortfolio(data), null, history, { now: NOW });
  assert.equal(m.statusOnDefault(effort(dirty, 'EFF-2'), dirty), 'active');
  assert.equal(m.effortPosition(effort(dirty, 'EFF-2'), dirty).key, 'landed-open');
  assert.equal(m.storyState(story(dirty, 'SPEC-0001-US3'), dirty).key, 'ready', 'an uncommitted closure delivers nothing');
  assert.match(m.storyState(story(dirty, 'SPEC-0001-US2'), dirty).reason, /as a plain-text id/);
  assert.equal(effort(m.buildContext(m.normalizePortfolio(data), null, { ...history, onDefault: { 'docs/efforts/e1.md': history.onDefault['docs/efforts/e1.md'] } }, { now: NOW }), 'EFF-2').onDefault, false,
    'an effort missing from the default tip is not on the default branch');
});

test('a complete effort dates and cites the commit that closed it, not the one that added it', () => {
  const history = { ...structuredClone(HISTORY), closures: { 'docs/efforts/e1.md': { sha: '555', date: '2026-11-28T09:00:00Z', pr: null } } };
  const ctx = m.buildContext(m.normalizePortfolio(DATA), null, history, { now: NOW });
  assert.deepEqual(m.ledgerRows(ctx)[0].efforts.find(e => e.id === 'EFF-1'), { id: 'EFF-1', name: 'Book', path: 'docs/efforts/e1.md', position: 'to-settle', date: '2026-11-28T09:00:00Z', source: 'git' });
  assert.ok(m.upkeep(ctx).recordGaps.some(g => g.kind === 'no-pull-request' && g.path === 'docs/efforts/e1.md'), 'the planning pull request that added it is not delivery evidence');
});

test('only an affirmative approval counts', () => {
  for (const yes of ['Approved by Ada on 2026-12-01: "go ahead".', 'No objections. Approved by Drew.', 'Not blocking; Drew approved the plan.', 'The user asked for it, authorizing this plan.', 'Drew approved the plan, so work continues without another approval stop.',
    'Approval granted by Drew on 2026-12-20.', '2026-12-16, revision 3, explicit approval in chat.\n\n> Approve revision 3', '- plan-approved-by:: Drew Colthorp, 2026-12-05, in chat: "ok"', 'Drew gave the go-ahead.',
    'The request authorizes this plan.', 'No objections, approved by Drew.', 'Drew approved the plan. Schema changes must be approved separately.',
    'Approved by Drew on 2026-12-21. No further approval needed.']) assert.ok(m.approvalStated(yes), yes);
  for (const no of ['Drew declined this revision and asked for a new plan.', 'Drew directed this work in chat.', '`plan-approved-by` stays unset until Drew approves.',
    'Approval pending.', 'Approval requested from Drew.', 'Plan sent to Drew for approval.', 'To be approved by Drew.', 'Waiting for the go-ahead.',
    'Approved by Drew; an earlier revision was rejected.', 'Waiting for Drew to approve.', 'Changes requested by Ada.', '`plan-approved-by` is the field to fill.',
    'Please do not proceed without an approved plan.', 'Approval pending.\n\n"Go ahead"', 'Approval pending. Reply “Approved by Drew” when ready.', 'Once approved, start batch 1.', 'Work starts after Drew approves.', 'Approved by Drew pending CI.',
    'Approved by <name> on <date>.', 'plan-approved-by:: TBD', 'Has Drew approved this?', "Drew hasn't approved this.", 'Implement the approved plan.', 'Revision 1 approved by Drew. Revision 2 approval pending.', 'No merge is authorized.',
    'Drew approved the design without approving the plan.', "Drew approved the design but hasn't yet approved the plan.", 'Approved by Drew, subject to sign-off from legal.',
    'No work without my approval. Reply `Approved` to proceed.', 'Example:\n\n```\nApproved by Drew on 2026-12-01\n```',
    '- plan-approved-by:: Awaiting Drew', '- plan-approved-by:: TBC', '- plan-approved-by:: Not yet', '- plan-approved-by:: Requested from Drew', '- plan-approved-by:: To be determined', '- plan-approved-by::\nDrew will read it.', 'Drew approved the design without granting implementation approval.', 'Drew approved the design without approval for implementation.',
    'Drew approved revision 1. No further work until Drew approves revision 2.',
    'Drew approved the design. Do not start implementation without separate approval.', 'Drew approved the design. Nobody starts batch 2 without another approval request.']) assert.ok(!m.approvalStated(no), no);
});

test('owed checks are owed on landed work: an effort in flight is left out everywhere but its own page', () => {
  const data = structuredClone(DATA);
  data.actionItem.push({ done: false, due: null, assignee: null, title: 'Walk through the cancel flow', ref: node('docs/efforts/e2.md', 'item-12') });
  const ctx = m.buildContext(m.normalizePortfolio(data), LIVE, HISTORY, { now: NOW });
  assert.equal(m.effortPosition(effort(ctx, 'EFF-2'), ctx).key, 'landed-open');
  assert.deepEqual(m.owedChecks(ctx).map(r => r.effort.id), ['EFF-4']);
  assert.ok(!m.needsYou(ctx).rows.some(r => r.signal === 'owed' && r.target.path === 'docs/efforts/e2.md'), 'Needs you counts what Work lists');
  assert.deepEqual(m.owedChecks(ctx, { path: 'docs/efforts/e2.md' }).map(r => r.text), ['Walk through the cancel flow']);
});

test('a branch copy older than the default branch\'s closure is not work in review', () => {
  // EFF-4 closed on main on 1 Oct (closed-at); an open PR whose last commit is older still has it active.
  const stale = { ...LIVE, refs: [{ ...LIVE.refs[0], tipDate: '2026-09-20T10:00:00Z', pr: { ...LIVE.refs[0].pr, mergeable: 'CONFLICTING' },
    efforts: [{ path: 'docs/efforts/e4.md', change: 'modified', id: 'EFF-4', name: 'Owed', status: 'active', defaultStatus: 'complete', stories: [] }] }] };
  const data = structuredClone(DATA);
  data.effort[2].closedAt = '2026-10-01';
  const ctx = m.buildContext(m.normalizePortfolio(data), stale, HISTORY, { now: NOW });
  const e4 = effort(ctx, 'EFF-4');
  assert.equal(ctx.positions.get(e4.path).key, 'checks-owed');
  assert.equal(m.changeRequest(e4, ctx), null, 'no "close it on the branch" for an effort main closed');
  assert.ok(!m.needsYou(ctx).rows.some(r => r.signal === 'pr-blocked'));
  assert.equal(m.gateTrack(e4, ctx).find(g => g.key === 'closed').state, 'filled');
  // The same branch committing after the closure reopens it.
  const reopened = structuredClone(stale);
  reopened.refs[0].tipDate = '2026-11-01T10:00:00Z';
  const later = m.buildContext(m.normalizePortfolio(data), reopened, HISTORY, { now: NOW });
  assert.equal(later.positions.get(e4.path).key, 'in-review');
});

test('a batch-closing commit delivers none of the efforts it closed', () => {
  const history = { ...structuredClone(HISTORY), closures: {
    'docs/efforts/e1.md': { sha: '777', date: null, committed: '2026-11-28T09:00:00Z', pr: 136, bulk: 'a commit that closed 17 effort records' } } };
  const ctx = m.buildContext(m.normalizePortfolio(DATA), null, history, { now: NOW });
  assert.deepEqual(m.deliveredWith(effort(ctx, 'EFF-1'), ctx), { pullRequests: [], prSource: 'unknown' });
  assert.ok(m.upkeep(ctx).recordGaps.some(g => g.kind === 'no-pull-request' && g.path === 'docs/efforts/e1.md'));
  assert.equal(m.commitPr({ sha: '1', date: '2026-11-01', pr: 9 }), 9);
  // Numbers only Actual Delivered names stay a gap, listed in order and capped.
  const e1 = effort(ctx, 'EFF-1');
  history.onDefault = { [e1.path]: { ...m.defaultCopy(e1, ctx), deliveredPullRequests: ['#21', '#15', '#16', '#3', '#40'] } };
  const named = m.upkeep(m.buildContext(m.normalizePortfolio(DATA), null, history, { now: NOW })).recordGaps.find(g => g.kind === 'no-pull-request' && g.path === e1.path);
  assert.equal(named?.reason, 'Only named in Actual Delivered: #3 #15 #16 and 2 more.');
});

test('a pull request GitHub has not checked for mergeability is pending, not ready to land', () => {
  const live = structuredClone(LIVE);
  live.refs[0].pr.mergeable = 'UNKNOWN';
  const ctx = m.buildContext(m.normalizePortfolio(DATA), live, HISTORY, { now: NOW });
  const checks = m.gateTrack(effort(ctx, 'EFF-3'), ctx).find(g => g.key === 'checks');
  assert.deepEqual([checks.state, checks.next], ['unknown', 'verify mergeability']);
});

test('a pull request with no checks is never described as passing', () => {
  const live = structuredClone(LIVE);
  live.refs[0].pr.checks = 'none';
  const ctx = m.buildContext(m.normalizePortfolio(DATA), live, HISTORY, { now: NOW });
  const checks = m.gateTrack(effort(ctx, 'EFF-3'), ctx).find(g => g.key === 'checks');
  assert.deepEqual([checks.state, checks.detail, checks.clear], ['unknown', 'None reported', true]);
  const [first] = live.refs;
  for (let i = 0; i < 3; i++) live.refs.push({ ...first, name: `f${i}`, tip: `t${i}`, pr: { ...first.pr, number: 20 + i, checks: 'passing' },
    efforts: [{ ...first.efforts[0], path: `docs/efforts/f${i}.md`, id: `EFF-F${i}` }] });
  const rollup = () => m.needsYou(m.buildContext(m.normalizePortfolio(DATA), live, HISTORY, { now: NOW })).rows.find(r => r.signal === 'merge-ready');
  assert.match(rollup().reason, /some report no checks/);
  first.pr.checks = 'passing';
  assert.match(rollup().reason, /checks pass,/);
});

test('one pull request is not ready while any effort it carries is open', () => {
  const live = structuredClone(LIVE);
  const [ref] = live.refs;
  ref.efforts.push({ ...ref.efforts[0], path: 'docs/efforts/e9.md', id: 'EFF-9', name: 'Second', status: 'active' });
  const ctx = m.buildContext(m.normalizePortfolio(DATA), live, HISTORY, { now: NOW });
  assert.deepEqual(m.needsYou(ctx).rows.filter(r => ['merge-ready', 'pr-blocked'].includes(r.signal)).map(r => r.signal), ['pr-blocked', 'pr-blocked']);
  const request = m.changeRequest(effort(ctx, 'EFF-3'), ctx);
  assert.deepEqual([request.route, request.text], ['close', 'Close docs/efforts/e9.md on feature/cancel before PR #7 merges.'], 'the closed effort points at the open one');
  assert.deepEqual(request.record, { id: 'EFF-9', title: 'Second', path: 'docs/efforts/e9.md', ref: 'feature/cancel' }, 'and names it as the record');
  const landed = m.gateTrack(effort(ctx, 'EFF-3'), ctx).find(g => g.key === 'landed');
  assert.equal(landed.next, 'close EFF-9', 'the closed effort does not say to land it');
  assert.equal(m.needsYou(ctx).checkedSignals.find(s => s.signal === 'pr-blocked').count, 1, 'one pull request, though two efforts');
  // The branch copy decides: an unset status there is open even when the index has the effort complete.
  ref.efforts[1].status = null;
  const data = structuredClone(DATA);
  data.effort.push({ ...data.effort[0], id: 'EFF-9', name: 'Second', status: 'complete', ref: { ...data.effort[0].ref, notePath: 'docs/efforts/e9.md' } });
  const unset = m.buildContext(m.normalizePortfolio(data), live, HISTORY, { now: NOW });
  assert.deepEqual([...new Set(m.needsYou(unset).rows.filter(r => ['merge-ready', 'pr-blocked'].includes(r.signal)).map(r => r.signal))], ['pr-blocked']);
});

test('an archived effort on a branch is history: it blocks nothing and asks for nothing', () => {
  const live = structuredClone(LIVE);
  const [ref] = live.refs;
  ref.efforts.push({ ...ref.efforts[0], path: 'docs/efforts/e9.md', id: 'EFF-9', name: 'Second', status: 'archived' });
  const read = () => m.buildContext(m.normalizePortfolio(DATA), live, HISTORY, { now: NOW });
  const ctx = read();
  assert.deepEqual(m.needsYou(ctx).rows.filter(r => ['merge-ready', 'pr-blocked'].includes(r.signal)).map(r => [r.signal, r.target.path]), [['merge-ready', 'docs/efforts/e3.md']]);
  assert.equal(ctx.positions.get('docs/efforts/e9.md').key, 'archived');
  assert.equal(stageSummary(stages(m.gateTrack(ctx.effortsByPath.get('docs/efforts/e9.md'), ctx))).next, null);
  assert.equal(m.changeRequest(effort(ctx, 'EFF-9'), ctx).route, 'review', 'not close');
  // EFF-2 is still active on main with an open item; archiving it on a branch does not make the item owed.
  const data = structuredClone(DATA);
  data.actionItem.push({ done: false, due: null, assignee: null, title: 'Walk through the cancel flow', ref: node('docs/efforts/e2.md', 'item-12') });
  ref.efforts.push({ ...ref.efforts[0], path: 'docs/efforts/e2.md', change: 'modified', id: 'EFF-2', name: 'Two', status: 'archived' });
  const owing = m.buildContext(m.normalizePortfolio(data), live, HISTORY, { now: NOW });
  assert.equal(owing.positions.get('docs/efforts/e2.md').key, 'archived');
  assert.deepEqual(m.owedChecks(owing).map(r => r.effort.id), ['EFF-4']);
  ref.efforts.pop();
  ref.pr = null;
  assert.equal(read().positions.get('docs/efforts/e9.md').key, 'archived', 'nor work to resume without a pull request');
});

test('Home\'s quiet-branch rollup opens a list of exactly the quiet branches it counted', () => {
  const branch = (n, tipDate) => ({ name: `b${n}`, kinds: ['branch'], tip: `t${n}`, tipDate, worktree: null, pr: null,
    efforts: [{ path: `docs/efforts/b${n}.md`, change: 'added', id: `EFF-B${n}`, name: `B${n}`, status: 'active', stories: [] }], specs: [] });
  const live = { ...LIVE, refs: [...LIVE.refs, branch(1, '2026-11-02T10:00:00Z'), branch(2, '2026-11-03T10:00:00Z'), branch(3, '2026-12-03T10:00:00Z')] };
  const ctx = m.buildContext(m.normalizePortfolio(DATA), live, HISTORY, { now: NOW });
  const row = m.needsYou(ctx).rows.find(r => r.signal === 'quiet-branch');
  assert.deepEqual(row.target, { list: 'quiet-branch' });
  const quiet = ctx.efforts.filter(e => m.quietBranch(e, ctx)).map(e => e.id);
  assert.deepEqual(quiet.sort(), ['EFF-5', 'EFF-B1', 'EFF-B2']);
  assert.equal(row.count, quiet.length);
  assert.equal(ctx.positions.get('docs/efforts/b3.md').key, 'on-branch', 'an active branch is on a branch but not in the quiet list');
});

test('a branch reader shows gates only for the commit and ref it was opened at', () => {
  const ctx = full();
  assert.equal(m.snapshotEntry(ctx, 'docs/efforts/e3.md', 'abc', 'feature/cancel')?.ref.pr?.number, 7);
  assert.equal(m.snapshotEntry(ctx, 'docs/efforts/e3.md', 'older', 'feature/cancel'), null, 'the branch moved on since the link was made');
  assert.equal(m.snapshotEntry(ctx, 'docs/efforts/e3.md', 'abc', 'someone:feature/cancel'), null, 'another ref at the same commit');
});

test('stories share one caption only when they have the same efforts and the same delivery evidence', () => {
  // EFF-1 delivered US1 and US2 on main; its branch copy adds US3 under an open pull request.
  const live = { ...LIVE, refs: [{ ...LIVE.refs[0], name: 'feature/more', pr: { ...LIVE.refs[0].pr, number: 9 },
    efforts: [{ path: 'docs/efforts/e1.md', change: 'modified', id: 'EFF-1', name: 'Book', status: 'complete', defaultStatus: 'complete', stories: ['SPEC-0001-US1', 'SPEC-0001-US2', 'SPEC-0001-US3'] }] }] };
  const ctx = m.buildContext(m.normalizePortfolio(DATA), live, HISTORY, { now: NOW });
  assert.deepEqual(m.storyEfforts(ctx, 'SPEC-0001-US3').map(e => e.id), ['EFF-1']);
  assert.equal(m.sharedStoryEfforts(ctx, ['SPEC-0001-US1', 'SPEC-0001-US3']), null, 'US1 was delivered on main; US3 is only on the branch');
  assert.deepEqual(m.sharedStoryEfforts(ctx, ['SPEC-0001-US1', 'SPEC-0001-US2'])?.map(e => e.id), ['EFF-1']);
});

test('a story id read with its block-anchor caret keys its spec and frozen scope by the bare id', () => {
  const data = structuredClone(DATA);
  data.userStory = data.userStory.map(s => ({ ...s, id: `^${s.id}` }));
  const ctx = m.buildContext(m.normalizePortfolio(data), null, HISTORY, { now: NOW });
  const us1 = story(ctx, 'SPEC-0001-US1');
  assert.equal(us1?.specId, 'SPEC-0001');
  assert.equal(m.storyState(us1, ctx).key, 'delivered');
});

test('Waiting on you counts and opens branches and pull requests, not landed efforts still open', () => {
  const ctx = full();
  const keys = new Map(ctx.efforts.map(e => [e.id, ctx.positions.get(e.path).key]));
  assert.equal(keys.get('EFF-2'), 'landed-open');
  assert.deepEqual(ctx.efforts.filter(e => m.isChange(keys.get(e.id))).map(e => e.id).sort(), ['EFF-3', 'EFF-5']);
});

test('checklist counts read every task-list marker and skip fenced code', () => {
  assert.deepEqual(m.checklistCounts('- [x] a\n+ [ ] b\n1. [X] c\n2) [ ] d\n```\n- [ ] not an item\n```\n* [ ] e'), { checked: 2, unchecked: 3 });
});

test('owed checks in a workspace\'s linked work log and frozen-scope material belong to its entry', () => {
  const entry = 'docs/efforts/w/2026-11-01-10-00-effort.html';
  const data = { effort: [{ id: 'EFF-W', name: 'Workspace', status: 'complete', ref: ref(entry, 'EffortWorkspace'),
    workLog: { ref: ref('docs/efforts/w/work-log.md', 'EffortMaterial') },
    frozenScope: { ref: ref('docs/efforts/w/scope.md', 'EffortMaterial'), storiesInScopeFrozen: null, closureChecklist: null, planApproval: null } }],
  actionItem: [
    { done: false, due: null, assignee: null, title: '**Click-through**: open the app', ref: node('docs/efforts/w/work-log.md', 'item-1') },
    { done: false, due: null, assignee: null, title: 'Release note', ref: node('docs/efforts/w/scope.md', 'item-2') },
    { done: false, due: null, assignee: null, title: 'Unlinked', ref: node('docs/efforts/w/materials/other.md', 'item-3') },
  ] };
  assert.match(m.PORTFOLIO_QUERY, /workLog \{/);
  const ctx = m.buildContext(m.normalizePortfolio(data), null, null, { now: NOW });
  assert.deepEqual((ctx.owedByEffort.get(entry) ?? []).map(a => a.title), ['**Click-through**: open the app', 'Release note']);
});

// ---------- Story review evidence (SPEC-0143 US11 as written) ----------

const US11_CRITERIA = [
  'Ontology changes are additive: optional effort fields for pull requests, close date, owner, and follow-up; optional effort sections; typed frozen-scope relations; Decision items; and a DecisionLog type.',
  '`rzm validate all` reports no new findings on an existing repository after upgrade.',
  'Old stage view ids resolve for one release as hidden aliases of the new tabs.',
];
const US11_REPORT = {
  delivered: ['**Install and upgrade (US11, partly).** Additive ontology (optional `pull-requests`, `closed-at`, `owner`, `follows-up`; optional effort sections; Decision items; `DecisionLog`), install, refresh and ejection tests, `rzm validate all` unchanged at the 61-issue baseline, and old stage view ids kept as hidden standalone aliases. See Deviations for the two short criteria.'],
  deviations: [
    '**Typed frozen-scope relations (US11 criterion) deferred.** The ontology compiler cannot declare section-scoped outbound relations on `FrozenStoryScopeSection`; the model reads frozen scope from link targets and standalone ids.',
    '**Old group-tab bookmarks (US11 criterion) open Home.** Standalone stage ids (`?view=agentic-engineering.stage.*`) redirect to their new tabs, but hidden group mounts are never a group\'s choices. Fixing it needs a web-app change; follow-up.',
  ],
};

test('storyMentions reads the items that name a story and marks a partial delivery', () => {
  const r = m.storyMentions({ delivered: `- ${US11_REPORT.delivered[0]}\n- **Other (US2).** Done.`, deviations: US11_REPORT.deviations.map(d => `- ${d}`).join('\n') }, 'SPEC-0143-US11', ['SPEC-0143-US11']);
  assert.equal(r.delivered.length, 1);
  assert.equal(r.deviations.length, 2);
  assert.equal(r.partial, true);
});

test('leadOf names a reported item by its bold lead without the story parenthetical', () => {
  const { lead, rest } = m.leadOf(US11_REPORT.deviations[1]);
  assert.equal(lead, 'Old group-tab bookmarks open Home.');
  assert.match(rest, /^Standalone stage ids/);
  assert.equal(m.leadOf('Plain first. Then more.').lead, 'Plain first.');
});

test('criteriaEvidence places each exception and reported clause beside the criterion it names', () => {
  const { criteria, loose } = m.criteriaEvidence(US11_CRITERIA, US11_REPORT);
  assert.equal(criteria[0].exceptions.length, 1);
  assert.match(criteria[0].exceptions[0], /^\*\*Typed frozen-scope/);
  assert.deepEqual(criteria[1].exceptions, []);
  assert.deepEqual(criteria[1].reported, ['rzm validate all unchanged at the 61-issue baseline']);
  assert.match(criteria[2].exceptions[0], /^\*\*Old group-tab/);
  // A criterion with an exception does not also show a reported clause.
  assert.deepEqual(criteria[2].reported, []);
  assert.deepEqual(loose, []);
  // Unrelated wording is never forced onto a criterion.
  assert.deepEqual(m.criteriaEvidence(US11_CRITERIA, { deviations: ['Writer locking was declined.'] }).loose, ['Writer locking was declined.']);
});

// SPEC-0038 US3's criteria as authored, with their anchors; AC2 shares words with the exception below.
const US3_CRITERIA = [
  'Managed Rhizome and starter blocks refresh in place while prose outside managed fences is preserved. ^SPEC-0038-US3-AC1',
  'Existing starter docs are team-owned and not rewritten unless a doc refresh is explicitly requested. ^SPEC-0038-US3-AC2\n  - Starter scaffold files under `docs/` are create-only during ordinary reruns.',
  'A rerun starts with a status summary and a change list. ^SPEC-0038-US3-AC3',
];

test('criteriaEvidence gives an explicit criterion id priority over shared words', () => {
  const by = (deviations, crit = US3_CRITERIA) => m.criteriaEvidence(crit, { deviations }, 'SPEC-0038-US3');
  // Word overlap alone would pick AC2 (starter, docs); the id names AC3.
  const x = 'SPEC-0038 US3-AC3 deferred until existing starter docs are stable.';
  let r = by([x]);
  assert.deepEqual(r.criteria[2].exceptions, [x]);
  assert.deepEqual(r.criteria[1].exceptions, []);
  // An id with no shared words still finds its criterion instead of going loose.
  r = by(['SPEC-0038 US3-AC3 deferred.']);
  assert.deepEqual(r.criteria[2].exceptions, ['SPEC-0038 US3-AC3 deferred.']);
  assert.deepEqual(r.loose, []);
  // Numbering can have gaps: AC3 is the second criterion here, never the third by position.
  const gap = [US3_CRITERIA[0], US3_CRITERIA[2]];
  assert.deepEqual(by(['AC3 deferred.'], gap).criteria[1].exceptions, ['AC3 deferred.']);
  // Another story's or spec's id is not this story's criterion; shared words decide.
  r = by(['US5-AC3 deferred until existing starter docs are stable.']);
  assert.equal(r.criteria[1].exceptions.length, 1);
  assert.deepEqual(by(['SPEC-0045 US3-AC3 deferred.']).loose, ['SPEC-0045 US3-AC3 deferred.']);
  // Naming two criteria is ambiguous: shared words decide.
  r = by(['US3-AC1/AC3 deferred until existing starter docs are stable.']);
  assert.equal(r.criteria[1].exceptions.length, 1);
});

test('compareLists finds equal totals with different stories', () => {
  const review = ['S1-US1', 'S1-US2', 'S2-US1', 'S2-US2'];
  const preview = [
    { story: 'S1-US1', evidence: 'link', efforts: [{ path: 'e/a.md' }] },
    { story: 'S2-US1', evidence: 'text', efforts: [{ path: 'e/b.md' }] },
    { story: 'S2-US2', evidence: 'text', efforts: [{ path: 'e/b.md' }] },
    { story: 'S3-US1', evidence: 'link', efforts: [{ id: 'EFF-9', path: 'e/c.md' }] },
    { story: 'S3-US2', evidence: 'link', efforts: [{ id: 'EFF-9', path: 'e/c.md' }] },
  ];
  const c = m.compareLists(review, [...preview, { story: 'S1-US2', evidence: 'link', efforts: [] }], id => id.split('-')[0]);
  assert.equal(c.reviewCount, 4);
  assert.equal(c.previewCount, 4);
  assert.deepEqual(c.both, ['S1-US1', 'S1-US2']);
  assert.deepEqual(c.reviewOnly, ['S2-US1', 'S2-US2']);
  assert.deepEqual(c.previewOnly, ['S3-US1', 'S3-US2']);
  assert.equal(c.all.length, 6);
  const s2 = c.groups.find(g => g.spec === 'S2');
  assert.deepEqual(s2.text, ['S2-US1', 'S2-US2']);
  assert.deepEqual(c.groups.find(g => g.spec === 'S3').efforts, { review: [], preview: [{ id: 'EFF-9', path: 'e/c.md' }] });
  assert.deepEqual(s2.efforts, { review: [{ path: 'e/b.md' }], preview: [] });
});

test('compareLists counts a text-only candidate on neither list and keeps both directions of one spec', () => {
  const c = m.compareLists(['S1-US1', 'S1-US2'], [
    { story: 'S1-US1', evidence: 'link', efforts: [{ path: 'e/a.md' }] },
    // Skipped by the preview and absent from Settle: on neither list.
    { story: 'S9-US1', evidence: 'text', efforts: [{ path: 'e/z.md' }] },
    { story: 'S1-US3', evidence: 'link', efforts: [{ path: 'e/b.md' }] },
    { story: 'S1-US4', evidence: 'link', efforts: [{ path: 'e/c.md' }] },
  ], id => id.split('-')[0]);
  assert.deepEqual(c.all, ['S1-US1', 'S1-US2', 'S1-US3', 'S1-US4']);
  assert.equal(c.groups.length, 1);
  const [g] = c.groups;
  assert.deepEqual([g.review, g.preview], [['S1-US2'], ['S1-US3', 'S1-US4']]);
  assert.deepEqual(g.efforts.preview.map(e => e.path), ['e/b.md', 'e/c.md']);
  assert.deepEqual(g.effortsOf, { 'S1-US2': [], 'S1-US3': ['e/b.md'], 'S1-US4': ['e/c.md'] });
});

test('storyMentions matches a space-joined qualified id and never another spec\'s short id', () => {
  // docs/efforts/2026-10-01-10-06-init-experience-redesign.md, Deviations, as written.
  const deviations = [
    '- Suggestions are a new category. Both are recorded in SPEC-0038 US3-AC3; without them a non-terminal `rzm init` could never pass.',
    '- 2026-10-30 (frozen-scope-drift acknowledged for SPEC-0045): SPEC-0038 US4-AC1, US12-AC1, and the settings-menu requirement now name five sections, and SPEC-0045 US5-AC2 names the hooks offer.',
  ].join('\n');
  const frozen = ['SPEC-0038-US3', 'SPEC-0038-US4', 'SPEC-0038-US5', 'SPEC-0038-US12'];
  const of = id => m.storyMentions({ deviations }, id, frozen).deviations.length;
  assert.equal(of('SPEC-0038-US3'), 1);
  assert.equal(of('SPEC-0038-US5'), 0);
  assert.equal(of('SPEC-0038-US12'), 1);
  assert.equal(of('SPEC-0038-US4'), 1);
  assert.equal(of('SPEC-0045-US5'), 1);
  // A bare short id with no spec before it still counts when the frozen scope makes it unambiguous.
  assert.equal(m.storyMentions({ delivered: '- US3 shipped.' }, 'SPEC-0038-US3', frozen).delivered.length, 1);
  assert.equal(m.storyMentions({ delivered: '- US3 shipped.' }, 'SPEC-0038-US3', [...frozen, 'SPEC-0045-US3']).delivered.length, 0);
});

test('effortReports marks a failed or missing effort read unavailable, never unmentioned', () => {
  const efforts = [{ frozenStories: ['S-1-US1'] }, { frozenStories: [] }, { frozenStories: [] }];
  const data = { e0: { actualDelivered: { content: '- S-1-US1 done.' }, deviations: null }, e1: null,
    e2: { workLog: { actualDelivered: { content: '- nothing here' }, deviations: null } } };
  const r = m.effortReports(data, efforts, 'S-1-US1');
  assert.deepEqual(r.map(x => x.unavailable), [false, true, false]);
  assert.equal(r[0].delivered.length, 1);
  assert.equal(r[2].delivered.length, 0);
  // A tolerated error under an effort's alias makes that effort unavailable too.
  assert.equal(m.effortReports(data, efforts, 'S-1-US1', [{ path: ['e2', 'workLog'] }])[2].unavailable, true);
  // A whole read that failed leaves every effort unavailable.
  assert.ok(m.effortReports(null, efforts, 'S-1-US1').every(x => x.unavailable));
});

test('criterionVerdict words a verdict no stronger than the report', () => {
  const v = (exceptions, reported = []) => m.criterionVerdict({ exceptions, reported });
  assert.equal(v([US11_REPORT.deviations[0]]), 'Deferred');
  assert.equal(v([US11_REPORT.deviations[1]]), 'Partial');
  assert.equal(v(['**Writer lock.** Declined after review.']), 'Exception');
  assert.equal(v([], ['rzm validate all unchanged at the 61-issue baseline']), 'No increase');
  assert.equal(v([], ['install and refresh tests']), 'Reported');
  assert.equal(v([]), null);
});

test('frontmatterSuspect finds an unquoted colon in a frontmatter value', () => {
  const note = '---\nid: EFF-1\ntitle: Standalone KB modeling\nstatus: complete\nsummary: Adds space: "kb" to the starter\nquoted: "a: b"\n---\n# Body: here';
  assert.deepEqual(m.frontmatterSuspect(note), { line: 5, key: 'summary', text: 'summary: Adds space: "kb" to the starter' });
  assert.equal(m.frontmatterSuspect('---\nquoted: "a: b"\n---\nx: y'), null);
  assert.equal(m.frontmatterSuspect('no frontmatter: here'), null);
});

test('settleSet keeps an empty Drift selection empty', () => {
  const ctx = m.buildContext(m.normalizePortfolio(DATA), null, null, { now: NOW });
  const settle = m.upkeep(ctx).drift.map(r => r.key);
  assert.ok(settle.length > 0);
  const grid = m.driftGrid(ctx);
  for (const [row, col] of m.REVIEW_CELLS) {
    const { selection, ids } = m.settleSet(ctx, settle, `${row}:${col}`);
    assert.equal(selection.review, true);
    assert.deepEqual(ids, grid.cells[row][col]);
  }
  // With every draft story settled, a bookmarked `draft:delivered` still lists nothing.
  const settled = { ...DATA, userStory: DATA.userStory.map(st => (st.status === 'draft' ? { ...st, status: 'satisfied' } : st)) };
  const ctx2 = m.buildContext(m.normalizePortfolio(settled), null, null, { now: NOW });
  const settle2 = m.upkeep(ctx2).drift.map(r => r.key);
  assert.ok(settle2.length > 0);
  assert.deepEqual(m.driftGrid(ctx2).cells.draft.delivered, []);
  assert.deepEqual(m.settleSet(ctx2, settle2, 'draft:delivered').ids, []);
  // A cell outside review narrows to nothing to settle; no cell, or an unknown one, is every story.
  assert.deepEqual(m.settleSet(ctx, settle, 'satisfied:open').ids, []);
  assert.deepEqual(m.settleSet(ctx, settle, undefined).ids, settle);
  assert.deepEqual(m.settleSet(ctx, settle, 'none').ids, settle);
});

test('pullRequestUrl links a recorded URL, or a number on a GitHub origin, and never guesses', () => {
  const gh = { history: { github: 'https://github.com/team/proj' } };
  assert.equal(m.pullRequestUrl('#201', gh), 'https://github.com/team/proj/pull/201');
  assert.equal(m.pullRequestUrl(201, gh), 'https://github.com/team/proj/pull/201');
  assert.equal(m.pullRequestUrl('https://example.com/x/pull/3', { history: null }), 'https://example.com/x/pull/3');
  assert.equal(m.pullRequestUrl('#201', { history: { github: null } }), null);
  assert.equal(m.pullRequestUrl('team/proj#201', gh), null);
});

test('every stage alias declares the params of the areas it renders, so their links work from a bookmark', async () => {
  const { readFileSync, readdirSync } = await import('node:fs');
  const dir = new URL('../../templates/starters/agentic-engineering/module/views/delivery/', import.meta.url);
  const params = file => new Set([...readFileSync(new URL(file, dir), 'utf8').matchAll(/- \{ name: (\w+),/g)].map(x => x[1]));
  const areas = ['upkeep.yaml', 'specs.yaml', 'work.yaml'].flatMap(f => [...params(f)]);
  const aliases = readdirSync(dir).filter(f => /^stage(-\w+)?\.yaml$/.test(f));
  assert.ok(aliases.includes('stage.yaml'));
  for (const alias of aliases) {
    const has = params(alias);
    assert.deepEqual(areas.filter(p => !has.has(p)), [], alias);
  }
});
