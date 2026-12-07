import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { cpSync, mkdtempSync, readFileSync, realpathSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import * as core from '../../templates/starters/kb/module/scripts/lib/neighborhoods-core.mjs';

const CLM = 'concepts/clm.md';
const OTHER = 'concepts/other.md';
const T0 = '2026-11-15T00:00:00Z';
const BEFORE = '2026-11-01T00:00:00Z';
const LATER = '2026-12-01T00:00:00Z';

const claim = (id, fields = {}) => ({ path: `assertions/${id}.md`, kbId: id, headline: `Claim ${id}`, kind: 'fact', confidence: 'validated', createdAt: BEFORE, updatedAt: BEFORE, memberConcepts: [{ path: CLM }], supersededBy: [], tags: [], ...fields });
const note = (path, fields = {}, body = '') => core.neighborhoodFromRow({ path, kbId: fields.kbId ?? path.split('/').pop().replace('.md', ''), title: path, concept: { path: CLM }, members: [], content: body, ...fields });
const cite = (...ids) => ids.map((id) => `[[assertions/${id}]]`).join(', ');
const body = (summary, findings) => `---\nid: x\n---\n## Summary\n\n${summary}\n\n## Findings\n\n${findings.map((f) => `- ${f}`).join('\n')}\n`;
const resolved = (ids) => Object.fromEntries(ids.map((id) => [`assertions/${id}`, `assertions/${id}.md`]));

// Intake (client): a-1, a-2 cited; a-3 uncited; a-8 withdrawn and a-gone deleted (stale).
// Pricing (client): a-4, a-5, and a-7, which is also a member of concepts/other.md.
// a-6 and a-9 are eligible and unassigned; a-10 is superseded (never eligible).
function fixture(overrides = {}) {
  const rows = [
    claim('a-1'), claim('a-2'), claim('a-3'), claim('a-4'), claim('a-5'),
    claim('a-6', { createdAt: '2026-11-20T00:00:00Z' }),
    claim('a-7', { memberConcepts: [{ path: CLM }, { path: OTHER }] }),
    claim('a-8', { withdrawnAt: '2026-11-10' }),
    claim('a-9', { sensitivity: 'team-only', headline: 'Secret' }),
    claim('a-10', { supersededBy: [{ notePath: 'assertions/a-1.md' }] }),
  ].map((r) => ({ ...r, ...(overrides[r.kbId] ?? {}) }));
  const neighborhoods = [
    note('neighborhoods/clm/intake.md', { kbId: 'nbhd-intake', members: ['a-1', 'a-2', 'a-3', 'a-8', 'a-gone'], summarizedAt: T0, findingsSection: { citedAssertions: [{ path: 'assertions/a-1.md' }, { path: 'assertions/a-2.md' }] } },
      body('Orders arrive by email.', [`Email intake (${cite('a-1')}).`, `Manual review (${cite('a-2')}).`])),
    note('neighborhoods/clm/pricing.md', { kbId: 'nbhd-pricing', members: ['a-4', 'a-5', 'a-7'], summarizedAt: T0, membershipUpdatedAt: BEFORE, findingsSection: { citedAssertions: [{ path: 'assertions/a-4.md' }] } },
      body('Pricing is flat.', [`Flat pricing (${cite('a-4')}).`])),
  ];
  return { rows, neighborhoods, resolved: resolved(['a-1', 'a-2', 'a-4']) };
}
const city = (f = fixture(), opts = {}) => core.computeCity({ concept: { path: CLM }, neighborhoods: f.neighborhoods, rows: f.rows, resolved: f.resolved, ...opts });
const byPath = (c) => Object.fromEntries(c.neighborhoods.map((n) => [n.path.split('/').pop().replace('.md', ''), n]));

test('neighborhoodFromRow reads frontmatter, summary and findings', () => {
  const [intake] = fixture().neighborhoods;
  assert.equal(intake.id, 'nbhd-intake');
  assert.equal(intake.concept, CLM);
  assert.deepEqual(intake.members, ['a-1', 'a-2', 'a-3', 'a-8', 'a-gone']);
  assert.equal(intake.audience, 'client', 'client is the default audience');
  assert.equal(intake.summary, 'Orders arrive by email.');
  assert.deepEqual(intake.findings.map((f) => f.targets), [['assertions/a-1'], ['assertions/a-2']]);
  assert.deepEqual(core.neighborhoodFromRow({ path: 'neighborhoods/x/y.md', members: ['b', 'a', 'b', null], audience: 'team' }).members, ['a', 'b'], 'sorted and unique');
});

test('eligibility, unassigned, stale members and a fresh neighborhood', () => {
  const c = city();
  const { intake, pricing } = byPath(c);
  assert.equal(c.split, true);
  assert.equal(c.eligibleCount, 8, 'withdrawn a-8 and superseded a-10 are not eligible');
  assert.deepEqual(c.unassigned.map((r) => r.kbId), ['a-9', 'a-6'], 'earliest first; a-9 is restricted but still unassigned');
  assert.equal(c.unassignedCount, 2);
  assert.deepEqual(intake.memberIds, ['a-1', 'a-2', 'a-3']);
  assert.deepEqual(intake.staleMembers, ['a-8', 'a-gone']);
  assert.equal(intake.retiredMembers, 2);
  assert.equal(intake.fresh, false, 'stale members make it not fresh');
  assert.deepEqual(c.warnings, [{ path: 'neighborhoods/clm/intake.md', staleMembers: ['a-8', 'a-gone'] }]);
  assert.equal(pricing.memberCount, 3);
  assert.equal(pricing.fresh, true);
  assert.equal(pricing.failingFindings, 0);
  assert.equal(pricing.tooBig, false);
  assert.deepEqual(pricing.kinds, { fact: 3 });
  assert.deepEqual(c.errors, { duplicates: [], ambiguous: [] });
});

test('a multi-concept claim may sit in one neighborhood per concept', () => {
  const f = fixture();
  const other = core.computeCity({
    concept: { path: OTHER },
    neighborhoods: [core.neighborhoodFromRow({ path: 'neighborhoods/other/x.md', kbId: 'nbhd-x', concept: { path: OTHER }, members: ['a-7'], content: '' })],
    rows: f.rows.filter((r) => r.memberConcepts.some((m) => m.path === OTHER)),
  });
  assert.deepEqual(other.errors.duplicates, []);
  assert.deepEqual(other.neighborhoods[0].memberIds, ['a-7']);
  assert.deepEqual(byPath(city(f)).pricing.memberIds, ['a-4', 'a-5', 'a-7']);
  const both = { ...f, neighborhoods: [...f.neighborhoods, note('neighborhoods/clm/dup.md', { kbId: 'nbhd-dup', members: ['a-7'] })] };
  assert.deepEqual(city(both).errors.duplicates, [{ kbId: 'a-7', neighborhoods: ['neighborhoods/clm/dup.md', 'neighborhoods/clm/pricing.md'] }], 'within one concept a claim is in one neighborhood');
});

test('member-wide freshness: new, edited, membership changes and an edited citation', () => {
  const f = fixture({ 'a-5': { createdAt: '2026-11-20T00:00:00Z' }, 'a-7': { updatedAt: LATER } });
  const { pricing } = byPath(city(f));
  assert.equal(pricing.newSince, 1);
  assert.equal(pricing.editedMembers, 1);
  assert.equal(pricing.fresh, false);
  assert.equal(pricing.failingFindings, 0, 'uncited edits do not fail findings');
  assert.equal(pricing.membershipStale, false);
  const moved = fixture();
  moved.neighborhoods[1].membershipUpdatedAt = LATER;
  assert.equal(byPath(city(moved)).pricing.membershipStale, true);
  assert.equal(byPath(city(moved)).pricing.fresh, false);
  const edited = byPath(city(fixture({ 'a-4': { updatedAt: LATER } }))).pricing;
  assert.equal(edited.failingFindings, 1);
  assert.deepEqual(edited.findings[0].problems.map((p) => p.reason), ['edited']);
  assert.equal(core.badge(edited), 'Summarized Nov 15 · 1 newer/edited');
});

test('a citation outside the neighborhood fails as not-member', () => {
  const f = fixture();
  f.neighborhoods[1] = note('neighborhoods/clm/pricing.md', { kbId: 'nbhd-pricing', members: ['a-4', 'a-5', 'a-7'], summarizedAt: T0, findingsSection: { citedAssertions: [{ path: 'assertions/a-1.md' }] } }, body('Pricing.', [`Wrong home (${cite('a-1')}).`]));
  assert.deepEqual(byPath(city(f)).pricing.findings[0].problems.map((p) => p.reason), ['not-member']);
});

test('client neighborhoods withhold text after a cited member becomes restricted', () => {
  const { intake } = byPath(city(fixture({ 'a-1': { sensitivity: 'team-only', updatedAt: LATER } })));
  assert.equal(intake.newlyRestrictedMembers, 1);
  assert.equal(intake.clientWithheld, true);
  assert.equal(intake.summary, core.WITHHELD);
  assert.equal(intake.findings[0].text, null, 'the finding citing the restricted claim is withheld');
  assert.equal(intake.findings[0].withheld, true);
  assert.equal(intake.findings[0].citations[0].headline, null);
  assert.equal(intake.findings[1].text, `Manual review (${cite('a-2')}).`, 'unaffected findings stay');
  assert.equal(intake.restrictedCount, 1);
  assert.equal(intake.fresh, false);
  assert.equal(core.badge(intake), core.WITHHELD);
});

test('client neighborhoods withhold the summary after an uncited member becomes restricted', () => {
  const c = city(fixture({ 'a-3': { sensitivity: 'leadership', updatedAt: LATER } }));
  const { intake } = byPath(c);
  assert.equal(intake.clientWithheld, true);
  assert.equal(intake.summary, core.WITHHELD);
  assert.ok(intake.findings.every((f) => f.text && !f.withheld), 'findings cite no restricted claim');
  assert.equal(intake.failingFindings, 0);
  const report = core.cityReport(c, { audience: 'client' });
  const r = report.neighborhoods.find((n) => n.path.endsWith('intake.md'));
  assert.equal(r.summary, core.WITHHELD);
  assert.equal(r.clientWithheld, true);
  assert.equal(report.unassigned.find((u) => u.kbId === 'a-9').headline, null, 'restricted unassigned headlines are redacted for a client reader');
});

test('a restricted claim created after the summary is new, not withheld; team neighborhoods keep text', () => {
  const created = byPath(city(fixture({ 'a-3': { sensitivity: 'team-only', createdAt: LATER, updatedAt: LATER } }))).intake;
  assert.equal(created.newlyRestrictedMembers, 0);
  assert.equal(created.clientWithheld, false);
  const f = fixture({ 'a-3': { sensitivity: 'team-only', updatedAt: LATER } });
  f.neighborhoods[0] = { ...f.neighborhoods[0], audience: 'team' };
  const team = byPath(city(f)).intake;
  assert.equal(team.clientWithheld, false);
  assert.equal(team.summary, 'Orders arrive by email.');
  const asClient = byPath(city(f, { audience: 'client' })).intake;
  assert.equal(asClient.clientWithheld, true, 'a client reader never sees a team neighborhood');
  assert.ok(asClient.findings.every((x) => x.text === null));
});

test('product scope narrows counts but never staleness', () => {
  const f = fixture({ 'a-4': { products: ['gold'] }, 'a-5': { products: ['silver'] } });
  const { pricing } = byPath(city(f, { products: ['gold'] }));
  assert.deepEqual(pricing.memberIds, ['a-4', 'a-7']);
  assert.deepEqual(pricing.staleMembers, []);
  f.neighborhoods[1] = { ...f.neighborhoods[1], products: ['silver'] };
  assert.deepEqual(byPath(city(f)).pricing.memberIds, ['a-5', 'a-7'], "a neighborhood's own products narrow it");
});

test('too big above 35 eligible members', () => {
  const rows = Array.from({ length: 36 }, (_, i) => claim(`b-${i}`));
  const c = core.computeCity({ concept: CLM, neighborhoods: [note('neighborhoods/clm/big.md', { members: rows.map((r) => r.kbId) })], rows });
  assert.equal(c.neighborhoods[0].tooBig, true);
  assert.equal(core.computeCity({ concept: CLM, neighborhoods: [note('neighborhoods/clm/big.md', { members: rows.slice(1).map((r) => r.kbId) })], rows }).neighborhoods[0].tooBig, false);
});

test('ambiguous kbIds are errors and never count', () => {
  const rows = [claim('a-1'), { ...claim('a-1'), path: 'assertions/copy.md' }, claim('a-2')];
  const c = core.computeCity({ concept: CLM, neighborhoods: [note('neighborhoods/clm/x.md', { members: ['a-1', 'a-2'] })], rows });
  assert.deepEqual(c.errors.ambiguous, ['a-1']);
  assert.deepEqual(c.neighborhoods[0].memberIds, ['a-2']);
});

test('cityReport carries the agent read fields and a proposal at six unassigned', () => {
  const rows = Array.from({ length: 8 }, (_, i) => claim(`c-${i}`));
  const c = core.computeCity({ concept: CLM, neighborhoods: [note('neighborhoods/clm/x.md', { members: ['c-0', 'c-1'] })], rows });
  const r = core.cityReport(c);
  assert.equal(r.unassignedCount, 6);
  assert.match(r.proposal, /new neighborhood proposal/);
  assert.deepEqual(Object.keys(r.neighborhoods[0]).sort(), ['audience', 'clientWithheld', 'concept', 'editedMembers', 'failingFindings', 'findings', 'fresh', 'kbId', 'memberCount', 'membershipStale', 'membershipUpdatedAt', 'newSince', 'newlyRestrictedMembers', 'path', 'restrictedCount', 'retiredMembers', 'summarizedAt', 'summary', 'title', 'tooBig'].sort());
  const unsplit = core.cityReport(core.computeCity({ concept: CLM, neighborhoods: [], rows }));
  assert.equal(unsplit.split, false);
  assert.equal(unsplit.unassignedCount, 8);
  assert.equal(unsplit.proposal, undefined);
  const many = core.cityReport(core.computeCity({ concept: CLM, neighborhoods: [], rows: Array.from({ length: 31 }, (_, i) => claim(`d-${i}`)) }));
  assert.equal(many.unassigned, undefined, 'headlines only up to 30');
});

test('neighborhood ids hash the concept and the earliest member', async () => {
  const expect = (concept, kbId) => `nbhd-${createHash('sha256').update(`${concept}\0${kbId}`).digest('hex').slice(0, 12)}`;
  const members = [{ kbId: 'a-3', createdAt: '2026-02-01' }, { kbId: 'a-2', createdAt: '2026-01-01' }, { kbId: 'a-1', createdAt: '2026-01-01' }, { kbId: 'a-0' }];
  assert.equal(await core.neighborhoodId('concept-clm', members), expect('concept-clm', 'a-1'), 'earliest createdAt, ties by kbId, missing dates last');
  assert.equal(await core.neighborhoodId('concept-clm', [...members].reverse()), expect('concept-clm', 'a-1'), 'order-independent');
  assert.equal(await core.neighborhoodId('concepts/clm', ['b', 'a']), expect('concepts/clm', 'a'));
  assert.match(await core.neighborhoodId('x', ['a']), /^nbhd-[0-9a-f]{12}$/);
  assert.equal(core.conceptStableId({ path: 'concepts/clm.md' }), 'concepts/clm');
  assert.equal(core.conceptStableId({ path: 'concepts/clm.md', kbId: 'c-clm' }), 'c-clm');
  await assert.rejects(core.neighborhoodId('x', []), /at least one member/);
});

test('sector order is by id hash, so new neighborhoods never reorder old ones', () => {
  const ns = ['nbhd-a', 'nbhd-b', 'nbhd-c', 'nbhd-d'].map((id) => ({ id }));
  const before = core.sectorOrder(ns.slice(0, 3)).map((n) => n.id);
  const after = core.sectorOrder(ns).map((n) => n.id).filter((id) => id !== 'nbhd-d');
  assert.deepEqual(after, before);
});

test('two-band attachment checks the floor first', () => {
  const band = (score, margin) => core.attachBand({ score, margin });
  assert.equal(band(0.71, 0.5), 'below');
  assert.equal(band(0.719, null), 'below');
  assert.equal(band(0.72, 0.5), 'gray');
  assert.equal(band(0.77, null), 'gray');
  assert.equal(band(0.78, null), 'attach', 'one scorable group: no margin');
  assert.equal(band(0.78, 0.02), 'attach');
  assert.equal(band(0.9, 0.01), 'gray', 'tight margin goes to Jev');
});

/** Unit vectors around `k` random centres in `dim` dimensions, deterministic. */
function synthetic(k, per, dim = 16, noise = 0.15) {
  let s = 7;
  const rand = () => ((s = (s * 1103515245 + 12345) % 2147483648) / 2147483648) * 2 - 1;
  const norm = (v) => { const l = Math.hypot(...v); return v.map((x) => x / l); };
  const centres = Array.from({ length: k }, () => norm(Array.from({ length: dim }, rand)));
  const vecs = [];
  const labels = [];
  // Interleave so cluster order differs from input order.
  for (let i = 0; i < per; i++) for (let c = 0; c < k; c++) { vecs.push(norm(centres[c].map((x) => x + noise * rand()))); labels.push(c); }
  const n = vecs.length;
  const cos = new Float64Array(n * n);
  for (let i = 0; i < n; i++) for (let j = 0; j < n; j++) cos[i * n + j] = vecs[i].reduce((a, x, d) => a + x * vecs[j][d], 0);
  return { n, cos, labels, vecs };
}

const partition = (clusters) => clusters.map((c) => [...c].sort((a, b) => a - b).join(',')).sort();

test('Ward clustering recovers balanced synthetic clusters deterministically', () => {
  const { n, cos, labels } = synthetic(4, 15);
  const clusters = core.wardClusters(n, cos);
  assert.equal(clusters.length, 4);
  assert.deepEqual(clusters.map((c) => c.length), [15, 15, 15, 15]);
  for (const c of clusters) assert.equal(new Set(c.map((i) => labels[i])).size, 1, 'each cluster holds one true group');
  assert.deepEqual(partition(core.wardClusters(n, cos)), partition(clusters), 'same input, same clusters');
  const three = core.cutTree(core.wardLinkage(n, cos), n, 3);
  assert.equal(three.length, 3);
  assert.equal(three.reduce((a, c) => a + c.length, 0), n);
  assert.deepEqual(core.wardClusters(1, new Float64Array([1])), [[0]]);
  assert.deepEqual(core.wardClusters(0, new Float64Array(0)), []);
});

test('Ward keeps sizes inside the neighborhood range on an uneven city', () => {
  const { n, cos } = synthetic(6, 20);
  const clusters = core.wardClusters(n, cos);
  assert.ok(clusters.length >= 4 && clusters.length <= 8, `${clusters.length} clusters`);
  assert.ok(clusters.every((c) => c.length >= 8 && c.length <= 30), clusters.map((c) => c.length).join(','));
});

test('pairMatrix needs every embedded pair and leaves unembedded nodes out', () => {
  const ids = ['n1', 'n2', 'n3', 'n4'];
  const matches = [['n1', 'n2', 0.9], ['n1', 'n3', 0.1], ['n2', 'n3', 0.2]].map(([seedNodeId, targetNodeId, score]) => ({ seedNodeId, targetNodeId, score }));
  const { kept, unembedded, cos } = core.pairMatrix(ids, { matches, unembeddedCount: 1, unembeddedNodeIds: ['n4'], truncated: false });
  assert.deepEqual(kept, ['n1', 'n2', 'n3']);
  assert.deepEqual(unembedded, ['n4']);
  assert.equal(cos[0 * 3 + 1], 0.9);
  assert.equal(cos[1 * 3 + 0], 0.9);
  assert.equal(cos[2 * 3 + 2], 1);
  assert.throws(() => core.pairMatrix(ids, { matches: matches.slice(1), unembeddedNodeIds: ['n4'], unembeddedCount: 1 }), /2 of 3 pairs/);
  assert.throws(() => core.pairMatrix(ids, { matches, unembeddedNodeIds: ['n4'], unembeddedCount: 1, truncated: true }), /truncated/);
});

test('pairMatrix merges batched pair results and rejects batch truncation or omitted unembedded ids', () => {
  const ids = ['n1', 'n2', 'n3', 'n4', 'n5'];
  const b1 = {
    matches: [
      { seedNodeId: 'n1', targetNodeId: 'n2', score: 0.9 },
      { seedNodeId: 'n1', targetNodeId: 'n3', score: 0.1 },
      { seedNodeId: 'n1', targetNodeId: 'n4', score: 0.4 },
    ],
    unembeddedCount: 1,
    unembeddedNodeIds: ['n5'],
    truncated: false,
  };
  const b2 = {
    matches: [
      { seedNodeId: 'n2', targetNodeId: 'n1', score: 0.9 },
      { seedNodeId: 'n2', targetNodeId: 'n3', score: 0.2 },
      { seedNodeId: 'n2', targetNodeId: 'n4', score: 0.5 },
      { seedNodeId: 'n3', targetNodeId: 'n4', score: 0.7 },
    ],
    unembeddedCount: 1,
    unembeddedNodeIds: ['n5'],
    truncated: false,
  };
  const { kept, unembedded, cos } = core.pairMatrix(ids, [b1, b2]);
  assert.deepEqual(kept, ['n1', 'n2', 'n3', 'n4']);
  assert.deepEqual(unembedded, ['n5']);
  assert.equal(cos[0 * 4 + 3], 0.4);
  assert.equal(cos[3 * 4 + 0], 0.4);
  assert.equal(cos[2 * 4 + 3], 0.7);
  assert.throws(() => core.pairMatrix(ids, [b1, { ...b2, truncated: true }]), /truncated/);
  assert.throws(() => core.pairMatrix(ids, [{ ...b1, unembeddedCount: 2, unembeddedNodeIds: ['n5'] }, { ...b2, unembeddedCount: 1, unembeddedNodeIds: ['n4'] }]), /reported 2 unembedded nodes but listed 1/);
  assert.throws(() => core.pairMatrix(ids, [b1, { ...b2, matches: b2.matches.slice(0, -1) }]), /5 of 6 pairs/);
});

test('readConceptNeighborhoods makes one city read plus citation reads', async () => {
  const f = fixture();
  const calls = [];
  const gql = async (q) => {
    calls.push(q);
    if (q.includes('n: neighborhood(filters: [{field: "concept", op: eq, value: "concepts/clm.md"}]')) {
      return {
        n: [{ path: 'neighborhoods/clm/pricing.md', kbId: 'nbhd-pricing', title: 'Pricing', concept: { path: CLM }, members: ['a-4'], summarizedAt: T0, content: body('Flat.', [`Flat (${cite('a-4')}).`]), findingsSection: { citedAssertions: [{ path: 'assertions/a-4.md' }] } },
          { path: 'neighborhoods/other/x.md', concept: { path: OTHER }, members: [] }],
        c: [{ path: CLM, kbId: 'c-clm', name: 'CLM', linkedAssertions: f.rows.slice(0, 3), linkingAssertions: f.rows },
        ],
      };
    }
    if (q.includes('resolve(ref:')) return { r0: { found: true, path: 'assertions/a-4.md', resolvedType: 'Assertion' } };
    if (q.includes('r: assertion(filters:')) throw new Error('every cited row is a member; no extra read');
    throw new Error(`unexpected query ${q.slice(0, 60)}`);
  };
  const c = await core.readConceptNeighborhoods(gql, CLM);
  assert.equal(c.neighborhoods.length, 1, 'a neighborhood of another concept is dropped');
  assert.equal(c.neighborhoods[0].fresh, true);
  assert.equal(c.conceptRow.kbId, 'c-clm');
  assert.equal(c.unassignedCount, 7);
  assert.equal(calls.length, 2);
  await assert.rejects(core.readConceptNeighborhoods(async () => ({ n: [], c: [] }), 'concepts/nope.md'), /no Concept note/);
  const none = await core.readConceptNeighborhoods(async () => ({ n: [], c: [{ path: CLM, linkedAssertions: f.rows }] }), CLM);
  assert.equal(none.split, false);
});

test('S1/S7: product-filtered client read still withholds on newly restricted contributor and exposes scoped unassigned', () => {
  const gold = claim('a-gold', { products: ['gold'], createdAt: BEFORE, updatedAt: BEFORE });
  const silverRestricted = claim('a-silver', { products: ['silver'], sensitivity: 'team-only', createdAt: BEFORE, updatedAt: LATER });
  const silverInGold = claim('a-silver-2', { products: ['silver'], createdAt: BEFORE, updatedAt: BEFORE });
  const nAll = note('neighborhoods/clm/all.md', { members: ['a-gold', 'a-silver'], summarizedAt: T0 }, body('All products summary.', [`Gold (${cite('a-gold')}).`]));
  const nGoldOnly = note('neighborhoods/clm/gold.md', { products: ['gold'], members: ['a-silver-2'], summarizedAt: T0 }, body('Gold only.', []));

  // S1: Gold-filtered client read must still withhold nAll because uncited Silver contributor became team-only after summarizedAt.
  const goldView = core.computeCity({ concept: CLM, neighborhoods: [nAll], rows: [gold, silverRestricted], products: ['gold'], audience: 'client', resolved: resolved(['a-gold']) });
  assert.equal(goldView.neighborhoods[0].clientWithheld, true);
  assert.equal(goldView.neighborhoods[0].fresh, false);
  assert.equal(goldView.neighborhoods[0].summary, core.WITHHELD);

  // S1 (R2/R4): Even when an uncited member changes product or is withdrawn AND becomes team-only in one edit, client read still withholds.
  const nGoldEdited = note('neighborhoods/clm/gold-e.md', { products: ['gold'], members: ['a-gold', 'a-silver'], summarizedAt: T0 }, body('Gold summary.', [`Gold (${cite('a-gold')}).`]));
  const editedView = core.computeCity({ concept: CLM, neighborhoods: [nGoldEdited], rows: [gold, silverRestricted], products: ['gold'], audience: 'client', resolved: resolved(['a-gold']) });
  assert.equal(editedView.neighborhoods[0].clientWithheld, true);
  assert.equal(editedView.neighborhoods[0].summary, core.WITHHELD);

  const withdrawnRestricted = claim('a-wd', { withdrawnAt: LATER, sensitivity: 'team-only', createdAt: BEFORE, updatedAt: LATER });
  const nWd = note('neighborhoods/clm/wd.md', { members: ['a-gold', 'a-wd'], summarizedAt: T0 }, body('Withdrawn summary.', [`Gold (${cite('a-gold')}).`]));
  const wdView = core.computeCity({ concept: CLM, neighborhoods: [nWd], rows: [gold, withdrawnRestricted], audience: 'client', resolved: resolved(['a-gold']) });
  assert.equal(wdView.neighborhoods[0].clientWithheld, true);
  assert.equal(wdView.neighborhoods[0].summary, core.WITHHELD);

  // S1 (R5): An uncited member that became restricted AND lost its Concept link is fetched by kbId and still withholds the summary.
  return core.readConceptNeighborhoods(async (q) => {
    if (q.includes('n: neighborhood(')) {
      return {
        n: [{ path: 'neighborhoods/clm/unlinked.md', kbId: 'nbhd-u', title: 'U', concept: { path: CLM }, members: ['a-gold', 'a-unlinked'], summarizedAt: T0, content: body('Unlinked secret.', [`Gold (${cite('a-gold')}).`]), findingsSection: { citedAssertions: [{ path: 'assertions/a-gold.md' }] } }],
        c: [{ path: CLM, kbId: 'c-clm', name: 'CLM', linkedAssertions: [], linkingAssertions: [gold] }],
      };
    }
    if (q.includes('field: "kbId"')) {
      return { r: [claim('a-unlinked', { sensitivity: 'team-only', memberConcepts: [], createdAt: BEFORE, updatedAt: LATER })] };
    }
    if (q.includes('resolve(ref:')) return { r0: { found: true, path: 'assertions/a-gold.md', resolvedType: 'Assertion' } };
    throw new Error(`unexpected ${q.slice(0, 60)}`);
  }, CLM, { audience: 'client' }).then((c) => {
    assert.equal(c.neighborhoods[0].clientWithheld, true);
    assert.equal(c.neighborhoods[0].summary, core.WITHHELD);
  });

  // S7: Silver claim listed in a Gold-only neighborhood is marked stale for pruning and appears in Silver's unassigned rather than vanishing.
  const silverView = core.computeCity({ concept: CLM, neighborhoods: [nGoldOnly], rows: [silverInGold], products: ['silver'] });
  assert.equal(silverView.eligibleCount, 1);
  assert.equal(silverView.neighborhoods[0].memberCount, 0);
  assert.deepEqual(silverView.neighborhoods[0].staleMembers, ['a-silver-2']);
  assert.equal(silverView.unassignedCount, 1);
  assert.equal(silverView.unassigned[0].kbId, 'a-silver-2');
});

test('cityReport includeCitations: false omits verbose citations and keeps a 4-neighborhood city under 6 KiB', () => {
  const rows = [];
  const neighborhoods = [];
  const allResolved = {};
  for (let n = 0; n < 4; n++) {
    const memberIds = [];
    const findingLines = [];
    for (let f = 0; f < 4; f++) {
      const cited = [];
      for (let c = 0; c < 4; c++) {
        const id = `a-${n}-${f}-${c}`;
        memberIds.push(id);
        cited.push(id);
        allResolved[`assertions/${id}`] = `assertions/${id}.md`;
        rows.push(claim(id, {
          headline: `Detailed stakeholder observation ${id} covering contract clause ${n}.${f}.${c} and renewal workflow expectations`,
        }));
      }
      findingLines.push(`Quarter ${n} finding ${f} summarizes verified behavior (${cite(...cited)}).`);
    }
    neighborhoods.push(note(
      `neighborhoods/clm/q${n}.md`,
      {
        kbId: `nbhd-q${n}`,
        title: `Quarter ${n}`,
        members: memberIds,
        summarizedAt: T0,
        findingsSection: { citedAssertions: memberIds.map((id) => ({ path: `assertions/${id}.md` })) },
      },
      body(`Quarter ${n} groups claims about topic ${n} across intake and renewal.`, findingLines),
    ));
  }
  const c = core.computeCity({ concept: CLM, neighborhoods, rows, resolved: allResolved });
  const full = core.cityReport(c);
  const compact = core.cityReport(c, { includeCitations: false });

  assert.ok(full.neighborhoods[0].findings[0].citations.length === 4);
  assert.equal(full.neighborhoods[0].findings[0].citationCount, undefined);
  assert.equal(compact.neighborhoods[0].findings[0].citations, undefined);
  assert.equal(compact.neighborhoods[0].findings[0].citationCount, 4);
  assert.equal(compact.neighborhoods[0].findings[0].ok, true);

  const fullBytes = Buffer.byteLength(JSON.stringify(full), 'utf8');
  const compactBytes = Buffer.byteLength(JSON.stringify(compact), 'utf8');
  assert.ok(fullBytes > 6144, `expected full report with citations to exceed 6 KiB (got ${fullBytes})`);
  assert.ok(compactBytes < 6144, `expected compact report without citations to fit under 6 KiB (got ${compactBytes})`);
});

test('reads/neighborhoods.js defaults to compact findings and opts in via includeCitations: true', async (t) => {
  const scriptsDir = new URL('../../templates/starters/kb/module/scripts/', import.meta.url);
  const AsyncFunction = (async () => {}).constructor;
  const root = realpathSync(mkdtempSync(join(tmpdir(), 'kb-nbhd-read-')));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  cpSync(new URL('lib/', scriptsDir), join(root, '.rhizome/modules/kb/scripts/lib'), { recursive: true });
  cpSync(new URL('reads/lib/', scriptsDir), join(root, '.rhizome/modules/kb/scripts/reads/lib'), { recursive: true });
  cpSync(new URL('../views/knowledge/lib/', scriptsDir), join(root, '.rhizome/modules/kb/views/knowledge/lib'), { recursive: true });

  const c1 = claim('a-1', { headline: 'First detailed claim headline' });
  const c2 = claim('a-2', { headline: 'Second detailed claim headline' });
  const nbhdRow = {
    path: 'neighborhoods/clm/intake.md',
    kbId: 'nbhd-intake',
    title: 'Intake',
    concept: { path: CLM },
    members: ['a-1', 'a-2'],
    products: [],
    audience: 'client',
    summarizedAt: T0,
    content: body('Intake summary.', [`Orders arrive by email (${cite('a-1', 'a-2')}).`]),
    findingsSection: { citedAssertions: [{ path: 'assertions/a-1.md' }, { path: 'assertions/a-2.md' }] },
  };
  const ontologyQuery = async ({ query }) => {
    if (query.includes('n: neighborhood(')) {
      return { ok: true, payload: { data: { n: [nbhdRow], c: [{ path: CLM, kbId: 'c-clm', name: 'CLM', linkedAssertions: [c1, c2], linkingAssertions: [] }] } } };
    }
    if (query.includes('resolve(ref:')) {
      return {
        ok: true,
        payload: {
          data: {
            r0: { found: true, path: 'assertions/a-1.md', resolvedType: 'Assertion' },
            r1: { found: true, path: 'assertions/a-2.md', resolvedType: 'Assertion' },
          },
        },
      };
    }
    throw new Error(`unexpected query: ${query.slice(0, 80)}`);
  };

  const code = readFileSync(new URL('reads/neighborhoods.js', scriptsDir), 'utf8');
  const prevCwd = process.cwd();
  process.chdir(root);
  try {
    const compact = await new AsyncFunction('input', 'rzm', code)({ concept: CLM }, { ontologyQuery });
    assert.equal(compact.neighborhoods[0].findings[0].citations, undefined);
    assert.equal(compact.neighborhoods[0].findings[0].citationCount, 2);
    assert.equal(compact.neighborhoods[0].findings[0].ok, true);

    const verbose = await new AsyncFunction('input', 'rzm', code)({ concept: CLM, includeCitations: true }, { ontologyQuery });
    assert.equal(verbose.neighborhoods[0].findings[0].citationCount, undefined);
    assert.equal(verbose.neighborhoods[0].findings[0].citations.length, 2);
    assert.equal(verbose.neighborhoods[0].findings[0].citations[0].headline, 'First detailed claim headline');
  } finally {
    process.chdir(prevCwd);
  }
});
