import { test } from 'node:test';
import assert from 'node:assert/strict';
import { cpSync, mkdtempSync, readFileSync, realpathSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { explainQueryError } from '../../templates/starters/kb/module/scripts/reads/lib/kb-read.mjs';

const scriptsDir = new URL('../../templates/starters/kb/module/scripts/', import.meta.url);
const AsyncFunction = (async () => {}).constructor;
const SKEW_ERRORS = [
  'Unknown type "GroupClassInput".',
  'Cannot query field "neighborhood" on type "Query".',
  'Cannot query field "products" on type "Area".',
];

test('explainQueryError names an older rzm for a missing built-in type', () => {
  const explained = explainQueryError(SKEW_ERRORS[0]);
  assert.ok(explained.startsWith('Unknown type "GroupClassInput". The rzm'), explained);
  assert.doesNotMatch(explained, /\.\./);
  assert.match(explained, /older than this repository's kb starter/);
  assert.doesNotMatch(explained, /not installed or indexed/);
  for (const fix of [/rzm --version/, /rzm update/, /Rhizome Dev/, /\.rhizome\/bin/]) assert.match(explained, fix);
});

test('explainQueryError offers a missing kb schema or an older rzm for missing kb fields', () => {
  for (const message of SKEW_ERRORS.slice(1)) {
    const explained = explainQueryError(message);
    assert.ok(explained.startsWith(`${message} Either`), explained);
    assert.match(explained, /kb schema is not installed or indexed yet/);
    assert.match(explained, /older than this repository's kb starter/);
  }
  const bare = 'Cannot query field "neighborhood" on type "Concept"';
  assert.ok(explainQueryError(bare).startsWith(`${bare}. Either`));
});

test('explainQueryError passes other errors through unchanged', () => {
  assert.equal(explainQueryError('Cannot query field "bogus" on type "Area".'), 'Cannot query field "bogus" on type "Area".');
  assert.equal(explainQueryError(undefined), 'query failed');
});

const AREA_ROW = { path: 'areas/area-system.md', title: 'The system', kbId: 'area-system', parent: null, concepts: [], domains: [], products: [], content: '', findingsSection: { citedAssertions: [] } };

test('reads/areas.js and reads/neighborhoods.js throw the version-skew explanation', async (t) => {
  const root = realpathSync(mkdtempSync(join(tmpdir(), 'kb-skew-')));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  cpSync(new URL('lib/', scriptsDir), join(root, '.rhizome/modules/kb/scripts/lib'), { recursive: true });
  cpSync(new URL('reads/lib/', scriptsDir), join(root, '.rhizome/modules/kb/scripts/reads/lib'), { recursive: true });
  cpSync(new URL('../views/knowledge/lib/', scriptsDir), join(root, '.rhizome/modules/kb/views/knowledge/lib'), { recursive: true });
  const failWith = (message) => async () => ({ ok: false, payload: { errors: [{ message }] }, stderr: '' });
  const cases = [
    // The first areas query lists Area notes; the second counts them with GroupClassInput.
    ['areas.js', {}, SKEW_ERRORS[0], async ({ query }) => {
      if (query.startsWith('{ area(')) return { ok: true, payload: { data: { area: [AREA_ROW] } } };
      if (query.includes('GroupClassInput')) return failWith(SKEW_ERRORS[0])();
      return new Promise(() => {});
    }],
    ['areas.js', {}, SKEW_ERRORS[2], failWith(SKEW_ERRORS[2])],
    ['neighborhoods.js', { concept: 'concepts/clm.md' }, SKEW_ERRORS[1], failWith(SKEW_ERRORS[1])],
  ];
  const prevCwd = process.cwd();
  process.chdir(root);
  try {
    for (const [script, input, message, ontologyQuery] of cases) {
      const code = readFileSync(new URL(`reads/${script}`, scriptsDir), 'utf8');
      await assert.rejects(new AsyncFunction('input', 'rzm', code)(input, { ontologyQuery }), (err) => {
        assert.equal(err.message, explainQueryError(message), script);
        return true;
      });
    }
  } finally {
    process.chdir(prevCwd);
  }
});
