import { test } from 'node:test';
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { REJECTIONS, apply, attach, check, packets, proposeSplit, rank, setFrontmatter, verify, verifyFailures } from '../../templates/starters/kb/module/scripts/neighborhoods.mjs';
import { BudgetExceeded, makeModelCaller, parseBudget, strictSchema } from '../../templates/starters/kb/module/scripts/lib/model-calls.mjs';
import * as core from '../../templates/starters/kb/module/scripts/lib/neighborhoods-core.mjs';

const SCRIPT = fileURLToPath(new URL('../../templates/starters/kb/module/scripts/neighborhoods.mjs', import.meta.url));
const CLM = 'concepts/clm.md';
const T0 = '2026-11-15T00:00:00Z';
const BEFORE = '2026-11-01T00:00:00Z';
const LATER = '2026-12-01T00:00:00Z';

const claim = (id, fields = {}) => ({
  path: `assertions/${id}.md`, kbId: id, nodeId: `node-${id}`, headline: `Claim ${id}`, kind: 'fact', confidence: 'validated', validFrom: '2026-01-01',
  createdAt: BEFORE, updatedAt: BEFORE, memberConcepts: [{ path: CLM }], supersededBy: [], tags: [], content: `---\nid: ${id}\n---\n\nProse of ${id}.\n\n## Sources\n\n- [[s-1]]\n`, ...fields,
});

const noteFile = ({ id, title, concept = 'concepts/clm', members, audience = 'client', summarizedAt, patches, membershipUpdatedAt, summary, findings = [] }) => [
  '---', `id: ${id}`, `title: ${JSON.stringify(title)}`, `concept: "[[${concept}]]"`, 'members:', ...members.map((m) => `  - ${JSON.stringify(m)}`), `audience: ${audience}`,
  ...(summarizedAt ? [`summarizedAt: ${JSON.stringify(summarizedAt)}`] : []), ...(patches !== undefined ? [`patches: ${patches}`] : []),
  ...(membershipUpdatedAt ? [`membershipUpdatedAt: ${JSON.stringify(membershipUpdatedAt)}`] : []), '---', '',
  '## Summary', '', ...(summary ? [summary, ''] : []), '## Findings', '', ...findings.map((f) => `- ${f}`), '',
].join('\n');

/** Parses the frontmatter neighborhoods.mjs writes: scalars, quoted strings and block lists. */
function frontmatter(text) {
  const m = /^---\n([\s\S]*?)\n---/.exec(text);
  const out = {};
  let list = null;
  for (const line of m[1].split('\n')) {
    const item = /^\s+-\s+(.*)$/.exec(line);
    if (item && list) { out[list].push(JSON.parse(item[1])); continue; }
    const kv = /^([A-Za-z]+):\s*(.*)$/.exec(line);
    if (!kv) continue;
    list = null;
    if (kv[2] === '') { out[kv[1]] = []; list = kv[1]; continue; }
    if (kv[2] === '[]') { out[kv[1]] = []; continue; }
    try { out[kv[1]] = JSON.parse(kv[2]); } catch { out[kv[1]] = kv[2]; }
  }
  return out;
}

function walk(dir) {
  if (!existsSync(dir)) return [];
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) => (e.isDirectory() ? walk(join(dir, e.name)) : [join(dir, e.name)]));
}

/** A temporary repository whose Neighborhood notes live on disk, so writes feed later reads. */
function vault(files = {}) {
  const root = mkdtempSync(join(tmpdir(), 'kb-nbhd-'));
  for (const [rel, text] of Object.entries(files)) {
    mkdirSync(dirname(join(root, rel)), { recursive: true });
    writeFileSync(join(root, rel), text);
  }
  return root;
}

/** A GraphQL client answering neighborhoods.mjs and neighborhoods-core queries from claims and
 * the vault's notes. `vectors` (nodeId → unit vector) drive pair mode; `groupScore(seed, group)`
 * overrides group mode scores. */
function fixture(root, claims, { vectors = {}, groupScore = null, concepts = [CLM] } = {}) {
  const calls = [];
  const callVars = [];
  const byPath = () => new Map(claims.map((c) => [c.path, c]));
  const resolveRef = (ref) => {
    const t = ref.replace(/\.md$/, '');
    const hits = claims.filter((c) => c.path.replace(/\.md$/, '') === t || (!t.includes('/') && c.path.endsWith(`/${t}.md`)));
    return hits.length === 1 ? hits[0].path : null;
  };
  const notes = () => walk(join(root, 'neighborhoods')).filter((f) => f.endsWith('.md')).sort().map((file) => {
    const text = readFileSync(file, 'utf8');
    const fm = frontmatter(text);
    const findings = text.split(/^## Findings\s*$/m)[1] ?? '';
    const cited = [...new Set([...findings.matchAll(/\[\[([^\]|#^]+)/g)].map((m) => resolveRef(m[1])).filter(Boolean))];
    return {
      path: file.slice(root.length + 1).replace(/\\/g, '/'), kbId: fm.id, title: fm.title, concept: fm.concept ? { path: `${/\[\[(.*)\]\]/.exec(fm.concept)[1]}.md` } : null,
      members: fm.members ?? [], products: fm.products, audience: fm.audience, summarizedAt: fm.summarizedAt, rewrittenAt: fm.rewrittenAt, patches: fm.patches,
      membershipUpdatedAt: fm.membershipUpdatedAt, content: text, findingsSection: { citedAssertions: cited.map((path) => ({ path })) },
    };
  });
  const conceptRow = (path) => (concepts.includes(path) ? { path, kbId: null, name: path.split('/').pop().replace('.md', '').toUpperCase(), linkedAssertions: [], linkingAssertions: claims.filter((c) => c.memberConcepts.some((m) => m.path === path)) } : null);
  const values = (q) => JSON.parse(/values: (\[[^\]]*\])/.exec(q)[1]);
  const gql = async (q, variables) => {
    calls.push(q);
    callVars.push(variables);
    if (q.includes('similarNodes')) {
      const seeds = variables.seeds;
      if (variables.groups) {
        const matches = [];
        for (const seed of seeds) {
          const scored = variables.groups.map((g) => ({ groupLabel: g.label, score: groupScore(seed, g) })).sort((a, b) => b.score - a.score);
          const margin = scored.length > 1 ? scored[0].score - scored[1].score : null;
          for (const m of scored.slice(0, 2)) matches.push({ seedNodeId: seed, ...m, margin });
        }
        return { s: { matches, unembeddedCount: 0, unembeddedNodeIds: [], truncated: false } };
      }
      const uniqSeeds = [...new Set(seeds)].sort();
      const candidates = [...new Set(variables.candidates ?? seeds)].sort();
      const candSet = new Set(candidates);
      const loaded = [...new Set([...uniqSeeds, ...candidates])].sort();
      if (uniqSeeds.length > 2000) throw new Error(`${uniqSeeds.length} seeds exceed the limit of 2000`);
      if (loaded.length > 5000) throw new Error(`${loaded.length} distinct nodes exceed the limit of 5000`);
      const overlap = uniqSeeds.filter((s) => candSet.has(s)).length;
      const dots = uniqSeeds.length * candidates.length - overlap - (overlap * (overlap - 1)) / 2;
      if (dots > 2_000_000) throw new Error(`${dots} dot products exceed the limit of 2000000`);
      const topK = Number(/topK:\s*(\d+)/.exec(q)?.[1] ?? 10);
      const first = Math.min(50000, Math.max(1, Number(/first:\s*(\d+)/.exec(q)?.[1] ?? 2000)));
      const embSeeds = uniqSeeds.filter((s) => vectors[s]);
      const embCands = candidates.filter((c) => vectors[c]);
      const seenPairs = new Set();
      let matches = [];
      for (const seed of embSeeds) {
        const sv = vectors[seed];
        const scored = [];
        for (const target of embCands) {
          if (target === seed) continue;
          let score = 0;
          const tv = vectors[target];
          for (let d = 0; d < sv.length; d++) score += sv[d] * tv[d];
          scored.push({ seedNodeId: seed, targetNodeId: target, score });
        }
        scored.sort((a, b) => b.score - a.score || (a.targetNodeId < b.targetNodeId ? -1 : 1));
        for (const m of scored.slice(0, topK)) {
          const key = m.seedNodeId < m.targetNodeId ? `${m.seedNodeId}\0${m.targetNodeId}` : `${m.targetNodeId}\0${m.seedNodeId}`;
          if (seenPairs.has(key)) continue;
          seenPairs.add(key);
          matches.push(m);
        }
      }
      const truncated = matches.length > first;
      if (truncated) matches = matches.slice(0, first);
      const unembedded = loaded.filter((s) => !vectors[s]);
      return { s: { matches, unembeddedCount: unembedded.length, unembeddedNodeIds: unembedded.slice(0, 100), truncated, provider: 'fake', model: 'fake-embed', dimensions: 16 } };
    }
    if (q.includes('n: neighborhood(filters:')) {
      const at = /value: "([^"]+)"/.exec(q)[1];
      return { n: notes().filter((n) => n.concept?.path === at), c: [conceptRow(at)].filter(Boolean) };
    }
    if (q.includes('n: neighborhood(first:')) {
      const first = Number(/first: (\d+)/.exec(q)[1]);
      const offset = Number(/offset: (\d+)/.exec(q)[1]);
      return { n: notes().slice(offset, offset + first) };
    }
    if (q.includes('c: concept(filters:')) return { c: values(q).map(conceptRow).filter(Boolean) };
    if (q.includes('resolve(ref:')) {
      const out = {};
      for (const [, alias, ref] of q.matchAll(/(r\d+): resolve\(ref: "([^"]+)"\)/g)) {
        const path = ref === '[[policy/an-alias]]' ? 'assertions/a-3.md' : resolveRef(ref);
        out[alias] = path ? { found: true, path, resolvedType: 'Assertion' } : { found: false, path: '', resolvedType: '' };
      }
      return out;
    }
    if (q.includes('r: assertion(filters: [{field: "kbId"')) return { r: claims.filter((c) => values(q).includes(c.kbId)) };
    if (q.includes('r: assertion(filters: [{field: "path"')) return { r: values(q).map((p) => byPath().get(p)).filter(Boolean) };
    throw new Error(`unexpected query: ${q.slice(0, 80)}`);
  };
  return { gql, calls, callVars };
}

/** A model caller over fake clients: `answer(stage, item)` returns Jev answers, `write(prompt)` a generation. */
function fakeCaller({ jev = true, credential = null, answer = () => ({}), write = () => ({}), cacheDir = null, budgetUsd = null, progress = null } = {}) {
  const log = { evaluate: [], generate: [] };
  const clients = {
    checkJevCredentials: async () => (typeof credential === 'function' ? credential() : credential ?? ({ configured: jev, source: jev ? 'env' : 'none' })),
    evaluateBatch: async (req) => {
      log.evaluate.push(req);
      return { items: req.items.map((it) => ({ id: it.id, status: 'succeeded', response: { answers: answer(it) } })), usage: { input_tokens: 1000 * req.items.length, output_tokens: 0 } };
    },
    generate: async (req) => {
      log.generate.push(req);
      return { output: write(req.prompt, req), model: 'claude-sonnet-5-5', usage: { inputTokens: 2000, outputTokens: 300 } };
    },
  };
  return { caller: makeModelCaller({ clients, cacheDir, budgetUsd, progress }), log, clients };
}

// ---------------------------------------------------------------- a split concept

const INTAKE = 'neighborhoods/clm/intake.md';
const PRICING = 'neighborhoods/clm/pricing.md';
const cityFiles = (over = {}) => ({
  [INTAKE]: noteFile({ id: 'nbhd-intake', title: 'Intake', members: ['a-1', 'a-2', 'a-3', 'a-gone'], summarizedAt: T0, patches: 1, summary: 'Orders arrive by email.', findings: ['Email intake ([[assertions/a-1]]).', 'Manual review ([[assertions/a-2]]).'], ...over.intake }),
  [PRICING]: noteFile({ id: 'nbhd-pricing', title: 'Pricing', members: ['a-4', 'a-5'], ...over.pricing }),
});
const cityClaims = (over = {}) => [
  claim('a-1'), claim('a-2'), claim('a-3', { sensitivity: 'team-only', content: `---\nid: a-3\n---\n\nSecret ${'x'.repeat(10)}.\n` }),
  claim('a-4'), claim('a-5', { provenanceSource: 's-1', content: `---\nid: a-5\n---\n\n${'Long prose. '.repeat(60)}\n` }),
  claim('u-1', { createdAt: '2026-11-20T00:00:00Z' }), claim('u-2'),
].map((c) => ({ ...c, ...(over[c.kbId] ?? {}) }));

test('verify reports stale members as warnings and duplicates, orphans and ambiguity as errors', async () => {
  const root = vault(cityFiles());
  try {
    const ok = await verify(fixture(root, cityClaims()).gql);
    assert.equal(ok.ok, true);
    assert.deepEqual(ok.errors, []);
    assert.deepEqual(ok.warnings, [{ reason: 'stale-members', path: INTAKE, staleMembers: ['a-gone'] }]);
    assert.deepEqual(ok.neighborhoods, [], 'a passing run lists nothing');
    const full = await verify(fixture(root, cityClaims()).gql, { full: true });
    assert.equal(full.neighborhoods.length, 2);

    const edited = await verify(fixture(root, cityClaims({ 'a-2': { updatedAt: LATER } })).gql, { neighborhood: INTAKE });
    assert.equal(edited.ok, false);
    assert.equal(edited.failing, 1);
    assert.deepEqual(edited.neighborhoods[0].findings[0].problems.map((p) => p.reason), ['edited']);

    const ambiguous = await verify(fixture(root, [...cityClaims(), claim('a-1', { path: 'assertions/elsewhere.md', memberConcepts: [] })]).gql);
    assert.deepEqual(ambiguous.errors, [{ reason: 'ambiguous-member', kbId: 'a-1', neighborhoods: [INTAKE] }]);

    writeFileSync(join(root, 'neighborhoods/clm/dup.md'), noteFile({ id: 'nbhd-dup', title: 'Dup', members: ['a-4'] }));
    writeFileSync(join(root, 'neighborhoods/clm/orphan.md'), noteFile({ id: 'nbhd-o', title: 'Orphan', concept: 'concepts/gone', members: [] }));
    const bad = await verify(fixture(root, cityClaims()).gql);
    assert.equal(bad.ok, false);
    assert.deepEqual(bad.errors.map((e) => e.reason).sort(), ['concept-unresolved', 'duplicate-member']);
    assert.deepEqual(verifyFailures({ ...bad, neighborhoods: edited.neighborhoods }).map((line) => line.split(' ')[0]), [...bad.errors.map((e) => `${e.reason}:`), `${INTAKE}:`]);
    await assert.rejects(verify(fixture(root, cityClaims()).gql, { neighborhood: 'neighborhoods/nope.md' }), /no Neighborhood note/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('check is model-free, ranks neighborhoods and proposes a new one at six unassigned', async () => {
  const root = vault(cityFiles());
  try {
    const { gql, calls } = fixture(root, [...cityClaims(), ...['u-3', 'u-4', 'u-5', 'u-6'].map((id) => claim(id))]);
    const r = await check(gql);
    assert.equal(r.needed, true);
    assert.match(r.summary, /1 neighborhood with no summary yet/);
    assert.match(r.summary, /stale member ids/);
    assert.match(r.context, /^Ranked neighborhoods/);
    assert.match(r.context, /Pricing \(neighborhoods\/clm\/pricing\.md\) score [\d.]+: rot 0, restricted 0, missing 1/);
    assert.match(r.context, /concepts\/clm\.md: 6 unassigned claims; new neighborhood proposal/);
    assert.match(r.context, /- neighborhoods\/clm\/intake\.md: a-gone/);
    assert.ok(!calls.some((q) => /since\d+:|similarNodes/.test(q)), 'no per-stamp aliases and no vectors');
    assert.ok(calls.filter((q) => q.includes('c: concept(')).length === 1, 'one batched concept read');
    const empty = vault();
    assert.deepEqual(await check(fixture(empty, []).gql), { needed: false, summary: 'no Neighborhood notes yet' });
    rmSync(empty, { recursive: true, force: true });
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('packets carry full prose and leave restricted claims out of client neighborhoods', async () => {
  const root = vault(cityFiles({ intake: { summarizedAt: undefined, summary: undefined, findings: [] } }));
  try {
    const r = await packets(fixture(root, cityClaims()).gql, { top: 5 });
    const byPath = Object.fromEntries(r.packets.map((p) => [p.neighborhood.path, p]));
    assert.deepEqual(r.selected.map((s) => s.mode), ['rewrite', 'rewrite']);
    assert.deepEqual(byPath[INTAKE].claims.map((c) => c.id).sort(), ['a-1', 'a-2'], 'team-only a-3 is left out');
    const long = byPath[PRICING].claims.find((c) => c.id === 'a-5');
    assert.equal(long.prose, 'Long prose. '.repeat(60).trim(), 'full prose, never clipped');
    assert.deepEqual(Object.keys(long).sort(), ['confidence', 'headline', 'id', 'kind', 'path', 'prose', 'source', 'validFrom']);
    assert.equal(long.source, 's-1');
    assert.equal(byPath[PRICING].text, null);
    const one = await packets(fixture(root, cityClaims()).gql, { neighborhood: PRICING });
    assert.deepEqual(one.packets.map((p) => p.neighborhood.path), [PRICING]);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('targeted refresh rewrites withheld client text from eligible evidence', async () => {
  const root = vault(cityFiles());
  try {
    const { gql } = fixture(root, cityClaims({ 'a-1': { sensitivity: 'team-only', updatedAt: LATER } }));
    const [packet] = (await packets(gql, { neighborhood: INTAKE })).packets;
    assert.equal(packet.mode, 'rewrite');
    assert.equal(packet.text, null);
    assert.deepEqual(packet.claims.map((c) => c.id), ['a-2']);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('apply writes verified text and stamps; refuses non-member and restricted citations', async () => {
  const root = vault(cityFiles());
  try {
    const { gql } = fixture(root, cityClaims());
    const now = '2026-12-05T00:00:00Z';
    const refused = await apply(root, gql, { neighborhood: PRICING, summary: 'Pricing.', findings: ['Wrong home ([[assertions/a-1]]).'], now });
    assert.equal(refused.ok, false);
    assert.deepEqual(refused.findings[0].problems.map((p) => p.reason), ['not-member']);
    const secret = await apply(root, gql, { neighborhood: INTAKE, summary: 'Intake.', findings: ['Secret ([[assertions/a-3]]).'], now });
    assert.deepEqual(secret.findings[0].problems.map((p) => p.reason), ['restricted']);
    const summary = await apply(root, gql, { neighborhood: INTAKE, summary: 'Rests on [[assertions/a-3]].', findings: ['Email ([[assertions/a-1]]).'], now });
    assert.deepEqual(summary.findings[0].problems.map((p) => p.reason), ['restricted'], 'the summary is checked too');
    const before = readFileSync(join(root, INTAKE), 'utf8');
    const patch = await apply(root, gql, { neighborhood: INTAKE, summary: 'Orders arrive by email and get reviewed.', findings: ['Email ([[assertions/a-1]]).', 'Review ([[a-2]]).'], now });
    assert.deepEqual(patch, { ok: true, neighborhood: INTAKE, summarizedAt: now, mode: 'patch', findings: 2 });
    const after = readFileSync(join(root, INTAKE), 'utf8');
    const fm = frontmatter(after);
    assert.equal(fm.summarizedAt, now);
    assert.equal(fm.patches, 2);
    assert.deepEqual(fm.members, frontmatter(before).members, 'members untouched');
    assert.match(after, /## Summary\n\nOrders arrive by email and get reviewed\.\n\n## Findings\n\n- Email \(\[\[assertions\/a-1\]\]\)\.\n- Review/);
    await apply(root, gql, { neighborhood: PRICING, summary: 'Flat.', findings: ['Flat ([[assertions/a-4]]).'], rewrite: true, now });
    const p = frontmatter(readFileSync(join(root, PRICING), 'utf8'));
    assert.deepEqual([p.rewrittenAt, p.patches], [now, 0]);
    await assert.rejects(apply(root, gql, { neighborhood: 'areas/x.md', summary: 's', findings: ['f'] }), /not a Neighborhood note/);
    assert.equal((await verify(fixture(root, cityClaims()).gql)).ok, true, 'applied text verifies');
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('a client read withholds a saved summary that links to a restricted claim, and refreshes it', async () => {
  const files = cityFiles();
  const caret = claim('limit^2', { sensitivity: 'leadership' });
  for (const link of ['[[assertions/a-3]]', '[a claim](../../assertions/a-3.md)', '[[assertions/limit^2]]', '[[assertions/a-3%2Emd]]', '[[a [[assertions/a-3]]', '[[policy/an-alias]]']) {
    const root = vault({ ...files, [INTAKE]: files[INTAKE].replace(/## Summary\n\n/, `## Summary\n\nRests on ${link}. `) });
    try {
      const { gql } = fixture(root, [...cityClaims(), caret]);
      const { cities } = await core.readAllCities(gql);
      const intake = cities.flatMap((c) => c.neighborhoods).find((n) => n.path === INTAKE);
      assert.equal(intake.summary, core.WITHHELD);
      assert.equal(rank(cities)[0].path, INTAKE);
      assert.equal(rank(cities)[0].hard, true);
      assert.equal(intake.fresh, false, 'a reader drills into the claims instead');
      assert.equal((await verify(gql)).ok, false);
      const refused = await apply(root, gql, { neighborhood: INTAKE, summary: `Rests on ${link}.`, findings: ['Intake is open ([[assertions/a-1]]).'] });
      assert.equal(refused.ok, false, link);
    } finally {
      rmSync(root, { recursive: true, force: true });
    }
  }
});

test('a concept with more neighborhoods than code mode queues calls is read in a few queries', async () => {
  const files = Object.fromEntries(Array.from({ length: 60 }, (_, i) => [INTAKE.replace(/\.md$/, `-${i}.md`), noteFile({ id: `nb-${i}`, title: `N ${i}`, members: ['a-1'], summarizedAt: T0, patches: 1, summary: `See [[assertions/a-${i}]].`, findings: ['Email ([[assertions/a-1]]).'] })]));
  const root = vault(files);
  try {
    const { gql, calls } = fixture(root, cityClaims());
    const { cities } = await core.readAllCities(gql);
    const read = cities.flatMap((c) => c.neighborhoods);
    assert.deepEqual([read.length, read.filter((n) => n.summary === core.WITHHELD).map((n) => n.title)], [60, ['N 3']]);
    assert.ok(calls.length < 16, `${calls.length} queries`);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('a client finding that spells a restricted link its own way shows no text', async () => {
  const files = cityFiles();
  for (const [link, indexed] of [['[[../../assertions/a-3]]', true], ['[[assertions/a-3|`cap`]]', false], ['[[a spelling only the index knows]]', true], ['[[assertions/a-3%20]]', false]]) {
    const root = vault({ ...files, [INTAKE]: files[INTAKE].replace(/## Findings\n\n/, `## Findings\n\n- The secret cap is nine (${link}).\n`) });
    try {
      const { gql: read } = fixture(root, cityClaims());
      const gql = async (...args) => {
        const data = await read(...args);
        for (const n of [data.n ?? [], data.neighborhood ?? []].flat()) {
          if (n.path === INTAKE) n.findingsSection = { citedAssertions: ['a-1', ...(indexed ? ['a-3'] : [])].map((id) => ({ path: `assertions/${id}.md` })) };
        }
        return data;
      };
      const { cities } = await core.readAllCities(gql);
      const intake = cities.flatMap((c) => c.neighborhoods).find((n) => n.path === INTAKE);
      assert.equal(intake.summary, core.WITHHELD, link);
      assert.ok(!JSON.stringify(cities.map((c) => c.neighborhoods)).includes('secret cap'), link);
      assert.ok(!JSON.stringify((await packets(gql, { neighborhood: INTAKE })).packets[0]).includes('secret cap'), link);
      assert.equal((await verify(gql)).ok, false, link);
    } finally {
      rmSync(root, { recursive: true, force: true });
    }
  }
});

// ---------------------------------------------------------------- attach

// Candidate scores by group. `u-shift` scores higher against intake as intake grows (its
// on-read centroid shifts), which an immediate rerun must not act on.
const SCORES = {
  'u-auto': { 'nbhd-intake': 0.85, 'nbhd-pricing': 0.6 },
  'u-low': { 'nbhd-intake': 0.7, 'nbhd-pricing': 0.65 },
  'u-gray': { 'nbhd-intake': 0.75, 'nbhd-pricing': 0.5 },
  'u-tight': { 'nbhd-intake': 0.8, 'nbhd-pricing': 0.79 },
};
const groupScore = (seed, group) => {
  const id = seed.replace('node-', '');
  if (id === 'u-shift') return group.label === 'nbhd-intake' ? (group.memberNodeIds.length >= 4 ? 0.82 : 0.76) : 0.4;
  return SCORES[id][group.label];
};
const attachClaims = (over = {}) => [
  claim('a-1'), claim('a-2'), claim('a-4'), claim('a-5'),
  ...['u-auto', 'u-low', 'u-gray', 'u-tight', 'u-shift'].map((id) => claim(id)),
].map((c) => ({ ...c, ...(over[c.kbId] ?? {}) }));
const attachFiles = () => ({
  [INTAKE]: noteFile({ id: 'nbhd-intake', title: 'Intake', members: ['a-1', 'a-2', 'a-gone'], summarizedAt: T0, summary: 'Intake.', findings: ['Email ([[assertions/a-1]]).'] }),
  [PRICING]: noteFile({ id: 'nbhd-pricing', title: 'Pricing', members: ['a-4', 'a-5'], summarizedAt: T0, summary: 'Pricing.', findings: ['Flat ([[assertions/a-4]]).'] }),
});
const snapshot = (root) => Object.fromEntries([INTAKE, PRICING].map((p) => [p, readFileSync(join(root, p), 'utf8')]));

test('attach without Jev prunes, auto-attaches, remembers rejections, and an immediate rerun changes nothing', async () => {
  const root = vault(attachFiles());
  try {
    const run = (over) => attach(root, fixture(root, attachClaims(over), { groupScore }).gql, { apply: true, caller: fakeCaller({ jev: false }).caller, now: '2026-12-05T00:00:00Z' });
    const dry = await attach(root, fixture(root, attachClaims(), { groupScore }).gql, { caller: fakeCaller({ jev: false }).caller });
    assert.deepEqual(dry.changed, [INTAKE]);
    assert.equal(existsSync(join(root, REJECTIONS)), false, 'a dry run writes nothing');
    assert.deepEqual(frontmatter(readFileSync(join(root, INTAKE), 'utf8')).members, ['a-1', 'a-2', 'a-gone']);

    const first = await run();
    const [c] = first.concepts;
    assert.deepEqual(c.pruned, [{ neighborhood: INTAKE, removed: ['a-gone'] }]);
    assert.deepEqual(c.attached.map((a) => [a.kbId, a.neighborhood, a.via]), [['u-auto', INTAKE, 'cosine']]);
    assert.deepEqual(Object.fromEntries(c.rejected.map((r) => [r.kbId, r.reason])), { 'u-low': 'below-floor', 'u-gray': 'gray-unscreened', 'u-tight': 'gray-unscreened', 'u-shift': 'gray-unscreened' });
    const fm = frontmatter(readFileSync(join(root, INTAKE), 'utf8'));
    assert.deepEqual(fm.members, ['a-1', 'a-2', 'u-auto']);
    assert.equal(fm.membershipUpdatedAt, '2026-12-05T00:00:00Z');
    assert.equal(frontmatter(readFileSync(join(root, PRICING), 'utf8')).membershipUpdatedAt, undefined, 'unchanged notes keep their stamp');

    const files = snapshot(root);
    const second = await run();
    assert.deepEqual(second.changed, [], 'zero membership churn');
    assert.equal(second.concepts[0].remembered, 4);
    assert.deepEqual(snapshot(root), files);

    const edited = await run({ 'u-low': { content: 'rewritten', updatedAt: LATER } });
    assert.deepEqual(edited.concepts[0].rejected.map((r) => r.kbId), ['u-low'], 'only the edited claim is reconsidered');
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('attach with Jev settles the gray band, and a shifted centroid does not churn a rerun', async () => {
  const root = vault(attachFiles());
  try {
    const answers = { 'u-gray|nbhd-intake': 0.6, 'u-gray|nbhd-pricing': 0.1, 'u-tight|nbhd-intake': 0.4, 'u-tight|nbhd-pricing': 0.7, 'u-shift|nbhd-intake': 0.3, 'u-shift|nbhd-pricing': 0.2 };
    const make = () => fakeCaller({ answer: (it) => ({ belongs_to_neighborhood: { noul: answers[it.id] } }) });
    const { caller, log } = make();
    const first = await attach(root, fixture(root, attachClaims(), { groupScore }).gql, { apply: true, caller, now: '2026-12-05T00:00:00Z' });
    const c = first.concepts[0];
    assert.deepEqual(Object.fromEntries(c.attached.map((a) => [a.kbId, `${a.neighborhood.split('/').pop()} ${a.via}`])), { 'u-auto': 'intake.md cosine', 'u-gray': 'intake.md jev', 'u-tight': 'pricing.md jev' });
    assert.deepEqual(Object.fromEntries(c.rejected.map((r) => [r.kbId, r.reason])), { 'u-low': 'below-floor', 'u-shift': 'jev-no' });
    assert.equal(log.evaluate.length, 1, 'one Jev batch');
    assert.deepEqual(log.evaluate[0].items.map((i) => i.id).sort(), Object.keys(answers).sort(), 'top two neighborhoods per gray claim');
    assert.deepEqual(frontmatter(readFileSync(join(root, INTAKE), 'utf8')).members, ['a-1', 'a-2', 'u-auto', 'u-gray']);
    assert.deepEqual(frontmatter(readFileSync(join(root, PRICING), 'utf8')).members, ['a-4', 'a-5', 'u-tight']);
    assert.ok(first.spend.usd > 0);

    // Intake now has four members, so u-shift scores 0.82 against it; its rejection holds.
    const files = snapshot(root);
    const rerun = await attach(root, fixture(root, attachClaims(), { groupScore }).gql, { apply: true, caller: make().caller, now: '2026-12-06T00:00:00Z' });
    assert.deepEqual(rerun.changed, []);
    assert.deepEqual(snapshot(root), files);
    const state = JSON.parse(readFileSync(join(root, REJECTIONS), 'utf8'));
    assert.deepEqual(Object.values(state.entries).map((e) => e.reason).sort(), ['below-floor', 'jev-no']);

    // A new neighborhood set reconsiders every remembered claim.
    writeFileSync(join(root, 'neighborhoods/clm/misc.md'), noteFile({ id: 'nbhd-misc', title: 'Misc', members: [] }));
    const reset = await attach(root, fixture(root, attachClaims(), { groupScore: (seed, g) => (g.label === 'nbhd-misc' ? 0.1 : groupScore(seed, g)) }).gql, { caller: make().caller });
    assert.deepEqual(reset.concepts[0].attached.map((a) => a.kbId), ['u-shift'], 'reconsidered against the grown intake centroid');
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('attach skips a concept whose members are inconsistent', async () => {
  const root = vault({ ...attachFiles(), 'neighborhoods/clm/dup.md': noteFile({ id: 'nbhd-dup', title: 'Dup', members: ['a-1'] }) });
  try {
    const r = await attach(root, fixture(root, attachClaims(), { groupScore }).gql, { apply: true });
    assert.match(r.concepts[0].skipped, /run verify/);
    rmSync(join(root, 'neighborhoods/clm/dup.md'));
    const { gql } = fixture(root, attachClaims(), { groupScore });
    const noVectors = await attach(root, async (q, v) => { if (q.includes('similarNodes')) throw new Error('SEMANTIC_UNAVAILABLE: no vector store'); return gql(q, v); }, { apply: true });
    assert.match(noVectors.concepts[0].vectorError, /SEMANTIC_UNAVAILABLE/);
    assert.deepEqual(noVectors.changed, [INTAKE], 'pruning still lands');
    assert.deepEqual(frontmatter(readFileSync(join(root, INTAKE), 'utf8')).members, ['a-1', 'a-2']);
    assert.deepEqual(r.changed, []);
    await assert.rejects(attach(root, fixture(root, attachClaims(), { groupScore }).gql, { concept: 'concepts/none.md' }), /no neighborhoods yet/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

// ---------------------------------------------------------------- propose-split

const BIG = 'concepts/big.md';

/** `count` claims around `topics` centres; s-03 is team-only, the last claim has no vector. */
function bigCity({ count = 40, topics = 4, noise = 0.15 } = {}) {
  let seed = 11;
  const rand = () => ((seed = (seed * 1103515245 + 12345) % 2147483648) / 2147483648) * 2 - 1;
  const norm = (v) => { const l = Math.hypot(...v); return v.map((x) => x / l); };
  const centres = Array.from({ length: topics }, () => norm(Array.from({ length: 16 }, rand)));
  const width = String(count - 1).length;
  const claims = [];
  const vectors = {};
  for (let i = 0; i < count; i++) {
    const c = claim(`s-${String(i).padStart(width, '0')}`, { memberConcepts: [{ path: BIG }], createdAt: `2026-10-${String((i % 28) + 1).padStart(2, '0')}T00:00:00Z`, ...(i === 3 ? { sensitivity: 'team-only' } : {}) });
    c.topic = i % topics;
    claims.push(c);
    if (i !== count - 1) vectors[c.nodeId] = norm(centres[i % topics].map((x) => x + noise * rand()));
  }
  return { claims, vectors };
}

const splitWriter = (prompt) => {
  const links = [...prompt.matchAll(/^### (\[\[[^\]]+\]\])/gm)].map((m) => m[1]);
  return { title: `Topic ${links[0].replace(/\W+/g, ' ').trim().split(' ').pop()}`, summary: 'A grounded summary.', findings: [`First ${links[0]}.`, `Invented [[assertions/nope]].`, `Second ${links[1]}.`] };
};

test('propose-split clusters a dense concept, vets it with Jev, verifies citations, and applies only on request', async () => {
  const root = vault();
  try {
    const { claims, vectors } = bigCity();
    const { gql } = fixture(root, claims, { vectors, concepts: [BIG] });
    const { caller, log } = fakeCaller({
      answer: (it) => (it.questions.coherent ? { coherent: { noul: it.id.endsWith('|s-05') ? 0.2 : 0.95 } } : { grounded: { noul: 0.9 } }),
      write: splitWriter,
      cacheDir: join(root, '.cache'),
    });
    const out = join(root, 'proposal.json');
    const p = await proposeSplit(root, gql, { concept: BIG, caller, out, now: '2026-12-05T00:00:00Z' });
    assert.equal(p.applied, false);
    assert.equal(existsSync(join(root, 'neighborhoods')), false, 'a proposal writes no notes');
    assert.equal(p.neighborhoods.length, 4);
    assert.deepEqual(p.unembedded, ['s-39']);
    assert.deepEqual(p.unassigned.sort(), ['s-05', 's-39'], 'the Jev outlier and the unembedded claim stay unassigned');
    for (const n of p.neighborhoods) {
      const topics = new Set(n.members.map((id) => claims.find((c) => c.kbId === id).topic));
      assert.equal(topics.size, 1, `${n.title} holds one topic`);
      assert.equal(n.id, await core.neighborhoodId(BIG.replace('.md', ''), n.members.map((id) => claims.find((c) => c.kbId === id))));
      assert.equal(n.findings.length, 2, 'the invented citation is dropped');
      assert.deepEqual(n.dropped, [{ text: 'Invented [[assertions/nope]].', reason: 'citation' }]);
      assert.match(n.path, /^neighborhoods\/big\/topic-\d\d\.md$/);
    }
    assert.equal(p.neighborhoods.reduce((a, n) => a + n.members.length, 0), 38);
    assert.equal(log.generate.length, 4);
    assert.ok(log.generate.every((g) => !g.prompt.includes('[[assertions/s-03]]')), 'restricted claims never reach the naming prompt');
    assert.ok(log.generate.every((g) => /Prose of s-\d\d\./.test(g.prompt) && /validFrom: 2026-01-01/.test(g.prompt)), 'full prose with validFrom');
    assert.equal(JSON.parse(readFileSync(out, 'utf8')).neighborhoods.length, 4);
    assert.match(readFileSync(join(root, 'proposal.md'), 'utf8'), /^# Neighborhood proposal: concepts\/big\.md/);

    const applied = await proposeSplit(root, gql, { concept: BIG, caller, apply: true, now: '2026-12-05T00:00:00Z' });
    assert.equal(applied.applied, true);
    assert.deepEqual(applied.neighborhoods.map((n) => n.id), p.neighborhoods.map((n) => n.id), 'cached and deterministic');
    assert.equal(log.generate.length, 4, 'the rerun is served from the content cache');
    const first = applied.neighborhoods[0];
    const fm = frontmatter(readFileSync(join(root, first.path), 'utf8'));
    assert.deepEqual([fm.id, fm.concept, fm.audience, fm.patches], [first.id, '[[concepts/big]]', 'client', 0]);
    assert.deepEqual(fm.members, first.members);
    const v = await verify(fixture(root, claims, { vectors, concepts: [BIG] }).gql, { full: true });
    assert.equal(v.ok, true, JSON.stringify(v.errors));
    assert.equal(v.neighborhoods.length, 4);
    await assert.rejects(proposeSplit(root, gql, { concept: BIG, caller }), /already has 4 neighborhoods/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('propose-split refuses small concepts unless forced and works without Jev', async () => {
  const root = vault();
  try {
    const { claims, vectors } = bigCity();
    const small = claims.slice(0, 20);
    const { gql } = fixture(root, small, { vectors, concepts: [BIG] });
    await assert.rejects(proposeSplit(root, gql, { concept: BIG }), /a split needs more than 30/);
    const p = await proposeSplit(root, gql, { concept: BIG, force: true, caller: fakeCaller({ jev: false, write: splitWriter }).caller });
    assert.equal(p.jev, false);
    assert.equal(p.neighborhoods.reduce((a, n) => a + n.members.length, 0), 20);
    const unnamed = await proposeSplit(root, gql, { concept: BIG, force: true });
    assert.ok(unnamed.neighborhoods.every((n) => /^BIG \d$/.test(n.title) && n.summary === null));
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('propose-split batches pair-mode similarNodes above 316 claims and still errors past SPLIT_MAX', async () => {
  const root = vault();
  try {
    const { claims, vectors } = bigCity({ count: 400, topics: 14, noise: 0.08 });
    const { gql, calls, callVars } = fixture(root, claims, { vectors, concepts: [BIG] });
    const p = await proposeSplit(root, gql, { concept: BIG });
    const pairCalls = calls.map((q, i) => ({ q, vars: callVars[i] })).filter((c) => c.q.includes('similarNodes'));
    assert.equal(pairCalls.length, 4, '400 claims split into 4 batches of <= floor(50000 / 400) = 125 seeds');
    assert.deepEqual(pairCalls.map((c) => c.vars.seeds.length), [125, 125, 125, 25]);
    assert.ok(pairCalls.every((c) => c.vars.candidates.length === 400), 'every batch passes all 400 candidates');
    assert.equal(p.eligible, 400);
    assert.equal(p.embedded, 399);
    assert.deepEqual(p.unembedded, ['s-399']);
    assert.deepEqual(p.unassigned, ['s-399']);
    assert.equal(p.neighborhoods.length, 14);
    assert.equal(p.neighborhoods.reduce((a, n) => a + n.members.length, 0), 399);
    for (const n of p.neighborhoods) {
      const topics = new Set(n.members.map((id) => claims.find((c) => c.kbId === id).topic));
      assert.equal(topics.size, 1, `${n.title} holds one topic`);
    }
    assert.deepEqual(p.vectors, { provider: 'fake', model: 'fake-embed', dimensions: 16 });

    // Reject if batches disagree on embedding model metadata.
    let batchNum = 0;
    const mixedGql = async (q, vars) => {
      const res = await gql(q, vars);
      if (q.includes('similarNodes') && ++batchNum === 2) res.s = { ...res.s, model: 'other-embed' };
      return res;
    };
    await assert.rejects(proposeSplit(root, mixedGql, { concept: BIG }), /disagree on model/);

    // Concepts above SPLIT_MAX (600) still hard-error before querying similarNodes.
    const tooMany = Array.from({ length: core.SPLIT_MAX + 1 }, (_, i) => claim(`m-${String(i).padStart(3, '0')}`, { memberConcepts: [{ path: BIG }] }));
    const over = fixture(root, tooMany, { concepts: [BIG] });
    await assert.rejects(proposeSplit(root, over.gql, { concept: BIG }), new RegExp(`handles at most ${core.SPLIT_MAX}`));
    assert.equal(over.calls.filter((q) => q.includes('similarNodes')).length, 0);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

// ---------------------------------------------------------------- model calls

test('model caller batches Jev, caches by content, tracks spend and stops at the budget', async () => {
  const dir = mkdtempSync(join(tmpdir(), 'kb-model-cache-'));
  try {
    const items = Array.from({ length: 250 }, (_, i) => ({ id: `i${i}`, state: { i }, questions: { q: { type: 'noul', instructions: 'q?' } } }));
    const a = fakeCaller({ cacheDir: dir, answer: (it) => ({ q: { noul: 0.5 } }) });
    const out = await a.caller.evaluate({ stage: 's', items });
    assert.equal(out.size, 250);
    assert.deepEqual(a.log.evaluate.map((r) => r.items.length), [100, 100, 50]);
    assert.equal(a.log.evaluate[0].items[0].model, 'jev-latest');
    assert.equal(a.caller.spend().jevTokens, 250000);
    const b = fakeCaller({ cacheDir: dir, answer: () => { throw new Error('cached'); } });
    assert.equal((await b.caller.evaluate({ stage: 's', items })).size, 250);
    assert.equal(b.log.evaluate.length, 0);
    assert.equal(b.caller.spend().cached, 250);

    const g = fakeCaller({ cacheDir: dir, write: () => ({ title: 'T' }), budgetUsd: 0.025 });
    const r1 = await g.caller.generate({ stage: 'n', prompt: 'p1', schema: { type: 'object' } });
    assert.deepEqual([r1.output, r1.cached], [{ title: 'T' }, false]);
    assert.equal(r1.usd, (2000 * 2 + 300 * 10) / 1e6);
    assert.equal((await g.caller.generate({ stage: 'n', prompt: 'p1', schema: { type: 'object' } })).cached, true);
    // S8: remaining budget ($0.018) is below the conservative pre-call reserve (~$0.0206), so p2 is blocked before overspending.
    await assert.rejects(g.caller.generate({ stage: 'n', prompt: 'p2' }), BudgetExceeded);
    assert.ok(g.caller.spend().usd <= 0.025);
    assert.deepEqual(Object.keys(g.caller.spend()).sort(), ['cached', 'calls', 'jevTokens', 'llmInputTokens', 'llmOutputTokens', 'usd']);

    // S8: tight $0.005 cap blocks a generate call that could spend $0.0078 before invoking the client.
    const tight = fakeCaller({ write: () => ({ title: 'T' }), budgetUsd: 0.005 });
    await assert.rejects(tight.caller.generate({ stage: 'n', prompt: 'p1' }), BudgetExceeded);
    assert.equal(tight.log.generate.length, 0);
    assert.equal(tight.caller.spend().usd, 0);

    // S17: nonfinite, negative, and empty budgets are rejected; numeric 0 is preserved.
    assert.throws(() => fakeCaller({ budgetUsd: Number('0.05usd') }), RangeError);
    assert.throws(() => fakeCaller({ budgetUsd: -1 }), RangeError);
    assert.throws(() => fakeCaller({ budgetUsd: Infinity }), RangeError);
    assert.throws(() => parseBudget('', null), RangeError);
    assert.throws(() => parseBudget('0.05usd', null), RangeError);
    assert.equal(parseBudget(0, null), 0);
    assert.equal(parseBudget('0', 0.5), 0);
    assert.equal(parseBudget(undefined, 0.5), 0.5);

    const codex = fakeCaller({ write: () => ({ title: 'T', note: null }) });
    const schema = { type: 'object', properties: { title: { type: 'string' }, note: { type: 'string' } }, required: ['title'] };
    const r = await codex.caller.generate({ stage: 'c', provider: 'codex', model: 'gpt-6.1-sol', prompt: 'p', schema });
    assert.deepEqual(r.output, { title: 'T' }, 'nulls dropped');
    assert.deepEqual(codex.log.generate[0].schema, strictSchema(schema));
    assert.deepEqual(codex.log.generate[0].schema.properties.note.type, ['string', 'null']);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test('setFrontmatter replaces block lists and scalars in place', () => {
  const text = '---\nid: x\nmembers:\n  - "a"\n  - "b"\naudience: client\n---\nbody\n';
  assert.equal(setFrontmatter(text, { members: ['a', 'c'], membershipUpdatedAt: 'T' }), '---\nid: x\nmembers:\n  - "a"\n  - "c"\naudience: client\nmembershipUpdatedAt: "T"\n---\nbody\n');
  assert.equal(setFrontmatter('---\nmembers: ["a"]\n---\n', { members: [] }), '---\nmembers: []\n---\n');
});

test('the CLI prints usage and fails on an unknown command', () => {
  const r = spawnSync(process.execPath, [SCRIPT, 'nope'], { encoding: 'utf8' });
  assert.equal(r.status, 1);
  assert.match(r.stderr, /^usage: neighborhoods\.mjs <propose-split\|attach\|check\|packet\|apply\|verify>/);
});

test('S3: check returns needed:true when a fresh city gains a new unassigned claim without cached rejection', async () => {
  const dir = mkdtempSync(join(tmpdir(), 'kb-nb-s3-'));
  try {
    const gql = async (q) => {
      if (q.includes('n: neighborhood(')) {
        return {
          n: [{ path: 'neighborhoods/clm/a.md', kbId: 'nbhd-a', title: 'A', concept: { path: CLM }, members: ['a-1'], summarizedAt: T0, content: `---\n---\n\n## Summary\n\nOk.\n\n## Findings\n\n- Ok ([[assertions/a-1]]).\n`, findingsSection: { citedAssertions: [{ path: 'assertions/a-1.md' }] } }],
        };
      }
      if (q.includes('c: concept(')) {
        return {
          c: [{
            path: CLM, kbId: 'c-clm', name: 'CLM', linkedAssertions: [],
            linkingAssertions: [
              { path: 'assertions/a-1.md', kbId: 'a-1', nodeId: 'n-1', headline: 'One', kind: 'fact', confidence: 'validated', createdAt: '2026-01-01', updatedAt: '2026-01-01', memberConcepts: [{ path: CLM }], supersededBy: [] },
              { path: 'assertions/a-2.md', kbId: 'a-2', nodeId: 'n-2', headline: 'Two', kind: 'fact', confidence: 'validated', createdAt: '2026-01-01', updatedAt: '2026-01-01', memberConcepts: [{ path: CLM }], supersededBy: [] },
            ],
          }],
        };
      }
      if (q.includes('resolve(ref:')) return { r0: { found: true, path: 'assertions/a-1.md', resolvedType: 'Assertion' } };
      if (q.includes('content')) return { r: [{ path: 'assertions/a-2.md', kbId: 'a-2', headline: 'Two', kind: 'fact', confidence: 'validated', content: '---\n---\nBody two.\n' }] };
      throw new Error(`unexpected ${q.slice(0, 60)}`);
    };
    const r = await check(gql, { stateRoot: dir });
    assert.equal(r.needed, true);
    assert.match(r.summary, /1 unassigned claim to attach/);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test('S4/S12: attach filters compatible products before ranking and skips vault-wide ambiguous kbIds', async () => {
  const dir = mkdtempSync(join(tmpdir(), 'kb-nb-s4-'));
  try {
    const gql = async (q, vars) => {
      if (q.includes('n: neighborhood(')) {
        return {
          n: [
            { path: 'neighborhoods/clm/silver.md', kbId: 'nbhd-silver', title: 'Silver', concept: { path: CLM }, products: ['silver'], members: ['a-s1'], summarizedAt: T0, content: '## Summary\n\nS.\n' },
            { path: 'neighborhoods/clm/gold.md', kbId: 'nbhd-gold', title: 'Gold', concept: { path: CLM }, products: ['gold'], members: ['a-g1'], summarizedAt: T0, content: '## Summary\n\nG.\n' },
          ],
        };
      }
      if (q.includes('c: concept(')) {
        return {
          c: [{
            path: CLM, kbId: 'c-clm', name: 'CLM', linkedAssertions: [],
            linkingAssertions: [
              { path: 'assertions/a-s1.md', kbId: 'a-s1', nodeId: 'n-s1', products: ['silver'], memberConcepts: [{ path: CLM }], supersededBy: [] },
              { path: 'assertions/a-g1.md', kbId: 'a-g1', nodeId: 'n-g1', products: ['gold'], memberConcepts: [{ path: CLM }], supersededBy: [] },
              { path: 'assertions/a-gold-new.md', kbId: 'a-gold-new', nodeId: 'n-gold-new', products: ['gold'], memberConcepts: [{ path: CLM }], supersededBy: [] },
              { path: 'assertions/a-dup.md', kbId: 'a-dup', nodeId: 'n-dup', products: ['gold'], memberConcepts: [{ path: CLM }], supersededBy: [] },
            ],
          }],
        };
      }
      if (q.includes('field: "kbId"')) {
        return {
          r: [
            { path: 'assertions/a-gold-new.md', kbId: 'a-gold-new' },
            { path: 'assertions/a-dup.md', kbId: 'a-dup' },
            { path: 'assertions/other-dup.md', kbId: 'a-dup' },
          ],
        };
      }
      if (q.includes('content')) return { r: [{ path: 'assertions/a-gold-new.md', kbId: 'a-gold-new', content: 'gold body' }] };
      if (q.includes('similarNodes')) {
        assert.deepEqual(vars.seeds, ['n-gold-new']);
        return {
          s: {
            matches: [
              { seedNodeId: 'n-gold-new', groupLabel: 'nbhd-silver', score: 0.90, margin: 0.05 },
              { seedNodeId: 'n-gold-new', groupLabel: 'nbhd-gold', score: 0.85, margin: 0.05 },
            ],
            unembeddedCount: 0, unembeddedNodeIds: [], truncated: false,
          },
        };
      }
      throw new Error(`unexpected ${q.slice(0, 60)}`);
    };
    const r = await attach(dir, gql, { apply: false, stateRoot: dir });
    assert.deepEqual(r.concepts[0].ambiguous, ['a-dup']);
    assert.equal(r.concepts[0].attached.length, 1);
    assert.equal(r.concepts[0].attached[0].kbId, 'a-gold-new');
    assert.equal(r.concepts[0].attached[0].neighborhood, 'neighborhoods/clm/gold.md');
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test('S14: proposeSplit fails closed when Jev coherence or grounding answers are missing', async () => {
  const dir = mkdtempSync(join(tmpdir(), 'kb-nb-s14-'));
  try {
    const claims = Array.from({ length: 4 }, (_, i) => ({
      path: `assertions/a-${i}.md`, kbId: `a-${i}`, nodeId: `n-${i}`, headline: `Claim ${i}`, kind: 'fact', confidence: 'validated',
      createdAt: '2026-01-01', updatedAt: '2026-01-01', memberConcepts: [{ path: CLM }], supersededBy: [],
    }));
    const gql = async (q) => {
      if (q.includes('n: neighborhood(')) return { n: [], c: [{ path: CLM, kbId: 'c-clm', name: 'CLM', linkedAssertions: [], linkingAssertions: claims }] };
      if (q.includes('field: "kbId"')) return { r: claims.map((c) => ({ path: c.path, kbId: c.kbId })) };
      if (q.includes('similarNodes')) {
        const matches = [];
        for (let i = 0; i < claims.length; i++) for (let j = i + 1; j < claims.length; j++) matches.push({ seedNodeId: `n-${i}`, targetNodeId: `n-${j}`, score: 0.9 });
        return { s: { matches, unembeddedCount: 0, unembeddedNodeIds: [], truncated: false } };
      }
      if (q.includes('content')) return { r: claims.map((c) => ({ ...c, content: `---\nid: ${c.kbId}\n---\n${c.headline}\n` })) };
      throw new Error(`unexpected ${q.slice(0, 60)}`);
    };
    // Jev answers coherence for a-0..a-2 only (missing a-3) and omits grounding answer for finding 0.
    const { caller } = fakeCaller({
      jev: true,
      answer: (it) => (it.questions.coherent ? (it.id.endsWith('a-3') ? {} : { coherent: { noul: 0.9 } }) : {}),
      write: () => ({ title: 'T', summary: 'S', findings: ['One [[assertions/a-0]]'] }),
    });
    const r = await proposeSplit(dir, gql, { concept: CLM, force: true, caller });
    assert.ok(!r.neighborhoods.flatMap((n) => n.members).includes('a-3'), 'unanswered coherence fails closed and never joins a neighborhood');
    assert.ok(r.unassigned.includes('a-3'), 'unanswered claim stays unassigned');
    assert.ok(r.neighborhoods.every((n) => n.findings.length === 0 && n.summary === null), 'unanswered grounding fails closed and drops finding');
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test('S1 (R3): attach --apply clears client summary when pruning a newly-restricted member so tainted prose cannot reappear', async () => {
  const dir = mkdtempSync(join(tmpdir(), 'kb-nb-s1r3-'));
  try {
    mkdirSync(join(dir, 'neighborhoods', 'clm'), { recursive: true });
    const nbPath = 'neighborhoods/clm/gold.md';
    writeFileSync(join(dir, nbPath), `---\nid: nbhd-gold\ntitle: "Gold"\nconcept: "[[concepts/clm]]"\nproducts: ["gold"]\nmembers:\n  - "a-g1"\n  - "a-leak"\naudience: client\nsummarizedAt: "${T0}"\n---\n\n## Summary\n\nOld summary mentioning secret.\n\n## Findings\n\n- Old ([[assertions/a-g1]]).\n`);
    const gql = async (q) => {
      if (q.includes('n: neighborhood(')) {
        return {
          n: [{
            path: nbPath, kbId: 'nbhd-gold', title: 'Gold', concept: { path: CLM }, products: ['gold'], audience: 'client',
            members: ['a-g1', 'a-leak'], summarizedAt: T0,
            content: readFileSync(join(dir, nbPath), 'utf8'),
            findingsSection: { citedAssertions: [{ path: 'assertions/a-g1.md' }] },
          }],
        };
      }
      if (q.includes('c: concept(')) {
        return {
          c: [{
            path: CLM, kbId: 'c-clm', name: 'CLM', linkedAssertions: [],
            linkingAssertions: [
              { path: 'assertions/a-g1.md', kbId: 'a-g1', nodeId: 'n-g1', products: ['gold'], createdAt: '2026-01-01', updatedAt: '2026-01-01', memberConcepts: [{ path: CLM }], supersededBy: [] },
              { path: 'assertions/a-leak.md', kbId: 'a-leak', nodeId: 'n-leak', products: ['silver'], sensitivity: 'team-only', createdAt: '2026-01-01', updatedAt: '2026-12-01T00:00:00Z', memberConcepts: [{ path: CLM }], supersededBy: [] },
            ],
          }],
        };
      }
      if (q.includes('resolve(ref:')) return { r0: { found: true, path: 'assertions/a-g1.md', resolvedType: 'Assertion' } };
      if (q.includes('field: "kbId"')) return { r: [{ path: 'assertions/a-leak.md', kbId: 'a-leak' }] };
      if (q.includes('content')) return { r: [{ path: 'assertions/a-leak.md', kbId: 'a-leak', content: 'secret' }] };
      if (q.includes('similarNodes')) return { s: { matches: [{ seedNodeId: 'n-leak', groupLabel: 'nbhd-gold', score: 0.9, margin: null }], unembeddedCount: 0, unembeddedNodeIds: [], truncated: false } };
      throw new Error(`unexpected ${q.slice(0, 60)}`);
    };
    await attach(dir, gql, { apply: true, stateRoot: dir });
    const written = readFileSync(join(dir, nbPath), 'utf8');
    assert.ok(!written.includes('a-leak'), 'pruned restricted member');
    assert.ok(!written.includes('Old summary mentioning secret'), 'cleared tainted summary');
    assert.ok(!written.includes('summarizedAt:'), 'cleared summarizedAt so refresh runs');
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test('Greptile P1: attach --apply refuses to overwrite when on-disk members changed concurrently', async () => {
  const dir = mkdtempSync(join(tmpdir(), 'kb-nb-concurrent-'));
  try {
    mkdirSync(join(dir, 'neighborhoods', 'clm'), { recursive: true });
    const nbPath = 'neighborhoods/clm/one.md';
    const initial = `---\nid: nbhd-one\ntitle: "One"\nconcept: "[[concepts/clm]]"\nmembers:\n  - "a-1"\naudience: client\nsummarizedAt: "${T0}"\n---\n\n## Summary\n\nOk.\n`;
    writeFileSync(join(dir, nbPath), initial);
    const gql = async (q) => {
      if (q.includes('n: neighborhood(')) {
        return { n: [{ path: nbPath, kbId: 'nbhd-one', title: 'One', concept: { path: CLM }, audience: 'client', members: ['a-1'], summarizedAt: T0, content: initial }] };
      }
      if (q.includes('c: concept(')) {
        return {
          c: [{
            path: CLM, kbId: 'c-clm', name: 'CLM', linkedAssertions: [],
            linkingAssertions: [
              { path: 'assertions/a-1.md', kbId: 'a-1', nodeId: 'n-1', memberConcepts: [{ path: CLM }], supersededBy: [] },
              { path: 'assertions/a-2.md', kbId: 'a-2', nodeId: 'n-2', memberConcepts: [{ path: CLM }], supersededBy: [] },
            ],
          }],
        };
      }
      if (q.includes('field: "kbId"')) return { r: [{ path: 'assertions/a-2.md', kbId: 'a-2' }] };
      if (q.includes('content')) return { r: [{ path: 'assertions/a-2.md', kbId: 'a-2', content: 'body 2' }] };
      if (q.includes('similarNodes')) {
        // Simulate another run or person editing members on disk while queries/model calls were in flight.
        writeFileSync(join(dir, nbPath), initial.replace('  - "a-1"', '  - "a-1"\n  - "a-concurrent"'));
        return { s: { matches: [{ seedNodeId: 'n-2', groupLabel: 'nbhd-one', score: 0.9, margin: null }], unembeddedCount: 0, unembeddedNodeIds: [], truncated: false } };
      }
      throw new Error(`unexpected ${q.slice(0, 60)}`);
    };
    await assert.rejects(() => attach(dir, gql, { apply: true, stateRoot: dir }), /concurrent edit/);
    assert.match(readFileSync(join(dir, nbPath), 'utf8'), /a-concurrent/, 'concurrent member preserved');

    // Greptile R2 P2: YAML comments on members flow lists do not trigger false-positive conflicts.
    const commented = `---\nid: nbhd-one\ntitle: "One"\nconcept: "[[concepts/clm]]"\nmembers: [a-1] # accepted claims\naudience: client\nsummarizedAt: "${T0}"\n---\n\n## Summary\n\nOk.\n`;
    writeFileSync(join(dir, nbPath), commented);
    const gqlCommented = async (q) => {
      if (q.includes('n: neighborhood(')) {
        return { n: [{ path: nbPath, kbId: 'nbhd-one', title: 'One', concept: { path: CLM }, audience: 'client', members: ['a-1'], summarizedAt: T0, content: commented }] };
      }
      if (q.includes('similarNodes')) {
        return { s: { matches: [{ seedNodeId: 'n-2', groupLabel: 'nbhd-one', score: 0.9, margin: null }], unembeddedCount: 0, unembeddedNodeIds: [], truncated: false } };
      }
      return gql(q);
    };
    const res = await attach(dir, gqlCommented, { apply: true, stateRoot: dir });
    assert.deepEqual(res.changed, [nbPath]);
    assert.match(readFileSync(join(dir, nbPath), 'utf8'), /"a-2"/);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test('attach and proposeSplit surface jevUnavailable hint, reason, or check error instead of swallowing it', async () => {
  const root = vault(attachFiles());
  try {
    const hint = 'Rhizome session expired — run `rzm auth login`';
    const hinted = await attach(root, fixture(root, attachClaims(), { groupScore }).gql, {
      caller: fakeCaller({ credential: { configured: false, source: 'none', reason: 'server_signed_out', hint } }).caller,
    });
    assert.equal(hinted.jev, false);
    assert.equal(hinted.jevUnavailable, hint);

    const errored = await attach(root, fixture(root, attachClaims(), { groupScore }).gql, {
      caller: fakeCaller({ credential: () => { throw new Error('evaluate-batch --check-credentials: binary too old'); } }).caller,
    });
    assert.equal(errored.jev, false);
    assert.match(errored.jevUnavailable, /binary too old/);

    const ok = await attach(root, fixture(root, attachClaims(), { groupScore }).gql, {
      caller: fakeCaller({ jev: true, answer: () => ({ belongs_to_neighborhood: { noul: 0.2 } }) }).caller,
    });
    assert.equal(ok.jev, true);
    assert.equal(ok.jevUnavailable, undefined);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }

  const splitRoot = vault();
  try {
    const { claims, vectors } = bigCity();
    const small = claims.slice(0, 20);
    const { gql } = fixture(splitRoot, small, { vectors, concepts: [BIG] });
    const out = join(splitRoot, 'proposal.json');
    const hint = 'No TypeSafe credential configured — run `rzm auth login` or set TYPESAFE_API_KEY';
    const p = await proposeSplit(splitRoot, gql, {
      concept: BIG,
      force: true,
      out,
      caller: fakeCaller({ credential: { configured: false, source: 'none', reason: 'not_configured', hint }, write: splitWriter }).caller,
    });
    assert.equal(p.jev, false);
    assert.equal(p.jevUnavailable, hint);
    assert.match(readFileSync(join(splitRoot, 'proposal.md'), 'utf8'), /Jev unavailable \(No TypeSafe credential configured/);
  } finally {
    rmSync(splitRoot, { recursive: true, force: true });
  }
});

test('propose-split --apply --from writes the saved proposal verbatim at zero model calls and zero clustering', async () => {
  const root = vault();
  try {
    const { claims, vectors } = bigCity();
    const { gql } = fixture(root, claims, { vectors, concepts: [BIG] });
    const { caller } = fakeCaller({
      answer: (it) => (it.questions.coherent ? { coherent: { noul: it.id.endsWith('|s-05') ? 0.2 : 0.95 } } : { grounded: { noul: 0.9 } }),
      write: splitWriter,
    });
    const proposalPath = join(root, 'proposal.json');
    const proposed = await proposeSplit(root, gql, { concept: BIG, caller, out: proposalPath, now: '2026-12-05T00:00:00Z' });
    assert.equal(existsSync(join(root, 'neighborhoods')), false);

    // Apply from file with no --concept (inherits proposal.concept), a caller that blows up on any model call, and assert no similarNodes calls.
    const explodingCaller = {
      checkJevCredentials: async () => { throw new Error('must not check Jev'); },
      evaluate: async () => { throw new Error('must not call Jev'); },
      generate: async () => { throw new Error('must not call LLM'); },
      spend: () => { throw new Error('must not read caller spend'); },
    };
    const live = fixture(root, claims, { vectors, concepts: [BIG] });
    const applied = await proposeSplit(root, live.gql, { apply: true, from: proposalPath, caller: explodingCaller, now: '2026-12-06T00:00:00Z' });
    assert.equal(applied.applied, true);
    assert.equal(applied.concept, BIG);
    assert.deepEqual(applied.spend, { usd: 0, jevTokens: 0, llmInputTokens: 0, llmOutputTokens: 0, calls: 0, cached: 0 });
    assert.ok(!live.calls.some((q) => q.includes('similarNodes')), 'apply-from never fetches vectors or clusters');
    for (const n of proposed.neighborhoods) {
      const text = readFileSync(join(root, n.path), 'utf8');
      const fm = frontmatter(text);
      assert.equal(fm.id, n.id);
      assert.equal(fm.title, n.title);
      assert.equal(fm.concept, '[[concepts/big]]');
      assert.deepEqual(fm.members, n.members);
      assert.equal(fm.audience, 'client');
      // Stamped at proposal time, so edits or restrictions after review read as stale, not fresh.
      assert.equal(fm.summarizedAt, '2026-12-05T00:00:00Z');
      assert.equal(fm.membershipUpdatedAt, '2026-12-05T00:00:00Z');
      assert.match(text, /## Summary\n\nA grounded summary\./);
      for (const f of n.findings) assert.ok(text.includes(`- ${f}`), `finding ${f} written verbatim`);
    }
    const v = await verify(fixture(root, claims, { vectors, concepts: [BIG] }).gql, { full: true });
    assert.equal(v.ok, true, JSON.stringify(v.errors));
    assert.equal(v.neighborhoods.length, proposed.neighborhoods.length);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('propose-split --apply --from refuses on stale members or multi-conflict drift and writes nothing', async () => {
  const root = vault();
  try {
    const { claims, vectors } = bigCity();
    const { gql } = fixture(root, claims, { vectors, concepts: [BIG] });
    const { caller } = fakeCaller({
      answer: () => ({ coherent: { noul: 0.95 }, grounded: { noul: 0.9 } }),
      write: splitWriter,
    });
    const proposalPath = join(root, 'proposal.json');
    const proposed = await proposeSplit(root, gql, { concept: BIG, caller, out: proposalPath });

    // --from without --apply is refused.
    await assert.rejects(proposeSplit(root, gql, { from: proposalPath }), /--from requires --apply/);

    // Stale (withdrawn) member refuses and writes nothing.
    const staleMember = proposed.neighborhoods[0].members[0];
    const withWithdrawn = claims.map((c) => (c.kbId === staleMember ? { ...c, withdrawnAt: '2026-12-01' } : c));
    await assert.rejects(
      proposeSplit(root, fixture(root, withWithdrawn, { vectors, concepts: [BIG] }).gql, { concept: BIG, apply: true, from: proposalPath }),
      new RegExp(`member ${staleMember} is not an eligible unassigned claim`),
    );
    assert.equal(existsSync(join(root, 'neighborhoods')), false, 'no files written on stale member');

    // Multiple conflicts (concept mismatch, conceptId mismatch, tampered neighborhood id, existing target file) reported in one error, writing nothing.
    const tamperedPath = join(root, 'tampered.json');
    const tampered = structuredClone(proposed);
    tampered.conceptId = 'concepts/wrong-id';
    tampered.neighborhoods[1].id = 'nbhd-000000000000';
    writeFileSync(tamperedPath, JSON.stringify(tampered));
    const existingTarget = join(root, proposed.neighborhoods[0].path);
    const existingBody = noteFile({ id: 'nbhd-existing', title: 'Existing', concept: 'concepts/other', members: ['x-1'] });
    mkdirSync(dirname(existingTarget), { recursive: true });
    writeFileSync(existingTarget, existingBody);
    let errMsg = '';
    try {
      await proposeSplit(root, fixture(root, claims, { vectors, concepts: [BIG, CLM] }).gql, { concept: CLM, apply: true, from: tamperedPath });
    } catch (err) {
      errMsg = err.message;
    }
    assert.match(errMsg, /concept mismatch/);
    assert.match(errMsg, /conceptId mismatch/);
    assert.match(errMsg, /target file already exists/);
    assert.match(errMsg, /not an eligible unassigned claim/);
    assert.equal(readFileSync(existingTarget, 'utf8'), existingBody, 'existing file untouched');
    assert.equal(existsSync(join(root, proposed.neighborhoods[1].path)), false, 'no other target file written');

    // Already-split concept is refused and writes nothing.
    rmSync(join(root, 'neighborhoods'), { recursive: true, force: true });
    const splitNote = join(root, 'neighborhoods/big/already.md');
    mkdirSync(dirname(splitNote), { recursive: true });
    writeFileSync(splitNote, noteFile({ id: 'nbhd-already', title: 'Already', concept: 'concepts/big', members: ['s-00'] }));
    await assert.rejects(
      proposeSplit(root, gql, { concept: BIG, apply: true, from: proposalPath }),
      /already has 1 neighborhood/,
    );
    assert.equal(existsSync(join(root, proposed.neighborhoods[0].path)), false);

    // Recomputed neighborhood id mismatch alone (with matching concept and live eligible members) is refused.
    const badIdPath = join(root, 'bad-id.json');
    const badId = structuredClone(proposed);
    badId.neighborhoods[1].id = 'nbhd-deadbeefcafe';
    writeFileSync(badIdPath, JSON.stringify(badId));
    rmSync(join(root, 'neighborhoods'), { recursive: true, force: true });
    await assert.rejects(
      proposeSplit(root, gql, { concept: BIG, apply: true, from: badIdPath }),
      /neighborhood id mismatch/,
    );
    assert.equal(existsSync(join(root, 'neighborhoods')), false);

    // A bad path or an unrenderable later neighborhood refuses before the first write.
    const badShapePath = join(root, 'bad-shape.json');
    const badShape = structuredClone(proposed);
    badShape.neighborhoods[0].path = 'neighborhoods/big/../../escape.md';
    badShape.neighborhoods[1].findings = 5;
    writeFileSync(badShapePath, JSON.stringify(badShape));
    let shapeErr = '';
    try { await proposeSplit(root, gql, { concept: BIG, apply: true, from: badShapePath }); } catch (err) { shapeErr = err.message; }
    assert.match(shapeErr, /path must be neighborhoods\/big\/<slug>\.md/);
    assert.match(shapeErr, /is not a function|not iterable|map/);
    assert.equal(existsSync(join(root, 'neighborhoods')), false);
    assert.equal(existsSync(join(root, '..', 'escape.md')), false);

    // A member restricted after review (updatedAt unchanged) is refused before writing.
    const victim = proposed.neighborhoods[0].members.find((m) => !proposed.neighborhoods[0].restrictedMembers.includes(m));
    const restrictedLater = claims.map((c) => (c.kbId === victim ? { ...c, sensitivity: 'team-only' } : c));
    await assert.rejects(
      proposeSplit(root, fixture(root, restrictedLater, { vectors, concepts: [BIG] }).gql, { concept: BIG, apply: true, from: proposalPath }),
      new RegExp(`member ${victim} became restricted after review`),
    );
    assert.equal(existsSync(join(root, 'neighborhoods')), false);

    // A member edited after review is refused before writing.
    const edited = claims.map((c) => (c.kbId === victim ? { ...c, content: `${c.content}Sensitive prose removed.\n` } : c));
    await assert.rejects(
      proposeSplit(root, fixture(root, edited, { vectors, concepts: [BIG] }).gql, { concept: BIG, apply: true, from: proposalPath }),
      new RegExp(`member ${victim} was edited or moved after review`),
    );
    assert.equal(existsSync(join(root, 'neighborhoods')), false);

    // A member moved after review (same kbId and content) is refused: saved findings cite its old path.
    const moved = claims.map((c) => (c.kbId === victim ? { ...c, path: c.path.replace(/\.md$/, '-moved.md') } : c));
    await assert.rejects(
      proposeSplit(root, fixture(root, moved, { vectors, concepts: [BIG] }).gql, { concept: BIG, apply: true, from: proposalPath }),
      new RegExp(`member ${victim} was edited or moved after review`),
    );
    assert.equal(existsSync(join(root, 'neighborhoods')), false);

    // A proposal without proposedAt and --out alongside --from are refused.
    const oldPath = join(root, 'old.json');
    const old = structuredClone(proposed);
    delete old.proposedAt;
    writeFileSync(oldPath, JSON.stringify(old));
    await assert.rejects(proposeSplit(root, gql, { concept: BIG, apply: true, from: oldPath }), /no proposedAt/);
    await assert.rejects(proposeSplit(root, gql, { concept: BIG, apply: true, from: proposalPath, out: join(root, 'o.json') }), /--out is not used with --from/);
    assert.equal(existsSync(join(root, 'neighborhoods')), false);

    // Array file rejected by --from.
    const arrayPath = join(root, 'array.json');
    writeFileSync(arrayPath, JSON.stringify([proposed]));
    await assert.rejects(proposeSplit(root, gql, { apply: true, from: arrayPath }), /single concept only/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('CLI plain propose-split --apply without --from prints a stderr warning recommending --out and --apply --from', { skip: process.platform === 'win32' && 'needs executable fake rzm' }, () => {
  const dir = mkdtempSync(join(tmpdir(), 'kb-nbhd-warn-'));
  try {
    const fake = join(dir, 'rzm');
    // Return a concept with too few claims so propose-split exits fast right after emitting the warning.
    writeFileSync(fake, `#!${process.execPath}\nprocess.stdout.write(JSON.stringify({ data: { n: [], c: [{ path: 'concepts/big.md', kbId: 'c-big', name: 'BIG', linkedAssertions: [], linkingAssertions: [] }] } }));\n`);
    chmodSync(fake, 0o755);
    const r = spawnSync(process.execPath, [SCRIPT, 'propose-split', '--concept', BIG, '--apply'], {
      cwd: dir,
      env: { ...process.env, RZM: fake },
      encoding: 'utf8',
    });
    assert.match(r.stderr, /warning: propose-split --apply without --from re-proposes against the live index/);
    assert.match(r.stderr, /--out <file> then --apply --from <file>/);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test('makeModelCaller emits progress lines after paid Jev batches and paid/cached generate calls only when enabled', async () => {
  const dir = mkdtempSync(join(tmpdir(), 'kb-model-progress-'));
  try {
    const lines = [];
    const items = Array.from({ length: 150 }, (_, i) => ({ id: `i${i}`, state: { i }, questions: { q: { type: 'noul', instructions: 'q?' } } }));
    const { caller } = fakeCaller({
      cacheDir: dir,
      answer: () => ({ q: { noul: 0.5 } }),
      write: () => ({ title: 'T' }),
      progress: (line) => lines.push(line),
    });
    await caller.evaluate({ stage: 'split-coherence', items });
    // Second evaluate hits cache completely and emits no paid Jev batch lines.
    await caller.evaluate({ stage: 'split-coherence', items });
    await caller.generate({ stage: 'split-name', prompt: 'p1' });
    await caller.generate({ stage: 'split-name', prompt: 'p1' });

    assert.equal(lines.length, 4);
    assert.match(lines[0], /^\[split-coherence\] jev batch 1 \(100 items\), 1 calls, 0 cached, \$\d+\.\d{4}$/);
    assert.match(lines[1], /^\[split-coherence\] jev batch 2 \(50 items\), 2 calls, 0 cached, \$\d+\.\d{4}$/);
    assert.match(lines[2], /^\[split-name\] generate claude-sonnet-5-5, 3 calls, 150 cached, \$\d+\.\d{4}$/);
    assert.match(lines[3], /^\[split-name\] generate claude-sonnet-5-5 \(cached\), 3 calls, 151 cached, \$\d+\.\d{4}$/);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test('CLI propose-split handles multiple --concept flags sequentially, preserves single-concept shape, emits stderr progress, and rejects multiple --concept with --from', { skip: process.platform === 'win32' && 'needs executable fake rzm' }, () => {
  const dir = mkdtempSync(join(tmpdir(), 'kb-nbhd-multi-'));
  try {
    const fake = join(dir, 'rzm');
    writeFileSync(fake, `#!${process.execPath}
const fs = require('node:fs');
const args = process.argv.slice(2);
const readStdin = () => fs.readFileSync(0, 'utf8');
if (args[0] === 'agent' && args[1] === 'evaluate-batch' && args.includes('--check-credentials')) {
  process.stdout.write(JSON.stringify({ configured: true, source: 'direct' }));
  process.exit(0);
}
if (args[0] === 'agent' && args[1] === 'evaluate-batch') {
  const req = JSON.parse(readStdin());
  const items = req.items.map((it) => ({
    id: it.id,
    status: 'succeeded',
    response: { answers: it.questions.coherent ? { coherent: { noul: 0.9 } } : { grounded: { noul: 0.9 } } },
  }));
  process.stdout.write(JSON.stringify({ items, usage: { input_tokens: 500, output_tokens: 0 } }));
  process.exit(0);
}
if (args[0] === 'agent' && args[1] === 'generate') {
  const prompt = readStdin();
  const link = (/^### (\\[\\[[^\\]]+\\]\\])/m.exec(prompt) || [])[1] || '[[assertions/a-0]]';
  const slug = link.replace(/\\W+/g, ' ').trim().split(' ').pop();
  process.stdout.write(JSON.stringify({
    output: { title: 'Quarter ' + slug, summary: 'Grounded summary.', findings: ['Supported claim ' + link + '.'] },
    model: 'claude-sonnet-5-5',
    usage: { inputTokens: 1000, outputTokens: 200 },
  }));
  process.exit(0);
}
if (args[0] === 'ontology' && args[1] === 'query') {
  const q = args[args.indexOf('--query') + 1];
  const vIdx = args.indexOf('--variables-json');
  const vars = vIdx >= 0 ? JSON.parse(args[vIdx + 1]) : {};
  const mkClaims = (prefix, conceptPath) => [0, 1, 2, 3].map((i) => ({
    path: 'assertions/' + prefix + '-' + i + '.md',
    kbId: prefix + '-' + i,
    nodeId: 'n-' + prefix + '-' + i,
    headline: 'Claim ' + prefix + '-' + i,
    kind: 'fact',
    confidence: 'validated',
    createdAt: '2026-10-0' + (i + 1) + 'T00:00:00Z',
    updatedAt: '2026-10-0' + (i + 1) + 'T00:00:00Z',
    memberConcepts: [{ path: conceptPath }],
    supersededBy: [],
    content: '---\\nid: ' + prefix + '-' + i + '\\n---\\n\\nBody of ' + prefix + '-' + i + '.\\n',
  }));
  const all = [...mkClaims('alpha', 'concepts/alpha.md'), ...mkClaims('beta', 'concepts/beta.md')];
  if (q.includes('similarNodes')) {
    const seeds = vars.seeds || [];
    const matches = [];
    for (let i = 0; i < seeds.length; i++) {
      for (let j = i + 1; j < seeds.length; j++) {
        matches.push({ seedNodeId: seeds[i], targetNodeId: seeds[j], score: i % 2 === j % 2 ? 0.95 : 0.1 });
      }
    }
    process.stdout.write(JSON.stringify({ data: { s: { matches, unembeddedCount: 0, unembeddedNodeIds: [], truncated: false, provider: 'fake', model: 'fake', dimensions: 8 } } }));
    process.exit(0);
  }
  if (q.includes('n: neighborhood(filters:')) {
    const at = /value: "([^"]+)"/.exec(q)[1];
    const name = at.includes('alpha') ? 'Alpha' : 'Beta';
    process.stdout.write(JSON.stringify({ data: { n: [], c: [{ path: at, kbId: null, name, linkedAssertions: [], linkingAssertions: all.filter((c) => c.memberConcepts[0].path === at) }] } }));
    process.exit(0);
  }
  if (q.includes('field: "kbId"')) {
    const vals = JSON.parse(/values: (\\[[^\\]]*\\])/.exec(q)[1]);
    process.stdout.write(JSON.stringify({ data: { r: all.filter((c) => vals.includes(c.kbId)).map((c) => ({ path: c.path, kbId: c.kbId })) } }));
    process.exit(0);
  }
  if (q.includes('field: "path"')) {
    const vals = JSON.parse(/values: (\\[[^\\]]*\\])/.exec(q)[1]);
    process.stdout.write(JSON.stringify({ data: { r: all.filter((c) => vals.includes(c.path)) } }));
    process.exit(0);
  }
}
process.stderr.write('unexpected args: ' + JSON.stringify(args));
process.exit(1);
`);
    chmodSync(fake, 0o755);

    // 1. Single --concept keeps single-object JSON shape and logs progress to stderr only.
    const one = spawnSync(process.execPath, [SCRIPT, 'propose-split', '--concept', 'concepts/alpha.md', '--force'], {
      cwd: dir, env: { ...process.env, RZM: fake }, encoding: 'utf8',
    });
    assert.equal(one.status, 0, one.stderr);
    const oneJson = JSON.parse(one.stdout);
    assert.equal(Array.isArray(oneJson), false);
    assert.equal(oneJson.concept, 'concepts/alpha.md');
    assert.match(one.stderr, new RegExp(`using rzm: ${fake.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}`));
    assert.match(one.stderr, /\[split-coherence\] jev batch 1/);
    assert.match(one.stderr, /\[split-name\] generate claude-sonnet-5-5/);

    // 2. Multiple --concept flags process sequentially and output a JSON array, writing both to --out.
    const outFile = join(dir, 'batch.json');
    const multi = spawnSync(process.execPath, [SCRIPT, 'propose-split', '--concept', 'concepts/alpha.md', '--concept', 'concepts/beta.md', '--force', '--out', outFile], {
      cwd: dir, env: { ...process.env, RZM: fake }, encoding: 'utf8',
    });
    assert.equal(multi.status, 0, multi.stderr);
    const multiJson = JSON.parse(multi.stdout);
    assert.equal(Array.isArray(multiJson), true);
    assert.deepEqual(multiJson.map((p) => p.concept), ['concepts/alpha.md', 'concepts/beta.md']);
    assert.deepEqual(JSON.parse(readFileSync(outFile, 'utf8')).map((p) => p.concept), ['concepts/alpha.md', 'concepts/beta.md']);
    const md = readFileSync(join(dir, 'batch.md'), 'utf8');
    assert.match(md, /# Neighborhood proposal: concepts\/alpha\.md/);
    assert.match(md, /# Neighborhood proposal: concepts\/beta\.md/);

    // 3. --from with multiple --concept flags is rejected.
    const bad = spawnSync(process.execPath, [SCRIPT, 'propose-split', '--apply', '--from', outFile, '--concept', 'concepts/alpha.md', '--concept', 'concepts/beta.md'], {
      cwd: dir, env: { ...process.env, RZM: fake }, encoding: 'utf8',
    });
    assert.equal(bad.status, 1);
    assert.match(bad.stderr, /--from applies to a single concept only/);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test('proposeSplit records unnamed, summary-withheld, and no-visible-claims warnings in JSON and proposalMarkdown', async () => {
  const root = vault();
  try {
    const { claims, vectors } = bigCity();
    // Make topic 0 entirely team-only (no visible claims).
    const mixed = claims.map((c) => (c.topic === 0 ? { ...c, sensitivity: 'team-only' } : c));
    const { gql } = fixture(root, mixed, { vectors, concepts: [BIG] });
    let call = 0;
    const { caller } = fakeCaller({
      jev: false,
      write: (prompt) => {
        call++;
        if (call === 1) return { title: '', summary: 'Valid summary.', findings: [`Valid ${/### (\[\[[^\]]+\]\])/.exec(prompt)[1]}.`] };
        if (call === 2) return { title: 'Grounded Drop', summary: 'Will be withheld.', findings: ['Bad [[assertions/nonexistent]].'] };
        return splitWriter(prompt);
      },
    });
    const out = join(root, 'warn-proposal.json');
    const p = await proposeSplit(root, gql, { concept: BIG, caller, out });
    const allWarnings = p.neighborhoods.flatMap((n) => n.warnings);
    assert.equal(p.warningCount, allWarnings.length);
    assert.ok(p.warningCount >= 4, `expected warnings, got ${JSON.stringify(p.neighborhoods.map((n) => n.warnings))}`);
    const restrictedOnly = p.neighborhoods.find((n) => n.restricted === n.members.length);
    assert.deepEqual(restrictedOnly.warnings, ['no-visible-claims', 'unnamed']);
    const fallbackNamed = p.neighborhoods.find((n) => n.summary === 'Valid summary.');
    assert.deepEqual(fallbackNamed.warnings, ['unnamed']);
    const withheld = p.neighborhoods.find((n) => n.title === 'Grounded Drop');
    assert.equal(withheld.summary, null);
    assert.deepEqual(withheld.warnings, ['summary-withheld']);
    const clean = p.neighborhoods.find((n) => n.warnings.length === 0);
    assert.ok(clean, 'clean neighborhood has empty warnings array');

    const md = readFileSync(join(root, 'warn-proposal.md'), 'utf8');
    assert.match(md, new RegExp(`${p.warningCount} warnings\\.`));
    assert.match(md, /Warnings: no-visible-claims, unnamed/);
    assert.match(md, /Warnings: summary-withheld/);
    assert.match(md, /Warnings: unnamed/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});
