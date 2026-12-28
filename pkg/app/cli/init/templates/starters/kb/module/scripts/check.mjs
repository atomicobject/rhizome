#!/usr/bin/env node
/**
 * Standalone Knowledge Base health & prerequisite check (read-only).
 *
 *   check.mjs     prints {ok, checks} as JSON; exits 1 when something needs fixing. Run it from the
 *                 repository root. It needs no trust, unlike `rzm kb check`, which runs it.
 *
 * Verifies:
 * - Static `kb` starter installation and ontology collision freedom
 * - `model/**\/*.yaml` and `products/*\/model/**\/*.yaml` parseability & graph health
 * - Whether an unmigrated `ao-kb` setup is present (pointing to `migrate-from-ao-kb.mjs`)
 * - Note include coverage, source ownership, frontmatter connections, and product tag casing
 *
 * Zero dependency on `.kb/config/vault.md`, `uv`, or `bindings/`.
 */
import { existsSync, lstatSync, readdirSync, readFileSync } from 'node:fs';
import { join, posix, resolve } from 'node:path';
import { pathToFileURL } from 'node:url';
import { askedForHelp } from './lib/help.mjs';
import { parseModelYaml } from './lib/model-yaml.mjs';
import { detectAoKbSetup } from './migrate-from-ao-kb.mjs';

const DEFAULT_INCLUDES = Object.freeze(['**/*.md']);

function readIfExists(root, relPath) {
  try {
    return readFileSync(join(root, relPath), 'utf8');
  } catch (error) {
    if (error && error.code === 'ENOENT') return null;
    throw error;
  }
}

function parseNoteIncludes(configText) {
  if (configText === null) return DEFAULT_INCLUDES;
  const lines = configText.replace(/\r\n?/g, '\n').split('\n');
  let inNotes = false;
  let notesIndent = -1;
  let inIncludes = false;
  let includesIndent = -1;
  const found = [];

  for (const line of lines) {
    const trimmed = line.trim();
    if (!trimmed || trimmed.startsWith('#')) continue;
    const indent = line.length - line.trimStart().length;

    if (!inNotes) {
      if (/^notes\s*:/.test(trimmed)) {
        inNotes = true;
        notesIndent = indent;
      }
      continue;
    }

    if (indent <= notesIndent) {
      break;
    }

    if (!inIncludes) {
      const m = /^includes\s*:(.*)$/.exec(trimmed);
      if (m) {
        const rest = m[1].replace(/\s+#.*$/, '').trim();
        if (rest.startsWith('[') && rest.endsWith(']')) {
          const inner = rest.slice(1, -1).trim();
          if (!inner) return [];
          return inner
            .split(',')
            .map((s) => s.trim().replace(/^(['"])(.*)\1$/, '$2'))
            .filter(Boolean);
        }
        inIncludes = true;
        includesIndent = indent;
      }
      continue;
    }

    if (indent <= includesIndent && !(trimmed === '-' || trimmed.startsWith('- '))) {
      break;
    }
    if (trimmed.startsWith('- ')) {
      const item = trimmed
        .slice(2)
        .replace(/\s+#.*$/, '')
        .trim()
        .replace(/^(['"])(.*)\1$/, '$2');
      if (item) found.push(item);
    }
  }

  return inIncludes ? found : DEFAULT_INCLUDES;
}

/** Whether `notes.includes` covers everything under `dir`. */
const coversDir = (patterns, dir) => patterns.some((rule) => ['**/*.md', '**', `${dir}/**`, `${dir}/**/*.md`].includes(rule));

/** Whether `notes.includes` covers a new Area note. Those sit directly under `areas/`, so `areas/*.md` is
 * enough. Node before 20.17 has no glob matching, and there only the plain forms count. */
export function includesAreas(root, path = 'areas/area-new.md') {
  const patterns = parseNoteIncludes(readIfExists(root, '.rhizome/config.yml'));
  return coversDir(patterns, 'areas') || patterns.some((rule) => posix.matchesGlob?.(path, rule));
}

function walkModelYamlFiles(root) {
  const dirs = ['model'];
  const productsDir = join(root, 'products');
  if (existsSync(productsDir)) {
    try {
      for (const entry of readdirSync(productsDir, { withFileTypes: true })) {
        if (!entry.isSymbolicLink() && entry.isDirectory()) {
          dirs.push(`products/${entry.name}/model`);
        }
      }
    } catch {
      /* ignore unreadable products dir */
    }
  }

  const out = [];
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
      if (
        entry.isDirectory() &&
        (entry.name.endsWith('.lock') ||
          entry.name.endsWith('.lock.recover') ||
          entry.name.includes('.lock.stale.'))
      ) {
        continue;
      }
      const childRel = `${relPrefix}/${entry.name}`;
      if (entry.isDirectory()) {
        visit(join(dirAbs, entry.name), childRel);
      } else if (entry.isFile() && /\.(?:yaml|yml)$/i.test(entry.name)) {
        out.push(childRel);
      }
    }
  }

  for (const relDir of dirs.sort()) {
    const absDir = join(root, relDir);
    if (!existsSync(absDir)) continue;
    try {
      const st = lstatSync(absDir);
      if (st.isSymbolicLink() || !st.isDirectory()) continue;
    } catch {
      continue;
    }
    visit(absDir, relDir);
  }
  return out;
}

/**
 * Standalone KB health check report. Pure read-only.
 */
export function check(root) {
  root = resolve(root);
  const checks = [];
  function add(name, status, message, path) {
    checks.push({ name, status, message, path });
  }
  function inspect(name, path, fn) {
    try {
      fn();
    } catch (error) {
      add(name, 'error', `Cannot read prerequisite: ${error.message}`, path);
    }
  }

  const moduleRel = '.rhizome/modules/kb';
  add(
    'starter installed',
    existsSync(join(root, moduleRel, 'actions/check.yaml')) ? 'ok' : 'error',
    existsSync(join(root, moduleRel, 'actions/check.yaml'))
      ? 'Standalone kb starter installed; use `rzm init --check` to verify all managed files.'
      : 'Standalone kb starter is not installed at .rhizome/modules/kb; enable the `kb` add-on via `rzm init --add-addon kb`.',
    `${moduleRel}/actions/check.yaml`,
  );

  // Check for unmigrated ao-kb setup.
  let migration = null;
  inspect('ao-kb migration', '.rhizome/modules/ao-kb', () => {
    migration = detectAoKbSetup(root);
    if (migration.moduleExists) {
      add(
        'ao-kb migration',
        'error',
        'Unmigrated `ao-kb` module detected at .rhizome/modules/ao-kb (defines overlapping knowledge-base ontology types with `kb`). Preview with `node .rhizome/modules/kb/scripts/migrate-from-ao-kb.mjs --dry-run` and migrate with `--apply`.',
        '.rhizome/modules/ao-kb',
      );
    } else if (migration.unmigratedStarterDetected) {
      const paths = [...migration.configFiles, ...migration.skillDirs, ...migration.managedDocs];
      add(
        'ao-kb migration',
        'warning',
        `Residual unmigrated \`ao-kb\` setup detected (${paths.join(', ')}). Preview cleanup with \`node .rhizome/modules/kb/scripts/migrate-from-ao-kb.mjs --dry-run\` and apply with \`--apply\`.`,
        paths[0] ?? '.rhizome/config.yml',
      );
    } else if (migration.legacyModelFiles.length > 0) {
      add(
        'ao-kb migration',
        'warning',
        `Found ${migration.legacyModelFiles.length} legacy toolkit _model/*.yaml file(s) preserved on disk (${migration.legacyModelFiles.join(', ')}). Convert them into model/*.yaml via agent-guided migration when ready.`,
        migration.legacyModelFiles[0],
      );
    } else {
      add('ao-kb migration', 'ok', 'No unmigrated ao-kb starter setup detected.', moduleRel);
    }
  });

  // Check static ontology installation & collisions.
  inspect('knowledge bindings', `${moduleRel}/ontology`, () => {
    const dir = join(root, moduleRel, 'ontology');
    const installed = existsSync(dir) && readdirSync(dir).some((name) => name.endsWith('.graphql'));
    const queryRoot = (name) => name[0].toLowerCase() + name.slice(1);
    const declared = (text) => [...(text ?? '').matchAll(/^(?:type|interface)\s+([A-Za-z_]\w*)/gm)].map((m) => m[1]);
    const starter = new Set(
      installed
        ? readdirSync(dir)
            .filter((n) => n.endsWith('.graphql'))
            .flatMap((n) => declared(readIfExists(root, `${moduleRel}/ontology/${n}`)))
            .map(queryRoot)
        : [],
    );
    const others = [];
    const scanRoots = [
      '.rhizome/ontology',
      ...(existsSync(join(root, '.rhizome/modules'))
        ? readdirSync(join(root, '.rhizome/modules'))
            .filter((m) => m !== 'kb')
            .map((m) => `.rhizome/modules/${m}/ontology`)
        : []),
    ];
    for (const base of scanRoots) {
      if (!existsSync(join(root, base))) continue;
      for (const name of readdirSync(join(root, base), { recursive: true })) {
        const rel = `${base}/${String(name).split('\\').join('/')}`;
        if (!rel.endsWith('.graphql')) continue;
        const clash = declared(readIfExists(root, rel)).filter((type) => starter.has(queryRoot(type)));
        if (clash.length) others.push(`${rel} declares ${clash.join(', ')}`);
      }
    }
    const hasAoKbClash = others.some((entry) => entry.startsWith('.rhizome/modules/ao-kb/'));
    add(
      'knowledge bindings',
      installed && !others.length ? 'ok' : 'error',
      !installed
        ? 'Static KB ontology missing; install or repair the `kb` starter.'
        : others.length
          ? `${others.join('; ')}. These types collide with the \`kb\` starter's ontology (same query roots).${hasAoKbClash ? ' Run `node .rhizome/modules/kb/scripts/migrate-from-ao-kb.mjs --apply` to retire `ao-kb`.' : ' Retire or rename the colliding local types before indexing.'}`
          : 'Static Markdown spine and YAML modeling ontology installed with no collisions.',
      `${moduleRel}/ontology`,
    );
  });

  // Check model/**/*.yaml and products/*/model/**/*.yaml parseability.
  const modelFiles = [];
  const unreadableModelFiles = [];
  let modelRecordCount = 0;
  inspect('model graph', 'model', () => {
    modelFiles.push(...walkModelYamlFiles(root));
    for (const relPath of modelFiles) {
      let text;
      try {
        text = readFileSync(join(root, relPath), 'utf8');
      } catch (err) {
        unreadableModelFiles.push({ path: relPath, error: err instanceof Error ? err.message : String(err) });
        continue;
      }
      try {
        const doc = parseModelYaml(text);
        for (const value of Object.values(doc)) {
          if (Array.isArray(value)) {
            for (const entry of value) {
              if (entry && typeof entry === 'object' && entry.id) modelRecordCount++;
            }
          }
        }
      } catch (err) {
        unreadableModelFiles.push({ path: relPath, error: err instanceof Error ? err.message : String(err) });
      }
    }
    if (unreadableModelFiles.length > 0) {
      add(
        'model graph',
        'error',
        `${unreadableModelFiles.length} of ${modelFiles.length} model YAML file(s) failed to parse: ${unreadableModelFiles.map((u) => `${u.path} (${u.error})`).join('; ')}`,
        unreadableModelFiles[0].path,
      );
    } else if (modelFiles.length === 0) {
      add(
        'model graph',
        'ok',
        'No model/**/*.yaml files yet; standalone KB is ready to index new model YAML files automatically.',
        'model',
      );
    } else {
      add(
        'model graph',
        'ok',
        `Parsed ${modelFiles.length} model YAML file(s) cleanly (${modelRecordCount} identifiable record(s)).`,
        'model',
      );
    }
  });

  // Check note includes in .rhizome/config.yml.
  const configPath = '.rhizome/config.yml';
  inspect('note includes', configPath, () => {
    const patterns = parseNoteIncludes(readIfExists(root, configPath));
    const covered = ['assertions', 'sources', 'concepts', 'artifacts'].every((dir) => coversDir(patterns, dir)) && includesAreas(root);
    add(
      'note includes',
      covered ? 'ok' : 'warning',
      covered
        ? 'notes.includes covers assertions/, sources/, concepts/, areas/, and artifacts/. Ignore rules may still exclude files.'
        : 'notes.includes does not cover all of assertions/, sources/, concepts/, areas/, and artifacts/. Append the missing KB paths without replacing unrelated rules.',
      configPath,
    );
  });

  // Check optional source ownership declaration.
  const ownershipPath = '.rhizome/source-ownership.yml';
  inspect('source ownership', ownershipPath, () => {
    const text = readIfExists(root, ownershipPath);
    add(
      'source ownership',
      'ok',
      text === null
        ? 'No source ownership declaration; KB notes and model YAML files are editable through Rhizome.'
        : 'Repository source ownership declaration present; the standalone kb starter adds no read-only restrictions of its own.',
      ownershipPath,
    );
  });

  // Check frontmatter connections shape in Markdown assertions.
  inspect('frontmatter connections', 'assertions', () => {
    const dirs = [
      'assertions',
      ...(existsSync(join(root, 'products'))
        ? readdirSync(join(root, 'products')).map((p) => `products/${p}/assertions`)
        : []),
    ];
    const affected = [];
    for (const dir of dirs) {
      if (!existsSync(join(root, dir))) continue;
      for (const name of readdirSync(join(root, dir), { recursive: true })) {
        if (!String(name).endsWith('.md')) continue;
        const rel = `${dir}/${String(name).split('\\').join('/')}`;
        const fm = readIfExists(root, rel)?.match(/^---\r?\n([\s\S]*?)\r?\n---/)?.[1] ?? '';
        if (/^connections:\s*\[/m.test(fm) || /^connections:\s*\r?\n\s+-/m.test(fm)) affected.push(rel);
      }
    }
    add(
      'frontmatter connections',
      affected.length ? 'unsupported' : 'ok',
      affected.length
        ? `${affected.length} assertion(s) declare frontmatter connections as a sequence, which is not projected; their ## Connections bullets and map-shaped connections still are: ${affected.join(', ')}`
        : 'Frontmatter connections, where present, use the supported map shape.',
      'assertions',
    );
  });

  // Check frontmatter `products:` key casing.
  inspect('product tags', 'assertions', () => {
    const affected = [];
    for (const dir of ['assertions', 'sources', 'concepts', 'artifacts']) {
      if (!existsSync(join(root, dir))) continue;
      for (const name of readdirSync(join(root, dir), { recursive: true })) {
        const rel = `${dir}/${String(name).split('\\').join('/')}`;
        if (!rel.endsWith('.md') || rel.includes('/_raw/')) continue;
        const block = (readIfExists(root, rel) ?? '').match(/^---\r?\n([\s\S]*?)\r?\n---/)?.[1] ?? '';
        if ([...block.matchAll(/^(\w+):/gm)].some(([, key]) => key !== 'products' && key.toLowerCase() === 'products')) {
          affected.push(rel);
        }
      }
    }
    add(
      'product tags',
      affected.length ? 'unsupported' : 'ok',
      affected.length
        ? `${affected.length} note(s) spell the products key in another case; use lowercase \`products:\`: ${affected.join(', ')}`
        : 'Knowledge product tags use the lowercase frontmatter `products` key.',
      'assertions',
    );
  });

  const hasError = checks.some((c) => c.status === 'error');
  return {
    ok: !hasError,
    mode: 'standalone-kb',
    checks,
    starterInstalled: checks.find((c) => c.name === 'starter installed')?.status === 'ok',
    modelFilesChecked: modelFiles.length,
    modelRecordCount,
    unreadableModelFiles,
    migrationDetected: Boolean(migration?.unmigratedStarterDetected),
    migration: migration
      ? {
          detected: migration.detected,
          unmigratedStarterDetected: migration.unmigratedStarterDetected,
          legacyModelFiles: migration.legacyModelFiles,
        }
      : null,
  };
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href && !askedForHelp(import.meta.url)) {
  try {
    const report = check(process.cwd());
    console.log(JSON.stringify(report));
    if (!report.ok) process.exitCode = 1;
  } catch (error) {
    console.log(
      JSON.stringify({
        ok: false,
        checks: [{ name: 'preflight', status: 'error', message: error.message, path: '.' }],
      }),
    );
    process.exitCode = 1;
  }
}
