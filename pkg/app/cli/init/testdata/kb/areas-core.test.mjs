import { test } from 'node:test';
import assert from 'node:assert/strict';
import * as core from '../../templates/starters/kb/module/scripts/lib/areas-core.mjs';
import { openBy } from '../../templates/starters/kb/module/views/knowledge/lib/kinds.ts';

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

// Groups as the area-keyed calls return them: [area label or none, ...other values].
const ga = (label, count, ...extra) => ({ values: [label ? [label] : [], ...extra.map((v) => (v === null ? [] : [v]))], count });
const SYS = 'areas/area-system.md';
const BILL = 'areas/area-billing.md';
const PPL = 'areas/area-people.md';
// The records behind these counts, by [concepts, tags]: [c/intake, domain/system] x10,
// [c/billing] x4, [c/billing, c/intake] x3, [c/team, domain/system] x2,
// [domain/system/api] x1 (a nested tag matches exactly, so unfiled), [] x5.
const counts = {
  scope: result([{ values: [['risk'], []], count: 6 }, { values: [['decision'], []], count: 4 }, { values: [[], ['guess']], count: 4 }, { values: [[], []], count: 11 }]),
  pairs: result([ga(SYS, 19, SYS), ga(BILL, 7, BILL), ga(PPL, 2, PPL), ga(SYS, 7, BILL), ga(BILL, 7, SYS), ga(SYS, 2, PPL), ga(PPL, 2, SYS), ga(null, 6, null)]),
  direct: result([ga(SYS, 15), ga(BILL, 7), ga(PPL, 2), ga(null, 6)]),
  kindConfidence: result([ga(SYS, 6, 'risk', null), ga(SYS, 4, 'decision', null), ga(SYS, 4, null, 'guess'), ga(BILL, 4, null, 'guess')]),
  sensitivity: result([ga(SYS, 1, 'team-only'), ga(BILL, 1, 'team-only'), ga(SYS, 3, null), ga(BILL, 3, null)]),
  periods: result([ga(SYS, 7, '2026-11-01'), ga(SYS, 3, '2026-12-01')]),
  riskStatus: result([ga(SYS, 6, null)]),
  // Claims created after the one summary stamp, with their distinct sources.
  since0: result([{ ...ga(SYS, 3), distinct: 2 }, { ...ga(BILL, 1), distinct: 1 }, { ...ga(PPL, 9), distinct: 1 }]),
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
  assert.deepEqual(o.kinds, { risk: 6, decision: 4, '': 15 });
  assert.deepEqual(by['area-system'].related, [{ path: 'areas/area-people.md', shared: 2 }], 'kin are not related areas');
  assert.deepEqual(by['area-system'].kinds, { risk: 6, decision: 4, '': 4 });
  assert.deepEqual(by['area-system'].kindConfidence, { risk: { '': 6 }, decision: { '': 4 }, '': { guess: 4 } });
  assert.equal(by['area-system'].risks, 6);
  assert.equal(by['area-billing'].restricted, 1);
  assert.deepEqual(by['area-system'].periods, { '2026-11-01': 7, '2026-12-01': 3 });
  assert.equal(by['area-billing'].tooBig, false);
});

test('since-summary counts new member claims and their sources', () => {
  const o = core.computeOutline(areas, counts, cited);
  const sys = o.areas.find((a) => a.id === 'area-system');
  assert.deepEqual(core.sinceStamps(areas), ['2026-11-15T00:00:00Z']);
  assert.deepEqual(core.sinceStamps([{ summarizedAt: 'b' }, { summarizedAt: '2026-11-16T00:00:00Z' }, { summarizedAt: '2026-11-15T00:00:00Z' }, { summarizedAt: '2026-11-16T00:00:00Z' }]), ['2026-11-15T00:00:00Z', '2026-11-16T00:00:00Z'], 'distinct valid stamps');
  assert.equal(sys.since.claims, 3);
  assert.equal(sys.since.sources, 2);
  assert.equal(sys.since.partial, false);
  assert.equal(core.computeOutline(areas, { ...counts, since0: undefined }).areas.find((a) => a.id === 'area-system').since.partial, true, 'a missing since call is partial');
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

test('overlap raises an area in the ranking but never makes it due', () => {
  const text = '## Summary\n\nSays.\n';
  const twins = [area(SYS, { summarizedAt: '2026-11-15T00:00:00Z' }, text), area(PPL, { summarizedAt: '2026-11-15T00:00:00Z' }, text), area(BILL, { summarizedAt: '2026-11-15T00:00:00Z', patches: 1 }, text)];
  const pairs = result([ga(SYS, 5, SYS), ga(PPL, 5, PPL), ga(BILL, 5, BILL), ga(SYS, 5, PPL), ga(PPL, 5, SYS)]);
  const rank = (since) => { const o = core.computeOutline(twins, { pairs, since0: result(since) }); const ranked = core.scoreAreas(o); return { ranked, picked: core.selectRefresh(o, ranked, 2) }; };
  const calm = rank([]);
  assert.deepEqual(calm.ranked.map((r) => [r.path, r.score, r.due]), [[PPL, 1.5, false], [SYS, 1.5, false], [BILL, 0.38, false]]);
  assert.deepEqual(calm.picked.map((p) => p.quiet), [true], 'only the rotating quiet area');
  const churned = rank([ga(BILL, 5), ga(SYS, 5)]);
  assert.deepEqual(churned.picked.map((p) => p.path).sort(), [BILL, SYS]);
  assert.equal(churned.ranked[0].path, SYS, 'overlap still breaks the tie');
});

test('too big flags more than 1,500 members or more than 12 concepts', () => {
  const wide = area('areas/area-wide.md', { concepts: Array.from({ length: 13 }, (_, i) => ({ path: `c/${i}.md` })) });
  const o = core.computeOutline([wide], { pairs: result([ga('areas/area-wide.md', 1, 'areas/area-wide.md')]) });
  assert.equal(o.areas[0].tooBig, true);
  const big = core.computeOutline([areas[2]], { pairs: result([ga(PPL, 1501, PPL)]) });
  assert.equal(big.areas[0].tooBig, true);
});

test('a split is proposed only for an area that is big itself, not one already split', () => {
  const kinds = (direct) => {
    const o = core.computeOutline([areas[2]], { pairs: result([ga(PPL, 1501, PPL)]), direct: result([ga(PPL, direct)]) });
    assert.equal(o.areas[0].tooBig, true, "the views' flag still counts every member");
    return core.structureProposals(o, core.scoreAreas(o)).map((p) => p.kind);
  };
  assert.deepEqual(kinds(1501), ['too-big']);
  assert.deepEqual(kinds(200), []);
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
  const calls = core.outlineCalls(areas);
  assert.equal(calls[0], 'scope: groupCounts(type: "Assertion", by: [{field: "kind"}, {field: "confidence"}], first: 10000) { total truncated groups { values count } }');
  assert.equal(calls[1], 'pairs: groupCounts(type: "Assertion", by: [{field: "memberConcepts", also: ["tags"], classes: $areas}, {field: "memberConcepts", also: ["tags"], classes: $areas}], first: 10000) { total truncated groups { values count } }');
  assert.equal(calls.at(-1), 'since0: groupCounts(type: "Assertion", by: [{field: "memberConcepts", also: ["tags"], classes: $areas}], filters: [{field: "createdTime", op: gt, value: "2026-11-15T00:00:00.000Z"}], distinct: {field: "provenanceSource"}, first: 10000) { total truncated groups { values count distinct } }');
  assert.match(calls[5], /\{field: "createdTime", bucket: MONTH\}/);
  assert.match(calls[6], /^riskStatus: groupCounts\(type: "Assertion", by: \[\{field: "memberConcepts", also: \["tags"\], classes: \$areas\}, \{field: "status"\}\], filters: \[\{field: "kind", op: eq, value: "risk"\}\]/);
  assert.deepEqual(core.outlineCalls([areas[1]]), calls.slice(0, 7), 'no since call before any summary');

  const vars = core.areaVariables(core.buildTree(areas));
  assert.deepEqual(vars.areas.find((c) => c.label === SYS).values, ['#domain/system', 'c/billing.md', 'c/intake.md', 'domain/system'], 'an area holds its descendants\' concepts');
  assert.deepEqual(vars.direct.find((c) => c.label === SYS).values, ['#domain/system', 'c/intake.md', 'domain/system']);
  assert.deepEqual(vars.tops.map((c) => c.label), [PPL, SYS]);
  assert.deepEqual(vars.homes.map((c) => c.label), [BILL, PPL, SYS], 'homes list the deepest area first, then by id, as membership picks a home');
  assert.deepEqual(vars.homes.find((c) => c.label === SYS).values, vars.direct.find((c) => c.label === SYS).values);
  assert.match(core.groupCountsCall('h', [core.HOME]), /classes: \$homes, firstClass: true\}/);
  const { query, variables } = core.groupCountsQuery(calls.slice(0, 3), vars);
  assert.match(query, /^query Outline\(\$areas: \[GroupClassInput!\]!, \$direct: \[GroupClassInput!\]!\) \{/);
  assert.deepEqual(Object.keys(variables), ['areas', 'direct'], 'declares only the variables the calls name');
  assert.equal(core.groupCountsQuery([calls[0]], vars).query.startsWith('{'), true);
});

test('a product scope keeps shared records and drops other products', () => {
  // The scope key gives every in-scope record (naming alpha, or shared with no products) the
  // value alpha and any other record none, so the in-scope records of an area share one group.
  const p = (label, count, inScope, other = label) => ({ values: [label ? [label] : [], other ? [other] : [], inScope ? ['alpha'] : []], count });
  const scoped = {
    scope: result([{ values: [[], [], ['alpha']], count: 8 }, { values: [[], [], []], count: 7 }]),
    pairs: result([p(SYS, 8, true), p(SYS, 7, false)]),
  };
  const alpha = core.computeOutline(areas, scoped, [], { product: 'alpha' });
  assert.equal(alpha.total, 8);
  assert.equal(alpha.areas.find((a) => a.path === SYS).members, 8);
  const calls = core.outlineCalls(areas, { product: 'alpha' });
  assert.ok(calls.every((c) => c.includes('{field: "products", classes: [{label: "alpha", values: ["alpha"], missing: true}], required: true}]')));
  assert.ok(core.outlineCalls(areas).every((c) => !c.includes('"products"')));
});

test('a product scope counts a source once across shared and product claims', () => {
  // One shared claim and one alpha claim, both new since the summary and citing source s-1: the
  // scope key puts both in the one in-scope group, whose distinct count is the answer.
  const since = core.outlineCalls(areas, { product: 'alpha' }).find((c) => c.startsWith('since0:'));
  assert.match(since, /by: \[\{field: "memberConcepts", also: \["tags"\], classes: \$areas\}, \{field: "products", classes: \[\{label: "alpha", values: \["alpha"\], missing: true\}\], required: true\}\], filters: .*distinct: \{field: "provenanceSource"\}/);
  const counts = { since0: result([{ values: [[SYS], ['alpha']], count: 2, distinct: 1 }, { values: [[SYS], []], count: 4, distinct: 3 }]) };
  const sys = core.computeOutline(areas, counts, [], { product: 'alpha' }).areas.find((a) => a.path === SYS);
  assert.deepEqual([sys.since.claims, sys.since.sources], [2, 1]);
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

test('open risks count a risk with no status or an open one, not a closed one', () => {
  // riskStatus groups: [area, status] over kind risk.
  const open = openBy([ga(SYS, 1, 'closed'), ga(SYS, 1, null), ga(BILL, 2, 'Mitigated'), ga(PPL, 3, 'open')]);
  assert.equal(open.get(SYS), 1);
  assert.equal(open.get(BILL), undefined);
  assert.equal(open.get(PPL), 3);

  // Shared computeOutline applies the same open-risk rule for views, code mode, and packets.
  const closedOnly = core.computeOutline(areas, {
    ...counts,
    kindConfidence: result([ga(SYS, 1, 'risk', null), ga(BILL, 2, 'risk', null)]),
    riskStatus: result([ga(SYS, 1, 'closed'), ga(BILL, 1, 'mitigated'), ga(BILL, 1, 'open')]),
  }, cited);
  assert.equal(closedOnly.areas.find((a) => a.path === SYS).risks, 0);
  assert.equal(closedOnly.areas.find((a) => a.path === BILL).risks, 1);
});

test('verifyFindings never matches an explicit missing path by basename and rejects ambiguous basenames', () => {
  const tree = core.buildTree(areas);
  const dupArea = area(
    'areas/area-system.md',
    {
      concepts: [{ path: 'c/intake.md' }],
      findingsSection: { citedAssertions: [{ path: 'assertions/a-1.md' }] },
    },
    '## Findings\n\n- Valid and missing path ([[assertions/a-1]], [[assertions/missing/a-1]]).\n',
  );
  const [checkWithoutMap] = core.verifyFindings(dupArea, tree, cited);
  assert.equal(checkWithoutMap.ok, false);
  assert.deepEqual(checkWithoutMap.problems, [{ target: 'assertions/missing/a-1', reason: 'unresolved' }]);

  const [checkWithMap] = core.verifyFindings(
    { ...dupArea, resolved: { 'assertions/a-1': 'assertions/a-1.md', 'assertions/missing/a-1': null } },
    tree,
    cited,
  );
  assert.equal(checkWithMap.ok, false);
  assert.deepEqual(checkWithMap.problems, [{ target: 'assertions/missing/a-1', reason: 'unresolved' }]);

  const ambigArea = area(
    'areas/area-system.md',
    {
      concepts: [{ path: 'c/intake.md' }],
      findingsSection: { citedAssertions: [{ path: 'assertions/sub1/a-1.md' }, { path: 'assertions/sub2/a-1.md' }] },
    },
    '## Findings\n\n- Ambiguous bare target ([[a-1]]).\n',
  );
  const [ambig] = core.verifyFindings(ambigArea, tree, [
    { path: 'assertions/sub1/a-1.md', memberConcepts: [{ path: 'c/intake.md' }], tags: [] },
    { path: 'assertions/sub2/a-1.md', memberConcepts: [{ path: 'c/intake.md' }], tags: [] },
  ]);
  assert.equal(ambig.ok, false);
  assert.deepEqual(ambig.problems, [{ target: 'a-1', reason: 'unresolved' }]);
});

test('verifyFindings redacts restricted claim headlines in client areas but keeps the problem reason', () => {
  const tree = core.buildTree(areas);
  const clientArea = area(
    'areas/area-system.md',
    {
      concepts: [{ path: 'c/intake.md' }],
      audience: 'client',
      findingsSection: { citedAssertions: [{ path: 'assertions/secret.md' }] },
    },
    '## Findings\n\n- Sensitive note ([[assertions/secret]]).\n',
  );
  const secretRow = {
    path: 'assertions/secret.md',
    headline: 'Top-secret executive margin',
    sensitivity: 'leadership',
    memberConcepts: [{ path: 'c/intake.md' }],
    tags: [],
  };
  const [clientFinding] = core.verifyFindings(clientArea, tree, [secretRow]);
  assert.equal(clientFinding.ok, false);
  assert.deepEqual(clientFinding.problems, [{ target: 'assertions/secret', path: 'assertions/secret.md', reason: 'restricted' }]);
  assert.deepEqual(clientFinding.citations, [{ target: 'assertions/secret', path: 'assertions/secret.md', headline: null }]);

  const [teamFinding] = core.verifyFindings({ ...clientArea, audience: 'team' }, tree, [secretRow]);
  assert.equal(teamFinding.ok, true);
  assert.equal(teamFinding.citations[0].headline, 'Top-secret executive margin');
});

test('resolveTargets narrows ambiguous candidates to Assertions and rejects multi-Assertion ambiguity (S3)', async () => {
  const gql = async (q) => {
    const out = {};
    for (const [, alias, ref] of q.matchAll(/(r\d+): resolve\(ref: "([^"]+)"\)/g)) {
      if (ref === 'shared-name') {
        out[alias] = {
          found: false,
          path: '',
          resolvedType: '',
          candidates: [
            { notePath: 'concepts/shared-name.md', kind: 'NOTE', typeName: 'Concept' },
            { notePath: 'assertions/shared-name.md', kind: 'NOTE', typeName: 'Assertion' },
          ],
        };
      } else if (ref === 'two-assertions') {
        out[alias] = {
          found: false,
          path: '',
          resolvedType: '',
          candidates: [
            { notePath: 'assertions/a/two-assertions.md', kind: 'NOTE', typeName: 'Assertion' },
            { notePath: 'assertions/b/two-assertions.md', kind: 'NOTE', typeName: 'Assertion' },
          ],
        };
      } else {
        out[alias] = { found: false, path: '', resolvedType: '', candidates: [] };
      }
    }
    return out;
  };
  const sample = area(
    'areas/area-system.md',
    { concepts: [{ path: 'c/intake.md' }], findingsSection: { citedAssertions: [{ path: 'assertions/shared-name.md' }] } },
    '## Findings\n\n- Concept+Assertion basename ([[shared-name]]).\n- Two assertions ([[two-assertions]]).\n',
  );
  const resolved = await core.resolveTargets(gql, [sample]);
  assert.equal(resolved['shared-name'], 'assertions/shared-name.md');
  assert.equal(resolved['two-assertions'], null);
});

test('client link checks do work in proportion to the links and hold the same claims', async () => {
  // Every third claim is restricted. The index follows [[policy/cap]] to c0; [[policy/open]] to c1, though c0 is at that path.
  const refs = { '[[policy/cap]]': 0, '[[policy/open]]': 1, 'policy/open.md': 0 };
  for (const n of [60, 600]) {
    let calls = 0;
    let reads = 0;
    const gql = async (q) => {
      calls++;
      if (q.includes('resolve(ref:')) {
        return Object.fromEntries([...q.matchAll(/(r\d+): resolve\(ref: "([^"]+)"\)/g)].map(([, alias, ref]) => {
          const id = refs[ref] ?? ref.match(/^assertions\/c(\d+)\.md$/)?.[1];
          return [alias, id === undefined ? { found: false } : { found: true, path: `assertions/c${id}.md`, resolvedType: 'Assertion' }];
        }));
      }
      const ids = JSON.parse(q.match(/values: (\[.*?\])/)[1]).map((path) => Number(path.match(/\d+/)[0])).sort((x, y) => x - y);
      return { r: ids.map((id) => ({ get path() { reads++; return `assertions/c${id}.md`; }, sensitivity: id % 3 ? 'public' : 'internal' })) };
    };
    const texts = ['[[assertions/c6]], [[assertions/c1]], [[policy/cap]] and [[assertions/c6|again]]', '[[policy/open]]', 'No link', ...Array.from({ length: n }, (_, i) => `[[assertions/c${i}]]`)];
    const notes = texts.map((text, i) => ({ path: `neighborhoods/n${i}.md`, text }));
    assert.deepEqual(await core.restrictedInText(gql, notes), [['assertions/c0.md', 'assertions/c6.md'], [], [], ...Array.from({ length: n }, (_, i) => (i % 3 ? [] : [`assertions/c${i}.md`]))]);
    assert.ok(reads <= 2 * n, `${reads} claim paths read for ${n} links`);
    assert.ok(calls <= 2 + n / 40, `${calls} queries for ${n} links`);

    const resolved = await core.resolveText(gql, notes.map(({ path, text }) => ({ path, summary: text, findings: [] })));
    const entries = [...new Set(resolved.map((a) => a.resolved))].reduce((sum, map) => sum + Object.keys(map).length, 0);
    assert.ok(entries <= 5 * n, `${entries} resolutions kept for ${n} links`);
  }
});

test('resolveText adds to the resolutions each area came with, and never to another area\'s', async () => {
  const gql = async () => ({ r0: { found: true, path: 'assertions/new.md', resolvedType: 'Assertion' } });
  const own = { mine: 'assertions/mine.md', '[[x]]': null };
  const [a, b, c] = await core.resolveText(gql, [own, own, undefined].map((resolved, i) => ({ path: `areas/${i}.md`, summary: '[[x]]', findings: [], resolved })));
  assert.deepEqual([a.resolved.mine, a.resolved['[[x]]']], ['assertions/mine.md', 'assertions/new.md']);
  assert.deepEqual(b.resolved, a.resolved);
  assert.deepEqual([Object.hasOwn(c.resolved, 'mine'), c.resolved['[[x]]']], [false, 'assertions/new.md']);
  assert.deepEqual(own, { mine: 'assertions/mine.md', '[[x]]': null }, 'the map passed in is left alone');
});

test('hasExactDomainTag matches authored tag spelling with or without # and rejects case mismatches (S10)', () => {
  assert.equal(core.hasExactDomainTag(['domain/system'], ['domain/system']), true);
  assert.equal(core.hasExactDomainTag(['#domain/system'], ['domain/system']), true);
  assert.equal(core.hasExactDomainTag(['Domain/System'], ['domain/system']), false);
  assert.equal(core.hasExactDomainTag(['domain/system/sub'], ['domain/system']), false);
});

test('every label clients never see is restricted in client areas, in any case', () => {
  const tree = core.buildTree(areas);
  const linking = area(SYS, { concepts: [{ path: 'c/intake.md' }], findingsSection: { citedAssertions: [{ path: 'assertions/x.md' }] } }, '## Summary\n\nOne [[assertions/x]].\n\n## Findings\n\n- One ([[assertions/x]]).\n');
  const at = (sensitivity) => ({ path: 'assertions/x.md', headline: 'One', sensitivity, memberConcepts: [{ path: 'c/intake.md' }], tags: [] });
  for (const label of ['team-only', 'team_only', 'leadership', 'internal', 'confidential', 'restricted', 'private', 'Team-Only', 'InTeRnAl', 'CONFIDENTIAL']) {
    assert.equal(core.verifyFindings(linking, tree, [at(label)])[0].problems[0]?.reason, 'restricted', label);
    assert.deepEqual(Object.values(core.restrictedLinks(linking, [at(label)])).flat(), ['assertions/x.md'], label);
    const live = { groups: [{ values: [[SYS], ['live'], [], [label]], count: 2 }] };
    const o = core.computeOutline(areas, { ...counts, live, sensitivity: result([ga(SYS, 2, label)]) }, []);
    const { restricted, citable } = o.areas.find((a) => a.path === SYS);
    assert.deepEqual([restricted, citable], [2, 0], label);
  }
  assert.deepEqual(core.LIVE_KEYS.at(-1), { field: 'sensitivity' }, 'grouped by the label itself, not by a list of spellings');
  for (const label of ['client-ready', 'public', '', null]) assert.equal(core.verifyFindings(linking, tree, [at(label)])[0].ok, true, String(label));
});
