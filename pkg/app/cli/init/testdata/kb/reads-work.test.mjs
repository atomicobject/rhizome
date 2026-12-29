// How much work the KB read scripts ask of the engine: which queries they send, how many,
// and that the cheaper paths return what the fuller ones did. The scripts run here as code
// mode runs them, with `input` and an `rzm` that records every call.
import assert from 'node:assert/strict';
import { cpSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { WORDS_ONLY, isSemanticUnavailable } from '../../templates/starters/kb/module/scripts/reads/lib/kb-read.mjs';

const module = new URL('../../templates/starters/kb/module/', import.meta.url);
const AsyncFunction = (async () => {}).constructor;

function vault(t) {
  const root = realpathSync(mkdtempSync(join(tmpdir(), 'kb-reads-work-')));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  for (const dir of ['scripts/reads/lib', 'scripts/lib', 'views/knowledge/lib']) {
    cpSync(new URL(`${dir}/`, module), join(root, '.rhizome/modules/kb', dir), { recursive: true });
  }
  return root;
}

async function run(root, script, input, rzm) {
  const cwd = process.cwd();
  process.chdir(root);
  try {
    return await new AsyncFunction('input', 'rzm', readFileSync(new URL(`scripts/reads/${script}`, module), 'utf8'))(input, rzm);
  } finally {
    process.chdir(cwd);
  }
}

const GRAPH_TYPES = ['KbItem', 'KbClaim', 'KbRule', 'KbAttribute', 'KbTransition', 'KbCheck', 'MigrationTable'];
const INQUIRE_ROOTS = ['source', 'assertion', 'concept', 'artifact', 'kbItem', 'kbClaim', 'kbRule', 'kbAttribute', 'kbTransition', 'kbCheck', 'migrationTable'];
const ROWS = {
  assertion: [{ kbId: 'a-1', headline: 'Order intake is validated', path: 'assertions/a-1.md', products: [] }],
  kbItem: [{ kbId: 'wf-1', kind: 'workflow', name: 'Order Intake', notePath: 'model/orders.yaml', products: [] }],
  kbClaim: [{ kbId: 'cl-1', kind: 'assertion', headline: 'Order claim', subjectIds: ['wf-1'], objectIds: [], notePath: 'model/orders.yaml', products: [] }],
  kbRule: [{ kbId: 'rule-1', ruleKind: 'invariant', title: 'Order quantity is positive', appliesToIds: ['wf-1'], notePath: 'model/orders.yaml', products: [] }],
  migrationTable: [{ __typename: 'MigrationTable', kbId: 'mig-orders', title: 'Legacy Orders Table', ref: { ref: 'model/mig.yaml#mig-orders', notePath: 'model/mig.yaml' } }],
};

function inquireEngine({ semantic = () => null, rows = ROWS } = {}) {
  const calls = { queries: [], semantic: [], text: [], files: 0 };
  const rzm = {
    async ontologyQuery({ query }) {
      calls.queries.push(query);
      if (query.includes('__type(name: "KbGraphRecord")')) {
        return { ok: true, payload: { data: { __type: { possibleTypes: GRAPH_TYPES.map((name) => ({ name })) } } } };
      }
      const [, root, args] = /\br: (\w+)\(([^)]*)\)/.exec(query);
      if (args.includes('semantic:')) {
        calls.semantic.push(root);
        const message = semantic(root);
        if (message === 'embeddings not enabled') return { ok: false, payload: null, stderr: JSON.stringify({error: message}) + '\n' };
        if (message) return { ok: true, payload: { errors: [{ message }] } };
      } else if (args.includes('text:')) {
        calls.text.push(root);
      }
      return { ok: true, payload: { data: { r: rows[root] ?? [] }, extensions: { typedRoots: { r: { status: 'complete', hasMore: false } } } } };
    },
    async files() {
      calls.files++;
      return { payload: { files: [] } };
    },
  };
  return { rzm, calls };
}

test('the engine messages that mean no embedding provider are told apart from one root failing', () => {
  for (const message of ['semantic search is unavailable', 'assertion: no note embedding provider available', 'no embedding provider available']) {
    assert.equal(isSemanticUnavailable(message), true, message);
  }
  for (const message of ['Unknown argument "semantic" on field "Query.migrationTable"', 'embedding request timed out', '', null]) {
    assert.equal(isSemanticUnavailable(message), false, String(message));
  }
});

test('inquire marks a missing text match incomplete without exposing the warning path', async (t) => {
  const { rzm } = inquireEngine();
  const query = rzm.ontologyQuery;
  rzm.ontologyQuery = async (request) => {
    const result = await query(request);
    if (request.query.includes('r: assertion(')) {
      result.payload.extensions.typedRoots.r = { status: 'unknown_candidate_bound', hasMore: null, nextOffset: null };
      result.payload.extensions.warnings = [{ code: 'source_unavailable', path: ['r'], message: 'Skipped private.md' }];
    }
    return result;
  };
  const out = await run(vault(t), 'inquire.js', { query: 'order', semantic: false }, rzm);
  assert.equal(out.coverage.assertion.count, 1);
  assert.equal(out.coverage.assertion.status, 'source_unavailable');
  assert.equal(out.truncated, true);
  assert.deepEqual(out.truncatedRoots, ['assertion']);
  assert.doesNotMatch(JSON.stringify(out), /private\.md/);
});

test('evidence trace preserves source_unavailable on unknown_candidate_bound mention search', async (t) => {
  const root = vault(t);
  const { trace } = await import(new URL('scripts/reads/lib/evidence.mjs', module).href);
  const rzm = {
    async ontologyQuery({ query }) {
      if (query.includes('query Start(')) {
        return {
          ok: true,
          payload: {
            data: {
              item: [],
              rule: [],
              claim: [],
              assertion: [{ kbId: 'a-1', path: 'assertions/a-1.md', kind: 'claim', headline: 'H', status: 'active', connectionsSection: { content: '' }, sourcesSection: { citations: [] } }],
              named: [],
            },
            extensions: { typedRoots: { item: { status: 'complete', hasMore: false }, rule: { status: 'complete', hasMore: false }, claim: { status: 'complete', hasMore: false }, assertion: { status: 'complete', hasMore: false }, named: { status: 'complete', hasMore: false } } },
          },
        };
      }
      if (query.includes('i0: assertion(text:')) {
        const aliases = [...query.matchAll(/\b([a-z]\d+|back):/g)].map((m) => m[1]);
        const data = Object.fromEntries(aliases.map((a) => [a, []]));
        const typedRoots = Object.fromEntries(aliases.map((a) => [a, a === 'i0' ? { status: 'unknown_candidate_bound', hasMore: null, nextOffset: null } : { status: 'complete', hasMore: false }]));
        return {
          ok: true,
          payload: {
            data,
            extensions: {
              typedRoots,
              warnings: [{ code: 'source_unavailable', path: ['i0'], message: 'Retry after indexing finishes.' }],
            },
          },
        };
      }
      const aliases = [...query.matchAll(/\b([a-zA-Z]\w*):/g)].map((m) => m[1]).filter((a) => !['field', 'op', 'value', 'values', 'first', 'offset', 'filters'].includes(a));
      return {
        ok: true,
        payload: {
          data: Object.fromEntries(aliases.map((a) => [a, []])),
          extensions: { typedRoots: Object.fromEntries(aliases.map((a) => [a, { status: 'complete', hasMore: false }])) },
        },
      };
    },
  };
  const cwd = process.cwd();
  process.chdir(root);
  let out;
  try {
    out = await trace(rzm, { id: 'a-1' });
  } finally {
    process.chdir(cwd);
  }
  assert.equal(out.incomplete['links to a-1'], 'source_unavailable');
});

test('inquire asks a vault with no embedding provider for semantic recall once, then reads every root lexically', async (t) => {
  const root = vault(t);
  const off = inquireEngine({ semantic: () => 'semantic search is unavailable' });
  const out = await run(root, 'inquire.js', { query: 'order' }, off.rzm);

  assert.deepEqual(off.calls.semantic, ['source'], 'only the first root may meet the vault-wide failure');
  assert.deepEqual([...off.calls.text].sort(), [...INQUIRE_ROOTS].sort(), 'every root still gets its lexical read');
  assert.equal(off.calls.queries.length, 1 + 1 + INQUIRE_ROOTS.length, 'type discovery, one semantic probe, one lexical read per root');

  assert.equal(out.recallMode, 'lexical');
  assert.equal(out.semanticFallbackReason, WORDS_ONLY);
  for (const name of INQUIRE_ROOTS) {
    assert.equal(out.coverage[name].recallMode, 'lexical', name);
    assert.equal(out.coverage[name].error, undefined, name);
  }

  const lexical = inquireEngine();
  const asked = await run(root, 'inquire.js', { query: 'order', semantic: false }, lexical.rzm);
  assert.equal(lexical.calls.queries.length, 1 + INQUIRE_ROOTS.length);
  assert.deepEqual(out.hits, asked.hits, 'the fallback returns what an explicit lexical read returns');
  assert.deepEqual(out.byRootCounts, asked.byRootCounts);
});

test('disabled runtime embeddings return a code-mode failure on stderr before GraphQL', async (t) => {
  const engine = inquireEngine({ semantic: () => 'embeddings not enabled' });
  const out = await run(vault(t), 'inquire.js', { query: 'order' }, engine.rzm);
  assert.equal(engine.calls.semantic.length, 1);
  assert.equal(engine.calls.text.length, INQUIRE_ROOTS.length);
  assert.equal(out.recallMode, 'lexical');
  assert.equal(out.semanticFallbackReason, WORDS_ONLY);
  assert.doesNotMatch(JSON.stringify(out), /embeddings not enabled/, 'a setting is not reported as a refused read');
});

test('inquire labels semantic-only terms lexical-fallback when the vault has no embedding provider', async (t) => {
  const off = inquireEngine({ semantic: () => 'no note embedding provider available' });
  const out = await run(vault(t), 'inquire.js', { semantic: ['order'] }, off.rzm);
  assert.deepEqual(off.calls.semantic, ['source']);
  assert.equal(off.calls.text.length, INQUIRE_ROOTS.length);
  assert.equal(out.recallMode, 'lexical-fallback');
  assert.equal(out.semanticFallbackReason, WORDS_ONLY);
  assert.equal(out.coverage.kbClaim.recallMode, 'lexical-fallback');
});

test('inquire keeps a semantic failure that is not vault-wide to the root it came from', async (t) => {
  const root = vault(t);
  // The first root failing for its own reason must not switch the others off.
  for (const failing of ['source', 'kbRule']) {
    const engine = inquireEngine({ semantic: (name) => (name === failing ? 'embedding request timed out' : null) });
    const out = await run(root, 'inquire.js', { query: 'order' }, engine.rzm);
    assert.deepEqual([...engine.calls.semantic].sort(), [...INQUIRE_ROOTS].sort(), `${failing}: every root tries semantic recall`);
    assert.deepEqual(engine.calls.text, [failing], `${failing}: only the failed root reads lexically`);
    assert.equal(out.recallMode, 'mixed', failing);
    assert.equal(out.semanticFallbackReason, 'embedding request timed out', failing);
    for (const name of INQUIRE_ROOTS) {
      assert.equal(out.coverage[name].recallMode, name === failing ? 'lexical' : 'semantic', `${failing}: ${name}`);
    }
  }

  const available = inquireEngine();
  const out = await run(root, 'inquire.js', { query: 'order' }, available.rzm);
  assert.equal(available.calls.semantic.length, INQUIRE_ROOTS.length);
  assert.equal(available.calls.text.length, 0);
  assert.equal(out.recallMode, 'semantic');
  assert.equal(out.semanticFallbackReason, undefined);
});

test('inquire reads related records only for the output or the redaction that uses them', async (t) => {
  const root = vault(t);
  const rootQuery = (calls, name) => calls.queries.find((q) => q.includes(`r: ${name}(`));
  const HYDRATED = /\b(?:subjects|objects|evidence|appliesTo|parent|handledBy|enforces|owner|referencesEntity|behavior|fromState|event|toState|verifies) \{/;

  const compact = inquireEngine();
  const out = await run(root, 'inquire.js', { semantic: false }, compact.rzm);
  for (const name of INQUIRE_ROOTS) assert.doesNotMatch(rootQuery(compact.calls, name), HYDRATED, `compact ${name}`);
  const claim = out.hits.find((h) => h.id === 'cl-1');
  assert.deepEqual(claim.subjectIds, ['wf-1'], 'a compact hit keeps its endpoint ids');
  assert.equal(claim.record, undefined);

  const verbose = inquireEngine();
  const full = await run(root, 'inquire.js', { semantic: false, verbose: true }, verbose.rzm);
  assert.match(rootQuery(verbose.calls, 'kbClaim'), /subjects \{ __typename .*objects \{ __typename .*evidence \{ __typename /);
  assert.match(rootQuery(verbose.calls, 'kbItem'), /parent \{ kbId name kind sensitivity \}/);
  assert.ok(full.hits.find((h) => h.id === 'cl-1').record, 'a verbose hit returns the record');

  // Client redaction learns a restricted endpoint from its hydrated sensitivity.
  const client = inquireEngine();
  await run(root, 'inquire.js', { semantic: false, audience: 'client' }, client.rzm);
  const scrub = client.calls.queries.find(q => q.includes('source(') && q.includes('offset:'));
  assert.match(scrub, /field: "sensitivity", op: exists/);
  assert.doesNotMatch(scrub, /\b(?:title|products|ref)\b/);
  assert.match(rootQuery(client.calls, 'kbClaim'), /subjects \{ __typename .*\.\.\. on KbItem \{ sensitivity \}/);
  assert.match(rootQuery(client.calls, 'kbRule'), /appliesTo \{ __typename /);
});

test('inquire keeps related records within the client product scope in verbose and compact hits', async (t) => {
  const root = vault(t);
  for (const product of ['north', 'south']) mkdirSync(join(root, 'products', product), { recursive: true });
  const parent = { kbId: 'wf-south', name: 'South workflow', kind: 'workflow', sensitivity: 'public' };
  const step = {
    kbId: 'step-north', kind: 'step', name: 'Submit order', products: ['north'], notePath: 'model/orders.yaml',
    parentIds: ['wf-south'], parent: [parent], enforcesIds: ['rule-south'],
    enforces: [{ kbId: 'rule-south', title: 'South rule', sensitivity: 'public' }],
  };
  const { rzm } = inquireEngine({ rows: {
    kbItem: [step, { ...parent, products: ['south'], notePath: 'model/orders.yaml' }],
    kbClaim: [{
      kbId: 'cl-north', headline: 'Orders need approval', products: ['north'], notePath: 'model/orders.yaml',
      subjectIds: ['step-north', 'wf-south'], objectIds: ['unresolved-target'], evidenceIds: ['src-south'],
      subjects: [{ __typename: 'KbItem', kbId: 'wf-south', title: 'South workflow', sensitivity: 'public' }],
      provenanceSource: 'src-south', passageLocator: 'sources/src-south.md#Approval',
    }],
  } });
  const args = { roots: ['kbItem', 'kbClaim'], semantic: false };
  const team = await run(root, 'inquire.js', { ...args, verbose: true }, rzm);
  assert.deepEqual(team.hits.find(h => h.id === 'step-north').record.parent, [parent]);
  for (const verbose of [true, false]) {
    const out = await run(root, 'inquire.js', { ...args, audience: 'client', kbProducts: ['north'], verbose }, rzm);
    assert.deepEqual(out.hits.map(h => h.id), ['step-north', 'cl-north']);
    assert.doesNotMatch(JSON.stringify(out.hits), /-south|South workflow|South rule|unresolved-target/);
    const claim = out.hits[1];
    assert.deepEqual((verbose ? claim.record : claim).subjectIds, ['step-north']);
  }
});

test('inquire keeps a visible citation but withholds raw body links when a client selects a product', async (t) => {
  const root = vault(t);
  const { rzm } = inquireEngine({ rows: {
    source: [{ kbId: 'src-north', path: 'sources/north/notes.md', products: ['north'], sensitivity: 'public' }],
    assertion: [{ ...ROWS.assertion[0], provenanceSource: 'src-north', provenanceLocator: 'L12' }],
  } });
  rzm.files = async () => ({ payload: { files: [{ path: 'assertions/a-1.md', content: 'See [[wf-south|South workflow]].' }] } });
  const args = { roots: ['source', 'assertion'], audience: 'client', includeBody: true, verbose: true };
  const unscoped = await run(root, 'inquire.js', args, rzm);
  assert.match(unscoped.hits.find(h => h.id === 'a-1').bodyExcerpt, /South workflow/);
  const scoped = await run(root, 'inquire.js', { ...args, product: 'north' }, rzm);
  const assertion = scoped.hits.find(h => h.id === 'a-1').record;
  assert.equal(assertion.provenanceSource, 'src-north');
  assert.equal(assertion.provenanceLocator, 'L12');
  assert.doesNotMatch(JSON.stringify(scoped.hits), /wf-south|South workflow/);
});

test('scoped client citations resolve outside the search page and fail closed on ambiguous or unsafe references', async (t) => {
  const root = vault(t);
  const keep = ['src-north', 'sources/north/notes.md', 'sources/north/notes', 'notes', 'sources/_raw/orders.txt'];
  const omit = ['missing', 'south', 'shared-name', 'sources/_raw/private.txt'];
  const { rzm, calls } = inquireEngine({ rows: {
    source: [
      { kbId: 'src-north', path: 'sources/north/notes.md', products: ['north'], sourcePaths: ['sources/_raw/orders.txt'] },
      { path: 'sources/south.md', products: ['south'] },
      { path: 'sources/north/shared-name.md', products: ['north'] },
      { path: 'sources/south/shared-name.md', products: ['south'] },
      { path: 'sources/private.md', sensitivity: 'restricted', sourcePaths: ['sources/_raw/private.txt'] },
    ],
    kbClaim: [...keep, ...omit].map((ref, i) => ({
      kbId: 'claim-' + i, products: ['north'], provenanceSource: ref, passageLocator: 'L' + i, evidenceIds: [ref],
    })),
  } });
  const args = { audience: 'client', product: 'north', query: 'refund', roots: ['kbClaim'], semantic: false };
  for (const verbose of [true, false]) {
    const out = await run(root, 'inquire.js', { ...args, verbose }, rzm);
    assert.equal(out.hits.length, keep.length + omit.length);
    for (const [i, hit] of out.hits.entries()) {
      const record = verbose ? hit.record : hit;
      assert.equal(record.provenanceSource, keep[i]);
      assert.equal(record.passageLocator, i < keep.length ? 'L' + i : undefined);
      if (verbose) assert.deepEqual(record.evidenceIds, i < keep.length ? [keep[i]] : []);
    }
  }
  const query = calls.queries.find(q => q.includes('source('));
  assert.match(query, /sourcePaths/);
  assert.match(query, /products/);
  assert.doesNotMatch(query, /op: exists/);
  const incomplete = await run(root, 'inquire.js', { ...args, sourcePageSize: 0.5 }, rzm);
  assert.equal(incomplete.clientRedactionIncomplete, true);
  assert.doesNotMatch(JSON.stringify(incomplete.hits), /src-north|orders.txt|passageLocator/);
});

test('client inquiry checks relative source names, shared files and file-qualified locators', async (t) => {
  const root = vault(t);
  for (const product of ['north', 'south']) mkdirSync(join(root, 'products', product), { recursive: true });
  const shared = 'sources/_raw/joint.txt';
  const secret = 'sources/_raw/redacted.txt';
  const south = 'products/south/raw/plan.txt';
  const keep = ['call.md', './sources/north/call.md', 'north/call', shared];
  const { rzm } = inquireEngine({ rows: {
    source: [
      { kbId: 'src', path: 'sources/north/call.md', products: ['north'], sourcePaths: [shared, south, secret] },
      { path: 'sources/north/other.md', products: ['north'], sourcePaths: [shared] },
      { path: 'sources/private.md', sensitivity: 'restricted', sourcePaths: [secret] },
    ],
    kbClaim: [...keep, secret, 'src', 'src'].map((ref, i) => ({
      kbId: 'claim-' + i, products: ['north'], provenanceSource: ref, evidenceIds: i === 4 ? ['./' + ref] : [ref],
      passageLocator: i === 5 ? south + '::L3' : i === 6 ? secret + '::L4' : 'joint.txt::L1',
    })),
  } });
  const args = { audience: 'client', roots: ['kbClaim'], semantic: false };
  for (const verbose of [true, false]) {
    const out = await run(root, 'inquire.js', { ...args, kbProducts: ['north'], verbose }, rzm);
    assert.equal(out.hits.length, 7);
    for (const [i, hit] of out.hits.slice(0, keep.length).entries()) {
      const record = verbose ? hit.record : hit;
      assert.equal(record.provenanceSource, keep[i]);
      assert.equal(record.passageLocator, 'joint.txt::L1');
      if (verbose) assert.deepEqual(record.evidenceIds, [keep[i]]);
    }
    assert.doesNotMatch(JSON.stringify(out.hits), /redacted.txt|plan.txt/);
    const all = await run(root, 'inquire.js', { ...args, verbose }, rzm);
    assert.doesNotMatch(JSON.stringify(all.hits), /redacted.txt/);
  }
});

test('scoped client citations check the selected attachment and every possible default', async (t) => {
  const root = vault(t);
  for (const product of ['north', 'south']) mkdirSync(join(root, 'products', product), { recursive: true });
  const north = 'products/north/sources/_raw/receipt.txt';
  const south = 'products/south/sources/_raw/receipt.txt';
  const cases = [
    ['mixed', '1::L3', false], ['mixed', 'L3', false], ['mixed', '2::L3', true],
    ['mixed', 'receipt.txt::L3', false], ['mixed', '3::L3', false],
    ['reversed', '1::L3', true], ['reversed', 'L3', false], ['reversed', '2::L3', false],
    ['safe', 'L3', true], ['safe', 'receipt.txt::L3', true], ['safe', south + '::L3', false],
    [north, '1::L3', true], ['body', 'L3', true],
  ];
  const { rzm } = inquireEngine({ rows: {
    source: Object.entries({ mixed: [south, north], reversed: [north, south], safe: [north], body: [] })
      .map(([kbId, sourcePaths]) => ({ kbId, path: 'sources/' + kbId + '.md', products: ['north'], sourcePaths })),
    kbClaim: cases.map(([provenanceSource, passageLocator], i) => ({
      kbId: 'cl-' + i, products: ['north'], provenanceSource, passageLocator, provenanceQuoteHash: 'hash-' + i,
    })),
    assertion: [{ ...ROWS.assertion[0], provenanceSource: 'mixed', provenanceLocator: '1::L3', provenanceQuoteHash: 'hidden' }],
  } });
  for (const verbose of [true, false]) {
    const args = { audience: 'client', product: 'north', roots: ['kbClaim', 'assertion'], limit: 20, verbose };
    const out = await run(root, 'inquire.js', args, rzm);
    assert.equal(out.hits.length, cases.length + 1);
    for (const hit of out.hits) {
      const record = verbose ? hit.record : hit;
      const [source, locator, keep] = hit.root === 'kbClaim' ? cases[Number(hit.id.slice(3))] : [];
      assert.equal(record.provenanceSource, keep ? source : undefined, hit.id);
      assert.equal(record.passageLocator, keep ? locator : undefined, hit.id);
      if (!keep) {
        assert.equal(record.provenanceLocator, undefined);
        assert.equal(record.provenanceQuoteHash, undefined);
      }
    }
  }
});

// An engine for orient.js: TOTALS is each root's record count. `indexed(type)` says whether
// groupCounts answers that type; a root missing from TOTALS has no query root at all.
const TOTALS = { assertion: 7, source: 3, concept: 0, artifact: 2, kbItem: 12001, kbClaim: 40, kbRule: 5, kbAttribute: 0, kbTransition: 4, kbCheck: 1, migrationTable: 9 };
function orientEngine({ indexed = () => true, groupCounts = true } = {}) {
  const calls = { grouped: 0, paged: [] };
  const rzm = {
    async ontologyQuery({ query }) {
      if (query.includes('__type(name: "KbGraphRecord")')) {
        return { ok: true, payload: { data: { __type: { possibleTypes: GRAPH_TYPES.map((name) => ({ name })) } } } };
      }
      if (query.includes('__type(')) return { ok: true, payload: { data: { __type: null } } };
      if (query.includes('groupCounts(')) {
        calls.grouped++;
        if (!groupCounts) return { ok: true, payload: { errors: [{ message: 'Cannot query field "groupCounts" on type "Query".' }] } };
        const data = {};
        const errors = [];
        for (const [, alias, type] of query.matchAll(/(c\d+): groupCounts\(type: "(\w+)", by: \[\]\) \{ total \}/g)) {
          const name = type[0].toLowerCase() + type.slice(1);
          if (name in TOTALS && indexed(type)) data[alias] = { total: TOTALS[name] };
          else errors.push({ message: `groupCounts: type "${type}" has no typed root`, path: [alias] });
        }
        return { ok: true, payload: { data, ...(errors.length ? { errors } : {}) } };
      }
      const [, name, args] = /(\w+)\(([^)]*)\)/.exec(query);
      if (!(name in TOTALS)) return { ok: true, payload: { errors: [{ message: `Cannot query field "${name}" on type "Query".` }] } };
      if (!query.includes('__typename')) return { ok: true, payload: { data: { [name]: [] } } };
      const offset = Number(/offset: (\d+)/.exec(args)[1]);
      calls.paged.push(`${name}@${offset}`);
      const page = Math.min(5000, TOTALS[name] - offset);
      const more = offset + page < TOTALS[name];
      return { ok: true, payload: { data: { r: Array.from({ length: page }, () => ({ __typename: name })) }, extensions: { typedRoots: { r: more ? { status: 'unknown_page_bound', nextOffset: offset + page } : { status: 'complete', hasMore: false } } } } };
    },
  };
  return { rzm, calls };
}
const ABSENT_ROOTS = ['mapOfContent', 'submission', 'curationDocument', 'conflictRegistry', 'conflictEntry'];

test('orient counts every root from the index in one request and pages only what the index does not answer', async (t) => {
  const root = vault(t);
  const index = orientEngine();
  const counted = await run(root, 'orient.js', { counts: true }, index.rzm);
  assert.equal(index.calls.grouped, 1);
  assert.deepEqual(index.calls.paged, [], 'no record is read for a root the index counted');
  for (const [name, total] of Object.entries(TOTALS)) assert.deepEqual(counted.totals[name], { total, coverage: 'complete' }, name);
  for (const name of ABSENT_ROOTS) assert.match(counted.totals[name].error, /Cannot query field/, `${name} still reports the missing root`);

  // A root the index refuses (staged edits) is paged, and only that root.
  const staged = orientEngine({ indexed: (type) => type !== 'KbItem' });
  const mixed = await run(root, 'orient.js', { counts: true }, staged.rzm);
  assert.deepEqual(staged.calls.paged, ['kbItem@0', 'kbItem@5000', 'kbItem@10000']);
  assert.deepEqual(mixed.totals, counted.totals);

  // An rzm without groupCounts pages every root and reports the same totals.
  const older = orientEngine({ groupCounts: false });
  const paged = await run(root, 'orient.js', { counts: true }, older.rzm);
  assert.equal(older.calls.grouped, 1);
  assert.equal(new Set(older.calls.paged.map((call) => call.split('@')[0])).size, Object.keys(TOTALS).length);
  assert.deepEqual(paged.totals, counted.totals);

  const plain = orientEngine();
  assert.equal((await run(root, 'orient.js', {}, plain.rzm)).totals, undefined);
  assert.equal(plain.calls.grouped, 0, 'no counts are read unless asked for');
});

test('inventory reads product tags only when a product scope can exclude a record', async (t) => {
  const root = vault(t);
  const rows = [
    { path: 'assertions/a.md', kind: 'fact', products: ['alpha'] },
    { path: 'assertions/b.md', kind: 'fact', products: ['beta'] },
    { path: 'assertions/c.md', kind: 'decision', products: [] },
    { path: 'assertions/_archived/d.md', kind: 'fact', products: [] },
  ];
  const selections = [];
  const rzm = {
    async ontologyQuery({ query }) {
      if (query.includes('__type(')) return { ok: true, payload: { data: { __type: { kind: 'OBJECT', fields: ['path', 'kind', 'products'].map((name) => ({ name, type: {} })) } } } };
      const selection = /\{ r: \w+\([^)]*\) \{ (.*) \} \}/.exec(query)[1];
      selections.push(selection);
      const fields = selection.split(' ');
      return { ok: true, payload: { data: { r: rows.map((row) => Object.fromEntries(fields.map((f) => [f, row[f]]))) }, extensions: { typedRoots: { r: { status: 'complete' } } } } };
    },
  };
  const all = await run(root, 'inventory.js', { type: 'Assertion', groupBy: ['kind'], kbProducts: null }, rzm);
  assert.equal(selections.at(-1), 'path kind');
  assert.deepEqual([all.records, all.counted, all.archived, all.outOfScope], [4, 3, 1, 0]);
  assert.deepEqual(all.groups, [{ key: { kind: 'fact' }, count: 2 }, { key: { kind: 'decision' }, count: 1 }]);
  assert.equal(all.scope.productField, 'products');

  const tagged = await run(root, 'inventory.js', { type: 'Assertion', groupBy: ['products'], kbProducts: null }, rzm);
  assert.equal(selections.at(-1), 'path products', 'a field the caller groups by is still read');
  assert.equal(tagged.missing.products, 1);

  const alpha = await run(root, 'inventory.js', { type: 'Assertion', groupBy: ['kind'], kbProducts: ['alpha'] }, rzm);
  assert.equal(selections.at(-1), 'path kind products');
  assert.deepEqual([alpha.counted, alpha.archived, alpha.outOfScope], [2, 1, 1]);
});

test('inventory uses indexed String counts only when path and group coverage are complete', async (t) => {
  const root = vault(t);
  let pages = 0, archive = [], truncated = false;
  const rzm = { async ontologyQuery({query}) {
    if (query.includes('__type(')) return {ok:true, payload:{data:{__type:{kind:'OBJECT', fields:
      ['path','kind'].map(name => ({name, type:{kind:'SCALAR', name:'String'}}))}}}};
    if (query.includes('groupCounts(')) return {ok:true, payload:{data:{archive, counts:{total:3, truncated, groups:[
      {values:[['fact']], count:2}, {values:[[]], count:1},
    ]}}, extensions:{typedRoots:{archive:{status:'complete'}}}}};
    pages++;
    return {ok:true, payload:{data:{r:[{path:'a',kind:'fact'},{path:'b',kind:'fact'},
      {path:archive.length ? '_archived/c' : 'c'}]}, extensions:{typedRoots:{r:{status:'complete'}}}}};
  }};
  const count = () => run(root, 'inventory.js', {type:'Assertion',groupBy:['kind']}, rzm);
  const fast = await count();
  assert.equal(pages, 0);
  assert.deepEqual(fast.missing, {kind:1});
  truncated = true;
  assert.deepEqual(JSON.parse(JSON.stringify(await count())), JSON.parse(JSON.stringify(fast)));
  assert.equal(pages, 1);
  truncated = false;
  archive = [{path:'_archived/c'}];
  const scoped = await count();
  assert.equal(pages, 2);
  assert.deepEqual([scoped.archived,scoped.counted], [1,2]);
});

test('record focus counts duplicate incoming links without fetching unrelated field values', async (t) => {
  const root = vault(t);
  const name = 'AOKBModel_flow_single';
  const ref = { notePath: 'flow.yaml', fragment: 'record:v1:one', typeName: name };
  const target = { __typename:name, ref, title:'first', aoValue:'one', workspace:{fields:[
    {name:'v_decision', values:['yes'], links:[]},
    {name:'next', links:[{value:'unresolved',resolved:false}]},
  ]}};
  const record = ref.notePath + '#' + ref.fragment;
  const rzm = {async ontologyQuery({query}) {
    if (query.includes('__type(')) return {ok:true,payload:{data:{__type:{possibleTypes:[{name}]}}}};
    if (query.includes('node(ref:')) return {ok:true,payload:{data:{node:target}}};
    assert.doesNotMatch(query, /\b(?:values|value|title|aoValue|parentRef)\b/);
    const link = {resolved:true,ref};
    return {ok:true,payload:{data:{r:[{ref}, {ref:{...ref,fragment:'record:v1:two'},
      workspace:{fields:[{name:'next',links:[link,link]}]}}]},extensions:{typedRoots:{r:{status:'complete'}}}}};
  }};
  const result = await run(root, 'model-links.js', {record}, rzm);
  assert.deepEqual(result.in, {'flow.next':2});
  assert.deepEqual(result.decision, ['yes']);
  assert.equal(result.out[0].links[0].value, 'unresolved');
  assert.equal(result.coverage[name], 'complete');
});

test('follow-ups sorts open commitments by the day they are owed, and keeps to the chosen product', async (t) => {
  const claim = (kbId, fields) => ({ kbId, headline: kbId, status: 'open', products: ['core'], ref: { notePath: 'model/f.yaml' }, owner: [{ name: 'Sam', organization: { name: 'Acme' } }], ...fields });
  const rows = [
    claim('late', { due: '2026-12-01' }), claim('next', { due: '2026-12-20' }), claim('soon', { validFrom: '2026-12-08', when: 'this-week' }),
    claim('someday', { when: 'unspecified' }), claim('other', { due: '2026-12-01', products: ['side'] }), claim('shared', { due: '2026-12-02', products: ['*'], owner: [{ name: 'Lee', organization: { name: 'Secret Org', products: ['side'] } }] }),
  ];
  const queries = [], warnings = [];
  const rzm = { async ontologyQuery({ query }) { queries.push(query); return { ok: true, payload: { data: { kbClaim: rows }, extensions: { warnings, typedRoots: { kbClaim: { status: 'complete' } } } } }; } };
  const ids = (out) => [out.overdue, out.upcoming, out.undated].map((list) => list.map((row) => row.id));
  const root = vault(t);

  await assert.rejects(run(root, 'follow-ups.js', { audience: 'client' }, rzm), /unredacted team records/);
  const all = await run(root, 'follow-ups.js', { today: '2026-12-09', owner: 'act-sam' }, rzm);
  assert.deepEqual(ids(all), [['late', 'other', 'shared'], ['soon', 'next'], ['someday']]);
  assert.deepEqual([all.upcoming[0].owedBy, all.upcoming[0].inferred, all.upcoming[0].owner, all.gap], ['2026-12-11', true, ['Sam, Acme'], undefined]);
  assert.match(queries[0], /field: "ownerIds", op: eq, value: "act-sam"/);
  // As in every other read, a product folder wins over tags, and a record without products is shared.
  mkdirSync(join(root, 'products/side'), { recursive: true });
  rows.push(claim('filed', { due: '2026-12-03', ref: { notePath: 'model/side/f.yaml' } }), claim('untagged', { due: '2026-12-04', products: null }));
  warnings.push({ message: 'side/secret.md is stale' });
  for (const scope of [{ product: 'core' }, { products: ['core'] }, { kbProducts: ['core'] }]) {
    const out = await run(root, 'follow-ups.js', { today: '2026-12-09', ...scope }, rzm);
    assert.deepEqual(ids(out)[0], ['late', 'shared', 'untagged']);
    assert.deepEqual(out.overdue[1].owner, ["Lee, (another product's record)"]);
    assert.match(out.warnings.join(), /^1 index warnings withheld/);
  }
  for (const scope of [{ kbProducts: ['*'] }, { product: '' }]) {
    assert.equal(ids(await run(root, 'follow-ups.js', { today: '2026-12-09', ...scope }, rzm))[0].length, 5);
  }
});

test('follow-ups reaches every commitment one bounded page at a time, and never calls an unproven page the end', async (t) => {
  const claim = (kbId, owner, products, due) => ({ kbId, headline: kbId, status: 'open', due, ownerIds: [owner], products, ref: { notePath: 'model/f.yaml' }, owner: [{ name: owner, products }] });
  const rows = [
    ...Array.from({ length: 52 }, (_, i) => claim(`sam-${i + 1}`, 'act-sam', ['core'], '2026-12-20')), claim('sam-53', 'act-sam', ['core'], '2026-11-02'),
    ...Array.from({ length: 50 }, (_, i) => claim(`side-${i + 1}`, 'act-ana', ['side'], '2026-12-01')), claim('ana-core', 'act-ana', ['core'], '2026-12-02'),
  ];
  let queries = [], report = (page) => page;
  const rzm = { async ontologyQuery({ query }) {
    queries.push(query);
    const [first, offset] = ['first', 'offset'].map((name) => Number(new RegExp(`\\b${name}: (\\d+)`).exec(query)?.[1] ?? 0));
    const owner = /field: "ownerIds", op: eq, value: "([^"]+)"/.exec(query)?.[1];
    const matches = rows.filter((row) => !owner || row.ownerIds.includes(owner)), page = matches.slice(offset, offset + first);
    const hasMore = matches.length > offset + first;
    const kbClaim = report({ requestedFirst: first, returnedCount: page.length, offset, hasMore, nextOffset: hasMore ? offset + page.length : null, status: hasMore ? 'capped' : 'complete' });
    return { ok: true, payload: { data: { kbClaim: page }, extensions: { warnings: [{ message: 'side/secret.md is stale' }], typedRoots: { kbClaim } } } };
  } };
  const root = vault(t);
  const read = (input) => run(root, 'follow-ups.js', { today: '2026-12-09', ...input }, rzm);
  const ids = (out) => [...out.overdue, ...out.upcoming, ...out.undated].map((row) => row.id);

  const one = await read({ owner: 'act-sam' });
  assert.deepEqual([ids(one).length, one.nextOffset, one.overdue], [50, 50, []]);
  assert.match(one.gap, /"offset": 50/);
  const two = await read({ owner: 'act-sam', offset: one.nextOffset });
  assert.deepEqual([two.overdue.map((row) => row.id), 'nextOffset' in JSON.parse(JSON.stringify(two)), two.gap], [['sam-53'], false, undefined]);
  assert.equal(new Set([...ids(one), ...ids(two)]).size, 53);
  assert.equal(queries.length, 2, 'one read per call');

  const none = await read({ owner: 'act-ana', kbProducts: ['core'] });
  assert.deepEqual([ids(none), none.nextOffset], [[], 50]);
  assert.match(none.gap, /even if this page is empty/);
  assert.match(none.warnings.join(), /^1 index warnings withheld/);
  assert.doesNotMatch(JSON.stringify(none), /side|act-ana/);
  assert.deepEqual(ids(await read({ owner: 'act-ana', kbProducts: ['core'], offset: 50 })), ['ana-core']);

  for (const page of [undefined, { status: 'unknown_candidate_bound', nextOffset: null }, { status: 'capped', nextOffset: 50 }]) {
    report = () => page;
    const stuck = await read({ owner: 'act-sam', offset: 50 });
    assert.equal(stuck.nextOffset, undefined);
    assert.match(stuck.gap, /incomplete/);
  }

  queries = [];
  for (const offset of [null, -1, 1.5, '50', '0) { kbId } x: kbClaim(first: 5000', NaN]) await assert.rejects(read({ offset }), /offset must be a whole number/);
  assert.equal(queries.length, 0);
});

test('areas.js shows no text of a client Area whose cited claim became restricted', async (t) => {
  const area = { path: 'areas/a.md', title: 'A', kbId: 'a', parent: null, concepts: [{ path: 'concepts/c.md' }], domains: [], products: [], summarizedAt: '2026-11-15T00:00:00Z', content: '## Summary\n\nThe secret cap is nine.\n\n## Findings\n\n- The secret cap ([[assertions/a-1]]).\n', findingsSection: { citedAssertions: [{ path: 'assertions/a-1.md' }] } };
  const read = async (audience, sensitivity) => {
    const claim = { path: 'assertions/a-1.md', kbId: 'a-1', headline: 'The secret cap is nine', kind: 'fact', sensitivity, tags: [], memberConcepts: [{ path: 'concepts/c.md' }], supersededBy: [] };
    const ontologyQuery = async ({ query }) => {
      const data = {};
      if (query.startsWith('{ area(')) data.area = [{ ...area, audience }];
      else if (query.includes('resolve(ref:')) for (const [, alias] of query.matchAll(/(r\d+): resolve\(/g)) data[alias] = { found: true, path: claim.path, resolvedType: 'Assertion' };
      else if (query.startsWith('{ r: assertion(')) data.r = [claim];
      else for (const [, alias] of query.matchAll(/(\w+): groupCounts/g)) data[alias] = { total: 1, truncated: false, groups: alias === 'live' ? [{ values: [['areas/a.md'], ['live'], [], []], count: 1 }] : [] };
      return { ok: true, payload: { data } };
    };
    return JSON.stringify(await run(vault(t), 'areas.js', { area: area.path }, { ontologyQuery }));
  };
  assert.match(await read('client', null), /secret cap/);
  assert.match(await read('team', 'leadership'), /secret cap/);
  const hidden = await read('client', 'leadership');
  assert.doesNotMatch(hidden, /secret cap/);
  assert.match(hidden, /claims this audience cannot see/);
});
