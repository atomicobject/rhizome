import assert from 'node:assert/strict';
import test from 'node:test';
import { bucketOf, byOwed, owedLabel, shapeFollowUps, sidesOf } from '../../templates/starters/kb/module/views/knowledge/lib/follow-ups.ts';

const home = { kbId: 'act-org-acme', name: 'Acme (AC)', tags: ['home'] };
const client = { kbId: 'act-org-northwind', name: 'Northwind (NW)', tags: [] };
const fu = (id, org, extra = {}) => ({
  kbId: id,
  headline: id,
  status: 'open',
  validFrom: '2026-12-07',
  owner: [{ kbId: `act-${id}`, name: id, organization: org }],
  ...extra,
});

test('follow-ups: the home organization is read from its tag and sorts after what others owe', () => {
  const list = shapeFollowUps({
    followUps: [fu('ours', home, { due: '2026-12-07' }), fu('theirs', client, { due: '2026-12-07' })],
    closings: [],
    source: [],
  });
  const today = '2026-12-08';
  assert.deepEqual(list.map((f) => f.owners[0].home), [true, false]);
  assert.deepEqual([...list].sort(byOwed(today)).map((f) => f.id), ['theirs', 'ours']);
  assert.deepEqual(sidesOf(list, today).map((s) => s.id), ['act-org-northwind', 'act-org-acme']);
  assert.equal(bucketOf(list[0], today), 'overdue');
  assert.equal(owedLabel(list[0], today).text, 'Due Dec 7 · 1 day late');
});

test('follow-ups: "this week" is owed by Friday and reads as a promise, not a deadline', () => {
  const [f] = shapeFollowUps({ followUps: [fu('weekly', client, { when: 'this-week' })], closings: [], source: [] });
  assert.equal(bucketOf(f, '2026-12-09'), 'week');
  assert.equal(owedLabel(f, '2026-12-09').text, 'Promised for Fri, Dec 11');
  assert.equal(bucketOf(f, '2026-12-14'), 'overdue');
});

test('follow-ups: a record under products/<slug>/model/ belongs to that product, and closed ones sort newest first', () => {
  const ref = (notePath) => ({ ref: { notePath, kind: 'record' } });
  const list = shapeFollowUps({
    followUps: [
      fu('scoped', client, { ...ref('products/alpha/model/delivery/follow-ups.yaml'), products: ['beta'] }),
      fu('shared', client, { ...ref('model/delivery/follow-ups.yaml'), products: ['*'] }),
      fu('old-theirs', client, { status: 'done', closedOn: '2026-12-02' }),
      fu('new-ours', home, { status: 'done', closedOn: '2026-12-10' }),
    ],
    closings: [],
    source: [],
  });
  assert.deepEqual(list[0].products, ['alpha']);
  assert.deepEqual(list[1].products, ['*']);
  const closed = list.slice(2).sort(byOwed('2026-12-11')).map((f) => f.id);
  assert.deepEqual(closed, ['new-ours', 'old-theirs']);
});

test('follow-ups: a claim citing a raw transcript finds the meeting that files it', () => {
  const [f] = shapeFollowUps({
    followUps: [fu('raw', client, { provenanceSource: 'sources/_raw/meetings/weekly-check-in.txt' })],
    closings: [],
    source: [{ kbId: 's-wk1201', title: 'Weekly Check-in 2026-12-01', recordedDate: '2026-12-01', path: 'sources/weekly-check-in.md', sourcePaths: ['sources/_raw/meetings/weekly-check-in.txt'] }],
  });
  assert.equal(f.meeting?.id, 's-wk1201');
});

test('follow-ups: an organization that owns a follow-up itself is its own organization', () => {
  const [f] = shapeFollowUps({
    followUps: [{ ...fu('org-owned', home), owner: [{ ...home, subkind: 'org' }] }],
    closings: [],
    source: [],
  });
  assert.deepEqual([f.owners[0].orgId, f.owners[0].home], ['act-org-acme', true]);
});
