import { test } from 'node:test';
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { apply, check, claimExcerpt, packets, rzmQuery, verify } from '../../templates/starters/kb/module/scripts/areas.mjs';

const SCRIPT = fileURLToPath(new URL('../../templates/starters/kb/module/scripts/areas.mjs', import.meta.url));

const SYSTEM_BODY = '---\nid: area-system\ntitle: The system\nconcepts: ["[[concepts/intake]]"]\nsummarizedAt: "2026-11-15T00:00:00Z"\npatches: 1\n---\n## Summary\n\nTakes orders by email.\n\n## Findings\n\n- Orders arrive by email ([[a-1]]).\n';
const area = (path, fields) => ({ path, title: path, kbId: null, parent: null, concepts: [], domains: [], content: '', findingsSection: { citedAssertions: [] }, ...fields });
const AREAS = [
  area('areas/area-system.md', { kbId: 'area-system', title: 'The system', concepts: [{ path: 'concepts/intake.md' }], domains: ['domain/system'], summarizedAt: '2026-11-15T00:00:00Z', patches: 1, content: SYSTEM_BODY, findingsSection: { citedAssertions: [{ path: 'assertions/a-1.md' }] } }),
  area('areas/area-billing.md', { kbId: 'area-billing', title: 'Billing', parent: { path: 'areas/area-system.md' }, concepts: [{ path: 'concepts/billing.md' }] }),
];
const CLAIMS = {
  'assertions/a-1.md': { path: 'assertions/a-1.md', kbId: 'a-1', headline: 'Orders arrive by email', kind: 'fact', confidence: 'validated', createdAt: '2026-11-01T00:00:00Z', updatedAt: '2026-11-01T00:00:00Z', tags: [], memberConcepts: [{ path: 'concepts/intake.md' }], supersededBy: [] },
  'assertions/a-2.md': { path: 'assertions/a-2.md', kbId: 'a-2', headline: 'Budget is tight', kind: 'risk', createdAt: '2026-12-01T00:00:00Z', sensitivity: 'leadership', tags: ['domain/system'], memberConcepts: [], supersededBy: [] },
  'assertions/a-3.md': { path: 'assertions/a-3.md', kbId: 'a-3', headline: 'Billing runs monthly', kind: 'decision', createdAt: '2026-12-02T00:00:00Z', validFrom: '2026-12-01', provenanceSource: 's-1', content: '---\nid: a-3\n---\n\nBilling runs on the first of each month for [[concepts/billing|every account]].\n\n## Sources\n\n- [[s-1]]\n', tags: [], memberConcepts: [{ path: 'concepts/billing.md' }], supersededBy: [] },
  'assertions/a-4.md': { path: 'assertions/a-4.md', kbId: 'a-4', headline: 'Old claim', kind: 'fact', createdAt: '2026-12-03T00:00:00Z', tags: [], memberConcepts: [{ path: 'concepts/intake.md' }], supersededBy: [{ notePath: 'assertions/a-1.md' }] },
  'assertions/a-5.md': { path: 'assertions/a-5.md', kbId: 'a-5', headline: 'Pulled claim', kind: 'decision', createdAt: '2026-12-04T00:00:00Z', withdrawnAt: '2026-12-05', tags: [], memberConcepts: [{ path: 'concepts/intake.md' }], supersededBy: [] },
};
const ga = (label, count, ...extra) => ({ values: [label ? [label] : [], ...extra.map((v) => (v === null ? [] : [v]))], count });
const counts = (groups) => ({ total: groups.reduce((n, x) => n + x.count, 0), truncated: false, groups });
const SYS = 'areas/area-system.md';
const BILL = 'areas/area-billing.md';
// Records by [concepts, tags]: [intake] x3, [billing] x1, [domain/system] x1, [] x2.
const COUNTS = {
  scope: counts([{ values: [['fact'], []], count: 3 }, { values: [['decision'], []], count: 1 }, { values: [['risk'], []], count: 1 }, { values: [[], []], count: 2 }]),
  pairs: counts([ga(SYS, 5, SYS), ga(BILL, 1, BILL), ga(SYS, 1, BILL), ga(BILL, 1, SYS), ga(null, 2, null)]),
  direct: counts([ga(SYS, 4), ga(BILL, 1), ga(null, 2)]),
  kindConfidence: counts([ga(SYS, 3, 'fact', null), ga(SYS, 1, 'decision', null), ga(BILL, 1, 'decision', null), ga(SYS, 1, 'risk', null)]),
  sensitivity: counts([ga(SYS, 1, 'leadership')]),
  periods: counts([]),
  riskStatus: counts([ga(SYS, 1, null)]),
  since0: counts([{ ...ga(SYS, 2), distinct: 2 }, { ...ga(BILL, 1), distinct: 1 }]),
};

/** A GraphQL client answering the queries areas.mjs makes, from the fixtures above. */
function fixture(areas = AREAS, claims = CLAIMS, countOverrides = COUNTS) {
  const calls = [];
  const gql = async (q, variables) => {
    calls.push(q);
    if (q.includes('groupCounts')) {
      assert.deepEqual(Object.keys(variables ?? {}).sort(), ['areas', 'direct']);
      return Object.fromEntries(Object.entries(countOverrides).filter(([k]) => q.includes(`${k}: groupCounts`)));
    }
    if (q.startsWith('{ area(')) return { area: areas };
    if (q.includes('resolve(ref:')) {
      const out = {};
      for (const [, alias, ref] of q.matchAll(/(r\d+): resolve\(ref: "([^"]+)"\)/g)) {
        const matches = ref.includes('/')
          ? Object.keys(claims).filter((p) => p === ref)
          : Object.keys(claims).filter((p) => p === ref || p.endsWith(`/${ref}.md`));
        out[alias] = matches.length === 1
          ? { found: true, path: matches[0], resolvedType: 'Assertion' }
          : { found: false, path: '', resolvedType: '' };
      }
      return out;
    }
    if (q.includes('semantic:')) throw new Error('semantic search is not configured');
    if (q.includes('c: concept(')) {
      const paths = JSON.parse(/values: (\[[^\]]*\])/.exec(q)[1]);
      return { c: paths.map((p) => ({ linkedAssertions: [], linkingAssertions: Object.values(claims).filter((a) => a.memberConcepts.some((c) => c.path === p)) })) };
    }
    if (q.includes('t: assertion(filters: [{field: "tags"')) {
      const tags = JSON.parse(/values: (\[[^\]]*\])/.exec(q)[1]);
      const first = Number(/first: (\d+)/.exec(q)?.[1] ?? 5000);
      const offset = Number(/offset: (\d+)/.exec(q)?.[1] ?? 0);
      const matched = Object.values(claims).filter((a) => (a.tags ?? []).some((t) => tags.includes(t)));
      return { t: matched.slice(offset, offset + first) };
    }
    if (q.includes('r: assertion(filters:')) {
      const paths = JSON.parse(/values: (\[[^\]]*\])/.exec(q)[1]);
      return { r: paths.filter((p) => claims[p]).map((p) => claims[p]) };
    }
    throw new Error(`unexpected query: ${q.slice(0, 80)}`);
  };
  return { gql, calls };
}

test('verify passes supported findings and fails edited or superseded citations', async () => {
  const ok = await verify(fixture().gql);
  assert.deepEqual(ok, { ok: true, failing: 0, areas: [] }, 'a passing run prints nothing per area');
  const full = await verify(fixture().gql, { full: true });
  assert.deepEqual(full.areas.map((a) => [a.path, a.findings.length]), [['areas/area-system.md', 1], ['areas/area-billing.md', 0]]);
  const stale = AREAS.map((a) => (a.path === 'areas/area-system.md' ? { ...a, content: SYSTEM_BODY.replace('([[a-1]])', '([[a-1]], [[a-4]], [[gone]])'), findingsSection: { citedAssertions: [{ path: 'assertions/a-1.md' }, { path: 'assertions/a-4.md' }] } } : a));
  const bad = await verify(fixture(stale).gql, { area: 'areas/area-system.md' });
  assert.equal(bad.ok, false);
  assert.equal(bad.failing, 1);
  assert.deepEqual(bad.areas[0].findings[0].problems.map((p) => p.reason), ['superseded', 'unresolved']);
  const twoFindings = stale.map((a) => (a.path === 'areas/area-system.md' ? { ...a, content: a.content.replace('\n- Orders', '\n- Intake is by email ([[a-1]]).\n- Orders') } : a));
  const compact = await verify(fixture(twoFindings).gql);
  assert.deepEqual(compact.areas.map((a) => [a.path, a.findings.map((f) => f.ok)]), [['areas/area-system.md', [false]]], 'only failing areas and findings');
  await assert.rejects(verify(fixture().gql, { area: 'areas/nope.md' }), /no Area note/);
});

test('check ranks areas and says when a refresh is needed', async () => {
  const r = await check(fixture().gql);
  assert.equal(r.needed, true, 'billing has no summary');
  assert.match(r.summary, /area/);
  assert.match(r.context, /^Ranked areas/);
  assert.match(r.context, /Billing \(areas\/area-billing\.md\) score [\d.]+: rot 0, missing 1/);
  assert.match(r.context, /2 of 7 claims are in no area/);
  assert.deepEqual(await check(fixture([]).gql), { needed: false, summary: 'no Area notes yet' });
  const quiet = await check(fixture([{ ...AREAS[0], content: SYSTEM_BODY }]).gql);
  assert.equal(typeof quiet.needed, 'boolean');
});

test('packets go leaves first, stay bounded, and leave restricted claims out of client areas', async () => {
  const { gql, calls } = fixture();
  const r = await packets(gql, { top: 5 });
  assert.deepEqual(r.packets.map((p) => p.area.path), ['areas/area-billing.md', 'areas/area-system.md']);
  assert.deepEqual(r.selected.map((s) => s.path), r.packets.map((p) => p.area.path), 'packets follow selected');
  const [billing, system] = r.packets;
  assert.equal(billing.mode, 'rewrite');
  assert.deepEqual(billing.claims.map((c) => c.id), ['a-3']);
  assert.equal(system.mode, 'patch');
  assert.deepEqual(system.claims.map((c) => c.id), ['a-3', 'a-1'], 'changed first; a-2 is leadership-only');
  assert.equal(system.claims[0].changed, true);
  assert.equal(system.claims[1].changed, undefined);
  assert.deepEqual(system.children.map((c) => c.title), ['Billing']);
  assert.equal(system.semanticMisfit, null, 'skipped without semantic search');
  for (const p of r.packets) assert.ok(JSON.stringify(p).length <= 16000);
  assert.ok(!calls.some((q) => /assertion\(first:/.test(q)), 'never pages the whole assertion root');
});

test('targeted refresh selects a rewrite for an Area with no prior summary', async () => {
  const { selected, packets: [packet] } = await packets(fixture().gql, { area: 'areas/area-billing.md' });
  assert.equal(selected[0].mode, 'rewrite');
  assert.equal(packet.mode, selected[0].mode);
});

test('targeted Area refresh rewrites after four patches, as weekly maintenance does', async () => {
  for (const [patches, mode] of [[3, 'patch'], [4, 'rewrite']]) {
    const system = { ...AREAS[0], patches };
    const result = await packets(fixture([system, AREAS[1]]).gql, { area: system.path });
    assert.deepEqual(result.selected, [{ path: system.path, mode }]);
    assert.equal(result.packets[0].mode, mode);
  }
});

test('packet claims carry an excerpt and validFrom', async () => {
  const [billing] = (await packets(fixture().gql, { top: 5 })).packets;
  assert.deepEqual(billing.claims[0], { id: 'a-3', path: 'assertions/a-3.md', headline: 'Billing runs monthly', kind: 'decision', confidence: undefined, validFrom: '2026-12-01', source: 's-1', excerpt: 'Billing runs on the first of each month for every account.' });
  assert.equal(claimExcerpt('---\nid: x\n---\n# Title\n\n' + 'word '.repeat(80) + '\n## Connections\n- supersedes [[a-9]]\n').length, 200);
  assert.equal(claimExcerpt('---\nid: x\n---\n\n## Sources\n\n- [[s-1]]\n'), null);
  assert.equal(claimExcerpt('Lead.\n\n## Sources\n\n- s\n\n## Context\n\nMore.'), 'Lead. More.', 'only Sources and Connections are dropped');
});

test('packets leave superseded and withdrawn claims out', async () => {
  const { gql } = fixture();
  const [, system] = (await packets(gql, { top: 5 })).packets;
  const ids = system.claims.map((c) => c.id);
  assert.ok(!ids.includes('a-4') && !ids.includes('a-5'), ids.join());
  assert.deepEqual(system.selection, { rule: system.selection.rule, of: 2, changed: 1 });
  assert.match(system.selection.rule, /^created or updated after summarizedAt, newest first; then round-robin/);
});

test('a parent packet says to use the child summaries applied earlier in the run', async () => {
  const r = await packets(fixture().gql, { top: 5 });
  assert.equal(r.packets[1].children[0].summary, null);
  assert.match(r.packets[1].childrenNote, /^Billing is refreshed earlier in this run: summarize from the summaries you just applied/);
  assert.equal(r.packets[0].childrenNote, undefined);
  const alone = await packets(fixture().gql, { area: 'areas/area-system.md' });
  assert.equal(alone.packets[0].childrenNote, undefined, 'no note when the child is not in the run');
});

test('areas with no summary bypass --top', async () => {
  const r = await packets(fixture().gql, { top: 0 });
  assert.deepEqual(r.selected, [{ path: 'areas/area-billing.md', mode: 'rewrite' }]);
  assert.match((await check(fixture().gql)).summary, /^1 area with no summary yet \(all included, outside --top\)/);
});

test('apply writes text and stamps, and refuses failing findings', async () => {
  const root = mkdtempSync(join(tmpdir(), 'kb-areas-'));
  try {
    mkdirSync(join(root, 'areas'));
    const file = join(root, 'areas/area-system.md');
    writeFileSync(file, SYSTEM_BODY + '\n## Notes\n\nKeep me.\n');
    const now = '2026-12-06T12:00:00.000Z';
    const refused = await apply(root, fixture().gql, { area: 'areas/area-system.md', summary: 'New.', findings: ['Old claim ([[a-4]]).'], now });
    assert.equal(refused.ok, false);
    assert.equal(refused.findings[0].problems[0].reason, 'superseded');
    assert.equal(readFileSync(file, 'utf8'), SYSTEM_BODY + '\n## Notes\n\nKeep me.\n', 'a refused apply writes nothing');
    const done = await apply(root, fixture().gql, { area: 'areas/area-system.md', summary: 'Orders come by email and intake is manual.', findings: [{ text: 'Orders arrive by email ([[assertions/a-1]]).' }], now });
    assert.equal(done.ok, true);
    const text = readFileSync(file, 'utf8');
    assert.match(text, /summarizedAt: "2026-12-06T12:00:00.000Z"/);
    assert.match(text, /patches: 2/);
    assert.match(text, /concepts: \["\[\[concepts\/intake\]\]"\]/, 'structure fields are untouched');
    assert.match(text, /## Summary\n\nOrders come by email and intake is manual\.\n\n## Findings\n\n- Orders arrive by email \(\[\[assertions\/a-1\]\]\)\.\n\n## Notes\n\nKeep me\.\n$/);
    await apply(root, fixture().gql, { area: 'areas/area-system.md', summary: 'Rewritten.', findings: ['Orders arrive by email ([[a-1]]).'], rewrite: true, now });
    assert.match(readFileSync(file, 'utf8'), /patches: 0\nrewrittenAt: "2026-12-06T12:00:00.000Z"|rewrittenAt: "2026-12-06T12:00:00.000Z"\npatches: 0/);
    await assert.rejects(apply(root, fixture().gql, { area: '../escape.md', summary: 'x', findings: ['y [[a-1]]'] }), /not an Area note/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('the CLI exits non-zero when verify fails or apply refuses', { skip: process.platform === 'win32' && 'needs an executable fake rzm' }, () => {
  const dir = mkdtempSync(join(tmpdir(), 'kb-areas-rzm-'));
  const outside = mkdtempSync(join(tmpdir(), 'kb-areas-input-'));
  try {
    const rows = JSON.stringify(AREAS.map((a) => (a.path === 'areas/area-system.md' ? { ...a, content: SYSTEM_BODY.replace('[[a-1]]', '[[gone]]'), findingsSection: { citedAssertions: [] } } : a)));
    const fake = join(dir, 'rzm');
    writeFileSync(fake, `#!${process.execPath}\nconst q = process.argv[process.argv.indexOf('--query') + 1];\nprocess.stdout.write(JSON.stringify({ data: q.startsWith('{ area(') ? { area: ${rows} } : { r: [] } }));\n`);
    chmodSync(fake, 0o755);
    const r = spawnSync(process.execPath, [SCRIPT, 'verify'], { cwd: dir, env: { ...process.env, RZM: fake }, encoding: 'utf8' });
    assert.equal(r.status, 1, r.stderr);
    assert.match(r.stderr, /1 finding fail: areas\/area-system\.md/);
    assert.equal(JSON.parse(r.stdout).areas[0].findings[0].problems[0].reason, 'unresolved');
    assert.equal(JSON.parse(r.stdout).areas.length, 1, 'only the failing area');
    const full = spawnSync(process.execPath, [SCRIPT, 'verify', '--full'], { cwd: dir, env: { ...process.env, RZM: fake }, encoding: 'utf8' });
    assert.equal(full.status, 1, full.stderr);
    assert.equal(JSON.parse(full.stdout).areas.length, 2, '--full lists every area');
    const input = join(outside, 'area.json');
    writeFileSync(input, JSON.stringify({ summary: 'New.', findings: ['Gone ([[gone]]).'] }));
    const applied = spawnSync(process.execPath, [SCRIPT, 'apply', '--area', 'areas/area-system.md', '--input', input], { cwd: dir, env: { ...process.env, RZM: fake }, encoding: 'utf8' });
    assert.equal(applied.status, 1, applied.stderr);
    assert.equal(JSON.parse(applied.stdout).findings[0].problems[0].reason, 'unresolved', 'reads an --input file outside the repo');
  } finally {
    rmSync(dir, { recursive: true, force: true });
    rmSync(outside, { recursive: true, force: true });
  }
});

test('client packets redact restricted claim headlines and omit team-audience child summaries', async () => {
  const clientBody = '---\nid: area-system\n---\n## Summary\n\nClient overview.\n\n## Findings\n\n- Restricted citation ([[a-2]]).\n';
  const teamChildBody = '---\nid: area-billing\naudience: team\n---\n## Summary\n\nInternal team-only margin pressure.\n\n## Findings\n\n- Budget is tight ([[a-2]]).\n';
  const testAreas = [
    area('areas/area-system.md', {
      kbId: 'area-system',
      title: 'The system',
      audience: 'client',
      domains: ['domain/system'],
      summarizedAt: '2026-11-15T00:00:00Z',
      patches: 1,
      content: clientBody,
      findingsSection: { citedAssertions: [{ path: 'assertions/a-2.md' }] },
    }),
    area('areas/area-billing.md', {
      kbId: 'area-billing',
      title: 'Internal Billing',
      audience: 'team',
      parent: { path: 'areas/area-system.md' },
      domains: ['domain/system'],
      content: teamChildBody,
      findingsSection: { citedAssertions: [{ path: 'assertions/a-2.md' }] },
    }),
  ];
  const restrictedOnlyClaims = { 'assertions/a-2.md': CLAIMS['assertions/a-2.md'] };
  const r = await packets(fixture(testAreas, restrictedOnlyClaims).gql, { top: 5 });
  const sysPacket = r.packets.find((p) => p.area.path === SYS);
  assert.deepEqual(sysPacket.claims, []);
  assert.equal(sysPacket.failingFindings.length, 1);
  assert.deepEqual(sysPacket.failingFindings[0].problems, [
    { target: 'a-2', path: 'assertions/a-2.md', reason: 'restricted' },
  ]);
  assert.deepEqual(sysPacket.failingFindings[0].citations, [
    { target: 'a-2', path: 'assertions/a-2.md', headline: null },
  ]);
  assert.deepEqual(sysPacket.children, [], 'team-audience child is excluded from client packet');
  assert.equal(sysPacket.childrenNote, undefined, 'team-audience child is not named in childrenNote');
  const serialized = JSON.stringify(sysPacket);
  assert.ok(!serialized.includes('Budget is tight'), 'restricted claim headline must not leak');
  assert.ok(!serialized.includes('Internal team-only margin pressure'), 'team child summary prose must not leak');

  const taskText = readFileSync(new URL('../../templates/starters/kb/module/tasks/areas.yml', import.meta.url), 'utf8');
  assert.match(taskText, /team.*child.*client/i);
});

test('verify and apply reject explicit missing paths sharing a basename and ambiguous bare targets', async () => {
  const root = mkdtempSync(join(tmpdir(), 'kb-areas-s3-'));
  try {
    mkdirSync(join(root, 'areas'));
    writeFileSync(join(root, 'areas/area-system.md'), SYSTEM_BODY);
    const dupClaims = {
      ...CLAIMS,
      'assertions/sub1/dup.md': { ...CLAIMS['assertions/a-1.md'], path: 'assertions/sub1/dup.md', kbId: 'dup-1' },
      'assertions/sub2/dup.md': { ...CLAIMS['assertions/a-1.md'], path: 'assertions/sub2/dup.md', kbId: 'dup-2' },
    };
    const badPathAreas = AREAS.map((a) => (a.path === SYS
      ? {
          ...a,
          content: SYSTEM_BODY.replace('([[a-1]])', '([[assertions/a-1]], [[assertions/missing/a-1]])'),
          findingsSection: { citedAssertions: [{ path: 'assertions/a-1.md' }] },
        }
      : a));
    const v = await verify(fixture(badPathAreas, dupClaims).gql, { area: SYS });
    assert.equal(v.ok, false);
    assert.deepEqual(v.areas[0].findings[0].problems, [{ target: 'assertions/missing/a-1', reason: 'unresolved' }]);

    const refusedPath = await apply(root, fixture(AREAS, dupClaims).gql, {
      area: SYS,
      summary: 'Test.',
      findings: ['Valid and missing ([[assertions/a-1]], [[assertions/missing/a-1]]).'],
    });
    assert.equal(refusedPath.ok, false);
    assert.deepEqual(refusedPath.findings[0].problems, [{ target: 'assertions/missing/a-1', reason: 'unresolved' }]);

    const refusedAmbig = await apply(root, fixture(AREAS, dupClaims).gql, {
      area: SYS,
      summary: 'Test.',
      findings: ['Ambiguous ([[dup]]).'],
    });
    assert.equal(refusedAmbig.ok, false);
    assert.deepEqual(refusedAmbig.findings[0].problems, [{ target: 'dup', reason: 'unresolved' }]);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('packets page domain-tagged claims cleanly at 5,000 and 5,001 using indexed tag filters', async () => {
  const domainAreas = [
    area('areas/area-system.md', {
      kbId: 'area-system',
      title: 'The system',
      domains: ['domain/system'],
      summarizedAt: '2026-11-15T00:00:00Z',
      patches: 1,
      content: SYSTEM_BODY,
      findingsSection: { citedAssertions: [] },
    }),
  ];
  for (const count of [5000, 5001]) {
    const bulk = {};
    for (let i = 0; i < count; i++) {
      const p = `assertions/d-${String(i).padStart(5, '0')}.md`;
      bulk[p] = {
        path: p,
        kbId: `d-${i}`,
        headline: `Claim ${i}`,
        kind: 'fact',
        confidence: 'validated',
        createdAt: '2026-11-01T00:00:00Z',
        tags: ['domain/system'],
        memberConcepts: [],
        supersededBy: [],
      };
    }
    const { gql, calls } = fixture(domainAreas, bulk);
    const r = await packets(gql, { area: SYS });
    assert.equal(r.packets[0].selection.of, count, `exact candidate count at ${count}`);
    const tagCalls = calls.filter((q) => q.includes('t: assertion('));
    assert.equal(tagCalls.length, 2, `pages offset 0 and offset 5000 at ${count}`);
    assert.ok(tagCalls.every((q) => q.includes('filters: [{field: "tags", op: in') && !q.includes('property:')));
  }
});

test('packets report open-risk counts using the shared riskStatus rule', async () => {
  const closedCounts = {
    ...COUNTS,
    riskStatus: counts([ga(SYS, 1, 'closed')]),
  };
  const r = await packets(fixture(AREAS, CLAIMS, closedCounts).gql, { area: SYS });
  assert.equal(r.packets[0].stats.risks, 0);
});

test('packets exclude case-mismatched domain tags returned by case-insensitive indexed tag filters (S10)', async () => {
  const domainAreas = [
    area('areas/area-system.md', {
      kbId: 'area-system',
      title: 'The system',
      domains: ['domain/system'],
      summarizedAt: '2026-11-15T00:00:00Z',
      patches: 1,
      content: SYSTEM_BODY,
      findingsSection: { citedAssertions: [] },
    }),
  ];
  const caseClaims = {
    'assertions/exact.md': { ...CLAIMS['assertions/a-1.md'], path: 'assertions/exact.md', kbId: 'a-exact', memberConcepts: [], tags: ['domain/system'] },
    'assertions/wrong-case.md': { ...CLAIMS['assertions/a-1.md'], path: 'assertions/wrong-case.md', kbId: 'a-wrong', memberConcepts: [], tags: ['Domain/System'] },
  };
  // Simulate SQLite value_norm returning both case-folded matches.
  const base = fixture(domainAreas, caseClaims).gql;
  const gql = async (q, vars) => {
    if (q.includes('t: assertion(filters: [{field: "tags"')) {
      return { t: Object.values(caseClaims) };
    }
    return base(q, vars);
  };
  const r = await packets(gql, { area: SYS });
  assert.deepEqual(r.packets[0].claims.map((c) => c.id), ['a-exact']);
});

test('apply refuses to overwrite Area notes reserved by .rhizome/source-ownership.yml and fails closed when invalid', async () => {
  const root = mkdtempSync(join(tmpdir(), 'kb-areas-ownership-'));
  try {
    mkdirSync(join(root, 'areas'), { recursive: true });
    mkdirSync(join(root, '.rhizome'), { recursive: true });
    const file = join(root, 'areas/area-system.md');
    writeFileSync(file, SYSTEM_BODY);
    writeFileSync(
      join(root, '.rhizome/source-ownership.yml'),
      'sources:\n  - owner: upstream-sync\n    reason: Generated from external catalog\n    paths:\n      - areas/**/*.md\n',
    );
    await assert.rejects(
      apply(root, fixture().gql, {
        area: SYS,
        summary: 'Should not write.',
        findings: ['Orders arrive by email ([[assertions/a-1]]).'],
      }),
      /kb_source_owned: areas\/area-system\.md is read-only \(upstream-sync\)/,
    );
    assert.equal(readFileSync(file, 'utf8'), SYSTEM_BODY, 'reserved area note is untouched');

    writeFileSync(join(root, '.rhizome/source-ownership.yml'), 'not valid ownership yaml\n');
    await assert.rejects(
      apply(root, fixture().gql, {
        area: SYS,
        summary: 'Should not write.',
        findings: ['Orders arrive by email ([[assertions/a-1]]).'],
      }),
      /kb_source_ownership_invalid/,
    );
    assert.equal(readFileSync(file, 'utf8'), SYSTEM_BODY, 'malformed ownership config fails closed');
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('rzmQuery retries read queries once on transient cancellation or priority yield, never retries mutations or other errors', { skip: process.platform === 'win32' && 'needs an executable fake rzm' }, async () => {
  const dir = mkdtempSync(join(tmpdir(), 'kb-areas-retry-'));
  try {
    const countFile = join(dir, 'count.txt');
    const modeFile = join(dir, 'mode.txt');
    const fake = join(dir, 'rzm');
    writeFileSync(fake, `#!${process.execPath}
const fs = require('node:fs');
const count = Number(fs.existsSync(${JSON.stringify(countFile)}) ? fs.readFileSync(${JSON.stringify(countFile)}, 'utf8') : '0') + 1;
fs.writeFileSync(${JSON.stringify(countFile)}, String(count));
const mode = fs.readFileSync(${JSON.stringify(modeFile)}, 'utf8').trim();
if (mode === 'gql-cancel-once' && count === 1) {
  process.stdout.write(JSON.stringify({ errors: [{ message: 'query failed: context canceled' }] }));
  process.exit(0);
}
if (mode === 'stderr-yield-once' && count === 1) {
  process.stderr.write('transient error\\nquery yielded to an external priority\\n');
  process.exit(1);
}
if (mode === 'always-cancel') {
  process.stdout.write(JSON.stringify({ errors: [{ message: 'context canceled' }] }));
  process.exit(0);
}
if (mode === 'syntax-err') {
  process.stdout.write(JSON.stringify({ errors: [{ message: 'syntax error near foo' }] }));
  process.exit(0);
}
process.stdout.write(JSON.stringify({ data: { ok: count } }));
`);
    chmodSync(fake, 0o755);
    const gql = rzmQuery(dir, fake);
    const reset = (mode) => { writeFileSync(countFile, '0'); writeFileSync(modeFile, mode); };

    // 1. GraphQL error matching context canceled retries once and succeeds.
    reset('gql-cancel-once');
    assert.deepEqual(await gql('{ ok }'), { ok: 2 });
    assert.equal(Number(readFileSync(countFile, 'utf8')), 2);

    // 2. Non-JSON stderr error matching yielded to an external priority retries once and succeeds.
    reset('stderr-yield-once');
    assert.deepEqual(await gql('{ ok }'), { ok: 2 });
    assert.equal(Number(readFileSync(countFile, 'utf8')), 2);

    // 3. Persistent cancellation retries at most once (2 attempts total), then throws.
    reset('always-cancel');
    await assert.rejects(gql('{ ok }'), /context canceled/);
    assert.equal(Number(readFileSync(countFile, 'utf8')), 2);

    // 4. Non-transient error does not retry (1 attempt).
    reset('syntax-err');
    await assert.rejects(gql('{ ok }'), /syntax error/);
    assert.equal(Number(readFileSync(countFile, 'utf8')), 1);

    // 5. Mutation never retries even on context canceled (1 attempt).
    reset('gql-cancel-once');
    await assert.rejects(gql('mutation { nope }'), /context canceled/);
    assert.equal(Number(readFileSync(countFile, 'utf8')), 1);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test('rzmQuery defaults to <root>/bin/rzm when RZM is unset', { skip: process.platform === 'win32' && 'needs an executable fake rzm' }, async () => {
  const dir = mkdtempSync(join(tmpdir(), 'kb-areas-binrzm-'));
  const prev = process.env.RZM;
  delete process.env.RZM;
  try {
    mkdirSync(join(dir, 'bin'), { recursive: true });
    const binRzm = join(dir, 'bin', 'rzm');
    writeFileSync(binRzm, `#!${process.execPath}\nprocess.stdout.write(JSON.stringify({ data: { from: 'bin-rzm' } }));\n`);
    chmodSync(binRzm, 0o755);
    const gql = rzmQuery(dir);
    assert.deepEqual(await gql('{ from }'), { from: 'bin-rzm' });
  } finally {
    if (prev !== undefined) process.env.RZM = prev;
    rmSync(dir, { recursive: true, force: true });
  }
});
