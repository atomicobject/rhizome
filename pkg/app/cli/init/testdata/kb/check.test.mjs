import test from 'node:test';
import assert from 'node:assert/strict';
import { mkdtempSync, mkdirSync, writeFileSync, rmSync, readdirSync, readFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { check } from '../../templates/starters/kb/module/scripts/check.mjs';

function fixture(t, overrides = {}) {
  const root = mkdtempSync(join(tmpdir(), 'kb-check-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const files = {
    '.rhizome/config.yml': "notes:\n  includes:\n    - '**/*.md'\n",
    '.rhizome/modules/kb/actions/check.yaml': 'run: {}\n',
    '.rhizome/modules/kb/ontology/assertions.graphql': 'type Assertion { kbId: String }\n',
    '.rhizome/modules/kb/ontology/modeling.graphql': 'type KbItem { kbId: String }\n',
    ...overrides,
  };
  for (const [relPath, text] of Object.entries(files)) {
    if (text === null) continue;
    mkdirSync(join(root, relPath, '..'), { recursive: true });
    writeFileSync(join(root, relPath), text);
  }
  return root;
}

const named = (root, name) => check(root).checks.find((c) => c.name === name);

test('clean standalone kb vault passes all checks without writing any files', (t) => {
  const root = fixture(t, {
    'model/workflows.yaml': 'items:\n  - id: wf-1\n    kind: workflow\n    name: Intake\n',
  });
  const snapshot = () =>
    readdirSync(root, { recursive: true, withFileTypes: true })
      .filter((e) => e.isFile())
      .map((e) => [join(e.parentPath, e.name), readFileSync(join(e.parentPath, e.name), 'utf8')])
      .sort((a, b) => a[0].localeCompare(b[0]));

  const before = snapshot();
  const result = check(root);
  assert.equal(result.ok, true, JSON.stringify(result));
  assert.equal(result.mode, 'standalone-kb');
  assert.equal(result.starterInstalled, true);
  assert.equal(result.modelFilesChecked, 1);
  assert.equal(result.modelRecordCount, 1);
  assert.equal(result.migrationDetected, false);

  for (const name of [
    'starter installed',
    'ao-kb migration',
    'knowledge bindings',
    'model graph',
    'note includes',
    'source ownership',
    'frontmatter connections',
    'product tags',
  ]) {
    assert.equal(named(root, name)?.status, 'ok', `${name} should be ok`);
  }
  assert.deepEqual(snapshot(), before, 'check must be purely read-only');
});

test('missing starter installation reports starter installed error', (t) => {
  const root = fixture(t, {
    '.rhizome/modules/kb/actions/check.yaml': null,
    '.rhizome/modules/kb/ontology/assertions.graphql': null,
    '.rhizome/modules/kb/ontology/modeling.graphql': null,
  });
  const result = check(root);
  assert.equal(result.ok, false);
  assert.equal(result.starterInstalled, false);
  assert.equal(named(root, 'starter installed')?.status, 'error');
  assert.equal(named(root, 'knowledge bindings')?.status, 'error');
});

test('detects unmigrated ao-kb module as error and residual skills/config/legacy models as warning', (t) => {
  // 1. Legacy ao-kb module directory present -> error + ontology collision message
  const withModule = fixture(t, {
    '.rhizome/modules/ao-kb/ontology/assertions.graphql': 'type Assertion { aoId: String }\n',
  });
  const modRes = check(withModule);
  assert.equal(modRes.ok, false);
  assert.equal(modRes.migrationDetected, true);
  const migErr = modRes.checks.find((c) => c.name === 'ao-kb migration');
  assert.equal(migErr?.status, 'error');
  assert.match(migErr.message, /migrate-from-ao-kb\.mjs/);
  const bindErr = modRes.checks.find((c) => c.name === 'knowledge bindings');
  assert.equal(bindErr?.status, 'error');
  assert.match(bindErr.message, /migrate-from-ao-kb\.mjs/);

  // 2. Residual ao-kb skill / managed block (without module dir) -> warning, ok remains true
  const withSkill = fixture(t, {
    '.agents/skills/ao-kb-setup/SKILL.md': '# Legacy setup skill\n',
    'AGENTS.md': '<!-- BEGIN RZM INIT TEMPLATE BLOCK: ao-kb -->\nLegacy\n<!-- END RZM INIT TEMPLATE BLOCK: ao-kb -->\n',
  });
  const skillRes = check(withSkill);
  assert.equal(skillRes.ok, true);
  assert.equal(skillRes.migrationDetected, true);
  const migWarn = skillRes.checks.find((c) => c.name === 'ao-kb migration');
  assert.equal(migWarn?.status, 'warning');
  assert.match(migWarn.message, /migrate-from-ao-kb\.mjs/);

  // 3. Preserved legacy _model/*.yaml only -> warning naming the preserved file
  const withLegacyModel = fixture(t, {
    'artifacts/_assets/_model/screens.yaml': 'screens:\n  - id: scr-1\n',
  });
  const legacyRes = check(withLegacyModel);
  assert.equal(legacyRes.ok, true);
  assert.equal(legacyRes.migrationDetected, false);
  assert.deepEqual(legacyRes.migration?.legacyModelFiles, ['artifacts/_assets/_model/screens.yaml']);
  const legacyWarn = legacyRes.checks.find((c) => c.name === 'ao-kb migration');
  assert.equal(legacyWarn?.status, 'warning');
  assert.match(legacyWarn.message, /artifacts\/_assets\/_model\/screens\.yaml/);
});

test('local schema types whose query roots collide with kb ontology are named', (t) => {
  const root = fixture(t, {
    '.rhizome/ontology/local.graphql': 'type Assertion @node { title: String }\ntype CustomThing @node { title: String }\n',
  });
  const res = check(root);
  assert.equal(res.ok, false);
  const binding = res.checks.find((c) => c.name === 'knowledge bindings');
  assert.equal(binding?.status, 'error');
  assert.match(binding.message, /\.rhizome\/ontology\/local\.graphql declares Assertion/);
  assert.doesNotMatch(binding.message, /CustomThing/);
});

test('validates model/**/*.yaml and products/*/model/**/*.yaml parseability and counts records', (t) => {
  const validRoot = fixture(t, {
    'model/core.yaml': 'items:\n  - id: wf-1\n    kind: workflow\nclaims:\n  - id: cl-1\n    kind: assertion\n',
    'products/billing/model/billing.yaml': 'rules:\n  - id: R-1\n    title: No double charge\n',
  });
  const okRes = check(validRoot);
  assert.equal(okRes.ok, true);
  assert.equal(okRes.modelFilesChecked, 2);
  assert.equal(okRes.modelRecordCount, 3);
  assert.equal(okRes.checks.find((c) => c.name === 'model graph')?.status, 'ok');

  const brokenRoot = fixture(t, {
    'model/broken.yaml': 'items:\n  - id: bad\n    tags: [unterminated\n',
  });
  const errRes = check(brokenRoot);
  assert.equal(errRes.ok, false);
  assert.equal(errRes.unreadableModelFiles.length, 1);
  assert.equal(errRes.unreadableModelFiles[0].path, 'model/broken.yaml');
  assert.equal(errRes.checks.find((c) => c.name === 'model graph')?.status, 'error');
});

test('checks note includes, source ownership, frontmatter connections, and product tag casing', (t) => {
  // Narrow note includes -> warning
  assert.equal(
    named(fixture(t, { '.rhizome/config.yml': 'notes:\n  includes: ["docs/**"]\n' }), 'note includes')?.status,
    'warning',
  );
  const listed = (...more) => named(fixture(t, { '.rhizome/config.yml': `notes:\n  includes:\n${[...['assertions', 'sources', 'concepts', 'artifacts'].map((d) => `${d}/**/*.md`), ...more].map((p) => `    - "${p}"\n`).join('')}` }), 'note includes')?.status;
  assert.equal(listed(), 'warning', 'areas/ is not indexed');
  assert.equal(listed('areas/vendor/*.md'), 'warning');
  for (const rule of ['areas/**/*.md', 'areas/**', 'areas/*.md', 'areas/area-*.md', '{areas,docs}/**']) assert.equal(listed(rule), 'ok', rule);
  // Omitted notes.includes -> default **/*.md -> ok
  assert.equal(
    named(fixture(t, { '.rhizome/config.yml': 'notes:\n  links: wikilinks\n' }), 'note includes')?.status,
    'ok',
  );
  // Repository source ownership declaration -> ok
  const owned = named(
    fixture(t, { '.rhizome/source-ownership.yml': 'sources:\n  - owner: Team\n    paths: ["docs/**"]\n' }),
    'source ownership',
  );
  assert.equal(owned?.status, 'ok');
  assert.match(owned.message, /no read-only restrictions/i);

  // Sequence-shaped frontmatter connections -> unsupported
  const seqConn = named(
    fixture(t, {
      'assertions/seq.md': '---\nid: a-1\nconnections:\n  - a-2\n---\nBody\n',
    }),
    'frontmatter connections',
  );
  assert.equal(seqConn?.status, 'unsupported');
  assert.match(seqConn.message, /assertions\/seq\.md/);

  // Non-lowercase Products: frontmatter key -> unsupported
  const badCasing = named(
    fixture(t, {
      'concepts/item.md': '---\nid: c-1\nProducts: [alpha]\n---\nBody\n',
    }),
    'product tags',
  );
  assert.equal(badCasing?.status, 'unsupported');
  assert.match(badCasing.message, /concepts\/item\.md/);
});
