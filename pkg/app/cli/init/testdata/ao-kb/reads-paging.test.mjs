// Readers follow `nextOffset`: a full page can report `unknown_page_bound` without `hasMore`.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { cpSync, mkdtempSync, mkdirSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { knowledgeProducts, inProduct } from '../../templates/starters/ao-kb/module/views/knowledge/lib/decisions.ts';

const reads = new URL('../../templates/starters/ao-kb/module/scripts/reads/', import.meta.url);
const AsyncFunction = (async () => {}).constructor;

test('inventory.js pages past a full page that reports only nextOffset', async t => {
  const root = realpathSync(mkdtempSync(join(tmpdir(), 'ao-reads-paging-')));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  cpSync(new URL('lib/', reads), join(root, '.rhizome/modules/ao-kb/scripts/reads/lib'), { recursive: true });
  mkdirSync(join(root, '.kb/config'), { recursive: true });
  writeFileSync(join(root, '.kb/config/vault.md'), '---\nschemaVersion: 8\n---\n');
  const rows = Array.from({ length: 7 }, (_, i) => ({ path: `assertions/a${i}.md`, kind: 'fact', products: [] }));
  const rzm = {
    async ontologyQuery({ query }) {
      if (query.includes('__type(')) return { ok: true, payload: { data: { __type: { kind: 'OBJECT', fields: ['path', 'kind', 'products'].map(name => ({ name, type: {} })) } } } };
      const offset = Number(query.match(/offset: (\d+)/)?.[1] ?? 0);
      const page = rows.slice(offset, offset + 5);
      const more = offset + 5 < rows.length;
      return { ok: true, payload: { data: { r: page }, extensions: { typedRoots: { r: more ? { status: 'unknown_page_bound', nextOffset: offset + 5 } : { status: 'complete', hasMore: false } } } } };
    },
  };
  const cwd = process.cwd();
  process.chdir(root);
  try {
    const result = await new AsyncFunction('input', 'rzm', readFileSync(new URL('inventory.js', reads), 'utf8'))({ type: 'Assertion', groupBy: ['kind'], aoProducts: null }, rzm);
    assert.equal(result.records, 7);
    assert.equal(result.coverage, 'complete');
  } finally { process.chdir(cwd); }
});

test('a knowledge note with no products tag, or an empty list, is shared by every product', () => {
  assert.deepEqual(knowledgeProducts(undefined), ['*']);
  assert.deepEqual(knowledgeProducts(null), ['*']);
  assert.deepEqual(knowledgeProducts([]), ['*'], 'GraphQL returns a missing list as []');
  assert.equal(inProduct(knowledgeProducts([]), 'alpha'), true);
  assert.equal(inProduct(knowledgeProducts(['beta']), 'alpha'), false);
  assert.deepEqual(knowledgeProducts('alpha'), ['alpha']);
  const products = ['alpha', 'beta'];
  assert.deepEqual(knowledgeProducts(['beta'], 'assertions/alpha/a.md', products), ['alpha']);
  assert.deepEqual(knowledgeProducts([], 'sources/alpha/a.md', products), ['alpha']);
  assert.deepEqual(knowledgeProducts([], 'artifacts/01_define/alpha/a.md', products), ['alpha']);
  assert.deepEqual(knowledgeProducts([], 'sources/interviews/a.md', products), ['*']);
  assert.deepEqual(knowledgeProducts([], 'sources/alpha/a.md', []), ['*']);
});

test('inventory groups folder-owned knowledge under the product that owns it', async t => {
  const root = realpathSync(mkdtempSync(join(tmpdir(), 'ao-reads-product-')));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  cpSync(new URL('lib/', reads), join(root, '.rhizome/modules/ao-kb/scripts/reads/lib'), { recursive: true });
  mkdirSync(join(root, '.rhizome/modules/ao-kb/bindings'), { recursive: true });
  mkdirSync(join(root, '.kb/config'), { recursive: true });
  writeFileSync(join(root, '.kb/config/vault.md'), '---\nschemaVersion: 8\nproductMode: multi-flat\n---\n');
  const products = ['alpha', 'beta'];
  writeFileSync(join(root, '.rhizome/modules/ao-kb/bindings/knowledge-manifest.json'), JSON.stringify({ context: { products } }));
  const rows = [
    { path: 'artifacts/01_define/alpha/owned.md', kind: 'owned', products: ['beta'] },
    { path: 'artifacts/alpha/untagged.md', kind: 'owned', products: [] },
    { path: 'artifacts/01_define/beta/owned.md', kind: 'beta-only', products: [] },
    { path: 'artifacts/01_define/shared.md', kind: 'shared', products: [] },
  ];
  const rzm = {
    async ontologyQuery({ query }) {
      if (query.includes('__type(')) {
        return { ok: true, payload: { data: { __type: { kind: 'OBJECT', fields: ['path', 'kind', 'products'].map(name => ({ name, type: {} })) } } } };
      }
      return { ok: true, payload: { data: { r: rows }, extensions: { typedRoots: { r: { status: 'complete' } } } } };
    },
  };
  const cwd = process.cwd();
  process.chdir(root);
  try {
    const run = new AsyncFunction('input', 'rzm', readFileSync(new URL('inventory.js', reads), 'utf8'));
    for (const product of products) {
      const result = await run({ type: 'Artifact', groupBy: ['kind'], aoProducts: [product] }, rzm);
      const visible = rows.filter(row => inProduct(knowledgeProducts(row.products, row.path, products), product));
      const byKind = new Map(result.groups.map(group => [group.key.kind, group.count]));
      assert.equal(result.counted, visible.length);
      assert.equal(result.outOfScope, rows.length - visible.length);
      assert.deepEqual(byKind, new Map(visible.map(row => [row.kind, visible.filter(other => other.kind === row.kind).length])));
    }
  } finally { process.chdir(cwd); }
});
