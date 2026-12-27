import assert from 'node:assert/strict';
import { execFile, execFileSync, spawnSync } from 'node:child_process';
import { existsSync } from 'node:fs';
import {
  cpSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  realpathSync,
  rmSync,
  utimesSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import {
  applyModelBatch,
  auditVaultGraph,
  citePassage,
  linkModelNodes,
  parseModelYaml,
  queryVaultGraph,
  serializeModelYaml,
  supersedeClaim,
  traverseVaultGraph,
} from '../../templates/starters/kb/module/scripts/kb-graph.mjs';
import { computeQuoteHash } from '../../templates/starters/kb/module/scripts/verify-quotes.mjs';
import { enforceByteBudget } from '../../templates/starters/kb/module/scripts/reads/lib/kb-read.mjs';
import * as modelingTs from '../../templates/starters/kb/module/views/knowledge/lib/modeling.ts';

const kbGraphScript = fileURLToPath(
  new URL('../../templates/starters/kb/module/scripts/kb-graph.mjs', import.meta.url),
);
const readsDir = new URL('../../templates/starters/kb/module/scripts/reads/', import.meta.url);
const scriptLibDir = new URL('../../templates/starters/kb/module/scripts/lib/', import.meta.url);
const viewsLibDir = new URL('../../templates/starters/kb/module/views/knowledge/lib/', import.meta.url);
const AsyncFunction = (async () => {}).constructor;

function makeTempVault(t, prefix = 'ao-kb-graph-') {
  const root = realpathSync(mkdtempSync(join(tmpdir(), prefix)));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  return root;
}

test('YAML serializer & parser round-trip all 6 record types, nested provenance, multiline strings, and Tier 2 collections', () => {
  const doc = {
    items: [
      {
        id: 'wf-checkout',
        kind: 'workflow',
        name: 'Checkout: Primary Flow',
        summary: 'Handles cart -> payment\nacross two services',
        order: 1,
        tags: ['payments', 'v2'],
        products: ['shop'],
      },
    ],
    claims: [
      {
        id: 'cl-001',
        kind: 'relation',
        headline: 'Step "1" enforces #non-negative rule',
        predicate: 'enforces',
        status: 'active',
        provenance: {
          source: 's-001',
          locator: 'L1-L4',
          quote_hash: 'sha256:abcdef0123456789',
          speaker: 'Alex, VP Eng',
          speaker_role: 'stakeholder',
          extracted_by: 'agent@test',
        },
        subjects: ['step-1'],
        objects: ['rule-1'],
      },
    ],
    rules: [
      {
        id: 'rule-1',
        ruleKind: 'invariant',
        title: 'No negative balance',
        severity: 'critical',
        appliesToSurfaceKinds: ['api', 'mcp_server'],
      },
    ],
    attributes: [
      {
        id: 'attr-total',
        name: 'total_cents',
        dataType: 'bigint',
        nullable: false,
        keyRole: 'attr',
        sourceColumns: ['erp.orders.total', 'stripe.charges.amount'],
        owner: ['ent-order'],
        referencesEntity: ['ent-currency'],
      },
    ],
    transitions: [
      {
        id: 'tr-pay',
        transitionKind: 'state_transition',
        name: 'Authorize Payment',
        guard: 'amount > 0',
        behavior: ['beh-order'],
        fromState: ['st-draft'],
        event: ['ev-submit'],
        toState: ['st-authorized'],
        enforces: ['rule-1'],
      },
    ],
    checks: [
      {
        id: 'chk-tla',
        checkKind: 'tla_proof',
        title: 'Checkout TLA+ Safety',
        evalStatus: 'passing',
        subjects: ['beh-order'],
        verifies: ['rule-1'],
      },
    ],
    migrationTables: [
      {
        id: 'tbl-legacy-orders',
        rowCount: 42000,
        active: true,
        notes: null,
      },
    ],
  };

  const yaml = serializeModelYaml(doc);
  const parsed = parseModelYaml(yaml);
  assert.deepEqual(parsed, doc);

  // Also test parsing block scalars (`|` and `>`) and flow maps/arrays
  const handAuthored = [
    '# Comment line',
    'claims:',
    '  - id: cl-block',
    '    headline: |-',
    '      Line one',
    '      Line two',
    '    provenance: { source: "s-1", locator: "L2-L3" }',
    '    subjects:',
    '      - item-a',
    '      - item-b',
  ].join('\n');
  const parsedHand = parseModelYaml(handAuthored);
  assert.equal(parsedHand.claims[0].headline, 'Line one\nLine two');
  assert.deepEqual(parsedHand.claims[0].provenance, { source: 's-1', locator: 'L2-L3' });
  assert.deepEqual(parsedHand.claims[0].subjects, ['item-a', 'item-b']);
});

test('apply enforces idempotent upsert, duplicate-ID refusal, canonical predicates + modeling_convention, kind profiles, optimistic hash, and auto quote_hash', async (t) => {
  const root = makeTempVault(t);
  mkdirSync(join(root, 'sources/_raw/meetings'), { recursive: true });
  mkdirSync(join(root, 'sources'), { recursive: true });

  writeFileSync(
    join(root, 'sources/_raw/meetings/sync.txt'),
    'Line 1: Intro\nLine 2: Checkout must never debit a negative amount.\nLine 3: End\n',
  );
  writeFileSync(
    join(root, 'sources/sync.md'),
    '---\nid: "s-sync"\npath: "sources/_raw/meetings/sync.txt"\nlocator_scheme: "line"\n---\n# Sync\n',
  );

  // 1. Initial apply with expectedHash: "empty" + auto quote_hash + step missing parent warning + decision warning
  const first = await applyModelBatch(root, {
    file: 'model/checkout.yaml',
    expectedHash: 'empty',
    payload: {
      items: [
        { id: 'wf-checkout', kind: 'workflow', name: 'Checkout Flow' },
        { id: 'step-orphan', kind: 'step', name: 'Loose Step', order: 1 },
      ],
      claims: [
        {
          id: 'cl-rule-ground',
          kind: 'assertion',
          headline: 'Checkout forbids negative debits',
          predicate: 'supports',
          subjects: ['wf-checkout'],
          provenance: { source: 's-sync', locator: 'L2-L2' },
        },
        {
          id: 'cl-decision-incomplete',
          kind: 'decision',
          headline: 'Use Stripe',
          subjects: ['wf-checkout'],
        },
      ],
    },
  });

  assert.equal(first.ok, true);
  assert.equal(first.inserted, 4);
  assert.equal(first.updated, 0);
  assert.equal(first.totalRecords, 4);
  assert.match(first.revisionHash, /^sha256:[0-9a-f]{64}$/);
  assert.ok(first.warnings.some((w) => w.code === 'STEP_MISSING_PARENT'));
  assert.ok(first.warnings.some((w) => w.code === 'DECISION_PROFILE_INCOMPLETE'));

  // Verify automatic quote_hash was computed and persisted!
  const written = parseModelYaml(readFileSync(join(root, 'model/checkout.yaml'), 'utf8'));
  const expectedHash = computeQuoteHash('Line 2: Checkout must never debit a negative amount.');
  assert.equal(written.claims[0].provenance.quote_hash, expectedHash);

  // 2. Stale optimistic concurrency hash MUST fail with kb_conflict_stale_revision
  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'model/checkout.yaml',
        expectedHash: 'sha256:0000000000000000000000000000000000000000000000000000000000000000',
        payload: { items: [{ id: 'wf-checkout', kind: 'workflow', name: 'Updated' }] },
      }),
    (err) => err.code === 'kb_conflict_stale_revision' && /kb_conflict_stale_revision/.test(err.message),
  );

  // 3. Idempotent upsert with matching expectedHash updates in place
  const second = await applyModelBatch(root, {
    file: 'model/checkout.yaml',
    expectedHash: first.revisionHash,
    payload: {
      items: [{ id: 'step-orphan', kind: 'step', name: 'Attached Step', order: 1, parent: ['wf-checkout'] }],
    },
  });
  assert.equal(second.inserted, 0);
  assert.equal(second.updated, 1);
  assert.equal(second.totalRecords, 4);
  assert.equal(second.warnings.length, 0);

  // 4. Duplicate ID within batch is refused
  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'model/checkout.yaml',
        payload: {
          items: [
            { id: 'dup-1', kind: 'component', name: 'A' },
            { id: 'dup-1', kind: 'component', name: 'B' },
          ],
        },
      }),
    /kb_duplicate_id/,
  );

  // 5. Inserting existing ID into wrong collection is refused
  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'model/checkout.yaml',
        payload: {
          rules: [{ id: 'wf-checkout', ruleKind: 'invariant', title: 'Wrong collection' }],
        },
      }),
    /kb_collection_conflict/,
  );

  // 6. Specimen claim without observed or expected is refused
  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'model/checkout.yaml',
        payload: {
          claims: [{ id: 'cl-spec-bad', kind: 'specimen', headline: 'Missing both' }],
        },
      }),
    /kb_invalid_specimen/,
  );

  // 7. Unknown predicate is refused until declared by a KbRule(ruleKind: "modeling_convention")
  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'model/checkout.yaml',
        payload: {
          claims: [
            {
              id: 'cl-custom-pred',
              kind: 'relation',
              predicate: 'escalates_to',
              subjects: ['step-orphan'],
              objects: ['wf-checkout'],
            },
          ],
        },
      }),
    /kb_invalid_predicate/,
  );

  const withConvention = await applyModelBatch(root, {
    file: 'model/checkout.yaml',
    payload: {
      rules: [
        {
          id: 'rule-conv-1',
          ruleKind: 'modeling_convention',
          title: 'Allow escalates_to predicate',
          action: 'Allow custom predicate `escalates_to` for escalation routing.',
        },
      ],
      claims: [
        {
          id: 'cl-custom-pred',
          kind: 'relation',
          predicate: 'escalates_to',
          subjects: ['step-orphan'],
          objects: ['wf-checkout'],
        },
      ],
    },
  });
  assert.equal(withConvention.ok, true);
  assert.equal(withConvention.inserted, 2);

  // 8. CLI --batch JSONL stdin mode
  const jsonl = [
    JSON.stringify({ collection: 'items', id: 'comp-api', kind: 'component', surfaceKind: 'api', name: 'API' }),
    JSON.stringify({ collection: 'rules', id: 'rule-nonneg', ruleKind: 'invariant', title: 'Non-negative', severity: 'critical' }),
  ].join('\n');
  const cliBatchOut = execFileSync(
    process.execPath,
    [kbGraphScript, 'apply', '--root', root, '--file', 'model/checkout.yaml', '--batch'],
    { input: jsonl, encoding: 'utf8' },
  );
  const batchRes = JSON.parse(cliBatchOut);
  assert.equal(batchRes.ok, true);
  assert.equal(batchRes.inserted, 2);
});

test('apply refuses cross-product references from products/alpha/model to products/beta/model', async (t) => {
  const root = makeTempVault(t);
  await applyModelBatch(root, {
    file: 'products/beta/model/core.yaml',
    payload: {
      items: [{ id: 'beta-svc', kind: 'component', name: 'Beta Service' }],
    },
  });

  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'products/alpha/model/core.yaml',
        payload: {
          items: [
            {
              id: 'alpha-svc',
              kind: 'component',
              name: 'Alpha Service',
              dependsOn: ['beta-svc'],
            },
          ],
        },
      }),
    /kb_cross_product_ref/,
  );

  // Referencing a shared root item is allowed
  await applyModelBatch(root, {
    file: 'model/shared.yaml',
    payload: {
      items: [{ id: 'shared-auth', kind: 'component', name: 'Shared Auth', products: ['*'] }],
    },
  });
  const okAlpha = await applyModelBatch(root, {
    file: 'products/alpha/model/core.yaml',
    payload: {
      items: [
        {
          id: 'alpha-svc',
          kind: 'component',
          name: 'Alpha Service',
          dependsOn: ['shared-auth'],
        },
      ],
    },
  });
  assert.equal(okAlpha.ok, true);
});

test('link, cite, supersede, standalone query, standalone traverse, and standalone audit + JudgePacket', async (t) => {
  const root = makeTempVault(t);
  mkdirSync(join(root, 'sources/_raw/notes'), { recursive: true });
  mkdirSync(join(root, 'sources'), { recursive: true });
  mkdirSync(join(root, 'assertions'), { recursive: true });
  mkdirSync(join(root, 'concepts'), { recursive: true });

  writeFileSync(
    join(root, 'sources/_raw/notes/interview.txt'),
    'Speaker: Payments require idempotency keys.\nSpeaker: Retries must not double-charge.\n',
  );
  writeFileSync(
    join(root, 'sources/interview.md'),
    '---\nid: "s-interview"\npath: "sources/_raw/notes/interview.txt"\nlocator_scheme: "line"\n---\n# Interview\n',
  );
  writeFileSync(
    join(root, 'concepts/idempotency.md'),
    '---\nid: "c-idempotency"\nname: "Idempotency"\n---\n# Idempotency\n',
  );
  const line1Hash = computeQuoteHash('Speaker: Payments require idempotency keys.');
  writeFileSync(
    join(root, 'assertions/idempotency-required.md'),
    [
      '---',
      'id: "a-idem-1"',
      'headline: "Payments require idempotency keys"',
      'provenance:',
      '  source: "s-interview"',
      '  locator: "L1-L1"',
      `  quote_hash: "${line1Hash}"`,
      '---',
      'Payments require idempotency keys. See [[idempotency]].',
      '',
      '## Sources',
      '- [[interview]]',
      '',
    ].join('\n'),
  );

  // Build graph via apply + link + supersede
  await applyModelBatch(root, {
    file: 'model/payments.yaml',
    payload: {
      items: [
        { id: 'wf-pay', kind: 'workflow', name: 'Payment Flow' },
        { id: 'step-charge', kind: 'step', name: 'Charge Card', order: 1, actor: 'Billing', parent: ['wf-pay'], handledBy: ['comp-mcp'] },
        { id: 'comp-mcp', kind: 'component', name: 'Billing MCP Server', surfaceKind: 'mcp_server', autonomy: 'tool_assisted', enforces: ['rule-idem'] },
        { id: 'comp-api', kind: 'component', name: 'Billing API', surfaceKind: 'api' },
        { id: 'beh-charge', kind: 'behavior', name: 'Charge State Machine', formalSpecRefs: ['specs/charge.tla'] },
        { id: 'st-pending', kind: 'state', name: 'Pending' },
        { id: 'st-charged', kind: 'state', name: 'Charged' },
        { id: 'st-orphan', kind: 'state', name: 'Orphan State' },
      ],
      rules: [
        {
          id: 'rule-idem',
          ruleKind: 'invariant',
          title: 'Idempotent charge execution',
          severity: 'critical',
          appliesToSurfaceKinds: ['api', 'mcp_server'],
          appliesTo: ['comp-mcp', 'comp-api'],
        },
      ],
      transitions: [
        {
          id: 'tr-charge',
          transitionKind: 'state_transition',
          name: 'Execute Charge',
          guard: 'idempotency_key_unused',
          behavior: ['beh-charge'],
          fromState: ['st-pending'],
          toState: ['st-charged'],
          handledBy: ['comp-mcp'],
          enforces: ['rule-idem'],
        },
      ],
      checks: [
        {
          id: 'chk-tla-charge',
          checkKind: 'tla_proof',
          title: 'Charge TLA+ Proof',
          evalStatus: 'stale',
          formalSpecRef: 'specs/charge.tla',
          subjects: ['beh-charge'],
          verifies: ['rule-idem'],
        },
      ],
      claims: [
        {
          id: 'cl-old-charge',
          kind: 'assertion',
          headline: 'Old charge assumption',
          status: 'active',
          subjects: ['step-charge'],
          evidence: ['a-idem-1'],
        },
      ],
    },
  });

  // 1. `link` creates reified edge with automatic quote_hash
  const linkRes = await linkModelNodes(root, {
    file: 'model/payments.yaml',
    id: 'cl-new-charge',
    from: 'step-charge',
    predicate: 'supports',
    to: 'rule-idem',
    headline: 'Charge step enforces idempotency',
    source: 's-interview',
    locator: 'L2-L2',
    confidence: 'high',
  });
  assert.equal(linkRes.ok, true);

  // 2. `cite` computes, verifies, and detects mismatches
  const citeComputed = await citePassage(root, { source: 's-interview', locator: 'L2-L2' });
  assert.equal(citeComputed.status, 'computed');
  assert.equal(citeComputed.excerpt, 'Speaker: Retries must not double-charge.');

  const citeVerified = await citePassage(root, {
    source: 's-interview',
    locator: 'L2-L2',
    expectedHash: citeComputed.quote_hash,
  });
  assert.equal(citeVerified.status, 'verified');

  const citeMismatch = await citePassage(root, {
    source: 's-interview',
    locator: 'L2-L2',
    expectedHash: 'sha256:badhash',
  });
  assert.equal(citeMismatch.status, 'mismatch');
  assert.equal(citeMismatch.ok, false);

  // 3. `supersede` adds supersedes claim and marks old claim superseded
  const supRes = await supersedeClaim(root, {
    file: 'model/payments.yaml',
    oldId: 'cl-old-charge',
    newId: 'cl-new-charge',
    reason: 'Direct transcript quote replaces assumption.',
  });
  assert.equal(supRes.ok, true);
  assert.equal(supRes.oldClaimMarkedSuperseded, true);
  const reloaded = parseModelYaml(readFileSync(join(root, 'model/payments.yaml'), 'utf8'));
  assert.equal(reloaded.claims.find((c) => c.id === 'cl-old-charge').status, 'superseded');
  assert.equal(reloaded.claims.find((c) => c.id === supRes.supersedesClaimId).predicate, 'supersedes');

  // 4. Standalone zero-Rhizome `query` across YAML + Markdown spine
  const qRes = await queryVaultGraph(root, { text: 'idempotency' });
  assert.equal(qRes.mode, 'standalone-fs');
  assert.ok(qRes.results.some((r) => r.id === 'a-idem-1' && r.storage === 'markdown'));
  assert.ok(qRes.results.some((r) => r.id === 'c-idempotency' && r.storage === 'markdown'));
  assert.ok(qRes.results.some((r) => r.id === 'cl-new-charge' && r.storage === 'yaml'));

  const qTyped = await queryVaultGraph(root, { type: 'claim', predicate: 'supersedes' });
  assert.equal(qTyped.total, 1);
  assert.equal(qTyped.results[0].id, supRes.supersedesClaimId);

  // 5. Standalone zero-Rhizome `traverse` (multi-hop BFS across YAML RECORDs + Markdown spine)
  const trav = await traverseVaultGraph(root, { id: 'wf-pay', hops: 3, direction: 'both' });
  assert.equal(trav.mode, 'standalone-fs');
  assert.equal(trav.found, true);
  const nodeIds = new Set(trav.nodes.map((n) => n.id));
  assert.ok(nodeIds.has('wf-pay'));
  assert.ok(nodeIds.has('step-charge'));
  assert.ok(nodeIds.has('comp-mcp'));
  assert.ok(nodeIds.has('rule-idem'));
  assert.ok(nodeIds.has('cl-new-charge'));

  // Directed predicate-filtered traversal (using reified KbClaim edge step-charge --supports--> rule-idem)
  const travPred = await traverseVaultGraph(root, {
    id: 'step-charge',
    hops: 1,
    direction: 'out',
    predicate: 'supports',
  });
  assert.ok(travPred.nodes.some((n) => n.id === 'rule-idem'));
  assert.ok(travPred.edges.some((e) => e.from === 'step-charge' && e.to === 'rule-idem' && e.viaClaimId === 'cl-new-charge'));

  // 6. Standalone zero-Rhizome `audit` with --verify-quotes and --packet
  const auditRes = await auditVaultGraph(root, {
    verifyQuotes: true,
    packet: true,
    focus: 'payment idempotency',
  });
  assert.equal(auditRes.mode, 'standalone-fs');
  assert.equal(auditRes.quoteVerification.verified, 2);
  assert.equal(auditRes.quoteVerification.mismatched, 0);
  assert.equal(auditRes.report.status, 'thin_ice');
  const flagCodes = new Set(auditRes.report.findings.map((f) => f.code));
  assert.ok(flagCodes.has('UNCOVERED_INVARIANT'), 'api surface is missing rule-idem enforcement');
  assert.ok(flagCodes.has('STALE_PROOF'), 'chk-tla-charge is stale');
  assert.ok(flagCodes.has('ORPHAN_BEHAVIOR_NODE'), 'st-orphan is disconnected');
  assert.equal(auditRes.judgePacket.meta.focus, 'payment idempotency');
  assert.equal(auditRes.judgePacket.epistemicContract.authoredTruthSeparateFromComputedFlags, true);

  // 7. Rhizome module action stdin JSON mode on CLI
  const actionOut = execFileSync(process.execPath, [kbGraphScript, '--root', root], {
    input: JSON.stringify({ command: 'query', text: 'idempotency', type: 'claim' }),
    encoding: 'utf8',
  });
  const actionParsed = JSON.parse(actionOut);
  assert.equal(actionParsed.ok, true);
  assert.ok(actionParsed.results.some((r) => r.id === 'cl-new-charge'));
});

test('5 code-mode read scripts (inquire, thin-ice, workflow-audit, behavior-audit, invariant-coverage) paginate, scope, and report coverage honestly', async (t) => {
  const root = makeTempVault(t, 'ao-reads-modeling-');
  cpSync(new URL('lib/', readsDir), join(root, '.rhizome/modules/kb/scripts/reads/lib'), {
    recursive: true,
  });
  cpSync(scriptLibDir, join(root, '.rhizome/modules/kb/scripts/lib'), { recursive: true });
  cpSync(viewsLibDir, join(root, '.rhizome/modules/kb/views/knowledge/lib'), { recursive: true });
  mkdirSync(join(root, '.rhizome/modules/kb/bindings'), { recursive: true });
  writeFileSync(
    join(root, '.rhizome/modules/kb/bindings/selection.json'),
    JSON.stringify({ formatVersion: 1, mode: 'native', accountRoot: '.', product: null }),
  );

  const mockData = {
    kbItem: [
      { kbId: 'wf-1', kind: 'workflow', name: 'Order Intake', notePath: 'model/orders.yaml', products: [] },
      { kbId: 'st-1', kind: 'step', name: 'Validate Order', order: 1, actor: 'Ops', parentIds: ['wf-1'], handledByIds: ['comp-api'], notePath: 'model/orders.yaml', products: [] },
      { kbId: 'comp-api', kind: 'component', name: 'Order API', surfaceKind: 'api', enforcesIds: ['rule-1'], notePath: 'model/orders.yaml', products: [] },
      { kbId: 'comp-mcp', kind: 'component', name: 'Order MCP', surfaceKind: 'mcp_server', autonomy: 'tool_assisted', enforcesIds: [], notePath: 'model/orders.yaml', products: [] },
      { kbId: 'beh-1', kind: 'behavior', name: 'Order Lifecycle', formalSpecRefs: ['specs/order.tla'], notePath: 'model/orders.yaml', products: [] },
      { kbId: 'state-open', kind: 'state', name: 'Open', notePath: 'model/orders.yaml', products: [] },
      { kbId: 'state-closed', kind: 'state', name: 'Closed', notePath: 'model/orders.yaml', products: [] },
      { kbId: 'state-orphan', kind: 'state', name: 'Orphan', notePath: 'model/orders.yaml', products: [] },
    ],
    kbClaim: [
      { kbId: 'cl-1', kind: 'assertion', headline: 'Intake validated', predicate: 'supports', status: 'active', provenanceSource: 's-1', passageLocator: 'L1-L2', provenanceQuoteHash: 'sha256:abc', subjectIds: ['st-1'], objectIds: [], evidenceIds: [], notePath: 'model/orders.yaml', products: [] },
    ],
    kbRule: [
      { kbId: 'rule-1', ruleKind: 'invariant', title: 'Positive quantity', severity: 'critical', appliesToSurfaceKinds: ['api', 'mcp_server'], appliesToIds: ['comp-api', 'comp-mcp'], notePath: 'model/orders.yaml', products: [] },
    ],
    kbAttribute: [],
    kbTransition: [
      { kbId: 'tr-1', transitionKind: 'state_transition', name: 'Close Order', guard: 'qty > 0', behaviorIds: ['beh-1'], fromStateIds: ['state-open'], eventIds: [], toStateIds: ['state-closed'], emittedByIds: [], handledByIds: ['comp-api'], enforcesIds: ['rule-1'], notePath: 'model/orders.yaml', products: [] },
    ],
    kbCheck: [
      { kbId: 'chk-1', checkKind: 'tla_proof', title: 'Order TLA+', evalStatus: 'stale', formalSpecRef: 'specs/order.tla', subjectIds: ['beh-1'], verifiesIds: ['rule-1'], notePath: 'model/orders.yaml', products: [] },
    ],
    assertion: [],
    concept: [],
    source: [],
    artifact: [],
    migrationTable: [
      { __typename: 'MigrationTable', kbId: 'mig-orders', title: 'Legacy Orders Table', ref: { ref: 'model/mig.yaml#mig-orders', notePath: 'model/mig.yaml' } },
    ],
  };

  const rzm = {
    async ontologyQuery({ query }) {
      if (query.includes('__type(name: "KbGraphRecord")')) {
        return {
          ok: true,
          payload: {
            data: {
              __type: {
                possibleTypes: [
                  { name: 'KbItem' },
                  { name: 'KbClaim' },
                  { name: 'KbRule' },
                  { name: 'KbAttribute' },
                  { name: 'KbTransition' },
                  { name: 'KbCheck' },
                  { name: 'MigrationTable' },
                ],
              },
            },
          },
        };
      }
      // Simulate semantic unavailable so inquire.js must honestly fall back to lexical text:
      if (query.includes('semantic:')) {
        return { ok: true, payload: { errors: [{ message: 'semantic embeddings not configured' }] } };
      }
      const rootMatch = /\br:\s*(\w+)\(([^)]*)\)/.exec(query);
      if (!rootMatch) return { ok: true, payload: { data: {} } };
      const rootName = rootMatch[1];
      const argsStr = rootMatch[2];
      let rows = [...(mockData[rootName] ?? [])];
      // Verify lowercase op: eq filter syntax
      assert.doesNotMatch(argsStr, /op:\s*EQ\b/, 'GraphQL filters must use lowercase op: eq');
      const kindFilter = /field:\s*"kind",\s*op:\s*eq,\s*value:\s*"([^"]+)"/.exec(argsStr);
      if (kindFilter) rows = rows.filter((r) => r.kind === kindFilter[1]);
      const textMatch = /text:\s*"([^"]+)"/.exec(argsStr);
      if (textMatch) {
        const needle = textMatch[1].toLowerCase();
        rows = rows.filter((r) => JSON.stringify(r).toLowerCase().includes(needle));
      }
      const offset = Number(/offset:\s*(\d+)/.exec(argsStr)?.[1] ?? 0);
      const pageSize = 3; // Force multi-page nextOffset pagination!
      const page = rows.slice(offset, offset + pageSize);
      const more = offset + pageSize < rows.length;
      return {
        ok: true,
        payload: {
          data: { r: page },
          extensions: {
            typedRoots: {
              r: more
                ? { status: 'unknown_page_bound', nextOffset: offset + pageSize }
                : { status: 'complete', hasMore: false },
            },
          },
        },
      };
    },
  };

  const runRead = async (scriptName, inputObj) => {
    const code = readFileSync(new URL(scriptName, readsDir), 'utf8');
    return await new AsyncFunction('input', 'rzm', code)(inputObj, rzm);
  };

  const prevCwd = process.cwd();
  process.chdir(root);
  try {
    const inquire = await runRead('inquire.js', { query: 'order', semantic: true });
    assert.equal(inquire.recallMode, 'lexical', 'must fall back honestly to lexical when semantic fails');
    assert.ok(inquire.semanticFallbackReason);
    assert.deepEqual(inquire.projectGraphTypes, ['MigrationTable']);
    assert.equal(inquire.byRoot, undefined, 'inquire.js must not duplicate records in byRoot');
    assert.equal(inquire.byRootCounts.migrationTable, 1);
    assert.ok(inquire.hits.some((h) => h.root === 'migrationTable' && h.id === 'mig-orders'));

    const thinIce = await runRead('thin-ice.js', { focus: 'order invariants' });
    assert.equal(thinIce.truncated, false);
    assert.equal(thinIce.report.status, 'thin_ice');
    assert.equal(thinIce.report.layers, undefined, 'non-verbose thin-ice omits bulky layers');
    assert.ok(thinIce.report.layerSummary);
    assert.ok(thinIce.report.summary);
    assert.ok(thinIce.report.countsByCode);
    assert.deepEqual(thinIce.projectGraphTypes, ['MigrationTable']);
    assert.equal(thinIce.judgePacket.meta.focus, 'order invariants');

    const wfAudit = await runRead('workflow-audit.js', {});
    assert.equal(wfAudit.workflows.length, 1);
    assert.equal(wfAudit.workflows[0].steps.length, 1);
    assert.equal(wfAudit.workflows[0].handoffs, undefined, 'workflow-audit omits duplicate nested handoffs');
    assert.equal(wfAudit.truncated, false);

    const behAudit = await runRead('behavior-audit.js', {});
    assert.equal(behAudit.graph, undefined, 'behavior-audit omits duplicate graph wrapper');
    assert.equal(behAudit.behaviors.length, 1);
    assert.deepEqual(behAudit.orphanNodeIds, ['state-orphan']);
    assert.ok(behAudit.summary.staleProofCount >= 1);
    assert.ok(behAudit.flags.some((f) => f.code === 'STALE_PROOF'));

    const invAudit = await runRead('invariant-coverage.js', {});
    assert.equal(invAudit.matrix, undefined, 'invariant-coverage omits duplicate matrix wrapper');
    assert.equal(invAudit.missingSurfaces, undefined, 'invariant-coverage omits duplicate missingSurfaces');
    assert.equal(invAudit.rows.length, 1);
    assert.equal(invAudit.rows[0].coverageStatus, 'partial');
    assert.deepEqual(invAudit.rows[0].missingSurfaces, ['mcp_server']);
  } finally {
    process.chdir(prevCwd);
  }
});

test('views/knowledge/lib/modeling.ts re-exports all runtime builders and constants cleanly', () => {
  assert.ok(modelingTs.CANONICAL_PREDICATES.includes('supports'));
  assert.ok(modelingTs.ITEM_KINDS.includes('workflow'));
  assert.ok(modelingTs.CLAIM_KINDS.includes('hypothesis'));
  assert.ok(modelingTs.RULE_KINDS.includes('invariant'));
  assert.ok(modelingTs.CHECK_KINDS.includes('tla_proof'));
  assert.equal(typeof modelingTs.buildWorkflowSwimlanes, 'function');
  assert.equal(typeof modelingTs.buildBehaviorGraph, 'function');
  assert.equal(typeof modelingTs.buildNativeSystemMap, 'function');
  assert.equal(typeof modelingTs.buildInvariantCoverageMatrix, 'function');
  assert.equal(typeof modelingTs.buildHypothesisArena, 'function');
  assert.equal(typeof modelingTs.buildLogicalDataModel, 'function');
  assert.equal(typeof modelingTs.buildThinIceReport, 'function');
  assert.equal(typeof modelingTs.buildJudgePacket, 'function');
  assert.equal(typeof modelingTs.inSelectedProductScope, 'function');

  const emptyReport = modelingTs.buildThinIceReport({});
  assert.equal(emptyReport.status, 'sound');
});

test('CLI ergonomic aliases (inline JSON --input, traverse --depth), audit --emit-judge-packet, --packet-only, and compact stdout', (t) => {
  const root = makeTempVault(t, 'ao-kb-cli-polish-');
  mkdirSync(join(root, 'sources/_raw/notes'), { recursive: true });
  mkdirSync(join(root, 'sources'), { recursive: true });
  writeFileSync(
    join(root, 'sources/_raw/notes/spec.txt'),
    'Line 1: Every intake failure must be dead-lettered.\nLine 2: Retry alerts fire within 60s.\n',
  );
  writeFileSync(
    join(root, 'sources/spec.md'),
    '---\nid: "s-spec"\npath: "sources/_raw/notes/spec.txt"\nlocator_scheme: "line"\n---\n# Spec\n',
  );

  // 1. apply --input '<inline JSON object>' directly without creating a temp file
  const inlineObj = JSON.stringify({
    items: [
      { id: 'wf-intake', kind: 'workflow', name: 'Intake Flow' },
      { id: 'step-route', kind: 'step', name: 'Route Failure', order: 1, actor: 'Worker', parent: ['wf-intake'] },
      { id: 'beh-dlq', kind: 'behavior', name: 'DLQ State Machine', formalSpecRefs: ['specs/DLQ.tla'] },
    ],
    claims: [
      {
        id: 'cl-dlq-ground',
        kind: 'assertion',
        headline: 'Intake failures dead-lettered',
        predicate: 'supports',
        subjects: ['step-route'],
        provenance: { source: 's-spec', locator: 'L1-L1' },
      },
    ],
    checks: [
      {
        id: 'chk-dlq-tla',
        checkKind: 'tla_proof',
        title: 'DLQ TLA+ Proof',
        evalStatus: 'stale',
        verifiedCommit: 'deadbeef',
        formalSpecRef: 'specs/DLQ.tla#InvNoDrop',
        codeRefs: ['specs/DLQ.tla', 'specs/DLQ.cfg'],
        subjects: ['beh-dlq'],
      },
    ],
  });
  const applyInlineOut = execFileSync(
    process.execPath,
    [kbGraphScript, 'apply', '--root', root, '--file', 'model/intake.yaml', '--input', inlineObj],
    { encoding: 'utf8' },
  );
  const applyInlineRes = JSON.parse(applyInlineOut);
  assert.equal(applyInlineRes.ok, true);
  assert.equal(applyInlineRes.inserted, 5);

  // 2. apply --input '<inline JSON array>' directly
  const inlineArr = JSON.stringify([
    { collection: 'rules', id: 'rule-dlq', ruleKind: 'invariant', title: 'No silent drop', severity: 'critical' },
  ]);
  const applyArrRes = JSON.parse(
    execFileSync(
      process.execPath,
      [kbGraphScript, 'apply', '--root', root, '--file', 'model/intake.yaml', '--input', inlineArr],
      { encoding: 'utf8' },
    ),
  );
  assert.equal(applyArrRes.ok, true);
  assert.equal(applyArrRes.inserted, 1);

  // 3. apply --batch --input <pretty-printed JSON file>
  const batchFile = join(root, 'batch.json');
  writeFileSync(
    batchFile,
    JSON.stringify(
      {
        items: [{ id: 'comp-dlq', kind: 'component', name: 'DLQ Service', surfaceKind: 'api', enforces: ['rule-dlq'] }],
      },
      null,
      2,
    ),
  );
  const batchJsonRes = JSON.parse(
    execFileSync(
      process.execPath,
      [kbGraphScript, 'apply', '--root', root, '--file', 'model/intake.yaml', '--batch', '--input', batchFile],
      { encoding: 'utf8' },
    ),
  );
  assert.equal(batchJsonRes.ok, true);
  assert.equal(batchJsonRes.inserted, 1);

  // 4. traverse --depth 2 works as alias for --hops 2
  const travDepthRes = JSON.parse(
    execFileSync(
      process.execPath,
      [kbGraphScript, 'traverse', '--root', root, '--id', 'wf-intake', '--depth', '2', '--direction', 'both'],
      { encoding: 'utf8' },
    ),
  );
  assert.equal(travDepthRes.ok, true);
  assert.equal(travDepthRes.hops, 2);
  assert.ok(travDepthRes.nodes.some((n) => n.id === 'step-route'));
  assert.ok(travDepthRes.nodes.some((n) => n.id === 'cl-dlq-ground'));

  // 5. audit --verify-quotes --emit-judge-packet <path> writes packet atomically & omits raw layers
  const packetPath = join(root, 'out', 'judge-packet.json');
  const auditEmitOut = execFileSync(
    process.execPath,
    [
      kbGraphScript,
      'audit',
      '--root',
      root,
      '--verify-quotes',
      '--emit-judge-packet',
      packetPath,
      '--focus',
      'dlq-readiness',
    ],
    { encoding: 'utf8' },
  );
  const auditEmitRes = JSON.parse(auditEmitOut);
  assert.equal(auditEmitRes.ok, true);
  assert.equal(auditEmitRes.judgePacketPath, packetPath);
  assert.equal(auditEmitRes.layers, undefined, 'default compact audit must omit raw layers');
  assert.equal(auditEmitRes.report.layers, undefined, 'default compact audit report must omit raw layers');
  assert.ok(auditEmitRes.layerSummary);
  assert.equal(auditEmitRes.judgePacket, undefined, '--emit-judge-packet without --packet keeps stdout compact');

  const writtenPacket = JSON.parse(readFileSync(packetPath, 'utf8'));
  assert.equal(writtenPacket.meta.focus, 'dlq-readiness');
  const chkSummary = writtenPacket.authoredSummary.checks.find((c) => c.id === 'chk-dlq-tla');
  assert.equal(chkSummary.verifiedCommit, 'deadbeef');
  assert.equal(chkSummary.formalSpecRef, 'specs/DLQ.tla#InvNoDrop');
  assert.deepEqual(chkSummary.codeRefs, ['specs/DLQ.tla', 'specs/DLQ.cfg']);
  const clmSummary = writtenPacket.authoredSummary.claims.find((c) => c.id === 'cl-dlq-ground');
  assert.equal(clmSummary.quoteStatus, 'verified');

  // 6. audit --verify-quotes --packet-only prints ONLY the JudgePacket JSON
  const packetOnlyOut = execFileSync(
    process.execPath,
    [kbGraphScript, 'audit', '--root', root, '--verify-quotes', '--packet-only', '--focus', 'packet-only-check'],
    { encoding: 'utf8' },
  );
  const packetOnly = JSON.parse(packetOnlyOut);
  assert.equal(packetOnly.meta.focus, 'packet-only-check');
  assert.equal(packetOnly.ok, undefined, '--packet-only must print only judgePacket, not audit wrapper');
  assert.ok(packetOnly.deterministicAudit);
  assert.ok(packetOnly.authoredSummary);
  assert.equal(
    packetOnly.authoredSummary.claims.find((c) => c.id === 'cl-dlq-ground').quoteStatus,
    'verified',
  );

  // 7. Compact stdout size check at 500 records: audit --packet stays well below 300 KB (vs 3.02 MB previously)
  const scaleRoot = makeTempVault(t, 'ao-kb-500-scale-');
  const scaleItems = [];
  const scaleClaims = [];
  const scaleRules = [];
  const scaleChecks = [];
  for (let i = 0; i < 150; i++) {
    scaleItems.push({
      id: `comp-${String(i).padStart(3, '0')}`,
      kind: 'component',
      name: `Service Component ${i}`,
      surfaceKind: i % 3 === 0 ? 'api' : i % 3 === 1 ? 'web_ui' : 'mcp_server',
      enforces: [`rule-${String(i % 50).padStart(3, '0')}`],
    });
  }
  for (let i = 0; i < 50; i++) {
    scaleRules.push({
      id: `rule-${String(i).padStart(3, '0')}`,
      ruleKind: 'invariant',
      title: `Invariant Rule ${i}`,
      severity: i % 5 === 0 ? 'critical' : 'high',
      appliesToSurfaceKinds: ['api', 'web_ui', 'mcp_server'],
    });
  }
  for (let i = 0; i < 250; i++) {
    scaleClaims.push({
      id: `cl-${String(i).padStart(3, '0')}`,
      kind: 'assertion',
      headline: `Grounded claim ${i} supporting component`,
      predicate: 'supports',
      status: 'active',
      subjects: [`comp-${String(i % 150).padStart(3, '0')}`],
      provenance: { source: `s-src-${i % 10}` },
    });
  }
  for (let i = 0; i < 50; i++) {
    scaleChecks.push({
      id: `chk-${String(i).padStart(3, '0')}`,
      checkKind: 'integration_test',
      title: `Verification Check ${i}`,
      evalStatus: 'passing',
      verifiedCommit: 'abcdef0',
      subjects: [`comp-${String(i).padStart(3, '0')}`],
      verifies: [`rule-${String(i).padStart(3, '0')}`],
    });
  }
  const scaleFile = join(scaleRoot, 'scale-batch.json');
  writeFileSync(
    scaleFile,
    JSON.stringify({
      items: scaleItems,
      claims: scaleClaims,
      rules: scaleRules,
      checks: scaleChecks,
    }),
  );
  execFileSync(
    process.execPath,
    [kbGraphScript, 'apply', '--root', scaleRoot, '--file', 'model/scale.yaml', '--input', scaleFile],
    { encoding: 'utf8' },
  );

  const scaleAuditOut = execFileSync(
    process.execPath,
    [kbGraphScript, 'audit', '--root', scaleRoot, '--packet'],
    { encoding: 'utf8' },
  );
  const byteLen = Buffer.byteLength(scaleAuditOut, 'utf8');
  assert.ok(
    byteLen < 300 * 1024,
    `expected 500-record audit --packet stdout to be < 300 KB, got ${byteLen} bytes`,
  );
  const scaleAuditParsed = JSON.parse(scaleAuditOut);
  assert.equal(scaleAuditParsed.counts.items + scaleAuditParsed.counts.claims + scaleAuditParsed.counts.rules + scaleAuditParsed.counts.checks, 500);
  assert.equal(scaleAuditParsed.layers, undefined);
  assert.ok(scaleAuditParsed.judgePacket);
});

test('S1: concurrent apply calls with same --expected-hash serialize via per-file lock with zero lost updates', async (t) => {
  const root = makeTempVault(t, 'ao-kb-s1-lock-');
  const seed = await applyModelBatch(root, {
    file: 'model/race.yaml',
    expectedHash: 'empty',
    payload: {
      items: [{ id: 'wf-race', kind: 'workflow', name: 'Initial Workflow' }],
    },
  });
  assert.equal(seed.ok, true);

  const runChildApply = (itemId, name) =>
    new Promise((resolvePromise) => {
      const payload = JSON.stringify({
        items: [{ id: itemId, kind: 'workflow', name }],
      });
      const child = execFile(
        process.execPath,
        [
          kbGraphScript,
          'apply',
          '--root',
          root,
          '--file',
          'model/race.yaml',
          '--expected-hash',
          seed.revisionHash,
          '--input',
          payload,
        ],
        { encoding: 'utf8', timeout: 30_000 },
        (err, stdout, stderr) => {
          resolvePromise({ err, stdout, stderr });
        },
      );
      child.stdin?.end();
    });

  const [r1, r2] = await Promise.all([
    runChildApply('wf-winner-a', 'Writer A'),
    runChildApply('wf-winner-b', 'Writer B'),
  ]);

  const outcomes = [r1, r2];
  const successes = outcomes.filter((o) => !o.err);
  const failures = outcomes.filter((o) => o.err);

  assert.equal(successes.length, 1, `expected exactly 1 concurrent winner, got ${successes.length}`);
  assert.equal(failures.length, 1, `expected exactly 1 stale conflict failure, got ${failures.length}`);
  const failPayload = JSON.parse(failures[0].stdout);
  assert.equal(failPayload.ok, false);
  assert.equal(failPayload.code, 'kb_conflict_stale_revision');

  // Lock directory must be cleaned up and final file must contain initial + winner only.
  assert.equal(existsSync(join(root, 'model/race.yaml.lock')), false, 'lock directory must be cleaned up');
  const finalDoc = parseModelYaml(readFileSync(join(root, 'model/race.yaml'), 'utf8'));
  assert.equal(finalDoc.items.length, 2);
});

test('S1 regression: never evicts a >61s-old lock owned by a live PID, and atomically recovers dead-PID locks', async (t) => {
  const root = makeTempVault(t, 'ao-kb-s1-live-vs-dead-');
  mkdirSync(join(root, 'model'), { recursive: true });
  const targetFile = join(root, 'model/locked.yaml');
  const lockPath = `${targetFile}.lock`;

  // 1. Simulate a 120s-old (>61s) lock owned by a LIVE process (process.pid).
  const oldTime = new Date(Date.now() - 120_000);
  writeFileSync(lockPath, JSON.stringify({ pid: process.pid, token: 'live-token', acquiredAt: oldTime.getTime() }));
  utimesSync(lockPath, oldTime, oldTime);

  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'model/locked.yaml',
        lockTimeoutMs: 120,
        payload: { items: [{ id: 'wf-should-not-steal', kind: 'workflow', name: 'Blocked' }] },
      }),
    (err) => err.code === 'kb_file_locked' && /kb_file_locked/.test(err.message),
    'second writer must refuse to steal a live-PID lock regardless of age',
  );

  // Live lock must remain intact and target file must not have been written.
  assert.equal(existsSync(lockPath), true, 'live lock file must remain untouched');
  assert.equal(existsSync(targetFile), false, 'target file must not be written while live lock held');

  // 2. Replace lock file with a guaranteed dead PID (exited child process) -> recovers cleanly.
  const deadPidStr = execFileSync(
    process.execPath,
    ['-e', 'process.stdout.write(String(process.pid))'],
    { encoding: 'utf8' },
  );
  const deadPid = Number(deadPidStr.trim());
  assert.ok(Number.isInteger(deadPid) && deadPid > 0);
  writeFileSync(lockPath, JSON.stringify({ pid: deadPid, token: 'dead-token', acquiredAt: Date.now() }));

  const recovered = await applyModelBatch(root, {
    file: 'model/locked.yaml',
    lockTimeoutMs: 2_000,
    payload: { items: [{ id: 'wf-recovered', kind: 'workflow', name: 'Recovered After Crash' }] },
  });
  assert.equal(recovered.ok, true);
  assert.equal(recovered.inserted, 1);
  assert.equal(existsSync(lockPath), false, 'lock file must be cleaned up after recovery');
  const leftover = readdirSync(join(root, 'model')).filter((name) => name.includes('.lock'));
  assert.deepEqual(leftover, [], 'no stale lock files may remain');
});

test('S1 Round 3 regression: two concurrent apply processes racing on a dead-PID lock serialize atomically via .recover mutex with zero lost updates', async (t) => {
  const root = makeTempVault(t, 'ao-kb-s1-stale-race-');
  const seed = await applyModelBatch(root, {
    file: 'model/stale-race.yaml',
    expectedHash: 'empty',
    payload: {
      items: [{ id: 'wf-base', kind: 'workflow', name: 'Initial Workflow' }],
    },
  });
  assert.equal(seed.ok, true);

  // Obtain a guaranteed-dead PID from a short-lived exited child process.
  const deadPid = Number(
    execFileSync(process.execPath, ['-e', 'process.stdout.write(String(process.pid))'], {
      encoding: 'utf8',
    }).trim(),
  );
  assert.ok(Number.isInteger(deadPid) && deadPid > 0);

  const lockPath = join(root, 'model/stale-race.yaml.lock');
  writeFileSync(lockPath, JSON.stringify({ pid: deadPid, token: 'dead-race-token', acquiredAt: Date.now() - 10_000 }));

  const runChildApply = (itemId, name) =>
    new Promise((resolvePromise) => {
      const payload = JSON.stringify({
        items: [{ id: itemId, kind: 'workflow', name }],
      });
      const child = execFile(
        process.execPath,
        [
          kbGraphScript,
          'apply',
          '--root',
          root,
          '--file',
          'model/stale-race.yaml',
          '--expected-hash',
          seed.revisionHash,
          '--input',
          payload,
        ],
        { encoding: 'utf8', timeout: 30_000 },
        (err, stdout, stderr) => {
          resolvePromise({ err, stdout, stderr });
        },
      );
      child.stdin?.end();
    });

  const [r1, r2] = await Promise.all([
    runChildApply('wf-takeover-a', 'Writer A'),
    runChildApply('wf-takeover-b', 'Writer B'),
  ]);

  const outcomes = [r1, r2];
  const successes = outcomes.filter((o) => !o.err);
  const failures = outcomes.filter((o) => o.err);

  assert.equal(successes.length, 1, `expected exactly 1 winner after dead-PID recovery, got ${successes.length}`);
  assert.equal(failures.length, 1, `expected exactly 1 stale-revision loser, got ${failures.length}`);
  const failPayload = JSON.parse(failures[0].stdout);
  assert.equal(failPayload.ok, false);
  assert.equal(failPayload.code, 'kb_conflict_stale_revision');

  const leftover = readdirSync(join(root, 'model')).filter((name) => name.includes('.lock'));
  assert.deepEqual(leftover, [], 'both .lock and .lock.recover directories must be cleaned up');
  const finalDoc = parseModelYaml(readFileSync(join(root, 'model/stale-race.yaml'), 'utf8'));
  assert.equal(finalDoc.items.length, 2, 'must preserve initial item + single winner with zero lost updates');
});

test('S2: apply refuses unsupported YAML anchors, aliases, merge keys, and explicit tags without mutating original bytes', async (t) => {
  const root = makeTempVault(t, 'ao-kb-s2-yaml-');
  mkdirSync(join(root, 'model'), { recursive: true });

  const cases = [
    {
      name: 'anchor-and-alias',
      file: 'model/anchored.yaml',
      content: [
        'defaults: &defaults',
        '  products: [alpha]',
        'items:',
        '  - id: wf-1',
        '    <<: *defaults',
        '    kind: workflow',
        '    name: Anchored',
        '',
      ].join('\n'),
    },
    {
      name: 'alias-only',
      file: 'model/aliased.yaml',
      content: 'items:\n  - *shared_item\n',
    },
    {
      name: 'explicit-tag',
      file: 'model/tagged.yaml',
      content: 'items:\n  - id: wf-tag\n    order: !!str 1\n',
    },
    {
      name: 'flow-mapping-explicit-tag-top-level',
      file: 'model/flow-tag-top.yaml',
      content: '{"id": "item-1", "name": !!str "Quoted"}\n',
    },
    {
      name: 'flow-mapping-explicit-tag-record',
      file: 'model/flow-tag-rec.yaml',
      content: 'items:\n  - {"id": "item-1", "name": !!str "Quoted"}\n',
    },
    {
      name: 'flow-mapping-explicit-tag-no-space',
      file: 'model/flow-tag-nospace.yaml',
      content: 'items:\n  - {"id": "item-1", "name":!!str "Quoted"}\n',
    },
    {
      name: 'flow-mapping-verbatim-tag',
      file: 'model/flow-verbatim-tag.yaml',
      content: 'items:\n  - {"id": "item-1", "name": !<tag:yaml.org,2002:str> "Quoted"}\n',
    },
    {
      name: 'flow-mapping-local-tag',
      file: 'model/flow-local-tag.yaml',
      content: 'items:\n  - {"id": "item-1", "name": !custom "Quoted"}\n',
    },
    {
      name: 'flow-mapping-anchor',
      file: 'model/flow-anchor.yaml',
      content: 'items:\n  - {"id": "item-1", "name": &anc "Anchored"}\n',
    },
    {
      name: 'flow-mapping-alias',
      file: 'model/flow-alias.yaml',
      content: 'items:\n  - {"id": "item-1", "name": *anc}\n',
    },
    {
      name: 'flow-mapping-merge-key',
      file: 'model/flow-merge.yaml',
      content: 'items:\n  - {"id": "item-1", <<: *defaults}\n',
    },
    {
      name: 'flow-mapping-malformed-entry',
      file: 'model/flow-malformed.yaml',
      content: 'items:\n  - {"id": "item-1", missing_colon_token}\n',
    },
    {
      name: 'flow-mapping-multiline',
      file: 'model/flow-multiline.yaml',
      content: 'items:\n  - {"id": "item-1",\n    "name": "Multiline"}\n',
    },
    {
      name: 'standalone-non-specific-tag-mapping',
      file: 'model/non-specific-tag-map.yaml',
      content: 'items:\n  - id: wf-bang\n    name: ! 123\n',
    },
    {
      name: 'standalone-non-specific-tag-sequence',
      file: 'model/non-specific-tag-seq.yaml',
      content: 'items:\n  - ! 123\n',
    },
    {
      name: 'standalone-non-specific-tag-flow-seq',
      file: 'model/non-specific-tag-flow-seq.yaml',
      content: 'items:\n  - id: wf-bang-arr\n    tags: [! 123]\n',
    },
    {
      name: 'standalone-non-specific-tag-flow-map',
      file: 'model/non-specific-tag-flow-map.yaml',
      content: 'items:\n  - {"id": "wf-bang-map", "name": ! 123}\n',
    },
    {
      name: 'standalone-non-specific-tag-flow-map-spaced-colon',
      file: 'model/non-specific-tag-flow-spaced.yaml',
      content: 'items:\n  - {"id": "wf-bang-spaced", "name" :! 123}\n',
    },
    {
      name: 'dotted-local-tag-flow-map',
      file: 'model/dotted-tag-flow.yaml',
      content: 'items:\n  - {"id": "wf-dotted-tag", "name": !team.name 123}\n',
    },
  ];

  for (const tc of cases) {
    writeFileSync(join(root, tc.file), tc.content, 'utf8');
    await assert.rejects(
      () =>
        applyModelBatch(root, {
          file: tc.file,
          payload: { items: [{ id: 'wf-new', kind: 'workflow', name: 'New' }] },
        }),
      (err) => err.code === 'kb_yaml_unsupported' && /kb_yaml_unsupported/.test(err.message),
      `${tc.name} must be refused with kb_yaml_unsupported`,
    );
    assert.equal(
      readFileSync(join(root, tc.file), 'utf8'),
      tc.content,
      `${tc.name} original bytes must remain completely untouched`,
    );
  }

  // S13 regression: unquoted plain scalars with mid-scalar `&Development`, `Research, &Development`, `Research [Planning, &Development]`, and `*factor` parse and round-trip cleanly!
  const midScalarFile = 'model/mid-scalar.yaml';
  const midScalarYaml = [
    'items:',
    '  - id: wf-rnd',
    '    kind: workflow',
    '    name: Research [Planning, &Development]',
    '    summary: Research, &Development *multiplier & !optionalFlag',
    '',
  ].join('\n');
  writeFileSync(join(root, midScalarFile), midScalarYaml, 'utf8');
  const parsedMidScalar = parseModelYaml(midScalarYaml);
  assert.equal(parsedMidScalar.items[0].name, 'Research [Planning, &Development]');
  assert.equal(parsedMidScalar.items[0].summary, 'Research, &Development *multiplier & !optionalFlag');
  const roundTripMid = await applyModelBatch(root, {
    file: midScalarFile,
    payload: {
      items: [{ id: 'wf-rnd-2', kind: 'workflow', name: 'Follow-up' }],
    },
  });
  assert.equal(roundTripMid.ok, true);
  const reloadedMid = parseModelYaml(readFileSync(join(root, midScalarFile), 'utf8'));
  assert.equal(reloadedMid.items.find((i) => i.id === 'wf-rnd').name, 'Research [Planning, &Development]');
  assert.equal(reloadedMid.items.find((i) => i.id === 'wf-rnd').summary, 'Research, &Development *multiplier & !optionalFlag');

  // Quoted strings containing &, *, <<:, !! and logical && expressions remain valid.
  const ok = await applyModelBatch(root, {
    file: 'model/safe-chars.yaml',
    payload: {
      items: [
        {
          id: 'wf-safe',
          kind: 'workflow',
          name: 'R&D & *alias <<: !!str check',
          summary: 'order.status == Pending && !intakeFailed',
        },
      ],
    },
  });
  assert.equal(ok.ok, true);
});

test('S3: apply validates field types and STRICT reference targets against proposed graph before writing', async (t) => {
  const root = makeTempVault(t, 'ao-kb-s3-validation-');
  mkdirSync(join(root, 'concepts'), { recursive: true });
  writeFileSync(join(root, 'concepts/customer.md'), '---\nid: c-customer\nname: Customer\n---\n# Customer\n');

  // Seed valid item
  await applyModelBatch(root, {
    file: 'model/domain.yaml',
    payload: {
      items: [{ id: 'wf-base', kind: 'workflow', name: 'Base Workflow' }],
    },
  });
  const beforeBytes = readFileSync(join(root, 'model/domain.yaml'), 'utf8');

  // Field type violations
  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'model/domain.yaml',
        payload: { items: [{ id: 'step-bad-order', kind: 'step', order: '1' }] },
      }),
    /kb_invalid_field_type.*order/,
  );
  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'model/domain.yaml',
        payload: { items: [{ id: true, kind: 'workflow' }] },
      }),
    /kb_invalid_field_type.*id/,
  );
  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'model/domain.yaml',
        payload: { attributes: [{ id: 'attr-1', name: 'email', nullable: 'false' }] },
      }),
    /kb_invalid_field_type.*nullable/,
  );
  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'model/domain.yaml',
        payload: { items: [{ id: 'wf-bad-tags', kind: 'workflow', tags: 'not-an-array' }] },
      }),
    /kb_invalid_field_type.*tags/,
  );

  // Dangling STRICT reference fails with kb_ref_unresolved naming record ID, field, and missing target
  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'model/domain.yaml',
        payload: {
          claims: [
            {
              id: 'cl-dangling',
              kind: 'relation',
              predicate: 'supports',
              subjects: ['wf-base'],
              objects: ['missing-target-999'],
            },
          ],
        },
      }),
    (err) =>
      err.code === 'kb_ref_unresolved' &&
      /cl-dangling/.test(err.message) &&
      /objects/.test(err.message) &&
      /missing-target-999/.test(err.message),
  );

  // File must remain untouched after failed validations
  assert.equal(readFileSync(join(root, 'model/domain.yaml'), 'utf8'), beforeBytes);

  // Valid Markdown $fileStem reference + intra-batch target succeeds
  const valid = await applyModelBatch(root, {
    file: 'model/domain.yaml',
    payload: {
      items: [{ id: 'step-valid', kind: 'step', name: 'Valid Step', order: 1, parent: ['wf-base'], concept: ['customer'] }],
      attributes: [{ id: 'attr-cust-id', name: 'customer_id', nullable: false, owner: ['customer'] }],
      claims: [{ id: 'cl-ok', kind: 'assertion', headline: 'Grounded', subjects: ['step-valid'], evidence: ['c-customer'] }],
    },
  });
  assert.equal(valid.ok, true);
  assert.equal(valid.inserted, 3);
});

test('apply accepts a valid follow-up claim and rejects broken follow-up contracts without writing', async (t) => {
  const root = makeTempVault(t, 'kb-follow-ups-');
  mkdirSync(join(root, 'sources'), { recursive: true });
  writeFileSync(
    join(root, 'sources/s-wk1208.md'),
    '---\nid: s-wk1208\n---\nSam: I will send the export sample tomorrow.\nLee: Thanks.\n',
  );
  await applyModelBatch(root, {
    file: 'model/org/actors.yaml',
    payload: {
      items: [
        { id: 'act-org-northwind', kind: 'actor', subkind: 'org', name: 'Northwind (NW)' },
        { id: 'act-sam-lee', kind: 'actor', subkind: 'person', name: 'Sam Lee', organization: 'act-org-northwind' },
      ],
    },
  });
  const valid = {
    id: 'fu-wk1208-sam-sends-export-sample',
    kind: 'follow-up',
    headline: 'Sam sends the export sample',
    owner: ['act-sam-lee'],
    due: '2026-12-09',
    status: 'open',
    validFrom: '2026-12-08',
    provenance: { source: 's-wk1208', locator: 'L4', speaker: 'Sam Lee' },
  };
  const file = 'model/delivery/follow-ups.yaml';
  const ok = await applyModelBatch(root, { file, payload: { claims: [valid] } });
  assert.equal(ok.ok, true);
  const before = readFileSync(join(root, file), 'utf8');
  assert.match(before, /owner: \[act-sam-lee\]/);

  const bad = [
    [{ owner: [] }, /owner must list at least one actor ID/],
    [{ due: undefined, when: 'soonish' }, /when must be one of/],
    [{ when: 'today' }, /set due or when, not both/],
    [{ due: '2026-02-30' }, /due must be an ISO date/],
    [{ status: 'done' }, /closedOn is required when status is done/],
    [{ closedOn: '2026-12-09' }, /closedOn must be absent while status is open/],
    [{ status: 'waiting' }, /status must be open, done or dropped/],
    [{ provenance: { source: 's-wk1208' } }, /provenance needs source and locator/],
    [{ status: 'done ', closedOn: '2026-12-09' }, /status must be open, done or dropped/],
    [{ due: undefined, when: 'this-week', validFrom: undefined }, /validFrom must be the ISO date/],
    [{ validFrom: 'Dec 8' }, /validFrom must be an ISO date/],
  ];
  for (const [patch, message] of bad) {
    await assert.rejects(
      () => applyModelBatch(root, { file, payload: { claims: [{ ...valid, ...patch }] } }),
      (err) => /kb_invalid_follow_up/.test(err.message) && message.test(err.message),
      JSON.stringify(patch),
    );
  }
  await assert.rejects(
    () => applyModelBatch(root, { file, payload: { claims: [{ ...valid, owner: ['act-nobody'] }] } }),
    (err) => err.code === 'kb_ref_unresolved' && /owner/.test(err.message),
  );
  assert.equal(readFileSync(join(root, file), 'utf8'), before);
  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'model/org/actors.yaml',
        payload: { items: [{ id: 'act-kit-ray', kind: 'actor', subkind: 'person', name: 'Kit Ray', organization: 'act-org-nowhere' }] },
      }),
    (err) => err.code === 'kb_ref_unresolved' && /organization/.test(err.message),
  );

  const closed = await applyModelBatch(root, {
    file,
    payload: { claims: [{ ...valid, status: 'done', closedOn: '2026-12-09' }] },
  });
  assert.equal(closed.ok, true);
});

test('S3 regression: STRICT refs enforce exact keys (no path stripping), target types, and Markdown ambiguity', async (t) => {
  const root = makeTempVault(t, 'ao-kb-s3-strict-');
  mkdirSync(join(root, 'sources'), { recursive: true });
  mkdirSync(join(root, 'artifacts'), { recursive: true });

  writeFileSync(join(root, 'sources/evidence.md'), '---\nid: s-evidence\n---\n# Evidence\n');
  writeFileSync(join(root, 'sources/dup-stem.md'), '---\nid: s-dup-1\n---\n# Dup 1\n');
  writeFileSync(join(root, 'artifacts/dup-stem.md'), '---\nid: art-dup-2\n---\n# Dup 2\n');

  await applyModelBatch(root, {
    file: 'model/strict.yaml',
    payload: {
      items: [
        { id: 'beh-1', kind: 'behavior', name: 'Checkout Behavior' },
        { id: 'st-open', kind: 'state', name: 'Open' },
        { id: 'st-done', kind: 'state', name: 'Done' },
      ],
      rules: [{ id: 'rule-1', ruleKind: 'invariant', title: 'No negative total' }],
    },
  });
  const beforeBytes = readFileSync(join(root, 'model/strict.yaml'), 'utf8');

  // (a) File path `sources/evidence.md` must NOT be stripped to `evidence` — rejected with kb_ref_unresolved.
  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'model/strict.yaml',
        payload: {
          claims: [
            {
              id: 'cl-path-ref',
              kind: 'assertion',
              headline: 'Path instead of key',
              subjects: ['beh-1'],
              evidence: ['sources/evidence.md'],
            },
          ],
        },
      }),
    (err) => err.code === 'kb_ref_unresolved' && /sources\/evidence\.md/.test(err.message),
  );

  // (b) Pointing `behavior` (KbItem-only) at a KbRule ID must be rejected with kb_ref_unresolved.
  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'model/strict.yaml',
        payload: {
          transitions: [
            {
              id: 'tr-wrong-type',
              transitionKind: 'state_transition',
              name: 'Bad Behavior Target',
              behavior: ['rule-1'],
              fromState: ['st-open'],
              toState: ['st-done'],
            },
          ],
        },
      }),
    (err) => err.code === 'kb_ref_unresolved' && /behavior/.test(err.message) && /KbItem/.test(err.message),
  );

  // (c) Ambiguous Markdown `$fileStem` across two spine files must be rejected with kb_ref_ambiguous.
  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'model/strict.yaml',
        payload: {
          claims: [
            {
              id: 'cl-ambig-stem',
              kind: 'assertion',
              headline: 'Ambiguous stem target',
              subjects: ['beh-1'],
              evidence: ['dup-stem'],
            },
          ],
        },
      }),
    (err) => err.code === 'kb_ref_ambiguous' && /dup-stem/.test(err.message),
  );

  // File must remain completely untouched after all rejections.
  assert.equal(readFileSync(join(root, 'model/strict.yaml'), 'utf8'), beforeBytes);

  // Exact unique $fileStem (`evidence`) and unique frontmatter `id` (`s-dup-1`) both succeed.
  const ok = await applyModelBatch(root, {
    file: 'model/strict.yaml',
    payload: {
      claims: [
        {
          id: 'cl-exact-stem',
          kind: 'assertion',
          headline: 'Exact stem target',
          subjects: ['beh-1'],
          evidence: ['evidence', 's-dup-1'],
        },
      ],
    },
  });
  assert.equal(ok.ok, true);
});

test('S3 Round 3 regression: strict Markdown resolution checks $fileStem before frontmatter id/kbId (matching Rhizome)', async (t) => {
  const root = makeTempVault(t, 'ao-kb-s3-precedence-');
  mkdirSync(join(root, 'sources'), { recursive: true });
  mkdirSync(join(root, 'concepts'), { recursive: true });

  // Note A has file stem `shared-key`; Note B has frontmatter `id: shared-key` (and belongs to beta!).
  writeFileSync(
    join(root, 'sources/shared-key.md'),
    '---\nid: s-stem-winner\nproducts: [alpha]\n---\n# Shared Key Stem\n',
  );
  writeFileSync(
    join(root, 'sources/other-note.md'),
    '---\nid: shared-key\nproducts: [beta]\n---\n# Other Note With Same Frontmatter ID\n',
  );

  // Concept-only precedence: Concept A has stem `billing`, Concept B has id `billing`.
  writeFileSync(
    join(root, 'concepts/billing.md'),
    '---\nid: c-billing-stem\nproducts: [alpha]\n---\n# Billing Stem\n',
  );
  writeFileSync(
    join(root, 'concepts/other-billing.md'),
    '---\nid: billing\nproducts: [beta]\n---\n# Other Billing\n',
  );

  // True $fileStem collision across two spine notes (`sources/dup.md` and `concepts/dup.md`).
  writeFileSync(join(root, 'sources/dup.md'), '---\nid: s-dup-src\n---\n# Dup Source\n');
  writeFileSync(join(root, 'concepts/dup.md'), '---\nid: c-dup-concept\n---\n# Dup Concept\n');

  // Referencing `shared-key` (KbEndpoint) and `billing` (Concept-only) from Alpha must resolve
  // the Alpha $fileStem notes first — NOT fail with kb_ref_ambiguous and NOT pick the Beta kbId notes!
  const ok = await applyModelBatch(root, {
    file: 'products/alpha/model/precedence.yaml',
    payload: {
      items: [
        {
          id: 'wf-billing',
          kind: 'workflow',
          name: 'Billing Flow',
          concept: ['billing'],
        },
      ],
      claims: [
        {
          id: 'cl-stem-first',
          kind: 'assertion',
          headline: 'Resolves $fileStem before frontmatter kbId',
          subjects: ['wf-billing'],
          evidence: ['shared-key'],
        },
      ],
    },
  });
  assert.equal(ok.ok, true);
  assert.equal(ok.inserted, 2);

  // Two notes sharing the same `$fileStem` (`sources/dup.md` + `concepts/dup.md`) still fail with kb_ref_ambiguous!
  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'products/alpha/model/precedence.yaml',
        payload: {
          claims: [
            {
              id: 'cl-dup-stem',
              kind: 'assertion',
              headline: 'Ambiguous fileStem',
              subjects: ['wf-billing'],
              evidence: ['dup'],
            },
          ],
        },
      }),
    (err) => err.code === 'kb_ref_ambiguous' && /dup/.test(err.message),
  );
});

test('S5: apply rejects cross-product references from account-level tagged claims to disjoint product records', async (t) => {
  const root = makeTempVault(t, 'ao-kb-s5-scope-');
  await applyModelBatch(root, {
    file: 'products/beta/model/core.yaml',
    payload: {
      items: [{ id: 'beta-only-svc', kind: 'component', name: 'Beta Only' }],
    },
  });
  await applyModelBatch(root, {
    file: 'model/items.yaml',
    payload: {
      items: [
        { id: 'acct-beta-svc', kind: 'component', name: 'Account Beta Component', products: ['beta'] },
        { id: 'acct-shared-svc', kind: 'component', name: 'Shared Component', products: ['*'] },
      ],
    },
  });

  // Alpha-tagged claim in account-level model/claims.yaml referencing products/beta/model record -> REJECTED
  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'model/claims.yaml',
        payload: {
          claims: [
            {
              id: 'cl-alpha-bad-1',
              kind: 'assertion',
              headline: 'Alpha claim leaking into Beta path record',
              products: ['alpha'],
              subjects: ['beta-only-svc'],
            },
          ],
        },
      }),
    /kb_cross_product_ref/,
  );

  // Alpha-tagged claim in account-level model/claims.yaml referencing Beta-tagged account record -> REJECTED
  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'model/claims.yaml',
        payload: {
          claims: [
            {
              id: 'cl-alpha-bad-2',
              kind: 'assertion',
              headline: 'Alpha claim leaking into Beta tagged record',
              products: ['alpha'],
              subjects: ['acct-beta-svc'],
            },
          ],
        },
      }),
    /kb_cross_product_ref/,
  );

  // Alpha-tagged claim referencing shared record -> ALLOWED
  const okShared = await applyModelBatch(root, {
    file: 'model/claims.yaml',
    payload: {
      claims: [
        {
          id: 'cl-alpha-good',
          kind: 'assertion',
          headline: 'Alpha claim on shared component',
          products: ['alpha'],
          subjects: ['acct-shared-svc'],
        },
      ],
    },
  });
  assert.equal(okShared.ok, true);

  // S5 regression: explicit `product: "alpha"` scopes untagged account-level writes cleanly.

  // Untagged claim in model/claims.yaml referencing Beta path record -> REJECTED under product: "alpha".
  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'model/claims.yaml',
        product: 'alpha',
        payload: {
          claims: [
            {
              id: 'cl-untagged-beta-path',
              kind: 'assertion',
              headline: 'Untagged claim leaking into Beta path record under Alpha scope',
              subjects: ['beta-only-svc'],
            },
          ],
        },
      }),
    (err) => err.code === 'kb_cross_product_ref' && /kb_cross_product_ref/.test(err.message),
  );

  // Untagged claim in model/claims.yaml referencing Beta-tagged account record -> REJECTED under product: "alpha".
  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'model/claims.yaml',
        product: 'alpha',
        payload: {
          claims: [
            {
              id: 'cl-untagged-beta-tag',
              kind: 'assertion',
              headline: 'Untagged claim leaking into Beta tagged record under Alpha scope',
              subjects: ['acct-beta-svc'],
            },
          ],
        },
      }),
    (err) => err.code === 'kb_cross_product_ref' && /kb_cross_product_ref/.test(err.message),
  );

  // Untagged claim referencing shared record under Alpha scope -> ALLOWED.
  const okUntaggedShared = await applyModelBatch(root, {
    file: 'model/claims.yaml',
    product: 'alpha',
    payload: {
      claims: [
        {
          id: 'cl-untagged-shared-ok',
          kind: 'assertion',
          headline: 'Untagged claim on shared component under Alpha scope',
          subjects: ['acct-shared-svc'],
        },
      ],
    },
  });
  assert.equal(okUntaggedShared.ok, true);
});

test('S7: modeling.ts readPersistedProductContext and buildScopedInvariantCoverage scope rules by persisted selection.json', async () => {
  const alphaFiles = {
    [modelingTs.PERSISTED_SELECTION_PATH]: JSON.stringify({ formatVersion: 1, product: 'alpha' }),
    [modelingTs.VAULT_CONFIG_PATH]: '---\nproducts: [alpha, beta]\n---\n',
  };
  const alphaCtx = await modelingTs.readPersistedProductContext(async (p) => alphaFiles[p]);
  assert.equal(alphaCtx.selectedProduct, 'alpha');
  assert.deepEqual(alphaCtx.registeredProducts, ['alpha', 'beta']);

  const scoped = modelingTs.buildScopedInvariantCoverage(
    {
      kbRule: [
        { kbId: 'rule-alpha', ruleKind: 'invariant', title: 'Alpha rule', notePath: 'products/alpha/model/rules.yaml', appliesToSurfaceKinds: ['api'] },
        { kbId: 'rule-beta', ruleKind: 'invariant', title: 'Beta secret rule', notePath: 'products/beta/model/rules.yaml', appliesToSurfaceKinds: ['api'] },
        { kbId: 'rule-beta-tag', ruleKind: 'invariant', title: 'Beta tagged rule', notePath: 'model/rules.yaml', products: ['beta'], appliesToSurfaceKinds: ['api'] },
      ],
      components: [
        { kbId: 'comp-alpha', kind: 'component', name: 'Alpha API', surfaceKind: 'api', enforcesIds: ['rule-alpha'], notePath: 'products/alpha/model/items.yaml' },
        { kbId: 'comp-beta', kind: 'component', name: 'Beta API', surfaceKind: 'api', enforcesIds: ['rule-beta'], notePath: 'products/beta/model/items.yaml' },
      ],
      kbTransition: [],
      kbCheck: [],
      kbClaim: [],
    },
    alphaCtx,
  );
  assert.equal(scoped.hasRules, true);
  assert.deepEqual(scoped.data.rows.map((r) => r.ruleId), ['rule-alpha']);

  // Native mode or absent selection.json -> selectedProduct is null (admits all)
  const nativeCtx = await modelingTs.readPersistedProductContext(async (p) =>
    p === modelingTs.PERSISTED_SELECTION_PATH ? JSON.stringify({ mode: 'native', product: null }) : undefined,
  );
  assert.equal(nativeCtx.selectedProduct, null);
  assert.deepEqual(nativeCtx.registeredProducts, []);

  const missingCtx = await modelingTs.readPersistedProductContext(async () => undefined);
  assert.equal(missingCtx.selectedProduct, null);
  assert.deepEqual(missingCtx.registeredProducts, []);
});

test('S8: supersede fails cleanly when --old is not in --file or --new is missing, leaving files untouched', async (t) => {
  const root = makeTempVault(t, 'ao-kb-s8-supersede-');
  await applyModelBatch(root, {
    file: 'model/file-a.yaml',
    payload: {
      items: [{ id: 'wf-1', kind: 'workflow', name: 'Flow' }],
      claims: [{ id: 'cl-in-a', kind: 'assertion', headline: 'Claim A', status: 'active', subjects: ['wf-1'] }],
    },
  });
  await applyModelBatch(root, {
    file: 'model/file-b.yaml',
    payload: {
      claims: [{ id: 'cl-in-b', kind: 'assertion', headline: 'Claim B', status: 'active', subjects: ['wf-1'] }],
    },
  });

  const beforeA = readFileSync(join(root, 'model/file-a.yaml'), 'utf8');
  const beforeB = readFileSync(join(root, 'model/file-b.yaml'), 'utf8');

  // --old lives in file-a, not file-b -> must fail with kb_supersede_missing_old
  await assert.rejects(
    () =>
      supersedeClaim(root, {
        file: 'model/file-b.yaml',
        oldId: 'cl-in-a',
        newId: 'cl-in-b',
      }),
    (err) => err.code === 'kb_supersede_missing_old' && /kb_supersede_missing_old/.test(err.message),
  );

  // --new does not exist in vault graph -> must fail with kb_supersede_missing_new
  await assert.rejects(
    () =>
      supersedeClaim(root, {
        file: 'model/file-a.yaml',
        oldId: 'cl-in-a',
        newId: 'cl-nonexistent',
      }),
    (err) => err.code === 'kb_supersede_missing_new' && /kb_supersede_missing_new/.test(err.message),
  );

  // Self-superseding (--old === --new) -> must fail immediately with kb_supersede_same_id
  await assert.rejects(
    () =>
      supersedeClaim(root, {
        file: 'model/file-a.yaml',
        oldId: 'cl-in-a',
        newId: 'cl-in-a',
      }),
    (err) => err.code === 'kb_supersede_same_id' && /kb_supersede_same_id/.test(err.message),
  );

  // Also verify via CLI invocation with --old clm-1 --new clm-1
  assert.throws(
    () =>
      execFileSync(
        process.execPath,
        [kbGraphScript, 'supersede', '--root', root, '--file', 'model/file-a.yaml', '--old', 'clm-1', '--new', 'clm-1'],
        { encoding: 'utf8', stdio: 'pipe' },
      ),
    (err) => err.status === 1 && JSON.parse(err.stdout).code === 'kb_supersede_same_id',
  );

  assert.equal(readFileSync(join(root, 'model/file-a.yaml'), 'utf8'), beforeA);
  assert.equal(readFileSync(join(root, 'model/file-b.yaml'), 'utf8'), beforeB);
});

test('S9: semantic-only inquire.js falls back to lexical text query with supplied terms and never returns unrelated browse rows', async (t) => {
  const root = makeTempVault(t, 'ao-kb-s9-inquire-');
  cpSync(new URL('lib/', readsDir), join(root, '.rhizome/modules/kb/scripts/reads/lib'), {
    recursive: true,
  });
  cpSync(scriptLibDir, join(root, '.rhizome/modules/kb/scripts/lib'), { recursive: true });
  cpSync(viewsLibDir, join(root, '.rhizome/modules/kb/views/knowledge/lib'), { recursive: true });
  mkdirSync(join(root, '.rhizome/modules/kb/bindings'), { recursive: true });
  writeFileSync(
    join(root, '.rhizome/modules/kb/bindings/selection.json'),
    JSON.stringify({ formatVersion: 1, mode: 'native', accountRoot: '.', product: null }),
  );

  const seenQueries = [];
  const mockData = {
    kbItem: [
      { kbId: 'wf-idempotency', kind: 'workflow', name: 'Idempotency Retry Flow', notePath: 'model/pay.yaml', products: [] },
      { kbId: 'wf-unrelated', kind: 'workflow', name: 'Office Lunch Menu', notePath: 'model/misc.yaml', products: [] },
    ],
    kbClaim: [],
    kbRule: [],
    kbAttribute: [],
    kbTransition: [],
    kbCheck: [],
    assertion: [],
    concept: [],
    source: [],
    artifact: [],
  };

  const rzm = {
    async ontologyQuery({ query }) {
      seenQueries.push(query);
      if (query.includes('__type(name: "KbGraphRecord")')) {
        return { ok: true, payload: { data: { __type: { possibleTypes: [] } } } };
      }
      if (query.includes('semantic:')) {
        return { ok: true, payload: { errors: [{ message: 'semantic embeddings unavailable' }] } };
      }
      const rootMatch = /\br:\s*(\w+)\(([^)]*)\)/.exec(query);
      if (!rootMatch) return { ok: true, payload: { data: {} } };
      const rootName = rootMatch[1];
      const argsStr = rootMatch[2];
      let rows = [...(mockData[rootName] ?? [])];
      const textMatch = /text:\s*"([^"]+)"/.exec(argsStr);
      if (textMatch) {
        const needle = textMatch[1].toLowerCase();
        rows = rows.filter((r) => JSON.stringify(r).toLowerCase().includes(needle));
      }
      return {
        ok: true,
        payload: {
          data: { r: rows },
          extensions: { typedRoots: { r: { status: 'complete', hasMore: false } } },
        },
      };
    },
  };

  const runRead = async (inputObj) => {
    const code = readFileSync(new URL('inquire.js', readsDir), 'utf8');
    return await new AsyncFunction('input', 'rzm', code)(inputObj, rzm);
  };

  const prevCwd = process.cwd();
  process.chdir(root);
  try {
    // 1. Semantic-only string/array -> lexical-fallback with supplied terms (NO unrelated browse rows!)
    const fallbackRes = await runRead({ semantic: ['idempotency', 'retry'], roots: ['kbItem'] });
    assert.equal(fallbackRes.recallMode, 'lexical-fallback');
    assert.ok(fallbackRes.semanticFallbackReason);
    assert.deepEqual(
      fallbackRes.hits.filter((h) => h.root === 'kbItem').map((h) => h.id),
      ['wf-idempotency'],
    );
    assert.ok(
      seenQueries.some((q) => q.includes('kbItem(first: 12, text: "idempotency retry")')),
      'must query text: with joined semantic terms',
    );

    // 2. Semantic: true with no terms and no text -> unavailable, zero browse rows
    seenQueries.length = 0;
    const emptySemanticRes = await runRead({ semantic: true, roots: ['kbItem'] });
    assert.equal(emptySemanticRes.recallMode, 'unavailable');
    assert.equal(emptySemanticRes.totalHits, 0);
    assert.deepEqual(emptySemanticRes.hits, []);
    assert.equal(emptySemanticRes.byRootCounts.kbItem, 0);
    assert.equal(
      seenQueries.some((q) => q.includes('kbItem(')),
      false,
      'must not run unfiltered browse query when semantic terms are empty',
    );
  } finally {
    process.chdir(prevCwd);
  }
});

test('S10: apply, link, and supersede reject paths outside model/ and .yml files with kb_invalid_model_path', async (t) => {
  const root = makeTempVault(t, 'ao-kb-s10-path-');

  for (const badFile of ['notes/foo.yaml', 'model/foo.yml', 'products/alpha/notes/foo.yaml', 'products/alpha/model/foo.yml']) {
    await assert.rejects(
      () =>
        applyModelBatch(root, {
          file: badFile,
          payload: { items: [{ id: 'wf-1', kind: 'workflow', name: 'Bad' }] },
        }),
      (err) => err.code === 'kb_invalid_model_path' && /kb_invalid_model_path/.test(err.message),
      `apply must reject ${badFile}`,
    );

    await assert.rejects(
      () =>
        linkModelNodes(root, {
          file: badFile,
          id: 'cl-1',
          from: 'a',
          predicate: 'supports',
          to: 'b',
        }),
      /kb_invalid_model_path/,
      `link must reject ${badFile}`,
    );

    await assert.rejects(
      () =>
        supersedeClaim(root, {
          file: badFile,
          oldId: 'cl-old',
          newId: 'cl-new',
        }),
      /kb_invalid_model_path/,
      `supersede must reject ${badFile}`,
    );
  }
});

test('Greptile P1: apply, link, and supersede respect .rhizome/source-ownership.yml and fail closed on invalid ownership config', async (t) => {
  const root = makeTempVault(t, 'ao-kb-ownership-');
  await applyModelBatch(root, {
    file: 'model/owned.yaml',
    payload: {
      items: [
        { id: 'wf-own', kind: 'workflow', name: 'Owned Flow' },
        { id: 'svc-own', kind: 'component', name: 'Owned Service' },
      ],
      claims: [
        { id: 'cl-old-own', kind: 'assertion', headline: 'Old claim', subjects: ['wf-own'] },
        { id: 'cl-new-own', kind: 'assertion', headline: 'New claim', subjects: ['wf-own'] },
      ],
    },
  });
  const beforeText = readFileSync(join(root, 'model/owned.yaml'), 'utf8');

  mkdirSync(join(root, '.rhizome'), { recursive: true });
  writeFileSync(
    join(root, '.rhizome/source-ownership.yml'),
    [
      'sources:',
      '  - owner: External Compiler',
      '    reason: Model YAML is generated externally.',
      '    paths:',
      '      - model/**',
      '',
    ].join('\n'),
  );

  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'model/owned.yaml',
        payload: { items: [{ id: 'wf-own', kind: 'workflow', name: 'Overwritten' }] },
      }),
    (err) => err.code === 'kb_source_owned' && /External Compiler/.test(err.message),
  );

  await assert.rejects(
    () =>
      linkModelNodes(root, {
        file: 'model/owned.yaml',
        id: 'cl-link-own',
        from: 'wf-own',
        predicate: 'depends_on',
        to: 'svc-own',
      }),
    (err) => err.code === 'kb_source_owned',
  );

  await assert.rejects(
    () =>
      supersedeClaim(root, {
        file: 'model/owned.yaml',
        oldId: 'cl-old-own',
        newId: 'cl-new-own',
      }),
    (err) => err.code === 'kb_source_owned',
  );

  assert.equal(readFileSync(join(root, 'model/owned.yaml'), 'utf8'), beforeText);

  // Malformed source-ownership.yml must fail closed.
  writeFileSync(
    join(root, '.rhizome/source-ownership.yml'),
    'sources:\n  - owner: Broken\n',
  );
  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'model/owned.yaml',
        payload: { items: [{ id: 'wf-own', kind: 'workflow', name: 'Should fail closed' }] },
      }),
    (err) => err.code === 'kb_source_ownership_invalid',
  );
  assert.equal(readFileSync(join(root, 'model/owned.yaml'), 'utf8'), beforeText);
});

test('Greptile P1: apply rejects duplicate YAML record IDs across different files while allowing same-file upsert', async (t) => {
  const root = makeTempVault(t, 'ao-kb-dup-id-');
  const first = await applyModelBatch(root, {
    file: 'model/a.yaml',
    payload: {
      items: [{ id: 'wf-checkout', kind: 'workflow', name: 'Checkout v1' }],
    },
  });
  assert.equal(first.ok, true);

  // Same ID in a different file (same collection) must be rejected with kb_duplicate_id.
  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'model/b.yaml',
        payload: {
          items: [{ id: 'wf-checkout', kind: 'workflow', name: 'Checkout duplicate' }],
        },
      }),
    (err) =>
      err.code === 'kb_duplicate_id' &&
      /wf-checkout/.test(err.message) &&
      /model\/a\.yaml/.test(err.message),
  );
  assert.equal(existsSync(join(root, 'model/b.yaml')), false);

  // Updating the same ID inside its owning file model/a.yaml still succeeds idempotently.
  const updated = await applyModelBatch(root, {
    file: 'model/a.yaml',
    payload: {
      items: [{ id: 'wf-checkout', kind: 'workflow', name: 'Checkout v2' }],
    },
  });
  assert.equal(updated.ok, true);
  assert.equal(updated.updated, 1);
});

test('Greptile P1: audit, query, and traverse surface unreadable/corrupt YAML files instead of hiding them', async (t) => {
  const root = makeTempVault(t, 'ao-kb-unreadable-');
  await applyModelBatch(root, {
    file: 'model/good.yaml',
    payload: {
      items: [{ id: 'wf-good', kind: 'workflow', name: 'Healthy Flow' }],
    },
  });
  // Write a YAML file with an unsupported anchor so parseModelYaml throws.
  writeFileSync(
    join(root, 'model/broken.yaml'),
    'items:\n  - &base\n    id: wf-broken\n    kind: workflow\n    name: Broken\n',
  );

  const audit = await auditVaultGraph(root, { packet: true });
  assert.equal(audit.ok, false);
  assert.equal(audit.incomplete, true);
  assert.equal(audit.counts.unreadableFiles, 1);
  assert.equal(audit.unreadableFiles.length, 1);
  assert.equal(audit.unreadableFiles[0].path, 'model/broken.yaml');
  assert.equal(audit.report.incomplete, true);
  assert.equal(audit.report.truncated, true);
  assert.ok(audit.report.truncatedRoots.includes('model/broken.yaml'));
  assert.ok(audit.report.findings.some((f) => f.code === 'UNREADABLE_MODEL_FILE'));
  assert.equal(audit.report.counts.total, audit.report.findings.length);
  assert.equal(audit.report.counts.byCode.UNREADABLE_MODEL_FILE, 1);
  assert.equal(audit.judgePacket.incomplete, true);
  assert.equal(audit.judgePacket.unreadableFiles.length, 1);
  assert.equal(audit.judgePacket.unreadableFiles[0].path, 'model/broken.yaml');
  assert.equal(
    audit.judgePacket.deterministicAudit.counts.total,
    audit.judgePacket.deterministicAudit.findings.length,
  );
  assert.equal(audit.judgePacket.deterministicAudit.counts.byCode.UNREADABLE_MODEL_FILE, 1);

  const query = await queryVaultGraph(root, { text: 'Healthy' });
  assert.equal(query.incomplete, true);
  assert.equal(query.unreadableFiles.length, 1);
  assert.equal(query.unreadableFiles[0].path, 'model/broken.yaml');

  const traverse = await traverseVaultGraph(root, { id: 'wf-good', hops: 1 });
  assert.equal(traverse.incomplete, true);
  assert.equal(traverse.unreadableFiles.length, 1);
  assert.equal(traverse.unreadableFiles[0].path, 'model/broken.yaml');

  // CLI audit must exit non-zero while still emitting the structured incomplete report.
  const cli = spawnSync(process.execPath, [kbGraphScript, 'audit', '--root', root], {
    encoding: 'utf8',
  });
  assert.notEqual(cli.status, 0);
  const parsed = JSON.parse(cli.stdout);
  assert.equal(parsed.ok, false);
  assert.equal(parsed.incomplete, true);
  assert.equal(parsed.unreadableFiles[0].path, 'model/broken.yaml');
});

test('Greptile P1: parseModelYaml and apply refuse unsafe large YAML integers before rewriting the file', async (t) => {
  const root = makeTempVault(t, 'ao-kb-unsafe-int-');
  mkdirSync(join(root, 'model'), { recursive: true });
  const original = [
    'items:',
    '  - id: wf-snowflake',
    '    kind: workflow',
    '    name: Snowflake Flow',
    '    externalId: 9007199254740993',
    '',
  ].join('\n');
  writeFileSync(join(root, 'model/snowflake.yaml'), original);

  assert.throws(() => parseModelYaml(original), /kb_yaml_unsupported/);

  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'model/snowflake.yaml',
        payload: {
          items: [{ id: 'wf-other', kind: 'workflow', name: 'Unrelated Update' }],
        },
      }),
    (err) => err.code === 'kb_yaml_unsupported' && /9007199254740993/.test(err.message),
  );
  // Original file must remain byte-for-byte intact (no silent rounding to 9007199254740992).
  assert.equal(readFileSync(join(root, 'model/snowflake.yaml'), 'utf8'), original);

  // Quoted large integer string and safe integers round-trip losslessly.
  const safeYaml = [
    'items:',
    '  - id: wf-safe',
    '    kind: workflow',
    '    name: Safe Flow',
    '    externalId: "9007199254740993"',
    '    maxSafe: 9007199254740991',
    '    minSafe: -9007199254740991',
    '',
  ].join('\n');
  const parsedSafe = parseModelYaml(safeYaml);
  assert.equal(parsedSafe.items[0].externalId, '9007199254740993');
  assert.equal(parsedSafe.items[0].maxSafe, 9007199254740991);
  assert.equal(parsedSafe.items[0].minSafe, -9007199254740991);

  // JSON-form YAML and JSON CLI --input with unsafe integers must also be refused before rewriting.
  const jsonFormYaml = '{"items":[{"id":"wf-json","kind":"workflow","name":"JSON","externalId":9007199254740993}]}\n';
  assert.throws(() => parseModelYaml(jsonFormYaml), /kb_yaml_unsupported/);

  // Valid non-JSON YAML flow mappings with single-quoted large digits or unquoted IDs containing large digits must parse cleanly.
  const singleQuotedFlow = "{items: [{id: wf, kind: workflow, name: Flow, externalId: '9007199254740993'}]}\n";
  const parsedSingleFlow = parseModelYaml(singleQuotedFlow);
  assert.equal(parsedSingleFlow.items[0].id, 'wf');
  assert.equal(parsedSingleFlow.items[0].externalId, '9007199254740993');

  const unquotedIdFlow = '{items: [{id: wf-9007199254740993, kind: workflow, name: FlowId}]}\n';
  const parsedIdFlow = parseModelYaml(unquotedIdFlow);
  assert.equal(parsedIdFlow.items[0].id, 'wf-9007199254740993');
  writeFileSync(join(root, 'model/json-form.yaml'), jsonFormYaml);
  await assert.rejects(
    () =>
      applyModelBatch(root, {
        file: 'model/json-form.yaml',
        payload: { items: [{ id: 'wf-other-2', kind: 'workflow', name: 'Other' }] },
      }),
    (err) => err.code === 'kb_yaml_unsupported',
  );
  assert.equal(readFileSync(join(root, 'model/json-form.yaml'), 'utf8'), jsonFormYaml);

  const cliUnsafe = spawnSync(
    process.execPath,
    [
      kbGraphScript,
      'apply',
      '--root',
      root,
      '--file',
      'model/cli-unsafe.yaml',
      '--input',
      '{"items":[{"id":"wf-cli","kind":"workflow","name":"CLI","externalId":9007199254740993}]}',
    ],
    { encoding: 'utf8' },
  );
  assert.notEqual(cliUnsafe.status, 0);
  assert.match(cliUnsafe.stdout + cliUnsafe.stderr, /kb_yaml_unsupported/);
  assert.equal(existsSync(join(root, 'model/cli-unsafe.yaml')), false);
});

test('Greptile P1: Markdown source notes with large integers or malformed frontmatter never crash unrelated graph commands', async (t) => {
  const root = makeTempVault(t, 'ao-kb-md-frontmatter-');
  mkdirSync(join(root, 'sources'), { recursive: true });
  writeFileSync(
    join(root, 'sources/ext-ticket.md'),
    '---\nid: src-ext-ticket\nheadline: External Ticket\nexternalId: 9007199254740993\n---\n# External Ticket\nBody text.\n',
  );

  // Source note with large integer frontmatter must NOT fail apply, query, or audit.
  const applied = await applyModelBatch(root, {
    file: 'model/work.yaml',
    payload: {
      items: [{ id: 'wf-ext', kind: 'workflow', name: 'External Sync' }],
      claims: [
        {
          id: 'cl-ext',
          kind: 'assertion',
          headline: 'Cites external ticket',
          subjects: ['wf-ext'],
          evidence: ['ext-ticket'],
        },
      ],
    },
  });
  assert.equal(applied.ok, true);

  const queried = await queryVaultGraph(root, { text: 'External Ticket' });
  assert.equal(queried.ok, true);
  assert.equal(queried.incomplete, false);
  assert.ok(queried.results.some((r) => r.id === 'src-ext-ticket'));

  const auditedOk = await auditVaultGraph(root, { packet: true });
  assert.equal(auditedOk.ok, true);
  assert.equal(auditedOk.incomplete, false);

  // Now add a genuinely broken Markdown frontmatter (unsupported YAML anchor) -> must NOT crash
  // unrelated apply/query/audit; instead surfaces as unreadableFiles + incomplete audit!
  writeFileSync(
    join(root, 'sources/broken-fm.md'),
    '---\nid: &a broken\n---\n# Broken Frontmatter\n',
  );
  const applyStillWorks = await applyModelBatch(root, {
    file: 'model/work.yaml',
    payload: { items: [{ id: 'wf-ext-2', kind: 'workflow', name: 'Second Flow' }] },
  });
  assert.equal(applyStillWorks.ok, true);

  const queryIncomplete = await queryVaultGraph(root, { text: 'Second Flow' });
  assert.equal(queryIncomplete.ok, true);
  assert.equal(queryIncomplete.incomplete, true);
  assert.equal(queryIncomplete.unreadableFiles.length, 1);
  assert.equal(queryIncomplete.unreadableFiles[0].path, 'sources/broken-fm.md');

  const auditIncomplete = await auditVaultGraph(root, { packet: true });
  assert.equal(auditIncomplete.ok, false);
  assert.equal(auditIncomplete.incomplete, true);
  assert.equal(auditIncomplete.unreadableFiles[0].path, 'sources/broken-fm.md');
  assert.equal(auditIncomplete.report.counts.total, auditIncomplete.report.findings.length);
  assert.equal(auditIncomplete.report.counts.byCode.UNREADABLE_MODEL_FILE, 1);
  assert.equal(
    auditIncomplete.judgePacket.deterministicAudit.counts.total,
    auditIncomplete.judgePacket.deterministicAudit.findings.length,
  );
  assert.equal(auditIncomplete.judgePacket.deterministicAudit.counts.byCode.UNREADABLE_MODEL_FILE, 1);
});

test('Council v5 fixes: sensitivity round-trips on YAML RECORDs and audit surfaces open blocking .kb/curation/_conflicts.md entries', async (t) => {
  const root = makeTempVault(t, 'ao-kb-sensitivity-conflicts-');
  mkdirSync(join(root, '.kb/curation'), { recursive: true });
  writeFileSync(
    join(root, '.kb/curation/_conflicts.md'),
    [
      '# Conflicts',
      '',
      '## Active',
      '',
      '### cf-003: Agents in MVP scope',
      '- **State**: active',
      '- **Impact**: blocking',
      '- **Claims**: [[a-agents-mvp]] vs [[a-manual-first]]',
      '',
      '## Settled',
      '',
      '### cf-001: Settled item',
      '- **State**: resolved',
      '- **Impact**: blocking',
      '',
    ].join('\n'),
  );

  const res = await applyModelBatch(root, {
    file: 'model/sensitive.yaml',
    payload: {
      items: [
        {
          id: 'opt-internal',
          kind: 'option',
          name: 'Internal Escalation Option',
          status: 'proposed',
          sensitivity: 'internal',
        },
      ],
      claims: [
        {
          id: 'cl-internal-risk',
          kind: 'tension',
          headline: 'Sponsor budget ceiling is tighter than stated',
          status: 'open',
          severity: 'medium',
          sensitivity: 'leadership',
          subjects: ['opt-internal'],
        },
      ],
      rules: [
        {
          id: 'rule-redaction',
          ruleKind: 'guardrail',
          title: 'Exclude restricted records from client briefs',
          severity: 'high',
          sensitivity: 'team-only',
          appliesTo: ['opt-internal'],
        },
      ],
      checks: [
        {
          id: 'chk-brief-filter',
          checkKind: 'eval',
          title: 'Client brief sensitivity filter check',
          evalStatus: 'passing',
          sensitivity: 'internal',
          subjects: ['opt-internal'],
        },
      ],
    },
  });
  assert.equal(res.ok, true);

  const parsed = parseModelYaml(readFileSync(join(root, 'model/sensitive.yaml'), 'utf8'));
  assert.equal(parsed.items[0].sensitivity, 'internal');
  assert.equal(parsed.claims[0].sensitivity, 'leadership');
  assert.equal(parsed.rules[0].sensitivity, 'team-only');
  assert.equal(parsed.checks[0].sensitivity, 'internal');

  const audit = await auditVaultGraph(root);
  assert.equal(audit.ok, true);
  assert.ok(
    audit.report.findings.some((f) => f.code === 'UNRESOLVED_HIGH_TENSION' && f.subjectRef === 'cf-003'),
    'open blocking cf-003 from _conflicts.md must surface as UNRESOLVED_HIGH_TENSION',
  );
  assert.equal(
    audit.report.findings.some((f) => f.subjectRef === 'cf-001'),
    false,
    'settled cf-001 must not trigger UNRESOLVED_HIGH_TENSION',
  );

  // Audience filtering via standalone audit --audience client strips restricted YAML records from JudgePacket.
  const clientAudit = await auditVaultGraph(root, { packet: true, audience: 'client' });
  assert.equal(clientAudit.judgePacket.meta.audience, 'client');
  assert.equal(clientAudit.judgePacket.meta.restrictedOmittedCount, 4);
  assert.equal(clientAudit.judgePacket.authoredSummary.items.length, 0);
  assert.equal(clientAudit.judgePacket.authoredSummary.claims.length, 0);
  assert.equal(clientAudit.judgePacket.authoredSummary.rules.length, 0);
  assert.equal(clientAudit.judgePacket.authoredSummary.checks.length, 0);
  assert.equal(clientAudit.judgePacket.coverageSummary.invariants.total, 0);
  assert.deepEqual(clientAudit.judgePacket.coverageSummary.invariantRows, []);
  assert.deepEqual(clientAudit.judgePacket.coverageSummary.hypothesisGroups, []);
  const serializedClientPacket = JSON.stringify(clientAudit.judgePacket);
  for (const leaked of [
    'rule-redaction',
    'Exclude restricted records from client briefs',
    'opt-internal',
    'cl-internal-risk',
    'chk-brief-filter',
  ]) {
    assert.equal(
      serializedClientPacket.includes(leaked),
      false,
      `client JudgePacket must not leak restricted token "${leaked}"`,
    );
  }
});

test('module action reads the complete UTF-8 packet when it exceeds the stdin pipe buffer', (t) => {
  const root = makeTempVault(t);
  const file = 'model/checkout.yaml';
  const summary = 'Café orders ☕ '.repeat(64 * 1024);
  const input = JSON.stringify({
    items: [{ id: 'wf-checkout', kind: 'workflow', name: 'Checkout', summary }],
  });
  const action = spawnSync(process.execPath, [kbGraphScript], {
    cwd: root,
    input: JSON.stringify({ command: 'apply', file, input }),
    encoding: 'utf8',
    timeout: 10_000,
  });
  assert.equal(action.status, 0, action.stdout || action.stderr || action.error?.message);
  assert.equal(JSON.parse(action.stdout).inserted, 1);
  const saved = parseModelYaml(readFileSync(join(root, file), 'utf8'));
  assert.equal(saved.items[0].summary, summary);
});

test('Windows CI regression: CLI subcommands that do not read stdin exit promptly even when child.stdin stays open', async (t) => {
  const root = makeTempVault(t, 'ao-kb-open-stdin-');

  // Deliberately leave child.stdin open (do NOT call child.stdin.end()) to mirror Windows execFile pipe behavior.
  const runWithOpenStdin = (args) =>
    new Promise((resolvePromise, rejectPromise) => {
      execFile(process.execPath, [kbGraphScript, ...args], { encoding: 'utf8', timeout: 10_000 }, (err, stdout, stderr) => {
        if (err) {
          rejectPromise(new Error(`kb-graph ${args[0]} failed: ${err.message}\nstdout: ${stdout}\nstderr: ${stderr}`));
          return;
        }
        resolvePromise(JSON.parse(stdout));
      });
    });

  const payload = JSON.stringify({
    items: [{ id: 'wf-open-pipe', kind: 'workflow', name: 'Open Stdin Workflow' }],
  });
  const applied = await runWithOpenStdin([
    'apply',
    '--root',
    root,
    '--file',
    'model/open-stdin.yaml',
    '--input',
    payload,
  ]);
  assert.equal(applied.ok, true);
  assert.equal(applied.inserted, 1);

  const queried = await runWithOpenStdin(['query', '--root', root, '--text', 'Open Stdin']);
  assert.equal(queried.ok, true);
  assert.ok(queried.results.some((r) => r.id === 'wf-open-pipe'));

  const traversed = await runWithOpenStdin(['traverse', '--root', root, '--id', 'wf-open-pipe', '--hops', '1']);
  assert.equal(traversed.ok, true);
  assert.ok(traversed.nodes.some((n) => n.id === 'wf-open-pipe'));

  const audited = await runWithOpenStdin(['audit', '--root', root, '--packet-only']);
  assert.ok(audited.authoredSummary.items.some((i) => i.id === 'wf-open-pipe'));
});

test('PR #207 field-test regressions: client audience strips reads/thin-ice.js report & all reads/*.js, GraphQL reads suppress false NON_MONOTONIC_ORDER, and audit --verify-quotes groups timestamp locators + supports --model-only', async (t) => {
  // --- Part A: Code-mode reads/*.js (Bug 1 + Bug 2) ---
  const readsRoot = makeTempVault(t, 'ao-reads-field-fixes-');
  cpSync(new URL('lib/', readsDir), join(readsRoot, '.rhizome/modules/kb/scripts/reads/lib'), {
    recursive: true,
  });
  cpSync(scriptLibDir, join(readsRoot, '.rhizome/modules/kb/scripts/lib'), { recursive: true });
  cpSync(viewsLibDir, join(readsRoot, '.rhizome/modules/kb/views/knowledge/lib'), { recursive: true });
  mkdirSync(join(readsRoot, '.rhizome/modules/kb/bindings'), { recursive: true });
  writeFileSync(
    join(readsRoot, '.rhizome/modules/kb/bindings/selection.json'),
    JSON.stringify({ formatVersion: 1, mode: 'native', accountRoot: '.', product: null }),
  );

  const mockData = {
    kbItem: [
      { kbId: 'wf-deal', kind: 'workflow', name: 'Deal Flow', notePath: 'model/sales.yaml', products: [] },
      // Deliberately out of numeric order (order 7 before order 1) to simulate SQLite/title order
      { kbId: 'step-07', kind: 'step', name: 'Close Deal', order: 7, actor: 'AE', parentIds: ['wf-deal'], handledByIds: ['comp-public'], notePath: 'model/sales.yaml', products: [] },
      { kbId: 'step-01', kind: 'step', name: 'Capture Lead', order: 1, actor: 'SDR', parentIds: ['wf-deal'], handledByIds: ['comp-public'], notePath: 'model/sales.yaml', products: [] },
      { kbId: 'comp-public', kind: 'component', name: 'Public CRM API', surfaceKind: 'api', status: 'active', enforcesIds: ['rule-public', 'rule-secret-margin'], notePath: 'model/sales.yaml', products: [] },
      { kbId: 'comp-secret', kind: 'component', name: 'Internal Margin Engine', surfaceKind: 'api', status: 'active', sensitivity: 'team-only', enforcesIds: ['rule-secret-margin'], notePath: 'model/sales.yaml', products: [] },
      { kbId: 'beh-secret', kind: 'behavior', name: 'Internal Pricing Protocol', sensitivity: 'internal', notePath: 'model/sales.yaml', products: [] },
    ],
    kbClaim: [
      { kbId: 'cl-ground-1', kind: 'assertion', headline: 'Lead capture confirmed', predicate: 'supports', status: 'active', provenanceSource: 's-pub', subjectIds: ['step-01', 'step-07', 'wf-deal', 'comp-public'], objectIds: [], evidenceIds: [], notePath: 'model/sales.yaml', products: [] },
      { kbId: 'cl-secret-risk', kind: 'tension', headline: 'Confidential 42% margin floor risk', severity: 'critical', status: 'open', sensitivity: 'team-only', subjectIds: ['comp-secret'], objectIds: ['rule-secret-margin'], evidenceIds: [], notePath: 'model/sales.yaml', products: [] },
    ],
    kbRule: [
      { kbId: 'rule-public', ruleKind: 'invariant', title: 'Public auth required', severity: 'high', appliesToSurfaceKinds: ['api'], appliesToIds: ['comp-public'], notePath: 'model/sales.yaml', products: [] },
      { kbId: 'rule-secret-margin', ruleKind: 'invariant', title: 'Confidential gross margin floor', severity: 'critical', sensitivity: 'internal', appliesToSurfaceKinds: ['api'], appliesToIds: ['comp-secret'], notePath: 'model/sales.yaml', products: [] },
    ],
    kbAttribute: [],
    kbTransition: [
      { kbId: 'tr-secret', transitionKind: 'state_transition', name: 'Secret Override', sensitivity: 'leadership', behaviorIds: ['beh-secret'], fromStateIds: [], eventIds: [], toStateIds: [], emittedByIds: [], handledByIds: ['comp-secret'], enforcesIds: ['rule-secret-margin'], notePath: 'model/sales.yaml', products: [] },
    ],
    kbCheck: [
      { kbId: 'chk-public', checkKind: 'integration_test', title: 'Public auth check', evalStatus: 'passing', subjectIds: ['comp-public'], verifiesIds: ['rule-public'], notePath: 'model/sales.yaml', products: [] },
      { kbId: 'chk-secret', checkKind: 'eval', title: 'Secret margin eval', evalStatus: 'failing', sensitivity: 'confidential', subjectIds: ['comp-secret'], verifiesIds: ['rule-secret-margin'], notePath: 'model/sales.yaml', products: [] },
    ],
    assertion: [],
    concept: [],
    source: [],
    artifact: [],
    conflictRegistry: [],
  };

  const rzm = {
    async ontologyQuery({ query }) {
      if (query.includes('__type(name: "KbGraphRecord")')) {
        return { ok: true, payload: { data: { __type: { possibleTypes: [] } } } };
      }
      const rootMatch = /\br:\s*(\w+)\(([^)]*)\)/.exec(query);
      if (!rootMatch) return { ok: true, payload: { data: {} } };
      const rootName = rootMatch[1];
      const argsStr = rootMatch[2];
      let rows = [...(mockData[rootName] ?? [])];
      const kindFilter = /field:\s*"kind",\s*op:\s*eq,\s*value:\s*"([^"]+)"/.exec(argsStr);
      if (kindFilter) rows = rows.filter((r) => r.kind === kindFilter[1]);
      const textMatch = /text:\s*"([^"]+)"/.exec(argsStr);
      if (textMatch) {
        const needle = textMatch[1].toLowerCase();
        rows = rows.filter((r) => JSON.stringify(r).toLowerCase().includes(needle));
      }
      return {
        ok: true,
        payload: {
          data: { r: rows },
          extensions: { typedRoots: { r: { status: 'complete', hasMore: false } } },
        },
      };
    },
  };

  const runRead = async (scriptName, inputObj) => {
    const code = readFileSync(new URL(scriptName, readsDir), 'utf8');
    return await new AsyncFunction('input', 'rzm', code)(inputObj, rzm);
  };

  const secretTokens = [
    'comp-secret',
    'Internal Margin Engine',
    'beh-secret',
    'Internal Pricing Protocol',
    'cl-secret-risk',
    'Confidential 42% margin floor risk',
    'rule-secret-margin',
    'Confidential gross margin floor',
    'tr-secret',
    'Secret Override',
    'chk-secret',
    'Secret margin eval',
  ];

  const prevCwd = process.cwd();
  process.chdir(readsRoot);
  try {
    // 1. reads/thin-ice.js with audience: "client" leaks ZERO restricted tokens in EITHER report OR judgePacket!
    const clientThinIce = await runRead('thin-ice.js', { audience: 'client', focus: 'client signoff' });
    assert.equal(clientThinIce.judgePacket.meta.audience, 'client');
    assert.equal(clientThinIce.judgePacket.meta.restrictedOmittedCount, 6);
    assert.equal(clientThinIce.report.status, 'sound');
    assert.equal(clientThinIce.report.findings.length, 0);
    const serializedThinIce = JSON.stringify(clientThinIce);
    for (const token of secretTokens) {
      assert.equal(
        serializedThinIce.includes(token),
        false,
        `reads/thin-ice.js client response must not leak "${token}"`,
      );
    }

    // 2. reads/workflow-audit.js suppresses false-positive NON_MONOTONIC_ORDER on SQLite order and filters client audience.
    const wfClient = await runRead('workflow-audit.js', { audience: 'client' });
    assert.equal(
      wfClient.flags.some((f) => f.code === 'NON_MONOTONIC_ORDER'),
      false,
      'workflow-audit.js must not emit false-positive NON_MONOTONIC_ORDER on GraphQL row order',
    );
    assert.deepEqual(
      wfClient.workflows[0].steps.map((s) => s.id),
      ['step-01', 'step-07'],
    );
    for (const token of secretTokens) {
      assert.equal(JSON.stringify(wfClient).includes(token), false, `workflow-audit.js client must not leak "${token}"`);
    }

    // 3. reads/behavior-audit.js, reads/invariant-coverage.js, and reads/inquire.js respect audience: "client".
    const behClient = await runRead('behavior-audit.js', { audience: 'client' });
    for (const token of secretTokens) {
      assert.equal(JSON.stringify(behClient).includes(token), false, `behavior-audit.js client must not leak "${token}"`);
    }

    const invClient = await runRead('invariant-coverage.js', { audience: 'client' });
    assert.deepEqual(invClient.rows.map((r) => r.ruleId), ['rule-public']);
    for (const token of secretTokens) {
      assert.equal(JSON.stringify(invClient).includes(token), false, `invariant-coverage.js client must not leak "${token}"`);
    }

    const inqClient = await runRead('inquire.js', { audience: 'client' });
    for (const token of secretTokens) {
      assert.equal(JSON.stringify(inqClient).includes(token), false, `inquire.js client must not leak "${token}"`);
    }
  } finally {
    process.chdir(prevCwd);
  }

  // --- Part B: Standalone kb-graph.mjs audit --verify-quotes with timestamp legacy assertions & --model-only (Bug 3 + Bug 1) ---
  const vaultRoot = makeTempVault(t, 'ao-kb-audit-field-fixes-');
  mkdirSync(join(vaultRoot, 'sources/_raw'), { recursive: true });
  mkdirSync(join(vaultRoot, 'sources'), { recursive: true });
  mkdirSync(join(vaultRoot, 'assertions'), { recursive: true });

  writeFileSync(join(vaultRoot, 'sources/_raw/spec.txt'), 'Line 1: Public invariant verified.\nLine 2: Stale quote text.\n');
  writeFileSync(
    join(vaultRoot, 'sources/spec.md'),
    '---\nid: "s-spec"\npath: "sources/_raw/spec.txt"\nlocator_scheme: "line"\n---\n# Spec\n',
  );
  writeFileSync(
    join(vaultRoot, 'sources/call.md'),
    '---\nid: "s-call"\nlocator_scheme: "timestamp"\n---\n# Call Recording\n',
  );

  // 25 legacy Markdown assertions with timestamp locators
  for (let i = 0; i < 25; i++) {
    writeFileSync(
      join(vaultRoot, `assertions/ts-${String(i).padStart(2, '0')}.md`),
      [
        '---',
        `id: "a-ts-${String(i).padStart(2, '0')}"`,
        `headline: "Call timestamp observation ${i}"`,
        'status: "active"',
        'provenance:',
        '  source: "s-call"',
        `  locator: "00:${String(i).padStart(2, '0')}:10-00:${String(i).padStart(2, '0')}:40"`,
        '---',
        'Call recording note.',
        '',
      ].join('\n'),
    );
  }
  // 1 legacy Markdown assertion with a real text mismatch
  writeFileSync(
    join(vaultRoot, 'assertions/real-mismatch.md'),
    [
      '---',
      'id: "a-real-mismatch"',
      'headline: "Mismatched text quote"',
      'status: "active"',
      'provenance:',
      '  source: "s-spec"',
      '  locator: "L2-L2"',
      '  quote_hash: "sha256:0000000000000000000000000000000000000000000000000000000000000000"',
      '---',
      'Real mismatch.',
      '',
    ].join('\n'),
  );

  await applyModelBatch(vaultRoot, {
    file: 'model/core.yaml',
    payload: {
      items: [
        { id: 'comp-api', kind: 'component', name: 'Orders API', surfaceKind: 'api', status: 'active' },
        { id: 'comp-internal', kind: 'component', name: 'Secret Cost Service', surfaceKind: 'api', status: 'active', sensitivity: 'team-only' },
      ],
      rules: [
        { id: 'rule-crit', ruleKind: 'invariant', title: 'No negative totals', severity: 'high', appliesToSurfaceKinds: ['api'] },
      ],
      claims: [
        {
          id: 'cl-verified-model',
          kind: 'assertion',
          headline: 'API spec verified',
          predicate: 'supports',
          subjects: ['comp-api'],
          provenance: { source: 's-spec', locator: 'L1-L1' },
        },
        {
          id: 'cl-viol-crit',
          kind: 'assertion',
          headline: 'Negative total observed',
          predicate: 'violates',
          subjects: ['comp-api'],
          objects: ['rule-crit'],
        },
      ],
    },
  });

  // Full audit --verify-quotes --packet: timestamp assertions collapse into ONE low UNSUPPORTED_LOCATOR_SCHEME!
  const fullAudit = await auditVaultGraph(vaultRoot, { verifyQuotes: true, packet: true });
  const unsupportedFindings = fullAudit.report.findings.filter((f) => f.code === 'UNSUPPORTED_LOCATOR_SCHEME');
  assert.equal(unsupportedFindings.length, 1);
  assert.equal(unsupportedFindings[0].severity, 'low');
  assert.equal(unsupportedFindings[0].details.count, 25);

  const unverifiedFindings = fullAudit.report.findings.filter((f) => f.code === 'UNVERIFIED_QUOTE');
  assert.equal(unverifiedFindings.length, 1);
  assert.equal(unverifiedFindings[0].subjectRef, 'a-real-mismatch');
  assert.equal(unverifiedFindings[0].severity, 'high');

  // VIOLATED_INVARIANT sorts FIRST in JudgePacket ahead of UNVERIFIED_QUOTE!
  assert.equal(fullAudit.judgePacket.deterministicAudit.findings[0].code, 'VIOLATED_INVARIANT');

  // --model-only CLI flag verifies only model/*.yaml quotes
  const modelOnlyCliOut = execFileSync(
    process.execPath,
    [kbGraphScript, 'audit', '--root', vaultRoot, '--verify-quotes', '--model-only'],
    { encoding: 'utf8' },
  );
  const modelOnlyAudit = JSON.parse(modelOnlyCliOut);
  assert.equal(modelOnlyAudit.quoteVerification.checked, 1);
  assert.equal(modelOnlyAudit.quoteVerification.verified, 1);
  assert.equal(modelOnlyAudit.quoteVerification.mismatched, 0);

  // Client audience on standalone auditVaultGraph scrubs restricted tokens from BOTH report and judgePacket!
  const clientStandalone = await auditVaultGraph(vaultRoot, { verifyQuotes: true, packet: true, audience: 'client' });
  const serializedStandalone = JSON.stringify(clientStandalone);
  assert.equal(serializedStandalone.includes('comp-internal'), false);
  assert.equal(serializedStandalone.includes('Secret Cost Service'), false);
});

test('PR #207 council fixes: quoted convention predicates, non-verbose audit caps, multi-product reads, client source/hydrated scrubbing, semantic-first per-root & body hydration, byte budgets', async (t) => {
  // 1. Double-quoted convention predicate (`predicate "reconciles_against"`) works alongside backticked form
  const convRoot = makeTempVault(t, 'ao-kb-quoted-pred-');
  const convApply = await applyModelBatch(convRoot, {
    file: 'model/conventions.yaml',
    payload: {
      items: [
        { id: 'comp-a', kind: 'component', name: 'Ledger A', surfaceKind: 'api' },
        { id: 'comp-b', kind: 'component', name: 'Ledger B', surfaceKind: 'api' },
      ],
      rules: [
        {
          id: 'rule-conv-quoted',
          ruleKind: 'modeling_convention',
          title: 'Allow double-quoted reconciliation predicate',
          action: 'Use predicate "reconciles_against" when linking ledger components.',
        },
      ],
      claims: [
        {
          id: 'cl-reconcile',
          kind: 'relation',
          predicate: 'reconciles_against',
          headline: 'Ledger A reconciles against Ledger B',
          subjects: ['comp-a'],
          objects: ['comp-b'],
        },
      ],
    },
  });
  assert.equal(convApply.ok, true);

  // 2. Non-verbose auditVaultGraph caps findings at 50 and quoteVerification.issues at 30 while preserving totals; verbose returns all
  const capRoot = makeTempVault(t, 'ao-kb-audit-caps-');
  mkdirSync(join(capRoot, 'sources/_raw'), { recursive: true });
  mkdirSync(join(capRoot, 'sources'), { recursive: true });
  writeFileSync(join(capRoot, 'sources/_raw/doc.txt'), 'Line 1 actual text.\n');
  writeFileSync(
    join(capRoot, 'sources/doc.md'),
    '---\nid: "s-doc"\npath: "sources/_raw/doc.txt"\nlocator_scheme: "line"\n---\n# Doc\n',
  );
  const manyItems = Array.from({ length: 65 }, (_, i) => ({
    id: `comp-${String(i).padStart(2, '0')}`,
    kind: 'component',
    name: `Component ${i}`,
    surfaceKind: 'api',
  }));
  const manyBadClaims = Array.from({ length: 35 }, (_, i) => ({
    id: `cl-bad-${String(i).padStart(2, '0')}`,
    kind: 'assertion',
    headline: `Bad quote ${i}`,
    provenance: {
      source: 's-doc',
      locator: 'L1-L1',
      quote_hash: 'sha256:0000000000000000000000000000000000000000000000000000000000000000',
    },
  }));
  await applyModelBatch(capRoot, {
    file: 'model/bulk.yaml',
    payload: { items: manyItems, claims: manyBadClaims },
  });

  const compactAudit = await auditVaultGraph(capRoot, { verifyQuotes: true });
  assert.equal(compactAudit.report.findings.length, 50);
  assert.ok(compactAudit.report.totalFindings > 50);
  assert.equal(compactAudit.report.findingsTruncated, true);
  assert.ok(compactAudit.report.countsByCode.UNVERIFIED_QUOTE >= 35);
  assert.equal(compactAudit.quoteVerification.issues.length, 30);
  assert.equal(compactAudit.quoteVerification.totalIssues, 35);
  assert.equal(compactAudit.quoteVerification.issuesTruncated, true);
  assert.equal(compactAudit.quoteVerification.summary.mismatched, 35);

  const verboseAudit = await auditVaultGraph(capRoot, { verifyQuotes: true, verbose: true });
  assert.equal(verboseAudit.report.findings.length, verboseAudit.report.totalFindings);
  assert.equal(verboseAudit.report.findingsTruncated, false);
  assert.equal(verboseAudit.quoteVerification.issues.length, 35);
  assert.equal(verboseAudit.quoteVerification.issuesTruncated, false);

  // 3. Code-mode reads: multi-product scope, client source & hydrated relation scrubbing, semantic-first per-root, body hydration, workflowId filtering, packetOnly, byte budgets
  const readsRoot = makeTempVault(t, 'ao-reads-council-');
  cpSync(new URL('lib/', readsDir), join(readsRoot, '.rhizome/modules/kb/scripts/reads/lib'), {
    recursive: true,
  });
  cpSync(scriptLibDir, join(readsRoot, '.rhizome/modules/kb/scripts/lib'), { recursive: true });
  cpSync(viewsLibDir, join(readsRoot, '.rhizome/modules/kb/views/knowledge/lib'), { recursive: true });
  mkdirSync(join(readsRoot, '.rhizome/modules/kb/bindings'), { recursive: true });
  writeFileSync(
    join(readsRoot, '.rhizome/modules/kb/bindings/selection.json'),
    JSON.stringify({ formatVersion: 1, mode: 'native', accountRoot: '.', product: null }),
  );
  writeFileSync(
    join(readsRoot, '.rhizome/modules/kb/bindings/knowledge-manifest.json'),
    JSON.stringify({ status: 'ready', context: { products: ['a', 'b', 'c'] } }),
  );

  const mockData = {
    source: [
      { kbId: 's-pub', title: 'Public Spec', path: 'sources/public-spec.md', sensitivity: 'public', products: ['a'], locatorScheme: 'line', sourceKind: 'doc' },
      { kbId: 's-secret-board', title: 'Board Deck', path: 'sources/secret-board-deck.md', sensitivity: 'confidential', products: ['a'], locatorScheme: 'line', sourceKind: 'doc' },
    ],
    assertion: [
      { kbId: 'a-pub-1', headline: 'Checkout retry assertion', path: 'assertions/checkout-retry.md', sensitivity: 'public', products: ['a'], provenanceSource: 's-pub' },
      { kbId: 'a-c-only', headline: 'Product C checkout note', path: 'products/c/assertions/c-only.md', sensitivity: 'public', products: ['c'] },
    ],
    concept: [],
    artifact: [],
    kbItem: [
      { kbId: 'wf-1', kind: 'workflow', name: 'Workflow One', notePath: 'model/a.yaml', products: ['a'] },
      { kbId: 'st-1a', kind: 'step', name: 'Step 1A', order: 1, actor: 'User', parentIds: ['wf-1'], handledByIds: ['comp-a'], notePath: 'model/a.yaml', products: ['a'] },
      { kbId: 'st-1b', kind: 'step', name: 'Step 1B', order: 2, actor: 'System', parentIds: ['wf-1'], handledByIds: ['comp-a'], notePath: 'model/a.yaml', products: ['a'] },
      { kbId: 'wf-2', kind: 'workflow', name: 'Workflow Two', notePath: 'model/b.yaml', products: ['b'] },
      { kbId: 'st-2a', kind: 'step', name: 'Step 2A Missing Actor', order: 1, parentIds: ['wf-2'], notePath: 'model/b.yaml', products: ['b'] },
      { kbId: 'comp-a', kind: 'component', name: 'Comp A', surfaceKind: 'api', status: 'active', notePath: 'model/a.yaml', products: ['a'] },
      { kbId: 'comp-b', kind: 'component', name: 'Comp B', surfaceKind: 'api', status: 'active', notePath: 'model/b.yaml', products: ['b'] },
      { kbId: 'comp-c', kind: 'component', name: 'Comp C Secret Product', surfaceKind: 'api', status: 'active', notePath: 'products/c/model/c.yaml', products: ['c'] },
    ],
    kbClaim: [
      {
        kbId: 'cl-pub-cites-secret-source',
        kind: 'assertion',
        headline: 'Checkout rule from deck',
        predicate: 'supports',
        status: 'active',
        provenanceSource: 'secret-board-deck',
        subjectIds: ['comp-a', 'comp-hidden-hydrated'],
        subjects: [
          { kbId: 'comp-a', title: 'Comp A', sensitivity: 'public', ref: { ref: 'model/a.yaml#comp-a', notePath: 'model/a.yaml' } },
          { kbId: 'comp-hidden-hydrated', title: 'Hidden Hydrated Target', sensitivity: 'team-only', ref: { ref: 'model/secret.yaml#comp-hidden-hydrated', notePath: 'model/secret.yaml' } },
        ],
        objectIds: [],
        evidenceIds: [],
        notePath: 'model/a.yaml',
        products: ['a'],
      },
      {
        kbId: 'cl-prod-c',
        kind: 'assertion',
        headline: 'Product C checkout claim',
        predicate: 'supports',
        status: 'active',
        subjectIds: ['comp-c'],
        objectIds: [],
        evidenceIds: [],
        notePath: 'products/c/model/c.yaml',
        products: ['c'],
      },
    ],
    kbRule: [],
    kbAttribute: [],
    kbTransition: [],
    kbCheck: [],
    conflictRegistry: [],
    customRecord: [
      { __typename: 'CustomRecord', kbId: 'cr-pub', title: 'Public Custom Checkout', sensitivity: 'public', ref: { ref: 'model/custom.yaml#cr-pub', notePath: 'model/custom.yaml' } },
      { __typename: 'CustomRecord', kbId: 'cr-secret', title: 'Secret Custom Checkout', sensitivity: 'restricted', ref: { ref: 'model/custom.yaml#cr-secret', notePath: 'model/custom.yaml' } },
    ],
  };

  let filesCalls = [];
  const rzm = {
    async files(opts) {
      filesCalls.push(opts);
      return {
        ok: true,
        payload: {
          files: (opts.inputs ?? []).map((p) => ({
            path: p,
            content: `---\nid: "${p}"\ntitle: "Frontmatter"\n---\n\nDetailed markdown body for ${p} covering checkout retry semantics.`,
          })),
        },
      };
    },
    async ontologyQuery({ query }) {
      if (query.includes('__type(name: "KbGraphRecord")')) {
        return {
          ok: true,
          payload: {
            data: {
              __type: {
                possibleTypes: [
                  { name: 'KbItem', fields: [{ name: 'kbId' }, { name: 'sensitivity' }] },
                  { name: 'CustomRecord', fields: [{ name: 'kbId' }, { name: 'sensitivity' }] },
                ],
              },
            },
          },
        };
      }
      const rootMatch = /\br:\s*(\w+)\(([^)]*)\)/.exec(query);
      if (!rootMatch) return { ok: true, payload: { data: {} } };
      const rootName = rootMatch[1];
      const argsStr = rootMatch[2];
      // Simulate semantic failing ONLY on kbClaim, while succeeding on assertion & others!
      if (argsStr.includes('semantic:') && rootName === 'kbClaim') {
        return { ok: true, payload: { errors: [{ message: 'kbClaim semantic index warming' }] } };
      }
      let rows = [...(mockData[rootName] ?? [])];
      const kindFilter = /field:\s*"kind",\s*op:\s*eq,\s*value:\s*"([^"]+)"/.exec(argsStr);
      if (kindFilter) rows = rows.filter((r) => r.kind === kindFilter[1]);
      const kbIdFilter = /field:\s*"kbId",\s*op:\s*eq,\s*value:\s*"([^"]+)"/.exec(argsStr);
      if (kbIdFilter) rows = rows.filter((r) => r.kbId === kbIdFilter[1]);
      const textMatch = /(?:text|semantic):\s*(?:\["([^"]+)"\]|"([^"]+)")/.exec(argsStr);
      if (textMatch) {
        const needle = (textMatch[1] || textMatch[2]).toLowerCase();
        rows = rows.filter((r) => JSON.stringify(r).toLowerCase().includes(needle));
      }
      const status = rootName === 'customRecord' ? 'unknown_candidate_bound' : 'complete';
      return {
        ok: true,
        payload: {
          data: { r: rows },
          extensions: { typedRoots: { r: { status, hasMore: false } } },
        },
      };
    },
  };

  const runRead = async (scriptName, inputObj) => {
    const code = readFileSync(new URL(scriptName, readsDir), 'utf8');
    return await new AsyncFunction('input', 'rzm', code)(inputObj, rzm);
  };

  const prevCwd = process.cwd();
  process.chdir(readsRoot);
  try {
    // 3a. Semantic-first default per root (kbClaim fails -> lexical, assertion stays semantic -> overall 'mixed'),
    // unknown_candidate_bound marked truncated, multi-product ["a", "b"] excludes product "c",
    // client audience strips Tier 2 restricted record AND restricted hydrated relation entries,
    // one-shot Markdown body hydration strips YAML frontmatter!
    filesCalls = [];
    const inq = await runRead('inquire.js', {
      query: 'checkout',
      kbProducts: ['a', 'b'],
      audience: 'client',
      roots: ['assertion', 'kbClaim', 'customRecord'],
    });
    assert.equal(inq.recallMode, 'mixed', 'failed kbClaim must not downgrade assertion from semantic');
    assert.equal(inq.coverage.assertion.recallMode, 'semantic');
    assert.equal(inq.coverage.kbClaim.recallMode, 'lexical');
    assert.match(inq.semanticFallbackReason, /kbClaim semantic index warming/);
    assert.equal(inq.truncated, true, 'unknown_candidate_bound must be reported as truncated');
    assert.ok(inq.truncatedRoots.includes('customRecord'));

    const inqJson = JSON.stringify(inq);
    assert.equal(inqJson.includes('a-c-only'), false, 'kbProducts: ["a", "b"] must exclude product c');
    assert.equal(inqJson.includes('cl-prod-c'), false, 'kbProducts: ["a", "b"] must exclude product c claims');
    assert.equal(inqJson.includes('cr-secret'), false, 'Tier 2 restricted record must be stripped for client');
    assert.equal(inqJson.includes('comp-hidden-hydrated'), false, 'restricted hydrated relation entry must be stripped for client');
    assert.equal(inqJson.includes('Hidden Hydrated Target'), false);
    assert.equal(inqJson.includes('secret-board-deck'), false, 'restricted Source stem must be scrubbed even when roots omits source');
    assert.equal(filesCalls.length, 0, 'includeBody must default to false in client audience');

    // Internal audience still defaults to one-shot Markdown body hydration stripping YAML frontmatter
    filesCalls = [];
    const inqInternal = await runRead('inquire.js', {
      query: 'checkout',
      kbProducts: ['a', 'b'],
      roots: ['assertion', 'kbClaim', 'customRecord'],
    });
    assert.equal(filesCalls.length, 1, 'internal audience must hydrate Markdown bodies in one rzm.files call');
    const mdHit = inqInternal.hits.find((h) => h.id === 'a-pub-1');
    assert.ok(mdHit?.bodyExcerpt, 'Markdown hit must receive bodyExcerpt');
    assert.equal(mdHit.bodyExcerpt.includes('---'), false, 'bodyExcerpt must strip YAML frontmatter');
    assert.match(mdHit.bodyExcerpt, /checkout retry semantics/);

    // 3b. reads/thin-ice.js: restricted Source note scrubs provenanceSource stem in client mode,
    // multi-product ["a", "b"] excludes product "c", and packetOnly returns only judgePacket + scope/coverage!
    const thinClient = await runRead('thin-ice.js', { kbProducts: ['a', 'b'], audience: 'client' });
    const thinClientJson = JSON.stringify(thinClient);
    assert.equal(thinClientJson.includes('secret-board-deck'), false, 'restricted Source stem must never leak in client thin-ice');
    assert.equal(thinClientJson.includes('s-secret-board'), false);
    assert.equal(thinClientJson.includes('comp-c'), false, 'kbProducts: ["a", "b"] must exclude product c');

    const thinPacketOnly = await runRead('thin-ice.js', { kbProducts: ['a', 'b'], packetOnly: true });
    assert.equal(thinPacketOnly.report, undefined, 'packetOnly must omit report');
    assert.ok(thinPacketOnly.judgePacket);
    assert.ok(thinPacketOnly.coverage);
    assert.deepEqual(thinPacketOnly.scope.selectedProducts, ['a', 'b']);

    // 3c. reads/workflow-audit.js: workflowId filters flags & handoffs to target workflow only
    const wf1Only = await runRead('workflow-audit.js', { workflowId: 'wf-1', kbProducts: ['a', 'b'] });
    assert.deepEqual(wf1Only.workflows.map((w) => w.id), ['wf-1']);
    assert.equal(wf1Only.workflows[0].handoffs, undefined);
    assert.equal(wf1Only.handoffs.length, 1);
    assert.equal(wf1Only.handoffs[0].workflowId, 'wf-1');
    assert.equal(
      wf1Only.flags.some((f) => f.subjectRef === 'st-2a'),
      false,
      'workflowId filter must exclude flags belonging to other workflows',
    );

    // 3d. enforceByteBudget trims oversized output cleanly with exact finalBytes accounting for metadata
    const budgeted = await runRead('inquire.js', {
      query: 'checkout',
      kbProducts: ['a', 'b'],
      roots: ['assertion', 'kbClaim', 'customRecord'],
      maxBytes: 1500,
    });
    assert.equal(budgeted.outputTruncated, true);
    assert.ok(budgeted.narrowingHint);
    assert.ok(budgeted.byteBudget.originalBytes > 1500);
    assert.equal(budgeted.byteBudget.finalBytes, Buffer.byteLength(JSON.stringify(budgeted), 'utf8'));
    assert.ok(budgeted.byteBudget.finalBytes <= 1500);
  } finally {
    process.chdir(prevCwd);
  }
});

test('Council Round 2 regressions: client inquire/workflow Source & Tier 2 & body scrubbing and exact enforceByteBudget', async (t) => {
  const readsRoot = makeTempVault(t, 'ao-reads-round2-');
  cpSync(new URL('lib/', readsDir), join(readsRoot, '.rhizome/modules/kb/scripts/reads/lib'), {
    recursive: true,
  });
  cpSync(scriptLibDir, join(readsRoot, '.rhizome/modules/kb/scripts/lib'), { recursive: true });
  cpSync(viewsLibDir, join(readsRoot, '.rhizome/modules/kb/views/knowledge/lib'), { recursive: true });
  mkdirSync(join(readsRoot, '.rhizome/modules/kb/bindings'), { recursive: true });
  writeFileSync(
    join(readsRoot, '.rhizome/modules/kb/bindings/selection.json'),
    JSON.stringify({ formatVersion: 1, mode: 'native', accountRoot: '.', product: null }),
  );
  writeFileSync(
    join(readsRoot, '.rhizome/modules/kb/bindings/knowledge-manifest.json'),
    JSON.stringify({ status: 'ready', context: { products: ['a', 'b'] } }),
  );

  const mockData = {
    source: [
      { kbId: 's-pub', title: 'Public Spec', path: 'sources/public-spec.md', sensitivity: 'public', products: ['a'], ref: { notePath: 'sources/public-spec.md' } },
      { kbId: 's-secret-board', title: 'Board Deck', path: 'sources/secret-board-deck.md', sensitivity: 'confidential', products: ['a'], ref: { notePath: 'sources/secret-board-deck.md' } },
    ],
    assertion: [
      {
        kbId: 'a-pub-checkout',
        headline: 'Checkout retry assertion',
        path: 'assertions/checkout-retry.md',
        sensitivity: 'public',
        products: ['a'],
        provenanceSource: 'sources/secret-board-deck.md',
        sourceReferences: [
          { kbId: 's-secret-board', path: 'sources/secret-board-deck.md' },
          { kbId: 's-pub', path: 'sources/public-spec.md' },
        ],
        ref: { ref: 'assertions/checkout-retry.md', notePath: 'assertions/checkout-retry.md' },
      },
    ],
    concept: [],
    artifact: [],
    kbItem: [
      { kbId: 'wf-1', kind: 'workflow', name: 'Checkout Flow', notePath: 'model/a.yaml', products: ['a'] },
      { kbId: 'st-1a', kind: 'step', name: 'Submit Order', order: 1, actor: 'Buyer', parentIds: ['wf-1'], handledByIds: ['comp-a'], notePath: 'model/a.yaml', products: ['a'] },
      { kbId: 'comp-a', kind: 'component', name: 'Checkout API', surfaceKind: 'api', status: 'active', notePath: 'model/a.yaml', products: ['a'] },
    ],
    kbClaim: [
      {
        kbId: 'cl-pub-step-support',
        kind: 'assertion',
        headline: 'Checkout step grounded by board deck',
        predicate: 'supports',
        status: 'active',
        provenanceSource: 'secret-board-deck',
        subjectIds: ['st-1a'],
        subjects: [
          { kbId: 'st-1a', title: 'Submit Order', sensitivity: 'public', ref: { ref: 'model/a.yaml#st-1a', notePath: 'model/a.yaml' } },
        ],
        objectIds: ['cr-secret-tier2'],
        objects: [
          { __typename: 'CustomRecord', kbId: 'cr-secret-tier2', title: 'Hidden Tier2 Endpoint', sensitivity: 'restricted', ref: { ref: 'model/custom.yaml#cr-secret-tier2', notePath: 'model/custom.yaml' } },
        ],
        evidenceIds: ['s-secret-board', 's-pub'],
        evidence: [
          { kbId: 's-secret-board', title: 'Board Deck', ref: { ref: 'sources/secret-board-deck.md', notePath: 'sources/secret-board-deck.md' } },
          { kbId: 's-pub', title: 'Public Spec', sensitivity: 'public', ref: { ref: 'sources/public-spec.md', notePath: 'sources/public-spec.md' } },
        ],
        sourceReferences: [
          { kbId: 's-secret-board', path: 'sources/secret-board-deck.md' },
          { kbId: 's-pub', path: 'sources/public-spec.md' },
        ],
        notePath: 'model/a.yaml',
        products: ['a'],
      },
    ],
    kbRule: [],
    kbAttribute: [],
    kbTransition: [],
    kbCheck: [],
    customRecord: [
      { __typename: 'CustomRecord', kbId: 'cr-secret-tier2', title: 'Hidden Tier2 Endpoint', sensitivity: 'restricted', ref: { ref: 'model/custom.yaml#cr-secret-tier2', notePath: 'model/custom.yaml' } },
    ],
  };

  const seenQueries = [];
  let filesCalls = [];
  const rzm = {
    async files(opts) {
      filesCalls.push(opts);
      return {
        ok: true,
        payload: {
          files: (opts.inputs ?? []).map((p) => ({
            path: p,
            content:
              `---\nid: "a-pub-checkout"\n---\n\nCheckout retries are safe. ` +
              `See [[sources/secret-board-deck.md|Q4 Board Deck]], [[secret-board-deck]], ` +
              `and source ID s-secret-board plus stem secret-board-deck for details.`,
          })),
        },
      };
    },
    async ontologyQuery({ query }) {
      seenQueries.push(query);
      if (query.includes('__type(name: "KbGraphRecord")')) {
        return {
          ok: true,
          payload: {
            data: {
              __type: {
                possibleTypes: [
                  { name: 'KbItem', fields: [{ name: 'kbId' }, { name: 'sensitivity' }] },
                  { name: 'CustomRecord', fields: [{ name: 'kbId' }, { name: 'sensitivity' }] },
                  { name: 'NoSensitivityRecord', fields: [{ name: 'kbId' }, { name: 'title' }] },
                ],
              },
            },
          },
        };
      }
      const rootMatch = /\br:\s*(\w+)\(([^)]*)\)/.exec(query);
      if (!rootMatch) return { ok: true, payload: { data: {} } };
      const rootName = rootMatch[1];
      const argsStr = rootMatch[2];
      let rows = [...(mockData[rootName] ?? [])];
      const kindFilter = /field:\s*"kind",\s*op:\s*eq,\s*value:\s*"([^"]+)"/.exec(argsStr);
      if (kindFilter) rows = rows.filter((r) => r.kind === kindFilter[1]);
      const textMatch = /(?:text|semantic):\s*(?:\["([^"]+)"\]|"([^"]+)")/.exec(argsStr);
      if (textMatch) {
        const needle = (textMatch[1] || textMatch[2]).toLowerCase();
        rows = rows.filter((r) => JSON.stringify(r).toLowerCase().includes(needle));
      }
      return {
        ok: true,
        payload: {
          data: { r: rows },
          extensions: { typedRoots: { r: { status: 'complete', hasMore: false } } },
        },
      };
    },
  };

  const runRead = async (scriptName, inputObj) => {
    const code = readFileSync(new URL(scriptName, readsDir), 'utf8');
    return await new AsyncFunction('input', 'rzm', code)(inputObj, rzm);
  };

  const prevCwd = process.cwd();
  process.chdir(readsRoot);
  try {
    // 1. inquire.js client mode with roots: ['kbClaim'] (omits source & Tier 2 customRecord)
    // Verify BOTH compact default mode and verbose: true mode.
    seenQueries.length = 0;
    const inqClaimCompact = await runRead('inquire.js', {
      query: 'checkout',
      audience: 'client',
      roots: ['kbClaim'],
    });
    const kbClaimQuery = seenQueries.find((q) => q.includes('r: kbClaim('));
    assert.ok(
      kbClaimQuery?.includes('... on CustomRecord { projectSensitivity: sensitivity }'),
      'ENDPOINT_HYDRATE must include discovered Tier 2 projectSensitivity alias fragment',
    );
    assert.equal(
      kbClaimQuery?.includes('... on NoSensitivityRecord { projectSensitivity: sensitivity }'),
      false,
      'ENDPOINT_HYDRATE must omit Tier 2 types that do not declare sensitivity',
    );
    assert.equal(inqClaimCompact.hits.length, 1);
    assert.equal(inqClaimCompact.hits[0].record, undefined, 'default compact inquire hit must omit bulky record');
    assert.equal(inqClaimCompact.hits[0].provenanceSource, null, 'restricted Source stem must be scrubbed from compact provenanceSource');
    assert.deepEqual(inqClaimCompact.hits[0].objectIds, [], 'restricted Tier 2 hydrated endpoint ID must be scrubbed in compact mode');
    const inqClaimCompactJson = JSON.stringify(inqClaimCompact);
    for (const leaked of ['secret-board-deck', 's-secret-board', 'cr-secret-tier2', 'Hidden Tier2 Endpoint']) {
      assert.equal(inqClaimCompactJson.includes(leaked), false, `client compact inquire must never leak "${leaked}"`);
    }

    const inqClaim = await runRead('inquire.js', {
      query: 'checkout',
      audience: 'client',
      roots: ['kbClaim'],
      verbose: true,
    });
    assert.equal(inqClaim.hits.length, 1);
    const claimRec = inqClaim.hits[0].record;
    assert.equal(claimRec.provenanceSource, null, 'restricted Source stem must be scrubbed from provenanceSource');
    assert.deepEqual(claimRec.evidenceIds, ['s-pub']);
    assert.deepEqual(claimRec.sourceReferences.map((s) => s.kbId), ['s-pub']);
    assert.deepEqual(claimRec.objectIds, [], 'restricted Tier 2 hydrated endpoint ID must be scrubbed even when Tier 2 root omitted');
    assert.deepEqual(claimRec.objects, [], 'restricted Tier 2 hydrated endpoint object must be scrubbed');
    const inqClaimJson = JSON.stringify(inqClaim);
    for (const leaked of ['secret-board-deck', 's-secret-board', 'cr-secret-tier2', 'Hidden Tier2 Endpoint']) {
      assert.equal(inqClaimJson.includes(leaked), false, `client inquire must never leak "${leaked}"`);
    }

    // 2. inquire.js client mode with roots: ['assertion'] — includeBody defaults to false, scrubs when explicitly enabled
    filesCalls = [];
    const inqAssertDefault = await runRead('inquire.js', {
      query: 'checkout',
      audience: 'client',
      roots: ['assertion'],
    });
    assert.equal(filesCalls.length, 0, 'client inquire must default includeBody to false');
    assert.equal(inqAssertDefault.hits[0].bodyExcerpt, undefined);
    assert.equal(inqAssertDefault.hits[0].record, undefined);
    assert.equal(inqAssertDefault.hits[0].provenanceSource, null);
    assert.equal(JSON.stringify(inqAssertDefault).includes('secret-board-deck'), false);

    const inqAssertVerbose = await runRead('inquire.js', {
      query: 'checkout',
      audience: 'client',
      roots: ['assertion'],
      verbose: true,
    });
    assert.equal(inqAssertVerbose.hits[0].record.provenanceSource, null);
    assert.deepEqual(inqAssertVerbose.hits[0].record.sourceReferences.map((s) => s.kbId), ['s-pub']);
    assert.equal(JSON.stringify(inqAssertVerbose).includes('secret-board-deck'), false);

    filesCalls = [];
    const inqAssertWithBody = await runRead('inquire.js', {
      query: 'checkout',
      audience: 'client',
      roots: ['assertion'],
      includeBody: true,
    });
    assert.equal(filesCalls.length, 1, 'explicit includeBody: true hydrates Markdown body in client mode');
    const excerpt = inqAssertWithBody.hits[0].bodyExcerpt;
    assert.ok(excerpt, 'bodyExcerpt should be populated when explicitly requested');
    assert.match(excerpt, /Checkout retries are safe/);
    assert.match(excerpt, /\[redacted\]/);
    for (const leaked of ['secret-board-deck', 's-secret-board', 'Q4 Board Deck']) {
      assert.equal(excerpt.includes(leaked), false, `scrubbed bodyExcerpt must never leak "${leaked}"`);
    }

    // 3. workflow-audit.js client mode (both compact default and verbose: true) scrubs restricted Source
    const wfClientCompact = await runRead('workflow-audit.js', { audience: 'client' });
    assert.equal(wfClientCompact.workflows.length, 1);
    const step1Compact = wfClientCompact.workflows[0].steps.find((s) => s.id === 'st-1a');
    assert.ok(step1Compact, 'public step must remain in compact workflow-audit');
    assert.equal(step1Compact.item, undefined, 'compact workflow step omits full item blob');
    assert.equal(step1Compact.supportingClaims, undefined, 'compact workflow step omits full supportingClaims blob');
    assert.equal(step1Compact.challengingClaims, undefined, 'compact workflow step omits full challengingClaims blob');
    assert.equal(step1Compact.rules, undefined, 'compact workflow step omits full rules blob');
    assert.deepEqual(step1Compact.supportingClaimIds, ['cl-pub-step-support']);
    assert.equal(step1Compact.supportingClaimCount, 1);
    const wfClientCompactJson = JSON.stringify(wfClientCompact);
    assert.equal(wfClientCompactJson.includes('secret-board-deck'), false);
    assert.equal(wfClientCompactJson.includes('s-secret-board'), false);

    const wfClient = await runRead('workflow-audit.js', { audience: 'client', verbose: true });
    assert.equal(wfClient.workflows.length, 1);
    const step1 = wfClient.workflows[0].steps.find((s) => s.id === 'st-1a');
    assert.ok(step1, 'public step must remain in verbose workflow-audit');
    assert.equal(step1.supportingClaims.length, 1, 'public supporting claim must remain');
    assert.equal(step1.supportingClaims[0].provenanceSource, null, 'restricted Source stem must be scrubbed from supportingClaims[].provenanceSource');
    assert.deepEqual(step1.supportingClaims[0].evidenceIds, ['s-pub'], 'restricted Source ID must be scrubbed from supportingClaims[].evidenceIds');
    const wfClientJson = JSON.stringify(wfClient);
    assert.equal(wfClientJson.includes('secret-board-deck'), false);
    assert.equal(wfClientJson.includes('s-secret-board'), false);
  } finally {
    process.chdir(prevCwd);
  }

  // 4. enforceByteBudget: exact finalBytes measurement (including metadata) + sub-minimum budget handling
  const bulkyPayload = {
    recallMode: 'semantic',
    query: 'checkout',
    scope: { selectedProduct: null, selectedProducts: ['a', 'b'], registeredProducts: ['a', 'b'] },
    totalHits: 40,
    hits: Array.from({ length: 40 }, (_, i) => ({
      id: `hit-${i}`,
      title: `Checkout finding ${i}`,
      bodyExcerpt: `Long prose excerpt ${i}: ${'retry-semantics '.repeat(25)}`,
    })),
  };

  const achievable = enforceByteBudget(bulkyPayload, { maxBytes: 1200 });
  const achievableActual = Buffer.byteLength(JSON.stringify(achievable), 'utf8');
  assert.equal(achievable.outputTruncated, true);
  assert.ok(achievable.narrowingHint);
  assert.equal(achievable.byteBudget.finalBytes, achievableActual, 'finalBytes must equal exact serialized byte length');
  assert.ok(achievableActual <= 1200, `achievable trimmed payload (${achievableActual}) must fit within maxBytes (1200)`);
  assert.equal(achievable.byteBudget.budgetBelowMinimum, undefined);

  const tightAchievable = enforceByteBudget(bulkyPayload, { maxBytes: 400 });
  const tightActual = Buffer.byteLength(JSON.stringify(tightAchievable), 'utf8');
  assert.equal(tightAchievable.outputTruncated, true);
  assert.equal(tightAchievable.narrowingHint, undefined, 'optional narrowingHint should be dropped to fit tight budget');
  assert.equal(tightAchievable.byteBudget.finalBytes, tightActual, 'tight budget finalBytes must equal exact serialized byte length');
  assert.ok(tightActual <= 400, `tight budget payload (${tightActual}) must fit within 400 bytes`);
  assert.equal(tightAchievable.byteBudget.budgetBelowMinimum, undefined);

  const largeEnvelopePayload = {
    ...bulkyPayload,
    coverage: Object.fromEntries(
      ['source', 'assertion', 'concept', 'artifact', 'kbItem', 'kbClaim', 'kbRule', 'kbAttribute', 'kbTransition', 'kbCheck'].map(
        (root) => [root, { status: 'complete', count: 4, truncated: false, recallMode: 'semantic' }],
      ),
    ),
  };
  const subMin = enforceByteBudget(largeEnvelopePayload, { maxBytes: 400 });
  const subMinActual = Buffer.byteLength(JSON.stringify(subMin), 'utf8');
  assert.equal(subMin.outputTruncated, true);
  assert.equal(subMin.narrowingHint, undefined, 'optional narrowingHint should be dropped for sub-minimum budget');
  assert.equal(subMin.byteBudget.budgetBelowMinimum, true, 'sub-minimum budget must set budgetBelowMinimum: true');
  assert.equal(subMin.byteBudget.finalBytes, subMinActual, 'sub-minimum finalBytes must still equal exact serialized byte length');
  assert.ok(subMinActual > 400, 'irreducible envelope exceeds 400 bytes and is reported honestly');
  assert.deepEqual(subMin.hits, [], 'trimmable arrays must be emptied before reporting budgetBelowMinimum');
});

test('Council Round 3 regressions: fail-closed client redaction on incomplete source lookup and Tier 2 projectSensitivity alias', async (t) => {
  const readsRoot = makeTempVault(t, 'ao-reads-round3-');
  cpSync(new URL('lib/', readsDir), join(readsRoot, '.rhizome/modules/kb/scripts/reads/lib'), {
    recursive: true,
  });
  cpSync(scriptLibDir, join(readsRoot, '.rhizome/modules/kb/scripts/lib'), { recursive: true });
  cpSync(viewsLibDir, join(readsRoot, '.rhizome/modules/kb/views/knowledge/lib'), { recursive: true });
  mkdirSync(join(readsRoot, '.rhizome/modules/kb/bindings'), { recursive: true });
  writeFileSync(
    join(readsRoot, '.rhizome/modules/kb/bindings/selection.json'),
    JSON.stringify({ formatVersion: 1, mode: 'native', accountRoot: '.', product: null }),
  );
  writeFileSync(
    join(readsRoot, '.rhizome/modules/kb/bindings/knowledge-manifest.json'),
    JSON.stringify({ status: 'ready', context: { products: ['a'] } }),
  );

  // Public records reference `s-unread-page2` / `unread-secret-deck`, which is NOT on page 1
  // of `source` (simulating a confidential source on an unread page or lost to an error).
  const baseMockData = {
    source: [
      {
        kbId: 's-pub-1',
        title: 'Public Spec',
        path: 'sources/public-spec.md',
        sensitivity: 'public',
        products: ['a'],
        ref: { notePath: 'sources/public-spec.md' },
      },
    ],
    assertion: [
      {
        kbId: 'a-pub-checkout',
        headline: 'Checkout invariant assertion',
        path: 'assertions/checkout.md',
        sensitivity: 'public',
        products: ['a'],
        provenanceSource: 'sources/unread-secret-deck.md',
        provenanceLocator: 'L9-L10',
        provenanceQuoteHash: 'sha256:unreadhash',
        sourceReferences: [{ kbId: 's-unread-page2', path: 'sources/unread-secret-deck.md' }],
        sourcesSection: {
          citations: [
            {
              recordedLink: '[[sources/unread-secret-deck.md]]',
              sources: [{ kbId: 's-unread-page2', path: 'sources/unread-secret-deck.md' }],
            },
          ],
        },
        ref: { ref: 'assertions/checkout.md', notePath: 'assertions/checkout.md' },
      },
    ],
    concept: [],
    artifact: [],
    kbItem: [
      { kbId: 'wf-1', kind: 'workflow', name: 'Checkout Flow', notePath: 'model/a.yaml', products: ['a'] },
      {
        kbId: 'st-1',
        kind: 'step',
        name: 'Charge Card',
        order: 1,
        actor: 'Billing',
        parentIds: ['wf-1'],
        handledByIds: ['comp-api'],
        notePath: 'model/a.yaml',
        products: ['a'],
      },
      {
        kbId: 'comp-api',
        kind: 'component',
        name: 'Checkout API',
        surfaceKind: 'api',
        status: 'active',
        enforcesIds: ['rule-1'],
        notePath: 'model/a.yaml',
        products: ['a'],
      },
      { kbId: 'beh-1', kind: 'behavior', name: 'Charge Machine', notePath: 'model/a.yaml', products: ['a'] },
      { kbId: 'state-open', kind: 'state', name: 'Open', notePath: 'model/a.yaml', products: ['a'] },
      { kbId: 'state-done', kind: 'state', name: 'Done', notePath: 'model/a.yaml', products: ['a'] },
    ],
    kbClaim: [
      {
        kbId: 'cl-pub-1',
        kind: 'assertion',
        headline: 'Checkout charge rule',
        predicate: 'supports',
        status: 'active',
        provenanceSource: 'unread-secret-deck',
        passageLocator: 'L9-L10',
        provenanceQuoteHash: 'sha256:unreadhash',
        subjectIds: ['st-1'],
        subjects: [
          { kbId: 'st-1', title: 'Charge Card', sensitivity: 'public', ref: { ref: 'model/a.yaml#st-1', notePath: 'model/a.yaml' } },
        ],
        objectIds: ['t2-secret', 't2-public'],
        objects: [
          {
            __typename: 'StrictTier2Record',
            kbId: 't2-secret',
            title: 'Hidden Strict Tier2',
            projectSensitivity: 'team-only',
            ref: { ref: 'model/t2.yaml#t2-secret', notePath: 'model/t2.yaml' },
          },
          {
            __typename: 'StrictTier2Record',
            kbId: 't2-public',
            title: 'Public Strict Tier2',
            projectSensitivity: 'public',
            ref: { ref: 'model/t2.yaml#t2-public', notePath: 'model/t2.yaml' },
          },
        ],
        evidenceIds: ['s-unread-page2', 's-pub-1'],
        evidence: [
          { kbId: 's-unread-page2', title: 'Unread Board Deck', ref: { ref: 'sources/unread-secret-deck.md', notePath: 'sources/unread-secret-deck.md' } },
          { kbId: 's-pub-1', title: 'Public Spec', sensitivity: 'public', ref: { ref: 'sources/public-spec.md', notePath: 'sources/public-spec.md' } },
        ],
        sourceReferences: [{ kbId: 's-unread-page2', path: 'sources/unread-secret-deck.md' }],
        notePath: 'model/a.yaml',
        products: ['a'],
      },
    ],
    kbRule: [
      {
        kbId: 'rule-1',
        ruleKind: 'invariant',
        title: 'Positive checkout total',
        severity: 'high',
        appliesToSurfaceKinds: ['api'],
        appliesToIds: ['comp-api'],
        notePath: 'model/a.yaml',
        products: ['a'],
      },
    ],
    kbAttribute: [],
    kbTransition: [
      {
        kbId: 'tr-1',
        transitionKind: 'state_transition',
        name: 'Complete Charge',
        guard: 'amount > 0',
        behaviorIds: ['beh-1'],
        fromStateIds: ['state-open'],
        eventIds: [],
        toStateIds: ['state-done'],
        emittedByIds: [],
        handledByIds: ['comp-api'],
        enforcesIds: ['rule-1'],
        notePath: 'model/a.yaml',
        products: ['a'],
      },
    ],
    kbCheck: [
      {
        kbId: 'chk-1',
        checkKind: 'tla_proof',
        title: 'Charge TLA+ Proof',
        evalStatus: 'passing',
        subjectIds: ['beh-1'],
        verifiesIds: ['rule-1'],
        evidenceIds: ['s-unread-page2'],
        provenanceSource: 'unread-secret-deck',
        sourceReferences: [{ kbId: 's-unread-page2', path: 'sources/unread-secret-deck.md' }],
        notePath: 'model/a.yaml',
        products: ['a'],
      },
    ],
    conflictRegistry: [],
    strictTier2Record: [
      {
        __typename: 'StrictTier2Record',
        kbId: 't2-public',
        title: 'Public Strict Tier2',
        sensitivity: 'public',
        provenanceSource: 'unread-secret-deck',
        evidenceIds: ['s-unread-page2'],
        ref: { ref: 'model/t2.yaml#t2-public', notePath: 'model/t2.yaml' },
      },
      {
        __typename: 'StrictTier2Record',
        kbId: 't2-secret',
        title: 'Hidden Strict Tier2',
        sensitivity: 'team-only',
        ref: { ref: 'model/t2.yaml#t2-secret', notePath: 'model/t2.yaml' },
      },
    ],
  };

  const assertZeroSourceRefsSurvive = (value, label) => {
    const check = (node, path) => {
      if (!node || typeof node !== 'object') return;
      if (Array.isArray(node)) {
        node.forEach((el, idx) => check(el, `${path}[${idx}]`));
        return;
      }
      for (const [k, v] of Object.entries(node)) {
        if (k === 'provenanceSource' || k === 'passageLocator' || k === 'provenanceLocator' || k === 'provenanceQuoteHash') {
          assert.equal(v, null, `${label}: ${path}.${k} must be null when source lookup is incomplete`);
        }
        if (k === 'evidenceIds' || k === 'sourceReferences' || k === 'evidence') {
          assert.deepEqual(v, [], `${label}: ${path}.${k} must be [] when source lookup is incomplete`);
        }
        check(v, path ? `${path}.${k}` : k);
      }
    };
    check(value, '');
    const serialized = JSON.stringify(value);
    for (const leaked of ['s-unread-page2', 'unread-secret-deck', 'L9-L10', 'sha256:unreadhash', 'Unread Board Deck']) {
      assert.equal(serialized.includes(leaked), false, `${label}: output must never leak "${leaked}"`);
    }
  };

  const makeMockRzm = (sourceMode, seenQueries, filesCalls) => ({
    async files(opts) {
      filesCalls.push(opts);
      return {
        ok: true,
        payload: {
          files: (opts.inputs ?? []).map((p) => ({
            path: p,
            content: `---\nid: "${p}"\n---\n\nCheckout body citing [[sources/unread-secret-deck.md]] and s-unread-page2.`,
          })),
        },
      };
    },
    async ontologyQuery({ query }) {
      seenQueries.push(query);
      if (query.includes('__type(name: "KbGraphRecord")')) {
        return {
          ok: true,
          payload: {
            data: {
              __type: {
                possibleTypes: [
                  { name: 'KbItem', fields: [{ name: 'kbId' }, { name: 'sensitivity' }] },
                  {
                    name: 'StrictTier2Record',
                    fields: [
                      { name: 'kbId' },
                      { name: 'sensitivity', type: { kind: 'NON_NULL', ofType: { kind: 'SCALAR', name: 'String' } } },
                    ],
                  },
                ],
              },
            },
          },
        };
      }
      const rootMatch = /\br:\s*(\w+)\(([^)]*)\)/.exec(query);
      if (!rootMatch) return { ok: true, payload: { data: {} } };
      const rootName = rootMatch[1];
      const argsStr = rootMatch[2];

      if (rootName === 'source') {
        if (sourceMode === 'throw') {
          throw new Error('source index timeout');
        }
        if (sourceMode === 'nested_field_error') {
          return {
            ok: true,
            payload: { errors: [{ message: 'unknown field "sourceKind" on type "Source"' }] },
          };
        }
        if (sourceMode === 'query_prefix_error') {
          return {
            ok: true,
            payload: { errors: [{ message: 'Cannot query field "source" on type "QueryRecord".' }] },
          };
        }
        if (sourceMode === 'schema_missing') {
          return {
            ok: true,
            payload: { errors: [{ message: 'Cannot query field "source" on type "Query".' }] },
          };
        }
        if (sourceMode === 'unknown_candidate_bound') {
          return {
            ok: true,
            payload: {
              data: { r: [...baseMockData.source] },
              extensions: { typedRoots: { r: { status: 'unknown_candidate_bound', hasMore: false } } },
            },
          };
        }
        if (sourceMode === 'page_limit') {
          return {
            ok: true,
            payload: {
              data: { r: [...baseMockData.source] },
              extensions: { typedRoots: { r: { status: 'unknown_page_bound', hasNextPage: true, truncated: true } } },
            },
          };
        }
      }

      let rows = [...(baseMockData[rootName] ?? [])];
      const kindFilter = /field:\s*"kind",\s*op:\s*eq,\s*value:\s*"([^"]+)"/.exec(argsStr);
      if (kindFilter) rows = rows.filter((r) => r.kind === kindFilter[1]);
      const textMatch = /(?:text|semantic):\s*(?:\["([^"]+)"\]|"([^"]+)")/.exec(argsStr);
      if (textMatch) {
        const needle = (textMatch[1] || textMatch[2]).toLowerCase();
        rows = rows.filter((r) => JSON.stringify(r).toLowerCase().includes(needle));
      }
      return {
        ok: true,
        payload: {
          data: { r: rows },
          extensions: { typedRoots: { r: { status: 'complete', hasMore: false } } },
        },
      };
    },
  });

  const runReadWith = async (rzm, scriptName, inputObj) => {
    const code = readFileSync(new URL(scriptName, readsDir), 'utf8');
    return await new AsyncFunction('input', 'rzm', code)(inputObj, rzm);
  };

  const prevCwd = process.cwd();
  process.chdir(readsRoot);
  try {
    // 1. Fail-closed client redaction across all 5 read scripts for all 5 incomplete/error source modes.
    for (const sourceMode of ['unknown_candidate_bound', 'page_limit', 'throw', 'nested_field_error', 'query_prefix_error']) {
      const seenQueries = [];
      const filesCalls = [];
      const rzm = makeMockRzm(sourceMode, seenQueries, filesCalls);

      // inquire.js (even with includeBody: true, bodyExcerpt MUST be suppressed!)
      const inq = await runReadWith(rzm, 'inquire.js', {
        query: 'checkout',
        audience: 'client',
        roots: ['assertion', 'kbClaim', 'kbCheck', 'strictTier2Record'],
        includeBody: true,
      });
      assert.equal(inq.truncated, true, `inquire.js (${sourceMode}): truncated must be true`);
      assert.equal(inq.clientRedactionIncomplete, true, `inquire.js (${sourceMode}): clientRedactionIncomplete must be true`);
      assert.ok(inq.truncatedRoots.includes('source'), `inquire.js (${sourceMode}): truncatedRoots must include source`);
      assert.equal(filesCalls.length, 0, `inquire.js (${sourceMode}): rzm.files must not be called when source lookup is incomplete`);
      for (const h of inq.hits) {
        assert.equal(h.bodyExcerpt, undefined, `inquire.js (${sourceMode}): bodyExcerpt must be suppressed`);
      }
      assertZeroSourceRefsSurvive(inq, `inquire.js (${sourceMode})`);

      // workflow-audit.js (both compact and verbose: true)
      const wf = await runReadWith(rzm, 'workflow-audit.js', { audience: 'client' });
      assert.equal(wf.truncated, true, `workflow-audit.js (${sourceMode}): truncated must be true`);
      assert.equal(wf.clientRedactionIncomplete, true, `workflow-audit.js (${sourceMode}): clientRedactionIncomplete must be true`);
      assert.ok(wf.truncatedRoots.includes('source'), `workflow-audit.js (${sourceMode}): truncatedRoots must include source`);
      assertZeroSourceRefsSurvive(wf, `workflow-audit.js (${sourceMode})`);

      const wfVerbose = await runReadWith(rzm, 'workflow-audit.js', { audience: 'client', verbose: true });
      assert.equal(wfVerbose.truncated, true);
      assert.equal(wfVerbose.clientRedactionIncomplete, true);
      assertZeroSourceRefsSurvive(wfVerbose, `workflow-audit.js verbose (${sourceMode})`);

      // behavior-audit.js
      const beh = await runReadWith(rzm, 'behavior-audit.js', { audience: 'client' });
      assert.equal(beh.truncated, true, `behavior-audit.js (${sourceMode}): truncated must be true`);
      assert.equal(beh.clientRedactionIncomplete, true, `behavior-audit.js (${sourceMode}): clientRedactionIncomplete must be true`);
      assert.ok(beh.truncatedRoots.includes('source'), `behavior-audit.js (${sourceMode}): truncatedRoots must include source`);
      assertZeroSourceRefsSurvive(beh, `behavior-audit.js (${sourceMode})`);

      // invariant-coverage.js
      const inv = await runReadWith(rzm, 'invariant-coverage.js', { audience: 'client' });
      assert.equal(inv.truncated, true, `invariant-coverage.js (${sourceMode}): truncated must be true`);
      assert.equal(inv.clientRedactionIncomplete, true, `invariant-coverage.js (${sourceMode}): clientRedactionIncomplete must be true`);
      assert.ok(inv.truncatedRoots.includes('source'), `invariant-coverage.js (${sourceMode}): truncatedRoots must include source`);
      assertZeroSourceRefsSurvive(inv, `invariant-coverage.js (${sourceMode})`);

      // thin-ice.js (both default and packetOnly)
      const thin = await runReadWith(rzm, 'thin-ice.js', { audience: 'client' });
      assert.equal(thin.truncated, true, `thin-ice.js (${sourceMode}): truncated must be true`);
      assert.equal(thin.clientRedactionIncomplete, true, `thin-ice.js (${sourceMode}): clientRedactionIncomplete must be true`);
      assert.equal(thin.judgePacket.meta.clientRedactionIncomplete, true);
      assert.ok(thin.truncatedRoots.includes('source'), `thin-ice.js (${sourceMode}): truncatedRoots must include source`);
      assertZeroSourceRefsSurvive(thin, `thin-ice.js (${sourceMode})`);

      const thinPacket = await runReadWith(rzm, 'thin-ice.js', { audience: 'client', packetOnly: true });
      assert.equal(thinPacket.truncated, true);
      assert.equal(thinPacket.clientRedactionIncomplete, true);
      assertZeroSourceRefsSurvive(thinPacket, `thin-ice.js packetOnly (${sourceMode})`);
    }

    // 2. Absent `source` root in schema is treated as schemaMissing (complete: true, no fail-closed scrubbing).
    {
      const seenQueries = [];
      const filesCalls = [];
      const rzm = makeMockRzm('schema_missing', seenQueries, filesCalls);
      const inq = await runReadWith(rzm, 'inquire.js', {
        query: 'checkout',
        audience: 'client',
        roots: ['kbClaim'],
      });
      assert.equal(inq.truncated, false);
      assert.equal(inq.clientRedactionIncomplete, undefined);
      assert.equal(inq.hits[0].provenanceSource, 'unread-secret-deck');
    }

    // 2b. Positive fractional pagination limits (e.g. 0.5) must fail closed rather than rounding to 0 and reporting complete.
    {
      const seenQueries = [];
      const filesCalls = [];
      const rzm = makeMockRzm('complete', seenQueries, filesCalls);

      for (const badOpts of [{ sourceMaxPages: 0.5 }, { sourcePageSize: 0.5 }, { maxPages: 0.5 }]) {
        const inq = await runReadWith(rzm, 'inquire.js', {
          query: 'checkout',
          audience: 'client',
          roots: ['kbClaim'],
          includeBody: true,
          ...badOpts,
        });
        assert.equal(inq.truncated, true, `inquire.js (${JSON.stringify(badOpts)}): truncated must be true`);
        assert.equal(inq.clientRedactionIncomplete, true, `inquire.js (${JSON.stringify(badOpts)}): must fail closed`);
        assertZeroSourceRefsSurvive(inq, `inquire.js (${JSON.stringify(badOpts)})`);
      }

      const wfFrac = await runReadWith(rzm, 'workflow-audit.js', { audience: 'client', maxPages: 0.5 });
      assert.equal(wfFrac.truncated, true);
      assert.equal(wfFrac.clientRedactionIncomplete, true);
      assertZeroSourceRefsSurvive(wfFrac, 'workflow-audit.js (maxPages: 0.5)');
    }

    // 3. Tier 2 `sensitivity: String!` uses `projectSensitivity: sensitivity` alias in ENDPOINT_HYDRATE,
    // scrubs `projectSensitivity: "team-only"` in client mode, and normalizes surviving `projectSensitivity`.
    {
      const seenQueries = [];
      const filesCalls = [];
      const rzm = makeMockRzm('complete', seenQueries, filesCalls);

      const inqClientCompact = await runReadWith(rzm, 'inquire.js', {
        query: 'checkout',
        audience: 'client',
        roots: ['kbClaim'],
      });
      assert.equal(inqClientCompact.hits[0].record, undefined);
      assert.deepEqual(inqClientCompact.hits[0].objectIds, ['t2-public']);
      assert.equal(JSON.stringify(inqClientCompact).includes('t2-secret'), false);
      assert.equal(JSON.stringify(inqClientCompact).includes('Hidden Strict Tier2'), false);

      const inqClient = await runReadWith(rzm, 'inquire.js', {
        query: 'checkout',
        audience: 'client',
        roots: ['kbClaim'],
        verbose: true,
      });
      const kbClaimQuery = seenQueries.find((q) => q.includes('r: kbClaim('));
      assert.ok(
        kbClaimQuery?.includes('... on StrictTier2Record { projectSensitivity: sensitivity }'),
        'ENDPOINT_HYDRATE must alias Tier 2 sensitivity as projectSensitivity to avoid FieldsInSetCanMerge conflict',
      );
      assert.equal(
        kbClaimQuery?.includes('... on StrictTier2Record { sensitivity }'),
        false,
        'ENDPOINT_HYDRATE must not emit unaliased sensitivity on Tier 2 inline fragment',
      );
      assert.equal(inqClient.clientRedactionIncomplete, undefined);
      const claimRec = inqClient.hits[0].record;
      assert.deepEqual(claimRec.objectIds, ['t2-public'], 'restricted Tier 2 hydrated endpoint ID must be scrubbed');
      assert.equal(claimRec.objects.length, 1);
      assert.equal(claimRec.objects[0].kbId, 't2-public');
      assert.equal(claimRec.objects[0].sensitivity, 'public');
      assert.equal(claimRec.objects[0].projectSensitivity, undefined, 'internal projectSensitivity alias must be normalized away');
      assert.equal(JSON.stringify(inqClient).includes('t2-secret'), false);
      assert.equal(JSON.stringify(inqClient).includes('Hidden Strict Tier2'), false);

      const inqInternal = await runReadWith(rzm, 'inquire.js', {
        query: 'checkout',
        roots: ['kbClaim'],
        verbose: true,
      });
      const internalObjs = inqInternal.hits[0].record.objects;
      assert.equal(internalObjs.length, 2);
      assert.equal(internalObjs.every((o) => o.projectSensitivity === undefined), true);
      assert.deepEqual(
        internalObjs.map((o) => o.sensitivity),
        ['team-only', 'public'],
      );
    }
  } finally {
    process.chdir(prevCwd);
  }
});

test('Greptile P1/P2 regressions: enforceByteBudget updates judgePacket truncation metadata and focused behavior-audit retains disconnected parent-linked states', async (t) => {
  const readsRoot = makeTempVault(t, 'ao-reads-greptile-');
  cpSync(new URL('lib/', readsDir), join(readsRoot, '.rhizome/modules/kb/scripts/reads/lib'), {
    recursive: true,
  });
  cpSync(scriptLibDir, join(readsRoot, '.rhizome/modules/kb/scripts/lib'), { recursive: true });
  cpSync(viewsLibDir, join(readsRoot, '.rhizome/modules/kb/views/knowledge/lib'), { recursive: true });
  mkdirSync(join(readsRoot, '.rhizome/modules/kb/bindings'), { recursive: true });
  writeFileSync(
    join(readsRoot, '.rhizome/modules/kb/bindings/selection.json'),
    JSON.stringify({ formatVersion: 1, mode: 'native', accountRoot: '.', product: null }),
  );

  // 1. enforceByteBudget trimming judgePacket must update meta.bounds, packetTruncated, and discloseTruncation.
  const readLib = await import(new URL('lib/kb-read.mjs', readsDir));
  const manyClaims = Array.from({ length: 12 }, (_, i) => ({
    id: `cl-${i + 1}`,
    headline: `Claim ${i + 1} with substantial descriptive payload text to force trimming`,
    statement: `Detailed statement ${i + 1} `.repeat(15),
  }));
  const sampleEnvelope = {
    scope: { selectedProduct: null },
    judgePacket: {
      meta: {
        schemaVersion: 1,
        readTruncated: false,
        packetTruncated: false,
        bounds: {
          findings: { included: 0, total: 0, truncated: false },
          items: { included: 0, total: 0, truncated: false },
          claims: { included: manyClaims.length, total: manyClaims.length, truncated: false },
          rules: { included: 0, total: 0, truncated: false },
          checks: { included: 0, total: 0, truncated: false },
          hypothesisGroups: { included: 0, total: 0, truncated: false },
        },
      },
      deterministicAudit: { status: 'sound', counts: {}, findings: [] },
      coverageSummary: { invariants: {}, invariantRows: [], totalHypothesisGroups: 0, hypothesisGroups: [] },
      authoredSummary: { items: [], claims: manyClaims, rules: [], checks: [] },
      epistemicContract: {
        authoredTruthSeparateFromComputedFlags: true,
        citeOnlyProvidedIdsOrPassages: true,
        discloseTruncation: false,
      },
    },
  };
  const trimmed = readLib.enforceByteBudget(sampleEnvelope, { maxBytes: 1800 });
  assert.equal(trimmed.outputTruncated, true);
  assert.ok(trimmed.judgePacket.authoredSummary.claims.length < manyClaims.length);
  assert.equal(
    trimmed.judgePacket.meta.bounds.claims.included,
    trimmed.judgePacket.authoredSummary.claims.length,
  );
  assert.equal(trimmed.judgePacket.meta.bounds.claims.truncated, true);
  assert.equal(trimmed.judgePacket.meta.packetTruncated, true);
  assert.equal(trimmed.judgePacket.epistemicContract.discloseTruncation, true);
  assert.equal(trimmed.byteBudget.finalBytes, Buffer.byteLength(JSON.stringify(trimmed), 'utf8'));

  // 1b. Stage-1 string-only truncation inside judgePacket (0 arrays dropped) must ALSO disclose truncation!
  const longClaimEnvelope = structuredClone(sampleEnvelope);
  longClaimEnvelope.judgePacket.authoredSummary.claims = [
    { id: 'cl-long', headline: 'Long claim', statement: 'Long statement content '.repeat(40) },
  ];
  longClaimEnvelope.judgePacket.meta.bounds.claims = { included: 1, total: 1, truncated: false };
  const origLen = Buffer.byteLength(JSON.stringify(longClaimEnvelope), 'utf8');
  const stringOnlyTrimmed = readLib.enforceByteBudget(longClaimEnvelope, { maxBytes: origLen - 200 });
  assert.equal(stringOnlyTrimmed.outputTruncated, true);
  assert.equal(stringOnlyTrimmed.judgePacket.authoredSummary.claims.length, 1, 'array length stayed 1');
  assert.ok(stringOnlyTrimmed.judgePacket.authoredSummary.claims[0].statement.endsWith('…'));
  assert.equal(stringOnlyTrimmed.judgePacket.meta.packetTruncated, true, 'string-only trim must set packetTruncated');
  assert.equal(stringOnlyTrimmed.judgePacket.epistemicContract.discloseTruncation, true, 'string-only trim must set discloseTruncation');
  assert.equal(stringOnlyTrimmed.byteBudget.finalBytes, Buffer.byteLength(JSON.stringify(stringOnlyTrimmed), 'utf8'));

  // 2. Focused behavior-audit (behaviorId) retains disconnected direct AND nested descendant states linked via parentIds.
  const mockData = {
    kbItem: [
      { kbId: 'beh-1', kind: 'behavior', name: 'Order State Machine', notePath: 'model/beh.yaml' },
      { kbId: 'st-connected', kind: 'state', name: 'Pending', parentIds: ['beh-1'], notePath: 'model/beh.yaml' },
      { kbId: 'st-orphan', kind: 'state', name: 'Dead State', parentIds: ['beh-1'], notePath: 'model/beh.yaml' },
      { kbId: 'st-nested-orphan', kind: 'state', name: 'Nested Dead State', parentIds: ['st-orphan'], notePath: 'model/beh.yaml' },
      { kbId: 'st-other', kind: 'state', name: 'Other Behavior Orphan', parentIds: ['beh-2'], notePath: 'model/beh.yaml' },
    ],
    kbTransition: [
      { kbId: 'tr-1', name: 'Start', behaviorIds: ['beh-1'], fromStateIds: ['st-connected'], toStateIds: ['st-connected'], notePath: 'model/beh.yaml' },
    ],
    kbRule: [],
    kbCheck: [],
  };
  const rzm = {
    async ontologyQuery({ query }) {
      const m = /\br:\s*(\w+)\(/.exec(query);
      const rows = m ? [...(mockData[m[1]] ?? [])] : [];
      return {
        ok: true,
        payload: {
          data: { r: rows },
          extensions: { typedRoots: { r: { status: 'complete', hasMore: false } } },
        },
      };
    },
  };
  const prevCwd = process.cwd();
  process.chdir(readsRoot);
  try {
    const code = readFileSync(new URL('behavior-audit.js', readsDir), 'utf8');
    const res = await new AsyncFunction('input', 'rzm', code)({ behaviorId: 'beh-1' }, rzm);
    assert.deepEqual(res.orphanNodeIds, ['st-nested-orphan', 'st-orphan'], 'disconnected direct and nested descendant states must stay in orphanNodeIds');
    assert.equal(res.summary.orphanNodeCount, 2);
    assert.ok(res.nodes.some((n) => n.id === 'st-orphan'), 'disconnected parent-linked state must stay in nodes');
    assert.ok(res.nodes.some((n) => n.id === 'st-nested-orphan'), 'nested descendant state must stay in nodes');
    assert.equal(res.nodes.some((n) => n.id === 'st-other'), false, 'other behavior orphan must be excluded');
    const orphanFlagSubjects = res.flags
      .filter((f) => f.code === 'ORPHAN_BEHAVIOR_NODE')
      .map((f) => f.subjectRef)
      .sort();
    assert.deepEqual(
      orphanFlagSubjects,
      ['st-nested-orphan', 'st-orphan'],
      'ORPHAN_BEHAVIOR_NODE warnings must match retained orphanNodeIds 1:1',
    );
  } finally {
    process.chdir(prevCwd);
  }
});

test('Greptile P1 security regression: incomplete client source lookup strips unread Source IDs from subjectIds/objectIds across thin-ice, inquire, and workflow-audit while keeping visible non-source IDs', async (t) => {
  const readsRoot = makeTempVault(t, 'ao-reads-greptile-p1-source-ids-');
  cpSync(new URL('lib/', readsDir), join(readsRoot, '.rhizome/modules/kb/scripts/reads/lib'), {
    recursive: true,
  });
  cpSync(scriptLibDir, join(readsRoot, '.rhizome/modules/kb/scripts/lib'), { recursive: true });
  cpSync(viewsLibDir, join(readsRoot, '.rhizome/modules/kb/views/knowledge/lib'), { recursive: true });
  mkdirSync(join(readsRoot, '.rhizome/modules/kb/bindings'), { recursive: true });
  writeFileSync(
    join(readsRoot, '.rhizome/modules/kb/bindings/selection.json'),
    JSON.stringify({ formatVersion: 1, mode: 'native', accountRoot: '.', product: null }),
  );

  const mockData = {
    source: [
      { kbId: 's-pub-1', title: 'Public Spec', path: 'sources/public-spec.md', sensitivity: 'public', products: [] },
    ],
    kbItem: [
      { kbId: 'wf-pub', kind: 'workflow', name: 'Public Checkout Flow', notePath: 'model/pub.yaml', products: [] },
      {
        kbId: 'item-pub',
        kind: 'step',
        name: 'Confirm Order',
        order: 1,
        actor: 'Buyer',
        parentIds: ['wf-pub'],
        handledByIds: ['comp-pub'],
        notePath: 'model/pub.yaml',
        products: [],
      },
      {
        kbId: 'comp-pub',
        kind: 'component',
        name: 'Checkout API',
        surfaceKind: 'api',
        status: 'active',
        notePath: 'model/pub.yaml',
        products: [],
      },
    ],
    kbClaim: [
      {
        kbId: 'cl-poly-risk',
        kind: 'tension',
        headline: 'Checkout retry tension',
        predicate: 'challenges',
        severity: 'high',
        status: 'open',
        subjectIds: ['comp-pub', 's-unread-secret'],
        subjects: [
          { __typename: 'KbItem', kbId: 'comp-pub', title: 'Checkout API', sensitivity: 'public' },
          { __typename: 'Source', kbId: 's-unread-secret', title: 'Unread Confidential Deck' },
        ],
        objectIds: ['s-unread-secret', 'item-pub'],
        objects: [
          { __typename: 'Source', kbId: 's-unread-secret', title: 'Unread Confidential Deck' },
          { __typename: 'KbItem', kbId: 'item-pub', title: 'Confirm Order', sensitivity: 'public' },
        ],
        evidenceIds: ['s-unread-secret'],
        provenanceSource: 's-unread-secret',
        notePath: 'model/pub.yaml',
        products: [],
      },
    ],
    kbRule: [],
    kbAttribute: [],
    kbTransition: [],
    kbCheck: [],
    assertion: [],
    concept: [],
    artifact: [],
    conflictRegistry: [],
  };

  const makeRzm = (sourceMode) => ({
    async ontologyQuery({ query }) {
      if (query.includes('__type(name: "KbGraphRecord")')) {
        return { ok: true, payload: { data: { __type: { possibleTypes: [] } } } };
      }
      const m = /\br:\s*(\w+)\(([^)]*)\)/.exec(query);
      if (!m) return { ok: true, payload: { data: {} } };
      const rootName = m[1];
      const argsStr = m[2];
      if (rootName === 'source') {
        if (sourceMode === 'throw') throw new Error('source lookup failed');
        if (sourceMode === 'unknown_candidate_bound') {
          return {
            ok: true,
            payload: {
              data: { r: [...mockData.source] },
              extensions: { typedRoots: { r: { status: 'unknown_candidate_bound', hasMore: false } } },
            },
          };
        }
        if (sourceMode === 'page_limit') {
          return {
            ok: true,
            payload: {
              data: { r: [...mockData.source] },
              extensions: { typedRoots: { r: { status: 'unknown_page_bound', hasNextPage: true, truncated: true } } },
            },
          };
        }
      }
      let rows = [...(mockData[rootName] ?? [])];
      const kindFilter = /field:\s*"kind",\s*op:\s*eq,\s*value:\s*"([^"]+)"/.exec(argsStr);
      if (kindFilter) rows = rows.filter((r) => r.kind === kindFilter[1]);
      const textMatch = /(?:text|semantic):\s*(?:\["([^"]+)"\]|"([^"]+)")/.exec(argsStr);
      if (textMatch) {
        const needle = (textMatch[1] || textMatch[2]).toLowerCase();
        rows = rows.filter((r) => JSON.stringify(r).toLowerCase().includes(needle));
      }
      return {
        ok: true,
        payload: {
          data: { r: rows },
          extensions: { typedRoots: { r: { status: 'complete', hasMore: false } } },
        },
      };
    },
  });

  const runRead = async (rzm, scriptName, inputObj) => {
    const code = readFileSync(new URL(scriptName, readsDir), 'utf8');
    return await new AsyncFunction('input', 'rzm', code)(inputObj, rzm);
  };

  const prevCwd = process.cwd();
  process.chdir(readsRoot);
  try {
    for (const sourceMode of ['unknown_candidate_bound', 'page_limit', 'throw']) {
      const rzm = makeRzm(sourceMode);

      // 1. thin-ice.js
      const thin = await runRead(rzm, 'thin-ice.js', { audience: 'client' });
      assert.equal(thin.clientRedactionIncomplete, true, `thin-ice (${sourceMode})`);
      const thinClaim = thin.judgePacket.authoredSummary.claims.find((c) => c.id === 'cl-poly-risk');
      assert.ok(thinClaim, `thin-ice (${sourceMode}): public claim must survive`);
      assert.deepEqual(thinClaim.subjectIds, ['comp-pub']);
      assert.deepEqual(thinClaim.objectIds, ['item-pub']);
      const tensionFinding = thin.judgePacket.deterministicAudit.findings.find(
        (f) => f.code === 'UNRESOLVED_HIGH_TENSION' && f.subjectRef === 'cl-poly-risk',
      );
      assert.ok(tensionFinding, `thin-ice (${sourceMode}): high tension finding must survive`);
      assert.ok(tensionFinding.evidenceRefs.includes('comp-pub'));
      assert.ok(tensionFinding.evidenceRefs.includes('item-pub'));
      assert.equal(JSON.stringify(thin.report).includes('s-unread-secret'), false);
      assert.equal(JSON.stringify(thin.judgePacket).includes('s-unread-secret'), false);
      assert.equal(JSON.stringify(thin.judgePacket.authoredSummary).includes('s-unread-secret'), false);
      assert.equal(JSON.stringify(thin.judgePacket.deterministicAudit.findings).includes('s-unread-secret'), false);

      // 2. inquire.js (both compact and verbose)
      const inqCompact = await runRead(rzm, 'inquire.js', {
        query: 'checkout',
        audience: 'client',
        roots: ['kbItem', 'kbClaim'],
      });
      const inqHit = inqCompact.hits.find((h) => h.id === 'cl-poly-risk');
      assert.ok(inqHit, `inquire (${sourceMode}): public claim hit must survive`);
      assert.deepEqual(inqHit.subjectIds, ['comp-pub']);
      assert.deepEqual(inqHit.objectIds, ['item-pub']);
      assert.equal(JSON.stringify(inqCompact).includes('s-unread-secret'), false);

      const inqVerbose = await runRead(rzm, 'inquire.js', {
        query: 'checkout',
        audience: 'client',
        roots: ['kbClaim'],
        verbose: true,
      });
      const inqVerboseRec = inqVerbose.hits.find((h) => h.id === 'cl-poly-risk')?.record;
      assert.ok(inqVerboseRec);
      assert.deepEqual(inqVerboseRec.subjectIds, ['comp-pub']);
      assert.deepEqual(inqVerboseRec.objectIds, ['item-pub']);
      assert.deepEqual(inqVerboseRec.subjects.map((s) => s.kbId), ['comp-pub']);
      assert.deepEqual(inqVerboseRec.objects.map((o) => o.kbId), ['item-pub']);
      assert.equal(JSON.stringify(inqVerbose).includes('s-unread-secret'), false);

      // 3. workflow-audit.js (both compact and verbose)
      const wfCompact = await runRead(rzm, 'workflow-audit.js', { audience: 'client' });
      const wfStepCompact = wfCompact.workflows[0].steps.find((s) => s.id === 'item-pub');
      assert.ok(wfStepCompact);
      assert.deepEqual(wfStepCompact.challengingClaimIds, ['cl-poly-risk']);
      assert.equal(JSON.stringify(wfCompact).includes('s-unread-secret'), false);

      const wfVerbose = await runRead(rzm, 'workflow-audit.js', { audience: 'client', verbose: true });
      const wfStepVerbose = wfVerbose.workflows[0].steps.find((s) => s.id === 'item-pub');
      assert.ok(wfStepVerbose);
      assert.deepEqual(wfStepVerbose.challengingClaims[0].subjectIds, ['comp-pub']);
      assert.deepEqual(wfStepVerbose.challengingClaims[0].objectIds, ['item-pub']);
      assert.equal(JSON.stringify(wfVerbose).includes('s-unread-secret'), false);
    }
  } finally {
    process.chdir(prevCwd);
  }
});

test('Compact default output budgets: inquire.js defaults to 14 KB + compact hits and workflow-audit.js returns compact steps unless verbose: true', async (t) => {
  const readsRoot = makeTempVault(t, 'ao-reads-compact-budgets-');
  cpSync(new URL('lib/', readsDir), join(readsRoot, '.rhizome/modules/kb/scripts/reads/lib'), {
    recursive: true,
  });
  cpSync(scriptLibDir, join(readsRoot, '.rhizome/modules/kb/scripts/lib'), { recursive: true });
  cpSync(viewsLibDir, join(readsRoot, '.rhizome/modules/kb/views/knowledge/lib'), { recursive: true });
  mkdirSync(join(readsRoot, '.rhizome/modules/kb/bindings'), { recursive: true });
  writeFileSync(
    join(readsRoot, '.rhizome/modules/kb/bindings/selection.json'),
    JSON.stringify({ formatVersion: 1, mode: 'native', accountRoot: '.', product: null }),
  );

  const longStatement = `Checkout invariant statement: ${'detailed-evidence-rationale '.repeat(20)}`;
  const manyClaims = Array.from({ length: 40 }, (_, i) => ({
    kbId: `cl-bulk-${String(i).padStart(2, '0')}`,
    kind: 'assertion',
    subkind: 'functional',
    headline: `Checkout bulk claim ${i}`,
    statement: longStatement,
    predicate: 'supports',
    status: 'active',
    confidence: 'high',
    severity: 'medium',
    observed: 'observed-val',
    expected: 'expected-val',
    provenanceSource: 's-spec',
    passageLocator: `L${i + 1}-L${i + 2}`,
    subjectIds: ['step-1'],
    objectIds: ['comp-api'],
    subjects: [{ __typename: 'KbItem', kbId: 'step-1', title: 'Step 1', sensitivity: 'public' }],
    objects: [{ __typename: 'KbItem', kbId: 'comp-api', title: 'API', sensitivity: 'public' }],
    products: ['shop'],
    notePath: 'model/checkout.yaml',
  }));

  const mockData = {
    kbItem: [
      { kbId: 'wf-1', kind: 'workflow', name: 'Checkout Workflow', mode: 'as_is', status: 'active', notePath: 'model/checkout.yaml', products: ['shop'] },
      {
        kbId: 'step-1',
        kind: 'step',
        name: 'Submit Payment',
        order: 1,
        actor: 'Buyer',
        mode: 'as_is',
        status: 'active',
        surfaceKind: 'api',
        parentIds: ['wf-1'],
        handledByIds: ['comp-api'],
        enforcesIds: ['rule-1'],
        notePath: 'model/checkout.yaml',
        products: ['shop'],
      },
      { kbId: 'comp-api', kind: 'component', name: 'Checkout API', surfaceKind: 'api', status: 'active', enforcesIds: ['rule-1'], notePath: 'model/checkout.yaml', products: ['shop'] },
    ],
    kbClaim: [
      ...manyClaims,
      {
        kbId: 'cl-challenge-1',
        kind: 'tension',
        headline: 'Timeout retry tension',
        predicate: 'challenges',
        status: 'open',
        severity: 'high',
        subjectIds: ['step-1'],
        objectIds: [],
        notePath: 'model/checkout.yaml',
        products: ['shop'],
      },
    ],
    kbRule: [
      { kbId: 'rule-1', ruleKind: 'invariant', title: 'Idempotent charge', severity: 'critical', appliesToIds: ['step-1'], notePath: 'model/checkout.yaml', products: ['shop'] },
    ],
    assertion: [],
    concept: [],
    source: [],
    artifact: [],
    kbAttribute: [],
    kbTransition: [],
    kbCheck: [],
  };

  const rzm = {
    async ontologyQuery({ query }) {
      if (query.includes('__type(name: "KbGraphRecord")')) {
        return { ok: true, payload: { data: { __type: { possibleTypes: [] } } } };
      }
      const m = /\br:\s*(\w+)\(([^)]*)\)/.exec(query);
      if (!m) return { ok: true, payload: { data: {} } };
      const rootName = m[1];
      const argsStr = m[2];
      let rows = [...(mockData[rootName] ?? [])];
      const kindFilter = /field:\s*"kind",\s*op:\s*eq,\s*value:\s*"([^"]+)"/.exec(argsStr);
      if (kindFilter) rows = rows.filter((r) => r.kind === kindFilter[1]);
      const firstMatch = /first:\s*(\d+)/.exec(argsStr);
      if (firstMatch) rows = rows.slice(0, Number(firstMatch[1]));
      return {
        ok: true,
        payload: {
          data: { r: rows },
          extensions: { typedRoots: { r: { status: 'complete', hasMore: false } } },
        },
      };
    },
  };

  const runRead = async (scriptName, inputObj) => {
    const code = readFileSync(new URL(scriptName, readsDir), 'utf8');
    return await new AsyncFunction('input', 'rzm', code)(inputObj, rzm);
  };

  const prevCwd = process.cwd();
  process.chdir(readsRoot);
  try {
    // 1. inquire.js default compact mode: projects compact fields, truncates statement to 280 chars, caps default budget at 14000 bytes
    const inqDefault = await runRead('inquire.js', { roots: ['kbClaim'], limit: 40 });
    assert.equal(inqDefault.outputTruncated, true, '40 claims must trip default 14000 byte budget');
    assert.equal(inqDefault.byteBudget.maxBytes, 14000);
    assert.ok(Buffer.byteLength(JSON.stringify(inqDefault), 'utf8') <= 14000);
    const firstHit = inqDefault.hits[0];
    assert.equal(firstHit.record, undefined, 'default inquire hit must drop full record object');
    assert.equal(firstHit.kind, 'assertion');
    assert.equal(firstHit.subkind, 'functional');
    assert.equal(firstHit.status, 'active');
    assert.equal(firstHit.confidence, 'high');
    assert.equal(firstHit.severity, 'medium');
    assert.equal(firstHit.predicate, 'supports');
    assert.equal(firstHit.observed, 'observed-val');
    assert.equal(firstHit.expected, 'expected-val');
    assert.equal(firstHit.provenanceSource, 's-spec');
    assert.equal(firstHit.passageLocator, 'L1-L2');
    assert.deepEqual(firstHit.subjectIds, ['step-1']);
    assert.deepEqual(firstHit.objectIds, ['comp-api']);
    assert.deepEqual(firstHit.products, ['shop']);
    assert.ok(firstHit.statement.length <= 280, `statement must be truncated to <= 280 chars, got ${firstHit.statement.length}`);
    assert.ok(firstHit.statement.endsWith('…'));

    // Explicit maxBytes override + verbose: true retains full record and untruncated statement
    const inqVerbose = await runRead('inquire.js', {
      roots: ['kbClaim'],
      limit: 5,
      verbose: true,
      maxBytes: 60000,
    });
    assert.equal(inqVerbose.outputTruncated, undefined);
    assert.ok(inqVerbose.hits[0].record, 'verbose inquire retains full record');
    assert.equal(inqVerbose.hits[0].record.statement, longStatement);
    assert.ok(Array.isArray(inqVerbose.hits[0].record.subjects));

    // 2. workflow-audit.js default compact steps vs verbose: true
    const wfCompact = await runRead('workflow-audit.js', {});
    const stepCompact = wfCompact.workflows[0].steps[0];
    assert.deepEqual(Object.keys(stepCompact).sort(), [
      'actor',
      'challengingClaimCount',
      'challengingClaimIds',
      'enforcesIds',
      'grounded',
      'handledByIds',
      'id',
      'mode',
      'name',
      'notePath',
      'order',
      'status',
      'supportingClaimCount',
      'supportingClaimIds',
      'surfaceKind',
    ]);
    assert.equal(stepCompact.id, 'step-1');
    assert.equal(stepCompact.mode, 'as_is');
    assert.equal(stepCompact.surfaceKind, 'api');
    assert.deepEqual(stepCompact.enforcesIds, ['rule-1']);
    assert.equal(stepCompact.grounded, true);
    assert.equal(stepCompact.supportingClaimCount, 40);
    assert.equal(stepCompact.challengingClaimCount, 1);
    assert.deepEqual(stepCompact.challengingClaimIds, ['cl-challenge-1']);
    assert.equal(stepCompact.notePath, 'model/checkout.yaml');
    assert.equal(stepCompact.item, undefined);
    assert.equal(stepCompact.supportingClaims, undefined);
    assert.equal(stepCompact.challengingClaims, undefined);
    assert.equal(stepCompact.rules, undefined);

    const wfVerbose = await runRead('workflow-audit.js', { verbose: true, maxBytes: 120000 });
    const stepVerbose = wfVerbose.workflows[0].steps[0];
    assert.ok(stepVerbose.item, 'verbose workflow-audit retains embedded item');
    assert.equal(stepVerbose.supportingClaims.length, 40, 'verbose workflow-audit retains embedded supportingClaims');
    assert.equal(stepVerbose.challengingClaims.length, 1, 'verbose workflow-audit retains embedded challengingClaims');
    assert.equal(stepVerbose.rules.length, 1, 'verbose workflow-audit retains embedded rules');
    assert.ok(
      Buffer.byteLength(JSON.stringify(wfCompact), 'utf8') < Buffer.byteLength(JSON.stringify(wfVerbose), 'utf8') / 4,
      'compact workflow-audit payload must be dramatically smaller than verbose payload',
    );
  } finally {
    process.chdir(prevCwd);
  }
});

test('Greptile P1 #1: malformed sensitivity: internal YAML audited for client audience leaks ZERO secret text or unchecked paths', async (t) => {
  const root = makeTempVault(t, 'kb-client-malformed-secret-');
  mkdirSync(join(root, 'sources/_raw'), { recursive: true });
  mkdirSync(join(root, 'model'), { recursive: true });

  const secretToken = 'SECRET_INTERNAL_SCALAR_PAYLOAD_991188';
  const malformedPath = 'model/internal-secret-broken.yaml';

  writeFileSync(join(root, 'sources/_raw/public-spec.txt'), 'Line 1: Public payment flow requirement.\n');
  writeFileSync(
    join(root, 'sources/public-spec.md'),
    '---\nid: "s-pub"\npath: "sources/_raw/public-spec.txt"\nlocator_scheme: "line"\nsensitivity: "public"\n---\n# Public Spec\n',
  );
  const pubHash = computeQuoteHash('Line 1: Public payment flow requirement.');

  writeFileSync(
    join(root, 'model/public.yaml'),
    [
      'items:',
      '  - id: wf-public',
      '    kind: workflow',
      '    name: Public Checkout',
      '    sensitivity: public',
      'claims:',
      '  - id: cl-public',
      '    kind: assertion',
      '    headline: Public checkout is documented',
      '    sensitivity: public',
      '    subjects: [wf-public]',
      '    provenance:',
      '      source: s-pub',
      '      locator: L1-L1',
      `      quote_hash: "${pubHash}"`,
      '',
    ].join('\n'),
  );

  // Malformed YAML with sensitivity: internal and secret scalar text on the failing line
  writeFileSync(
    join(root, malformedPath),
    [
      'claims:',
      '  - id: cl-secret-broken',
      '    sensitivity: internal',
      `    headline: "${secretToken}`,
      '    tags: [unclosed',
      '',
    ].join('\n'),
  );

  for (const verbose of [false, true]) {
    const clientAudit = await auditVaultGraph(root, {
      audience: 'client',
      packet: true,
      verifyQuotes: true,
      verbose,
    });

    assert.equal(clientAudit.incomplete, true, 'client audit must still flag incomplete=true');
    assert.deepEqual(clientAudit.unreadableFiles, [], 'client audit must not expose unreadable file paths');
    assert.deepEqual(clientAudit.report.unreadableFiles, [], 'client report must not expose unreadable file paths');
    assert.deepEqual(clientAudit.judgePacket.unreadableFiles, [], 'client judgePacket must not expose unreadable file paths');
    assert.equal(clientAudit.judgePacket.incomplete, true);

    const unreadableFinding = clientAudit.report.findings.find((f) => f.code === 'UNREADABLE_MODEL_FILE');
    assert.ok(unreadableFinding, 'client audit must retain a redacted UNREADABLE_MODEL_FILE finding');
    assert.equal(unreadableFinding.subjectRef, 'vault');
    assert.equal(unreadableFinding.details?.redacted, true);

    const packetFinding = clientAudit.judgePacket.deterministicAudit.findings.find(
      (f) => f.code === 'UNREADABLE_MODEL_FILE',
    );
    assert.ok(packetFinding, 'client judgePacket must retain a redacted UNREADABLE_MODEL_FILE finding');
    assert.equal(packetFinding.subjectRef, 'vault');
    assert.equal(packetFinding.details?.redacted, true);

    assert.deepEqual(
      clientAudit.quoteVerification.parseErrors ?? [],
      [],
      'client quoteVerification must withhold parseErrors',
    );
    if (verbose) {
      assert.deepEqual(clientAudit.quoteVerification.parseErrors, []);
      assert.equal(
        clientAudit.quoteVerification.results.some((r) => r.status === 'error'),
        false,
        'client quoteVerification.results must exclude error entries',
      );
    }
    assert.equal(clientAudit.quoteVerification.verified, 1);

    const serializedClient = JSON.stringify(clientAudit);
    assert.equal(
      serializedClient.includes(secretToken),
      false,
      'client audit payload must leak ZERO secret scalar text',
    );
    assert.equal(
      serializedClient.includes('internal-secret-broken.yaml'),
      false,
      'client audit payload must leak ZERO unchecked file paths',
    );
  }

  // Sanity check: internal (default) audience still sees the unreadable file path for diagnostics.
  const internalAudit = await auditVaultGraph(root, {
    packet: true,
    verifyQuotes: true,
    verbose: true,
  });
  assert.equal(internalAudit.incomplete, true);
  assert.equal(internalAudit.unreadableFiles.length, 1);
  assert.equal(internalAudit.unreadableFiles[0].path, malformedPath);
  assert.equal(internalAudit.quoteVerification.parseErrors.length, 1);
});

test('Greptile P1: parseModelYaml and apply preserve YAML 1.2 Core Schema scalar types (True, False, Null, 0x10, 0o10, 1e5)', async (t) => {
  const parsed = parseModelYaml([
    'attributes:',
    '  - id: attr-typed',
    '    name: typed_field',
    '    nullable: True',
    '    deprecated: FALSE',
    '    default: Null',
    '    altNull: NULL',
    '    hexLimit: 0x10',
    '    octLimit: 0o20',
    '    sciLimit: 1.0e+3',
    '    tinyLimit: 1.0e-7',
    '    fracLimit: .5',
    '',
  ].join('\n'));
  const attr = parsed.attributes[0];
  assert.strictEqual(attr.nullable, true);
  assert.strictEqual(attr.deprecated, false);
  assert.strictEqual(attr.default, null);
  assert.strictEqual(attr.altNull, null);
  assert.strictEqual(attr.hexLimit, 16);
  assert.strictEqual(attr.octLimit, 16);
  assert.strictEqual(attr.sciLimit, 1000);
  assert.strictEqual(attr.tinyLimit, 1e-7);
  assert.strictEqual(attr.fracLimit, 0.5);

  assert.throws(
    () => parseModelYaml('items:\n  - id: bad-inf\n    order: .inf\n'),
    /kb_yaml_unsupported/,
  );
  assert.throws(
    () => parseModelYaml('items:\n  - id: bad-nan\n    order: .NaN\n'),
    /kb_yaml_unsupported/,
  );

  // Round-trip via apply on another record in the same file must preserve original types (never quote them as strings).
  const root = mkdtempSync(join(tmpdir(), 'kb-yaml-types-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  mkdirSync(join(root, 'model'), { recursive: true });
  const modelPath = join(root, 'model/data.yaml');
  writeFileSync(
    modelPath,
    [
      'items:',
      '  - id: ent-order',
      '    kind: entity',
      '    name: Order',
      '    order: 0x10',
      '    externalLimit: 1.0e+20',
      '    otherBigFloat: 1.5e+16',
      '    tinyFloat: 1.0e-7',
      'attributes:',
      '  - id: attr-flag',
      '    name: is_active',
      '    owner: [ent-order]',
      '    nullable: True',
      '    summary: Null',
      '',
    ].join('\n'),
    'utf8',
  );

  await applyModelBatch(root, {
    file: 'model/data.yaml',
    payload: {
      items: [
        {
          id: 'ent-line',
          kind: 'entity',
          name: 'Order Line',
        },
      ],
    },
  });

  const savedText = readFileSync(modelPath, 'utf8');
  assert.doesNotMatch(savedText, /nullable:\s*"True"/);
  assert.doesNotMatch(savedText, /summary:\s*"Null"/);
  assert.doesNotMatch(savedText, /order:\s*"0x10"/);
  const reloaded = parseModelYaml(savedText);
  const order = reloaded.items.find((i) => i.id === 'ent-order');
  const flag = reloaded.attributes.find((a) => a.id === 'attr-flag');
  assert.strictEqual(order.order, 16);
  assert.strictEqual(order.externalLimit, 1e20);
  assert.strictEqual(order.otherBigFloat, 1.5e16);
  assert.strictEqual(order.tinyFloat, 1e-7);
  assert.match(savedText, /externalLimit:\s*1\.0e\+20/);
  assert.match(savedText, /otherBigFloat:\s*1\.5e\+16/);
  assert.match(savedText, /tinyFloat:\s*1\.0e-7/);
  assert.strictEqual(flag.nullable, true);
  assert.strictEqual(flag.summary, null);
});

test('apply reports the areas a batch touches through concepts or domain tags', async () => {
  const root = mkdtempSync(join(tmpdir(), 'kb-graph-areas-'));
  try {
    mkdirSync(join(root, 'concepts'), { recursive: true });
    mkdirSync(join(root, 'areas/system'), { recursive: true });
    writeFileSync(join(root, 'concepts/intake.md'), '---\nid: con-intake\n---\n# Intake\n');
    writeFileSync(join(root, 'areas/area-system.md'), '---\nid: area-system\ntitle: The system\nconcepts: ["[[concepts/intake|Intake]]"]\ndomains: [domain/system]\n---\n');
    writeFileSync(join(root, 'areas/system/area-people.md'), '---\nid: area-people\ntitle: People\ndomains: [domain/people]\n---\n');
    const none = await applyModelBatch(root, { file: 'model/a.yaml', payload: { items: [{ id: 'wf-x', kind: 'workflow', name: 'X' }] } });
    assert.deepEqual(none.touchedAreas, []);
    const r = await applyModelBatch(root, {
      file: 'model/b.yaml',
      payload: { items: [{ id: 'ent-order', kind: 'entity', name: 'Order', concept: ['con-intake'], tags: ['#domain/people'] }] },
    });
    assert.deepEqual(r.touchedAreas, [
      { path: 'areas/area-system.md', title: 'The system', via: ['concept intake'] },
      { path: 'areas/system/area-people.md', title: 'People', via: ['tag domain/people'] },
    ]);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('apply validates and canonically orders optionGroup on KbItem and validFrom/validUntil on KbClaim', async (t) => {
  const root = makeTempVault(t, 'kb-graph-optiongroup-validity-');
  const applied = await applyModelBatch(root, {
    file: 'model/options.yaml',
    payload: {
      items: [
        {
          id: 'opt-a',
          kind: 'option',
          name: 'Option A',
          owner: 'eng',
          optionGroup: 'arch-choice',
          horizon: 'now',
        },
      ],
      claims: [
        {
          id: 'clm-a',
          kind: 'hypothesis',
          headline: 'Option A holds through Q4',
          optionGroup: 'arch-choice',
          validUntil: '2026-12-31',
          validFrom: '2026-01-01',
          horizon: 'now',
          subjects: ['opt-a'],
        },
      ],
    },
  });
  assert.equal(applied.ok, true);

  const yamlText = readFileSync(join(root, 'model/options.yaml'), 'utf8');
  assert.ok(yamlText.indexOf('horizon: now') < yamlText.indexOf('optionGroup: arch-choice'));
  assert.ok(yamlText.indexOf('optionGroup: arch-choice') < yamlText.indexOf('owner: eng'));
  assert.ok(yamlText.indexOf('validFrom: "2026-01-01"') < yamlText.indexOf('validUntil: "2026-12-31"'));
  assert.ok(yamlText.indexOf('validUntil: "2026-12-31"') < yamlText.lastIndexOf('optionGroup: arch-choice'));

  await assert.rejects(
    applyModelBatch(root, {
      file: 'model/options.yaml',
      payload: { items: [{ id: 'opt-bad', kind: 'option', name: 'Bad', optionGroup: 123 }] },
    }),
    /optionGroup/,
  );
  await assert.rejects(
    applyModelBatch(root, {
      file: 'model/options.yaml',
      payload: { claims: [{ id: 'clm-bad', kind: 'assertion', headline: 'Bad', validFrom: 2026 }] },
    }),
    /validFrom/,
  );
});
