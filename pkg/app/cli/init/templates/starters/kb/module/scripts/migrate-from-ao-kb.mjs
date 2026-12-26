#!/usr/bin/env node
/**
 * Migrate an existing `ao-kb` repository to the standalone `kb` starter.
 *
 *   migrate-from-ao-kb.mjs [--dry-run] [--root DIR]     prints the plan as JSON and writes nothing
 *   migrate-from-ao-kb.mjs --apply [--root DIR]         carries it out
 *
 * Deterministic, zero-dependency Node 22+ ESM script.
 * - Defaults to `--dry-run` (makes ZERO filesystem writes unless `--apply` is passed).
 * - Never writes `.rhizome/config.yml`, `.rhizome/workflows.yml`, `AGENTS.md`, or `CLAUDE.md`
 *   directly; delegates starter/config/managed-doc updates to `rzm init --remove-addon ao-kb --add-addon kb`
 *   so every config write shares `repoconfig.LockLocalConfig` and atomic publication.
 * - Never deletes locally edited or unrecorded files; verifies every file under `.rhizome/modules/ao-kb/`
 *   and `.agents/skills/ao-kb*` / `.claude/skills/ao-kb*` against `.rhizome/generated-files.yml`
 *   fingerprints (plus the narrow runtime-generated AO binding artifact allowlist) and prunes only
 *   empty directories bottom-up.
 * - Verifies every parent directory and target segment via `lstatSync` + `realpathSync` so symlinks
 *   (such as a shared `.agents/skills` or `.rhizome` link) can never reach outside the repository.
 * - Preserves 100% of authored vault content (`assertions/`, `sources/`, `concepts/`,
 *   `artifacts/`, `model/`, `products/`, `MOCs/`, `.kb/config/vault.md`, and legacy
 *   `artifacts/_assets/_model/*.yaml` / `products/<slug>/artifacts/_assets/_model/*.yaml`).
 */
import { execFile } from 'node:child_process';
import { createHash } from 'node:crypto';
import { existsSync, lstatSync, readdirSync, readFileSync, realpathSync } from 'node:fs';
import { rmdir, unlink } from 'node:fs/promises';
import { isAbsolute, join, relative, resolve, sep } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { parseArgs, promisify } from 'node:util';
import { askedForHelp } from './lib/help.mjs';

const execFileAsync = promisify(execFile);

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

const RUNTIME_AO_BINDING_EXACT = new Set([
  '.rhizome/modules/ao-kb/ontology/ao-model.generated.graphql',
  '.rhizome/modules/ao-kb/ontology/ao-knowledge.generated.graphql',
  '.rhizome/modules/ao-kb/bindings/selection.json',
  '.rhizome/modules/ao-kb/bindings/manifest.json',
  '.rhizome/modules/ao-kb/bindings/refresh.lock',
]);

const RUNTIME_AO_BINDING_VIEW_RE =
  /^\.rhizome\/modules\/ao-kb\/views\/knowledge\/AOKBModel_[^/]+\.yaml$/;

const INIT_MANAGED_PATHS = Object.freeze([
  '.rhizome',
  '.rhizome/config.yml',
  '.rhizome/workflows.yml',
  '.rhizome/generated-files.yml',
  '.rhizome/ignore',
  '.rhizome/modules',
  '.rhizome/modules/ao-kb',
  '.rhizome/modules/kb',
  '.agents',
  '.agents/skills',
  '.agents/skills/kb',
  '.agents/skills/rhizome',
  '.claude',
  '.claude/skills',
  '.claude/skills/kb',
  '.claude/skills/rhizome',
  '.claude/commands',
  '.claude/prompts',
  '.claude/settings.json',
  '.codex',
  '.codex/commands',
  '.codex/prompts',
  '.codex/config.toml',
  '.cursor',
  '.cursor/rules',
  '.cursor/rules/rhizome.mdc',
  '.cursor/commands',
  'AGENTS.md',
  'CLAUDE.md',
  '.gitignore',
  '.obsidianignore',
  'docs',
  'docs/reference',
  'docs/reference/guides',
  'docs/reference/guides/kb.md',
  'docs/reference/guides/ao-kb.md',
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

/**
 * Computes the exact 16-hex-char SHA-256 content fingerprint matching
 * `pkg/app/cli/init/generated_files.go:contentFingerprint`.
 */
export function contentFingerprint(content) {
  const raw = Buffer.isBuffer(content) ? content : Buffer.from(String(content ?? ''), 'utf8');
  const out = [];
  for (let i = 0; i < raw.length; i++) {
    if (raw[i] === 0x0d && i + 1 < raw.length && raw[i + 1] === 0x0a) continue;
    out.push(raw[i]);
  }
  while (out.length > 0 && out[out.length - 1] === 0x0a) out.pop();
  out.push(0x0a);
  return createHash('sha256').update(Buffer.from(out)).digest('hex').slice(0, 16);
}

/**
 * Validates that every existing segment along `relPath` is a non-symlink whose
 * realpath stays strictly inside `realpathSync(absRoot)`. Throws on escape or symlink.
 */
export function resolveContainedPath(absRoot, relPath) {
  const realRoot = realpathSync(absRoot);
  const rawRel = String(relPath ?? '').replace(/\\/g, '/');
  if (!rawRel || rawRel.startsWith('/') || /^[A-Za-z]:\//.test(rawRel)) {
    throw new Error(`migrate_path_escape: refusing absolute or empty path (${relPath})`);
  }
  const segments = rawRel.split('/').filter(Boolean);
  if (segments.length === 0 || segments.some((s) => s === '.' || s === '..')) {
    throw new Error(`migrate_path_escape: refusing traversal path (${relPath})`);
  }

  let cur = absRoot;
  for (let idx = 0; idx < segments.length; idx++) {
    cur = join(cur, segments[idx]);
    let st;
    try {
      st = lstatSync(cur);
    } catch (err) {
      if (err && err.code === 'ENOENT') {
        return { abs: cur, real: null, exists: false, isDir: false, isFile: false };
      }
      throw err;
    }
    if (st.isSymbolicLink()) {
      const prefix = segments.slice(0, idx + 1).join('/');
      throw new Error(`migrate_symlink_escape: refusing symlink segment (${prefix})`);
    }
    const realCur = realpathSync(cur);
    const relToRoot = relative(realRoot, realCur);
    if (!relToRoot || relToRoot === '..' || relToRoot.startsWith(`..${sep}`) || isAbsolute(relToRoot)) {
      const prefix = segments.slice(0, idx + 1).join('/');
      throw new Error(`migrate_path_escape: resolved path escapes repository root (${prefix})`);
    }
    if (idx === segments.length - 1) {
      return {
        abs: cur,
        real: realCur,
        exists: true,
        isDir: st.isDirectory(),
        isFile: st.isFile(),
      };
    }
    if (!st.isDirectory()) {
      return { abs: join(absRoot, ...segments), real: null, exists: false, isDir: false, isFile: false };
    }
  }
  return { abs: cur, real: null, exists: false, isDir: false, isFile: false };
}

function inspectContainedPath(absRoot, relPath) {
  try {
    return { ...resolveContainedPath(absRoot, relPath), escaped: false, escapeReason: null };
  } catch (err) {
    return {
      abs: null,
      real: null,
      exists: false,
      isDir: false,
      isFile: false,
      escaped: true,
      escapeReason: err instanceof Error ? err.message : String(err),
    };
  }
}

function readContainedText(absRoot, relPath) {
  const info = inspectContainedPath(absRoot, relPath);
  if (info.escaped) return { text: null, escaped: true, escapeReason: info.escapeReason };
  if (!info.exists || !info.isFile) return { text: null, escaped: false, escapeReason: null };
  try {
    return { text: readFileSync(info.abs, 'utf8'), escaped: false, escapeReason: null };
  } catch (err) {
    if (err && err.code === 'ENOENT') return { text: null, escaped: false, escapeReason: null };
    throw err;
  }
}

function unquoteYamlScalar(raw) {
  const trimmed = raw.trim();
  if (
    (trimmed.startsWith('"') && trimmed.endsWith('"') && trimmed.length >= 2) ||
    (trimmed.startsWith("'") && trimmed.endsWith("'") && trimmed.length >= 2)
  ) {
    return trimmed.slice(1, -1);
  }
  return trimmed;
}

/**
 * Parses `.rhizome/generated-files.yml`'s `written:` fingerprint map.
 * Fails closed (`readable: false`, empty map) if missing, symlinked, or malformed.
 */
export function loadGeneratedFilesRecord(absRoot) {
  const relPath = '.rhizome/generated-files.yml';
  const info = inspectContainedPath(absRoot, relPath);
  if (info.escaped || !info.exists || !info.isFile) {
    return {
      present: info.exists,
      readable: false,
      escaped: info.escaped,
      escapeReason: info.escapeReason,
      written: new Map(),
    };
  }

  let text;
  try {
    text = readFileSync(info.abs, 'utf8');
  } catch {
    return { present: true, readable: false, escaped: false, escapeReason: null, written: new Map() };
  }

  if (/^<{7}\s|^={7}$|^>{7}\s/m.test(text)) {
    return { present: true, readable: false, escaped: false, escapeReason: null, written: new Map() };
  }

  const written = new Map();
  const lines = text.replace(/\r\n/g, '\n').split('\n');
  let inWritten = false;
  let writtenIndent = -1;

  for (const rawLine of lines) {
    const trimmed = rawLine.trim();
    if (!trimmed || trimmed.startsWith('#')) continue;
    const indent = rawLine.length - rawLine.trimStart().length;

    if (indent === 0) {
      if (trimmed === 'written:' || trimmed === 'written: {}') {
        inWritten = trimmed === 'written:';
        writtenIndent = -1;
        continue;
      }
      inWritten = false;
      continue;
    }

    if (!inWritten) continue;
    if (writtenIndent === -1) writtenIndent = indent;
    if (indent !== writtenIndent) continue;

    // Parse `<key>: <fingerprint>` where key may be single- or double-quoted.
    let key = '';
    let val = '';
    if (trimmed.startsWith('"') || trimmed.startsWith("'")) {
      const q = trimmed[0];
      let endIdx = -1;
      for (let i = 1; i < trimmed.length; i++) {
        if (trimmed[i] === '\\' && q === '"') {
          i++;
          continue;
        }
        if (trimmed[i] === q) {
          endIdx = i;
          break;
        }
      }
      if (endIdx === -1 || trimmed[endIdx + 1] !== ':') {
        return { present: true, readable: false, escaped: false, escapeReason: null, written: new Map() };
      }
      key = trimmed.slice(1, endIdx).replace(/\\"/g, '"').replace(/\\\\/g, '\\');
      val = unquoteYamlScalar(trimmed.slice(endIdx + 2).replace(/\s+#.*$/, ''));
    } else {
      const colonIdx = trimmed.indexOf(':');
      if (colonIdx === -1) {
        return { present: true, readable: false, escaped: false, escapeReason: null, written: new Map() };
      }
      key = trimmed.slice(0, colonIdx).trim();
      val = unquoteYamlScalar(trimmed.slice(colonIdx + 1).replace(/\s+#.*$/, ''));
    }
    if (key && val) {
      written.set(key.replace(/\\/g, '/'), val);
    }
  }

  return { present: true, readable: true, escaped: false, escapeReason: null, written };
}

export function isRuntimeAoBindingArtifact(relPath) {
  const norm = String(relPath ?? '').replace(/\\/g, '/');
  return RUNTIME_AO_BINDING_EXACT.has(norm) || RUNTIME_AO_BINDING_VIEW_RE.test(norm);
}

function classifyLegacyFile(absRoot, relPath, generatedRecord) {
  const info = resolveContainedPath(absRoot, relPath);
  if (!info.exists || !info.isFile) {
    return { removable: false, classification: 'missing' };
  }
  if (isRuntimeAoBindingArtifact(relPath)) {
    return { removable: true, classification: 'runtime_binding_artifact' };
  }
  const recorded = generatedRecord?.readable ? generatedRecord.written.get(relPath) : undefined;
  if (recorded) {
    const actual = contentFingerprint(readFileSync(info.abs));
    if (actual === recorded) {
      return { removable: true, classification: 'unedited_recorded' };
    }
    return { removable: false, classification: 'locally_edited' };
  }
  return { removable: false, classification: 'unrecorded_file' };
}

function listContainedFilesUnder(absRoot, relDir, predicate = () => true) {
  const files = [];
  const skippedSymlinks = [];
  const startInfo = inspectContainedPath(absRoot, relDir);
  if (startInfo.escaped) {
    skippedSymlinks.push({ path: relDir, reason: startInfo.escapeReason });
    return { files, skippedSymlinks };
  }
  if (!startInfo.exists || !startInfo.isDir) {
    return { files, skippedSymlinks };
  }

  function visit(dirAbs, relPrefix) {
    let entries;
    try {
      entries = readdirSync(dirAbs, { withFileTypes: true });
    } catch {
      return;
    }
    entries.sort((a, b) => a.name.localeCompare(b.name));
    for (const entry of entries) {
      const childRel = `${relPrefix}/${entry.name}`;
      if (entry.isSymbolicLink()) {
        skippedSymlinks.push({
          path: childRel,
          reason: `migrate_symlink_escape: refusing symlink segment (${childRel})`,
        });
        continue;
      }
      const childInfo = inspectContainedPath(absRoot, childRel);
      if (childInfo.escaped) {
        skippedSymlinks.push({ path: childRel, reason: childInfo.escapeReason });
        continue;
      }
      if (childInfo.isDir) {
        visit(childInfo.abs, childRel);
      } else if (childInfo.isFile && predicate(childRel)) {
        files.push(childRel);
      }
    }
  }

  visit(startInfo.abs, relDir);
  return { files, skippedSymlinks };
}

function listAoKbSkillDirs(absRoot, baseRel) {
  const baseInfo = inspectContainedPath(absRoot, baseRel);
  if (baseInfo.escaped) {
    return {
      dirs: [],
      skippedSymlinks: [{ path: baseRel, reason: baseInfo.escapeReason }],
    };
  }
  if (!baseInfo.exists || !baseInfo.isDir) {
    return { dirs: [], skippedSymlinks: [] };
  }
  let entries;
  try {
    entries = readdirSync(baseInfo.abs, { withFileTypes: true });
  } catch {
    return { dirs: [], skippedSymlinks: [] };
  }
  const dirs = [];
  const skippedSymlinks = [];
  for (const entry of entries) {
    if (entry.name !== 'ao-kb' && !entry.name.startsWith('ao-kb-')) continue;
    const childRel = `${baseRel}/${entry.name}`;
    if (entry.isSymbolicLink()) {
      skippedSymlinks.push({
        path: childRel,
        reason: `migrate_symlink_escape: refusing symlink segment (${childRel})`,
      });
      continue;
    }
    const childInfo = inspectContainedPath(absRoot, childRel);
    if (childInfo.escaped) {
      skippedSymlinks.push({ path: childRel, reason: childInfo.escapeReason });
      continue;
    }
    if (childInfo.isDir) {
      dirs.push(childRel);
    }
  }
  return { dirs: dirs.sort(), skippedSymlinks };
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
 * Pure read-only inspector / transformer for `.rhizome/config.yml` or `.rhizome/workflows.yml`
 * addon lists. Note: `migrateFromAoKb --apply` never writes config files directly; it delegates
 * config updates to `rzm init --remove-addon ao-kb --add-addon kb` under `repoconfig.LockLocalConfig`.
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

  const stack = [];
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

      if (ADDON_LIST_KEYS.has(key) && inAddonContext(key) && restNoComment === '') {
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
 * Pure read-only inspector / transformer for the managed `ao-kb` block in AGENTS.md or CLAUDE.md.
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

function dedupeSkippedSymlinks(list) {
  const seen = new Set();
  const out = [];
  for (const item of list) {
    if (!item || seen.has(item.path)) continue;
    seen.add(item.path);
    out.push(item);
  }
  return out;
}

/**
 * Checks every path/parent that `rzm init --remove-addon ao-kb --add-addon kb` may
 * read, create, update, or remove. Any symlinked parent or target escaping the
 * repository root blocks `migrateFromAoKb --apply` before `rzm init` is invoked.
 */
export function checkInitManagedPaths(absRoot, generatedRecord = null) {
  const unsafe = [];
  const candidates = new Set(INIT_MANAGED_PATHS);
  const record = generatedRecord ?? loadGeneratedFilesRecord(absRoot);
  if (record?.escaped) {
    unsafe.push({ path: '.rhizome/generated-files.yml', reason: record.escapeReason });
  }
  if (record?.readable) {
    for (const key of record.written.keys()) {
      const rel = key.split('#')[0];
      if (rel) candidates.add(rel);
    }
  }
  for (const rel of candidates) {
    const info = inspectContainedPath(absRoot, rel);
    if (info.escaped) {
      unsafe.push({ path: rel, reason: info.escapeReason });
    }
  }
  return dedupeSkippedSymlinks(unsafe);
}

/**
 * Inspects a repository for any unmigrated `ao-kb` artifacts, config references,
 * skill directories, managed doc blocks, `.kb/config/vault.md`, and legacy `_model/*.yaml`.
 * Pure read-only — makes zero writes and refuses to follow symlinks outside the repository.
 */
export function detectAoKbSetup(root) {
  const absRoot = resolve(root);
  const findings = [];
  const plannedActions = [];
  const preservedLocalEdits = [];
  const removableLegacyFiles = [];

  const generatedRecord = loadGeneratedFilesRecord(absRoot);
  const skippedSymlinks = [...checkInitManagedPaths(absRoot, generatedRecord)];

  // 1. .rhizome/modules/ao-kb/
  const moduleRel = '.rhizome/modules/ao-kb';
  const moduleInfo = inspectContainedPath(absRoot, moduleRel);
  const moduleExists = !moduleInfo.escaped && moduleInfo.exists && moduleInfo.isDir;
  const moduleArtifacts = [];
  if (moduleInfo.escaped) {
    skippedSymlinks.push({ path: moduleRel, reason: moduleInfo.escapeReason });
  } else if (moduleExists) {
    for (const sub of [
      'bindings',
      'ontology/ao-model.generated.graphql',
      'ontology/ao-knowledge.generated.graphql',
    ]) {
      const subInfo = inspectContainedPath(absRoot, `${moduleRel}/${sub}`);
      if (!subInfo.escaped && subInfo.exists) {
        moduleArtifacts.push(`${moduleRel}/${sub}`);
      }
    }
    const { files: modFiles, skippedSymlinks: modSymlinks } = listContainedFilesUnder(absRoot, moduleRel);
    skippedSymlinks.push(...modSymlinks);
    for (const rel of modFiles) {
      const cls = classifyLegacyFile(absRoot, rel, generatedRecord);
      if (cls.removable) {
        removableLegacyFiles.push({ path: rel, classification: cls.classification });
      } else {
        preservedLocalEdits.push({ path: rel, reason: cls.classification });
      }
    }
    findings.push({
      kind: 'module',
      path: moduleRel,
      artifacts: moduleArtifacts,
      message: `Found legacy ao-kb module at ${moduleRel}${moduleArtifacts.length ? ` (including ${moduleArtifacts.join(', ')})` : ''}.`,
    });
  }

  // 2. .rhizome/config.yml & .rhizome/workflows.yml (read-only detection)
  const configFiles = [];
  for (const rel of ['.rhizome/config.yml', '.rhizome/workflows.yml']) {
    const read = readContainedText(absRoot, rel);
    if (read.escaped) {
      skippedSymlinks.push({ path: rel, reason: read.escapeReason });
      continue;
    }
    if (read.text === null) continue;
    const inspected = updateAddonConfigYaml(read.text);
    if (inspected.hasAoKb) {
      configFiles.push(rel);
      findings.push({
        kind: 'config',
        path: rel,
        message: `Found ao-kb enabled in ${rel}.`,
      });
    }
  }

  // 3. .agents/skills/ao-kb* & .claude/skills/ao-kb*
  const skillDirs = [];
  for (const baseRel of ['.agents/skills', '.claude/skills']) {
    const res = listAoKbSkillDirs(absRoot, baseRel);
    skippedSymlinks.push(...res.skippedSymlinks);
    for (const dir of res.dirs) {
      skillDirs.push(dir);
      const { files: skFiles, skippedSymlinks: skSymlinks } = listContainedFilesUnder(absRoot, dir);
      skippedSymlinks.push(...skSymlinks);
      for (const rel of skFiles) {
        const cls = classifyLegacyFile(absRoot, rel, generatedRecord);
        if (cls.removable) {
          removableLegacyFiles.push({ path: rel, classification: cls.classification });
        } else {
          preservedLocalEdits.push({ path: rel, reason: cls.classification });
        }
      }
      findings.push({
        kind: 'skill',
        path: dir,
        message: `Found legacy ao-kb skill directory at ${dir}.`,
      });
    }
  }

  // 4. AGENTS.md & CLAUDE.md managed blocks (read-only detection)
  const managedDocs = [];
  for (const rel of ['AGENTS.md', 'CLAUDE.md']) {
    const read = readContainedText(absRoot, rel);
    if (read.escaped) {
      skippedSymlinks.push({ path: rel, reason: read.escapeReason });
      continue;
    }
    if (read.text === null) continue;
    const inspected = stripAoKbManagedBlock(read.text);
    if (inspected.hasBlock) {
      managedDocs.push(rel);
      findings.push({
        kind: 'managed_doc_block',
        path: rel,
        message: `Found managed ao-kb block in ${rel}.`,
      });
    }
  }

  // Plan locked rzm init handoff whenever any starter/config/skill/managed-doc artifact exists.
  const needsRzmInit =
    moduleExists || configFiles.length > 0 || skillDirs.length > 0 || managedDocs.length > 0;
  if (needsRzmInit) {
    plannedActions.push({
      action: 'run_rzm_init',
      command: 'rzm init --remove-addon ao-kb --add-addon kb',
      reason:
        'Reconcile .rhizome/config.yml, .rhizome/workflows.yml, AGENTS.md/CLAUDE.md, and recorded ao-kb starter files under repoconfig.LockLocalConfig while preserving local edits.',
    });
  }
  for (const item of removableLegacyFiles) {
    if (
      item.classification === 'runtime_binding_artifact' ||
      item.path.startsWith('.rhizome/modules/ao-kb/ontology/')
    ) {
      plannedActions.push({
        action: 'remove_verified_file',
        path: item.path,
        classification: item.classification,
        reason:
          item.classification === 'runtime_binding_artifact'
            ? 'Remove generated ao-kb runtime binding artifact.'
            : 'Remove unedited ao-kb ontology schema verified against .rhizome/generated-files.yml so kb ontology types do not collide.',
      });
    }
  }

  for (const item of preservedLocalEdits) {
    findings.push({
      kind: 'preserved_local_edit',
      path: item.path,
      preserved: true,
      reason: item.reason,
      message: `Preserving ${item.path} (${item.reason === 'locally_edited' ? 'differs from .rhizome/generated-files.yml' : 'not recorded in .rhizome/generated-files.yml'}) for manual review.`,
    });
  }

  const uniqueSkippedSymlinks = dedupeSkippedSymlinks(skippedSymlinks);
  for (const skip of uniqueSkippedSymlinks) {
    findings.push({
      kind: 'symlink_skipped',
      path: skip.path,
      preserved: true,
      message: `Skipped symlinked path ${skip.path} (${skip.reason}).`,
    });
  }

  // 5. .kb/config/vault.md (always preserved)
  const vaultConfigRel = '.kb/config/vault.md';
  const vaultCfgInfo = inspectContainedPath(absRoot, vaultConfigRel);
  const hasVaultConfig = !vaultCfgInfo.escaped && vaultCfgInfo.exists;
  if (hasVaultConfig) {
    findings.push({
      kind: 'vault_config',
      path: vaultConfigRel,
      preserved: true,
      message: `Detected legacy toolkit config ${vaultConfigRel} (preserved untouched; standalone kb does not require it).`,
    });
  }

  // 6. Legacy _model/*.yaml files (always preserved; flagged for agent-guided conversion)
  const legacyModelFiles = [];
  const rootModels = listContainedFilesUnder(absRoot, 'artifacts/_assets/_model', (rel) =>
    /\.ya?ml$/i.test(rel),
  );
  legacyModelFiles.push(...rootModels.files);
  const productsInfo = inspectContainedPath(absRoot, 'products');
  if (!productsInfo.escaped && productsInfo.exists && productsInfo.isDir) {
    try {
      const entries = readdirSync(productsInfo.abs, { withFileTypes: true }).sort((a, b) =>
        a.name.localeCompare(b.name),
      );
      for (const entry of entries) {
        if (entry.isSymbolicLink() || !entry.isDirectory()) continue;
        const prodModels = listContainedFilesUnder(
          absRoot,
          `products/${entry.name}/artifacts/_assets/_model`,
          (rel) => /\.ya?ml$/i.test(rel),
        );
        legacyModelFiles.push(...prodModels.files);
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

  const unmigratedStarterDetected = needsRzmInit;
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
    removableLegacyFiles,
    preservedLocalEdits,
    skippedSymlinks: uniqueSkippedSymlinks,
    findings,
    plannedActions,
    preserved: [...PRESERVED_VAULT_PATHS],
  };
}

function resolveRzmBinary(absRoot) {
  if (process.env.RHIZOME_BIN && existsSync(process.env.RHIZOME_BIN)) {
    return process.env.RHIZOME_BIN;
  }
  const candidates =
    process.platform === 'win32'
      ? ['scripts/rzm.cmd', 'bin/rzm.exe', 'rzm.exe', 'rzm']
      : ['scripts/rzm', 'bin/rzm', 'rzm'];
  for (const cand of candidates) {
    if (!cand.includes('/')) return cand;
    const info = inspectContainedPath(absRoot, cand);
    if (!info.escaped && info.exists && info.isFile) {
      return info.abs;
    }
  }
  return 'rzm';
}

async function defaultRunRzmInit(absRoot) {
  const bin = resolveRzmBinary(absRoot);
  const args = ['init', '--remove-addon', 'ao-kb', '--add-addon', 'kb'];
  try {
    const { stdout, stderr } = await execFileAsync(bin, args, {
      cwd: absRoot,
      env: process.env,
      maxBuffer: 10 * 1024 * 1024,
    });
    return { ok: true, command: `${bin} ${args.join(' ')}`, stdout, stderr };
  } catch (err) {
    const code = err && typeof err === 'object' ? err.code : undefined;
    if (code === 'ENOENT') {
      return {
        ok: false,
        unavailable: true,
        command: `${bin} ${args.join(' ')}`,
        error: `rzm binary not found (${bin}); cannot update .rhizome/config.yml or .rhizome/workflows.yml without repoconfig.LockLocalConfig`,
      };
    }
    return {
      ok: false,
      unavailable: false,
      command: `${bin} ${args.join(' ')}`,
      error: err instanceof Error ? err.message : String(err),
      stderr: err && typeof err === 'object' ? String(err.stderr ?? '') : '',
    };
  }
}

async function pruneEmptyContainedDirs(absRoot, relDir) {
  const info = inspectContainedPath(absRoot, relDir);
  if (info.escaped || !info.exists || !info.isDir) return false;
  let entries;
  try {
    entries = readdirSync(info.abs, { withFileTypes: true });
  } catch {
    return false;
  }
  for (const entry of entries) {
    if (entry.isSymbolicLink()) continue;
    if (entry.isDirectory()) {
      await pruneEmptyContainedDirs(absRoot, `${relDir}/${entry.name}`);
    }
  }
  try {
    const remaining = readdirSync(info.abs);
    if (remaining.length === 0) {
      const checked = resolveContainedPath(absRoot, relDir);
      if (checked.exists && checked.isDir) {
        await rmdir(checked.abs);
        return true;
      }
    }
  } catch {
    /* ignore non-empty or concurrent changes */
  }
  return false;
}

/**
 * Runs migration detection (dry-run) or applies the safe migration plan (`apply: true`).
 *
 * Options:
 * - `apply` (boolean, default false)
 * - `runRzmInit` (async (absRoot) => { ok, unavailable?, command?, error? }): optional hook
 *   invoking `rzm init --remove-addon ao-kb --add-addon kb` (used in tests and real runs).
 */
export async function migrateFromAoKb(root, { apply = false, runRzmInit = defaultRunRzmInit } = {}) {
  const absRoot = resolve(root);
  // Capture pre-init fingerprints before `rzm init --remove-addon ao-kb` updates generated-files.yml,
  // so unedited ao-kb ontology schemas retained on disk can still be verified by fingerprint.
  const preInitRecord = loadGeneratedFilesRecord(absRoot);
  const detection = detectAoKbSetup(absRoot);

  const appliedActions = [];
  const preservedLocalEdits = [];
  let ok = true;
  let blockedBy = null;
  let blockReason = null;

  if (apply) {
    // 0. Refuse any mutation or `rzm init` invocation if any init-managed path or legacy
    //    parent traverses a symlink or escapes the repository root, because `rzm init`
    //    permits directory symlinks and would write/delete through shared external folders.
    const unsafeInitPaths = dedupeSkippedSymlinks([
      ...checkInitManagedPaths(absRoot, preInitRecord),
      ...detection.skippedSymlinks,
    ]);
    if (unsafeInitPaths.length > 0) {
      ok = false;
      blockedBy = 'unsafe_symlink_parent';
      blockReason = `Refusing to run migration or rzm init because symlinked path(s) could reach outside the repository: ${unsafeInitPaths.map((s) => s.path).join(', ')}`;
    }

    // 1. Delegate starter switch, config/workflows updates, managed doc blocks, and recorded file
    //    removal to `rzm init --remove-addon ao-kb --add-addon kb` under `repoconfig.LockLocalConfig`.
    const needsLockedInit =
      ok &&
      (detection.configFiles.length > 0 ||
        detection.managedDocs.length > 0 ||
        detection.moduleExists ||
        detection.skillDirs.length > 0);

    if (needsLockedInit) {
      const initRes = await runRzmInit(absRoot);
      if (!initRes || !initRes.ok) {
        ok = false;
        blockedBy = initRes?.unavailable ? 'rzm_unavailable' : 'rzm_init_failed';
        blockReason =
          initRes?.error ??
          'rzm init --remove-addon ao-kb --add-addon kb failed; refusing unlocked config rewrites.';
      } else {
        appliedActions.push({
          action: 'ran_rzm_init',
          command: initRes.command ?? 'rzm init --remove-addon ao-kb --add-addon kb',
        });
      }
    }

    // 2. Clean up ONLY fingerprint-verified unedited files and narrow runtime-generated AO binding
    //    artifacts under `.rhizome/modules/ao-kb/` and `.agents|.claude/skills/ao-kb*`.
    //    Never delete edited or unrecorded files; never traverse symlinked parents.
    if (ok) {
      const postInitRecord = loadGeneratedFilesRecord(absRoot);
      const mergedWritten = new Map(preInitRecord.written);
      for (const [k, v] of postInitRecord.written) {
        mergedWritten.set(k, v);
      }
      const effectiveRecord = {
        present: preInitRecord.present || postInitRecord.present,
        readable: preInitRecord.readable || postInitRecord.readable,
        written: mergedWritten,
      };

      const candidateRoots = [
        '.rhizome/modules/ao-kb',
        ...listAoKbSkillDirs(absRoot, '.agents/skills').dirs,
        ...listAoKbSkillDirs(absRoot, '.claude/skills').dirs,
      ];

      for (const dirRel of candidateRoots) {
        const { files } = listContainedFilesUnder(absRoot, dirRel);
        for (const fileRel of files) {
          const cls = classifyLegacyFile(absRoot, fileRel, effectiveRecord);
          if (!cls.removable) {
            preservedLocalEdits.push({ path: fileRel, reason: cls.classification });
            continue;
          }
          const target = resolveContainedPath(absRoot, fileRel);
          if (target.exists && target.isFile) {
            await unlink(target.abs);
            appliedActions.push({
              action: 'removed_verified_file',
              path: fileRel,
              classification: cls.classification,
            });
          }
        }
        const pruned = await pruneEmptyContainedDirs(absRoot, dirRel);
        if (pruned) {
          appliedActions.push({ action: 'pruned_empty_dir', path: dirRel });
        }
      }
    }
  } else {
    preservedLocalEdits.push(...detection.preservedLocalEdits);
  }

  const nextSteps = [];
  if (blockedBy === 'unsafe_symlink_parent') {
    nextSteps.push(
      `Replace or remove symlinked init-managed path(s) (${detection.skippedSymlinks.map((s) => s.path).join(', ')}) so migration never writes into shared folders outside the repository, then re-run \`migrate-from-ao-kb.mjs --apply\`.`,
    );
  } else if (blockedBy === 'rzm_unavailable') {
    nextSteps.push(
      'Run `rzm init --remove-addon ao-kb --add-addon kb` with a Rhizome CLI binary so `.rhizome/config.yml`, `.rhizome/workflows.yml`, and managed docs update under `repoconfig.LockLocalConfig`, then re-run `migrate-from-ao-kb.mjs --apply`.',
    );
  } else if (blockedBy === 'rzm_init_failed') {
    nextSteps.push(
      `Resolve the rzm init error (${blockReason}) and re-run \`node .rhizome/modules/kb/scripts/migrate-from-ao-kb.mjs --apply\`.`,
    );
  } else if (!apply && detection.plannedActions.length > 0) {
    nextSteps.push('Review the planned migration actions above, then run with --apply to execute them.');
  }
  if (ok && (detection.unmigratedStarterDetected || appliedActions.length > 0)) {
    nextSteps.push('Run `rzm index` to rebuild the Rhizome index with the standalone `kb` ontology.');
  }
  if (preservedLocalEdits.length > 0) {
    nextSteps.push(
      `Review ${preservedLocalEdits.length} preserved local/unrecorded legacy file(s) before removing or porting them: ${preservedLocalEdits.map((e) => e.path).join(', ')}`,
    );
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
    ok,
    blockedBy,
    blockReason,
    mode: apply ? 'apply' : 'dry-run',
    root: absRoot,
    detected: detection.detected,
    unmigratedStarterDetected: detection.unmigratedStarterDetected,
    findings: detection.findings,
    plannedActions: detection.plannedActions,
    appliedActions,
    preservedLocalEdits,
    skippedSymlinks: detection.skippedSymlinks,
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

  if (result.blockedBy) {
    lines.push(`Blocked (${result.blockedBy}): ${result.blockReason}`);
    lines.push('');
  }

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
    lines.push(`Planned migration actions on --apply (${result.plannedActions.length}):`);
    if (result.plannedActions.length === 0) {
      lines.push('  (none)');
    } else {
      for (const a of result.plannedActions) {
        lines.push(`  - ${a.action}: ${a.path ?? a.command} — ${a.reason}`);
      }
    }
  } else {
    lines.push(`Applied actions (${result.appliedActions.length}):`);
    if (result.appliedActions.length === 0) {
      lines.push('  (none)');
    } else {
      for (const a of result.appliedActions) {
        lines.push(`  - ${a.action}: ${a.path ?? a.command}`);
      }
    }
  }
  lines.push('');

  if (result.preservedLocalEdits.length > 0) {
    lines.push(`Preserved local/unrecorded files (${result.preservedLocalEdits.length}):`);
    for (const item of result.preservedLocalEdits) {
      lines.push(`  - ${item.path} (${item.reason})`);
    }
    lines.push('');
  }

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
  if (askedForHelp(import.meta.url)) return;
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
  if (!result.ok) {
    process.exitCode = 1;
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
