import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtemp, mkdir, writeFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { projectionScope, coverage, reaches } from '../../templates/starters/ao-kb/module/scripts/reads/lib/scope.mjs';

async function account(files) {
  const root = await mkdtemp(join(tmpdir(), 'ao-reads-scope-'));
  for (const [path, text] of Object.entries(files)) {
    await mkdir(join(root, path, '..'), { recursive: true });
    await writeFile(join(root, path), text);
  }
  return root;
}

test('a single-product KB covers every AO call', async () => {
  const root = await account({ '.kb/config/vault.md': '---\nschemaVersion: 8\n---\n' });
  try {
    const scope = await projectionScope(root);
    assert.equal(scope.kind, 'single');
    assert.equal(coverage(scope, ['alpha']).status, 'covered');
  } finally { await rm(root, { recursive: true, force: true }); }
});

test('a marked product projection covers only its product', async () => {
  const root = await account({
    '.kb/config/vault.md': '---\nproductMode: multi\nschemaVersion: 8\n---\n',
    'products/alpha/product.yaml': 'slug: alpha\n',
    'products/beta/product.yaml': 'slug: beta\n',
    '.rhizome/modules/ao-kb/bindings/selection.json': '{"product": "alpha"}',
  });
  try {
    const scope = await projectionScope(root);
    assert.equal(scope.kind, 'marked-product');
    assert.deepEqual(scope.markedProductRoots, ['alpha', 'beta']);
    assert.deepEqual(coverage(scope, ['alpha']), { status: 'covered', uncovered: [] });
    assert.deepEqual(coverage(scope, ['beta']), { status: 'not covered', uncovered: ['beta'] });
    assert.equal(coverage(scope, null).status, 'partly covered', 'account-wide reaches past one product');
  } finally { await rm(root, { recursive: true, force: true }); }
});

test('a shared multi-flat projection filters by its admitted products', async () => {
  const root = await account({
    '.kb/config/vault.md': '---\nproductMode: multi\n---\n',
    '.rhizome/modules/ao-kb/bindings/knowledge-manifest.json': '{"status": "ready", "context": {"products": ["alpha", "beta"]}}',
  });
  try {
    const scope = await projectionScope(root);
    assert.equal(scope.kind, 'shared');
    assert.equal(scope.schemaVersion, 8, 'a vault.md without schemaVersion reads as current');
    assert.deepEqual(coverage(scope, ['alpha', 'gamma']), { status: 'partly covered', uncovered: ['gamma'] });
  } finally { await rm(root, { recursive: true, force: true }); }
});

test('knowledge and account model rows read missing products differently', () => {
  assert.equal(reaches(undefined, ['alpha'], { missingIsShared: true }), true, 'a knowledge note without products is shared');
  assert.equal(reaches(undefined, ['alpha'], { missingIsShared: false }), false, 'an untagged account model row reaches no product');
  assert.equal(reaches([], ['alpha'], { missingIsShared: true }), true, 'GraphQL returns a missing list as [], so it reads as shared');
  assert.equal(reaches(['*'], ['beta'], { missingIsShared: false }), true);
  assert.equal(reaches('alpha', ['beta'], { missingIsShared: true }), false);
  assert.equal(reaches(['beta'], null, { missingIsShared: false }), true, 'account-wide admits everything');
});
