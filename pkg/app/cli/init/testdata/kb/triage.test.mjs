import { test } from 'node:test';
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { chmodSync, mkdirSync, mkdtempSync, realpathSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import * as core from '../../templates/starters/kb/module/scripts/lib/triage-core.mjs';
import { assertSafeOutPath, runHygiene, runUnfiled } from '../../templates/starters/kb/module/scripts/triage.mjs';

const SCRIPT = fileURLToPath(new URL('../../templates/starters/kb/module/scripts/triage.mjs', import.meta.url));

// ---- A fake index: rows by type, stored vectors, and a similarNodes engine that enforces US1's bounds.

const unit = (v) => { const n = Math.hypot(...v); return n ? v.map((x) => x / n) : v; };
const dot = (a, b) => a.reduce((s, x, i) => s + x * (b[i] ?? 0), 0);
const one = (i, n = 600) => Array.from({ length: n }, (_, k) => (k === i ? 1 : 0));

function claim(slug, fields = {}) {
  return { nodeId: `n-${slug}`, path: `assertions/${slug}.md`, kbId: `a-${slug}`, headline: slug, kind: 'fact', memberConcepts: [], supersededBy: [], content: `---\nid: a-${slug}\n---\n\n${fields.headline ?? slug}\n`, ...fields };
}

function world({ assertions, concepts, areas = [], vectors, cosines = {} }) {
  const calls = { similar: [], queries: [] };
  const byPath = new Map(assertions.map((a) => [a.path, a]));
  const cos = (a, b) => cosines[core.pairId(a, b)] ?? (vectors[a] && vectors[b] ? dot(unit(vectors[a]), unit(vectors[b])) : null);
  const engine = (v) => {
    const groups = v.groups ?? null;
    const seeds = v.seedNodeIds;
    const nodes = new Set([...seeds, ...(v.candidateNodeIds ?? []), ...(groups ?? []).flatMap((g) => [...g.memberNodeIds, ...(g.anchorNodeId ? [g.anchorNodeId] : [])])]);
    if (nodes.size > core.BOUNDS.nodes) throw new Error(`similarNodes: ${nodes.size} nodes over cap`);
    if (seeds.length > core.BOUNDS.seeds) throw new Error('similarNodes: seeds over cap');
    if (groups && groups.length > core.BOUNDS.groups) throw new Error(`similarNodes: ${groups.length} groups over cap`);
    if (groups && groups.reduce((n, g) => n + g.memberNodeIds.length, 0) > core.BOUNDS.memberRefs) throw new Error('similarNodes: member refs over cap');
    if (seeds.length * (groups?.length ?? v.candidateNodeIds?.length ?? seeds.length) > core.BOUNDS.dots) throw new Error('similarNodes: dot products over cap');
    if ((v.first ?? 2000) > core.BOUNDS.first) throw new Error('similarNodes: first over cap');
    if (groups && v.candidateNodeIds) throw new Error('similarNodes: groups and candidateNodeIds are exclusive');
    const unembedded = [...nodes].filter((n) => !vectors[n]);
    const matches = [];
    for (const s of seeds) {
      if (!vectors[s]) continue;
      let scored;
      if (groups) {
        scored = groups.map((g) => {
          const mem = g.memberNodeIds.filter((m) => vectors[m]).map((m) => unit(vectors[m]));
          const anchor = g.anchorNodeId && vectors[g.anchorNodeId] ? unit(vectors[g.anchorNodeId]) : null;
          const mean = mem.length ? unit(mem[0].map((_, i) => mem.reduce((t, x) => t + (x[i] ?? 0), 0))) : null;
          const w = g.anchorWeight ?? 0;
          const c = !mean ? anchor : anchor && w > 0 ? unit(mean.map((x, i) => w * (anchor[i] ?? 0) + (1 - w) * x)) : mean;
          return c ? { seedNodeId: s, targetNodeId: null, groupLabel: g.label, score: dot(unit(vectors[s]), c) } : null;
        }).filter(Boolean);
      } else {
        scored = (v.candidateNodeIds ?? seeds).filter((t) => t !== s && vectors[t]).map((t) => ({ seedNodeId: s, targetNodeId: t, groupLabel: null, score: cos(s, t) }));
      }
      scored = scored.filter((m) => m.score >= (v.minScore ?? -1)).sort((x, y) => y.score - x.score).slice(0, v.topK ?? 10);
      // Per-batch margin, deliberately: the caller must recompute it across batches.
      if (groups) for (const m of scored) m.margin = scored.length > 1 ? scored[0].score - scored[1].score : null;
      matches.push(...scored);
    }
    const first = v.first ?? 2000;
    return { matches: matches.slice(0, first), truncated: matches.length > first, unembeddedCount: unembedded.length, unembeddedNodeIds: unembedded.slice(0, 100), provider: 'fake', model: 'fake-embed', dimensions: 600, seedCount: seeds.length, candidateCount: groups?.length ?? v.candidateNodeIds?.length ?? seeds.length };
  };
  const gql = async (query, variables) => {
    calls.queries.push(query);
    if (query.includes('similarNodes')) {
      calls.similar.push(variables);
      return { similarNodes: engine(variables) };
    }
    const page = /offset: (\d+)/.exec(query);
    if (query.startsWith('{ r: assertion(first:')) return { r: page[1] === '0' ? assertions : [] };
    if (query.startsWith('{ r: concept(first:')) return { r: page[1] === '0' ? concepts : [] };
    if (query.startsWith('{ r: concept(filters:')) {
      const path = JSON.parse(/value: ("(?:[^"\\]|\\.)*")/.exec(query)[1]);
      return { r: concepts.filter(c => c.path === path) };
    }
    if (query.startsWith('{ r: area(')) return { r: areas };
    const values = /values: (\[.*?\])\}\]/.exec(query);
    if (query.startsWith('{ r: assertion(filters:') && values) return { r: JSON.parse(values[1]).map((p) => byPath.get(p)).filter(Boolean) };
    throw new Error(`unexpected query: ${query.slice(0, 80)}`);
  };
  return { gql, calls };
}

function fakeCaller({ configured = true, credential = null, jev = () => ({}), naming = () => ({ clusters: [] }) } = {}) {
  const calls = { evaluate: [], generate: [] };
  return {
    calls,
    checkJevCredentials: async () => credential ?? (configured ? { configured: true } : { configured: false, reason: 'TYPESAFE_API_KEY is not set' }),
    evaluate: async (req) => {
      calls.evaluate.push(req);
      return new Map(req.items.map((i) => [i.id, Object.fromEntries(Object.entries(jev(req.stage, i)).map(([k, v]) => [k, { noul: v }]))]));
    },
    generate: async (req) => {
      calls.generate.push(req);
      return { output: naming(req), usage: { inputTokens: 900, outputTokens: 120 }, usd: 0.004, cached: false };
    },
    spend: () => ({ usd: 0.0123, jevTokens: 4000, llmInputTokens: 900, llmOutputTokens: 120, calls: 4, cached: 0 }),
  };
}

// ---- Unfiled fixture: billing (4 members), ledger (tiny, 1 member), vendor portal (0 members);
// unfiled claims that match, a scheduling-chatter cluster, a durable topic cluster, an odd one,
// and one with no stored vector.

const C = (slug, fields = {}) => ({ nodeId: `n-c-${slug}`, path: `concepts/${slug}.md`, kbId: slug, name: slug, linkedAssertions: [], linkingAssertions: [], aliases: [], ...fields });
const BILL = 'concepts/billing.md';
const LEDGER = 'concepts/ledger.md';
const PORTAL = 'concepts/vendor-portal.md';

function unfiledWorld({ extraConcepts = [] } = {}) {
  const members = ['b1', 'b2', 'b3', 'b4'].map((s) => claim(s, { memberConcepts: [{ path: BILL }] }));
  const ledgerMember = claim('l1', { memberConcepts: [{ path: LEDGER }] });
  const unfiled = [
    claim('u-bill1'), claim('u-bill2'),
    claim('u-ledger', { headline: 'The general ledger closes on the fifth' }),
    claim('u-portal', { headline: 'Suppliers upload invoices through the vendor portal' }),
    ...[1, 2, 3, 4].map((i) => claim(`u-sched${i}`, { headline: `Standup meeting moved to Thursday ${i}` })),
    ...[1, 2, 3, 4, 5].map((i) => claim(`u-topic${i}`, { headline: `Data retention rule ${i}` })),
    claim('u-odd'), claim('u-novec'),
    claim('u-gone', { withdrawnAt: '2026-11-01' }),
  ];
  const concepts = [
    C('ledger', { linkingAssertions: [{ path: ledgerMember.path }] }),
    C('vendor-portal', { name: 'Vendor Portal' }),
    ...extraConcepts,
    C('billing', { linkedAssertions: members.slice(0, 2).map((m) => ({ path: m.path })), linkingAssertions: members.slice(2).map((m) => ({ path: m.path })) }),
  ];
  const vectors = {
    'n-c-billing': one(0), 'n-c-ledger': one(1), 'n-c-vendor-portal': one(2),
    ...Object.fromEntries(members.map((m, i) => [m.nodeId, [1, 0.05 * i]])),
    'n-l1': [0.1, 1],
    'n-u-bill1': [1, 0.1], 'n-u-bill2': [0.95, 0, 0.1],
    'n-u-ledger': [0.5, 0.6],
    'n-u-portal': [0, 0, -0.3, 0, 0, 0, 1],
    ...Object.fromEntries([1, 2, 3, 4].map((i) => [`n-u-sched${i}`, [0, 0, 0, 1, 0, 0.05 * i]])),
    ...Object.fromEntries([1, 2, 3, 4, 5].map((i) => [`n-u-topic${i}`, [0, 0, 0, 0, 1, 0.05 * i]])),
    'n-u-odd': [0.3, 0.3, 0.3, 0.3, 0.3, 0.3],
    'n-a-finance': one(0),
    ...Object.fromEntries(extraConcepts.map((c, i) => [c.nodeId, one(20 + i)])),
  };
  const areas = [{ nodeId: 'n-a-finance', path: 'areas/finance.md', title: 'Finance', kbId: 'area-finance', concepts: [{ path: BILL }] }];
  return { ...world({ assertions: [...members, ledgerMember, ...unfiled], concepts, areas, vectors }), unfiled };
}

const PLACE = { 'assertions/u-bill1.md': [BILL, 0.92], 'assertions/u-bill2.md': [BILL, 0.88], 'assertions/u-ledger.md': [LEDGER, 0.75], 'assertions/u-portal.md': [PORTAL, 0.83] };
const jev = (stage, item) => {
  if (stage === 'triage-concept') {
    const [path, concept] = item.id.split('\u0000');
    return { belongs_to_concept: PLACE[path]?.[0] === concept ? PLACE[path][1] : 0.2 };
  }
  if (stage === 'triage-area') return { belongs_to_area: item.id.startsWith(LEDGER) ? 0.85 : 0.3 };
  if (stage === 'triage-cluster') return { coherent: 0.9, durable: item.state.claims.some((t) => /meeting/i.test(t)) ? 0.2 : 0.9 };
  return {};
};
const naming = (req) => {
  const ids = [...req.prompt.matchAll(/^Cluster (c\d+):/gm)].map((m) => m[1]);
  return { clusters: ids.map((id) => ({ id, proposal: 'concept', name: 'Data retention', description: 'Rules for how long records are kept.', outliers: [] })) };
};

test('unfiled: Stage A/B/C end to end, tiers, tiny-Concept review, ephemeral demotion, one naming call', async () => {
  const w = unfiledWorld();
  const caller = fakeCaller({ jev, naming });
  const r = await runUnfiled({ gql: w.gql, caller });

  // blend_30_70 on every Stage A group, anchored on the Concept note.
  const stageA = w.calls.similar.filter((v) => v.groups?.some((g) => g.label.startsWith('concepts/')));
  assert.ok(stageA.length >= 1);
  for (const v of stageA) for (const g of v.groups) { assert.equal(g.anchorWeight, 0.3); assert.equal(g.anchorNodeId, `n-c-${g.label.slice(9, -3)}`); }

  const byClaim = Object.fromEntries(r.stageA.proposals.map((p) => [p.assertion, p]));
  assert.equal(byClaim['assertions/u-bill1.md'].primary.concept, BILL);
  assert.equal(byClaim['assertions/u-bill1.md'].primary.tier, 'high');
  assert.equal(byClaim['assertions/u-bill1.md'].primary.review, undefined);
  assert.equal(byClaim['assertions/u-ledger.md'].primary.tier, 'medium');
  assert.match(byClaim['assertions/u-ledger.md'].primary.review, /3 or fewer/);
  assert.equal(byClaim['assertions/u-ledger.md'].primary.lexical, true);
  assert.equal(byClaim['assertions/u-portal.md'].primary.concept, PORTAL);
  assert.match(byClaim['assertions/u-portal.md'].primary.review, /3 or fewer/);
  assert.equal(r.stageA.proposals.length, 4);
  // Withdrawn claims are not unfiled work.
  assert.ok(!JSON.stringify(r).includes('u-gone'));

  // Stage B: ledger joins Finance; vendor portal is refused and becomes a new-Area candidate.
  const b = Object.fromEntries(r.stageB.proposals.map((p) => [p.concept, p]));
  assert.equal(b[LEDGER].area, 'areas/finance.md');
  assert.equal(b[PORTAL].area, null);
  assert.equal(b[PORTAL].newArea, true);
  assert.ok(!b[BILL], 'attached Concepts are not re-placed');

  // Stage C: scheduling chatter is ephemeral, the topic cluster is vetted and named.
  const sched = r.stageC.clusters.find((c) => c.members.includes('assertions/u-sched1.md'));
  const topic = r.stageC.clusters.find((c) => c.members.includes('assertions/u-topic1.md'));
  assert.equal(sched.status, 'ephemeral');
  assert.ok(sched.durable < 0.5);
  assert.equal(sched.name, undefined);
  assert.equal(topic.status, 'vetted');
  assert.equal(topic.members.length, 5);
  assert.equal(topic.name, 'Data retention');
  assert.ok(r.stageC.leftover.includes('assertions/u-odd.md'));
  assert.ok(r.stageC.leftover.includes('assertions/u-novec.md'));

  // Exactly one bounded naming call, covering only vetted clusters.
  assert.equal(caller.calls.generate.length, 1);
  const g = caller.calls.generate[0];
  assert.deepEqual([g.provider, g.model, g.effort], ['claude', 'sonnet', 'low']);
  assert.ok(g.schema?.properties?.clusters);
  assert.ok(g.prompt.includes('u-topic1') && !g.prompt.includes('u-sched1'));
  for (const e of caller.calls.evaluate) assert.equal(e.model, 'jev-latest');

  assert.deepEqual(r.coverage, { total: 15, matched: 4, proposedNew: 5, ephemeral: 4, singleton: 2 });
  assert.equal(r.vectors.unembeddedNodeIds.includes('n-u-novec'), true);
  assert.equal(r.spend.usd, 0.0123);
  assert.equal(r.readOnly, true);
  assert.ok(w.calls.queries.every((q) => !/^\s*mutation\b/.test(q)), 'no mutations');

  const md = core.unfiledMarkdown(r);
  assert.match(md, /Matched to existing Concepts: 4 \(26\.7%\)/);
  assert.match(md, /Spend: \$0\.0123/);
  assert.match(md, /Jev tokens: 4000/);
  assert.match(md, /\*\*Data retention\*\*/);
});

test('unfiled: groups past 500 batch across calls, and margin is recomputed across batches', async () => {
  const extra = Array.from({ length: 501 }, (_, i) => C(`syn-${String(i).padStart(3, '0')}`));
  const w = unfiledWorld({ extraConcepts: extra });
  const caller = fakeCaller({ jev, naming });
  const r = await runUnfiled({ gql: w.gql, caller });
  const stageA = w.calls.similar.filter((v) => v.groups?.some((g) => g.label.startsWith('concepts/')));
  assert.ok(stageA.length >= 2, 'Stage A needs at least two group batches');
  assert.ok(stageA.every((v) => v.groups.length <= 500));
  // Billing sits in the last batch, beside zero-score synthetic groups; its batch margin would be
  // its whole score. The merged margin is billing minus the true runner-up from another batch.
  const p = r.stageA.proposals.find((x) => x.assertion === 'assertions/u-bill1.md');
  assert.equal(p.primary.concept, BILL);
  const ledgerScore = dot(unit([1, 0.1]), unit([0.7 * unit([0.1, 1])[0], 0.3 * 1 + 0.7 * unit([0.1, 1])[1]]));
  assert.ok(Math.abs(p.margin - (p.primary.vectorScore - ledgerScore)) < 1e-9, `margin ${p.margin}`);
  // The 0-member Vendor Portal is below 500 zero-score groups by cosine, yet keeps a Jev slot lexically.
  const portal = r.stageA.proposals.find((x) => x.assertion === 'assertions/u-portal.md');
  assert.equal(portal.primary.concept, PORTAL);
  assert.equal(portal.primary.vectorScore, null);
  assert.equal(portal.primary.lexical, true);
});

test('unfiled: without Jev credentials, unscreened shortlists and zero model calls', async () => {
  const w = unfiledWorld();
  const caller = fakeCaller({ configured: false, jev, naming });
  const r = await runUnfiled({ gql: w.gql, caller });
  assert.equal(r.unscreened, true);
  assert.match(r.credential.reason, /TYPESAFE_API_KEY/);
  assert.equal(caller.calls.evaluate.length, 0);
  assert.equal(caller.calls.generate.length, 0);
  assert.equal(r.stageA.proposals.length, 0);
  assert.ok(r.stageA.shortlists.length > 0 && r.stageA.shortlists.every((s) => s.unscreened));
  assert.ok(r.stageB.shortlists.every((s) => s.unscreened));
  assert.ok(r.stageC.clusters.every((c) => c.status === 'unscreened' && !c.name));
  assert.match(core.unfiledMarkdown(r), /\*\*Unscreened\.\*\* Jev is not configured \(TYPESAFE_API_KEY is not set\)/);

  const hint = 'Rhizome session expired — run `rzm auth login`';
  const withHint = await runUnfiled({
    gql: unfiledWorld().gql,
    caller: fakeCaller({ credential: { configured: false, source: 'none', reason: 'server_signed_out', hint }, jev, naming }),
  });
  assert.equal(withHint.credential.reason, hint);
  assert.match(core.unfiledMarkdown(withHint), /Rhizome session expired — run `rzm auth login`/);
});

// ---- Hygiene fixture: one Concept with declarative claims and a question.

const CONCEPT = 'concepts/billing.md';
function hygieneWorld({ second = false } = {}) {
  const m = [{ path: CONCEPT }, ...(second ? [{ path: 'concepts/other.md' }] : [])];
  const rows = [
    claim('h1', { memberConcepts: m, createdAt: '2026-10-01' }),
    claim('h2', { memberConcepts: m, createdAt: '2026-11-01' }),
    claim('h3', { memberConcepts: m, createdAt: '2026-11-02' }),
    claim('h4', { memberConcepts: m, createdAt: '2026-11-03', frontmatterSupersedes: ['a-h1'] }),
    claim('q1', { memberConcepts: m, kind: 'question', createdAt: '2026-09-01' }),
  ];
  const ids = rows.map((r) => ({ path: r.path }));
  const concepts = [C('billing', { linkingAssertions: ids }), ...(second ? [C('other', { linkingAssertions: ids })] : [])];
  const vectors = Object.fromEntries(rows.map((r, i) => [r.nodeId, one(100 + i)]));
  const cosines = {
    [core.pairId('n-h1', 'n-h2')]: 0.85,
    [core.pairId('n-h3', 'n-q1')]: 0.76,
    [core.pairId('n-h3', 'n-h2')]: 0.76,
    [core.pairId('n-h1', 'n-h4')]: 0.9,
  };
  return world({ assertions: rows, concepts, vectors, cosines });
}
const hjev = (stage, item) => (item.state.A.headline === 'h2' && item.state.B.headline === 'h1' ? { redundant: 0.2, supersedes: 0.93, contradicts: 0.1, resolves_question: 0.05 } : { redundant: 0.1, supersedes: 0.1, contradicts: 0.1, resolves_question: 0.9 });

test('hygiene: rejects an unscoped run before reading anything', async () => {
  const w = hygieneWorld();
  await assert.rejects(runHygiene({ gql: w.gql, caller: fakeCaller() }), /explicit scope/);
  assert.equal(w.calls.queries.length, 0);
  const cli = spawnSync(process.execPath, [SCRIPT, 'hygiene'], { encoding: 'utf8' });
  assert.equal(cli.status, 1);
  assert.match(cli.stderr, /explicit scope/);
});

test('single-concept hygiene follows both link directions without enumerating the vault', async () => {
  const rows = [claim('h1'), claim('h2'), claim('other'), claim('old', { status: 'withdrawn' })];
  const concepts = [C('billing', { linkedAssertions: [rows[0], rows[3]], linkingAssertions: [rows[1], rows[0]] })];
  const w = world({ assertions: rows, concepts, vectors: {} });
  await runHygiene({ gql: w.gql, caller: fakeCaller(), scope: { concept: CONCEPT } });
  assert.deepEqual(w.calls.similar[0].candidateNodeIds, ['n-h1', 'n-h2']);
  assert.doesNotMatch(w.calls.queries.join(' '), /(?:assertion|concept)\(first:|other\.md/);
  await assert.rejects(runHygiene({ gql: w.gql, caller: fakeCaller(), scope: { concept: 'missing.md' } }), /no Concept/);
});

test('hygiene: kind-aware floors, settled-edge skip, newer-first direction, prioritized', async () => {
  const w = hygieneWorld();
  const caller = fakeCaller({ jev: hjev });
  const r = await runHygiene({ gql: w.gql, caller, scope: { concept: CONCEPT } });
  assert.ok(w.calls.similar.every((v) => v.minScore === 0.74 && v.candidateNodeIds && !v.groups));
  const got = r.pairs.map((p) => [p.a, p.b]);
  // h1/h2 (0.85, declarative) kept with h2 newer; h3/q1 (0.76) kept by the question floor;
  // h2/h3 (0.76, declarative) dropped; h1/h4 already linked by supersedes.
  assert.deepEqual(got, [['assertions/h2.md', 'assertions/h1.md'], ['assertions/h3.md', 'assertions/q1.md']]);
  assert.equal(r.pairs[0].floor, 0.78);
  assert.equal(r.pairs[1].floor, 0.74);
  assert.deepEqual(r.pairs[0].issues, ['supersedes']);
  assert.deepEqual(r.pairs[1].issues, ['resolves_question']);
  assert.equal(r.belowFloor, 1);
  assert.equal(r.skippedSettled, 1);
  assert.ok(w.calls.queries.every((q) => !/^\s*mutation\b/.test(q)));
  assert.match(core.hygieneMarkdown(r), /\*\*supersedes\*\*: \[\[assertions\/h2\]\] \/ \[\[assertions\/h1\]\]/);
});

test('hygiene: adjudicated pairs are cached by content and not re-asked', async () => {
  const shared = new Map();
  const second = fakeCaller({ jev: hjev });
  await runHygiene({ gql: hygieneWorld().gql, caller: second, scope: { concept: CONCEPT }, pairCache: shared });
  assert.equal(second.calls.evaluate[0].items.length, 2);
  assert.equal(shared.size, 2);
  const third = fakeCaller({ jev: hjev });
  const r = await runHygiene({ gql: hygieneWorld().gql, caller: third, scope: { concept: CONCEPT }, pairCache: shared });
  assert.equal(third.calls.evaluate.length, 0);
  assert.ok(r.pairs.every((p) => p.cached));
  assert.deepEqual(r.pairs[0].issues, ['supersedes']);
});

test('hygiene --by-concept and --since: per-Concept batches, pairs deduplicated across Concepts', async () => {
  const w = hygieneWorld({ second: true });
  const r = await runHygiene({ gql: w.gql, caller: fakeCaller({ jev: hjev }), scope: { byConcept: true } });
  assert.equal(r.pairs.length, 2);
  assert.match(r.scope, /by Concept \(2 Concepts\)/);
  const s = await runHygiene({ gql: hygieneWorld().gql, caller: fakeCaller({ jev: hjev }), scope: { since: '2026-11-02' } });
  assert.deepEqual(s.pairs.map((p) => p.a), ['assertions/h3.md']);
  await assert.rejects(runHygiene({ gql: hygieneWorld().gql, caller: fakeCaller(), scope: { since: 'yesterday' } }), /not an ISO date/);
});

test('hygiene: without Jev credentials, unscreened cosine shortlist and zero model calls', async () => {
  const caller = fakeCaller({ configured: false, jev: hjev });
  const r = await runHygiene({ gql: hygieneWorld().gql, caller, scope: { concept: CONCEPT } });
  assert.equal(caller.calls.evaluate.length + caller.calls.generate.length, 0);
  assert.equal(r.unscreened, true);
  assert.ok(r.pairs.length === 2 && r.pairs.every((p) => p.unscreened && !p.scores));
  assert.equal(r.pairs[0].cosine, 0.85);
  assert.match(core.hygieneMarkdown(r), /Unscreened/);

  const hint = 'Rhizome session expired — run `rzm auth login`';
  const withHint = await runHygiene({
    gql: hygieneWorld().gql,
    caller: fakeCaller({ credential: { configured: false, source: 'none', reason: 'server_signed_out', hint }, jev: hjev }),
    scope: { concept: CONCEPT },
  });
  assert.equal(withHint.credential.reason, hint);
  assert.match(core.hygieneMarkdown(withHint), /Rhizome session expired — run `rzm auth login`/);
});

test('cli: --out into a vault note folder is refused', () => {
  const cli = spawnSync(process.execPath, [SCRIPT, 'hygiene', '--concept', CONCEPT, '--out', 'assertions/report.md'], { encoding: 'utf8' });
  assert.equal(cli.status, 1);
  assert.match(cli.stderr, /read-only/);
});

// ---- Pure core.

test('core: group batches respect every bound and sample a group too large for one call', () => {
  const groups = Array.from({ length: 7 }, (_, i) => ({ label: `g${i}`, memberNodeIds: Array.from({ length: 30 }, (_, k) => `m${i}-${k}`), anchorNodeId: `a${i}` }));
  const bounds = { ...core.BOUNDS, nodes: 100, groups: 3, memberRefs: 70 };
  const batches = core.planGroupBatches(groups, 10, bounds);
  for (const b of batches) {
    assert.ok(b.length <= 3);
    assert.ok(b.reduce((n, g) => n + g.memberNodeIds.length, 0) <= 70);
    assert.ok(new Set(b.flatMap((g) => [...g.memberNodeIds, g.anchorNodeId])).size + 10 <= 100);
  }
  assert.equal(batches.flat().length, 7);
  const [[big]] = core.planGroupBatches([{ label: 'big', memberNodeIds: Array.from({ length: 200 }, (_, k) => `x${String(k).padStart(3, '0')}`) }], 10, bounds);
  assert.equal(big.memberNodeIds.length, 70);
  assert.equal(big.sampled, 200);
  assert.ok(core.planGroupBatches(groups, 10, { ...core.BOUNDS, dots: 20 }).every((b) => b.length <= 2));
});

test('core: merging group matches keeps the best per label, top-K, and a cross-batch margin', () => {
  const merged = core.mergeGroupMatches([
    { matches: [{ seedNodeId: 's', groupLabel: 'A', score: 0.9, margin: 0.5 }, { seedNodeId: 's', groupLabel: 'B', score: 0.4, margin: 0.5 }] },
    { matches: [{ seedNodeId: 's', groupLabel: 'C', score: 0.85, margin: 0.85 }, { seedNodeId: 't', groupLabel: 'C', score: 0.3, margin: null }] },
  ], 2);
  assert.deepEqual(merged.get('s').matches.map((m) => m.label), ['A', 'C']);
  assert.ok(Math.abs(merged.get('s').margin - 0.05) < 1e-12);
  assert.equal(merged.get('t').margin, null);
  assert.equal(merged.get('s').scorable, 3);
  assert.throws(() => core.mergeCoverage([{ model: 'x' }, { model: 'y' }]), /disagree on model/);
});

test('core: lexical boost and reserved slots for tiny Concepts; tiers and review flags', () => {
  const concepts = [
    { path: 'concepts/clm.md', name: 'CLM', aliases: ['contract lifecycle'], memberCount: 2 },
    { path: 'concepts/edcap.md', name: 'EdCap', memberCount: 50 },
    { path: 'concepts/agreement-assembly.md', memberCount: 0 },
  ];
  assert.deepEqual(core.lexicalHits('The Contract Lifecycle tool and EdCap; agreement assembly is manual', concepts).sort(), ['concepts/agreement-assembly.md', 'concepts/clm.md']);
  assert.deepEqual(core.lexicalHits('Unclmbed', concepts), []);
  const ranked = core.rankCandidates([1, 2, 3, 4, 5, 6].map((i) => ({ label: `concepts/v${i}.md`, score: 0.9 - i / 100 })).concat([{ label: 'concepts/clm.md', score: 0.86 }]), ['concepts/clm.md', 'concepts/agreement-assembly.md']);
  assert.equal(ranked.length, 5);
  assert.equal(ranked[0].concept, 'concepts/clm.md');
  assert.equal(ranked[0].score, 0.86 + core.LEXICAL_BOOST);
  assert.deepEqual(ranked.at(-1), { concept: 'concepts/agreement-assembly.md', vectorScore: null, score: null, lexical: true });
  assert.equal(core.tierOf(0.8), 'high');
  assert.equal(core.tierOf(0.7), 'medium');
  assert.equal(core.tierOf(0.69), null);
  const p = core.placement([{ concept: 'concepts/clm.md', jev: 0.72 }, { concept: 'concepts/edcap.md', jev: 0.81 }], (c) => concepts.find((x) => x.path === c).memberCount);
  assert.equal(p.primary.concept, 'concepts/edcap.md');
  assert.equal(p.primary.review, undefined);
  assert.match(p.also[0].review, /3 or fewer/);
  assert.equal(core.placement([{ concept: 'x', jev: 0.5 }], () => 9), null);
});

test('core: average linkage honors the 0.68 floor and 4-20 sizes, and does not chain', () => {
  const pairs = new Map();
  const set = (a, b, s) => pairs.set(core.pairId(a, b), s);
  const A = ['a1', 'a2', 'a3', 'a4', 'a5'];
  for (let i = 0; i < A.length; i++) for (let j = i + 1; j < A.length; j++) set(A[i], A[j], 0.8);
  // A chain x1-x2-x3-x4 with strong neighbors only: average linkage refuses to chain it.
  set('x1', 'x2', 0.9); set('x2', 'x3', 0.9); set('x3', 'x4', 0.9);
  // A triple below minSize.
  set('t1', 't2', 0.9); set('t2', 't3', 0.9); set('t1', 't3', 0.9);
  const { clusters, leftover } = core.averageLinkage([...A, 'x1', 'x2', 'x3', 'x4', 't1', 't2', 't3', 'lone'], pairs);
  assert.deepEqual(clusters, [A]);
  assert.deepEqual(leftover, ['lone', 't1', 't2', 't3', 'x1', 'x2', 'x3', 'x4']);
  const big = Array.from({ length: 30 }, (_, i) => `n${String(i).padStart(2, '0')}`);
  const dense = new Map();
  for (let i = 0; i < big.length; i++) for (let j = i + 1; j < big.length; j++) dense.set(core.pairId(big[i], big[j]), 0.9);
  const r = core.averageLinkage(big, dense);
  assert.ok(r.clusters.every((c) => c.length <= 20));
  assert.equal(r.clusters.flat().length + r.leftover.length, 30);
  assert.equal(core.vetCluster({ coherent: 0.9, durable: 0.3 }), 'ephemeral');
  assert.equal(core.vetCluster({ coherent: 0.3, durable: 0.9 }), 'incoherent');
  assert.equal(core.vetCluster({ coherent: 0.9, durable: 0.9 }), 'vetted');
});

test('core: a frontmatter duplicate by extensionless path settles the pair', () => {
  const settled = core.settledPairs([
    { path: 'assertions/a.md', kbId: 'a-a', frontmatterDuplicate: ['[[assertions/b]]'] },
    { path: 'assertions/b.md', kbId: 'a-b' },
  ]);
  assert.ok(settled.has(core.pairId('assertions/a.md', 'assertions/b.md')));
});

test('core: hygiene floors, order-free pair keys, settled edges from every source', () => {
  assert.equal(core.hygieneFloor({ kind: 'fact' }, { kind: 'decision' }), 0.78);
  assert.equal(core.hygieneFloor({ kind: 'fact' }, { kind: 'Question' }), 0.74);
  assert.equal(core.pairCacheKey('x', 'y'), core.pairCacheKey('y', 'x'));
  assert.notEqual(core.pairCacheKey('x', 'y'), core.pairCacheKey('x', 'z'));
  const settled = core.settledPairs([
    { path: 'assertions/a.md', kbId: 'a-a', connectionsSection: { supersedes: [{ path: 'assertions/b.md' }] } },
    { path: 'assertions/b.md', kbId: 'a-b', frontmatterContradicts: ['[[c]]'] },
    { path: 'assertions/c.md', kbId: 'a-c', duplicatedBy: [{ notePath: 'assertions/d.md' }] },
    { path: 'assertions/d.md', kbId: 'a-d', frontmatterResolves: ['a-a'] },
    { path: 'assertions/e.md', kbId: 'a-e', connectionsSection: { relatesTo: [{ path: 'assertions/a.md' }] } },
  ]);
  for (const [x, y] of [['a', 'b'], ['b', 'c'], ['c', 'd'], ['d', 'a']]) assert.ok(settled.has(core.pairId(`assertions/${x}.md`, `assertions/${y}.md`)), `${x}-${y}`);
  assert.ok(!settled.has(core.pairId('assertions/e.md', 'assertions/a.md')), 'relates-to does not settle a pair');
  assert.deepEqual(core.hygieneIssues({ redundant: 0.75, supersedes: 0.9, contradicts: 0.1 }), { issues: ['supersedes', 'redundant'], priority: 0.9 });
  const { query, variables } = core.similarQuery({ seedNodeIds: ['s'], groups: [], topK: 5 });
  assert.match(query, /^query Similar\(\$seedNodeIds: \[String!\], \$groups: \[SimilarityGroupInput!\], \$topK: Int\) \{ similarNodes\(seedNodeIds: \$seedNodeIds, groups: \$groups, topK: \$topK\)/);
  assert.deepEqual(Object.keys(variables), ['seedNodeIds', 'groups', 'topK']);
});

test('S9: Stage C fetches full pairwise scores (minScore -1) so a valid 4-node cluster with one <0.5 pair survives', async () => {
  const rows = ['s1', 's2', 's3', 's4'].map((s) => claim(s));
  const cosines = {
    [core.pairId('n-s1', 'n-s2')]: 0.80,
    [core.pairId('n-s1', 'n-s3')]: 0.80,
    [core.pairId('n-s1', 'n-s4')]: 0.45,
    [core.pairId('n-s2', 'n-s3')]: 0.80,
    [core.pairId('n-s2', 'n-s4')]: 0.80,
    [core.pairId('n-s3', 'n-s4')]: 0.80,
  };
  const vectors = Object.fromEntries(rows.map((r, i) => [r.nodeId, one(200 + i)]));
  const w = world({ assertions: rows, concepts: [], vectors, cosines });
  const r = await runUnfiled({ gql: w.gql, caller: fakeCaller({ configured: false }) });
  const pairCall = w.calls.similar.find((v) => !v.groups);
  assert.equal(pairCall.minScore, -1);
  assert.equal(r.stageC.clusters.length, 1);
  assert.equal(r.stageC.clusters[0].members.length, 4);

  // S9 (R2): negative cosines are preserved in average linkage rather than clamped to 0.
  const negPairs = new Map([
    [core.pairId('a', 'b'), 0.9], [core.pairId('a', 'c'), 0.9], [core.pairId('b', 'c'), 0.9],
    [core.pairId('a', 'd'), 0.9], [core.pairId('b', 'd'), 0.9], [core.pairId('c', 'd'), -0.5],
  ]);
  // True avg({a,b,c}, {d}) = (0.9 + 0.9 - 0.5) / 3 = 0.433 < 0.68; dropping -0.5 to 0 would give 0.60, or with 0.95/0.95/-0.5 -> 0.467 vs 0.633.
  // Use 0.95, 0.95, 0.95 and -0.4 on a 5-node merge: avg({a,b,c,d}, {e}) = (0.95+0.95+0.95-0.4)/4 = 0.6125 < 0.68 vs (0.95+0.95+0.95+0)/4 = 0.7125 >= 0.68.
  const p5 = new Map([
    [core.pairId('a', 'b'), 0.95], [core.pairId('a', 'c'), 0.95], [core.pairId('a', 'd'), 0.95],
    [core.pairId('b', 'c'), 0.95], [core.pairId('b', 'd'), 0.95], [core.pairId('c', 'd'), 0.95],
    [core.pairId('a', 'e'), 0.95], [core.pairId('b', 'e'), 0.95], [core.pairId('c', 'e'), 0.95],
    [core.pairId('d', 'e'), -0.4],
  ]);
  const negRes = core.averageLinkage(['a', 'b', 'c', 'd', 'e'], p5);
  assert.deepEqual(negRes.clusters, [['a', 'b', 'c', 'd']]);
  assert.deepEqual(negRes.leftover, ['e']);
});

test('S10/S15: assertSafeOutPath blocks symlinks into vault and unfiledMarkdown reports unclustered claims', () => {
  const root = mkdtempSync(join(tmpdir(), 'kb-triage-s10-'));
  const outside = mkdtempSync(join(tmpdir(), 'kb-triage-out-'));
  try {
    mkdirSync(join(root, 'artifacts'), { recursive: true });
    writeFileSync(join(root, 'artifacts', 'brief.md'), 'keep');
    symlinkSync(join(root, 'artifacts', 'brief.md'), join(outside, 'link.md'));
    symlinkSync(join(root, 'artifacts'), join(outside, 'dirlink'));

    assert.equal(assertSafeOutPath(root, join(outside, 'report.md')).endsWith('report.md'), true);
    assert.equal(assertSafeOutPath(root, '.rhizome/state/kb-triage/report.md').endsWith('report.md'), true);
    assert.throws(() => assertSafeOutPath(root, 'artifacts/brief.md'), /inside the vault/);
    assert.throws(() => assertSafeOutPath(root, '..reports/proposal.md'), /inside the vault/);
    assert.throws(() => assertSafeOutPath(root, 'README.md'), /inside the vault/);
    assert.throws(() => assertSafeOutPath(root, '.rhizome/config.yml'), /inside the vault/);
    assert.throws(() => assertSafeOutPath(root, join(outside, 'link.md')), /symlink/);
    assert.throws(() => assertSafeOutPath(root, join(outside, 'dirlink', 'brief.md')), /inside the vault/);

    // S10 (R4): .rhizome/state symlinked to a vault note directory is rejected.
    mkdirSync(join(root, '.rhizome'), { recursive: true });
    symlinkSync(join(root, 'artifacts'), join(root, '.rhizome', 'state'));
    assert.throws(() => assertSafeOutPath(root, '.rhizome/state/brief.md'), /inside the vault/);

    // S18: CLI refuses --out targeting RZM_TASK_MAIN_CHECKOUT's vault notes when run from a separate worktree.
    const wt = mkdtempSync(join(tmpdir(), 'kb-triage-wt-'));
    try {
      const cli = spawnSync(process.execPath, [SCRIPT, 'unfiled', '--out', join(root, 'artifacts', 'brief.md')], {
        cwd: wt, env: { ...process.env, RZM_TASK_MAIN_CHECKOUT: root }, encoding: 'utf8',
      });
      assert.equal(cli.status, 1);
      assert.match(cli.stderr, /inside the vault/);
    } finally {
      rmSync(wt, { recursive: true, force: true });
    }

    const md = core.unfiledMarkdown({
      unscreened: false,
      coverage: { total: 5001, matched: 0, proposedNew: 0, ephemeral: 0, singleton: 5000, unclustered: 1 },
      vectors: { provider: 'voyage', model: 'm', dimensions: 4, calls: 1, unembeddedCount: 0, truncated: false },
      spend: { usd: 0, jevTokens: 0, llmInputTokens: 0, llmOutputTokens: 0, calls: 0, cached: 0 },
      stageA: { proposals: [] },
      stageC: { clusters: [], leftover: [], unclustered: ['assertions/a-5001.md'], truncated: true },
    });
    assert.match(md, /Unclustered \(past 5000-claim Stage C cap\): 1/);
    assert.match(md, /\[\[assertions\/a-5001\]\]/);
  } finally {
    rmSync(root, { recursive: true, force: true });
    rmSync(outside, { recursive: true, force: true });
  }
});

test('Greptile P2: hygiene marks unanswered/incomplete Jev pairs unscored (not no issue) and unfiled surfaces sampled oversized groups', async () => {
  // 1. Hygiene: failed or incomplete Jev pairs must stay unscored, uncached, and show "unscored" in Markdown.
  const cache = new Map();
  let callCount = 0;
  const failingCaller = {
    checkJevCredentials: async () => ({ configured: true }),
    evaluate: async ({ items }) => {
      callCount++;
      // Return empty map for first item (failed) and incomplete question map for second item (missing keys).
      const out = new Map();
      if (items[1]) out.set(items[1].id, { supersedes: { yes: 0.2 } });
      return out;
    },
    spend: () => ({ usd: 0, jevTokens: 0, llmInputTokens: 0, llmOutputTokens: 0, calls: callCount, cached: 0 }),
  };
  const h = await runHygiene({ gql: hygieneWorld().gql, caller: failingCaller, scope: { concept: CONCEPT }, pairCache: cache });
  assert.equal(h.unscoredPairs, 2);
  assert.equal(cache.size, 0, 'unanswered/incomplete pairs must not be cached');
  assert.ok(h.pairs.every((p) => p.unscored === true));
  const hmd = core.hygieneMarkdown(h);
  assert.match(hmd, /2 unscored/);
  assert.match(hmd, /- unscored: \[\[/);
  assert.doesNotMatch(hmd, /- no issue: \[\[/);

  // 2. Oversized group (> 5000 members) surfaces in runUnfiled vectors.sampledGroups and Markdown.
  const hugeMembers = Array.from({ length: 5005 }, (_, i) => claim(`m${i}`, { memberConcepts: [{ path: 'concepts/huge.md' }] }));
  const u1 = claim('u1');
  const hugeW = world({
    assertions: [u1, ...hugeMembers],
    concepts: [C('huge', { linkedAssertions: hugeMembers.map((m) => ({ path: m.path })) })],
    vectors: { [u1.nodeId]: one(0), 'n-c-huge': one(0), [hugeMembers[0].nodeId]: one(0) },
  });
  const u = await runUnfiled({ gql: hugeW.gql, caller: fakeCaller({ configured: false }) });
  assert.deepEqual(u.vectors.sampledGroups, [{ label: 'concepts/huge.md', included: 4998, total: 5005, omitted: 7 }]);
  const umd = core.unfiledMarkdown(u);
  assert.match(umd, /Sampled oversized groups \(1, 7 members omitted\): concepts\/huge\.md \(4998\/5005, 7 omitted\)/);
});

test('S3: frontmatterDuplicate is queried by runHygiene and settles redundant pairs on rerun', async () => {
  const m = [{ path: CONCEPT }];
  const rows = [
    claim('d1', { memberConcepts: m, createdAt: '2026-10-01' }),
    claim('d2', { memberConcepts: m, createdAt: '2026-11-01', frontmatterDuplicate: ['a-d1'] }),
  ];
  const concepts = [C('billing', { linkingAssertions: rows.map((r) => ({ path: r.path })) })];
  const vectors = Object.fromEntries(rows.map((r, i) => [r.nodeId, one(300 + i)]));
  const cosines = { [core.pairId('n-d1', 'n-d2')]: 0.92 };
  const w = world({ assertions: rows, concepts, vectors, cosines });

  const settled = core.settledPairs(rows);
  assert.equal(settled.has(core.pairId('assertions/d1.md', 'assertions/d2.md')), true);

  const caller = fakeCaller({ jev: () => ({ redundant: 0.95, supersedes: 0.1, contradicts: 0.1, resolves_question: 0.1 }) });
  const r = await runHygiene({ gql: w.gql, caller, scope: { concept: CONCEPT } });
  assert.equal(r.pairs.length, 0);
  assert.equal(r.skippedSettled, 1);
  assert.equal(caller.calls.evaluate.length, 0);
  assert.ok(w.calls.queries.some((q) => q.includes('frontmatterDuplicate')), 'detail query must project frontmatterDuplicate');
});

test('cli: triage logs resolved rzm binary to stderr without polluting stdout JSON', { skip: process.platform === 'win32' && 'needs an executable fake rzm' }, () => {
  const dir = mkdtempSync(join(tmpdir(), 'kb-triage-rzm-'));
  try {
    mkdirSync(join(dir, 'bin'), { recursive: true });
    const fake = join(dir, 'bin', 'rzm');
    writeFileSync(fake, `#!${process.execPath}
const args = process.argv.slice(2);
if (args[0] === 'agent' && args[1] === 'evaluate-batch' && args.includes('--check-credentials')) {
  process.stdout.write(JSON.stringify({ configured: false, source: 'none', reason: 'not_configured', hint: 'run rzm auth login' }));
  process.exit(0);
}
process.stdout.write(JSON.stringify({ data: { r: [] } }));
`);
    chmodSync(fake, 0o755);
    const env = { ...process.env };
    delete env.RZM;
    const cli = spawnSync(process.execPath, [SCRIPT, 'unfiled', '--json'], { cwd: dir, env, encoding: 'utf8' });
    assert.equal(cli.status, 0, cli.stderr);
    const resolvedFake = realpathSync(fake);
    assert.match(cli.stderr, new RegExp(`using rzm: ${resolvedFake.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}`));
    const parsed = JSON.parse(cli.stdout);
    assert.equal(parsed.command, 'unfiled');
    assert.equal(parsed.credential.reason, 'run rzm auth login');
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
