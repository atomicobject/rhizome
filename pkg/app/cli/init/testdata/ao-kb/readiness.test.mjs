import test from 'node:test';
import assert from 'node:assert/strict';
import {mkdtemp, realpath, mkdir, writeFile, rm, cp} from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import {assess} from '../../templates/starters/ao-kb/module/scripts/readiness.mjs';

async function fixture(t, products = []) {
  const root = await realpath(await mkdtemp(path.join(os.tmpdir(), 'ao-ready-')));
  t.after(() => rm(root, {recursive: true, force: true}));
  await cp(new URL('../../templates/starters/ao-kb/module', import.meta.url), path.join(root, '.rhizome/modules/ao-kb'), {recursive: true});
  const write = async (name, text) => { await mkdir(path.dirname(path.join(root, name)), {recursive: true}); await writeFile(path.join(root, name), text); };
  await write('.rhizome/config.yml', '{}\n');
  await write('.kb/config/vault.md', `---\nschemaVersion: 8\nproductMode: ${products.length ? 'multi' : 'single'}\nproducts: [${products.join(', ')}]\n---\n`);
  await write('.rhizome/source-ownership.yml', 'sources:\n  - owner: AO\n    reason: AO owns these files\n    paths:\n      - .kb/**\n      - assertions/**\n      - sources/**\n      - concepts/**\n      - artifacts/**\n      - products/**\n');
  const pin = JSON.parse(await (await import('node:fs/promises')).readFile(path.join(root, '.rhizome/modules/ao-kb/bindings/toolkit-pin.json')));
  if (products.length) await write(".kb/config/manifest.json", JSON.stringify({siteEngine: {version: pin.version, source: pin.source}}));
  for (const product of products) {
    await write(`products/${product}/.kb/config/product.yaml`, `slug: ${product}\naccount: ../..\n`);
    await write(`products/${product}/.kb/config/manifest.json`, JSON.stringify({siteEngine: {version: pin.version, source: pin.source}}));
  }
  return {root, write};
}
test('unambiguous single-product setup is automatic', async t => {
  const {root} = await fixture(t);
  assert.deepEqual((await assess(root)).input, {single: true});
});
test('unmarked entries under products do not block single-product setup', async t => {
  const {root, write} = await fixture(t);
  await write('products/README.md', '# Products\n');
  await write('products/drafts/README.md', '# Drafts\n');
  const result = await assess(root);
  assert.equal(result.next, 'prepare', JSON.stringify(result));
  assert.deepEqual(result.input, {single: true});
});
test('markerless multi-flat setup prepares shared knowledge before checking the engine', async t => {
  const {root, write} = await fixture(t);
  await write('.kb/config/vault.md', '---\nschemaVersion: 8\nproductMode: multi-flat\nproducts: [alpha, beta, gamma, delta]\n---\n');
  await write('.kb/config/manifest.json', '{"siteEngine":{"version":"3.158.0"}}');
  const result = await assess(root);
  assert.equal(result.next, 'prepare', JSON.stringify(result));
  assert.deepEqual(result.input, {single: true, 'knowledge-only': true});

  await write('.rhizome/modules/ao-kb/bindings/selection.json', '{"formatVersion":1,"product":null}');
  const preflight = () => ({checks: []});
  const modelPending = {sharedMultiFlat: true, knowledgeReady: true, diagnostics: [{code: 'ao_bindings_stale', severity: 'error'}]};
  assert.equal((await assess(root, {preflight, check: async () => modelPending})).next, 'index');
  const indexed = {preflight, check: async () => ({...modelPending, knowledgeIndexReady: true})};
  assert.equal((await assess(root, {...indexed, verify: async () => { throw new Error('curation is missing from the current index'); }})).next, 'index');
  assert.equal((await assess(root, {...indexed, verify: async () => {}})).next, 'prepare');
});
test('invalid multi-product setup cannot fall back to single-product mode', async t => {
  const {root} = await fixture(t, ['alpha']);
  await rm(path.join(root, 'products/alpha/.kb/config/manifest.json'));
  assert.equal((await assess(root)).next, 'blocked');
});
test('one eligible product is automatic and multiple products require an explicit choice', async t => {
  const one = await fixture(t, ['alpha']);
  const resultOne = await assess(one.root);
  assert.deepEqual(resultOne.input, {product: 'alpha'}, JSON.stringify(resultOne));
  const many = await fixture(t, ['alpha', 'beta']);
  const result = await assess(many.root);
  assert.equal(result.next, 'needs-input');
  assert.deepEqual(result.recovery[0].choices, ['alpha', 'beta']);
});
test('empty verified KB can be ready and missing dependencies have an actionable reason', async t => {
  const {root, write} = await fixture(t);
  await write('.rhizome/modules/ao-kb/bindings/selection.json', '{"formatVersion":1,"product":null}');
  const preflight = () => ({checks: [{name: 'note includes', status: 'ok'}]});
  assert.equal((await assess(root, {preflight, verify: async () => {}, check: async () => ({bindingsReady: true, indexReady: true})})).next, 'ready');
  const failure = await assess(root, {preflight, verify: async () => {}, check: async () => ({bindingsReady: false, dependencies: {uv: {ready: false, message: 'uv is missing'}}, diagnostics: [{severity: 'error', code: 'ao_dependency_missing', message: 'Install uv'}]})});
  assert.equal(failure.next, 'blocked');
  assert.match(failure.reason, /uv is missing/);
  assert.equal(failure.recovery[0].kind, 'retry');
});

test('readiness delegates source admission without rejecting a valid brace include', async t => {
  const {root, write} = await fixture(t);
  const source = 'artifacts/_assets/_model/items.yaml';
  await write('.rhizome/modules/ao-kb/bindings/selection.json', '{"formatVersion":1,"product":null}');
  await write('.rhizome/modules/ao-kb/bindings/manifest.json', JSON.stringify({sources: [{path: source}]}));
  await write('.rhizome/config.yml', 'notes:\n  includes:\n    - "artifacts/_assets/_model/*.{yaml,yml}"\n');
  const result = await assess(root, {
    preflight: () => ({checks: []}), verify: async () => {},
    check: async () => ({bindingsReady: true, indexReady: true}),
  });
  assert.equal(result.next, 'ready');
  assert.deepEqual(result.includes, [source]);
});

test('standalone native vault without selection.json or vault.md is ready unless static prerequisites fail', async t => {
  const root = await realpath(await mkdtemp(path.join(os.tmpdir(), 'ao-ready-native-')));
  t.after(() => rm(root, {recursive: true, force: true}));
  await cp(new URL('../../templates/starters/ao-kb/module', import.meta.url), path.join(root, '.rhizome/modules/ao-kb'), {recursive: true});
  await writeFile(path.join(root, '.rhizome/config.yml'), 'notes:\n  links: wikilinks\n');

  const ready = await assess(root);
  assert.equal(ready.next, 'ready', JSON.stringify(ready));
  assert.deepEqual(ready.includes, []);

  // A colliding local ontology type still blocks readiness with review paths (not toolkit repair).
  await mkdir(path.join(root, '.rhizome/ontology'), {recursive: true});
  await writeFile(path.join(root, '.rhizome/ontology/custom.graphql'), 'type Assertion @node { title: String }\n');
  const collided = await assess(root);
  assert.equal(collided.next, 'blocked');
  assert.equal(collided.recovery[0].kind, 'review');
  await rm(path.join(root, '.rhizome/ontology/custom.graphql'));

  // A persisted toolkit selection without .kb/config/vault.md still blocks.
  await writeFile(path.join(root, '.rhizome/modules/ao-kb/bindings/selection.json'), '{"formatVersion":1,"product":null}');
  const missingVault = await assess(root);
  assert.equal(missingVault.next, 'blocked');
  assert.match(missingVault.reason, /\.kb\/config\/vault\.md/);
});
