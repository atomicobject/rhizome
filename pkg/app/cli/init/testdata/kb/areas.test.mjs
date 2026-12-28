import { test } from 'node:test';
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, symlinkSync, unlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { PACKET_BYTES, apply, check, claimExcerpt, packets, rzmQuery, structure, verify } from '../../templates/starters/kb/module/scripts/areas.mjs';
import { evolve, planEvolve } from '../../templates/starters/kb/module/scripts/lib/areas-evolve.mjs';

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

// Topics as readUnplaced reads them: [path or tag, live claims, restricted claims].
const topicCounts = (rows, ...extra) => counts(rows.flatMap(([key, claims, restricted = 0]) => [
  { values: [[key], ['live'], [], [], ...extra], count: claims - restricted },
  { values: [[key], ['live'], [], ['restricted'], ...extra], count: restricted },
  { values: [[key], ['live'], ['dropped'], [], ...extra], count: 50 },
].filter((g) => g.count)));

/** A GraphQL client answering the queries areas.mjs makes, from the fixtures above. */
function fixture(areas = AREAS, claims = CLAIMS, countOverrides = COUNTS, { concepts = [], tags = [], total = 7 } = {}) {
  const calls = [];
  const gql = async (q, variables) => {
    calls.push(q);
    if (q.includes('byConcept:')) return { byConcept: topicCounts(concepts), byTag: topicCounts(tags, []), all: { total, truncated: true, groups: [] } };
    if (q.includes('concepts: concept(')) {
      const offset = Number(/offset: (\d+)/.exec(q)[1]);
      return { concepts: concepts.slice(offset, offset + 5000).map(([path]) => ({ path, title: path.split('/').pop().replace('.md', ''), headline: `About ${path}`, products: [] })) };
    }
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

test("an area's products never narrow its packet", async () => {
  const claims = Object.fromEntries([['web', ['web']], ['mobile', ['mobile']], ['shared', []]].map(([id, products]) => [`assertions/${id}.md`, { ...CLAIMS['assertions/a-1.md'], path: `assertions/${id}.md`, kbId: id, products }]));
  const p = (await packets(fixture([{ ...AREAS[0], products: ['web'] }], claims).gql, { area: SYS })).packets[0];
  assert.deepEqual(p.claims.map((c) => c.id).sort(), ['mobile', 'shared', 'web']);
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
    assert.match(r.stderr, /1 failure\n- areas\/area-system\.md: .*\(unresolved\)/);
    assert.equal(JSON.parse(r.stdout).areas[0].findings[0].problems[0].reason, 'unresolved');
    assert.equal(JSON.parse(r.stdout).areas.length, 1, 'only the failing area');
    const full = spawnSync(process.execPath, [SCRIPT, 'verify', '--full'], { cwd: dir, env: { ...process.env, RZM: fake }, encoding: 'utf8' });
    assert.equal(full.status, 1, full.stderr);
    assert.equal(JSON.parse(full.stdout).areas.length, 2, '--full lists every area');
    const saved = join(outside, 'before.json');
    writeFileSync(saved, r.stdout);
    const known = spawnSync(process.execPath, [SCRIPT, 'verify', '--baseline', saved], { cwd: dir, env: { ...process.env, RZM: fake }, encoding: 'utf8' });
    assert.equal(known.status, 0, 'a failure the saved report has does not count');
    assert.deepEqual([JSON.parse(known.stdout).failing, JSON.parse(known.stdout).sinceBaseline.new, JSON.parse(known.stdout).sinceBaseline.existing.length], [1, [], 1]);
    writeFileSync(saved, JSON.stringify({ ok: true, failing: 0, areas: [] }));
    const fresh = spawnSync(process.execPath, [SCRIPT, 'verify', '--stdin'], { cwd: dir, env: { ...process.env, RZM: fake }, encoding: 'utf8', input: JSON.stringify({ baseline: saved }) });
    assert.equal(fresh.status, 1);
    assert.match(fresh.stderr, /1 new failure, 0 already in/);
    writeFileSync(saved, '{}');
    assert.match(spawnSync(process.execPath, [SCRIPT, 'verify', '--baseline', saved], { cwd: dir, env: { ...process.env, RZM: fake }, encoding: 'utf8' }).stderr, /is not a saved report of this command/);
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

test('structure with no areas lists every topic, biggest first, and counts live claims', async () => {
  const topics = { concepts: [['concepts/intake.md', 5, 2], ['concepts/billing.md', 9], ['concepts/idle.md', 0]], tags: [['domain/people', 6, 6], ['urgent', 40]], total: 31 };
  const r = await structure(fixture([], {}, {}, topics).gql);
  assert.deepEqual([r.total, r.unfiled, r.areas, r.proposals], [31, 31, [], []]);
  assert.deepEqual(r.unplaced, [
    { concept: 'concepts/billing.md', title: 'billing', headline: 'About concepts/billing.md', products: [], claims: 9, restricted: 0 },
    { domain: 'domain/people', title: 'people', products: [], claims: 6, restricted: 6 },
    { concept: 'concepts/intake.md', title: 'intake', headline: 'About concepts/intake.md', products: [], claims: 5, restricted: 2 },
    { concept: 'concepts/idle.md', title: 'idle', headline: 'About concepts/idle.md', products: [], claims: 0, restricted: 0 },
  ]);
});

test('structure with areas shows the tree and only what no area holds', async () => {
  const r = await structure(fixture(AREAS, CLAIMS, COUNTS, { concepts: [['concepts/intake.md', 3], ['concepts/team.md', 2]], tags: [['domain/system', 1], ['#domain/people', 4]] }).gql);
  assert.deepEqual([r.total, r.unfiled], [7, 2]);
  assert.deepEqual(r.areas.map((a) => [a.path, a.parent, a.members, a.direct, a.concepts]), [[SYS, null, 5, 4, ['concepts/intake.md']], [BILL, SYS, 1, 1, ['concepts/billing.md']]]);
  assert.deepEqual(r.unplaced.map((t) => t.concept ?? t.domain), ['domain/people', 'concepts/team.md']);
  assert.equal(r.proposals[0].kind, 'unfiled');
});

test('structure stays bounded, says what it left out, and pages concepts', async () => {
  const concepts = Array.from({ length: 5001 }, (_, i) => [`concepts/topic-${String(i).padStart(4, '0')}.md`, 6000 - i]);
  const wide = [area(SYS, { concepts: Array.from({ length: 3000 }, (_, i) => ({ path: `concepts/held-${i}.md` })) })];
  const { gql, calls } = fixture(wide, CLAIMS, COUNTS, { concepts });
  const r = await structure(gql);
  assert.ok(Buffer.byteLength(JSON.stringify(r)) <= PACKET_BYTES);
  assert.equal(calls.filter((q) => q.includes('concepts: concept(')).length, 2);
  assert.equal(r.unplaced[0].claims, 6000);
  assert.ok(r.unplaced.length >= 20);
  assert.equal(r.unplaced.length + r.omitted.unplaced, 5001);
  assert.equal(r.areas[0].concepts.length + r.areas[0].topicsOmitted, 3000);
  assert.equal(r.omitted.areaTopics, r.areas[0].topicsOmitted);
});

test('check asks for structure work only when enough topics with claims sit in no area', async () => {
  const quiet = [{ ...AREAS[0], domains: ['domain/system'], content: SYSTEM_BODY }];
  const calm = { ...COUNTS, pairs: counts([ga(SYS, 50, SYS)]), since0: counts([]) };
  for (const [areas, topics, needed, summary] of [
    [[], [['concepts/a.md', 9]], false, /^no Area notes yet$/],
    [[], [['concepts/a.md', 9], ['concepts/b.md', 2]], false, /^no Area notes yet$/],
    [[], [['concepts/a.md', 9], ['concepts/b.md', 3]], true, /^no Area notes yet; 2 topics ready to group$/],
    [quiet, [['concepts/a.md', 2]], false, /^no area is due for a refresh$/],
    [quiet, [['concepts/a.md', 3]], true, /^1 topic in no area$/],
    [quiet, [['concepts/intake.md', 30]], false, /^no area is due for a refresh$/],
  ]) {
    const r = await check(fixture(areas, CLAIMS, calm, { concepts: topics }).gql);
    assert.equal(r.needed, needed, JSON.stringify(topics));
    assert.match(r.summary, summary);
  }
  const wide = [{ ...quiet[0], concepts: ['intake', ...Array(12).keys()].map((c) => ({ path: `concepts/${c}.md` })) }];
  const big = await check(fixture(wide, CLAIMS, calm).gql);
  assert.equal(big.needed, false, 'a wide area alone never starts a paid run');
  assert.match(big.context, /Structure to review:\n.*\n?- The system: \d+ direct members, 13 direct concepts/s);
});

test('check starts no run while the index cannot see Area notes', async () => {
  const { gql } = fixture([], CLAIMS, COUNTS, { concepts: [['concepts/a.md', 9], ['concepts/b.md', 9]] });
  await inVault({}, async ({ root, put }) => {
    assert.equal((await check(gql, root)).needed, true);
    put('areas/area-a.md', '---\nid: area-a\n---\n');
    assert.match((await check(gql, root)).summary, /^1 note under areas\/ but none in the index; run `rzm index`/);
    rmSync(join(root, 'areas'), { recursive: true });
    put('.rhizome/config.yml', 'notes:\n  includes: ["assertions/**"]\n');
    const r = await check(gql, root);
    assert.deepEqual([r.needed, /add-note-includes/.test(r.summary)], [false, true]);
  });
});

test('check starts no run for areas that only overlap, and still ranks and reports the overlap', async () => {
  const twins = [SYS, BILL].map((path) => ({ ...AREAS[0], path, kbId: path.slice(6, -3), title: path }));
  const shared = { ...COUNTS, pairs: counts([ga(SYS, 5, SYS), ga(BILL, 5, BILL), ga(SYS, 5, BILL), ga(BILL, 5, SYS)]), since0: counts([]) };
  const calm = await check(fixture(twins, CLAIMS, shared).gql);
  assert.equal(calm.needed, false, calm.summary);
  assert.match(calm.context, /score 1\.88: .*overlap 1\n/);
  assert.match(calm.context, /shares 100% of its members with a sibling/);
  const churned = await check(fixture(twins, CLAIMS, { ...shared, since0: counts([{ ...ga(SYS, 5), distinct: 1 }]) }).gql);
  assert.match(churned.summary, /^1 summarized area to refresh/);
});

test('an area with nothing its audience can cite is never due, and is listed for review', async () => {
  const live = (...rows) => topicCounts(rows);
  const failing = AREAS.map((a) => (a.path === SYS ? { ...a, content: SYSTEM_BODY.replace('[[a-1]]', '[[gone]]') } : a));
  for (const [audience, claims, restricted, expected] of [['client', 0, 0, false], ['client', 3, 3, false], ['client', 3, 2, true], ['team', 3, 3, true]]) {
    const areas = failing.map((a) => ({ ...a, audience }));
    const { gql } = fixture(areas, CLAIMS, { ...COUNTS, live: live([SYS, claims, restricted], [BILL, claims, restricted]) });
    const r = await check(gql);
    const label = `${audience} ${claims}/${restricted}`;
    assert.equal(r.needed, expected, `${label}: ${r.summary}`);
    assert.equal((await packets(gql, { top: 5 })).selected.length, expected ? 2 : 0, label);
    assert.equal(/Billing holds no current claim its (client|team) audience can see/.test(r.context), !expected, label);
  }
  const cut = { ...COUNTS, live: { ...live(), truncated: true } };
  assert.equal((await check(fixture(AREAS, CLAIMS, cut).gql)).needed, true, 'a cut-off count never hides a due area');
});

test('a claim restricted after it was summarized never reaches a client parent, and its area is rewritten', async () => {
  const parent = { ...AREAS[1], path: 'areas/area-top.md', kbId: 'area-top', title: 'Top', parent: null };
  const areas = [parent, { ...AREAS[0], parent: { path: parent.path } }];
  const live = topicCounts([[parent.path, 5, 1], [SYS, 5, 1]]);
  const childOf = async (claims, counted = live, audience = 'client') => {
    const { gql } = fixture(areas.map((a) => (a === parent ? { ...a, audience } : a)), claims, { ...COUNTS, live: counted });
    return (await packets(gql, { area: parent.path })).packets[0].children[0];
  };
  const restricted = { ...CLAIMS, 'assertions/a-1.md': { ...CLAIMS['assertions/a-1.md'], sensitivity: 'leadership' } };
  assert.equal((await childOf(CLAIMS)).summary, 'Takes orders by email.');
  for (const child of [await childOf(restricted), await childOf(CLAIMS, topicCounts([[parent.path, 5, 1], [SYS, 1, 1]]))]) {
    assert.equal(child.summary, null);
    assert.match(child.summaryWithheld, /claims this audience cannot see/);
  }
  assert.equal((await childOf(restricted, live, 'team')).summary, 'Takes orders by email.');
  const own = await packets(fixture(AREAS, restricted).gql, { area: SYS });
  assert.deepEqual([own.selected[0].mode, own.packets[0].mode], ['rewrite', 'rewrite']);
  assert.ok(!JSON.stringify(own.packets[0]).includes('rders by email') && !JSON.stringify(own.packets[0]).includes('Orders arrive'), 'the old text is withheld from its own packet');
  const uncited = [{ ...AREAS[0], content: SYSTEM_BODY.replace('[[a-1]]', 'no link'), findingsSection: { citedAssertions: [] } }, AREAS[1]];
  const [closed] = (await packets(fixture(uncited, CLAIMS, { ...COUNTS, live: topicCounts([[SYS, 1, 1]]) }).gql, { area: SYS })).packets;
  assert.deepEqual([closed.mode, closed.text.summary, closed.failingFindings[0].text], ['rewrite', null, null], 'an area with nothing to cite shows no old text at all');
  const summaryless = [{ ...uncited[0], content: uncited[0].content.replace('Takes orders by email.', '') }, AREAS[1]];
  const [bare] = (await packets(fixture(summaryless, CLAIMS, { ...COUNTS, live: topicCounts([[SYS, 1, 1]]) }).gql, { area: SYS })).packets;
  assert.deepEqual([bare.mode, bare.text.findings, bare.failingFindings[0].text], ['rewrite', [], null], 'findings alone are withheld too');
  // A spelling the verifier cannot resolve still counts as a citation of the claim.
  areas[1] = { ...areas[1], content: SYSTEM_BODY.replace('[[a-1]]', '[[../assertions/a-1]]') };
  assert.equal((await childOf(restricted)).summary, null);
  const finding = (await verify(fixture(areas, restricted).gql, { area: SYS })).areas[0].findings.at(-1);
  assert.equal(finding.problems[0].reason, 'restricted');
  assert.match(finding.text, /findings/);
  // So does one outside the findings, which starts a refresh and fails verify.
  const outside = [{ ...AREAS[0], content: SYSTEM_BODY.replace('[[a-1]]', '[[a-3]]').replace('by email.', 'by email ([[a-1]]).'), findingsSection: { citedAssertions: [] }, linked: [{ path: 'assertions/a-1.md' }] }, AREAS[1]];
  const quiet = { ...COUNTS, since0: counts([]) };
  // The index's links leave out Markdown ones, so text with one is withheld and rewritten.
  for (const [link, more] of [['[x](../assertions/a-1.md)', ''], ['[x][cost]', '\n## References\n\n[cost]: ../assertions/a-1.md\n']]) {
    const markdown = { ...outside[0], content: outside[0].content.replace('([[a-1]])', `(${link})`) + more, linked: [] };
    assert.match((await check(fixture([markdown, AREAS[1]], restricted, quiet).gql)).summary, /1 with failing findings/);
    assert.deepEqual((await verify(fixture([markdown, AREAS[1]], restricted).gql, { area: SYS })).areas[0].findings.at(-1).problems, [{ target: null, reason: 'not-wikilink' }]);
    areas[1] = { ...markdown, parent: { path: parent.path } };
    assert.equal((await childOf(restricted)).summary, null);
  }
  // Nor does it list a wikilink with code in its alias, which is still checked.
  const coded = { ...outside[0], content: outside[0].content.replace('([[a-1]])', '([[assertions/a-1|`cap`]])'), linked: [] };
  assert.deepEqual((await verify(fixture([coded, AREAS[1]], restricted).gql, { area: SYS })).areas[0].findings.at(-1).problems, [{ target: 'assertions/a-1.md', path: 'assertions/a-1.md', reason: 'restricted' }]);
  areas[1] = { ...coded, parent: { path: parent.path } };
  assert.deepEqual([(await childOf(CLAIMS)).summary === null, (await childOf(restricted)).summary], [false, null]);
  assert.equal((await packets(fixture(outside, restricted, quiet).gql, { area: SYS })).packets[0].text.summary, null);
  assert.match((await check(fixture(outside, restricted, quiet).gql)).summary, /1 with failing findings/);
  assert.deepEqual((await verify(fixture(outside, restricted).gql, { area: SYS })).areas[0].findings.at(-1).problems, [{ target: 'assertions/a-1.md', path: 'assertions/a-1.md', reason: 'restricted' }]);
});

test('a restricted link in a section a person wrote is reported, not refreshed every week', async () => {
  const restricted = { ...CLAIMS, 'assertions/a-1.md': { ...CLAIMS['assertions/a-1.md'], sensitivity: 'leadership' } };
  const quiet = { ...COUNTS, pairs: counts([ga(SYS, 50, SYS)]), since0: counts([]) };
  // Neither the index, which reads past an underlined heading, nor a longer file name, makes it ours.
  for (const heading of ['## Maintainer notes', 'Maintainer notes\n----------------']) {
    const areas = [{ ...AREAS[0], content: `${SYSTEM_BODY.replace('email ([[a-1]])', 'email, as a-10 says ([[a-3]])')}\n${heading}\n\nAsk about [[a-1]].\n`, findingsSection: { citedAssertions: [{ path: 'assertions/a-1.md' }, { path: 'assertions/a-3.md' }] }, linked: [{ path: 'assertions/a-1.md' }, { path: 'assertions/a-3.md' }] }];
    const claims = { ...restricted, 'assertions/a-3.md': { ...CLAIMS['assertions/a-3.md'], memberConcepts: [{ path: 'concepts/intake.md' }], createdAt: '2026-11-01T00:00:00Z' } };
    const r = await check(fixture(areas, claims, quiet).gql);
    assert.equal(r.needed, false, `${heading}: ${r.context}`);
    assert.match(r.context, /links to a restricted claim outside its summary and findings; ask a person/);
    assert.match((await verify(fixture(areas, claims).gql)).areas[0].findings[0].text, /only a person can fix it/);
  }
});

test('apply keeps a section a person underlined', async () => {
  const root = mkdtempSync(join(tmpdir(), 'kb-areas-setext-'));
  try {
    mkdirSync(join(root, 'areas'));
    writeFileSync(join(root, SYS), `${SYSTEM_BODY}\nEscalation contacts\n---\n\nCall Jim first.\n`);
    assert.equal((await apply(root, fixture().gql, { area: SYS, summary: 'New.', findings: ['Orders arrive by email ([[a-1]]).'] })).ok, true);
    assert.match(readFileSync(join(root, SYS), 'utf8'), /\(\[\[a-1\]\]\)\.\n\nEscalation contacts\n---\n\nCall Jim first\.\n$/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('apply refuses client text that links to a restricted claim, or to a note other than by wikilink', async () => {
  const root = mkdtempSync(join(tmpdir(), 'kb-areas-summary-'));
  try {
    mkdirSync(join(root, 'areas'));
    writeFileSync(join(root, SYS), SYSTEM_BODY);
    const finding = 'Orders arrive by email ([[a-1]]).';
    const refused = async (summary, findings, reason) => {
      const before = readFileSync(join(root, SYS), 'utf8');
      const r = await apply(root, fixture().gql, { area: SYS, summary, findings });
      assert.equal(r.ok, false, summary + findings);
      assert.deepEqual([...new Set(r.findings.flatMap((f) => f.problems.map((p) => p.reason)))], [reason], summary + findings);
      assert.equal(readFileSync(join(root, SYS), 'utf8'), before);
    };
    for (const link of ['a-2', '../assertions/a-2', '../../assertions/a-2', 'assertions/a-2.md|money']) await refused(`Money is short ([[${link}]]).`, [finding], 'restricted');
    const other = ['[budget](../assertions/a-2.md)', '[budget](<../assertions/a-2.md> "Why")', '[budget]( ../assertions/a-2.md)', '[budget][b]\n\n[b]: ../assertions/a-2.md', '<a href="../assertions/a-2.md">budget</a>', '<obsidian://open?file=a-2>'];
    for (const link of other) {
      await refused(`Money is short: ${link}`, [finding], 'not-wikilink');
      await refused('New.', [`${finding} ${link}`], 'not-wikilink');
    }
    for (const link of ['[[1]](../assertions/a-2.md)', '| [[assertions/a-2\\|Plan]] |']) await refused(`Money is short: ${link}`, [finding], 'not-wikilink');
    // A definition a person keeps elsewhere in the note turns plain brackets into a link.
    writeFileSync(join(root, SYS), `${SYSTEM_BODY}\n## References\n\n[cost]: ../assertions/a-2.md\n[1]: <../assertions/a-2.md>\n\n> [cost\n> review]: ../assertions/a-2.md\n\n[STRASSE]: ../assertions/a-2.md\n`);
    for (const link of ['[budget][cost]', '[Cost][]', '[ cost ]', '[[1]]', '[[1]][cost]', '[cost review]', '[Straße]', '[[Straße]]']) await refused(`Money is short: ${link}`, [finding], 'not-wikilink');
    assert.equal((await apply(root, fixture().gql, { area: SYS, summary: 'About [[concepts/intake|intake]] and [a page](https://example.com/a-2).', findings: ['Orders arrive by email [[a-1]][[assertions/a-1]].'] })).ok, true, 'a concept link is fine');
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('a claim whose status alone says superseded, in any case, is neither counted nor packeted', async () => {
  const claims = Object.fromEntries(['superseded', 'Withdrawn', 'open'].map((status) => [`assertions/${status}.md`, { ...CLAIMS['assertions/a-1.md'], path: `assertions/${status}.md`, kbId: status, status }]));
  const { gql, calls } = fixture(AREAS, claims);
  assert.deepEqual((await packets(gql, { area: SYS })).packets[0].claims.map((c) => c.id), ['open']);
  const query = calls.find((q) => q.includes('live: groupCounts'));
  for (const status of ['superseded', 'Superseded', 'withdrawn', 'Withdrawn', 'RETRACTED']) assert.ok(query.includes(`"${status}"`), status);
});

test('a domain tagged with and without # is one unplaced topic', async () => {
  const topics = { tags: [['domain/people', 2], ['#domain/people', 1, 1]] };
  const quiet = { ...COUNTS, pairs: counts([ga(SYS, 50, SYS)]), since0: counts([]) };
  const r = await structure(fixture([AREAS[0]], CLAIMS, quiet, topics).gql);
  assert.deepEqual(r.unplaced, [{ domain: 'domain/people', title: 'people', products: [], claims: 3, restricted: 1 }]);
  assert.match((await check(fixture([AREAS[0]], CLAIMS, quiet, topics).gql)).summary, /^1 topic in no area$/);
});

// ---------------------------------------------------------------- evolve

const TEXT = '## Summary\n\nWhat it says.\n\n## Findings\n\n- A finding ([[a-1]]).\n';
const note = (id, fields = '', body = '## Summary\n\n## Findings\n') => `---\nid: ${id}\ntitle: ${id}\n${fields}---\n${body}`;
/** Top > (Left: c1, c2, domain/x | Right: c3), and Other: c4. Top, Left and Right have text. */
const TREE = {
  'areas/area-top.md': note('area-top', 'patches: 1\n', TEXT),
  'areas/area-left.md': note('area-left', 'parent: "[[area-top]]"\nconcepts: ["[[concepts/c1]]", "[[c2]]"]\ndomains: [domain/x]\npatches: 9\n', TEXT),
  'areas/area-right.md': note('area-right', 'parent: "[[areas/area-top]]"\nconcepts:\n  - "[[concepts/c3]]"\n', TEXT),
  'areas/area-other.md': note('area-other', 'concepts: ["[[concepts/c4]]"]\n'),
  ...Object.fromEntries(['c1', 'c2', 'c3', 'c4', 'c5', 'c6'].map((c) => [`concepts/${c}.md`, `---\nid: ${c}\n---\n`])),
  'concepts/area-taken.md': '---\nid: area-taken\n---\n',
  'concepts/mobile.md': '---\nid: mobile\nproducts: [mobile]\n---\n',
  'assertions/a-1.md': '---\nid: a-1\nconcepts: ["[[concepts/c1]]"]\n---\nText.\n',
};
const LEFT = 'areas/area-left.md';
const RIGHT = 'areas/area-right.md';
const TOP = 'areas/area-top.md';
const OTHER = 'areas/area-other.md';
const NEW = 'areas/area-new.md';

/** Answers evolve's two index reads: `held` is [area path, live claims, restricted claims], and no
 * new file name is taken. */
const heldGql = (...held) => async (q, variables) => {
  if (q.includes('resolve(ref:')) return {};
  assert.match(q, /held: groupCounts/);
  const asked = Object.values(variables)[0].map((c) => c.label);
  return { held: topicCounts(held.filter(([path]) => asked.includes(path))) };
};

async function inVault(files, fn) {
  const root = mkdtempSync(join(tmpdir(), 'kb-evolve-'));
  const put = (path, text) => { mkdirSync(dirname(join(root, path)), { recursive: true }); writeFileSync(join(root, path), text); };
  try {
    for (const [path, text] of Object.entries(files)) put(path, text);
    const read = (path) => readFileSync(join(root, path), 'utf8');
    const snapshot = () => Object.fromEntries(readdirSync(root, { recursive: true, withFileTypes: true }).filter((e) => e.isFile()).map((e) => join(e.parentPath, e.name)).sort().map((f) => [f, readFileSync(f, 'utf8')]));
    return await fn({ root, put, read, snapshot, run: (batch, gql = heldGql()) => evolve(root, gql, batch) });
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
}

test('evolve creates a tree with no areas yet, and the same batch again writes nothing without a reindex', async () => {
  const batch = { areas: [
    { area: 'areas/area-child.md', title: 'Child: "one"', parent: NEW, addConcepts: ['concepts/c1.md', '[[concepts/c2]]'], addDomains: ['#domain/x'], audience: 'team' },
    { area: NEW, title: 'New' },
  ] };
  const files = Object.fromEntries(Object.entries(TREE).filter(([p]) => !p.startsWith('areas/')));
  await inVault(files, async ({ run, read, snapshot }) => {
    const done = await run(batch);
    assert.deepEqual(done, { ok: true, created: ['areas/area-child.md', NEW], updated: [], merged: [], refresh: ['areas/area-child.md', NEW] });
    assert.equal(read('areas/area-child.md'), '---\nid: area-child\ntitle: "Child: \\"one\\""\nparent: "[[areas/area-new]]"\nconcepts:\n  - "[[concepts/c1]]"\n  - "[[concepts/c2]]"\ndomains:\n  - "domain/x"\naudience: team\n---\n## Summary\n\n## Findings\n');
    const before = snapshot();
    const again = await run(batch);
    assert.deepEqual([again.ok, again.created, again.updated, again.merged], [true, [], [], []]);
    assert.deepEqual(snapshot(), before);
    // The next batch builds on files the index has never seen.
    const next = await run({ areas: [{ area: 'areas/area-child.md', removeConcepts: ['concepts/c2.md'] }, { area: NEW, addConcepts: ['concepts/c2.md'] }] });
    assert.deepEqual(next.updated.sort(), ['areas/area-child.md', NEW]);
  });
});

test('evolve creates an area under any include pattern that matches it', async () => {
  for (const [rule, ok] of [['areas/*.md', true], ['areas/area-n*.md', true], ['areas/area-x*.md', false]]) {
    await inVault({ ...TREE, '.rhizome/config.yml': `notes:\n  includes:\n    - "concepts/**"\n    - "${rule}"\n` }, async ({ run }) => {
      assert.equal((await run({ areas: [{ area: NEW, title: 'New', addConcepts: ['concepts/c5.md'] }] })).ok, ok, rule);
    });
  }
});

test('evolve edits only what it names, byte for byte', async () => {
  const authored = '\uFEFF---\r\nid: area-left\r\nowner: "Pat"   # keep\r\ntitle: \'Left\'\r\nconcepts: # why these\r\n  - "[[concepts/c1]]" # first\r\n  - "[[c2|Two]]"\r\npin: {x: 0.2, y: 0.4}\r\n---\r\n## Summary\r\n\r\nOld text.  \r\n\r\n## Mine\r\n\r\nKept.';
  await inVault({ ...TREE, [LEFT]: authored }, async ({ run, read }) => {
    const done = await run({ areas: [{ area: LEFT, removeConcepts: ['concepts/c2.md'], addConcepts: ['concepts/c5.md'], addDomains: ['domain/y'] }, { area: OTHER, addConcepts: ['concepts/c2.md'] }] });
    assert.equal(done.ok, true, JSON.stringify(done));
    assert.equal(read(LEFT), authored
      .replace('  - "[[c2|Two]]"\r\n', '  - "[[concepts/c5]]"\r\n')
      .replace('y: 0.4}\r\n', 'y: 0.4}\r\ndomains:\r\n  - "domain/y"\r\npatches: 4\r\n'));
  });
});

test('evolve marks the text of changed areas and their ancestors due, old and new, never lowering patches', async () => {
  await inVault(TREE, async ({ run, read }) => {
    const done = await run({ areas: [{ area: LEFT, addConcepts: ['concepts/c5.md'] }] });
    assert.deepEqual(done.updated.sort(), [LEFT, TOP]);
    assert.deepEqual(done.refresh, [LEFT, TOP], 'leaves first, ancestors included, siblings left alone');
    assert.match(read(TOP), /patches: 4\n/);
    assert.match(read(LEFT), /patches: 9\n/);
    assert.doesNotMatch(read(RIGHT), /patches/);
  });
  await inVault(TREE, async ({ run, read }) => {
    const done = await run({ areas: [{ area: RIGHT, parent: OTHER }] });
    assert.deepEqual(done.updated.sort(), [RIGHT, TOP], 'area-other has no text to mark');
    assert.deepEqual(done.refresh, [OTHER, TOP], 'the moved area itself still reads right');
    assert.match(read(RIGHT), /parent: "\[\[areas\/area-other\]\]"/);
    assert.doesNotMatch(read(RIGHT), /patches/);
    const up = await run({ areas: [{ area: RIGHT, parent: null, title: 'Right' }] });
    assert.equal(up.ok, true);
    assert.equal(read(RIGHT), TREE[RIGHT].replace('parent: "[[areas/area-top]]"\n', '').replace('title: area-right', 'title: "Right"'));
  });
});

test('evolve merges an area: topics and children move, then the note goes', async () => {
  const child = { 'areas/area-leaf.md': note('area-leaf', 'parent: "[[area-left]]"\nconcepts: ["[[concepts/c6]]"]\n') };
  await inVault({ ...TREE, ...child }, async ({ root, run, read, snapshot }) => {
    const batch = { merge: [{ from: LEFT, into: RIGHT }] };
    const done = await run(batch);
    assert.deepEqual(done.merged, [{ from: LEFT, into: RIGHT }]);
    assert.deepEqual(done.refresh, [RIGHT, TOP], 'the moved child holds what it held');
    assert.equal(existsSync(join(root, LEFT)), false);
    assert.match(read(RIGHT), /concepts:\n  - "\[\[concepts\/c3\]\]"\n  - "\[\[concepts\/c1\]\]"\n  - "\[\[concepts\/c2\]\]"\ndomains:\n  - "domain\/x"\npatches: 4\n/);
    assert.match(read('areas/area-leaf.md'), /parent: "\[\[areas\/area-right\]\]"/);
    const before = snapshot();
    const again = await run(batch);
    assert.deepEqual([again.ok, again.updated, again.merged], [true, [], []]);
    assert.deepEqual(snapshot(), before);
  });
  await inVault(TREE, async ({ run, read }) => {
    assert.equal((await run({ merge: [{ from: TOP, into: LEFT }] })).ok, true, 'a parent merges into its own child');
    assert.doesNotMatch(read(LEFT), /parent:/);
    assert.match(read(RIGHT), /area-left/);
  });
});

test('evolve keeps a topic off the surviving area when the batch removes it there', async () => {
  const batch = { areas: [{ area: RIGHT, removeConcepts: ['concepts/c1.md'], removeDomains: ['domain/x'] }, { area: OTHER, addConcepts: ['concepts/c1.md'], addDomains: ['domain/x'] }], merge: [{ from: LEFT, into: RIGHT }] };
  await inVault(TREE, async ({ run, read, snapshot }) => {
    assert.equal((await run(batch)).ok, true);
    assert.match(read(RIGHT), /c3.*\n.*c2/);
    assert.doesNotMatch(read(RIGHT), /c1|domain\/x/);
    const before = snapshot();
    const again = await run(batch);
    assert.deepEqual([again.ok, again.updated], [true, []]);
    assert.deepEqual(snapshot(), before);
  });
  await inVault(TREE, async ({ run }) => {
    const r = await run({ ...batch, areas: batch.areas.slice(0, 1) });
    assert.deepEqual(r.problems, ['concepts/c1.md: would be left in no area; add it to another area in this batch', 'domain/x: would be left in no area; add it to another area in this batch']);
  });
});

test('evolve refuses a client area left with only restricted claims, counting its child areas', async () => {
  const child = 'areas/area-child.md';
  const under = (audience) => ({ areas: [{ area: NEW, title: 'New', ...(audience ? { audience } : {}) }, { area: child, title: 'Child', parent: NEW, addConcepts: ['concepts/c5.md'], audience: 'team' }] });
  const add = { areas: [{ area: LEFT, addConcepts: ['concepts/c5.md'] }] };
  for (const [batch, held, refused] of [
    [under(), [[NEW, 3, 3], [child, 3, 3]], [NEW]],
    [under(), [[NEW, 4, 3], [child, 4, 3]], []],
    [under('team'), [[NEW, 3, 3], [child, 3, 3]], []],
    [add, [[LEFT, 3, 3], [TOP, 9, 3]], [LEFT]],
    [add, [[LEFT, 3, 3], [TOP, 3, 3]], [LEFT, TOP]],
    [add, [[LEFT, 3, 2], [RIGHT, 2, 2]], []],
    [add, [], []],
    [{ areas: [{ area: LEFT, title: 'Renamed' }] }, [[LEFT, 3, 3]], []],
  ]) {
    await inVault(TREE, async ({ run }) => {
      const r = await run(batch, heldGql(...held));
      assert.deepEqual((r.problems ?? []).map((p) => /^(\S+): every claim it would hold/.exec(p)?.[1]).sort(), refused, JSON.stringify([batch, held, r]));
    });
  }
});

test('evolve stops when a note changes while it writes, and never deletes the edit', async () => {
  await inVault(TREE, async ({ root, put, read, run }) => {
    const batch = { merge: [{ from: LEFT, into: RIGHT }] };
    const edited = `${TREE[LEFT]}\n## Notes\n\nMine.\n`;
    // The edit lands between the target's write and the source's deletion.
    const unwatched = Buffer.prototype.equals;
    let compared = 0;
    Buffer.prototype.equals = function equals(other) { const same = unwatched.call(this, other); if (++compared === 3) put(LEFT, edited); return same; };
    let r;
    try { r = await run(batch); } finally { Buffer.prototype.equals = unwatched; }
    assert.equal(r.ok, false, JSON.stringify(r));
    assert.match(r.refused, /area-left\.md changed while the batch was being written; \d of \d changes were made/);
    assert.equal(read(LEFT), edited);
  });
});

test('a rerun after a merged parent is gone resolves that parent to the area it went into', async () => {
  const child = 'areas/area-child.md';
  const files = { ...TREE, [child]: note('area-child', 'parent: "[[area-left]]"\nconcepts: ["[[concepts/c6]]"]\n') };
  const batch = { areas: [{ area: child, title: 'Child', parent: LEFT }], merge: [{ from: LEFT, into: RIGHT }, { from: OTHER, into: RIGHT }] };
  await inVault(files, async ({ root, put, run, read }) => {
    const plan = await planEvolve(root, heldGql(), batch);
    for (const s of plan.steps.slice(0, -1)) if (s.text === null) unlinkSync(join(root, s.path)); else put(s.path, s.text);
    assert.deepEqual([existsSync(join(root, LEFT)), existsSync(join(root, OTHER))].sort(), [false, true]);
    const done = await run(batch);
    assert.equal(done.ok, true, JSON.stringify(done));
    assert.ok(!existsSync(join(root, LEFT)) && !existsSync(join(root, OTHER)));
    assert.match(read(child), /parent: "\[\[areas\/area-right\]\]"/);
  });
});

test('a note under areas/ with no frontmatter does not stop a batch that never names it', async () => {
  await inVault({ ...TREE, 'areas/README.md': 'How we use areas.\n' }, async ({ run }) => {
    assert.equal((await run({ areas: [{ area: OTHER, title: 'Other' }] })).ok, true);
  });
});

test('evolve refuses to leave an area empty, and says to merge it', async () => {
  const empties = /areas\/area-other\.md: would be left with no concept, domain or child area; merge it/;
  await inVault(TREE, async ({ run }) => {
    const r = await run({ areas: [{ area: OTHER, removeConcepts: ['concepts/c4.md'] }, { area: LEFT, addConcepts: ['concepts/c4.md'] }] });
    assert.match(r.problems.join('\n'), empties);
    assert.equal((await run({ merge: [{ from: OTHER, into: LEFT }] })).ok, true, 'the merge it asks for works');
  });
  // Losing its only child empties an area the batch never names.
  await inVault({ ...TREE, [OTHER]: note('area-other'), [RIGHT]: TREE[RIGHT].replace('areas/area-top', 'areas/area-other') }, async ({ run }) => {
    assert.match((await run({ areas: [{ area: RIGHT, parent: TOP }] })).problems.join('\n'), empties);
  });
  // An area that was already empty can still be edited, and a dead link dropped, so neither is stuck.
  await inVault({ ...TREE, [OTHER]: note('area-other', 'concepts: ["[[concepts/gone]]"]\n') }, async ({ run }) => {
    assert.equal((await run({ areas: [{ area: OTHER, title: 'Other', removeConcepts: ['concepts/gone.md'] }] })).ok, true);
  });
});

test('evolve stopped after any write has lost no placement, and running it again finishes', async () => {
  const batch = { areas: [
    { area: NEW, title: 'New', parent: TOP, addConcepts: ['concepts/c5.md'] },
    { area: LEFT, removeConcepts: ['concepts/c1.md'], addConcepts: ['concepts/c3.md'] },
    { area: RIGHT, removeConcepts: ['concepts/c3.md'], addConcepts: ['concepts/c1.md'], parent: NEW },
  ], merge: [{ from: OTHER, into: LEFT }] };
  const placed = (texts) => new Set(texts.flatMap((t) => [...t.matchAll(/concepts\/c\d|\[\[c\d|domain\/x/g)].map((m) => m[0].replace(/^\[\[/, 'concepts/'))));
  const areaTexts = (snapshot) => Object.entries(snapshot).filter(([f]) => /area-/.test(f) && !f.includes('taken')).map(([, t]) => t);
  const whole = await inVault(TREE, async ({ run, root, snapshot }) => { assert.equal((await run(batch)).ok, true); return Object.fromEntries(Object.entries(snapshot()).map(([f, t]) => [f.slice(root.length), t])); });
  let stop = 0;
  for (let total = 1; stop <= total; stop++) {
    await inVault(TREE, async ({ root, run, put, snapshot }) => {
      const plan = await planEvolve(root, heldGql(), batch);
      total = plan.steps.length;
      for (const s of plan.steps.slice(0, stop)) if (s.text === null) unlinkSync(join(root, s.path)); else put(s.path, s.text);
      const now = placed(areaTexts(snapshot()));
      for (const v of placed(areaTexts(TREE))) assert.ok(now.has(v), `${v} lost after ${stop} of ${total}`);
      assert.equal((await run(batch)).ok, true);
      const end = Object.fromEntries(Object.entries(snapshot()).map(([f, t]) => [f.slice(root.length), t]));
      assert.deepEqual(Object.keys(end), Object.keys(whole));
      assert.deepEqual(placed(areaTexts(end)), placed(areaTexts(whole)));
      assert.match(end[`/${TOP}`], /patches: 4/, `the parent is due after stopping at ${stop}`);
    });
  }
  assert.ok(stop > 6);
});

test('evolve refuses a batch whole, naming every problem, and writes nothing', async () => {
  const create = (fields) => ({ areas: [{ area: NEW, title: 'New', addConcepts: ['concepts/c5.md'], ...fields }] });
  const edit = (area, fields) => ({ areas: [{ area, ...fields }] });
  const merge = (from, into) => ({ merge: [{ from, into }] });
  const cases = [
    ['no batch', [], /must be a JSON object/],
    ['empty batch', {}, /no "areas" and no "merge"/],
    ['unknown batch field', { area: [] }, /unknown batch field "area"/],
    ['unknown field', create({ concepts: [] }), /unknown field "concepts"/],
    ['pin', edit(LEFT, { pin: { x: 0, y: 0 } }), /pin belongs to a person/],
    ['products', create({ products: ['web'] }), /products belongs to a person/],
    ['audience change', edit(LEFT, { audience: 'team' }), /only a person changes an existing area's audience/],
    ['bad audience', create({ audience: 'public' }), /audience must be client or team/],
    ['outside areas/', create({ area: 'concepts/area-new.md' }), /not an area path under areas\//],
    ['escape', create({ area: 'areas/../../area-new.md' }), /not an area path under areas\//],
    ['bad name', create({ area: 'areas/new.md' }), /must be area-<slug>\.md/],
    ['no title', create({ title: undefined }), /a new area needs a title/],
    ['nothing in it', create({ addConcepts: [] }), /needs at least one concept, domain or child area/],
    ['a concept has the name', create({ area: 'areas/area-taken.md' }), /shares its file name with concepts\/area-taken\.md/],
    ['an alias has the name', create(), /areas\/area-new\.md: its file name is an alias of docs\/plan\.md/, { files: { 'docs/plan.md': '---\naliases: [Area-New]\n---\n' } }],
    ['a new area in a folder', create({ area: 'areas/vendor/area-new.md' }), /a new area goes directly under areas\//],
    ['another area has the name', create(), /shares its file name with areas\/x\/area-new\.md/, { files: { 'areas/x/area-new.md': note('area-new') } }],
    ['any other note has the name', create(), /shares its file name with docs\/Area-New\.md/, { files: { 'docs/Area-New.md': '# New\n' } }],
    ['missing concept', create({ addConcepts: ['concepts/nope.md'] }), /no Concept note at concepts\/nope\.md/],
    ['not a concept', create({ addConcepts: ['assertions/a-1.md'] }), /is not a concept path/],
    ['bad tag', create({ addDomains: ['two words'] }), /"two words" is not a tag/],
    ['missing parent', create({ parent: 'areas/area-gone.md' }), /parent areas\/area-gone\.md is not an area/],
    ['cycle', edit(TOP, { parent: LEFT }), /parent cycle: areas\/area-left\.md -> areas\/area-top\.md -> areas\/area-left\.md/],
    ['self parent', edit(TOP, { parent: TOP }), /parent cycle/],
    ['product scope', edit(OTHER, { addConcepts: ['concepts/mobile.md'] }), /concepts\/mobile\.md belongs to mobile, outside this area's products \(web\)/, { files: { [OTHER]: note('area-other', 'products: [web]\n') } }],
    ['child outside its parent', edit(RIGHT, { parent: OTHER }), /areas\/area-right\.md: belongs to web, outside its parent areas\/area-other\.md's products \(mobile\)/, { files: { [OTHER]: note('area-other', 'products: [mobile]\n'), [RIGHT]: note('area-right', 'products: [web]\n') } }],
    ['unplaced concept', edit(LEFT, { removeConcepts: ['concepts/c1.md'] }), /concepts\/c1\.md: would be left in no area/],
    ['unplaced domain', edit(LEFT, { removeDomains: ['domain/x'] }), /domain\/x: would be left in no area/],
    ['add and remove', edit(LEFT, { addConcepts: ['concepts/c5.md'], removeConcepts: ['concepts/c5.md'] }), /both added and removed/],
    ['listed twice', { areas: [{ area: LEFT }, { area: LEFT }] }, /listed twice/],
    ['only restricted claims', create(), /areas\/area-new\.md: every claim it would hold, child areas included, is restricted/, { gql: heldGql([NEW, 3, 3]) }],
    ['a name only the index knows', create(), /areas\/area-new\.md: links to its file name already open docs\/area-new\.html; pick/, { gql: async (q, v) => (q.includes('n0: resolve(ref: "area-new")') ? { n0: { path: 'docs/area-new.html', candidates: [] } } : heldGql()(q, v)) }],
    ['areas Rhizome does not index', create(), /leaves out areas\/.*rzm config add-note-includes "areas\/\*\*\/\*\.md"/, { files: { '.rhizome/config.yml': 'notes:\n  includes: ["assertions/**", "concepts/**"]\n' } }],
    ['merge into itself', merge(LEFT, LEFT), /into itself/],
    ['merge into nothing', merge(LEFT, NEW), /merge target does not exist/],
    ['merge chain', { merge: [{ from: LEFT, into: RIGHT }, { from: RIGHT, into: TOP }] }, /both merged away and merged into/],
    ['edit and merge', { ...edit(LEFT, { title: 'x' }), ...merge(LEFT, RIGHT) }, /both edited and merged away/],
    ['merge audiences', merge(LEFT, RIGHT), /cannot merge a client area into areas\/area-right\.md, a team area/, { files: { [RIGHT]: note('area-right', 'audience: team\n') } }],
    ['merge product labels in a product folder', merge('areas/web/area-a.md', 'areas/web/area-b.md'), /which has different products/, { files: { '.kb/config/vault.md': '---\nproducts: [web]\n---\n', 'areas/web/area-a.md': note('area-a', 'products: [web]\n'), 'areas/web/area-b.md': note('area-b') } }],
    ['merge products', merge(LEFT, RIGHT), /which has different products/, { files: { [RIGHT]: note('area-right', 'products: [web]\n') } }],
    ...[
      ['a section', '\n## Notes\n\nMine.\n'], ['an underlined section', '\nEscalation contacts\n-------------------\n\nCall Jim first.\n'], ['prose after the findings', '\nCall Jim first.\n'],
      ['a comment', '<!-- keep -->\n'], ['a second summary', '\n## Summary\n\nMine.\n'], ['a subheading', '\n### Mine\n'],
    ].map(([what, extra]) => [`merge ${what}`, merge(LEFT, RIGHT), /area-left\.md: holds more than a plain summary/, { files: { [LEFT]: `${TREE[LEFT]}${extra}` } }]),
    ['merge a list in the summary', merge(LEFT, RIGHT), /holds more than a plain summary/, { files: { [LEFT]: TREE[LEFT].replace('What it says.', 'What it says.\n\n- Mine') } }],
    ['merge a frontmatter comment', merge(LEFT, RIGHT), /holds more than a plain summary/, { files: { [LEFT]: TREE[LEFT].replace('patches: 9', 'patches: 9 # keep apart from area-right') } }],
    ['merge a frontmatter comment after an apostrophe', merge(LEFT, RIGHT), /holds more than a plain summary/, { files: { [LEFT]: TREE[LEFT].replace('title: area-left', "title: Broker's desk # Keep until May") } }],
    ['merge a frontmatter comment line', merge(LEFT, RIGHT), /holds more than a plain summary/, { files: { [LEFT]: TREE[LEFT].replace('patches: 9', '# keep apart\npatches: 9') } }],
    ['merge a pinned area', merge(LEFT, RIGHT), /a person pinned it to the map/, { files: { [LEFT]: note('area-left', 'concepts: ["[[concepts/c1]]"]\npin: {x: 0.2, y: 0.4}\n') } }],
    ['merge a linked area, however the link is written', merge(LEFT, RIGHT), /areas\/area-left\.md: named in docs\/a\.md, docs\/b\.md, docs\/c\.md, docs\/d\.md, docs\/e\.md, docs\/f\.html, docs\/g\.md, model\/h\.yaml, sources\/_raw\/i\.md; a merge would break/, { files: { 'docs/a.md': '[[area-left|it]]', 'docs/b.md': '[x](../areas/area-left.md "Title")', 'docs/c.md': '[x](<../areas/area-left.md>)', 'docs/d.md': '[See [it]](../areas/area%2Dleft.md)', 'docs/e.md': '[[old/Area-Left#Summary]]', 'docs/f.html': '<a href=../areas/area-left.md>x</a>', 'docs/g.md': '[x][l]\n\n[l]: ../areas/area\\-left.md', 'model/h.yaml': 'area: area-left', 'sources/_raw/i.md': '![[./area-left]]', 'docs/no.md': 'area-left-over, my-area-left', '.agents/x.md': '[[area-left]]' } }],
    ['merge authored frontmatter', merge(LEFT, RIGHT), /areas\/area-left\.md: has frontmatter an Area does not define \(owner, review-notes\)/, { files: { [LEFT]: note('area-left', 'type: Area\nowner: Pat\nconcepts: ["[[concepts/c1]]"]\nreview-notes: Ask Sam.\nsummarizedAt: "2026-11-15T00:00:00Z"\n') } }],
    ['merge an area other areas link to', merge(LEFT, RIGHT), /named in areas\/area-right\.md, areas\/area-top\.md; a merge/, { files: { [RIGHT]: note('area-right', 'parent: "[[area-left]]"\n', '## Summary\n\nSee [[area-left]].\n'), [TOP]: note('area-top', 'related: "[[areas/area-left]]"\n') } }],
    ['merge two linked areas', { merge: [{ from: LEFT, into: TOP }, { from: OTHER, into: TOP }] }, /areas\/area-other\.md: named in docs\/other\.md; a merge/, { files: { 'docs/left.md': '[[area-left]]\n', 'docs/other.md': '[[area-other]]\n' } }],
    ['merge a dangling concept', merge(LEFT, RIGHT), /concept link \[\[concepts\/gone\]\] does not resolve/, { files: { [LEFT]: note('area-left', 'concepts: ["[[concepts/gone]]"]\n') } }],
    ['source-owned note', edit(LEFT, { title: 'x' }), /kb_source_owned: areas\/area-left\.md/, { files: { '.rhizome/source-ownership.yml': 'sources:\n  - owner: sync\n    reason: generated\n    paths:\n      - areas/area-left.md\n' } }],
    ['source-owned deletion', merge(LEFT, RIGHT), /kb_source_owned: areas\/area-left\.md/, { files: { '.rhizome/source-ownership.yml': 'sources:\n  - owner: sync\n    reason: generated\n    paths:\n      - areas/area-left.md\n' } }],
    ['unreadable area', create(), /areas\/area-bad\.md: invalid YAML/, { files: { 'areas/area-bad.md': '---\nconcepts: [\n---\n' } }],
  ];
  for (const [name, batch, message, { files = {}, gql } = {}] of cases) {
    await inVault({ ...TREE, ...files }, async ({ run, snapshot }) => {
      const before = snapshot();
      const r = await run(batch, gql);
      assert.equal(r.ok, false, name);
      assert.equal(typeof r.refused, 'string', name);
      assert.ok(r.problems.some((p) => message.test(p)), `${name}: ${JSON.stringify(r.problems)}`);
      assert.deepEqual(snapshot(), before, name);
    });
  }
  await inVault(TREE, async ({ run }) => {
    const r = await run({ areas: [{ area: NEW }, { area: LEFT, pin: 1, removeConcepts: ['concepts/c1.md'] }] });
    assert.equal(r.problems.length, 4, r.problems.join('\n'));
  });
});

test('a child area linked only by its parent does not block a merge, however the parent is written', async () => {
  const child = 'areas/area-child.md';
  await inVault({ ...TREE, [child]: note('area-child', 'parent: "[[old/area-left]]"\nconcepts: ["[[concepts/c6]]"]\n') }, async ({ run, read }) => {
    const r = await run({ merge: [{ from: LEFT, into: RIGHT }] });
    assert.equal(r.ok, true, JSON.stringify(r));
    assert.match(read(child), /parent: "\[\[areas\/area-right\]\]"/);
  });
});

test('evolve keeps every frontmatter comment on a note it edits, and none it invents', async () => {
  const left = note('area-left', 'parent: "[[area-top]]" # Ask "Pat" before changing this\nconcepts: ["[[concepts/c1]]", "[[c2]]"]\ndomains:\n  # Legal owns this\n  - domain/x # "Do not publish"\n', TEXT).replace('title: area-left', 'title: "Team # 1"');
  await inVault({ ...TREE, [LEFT]: left }, async ({ run, read, snapshot }) => {
    const batch = { areas: [{ area: NEW, title: 'New', parent: LEFT, addDomains: ['domain/x'] }, { area: LEFT, title: 'Left', parent: null, removeDomains: ['domain/x'] }] };
    const r = await run(batch);
    assert.equal(r.ok, true, JSON.stringify(r));
    const text = read(LEFT);
    for (const comment of ['# Ask "Pat" before changing this', '# Legal owns this', '# "Do not publish"']) assert.equal(text.split(comment).length, 2, `${comment}\n${text}`);
    assert.doesNotMatch(text, /# 1/);
    const before = snapshot();
    assert.equal((await run(batch)).ok, true);
    assert.deepEqual(snapshot(), before);
  });
});

test('evolve can drop a link to a deleted concept', async () => {
  await inVault({ ...TREE, [LEFT]: TREE[LEFT].replace('"[[concepts/c1]]"', '"[[concepts/c1]]", "[[concepts/gone]]", "[[lost]]"') }, async ({ run, read }) => {
    assert.equal((await run({ areas: [{ area: LEFT, removeConcepts: ['concepts/gone.md', 'concepts/lost.md'] }] })).ok, true);
    assert.match(read(LEFT), /concepts: \["\[\[concepts\/c1\]\]", "\[\[c2\]\]"\]/);
  });
});

test('evolve follows no symlink out of the vault, and stops when a file changes under it', { skip: process.platform === 'win32' && 'needs symlinks' }, async () => {
  await inVault(TREE, async ({ root, put, run, read }) => {
    const outside = mkdtempSync(join(tmpdir(), 'kb-evolve-out-'));
    try {
      symlinkSync(outside, join(root, 'areas/out'));
      const r = await run({ areas: [{ area: 'areas/out/area-new.md', title: 'New', addConcepts: ['concepts/c5.md'] }] });
      assert.match(r.problems.join(), /symlinks are not allowed/);
      assert.deepEqual(readdirSync(outside), []);
    } finally {
      rmSync(outside, { recursive: true, force: true });
    }
    const late = await run({ areas: [{ area: NEW, title: 'New', addConcepts: ['concepts/c5.md'] }, { area: LEFT, title: 'Mine' }] }, async (...args) => { put(LEFT, 'edited meanwhile'); return heldGql()(...args); });
    assert.match(late.problems.join(), /areas\/area-left\.md: changed on disk; run evolve again/);
    assert.equal(read(LEFT), 'edited meanwhile');
    assert.equal(existsSync(join(root, NEW)), false);
  });
});

test('the evolve CLI prints a refusal and exits 1', async () => {
  await inVault(TREE, async ({ root }) => {
    const run = (batch) => spawnSync(process.execPath, [SCRIPT, 'evolve', '--input', JSON.stringify(batch)], { cwd: root, encoding: 'utf8' });
    const refused = run({ areas: [{ area: LEFT, pin: {} }] });
    assert.equal(refused.status, 1);
    assert.match(JSON.parse(refused.stdout).problems[0], /pin belongs to a person/);
    const done = run({ areas: [{ area: LEFT, title: 'Left' }] });
    assert.equal(done.status, 0, done.stderr);
    assert.deepEqual(JSON.parse(done.stdout).updated, [LEFT]);
  });
});
