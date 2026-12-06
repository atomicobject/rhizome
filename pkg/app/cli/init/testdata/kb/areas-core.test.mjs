import { test } from 'node:test';
import assert from 'node:assert/strict';
import * as core from '../../templates/starters/kb/module/scripts/lib/areas-core.mjs';

const area = (path, fields = {}, body = '') => core.areaFromRow({ path, kbId: path.split('/').pop().replace('.md', ''), title: path, concepts: [], domains: [], content: body, ...fields });
const g = (concepts, tags, count, ...extra) => ({ values: [concepts, tags, ...extra.map((v) => (v === null ? [] : [v]))], count });
const result = (groups, truncated = false) => ({ total: groups.reduce((n, x) => n + x.count, 0), truncated, groups });

// system (top) > billing (child); people (top). Concepts c/intake, c/billing, c/team.
const areas = [
  area('areas/area-system.md', { concepts: [{ path: 'c/intake.md' }], domains: ['domain/system'], summarizedAt: '2026-11-15T00:00:00Z', patches: 1, findingsSection: { citedAssertions: [{ path: 'assertions/a-1.md' }, { path: 'assertions/a-3.md' }] } },
    '---\nid: area-system\n---\n## Summary\n\nTakes orders.\n\n## Findings\n\n- Orders arrive by email ([[a-1]]).\n- Intake is manual ([[assertions/a-3|manual]], [[missing]]).\n- No citation here.\n'),
  area('areas/area-billing.md', { parent: { path: 'areas/area-system.md' }, concepts: [{ path: 'c/billing.md' }] }),
  area('areas/area-people.md', { concepts: [{ path: 'c/team.md' }], domains: ['domain/people'], pinX: 0.1, pinY: 0.9 }),
];

const counts = {
  members: result([
    g(['c/intake.md'], ['domain/system'], 10),
    g(['c/billing.md'], [], 4),
    g(['c/billing.md', 'c/intake.md'], [], 3), // in system directly and via billing: counted once
    g(['c/team.md'], ['domain/system'], 2), // in system and people
    g([], ['domain/system/api'], 1), // nested tag: exact match only, so unfiled
    g([], [], 5),
  ]),
  byKind: result([g(['c/intake.md'], ['domain/system'], 6, 'risk'), g(['c/intake.md'], ['domain/system'], 4, 'decision'), g(['c/billing.md'], [], 4, null)]),
  byConfidence: result([g(['c/billing.md'], [], 4, 'guess')]),
  bySensitivity: result([g(['c/billing.md'], [], 1, 'team-only'), g(['c/billing.md'], [], 3, null)]),
  byPeriod: result([g(['c/intake.md'], [], 7, '2026-11-01'), g(['c/intake.md'], [], 3, '2026-12-01')]),
  // One since call from the earliest summarizedAt, by [memberConcepts, tags, DAY, source]. The
  // 2026-11-15 group is the summary's own day, so it does not count.
  since: result([g(['c/intake.md'], [], 2, '2026-11-20', 's-1'), g(['c/billing.md'], [], 1, '2026-12-01', 's-2'), g(['c/intake.md'], [], 5, '2026-11-15', 's-9'), g(['c/team.md'], [], 9, '2026-11-20', 's-3')]),
};

const cited = [
  { path: 'assertions/a-1.md', memberConcepts: [{ path: 'c/intake.md' }], tags: [], updatedAt: '2026-11-01T00:00:00Z' },
  { path: 'assertions/a-3.md', memberConcepts: [{ path: 'c/team.md' }], tags: [], updatedAt: '2026-12-01T00:00:00Z', sensitivity: 'leadership', supersededBy: [{ notePath: 'assertions/a-9.md' }] },
];

test('parseAreaBody reads summary and findings with link targets', () => {
  const a = areas[0];
  assert.equal(a.summary, 'Takes orders.');
  assert.deepEqual(a.findings.map((f) => f.targets), [['a-1'], ['assertions/a-3', 'missing'], []]);
  assert.equal(core.parseAreaBody('## Summary\n\n## Findings\n').summary, null);
});

test('membership is distinct and rolls descendants up', () => {
  const o = core.computeOutline(areas, counts, cited);
  const by = Object.fromEntries(o.areas.map((a) => [a.id, a]));
  assert.equal(by['area-system'].members, 10 + 4 + 3 + 2, 'parent counts its own and its child\'s members once');
  assert.equal(by['area-system'].direct, 10 + 3 + 2);
  assert.equal(by['area-billing'].members, 4 + 3);
  assert.equal(by['area-people'].members, 2);
  assert.equal(o.unfiled, 1 + 5);
  assert.equal(o.total, 25);
  assert.deepEqual(by['area-system'].related, [{ path: 'areas/area-people.md', shared: 2 }], 'kin are not related areas');
  assert.deepEqual(by['area-system'].kinds, { risk: 6, decision: 4, '': 4 });
  assert.equal(by['area-system'].risks, 6);
  assert.equal(by['area-billing'].restricted, 1);
  assert.deepEqual(by['area-system'].periods, { '2026-11-01': 7, '2026-12-01': 3 });
  assert.equal(by['area-billing'].tooBig, false);
});

test('since-summary counts new member claims and their sources', () => {
  const o = core.computeOutline(areas, counts, cited);
  const sys = o.areas.find((a) => a.id === 'area-system');
  assert.equal(core.sinceFrom(areas), '2026-11-15T00:00:00Z');
  assert.equal(core.sinceFrom([{ summarizedAt: '2026-11-15T00:00:00-05:00' }, { summarizedAt: '2026-11-15T03:00:00Z' }]).endsWith('03:00:00Z'), true, 'earliest by time, not by text');
  assert.equal(core.sinceFrom([areas[1]]), null);
  assert.equal(sys.since.claims, 3);
  assert.equal(sys.since.sources, 2);
  assert.deepEqual(sys.since.edited, ['assertions/a-3.md']);
  assert.deepEqual(sys.since.superseded, ['assertions/a-3.md']);
  assert.equal(o.areas.find((a) => a.id === 'area-people').since, null);
  assert.equal(core.badge(sys), 'Summarized Nov 15, 3 newer claims');
  assert.equal(core.badge(o.areas.find((a) => a.id === 'area-billing')), 'Not summarized yet');
});

test('verifyFindings names every failing citation', () => {
  const tree = core.buildTree(areas);
  const [one, two, three] = core.verifyFindings(areas[0], tree, cited);
  assert.equal(one.ok, true);
  assert.deepEqual(two.problems.map((p) => p.reason).sort(), ['edited', 'not-member', 'restricted', 'superseded', 'unresolved']);
  assert.deepEqual(three.problems.map((p) => p.reason), ['uncited']);
  const team = { ...areas[0], audience: 'team' };
  assert.ok(!core.verifyFindings(team, tree, cited)[1].problems.some((p) => p.reason === 'restricted'));
});

test('scores rank a failing area first, select leaves before parents, and propose structure', () => {
  const o = core.computeOutline(areas, counts, cited);
  const ranked = core.scoreAreas(o);
  assert.equal(ranked[0].path, 'areas/area-system.md');
  assert.equal(ranked[0].hard, true);
  assert.equal(ranked[0].signals.rot, 2);
  const missing = ranked.find((r) => r.path === 'areas/area-billing.md');
  assert.equal(missing.signals.missing, 1);
  assert.ok(missing.score >= core.SCORE_THRESHOLD);
  const picked = core.selectRefresh(o, ranked, 5);
  assert.deepEqual(picked.map((p) => p.path), ['areas/area-billing.md', 'areas/area-people.md', 'areas/area-system.md']);
  assert.equal(picked.find((p) => p.path === 'areas/area-billing.md').mode, 'rewrite');
  assert.equal(picked.find((p) => p.path === 'areas/area-system.md').mode, 'patch');
  assert.deepEqual(core.selectRefresh(o, ranked, 0).map((p) => p.path), ['areas/area-billing.md', 'areas/area-people.md'], 'areas with no summary bypass the budget');
  assert.deepEqual(core.selectRefresh(o, ranked, 1).map((p) => p.path), ['areas/area-billing.md', 'areas/area-people.md', 'areas/area-system.md'], 'the budget caps summarized areas');
  assert.ok(core.structureProposals(o, ranked).some((p) => p.kind === 'unfiled'));
});

test('too big flags more than 1,500 members or more than 12 concepts', () => {
  const wide = area('areas/area-wide.md', { concepts: Array.from({ length: 13 }, (_, i) => ({ path: `c/${i}.md` })) });
  const o = core.computeOutline([wide], { members: result([g(['c/0.md'], [], 1)]) });
  assert.equal(o.areas[0].tooBig, true);
  const big = core.computeOutline([areas[2]], { members: result([g(['c/team.md'], [], 1501)]) });
  assert.equal(big.areas[0].tooBig, true);
});

test('display home is the deepest area, ties to the lowest id', () => {
  const tree = core.buildTree(areas);
  assert.equal(core.displayHome(tree, ['c/billing.md', 'c/intake.md'], []), 'areas/area-billing.md');
  assert.equal(core.displayHome(tree, ['c/team.md', 'c/intake.md'], []), 'areas/area-people.md');
  assert.equal(core.displayHome(tree, [], ['other']), null);
});

test('layout seeds are deterministic, honor top-level pins, and survive additions', () => {
  const before = core.layoutSeeds(core.buildTree(areas));
  const after = core.layoutSeeds(core.buildTree([...areas, area('areas/area-new.md')]));
  for (const [p, pos] of before) assert.deepEqual(after.get(p), pos);
  assert.deepEqual({ x: before.get('areas/area-people.md').x, y: before.get('areas/area-people.md').y }, { x: 0.1, y: 0.9 });
  const pinnedChild = core.layoutSeeds(core.buildTree([areas[0], area('areas/area-billing.md', { parent: { path: 'areas/area-system.md' }, pinX: 0, pinY: 0 })]));
  assert.notDeepEqual({ x: pinnedChild.get('areas/area-billing.md').x, y: pinnedChild.get('areas/area-billing.md').y }, { x: 0, y: 0 });
  assert.equal(core.hash32('area-system'), core.hash32('area-system'));
});

test('a parent cycle stays finite and makes the areas top-level', () => {
  const a = area('areas/a.md', { parent: { path: 'areas/b.md' } });
  const b = area('areas/b.md', { parent: { path: 'areas/a.md' } });
  const tree = core.buildTree([a, b]);
  assert.deepEqual(tree.roots, ['areas/a.md', 'areas/b.md']);
});

test('grouped-count calls are built once for views and scripts', () => {
  const { calls, from } = core.outlineCalls(areas);
  assert.equal(from, '2026-11-15T00:00:00Z');
  assert.equal(calls[0], 'members: groupCounts(type: "Assertion", by: [{field: "memberConcepts", mode: SET}, {field: "tags", mode: SET}], first: 10000) { total truncated groups { values count } }');
  assert.equal(calls.at(-1), 'since: groupCounts(type: "Assertion", by: [{field: "memberConcepts", mode: SET}, {field: "tags", mode: SET}, {field: "createdTime", bucket: DAY}, {field: "provenanceSource"}], filters: [{field: "createdTime", op: gt, value: "2026-11-15T00:00:00Z"}], first: 10000) { total truncated groups { values count } }');
  assert.match(calls[4], /\{field: "createdTime", bucket: MONTH\}/);
  assert.deepEqual(core.outlineCalls([areas[1]]), { calls: calls.slice(0, 5), from: null }, 'no since call before any summary');
});

test('a product scope keeps shared records and drops other products', () => {
  const p = (concepts, tags, count, products) => ({ values: [concepts, tags, products], count });
  const scoped = { members: result([p(['c/intake.md'], [], 5, ['alpha']), p(['c/intake.md'], [], 3, []), p(['c/intake.md'], [], 7, ['beta'])]) };
  const alpha = core.computeOutline(areas, scoped, [], { product: 'alpha' });
  assert.equal(alpha.total, 8);
  assert.equal(alpha.areas.find((a) => a.path === 'areas/area-system.md').members, 8);
  assert.ok(core.outlineCalls(areas, { product: 'alpha' }).calls.every((c) => c.includes('field: "products", mode: SET')));
  assert.ok(core.outlineCalls(areas).calls.every((c) => !c.includes('"products"')));
});

test('findings list every citation with its resolved path', () => {
  const out = core.computeOutline(areas, counts, [{ path: 'assertions/a-1.md', headline: 'Email orders', memberConcepts: [{ path: 'c/intake.md' }], tags: [] }]);
  const first = out.areas.find((a) => a.path === 'areas/area-system.md').findings[0];
  assert.deepEqual(first.citations, [{ target: 'a-1', path: 'assertions/a-1.md', headline: 'Email orders' }]);
});

test('pickClaims puts changed claims first, then samples across groups and kinds', () => {
  const row = (id, fields) => ({ path: `assertions/${id}.md`, kind: 'fact', confidence: 'guess', createdAt: '2026-11-01T00:00:00Z', memberConcepts: [], tags: [], ...fields });
  const rows = [
    row('a-old-fact', { memberConcepts: [{ path: 'c/a.md' }], createdAt: '2026-10-01T00:00:00Z' }),
    row('a-new-fact', { memberConcepts: [{ path: 'c/a.md' }], createdAt: '2026-11-20T00:00:00Z' }),
    row('a-decision', { kind: 'decision', memberConcepts: [{ path: 'c/a.md' }] }),
    row('a-risk', { kind: 'risk', memberConcepts: [{ path: 'c/a.md' }] }),
    row('a-validated', { confidence: 'validated', memberConcepts: [{ path: 'c/a.md' }], createdAt: '2026-09-01T00:00:00Z' }),
    row('b-fact', { memberConcepts: [{ path: 'c/b.md' }] }),
    row('t-goal', { kind: 'goal', tags: ['domain/x'] }),
    row('edited', { memberConcepts: [{ path: 'c/b.md' }], createdAt: '2026-10-01T00:00:00Z', updatedAt: '2026-11-25T00:00:00Z' }),
  ];
  const groups = { concepts: ['c/a.md', 'c/b.md'], domains: ['domain/x'] };
  const ids = (r) => r.claims.map((c) => c.path.slice(11, -3));

  const rewrite = core.pickClaims(rows, groups, { limit: 5 });
  assert.deepEqual(ids(rewrite), ['a-decision', 'edited', 't-goal', 'a-risk', 'b-fact'], 'one per group per round; decisions, then risks first, newest first');
  assert.deepEqual(rewrite.selection, { rule: rewrite.selection.rule, of: 8 });
  assert.match(rewrite.selection.rule, /^round-robin across the area's concepts and domain tags/);
  assert.deepEqual(ids(core.pickClaims(rows, groups, { limit: 8 })).slice(5), ['a-validated', 'a-new-fact', 'a-old-fact'], 'validated, then newest first within a kind');

  const patch = core.pickClaims(rows, groups, { since: '2026-11-15T00:00:00Z', limit: 4 });
  assert.deepEqual(ids(patch), ['edited', 'a-new-fact', 'a-decision', 'b-fact'], 'changed newest first, then the sample');
  assert.equal(patch.selection.changed, 2);
  assert.equal(patch.selection.of, 8);
});
