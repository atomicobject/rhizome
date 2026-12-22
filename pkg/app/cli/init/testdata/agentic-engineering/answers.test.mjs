// Run with: node --test pkg/app/cli/init/testdata/agentic-engineering/answers.test.mjs
import assert from 'node:assert/strict';
import { test } from 'node:test';
import * as a from '../../templates/starters/agentic-engineering/module/views/delivery/lib/answers.mjs';

const of = (counts) => Object.entries(counts).flatMap(([state, n]) => Array(n).fill(state));
const NOW = new Date('2026-12-21T12:00:00Z');

test("a spec's answer leads with what waits for a person", () => {
  assert.deepEqual(a.specAnswer({ states: of({ satisfied: 1, delivered: 5, ready: 6 }) }), {
    verdict: '5 of 12 stories have landed and wait for you to settle them.',
    rest: 'Six are ready with no effort and one is satisfied.',
  });
  assert.equal(a.specAnswer({ states: ['delivered'] }).verdict, 'Its one story has landed and waits for you to settle it.');
  assert.equal(a.specAnswer({ states: of({ satisfied: 3 }), questions: 1 }).rest, 'One question is still open.');
  assert.equal(a.specAnswer({ states: of({ draft: 4 }) }).verdict, 'All 4 stories are still drafts, so nothing is ready to build.');
});

test('a spec with no stories answers from its questions, contract and efforts', () => {
  const contract = { goals: 6, rules: 47, groups: 9 };
  assert.deepEqual(a.specAnswer({ states: [], questions: 2, contract, efforts: Array(4).fill({ position: 'done' }) }), {
    verdict: 'Two questions are still open.',
    rest: 'The contract holds 6 goals and 47 rules in 9 groups, and its 4 efforts are done.',
  });
  assert.equal(a.specAnswer({ states: [], efforts: [{ position: 'on-branch' }, { position: 'done' }] }).rest, 'One of its 2 efforts is still open.');
  assert.equal(a.specAnswer({ states: [] }).rest, 'No effort has worked on it.');
});

test('a spec whose efforts were not read claims nothing about them', () => {
  assert.deepEqual(a.specAnswer({ states: of({ ready: 2 }), efforts: null }), { verdict: 'All 2 stories are ready.', rest: '' });
  assert.equal(a.specAnswer({ states: ['draft', 'ready'], efforts: null }).verdict, '1 of 2 stories is ready.');
  assert.deepEqual(a.specAnswer({ states: [], efforts: null }), { verdict: 'No question is open.', rest: '' });
  assert.equal(a.specAnswer({ states: [], efforts: null, contract: { goals: 1, rules: 0, groups: 0 } }).rest, 'The contract holds 1 goal.');
});

test('a retired spec says so before anything else', () => {
  assert.equal(a.specAnswer({ states: of({ delivered: 2 }), status: 'superseded', successor: 'SPEC-0002' }).verdict, 'Replaced by SPEC-0002.');
  assert.equal(a.specAnswer({ states: [], status: 'archived' }).verdict, 'This spec is archived.');
});

test('stories fall into bands in the order a reader acts on them', () => {
  const bands = a.storyBands(['ready', 'satisfied', 'delivered', 'ready'], (s) => s);
  assert.deepEqual(bands.map((b) => [b.key, b.stories.length]), [['delivered', 1], ['ready', 2], ['satisfied', 1]]);
});

test('a section splits at its headings and counts only its own items', () => {
  const text = '## Requirements\n\nFirst words.\n\n### Reads\n\n- One\n  - Nested\n- Two\n\n### Writes\n\n```\n- not an item\n```\n1. Three\n';
  assert.deepEqual(a.groupsOf(text, 'Requirements').map((g) => [g.title, g.count]), [['Requirements', 0], ['Reads', 2], ['Writes', 1]]);
  assert.deepEqual(a.groupsOf('- A\n- B', 'Goals').map((g) => [g.title, g.count]), [['Goals', 2]]);
  assert.deepEqual(a.groupsOf(null, 'Goals'), []);
  assert.deepEqual(a.groupsOf('## Goals\n\n### Only\n\n- A', 'Goals').map((g) => g.title), ['Only']);
});

test('a report reads as one row for each item or paragraph', () => {
  const rows = a.reportItems('### Shipped\n\n- **A new list.** It opens the record.\n  - A detail.\n\n  More of it.\n- [x] Second item\n\nA closing paragraph\nover two lines.\n');
  assert.deepEqual(rows.map((r) => r.lead), ['A new list', 'Second item', 'A closing paragraph over two lines']);
  assert.match(rows[0].body, /More of it\./);
  assert.deepEqual(a.reportItems('None.'), []);
  assert.deepEqual(a.reportItems(null), []);
});

test('a table in a report reads as one row for each table row', () => {
  const rows = a.reportItems('| # | Part | Result |\n| --- | --- | --- |\n| 1 | **Read path** | Half the time |\n| 2 | Write \\| path | Unchanged |\n\nAfter it.\n');
  assert.deepEqual(rows.map((r) => r.lead), ['Read path', 'Write | path', 'After it']);
  assert.match(rows[0].body, /Half the time/);
});

test('a note splits at its headings, and a fenced heading is not one', () => {
  const text = '# Name\n\nWords first.\n\n## Plan ^plan\n\nDo it.\n\n```\n## Not a section\n```\n\n## Empty\n';
  assert.deepEqual(a.sectionsOf(text).map((s) => s.title), ['Opening', 'Plan']);
  assert.match(a.sectionsOf(text)[1].body, /## Not a section/);
});

test('a refused action gives its reason without the path or the full stop', () => {
  const trust = 'this repository is not trusted; run `rzm trust` in /Users/a/long path/repo to let its actions run.';
  assert.equal(a.reasonOf({ reason: trust }), 'this repository is not trusted; run `rzm trust` to let its actions run');
  assert.equal(a.reasonOf({ message: 'timed out' }), 'timed out');
  assert.equal(a.reasonOf(null), 'the action failed');
});

const gate = (key, state, more) => ({ key, label: key, state, detail: '', ...more });
test('the first open stage is next, and after landing only closing and owed checks can be', () => {
  const before = a.stages([gate('scope', 'filled'), gate('checks', 'unknown', { next: 'verify mergeability' }), gate('landed', 'hollow'), gate('owed', 'filled')]);
  assert.deepEqual(before.map((s) => s.state), ['done', 'next', 'open', 'done']);
  assert.equal(a.stageSummary(before).next, 'verify mergeability');
  const after = a.stages([gate('approval', 'hollow'), gate('closed', 'filled'), gate('checks', 'unknown'), gate('landed', 'filled'), gate('owed', 'hollow')]);
  assert.deepEqual(after.map((s) => s.state), ['open', 'done', 'unread', 'done', 'next']);
  assert.deepEqual(a.stageSummary(after), { done: 2, text: '2 of 5 stages done, 1 not read', next: 'settle owed checks' });
});

test('a change that is ready to merge lands next, whatever its plan approval records', () => {
  const gates = (review) => [gate('approval', 'hollow'), gate('closed', 'filled'), gate('pr', 'filled'), gate('checks', 'filled'), gate('review', review), gate('landed', 'hollow')];
  assert.equal(a.stageSummary(a.stages(gates('filled'))).next, 'land it');
  assert.equal(a.stageSummary(a.stages(gates('hollow'))).next, 'record the plan approval');
  const noChecks = gates('filled').map((g) => (g.key === 'checks' ? gate('checks', 'unknown', { clear: true }) : g));
  assert.equal(a.stageSummary(a.stages(noChecks)).next, 'land it');
});

test("an effort's answer says where it is and what is left", () => {
  const say = (e) => Object.values(a.effortAnswer({ now: NOW, ...e })).join(' ').trim();
  assert.equal(say({ position: 'in-review', pr: { number: 238 }, blockers: [], tipDate: '2026-12-07T09:00:00Z' }), 'Ready to land. #238 closes this effort, and its checks pass. Its last commit was 14 days ago.');
  assert.equal(say({ position: 'in-review', pr: { number: 9 }, blockers: ['it is a draft', 'checks are failing'] }), 'Not ready to land yet. #9 is open, but it is a draft and checks are failing.');
  assert.equal(say({ position: 'on-branch', ghRead: false }), 'In progress on a branch. Pull requests were not read.');
  assert.equal(
    say({ position: 'checks-owed', landedAt: '2026-12-04T09:00:00Z', checks: [{ kind: 'click-through' }, { kind: 'decision' }, { kind: 'decision' }, { kind: 'check' }], unsettled: 1, stories: 11 }),
    'Landed 17 days ago, and 4 checks still wait for you. One is a walkthrough and two are decisions. One of its 11 stories is still to settle.',
  );
  assert.equal(say({ position: 'checks-owed', checks: [{ kind: 'check' }] }), 'Landed, and 1 check still waits.');
  assert.equal(say({ position: 'to-settle', unsettled: 2, unchecked: 1 }), 'Landed, with 2 stories to settle and 1 closure item unchecked. No check is owed.');
  assert.equal(say({ position: 'done' }), 'Landed, and nothing is left. Every story is settled, and no check is owed.');
  assert.equal(say({ position: 'done', owedRead: false }), 'Landed, and its record is closed. Every story is settled.');
  assert.equal(say({ position: 'to-settle', unsettled: 1, owedRead: false }), 'Landed, with 1 story to settle.');
  assert.equal(say({ position: 'landed-open', status: 'planned' }), 'Planned, and not started. No branch has work on it.');
  assert.equal(say({ position: 'in-review', pr: { number: 7, checks: 'none' } }), 'Ready to land. #7 closes this effort, and no checks were reported.');
  assert.equal(say({ position: 'landed-open', status: 'planned', gitRead: false }), 'Planned. Branches were not read, so work on it may have begun.');
  assert.equal(say({ position: 'landed-open', status: 'active' }), 'Landed, but still marked active. Closing it records what it delivered.');
});
