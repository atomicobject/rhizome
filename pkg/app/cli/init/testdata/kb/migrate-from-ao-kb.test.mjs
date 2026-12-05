import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import {
  detectAoKbSetup,
  migrateFromAoKb,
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

  const legacyFiles = {
    '.rhizome/modules/ao-kb/actions/check.yaml': 'run: {}\n',
    '.rhizome/modules/ao-kb/bindings/selection.json': '{"formatVersion":1,"product":"billing"}\n',
    '.rhizome/modules/ao-kb/ontology/ao-model.generated.graphql': 'type AOKBModel_feature @node { aoId: String }\n',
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
    '.agents/skills/ao-kb-rhizome/SKILL.md': '# Legacy ao-kb-rhizome skill\n',
    '.agents/skills/ao-kb-setup/SKILL.md': '# Legacy ao-kb-setup skill\n',
    '.agents/skills/kb/SKILL.md': '# Standalone kb skill\n',
    '.claude/skills/ao-kb-process/SKILL.md': '# Legacy Claude ao-kb-process skill\n',
    '.claude/skills/kb/SKILL.md': '# Standalone Claude kb skill\n',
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
    'CLAUDE.md': [
      '# Claude Guidance',
      '',
      '<!-- BEGIN RZM INIT TEMPLATE BLOCK: ao-kb -->',
      '## AO KB',
      '- Legacy Claude ao-kb block.',
      '<!-- END RZM INIT TEMPLATE BLOCK: ao-kb -->',
      '',
      '<!-- BEGIN RZM INIT TEMPLATE BLOCK: kb -->',
      '## Knowledge Base',
      '- Standalone Claude kb block.',
      '<!-- END RZM INIT TEMPLATE BLOCK: kb -->',
      '',
    ].join('\n'),
  };

  writeFiles(root, { ...authored, ...legacyFiles });
  return { root, authored };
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

test('detectAoKbSetup detects every legacy ao-kb marker on an unmigrated repo', (t) => {
  const { root } = makeUnmigratedFixture(t);
  const det = detectAoKbSetup(root);

  assert.equal(det.detected, true);
  assert.equal(det.unmigratedStarterDetected, true);
  assert.equal(det.moduleExists, true);
  assert.ok(det.moduleArtifacts.includes('.rhizome/modules/ao-kb/bindings'));
  assert.ok(det.moduleArtifacts.includes('.rhizome/modules/ao-kb/ontology/ao-model.generated.graphql'));
  assert.deepEqual(det.configFiles, ['.rhizome/config.yml', '.rhizome/workflows.yml']);
  assert.deepEqual(det.skillDirs, [
    '.agents/skills/ao-kb-rhizome',
    '.agents/skills/ao-kb-setup',
    '.claude/skills/ao-kb-process',
  ]);
  assert.deepEqual(det.managedDocs, ['AGENTS.md', 'CLAUDE.md']);
  assert.equal(det.hasVaultConfig, true);
  assert.deepEqual(det.legacyModelFiles, [
    'artifacts/_assets/_model/features.yaml',
    'products/billing/artifacts/_assets/_model/screens.yaml',
  ]);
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

test('--apply removes ao-kb module, skills, config entries, and managed blocks while preserving kb block, unrelated config, and 100% of authored notes + legacy _model files', async (t) => {
  const { root, authored } = makeUnmigratedFixture(t);

  const cliOut = execFileSync(process.execPath, [migrateScript, '--root', root, '--apply', '--json'], {
    encoding: 'utf8',
  });
  const res = JSON.parse(cliOut);
  assert.equal(res.ok, true);
  assert.equal(res.mode, 'apply');
  assert.equal(res.detected, true);
  assert.ok(res.appliedActions.length >= 6);

  // 1. Legacy ao-kb module and skills are gone; standalone kb skills remain untouched.
  assert.equal(existsSync(join(root, '.rhizome/modules/ao-kb')), false);
  assert.equal(existsSync(join(root, '.agents/skills/ao-kb-rhizome')), false);
  assert.equal(existsSync(join(root, '.agents/skills/ao-kb-setup')), false);
  assert.equal(existsSync(join(root, '.claude/skills/ao-kb-process')), false);
  assert.equal(existsSync(join(root, '.agents/skills/kb/SKILL.md')), true);
  assert.equal(existsSync(join(root, '.claude/skills/kb/SKILL.md')), true);

  // 2. Config files remove ao-kb, ensure kb is enabled, and preserve all unrelated keys.
  const cfgText = readFileSync(join(root, '.rhizome/config.yml'), 'utf8');
  assert.equal(cfgText.includes('ao-kb'), false);
  assert.match(cfgText, /- kb\b/);
  assert.match(cfgText, /- action-items\b/);
  assert.match(cfgText, /- compounding\b/);
  assert.match(cfgText, /links: wikilinks/);
  assert.match(cfgText, /code:\n  enabled: true/);

  const wfText = readFileSync(join(root, '.rhizome/workflows.yml'), 'utf8');
  assert.equal(wfText.includes('ao-kb'), false);
  assert.match(wfText, /enabled: \[action-items, kb\]/);
  assert.match(wfText, /workflow: agentic-engineering/);

  // 3. AGENTS.md and CLAUDE.md strip ao-kb block while preserving custom prose and kb block verbatim.
  const agentsText = readFileSync(join(root, 'AGENTS.md'), 'utf8');
  assert.equal(agentsText.includes('BEGIN RZM INIT TEMPLATE BLOCK: ao-kb'), false);
  assert.equal(agentsText.includes('Legacy ao-kb instructions'), false);
  assert.match(agentsText, /Keep this custom team note\./);
  assert.match(agentsText, /BEGIN RZM INIT TEMPLATE BLOCK: kb/);
  assert.match(agentsText, /Standalone kb instructions\./);

  const claudeText = readFileSync(join(root, 'CLAUDE.md'), 'utf8');
  assert.equal(claudeText.includes('BEGIN RZM INIT TEMPLATE BLOCK: ao-kb'), false);
  assert.match(claudeText, /BEGIN RZM INIT TEMPLATE BLOCK: kb/);
  assert.match(claudeText, /Standalone Claude kb block\./);

  // 4. 100% of authored notes & legacy _model/*.yaml files are preserved byte-for-byte.
  for (const [relPath, expectedContent] of Object.entries(authored)) {
    assert.equal(existsSync(join(root, relPath)), true, `authored file must survive migration: ${relPath}`);
    assert.equal(readFileSync(join(root, relPath), 'utf8'), expectedContent, `authored file must remain byte-identical: ${relPath}`);
  }

  // 5. Legacy _model/*.yaml files are reported for agent-guided conversion.
  assert.deepEqual(res.legacyModelFiles, [
    'artifacts/_assets/_model/features.yaml',
    'products/billing/artifacts/_assets/_model/screens.yaml',
  ]);
  assert.equal(
    res.nextSteps.some((step) => step.includes('artifacts/_assets/_model/features.yaml')),
    true,
  );

  // 6. Post-apply detection shows zero unmigratedStarterDetected (only preserved vault_config & legacyModelFiles).
  const postDet = detectAoKbSetup(root);
  assert.equal(postDet.unmigratedStarterDetected, false);
  assert.equal(postDet.moduleExists, false);
  assert.deepEqual(postDet.configFiles, []);
  assert.deepEqual(postDet.skillDirs, []);
  assert.deepEqual(postDet.managedDocs, []);
  assert.deepEqual(postDet.legacyModelFiles, [
    'artifacts/_assets/_model/features.yaml',
    'products/billing/artifacts/_assets/_model/screens.yaml',
  ]);
});

test('updateAddonConfigYaml and stripAoKbManagedBlock avoid duplicate kb entries and handle edge cases', () => {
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
