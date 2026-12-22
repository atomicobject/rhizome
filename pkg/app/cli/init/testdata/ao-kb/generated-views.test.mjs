// Generated model views: refresh writes a record page and a collection page per concrete model
// type, records what it wrote, and keeps a generated view someone edited instead of replacing it.
import test from 'node:test';
import assert from 'node:assert/strict';
import { cp, mkdtemp, readFile, realpath, rename, rm, writeFile } from 'node:fs/promises';
import { readFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { render } from '../../templates/starters/ao-kb/module/bindings/render.mjs';
import { refresh, check } from '../../templates/starters/ao-kb/module/bindings/publish.mjs';
import { hash, readJSON } from '../../templates/starters/ao-kb/module/bindings/runtime.mjs';

const here = path.join(path.dirname(fileURLToPath(import.meta.url)), '../../../../../../testdata/ao-kb-model');
const starter = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../templates/starters/ao-kb/module');
const recorded = JSON.parse(readFileSync(path.join(here, 'intermediate.json'), 'utf8'));
const deps = async () => ({ uv: { ready: true }, rzm: { ready: true } });

// The selected-alpha compiler fixture with the starter's compiler, served by its checked intermediate.
async function fixture(t) {
  const root = await realpath(await mkdtemp(path.join(tmpdir(), 'ao-kb-views-')));
  t.after(() => rm(root, { recursive: true, force: true }));
  await cp(path.join(here, 'account'), root, { recursive: true });
  for (const dir of ['bindings', 'scripts', 'ontology']) await cp(path.join(starter, dir), path.join(root, '.rhizome/modules/ao-kb', dir), { recursive: true });
  const exportModel = async () => {
    const ir = structuredClone(recorded);
    for (const input of ir.inputs) {
      try { input.hash = hash(await readFile(path.join(root, input.path))); }
      catch (error) { if (error.code === 'ENOENT') input.hash = null; else throw error; }
    }
    return ir;
  };
  return { root, directory: path.join(root, '.rhizome/modules/ao-kb/bindings'), selection: { formatVersion: 1, product: 'alpha', toolkit: null }, exportModel, validate: async () => {} };
}

const views = path.join('..', 'views', 'knowledge');
const view = (options, name) => path.join(options.directory, views, name);
const kept = manifest => manifest.diagnostics.filter(d => d.code === 'ao_generated_view_kept').map(d => d.path).sort();
// The model without its `group` kind, as when AO drops a kind from the metamodel.
const withoutGroup = options => async () => {
  const ir = await options.exportModel();
  ir.sources = ir.sources.filter(s => s.kind !== 'group');
  ir.kinds = ir.kinds.filter(k => k.name !== 'group');
  ir.records = ir.records.filter(r => r.kind !== 'group');
  return ir;
};

test('a model file added with new hyphenated kinds compiles both origins with record and collection views', () => {
  const added = render(JSON.parse(readFileSync(path.join(here, 'intermediate-added.json'), 'utf8')));
  for (const origin of ['product', 'account']) {
    const type = `AOKBModel_record_2d_state_${origin}`;
    assert.match(added.sdl, new RegExp(`type ${type} implements AOKBModel_record_2d_state & AOKBModelRecord @node\\(locator: EMBEDDED, label: "Record state"\\)`));
    assert.ok(added.views[`${type}.yaml`] && added.views[`${type}_list.yaml`], type);
  }
  assert.match(added.sdl, /v_next_2d_states: \[String!\] @field\(path: "next-states"\) @references\(to: \["AOKBModel_record_2d_state"\]/);
  assert.match(added.sdl, /v_owner_2d_service: String @field\(path: "owner-service"\) @references\(to: \["AOKBModel_service"\][^\n]*edge: \{name: "serves", direction: OUTBOUND\}/);
  assert.deepEqual(Object.keys(added.views).filter(name => !Object.hasOwn(render(recorded).views, name)).sort(), [
    'AOKBModel_record_2d_state_account.yaml', 'AOKBModel_record_2d_state_account_list.yaml', 'AOKBModel_record_2d_state_product.yaml', 'AOKBModel_record_2d_state_product_list.yaml']);
});

test('refresh records what it generated, and keeps and reports a generated view someone edited', async t => {
  const options = await fixture(t);
  await refresh(options);
  let manifest = await readJSON(path.join(options.directory, 'manifest.json'));
  // Every model record, by perspective, mounts on the generated umbrella interface.
  assert.match(render(recorded).views['AOKBModel_records.yaml'], /id: ao-kb.model-records[\s\S]*entry: model-list.tsx[\s\S]*mount: \{kind: interface, interface: AOKBModelRecord, default: true\}\nparams:\n  - \{name: tab, kind: string\}\n/);
  for (const [name, bytes] of Object.entries(render(recorded).views)) {
    // The open record is on the link, so a list or a record page reopens as it was left.
    assert.match(bytes, /\nparams:\n(?:  - \{name: \w+, kind: string\}\n)*  - \{name: record, kind: string\}\n$/, name);
    assert.equal(await readFile(view(options, name), 'utf8'), bytes, name);
    assert.equal(manifest.generatedHashes[`../views/knowledge/${name}`], hash(bytes), name);
  }
  // One edited view of a kind that stays, one of a kind that goes; the kind's other view is unedited.
  const list = view(options, 'AOKBModel_service_product_list.yaml');
  const record = view(options, 'AOKBModel_group_product.yaml');
  await writeFile(list, (await readFile(list, 'utf8')) + 'params:\n  - { name: sort, kind: string }\n');
  await writeFile(record, '# local record page\n');
  const editedList = await readFile(list, 'utf8');
  const report = await check({...options, checkDependencies: deps});
  assert.equal(report.bindingsReady, true, 'an edited view is a customization, not stale bindings');
  // The edited view of the kind that goes leaves view discovery, where its mount would no longer validate.
  const moved = path.join(options.directory, 'kept-views/AOKBModel_group_product.yaml');
  for (const run of [1, 2]) {
    manifest = await refresh({...options, exportModel: withoutGroup(options)});
    assert.equal(await readFile(list, 'utf8'), editedList, `run ${run}`);
    await assert.rejects(readFile(record), {code: 'ENOENT'}, `run ${run}`);
    assert.equal(await readFile(moved, 'utf8'), '# local record page\n', `run ${run}`);
    await assert.rejects(readFile(view(options, 'AOKBModel_group_product_list.yaml')), {code: 'ENOENT'}, 'an unedited view leaves with its kind');
    // Run 1 moves it and keeps it listed until a refresh finds it gone; run 2 reports the copy once more and drops it.
    assert.deepEqual(kept(manifest), ['.rhizome/modules/ao-kb/bindings/kept-views/AOKBModel_group_product.yaml', '.rhizome/modules/ao-kb/views/knowledge/AOKBModel_service_product_list.yaml'], `run ${run}`);
    assert.equal(manifest.generatedFiles.includes('../views/knowledge/AOKBModel_group_product.yaml'), run === 1, `run ${run}`);
    assert.equal((await check({...options, exportModel: withoutGroup(options), checkDependencies: deps})).bindingsReady, true, `run ${run}`);
  }
  assert.equal(kept(manifest).length, 2);
  assert.equal(manifest.diagnostics.find(d => d.path?.endsWith('service_product_list.yaml')).severity, 'warning');
  await rm(list);
  manifest = await refresh(options);
  assert.equal(await readFile(list, 'utf8'), render(recorded).views['AOKBModel_service_product_list.yaml'], 'a deleted view regenerates');
  assert.equal(await readFile(record, 'utf8'), render(recorded).views['AOKBModel_group_product.yaml'], 'a returning kind regenerates its view');
  assert.equal(await readFile(moved, 'utf8'), '# local record page\n', 'the moved edit stays for its author');
  assert.deepEqual(kept(manifest), []);
});

test('the moved copy of an edited view never replaces an earlier one', async t => {
  const options = await fixture(t);
  await refresh(options);
  const record = view(options, 'AOKBModel_group_product.yaml');
  for (const edit of ['# first\n', '# second\n']) {
    await refresh(options);
    await writeFile(record, edit);
    await refresh({...options, exportModel: withoutGroup(options)});
  }
  assert.equal(await readFile(path.join(options.directory, 'kept-views/AOKBModel_group_product.yaml'), 'utf8'), '# first\n');
  assert.equal(await readFile(path.join(options.directory, 'kept-views/AOKBModel_group_product.2.yaml'), 'utf8'), '# second\n');
});

// Refresh judges each view immediately before it replaces or removes it, so an edit saved after
// refresh first read the views is kept, not overwritten.
test('an edit saved while refresh publishes is kept, never overwritten or removed', async t => {
  const options = await fixture(t);
  await refresh(options);
  const list = view(options, 'AOKBModel_service_product_list.yaml');
  const record = view(options, 'AOKBModel_group_product.yaml');
  let edited = false;
  const renameFile = async (from, to) => {
    // The first model file refresh replaces is the schema, after every view was read and staged.
    if (!edited && to.endsWith('ao-model.generated.graphql')) {
      edited = true;
      await writeFile(list, '# saved mid-publish\n');
      await writeFile(record, '# saved mid-publish\n');
    }
    return rename(from, to);
  };
  const manifest = await refresh({...options, exportModel: withoutGroup(options), renameFile});
  assert.ok(edited);
  assert.equal(await readFile(list, 'utf8'), '# saved mid-publish\n');
  assert.equal(await readFile(path.join(options.directory, 'kept-views/AOKBModel_group_product.yaml'), 'utf8'), '# saved mid-publish\n');
  await assert.rejects(readFile(record), {code: 'ENOENT'});
  assert.deepEqual(kept(manifest), ['.rhizome/modules/ao-kb/bindings/kept-views/AOKBModel_group_product.yaml', '.rhizome/modules/ao-kb/views/knowledge/AOKBModel_service_product_list.yaml']);
  const name = '../views/knowledge/AOKBModel_service_product_list.yaml';
  assert.equal(manifest.generatedHashes[name], hash(render(recorded).views['AOKBModel_service_product_list.yaml']), 'the kept view keeps its generated baseline');
  assert.equal((await readJSON(path.join(options.directory, 'manifest.json'))).status, 'ready');
  assert.equal((await check({...options, exportModel: withoutGroup(options), checkDependencies: deps})).bindingsReady, true);
});

// The final manifest write fails: rollback restores what refresh replaced or removed, except a
// file someone changed after refresh wrote it.
const failManifest = save => async (from, to) => {
  if (path.basename(to) === 'manifest.json') {
    await save();
    throw new Error('ao_test_failure: the manifest write failed');
  }
  return rename(from, to);
};
const codes = error => error.diagnostics.map(d => d.code);

test('a failed publish keeps a view saved after refresh wrote it and restores the rest', async t => {
  const options = await fixture(t);
  await refresh(options);
  const list = view(options, 'AOKBModel_service_product_list.yaml');
  const renameFile = failManifest(() => writeFile(list, '# saved after refresh wrote it\n'));
  await assert.rejects(refresh({...options, exportModel: withoutGroup(options), renameFile}), error => {
    assert.deepEqual(codes(error), ['ao_test_failure', 'ao_generated_view_kept']);
    return true;
  });
  assert.equal(await readFile(list, 'utf8'), '# saved after refresh wrote it\n');
  for (const name of ['AOKBModel_group_product.yaml', 'AOKBModel_group_product_list.yaml']) {
    assert.equal(await readFile(view(options, name), 'utf8'), render(recorded).views[name], `rollback restores ${name}`);
  }
  const manifest = await readJSON(path.join(options.directory, 'manifest.json'));
  assert.equal(manifest.status, 'stale');
  assert.deepEqual(kept(manifest), ['.rhizome/modules/ao-kb/views/knowledge/AOKBModel_service_product_list.yaml']);
  await refresh(options);
  assert.equal(await readFile(list, 'utf8'), '# saved after refresh wrote it\n', 'the next refresh judges the save as an edit');
});

// A failed refresh restores a schema that still mounts the view, so an orphaned edit stays live;
// it moves to kept-views/ only once a refresh without its kind succeeds.
test('an edited view whose kind is dropped moves aside only after the refresh succeeds', async t => {
  const options = await fixture(t);
  await refresh(options);
  const record = view(options, 'AOKBModel_group_product.yaml');
  const moved = path.join(options.directory, 'kept-views/AOKBModel_group_product.yaml');
  const at = '.rhizome/modules/ao-kb/bindings/kept-views/AOKBModel_group_product.yaml';
  await writeFile(record, '# local record page\n');
  await assert.rejects(refresh({...options, exportModel: withoutGroup(options), renameFile: failManifest(async () => {})}), error => {
    assert.equal(codes(error)[0], 'ao_test_failure');
    return true;
  });
  assert.equal(await readFile(record, 'utf8'), '# local record page\n', 'the restored schema still mounts the edited view');
  await assert.rejects(readFile(moved), {code: 'ENOENT'});
  const manifest = await refresh({...options, exportModel: withoutGroup(options)});
  assert.deepEqual(kept(manifest), [at]);
  assert.equal(await readFile(moved, 'utf8'), '# local record page\n');
  await assert.rejects(readFile(record), {code: 'ENOENT'});
  await refresh({...options, exportModel: withoutGroup(options)});
  await assert.rejects(readFile(path.join(options.directory, 'kept-views/AOKBModel_group_product.2.yaml')), {code: 'ENOENT'});
});

test('a KB refreshed before collection views gains them, keeping a view edited or authored outside refresh', async t => {
  const options = await fixture(t);
  await refresh(options);
  // Releases up to 0.55 wrote record views only, with no params, and recorded no hashes.
  const file = path.join(options.directory, 'manifest.json');
  const legacy = await readJSON(file);
  const later = name => name.endsWith('_list.yaml') || name.endsWith('/AOKBModel_records.yaml') || name === 'AOKBModel_records.yaml';
  delete legacy.generatedHashes;
  legacy.generatedFiles = legacy.generatedFiles.filter(name => !later(name));
  await writeFile(file, JSON.stringify(legacy));
  for (const name of Object.keys(render(recorded).views)) {
    const type = name.replace('.yaml', '');
    if (later(name)) await rm(view(options, name));
    else await writeFile(view(options, name), `apiVersion: rhizome.view.v1\nid: ao-kb.model.${type}\nname: Model record\nsource: {kind: custom, entry: model.tsx}\nmount: {kind: node, type: ${type}, default: true}\n`);
  }
  const record = view(options, 'AOKBModel_service_product.yaml');
  await writeFile(record, '# local record page\n');
  const authored = view(options, 'AOKBModel_user_product_list.yaml');
  await writeFile(authored, '# a collection page written before refresh made one\n');
  assert.equal((await check({...options, checkDependencies: deps})).status, 'stale');
  const manifest = await refresh(options);
  for (const [name, bytes] of Object.entries(render(recorded).views)) {
    if (!['AOKBModel_service_product.yaml', 'AOKBModel_user_product_list.yaml'].includes(name)) assert.equal(await readFile(view(options, name), 'utf8'), bytes, name);
  }
  assert.equal(await readFile(record, 'utf8'), '# local record page\n');
  assert.equal(await readFile(authored, 'utf8'), '# a collection page written before refresh made one\n');
  assert.deepEqual(kept(manifest), ['.rhizome/modules/ao-kb/views/knowledge/AOKBModel_service_product.yaml', '.rhizome/modules/ao-kb/views/knowledge/AOKBModel_user_product_list.yaml']);
  assert.equal(Object.keys(manifest.generatedHashes).length, manifest.generatedFiles.length);
  assert.equal((await check({...options, checkDependencies: deps})).bindingsReady, true);
});

// A refresh that stops after writing its manifest but before moving an orphaned edit (a crash,
// or a move that fails) keeps the edit in the inventory, so the next refresh judges it again.
test('an orphaned edit whose move did not happen is moved by the next refresh', async t => {
  const options = await fixture(t);
  await refresh(options);
  const record = view(options, 'AOKBModel_group_product.yaml');
  const moved = path.join(options.directory, 'kept-views/AOKBModel_group_product.yaml');
  const at = '.rhizome/modules/ao-kb/bindings/kept-views/AOKBModel_group_product.yaml';
  await writeFile(record, '# local record page\n');
  const stuck = async (from, to) => {
    if (String(to).includes(`${path.sep}kept-views${path.sep}`)) throw Object.assign(new Error('simulated stop'), {code: 'EIO'});
    return rename(from, to);
  };
  const first = await refresh({...options, exportModel: withoutGroup(options), renameFile: stuck});
  assert.equal(await readFile(record, 'utf8'), '# local record page\n', 'the move did not happen');
  assert.ok(first.diagnostics.some(d => d.code === 'ao_generated_view_kept' && /could not move/.test(d.message)));
  const saved = await readJSON(path.join(options.directory, 'manifest.json'));
  assert.ok(saved.generatedFiles.includes('../views/knowledge/AOKBModel_group_product.yaml'), 'the pending orphan stays in the inventory');
  const retry = await refresh({...options, exportModel: withoutGroup(options)});
  assert.deepEqual(kept(retry), [at]);
  assert.equal(await readFile(moved, 'utf8'), '# local record page\n');
  await assert.rejects(readFile(record), {code: 'ENOENT'});
  const settled = await refresh({...options, exportModel: withoutGroup(options)});
  assert.ok(!settled.generatedFiles.includes('../views/knowledge/AOKBModel_group_product.yaml'), 'a moved orphan leaves the inventory');
  assert.equal(await readFile(moved, 'utf8'), '# local record page\n');
});
