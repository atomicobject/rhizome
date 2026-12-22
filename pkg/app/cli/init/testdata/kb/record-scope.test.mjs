// The record pages read one assertion's scope instead of the whole KB. These tests hold the scoped
// read to the whole-KB graph it replaced: same citations, same edges for the opened claim and its
// supersession history, same dangling declarations, and no body read outside the scope.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { citations, relationships } from '../../templates/starters/kb/module/views/knowledge/lib/knowledge.ts';
import { loadSourceDocument } from '../../templates/starters/kb/module/views/knowledge/lib/source-document.ts';
import {
  ASSERTION_EVIDENCE_QUERY,
  CONTESTED_SELECTION,
  FRONTMATTER_FIELDS,
  SOURCE_CITERS_QUERY,
  readAssertionEvidence,
  readAssertionScope,
  readSourceCiters,
} from '../../templates/starters/kb/module/views/knowledge/lib/record-scope.ts';

const ref = (path, typeName) => ({ notePath: path, kind: 'NOTE', typeName });
const bullets = (fields) => ({
  connectionsSection: {
    ref: { notePath: '', kind: 'SECTION' },
    content: '',
    workspace: { fields: Object.entries(fields).map(([name, values]) => ({ name, values })) },
  },
});
const claim = (slug, n, extra = {}) => {
  const path = `assertions/${slug}.md`;
  return { ref: ref(path, 'Assertion'), path, kbId: `a-${String(n).padStart(3, '0')}`, title: slug, headline: slug, content: `Text of ${slug}.\n`, concepts: [], ...extra };
};
const source = (path, n, body) => ({
  ref: ref(path, 'Source'), path, kbId: `s-${String(n).padStart(3, '0')}`, title: path, name: path,
  content: body, sourcePaths: [], frontmatter: {}, extractedAssertionIds: [],
});
const artifact = (slug, n, supportedBy = [], additionalAssertionReferences = []) => {
  const path = `artifacts/${slug}.md`;
  return { ref: ref(path, 'Artifact'), path, kbId: `art-${n}`, title: slug, supportedBy, additionalAssertionReferences, conceptReferences: [], sourceReferences: [], artifactReferences: [] };
};

function knowledge() {
  const kickoff = source('sources/meetings/kickoff.md', 1, 'Kickoff notes.\n');
  const origin = source('sources/meetings/origin.md', 2, 'Origin transcript line one.\nLine two.\n');
  const audit = source('sources/reports/audit.md', 3, 'Audit.\n');
  const dupA = source('sources/a/dup.md', 4, 'First dup.\n');
  const dupB = source('sources/b/dup.md', 5, 'Second dup.\n');
  const link = ({ ref, path, kbId, title }) => ({ ref, path, kbId, title });
  const open = claim('open', 1, {
    provenanceSource: 's-002',
    provenanceLocator: 'L1-L2',
    sourcesSection: { citations: [{ recordedLink: '[[kickoff]]', sources: [link(kickoff)] }, { recordedLink: '[[dup]]', sources: [] }] },
    ...bullets({ supports: ['[[target]]'], 'corroborated-by': ['[[s-003]]', '[[dup]]'] }),
    frontmatterSupersedes: ['older'],
  });
  const assertion = [
    open,
    claim('target', 2),
    claim('by-slug', 3, bullets({ contradicts: ['[[open]]'] })),
    claim('by-id', 4, bullets({ refines: ['[[a-001]]'] })),
    claim('inverse', 5, bullets({ 'supported-by': ['[[open]]'] })),
    claim('unknown', 6, bullets({ mirrors: ['[[assertions/open.md|Open]]'] })),
    claim('fm-claim', 7, { frontmatterContradicts: ['a-001'], frontmatterSupersedes: ['assertions/open.md'] }),
    claim('older', 8, bullets({ 'superseded-by': ['[[a-001]]'] })),
    claim('oldest', 9, { frontmatterSupersededBy: ['older'], validFrom: '2026-01-01' }),
    claim('newest', 10, bullets({ supersedes: ['[[fm-claim]]'] })),
    claim('ancient', 11, bullets({ 'superseded-by': ['[[a-009]]'] })),
    claim('contested', 12, { content: 'Contested text.\n' }),
    claim('unrelated', 13, { ...bullets({ supports: ['[[by-slug]]'] }), frontmatterRefines: ['target'] }),
    claim('sourced', 14, { provenanceLocator: 'L2', sourcesSection: { citations: [{ recordedLink: '[[origin]]', sources: [link(origin)] }] } }),
    claim('body-linker', 15, { bodyLinks: ['origin'] }),
    claim('by-bare-slug', 16, bullets({ supports: ['open'] })),
  ];
  return {
    assertion,
    source: [kickoff, origin, audit, dupA, dupB],
    concept: [],
    artifact: [artifact('plan', 1, [link(open)]), artifact('brief', 2, [], [link(open)]), artifact('other', 3, [link(assertion[1])])],
    conflictRegistry: [{ groups: [{ entries: [
      { ref: ref('.kb/curation/_conflicts.md', 'ConflictEntry'), path: '.kb/curation/_conflicts.md#c-1', title: 'C-001: open', assertions: [], fields: [{ label: '**Assertions**:', value: '[[a-001]] vs [[contested]]' }, { label: 'State', value: 'open' }] },
      { ref: ref('.kb/curation/_conflicts.md', 'ConflictEntry'), path: '.kb/curation/_conflicts.md#c-2', title: 'C-002: other', assertions: [], fields: [{ label: 'Assertions', value: '[[target]] vs [[unrelated]]' }] },
    ] }] }],
  };
}

const orientation = (kb) => ({
  assertion: kb.assertion.map(({ ref, path, kbId, title, headline, provenanceSource }) => ({ ref, path, kbId, title, headline, provenanceSource })),
  source: kb.source.map(({ ref, path, kbId, title, name }) => ({ ref, path, kbId, title, name })),
  concept: kb.concept,
  artifact: kb.artifact.map(({ ref, path, kbId, title }) => ({ ref, path, kbId, title })),
  mapOfContent: [],
});
const frontmatter = (kb) => Object.fromEntries(FRONTMATTER_FIELDS.map((f) => [f, kb.assertion.filter((a) => a[f]).map((a) => ({ path: a.path, [f]: a[f] }))]));
const inventory = (kb) => ({ orientation: orientation(kb), frontmatter: frontmatter(kb), registry: { conflictRegistry: kb.conflictRegistry } });

/** Reads answered from `kb` the way the index answers them: a slug link is an indexed link, a
 * `[[a-…]]` link is not and is found only by text, and frontmatter values are neither. */
function reads(kb, { short = [], truncated = false, shortNodes = false } = {}) {
  const log = { queries: [], nodes: [] };
  const isId = (t) => /^(a|s|art)-\d+$/.test(t);
  const slug = (t) => t.split('|')[0].split('/').pop().replace(/\.md$/, '');
  const authored = (a) => (a.connectionsSection?.workspace.fields ?? []).flatMap((f) => f.values);
  const slugLinks = (a) => [...authored(a).flatMap((v) => [...v.matchAll(/\[\[([^\]]+)\]\]/g)].map((m) => m[1])), ...(a.bodyLinks ?? [])].filter((t) => !isId(t)).map(slug);
  const declared = (a) => [...authored(a), ...FRONTMATTER_FIELDS.flatMap((f) => a[f] ?? [])];
  const edges = (rows) => ({ truncated, edges: rows.map((r) => ({ target: { notePath: r.path } })) });
  return {
    log,
    async graphql(query, variables) {
      log.queries.push(query);
      if (query === ASSERTION_EVIDENCE_QUERY) {
        const a = kb.assertion.find((x) => x.path === variables.ref);
        const full = (c) => ({ ...c, sources: c.sources.map((s) => kb.source.find((x) => x.path === s.path)) });
        return { node: a ? { ...a, sourcesSection: a.sourcesSection && { citations: a.sourcesSection.citations.map(full) } } : {} };
      }
      if (query === SOURCE_CITERS_QUERY) {
        const s = slug(variables.ref);
        return { node: { linkingAssertions: kb.assertion.filter((a) => a.bodyLinks?.includes(s) || a.sourcesSection?.citations.some((c) => c.sources.some((x) => x.path === variables.ref))).map(({ content, ...row }) => row) } };
      }
      const out = {};
      for (const m of query.matchAll(/l(\d+): node\(ref: ("[^"]*")\) \{ linking: [^\n]*/g)) {
        const target = JSON.parse(m[2]);
        out[`l${m[1]}`] = {
          linking: edges(kb.assertion.filter((a) => a.path !== target && slugLinks(a).includes(slug(target)))),
          ...(m[0].includes('citing:') ? { citing: edges(kb.artifact.filter((r) => [...r.supportedBy, ...r.additionalAssertionReferences].some((x) => x.path === target))) } : {}),
        };
      }
      for (const m of query.matchAll(/k(\d+): assertion\(text: ("[^"]*")/g))
        out[`k${m[1]}`] = kb.assertion.filter((a) => declared(a).some((v) => v.includes(JSON.parse(m[2])))).map((a) => ({ path: a.path }));
      for (const m of query.matchAll(/s(\d+): assertion\(text: ("[^"]*")/g))
        out[`s${m[1]}`] = kb.assertion.filter((a) => authored(a).some(v => v === JSON.parse(m[2])))
          .map(({path,connectionsSection}) => ({path, connectionsSection}));
      return out;
    },
    async nodes(refs, selection) {
      log.nodes.push(...refs);
      const nodes = refs.map((r) => {
        const a = selection.includes('... on Assertion') && kb.assertion.find((x) => x.path === r);
        if (a) {
          const { content, ...row } = a;
          return selection === CONTESTED_SELECTION ? a : row;
        }
        return (selection.includes('... on Artifact') && kb.artifact.find((x) => x.path === r)) || (selection.includes('... on Source') && kb.source.find((x) => x.path === r)) || {};
      });
      return { nodes, complete: !shortNodes };
    },
    sources: async () => ({ source: kb.source.map(({ content, ...row }) => row) }),
    complete: (_data, root) => !short.includes(root),
  };
}

const OPEN = 'assertions/open.md';
const key = (e) => `${e.from} ${e.rel} ${e.to}`;
// The scoped graph carries declared connections and citing artifacts, the edges a record page reads.
const touching = (edges, members) => edges.filter((e) => (members.has(e.from) || members.has(e.to)) && !['cites', 'mentions', 'extracted'].includes(e.rel)).map(key).sort();
const HISTORY = new Set(['newest', 'fm-claim', 'open', 'older', 'oldest', 'ancient'].map((s) => `assertions/${s}.md`));

test('evidence reads the assertion, its cited sources and a provenance-only origin, and nothing else', async () => {
  const kb = knowledge(), r = reads(kb);
  const evidence = await readAssertionEvidence(OPEN, r);
  const shape = (c) => [c.raw, c.source?.path, c.origin, c.locator, c.slot];
  assert.deepEqual(evidence.citations.map(shape), citations(kb.assertion[0], kb.source).map(shape));
  assert.deepEqual(evidence.citations.map(shape), [
    ['s-002', 'sources/meetings/origin.md', true, 'L1-L2', undefined],
    ['[[kickoff]]', 'sources/meetings/kickoff.md', false, undefined, 1],
    ['[[dup]]', undefined, false, undefined, 2],
  ]);
  // The origin is named by ID only, so its text needs one more read; the linked source came with the claim.
  assert.match(evidence.citations[0].source.content, /Origin transcript/);
  assert.match(evidence.citations[1].source.content, /Kickoff notes/);
  assert.deepEqual(r.log.nodes, ['sources/meetings/origin.md']);
  assert.equal(r.log.queries.length, 1);
  assert.deepEqual(evidence.incomplete, []);
  assert.equal(await readAssertionEvidence('sources/meetings/origin.md', r), null);
});

test('an ambiguous provenance source stays unresolved and a short source inventory is reported', async () => {
  const kb = knowledge();
  kb.assertion[0].provenanceSource = 'dup';
  const r = reads(kb, { short: ['source'] });
  const evidence = await readAssertionEvidence(OPEN, r);
  assert.deepEqual([evidence.citations[0].raw, evidence.citations[0].source, evidence.citations[0].origin], ['dup', undefined, true]);
  assert.deepEqual(r.log.nodes, []);
  assert.deepEqual(evidence.incomplete, ['source']);
});

test('the scoped graph equals the whole-KB graph for the claim and its supersession history', async () => {
  const kb = knowledge(), r = reads(kb), whole = relationships(kb);
  const scope = await readAssertionScope(await readAssertionEvidence(OPEN, r), inventory(kb), r);
  assert.deepEqual(touching(scope.graph.edges, HISTORY), touching(whole.edges, HISTORY));
  // Named, so an empty comparison cannot pass: each way a connection is authored, and each hop.
  for (const edge of [
    'assertions/open.md supports assertions/target.md',
    'assertions/by-slug.md contradicts assertions/open.md',
    'assertions/by-id.md refines assertions/open.md',
    'assertions/open.md supports assertions/inverse.md',
    'assertions/unknown.md mirrors assertions/open.md',
    'assertions/fm-claim.md contradicts assertions/open.md',
    'assertions/open.md corroborated-by sources/reports/audit.md',
    'assertions/newest.md supersedes assertions/fm-claim.md',
    'assertions/fm-claim.md supersedes assertions/open.md',
    'assertions/open.md supersedes assertions/older.md',
    'assertions/older.md supersedes assertions/oldest.md',
    'assertions/oldest.md supersedes assertions/ancient.md',
    'artifacts/plan.md supported-by-claim assertions/open.md',
    'artifacts/brief.md references assertions/open.md',
  ])
    assert.ok(scope.graph.edges.some((e) => key(e) === edge), edge);
  // Declared in the claim's frontmatter and as an inverse bullet on the other record: one edge.
  const both = (g) => g.edges.find((e) => key(e) === 'assertions/open.md supersedes assertions/older.md').declaredBy;
  assert.deepEqual(both(scope.graph), both(whole));
  assert.equal(both(scope.graph).length, 2);
  const dangling = (g) => g.dangling.filter((d) => d.from === OPEN);
  assert.deepEqual(dangling(scope.graph), dangling(whole));
  assert.deepEqual(dangling(scope.graph).map((d) => d.raw), ['[[dup]]']);
  for (const raw of ['[[a-001]]', 'a-001', 'open', '[[assertions/open.md|Open]]', '[[dup]]', 's-003'])
    assert.equal(scope.graph.resolve(raw), whole.resolve(raw), raw);
  assert.deepEqual(scope.incomplete, []);
});

test('only records in scope are read: text for the conflict pair, facts for the history', async () => {
  const kb = knowledge(), r = reads(kb);
  const scope = await readAssertionScope(await readAssertionEvidence(OPEN, r), inventory(kb), r);
  const row = (slug) => scope.data.assertion.find((a) => a.path === `assertions/${slug}.md`);
  assert.equal(row('contested').content, 'Contested text.\n');
  assert.equal(row('by-slug').content, '');
  assert.equal(row('oldest').validFrom, '2026-01-01');
  assert.equal(row('open').content, 'Text of open.\n');
  assert.equal(scope.data.assertion.length, kb.assertion.length);
  assert.deepEqual(scope.data.artifact.map((a) => a.path).sort(), ['artifacts/brief.md', 'artifacts/plan.md']);
  assert.match(scope.data.source.find((s) => s.path === 'sources/meetings/origin.md').content, /Origin transcript/);
  assert.equal(scope.data.source.find((s) => s.path === 'sources/reports/audit.md').content, '');
  for (const outside of ['target', 'unrelated', 'sourced', 'body-linker'])
    assert.ok(!r.log.nodes.includes(`assertions/${outside}.md`), outside);
  assert.ok(!r.log.nodes.includes('artifacts/other.md'));
  assert.ok(r.log.queries.every((q) => !/assertion\(first: \d+\) \{/.test(q)), 'no whole-KB assertion read');
});

test('short reads are named: a capped neighbourhood, a short inventory, a failed batch', async () => {
  const kb = knowledge();
  const incomplete = async (options) => {
    const r = reads(kb, options);
    return (await readAssertionScope(await readAssertionEvidence(OPEN, r), inventory(kb), r)).incomplete.sort();
  };
  assert.deepEqual(await incomplete({ truncated: true }), ['citing artifact', 'linking assertion']);
  assert.deepEqual(await incomplete({ short: ['assertion', 'frontmatterSupersedes', 'conflictRegistry'] }), ['assertion', 'conflictRegistry', 'frontmatter connection']);
  assert.deepEqual(await incomplete({ shortNodes: true }), ['assertion', 'linking assertion', 'source']);
});

test('a supersession history longer than the read budget is reported, not silently cut', async () => {
  const chain = Array.from({ length: 14 }, (_, i) => claim(`step-${i}`, i + 1, bullets({ supersedes: [`[[step-${i + 1}]]`] })));
  const kb = { assertion: chain, source: [], concept: [], artifact: [], conflictRegistry: [] };
  const r = reads(kb);
  const scope = await readAssertionScope(await readAssertionEvidence('assertions/step-0.md', r), inventory(kb), r);
  assert.deepEqual(scope.incomplete, ['linking assertion']);
  assert.ok(scope.graph.edges.length >= 8);
});

test('source citers are the linking assertions and provenance-only claims the whole-KB read found', async () => {
  const kb = knowledge(), r = reads(kb);
  const origin = kb.source[1];
  const citers = await readSourceCiters(origin, orientation(kb), r);
  const none = async () => undefined;
  const shape = (doc) => doc.citers.map((c) => [c.a.path, c.citation.origin, c.citation.locator]);
  assert.deepEqual(shape(await loadSourceDocument(origin, citers, none)), shape(await loadSourceDocument(origin, kb, none)));
  assert.deepEqual(shape(await loadSourceDocument(origin, citers, none)), [
    ['assertions/open.md', true, 'L1-L2'],
    ['assertions/sourced.md', true, 'L2'],
  ]);
  // The body-only linker came back as a candidate and `citations()` turned it down.
  assert.deepEqual(r.log.nodes, [OPEN]);
  assert.equal(citers.incomplete, false);
});
