import { readFileSync, existsSync, readdirSync } from 'node:fs';
import { resolve, join } from 'node:path';
import { pathToFileURL } from 'node:url';
import { DEFAULT_INCLUDES, bindingRows, includes, liftStarterOwnership, missingIncludes, ownedPatterns, runCompilerCheck } from './lib/bindings-check.mjs';

const APPEND = 'rzm ao-kb refresh-bindings and node .rhizome/modules/ao-kb/bindings/cli.mjs index append them through rzm config add-note-includes; if either reports ao_note_includes_failed, append these entries yourself without replacing unrelated rules.';

// Read only the scalar frontmatter keys used by this check.
function scalar(text, key) {
  const match = text.match(new RegExp(`^${key}:\\s*([^\\n]*)`, 'm'));
  return match?.[1].replace(/\s+#.*$/, '').trim().replace(/^(['"])(.*)\1$/, '$2');
}
function read(root, path) {
  try { return readFileSync(join(root, path), 'utf8'); }
  catch (error) { if (error.code === 'ENOENT') return null; throw error; }
}
function json(root, path) {
  const text = read(root, path);
  return text === null ? null : JSON.parse(text);
}
/** Knowledge prerequisites plus the binding compiler's freshness, as one report. Pass
 * `runCompiler` to replace the compiler's own check (tests do). */
export function check(root, { runCompiler = runCompilerCheck } = {}) {
  root = resolve(root);
  const checks = [];
  function add(name, status, message, path) { checks.push({ name, status, message, path }); }
  function inspect(name, path, fn) {
    try { fn(); } catch (error) { add(name, 'error', `Cannot read prerequisite: ${error.message}`, path); }
  }
  const module = '.rhizome/modules/ao-kb';
  add('starter installed', existsSync(join(root, module, 'actions/check.yaml')) ? 'ok' : 'error',
    'Static starter action installation; use init --check to verify all managed files.', `${module}/actions/check.yaml`);
  const vaultPath = '.kb/config/vault.md';
  const vault = read(root, vaultPath);
  add('AO KB root', vault === null ? 'error' : 'ok', vault === null
    ? 'AO KB must be at the vault root; missing .kb/config/vault.md.' : 'AO KB configuration found at the vault root.', vaultPath);
  const frontmatter = vault?.match(/^---\r?\n([\s\S]*?)\r?\n---(?:\r?\n|$)/)?.[1] ?? '';
  // AO's own reading (metamodel.vault_schema_version): a vault.md that records no schemaVersion is current.
  const schema = vault?.match(/^schemaVersion:[ \t]*['"]?(\d+)/m)?.[1];
  const mode = scalar(frontmatter, 'productMode');
  const version = schema === undefined ? 8 : Number(schema);
  // Schema 4 to 7 reads knowledge through AO's documented legacy spellings; the model needs 8.
  const legacy = version >= 4 && version < 8;
  const singleProduct = !mode || mode === 'single';
  add('schemaVersion', version === 8 || (legacy && singleProduct) ? 'ok' : 'unsupported', schema === undefined
    ? 'No schemaVersion recorded; AO reads such a vault as current, so the schemaVersion 8 baseline applies.'
    : version === 8 ? 'Inspected schemaVersion 8 baseline.'
    : legacy && singleProduct ? `schemaVersion ${schema}: knowledge is supported through a read-only legacy spelling adapter, and product-model bindings are not applicable below schemaVersion 8. Upgrade the KB with AO's own migration to enable the model.`
    : legacy ? `schemaVersion ${schema} in product mode ${mode}: legacy product-mode accounts are not supported; upgrade AO KB first with AO's own migration.`
    : `Unsupported schemaVersion ${schema}; ${version < 4 ? "upgrade AO KB first with AO's own migration" : 'requires a compatible knowledge adapter'}.`, vaultPath);
  const bindings = runCompiler(root);
  const shared = bindings.sharedMultiFlat;
  add('product mode', singleProduct || shared ? 'ok' : 'warning', singleProduct
    ? 'Single product supported.' : shared ? 'This multi-flat account has one shared Knowledge view.'
    : `Product mode ${mode}: marked product roots use separate knowledge admission and model bindings.`, vaultPath);
  const stampPath = '.kb/config/manifest.json';
  inspect('toolkit stamp', stampPath, () => {
    const stamp = json(root, stampPath)?.toolkit;
    add('toolkit stamp', stamp?.version ? 'ok' : 'warning', stamp?.version
      ? `Last scaffold/sync: ao-kb ${stamp.version}${stamp.commit ? ` (${stamp.commit})` : ''}. Does not certify every file or current toolkit compatibility.`
      : 'No toolkit version recorded; template age unavailable.', stampPath);
  });
  const configPath = '.rhizome/config.yml';
  inspect('note includes', configPath, () => {
    const patterns = includes(read(root, configPath));
    const paths = ['assertions', 'sources', 'concepts', 'artifacts'];
    const knowledge = patterns && paths.every(path => patterns.some(p => ['**/*.md', '**', `${path}/**`, `${path}/**/*.md`].includes(p)));
    // Refresh and the index wrapper append these through rzm, which edits the file under its configuration lock.
    const { curation: missingCuration, model: unincluded } = missingIncludes(root, patterns,
      json(root, `${module}/bindings/selection.json`)?.product, (json(root, `${module}/bindings/manifest.json`)?.sources ?? []).map(s => s.path));
    const registry = missingCuration.length === 0;
    // A first includes list replaces the default, so it must restate it.
    const first = patterns === DEFAULT_INCLUDES ? ' notes.includes is absent, so discovery covers every Markdown file; start the new list with **/*.md so the rest of the repository stays indexed.' : '';
    add('note includes', knowledge && registry && !unincluded.length ? 'ok' : 'warning', knowledge && registry && !unincluded.length
      ? 'Includes cover the AO knowledge paths, the curation documents, and the compiled model sources. Ignore rules may still exclude files; prove projection after indexing.'
      : knowledge && registry
      ? `Compiled model sources are not included, so they will not be indexed: ${unincluded.join(', ')}. ${APPEND}${first}`
      : !knowledge
      ? 'Simple includes do not cover assertions/, sources/, concepts/, and artifacts/. Inspect notes.includes and ignore rules; append the missing AO paths without replacing unrelated rules.'
      : `Add the include ${missingCuration.join(', ')}: note discovery skips hidden directories unless an include names the path, so the curation registries and reports are not indexed. ${APPEND}${first}`, configPath);
  });
  const ownershipPath = '.rhizome/source-ownership.yml';
  inspect('source ownership', ownershipPath, () => {
    // The starter declares no ownership: AO KB notes are edited through Rhizome like any other
    // note. An installation from before 2026-11-10 still carries the starter's former
    // declaration until refresh lifts it; any other declared entry is the repository's own.
    const text = read(root, ownershipPath);
    const { legacy } = liftStarterOwnership(text);
    const owned = ownedPatterns(text ?? '');
    const unreadable = text !== null && !owned.length && /- +owner:/.test(text);
    add('source ownership', legacy.length || unreadable ? 'warning' : 'ok', text === null
      ? 'No source ownership declaration; AO KB notes are edited through Rhizome like any other note.'
      : legacy.length
      ? `The starter's former read-only declaration still covers ${legacy.join(', ')}. Run rzm ao-kb refresh-bindings to lift it; entries for other owners stay as they are.`
      : unreadable
      ? 'This check cannot read the declaration, so it cannot say what Rhizome refuses to edit. If it still lists the starter\'s former AO KB paths, remove them by hand.'
      : owned.length
      ? `The repository's own declaration keeps ${owned.join(', ')} read-only in Rhizome; the starter adds no declaration of its own.`
      : 'The declaration lists no owned path; AO KB notes are edited through Rhizome like any other note.', ownershipPath);
  });
  inspect('knowledge bindings', `${module}/ontology`, () => {
    const dir = join(root, module, 'ontology');
    const installed = existsSync(dir) && readdirSync(dir).some(name => name.endsWith('.graphql'));
    // A repository's own types for the same AO notes produce the same query roots, so the
    // combined schema stops compiling and the local types would claim the notes anyway.
    const queryRoot = name => name[0].toLowerCase() + name.slice(1);
    const declared = text => [...text.matchAll(/^(?:type|interface)\s+([A-Za-z_]\w*)/gm)].map(m => m[1]);
    const starter = new Set(installed ? readdirSync(dir).filter(n => n.endsWith('.graphql')).flatMap(n => declared(read(root, `${module}/ontology/${n}`))).map(queryRoot) : []);
    const others = [];
    for (const base of ['.rhizome/ontology', ...(existsSync(join(root, '.rhizome/modules')) ? readdirSync(join(root, '.rhizome/modules')).filter(m => m !== 'ao-kb').map(m => `.rhizome/modules/${m}/ontology`) : [])]) {
      if (!existsSync(join(root, base))) continue;
      for (const name of readdirSync(join(root, base), { recursive: true })) {
        const path = `${base}/${String(name).split('\\').join('/')}`;
        if (!path.endsWith('.graphql')) continue;
        const clash = declared(read(root, path)).filter(type => starter.has(queryRoot(type)));
        if (clash.length) others.push(`${path} declares ${clash.join(', ')}`);
      }
    }
    add('knowledge bindings', installed && !others.length ? 'ok' : 'error', !installed
      ? 'Static knowledge bindings missing; install the starter.'
      : others.length
      ? `${others.join('; ')}. These types collide with the AO KB starter's knowledge types (same query roots), so the combined schema cannot compile. Retire or rename them, and update anything that references them, before refresh; the starter's types replace them.`
      : 'Static Markdown knowledge schema installed. Refresh generates product admission; index and typed query still required.', `${module}/ontology`);
  });
  inspect('view groups', '.rhizome/views', () => {
    // Model records moved from the Product model group into Knowledge (labelled Knowledge Base);
    // a kept, edited view that still mounts Product model no longer shows. Home is now the
    // Knowledge group's default, so a kept view that also claims it (the old overview.yaml) clashes.
    // `key: value` in block or flow style, either side plain or quoted, with comments stripped.
    const pair = (key, value) => new RegExp(`(?:^|[{,\\s])(['"]?)${key}\\1[ \\t]*:[ \\t]*(['"]?)${value}\\2[ \\t]*(?=[,}]|$)`, 'm');
    const uncommented = text => text.replace(/\r\n?/g, '\n').replace(/(^|[ \t])#.*$/gm, '$1');
    const retired = pair('group', 'Product model');
    const claimsDefault = text => pair('group', 'Knowledge').test(text) && pair('kind', 'group').test(text) && pair('default', '(?:true|True|TRUE)').test(text) && !pair('id', 'ao-kb\\.home').test(text);
    const modules = existsSync(join(root, '.rhizome/modules')) ? readdirSync(join(root, '.rhizome/modules')).map(m => `.rhizome/modules/${m}/views`) : [];
    const affected = [], defaults = [];
    for (const base of ['.rhizome/views', ...modules]) {
      if (!existsSync(join(root, base))) continue;
      for (const name of readdirSync(join(root, base), { recursive: true })) {
        const path = `${base}/${String(name).split('\\').join('/')}`;
        if (!/\.ya?ml$/.test(path)) continue;
        const text = uncommented(read(root, path) ?? '');
        if (retired.test(text)) affected.push(path);
        else if (claimsDefault(text)) defaults.push(path);
      }
    }
    const problems = [
      affected.length && `${affected.length} view(s) mount the retired Product model group, so they no longer appear: ${affected.sort().join(', ')}. Change each to group: Knowledge, which the sidebar labels Knowledge Base.`,
      defaults.length && `${defaults.length} view(s) claim the Knowledge group's default, which the starter's Home page holds: ${defaults.sort().join(', ')}. Remove each one's default: true, or take the starter's version.`,
    ].filter(Boolean);
    add('view groups', problems.length ? 'warning' : 'ok', problems.length ? problems.join(' ')
      : 'No view mounts the retired Product model group or claims the Knowledge group\'s default.', '.rhizome/views');
  });
  inspect('frontmatter connections', 'assertions', () => {
    // A sequence under `connections:` ([{type, target}] or a bare id list) is not projected
    // in this release; map-shaped connections are. Name every affected file.
    const dirs = ['assertions', ...(existsSync(join(root, 'products')) ? readdirSync(join(root, 'products')).map(p => `products/${p}/assertions`) : [])];
    const affected = [];
    for (const dir of dirs) {
      if (!existsSync(join(root, dir))) continue;
      for (const name of readdirSync(join(root, dir), { recursive: true })) {
        if (!String(name).endsWith('.md')) continue;
        const path = `${dir}/${String(name).split('\\').join('/')}`;
        const fm = read(root, path)?.match(/^---\r?\n([\s\S]*?)\r?\n---/)?.[1] ?? '';
        if (/^connections:\s*\[/m.test(fm) || /^connections:\s*\r?\n\s+-/m.test(fm)) affected.push(path);
      }
    }
    add('frontmatter connections', affected.length ? 'unsupported' : 'ok', affected.length
      ? `${affected.length} assertion(s) declare frontmatter connections as a sequence, which this release does not project; their ## Connections bullets and map-shaped connections still are: ${affected.join(', ')}`
      : 'Frontmatter connections, where present, use the supported map shape.', 'assertions');
  });
  inspect('product tags', 'assertions', () => {
    // Admission compares frontmatter `products` values exactly, as AO does, but matches the key
    // case-insensitively; AO reads only `products`. Name notes that spell the key otherwise.
    const affected = [];
    for (const dir of ['assertions', 'sources', 'concepts', 'artifacts']) {
      if (!existsSync(join(root, dir))) continue;
      for (const name of readdirSync(join(root, dir), { recursive: true })) {
        const path = `${dir}/${String(name).split('\\').join('/')}`;
        if (!path.endsWith('.md') || path.includes('/_raw/')) continue;
        const block = (read(root, path) ?? '').match(/^---\r?\n([\s\S]*?)\r?\n---/)?.[1] ?? '';
        if ([...block.matchAll(/^(\w+):/gm)].some(([, key]) => key !== 'products' && key.toLowerCase() === 'products')) affected.push(path);
      }
    }
    add('product tags', affected.length ? 'unsupported' : 'ok', affected.length
      ? `${affected.length} note(s) spell the products key in another case. AO ignores it and treats the note as shared; Rhizome's product admission reads it: ${affected.join(', ')}`
      : 'Knowledge product tags use the frontmatter products key that AO reads.', 'assertions');
  });
  const weightsPath = '.kb/index/kb-weights.json';
  inspect('saved analysis', weightsPath, () => {
    const weights = json(root, weightsPath);
    add('saved analysis', weights?.meta?.asOf ? 'ok' : 'warning', weights?.meta?.asOf
      ? `Saved AO analysis present, meta.asOf ${weights.meta.asOf}; freshness and judgments are not recomputed.`
      : 'Saved AO analysis unavailable (missing file or meta.asOf); this is not a clean analysis result.', weightsPath);
  });
  checks.push(...bindingRows(root, bindings));
  return {
    checks,
    starterInstalled: checks.find(c => c.name === 'starter installed')?.status === 'ok',
    bindingsReady: Boolean(bindings.bindingsReady),
    knowledgeReady: Boolean(bindings.knowledgeReady),
    knowledgeIndexReady: Boolean(bindings.knowledgeIndexReady),
    modelReady: Boolean(bindings.modelReady),
    indexReady: Boolean(bindings.indexReady),
    bindings: { status: bindings.status, bindingsReady: Boolean(bindings.bindingsReady), knowledge: bindings.bindings?.knowledge,
      model: bindings.bindings?.model, indexReady: Boolean(bindings.indexReady), dependencies: bindings.dependencies, diagnostics: bindings.diagnostics ?? [] },
  };
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  try { console.log(JSON.stringify(check(process.cwd()))); }
  catch (error) { console.log(JSON.stringify({ checks: [{ name: 'preflight', status: 'error', message: error.message, path: '.' }] })); process.exitCode = 1; }
}
