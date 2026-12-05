// The knowledge-only setup route for legacy KBs and the site source signature (SPEC-0135 R2b).
import test from 'node:test';
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { chmod, cp, mkdir, mkdtemp, readFile, readdir, realpath, rm, symlink, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { knowledge, indexSignature, siteInventory } from '../../templates/starters/ao-kb/module/bindings/knowledge.mjs';
import { refresh, check } from '../../templates/starters/ao-kb/module/bindings/publish.mjs';
import { hash, readJSON } from '../../templates/starters/ao-kb/module/bindings/runtime.mjs';
import { KNOWLEDGE_ROOTS } from '../../templates/starters/ao-kb/module/bindings/verify-index.mjs';
import { assess } from '../../templates/starters/ao-kb/module/scripts/readiness.mjs';
import { readEvidence } from '../../templates/starters/ao-kb/module/scripts/read-evidence.mjs';
import { projectionScope, knowledgeProductTags } from '../../templates/starters/ao-kb/module/scripts/reads/lib/scope.mjs';
import { resolvePassage, normalizePassageText, TEXT_FILE_EXT, RAW_EVIDENCE_PATH } from '../../templates/starters/ao-kb/module/views/knowledge/lib/locators.ts';
import { BINDING_MANIFESTS, readBindingFreshness } from '../../templates/starters/ao-kb/module/views/knowledge/lib/model.ts';

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, '../../../../../..');
const starter = path.resolve(here, '../../templates/starters/ao-kb/module');
const legacy = path.join(repo, 'testdata/ao-kb-legacy');
const unix = { skip: process.platform === 'win32' && 'the fake rzm is a shell script' };

async function install(t, source) {
  const root = await realpath(await mkdtemp(path.join(tmpdir(), 'ao-kb-route-')));
  t.after(() => rm(root, { recursive: true, force: true }));
  await cp(source, root, { recursive: true });
  for (const dir of ['bindings', 'scripts', 'ontology']) await cp(path.join(starter, dir), path.join(root, '.rhizome/modules/ao-kb', dir), { recursive: true });
  await mkdir(path.join(root, '.rhizome/modules/ao-kb/actions'), { recursive: true });
  await writeFile(path.join(root, '.rhizome/modules/ao-kb/actions/check.yaml'), 'run: {}\n');
  return { root, directory: path.join(root, '.rhizome/modules/ao-kb/bindings') };
}

// A PATH holding node and a fake rzm only: uv is absent, and rzm records each call.
async function bin(root) {
  const dir = path.join(root, '.test-bin');
  await mkdir(dir);
  await symlink(process.execPath, path.join(dir, 'node'));
  const rzm = path.join(dir, 'rzm');
  const rootsJson = JSON.stringify(KNOWLEDGE_ROOTS);
  await writeFile(rzm, `#!/bin/sh\necho "$*" >> "${dir}/rzm.log"\n[ "$1" = "--version" ] && echo "rzm 0.0.0-test"\nif [ "$1 $2" = "config add-note-includes" ]; then\nshift 2\nnode -e 'console.log(JSON.stringify({added:process.argv.slice(1)}))' "$@"\nexit 0\nfi\nif [ "$1 $2" = "ontology query" ]; then\nnode -e 'const names=${rootsJson}; const text=process.argv[1]||"";const nodes=text.includes("nodes(refs:")?JSON.parse(text.slice(text.indexOf("["),text.indexOf("]")+1)).map(notePath=>({requestedRef:notePath,ref:{notePath},node:{__typename:"Note"}})):[];console.log(JSON.stringify({data:{...Object.fromEntries(names.map(n=>[n,[]])),nodes:{items:nodes,pageInfo:{truncated:false}}},extensions:{typedRoots:Object.fromEntries(names.map(n=>[n,{status:"complete"}]))}}));' "$4"\nfi\nexit 0\n`);
  await chmod(rzm, 0o755);
  return { env: { PATH: dir, HOME: root }, log: () => readFile(path.join(dir, 'rzm.log'), 'utf8').catch(() => '') };
}
function node(root, env, ...args) {
  const result = spawnSync(process.execPath, args, { cwd: root, env, input: '{}', encoding: 'utf8' });
  try { return { ...JSON.parse(result.stdout), exit: result.status }; }
  catch { throw new Error(`${args.join(' ')} printed no JSON: ${result.stdout}${result.stderr}`); }
}
const cli = (root, env, ...args) => node(root, env, '.rhizome/modules/ao-kb/bindings/cli.mjs', ...args);
const rows = report => Object.fromEntries(report.checks.map(c => [c.name, c]));
async function authored(root) {
  const files = {};
  for (const name of await readdir(root, { recursive: true, withFileTypes: true })) {
    const full = path.join(name.parentPath, name.name);
    const rel = path.relative(root, full).split(path.sep).join('/');
    if (name.isFile() && !rel.startsWith('.rhizome/modules/') && !rel.startsWith('.test-bin/') && rel !== '.rhizome/config.yml') files[rel] = hash(await readFile(full));
  }
  return files;
}

test('a markerless multi-flat KB certifies Markdown indexing even when the model engine is missing', unix, async t => {
  const { root, directory } = await install(t, path.join(repo, 'testdata/ao-kb/booking'));
  const { env, log } = await bin(root);
  const kb = '.kb/config/vault.md';
  await writeFile(path.join(root, kb), '---\nschemaVersion: 8\nproductMode: multi-flat\nproducts: [booking, referrals, waitlist, payments]\n---\n');
  await writeFile(path.join(root, '.kb/config/manifest.json'), '{"siteEngine":{"version":"3.158.0"}}');
  await rm(path.join(root, '.rhizome/source-ownership.yml'));
  const before = await authored(root);
  const report = spawnSync(process.execPath, [path.join(directory, 'cli.mjs'), 'refresh-bindings'], {
    cwd: root, env, input: JSON.stringify({single: true, 'knowledge-only': true}), encoding: 'utf8',
  });
  assert.equal(report.status, 0, report.stdout + report.stderr);
  assert.deepEqual((await readJSON(path.join(directory, 'knowledge-manifest.json'))).context.products,
    ['booking', 'referrals', 'waitlist', 'payments']);
  assert.equal((await readJSON(path.join(directory, 'selection.json'))).product, null);
  const missing = options => check({...options, checkDependencies: async () => ({uv: {ready: false, message: 'uv is missing'}})});
  assert.equal((await assess(root, {check: missing})).next, 'index');

  const indexed = cli(root, env, 'index');
  assert.equal(indexed.exit, 0, JSON.stringify(indexed));
  assert.equal(indexed.knowledgeIndexReady, true);
  assert.equal(indexed.indexReady, false);
  assert.equal(indexed.bindings.model.status, 'dependency missing');
  assert.match(await log(), /^index$/m);
  assert.equal((await readJSON(path.join(directory, 'index-receipt.json'))).model, 'pending');
  assert.deepEqual(await authored(root), before);

  const blocked = await assess(root, {check: missing, verify: async () => {}});
  assert.equal(blocked.next, 'blocked');
  assert.match(blocked.reason, /Shared knowledge is available.*\n.*uv is missing/);
  await writeFile(path.join(root, 'assertions/changed.md'), '# A newly authored assertion\n');
  assert.equal((await assess(root, {check: missing})).next, 'index');
});

test('a schemaVersion 5 KB sets up knowledge-only, without uv, and its files never change', unix, async t => {
  const { root, directory } = await install(t, legacy);
  const { env, log } = await bin(root);
  const before = await authored(root);
  // The fixture is an installation from before editing was enabled: it still carries the
  // starter's former read-only declaration, which refresh lifts and nothing else touches.
  assert.ok(before['.rhizome/source-ownership.yml'], 'the fixture carries the former declaration');
  assert.equal(rows(node(root, env, '.rhizome/modules/ao-kb/scripts/check.mjs'))['source ownership'].status, 'warning');

  const refreshed = cli(root, env, 'refresh-bindings', '--single');
  assert.equal(refreshed.exit, 0, JSON.stringify(refreshed));
  assert.equal(refreshed.bindingsReady, true);
  assert.equal(refreshed.knowledgeReady, true);
  assert.equal(refreshed.modelReady, false, 'refresh reports the computed model state, not a fixed ready');
  assert.equal(refreshed.bindings.model.status, 'not applicable');
  assert.equal(refreshed.indexReady, false);
  assert.deepEqual(refreshed.dependencies, {}, 'no model dependency is looked up');
  const model = await readJSON(path.join(directory, 'manifest.json'));
  assert.equal(model.status, 'not applicable');
  assert.match(model.reason, /schemaVersion 5.*AO's own migration/);
  assert.deepEqual(model.generatedFiles, [], 'no model generation is published');
  await assert.rejects(readFile(path.join(root, '.rhizome/modules/ao-kb/ontology/ao-model.generated.graphql')), { code: 'ENOENT' });
  const scope = await readJSON(path.join(directory, 'knowledge-manifest.json'));
  assert.equal(scope.context.profile, 'product-discovery');
  assert.deepEqual(scope.diagnostics.map(d => d.code), ['ao_ownership_lifted']);
  await assert.rejects(readFile(path.join(root, '.rhizome/source-ownership.yml')), { code: 'ENOENT' }, 'the untouched former declaration lifts to no file');
  delete before['.rhizome/source-ownership.yml'];
  assert.deepEqual(scope.inputs.find(i => i.path === '.kb/config/manifest.json').hash, hash(await readFile(path.join(root, '.kb/config/manifest.json'))), 'a scaffold manifest without siteEngine stays a fingerprint input');

  await writeFile(path.join(root, '.rhizome/config.yml'), 'notes:\n  includes:\n    - "**/*.md"\n');
  let report = node(root, env, '.rhizome/modules/ao-kb/scripts/check.mjs');
  let named = rows(report);
  assert.equal(report.bindingsReady, true);
  assert.equal(report.indexReady, false);
  assert.equal(named.schemaVersion.status, 'ok');
  assert.match(named.schemaVersion.message, /legacy spelling adapter.*not applicable below schemaVersion 8.*AO's own migration/);
  assert.equal(named['source ownership'].status, 'ok');
  assert.match(named['source ownership'].message, /No source ownership declaration/);
  for (const name of ['model compiler dependencies', 'model bindings']) {
    assert.equal(named[name].status, 'not applicable', name);
    assert.match(named[name].message, /schemaVersion 5/, name);
  }
  assert.equal(named['model index'].status, 'pending');
  assert.match(named['model index'].message, /knowledge index receipt/);
  assert.equal(named['note includes'].status, 'warning', 'curation documents beyond the registry need their include');
  assert.match(named['note includes'].message, /\.kb\/curation\/\*\.md/);
  await writeFile(path.join(root, '.rhizome/config.yml'), 'notes:\n  includes:\n    - "**/*.md"\n    - ".kb/curation/*.md"\n');
  assert.equal(rows(node(root, env, '.rhizome/modules/ao-kb/scripts/check.mjs'))['note includes'].status, 'ok');

  const indexed = cli(root, env, 'index');
  assert.equal(indexed.exit, 0, JSON.stringify(indexed));
  assert.equal(indexed.indexReady, true);
  assert.match(await log(), /^index$/m, 'the index command runs real indexing');
  const receipt = await readJSON(path.join(directory, 'index-receipt.json'));
  assert.equal(receipt.model, 'not applicable');
  assert.equal(receipt.knowledgeFingerprint, scope.fingerprint);
  assert.equal(receipt.sourceSignature, await indexSignature(root, null, null));

  report = node(root, env, '.rhizome/modules/ao-kb/scripts/check.mjs');
  named = rows(report);
  assert.equal(report.bindingsReady, true);
  assert.equal(report.indexReady, true);
  assert.equal(named['model index'].status, 'ok');
  assert.doesNotMatch(await log(), /uv/);
  assert.deepEqual(await authored(root), before, 'no other file in the KB changes');
});

test('the site source signature stales on every bound document and an underscore-named artifact (schemaVersion 5)', unix, async t => {
  const { root, directory } = await install(t, legacy);
  const { env } = await bin(root);
  assert.equal(cli(root, env, 'refresh-bindings', '--single').exit, 0);
  const ready = () => node(root, env, '.rhizome/modules/ao-kb/scripts/check.mjs').indexReady;
  assert.equal(cli(root, env, 'index').indexReady, true);
  const file = name => path.join(root, name);
  // An ordinary note outside the site inventory never stales it.
  await mkdir(file('notes'), { recursive: true });
  await writeFile(file('notes/team.md'), '# Team\n');
  assert.equal(ready(), true);
  for (const [label, change] of [
    ['edit a map of content', () => writeFile(file('_moc.md'), '# Map of Content — edited\n')],
    ['add a map of content', () => writeFile(file('MOCs/ferries.md'), '# Ferries\n')],
    ['delete a submission', () => rm(file('_improvements/add-text-alerts.md'))],
    ['add a nested submission', () => mkdir(file('_improvements/new-idea'), { recursive: true }).then(() => writeFile(file('_improvements/new-idea/new-idea.md'), '---\nstatus: pending\n---\n'))],
    ['edit a curation document', () => writeFile(file('.kb/curation/review-log.md'), '---\nupdatedAt: "2026-06-01"\n---\n# Review log\n')],
    ['add a curation document', () => writeFile(file('.kb/curation/new-report.md'), '# New report\n')],
    ['edit an underscore-named artifact', () => writeFile(file('artifacts/plans/_working-notes.md'), '# Working notes, edited\n')],
  ]) {
    await change();
    assert.equal(ready(), false, label);
    assert.equal(cli(root, env, 'index').indexReady, true, `${label}: reindexing restores indexReady`);
    assert.equal(ready(), true, label);
  }
  // Archived submissions and raw sources are outside the inventory.
  await writeFile(file('_improvements/_archive/later.md'), '---\nstatus: applied\n---\n');
  await mkdir(file('sources/_raw/more'), { recursive: true });
  await writeFile(file('sources/_raw/more/raw.md'), 'raw\n');
  assert.equal(ready(), true);
  assert.equal((await readJSON(path.join(directory, 'manifest.json'))).status, 'not applicable');
});

test('the site source signature covers the model sources and the site inventory at schemaVersion 8', async t => {
  const model = path.join(repo, 'testdata/ao-kb-model');
  const { root, directory } = await install(t, path.join(model, 'account'));
  const recorded = JSON.parse(await readFile(path.join(model, 'intermediate.json'), 'utf8'));
  const exportModel = async () => {
    const ir = structuredClone(recorded);
    for (const input of ir.inputs) {
      try { input.hash = hash(await readFile(path.join(root, input.path))); }
      catch (error) { if (error.code === 'ENOENT') input.hash = null; else throw error; }
    }
    return ir;
  };
  const options = { root, directory, selection: { formatVersion: 1, product: 'alpha', toolkit: null }, exportModel, validate: async () => {} };
  const deps = async () => ({ uv: { ready: true }, rzm: { ready: true } });
  await refresh(options);
  const receipt = async () => {
    const m = await readJSON(path.join(directory, 'manifest.json'));
    const k = await readJSON(path.join(directory, 'knowledge-manifest.json'));
    await writeFile(path.join(directory, 'index-receipt.json'), JSON.stringify({ fingerprint: m.fingerprint, sdlHash: m.sdlHash, knowledgeFingerprint: k.fingerprint,
      sourceSignature: await indexSignature(root, await exportModel(), 'alpha') }));
  };
  const ready = async () => (await check({ ...options, checkDependencies: deps })).indexReady;
  await receipt();
  assert.equal(await ready(), true);
  // An old receipt that signed only the adapter's sources expires once.
  const old = await readJSON(path.join(directory, 'index-receipt.json'));
  const files = [...new Set([...recorded.sources, ...recorded.knowledgeSources].map(s => s.path))].sort();
  const revisions = [];
  for (const name of files) revisions.push([name, await readFile(path.join(root, name)).then(hash, () => null)]);
  await writeFile(path.join(directory, 'index-receipt.json'), JSON.stringify({ ...old, sourceSignature: hash(JSON.stringify(revisions, null, 2) + '\n') }));
  assert.equal(await ready(), false, 'a receipt signed before the site inventory existed asks for one reindex');
  await receipt();
  for (const [label, name, stales] of [
    ['a new account map of content', '_moc.md', true],
    ['a selected product submission', 'products/alpha/_improvements/idea/idea.md', true],
    ['a curation document', '.kb/curation/log.md', true],
    ['an underscore-named artifact', 'artifacts/_scratch.md', true],
    ['another product\'s map of content', 'products/beta/MOCs/beta.md', false],
  ]) {
    await mkdir(path.dirname(path.join(root, name)), { recursive: true });
    await writeFile(path.join(root, name), '---\nstatus: pending\n---\n# Added\n');
    assert.equal(await ready(), !stales, label);
    await receipt();
    assert.equal(await ready(), true, `${label}: reindexing restores indexReady`);
  }
});

test('the inventory follows the type and admission path rules, as a deliberate superset', async () => {
  const files = await siteInventory(legacy, null);
  for (const name of ['_moc.md', 'MOCs/routes.md', 'artifacts/plans/_working-notes.md', '_improvements/how-to-submit.md',
    '_improvements/split-timetable/attachments/draft-table.md', '.kb/curation/_conflicts.md', '.kb/curation/vocabulary-report.md']) {
    assert.ok(files.includes(name), name);
  }
  for (const name of ['_improvements/_archive/old-request.md', '_improvements/_pending-attachments/photo-notes.md', 'README.md', '.kb/config/vault.md']) {
    assert.ok(!files.includes(name), name);
  }
  assert.ok(!files.some(name => name.startsWith('sources/_raw/')));
  assert.deepEqual(files, [...files].sort());
});

test('legacy admission covers single-product schemaVersion 4 through 8 and refuses the rest', async t => {
  const { root, directory } = await install(t, legacy);
  const vault = path.join(root, '.kb/config/vault.md');
  const original = await readFile(vault, 'utf8');
  const single = { formatVersion: 1, product: null };
  for (const version of [4, 5, 7]) {
    await writeFile(vault, original.replace('schemaVersion: 5', `schemaVersion: ${version}`));
    assert.equal((await knowledge(root, directory, single)).schemaVersion, version);
  }
  for (const version of [3, 9]) {
    await writeFile(vault, original.replace('schemaVersion: 5', `schemaVersion: ${version}`));
    await assert.rejects(knowledge(root, directory, single), /ao_schema_unsupported/);
  }
  await writeFile(vault, original.replace(/^productMode: .*$/m, 'productMode: multi-nested'));
  await assert.rejects(knowledge(root, directory, single), /ao_schema_unsupported:.*legacy product-mode accounts are not supported.*AO's own migration/);
  await writeFile(vault, original);
  await assert.rejects(knowledge(root, directory, { formatVersion: 1, product: 'harbor' }), /ao_schema_unsupported/);
  // A scaffold manifest without siteEngine reads as absent, but a recorded engine must name a release.
  await writeFile(path.join(root, '.kb/config/manifest.json'), JSON.stringify({ toolkit: { version: '4.2.0' }, siteEngine: { version: 'latest' } }));
  await assert.rejects(knowledge(root, directory, single), /ao_toolkit_pin/);
});

test('a profile the scalar reader refuses is omitted with a note and never fails refresh', async t => {
  const { root, directory } = await install(t, legacy);
  const vault = path.join(root, '.kb/config/vault.md');
  await writeFile(vault, (await readFile(vault, 'utf8')).replace('profile: "product-discovery"', 'profile: [a, b]'));
  const scope = await knowledge(root, directory, { formatVersion: 1, product: null });
  assert.equal(scope.context.profile, undefined);
  assert.equal(scope.notes[0].code, 'ao_profile_unreadable');
  const manifest = await refresh({ root, directory, selection: { formatVersion: 1, product: null, toolkit: null }, validate: async () => {} });
  assert.equal(manifest.status, 'not applicable');
  assert.equal((await readJSON(path.join(directory, 'knowledge-manifest.json'))).diagnostics[0].code, 'ao_profile_unreadable');
});

async function installEmpty(t) {
  const root = await realpath(await mkdtemp(path.join(tmpdir(), 'ao-kb-native-')));
  t.after(() => rm(root, { recursive: true, force: true }));
  for (const dir of ['bindings', 'scripts', 'ontology']) await cp(path.join(starter, dir), path.join(root, '.rhizome/modules/ao-kb', dir), { recursive: true });
  await mkdir(path.join(root, '.rhizome/modules/ao-kb/actions'), { recursive: true });
  await writeFile(path.join(root, '.rhizome/modules/ao-kb/actions/check.yaml'), 'run: {}\n');
  await writeFile(path.join(root, '.rhizome/config.yml'), 'notes:\n  includes:\n    - "**/*.md"\n');
  return { root, directory: path.join(root, '.rhizome/modules/ao-kb/bindings') };
}

test('native mode initializes, indexes, preserves bare refresh, and stales on model YAML edits without vault.md or uv', unix, async t => {
  const { root, directory } = await installEmpty(t);
  const { env, log } = await bin(root);

  // Standalone native vault without .kb/config/vault.md or selection.json is ready in lifecycle
  // readiness without refresh-bindings, while toolkit preflight check still notes missing vault.md.
  assert.equal((await assess(root)).next, 'ready');
  assert.equal(rows(node(root, env, '.rhizome/modules/ao-kb/scripts/check.mjs'))['AO KB root'].status, 'error');

  // Mutual exclusivity and non-refresh-bindings rejections.
  for (const args of [
    ['refresh-bindings', '--native', '--single'],
    ['refresh-bindings', '--native', '--product', 'alpha'],
    ['refresh-bindings', '--native', '--toolkit', root],
    ['check', '--native'],
    ['index', '--native'],
  ]) {
    const rejected = cli(root, env, ...args);
    assert.equal(rejected.exit, 1, args.join(' '));
  }

  // Native refresh via action JSON stdin ({native: true}) without .kb/config/vault.md or uv.
  const jsonRefresh = spawnSync(process.execPath, [path.join(directory, 'cli.mjs'), 'refresh-bindings'], {
    cwd: root, env, input: JSON.stringify({ native: true }), encoding: 'utf8',
  });
  assert.equal(jsonRefresh.status, 0, jsonRefresh.stdout + jsonRefresh.stderr);
  const refreshed = JSON.parse(jsonRefresh.stdout);
  assert.equal(refreshed.bindingsReady, true);
  assert.equal(refreshed.knowledgeReady, true);
  assert.equal(refreshed.modelReady, false);
  assert.equal(refreshed.bindings.model.status, 'not applicable');
  assert.deepEqual(refreshed.dependencies, {});
  assert.deepEqual(await readJSON(path.join(directory, 'selection.json')), {
    formatVersion: 1, mode: 'native', accountRoot: '.', product: null, toolkit: null,
  });
  const modelManifest = await readJSON(path.join(directory, 'manifest.json'));
  assert.equal(modelManifest.status, 'not applicable');
  assert.match(modelManifest.reason, /Native Rhizome KB mode/);
  assert.match(await log(), /config add-note-includes model\/\*\*\/\*\.yaml/);
  assert.doesNotMatch(await log(), /\buv\b/);

  // Simulate rzm config add-note-includes having updated config.yml.
  await writeFile(path.join(root, '.rhizome/config.yml'), 'notes:\n  includes:\n    - "**/*.md"\n    - "model/**/*.yaml"\n');
  const checked = node(root, env, '.rhizome/modules/ao-kb/scripts/check.mjs');
  assert.equal(checked.checks.length, 15);
  const named = rows(checked);
  assert.equal(named['AO KB root'].status, 'ok');
  assert.equal(named.schemaVersion.status, 'ok');
  assert.equal(named['product mode'].status, 'ok');
  assert.equal(named['toolkit stamp'].status, 'not applicable');
  assert.equal(named['saved analysis'].status, 'not applicable');
  assert.equal(named['note includes'].status, 'ok');

  // Bare refresh {} preserves mode: 'native'.
  const bare = cli(root, env, 'refresh-bindings');
  assert.equal(bare.exit, 0, JSON.stringify(bare));
  assert.equal((await readJSON(path.join(directory, 'selection.json'))).mode, 'native');

  // Readiness transitions: index -> ready.
  assert.equal((await assess(root)).next, 'index');
  await mkdir(path.join(root, 'model'), { recursive: true });
  await writeFile(path.join(root, 'model/intake.yaml'), 'items:\n  - id: ITEM-1\n    kind: workflow\n    name: Intake\n');
  const indexed = cli(root, env, 'index');
  assert.equal(indexed.exit, 0, JSON.stringify(indexed));
  assert.equal(indexed.indexReady, true);
  assert.equal((await assess(root, { verify: async () => {} })).next, 'ready');

  // Editing model/intake.yaml expires the index receipt cleanly.
  await writeFile(path.join(root, 'model/intake.yaml'), 'items:\n  - id: ITEM-1\n    kind: workflow\n    name: Intake v2\n');
  assert.equal(node(root, env, '.rhizome/modules/ao-kb/scripts/check.mjs').indexReady, false);
  assert.equal(cli(root, env, 'index').indexReady, true);
  assert.equal(node(root, env, '.rhizome/modules/ao-kb/scripts/check.mjs').indexReady, true);

  // readBindingFreshness exposes native reason directly.
  const freshness = await readBindingFreshness(async p => {
    if (p === BINDING_MANIFESTS.model) return await readFile(path.join(directory, 'manifest.json'), 'utf8');
    if (p === BINDING_MANIFESTS.knowledge) return await readFile(path.join(directory, 'knowledge-manifest.json'), 'utf8');
    return undefined;
  });
  assert.equal(freshness.state, 'not applicable');
  assert.match(freshness.notice, /Native Rhizome KB mode/);
});

test('switching from toolkit to native withdraws stale model SDL and generated views, and switching back clears native mode', unix, async t => {
  const model = path.join(repo, 'testdata/ao-kb-model');
  const { root, directory } = await install(t, path.join(model, 'account'));
  const recorded = JSON.parse(await readFile(path.join(model, 'intermediate.json'), 'utf8'));
  const exportModel = async () => {
    const ir = structuredClone(recorded);
    for (const input of ir.inputs) {
      try { input.hash = hash(await readFile(path.join(root, input.path))); }
      catch (error) { if (error.code === 'ENOENT') input.hash = null; else throw error; }
    }
    return ir;
  };
  await refresh({ root, directory, selection: { formatVersion: 1, product: 'alpha', toolkit: null }, exportModel, validate: async () => {} });
  const modelSdl = path.join(directory, '../ontology/ao-model.generated.graphql');
  const generatedView = path.join(directory, '../views/knowledge/AOKBModel_group_product.yaml');
  assert.ok(await readFile(modelSdl, 'utf8'));
  assert.ok(await readFile(generatedView, 'utf8'));

  // Switch toolkit -> native: withdraws ao-model.generated.graphql and generated views.
  const { env } = await bin(root);
  const toNative = cli(root, env, 'refresh-bindings', '--native');
  assert.equal(toNative.exit, 0, JSON.stringify(toNative));
  await assert.rejects(readFile(modelSdl), { code: 'ENOENT' });
  await assert.rejects(readFile(generatedView), { code: 'ENOENT' });
  assert.equal((await readJSON(path.join(directory, 'selection.json'))).mode, 'native');

  // Switch native -> toolkit (--single on legacy vault): clears mode: 'native'.
  await writeFile(path.join(root, '.kb/config/vault.md'), '---\nschemaVersion: 5\nproductMode: single\n---\n');
  await rm(path.join(root, 'products'), { recursive: true, force: true });
  const toSingle = cli(root, env, 'refresh-bindings', '--single');
  assert.equal(toSingle.exit, 0, JSON.stringify(toSingle));
  const afterSelection = await readJSON(path.join(directory, 'selection.json'));
  assert.equal(afterSelection.mode, undefined);
  assert.equal(afterSelection.product, null);
});

test('siteInventory walks model/**/*.yaml and selected product model YAML while ignoring unselected products', async t => {
  const root = await realpath(await mkdtemp(path.join(tmpdir(), 'ao-kb-model-inv-')));
  t.after(() => rm(root, { recursive: true, force: true }));
  for (const name of ['model/intake.yaml', 'model/nested/rules.yaml', 'products/alpha/model/flow.yaml', 'products/beta/model/flow.yaml']) {
    await mkdir(path.dirname(path.join(root, name)), { recursive: true });
    await writeFile(path.join(root, name), 'items: []\n');
  }
  const single = await siteInventory(root, null);
  assert.deepEqual(single, ['model/intake.yaml', 'model/nested/rules.yaml']);
  const alpha = await siteInventory(root, 'alpha');
  assert.deepEqual(alpha, ['model/intake.yaml', 'model/nested/rules.yaml', 'products/alpha/model/flow.yaml']);
});

test('read-evidence accepts expanded structured text extensions and enforces selected-product raw evidence scope', async t => {
  const root = await realpath(await mkdtemp(path.join(tmpdir(), 'ao-kb-evidence-scope-')));
  t.after(() => rm(root, { recursive: true, force: true }));
  await mkdir(path.join(root, 'sources/_raw'), { recursive: true });
  await mkdir(path.join(root, 'products/alpha/sources/_raw'), { recursive: true });
  await mkdir(path.join(root, 'products/beta/sources/_raw'), { recursive: true });
  await mkdir(path.join(root, '.rhizome/modules/ao-kb/bindings'), { recursive: true });

  for (const [file, content] of [
    ['sources/_raw/data.csv', 'id,name\n1,Alice\n'],
    ['sources/_raw/schema.sql', 'CREATE TABLE orders (id INT);\n'],
    ['sources/_raw/protocol.tla', '---- MODULE Protocol ----\n====\n'],
    ['sources/_raw/payload.json', '{"ok":true}\n'],
    ['products/alpha/sources/_raw/spec.tla', '---- MODULE Alpha ----\n====\n'],
    ['products/beta/sources/_raw/spec.tla', '---- MODULE Beta ----\n====\n'],
  ]) {
    await writeFile(path.join(root, file), content);
    if (!file.startsWith('products/')) assert.deepEqual(await readEvidence(root, file), { content });
  }

  // Without selection.json, product-scoped raw evidence is refused.
  await assert.rejects(readEvidence(root, 'products/alpha/sources/_raw/spec.tla'), /outside selected product AO evidence/);

  // With selection.product === 'alpha', alpha is allowed and beta is refused.
  await writeFile(path.join(root, '.rhizome/modules/ao-kb/bindings/selection.json'), JSON.stringify({ formatVersion: 1, product: 'alpha' }));
  assert.deepEqual(await readEvidence(root, 'products/alpha/sources/_raw/spec.tla'), { content: '---- MODULE Alpha ----\n====\n' });
  await assert.rejects(readEvidence(root, 'products/beta/sources/_raw/spec.tla'), /outside selected product AO evidence/);

  // Symlink inside selected product raw evidence is still refused.
  await symlink(path.join(root, 'sources/_raw/data.csv'), path.join(root, 'products/alpha/sources/_raw/alias.csv'));
  await assert.rejects(readEvidence(root, 'products/alpha/sources/_raw/alias.csv'), /symlink/);

  // Expanded locators-core helpers resolve structured text extensions and normalize whitespace.
  assert.equal(TEXT_FILE_EXT.test('sources/_raw/protocol.tla'), true);
  assert.equal(RAW_EVIDENCE_PATH.test('products/alpha/sources/_raw/data.csv'), true);
  assert.equal(normalizePassageText('  line one \r\n\t line   two  '), 'line one line two');
  const passage = resolvePassage(
    { path: 'sources/s.md', paths: ['sources/_raw/data.csv'], body: '' },
    'L2',
    new Map([['sources/_raw/data.csv', 'id,name\n1,Alice\n']]),
  );
  assert.equal(passage.status, 'resolved');
  assert.deepEqual(passage.lines, ['1,Alice']);
});

test('scope, orient, and inventory support native mode, YAML RECORD ref.notePath, Tier 2 KbGraphRecord, and INTERFACE roots', async t => {
  const reads = path.join(starter, 'scripts/reads');
  const AsyncFunction = (async () => {}).constructor;
  const root = await realpath(await mkdtemp(path.join(tmpdir(), 'ao-kb-reads-native-')));
  t.after(() => rm(root, { recursive: true, force: true }));
  await cp(path.join(reads, 'lib'), path.join(root, '.rhizome/modules/ao-kb/scripts/reads/lib'), { recursive: true });
  await mkdir(path.join(root, '.rhizome/modules/ao-kb/bindings'), { recursive: true });
  await writeFile(path.join(root, '.rhizome/modules/ao-kb/bindings/selection.json'), JSON.stringify({ formatVersion: 1, mode: 'native', accountRoot: '.', product: null, toolkit: null }));

  const nativeScope = await projectionScope(root);
  assert.equal(nativeScope.mode, 'native');
  assert.equal(nativeScope.schemaVersion, null);
  assert.deepEqual(knowledgeProductTags('products/beta/model/intake.yaml', [], []), ['beta']);

  const orientRzm = {
    async ontologyQuery({ query }) {
      if (query.includes('__type(name: "AOKBModelRecord")')) return { ok: true, payload: { data: { __type: null } } };
      if (query.includes('__type(name: "KbGraphRecord")')) return { ok: true, payload: { data: { __type: { possibleTypes: [{ name: 'KbItem' }, { name: 'MigrationTable' }] } } } };
      if (query.includes('semantic:')) return { ok: true, payload: { data: { assertion: [] } } };
      return { ok: true, payload: { data: { assertion: [], r: [] }, extensions: { typedRoots: { r: { status: 'complete' } } } } };
    },
  };
  const cwd = process.cwd();
  process.chdir(root);
  try {
    const oriented = await new AsyncFunction('input', 'rzm', await readFile(path.join(reads, 'orient.js'), 'utf8'))({ aoProducts: null, counts: true }, orientRzm);
    assert.deepEqual(oriented.projectGraphTypes, ['MigrationTable']);
    assert.ok('kbItem' in oriented.totals && 'kbCheck' in oriented.totals && 'migrationTable' in oriented.totals);
    assert.ok(!oriented.next.some(msg => msg.includes('schemaVersion')), 'native mode must not emit schemaVersion < 8 warning');

    // YAML RECORD inventory uses ref { notePath } and filters products/<slug>/model/...
    let capturedRecordQuery = '';
    const recordRzm = {
      async ontologyQuery({ query }) {
        if (query.includes('__type(name: "KbItem")')) {
          return { ok: true, payload: { data: { __type: { kind: 'OBJECT', possibleTypes: null, fields: ['aoId', 'kind', 'products'].map(name => ({ name, type: {} })) } } } };
        }
        capturedRecordQuery = query;
        return {
          ok: true,
          payload: {
            data: {
              r: [
                { ref: { notePath: 'model/intake.yaml' }, kind: 'workflow', products: ['alpha'] },
                { ref: { notePath: 'products/beta/model/intake.yaml' }, kind: 'workflow', products: [] },
              ],
            },
            extensions: { typedRoots: { r: { status: 'complete' } } },
          },
        };
      },
    };
    const inv = await new AsyncFunction('input', 'rzm', await readFile(path.join(reads, 'inventory.js'), 'utf8'))({ type: 'KbItem', groupBy: ['kind'], aoProducts: ['alpha'] }, recordRzm);
    assert.match(capturedRecordQuery, /ref \{ notePath \}/);
    assert.doesNotMatch(capturedRecordQuery, /\bpath\b/);
    assert.equal(inv.counted, 1);
    assert.equal(inv.outOfScope, 1);

    // INTERFACE root KbEvidence selects ... on NoteNode { path }.
    let capturedIfaceQuery = '';
    const ifaceRzm = {
      async ontologyQuery({ query }) {
        if (query.includes('__type(name: "KbEvidence")')) {
          return {
            ok: true,
            payload: {
              data: {
                __type: {
                  kind: 'INTERFACE',
                  possibleTypes: [{ name: 'Assertion', interfaces: [{ name: 'NoteNode' }] }],
                  fields: ['aoId', 'headline', 'products'].map(name => ({ name, type: {} })),
                },
              },
            },
          };
        }
        capturedIfaceQuery = query;
        return {
          ok: true,
          payload: {
            data: { r: [{ path: 'assertions/a1.md', aoId: 'a1', products: [] }] },
            extensions: { typedRoots: { r: { status: 'complete' } } },
          },
        };
      },
    };
    const ev = await new AsyncFunction('input', 'rzm', await readFile(path.join(reads, 'inventory.js'), 'utf8'))({ type: 'KbEvidence', groupBy: [], aoProducts: null }, ifaceRzm);
    assert.match(capturedIfaceQuery, /\.\.\. on NoteNode \{ path \}/);
    assert.equal(ev.counted, 1);
  } finally {
    process.chdir(cwd);
  }
});
