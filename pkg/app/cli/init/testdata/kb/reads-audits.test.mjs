// The audit reads ask the index for only the fields and file-backed sections an answer needs.
// Every case here runs a script twice over one vault: once as written, and once against an engine
// that answers each narrowed scan with the full selection that scan used to make. Equal answers
// mean the narrow reads lost nothing.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { cpSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const scriptsDir = new URL('../../templates/starters/kb/module/scripts/', import.meta.url);
const AsyncFunction = (async () => {}).constructor;
const SCRIPTS = ['workflow-audit.js', 'thin-ice.js', 'behavior-audit.js', 'invariant-coverage.js'];
const SECTIONS = /sourcesSection|connectionsSection/;

// What each narrowed scan selected before it was narrowed.
const ASSERTION_SECTIONS =
  'sourcesSection { citations { recordedLink sources { kbId path } } } connectionsSection { supports { kbId path } refines { kbId path } grounds { kbId path } exemplifies { kbId path } implements { kbId path } contradicts { kbId path } } ref { ref notePath }';
const FULL_READ = {
  'workflow-audit.js': {
    assertion: `kbId headline abstract kind confidence attestation status sensitivity products path provenanceSource provenanceLocator provenanceQuoteHash supportsRows contradictsRows frontmatterSupports frontmatterRefines frontmatterContradicts concepts { kbId name path } ${ASSERTION_SECTIONS}`,
  },
  'thin-ice.js': {
    assertion: `kbId headline abstract kind confidence attestation status priority horizon sensitivity products path provenanceSource provenanceLocator provenanceQuoteHash supportsRows contradictsRows frontmatterSupports frontmatterRefines frontmatterContradicts concepts { kbId name path } ${ASSERTION_SECTIONS}`,
  },
  'behavior-audit.js': {
    kbItem: 'kbId kind subkind name summary status lifecycleStates formalSpecRefs codeRefs sensitivity products notePath ref { ref notePath } parentIds enforcesIds',
  },
  'invariant-coverage.js': {
    kbRule: 'kbId ruleKind title rulebook category severity condition action exception confirmationStatus appliesToSurfaceKinds sourceField targetField codeRefs sensitivity products notePath ref { ref notePath } appliesToIds sourceSystemIds targetSystemIds',
    kbItem: 'kbId kind subkind name surfaceKind mode status owner autonomy humanGate sensitivity products notePath ref { ref notePath } enforcesIds governedByIds',
    kbTransition: 'kbId transitionKind name guard effect sensitivity products notePath ref { ref notePath } behaviorIds fromStateIds eventIds toStateIds emittedByIds handledByIds enforcesIds',
    kbCheck: 'kbId checkKind title method graderKind metric targetBar observed score evalStatus latestRun verifiedCommit formalSpecRef sensitivity products notePath ref { ref notePath } subjectIds verifiesIds',
    kbClaim: 'kbId kind subkind headline statement predicate status confidence severity sensitivity products notePath ref { ref notePath } provenanceSource passageLocator provenanceQuoteHash subjectIds objectIds evidenceIds',
  },
};

const root = realpathSync(mkdtempSync(join(tmpdir(), 'kb-audits-')));
cpSync(new URL('lib/', scriptsDir), join(root, '.rhizome/modules/kb/scripts/lib'), { recursive: true });
cpSync(new URL('reads/lib/', scriptsDir), join(root, '.rhizome/modules/kb/scripts/reads/lib'), { recursive: true });
cpSync(new URL('../views/knowledge/lib/', scriptsDir), join(root, '.rhizome/modules/kb/views/knowledge/lib'), { recursive: true });
mkdirSync(join(root, '.kb/config'), { recursive: true });
const prevCwd = process.cwd();
process.chdir(root);
test.after(() => {
  process.chdir(prevCwd);
  rmSync(root, { recursive: true, force: true });
});

function parseSelection(text) {
  const tokens = text.match(/[{}]|[A-Za-z_]\w*/g) ?? [];
  let i = 0;
  const block = () => {
    const fields = {};
    while (i < tokens.length && tokens[i] !== '}') {
      const name = tokens[i++];
      if (tokens[i] === '{') {
        i++;
        fields[name] = block();
        i++;
      } else {
        fields[name] = null;
      }
    }
    return fields;
  };
  return block();
}

function project(value, fields) {
  if (Array.isArray(value)) return value.map((entry) => project(entry, fields));
  if (!fields || value == null || typeof value !== 'object') return value ?? null;
  return Object.fromEntries(Object.entries(fields).map(([name, sub]) => [name, project(value[name], sub)]));
}

// The index compares filter values trimmed and lowercased; path compares exactly.
const norm = (value) => String(value).trim().toLowerCase();
function matches(row, { field, op, value, values }) {
  const have = [row[field]].flat().filter((v) => v != null && v !== '');
  if (op === 'exists') return have.length > 0;
  const want = op === 'in' ? values : [value];
  return field === 'path' ? have.some((v) => want.includes(v)) : have.some((v) => want.map(norm).includes(norm(v)));
}

function parseFilters(args) {
  const list = /filters: \[(.*)\]\s*$/s.exec(args)?.[1];
  if (!list) return [];
  return [...list.matchAll(/\{ field: ("(?:[^"\\]|\\.)*"), op: (\w+), values?: ((?:\[.*?\])|"(?:[^"\\]|\\.)*") \}/gs)].map(
    ([, field, op, operand]) => {
      const parsed = JSON.parse(operand);
      return { field: JSON.parse(field), op, value: parsed, values: parsed };
    },
  );
}

/**
 * Returns exactly the selected fields, as the index does. `full` maps a root to the selection that
 * answers its scans instead. `fail` names roots whose every query errors; `failSections` errors only
 * the by-path section reads.
 */
function engine(vault, { full = {}, fail = [], failSections = false } = {}) {
  const calls = [];
  return {
    calls,
    async ontologyQuery({ query }) {
      if (query.includes('__type(')) {
        return { ok: true, payload: { data: { __type: { possibleTypes: (vault.projectTypes ?? []).map((name) => ({ name, fields: [{ name: 'sensitivity' }, { name: 'products' }] })) } } } };
      }
      const [, rootName, args, asked] = /^\{ r: (\w+)\((.*?)\) \{ (.*) \} \}$/s.exec(query);
      const filters = parseFilters(args);
      const byPath = filters.some((f) => f.field === 'path');
      const selection = byPath ? asked : (full[rootName] ?? asked);
      if (fail.includes(rootName) || (failSections && byPath)) {
        calls.push({ root: rootName, byPath, rows: 0, bytes: 0, sections: SECTIONS.test(selection) });
        return { ok: false, payload: { errors: [{ message: `${rootName} unavailable` }] } };
      }
      const first = Number(/first: (\d+)/.exec(args)[1]);
      const offset = Number(/offset: (\d+)/.exec(args)[1]);
      const matched = (vault[rootName] ?? []).filter((row) => filters.every((f) => matches(row, f)));
      const page = matched.slice(offset, offset + first);
      const more = offset + first < matched.length;
      const data = structuredClone(project(page, parseSelection(selection)));
      calls.push({ root: rootName, byPath, rows: page.length, bytes: Buffer.byteLength(JSON.stringify(data)), sections: SECTIONS.test(selection) });
      return {
        ok: true,
        payload: {
          data: { r: data },
          extensions: { typedRoots: { r: more ? { status: 'capped', hasMore: true, nextOffset: offset + first } : { status: 'complete', hasMore: false } } },
        },
      };
    },
  };
}

async function run(script, input, vault, { full = false, ...options } = {}) {
  writeFileSync(join(root, '.kb/config/vault.md'), `---\nproducts: [${(vault.products ?? []).join(', ')}]\n---\n`);
  const rzm = engine(vault, { ...options, full: full ? FULL_READ[script] : {} });
  const code = readFileSync(new URL(`reads/${script}`, scriptsDir), 'utf8');
  const output = await new AsyncFunction('input', 'rzm', code)(input, rzm);
  const sum = (list, key) => list.reduce((n, call) => n + call[key], 0);
  return {
    output: JSON.parse(JSON.stringify(output)),
    calls: rzm.calls,
    operations: rzm.calls.length,
    bytes: sum(rzm.calls, 'bytes'),
    sectionRows: sum(rzm.calls.filter((call) => call.sections), 'rows'),
    sectionReads: rzm.calls.filter((call) => call.sections).length,
  };
}

/** Runs the script as written and against the full reads, and requires one answer. */
async function parity(script, input, vault, options = {}) {
  const narrow = await run(script, input, vault, options);
  const whole = await run(script, input, vault, { ...options, full: true });
  assert.deepEqual(narrow.output, whole.output, `${script} ${JSON.stringify(input)}`);
  return narrow;
}

const ITEM = { kbId: null, kind: null, subkind: null, name: null, summary: null, surfaceKind: null, mode: null, order: null, status: null, maturity: null, horizon: null, owner: null, actor: null, protocol: null, direction: null, authScheme: null, autonomy: null, humanGate: null, canonicalKey: null, lifecycleStates: [], formalSpecRefs: [], guidanceRefs: [], codeRefs: [], tags: [], sensitivity: null, products: [], parentIds: [], conceptIds: [], handledByIds: [], dependsOnIds: [], enforcesIds: [], governedByIds: [], automatesIds: [], carriesIds: [] };
const CLAIM = { kbId: null, kind: null, subkind: null, headline: null, statement: null, predicate: null, status: null, confidence: null, attestation: null, severity: null, priority: null, horizon: null, optionGroup: null, decidedOn: null, deciders: [], reopeningCondition: null, observed: null, expected: null, codeRefs: [], sensitivity: null, products: [], provenanceSource: null, passageLocator: null, provenanceQuoteHash: null, provenanceSpeaker: null, provenanceSpeakerRole: null, subjectIds: [], objectIds: [], evidenceIds: [] };
const RULE = { kbId: null, ruleKind: null, title: null, rulebook: null, category: null, severity: null, condition: null, action: null, exception: null, confirmationStatus: null, appliesToSurfaceKinds: [], sourceField: null, targetField: null, codeRefs: [], sensitivity: null, products: [], appliesToIds: [], sourceSystemIds: [], targetSystemIds: [] };
const ATTRIBUTE = { kbId: null, name: null, summary: null, dataType: null, cardinality: null, keyRole: null, nullable: null, sensitivity: null, sourceSystems: [], sourceColumns: [], products: [], ownerIds: [], referencesEntityIds: [] };
const TRANSITION = { kbId: null, transitionKind: null, name: null, guard: null, effect: null, sensitivity: null, products: [], behaviorIds: [], fromStateIds: [], eventIds: [], toStateIds: [], emittedByIds: [], handledByIds: [], enforcesIds: [] };
const CHECK = { kbId: null, checkKind: null, title: null, method: null, graderKind: null, metric: null, targetBar: null, observed: null, score: null, evalStatus: null, latestRun: null, verifiedCommit: null, formalSpecRef: null, codeRefs: [], sensitivity: null, products: [], subjectIds: [], verifiesIds: [], evidenceIds: [] };
const ASSERTION = { kbId: null, headline: null, abstract: null, kind: null, confidence: null, attestation: null, status: null, priority: null, horizon: null, sensitivity: null, products: [], provenanceSource: null, provenanceLocator: null, provenanceQuoteHash: null, supportsRows: [], contradictsRows: [], frontmatterSupports: [], frontmatterRefines: [], frontmatterContradicts: [], concepts: [], sourcesSection: null, connectionsSection: null };
const CONNECTIONS = { supports: [], refines: [], grounds: [], exemplifies: [], implements: [], contradicts: [] };

const record = (shape, type, file, fields) => ({ ...shape, ...fields, notePath: file, ref: { ref: `${file}#${type}:${fields.kbId}`, notePath: file } });
const note = (shape, path, fields) => ({ ...shape, ...fields, path, ref: { ref: path, notePath: path } });
const link = (row) => ({ kbId: row.kbId, name: row.name ?? null, path: row.path });
const cite = (source) => ({ recordedLink: `[[${source.kbId}]]`, sources: [link(source)] });

/** A small vault where each kind of grounding, redaction, and scoping appears once. */
function handVault() {
  const file = 'model/core.yaml';
  const concepts = ['intake', 'billing', 'refunds'].map((id) => note({ kbId: id, name: id, headline: null, abstract: 'A concept.', aliases: [], tags: [], products: [] }, `concepts/${id}.md`, {}));
  const [intake, billing, refunds] = concepts;
  const source = [
    note({ kbId: 's-1', title: 'Kickoff', sensitivity: null, products: [], locatorScheme: null, sourceKind: 'meeting' }, 'sources/s-1.md', {}),
    note({ kbId: 's-2', title: 'Board notes', sensitivity: 'leadership', products: [], locatorScheme: null, sourceKind: 'meeting' }, 'sources/s-2.md', {}),
  ];
  const a = (id, fields) => note(ASSERTION, `assertions/${id}.md`, { kbId: id, headline: `Claim ${id}`, abstract: 'Long abstract text that no audit reads.', kind: 'fact', ...fields });
  const assertion = [
    a('a-1', { concepts: [link(intake)], sourcesSection: { citations: [cite(source[0])] }, connectionsSection: CONNECTIONS }),
    a('a-2', { concepts: [link(billing)], provenanceSource: 's-1', provenanceLocator: 'L4-L9', sourcesSection: { citations: [] }, connectionsSection: CONNECTIONS }),
    a('a-3', { concepts: [link(refunds)], sourcesSection: { citations: [] }, connectionsSection: CONNECTIONS }),
    a('a-4', { concepts: [link(refunds)], sourcesSection: { citations: [cite(source[1])] }, connectionsSection: CONNECTIONS }),
    a('a-5', { frontmatterSupports: ['[[st-ship]]'], sourcesSection: { citations: [cite(source[0])] }, connectionsSection: { ...CONNECTIONS, supports: [{ kbId: 'a-1', path: 'assertions/a-1.md' }] } }),
    a('a-6', { status: 'superseded', concepts: [link(refunds)], sourcesSection: { citations: [cite(source[0])] }, connectionsSection: CONNECTIONS }),
    // a-7 supports st-loose and contradicts it, which cancels the support.
    a('a-7', { frontmatterSupports: ['st-loose'], frontmatterContradicts: ['st-loose'], sourcesSection: { citations: [cite(source[0])] }, connectionsSection: CONNECTIONS }),
  ];
  const item = (kind, id, fields) => record(ITEM, 'KbItem', file, { kbId: id, kind, name: `${kind} ${id}`, summary: 'A long summary.', ...fields });
  const kbItem = [
    item('workflow', 'wf-order', { order: 1, enforcesIds: ['r-paid'] }),
    item('workflow', 'wf-returns', { order: 2 }),
    item('step', 'st-take', { parentIds: ['wf-order'], order: 1, actor: 'Clerk', conceptIds: ['intake'] }),
    item('step', 'st-bill', { parentIds: ['wf-order'], order: 2, handledByIds: ['c-ledger'], conceptIds: ['billing'], enforcesIds: ['r-paid'] }),
    item('step', 'st-ship', { parentIds: ['wf-order'], order: 3, actor: 'Clerk' }),
    item('step', 'st-refund', { parentIds: ['wf-returns'], order: 1, handledByIds: ['c-ledger'], conceptIds: ['refunds'] }),
    item('step', 'st-loose', { order: 9 }),
    item('component', 'c-ledger', { surfaceKind: 'api', enforcesIds: ['r-paid'] }),
    item('component', 'c-vault', { surfaceKind: 'api', sensitivity: 'restricted' }),
    item('behavior', 'b-order', { formalSpecRefs: ['specs/order.tla'], codeRefs: ['src/order.ts'], lifecycleStates: ['open', 'paid'] }),
    item('state', 's-open', { parentIds: ['b-order'] }),
    item('state', 's-paid', { parentIds: ['b-order'] }),
    item('event', 'e-pay', { parentIds: ['b-order'] }),
  ];
  const kbClaim = [
    record(CLAIM, 'KbClaim', file, { kbId: 'cl-1', kind: 'assertion', predicate: 'supports', headline: 'The ledger records payments', statement: 'A long statement.', provenanceSource: 's-1', subjectIds: ['c-ledger'] }),
    record(CLAIM, 'KbClaim', file, { kbId: 'cl-2', kind: 'tension', severity: 'high', headline: 'Refunds stall', subjectIds: ['st-refund'] }),
    record(CLAIM, 'KbClaim', file, { kbId: 'cl-3', kind: 'assertion', predicate: 'violates', headline: 'Unpaid orders ship', subjectIds: ['c-ledger'], objectIds: ['r-paid'] }),
  ];
  const kbRule = [
    record(RULE, 'KbRule', file, { kbId: 'r-paid', ruleKind: 'invariant', title: 'Ship only paid orders', severity: 'high', condition: 'order.paid', appliesToIds: ['st-ship', 'b-order'] }),
    record(RULE, 'KbRule', file, { kbId: 'r-audit', ruleKind: 'guardrail', title: 'Log every refund', severity: 'medium', appliesToSurfaceKinds: ['api'] }),
  ];
  const kbTransition = [record(TRANSITION, 'KbTransition', file, { kbId: 't-pay', name: 'Pay', guard: 'amount > 0', behaviorIds: ['b-order'], fromStateIds: ['s-open'], eventIds: ['e-pay'], toStateIds: ['s-paid'], handledByIds: ['c-ledger'], enforcesIds: ['r-paid'] })];
  const kbCheck = [record(CHECK, 'KbCheck', file, { kbId: 'k-order', checkKind: 'tla_proof', title: 'Order proof', evalStatus: 'stale', formalSpecRef: 'specs/order.tla', subjectIds: ['b-order'], verifiesIds: ['r-paid'] })];
  const kbAttribute = [record(ATTRIBUTE, 'KbAttribute', file, { kbId: 'at-id', name: 'id', keyRole: 'pk', ownerIds: ['intake'] })];
  return { products: [], kbItem, kbClaim, kbRule, kbAttribute, kbTransition, kbCheck, assertion, concept: concepts, source, conflictRegistry: [] };
}

function prng(seed) {
  let state = seed >>> 0;
  return () => {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = Math.imul(state ^ (state >>> 15), 1 | state);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

/**
 * A random vault. Ids are drawn from small pools so records reference each other often, and a hostile
 * vault also shares ids across record types, repeats ids, and names assertions after concepts.
 */
function randomVault(seed, { hostile = false } = {}) {
  const rand = prng(seed);
  const chance = (p) => rand() < p;
  const pick = (list) => list[Math.floor(rand() * list.length)];
  const some = (list, max = 2) => (list.length === 0 ? [] : Array.from({ length: Math.floor(rand() * (max + 1)) }, () => pick(list)));
  const products = chance(0.4) ? ['alpha', 'beta'] : [];
  const tagged = () => (chance(0.8) ? [] : [pick(['alpha', 'beta', '*'])]);
  const sensitivity = () => (chance(0.85) ? null : pick(['internal', 'Leadership', 'public']));
  const file = () => (products.length && chance(0.3) ? `products/${pick(products)}/model/m.yaml` : 'model/core.yaml');
  const dir = (kind) => (products.length && chance(0.3) ? `${kind}/${pick(products)}` : kind);
  const shared = ['intake', 'billing', 'refunds', 'st-1', 'wf-1'];

  const conceptIds = ['intake', 'billing', 'refunds', 'shipping', 'pricing', 'audit'];
  const concept = conceptIds.map((cid) => note({ kbId: chance(0.8) ? cid : null, name: cid, headline: null, abstract: null, aliases: [], tags: [], products: tagged() }, `${dir('concepts')}/${cid}.md`, {}));
  const source = Array.from({ length: 4 }, (_, i) => note({ kbId: `s-${i}`, title: `Source ${i}`, sensitivity: sensitivity(), products: tagged(), locatorScheme: null, sourceKind: 'meeting' }, `${dir('sources')}/s-${i}.md`, {}));
  const conceptRef = () => {
    const c = pick(concept);
    return pick([c.name, c.name, c.path, `[[${c.name}]]`, `concepts/${c.name}`]);
  };

  const stepIds = Array.from({ length: 7 }, (_, i) => `st-${i}`);
  const workflowIds = ['wf-1', 'wf-2', 'wf-3'];
  const componentIds = ['c-1', 'c-2', 'c-3'];
  const ruleIds = ['r-1', 'r-2', 'r-3', 'r-4'];
  const behaviorIds = ['b-1', 'b-2'];
  const stateIds = ['s-a', 's-b', 's-c', 'e-1', 'cmd-1'];
  const claimIds = Array.from({ length: 8 }, (_, i) => `cl-${i}`);
  const anyId = [...stepIds, ...workflowIds, ...componentIds, ...ruleIds, ...behaviorIds, ...stateIds, ...claimIds, ...conceptIds];
  const named = (list) => (hostile && chance(0.1) ? pick(shared) : pick(list));

  const kbItem = [];
  const item = (kind, kbId, fields) =>
    kbItem.push(record(ITEM, 'KbItem', file(), { kbId, kind, name: chance(0.9) ? `${kind} ${kbId}` : null, summary: 'Summary text.', status: pick([null, null, 'active', 'proposed', 'deprecated']), mode: pick([null, null, 'as_is', 'to_be']), sensitivity: sensitivity(), products: tagged(), conceptIds: chance(0.5) ? [conceptRef()] : [], enforcesIds: some(ruleIds, 1), ...fields }));
  for (const wf of workflowIds) item('workflow', hostile && chance(0.1) ? pick(shared) : wf, { order: chance(0.7) ? Math.floor(rand() * 3) : null });
  for (const st of stepIds) item(chance(0.95) ? 'step' : 'Step', named([st]), { parentIds: some(workflowIds, 2), order: chance(0.7) ? Math.floor(rand() * 4) : null, actor: chance(0.4) ? pick(['Clerk', 'Agent']) : null, handledByIds: some(componentIds, 1) });
  for (const c of componentIds) item('component', named([c]), { surfaceKind: pick([null, 'api', 'agent', 'ui']), subkind: pick([null, 'service']) });
  for (const b of behaviorIds) item('behavior', b, { formalSpecRefs: chance(0.5) ? [`specs/${b}.tla`] : [], lifecycleStates: ['open'] });
  for (const s of stateIds) item(pick(['state', 'event', 'command', 'policy']), s, { parentIds: some([...behaviorIds, ...stateIds], 1) });
  item('option', 'opt-1', {});
  item('actor', 'actor-1', {});

  const kbClaim = Array.from({ length: 8 }, (_, i) =>
    record(CLAIM, 'KbClaim', file(), {
      kbId: hostile && chance(0.15) ? pick([...stepIds, ...workflowIds]) : claimIds[i],
      kind: pick(['assertion', 'tension', 'risk', 'decision', 'hypothesis']),
      predicate: pick([null, 'supports', 'contradicts', 'enforces', 'violates', 'verifies', 'resolves']),
      status: pick([null, null, 'open', 'superseded']),
      severity: pick([null, 'low', 'high', 'critical']),
      headline: `Claim ${i}`,
      statement: 'Statement text.',
      attestation: pick([null, 'verified']),
      provenanceSource: chance(0.5) ? pick(source).kbId : null,
      passageLocator: chance(0.3) ? pick(['L1-L4', '12:04']) : null,
      provenanceQuoteHash: chance(0.2) ? 'abc' : null,
      sensitivity: sensitivity(),
      products: tagged(),
      subjectIds: some(anyId, 2),
      objectIds: some(anyId, 1),
      evidenceIds: some([...source.map((s) => s.kbId), ...anyId], 1),
    }),
  );
  const kbRule = ruleIds.map((rid) => record(RULE, 'KbRule', file(), { kbId: named([rid]), ruleKind: pick(['invariant', 'guardrail', 'business']), title: `Rule ${rid}`, rulebook: pick([null, 'core']), severity: pick([null, 'low', 'high', 'critical', 'hard']), condition: 'cond', action: 'act', appliesToSurfaceKinds: chance(0.3) ? ['api'] : [], sensitivity: sensitivity(), products: tagged(), appliesToIds: some(anyId, 2) }));
  const kbTransition = Array.from({ length: 4 }, (_, i) => record(TRANSITION, 'KbTransition', file(), { kbId: `t-${i}`, name: `T${i}`, guard: chance(0.5) ? 'g > 0' : null, effect: 'effect', sensitivity: sensitivity(), products: tagged(), behaviorIds: some(behaviorIds, 1), fromStateIds: some(stateIds, 1), eventIds: some(stateIds, 1), toStateIds: some(stateIds, 1), emittedByIds: some(componentIds, 1), handledByIds: some(componentIds, 1), enforcesIds: some(ruleIds, 1) }));
  const kbCheck = Array.from({ length: 4 }, (_, i) => record(CHECK, 'KbCheck', file(), { kbId: `k-${i}`, checkKind: pick(['tla_proof', 'eval', 'test']), title: `Check ${i}`, method: 'method', evalStatus: pick([null, 'passing', 'stale', 'failing']), formalSpecRef: chance(0.5) ? `specs/${pick(behaviorIds)}.tla` : null, codeRefs: ['src/a.ts'], sensitivity: sensitivity(), products: tagged(), subjectIds: some([...behaviorIds, ...stateIds], 1), verifiesIds: some(ruleIds, 2), evidenceIds: [] }));
  const kbAttribute = Array.from({ length: 3 }, (_, i) => record(ATTRIBUTE, 'KbAttribute', file(), { kbId: `at-${i}`, name: pick(['id', 'total']), keyRole: pick([null, 'pk']), sensitivity: sensitivity(), products: tagged(), ownerIds: some([...conceptIds, ...componentIds], 1), referencesEntityIds: some(conceptIds, 1) }));

  const assertion = [];
  const assertionCount = 6 + Math.floor(rand() * 14);
  for (let i = 0; i < assertionCount; i++) {
    // A hostile vault files some assertions under a name a concept or step also uses.
    const filed = hostile && chance(0.1) ? `n${i}/${pick(shared)}` : `a-${i}`;
    assertion.push(
      note(ASSERTION, `${dir('assertions')}/${filed}.md`, {
        kbId: chance(0.9) ? (hostile && chance(0.1) ? pick(shared) : `a-${i}`) : null,
        headline: `Assertion ${i}`,
        abstract: 'Abstract text.',
        kind: pick(['fact', 'fact', 'decision', 'question', 'tension']),
        status: pick([null, null, null, 'superseded', 'withdrawn']),
        sensitivity: sensitivity(),
        products: tagged(),
        provenanceSource: chance(0.3) ? pick(source).kbId : null,
        provenanceLocator: chance(0.4) ? pick(['L1-L4', '12:04', 'Intro']) : null,
        provenanceQuoteHash: chance(0.2) ? 'abc' : null,
        supportsRows: chance(0.1) ? [`step:${pick(stepIds)}`] : [],
        contradictsRows: chance(0.05) ? [pick(conceptIds)] : [],
        frontmatterSupports: chance(0.15) ? [pick([pick(stepIds), `[[${pick(stepIds)}|label]]`, `model/${pick(componentIds)}.md`, conceptRef()])] : [],
        frontmatterRefines: chance(0.05) ? [pick(anyId)] : [],
        frontmatterContradicts: chance(0.08) ? [pick([...stepIds, ...conceptIds])] : [],
        concepts: some(concept, 2).map(link),
        sourcesSection: chance(0.1) ? null : { citations: some(source, 2).map((s) => (chance(0.9) ? cite(s) : { recordedLink: 'Hallway talk', sources: [] })) },
      }),
    );
  }
  for (const a of assertion) {
    const others = () => some(assertion, 1).map(link);
    a.connectionsSection = chance(0.1) ? null : { supports: others(), refines: [], grounds: chance(0.2) ? others() : [], exemplifies: [], implements: [], contradicts: chance(0.2) ? others() : [] };
  }
  const conflictRegistry = chance(0.5)
    ? [{ path: '.kb/curation/_conflicts.md', ref: { ref: '.kb/curation/_conflicts.md', notePath: '.kb/curation/_conflicts.md' }, groups: [{ title: 'Open', entries: [{ title: 'cf-1 Pricing', fields: [{ label: 'Impact', value: pick(['blocking', 'non-blocking']) }], assertions: some(assertion, 2).map((a) => ({ kbId: a.kbId, path: a.path })) }] }] }]
    : [];
  const kbWidget = chance(0.3) ? [{ __typename: 'KbWidget', kbId: 'w-1', title: 'Widget', sensitivity: sensitivity(), products: tagged(), ref: { ref: 'model/core.yaml#KbWidget:w-1', notePath: 'model/core.yaml' } }] : [];
  return { products, projectTypes: kbWidget.length ? ['KbWidget'] : [], kbItem, kbClaim, kbRule, kbAttribute, kbTransition, kbCheck, assertion, concept, source, conflictRegistry, kbWidget };
}

/** The inputs a random vault is audited with. */
function inputsFor(vault, rand) {
  const pick = (list) => list[Math.floor(rand() * list.length)];
  const scope = vault.products.length && rand() < 0.5 ? { kbProducts: [pick(vault.products)] } : {};
  const audience = rand() < 0.4 ? { audience: 'client' } : {};
  const paging = rand() < 0.3 ? { pageSize: 1 + Math.floor(rand() * 5), maxPages: rand() < 0.5 ? 2 : 20 } : {};
  const base = { ...scope, ...audience, ...paging, ...(rand() < 0.3 ? { verbose: true } : {}) };
  const ids = vault.kbItem.map((item) => item.kbId);
  return {
    'workflow-audit.js': [base, { ...base, workflowId: pick(ids) }, { ...base, workflowId: pick(vault.kbItem.filter((i) => i.kind === 'workflow')).kbId }],
    'thin-ice.js': [base, { ...base, focus: 'billing', packetOnly: rand() < 0.3 }],
    'behavior-audit.js': [base, { ...base, behaviorId: pick(ids) }],
    'invariant-coverage.js': [base, { ...base, severity: pick(['high', 'critical']) }, { ...base, ruleKind: 'invariant' }],
  };
}

test('every audit gives the same answer from narrow reads as from full reads', async () => {
  const vault = handVault();
  for (const audience of ['internal', 'client']) {
    for (const verbose of [false, true]) {
      await parity('workflow-audit.js', { audience, verbose }, vault);
      await parity('workflow-audit.js', { audience, verbose, workflowId: 'wf-order' }, vault);
      await parity('thin-ice.js', { audience, verbose }, vault);
      await parity('behavior-audit.js', { audience, behaviorId: 'b-order' }, vault);
      await parity('behavior-audit.js', { audience }, vault);
      await parity('invariant-coverage.js', { audience, severity: 'high' }, vault);
      await parity('invariant-coverage.js', { audience }, vault);
    }
  }
});

test('a workflow audit reports grounding, redaction, and flags from the sections it chose to read', async () => {
  const vault = handVault();
  const { output } = await run('workflow-audit.js', { workflowId: 'wf-order' }, vault, {});
  const [workflow] = output.workflows;
  assert.deepEqual(workflow.steps.map((s) => [s.id, s.grounded]), [['st-take', true], ['st-bill', true], ['st-ship', true]]);
  assert.deepEqual(output.flags.map((f) => f.code), [], 'every step of the workflow is grounded and has an actor or handler');
  assert.deepEqual(output.coverage.assertion, { status: 'complete', count: 7, truncated: false });

  const returns = await run('workflow-audit.js', { workflowId: 'wf-returns' }, vault, {});
  assert.deepEqual(returns.output.workflows[0].steps.map((s) => [s.id, s.grounded]), [['st-refund', true]], 'a-4 cites a source');
  const client = await run('workflow-audit.js', { workflowId: 'wf-returns', audience: 'client' }, vault, {});
  assert.deepEqual(client.output.workflows[0].steps.map((s) => [s.id, s.grounded]), [['st-refund', false]], "a-4's only citation is a leadership source");
  assert.deepEqual(client.output.flags.map((f) => [f.code, f.subjectRef]), [['CONTESTED_STEP', 'st-refund'], ['UNGROUNDED_STEP', 'st-refund']]);
});

test('a targeted workflow audit reads sections only for the assertions that could ground its steps', async () => {
  const vault = handVault();
  const [intake, , refunds] = vault.concept;
  // A question never grounds a step, and its recorded provenance means its citations cannot matter.
  vault.assertion.unshift(note(ASSERTION, 'assertions/q-1.md', { kbId: 'q-1', headline: 'Open question', kind: 'question', provenanceSource: 's-1', concepts: [link(intake)], sourcesSection: { citations: [cite(vault.source[0])] }, connectionsSection: CONNECTIONS }));
  // Bulk the vault with cited assertions about a concept no step of the workflow names.
  for (let i = 0; i < 400; i++) {
    vault.assertion.push(note(ASSERTION, `assertions/bulk-${i}.md`, { kbId: `bulk-${i}`, headline: `Bulk ${i}`, abstract: 'Long abstract text that no audit reads.', kind: 'fact', concepts: [link(refunds)], sourcesSection: { citations: [cite(vault.source[0])] }, connectionsSection: CONNECTIONS }));
  }
  const narrow = await parity('workflow-audit.js', { workflowId: 'wf-order' }, vault);
  // st-take needs a-1's citation. st-bill is grounded by a-2's recorded provenance, st-ship by a-5's.
  assert.deepEqual(narrow.calls.filter((c) => c.sections).map((c) => [c.root, c.byPath, c.rows]), [['assertion', true, 2]]);
  const whole = await run('workflow-audit.js', {}, vault, {});
  assert.ok(whole.sectionRows <= 6, `a full audit reads a few sections per open target, read ${whole.sectionRows}`);
  assert.equal(narrow.output.coverage.assertion.count, 408, 'the scan still counts every assertion');
});

test('a step a claim already grounds needs no assertion read', async () => {
  const vault = handVault();
  vault.kbClaim.push(record(CLAIM, 'KbClaim', 'model/core.yaml', { kbId: 'cl-4', kind: 'assertion', predicate: 'supports', headline: 'Clerks take orders', provenanceSource: 's-1', subjectIds: ['st-take'] }));
  const narrow = await parity('workflow-audit.js', { workflowId: 'wf-order' }, vault);
  assert.equal(narrow.sectionRows, 1, 'only a-5, for st-ship');
  // A claim without provenance or evidence grounds nothing, so a-1 is read again.
  vault.kbClaim.at(-1).provenanceSource = null;
  assert.equal((await parity('workflow-audit.js', { workflowId: 'wf-order' }, vault)).sectionRows, 2);
});

test('an audit whose steps need no citation reads no section at all', async () => {
  const vault = handVault();
  const only = (ids) => ({ ...vault, kbItem: vault.kbItem.filter((item) => item.kind !== 'step' || ids.includes(item.kbId)) });
  // st-bill is grounded by recorded provenance and st-loose names no concept, so no citation can matter.
  const provenance = await parity('workflow-audit.js', {}, only(['st-bill', 'st-loose']));
  assert.equal(provenance.sectionReads, 0);
  assert.deepEqual(provenance.output.unassignedSteps.map((s) => [s.id, s.grounded]), [['st-loose', false]]);
  const empty = await parity('workflow-audit.js', {}, { ...vault, kbItem: [] });
  assert.equal(empty.sectionReads, 0);
  const noAssertions = await parity('thin-ice.js', {}, { ...vault, assertion: [] });
  assert.equal(noAssertions.sectionReads, 0);
  // With the source lookup down, client redaction drops every citation, so none is worth reading.
  const redacted = await parity('workflow-audit.js', { audience: 'client' }, vault, { fail: ['source'] });
  assert.equal(redacted.sectionReads, 0);
  assert.equal(redacted.output.clientRedactionIncomplete, true);
});

test('an assertion named like a grounding target makes the audit read every section', async () => {
  const vault = handVault();
  // a-8 is filed under the concept's name. a-9 has provenance and supports it, which grounds st-take.
  vault.assertion = vault.assertion.filter((a) => a.kbId !== 'a-1');
  vault.assertion.push(
    note(ASSERTION, 'assertions/intake.md', { kbId: 'a-8', headline: 'Filed as intake', kind: 'fact', sourcesSection: { citations: [] }, connectionsSection: CONNECTIONS }),
    note(ASSERTION, 'assertions/a-9.md', { kbId: 'a-9', headline: 'Supports a-8', kind: 'fact', provenanceSource: 's-1', sourcesSection: { citations: [] }, connectionsSection: { ...CONNECTIONS, supports: [{ kbId: 'a-8', path: 'assertions/intake.md' }] } }),
  );
  const narrow = await parity('workflow-audit.js', { workflowId: 'wf-order' }, vault);
  assert.equal(narrow.output.workflows[0].steps.find((s) => s.id === 'st-take').grounded, true);
  assert.equal(narrow.sectionRows, vault.assertion.length);
});

test('an assertion filed under a concept\'s id can cancel grounding a step reaches by the concept\'s file name', async () => {
  const vault = handVault();
  // st-take names the concept by file name, and the concept's id differs. a-1 links the concept and
  // contradicts an assertion filed under the concept's id, which cancels a-1's support for the concept.
  const [intake] = vault.concept;
  intake.kbId = 'c-intake';
  const [a1] = vault.assertion;
  a1.concepts = [link(intake)];
  a1.connectionsSection = { ...CONNECTIONS, contradicts: [{ kbId: 'a-8', path: 'assertions/c-intake.md' }] };
  vault.assertion.push(note(ASSERTION, 'assertions/c-intake.md', { kbId: 'a-8', headline: 'Filed as c-intake', kind: 'fact', sourcesSection: { citations: [] }, connectionsSection: CONNECTIONS }));
  const narrow = await parity('workflow-audit.js', { workflowId: 'wf-order' }, vault);
  assert.equal(narrow.output.workflows[0].steps.find((s) => s.id === 'st-take').grounded, false);
  await parity('thin-ice.js', {}, vault);
});

test('a scan cut short by its page limit reads every section it has', async () => {
  const vault = handVault();
  // a-9 supports an assertion filed under the concept's name. The page limit hides that assertion,
  // so only a-9's Connections section can show the link.
  const filler = vault.assertion.filter((a) => a.kbId !== 'a-1');
  vault.assertion = [
    note(ASSERTION, 'assertions/a-9.md', { kbId: 'a-9', headline: 'Supports a-8', kind: 'fact', provenanceSource: 's-1', sourcesSection: { citations: [] }, connectionsSection: { ...CONNECTIONS, supports: [{ kbId: 'a-8', path: 'assertions/intake.md' }] } }),
    ...filler,
    note(ASSERTION, 'assertions/a-10.md', { kbId: 'a-10', headline: 'Filler', kind: 'fact', sourcesSection: { citations: [] }, connectionsSection: CONNECTIONS }),
    note(ASSERTION, 'assertions/intake.md', { kbId: 'a-8', headline: 'Filed as intake', kind: 'fact', sourcesSection: { citations: [] }, connectionsSection: CONNECTIONS }),
  ];
  const narrow = await parity('workflow-audit.js', { workflowId: 'wf-order', pageSize: 4, maxPages: 2 }, vault);
  assert.deepEqual(narrow.output.coverage.assertion, { status: 'capped', count: 8, truncated: true });
  assert.equal(narrow.output.workflows[0].steps.find((s) => s.id === 'st-take').grounded, true);
});

test('a targeted audit reads what a reported flag about another workflow\'s step depends on', async () => {
  const vault = handVault();
  // An ungrounded claim that shares a step id of the target workflow supports a step of another one.
  // A flag about that other step would cite the claim, so the audit reports it.
  vault.kbClaim.push(record(CLAIM, 'KbClaim', 'model/core.yaml', { kbId: 'st-take', kind: 'assertion', predicate: 'supports', headline: 'Refunds follow intake', subjectIds: ['st-refund'] }));
  const narrow = await parity('workflow-audit.js', { workflowId: 'wf-order' }, vault);
  assert.deepEqual(narrow.output.flags.filter((f) => f.subjectRef === 'st-refund'), [], 'a-4 cites a source, so st-refund is grounded');
});

test('a client audit reads the citation a restricted assertion would have covered', async () => {
  const vault = handVault();
  const [intake] = vault.concept;
  vault.assertion.unshift(note(ASSERTION, 'assertions/a-r.md', { kbId: 'a-r', headline: 'Restricted', kind: 'fact', sensitivity: 'restricted', provenanceSource: 's-1', concepts: [link(intake)], sourcesSection: { citations: [] }, connectionsSection: CONNECTIONS }));
  const narrow = await parity('workflow-audit.js', { workflowId: 'wf-order', audience: 'client' }, vault);
  assert.equal(narrow.output.workflows[0].steps.find((s) => s.id === 'st-take').grounded, true, 'a-1 cites a public source');
  await parity('thin-ice.js', { audience: 'client', verbose: true }, vault);
});

test('records without a kbId keep their ref identity in every audit', async () => {
  const vault = handVault();
  const noteRef = (path) => ({ ref: JSON.stringify({ note: path }), notePath: path });
  // A restricted assertion that a step names by its ref, and a public one flagged by its ref.
  vault.assertion.push(
    { ...note(ASSERTION, 'assertions/secret#1.md', { headline: 'Secret', kind: 'fact', sensitivity: 'restricted' }), ref: noteRef('assertions/secret#1.md') },
    { ...note(ASSERTION, 'assertions/quote#1.md', { headline: 'Quoted', kind: 'fact', provenanceSource: 's-1', provenanceLocator: 'L1-L2' }), ref: noteRef('assertions/quote#1.md') },
  );
  vault.kbItem.find((item) => item.kbId === 'st-loose').conceptIds = [noteRef('assertions/secret#1.md').ref];
  vault.kbRule.push({ ...record(RULE, 'KbRule', 'model/core.yaml', { ruleKind: 'invariant', title: 'Unnamed rule' }), ref: { ref: 'model/core.yaml#KbRule:2', notePath: 'model/core.yaml' } });

  const client = await parity('workflow-audit.js', { audience: 'client', verbose: true }, vault);
  assert.deepEqual(client.output.unassignedSteps[0].item.conceptIds, [], 'the reference to the restricted assertion is stripped');
  const thinIce = await parity('thin-ice.js', {}, vault);
  assert.ok(thinIce.output.report.findings.some((f) => f.subjectRef === noteRef('assertions/quote#1.md').ref));
  const matrix = await parity('invariant-coverage.js', {}, vault);
  assert.ok(matrix.output.rows.some((row) => row.ruleId === 'model/core.yaml#KbRule:2'));
});

test('a failed section read is disclosed as a truncated assertion root', async () => {
  const { output } = await run('workflow-audit.js', { workflowId: 'wf-order' }, handVault(), { failSections: true });
  assert.equal(output.truncated, true);
  assert.deepEqual(output.truncatedRoots, ['assertion']);
  assert.deepEqual(output.coverage.assertion, { status: 'error', count: 7, truncated: true, error: 'assertion unavailable' });
  const thinIce = await run('thin-ice.js', {}, handVault(), { failSections: true });
  assert.deepEqual(thinIce.output.truncatedRoots, ['assertion']);
  assert.equal(thinIce.output.report.countsByCode.TRUNCATED_READ, 1);
});

test('narrow reads move fewer bytes than full reads and read sections only by path', async () => {
  const vault = handVault();
  for (const [script, input] of [['workflow-audit.js', { workflowId: 'wf-order' }], ['thin-ice.js', {}], ['behavior-audit.js', {}], ['invariant-coverage.js', {}]]) {
    const narrow = await run(script, input, vault);
    const whole = await run(script, input, vault, { full: true });
    assert.ok(narrow.bytes < whole.bytes, `${script} read ${narrow.bytes} of ${whole.bytes} bytes`);
    assert.ok(narrow.calls.every((call) => !call.sections || call.byPath), `${script} reads sections by path only`);
  }
});

test('random vaults, scopes, audiences, and page limits keep narrow reads equal to full reads', async () => {
  let cases = 0;
  for (let seed = 1; seed <= 60; seed++) {
    const vault = randomVault(seed, { hostile: seed % 3 === 0 });
    const inputs = inputsFor(vault, prng(seed * 7919));
    for (const script of SCRIPTS) {
      for (const input of inputs[script]) {
        const { output } = await parity(script, input, vault, seed % 10 === 0 ? { fail: ['source'] } : {});
        // Both runs read sections, so only this shows a section read that came up short.
        if (!input.pageSize && output.coverage.assertion) assert.equal(output.coverage.assertion.truncated, false);
        cases++;
      }
    }
  }
  assert.ok(cases >= 600);
});
