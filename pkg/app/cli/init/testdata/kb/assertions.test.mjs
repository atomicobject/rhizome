import { test } from 'node:test';
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { chmodSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, statSync, symlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  ALLOWED_CONNECTION_PREDICATES,
  ALLOWED_STATUSES,
  applyAssertions,
  formatSummary,
  opsFromTriageReport,
  parseOpsText,
  planAssertions,
  writePlannedAssertions,
} from '../../templates/starters/kb/module/scripts/assertions.mjs';
import { parseModelYaml } from '../../templates/starters/kb/module/scripts/lib/model-yaml.mjs';
import { pairId, settledPairs } from '../../templates/starters/kb/module/scripts/lib/triage-core.mjs';

const SCRIPT = fileURLToPath(new URL('../../templates/starters/kb/module/scripts/assertions.mjs', import.meta.url));

function makeVault(t, files = {}) {
  const root = mkdtempSync(join(tmpdir(), 'kb-assertions-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  for (const [rel, content] of Object.entries(files)) {
    const abs = join(root, rel);
    mkdirSync(dirname(abs), { recursive: true });
    writeFileSync(abs, content, 'utf8');
  }
  return root;
}

function readFrontmatter(text) {
  const m = /^---\r?\n([\s\S]*?)\r?\n---/.exec(text);
  assert.ok(m, 'expected YAML frontmatter');
  return parseModelYaml(m[1], { preserveUnsafeIntegersAsText: true });
}

function readBody(text) {
  const m = /^---\r?\n[\s\S]*?\r?\n---(\r?\n|$)/.exec(text);
  assert.ok(m, 'expected YAML frontmatter');
  return text.slice(m[0].length);
}

const CONCEPT_BILLING = '---\nid: "cpt-billing"\ntype: "concept"\nname: "Billing"\n---\n\nBilling concept.\n';
const CONCEPT_INTAKE = '---\nid: "cpt-intake"\ntype: "concept"\nname: "Intake"\n---\n\nIntake concept.\n';
const CONCEPT_LEGACY = '---\nid: "cpt-legacy"\ntype: "concept"\nname: "Legacy"\n---\n\nLegacy concept.\n';
const SOURCE_SYNC = '---\nid: "s-001"\ntype: "source"\nname: "Ops Sync"\n---\n\nNotes.\n';

const ASSERTION_OLD = [
  '---',
  'id: "a-001"',
  'type: "assertion"',
  'headline: "Reminders arrive 48h before"',
  'status: "active"',
  'products: ["booking"]',
  '# Keep this comment intact',
  'provenance:',
  '  source: "s-001"',
  '  locator: "L1-L3"',
  '  quote_hash: "sha256:deadbeef"',
  '---',
  '',
  'Booking sends reminders 48 hours before the visit.',
  '',
  '## Sources',
  '',
  '- [[ops-sync]]',
  '',
].join('\n');

const ASSERTION_NEW = [
  '---',
  'id: "a-002"',
  'type: "assertion"',
  'headline: "Reminders arrive 24h before"',
  'abstract: |',
  '  status: fake-inside-block-scalar',
  '  concepts:',
  '    - not-real',
  'status: "active" # reviewed status',
  'concepts: ["[[concepts/legacy]]"] # keep inline comment',
  'products: ["booking"]',
  'connections:',
  '  relates-to:',
  '    - a-003',
  'provenance:',
  '  source: "s-001"',
  '---',
  '',
  'Booking sends reminders 24 hours before the visit.',
  '',
  'Exact body spacing  ',
  'with trailing line preserved.',
].join('\n');

const ASSERTION_EXTRA = '---\nid: "a-003"\ntype: "assertion"\nstatus: "active"\n---\n\nExtra claim.\n';

test('dry run reports planned diff without writing; --apply mutates concepts, status, connections and preserves untouched bytes', (t) => {
  const root = makeVault(t, {
    'assertions/old.md': ASSERTION_OLD,
    'assertions/new.md': ASSERTION_NEW,
    'assertions/extra.md': ASSERTION_EXTRA,
    'concepts/billing.md': CONCEPT_BILLING,
    'concepts/intake.md': CONCEPT_INTAKE,
    'concepts/legacy.md': CONCEPT_LEGACY,
    'sources/ops-sync.md': SOURCE_SYNC,
  });

  const ops = [
    {
      assertion: 'assertions/new.md',
      addConcepts: ['concepts/billing.md', 'concepts/intake.md'],
      removeConcepts: ['concepts/legacy.md'],
      status: 'resolved',
      addConnections: [
        { predicate: 'supersedes', target: 'assertions/old.md' },
        { predicate: 'relates-to', target: 'assertions/old.md' },
        { predicate: 'corroborated-by', target: 'sources/ops-sync.md' },
      ],
    },
    {
      assertion: 'assertions/old.md',
      addConcepts: ['concepts/billing.md'],
      status: 'superseded',
      addConnections: [{ predicate: 'superseded-by', target: 'assertions/new.md' }],
    },
  ];

  // Dry run by default writes nothing.
  const dry = applyAssertions(root, ops);
  assert.equal(dry.ok, true);
  assert.equal(dry.applied, false);
  assert.equal(dry.totals.ops, 2);
  assert.equal(dry.totals.changedOps, 2);
  assert.equal(dry.totals.filesChanged, 2);
  assert.equal(dry.totals.filesWritten, 0);
  assert.equal(dry.totals.conceptsAdded, 3);
  assert.equal(dry.totals.conceptsRemoved, 1);
  assert.equal(dry.totals.statusesChanged, 2);
  assert.equal(dry.totals.connectionsAdded, 4);
  assert.equal(readFileSync(join(root, 'assertions/new.md'), 'utf8'), ASSERTION_NEW);
  assert.equal(readFileSync(join(root, 'assertions/old.md'), 'utf8'), ASSERTION_OLD);

  const summary = formatSummary(dry);
  assert.match(summary, /\[dry-run\] #1 assertions\/new\.md:/);
  assert.match(summary, /Totals \(dry-run\): 2 ops \(2 changed, 0 no-op\), 2 files would change \(0 written\)/);
  assert.match(summary, /2 statuses/);
  assert.match(summary, /Re-run with --apply to write/);

  // Apply writes atomically.
  const applied = applyAssertions(root, ops, { apply: true });
  assert.equal(applied.ok, true);
  assert.equal(applied.applied, true);
  assert.equal(applied.totals.filesWritten, 2);

  const newText = readFileSync(join(root, 'assertions/new.md'), 'utf8');
  const oldText = readFileSync(join(root, 'assertions/old.md'), 'utf8');

  // Verify parsed values on new.md.
  const newFm = readFrontmatter(newText);
  assert.deepEqual(newFm.concepts, ['[[concepts/billing]]', '[[concepts/intake]]']);
  assert.equal(newFm.status, 'resolved');
  assert.deepEqual(newFm.connections, {
    'relates-to': ['a-003', 'a-001'],
    supersedes: ['a-001'],
    'corroborated-by': ['s-001'],
  });
  // Verify exact preservation of untouched frontmatter comments, block scalar, and body bytes.
  assert.equal(readBody(newText), readBody(ASSERTION_NEW));
  assert.match(newText, /abstract: \|\n  status: fake-inside-block-scalar\n  concepts:\n    - not-real\n/);
  assert.match(newText, /status: "resolved" # reviewed status\n/);
  assert.match(newText, /concepts: \["\[\[concepts\/billing\]\]", "\[\[concepts\/intake\]\]"\] # keep inline comment\n/);
  assert.match(newText, /  relates-to:\n    - a-003\n    - "a-001"\n/);

  // Verify parsed values and untouched comment/body on old.md.
  const oldFm = readFrontmatter(oldText);
  assert.deepEqual(oldFm.concepts, ['[[concepts/billing]]']);
  assert.equal(oldFm.status, 'superseded');
  assert.deepEqual(oldFm.connections, { 'superseded-by': ['a-002'] });
  assert.equal(readBody(oldText), readBody(ASSERTION_OLD));
  assert.ok(oldText.includes('# Keep this comment intact\nprovenance:\n  source: "s-001"\n  locator: "L1-L3"\n  quote_hash: "sha256:deadbeef"\n'));

  // Verify triage-core settledPairs recognizes the written frontmatter supersedes edge.
  const settled = settledPairs([
    { path: 'assertions/new.md', kbId: newFm.id, frontmatterSupersedes: newFm.connections.supersedes },
    { path: 'assertions/old.md', kbId: oldFm.id, frontmatterSupersededBy: oldFm.connections['superseded-by'] },
  ]);
  assert.equal(settled.has(pairId('assertions/new.md', 'assertions/old.md')), true);

  // Idempotent rerun: zero changes, zero writes, files byte-identical.
  const rerun = applyAssertions(root, ops, { apply: true });
  assert.equal(rerun.ok, true);
  assert.equal(rerun.totals.changedOps, 0);
  assert.equal(rerun.totals.unchangedOps, 2);
  assert.equal(rerun.totals.filesChanged, 0);
  assert.equal(rerun.totals.filesWritten, 0);
  assert.equal(readFileSync(join(root, 'assertions/new.md'), 'utf8'), newText);
  assert.equal(readFileSync(join(root, 'assertions/old.md'), 'utf8'), oldText);
});

test('preserves CRLF endings, block sequences, flow maps, single quotes, and deduplicates existing link spellings', (t) => {
  const crlfNote = [
    '---',
    "id: 'a-crlf'",
    "status: 'active'",
    'concepts:',
    '  - "[[billing|Billing alias]]"',
    'connections: {supports: ["a-001"]}',
    '---',
    '',
    'CRLF body line 1.',
    'CRLF body line 2.',
  ].join('\r\n');

  const root = makeVault(t, {
    'assertions/crlf.md': crlfNote,
    'assertions/target.md': '---\nid: "a-001"\n---\n\nTarget.\n',
    'assertions/other.md': '---\nid: "a-002"\n---\n\nOther.\n',
    'concepts/billing.md': CONCEPT_BILLING,
    'concepts/intake.md': CONCEPT_INTAKE,
  });

  // Adding billing (already present via alias) and supports -> target (already present via kbId) is a strict no-op.
  const noop = applyAssertions(root, [{
    assertion: 'assertions/crlf.md',
    addConcepts: ['concepts/billing.md'],
    status: 'active',
    addConnections: [{ predicate: 'supports', target: 'assertions/target.md' }],
  }], { apply: true });
  assert.equal(noop.ok, true);
  assert.equal(noop.totals.filesWritten, 0);
  assert.equal(readFileSync(join(root, 'assertions/crlf.md'), 'utf8'), crlfNote);

  // Mutating status, adding a concept, and adding a new connection preserves CRLF, single quotes, and body bytes.
  const res = applyAssertions(root, [{
    assertion: 'assertions/crlf.md',
    addConcepts: ['concepts/intake.md'],
    status: 'archived',
    addConnections: [{ predicate: 'refines', target: 'assertions/other.md' }],
  }], { apply: true });
  assert.equal(res.ok, true);
  assert.equal(res.totals.filesWritten, 1);

  const after = readFileSync(join(root, 'assertions/crlf.md'), 'utf8');
  assert.equal(after.includes('\r\n'), true);
  assert.equal(after.replace(/\r\n/g, '').includes('\n'), false, 'no bare LF introduced into CRLF file');
  assert.ok(after.includes("status: 'archived'\r\n"));
  assert.ok(after.includes('  - "[[billing|Billing alias]]"\r\n  - "[[concepts/intake]]"\r\n'));
  assert.equal(readBody(after), '\r\nCRLF body line 1.\r\nCRLF body line 2.');
  const fm = readFrontmatter(after);
  assert.deepEqual(fm.connections, { supports: ['a-001'], refines: ['a-002'] });
});

test('removing all concepts from a block list writes concepts: [] and handles null/empty frontmatter cleanly', (t) => {
  const root = makeVault(t, {
    'assertions/a.md': '---\nid: a-1\nconcepts:\n  - "[[concepts/billing]]"\n---\nBody A.\n',
    'assertions/empty-fm.md': '---\n---\nBody empty.\n',
    'assertions/null-fields.md': '---\nid: a-null\nstatus: null\nconcepts: null\nconnections: null\n---\nBody null.\n',
    'concepts/billing.md': CONCEPT_BILLING,
  });

  const res = applyAssertions(root, [
    { assertion: 'assertions/a.md', removeConcepts: ['concepts/billing.md'] },
    { assertion: 'assertions/empty-fm.md', addConcepts: ['concepts/billing.md'], status: 'active' },
    {
      assertion: 'assertions/null-fields.md',
      addConcepts: ['concepts/billing.md'],
      status: 'open',
      addConnections: [{ predicate: 'relates-to', target: 'assertions/a.md' }],
    },
  ], { apply: true });
  assert.equal(res.ok, true);
  assert.equal(res.totals.filesWritten, 3);

  const aAfter = readFileSync(join(root, 'assertions/a.md'), 'utf8');
  assert.equal(aAfter, '---\nid: a-1\nconcepts: []\n---\nBody A.\n');
  assert.deepEqual(readFrontmatter(readFileSync(join(root, 'assertions/empty-fm.md'), 'utf8')), {
    concepts: ['[[concepts/billing]]'],
    status: 'active',
  });
  assert.equal(readBody(readFileSync(join(root, 'assertions/empty-fm.md'), 'utf8')), 'Body empty.\n');
  assert.deepEqual(readFrontmatter(readFileSync(join(root, 'assertions/null-fields.md'), 'utf8')), {
    id: 'a-null',
    status: 'open',
    concepts: ['[[concepts/billing]]'],
    connections: { 'relates-to': ['a-1'] },
  });
});

test('whole batch fails closed when any op is invalid, listing all problems and writing nothing', (t) => {
  const root = makeVault(t, {
    'assertions/good.md': ASSERTION_OLD,
    'assertions/wrong-type.md': '---\nid: c-1\ntype: concept\n---\nWrong type.\n',
    'assertions/no-fm.md': '# No frontmatter\n\nJust markdown.\n',
    'assertions/seq-conn.md': '---\nid: a-seq\nconnections:\n  - type: refines\n    target: a-001\n---\nSeq.\n',
    'concepts/billing.md': CONCEPT_BILLING,
    'sources/_raw/transcript.md': 'Raw source.\n',
    'sources/ops-sync.md': SOURCE_SYNC,
  });

  const ops = [
    { assertion: 'assertions/good.md', addConcepts: ['concepts/billing.md'], status: 'resolved' },
    { assertion: 'assertions/missing.md', status: 'active' },
    { assertion: 'concepts/billing.md', status: 'active' },
    { assertion: 'assertions/wrong-type.md', status: 'active' },
    { assertion: 'assertions/no-fm.md', status: 'active' },
    { assertion: 'assertions/good.md', addConcepts: ['concepts/nope.md'] },
    { assertion: 'assertions/good.md', status: 'bogus-status' },
    { assertion: 'assertions/good.md', addConnections: [{ predicate: 'teleports-to', target: 'assertions/good.md' }] },
    { assertion: 'assertions/good.md', addConnections: [{ predicate: 'supersedes', target: 'assertions/good.md' }] },
    { assertion: 'assertions/good.md', addConnections: [{ predicate: 'supersedes', target: 'sources/ops-sync.md' }] },
    { assertion: 'assertions/good.md', addConnections: [{ predicate: 'corroborated-by', target: 'sources/_raw/transcript.md' }] },
    { assertion: 'assertions/seq-conn.md', addConnections: [{ predicate: 'supersedes', target: 'assertions/good.md' }] },
    { assertion: 'assertions/good.md', unknownField: true },
  ];

  const res = applyAssertions(root, ops, { apply: true });
  assert.equal(res.ok, false);
  assert.equal(res.applied, false);
  assert.equal(res.totals.filesWritten, 0);

  const codes = new Set(res.errors.map((e) => e.code));
  for (const expected of [
    'not_found',
    'not_assertion_path',
    'not_assertion_type',
    'missing_frontmatter',
    'invalid_status',
    'invalid_predicate',
    'self_connection',
    'not_source_path',
    'unsupported_connections_shape',
    'unknown_field',
    'empty_op',
  ]) {
    assert.ok(codes.has(expected), `expected error code ${expected}, got ${[...codes].join(', ')}`);
  }

  // Nothing was written to the valid assertion either.
  assert.equal(readFileSync(join(root, 'assertions/good.md'), 'utf8'), ASSERTION_OLD);

  // Touching only concepts/status on seq-conn.md still works and preserves sequence connections verbatim.
  const seqTextBefore = readFileSync(join(root, 'assertions/seq-conn.md'), 'utf8');
  const okSeq = applyAssertions(root, [{ assertion: 'assertions/seq-conn.md', addConcepts: ['concepts/billing.md'] }], { apply: true });
  assert.equal(okSeq.ok, true);
  assert.ok(readFileSync(join(root, 'assertions/seq-conn.md'), 'utf8').includes('connections:\n  - type: refines\n    target: a-001\n'));
  assert.notEqual(readFileSync(join(root, 'assertions/seq-conn.md'), 'utf8'), seqTextBefore);
});

test('enforces source ownership, symlink refusal, conflicting batch ops, and product-scope isolation', (t) => {
  const root = makeVault(t, {
    '.rhizome/source-ownership.yml': [
      'sources:',
      '  - owner: upstream-sync',
      '    reason: Synced from external repo',
      '    paths:',
      '      - "assertions/readonly-*.md"',
    ].join('\n'),
    'assertions/editable.md': '---\nid: a-edit\nproducts: ["alpha"]\n---\nAlpha claim.\n',
    'assertions/readonly-1.md': '---\nid: a-ro\n---\nProtected claim.\n',
    'assertions/beta-claim.md': '---\nid: a-beta\nproducts: ["beta"]\n---\nBeta claim.\n',
    'assertions/shared-claim.md': '---\nid: a-shared\nproducts: ["*"]\n---\nShared claim.\n',
    'products/alpha/assertions/p-alpha.md': '---\nid: a-pa\n---\nProduct alpha claim.\n',
    'products/beta/concepts/p-beta.md': '---\nid: c-pb\n---\nProduct beta concept.\n',
    'concepts/alpha-only.md': '---\nid: c-a\nproducts: ["alpha"]\n---\nAlpha concept.\n',
    'concepts/beta-only.md': '---\nid: c-b\nproducts: ["beta"]\n---\nBeta concept.\n',
    'concepts/shared.md': '---\nid: c-s\n---\nShared concept.\n',
  });
  symlinkSync(join(root, 'assertions/editable.md'), join(root, 'assertions/sym.md'));

  // 1. Source ownership fails closed across the whole batch (editable.md stays untouched).
  const ownFail = applyAssertions(root, [
    { assertion: 'assertions/editable.md', addConcepts: ['concepts/alpha-only.md'] },
    { assertion: 'assertions/readonly-1.md', status: 'archived' },
  ], { apply: true });
  assert.equal(ownFail.ok, false);
  assert.ok(ownFail.errors.some((e) => e.code === 'kb_source_owned'));
  assert.equal(readFileSync(join(root, 'assertions/editable.md'), 'utf8'), '---\nid: a-edit\nproducts: ["alpha"]\n---\nAlpha claim.\n');

  // 2. Product-scope leaks (both frontmatter products and products/<slug>/ path scoping) are refused.
  const scopeFail = applyAssertions(root, [
    { assertion: 'assertions/editable.md', addConcepts: ['concepts/beta-only.md'] },
    { assertion: 'assertions/editable.md', addConnections: [{ predicate: 'supports', target: 'assertions/beta-claim.md' }] },
    { assertion: 'products/alpha/assertions/p-alpha.md', addConcepts: ['products/beta/concepts/p-beta.md'] },
  ], { apply: true });
  assert.equal(scopeFail.ok, false);
  assert.equal(scopeFail.errors.filter((e) => e.code === 'product_scope_leak').length, 3);

  // 3. Symlinks and conflicting ops across the batch are refused.
  const conflictFail = applyAssertions(root, [
    { assertion: 'assertions/sym.md', status: 'active' },
    { assertion: 'assertions/editable.md', addConcepts: ['concepts/alpha-only.md'], status: 'active' },
    { assertion: 'assertions/editable.md', removeConcepts: ['concepts/alpha-only.md'], status: 'archived' },
  ], { apply: true });
  assert.equal(conflictFail.ok, false);
  assert.ok(conflictFail.errors.some((e) => e.code === 'symlink_refused'));
  assert.ok(conflictFail.errors.some((e) => e.code === 'conflicting_concept_ops'));
  assert.ok(conflictFail.errors.some((e) => e.code === 'conflicting_status'));

  // 4. Same-product and shared targets succeed cleanly.
  const ok = applyAssertions(root, [
    {
      assertion: 'assertions/editable.md',
      addConcepts: ['concepts/alpha-only.md', 'concepts/shared.md'],
      addConnections: [{ predicate: 'supports', target: 'assertions/shared-claim.md' }],
    },
  ], { apply: true });
  assert.equal(ok.ok, true);
  assert.equal(ok.totals.filesWritten, 1);
});

test('CLI supports JSONL and JSON array inputs, --from-triage with --min-score, and --json output', (t) => {
  const root = makeVault(t, {
    'assertions/u1.md': '---\nid: a-u1\n---\nClaim 1.\n',
    'assertions/u2.md': '---\nid: a-u2\n---\nClaim 2.\n',
    'assertions/u3.md': '---\nid: a-u3\n---\nClaim 3.\n',
    'concepts/billing.md': CONCEPT_BILLING,
    'concepts/intake.md': CONCEPT_INTAKE,
  });

  // 1. JSONL via CLI: dry-run then --apply.
  const jsonlFile = join(root, 'ops.jsonl');
  writeFileSync(jsonlFile, [
    JSON.stringify({ assertion: 'assertions/u1.md', addConcepts: ['concepts/billing.md'] }),
    '',
    JSON.stringify({ assertion: 'assertions/u2.md', status: 'archived' }),
  ].join('\n'));

  const dryCli = spawnSync(process.execPath, [SCRIPT, 'apply', '--input', jsonlFile], { cwd: root, encoding: 'utf8' });
  assert.equal(dryCli.status, 0, dryCli.stderr);
  assert.match(dryCli.stdout, /\[dry-run\] #1 assertions\/u1\.md: \+concept \[\[concepts\/billing\]\]/);
  assert.match(dryCli.stdout, /Totals \(dry-run\): 2 ops \(2 changed, 0 no-op\), 2 files would change \(0 written\)/);
  assert.equal(readFileSync(join(root, 'assertions/u1.md'), 'utf8'), '---\nid: a-u1\n---\nClaim 1.\n');

  const applyCli = spawnSync(process.execPath, [SCRIPT, 'apply', '--input', jsonlFile, '--apply', '--json'], { cwd: root, encoding: 'utf8' });
  assert.equal(applyCli.status, 0, applyCli.stderr);
  const parsed = JSON.parse(applyCli.stdout);
  assert.equal(parsed.ok, true);
  assert.equal(parsed.applied, true);
  assert.equal(parsed.totals.filesWritten, 2);

  // 2. --from-triage on a screened unfiled JSON report filters by --min-score and surfaces tiny-concept review note.
  const triageReport = {
    command: 'unfiled',
    readOnly: true,
    unscreened: false,
    stageA: {
      proposals: [
        {
          assertion: 'assertions/u3.md',
          primary: { concept: 'concepts/billing.md', jev: 0.91, tier: 'high' },
          also: [{ concept: 'concepts/intake.md', jev: 0.84, tier: 'high', review: 'target Concept has 3 or fewer members' }],
        },
        {
          assertion: 'assertions/u2.md',
          primary: { concept: 'concepts/intake.md', jev: 0.74, tier: 'medium' },
          also: [],
        },
      ],
    },
  };
  const triageFile = join(root, 'triage-unfiled.json');
  writeFileSync(triageFile, JSON.stringify(triageReport));

  const triageDry = spawnSync(process.execPath, [SCRIPT, 'apply', '--from-triage', triageFile, '--min-score', '0.8'], { cwd: root, encoding: 'utf8' });
  assert.equal(triageDry.status, 0, triageDry.stderr);
  assert.match(triageDry.stdout, /assertions\/u3\.md: \+concept \[\[concepts\/billing\]\], \+concept \[\[concepts\/intake\]\]/);
  assert.match(triageDry.stdout, /1 concept link targets tiny Concepts/);
  assert.doesNotMatch(triageDry.stdout, /assertions\/u2\.md/);

  const triageApply = spawnSync(process.execPath, [SCRIPT, 'apply', '--from-triage', triageFile, '--min-score', '0.8', '--apply'], { cwd: root, encoding: 'utf8' });
  assert.equal(triageApply.status, 0, triageApply.stderr);
  assert.deepEqual(readFrontmatter(readFileSync(join(root, 'assertions/u3.md'), 'utf8')).concepts, [
    '[[concepts/billing]]',
    '[[concepts/intake]]',
  ]);

  // 3. --from-triage rejects unscreened and hygiene reports; --input rejects raw triage report.
  assert.throws(() => opsFromTriageReport({ command: 'unfiled', unscreened: true, stageA: { proposals: [] } }), /unscreened/);
  assert.throws(() => opsFromTriageReport({ command: 'hygiene', pairs: [] }), /hygiene reports cannot be applied directly/);
  assert.throws(() => opsFromTriageReport(triageReport, { minScore: '1.5' }), RangeError);
  assert.throws(() => parseOpsText(JSON.stringify(triageReport)), /--from-triage/);

  // 4. Invalid CLI batch exits 1 and writes error summary to stderr.
  const badFile = join(root, 'bad.json');
  writeFileSync(badFile, JSON.stringify([{ assertion: 'assertions/u1.md', status: 'not-allowed' }]));
  const badCli = spawnSync(process.execPath, [SCRIPT, 'apply', '--input', badFile, '--apply'], { cwd: root, encoding: 'utf8' });
  assert.equal(badCli.status, 1);
  assert.match(badCli.stderr, /ERROR \[invalid_status\]/);
  assert.match(badCli.stderr, /nothing was written/);

  // 5. Invoking CLI through a symlinked script path (e.g. macOS /var -> /private/var) still runs main().
  const linkDir = mkdtempSync(join(tmpdir(), 'kb-assertions-link-'));
  t.after(() => rmSync(linkDir, { recursive: true, force: true }));
  const linkedScript = join(linkDir, 'assertions.mjs');
  symlinkSync(SCRIPT, linkedScript);
  const symCli = spawnSync(process.execPath, [linkedScript, 'apply', '--input', jsonlFile], { cwd: root, encoding: 'utf8' });
  assert.equal(symCli.status, 0, symCli.stderr);
  assert.match(symCli.stdout, /Totals \(dry-run\): 2 ops \(0 changed, 2 no-op\)/);
});

test('composes multiple ops for one file atomically, deduplicates within an op, and falls back to path when target has no id', (t) => {
  const root = makeVault(t, {
    'assertions/main.md': '---\nid: a-main\n# comment before concepts\nconcepts:\n  - "[[concepts/billing]]"\n# comment before provenance\nprovenance:\n  source: s-1\n---\nMain body.\n',
    'assertions/noid.md': '---\nheadline: "No id claim"\n---\nBody without id.\n',
    'concepts/billing.md': CONCEPT_BILLING,
    'concepts/intake.md': CONCEPT_INTAKE,
    'concepts/legacy.md': CONCEPT_LEGACY,
  });

  const ops = [
    {
      assertion: 'assertions/main.md',
      addConcepts: ['concepts/intake.md', '[[concepts/intake]]'],
      removeConcepts: ['concepts/legacy.md'],
      addConnections: [
        { predicate: 'supersedes', target: 'assertions/noid.md' },
        { predicate: 'supersedes', target: '[[assertions/noid]]' },
      ],
    },
    {
      assertion: 'assertions/main.md',
      addConcepts: ['concepts/intake.md'],
      status: 'active',
      addConnections: [{ predicate: 'contradicts', target: 'assertions/noid.md' }],
    },
  ];

  const res = applyAssertions(root, ops, { apply: true });
  assert.equal(res.ok, true);
  assert.equal(res.totals.ops, 2);
  assert.equal(res.totals.changedOps, 2);
  assert.equal(res.totals.filesChanged, 1);
  assert.equal(res.totals.filesWritten, 1);
  assert.equal(res.totals.conceptsAdded, 1);
  assert.equal(res.totals.conceptsRemoved, 0);
  assert.equal(res.totals.connectionsAdded, 2);

  const after = readFileSync(join(root, 'assertions/main.md'), 'utf8');
  assert.ok(after.includes('# comment before concepts\nconcepts:\n  - "[[concepts/billing]]"\n  - "[[concepts/intake]]"\n# comment before provenance\nprovenance:\n  source: s-1\n'));
  const fm = readFrontmatter(after);
  assert.deepEqual(fm.connections, {
    supersedes: ['assertions/noid.md'],
    contradicts: ['assertions/noid.md'],
  });
  const settled = settledPairs([
    { path: 'assertions/main.md', kbId: 'a-main', frontmatterSupersedes: fm.connections.supersedes },
    { path: 'assertions/noid.md', kbId: null },
  ]);
  assert.equal(settled.has(pairId('assertions/main.md', 'assertions/noid.md')), true);

  // Rerun is a complete no-op.
  const rerun = applyAssertions(root, ops, { apply: true });
  assert.equal(rerun.totals.changedOps, 0);
  assert.equal(rerun.totals.filesWritten, 0);
  assert.equal(readFileSync(join(root, 'assertions/main.md'), 'utf8'), after);
});

test('fails closed on malformed source-ownership, duplicate frontmatter keys, multi-flat product leaks, and bad CLI flags', (t) => {
  const root = makeVault(t, {
    '.kb/config/vault.md': '---\nproducts: [alpha, beta]\n---\n',
    'assertions/alpha/a1.md': '---\nid: a-1\n---\nAlpha flat claim.\n',
    'concepts/beta/c1.md': '---\nid: c-1\n---\nBeta flat concept.\n',
    'assertions/dup.md': '---\nid: a-dup\nstatus: active\nstatus: open\n---\nDup.\n',
  });

  const flatLeak = applyAssertions(root, [
    { assertion: 'assertions/alpha/a1.md', addConcepts: ['concepts/beta/c1.md'] },
    { assertion: 'assertions/dup.md', status: 'archived' },
  ], { apply: true });
  assert.equal(flatLeak.ok, false);
  assert.ok(flatLeak.errors.some((e) => e.code === 'product_scope_leak'));
  assert.ok(flatLeak.errors.some((e) => e.code === 'duplicate_frontmatter_key'));

  mkdirSync(join(root, '.rhizome'), { recursive: true });
  writeFileSync(join(root, '.rhizome/source-ownership.yml'), 'not-valid-line\n');
  const badOwn = applyAssertions(root, [{ assertion: 'assertions/alpha/a1.md', status: 'active' }], { apply: true });
  assert.equal(badOwn.ok, false);
  assert.ok(badOwn.errors.some((e) => e.code === 'kb_source_ownership_invalid'));

  assert.throws(() => parseOpsText('{"assertion":"assertions/a.md"}\n{bad-json}', 'ops.jsonl'), /ops\.jsonl line 2/);

  const badFlag = spawnSync(process.execPath, [SCRIPT, 'apply', '--input', 'a.json', '--from-triage', 'b.json'], { cwd: root, encoding: 'utf8' });
  assert.equal(badFlag.status, 1);
  assert.match(badFlag.stderr, /pass exactly one of --input or --from-triage/);

  const badMinScore = spawnSync(process.execPath, [SCRIPT, 'apply', '--input', 'a.json', '--min-score', '0.8'], { cwd: root, encoding: 'utf8' });
  assert.equal(badMinScore.status, 1);
  assert.match(badMinScore.stderr, /--min-score is only valid with --from-triage/);
});

test('exported vocabularies match KB Assertion ontology contracts', () => {
  assert.ok(ALLOWED_STATUSES.includes('active'));
  assert.ok(ALLOWED_STATUSES.includes('superseded'));
  assert.ok(ALLOWED_STATUSES.includes('withdrawn'));
  assert.ok(ALLOWED_STATUSES.includes('retracted'));
  assert.deepEqual([...ALLOWED_CONNECTION_PREDICATES], [
    'supports',
    'refines',
    'depends-on',
    'contradicts',
    'supersedes',
    'resolves',
    'duplicate',
    'relates-to',
    'corroborated-by',
    'supported-by',
    'superseded-by',
    'resolved-by',
  ]);
});

test('S1: patching a connections flow map preserves untouched non-list entries and block-scalar targets', (t) => {
  const flowNote = [
    '---',
    'id: "a-flow"',
    'type: "assertion"',
    'connections: {supports: ["a-001"], custom: {why: retained}}',
    '---',
    '',
    'Flow map body.',
  ].join('\n');
  const blockScalarNote = [
    '---',
    'id: "a-blk"',
    'type: "assertion"',
    'connections:',
    '  supports: |-',
    '    a-001',
    '---',
    '',
    'Block scalar body.',
  ].join('\n');
  const root = makeVault(t, {
    'assertions/flow.md': flowNote,
    'assertions/blk.md': blockScalarNote,
    'assertions/t1.md': '---\nid: "a-001"\n---\nT1.\n',
    'assertions/t2.md': '---\nid: "a-002"\n---\nT2.\n',
    'assertions/t3.md': '---\nid: "a-003"\n---\nT3.\n',
  });

  const res = applyAssertions(root, [
    {
      assertion: 'assertions/flow.md',
      addConnections: [
        { predicate: 'refines', target: 'assertions/t2.md' },
        { predicate: 'supports', target: 'assertions/t3.md' },
      ],
    },
    {
      assertion: 'assertions/blk.md',
      addConnections: [{ predicate: 'supports', target: 'assertions/t2.md' }],
    },
  ], { apply: true });
  assert.equal(res.ok, true, JSON.stringify(res.errors));

  const flowAfter = readFileSync(join(root, 'assertions/flow.md'), 'utf8');
  assert.ok(flowAfter.includes('custom: {why: retained}'), `untouched flow entry lost:\n${flowAfter}`);
  const flowFm = readFrontmatter(flowAfter);
  assert.deepEqual(flowFm.connections, {
    supports: ['a-001', 'a-003'],
    custom: { why: 'retained' },
    refines: ['a-002'],
  });

  const blkAfter = readFileSync(join(root, 'assertions/blk.md'), 'utf8');
  const blkFm = readFrontmatter(blkAfter);
  assert.deepEqual(blkFm.connections, { supports: ['a-001', 'a-002'] });

  // Multi-line block-scalar list items in concepts remove cleanly without leaving orphan lines.
  const blkConceptNote = '---\nid: "a-bc"\nconcepts:\n  - |-\n    [Billing](../concepts/billing.md)\n  - "[[concepts/intake]]"\n---\nBody.\n';
  writeFileSync(join(root, 'assertions/blk-concept.md'), blkConceptNote);
  mkdirSync(join(root, 'concepts'), { recursive: true });
  writeFileSync(join(root, 'concepts/billing.md'), CONCEPT_BILLING);
  writeFileSync(join(root, 'concepts/intake.md'), CONCEPT_INTAKE);
  const bcRes = applyAssertions(root, [{ assertion: 'assertions/blk-concept.md', removeConcepts: ['concepts/billing.md'] }], { apply: true });
  assert.equal(bcRes.ok, true, JSON.stringify(bcRes.errors));
  assert.deepEqual(readFrontmatter(readFileSync(join(root, 'assertions/blk-concept.md'), 'utf8')).concepts, ['[[concepts/intake]]']);

  // Duplicate keys inside a flow-map connections value are rejected.
  writeFileSync(join(root, 'assertions/dup-flow.md'), '---\nid: "a-df"\nconnections: {supports: ["a-001"], supports: ["a-002"]}\n---\nBody.\n');
  const dupFlow = applyAssertions(root, [{ assertion: 'assertions/dup-flow.md', addConnections: [{ predicate: 'refines', target: 'assertions/t3.md' }] }]);
  assert.equal(dupFlow.ok, false);
  assert.ok(dupFlow.errors.some((e) => e.code === 'duplicate_connection_key'), JSON.stringify(dupFlow.errors));

  // Post-patch verification refuses to write when patched YAML cannot round-trip cleanly (e.g. indented root mapping).
  const indented = '---\n  id: "a-ind"\n  status: "active"\n---\nIndented root.\n';
  writeFileSync(join(root, 'assertions/indented.md'), indented);
  const badPatch = applyAssertions(root, [{ assertion: 'assertions/indented.md', status: 'resolved' }], { apply: true });
  assert.equal(badPatch.ok, false);
  assert.ok(badPatch.errors.some((e) => e.code === 'roundtrip_parse_failed' || e.code === 'roundtrip_verification_failed'), JSON.stringify(badPatch.errors));
  assert.equal(readFileSync(join(root, 'assertions/indented.md'), 'utf8'), indented);
});

test('S2: concepts match by resolved authored link target and refuse ambiguous removals', (t) => {
  const root = makeVault(t, {
    'assertions/bare-id.md': '---\nid: "a-bare"\nconcepts:\n  - "cpt-billing"\n---\nBare id.\n',
    'assertions/md-link.md': '---\nid: "a-md"\nconcepts:\n  - "[Billing](../concepts/billing.md)"\n  - "[Intake](concepts/intake.md#overview)"\n---\nMd links.\n',
    'assertions/ambig.md': '---\nid: "a-ambig"\nconcepts:\n  - "[[billing]]"\n---\nAmbiguous.\n',
    'concepts/billing.md': CONCEPT_BILLING,
    'concepts/intake.md': CONCEPT_INTAKE,
  });

  // 1. Bare Concept id is not an authored link: addConcepts must still add a real wikilink.
  const bareRes = applyAssertions(root, [
    { assertion: 'assertions/bare-id.md', addConcepts: ['concepts/billing.md'] },
  ], { apply: true });
  assert.equal(bareRes.ok, true);
  assert.equal(bareRes.totals.conceptsAdded, 1);
  assert.deepEqual(readFrontmatter(readFileSync(join(root, 'assertions/bare-id.md'), 'utf8')).concepts, [
    'cpt-billing',
    '[[concepts/billing]]',
  ]);

  // 2. Relative Markdown link counts as already linked on addConcepts and is removed by removeConcepts.
  const mdNoop = applyAssertions(root, [
    { assertion: 'assertions/md-link.md', addConcepts: ['concepts/billing.md'] },
  ], { apply: true });
  assert.equal(mdNoop.ok, true);
  assert.equal(mdNoop.totals.conceptsAdded, 0);

  const mdRemove = applyAssertions(root, [
    { assertion: 'assertions/md-link.md', removeConcepts: ['concepts/billing.md', 'concepts/intake.md'] },
  ], { apply: true });
  assert.equal(mdRemove.ok, true);
  assert.equal(mdRemove.totals.conceptsRemoved, 2);
  assert.deepEqual(readFrontmatter(readFileSync(join(root, 'assertions/md-link.md'), 'utf8')).concepts, []);

  // 3. Introduce a second billing.md so [[billing]] is ambiguous: removeConcepts must refuse.
  mkdirSync(join(root, 'products/alpha/concepts'), { recursive: true });
  writeFileSync(join(root, 'products/alpha/concepts/billing.md'), '---\nid: "cpt-alpha-billing"\ntype: "concept"\n---\nAlpha billing.\n');
  const ambigBefore = readFileSync(join(root, 'assertions/ambig.md'), 'utf8');
  const ambigRem = applyAssertions(root, [
    { assertion: 'assertions/ambig.md', removeConcepts: ['concepts/billing.md'] },
  ], { apply: true });
  assert.equal(ambigRem.ok, false);
  assert.ok(ambigRem.errors.some((e) => e.code === 'ambiguous_concept_removal'), JSON.stringify(ambigRem.errors));
  assert.equal(readFileSync(join(root, 'assertions/ambig.md'), 'utf8'), ambigBefore);

  // Ambiguous [[billing]] does not resolve in the index, so addConcepts adds an explicit path link.
  const ambigAdd = applyAssertions(root, [
    { assertion: 'assertions/ambig.md', addConcepts: ['concepts/billing.md'] },
  ], { apply: true });
  assert.equal(ambigAdd.ok, true);
  assert.deepEqual(readFrontmatter(readFileSync(join(root, 'assertions/ambig.md'), 'utf8')).concepts, [
    '[[billing]]',
    '[[concepts/billing]]',
  ]);
});

test('a Markdown concept link with parentheses in its path is matched and removed', (t) => {
  const root = makeVault(t, {
    'assertions/p.md': [
      '---',
      'id: "a-p"',
      'concepts:',
      '  - "[Billing](../concepts/billing(v2).md)"',
      '  - "[Unbalanced Open](<../concepts/billing(v2.md>)"',
      '  - "[Unbalanced Close](<../concepts/billing)v2.md>)"',
      '---',
      'Parens.',
      '',
    ].join('\n'),
    'concepts/billing(v2).md': '---\nid: "cpt-v2"\ntype: "concept"\n---\nBilling v2.\n',
    'concepts/billing(v2.md': '---\nid: "cpt-open"\ntype: "concept"\n---\nOpen paren.\n',
    'concepts/billing)v2.md': '---\nid: "cpt-close"\ntype: "concept"\n---\nClose paren.\n',
  });
  const add = applyAssertions(root, [{
    assertion: 'assertions/p.md',
    addConcepts: ['concepts/billing(v2).md', 'concepts/billing(v2.md', 'concepts/billing)v2.md'],
  }], { apply: true });
  assert.equal(add.ok, true, JSON.stringify(add.errors));
  assert.equal(add.totals.conceptsAdded, 0);
  const rem = applyAssertions(root, [{
    assertion: 'assertions/p.md',
    removeConcepts: ['concepts/billing(v2).md', 'concepts/billing(v2.md', 'concepts/billing)v2.md'],
  }], { apply: true });
  assert.equal(rem.ok, true, JSON.stringify(rem.errors));
  assert.equal(rem.totals.conceptsRemoved, 3);
  assert.deepEqual(readFrontmatter(readFileSync(join(root, 'assertions/p.md'), 'utf8')).concepts, []);
});

test('S2: a wikilink naming a Concept alias resolves to that Concept', (t) => {
  const root = makeVault(t, {
    'assertions/alias.md': '---\nid: "a-alias"\nconcepts:\n  - "[[Invoicing]]"\n---\nAlias link.\n',
    'concepts/billing.md': '---\nid: "cpt-billing"\ntype: "concept"\naliases: [Invoicing]\n---\nBilling.\n',
  });
  const add = applyAssertions(root, [{ assertion: 'assertions/alias.md', addConcepts: ['concepts/billing.md'] }], { apply: true });
  assert.equal(add.ok, true);
  assert.equal(add.totals.conceptsAdded, 0, 'alias link already names Billing');
  const rem = applyAssertions(root, [{ assertion: 'assertions/alias.md', removeConcepts: ['concepts/billing.md'] }], { apply: true });
  assert.equal(rem.ok, true);
  assert.equal(rem.totals.conceptsRemoved, 1);
  assert.deepEqual(readFrontmatter(readFileSync(join(root, 'assertions/alias.md'), 'utf8')).concepts, []);

  // An alias equal to the filename, or another note's alias, never makes a filename match ambiguous.
  writeFileSync(join(root, 'concepts/billing.md'), '---\nid: "cpt-billing"\ntype: "concept"\naliases: [Billing]\n---\nBilling.\n');
  writeFileSync(join(root, 'concepts/ledger.md'), '---\nid: "cpt-ledger"\ntype: "concept"\naliases: [billing]\n---\nLedger.\n');
  writeFileSync(join(root, 'assertions/stem.md'), '---\nid: "a-stem"\nconcepts:\n  - "[[Billing]]"\n---\nStem link.\n');
  const stemAdd = applyAssertions(root, [{ assertion: 'assertions/stem.md', addConcepts: ['concepts/billing.md'] }], { apply: true });
  assert.equal(stemAdd.ok, true);
  assert.equal(stemAdd.totals.conceptsAdded, 0);
  const stemRem = applyAssertions(root, [{ assertion: 'assertions/stem.md', removeConcepts: ['concepts/billing.md'] }], { apply: true });
  assert.equal(stemRem.ok, true, JSON.stringify(stemRem.errors));
  assert.equal(stemRem.totals.conceptsRemoved, 1);

  // An uppercase .MD filename is still a filename match, so another note's alias cannot claim the link.
  const upper = makeVault(t, {
    'concepts/Billing.MD': '---\nid: "cpt-upper"\ntype: "concept"\naliases: [Billing]\n---\nBilling.\n',
    'concepts/legacy/billing.md': '---\nid: "cpt-legacy"\ntype: "concept"\n---\nLegacy.\n',
    'assertions/u.md': '---\nid: "a-u"\nconcepts:\n  - "[[Billing]]"\n---\nUpper.\n',
  });
  const before = readFileSync(join(upper, 'assertions/u.md'), 'utf8');
  const upperRem = applyAssertions(upper, [{ assertion: 'assertions/u.md', removeConcepts: ['concepts/legacy/billing.md'] }], { apply: true });
  assert.notEqual(upperRem.ok && upperRem.totals.conceptsRemoved === 1, true, 'must not delete a link that names a different Concept');
  assert.equal(readFileSync(join(upper, 'assertions/u.md'), 'utf8'), before);

  // A bare `.md` file inside a folder named like the Concept is not a filename match.
  const dot = makeVault(t, {
    'concepts/Billing.md': '---\nid: "cpt-billing"\ntype: "concept"\n---\nBilling.\n',
    'concepts/billing/.md': '---\nid: "cpt-dot"\ntype: "concept"\n---\nDot.\n',
    'assertions/d.md': '---\nid: "a-d"\nconcepts:\n  - "[[billing]]"\n---\nDot.\n',
  });
  const dotBefore = readFileSync(join(dot, 'assertions/d.md'), 'utf8');
  const dotRem = applyAssertions(dot, [{ assertion: 'assertions/d.md', removeConcepts: ['concepts/billing/.md'] }], { apply: true });
  assert.notEqual(dotRem.ok && dotRem.totals.conceptsRemoved === 1, true, 'must not delete a link that names a different Concept');
  assert.equal(readFileSync(join(dot, 'assertions/d.md'), 'utf8'), dotBefore);
});

test('S3: duplicate predicate is accepted and written to frontmatter connections', (t) => {
  const root = makeVault(t, {
    'assertions/a.md': '---\nid: "a-1"\ntype: "assertion"\n---\nClaim A.\n',
    'assertions/b.md': '---\nid: "a-2"\ntype: "assertion"\n---\nClaim B.\n',
  });

  const res = applyAssertions(root, [
    { assertion: 'assertions/b.md', addConnections: [{ predicate: 'duplicate', target: 'assertions/a.md' }] },
  ], { apply: true });
  assert.equal(res.ok, true, JSON.stringify(res.errors));
  const fm = readFrontmatter(readFileSync(join(root, 'assertions/b.md'), 'utf8'));
  assert.deepEqual(fm.connections, { duplicate: ['a-1'] });
  const settled = settledPairs([
    { path: 'assertions/a.md', kbId: 'a-1' },
    { path: 'assertions/b.md', kbId: 'a-2', frontmatterDuplicate: fm.connections.duplicate },
  ]);
  assert.equal(settled.has(pairId('assertions/a.md', 'assertions/b.md')), true);
});

test('S4: canonicalizes equivalent paths up front and groups ops into one file write', (t) => {
  const root = makeVault(t, {
    'assertions/a.md': '---\nid: "a-1"\nstatus: "active"\n---\nClaim A.\n',
    'concepts/billing.md': CONCEPT_BILLING,
    'concepts/intake.md': CONCEPT_INTAKE,
  });

  const res = applyAssertions(root, [
    { assertion: 'assertions/a.md', addConcepts: ['concepts/billing.md'] },
    { assertion: 'assertions/./a.md', addConcepts: ['concepts/./intake.md'], status: 'resolved' },
  ], { apply: true });
  assert.equal(res.ok, true, JSON.stringify(res.errors));
  assert.equal(res.totals.filesChanged, 1);
  assert.equal(res.totals.filesWritten, 1);
  assert.equal(res.files.length, 1);
  const fm = readFrontmatter(readFileSync(join(root, 'assertions/a.md'), 'utf8'));
  assert.equal(fm.status, 'resolved');
  assert.deepEqual(fm.concepts, ['[[concepts/billing]]', '[[concepts/intake]]']);

  const conflict = applyAssertions(root, [
    { assertion: 'assertions/a.md', status: 'active' },
    { assertion: 'assertions/./a.md', status: 'archived' },
  ]);
  assert.equal(conflict.ok, false);
  assert.ok(conflict.errors.some((e) => e.code === 'conflicting_status'));

  const selfConn = applyAssertions(root, [
    { assertion: 'assertions/a.md', addConnections: [{ predicate: 'relates-to', target: 'assertions/./a.md' }] },
  ]);
  assert.equal(selfConn.ok, false);
  assert.ok(selfConn.errors.some((e) => e.code === 'self_connection'));
});

test('S5: opsFromTriageReport requires unscreened === false and validates jev scores in [0, 1] before thresholding', () => {
  assert.throws(
    () => opsFromTriageReport({ command: 'unfiled', stageA: { proposals: [] } }),
    /unscreened/,
  );
  assert.throws(
    () => opsFromTriageReport({ command: 'unfiled', unscreened: null, stageA: { proposals: [] } }),
    /unscreened/,
  );
  assert.throws(
    () => opsFromTriageReport({
      command: 'unfiled',
      unscreened: false,
      stageA: { proposals: [{ assertion: 'assertions/a.md', primary: { concept: 'concepts/billing.md', jev: 1.5 }, also: [] }] },
    }),
    /\[0,\s*1\]|between 0 and 1/i,
  );
  assert.throws(
    () => opsFromTriageReport({
      command: 'unfiled',
      unscreened: false,
      stageA: { proposals: [{ assertion: 'assertions/a.md', primary: { concept: 'concepts/billing.md', jev: -0.1 }, also: [] }] },
    }, { minScore: 0.8 }),
    /\[0,\s*1\]|between 0 and 1/i,
  );
});

test('S6: refuses concurrent edits or new source ownership before rename and preserves file mode', (t) => {
  const initialA = '---\nid: "a-1"\nstatus: "active"\n---\nMode test A.\n';
  const initialB = '---\nid: "a-2"\nstatus: "active"\n---\nMode test B.\n';
  const root = makeVault(t, {
    'assertions/a.md': initialA,
    'assertions/b.md': initialB,
  });
  const fileA = join(root, 'assertions/a.md');
  const fileB = join(root, 'assertions/b.md');

  // 1. Concurrent modification between plan and publish is refused without touching either file or leaving .tmp files.
  const plan1 = planAssertions(root, [
    { assertion: 'assertions/a.md', status: 'archived' },
    { assertion: 'assertions/b.md', status: 'resolved' },
  ]);
  assert.equal(plan1.ok, true);
  const editorSave = '---\nid: "a-2"\nstatus: "active"\n---\nEdited by human.\n';
  writeFileSync(fileB, editorSave);
  const race = writePlannedAssertions(plan1);
  assert.equal(race.ok, false);
  assert.equal(race.totals.filesWritten, 0);
  assert.ok(race.errors.some((e) => e.code === 'concurrent_modification'), JSON.stringify(race.errors));
  assert.equal(readFileSync(fileA, 'utf8'), initialA);
  assert.equal(readFileSync(fileB, 'utf8'), editorSave);
  assert.deepEqual(readdirSync(join(root, 'assertions')).filter((f) => f.endsWith('.tmp')), []);

  // 2. Source ownership added between plan and publish is refused before rename.
  const plan2 = planAssertions(root, [{ assertion: 'assertions/a.md', status: 'archived' }]);
  assert.equal(plan2.ok, true);
  mkdirSync(join(root, '.rhizome'), { recursive: true });
  writeFileSync(join(root, '.rhizome/source-ownership.yml'), 'sources:\n  - owner: sync\n    reason: locked\n    paths:\n      - "assertions/a.md"\n');
  const ownRace = writePlannedAssertions(plan2);
  assert.equal(ownRace.ok, false);
  assert.equal(ownRace.totals.filesWritten, 0);
  assert.ok(ownRace.errors.some((e) => e.code === 'kb_source_owned'), JSON.stringify(ownRace.errors));
  assert.equal(readFileSync(fileA, 'utf8'), initialA);
  rmSync(join(root, '.rhizome/source-ownership.yml'));

  // 3. Preserves exact POSIX file modes (including 0o600 and umask-sensitive 0o660) on atomic apply.
  if (process.platform !== 'win32') {
    chmodSync(fileA, 0o600);
    chmodSync(fileB, 0o660);
    const res = applyAssertions(root, [
      { assertion: 'assertions/a.md', status: 'archived' },
      { assertion: 'assertions/b.md', status: 'resolved' },
    ], { apply: true });
    assert.equal(res.ok, true, JSON.stringify(res.errors));
    assert.equal(statSync(fileA).mode & 0o777, 0o600);
    assert.equal(statSync(fileB).mode & 0o777, 0o660);
  }
});

test('S7: applies multiple ops via one desired state per file, preserving block sequence format when replacing all concepts', (t) => {
  const root = makeVault(t, {
    'assertions/a.md': '---\nid: "a-1"\nconcepts:\n  - "[[concepts/legacy]]"\n---\nBody.\n',
    'concepts/legacy.md': CONCEPT_LEGACY,
    'concepts/billing.md': CONCEPT_BILLING,
  });
  const ops = [
    { assertion: 'assertions/a.md', removeConcepts: ['concepts/legacy.md'] },
    { assertion: 'assertions/a.md', addConcepts: ['concepts/billing.md'] },
  ];
  const dry = applyAssertions(root, ops);
  assert.equal(dry.ok, true);
  assert.deepEqual(dry.files[0].changes, ['-concept [[concepts/legacy]]', '+concept [[concepts/billing]]']);

  const applied = applyAssertions(root, ops, { apply: true });
  assert.equal(applied.ok, true);
  const after = readFileSync(join(root, 'assertions/a.md'), 'utf8');
  assert.equal(after, '---\nid: "a-1"\nconcepts:\n  - "[[concepts/billing]]"\n---\nBody.\n');
});

test('S8: rejects frontmatter with mixed line endings', (t) => {
  const mixed = '---\r\nid: "a-1"\nstatus: "active"\n---\r\nBody.\n';
  const root = makeVault(t, { 'assertions/mixed.md': mixed });
  const res = applyAssertions(root, [{ assertion: 'assertions/mixed.md', status: 'resolved' }], { apply: true });
  assert.equal(res.ok, false);
  assert.ok(res.errors.some((e) => e.code === 'mixed_line_endings'), JSON.stringify(res.errors));
  assert.equal(readFileSync(join(root, 'assertions/mixed.md'), 'utf8'), mixed);
});
