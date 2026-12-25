// The KB stewardship reads: who they refuse, how much they ask of the engine, and that nothing
// partial, stale or unplanned is ever reported as a verified change.
import assert from 'node:assert/strict';
import { writeFileSync, mkdirSync, mkdtempSync, realpathSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import {
  LIMITS, compareSnapshots, conceptOverlaps, conceptSnapshot, reconcileEvidence, verifyChange,
} from '../../templates/starters/kb/module/scripts/reads/lib/stewardship.mjs';

const YAML = ['KbItem', 'KbClaim', 'KbRule', 'KbAttribute', 'KbTransition', 'KbCheck', 'MigrationTable'];
const [A, B] = ['concepts/a.md', 'concepts/b.md'];

function inKb(t, { products = false } = {}) {
  const root = realpathSync(mkdtempSync(join(tmpdir(), 'kb-stewardship-')));
  if (products) mkdirSync(join(root, 'products/core'), { recursive: true });
  const cwd = process.cwd();
  process.chdir(root);
  t.after(() => { process.chdir(cwd); rmSync(root, { recursive: true, force: true }); });
}

const none = () => ({ truncated: false, edges: [], nodes: [] });
const linked = (relation, ...nodes) => ({
  truncated: false,
  nodes: nodes.map((node) => ({ ref: { ref: node.path ?? `${node.notePath}#${node.kbId}` }, ...node })),
  edges: nodes.map((node) => ({ relation, target: { ref: node.path ?? `${node.notePath}#${node.kbId}` } })),
});
const concept = (path, extra = {}) => ({
  path, kbId: path.slice(9, -3), name: path, content: `Body of ${path}`,
  linkedAssertions: [], linkingAssertions: [], linkedAssertionsCount: 0, linkingAssertionsCount: 0,
  ...Object.fromEntries([...YAML, 'Area', 'Neighborhood', 'Artifact', 'Concept'].map((type) => [type, none()])), ...extra,
});
const claim = (kbId, extra = {}) => ({ kbId, notePath: 'model/a.yaml', kind: 'assertion', headline: kbId, status: 'active', subjectIds: ['a'], objectIds: [], evidenceIds: ['s'], source: 's', quoteHash: 'sha256:1', products: ['core'], ...extra });
const members = (count) => {
  const rows = Array.from({ length: count }, (_, i) => ({ path: `assertions/m${i}.md`, kbId: `m${i}` }));
  return { linkingAssertions: rows, linkingAssertionsCount: count };
};

/** Answers each named query from plain rows and records what was asked. */
function engine({ concepts = [], claims = [], tags = ['core'], twins = [], cites = () => ({}), roots = {}, warnings = [] } = {}) {
  const queries = [];
  const reply = (data, extra = {}) => ({ ok: true, payload: { data, extensions: { typedRoots: Object.fromEntries(Object.keys(data).map((name) => [name, { status: 'complete', hasMore: false, ...roots[name] }])), ...extra } } });
  const rzm = { async ontologyQuery({ query, variables }) {
    queries.push(query);
    if (query.includes('possibleTypes')) return reply({ __type: { possibleTypes: YAML.map((name) => ({ name, fields: [{ name: 'products' }] })) } });
    if (query.includes('groupCounts')) return reply({ Assertion: { truncated: false, groups: tags.map((tag) => ({ values: [[tag]] })) } });
    if (query.includes('query Concepts(')) return reply({ concept: concepts.filter((row) => variables.paths.includes(row.path)) }, { warnings });
    if (query.includes('query Twins(')) return reply({ ids: [...concepts, ...twins].map(({ path, kbId }) => ({ path, kbId })) });
    if (query.includes('query Cited(')) return reply({ cited: variables.paths.map((path) => ({ path, kbId: path.slice(11, -3), Area: none(), Neighborhood: none(), Artifact: none(), ...cites(path) })) });
    if (query.includes('query Records(')) {
      const wanted = new Set(variables.ids);
      const notes = concepts.flatMap((row) => row.linkingAssertions).map(({ path, kbId }) => ({ ...claim(kbId), notePath: undefined, path }));
      return reply({ claims: claims.filter((row) => wanted.has(row.kbId)), assertions: [...new Map(notes.map((row) => [row.path, row])).values()].filter((row) => wanted.has(row.kbId)) });
    }
    throw new Error(`unexpected query: ${query.slice(0, 80)}`);
  } };
  return { rzm, queries };
}

test('every read refuses a client, an unknown audience, a product filter and a shared KB before it reads a record', async (t) => {
  inKb(t);
  const before = { version: 1, note: 'WITHHELD' };
  const reads = [
    (rzm, args) => conceptSnapshot(rzm, { concepts: [A], ...args }),
    (rzm, args) => conceptOverlaps(rzm, { concepts: [A], ...args }),
    (rzm, args) => reconcileEvidence(rzm, { ids: ['x'], ...args }),
    (rzm, args) => verifyChange(rzm, { before, ...args }),
  ];
  for (const read of reads) {
    for (const [args, setup, reason] of [
      [{ audience: 'client' }, {}, /team only/], [{ audience: 'partner' }, {}, /team only/], [{ kbProducts: ['core'] }, {}, /no product filter/],
      [{}, { tags: ['core', 'billing'] }, /more than one product/],
    ]) {
      const { rzm, queries } = engine({ concepts: [concept(A)], ...setup });
      await assert.rejects(read(rzm, args), (error) => reason.test(error.message) && !/WITHHELD|billing|inquire\.js/.test(error.message));
      assert.ok(queries.every((query) => /possibleTypes|groupCounts/.test(query)), 'only the access check ran');
    }
  }
});

test('a registered product folder makes the KB shared', async (t) => {
  inKb(t, { products: true });
  const { rzm, queries } = engine({ concepts: [concept(A)] });
  await assert.rejects(conceptSnapshot(rzm, { concepts: [A] }), /more than one product/);
  assert.equal(queries.length, 0);
});

test('a snapshot asks the same number of questions for 1 Concept as for 20, and bounds each list', async (t) => {
  inKb(t);
  const many = Array.from({ length: LIMITS.concepts }, (_, i) => concept(`concepts/c${i}.md`, members(10)));
  const few = engine({ concepts: [concept(A, members(10))] });
  await conceptSnapshot(few.rzm, { concepts: [A] });
  const all = engine({ concepts: many });
  assert.equal((await conceptSnapshot(all.rzm, { concepts: many.map((row) => row.path) })).complete, true);
  assert.equal(few.queries.length, 6);
  assert.equal(all.queries.length, 6);
  for (const query of all.queries) {
    assert.equal(query.match(/neighborhood\(/g)?.length, query.match(/neighborhood\([^)]*first: \d+\)/g)?.length);
    assert.doesNotMatch(query, /type: "(KbGraphRecord|KbEndpoint)"/, 'an interface name matches nothing, so it would read as empty');
    // The shared records reader needs the Connections section to resolve typed links.
    const outsideConnections = query.replace(/connectionsSection\s*\{\s*content\b/g, '');
    assert.equal(outsideConnections.match(/\bcontent\b/g)?.length ?? 0, query.includes('query Concepts(') ? 1 : 0,
      'only the requested Concepts may return full note bodies');
  }
  await assert.rejects(conceptSnapshot(all.rzm, { concepts: Array(21).fill().map((_, i) => `concepts/${i}.md`) }), /at most 20/);
  for (const bad of ['assertions/a.md', 'concepts/../a.md', undefined]) await assert.rejects(conceptSnapshot(all.rzm, { concepts: bad }), /note path under concepts/);
});

test('a snapshot is incomplete when a read is capped, missing, ambiguous or unresolved', async (t) => {
  inKb(t);
  const capped = linked('subjects', claim('c1'));
  capped.truncated = true;
  const dangling = { ...linked('owner', { kbId: 'x', notePath: 'model/a.yaml' }), nodes: [] };
  const cases = {
    missing: { concepts: [] },
    'more references': { concepts: [concept(A, { KbClaim: capped })], claims: [claim('c1')] },
    'members not read': { concepts: [concept(A, { ...members(2), linkingAssertionsCount: 3 })] },
    'reference without a record': { concepts: [concept(A, { KbAttribute: dangling })] },
    'claim that cannot be reread': { concepts: [concept(A, { KbClaim: linked('subjects', claim('c1')) })] },
    'two notes with one ID': { concepts: [concept(A)], twins: [{ path: 'concepts/old/a.md', kbId: 'z' }] },
    'two claims with one ID': { concepts: [concept(A, { KbClaim: linked('subjects', claim('c1')) })], claims: [claim('c1'), claim('c1', { notePath: 'model/b.yaml' })] },
    'more Concepts': { concepts: [concept(A)], roots: { concept: { hasMore: true } } },
    'unfinished root': { concepts: [concept(A)], roots: { concept: { status: 'unknown_candidate_bound' } } },
    warning: { concepts: [concept(A)], warnings: [{ message: 'target does not resolve' }] },
  };
  for (const [name, setup] of Object.entries(cases)) {
    const { rzm } = engine(setup);
    const shot = await conceptSnapshot(rzm, { concepts: [A] });
    assert.equal(shot.complete, false, name);
    const result = await verifyChange(rzm, { before: shot });
    assert.equal(result.status, 'incomplete', name);
    assert.ok(result.reasons.length, name);
  }
  const { rzm } = engine({ concepts: [concept(A)] });
  assert.equal((await conceptSnapshot(rzm, { concepts: [A] })).complete, true);
});

// Snapshots by hand for the comparison.
let clock = 0;
const shot = (concepts, records = {}, extra = {}) => ({
  version: 1, takenAt: new Date(1e12 + ++clock * 1000).toISOString(), requested: [A, B], complete: true, missing: [], ambiguous: [], incomplete: {}, gaps: [],
  concepts: Object.fromEntries([A, B].map((path) => [path, { id: path.slice(9, -3), textHash: '1', links: (concepts[path] ?? []).map(([record, relation]) => ({ record, relation })) }])),
  records: Object.fromEntries([...new Set(Object.values(concepts).flat().map(([record]) => record)), ...Object.keys(records)].map((key) => {
    const [type, id] = key.split(':');
    return [key, { type, id, notePath: `${type}/${id}.md`, ...records[key] }];
  })),
  ...extra,
});

test('a retarget inside one record is judged by its field', () => {
  const before = shot({ [A]: [['KbClaim:c', 'subjects']], [B]: [['KbClaim:c', 'objects']] }, { 'KbClaim:c': { subjectIds: ['a'], objectIds: ['b'] } });
  const swapped = shot({ [A]: [['KbClaim:c', 'objects']], [B]: [['KbClaim:c', 'subjects']] }, { 'KbClaim:c': { subjectIds: ['b'], objectIds: ['a'] } });
  const surprise = compareSnapshots(before, swapped);
  assert.equal(surprise.status, 'differs');
  assert.deepEqual(surprise.lostLinks.map((link) => [link.concept, link.relation, link.nowOn]), [[A, 'subjects', [`${A} objects`, `${B} subjects`]], [B, 'objects', [`${A} objects`, `${B} subjects`]]]);
  const moves = [{ id: 'c', relation: 'subjects', from: A, to: B }, { id: 'c', relation: 'objects', from: B, to: A }];
  assert.equal(compareSnapshots(before, swapped, { moves }).status, 'matches plan');
  assert.equal(compareSnapshots(before, swapped, { moves: moves.slice(1) }).status, 'differs');
  const wrongField = shot({ [B]: [['KbClaim:c', 'objects'], ['KbClaim:c', 'evidence']] });
  assert.ok(compareSnapshots(before, wrongField, { moves: moves.slice(0, 1) }).notDone.some((each) => /new Concept/.test(each.why)));
});

test('a membership can change which note declares it, but may not stay behind', () => {
  const before = shot({ [A]: [['Assertion:m', 'linkedAssertions'], ['Assertion:m', 'linkingAssertions']] });
  const moves = [{ id: 'm', from: A, to: B }];
  assert.equal(compareSnapshots(before, shot({ [B]: [['Assertion:m', 'linkingAssertions']] }), { moves }).status, 'matches plan');
  const residual = compareSnapshots(before, shot({ [A]: [['Assertion:m', 'linkedAssertions']], [B]: [['Assertion:m', 'linkingAssertions']] }), { moves });
  assert.equal(residual.status, 'differs');
  assert.deepEqual(residual.notDone.map((each) => [each.relation, each.why]), [['linkedAssertions', 'it still links to the old Concept']]);
});

test('lost evidence, changed records and unapproved Concept edits differ until the plan names them', () => {
  const links = { [A]: [['KbClaim:c', 'subjects']] };
  const before = shot(links, { 'KbClaim:c': { quoteHash: 'x', evidenceIds: ['s1', 's2'], headline: 'Old words' } });
  const after = shot(links, { 'KbClaim:c': { evidenceIds: ['s1'], headline: 'New words' } });
  after.concepts[A].textHash = '2';
  const result = compareSnapshots(before, after);
  assert.equal(result.status, 'differs');
  assert.deepEqual(result.changedRecords, [{ id: 'c', type: 'KbClaim', fields: ['headline', 'quoteHash', 'evidenceIds'], evidenceLost: ['quoteHash', 'evidenceIds'] }]);
  assert.deepEqual(result.unplannedConcepts, [{ path: A, change: 'edit' }]);
  const concepts = [{ path: A, change: 'edit' }];
  const partly = compareSnapshots(before, after, { concepts, change: [{ id: 'c', fields: ['headline'], why: 'shorter' }] });
  assert.deepEqual([partly.status, partly.changedRecords[0].fields], ['differs', ['quoteHash', 'evidenceIds']]);
  assert.equal(compareSnapshots(before, after, { concepts, change: [{ id: 'c', fields: ['headline', 'quoteHash', 'evidenceIds'], why: 'replaced' }] }).status, 'matches plan');
  assert.equal(compareSnapshots(before, shot({}), { remove: [{ id: 'c', from: A, why: 'misfiled' }] }).status, 'matches plan');
});

test('a plan that did not happen, or cannot be checked, never matches', () => {
  const links = { [A]: [['KbClaim:c', 'subjects']] };
  const [before, after] = [shot(links), shot(links)];
  assert.equal(compareSnapshots(before, after).status, 'unchanged');
  for (const expect of [
    { moves: [{ id: 'c', from: A, to: B }] }, { moves: [{ id: 'typo', from: A, to: B }] }, { remove: [{ id: 'c', from: A, why: 'x' }] },
    { add: [{ id: 'c', to: A }] }, { change: [{ id: 'c', fields: ['headline'], why: 'x' }] }, { concepts: [{ path: A, change: 'edit' }] },
  ]) assert.equal(compareSnapshots(before, after, expect).status, 'differs', JSON.stringify(expect));
  assert.throws(() => compareSnapshots(before, after, { moves: [{ id: 'c', from: A, to: 'concepts/other.md' }] }), /must be in the before snapshot/);
  assert.throws(() => compareSnapshots(before, after, { remove: [{ id: 'c', from: A }] }), /"why"/);
  assert.throws(() => compareSnapshots(before, after, { moved: [] }), /takes only/);
  assert.equal(compareSnapshots(after, before).status, 'incomplete', 'an older after snapshot');
  assert.equal(compareSnapshots(shot(links, {}, { incomplete: { claims: 'more rows' } }), shot(links)).status, 'incomplete', 'complete: true cannot hide a capped list');
});

test('text to reread includes ancestors, lists, and a brief that cited only what left', () => {
  const summaries = {
    'Area:inner': { notePath: 'areas/inner.md', parent: 'areas/outer.md', summarizedAt: '1' }, 'Area:outer': { notePath: 'areas/outer.md', parent: 'areas/inner.md' },
    'Neighborhood:n': { notePath: 'neighborhoods/n.md', members: ['m'] },
  };
  const held = [['Area:inner', 'concepts'], ['Neighborhood:n', 'concept']];
  const before = shot({ [A]: [['Assertion:m', 'linkingAssertions'], ...held] }, { ...summaries, 'Assertion:m': { citedBy: ['Artifact:brief'] }, 'Artifact:brief': { notePath: 'artifacts/brief.md' } });
  const after = shot({ [A]: held }, { ...summaries, 'Area:inner': { ...summaries['Area:inner'], summarizedAt: '2' } });
  const { status, recheck } = compareSnapshots(before, after, { remove: [{ id: 'm', from: A, why: 'misfiled' }] });
  assert.equal(status, 'matches plan');
  assert.deepEqual(Object.fromEntries(recheck.map((each) => [each.path, each.rewritten])), { 'areas/inner.md': true, 'areas/outer.md': false, 'neighborhoods/n.md': false, 'artifacts/brief.md': undefined });
});

test('a saved snapshot is checked for shape and its text is never repeated', async (t) => {
  inKb(t);
  const { rzm } = engine({ concepts: [concept(A), concept(B)] });
  const secret = 'SECRET words from elsewhere';
  const forged = shot({ [A]: [[`KbClaim:${secret}`, 'subjects']] }, { 'KbRule:r': { headline: secret, [secret]: 1 } });
  forged.concepts[A].name = secret;
  forged.takenAt = '2001-01-01T00:00:00.000Z';
  const result = await verifyChange(rzm, { before: forged });
  assert.equal(result.status, 'differs');
  assert.equal(result.lostLinks[0].see, 'before.concepts["concepts/a.md"].links[0]');
  assert.doesNotMatch(JSON.stringify(result), /SECRET/);
  for (const break_ of [
    (s) => { s.version = secret; }, (s) => { s.requested = [secret]; }, (s) => { s.concepts[A].links[0].relation = secret; },
    (s) => { s.records = {}; }, (s) => { s.missing = [A]; }, (s) => { s.requested = ['concepts/x.md', A, B]; },
  ]) {
    const bad = structuredClone(forged);
    break_(bad);
    await assert.rejects(verifyChange(rzm, { before: bad }), (error) => /not a snapshot/.test(error.message) && !error.message.includes('SECRET'));
  }
});

test('evidence takes a bounded list of IDs', async (t) => {
  inKb(t);
  const { rzm } = engine();
  await assert.rejects(reconcileEvidence(rzm, { ids: [] }), /Pass \{"ids"/);
  await assert.rejects(reconcileEvidence(rzm, { ids: Array.from({ length: LIMITS.ids + 1 }, (_, i) => `c${i}`) }), /at most 12/);
});

test('a malformed file elsewhere is reported without hiding the support a claim cites', async (t) => {
  inKb(t);
  const read = async (...warnings) => {
    const { rzm } = engine({ claims: [claim('s1', { source: 'talk', at: 'talk:3' })] });
    const answer = rzm.ontologyQuery;
    const rows = {
      Start: { claim: [claim('c1', { source: '', evidenceIds: ['s1'], evidence: [{ kbId: 's1' }] })] },
      Support: { claims: [{ kbId: 'c1', evidence: [{ __typename: 'KbClaim', kbId: 's1' }] }] },
    };
    const empty = Object.fromEntries('item rule claim assertion named claims incoming dependents applicable rules about verifying source assertions replacing owners'.split(' ').map((name) => [name, []]));
    rzm.ontologyQuery = async (request) => {
      if (/possibleTypes|groupCounts|query Records\(/.test(request.query)) return answer(request);
      const name = /query (\w+)/.exec(request.query)?.[1];
      return { ok: true, payload: { data: { ...empty, ...rows[name] }, extensions: { typedRoots: {}, warnings } } };
    };
    return (await reconcileEvidence(rzm, { ids: ['c1'] })).items[0];
  };
  const healthy = await read();
  const malformed = await read({ code: 'malformed_source', message: 'model/broken.yaml did not parse' });
  assert.match(JSON.stringify(healthy), /talk:3/);
  assert.match(JSON.stringify(malformed), /talk:3/);
  assert.doesNotMatch(JSON.stringify(malformed), /no unique in-scope claim/);
  assert.ok(malformed.unresolved.some((why) => /index warnings withheld|broken\.yaml/.test(why)));
  assert.match(JSON.stringify(await read({ code: 'unresolved_reference', message: 'x' })), /no unique in-scope claim/);
});

test('an approved field edit cannot cover missing work or unplanned authority changes', () => {
  const links = { [A]: [['KbClaim:c', 'subjects']] };
  const before = shot(links);
  const after = shot(links, { 'KbClaim:c': { decidedOn: '2026-09-01' } });
  const plan = (fields) => ({ change: [{ id: 'c', why: 'record the decision', fields }] });
  assert.throws(() => compareSnapshots(before, after, plan()), /fields/);
  assert.equal(compareSnapshots(before, after, plan(['decidedOn', 'deciders'])).status, 'differs');
  assert.equal(compareSnapshots(before, after, plan(['decidedOn'])).status, 'matches plan');
  after.records['KbClaim:c'].ownerIds = ['someone'];
  assert.deepEqual(compareSnapshots(before, after, plan(['decidedOn'])).changedRecords[0].fields, ['ownerIds']);
});

test('a definition edit follows unchanged citations and both sides of Area reparenting', () => {
  const links = { [A]: [['Assertion:a', 'linkingAssertions']] };
  const records = { 'Assertion:a': { citedBy: ['Area:leaf'] }, 'Area:leaf': { parent: 'areas/old.md' }, 'Area:old': { notePath: 'areas/old.md' } };
  const before = shot(links, records);
  const after = shot(links, { 'Assertion:a': records['Assertion:a'], 'Area:leaf': { parent: 'areas/new.md' }, 'Area:new': { notePath: 'areas/new.md' } });
  after.concepts[A].textHash = 'edited';
  const result = compareSnapshots(before, after, { concepts: [{ path: A, change: 'edit' }] });
  assert.deepEqual(result.recheck.map((each) => each.path).sort(), ['Area/leaf.md', 'areas/new.md', 'areas/old.md']);
});

test('the registry is authoritative even without product folders or a second indexed tag', async (t) => {
  inKb(t);
  mkdirSync('.kb/config', { recursive: true });
  const { rzm, queries } = engine({ concepts: [concept(A)] });
  for (const field of ['products: [core,\n  billing]', 'products: [unclosed', '  products: [core, billing]']) {
    writeFileSync('.kb/config/vault.md', `---\n${field}\n---\n`);
    await assert.rejects(conceptSnapshot(rzm, { concepts: [A] }), /more than one product/);
  }
  assert.equal(queries.length, 0);
});

test('an owner whose ID matches a moved Concept is still a separate link', () => {
  const before = shot({ [A]: [['KbClaim:c', 'subjects']] }, { 'KbClaim:c': { subjectIds: ['a'], ownerIds: ['a'] } });
  const after = shot({ [B]: [['KbClaim:c', 'subjects']] }, { 'KbClaim:c': { subjectIds: ['b'] } });
  const result = compareSnapshots(before, after, { moves: [{ id: 'c', from: A, to: B }] });
  assert.equal(result.status, 'differs');
  assert.deepEqual(result.changedRecords[0].fields, ['ownerIds']);
});

test('reverse replacement history survives a compact inquiry projection', async (t) => {
  inKb(t);
  const concepts = [concept(A, members(1))];
  const next = 'assertions/replacement.md';
  const { rzm, queries } = engine({ concepts, cites: () => ({ supersededBy: [{ notePath: next }] }) });
  const before = await conceptSnapshot(rzm, { concepts: [A] });
  assert.match(queries.find((query) => query.includes('query Cited(')), /supersededBy\(first: 201\) \{ notePath \}/);
  assert.deepEqual(before.records['Assertion:m0'].replacedBy, [next]);
  const after = await conceptSnapshot(engine({ concepts }).rzm, { concepts: [A] });
  after.takenAt = new Date(Date.parse(before.takenAt) + 1000).toISOString();
  const diff = compareSnapshots(before, after);
  assert.equal(diff.status, 'differs');
  assert.deepEqual(diff.changedRecords[0].evidenceLost, ['replacedBy']);
});

test('snapshot and comparison preserve confidence and attestation on Markdown members', async (t) => {
  inKb(t);
  const read = async (confidence, attestation) => {
    const links = members(1);
    Object.assign(links.linkingAssertions[0], { confidence, attestation });
    const { rzm, queries } = engine({ concepts: [concept(A, links)] });
    const result = await conceptSnapshot(rzm, { concepts: [A] });
    const query = queries.find((q) => q.includes('query Concepts('));
    for (const relation of ['linkedAssertions(', 'linkingAssertions(']) {
      const selection = query.split(relation)[1].split('}')[0];
      assert.match(selection, /\bconfidence\b/);
      assert.match(selection, /\battestation\b/);
    }
    return result;
  };
  const before = await read('high', 'direct');
  const after = await read('low', 'secondhand');
  after.takenAt = new Date(Date.parse(before.takenAt) + 1000).toISOString();
  const fields = ['confidence', 'attestation'];
  assert.deepEqual(compareSnapshots(before, after).changedRecords, [{ id: 'm0', type: 'Assertion', fields }]);
  const change = [{ id: 'm0', fields, why: 'Correct the attribution' }];
  assert.equal(compareSnapshots(before, after, { change }).status, 'matches plan');
});
