// The model read scripts scope records by the binding compiler's admission. They run here as
// code mode runs them, with `input` and an `rzm` whose typed roots serve synthetic records.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { cpSync, mkdtempSync, mkdirSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const reads = new URL('../../templates/starters/ao-kb/module/scripts/reads/', import.meta.url);
const AsyncFunction = (async () => {}).constructor;

// An account whose typed roots return `types` ({TypeName: rows}). A kind's interface introspects as
// INTERFACE over those types and has no root, as in Rhizome's schema.
// `outcomes` makes a type's root fail ('error') or stop short with that coverage status.
function account(t, files, types, outcomes = {}) {
  const root = realpathSync(mkdtempSync(join(tmpdir(), 'ao-reads-model-')));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  cpSync(new URL('lib/', reads), join(root, '.rhizome/modules/ao-kb/scripts/reads/lib'), { recursive: true });
  for (const [path, text] of Object.entries(files)) {
    mkdirSync(join(root, path, '..'), { recursive: true });
    writeFileSync(join(root, path), text);
  }
  const rows = name => types[name] ?? [];
  const rzm = {
    async ontologyQuery({ query }) {
      if (query.includes('__type(name: "AOKBModelRecord")')) return { ok: true, payload: { data: { __type: { possibleTypes: Object.keys(types).map(name => ({ name })) } } } };
      const shape = query.match(/__type\(name: "(\w+)"\)/);
      if (shape) {
        const concrete = Object.keys(types).filter(name => name.startsWith(`${shape[1]}_`));
        const kind = concrete.length ? 'INTERFACE' : 'OBJECT';
        const fields = kind === 'INTERFACE' ? ['aoValue'] : ['path', 'title', 'aoProductTags', 'v_status'];
        return { ok: true, payload: { data: { __type: { kind, possibleTypes: concrete.map(name => ({ name })), fields: fields.map(name => ({ name, type: {} })) } } } };
      }
      const batch = query.match(/nodes\(refs: (\[.*?\]), first:/);
      if (batch) {
        const byRef = new Map(Object.values(types).flat().map(row => [`${row.ref.notePath}#${row.ref.fragment}`, row]));
        const items = JSON.parse(batch[1]).map(ref => ({ node: byRef.get(ref) ?? null }));
        return { ok: true, payload: { data: { nodes: { items } } } };
      }
      const root = query.match(/r: (\w+)\(/)[1];
      const type = root[0].toUpperCase() + root.slice(1);
      if (outcomes[type] === 'error') return { ok: true, payload: { errors: [{ message: `${type} query failed` }] } };
      return { ok: true, payload: { data: { r: outcomes[type] ? [] : rows(type) }, extensions: { typedRoots: { r: { status: outcomes[type] ?? 'complete', hasMore: false } } } } };
    },
  };
  return async (script, input) => {
    const cwd = process.cwd();
    process.chdir(root);
    try { return await new AsyncFunction('input', 'rzm', readFileSync(new URL(script, reads), 'utf8'))(input, rzm); }
    finally { process.chdir(cwd); }
  };
}

const record = (notePath, fragment, products) => ({
  title: fragment, aoValue: fragment, path: notePath, aoProductTags: products ?? [], ref: { notePath, fragment },
  workspace: { fields: products ? [{ name: 'aoProductTags', values: products, links: [] }] : [] },
});
const marked = {
  '.kb/config/vault.md': '---\nproductMode: multi\nschemaVersion: 8\n---\n',
  'products/alpha/product.yaml': 'slug: alpha\n',
  'products/beta/product.yaml': 'slug: beta\n',
  '.rhizome/modules/ao-kb/bindings/selection.json': '{"product": "alpha"}',
};
// The compiler admitted these for alpha: the product root's rows by location, untagged; account
// rows tagged alpha or `*`; and an untagged child that inherits its container's tag.
const alpha = {
  AOKBModel_flow_product: [record('products/alpha/artifacts/_assets/_model/flow.yaml', 'record:v1:checkout')],
  AOKBModel_flow_account: [
    record('artifacts/_assets/_model/flow.yaml', 'record:v1:signup', ['alpha']),
    record('artifacts/_assets/_model/flow.yaml', 'record:v1:login', ['*']),
    record('artifacts/_assets/_model/flow.yaml', 'record:v1:login/steps/0'),
  ],
};

test('a marked product counts every record the compiler admitted, tagged or not', async t => {
  const run = account(t, marked, alpha);
  const links = await run('model-links.js', { aoProducts: ['alpha'] });
  assert.equal(links.kinds[0].records, 4, JSON.stringify(links));
  assert.equal(links.scope.rowsOutOfScope, 0);
  assert.equal((await run('model-links.js', { aoProducts: ['alpha'], record: 'products/alpha/artifacts/_assets/_model/flow.yaml#record:v1:checkout' })).title, 'record:v1:checkout');
  // A concrete type by its root name, and the account type.
  for (const [type, total] of [['aOKBModel_flow_product', 1], ['AOKBModel_flow_account', 3]]) {
    const counted = await run('inventory.js', { type, groupBy: ['v_status'], aoProducts: ['alpha'] });
    assert.deepEqual([counted.counted, counted.outOfScope], [total, 0], type);
  }
  // The kind's interface has no root: the script refuses it and names the types that do.
  const refused = await run('inventory.js', { type: 'AOKBModel_flow', groupBy: [], aoProducts: ['alpha'] });
  assert.match(refused.error, /AOKBModel_flow is an interface with no query root/);
  assert.deepEqual(refused.types, ['AOKBModel_flow_account', 'AOKBModel_flow_product']);
});

// A shared multi-flat projection keeps every row; AO's account membership then scopes each one.
test('a shared projection scopes rows by tag, and looks a record up only among them', async t => {
  const run = account(t, {
    '.kb/config/vault.md': '---\nproductMode: multi\nschemaVersion: 8\n---\n',
    '.rhizome/modules/ao-kb/bindings/knowledge-manifest.json': '{"status": "ready", "context": {"products": ["alpha", "beta"]}}',
  }, {
    AOKBModel_flow_single: [
      record('artifacts/_assets/_model/flow.yaml', 'record:v1:billing', ['beta']),
      record('artifacts/_assets/_model/flow.yaml', 'record:v1:signup', ['alpha']),
      record('artifacts/_assets/_model/flow.yaml', 'record:v1:login', ['*']),
      record('artifacts/_assets/_model/flow.yaml', 'record:v1:orphan'),
    ],
  });
  const links = await run('model-links.js', { aoProducts: ['alpha'] });
  assert.equal(links.kinds[0].records, 2);
  assert.equal(links.scope.rowsOutOfScope, 2);
  const beta = await run('model-links.js', { aoProducts: ['alpha'], record: 'artifacts/_assets/_model/flow.yaml#record:v1:billing' });
  assert.match(beta.error, /No model record .* in scope/, 'an alpha lookup never returns a beta row');
  assert.equal((await run('model-links.js', { aoProducts: null, record: 'artifacts/_assets/_model/flow.yaml#record:v1:billing' })).title, 'record:v1:billing');
  const counted = await run('inventory.js', { type: 'AOKBModel_flow_single', groupBy: [], aoProducts: ['alpha'] });
  assert.deepEqual([counted.counted, counted.outOfScope], [2, 2]);
});

// In a shared projection an alpha record may name a beta record. The link keeps its authored
// value but never hands back the other product's row, and counts as neither resolved nor broken.
test('a shared projection withholds the target of a link to another product\'s record', async t => {
  const flow = 'artifacts/_assets/_model/flow.yaml';
  const link = (value, fragment) => ({ value, resolved: Boolean(fragment), ref: fragment ? { notePath: flow, fragment, typeName: 'AOKBModel_flow_single' } : null });
  const signup = record(flow, 'record:v1:signup', ['alpha']);
  signup.workspace.fields.push({ name: 'v_next', values: ['billing', 'login', 'gone'], links: [link('billing', 'record:v1:billing'), link('login', 'record:v1:login'), link('gone')] });
  const run = account(t, {
    '.kb/config/vault.md': '---\nproductMode: multi\nschemaVersion: 8\n---\n',
    '.rhizome/modules/ao-kb/bindings/knowledge-manifest.json': '{"status": "ready", "context": {"products": ["alpha", "beta"]}}',
  }, { AOKBModel_flow_single: [record(flow, 'record:v1:billing', ['beta']), signup, record(flow, 'record:v1:login', ['*'])] });
  const out = async aoProducts => JSON.parse(JSON.stringify((await run('model-links.js', { aoProducts, record: `${flow}#record:v1:signup` })).out.find(f => f.field === 'v_next').links));
  assert.deepEqual(await out(['alpha']), [
    { value: 'billing', outOfScope: true },
    { value: 'login', resolved: true, to: `${flow}#record:v1:login`, type: 'AOKBModel_flow_single' },
    { value: 'gone', resolved: false, to: null },
  ]);
  const kind = (await run('model-links.js', { aoProducts: ['alpha'] })).kinds[0];
  assert.deepEqual(kind.fields.v_next, { resolved: 1, unresolved: 1, outOfScope: 1, membershipUnknown: 0 });
  assert.deepEqual(kind.unresolved.first.map(u => u.value), ['gone']);
  assert.deepEqual((await out(null))[0], { value: 'billing', resolved: true, to: `${flow}#record:v1:billing`, type: 'AOKBModel_flow_single' }, 'an account-wide read resolves it');
});

// A shared projection learns whose record a link names only by reading the target's row. When the
// target kind's read fails or stops short, a scoped read names neither the target's path nor its
// type, and says why.
test('a shared projection withholds a link target whose kind could not be read', async t => {
  const flow = 'artifacts/_assets/_model/flow.yaml';
  const screens = 'artifacts/_assets/_model/screen.yaml';
  const signup = record(flow, 'record:v1:signup', ['alpha']);
  signup.workspace.fields.push({ name: 'v_screen', values: ['pay'], links: [{ value: 'pay', resolved: true, ref: { notePath: screens, fragment: 'record:v1:pay', typeName: 'AOKBModel_screen_single' } }] });
  const types = { AOKBModel_flow_single: [signup], AOKBModel_screen_single: [record(screens, 'record:v1:pay', ['beta'])] };
  for (const [read, reported] of [['error', { error: 'AOKBModel_screen_single query failed' }], ['unknown_page_bound', 'unknown_page_bound']]) {
    const run = account(t, {
      '.kb/config/vault.md': '---\nproductMode: multi\nschemaVersion: 8\n---\n',
      '.rhizome/modules/ao-kb/bindings/knowledge-manifest.json': '{"status": "ready", "context": {"products": ["alpha", "beta"]}}',
    }, types, { AOKBModel_screen_single: read });
    const detail = await run('model-links.js', { aoProducts: ['alpha'], record: `${flow}#record:v1:signup` });
    assert.deepEqual(JSON.parse(JSON.stringify(detail.out)), [{ field: 'v_screen', links: [{ value: 'pay', membershipUnknown: true }] }], read);
    assert.deepEqual(detail.coverage.AOKBModel_screen_single, reported, read);
    const kind = (await run('model-links.js', { aoProducts: ['alpha'] })).kinds.find(k => k.kind === 'flow');
    assert.deepEqual(kind.fields.v_screen, { resolved: 0, unresolved: 0, outOfScope: 0, membershipUnknown: 1 }, read);
    const all = await run('model-links.js', { aoProducts: null, record: `${flow}#record:v1:signup` });
    assert.equal(all.out[0].links[0].to, `${screens}#record:v1:pay`, `${read}: an account-wide read needs no membership`);
  }
});

test('a lookup miss is unknown, not absent, when a kind was not read completely', async t => {
  const screens = 'artifacts/_assets/_model/screen.yaml';
  const types = { AOKBModel_flow_single: [record('artifacts/_assets/_model/flow.yaml', 'record:v1:signup')], AOKBModel_screen_single: [record(screens, 'record:v1:pay')] };
  const run = account(t, { '.kb/config/vault.md': '---\nschemaVersion: 8\n---\n' }, types, { AOKBModel_screen_single: 'error' });
  const miss = await run('model-links.js', { aoProducts: null, record: `${screens}#record:v1:pay` });
  assert.equal(miss.found, 'unknown');
  assert.match(miss.reason, /AOKBModel_screen_single/);
  assert.equal(miss.error, undefined, 'an incomplete read never reports absence');
  const complete = account(t, { '.kb/config/vault.md': '---\nschemaVersion: 8\n---\n' }, types);
  const absent = await complete('model-links.js', { aoProducts: null, record: `${screens}#record:v1:gone` });
  assert.match(absent.error, /No model record .* in scope/);
  assert.equal(absent.coverage.AOKBModel_screen_single, 'complete');
});

test('shared product reads inherit the container tag when the child has a different tag', async t => {
  const path = 'artifacts/_assets/_model/collections.yaml';
  const collection = record(path, 'record:v1:collection', ['alpha']);
  const event = record(path, 'record:v1:created', ['beta']);
  event.workspace.parentRef = { ...collection.ref, typeName: 'AOKBModel_collection_single' };
  const run = account(t, {
    '.kb/config/vault.md': '---\nproductMode: multi-flat\nschemaVersion: 8\n---\n',
    '.rhizome/modules/ao-kb/bindings/knowledge-manifest.json': '{"status":"ready","context":{"products":["alpha","beta"]}}',
  }, {
    AOKBModel_collection_single: [collection],
    AOKBModel_event_single: [event],
  });
  for (const [product, expected] of [['alpha', 1], ['beta', 0]]) {
    const aoProducts = [product];
    const inventory = await run('inventory.js', { type: 'AOKBModel_event_single', aoProducts });
    assert.equal(inventory.counted, expected);
    const links = await run('model-links.js', { aoProducts, kinds: ['event'] });
    assert.equal(links.kinds[0]?.records ?? 0, expected);
  }
});
