import { test } from 'node:test';
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { apply, check, packets, verify } from '../../templates/starters/kb/module/scripts/areas.mjs';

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
  'assertions/a-3.md': { path: 'assertions/a-3.md', kbId: 'a-3', headline: 'Billing runs monthly', kind: 'decision', createdAt: '2026-12-02T00:00:00Z', tags: [], memberConcepts: [{ path: 'concepts/billing.md' }], supersededBy: [] },
  'assertions/a-4.md': { path: 'assertions/a-4.md', kbId: 'a-4', headline: 'Old claim', kind: 'fact', createdAt: '2026-10-01T00:00:00Z', tags: [], memberConcepts: [{ path: 'concepts/intake.md' }], supersededBy: [{ notePath: 'assertions/a-1.md' }] },
};
const g = (concepts, tags, count, ...extra) => ({ values: [concepts, tags, ...extra.map((v) => (v === null ? [] : [v]))], count });
const counts = (groups) => ({ total: groups.reduce((n, x) => n + x.count, 0), truncated: false, groups });
const COUNTS = {
  members: counts([g(['concepts/intake.md'], [], 3), g(['concepts/billing.md'], [], 1), g([], ['domain/system'], 1), g([], [], 2)]),
  byKind: counts([g(['concepts/intake.md'], [], 3, 'fact'), g(['concepts/billing.md'], [], 1, 'decision'), g([], ['domain/system'], 1, 'risk')]),
  byConfidence: counts([]),
  bySensitivity: counts([g([], ['domain/system'], 1, 'leadership')]),
  byPeriod: counts([]),
  since: counts([g(['concepts/billing.md'], [], 1, '2026-12-02', 's-1'), g([], ['domain/system'], 1, '2026-12-01', 's-2')]),
};

/** A GraphQL client answering the queries areas.mjs makes, from the fixtures above. */
function fixture(areas = AREAS) {
  const calls = [];
  const gql = async (q) => {
    calls.push(q);
    if (q.includes('groupCounts')) return Object.fromEntries(Object.entries(COUNTS).filter(([k]) => q.includes(`${k}: groupCounts`)));
    if (q.startsWith('{ area(')) return { area: areas };
    if (q.includes('resolve(ref:')) {
      const out = {};
      for (const [, alias, ref] of q.matchAll(/(r\d+): resolve\(ref: "([^"]+)"\)/g)) {
        const path = Object.keys(CLAIMS).find((p) => p === ref || p.endsWith(`/${ref}.md`));
        out[alias] = path ? { found: true, path, resolvedType: 'Assertion' } : { found: false, path: '', resolvedType: '' };
      }
      return out;
    }
    if (q.includes('semantic:')) throw new Error('semantic search is not configured');
    if (q.includes('c: concept(')) {
      const paths = JSON.parse(/values: (\[[^\]]*\])/.exec(q)[1]);
      return { c: paths.map((p) => ({ linkedAssertions: [], linkingAssertions: Object.values(CLAIMS).filter((a) => a.memberConcepts.some((c) => c.path === p)) })) };
    }
    if (q.includes('t: assertion(property:')) {
      const tag = /value: "([^"]+)"/.exec(q)[1];
      return { t: Object.values(CLAIMS).filter((a) => a.tags.includes(tag)) };
    }
    if (q.includes('r: assertion(filters:')) {
      const paths = JSON.parse(/values: (\[[^\]]*\])/.exec(q)[1]);
      return { r: paths.filter((p) => CLAIMS[p]).map((p) => CLAIMS[p]) };
    }
    throw new Error(`unexpected query: ${q.slice(0, 80)}`);
  };
  return { gql, calls };
}

test('verify passes supported findings and fails edited or superseded citations', async () => {
  const ok = await verify(fixture().gql);
  assert.equal(ok.ok, true);
  const stale = AREAS.map((a) => (a.path === 'areas/area-system.md' ? { ...a, content: SYSTEM_BODY.replace('([[a-1]])', '([[a-1]], [[a-4]], [[gone]])'), findingsSection: { citedAssertions: [{ path: 'assertions/a-1.md' }, { path: 'assertions/a-4.md' }] } } : a));
  const bad = await verify(fixture(stale).gql, { area: 'areas/area-system.md' });
  assert.equal(bad.ok, false);
  assert.equal(bad.failing, 1);
  assert.deepEqual(bad.areas[0].findings[0].problems.map((p) => p.reason), ['superseded', 'unresolved']);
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
  const [billing, system] = r.packets;
  assert.equal(billing.mode, 'rewrite');
  assert.deepEqual(billing.claims.map((c) => c.id), ['a-3']);
  assert.equal(system.mode, 'patch');
  assert.deepEqual(system.claims.map((c) => c.id), ['a-3'], 'only new or changed members; a-2 is leadership-only');
  assert.deepEqual(system.children.map((c) => c.title), ['Billing']);
  assert.equal(system.semanticMisfit, null, 'skipped without semantic search');
  for (const p of r.packets) assert.ok(JSON.stringify(p).length <= 16000);
  assert.ok(!calls.some((q) => /assertion\(first:/.test(q)), 'never pages the whole assertion root');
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
