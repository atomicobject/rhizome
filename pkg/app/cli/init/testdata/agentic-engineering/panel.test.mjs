// Run with: node --test pkg/app/cli/init/testdata/agentic-engineering/panel.test.mjs
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { buildContext, normalizePortfolio } from '../../templates/starters/agentic-engineering/module/views/delivery/lib/model.mjs';
import { age, openPullRequests, sharedSpecs, toDecide } from '../../templates/starters/agentic-engineering/module/views/delivery/lib/panel.mjs';

const NOW = '2026-12-04T12:00:00Z';
const ref = (path, typeName) => ({ ref: path, notePath: path, typeName });
const item = (path, n) => ({ ref: `${path}#item-${n}`, notePath: path, typeName: null });
const spec = (id, path, title) => ({ id, title, specStatus: 'active', lastUpdated: null, ref: ref(path, 'ProductSpec') });
const effort = (id, path, specs) => ({ id, name: id, title: id, status: 'complete', createdAt: '2026-11-01T10:00:00Z', closedAt: '2026-11-20', pullRequests: [],
  governingSpecs: specs.map(s => ({ id: s })), ref: ref(path, 'EffortNote'), storiesInScopeFrozen: { content: 'None.' }, closureChecklist: { content: '- [x] Gates' } });
const check = (n, title, due = null, done = false) => ({ title, due, done, assignee: null, ref: item('docs/efforts/e1.md', n) });

const LIVE = { read: { git: true, gh: true, reason: null }, defaultBranch: 'main', refs: [
  { name: 'a', kinds: ['branch', 'pr'], tip: 'a', tipDate: NOW, worktree: null, pr: { number: 7, title: 'Seven', state: 'OPEN' }, efforts: [], specs: [] },
  { name: 'a-copy', kinds: ['branch', 'pr'], tip: 'a', tipDate: NOW, worktree: null, pr: { number: 7, title: 'Seven', state: 'OPEN' }, efforts: [], specs: [] },
  { name: 'b', kinds: ['branch', 'pr'], tip: 'b', tipDate: NOW, worktree: null, pr: { number: 9, state: 'OPEN' }, efforts: [], specs: [] },
  { name: 'c', kinds: ['branch', 'pr'], tip: 'c', tipDate: NOW, worktree: null, pr: { number: 5, title: 'Merged', state: 'MERGED' }, efforts: [], specs: [] },
] };

const ctx = buildContext(normalizePortfolio({
  specLike: [spec('SPEC-1', 'docs/specs/a.md', 'Booking'), spec('SPEC-2', 'docs/specs/b.md', 'Tickets'), spec('SPEC-3', 'docs/specs/c.md', 'Arrivals'), spec('SPEC-4', 'docs/specs/d.md', 'Alone')],
  userStory: [],
  effort: [effort('EFF-1', 'docs/efforts/e1.md', ['SPEC-1', 'SPEC-2', 'SPEC-3']), effort('EFF-2', 'docs/efforts/e2.md', ['SPEC-1', 'SPEC-2'])],
  decision: [{ status: 'proposed', title: 'Which queue?', ref: item('docs/specs/a.md', 1) }, { status: 'accepted', title: 'Settled', ref: item('docs/specs/a.md', 2) }],
  actionItem: [check(3, '**Decision**: pick a name', '2026-12-01'), check(4, '**Click-through**: try it'), check(5, '**Decision**: done already', null, true)],
}), LIVE, null, { now: NOW });

test('to decide holds open decision checks, then proposed decisions, and nothing already done', () => {
  assert.deepEqual(toDecide(ctx).map(d => [d.path, d.passed]), [['docs/efforts/e1.md', true], ['docs/specs/a.md', false]]);
});

test('open pull requests are listed once each, newest first, named by their branch without a title', () => {
  assert.deepEqual(openPullRequests(ctx).map(pr => [pr.number, pr.title]), [[9, 'b'], [7, 'Seven']]);
  assert.deepEqual(openPullRequests({ ...ctx, live: null }), []);
});

test('a spec shares efforts with other specs, most shared first', () => {
  assert.deepEqual(sharedSpecs(ctx, 'SPEC-1').map(s => [s.title, s.shared]), [['Tickets', 2], ['Arrivals', 1]]);
  assert.deepEqual(sharedSpecs(ctx, 'SPEC-4'), []);
});

test('an age is short, and empty when the date is missing', () => {
  const now = new Date(NOW);
  assert.deepEqual(['2026-12-04', '2026-11-17T12:00:00Z', '2026-07-04', '2024-01-01', null].map(d => age(d, now)), ['today', '17d', '5mo', '3y', '']);
});
