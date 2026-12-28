import test from 'node:test';
import assert from 'node:assert/strict';
import {mkdir, mkdtemp, rm, writeFile} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import path from 'node:path';
import {verifyKnowledgeIndex} from '../../templates/starters/ao-kb/module/bindings/verify-index.mjs';

const roots = ['assertion', 'source', 'concept', 'artifact', 'mapOfContent', 'submission', 'curationDocument', 'conflictRegistry'];
const complete = {data: Object.fromEntries(roots.map(name => [name, []])), extensions: {typedRoots: Object.fromEntries(roots.map(name => [name, {status: 'complete'}]))}};
async function fixture(t, count) {
  const root = await mkdtemp(path.join(tmpdir(), 'ao-knowledge-index-'));
  t.after(() => rm(root, {recursive: true, force: true}));
  await mkdir(path.join(root, 'assertions'));
  for (let i = 0; i < count; i++) await writeFile(path.join(root, `assertions/${i}.md`), '# Assertion\n');
  return root;
}

test('knowledge verification reads every item in batches larger than the default page', async t => {
  const root = await fixture(t, 101);
  const sizes = [];
  await verifyKnowledgeIndex(root, async query => {
    if (!query.includes('nodes(refs:')) return complete;
    const files = JSON.parse(query.match(/refs: (\[[^\]]*\])/)[1]);
    assert.match(query, new RegExp(`first: ${files.length}\\)`));
    sizes.push(files.length);
    return {data: {nodes: {items: files.map(notePath => ({requestedRef: notePath, ref: {notePath}, node: {__typename: 'Note'}})), pageInfo: {truncated: false}}}};
  });
  assert.deepEqual(sizes, [100, 1]);
});

test('knowledge verification rejects unresolved items and truncated batches', async t => {
  const root = await fixture(t, 1);
  await assert.rejects(verifyKnowledgeIndex(root, async () => ({data: {nodes: {
    items: [{requestedRef: 'assertions/0.md', error: {code: 'not_found', message: 'not indexed'}}], pageInfo: {truncated: false},
  }}})), /assertions\/0.md: not indexed/);
  await assert.rejects(verifyKnowledgeIndex(root, async () => ({data: {nodes: {items: [], pageInfo: {truncated: true}}}})), /complete node batch/);
});

test('knowledge verification accepts a resolved canonical path with different casing', async t => {
  const root = await fixture(t, 1);
  await verifyKnowledgeIndex(root, async query => {
    if (!query.includes('nodes(refs:')) return complete;
    return {data: {nodes: {items: [{requestedRef: 'assertions/0.md', ref: {notePath: 'Assertions/0.md'}, node: {__typename: 'Assertion'}}], pageInfo: {truncated: false}}}};
  });
});

const source = 'sources/policies/fees#2026.md';
const sourceRef = JSON.stringify({notePath: source, kind: 'NOTE'});
async function withSource(t, count = 0) {
  const root = await fixture(t, count);
  await mkdir(path.join(root, 'sources/policies'), {recursive: true});
  await writeFile(path.join(root, source), '# Fees\n');
  return root;
}

test('knowledge verification requests a literal # as a whole note alongside ordinary paths', async t => {
  const root = await withSource(t, 1);
  await verifyKnowledgeIndex(root, query => {
    if (!query.includes('nodes(refs:')) return complete;
    const refs = JSON.parse(query.match(/refs: (\[.*\]), first:/)[1]);
    assert.deepEqual(refs, ['assertions/0.md', sourceRef]);
    return {data: {nodes: {items: [
      {requestedRef: sourceRef, ref: {notePath: 'Sources/policies/fees#2026.md', kind: 'NOTE', fragment: null}, node: {__typename: 'Source'}},
      {requestedRef: 'assertions/0.md', ref: {notePath: 'assertions/0.md', kind: 'NOTE', fragment: null}, node: {__typename: 'Assertion'}},
    ], pageInfo: {truncated: false}}}};
  });
});

test('knowledge verification requires the requested whole note for a literal #', async t => {
  const root = await withSource(t);
  const ref = {notePath: source, kind: 'NOTE', fragment: null};
  const item = {requestedRef: sourceRef, ref, node: {__typename: 'Source'}};
  const verify = items => verifyKnowledgeIndex(root, query => query.includes('nodes(refs:')
    ? {data: {nodes: {items, pageInfo: {truncated: false}}}} : complete);
  for (const invalid of [
    {...item, requestedRef: source},
    {...item, requestedRef: undefined},
    {...item, node: null},
    {...item, node: {}},
    {...item, ref: null},
    {...item, ref: {...ref, notePath: undefined}},
    {...item, ref: {...ref, notePath: 'sources/policies/fees.md'}},
    {...item, ref: {...ref, kind: 'SECTION'}},
    {...item, ref: {...ref, kind: undefined}},
    {...item, ref: {...ref, fragment: '2026.md'}},
    {...item, ref: {...ref, fragment: undefined}},
  ]) {
    await assert.rejects(verify([invalid]), /^Error: ao_index_projection_incomplete: sources\/policies\/fees#2026\.md\./, JSON.stringify(invalid));
  }
  await assert.rejects(verify([]), /ao_index_projection_incomplete: sources\/policies\/fees#2026\.md\./);
  await assert.rejects(verify([{...item, error: {code: 'not_found', message: 'not indexed'}}]),
    /ao_index_projection_incomplete: sources\/policies\/fees#2026\.md: not indexed/);
});
