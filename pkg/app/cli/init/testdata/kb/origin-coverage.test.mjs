import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readOriginCoverage } from '../../templates/starters/kb/module/views/knowledge/lib/origin-coverage.ts';

const sources = Array.from({ length: 20 }, (_, i) => ({
  path: 'sources/s' + i + '.md', kbId: 's' + i, sourcePaths: ['raw/' + i + '.txt'], content: 'fallback',
}));
const claim = (path, provenanceSource, provenanceLocator) => ({ path, provenanceSource, provenanceLocator });

test('coverage reads only selected origins, bounds parallelism and shares transcripts within a pass', async () => {
  const rows = sources.slice(0, 15).map(s => claim(s.kbId, s.kbId, 'L1'));
  rows.unshift(claim('second', 's0', 'L2'), claim('missing', 's0', 'L3'));
  const reads = [];
  let active = 0, peak = 0;
  const result = await readOriginCoverage(rows, sources, async path => {
    reads.push(path);
    peak = Math.max(peak, ++active);
    await new Promise(resolve => setImmediate(resolve));
    active--;
    return '\uFEFFfirst\r\nsecond';
  });
  assert.deepEqual(reads.sort(), sources.slice(0, 15).flatMap(s => s.sourcePaths).sort());
  assert.ok(peak > 1 && peak <= 6);
  assert.equal(result.size, rows.length);
  assert.equal(result.get('second'), 'Recorded passage');
  assert.equal(result.get('missing'), 'Unresolved source/locator');
  const next = await readOriginCoverage(rows.slice(0, 1), sources, async () => 'changed');
  assert.equal(next.get('second'), 'Unresolved source/locator');
});

test('read refusals stay unresolved, missing files can fall back, and canceled passes stop scheduling', async () => {
  const rows = [claim('denied', 's1', 'L1'), claim('body', 's2', 'L1'), claim('none'),
    claim('doc', 's3'), claim('review', 'review:ref', 'L1')];
  const result = await readOriginCoverage(rows, sources, async path => {
    if (path === 'raw/1.txt') throw Error('refused');
  });
  assert.deepEqual(rows.map(row => result.get(row.path)), ['Unresolved source/locator', 'Recorded passage',
    'No source', 'Document only', 'Unsupported locator']);
  const abort = new AbortController();
  let reads = 0;
  await assert.rejects(readOriginCoverage(sources.map(s => claim(s.path, s.kbId, 'L1')), sources,
    async () => { reads++; abort.abort(); }, abort.signal), { name: 'AbortError' });
  assert.equal(reads, 1);
});

test('cancellation during the last file read rejects instead of reporting unresolved coverage', async () => {
  const abort = new AbortController();
  await assert.rejects(readOriginCoverage([claim('one', 's0', 'L1')], sources, async () => {
    abort.abort();
    throw abort.signal.reason;
  }, abort.signal), { name: 'AbortError' });
});
