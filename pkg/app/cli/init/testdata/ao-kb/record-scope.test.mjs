/** One claim's own read (lib/record-scope.ts): its citations with their text, and what a short read
 * left out. The reads are injected, so this runs without a browser or a vault. */
import assert from 'node:assert/strict';
import test from 'node:test';
import { readAssertionEvidence, universeOf } from '../../templates/starters/ao-kb/module/views/knowledge/lib/record-scope.ts';

const link = (path, aoId) => ({ path, aoId, title: path, ref: { notePath: path, kind: 'NOTE' } });
const source = (path, aoId, content) => ({ ...link(path, aoId), content, sourcePaths: [], frontmatter: {}, extractedAssertionIds: [], workspace: { capabilities: {} } });
const interview = source('sources/interview.md', 's-1', 'Riders wait by the ramp.');
const survey = source('sources/survey.md', 's-2', 'Four in ten use the app.');
const claim = (over = {}) => ({
  ...link('assertions/ramp.md', 'a-1'), content: 'Riders wait.', provenanceSource: 's-1',
  sourcesSection: { citations: [{ recordedLink: '[[sources/interview]]', sources: [interview] }] }, ...over,
});
function reads({ node = claim(), inventory = [interview, survey], whole = true, texts = [interview, survey], read = true } = {}) {
  const asked = [];
  return {
    asked,
    graphql: async (_query, variables) => (asked.push(variables.ref), { node }),
    sources: async () => ({ source: inventory.map(({ content, ...rest }) => rest) }),
    nodes: async (refs) => (asked.push(...refs), { nodes: texts.filter((s) => refs.some((r) => r.includes(s.path))), complete: read }),
    complete: () => whole,
  };
}

test('a cited source comes with its text in the one read', async () => {
  const r = reads();
  const evidence = await readAssertionEvidence('assertions/ramp.md', r);
  assert.equal(evidence.citations.find((c) => c.origin).source.content, 'Riders wait by the ramp.');
  assert.equal(r.asked.length, 1);
  assert.deepEqual(evidence.incomplete, []);
});

test('an origin the Sources section does not link is read on its own', async () => {
  const r = reads({ node: claim({ provenanceSource: 's-2' }) });
  const evidence = await readAssertionEvidence('assertions/ramp.md', r);
  assert.equal(evidence.citations.find((c) => c.origin).source.content, 'Four in ten use the app.');
  assert.equal(r.asked.length, 2);
});

test('a short source inventory or origin read is reported', async () => {
  assert.deepEqual((await readAssertionEvidence('assertions/ramp.md', reads({ whole: false }))).incomplete, ['source']);
  const short = reads({ node: claim({ provenanceSource: 's-2' }), read: false });
  assert.deepEqual((await readAssertionEvidence('assertions/ramp.md', short)).incomplete, ['source']);
});

test('a path that names no claim reads as none', async () => {
  assert.equal(await readAssertionEvidence('sources/interview.md', reads({ node: {} })), null);
});

test('a link in a claim resolves by path, file name or AO ID, and is built once', () => {
  const o = { assertion: [link('assertions/ramp.md', 'a-1')], source: [interview], concept: [], artifact: [] };
  const graph = universeOf(o);
  for (const target of ['assertions/ramp.md', 'ramp', 'a-1']) assert.equal(graph.resolve(target), 'assertions/ramp.md');
  assert.equal(universeOf(o), graph);
});
