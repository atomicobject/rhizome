#!/usr/bin/env node
/**
 * Migrate an existing `ao-kb` repository to the standalone `kb` starter.
 *
 * Deterministic, zero-dependency Node 22+ ESM script.
 * - Defaults to `--dry-run` (makes ZERO filesystem writes unless `--apply` is passed).
 * - Cleans up `ao-kb` module/bindings, `ao-kb*` skill directories, `ao-kb` managed
 *   blocks in AGENTS.md / CLAUDE.md, and `ao-kb` entries in `.rhizome/config.yml` /
 *   `.rhizome/workflows.yml`.
 * - Preserves 100% of authored vault content (`assertions/`, `sources/`, `concepts/`,
 *   `artifacts/`, `model/`, `products/`, `MOCs/`, `.kb/config/vault.md`, and legacy
 *   `artifacts/_assets/_model/*.yaml` / `products/<slug>/artifacts/_assets/_model/*.yaml`).
 */
import { existsSync, lstatSync, readdirSync, readFileSync, realpathSync } from 'node:fs';
import { rm, writeFile } from 'node:fs/promises';
import { join, relative, resolve, sep } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { parseArgs } from 'node:util';

const AO_KB_BLOCK_RE =
  /(?:\r?\n)*<!-- BEGIN RZM INIT TEMPLATE BLOCK: ao-kb -->[\s\S]*?<!-- END RZM INIT TEMPLATE BLOCK: ao-kb -->[ \t]*(?:\r?\n)*/g;

const PRESERVED_VAULT_PATHS = Object.freeze([
  'assertions/',
  'sources/',
  'concepts/',
  'artifacts/',
  'model/',
  'products/',
  'MOCs/',
  '.kb/config/vault.md',
  'artifacts/_assets/_model/*.yaml',
  'products/*/artifacts/_assets/_model/*.yaml',
]);

const ADDON_SECTION_KEYS = new Set([
  'addons',
  'workflowTemplateAddons',
  'workflow_template_addons',
  'workflowTemplates',
  'workflow_templates',
  'templates',
]);

const ADDON_LIST_KEYS = new Set([
  'enabled',
  'templates',
  'workflowTemplates',
  'workflow_templates',
  'addons',
]);

function readTextIfExists(absPath) {
  try {
    return readFileSync(absPath, 'utf8');
  } catch (err) {
    if (err && err.code === 'ENOENT') return null;
    throw err;
  }
}

function listMatchingFiles(root, relDir, predicate) {
  const out = [];
  const startAbs = join(root, relDir);
  if (!existsSync(startAbs)) return out;
  function visit(dirAbs, relPrefix) {
    let entries;
    try {
      entries = readdirSync(dirAbs, { withFileTypes: true });
    } catch {
      return;
    }
    entries.sort((a, b) => a.name.localeCompare(b.name));
    for (const entry of entries) {
      if (entry.isSymbolicLink()) continue;
      const childRel = `${relPrefix}/${entry.name}`;
      if (entry.isDirectory()) {
        visit(join(dirAbs, entry.name), childRel);
      } else if (entry.isFile() && predicate(childRel)) {
        out.push(childRel);
      }
    }
  }
  try {
    const st = lstatSync(startAbs);
    if (st.isSymbolicLink() || !st.isDirectory()) return out;
  } catch {
    return out;
  }
  visit(startAbs, relDir);
  return out;
}

function listAoKbSkillDirs(root, baseRel) {
  const abs = join(root, baseRel);
  if (!existsSync(abs)) return [];
  let entries;
  try {
    entries = readdirSync(abs, { withFileTypes: true });
  } catch {
    return [];
  }
  const found = [];
  for (const entry of entries) {
    if (entry.isSymbolicLink()) continue;
    if (!entry.isDirectory()) continue;
    if (entry.name === 'ao-kb' || entry.name.startsWith('ao-kb-')) {
      found.push(`${baseRel}/${entry.name}`);
    }
  }
  return found.sort();
}

function unquoteYamlItem(raw) {
  const trimmed = raw.replace(/\s+#.*$/, '').trim();
  if (
    (trimmed.startsWith('"') && trimmed.endsWith('"') && trimmed.length >= 2) ||
    (trimmed.startsWith("'") && trimmed.endsWith("'") && trimmed.length >= 2)
  ) {
    return trimmed.slice(1, -1);
  }
  return trimmed;
}

/**
 * Inspects `.rhizome/config.yml` or `.rhizome/workflows.yml` for `ao-kb` entries in
 * workflow/addon lists and produces a lossless updated version removing `ao-kb` and
 * ensuring `kb` is present in enabled lists without touching unrelated keys.
 */
export function updateAddonConfigYaml(text) {
  if (typeof text !== 'string' || !text) {
    return { hasAoKb: false, changed: false, updated: text ?? '' };
  }
  const eol = text.includes('\r\n') ? '\r\n' : '\n';
  const hadTrailingNewline = text.endsWith('\n');
  const lines = text.replace(/\r\n/g, '\n').split('\n');
  if (hadTrailingNewline && lines[lines.length - 1] === '') lines.pop();

  let hasAoKb = false;
  let changed = false;

  // Track active YAML ancestor keys by indentation.
  const stack = []; // [{ indent, key }]
  const out = [];

  const inAddonContext = (currentKey) => {
    if (ADDON_SECTION_KEYS.has(currentKey)) return true;
    return stack.some((frame) => ADDON_SECTION_KEYS.has(frame.key));
  };

  let i = 0;
  while (i < lines.length) {
    const line = lines[i];
    const trimmed = line.trim();
    const indent = line.length - line.trimStart().length;

    if (!trimmed || trimmed.startsWith('#')) {
      out.push(line);
      i++;
      continue;
    }

    while (stack.length > 0 && stack[stack.length - 1].indent >= indent) {
      stack.pop();
    }

    const keyMatch = /^([A-Za-z_][A-Za-z0-9_-]*):(.*)$/.exec(trimmed);
    if (keyMatch) {
      const key = keyMatch[1];
      const rest = keyMatch[2];
      const restNoComment = rest.replace(/\s+#.*$/, '').trim();

      // Case 1: Inline flow list on an addon/template list key, e.g. `enabled: [ao-kb, compounding]`
      if (
        ADDON_LIST_KEYS.has(key) &&
        inAddonContext(key) &&
        restNoComment.startsWith('[') &&
        restNoComment.endsWith(']')
      ) {
        const inner = restNoComment.slice(1, -1).trim();
        const rawItems = inner ? inner.split(',').map((s) => s.trim()).filter(Boolean) : [];
        const vals = rawItems.map(unquoteYamlItem);
        if (vals.includes('ao-kb')) {
          hasAoKb = true;
          const nextItems = [];
          const seen = new Set();
          for (let k = 0; k < rawItems.length; k++) {
            const v = vals[k];
            if (v === 'ao-kb') continue;
            seen.add(v);
            nextItems.push(rawItems[k]);
          }
          if (!seen.has('kb')) {
            nextItems.push('kb');
          }
          const commentIdx = rest.indexOf('#');
          const trailingComment = commentIdx !== -1 ? ` ${rest.slice(commentIdx).trim()}` : '';
          out.push(`${' '.repeat(indent)}${key}: [${nextItems.join(', ')}]${trailingComment}`);
          changed = true;
          i++;
          continue;
        }
      }

      // Case 2: Block sequence directly under an addon/template list key (`enabled:`, `templates:`, etc.)
      if (ADDON_LIST_KEYS.has(key) && inAddonContext(key) && restNoComment === '') {
        // Scan ahead to find all sequence items belonging to this key.
        let j = i + 1;
        let seqIndent = null;
        const blockLines = [];
        while (j < lines.length) {
          const l = lines[j];
          const lt = l.trim();
          const ind = l.length - l.trimStart().length;
          if (!lt || lt.startsWith('#')) {
            blockLines.push({ line: l, isItem: false });
            j++;
            continue;
          }
          if (seqIndent === null) {
            if (ind >= indent && (lt === '-' || lt.startsWith('- '))) {
              seqIndent = ind;
            } else {
              break;
            }
          }
          if (ind !== seqIndent || !(lt === '-' || lt.startsWith('- '))) {
            break;
          }
          const itemRaw = lt.slice(2);
          blockLines.push({ line: l, isItem: true, indent: ind, value: unquoteYamlItem(itemRaw) });
          j++;
        }

        const itemValues = blockLines.filter((b) => b.isItem).map((b) => b.value);
        if (itemValues.includes('ao-kb')) {
          hasAoKb = true;
          changed = true;
          const alreadyHasKb = itemValues.includes('kb');
          let replacedWithKb = alreadyHasKb;
          out.push(line);
          for (const b of blockLines) {
            if (b.isItem && b.value === 'ao-kb') {
              if (!replacedWithKb) {
                out.push(`${' '.repeat(b.indent)}- kb`);
                replacedWithKb = true;
              }
              continue;
            }
            out.push(b.line);
          }
          i = j;
          continue;
        }
      }

      stack.push({ indent, key });
    }

    out.push(line);
    i++;
  }

  const updated = out.join(eol) + (hadTrailingNewline ? eol : '');
  return { hasAoKb, changed, updated };
}

/**
 * Strips the managed `ao-kb` block from AGENTS.md or CLAUDE.md, preserving all other
 * content and any `kb` managed block verbatim.
 */
export function stripAoKbManagedBlock(text) {
  if (typeof text !== 'string' || !text.includes('<!-- BEGIN RZM INIT TEMPLATE BLOCK: ao-kb -->')) {
    return { hasBlock: false, changed: false, updated: text ?? '' };
  }
  const eol = text.includes('\r\n') ? '\r\n' : '\n';
  const hadTrailingNewline = text.endsWith('\n');
  let updated = text.replace(AO_KB_BLOCK_RE, `${eol}${eol}`);
  updated = updated.replace(/^(?:\r?\n)+/, '');
  updated = updated.replace(/(?:\r?\n){3,}/g, `${eol}${eol}`);
  updated = updated.replace(/(?:\r?\n)+$/, hadTrailingNewline ? eol : '');
  return { hasBlock: true, changed: updated !== text, updated };
}

/**
 * Inspects a repository for any unmigrated `ao-kb` artifacts, config references,
 * skill directories, managed doc blocks, `.kb/config/vault.md`, and legacy `_model/*.yaml`.
 * Pure read-only — makes zero writes.
 */
export function detectAoKbSetup(root) {
  const absRoot = resolve(root);
  const findings = [];
  const plannedActions = [];

  // 1. .rhizome/modules/ao-kb/
  const moduleRel = '.rhizome/modules/ao-kb';
  const moduleAbs = join(absRoot, moduleRel);
  const moduleExists = existsSync(moduleAbs);
  const moduleArtifacts = [];
  if (moduleExists) {
    for (const sub of [
      'bindings',
      'ontology/ao-model.generated.graphql',
      'ontology/ao-knowledge.generated.graphql',
    ]) {
      if (existsSync(join(moduleAbs, sub))) {
        moduleArtifacts.push(`${moduleRel}/${sub}`);
      }
    }
    findings.push({
      kind: 'module',
      path: moduleRel,
      artifacts: moduleArtifacts,
      message: `Found legacy ao-kb module at ${moduleRel}${moduleArtifacts.length ? ` (including ${moduleArtifacts.join(', ')})` : ''}.`,
    });
    plannedActions.push({
      action: 'remove_dir',
      path: moduleRel,
      reason: 'Remove legacy ao-kb module directory and compiled bindings so kb ontology types do not collide.',
    });
  }

  // 2. .rhizome/config.yml & .rhizome/workflows.yml
  const configFiles = [];
  for (const rel of ['.rhizome/config.yml', '.rhizome/workflows.yml']) {
    const text = readTextIfExists(join(absRoot, rel));
    if (text === null) continue;
    const inspected = updateAddonConfigYaml(text);
    if (inspected.hasAoKb) {
      configFiles.push(rel);
      findings.push({
        kind: 'config',
        path: rel,
        message: `Found ao-kb enabled in ${rel}.`,
      });
      plannedActions.push({
        action: 'update_config',
        path: rel,
        reason: `Remove ao-kb from enabled addons/templates in ${rel} and ensure kb is enabled without modifying other keys.`,
      });
    }
  }

  // 3. .agents/skills/ao-kb* & .claude/skills/ao-kb*
  const skillDirs = [
    ...listAoKbSkillDirs(absRoot, '.agents/skills'),
    ...listAoKbSkillDirs(absRoot, '.claude/skills'),
  ];
  for (const dir of skillDirs) {
    findings.push({
      kind: 'skill',
      path: dir,
      message: `Found legacy ao-kb skill directory at ${dir}.`,
    });
    plannedActions.push({
      action: 'remove_dir',
      path: dir,
      reason: `Remove legacy ao-kb skill directory ${dir}.`,
    });
  }

  // 4. AGENTS.md & CLAUDE.md managed blocks
  const managedDocs = [];
  for (const rel of ['AGENTS.md', 'CLAUDE.md']) {
    const text = readTextIfExists(join(absRoot, rel));
    if (text === null) continue;
    const inspected = stripAoKbManagedBlock(text);
    if (inspected.hasBlock) {
      managedDocs.push(rel);
      findings.push({
        kind: 'managed_doc_block',
        path: rel,
        message: `Found managed ao-kb block in ${rel}.`,
      });
      plannedActions.push({
        action: 'strip_managed_block',
        path: rel,
        reason: `Strip <!-- BEGIN RZM INIT TEMPLATE BLOCK: ao-kb --> ... <!-- END RZM INIT TEMPLATE BLOCK: ao-kb --> from ${rel}, preserving all other content and any kb block.`,
      });
    }
  }

  // 5. .kb/config/vault.md (always preserved)
  const vaultConfigRel = '.kb/config/vault.md';
  const hasVaultConfig = existsSync(join(absRoot, vaultConfigRel));
  if (hasVaultConfig) {
    findings.push({
      kind: 'vault_config',
      path: vaultConfigRel,
      preserved: true,
      message: `Detected legacy toolkit config ${vaultConfigRel} (preserved untouched; standalone kb does not require it).`,
    });
  }

  // 6. Legacy _model/*.yaml files (always preserved; flagged for agent-guided conversion)
  const legacyModelFiles = [
    ...listMatchingFiles(absRoot, 'artifacts/_assets/_model', (rel) => /\.ya?ml$/i.test(rel)),
  ];
  const productsAbs = join(absRoot, 'products');
  if (existsSync(productsAbs)) {
    try {
      const entries = readdirSync(productsAbs, { withFileTypes: true }).sort((a, b) =>
        a.name.localeCompare(b.name),
      );
      for (const entry of entries) {
        if (entry.isSymbolicLink() || !entry.isDirectory()) continue;
        legacyModelFiles.push(
          ...listMatchingFiles(
            absRoot,
            `products/${entry.name}/artifacts/_assets/_model`,
            (rel) => /\.ya?ml$/i.test(rel),
          ),
        );
      }
    } catch {
      /* ignore unreadable products dir */
    }
  }
  for (const rel of legacyModelFiles) {
    findings.push({
      kind: 'legacy_model_file',
      path: rel,
      preserved: true,
      message: `Detected legacy toolkit model file ${rel} (preserved; convert into model/*.yaml via agent-guided migration).`,
    });
  }

  const unmigratedStarterDetected =
    moduleExists || configFiles.length > 0 || skillDirs.length > 0 || managedDocs.length > 0;
  const detected = unmigratedStarterDetected || hasVaultConfig || legacyModelFiles.length > 0;

  return {
    root: absRoot,
    detected,
    unmigratedStarterDetected,
    moduleExists,
    moduleArtifacts,
    configFiles,
    skillDirs,
    managedDocs,
    hasVaultConfig,
    legacyModelFiles,
    findings,
    plannedActions,
    preserved: [...PRESERVED_VAULT_PATHS],
  };
}

function assertInsideRoot(absRoot, relPath) {
  const target = resolve(absRoot, relPath);
  const rel = relative(absRoot, target);
  if (!rel || rel === '..' || rel.startsWith(`..${sep}`) || resolve(absRoot, rel) !== target) {
    throw new Error(`migrate_path_escape: refusing to touch path outside root (${relPath})`);
  }
  return target;
}

/**
 * Runs migration detection (dry-run) or applies the cleanup plan (`apply: true`).
 */
export async function migrateFromAoKb(root, { apply = false } = {}) {
  const absRoot = resolve(root);
  const detection = detectAoKbSetup(absRoot);

  const appliedActions = [];

  if (apply) {
    // 1. Remove .rhizome/modules/ao-kb
    if (detection.moduleExists) {
      const target = assertInsideRoot(absRoot, '.rhizome/modules/ao-kb');
      await rm(target, { recursive: true, force: true });
      appliedActions.push({ action: 'removed_dir', path: '.rhizome/modules/ao-kb' });
    }

    // 2. Remove .agents/skills/ao-kb* and .claude/skills/ao-kb*
    for (const dir of detection.skillDirs) {
      const target = assertInsideRoot(absRoot, dir);
      await rm(target, { recursive: true, force: true });
      appliedActions.push({ action: 'removed_dir', path: dir });
    }

    // 3. Update .rhizome/config.yml and .rhizome/workflows.yml
    for (const rel of detection.configFiles) {
      const target = assertInsideRoot(absRoot, rel);
      const current = readTextIfExists(target);
      if (current === null) continue;
      const res = updateAddonConfigYaml(current);
      if (res.changed) {
        await writeFile(target, res.updated, 'utf8');
        appliedActions.push({ action: 'updated_config', path: rel });
      }
    }

    // 4. Strip managed ao-kb block from AGENTS.md and CLAUDE.md
    for (const rel of detection.managedDocs) {
      const target = assertInsideRoot(absRoot, rel);
      const current = readTextIfExists(target);
      if (current === null) continue;
      const res = stripAoKbManagedBlock(current);
      if (res.changed) {
        await writeFile(target, res.updated, 'utf8');
        appliedActions.push({ action: 'stripped_managed_block', path: rel });
      }
    }
  }

  const nextSteps = [];
  if (!apply && detection.plannedActions.length > 0) {
    nextSteps.push('Review the planned cleanup actions above, then run with --apply to execute them.');
  }
  if (detection.unmigratedStarterDetected || appliedActions.length > 0) {
    nextSteps.push(
      'If `rzm` is available, run `rzm init --add-addon kb --remove-addon ao-kb` to reconcile managed starter files.',
    );
    nextSteps.push('Run `rzm index` to rebuild the Rhizome index with the standalone `kb` ontology.');
  }
  if (detection.legacyModelFiles.length > 0) {
    nextSteps.push(
      `Perform agent-guided conversion of ${detection.legacyModelFiles.length} legacy _model/*.yaml file(s) into model/*.yaml (or products/<slug>/model/*.yaml): ${detection.legacyModelFiles.join(', ')}`,
    );
  }
  if (nextSteps.length === 0) {
    nextSteps.push('No ao-kb migration work needed. Standalone kb is clean.');
  }

  return {
    ok: true,
    mode: apply ? 'apply' : 'dry-run',
    root: absRoot,
    detected: detection.detected,
    unmigratedStarterDetected: detection.unmigratedStarterDetected,
    findings: detection.findings,
    plannedActions: detection.plannedActions,
    appliedActions,
    preserved: detection.preserved,
    legacyModelFiles: detection.legacyModelFiles,
    hasVaultConfig: detection.hasVaultConfig,
    nextSteps,
  };
}

function formatHumanReport(result) {
  const lines = [];
  lines.push(`KB Migration (${result.mode}) — ${result.root}`);
  lines.push('');

  if (!result.detected) {
    lines.push('No unmigrated ao-kb setup detected.');
    return `${lines.join('\n')}\n`;
  }

  lines.push(`Detected artifacts (${result.findings.length}):`);
  for (const f of result.findings) {
    lines.push(`  - [${f.kind}] ${f.path}: ${f.message}`);
  }
  lines.push('');

  if (result.mode === 'dry-run') {
    lines.push(`Planned cleanup actions on --apply (${result.plannedActions.length}):`);
    if (result.plannedActions.length === 0) {
      lines.push('  (none)');
    } else {
      for (const a of result.plannedActions) {
        lines.push(`  - ${a.action}: ${a.path} — ${a.reason}`);
      }
    }
  } else {
    lines.push(`Applied actions (${result.appliedActions.length}):`);
    if (result.appliedActions.length === 0) {
      lines.push('  (none)');
    } else {
      for (const a of result.appliedActions) {
        lines.push(`  - ${a.action}: ${a.path}`);
      }
    }
  }
  lines.push('');

  lines.push('Preserved vault content (untouched):');
  lines.push(`  ${result.preserved.join(', ')}`);
  if (result.legacyModelFiles.length > 0) {
    lines.push('');
    lines.push(`Legacy _model/*.yaml files requiring agent-guided conversion (${result.legacyModelFiles.length}):`);
    for (const file of result.legacyModelFiles) {
      lines.push(`  - ${file}`);
    }
  }
  lines.push('');
  lines.push('Next steps:');
  for (const step of result.nextSteps) {
    lines.push(`  - ${step}`);
  }
  return `${lines.join('\n')}\n`;
}

function readStdinJson() {
  try {
    if (process.stdin.isTTY) return {};
    const raw = readFileSync(0, 'utf8').trim();
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      throw new Error('migrate_input: expected a JSON object on stdin');
    }
    return parsed;
  } catch (err) {
    if (err && (err.code === 'EAGAIN' || err.code === 'EOF')) return {};
    throw err;
  }
}

async function main() {
  const { values: flags } = parseArgs({
    allowPositionals: false,
    options: {
      root: { type: 'string' },
      'dry-run': { type: 'boolean' },
      apply: { type: 'boolean' },
      json: { type: 'boolean' },
    },
  });

  const stdinInput = readStdinJson();
  const hasStdinInput = Object.keys(stdinInput).length > 0;
  const dryRunExplicit = Boolean(flags['dry-run'] ?? stdinInput['dry-run'] ?? stdinInput.dryRun);
  const applyExplicit = Boolean(flags.apply ?? stdinInput.apply);
  if (dryRunExplicit && applyExplicit) {
    throw new Error('migrate_usage: choose either --dry-run or --apply, not both');
  }
  const apply = applyExplicit && !dryRunExplicit;
  const asJson = Boolean(flags.json ?? stdinInput.json ?? hasStdinInput);
  const root = flags.root ?? stdinInput.root ?? process.cwd();

  const result = await migrateFromAoKb(root, { apply });
  if (asJson) {
    process.stdout.write(`${JSON.stringify(result, null, 2)}\n`);
  } else {
    process.stdout.write(formatHumanReport(result));
  }
}

function isDirectMain() {
  if (!process.argv[1]) return false;
  try {
    const selfUrl = pathToFileURL(realpathSync(fileURLToPath(import.meta.url))).href;
    const argUrl = pathToFileURL(realpathSync(process.argv[1])).href;
    return process.platform === 'win32'
      ? selfUrl.toLowerCase() === argUrl.toLowerCase()
      : selfUrl === argUrl;
  } catch {
    return false;
  }
}

if (isDirectMain()) {
  main().catch((err) => {
    const message = err instanceof Error ? err.message : String(err);
    process.stderr.write(`${message}\n`);
    process.exitCode = 1;
  });
}
