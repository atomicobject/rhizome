import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import {
  mkdirSync,
  mkdtempSync,
  readFileSync,
  realpathSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import {
  computePassageCitation,
  computeQuoteHash,
  parseFrontmatterProducts,
  verifyVaultQuotes,
} from '../../templates/starters/kb/module/scripts/verify-quotes.mjs';

const verifyQuotesScript = fileURLToPath(
  new URL('../../templates/starters/kb/module/scripts/verify-quotes.mjs', import.meta.url),
);
const bookingFixture = fileURLToPath(new URL('../../../../../../testdata/ao-kb/booking', import.meta.url));

function makeTempVault(t, prefix = 'ao-verify-quotes-') {
  const root = realpathSync(mkdtempSync(join(tmpdir(), prefix)));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  return root;
}

test('golden AO SHA-256 quote_hash parity against testdata/ao-kb/booking fixture', async () => {
  const report = await verifyVaultQuotes(bookingFixture);

  assert.equal(report.mismatched, 0, 'booking fixture must have zero mismatched quote hashes');
  assert.ok(report.verified >= 15, `expected at least 15 verified booking assertions, got ${report.verified}`);
  assert.equal(
    report.checked,
    report.verified + report.mismatched + report.unresolved + report.unverified,
    'checked must equal sum of all four statuses',
  );

  // Check exact AO-generated hashes for key assertions including multi-file & body fallback
  const byFile = new Map(report.results.map((r) => [r.file, r]));

  const selfBook = byFile.get('assertions/clinic-patient-books-own-slot.md');
  assert.equal(selfBook?.status, 'verified');
  assert.equal(
    selfBook?.actualHash,
    'sha256:824ae1b326c7d0a61003a33fcb3760d55ce21159f335856687c112ea65bc9dbc',
  );

  const referralMultiFile = byFile.get('assertions/referral-file-selection.md');
  assert.equal(referralMultiFile?.status, 'verified');
  assert.equal(
    referralMultiFile?.actualHash,
    'sha256:5f7c8b6d346b086664ce25d8050de81e40ea56cd4411a4ccd8a58510e5edb634',
  );

  const fallbackBody = byFile.get('assertions/source-note-fallback.md');
  assert.equal(fallbackBody?.status, 'verified');
  assert.equal(
    fallbackBody?.actualHash,
    'sha256:1c4b0eef1d91d1eb166c6f9c94d73140726db7e5057fc09e30a7c35d5312e250',
  );

  // Known bad/unsupported locators in booking fixture report unresolved, not mismatch
  assert.equal(byFile.get('assertions/malformed-passage-locator.md')?.status, 'unresolved');
  assert.equal(byFile.get('assertions/unresolved-passage-range.md')?.status, 'unresolved');
  assert.equal(byFile.get('assertions/timestamp-arrival-buffer.md')?.status, 'unresolved');
});

test('verifies both Markdown assertions and YAML KbClaims including mismatch, unverified, and strict exit', async (t) => {
  const root = makeTempVault(t);
  mkdirSync(join(root, 'sources/_raw/specs'), { recursive: true });
  mkdirSync(join(root, 'assertions'), { recursive: true });
  mkdirSync(join(root, 'model'), { recursive: true });

  const sqlText = [
    '-- Account ledger schema',
    'CREATE TABLE accounts (',
    '  id BIGINT PRIMARY KEY,',
    '  balance_cents BIGINT NOT NULL CHECK (balance_cents >= 0)',
    ');',
  ].join('\n');
  writeFileSync(join(root, 'sources/_raw/specs/ledger.sql'), `${sqlText}\n`);
  writeFileSync(
    join(root, 'sources/ledger-schema.md'),
    [
      '---',
      'id: "s-ledger-sql"',
      'name: "Ledger SQL Schema"',
      'path: "sources/_raw/specs/ledger.sql"',
      'locator_scheme: "line"',
      '---',
      '',
      '# Ledger SQL Schema',
      '',
    ].join('\n'),
  );

  const expectedBalanceHash = computeQuoteHash(
    '  id BIGINT PRIMARY KEY,\n  balance_cents BIGINT NOT NULL CHECK (balance_cents >= 0)',
  );

  // Markdown assertion with valid hash
  writeFileSync(
    join(root, 'assertions/non-negative-balance.md'),
    [
      '---',
      'id: "a-balance-01"',
      'headline: "Account balance is non-negative"',
      'provenance:',
      '  source: "s-ledger-sql"',
      '  locator: "L3-L4"',
      `  quote_hash: "${expectedBalanceHash}"`,
      '---',
      '',
      'Balance cannot go below zero.',
      '',
    ].join('\n'),
  );

  // YAML model claims: 1 verified, 1 mismatch, 1 unverified (no hash), 1 unresolved
  writeFileSync(
    join(root, 'model/ledger.yaml'),
    [
      'claims:',
      '  - id: cl-verified',
      '    kind: assertion',
      '    headline: "Verified SQL claim"',
      '    provenance:',
      '      source: s-ledger-sql',
      '      locator: L3-L4',
      `      quote_hash: "${expectedBalanceHash}"`,
      '  - id: cl-mismatch',
      '    kind: assertion',
      '    headline: "Stale hash claim"',
      '    provenance:',
      '      source: s-ledger-sql',
      '      locator: L3-L4',
      '      quote_hash: "sha256:0000000000000000000000000000000000000000000000000000000000000000"',
      '  - id: cl-unverified',
      '    kind: assertion',
      '    headline: "No hash yet"',
      '    provenance:',
      '      source: s-ledger-sql',
      '      locator: L1-L2',
      '  - id: cl-unresolved',
      '    kind: assertion',
      '    headline: "Missing source"',
      '    provenance:',
      '      source: s-does-not-exist',
      '      locator: L1-L2',
      '      quote_hash: "sha256:deadbeef"',
      '',
    ].join('\n'),
  );

  const report = await verifyVaultQuotes(root);
  assert.equal(report.checked, 5);
  assert.equal(report.verified, 2);
  assert.equal(report.mismatched, 1);
  assert.equal(report.unverified, 1);
  assert.equal(report.unresolved, 1);

  const byId = new Map(report.results.map((r) => [r.id, r]));
  assert.equal(byId.get('a-balance-01')?.status, 'verified');
  assert.equal(byId.get('cl-verified')?.status, 'verified');
  assert.equal(byId.get('cl-mismatch')?.status, 'mismatch');
  assert.equal(byId.get('cl-mismatch')?.actualHash, expectedBalanceHash);
  assert.equal(byId.get('cl-unverified')?.status, 'unverified');
  assert.equal(byId.get('cl-unresolved')?.status, 'unresolved');

  // Default CLI mode exits 0 even when mismatched > 0
  const nonStrictOut = execFileSync(process.execPath, [verifyQuotesScript, '--root', root], {
    encoding: 'utf8',
  });
  const parsedNonStrict = JSON.parse(nonStrictOut);
  assert.equal(parsedNonStrict.mismatched, 1);

  // --strict mode exits non-zero when mismatched > 0
  assert.throws(
    () =>
      execFileSync(process.execPath, [verifyQuotesScript, '--root', root, '--strict'], {
        encoding: 'utf8',
        stdio: 'pipe',
      }),
    (err) => err.status === 1 && JSON.parse(err.stdout).mismatched === 1,
  );
});

test('computes passage citations across .sql, .tla, .json, and .csv raw evidence files', async (t) => {
  const root = makeTempVault(t);
  mkdirSync(join(root, 'sources/_raw/evidence'), { recursive: true });

  const files = {
    'sources/_raw/evidence/schema.sql': 'CREATE TABLE orders (\n  order_id UUID PRIMARY KEY\n);\n',
    'sources/_raw/evidence/protocol.tla': '---- MODULE Checkout ----\nInvariant == balance >= 0\n====\n',
    'sources/_raw/evidence/eval.json': '{\n  "metric": "precision",\n  "score": 0.98\n}\n',
    'sources/_raw/evidence/migration.csv': 'src_col,dst_col\ncust_id,account_id\n',
  };
  for (const [rel, content] of Object.entries(files)) {
    writeFileSync(join(root, rel), content);
  }

  for (const [rel, content] of Object.entries(files)) {
    const line2 = content.split('\n')[1];
    const citation = await computePassageCitation(root, { source: rel, locator: 'L2-L2' });
    assert.equal(citation.ok, true, `${rel} should resolve`);
    assert.equal(citation.path, rel);
    assert.equal(citation.startLine, 2);
    assert.equal(citation.endLine, 2);
    assert.equal(citation.excerpt, line2);
    assert.equal(citation.quote_hash, computeQuoteHash(line2));
  }

  // CLI --compute mode + stdin JSON action mode
  const cliOut = execFileSync(
    process.execPath,
    [
      verifyQuotesScript,
      '--root',
      root,
      '--compute',
      '--source',
      'sources/_raw/evidence/protocol.tla',
      '--locator',
      'L2-L2',
    ],
    { encoding: 'utf8' },
  );
  const parsed = JSON.parse(cliOut);
  assert.equal(parsed.excerpt, 'Invariant == balance >= 0');
  assert.equal(parsed.quote_hash, computeQuoteHash('Invariant == balance >= 0'));

  const stdinOut = execFileSync(process.execPath, [verifyQuotesScript, '--root', root], {
    input: JSON.stringify({
      compute: true,
      source: 'sources/_raw/evidence/migration.csv',
      locator: 'L2-L2',
    }),
    encoding: 'utf8',
  });
  const parsedStdin = JSON.parse(stdinOut);
  assert.equal(parsedStdin.excerpt, 'cust_id,account_id');
  assert.equal(parsedStdin.quote_hash, computeQuoteHash('cust_id,account_id'));
});

test('refuses symlinks and enforces selected-product scope for products/<slug>/sources/_raw/', async (t) => {
  const root = makeTempVault(t);
  const outside = makeTempVault(t, 'ao-outside-secret-');
  writeFileSync(join(outside, 'secret.txt'), 'TOP SECRET OUTSIDE VAULT\n');

  mkdirSync(join(root, 'sources/_raw'), { recursive: true });
  mkdirSync(join(root, 'products/alpha/sources/_raw'), { recursive: true });
  mkdirSync(join(root, 'products/beta/sources/_raw'), { recursive: true });

  writeFileSync(join(root, 'sources/_raw/legit.txt'), 'Legit vault text\n');
  symlinkSync(join(outside, 'secret.txt'), join(root, 'sources/_raw/escape.txt'));
  symlinkSync(join(root, 'sources/_raw/legit.txt'), join(root, 'sources/_raw/alias.txt'));

  writeFileSync(join(root, 'products/alpha/sources/_raw/spec.txt'), 'Alpha specification line\n');
  writeFileSync(join(root, 'products/beta/sources/_raw/spec.txt'), 'Beta specification line\n');

  // Symlink escaping vault is refused
  await assert.rejects(
    () => computePassageCitation(root, { source: 'sources/_raw/escape.txt', locator: 'L1-L1' }),
    /symlink|outside/i,
  );

  // Intra-vault symlink is also refused (matches read-evidence.mjs)
  await assert.rejects(
    () => computePassageCitation(root, { source: 'sources/_raw/alias.txt', locator: 'L1-L1' }),
    /symlink/i,
  );

  // Selected product (alpha) raw evidence succeeds
  const alphaCitation = await computePassageCitation(root, {
    source: 'products/alpha/sources/_raw/spec.txt',
    locator: 'L1-L1',
    product: 'alpha',
  });
  assert.equal(alphaCitation.ok, true);
  assert.equal(alphaCitation.excerpt, 'Alpha specification line');

  // Unselected product (beta) raw evidence is refused
  await assert.rejects(
    () =>
      computePassageCitation(root, {
        source: 'products/beta/sources/_raw/spec.txt',
        locator: 'L1-L1',
        product: 'alpha',
      }),
    /outside selected product/i,
  );
});

test('S6: enforces product scope on explicit Markdown source paths (products/<slug>, owned folders, and tagged frontmatter)', async (t) => {
  const root = makeTempVault(t, 'ao-verify-quotes-s6-');
  mkdirSync(join(root, 'products/alpha/sources'), { recursive: true });
  mkdirSync(join(root, 'products/beta/sources'), { recursive: true });
  mkdirSync(join(root, 'sources/beta'), { recursive: true });
  mkdirSync(join(root, '.kb/config'), { recursive: true });

  writeFileSync(join(root, '.kb/config/vault.md'), '---\nproducts: [alpha, beta]\n---\n');
  writeFileSync(
    join(root, 'products/alpha/sources/allowed.md'),
    '---\nid: "s-alpha-allowed"\n---\nAlpha body line 1.\n',
  );
  writeFileSync(
    join(root, 'products/beta/sources/secret.md'),
    '---\nid: "s-beta-secret"\n---\nBeta confidential line 1.\n',
  );
  writeFileSync(
    join(root, 'sources/beta/multi-flat-secret.md'),
    '---\nid: "s-beta-flat"\n---\nBeta multi-flat confidential line 1.\n',
  );
  writeFileSync(
    join(root, 'sources/tagged-beta.md'),
    '---\nid: "s-beta-tagged"\nproducts: [beta]\n---\nBeta tagged confidential line 1.\n',
  );

  // Alpha's own explicit Markdown source path succeeds
  const okAlpha = await computePassageCitation(root, {
    source: 'products/alpha/sources/allowed.md',
    locator: 'L1-L1',
    product: 'alpha',
  });
  assert.equal(okAlpha.ok, true);
  assert.equal(okAlpha.excerpt, 'Alpha body line 1.');

  // Beta's explicit Markdown source path under products/beta/ is refused
  await assert.rejects(
    () =>
      computePassageCitation(root, {
        source: 'products/beta/sources/secret.md',
        locator: 'L1-L1',
        product: 'alpha',
      }),
    /outside selected product/i,
  );

  // Beta's explicit Markdown source path under multi-flat sources/beta/ is refused
  await assert.rejects(
    () =>
      computePassageCitation(root, {
        source: 'sources/beta/multi-flat-secret.md',
        locator: 'L1-L1',
        product: 'alpha',
      }),
    /outside selected product/i,
  );

  // Account-level Markdown source tagged products: [beta] is refused when Alpha is selected
  await assert.rejects(
    () =>
      computePassageCitation(root, {
        source: 'sources/tagged-beta.md',
        locator: 'L1-L1',
        product: 'alpha',
      }),
    /outside selected product/i,
  );
});

test('S6 regression: Alpha Source listing an attached Markdown file with frontmatter products: ["beta"] is refused', async (t) => {
  const root = makeTempVault(t, 'ao-verify-quotes-s6-attach-');
  mkdirSync(join(root, 'products/alpha/sources'), { recursive: true });
  mkdirSync(join(root, 'sources/_raw'), { recursive: true });
  mkdirSync(join(root, 'docs'), { recursive: true });
  mkdirSync(join(root, '.kb/config'), { recursive: true });

  writeFileSync(join(root, '.kb/config/vault.md'), '---\nproducts: [alpha, beta]\n---\n');

  // Attached Markdown file outside sources/_raw/ whose frontmatter declares products: ["beta"]
  writeFileSync(
    join(root, 'docs/beta-attachment.md'),
    '---\nid: "doc-beta"\nproducts:\n  - "beta"\n---\nBeta secret attachment line.\n',
  );
  // Raw Markdown attachment also declaring products: ["beta"]
  writeFileSync(
    join(root, 'sources/_raw/beta-raw.md'),
    '---\nproducts: ["beta"]\n---\nBeta raw markdown secret.\n',
  );
  writeFileSync(join(root, 'sources/_raw/alpha-ok.txt'), 'Allowed shared raw line.\n');

  // Alpha Source pointing directly to the Beta-tagged Markdown attachment
  writeFileSync(
    join(root, 'products/alpha/sources/alpha-with-beta-md.md'),
    [
      '---',
      'id: "s-alpha-beta-attach"',
      'path: "docs/beta-attachment.md"',
      'locator_scheme: "line"',
      '---',
      '# Alpha Source',
      'Fallback body that must not mask blocked attachment.',
      '',
    ].join('\n'),
  );

  // Alpha Source with multiple attachments (one allowed, one Beta-tagged Markdown)
  writeFileSync(
    join(root, 'products/alpha/sources/alpha-multi-attach.md'),
    [
      '---',
      'id: "s-alpha-multi"',
      'path:',
      '  - "sources/_raw/alpha-ok.txt"',
      '  - "docs/beta-attachment.md"',
      'locator_scheme: "line"',
      '---',
      '# Alpha Multi Source',
      '',
    ].join('\n'),
  );

  // Single Beta-tagged Markdown attachment is refused for Alpha
  await assert.rejects(
    () =>
      computePassageCitation(root, {
        source: 's-alpha-beta-attach',
        locator: 'L1-L1',
        product: 'alpha',
      }),
    /outside selected product/i,
  );

  // Direct sources/_raw/ Markdown file tagged products: ["beta"] is also refused for Alpha
  await assert.rejects(
    () =>
      computePassageCitation(root, {
        source: 'sources/_raw/beta-raw.md',
        locator: 'L1-L1',
        product: 'alpha',
      }),
    /outside selected product/i,
  );

  // Multi-attachment Alpha Source refuses the Beta-tagged attachment while still allowing the in-scope attachment
  await assert.rejects(
    () =>
      computePassageCitation(root, {
        source: 's-alpha-multi',
        locator: 'beta-attachment.md::L1-L1',
        product: 'alpha',
      }),
    /outside selected product/i,
  );
  const okAllowed = await computePassageCitation(root, {
    source: 's-alpha-multi',
    locator: 'alpha-ok.txt::L1-L1',
    product: 'alpha',
  });
  assert.equal(okAllowed.ok, true);
  assert.equal(okAllowed.excerpt, 'Allowed shared raw line.');
});

test('S6 Round 3 regression: indented multiline flow lists and fail-closed frontmatter products: parsing refuse Beta & malformed attachments', async (t) => {
  const root = makeTempVault(t, 'ao-verify-quotes-s6-multiline-');
  mkdirSync(join(root, 'products/alpha/sources'), { recursive: true });
  mkdirSync(join(root, 'sources/_raw'), { recursive: true });
  mkdirSync(join(root, '.kb/config'), { recursive: true });

  writeFileSync(join(root, '.kb/config/vault.md'), '---\nproducts: [alpha, beta]\n---\n');

  // 1. Indented multiline flow list on next line (`products:\n  [\n    "beta"\n  ]`)
  writeFileSync(
    join(root, 'sources/_raw/beta-indented-flow.md'),
    [
      '---',
      'products:',
      '  [ # comment',
      '    "beta" # beta only',
      '  ]',
      '---',
      'Beta indented multiline flow secret.',
      '',
    ].join('\n'),
  );

  // 2. Same-line multiline flow list (`products: [\n  "beta"\n]`)
  writeFileSync(
    join(root, 'sources/_raw/beta-inline-multiline.md'),
    [
      '---',
      'products: [',
      '  "beta"',
      ']',
      '---',
      'Beta inline multiline flow secret.',
      '',
    ].join('\n'),
  );

  // 3. Unclosed / malformed flow list -> must fail closed (NOT treat as shared!)
  writeFileSync(
    join(root, 'sources/_raw/beta-unclosed-flow.md'),
    [
      '---',
      'products: [',
      '  "beta"',
      '---',
      'Unclosed flow secret.',
      '',
    ].join('\n'),
  );

  // 4. Complex unsupported YAML value (`products: &p ["beta"]`) -> must fail closed!
  writeFileSync(
    join(root, 'sources/_raw/beta-complex-products.md'),
    [
      '---',
      'products: &p ["beta"]',
      '---',
      'Anchored products secret.',
      '',
    ].join('\n'),
  );

  // 5. Valid Alpha indented multiline flow list -> must still be ALLOWED for Alpha!
  writeFileSync(
    join(root, 'sources/_raw/alpha-indented-flow.md'),
    [
      '---',
      'products:',
      '  [',
      '    "alpha"',
      '  ]',
      '---',
      'Alpha allowed multiline flow line.',
      '',
    ].join('\n'),
  );

  // Alpha Sources pointing to each raw Markdown attachment
  const sources = [
    ['alpha-indented-ref', 'sources/_raw/beta-indented-flow.md'],
    ['alpha-inline-ref', 'sources/_raw/beta-inline-multiline.md'],
    ['alpha-unclosed-ref', 'sources/_raw/beta-unclosed-flow.md'],
    ['alpha-complex-ref', 'sources/_raw/beta-complex-products.md'],
    ['alpha-ok-multiline-ref', 'sources/_raw/alpha-indented-flow.md'],
  ];
  for (const [id, relTarget] of sources) {
    writeFileSync(
      join(root, `products/alpha/sources/${id}.md`),
      [
        '---',
        `id: "${id}"`,
        `path: "${relTarget}"`,
        'locator_scheme: "line"',
        '---',
        `# ${id}`,
        '',
      ].join('\n'),
    );
  }

  // Unit assertions on parseFrontmatterProducts directly
  assert.deepEqual(parseFrontmatterProducts('products:\n  [\n    "beta"\n  ]\n'), {
    present: true,
    parsed: true,
    unreadable: false,
    products: ['beta'],
  });
  assert.deepEqual(parseFrontmatterProducts('products: [\n  "beta"\n]\n'), {
    present: true,
    parsed: true,
    unreadable: false,
    products: ['beta'],
  });
  assert.deepEqual(parseFrontmatterProducts('products: beta\n'), {
    present: true,
    parsed: true,
    unreadable: false,
    products: ['beta'],
  });
  assert.equal(parseFrontmatterProducts('products: [\n  "beta"\n').unreadable, true);
  assert.equal(parseFrontmatterProducts('products: &p ["beta"]\n').unreadable, true);
  assert.equal(parseFrontmatterProducts('products:\n[beta]\n').unreadable, true);
  assert.equal(parseFrontmatterProducts('products:\nbeta:internal\n').unreadable, true);
  assert.deepEqual(parseFrontmatterProducts('products:\n"title": Shared\n'), {
    present: true,
    parsed: true,
    unreadable: false,
    products: [],
  });

  // Alpha citation MUST refuse indented multiline flow, inline multiline flow, unclosed, and complex attachments
  for (const blockedId of [
    'alpha-indented-ref',
    'alpha-inline-ref',
    'alpha-unclosed-ref',
    'alpha-complex-ref',
  ]) {
    await assert.rejects(
      () =>
        computePassageCitation(root, {
          source: blockedId,
          locator: 'L1-L1',
          product: 'alpha',
        }),
      /outside selected product/i,
      `Alpha citation via ${blockedId} must be refused`,
    );
  }

  // Direct raw paths must also be refused for Alpha
  for (const blockedPath of [
    'sources/_raw/beta-indented-flow.md',
    'sources/_raw/beta-inline-multiline.md',
    'sources/_raw/beta-unclosed-flow.md',
    'sources/_raw/beta-complex-products.md',
  ]) {
    await assert.rejects(
      () =>
        computePassageCitation(root, {
          source: blockedPath,
          locator: 'L1-L1',
          product: 'alpha',
        }),
      /outside selected product/i,
      `Direct Alpha citation of ${blockedPath} must be refused`,
    );
  }

  // Alpha's own multiline flow attachment succeeds
  const okAlphaMulti = await computePassageCitation(root, {
    source: 'alpha-ok-multiline-ref',
    locator: 'L1-L1',
    product: 'alpha',
  });
  assert.equal(okAlphaMulti.ok, true);
  assert.match(okAlphaMulti.excerpt, /---/);
});

test('CLI ergonomic fix: --json is accepted as a no-op flag and --model-only scans only model/*.yaml', async (t) => {
  const root = makeTempVault(t, 'ao-verify-quotes-json-');
  mkdirSync(join(root, 'sources/_raw'), { recursive: true });
  mkdirSync(join(root, 'sources'), { recursive: true });
  mkdirSync(join(root, 'assertions'), { recursive: true });
  mkdirSync(join(root, 'model'), { recursive: true });

  writeFileSync(join(root, 'sources/_raw/spec.txt'), 'Line 1: Quote text.\n');
  writeFileSync(
    join(root, 'sources/spec.md'),
    '---\nid: "s-spec"\npath: "sources/_raw/spec.txt"\nlocator_scheme: "line"\n---\n# Spec\n',
  );
  writeFileSync(
    join(root, 'sources/call.md'),
    '---\nid: "s-call"\nlocator_scheme: "timestamp"\n---\n# Call\n',
  );
  const hash1 = computeQuoteHash('Line 1: Quote text.');
  writeFileSync(
    join(root, 'assertions/legacy-ts.md'),
    '---\nid: "a-ts-1"\nprovenance:\n  source: "s-call"\n  locator: "00:01:20-00:01:45"\n---\nTimestamp note.\n',
  );
  writeFileSync(
    join(root, 'model/core.yaml'),
    [
      'claims:',
      '  - id: cl-model-1',
      '    kind: assertion',
      '    headline: "Model quote"',
      '    provenance:',
      '      source: s-spec',
      '      locator: L1-L1',
      `      quote_hash: "${hash1}"`,
      '',
    ].join('\n'),
  );

  // --json is accepted cleanly without Unknown option error
  const jsonOut = execFileSync(process.execPath, [verifyQuotesScript, '--root', root, '--json'], {
    encoding: 'utf8',
  });
  const parsed = JSON.parse(jsonOut);
  assert.equal(parsed.checked, 2);
  assert.equal(parsed.verified, 1);
  assert.equal(parsed.unresolved, 1);
  const tsEntry = parsed.results.find((r) => r.id === 'a-ts-1');
  assert.equal(tsEntry?.status, 'unresolved');
  assert.equal(tsEntry?.resolutionStatus, 'unsupported');
  assert.equal(tsEntry?.locatorScheme, 'timestamp');

  // --model-only --json checks only model/*.yaml and skips assertions/*.md
  const modelOnlyOut = execFileSync(
    process.execPath,
    [verifyQuotesScript, '--root', root, '--json', '--model-only'],
    { encoding: 'utf8' },
  );
  const parsedModelOnly = JSON.parse(modelOnlyOut);
  assert.equal(parsedModelOnly.checked, 1);
  assert.equal(parsedModelOnly.verified, 1);
  assert.equal(parsedModelOnly.unresolved, 0);
  assert.deepEqual(parsedModelOnly.results.map((r) => r.id), ['cl-model-1']);
});

test('Greptile P1 #2: compact JSON-as-YAML model file with wrong quote_hash is detected and fails --strict', async (t) => {
  const root = makeTempVault(t, 'kb-verify-quotes-json-yaml-');
  mkdirSync(join(root, 'sources/_raw'), { recursive: true });
  mkdirSync(join(root, 'model'), { recursive: true });

  writeFileSync(join(root, 'sources/_raw/spec.txt'), 'Line 1: Canonical payment rule.\n');
  writeFileSync(
    join(root, 'sources/spec.md'),
    '---\nid: "s-spec"\npath: "sources/_raw/spec.txt"\nlocator_scheme: "line"\n---\n# Spec\n',
  );
  writeFileSync(
    join(root, 'model/compact.yaml'),
    JSON.stringify({
      claims: [
        {
          id: 'cl-json-mismatch',
          kind: 'assertion',
          headline: 'Compact JSON claim with stale quote hash',
          provenance: {
            source: 's-spec',
            locator: 'L1-L1',
            quote_hash: 'sha256:0000000000000000000000000000000000000000000000000000000000000000',
          },
        },
      ],
    }) + '\n',
  );

  const report = await verifyVaultQuotes(root, { modelOnly: true });
  assert.equal(report.checked, 1);
  assert.equal(report.mismatched, 1);
  assert.equal(report.errors, 0);
  assert.equal(report.results[0].id, 'cl-json-mismatch');
  assert.equal(report.results[0].status, 'mismatch');

  let exitStatus = 0;
  let strictStdout = '';
  try {
    execFileSync(
      process.execPath,
      [verifyQuotesScript, '--root', root, '--model-only', '--strict'],
      { encoding: 'utf8' },
    );
  } catch (err) {
    exitStatus = err.status;
    strictStdout = String(err.stdout ?? '');
  }
  assert.notEqual(exitStatus, 0, '--strict must exit non-zero on compact JSON-as-YAML quote mismatch');
  const strictReport = JSON.parse(strictStdout);
  assert.equal(strictReport.mismatched, 1);
});

test('Greptile P1 #2: malformed/unparseable model YAML records an error and fails --strict', async (t) => {
  const root = makeTempVault(t, 'kb-verify-quotes-malformed-');
  mkdirSync(join(root, 'model'), { recursive: true });

  writeFileSync(
    join(root, 'model/broken.yaml'),
    'claims:\n  - id: cl-broken\n    tags: [unclosed flow list\n',
  );

  const report = await verifyVaultQuotes(root, { modelOnly: true });
  assert.equal(report.errors, 1);
  assert.equal(report.parseErrors.length, 1);
  assert.equal(report.parseErrors[0].file, 'model/broken.yaml');
  assert.equal(report.results.some((r) => r.file === 'model/broken.yaml' && r.status === 'error'), true);

  let exitStatus = 0;
  let strictStdout = '';
  try {
    execFileSync(
      process.execPath,
      [verifyQuotesScript, '--root', root, '--model-only', '--strict'],
      { encoding: 'utf8' },
    );
  } catch (err) {
    exitStatus = err.status;
    strictStdout = String(err.stdout ?? '');
  }
  assert.notEqual(exitStatus, 0, '--strict must exit non-zero when a model YAML file fails to parse');
  const strictReport = JSON.parse(strictStdout);
  assert.equal(strictReport.errors, 1);
  assert.equal(strictReport.parseErrors[0].file, 'model/broken.yaml');
});

test('a verification pass reuses the selected raw file and notices a changed file', async (t) => {
  const { default: fs } = await import('node:fs/promises');
  const root = await fs.realpath(makeTempVault(t));
  mkdirSync(join(root, 'sources/_raw'), { recursive: true });
  mkdirSync(join(root, 'assertions'));
  writeFileSync(join(root, 'sources/source.md'), '---\nid: s-one\npath: [sources/_raw/a.txt, sources/_raw/b.txt]\n---\n');
  const selected = join(root, 'sources/_raw/b.txt');
  writeFileSync(selected, 'first\nsecond');
  writeFileSync(join(root, 'sources/_raw/a.txt'), 'wrong');
  for (let i = 1; i <= 3; i++) {
    writeFileSync(join(root, 'assertions', i + '.md'),
      `---\nid: a-${i}\nprovenance:\n  source: s-one\n  locator: 2::L${i}\n---\n`);
  }

  const { syncBuiltinESMExports } = await import('node:module');
  const reads = [];
  const original = fs.readFile;
  const mock = t.mock.method(fs, 'readFile', async (path, ...args) => {
    if (path.includes(join('sources', '_raw'))) reads.push(path);
    if (path === join(root, 'assertions', '3.md')) writeFileSync(selected, 'changed\ntext\nthird');
    return original(path, ...args);
  });
  syncBuiltinESMExports();
  try {
    const report = await verifyVaultQuotes(root);
    assert.deepEqual(report.results.map(r => r.excerpt), ['first', 'second', 'third']);
    assert.deepEqual(reads, [selected, selected]);
  } finally {
    mock.mock.restore();
    syncBuiltinESMExports();
  }
});

test('--strict names every citation it cannot find, passes over ones it cannot read, and --baseline accepts known failures', (t) => {
  const root = makeTempVault(t, 'kb-verify-quotes-strict-');
  mkdirSync(join(root, 'sources/_raw'), { recursive: true });
  mkdirSync(join(root, 'model'), { recursive: true });
  writeFileSync(join(root, 'sources/_raw/call.txt'), 'One.\nTwo.\n');
  writeFileSync(join(root, 'sources/s-call.md'), '---\nid: s-call\npath: sources/_raw/call.txt\nlocator_scheme: line\n---\n');
  writeFileSync(join(root, 'sources/s-tape.md'), '---\nid: s-tape\npath: sources/_raw/call.txt\nlocator_scheme: timestamp\n---\n');
  const claims = (list) => writeFileSync(join(root, 'model/all.yaml'), JSON.stringify({ claims: list.map(([id, source, locator]) => ({ id, provenance: { source, locator } })) }));
  const strict = (...args) => {
    const r = spawnSync(process.execPath, [verifyQuotesScript, '--root', root, '--strict', ...args], { encoding: 'utf8', input: '' });
    return { ...r, report: JSON.parse(r.stdout) };
  };

  claims([['cl-tape', 's-tape', '00:01:10-00:01:20']]);
  const unreadable = strict();
  assert.deepEqual([unreadable.status, unreadable.report.ok, unreadable.report.unresolved], [0, true, 1], unreadable.stdout);

  claims([['cl-past-end', 's-call', 'L70'], ['cl-no-source', 's-gone', 'L1']]);
  const broken = strict();
  assert.equal(broken.status, 1);
  assert.equal(broken.report.ok, false);
  assert.match(broken.stderr, /^2 failures\n- model\/all\.yaml \(cl-past-end\): .*s-call L70\n- model\/all\.yaml \(cl-no-source\): .*s-gone L1\n$/);

  const saved = join(root, 'before.json');
  writeFileSync(saved, broken.stdout);
  assert.equal(strict('--baseline', saved).status, 0);
  claims([['cl-past-end', 's-call', 'L70'], ['cl-no-source', 's-gone', 'L1'], ['cl-new', 's-gone', 'L2']]);
  const later = strict('--baseline', saved);
  assert.equal(later.status, 1);
  assert.match(later.stderr, /^1 new failure, 2 already in .*\n- .*cl-new.*\n$/);
  assert.equal(later.report.sinceBaseline.existing.length, 2);
});
