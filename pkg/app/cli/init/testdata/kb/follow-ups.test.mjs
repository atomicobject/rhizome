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
