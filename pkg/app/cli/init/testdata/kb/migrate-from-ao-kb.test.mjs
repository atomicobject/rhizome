import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  readdirSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import {
  contentFingerprint,
  detectAoKbSetup,
  loadGeneratedFilesRecord,
  migrateFromAoKb,
  resolveContainedPath,
  stripAoKbManagedBlock,
  updateAddonConfigYaml,
} from '../../templates/starters/kb/module/scripts/migrate-from-ao-kb.mjs';

const migrateScript = fileURLToPath(
  new URL('../../templates/starters/kb/module/scripts/migrate-from-ao-kb.mjs', import.meta.url),
);

function makeTempRepo(t, prefix = 'kb-migrate-') {
  const root = mkdtempSync(join(tmpdir(), prefix));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  return root;
}

function writeFiles(root, files) {
  for (const [relPath, content] of Object.entries(files)) {
    const abs = join(root, relPath);
    mkdirSync(join(abs, '..'), { recursive: true });
    writeFileSync(abs, content, 'utf8');
  }
}

function writeGeneratedFilesYaml(root, writtenEntries) {
  const lines = ['version: 1', 'written:'];
  for (const [key, fp] of Object.entries(writtenEntries).sort(([a], [b]) => a.localeCompare(b))) {
    lines.push(`  ${JSON.stringify(key)}: ${fp}`);
  }
  lines.push('');
  writeFiles(root, { '.rhizome/generated-files.yml': lines.join('\n') });
}

function snapshotTree(root) {
  const out = [];
  for (const entry of readdirSync(root, { recursive: true, withFileTypes: true })) {
    if (!entry.isFile()) continue;
    const abs = join(entry.parentPath, entry.name);
    out.push([abs.slice(root.length + 1).replace(/\\/g, '/'), readFileSync(abs, 'utf8')]);
  }
  return out.sort((a, b) => a[0].localeCompare(b[0]));
}

function makeUnmigratedFixture(t) {
  const root = makeTempRepo(t, 'kb-migrate-ao-');
  const authored = {
    'assertions/claim-01.md': '---\nid: a-01\nheadline: Orders require tax ID\n---\nBody of claim 01.\n',
    'sources/interview.md': '---\nid: s-01\nname: Finance Interview\n---\nInterview notes.\n',
    'concepts/order.md': '---\nid: c-order\nname: Order\n---\nCanonical order concept.\n',
    'artifacts/brief.md': '---\nid: art-01\nname: Q1 Brief\n---\nSynthesis brief.\n',
    'model/workflows.yaml': 'items:\n  - id: wf-1\n    kind: workflow\n    name: Intake\n',
    'products/billing/assertions/bill-01.md': '---\nid: a-bill-01\nheadline: Billing rule\n---\nBilling body.\n',
    'products/billing/model/billing.yaml': 'rules:\n  - id: R-BILL\n    title: No double charge\n',
    '.kb/config/vault.md': '---\nschemaVersion: 8\nproductMode: multi\nproducts: [billing]\n---\n',
    'artifacts/_assets/_model/features.yaml': 'features:\n  - id: f-legacy-1\n    name: Legacy Feature\n',
    'products/billing/artifacts/_assets/_model/screens.yaml': 'screens:\n  - id: scr-bill-1\n    name: Billing Screen\n',
  };

  const uneditedCheckAction = 'run: {}\n';
  const uneditedOntology = 'type Assertion @node { aoId: String }\n';
  const uneditedSkill = '# Legacy ao-kb-setup skill\n';
  const originalModuleScript = '// original ao-kb script\n';
  const locallyEditedModuleScript = '// original ao-kb script\n// Local project customization\n';
  const unrecordedCustomSkill = '# Team custom ao-kb skill file\n';

  const legacyFiles = {
    '.rhizome/modules/ao-kb/actions/check.yaml': uneditedCheckAction,
    '.rhizome/modules/ao-kb/ontology/assertions.graphql': uneditedOntology,
    '.rhizome/modules/ao-kb/scripts/check.mjs': locallyEditedModuleScript,
    '.rhizome/modules/ao-kb/bindings/selection.json': '{"formatVersion":1,"product":"billing"}\n',
    '.rhizome/modules/ao-kb/ontology/ao-model.generated.graphql': 'type AOKBModel_feature @node { aoId: String }\n',
    '.rhizome/modules/ao-kb/views/knowledge/AOKBModel_feature_single.yaml': 'id: ao-kb.model.feature\n',
    '.rhizome/config.yml': [
      'notes:',
      '  includes:',
      '    - "**/*.md"',
      '  links: wikilinks',
      'workflowTemplateAddons:',
      '  enabled:',
      '    - action-items',
      '    - ao-kb',
      '    - compounding',
      'code:',
      '  enabled: true',
      '',
    ].join('\n'),
    '.rhizome/workflows.yml': [
      'workflow: agentic-engineering',
      'addons:',
      '  enabled: [action-items, ao-kb]',
      '',
    ].join('\n'),
    '.agents/skills/ao-kb-setup/SKILL.md': uneditedSkill,
    '.agents/skills/ao-kb-custom/SKILL.md': unrecordedCustomSkill,
    '.agents/skills/kb/SKILL.md': '# Standalone kb skill\n',
    'AGENTS.md': [
      '# Team Guidance',
      '',
      'Keep this custom team note.',
      '',
      '<!-- BEGIN RZM INIT TEMPLATE BLOCK: ao-kb -->',
      '## AO KB',
      '- Legacy ao-kb instructions.',
      '<!-- END RZM INIT TEMPLATE BLOCK: ao-kb -->',
      '',
      '<!-- BEGIN RZM INIT TEMPLATE BLOCK: kb -->',
      '## Knowledge Base',
      '- Standalone kb instructions.',
      '<!-- END RZM INIT TEMPLATE BLOCK: kb -->',
      '',
    ].join('\n'),
  };

  writeFiles(root, { ...authored, ...legacyFiles });
  writeGeneratedFilesYaml(root, {
    '.rhizome/modules/ao-kb/actions/check.yaml': contentFingerprint(uneditedCheckAction),
    '.rhizome/modules/ao-kb/ontology/assertions.graphql': contentFingerprint(uneditedOntology),
    '.rhizome/modules/ao-kb/scripts/check.mjs': contentFingerprint(originalModuleScript),
    '.agents/skills/ao-kb-setup/SKILL.md': contentFingerprint(uneditedSkill),
  });

  return {
    root,
    authored,
    locallyEditedModuleScript,
    unrecordedCustomSkill,
    configBefore: legacyFiles['.rhizome/config.yml'],
    workflowsBefore: legacyFiles['.rhizome/workflows.yml'],
    agentsBefore: legacyFiles['AGENTS.md'],
  };
}

test('detectAoKbSetup reports not detected on a clean standalone kb repo', (t) => {
  const root = makeTempRepo(t, 'kb-migrate-clean-');
  writeFiles(root, {
    '.rhizome/config.yml': 'notes:\n  links: wikilinks\naddons:\n  enabled:\n    - kb\n',
    '.rhizome/modules/kb/actions/check.yaml': 'run: {}\n',
    '.agents/skills/kb/SKILL.md': '# KB\n',
    'AGENTS.md': [
      '<!-- BEGIN RZM INIT TEMPLATE BLOCK: kb -->',
      '## Knowledge Base',
      '<!-- END RZM INIT TEMPLATE BLOCK: kb -->',
      '',
    ].join('\n'),
    'model/core.yaml': 'items:\n  - id: wf-1\n    kind: workflow\n',
  });

  const det = detectAoKbSetup(root);
  assert.equal(det.detected, false);
  assert.equal(det.unmigratedStarterDetected, false);
  assert.equal(det.moduleExists, false);
  assert.deepEqual(det.configFiles, []);
  assert.deepEqual(det.skillDirs, []);
  assert.deepEqual(det.managedDocs, []);
  assert.equal(det.hasVaultConfig, false);
  assert.deepEqual(det.legacyModelFiles, []);
  assert.deepEqual(det.findings, []);
  assert.deepEqual(det.plannedActions, []);
});

test('detectAoKbSetup classifies unedited recorded, runtime artifacts, local edits, and unrecorded files', (t) => {
  const { root } = makeUnmigratedFixture(t);
  const det = detectAoKbSetup(root);

  assert.equal(det.detected, true);
  assert.equal(det.unmigratedStarterDetected, true);
  assert.equal(det.moduleExists, true);
  assert.deepEqual(det.configFiles, ['.rhizome/config.yml', '.rhizome/workflows.yml']);
  assert.deepEqual(det.skillDirs, ['.agents/skills/ao-kb-custom', '.agents/skills/ao-kb-setup']);
  assert.deepEqual(det.managedDocs, ['AGENTS.md']);
  assert.equal(det.hasVaultConfig, true);
  assert.deepEqual(det.legacyModelFiles, [
    'artifacts/_assets/_model/features.yaml',
    'products/billing/artifacts/_assets/_model/screens.yaml',
  ]);

  const preservedByPath = new Map(det.preservedLocalEdits.map((e) => [e.path, e.reason]));
  assert.equal(preservedByPath.get('.rhizome/modules/ao-kb/scripts/check.mjs'), 'locally_edited');
  assert.equal(preservedByPath.get('.agents/skills/ao-kb-custom/SKILL.md'), 'unrecorded_file');

  const removableByPath = new Map(det.removableLegacyFiles.map((e) => [e.path, e.classification]));
  assert.equal(removableByPath.get('.rhizome/modules/ao-kb/actions/check.yaml'), 'unedited_recorded');
  assert.equal(removableByPath.get('.rhizome/modules/ao-kb/ontology/assertions.graphql'), 'unedited_recorded');
  assert.equal(removableByPath.get('.agents/skills/ao-kb-setup/SKILL.md'), 'unedited_recorded');
  assert.equal(removableByPath.get('.rhizome/modules/ao-kb/bindings/selection.json'), 'runtime_binding_artifact');
  assert.equal(
    removableByPath.get('.rhizome/modules/ao-kb/ontology/ao-model.generated.graphql'),
    'runtime_binding_artifact',
  );
  assert.equal(
    removableByPath.get('.rhizome/modules/ao-kb/views/knowledge/AOKBModel_feature_single.yaml'),
    'runtime_binding_artifact',
  );
  assert.equal(
    det.plannedActions.some((a) => a.action === 'run_rzm_init'),
    true,
    'dry-run must plan locked rzm init handoff',
  );
});

test('--dry-run makes zero filesystem modifications via API and CLI', async (t) => {
  const { root } = makeUnmigratedFixture(t);
  const before = snapshotTree(root);

  const apiResult = await migrateFromAoKb(root, { apply: false });
  assert.equal(apiResult.ok, true);
  assert.equal(apiResult.mode, 'dry-run');
  assert.equal(apiResult.detected, true);
  assert.deepEqual(apiResult.appliedActions, []);
  assert.ok(apiResult.plannedActions.length > 0);
  assert.deepEqual(snapshotTree(root), before, 'API dry-run must make zero filesystem changes');

  const cliOut = execFileSync(process.execPath, [migrateScript, '--root', root, '--dry-run', '--json'], {
    encoding: 'utf8',
  });
  const cliResult = JSON.parse(cliOut);
  assert.equal(cliResult.ok, true);
  assert.equal(cliResult.mode, 'dry-run');
  assert.deepEqual(cliResult.appliedActions, []);
  assert.deepEqual(snapshotTree(root), before, 'CLI --dry-run must make zero filesystem changes');
});

test('Greptile P1: --apply preserves locally edited and unrecorded files while removing verified unedited and runtime artifacts', async (t) => {
  const { root, authored, locallyEditedModuleScript, unrecordedCustomSkill } = makeUnmigratedFixture(t);
  let initCalled = false;

  const res = await migrateFromAoKb(root, {
    apply: true,
    runRzmInit: async () => {
      initCalled = true;
      return { ok: true, command: 'rzm init --remove-addon ao-kb --add-addon kb' };
    },
  });

  assert.equal(res.ok, true);
  assert.equal(initCalled, true, 'must route config/starter migration through locked rzm init');

  // Verified unedited recorded files and narrow runtime binding artifacts are removed.
  assert.equal(existsSync(join(root, '.rhizome/modules/ao-kb/actions/check.yaml')), false);
  assert.equal(existsSync(join(root, '.rhizome/modules/ao-kb/ontology/assertions.graphql')), false);
  assert.equal(existsSync(join(root, '.rhizome/modules/ao-kb/bindings/selection.json')), false);
  assert.equal(existsSync(join(root, '.rhizome/modules/ao-kb/ontology/ao-model.generated.graphql')), false);
  assert.equal(existsSync(join(root, '.rhizome/modules/ao-kb/views/knowledge/AOKBModel_feature_single.yaml')), false);
  assert.equal(existsSync(join(root, '.agents/skills/ao-kb-setup')), false, 'empty unedited skill dir pruned');

  // Locally edited and unrecorded files MUST survive byte-for-byte and be reported.
  assert.equal(
    readFileSync(join(root, '.rhizome/modules/ao-kb/scripts/check.mjs'), 'utf8'),
    locallyEditedModuleScript,
    'locally edited module script must not be deleted',
  );
  assert.equal(
    readFileSync(join(root, '.agents/skills/ao-kb-custom/SKILL.md'), 'utf8'),
    unrecordedCustomSkill,
    'unrecorded skill file must not be deleted',
  );
  assert.equal(existsSync(join(root, '.agents/skills/kb/SKILL.md')), true);

  const preservedByPath = new Map(res.preservedLocalEdits.map((e) => [e.path, e.reason]));
  assert.equal(preservedByPath.get('.rhizome/modules/ao-kb/scripts/check.mjs'), 'locally_edited');
  assert.equal(preservedByPath.get('.agents/skills/ao-kb-custom/SKILL.md'), 'unrecorded_file');

  // 100% of authored notes & legacy _model/*.yaml files are preserved byte-for-byte.
  for (const [relPath, expectedContent] of Object.entries(authored)) {
    assert.equal(readFileSync(join(root, relPath), 'utf8'), expectedContent, relPath);
  }
});

test('Greptile P1: --apply never writes .rhizome/config.yml, workflows.yml, or AGENTS.md unlocked when rzm is unavailable', async (t) => {
  const { root, configBefore, workflowsBefore, agentsBefore } = makeUnmigratedFixture(t);
  const before = snapshotTree(root);

  const res = await migrateFromAoKb(root, {
    apply: true,
    runRzmInit: async () => ({
      ok: false,
      unavailable: true,
      error: 'rzm binary not found',
    }),
  });

  assert.equal(res.ok, false);
  assert.equal(res.blockedBy, 'rzm_unavailable');
  assert.deepEqual(res.appliedActions, []);
  assert.equal(readFileSync(join(root, '.rhizome/config.yml'), 'utf8'), configBefore);
  assert.equal(readFileSync(join(root, '.rhizome/workflows.yml'), 'utf8'), workflowsBefore);
  assert.equal(readFileSync(join(root, 'AGENTS.md'), 'utf8'), agentsBefore);
  assert.deepEqual(snapshotTree(root), before, 'must make zero unlocked writes when rzm is unavailable');
});

test('Greptile P1: symlinked parent directories (.agents/skills, .rhizome, docs/reference/guides) block rzm init and never touch shared folders outside root', async (t) => {
  const root = makeTempRepo(t, 'kb-migrate-symlink-repo-');
  const sharedOutside = makeTempRepo(t, 'kb-migrate-shared-outside-');

  // Normal legacy ao-kb repo config (which makes needsLockedInit true!) + symlinked .agents/skills
  // and docs/reference/guides pointing to shared external folders that MUST NEVER be modified.
  const sharedSkillContent = '# Shared team skill outside repo\n';
  writeFiles(sharedOutside, {
    'skills/ao-kb-setup/SKILL.md': sharedSkillContent,
    'guides/shared-guide.md': '# Shared guide\n',
  });
  writeFiles(root, {
    '.rhizome/config.yml': 'workflowTemplateAddons:\n  enabled: [ao-kb]\n',
    '.rhizome/modules/ao-kb/bindings/selection.json': '{"formatVersion":1}\n',
  });

  mkdirSync(join(root, '.agents'), { recursive: true });
  mkdirSync(join(root, 'docs/reference'), { recursive: true });
  symlinkSync(join(sharedOutside, 'skills'), join(root, '.agents/skills'));
  symlinkSync(join(sharedOutside, 'guides'), join(root, 'docs/reference/guides'));

  assert.throws(
    () => resolveContainedPath(root, '.agents/skills/ao-kb-setup/SKILL.md'),
    /migrate_symlink_escape/,
  );

  const det = detectAoKbSetup(root);
  assert.equal(det.unmigratedStarterDetected, true, 'legacy config still detected');
  assert.deepEqual(det.skillDirs, [], 'symlinked .agents/skills must not be traversed');
  assert.ok(
    det.skippedSymlinks.some((s) => s.path === '.agents/skills'),
    'symlinked .agents/skills must be reported',
  );
  assert.ok(
    det.skippedSymlinks.some((s) => s.path === 'docs/reference/guides'),
    'symlinked docs/reference/guides must be reported',
  );

  let initCalled = false;
  const res = await migrateFromAoKb(root, {
    apply: true,
    runRzmInit: async () => {
      initCalled = true;
      return { ok: true };
    },
  });
  assert.equal(res.ok, false, 'must block migration when init-managed paths traverse symlinks');
  assert.equal(res.blockedBy, 'unsafe_symlink_parent');
  assert.equal(initCalled, false, 'rzm init must NOT be invoked when any init-managed parent is symlinked');
  assert.deepEqual(res.appliedActions, [], 'zero mutations allowed when blocked by unsafe symlink parent');
  assert.equal(
    readFileSync(join(sharedOutside, 'skills/ao-kb-setup/SKILL.md'), 'utf8'),
    sharedSkillContent,
    'shared outside skill directory must remain completely untouched',
  );
  assert.equal(
    existsSync(join(sharedOutside, 'skills/kb')),
    false,
    'must never install kb skill into shared outside directory',
  );
  assert.equal(
    existsSync(join(root, '.rhizome/modules/ao-kb/bindings/selection.json')),
    true,
    'must not partially delete files when blocked by unsafe symlink parent',
  );

  // Also verify symlinked .cursor/rules or any recorded generated-files.yml target blocks rzm init.
  const cursorRepo = makeTempRepo(t, 'kb-migrate-cursor-symlink-');
  const outsideCursor = makeTempRepo(t, 'kb-migrate-outside-cursor-');
  mkdirSync(join(cursorRepo, '.cursor'), { recursive: true });
  symlinkSync(outsideCursor, join(cursorRepo, '.cursor/rules'));
  writeFiles(cursorRepo, {
    '.rhizome/config.yml': 'workflowTemplateAddons:\n  enabled: [ao-kb]\n',
  });
  let cursorInitCalled = false;
  const cursorRes = await migrateFromAoKb(cursorRepo, {
    apply: true,
    runRzmInit: async () => {
      cursorInitCalled = true;
      return { ok: true };
    },
  });
  assert.equal(cursorRes.ok, false);
  assert.equal(cursorRes.blockedBy, 'unsafe_symlink_parent');
  assert.equal(cursorInitCalled, false, 'symlinked .cursor/rules must also block rzm init');
});

test('loadGeneratedFilesRecord fails closed on missing or conflicted generated-files.yml', (t) => {
  const root = makeTempRepo(t, 'kb-migrate-gf-');
  assert.equal(loadGeneratedFilesRecord(root).readable, false);

  writeFiles(root, {
    '.rhizome/generated-files.yml': '<<<<<<< HEAD\nwritten:\n  foo: bar\n',
  });
  assert.equal(loadGeneratedFilesRecord(root).readable, false);
});

test('updateAddonConfigYaml and stripAoKbManagedBlock pure helpers handle edge cases', () => {
  const alreadyHasKb = 'addons:\n  enabled:\n    - kb\n    - ao-kb\n    - compounding\n';
  const res = updateAddonConfigYaml(alreadyHasKb);
  assert.equal(res.hasAoKb, true);
  assert.equal(res.changed, true);
  assert.equal(res.updated, 'addons:\n  enabled:\n    - kb\n    - compounding\n');

  const flowAlreadyHasKb = 'addons:\n  enabled: [kb, ao-kb, action-items] # comment\n';
  const flowRes = updateAddonConfigYaml(flowAlreadyHasKb);
  assert.equal(flowRes.hasAoKb, true);
  assert.equal(flowRes.changed, true);
  assert.equal(flowRes.updated, 'addons:\n  enabled: [kb, action-items] # comment\n');

  const cleanDoc = '# Docs\n\n<!-- BEGIN RZM INIT TEMPLATE BLOCK: kb -->\nKB\n<!-- END RZM INIT TEMPLATE BLOCK: kb -->\n';
  assert.deepEqual(stripAoKbManagedBlock(cleanDoc), { hasBlock: false, changed: false, updated: cleanDoc });
});
