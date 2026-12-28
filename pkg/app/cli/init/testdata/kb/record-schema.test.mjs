import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { ALLOWED_CONNECTION_PREDICATES } from '../../templates/starters/kb/module/scripts/assertions.mjs';
import { applyModelBatch } from '../../templates/starters/kb/module/scripts/kb-graph.mjs';
import {
  ASSERTION_CONFIDENCE,
  ASSERTION_EXAMPLE,
  ASSERTION_KINDS,
  EXAMPLES,
  FIELD_SCHEMAS_BY_COLLECTION,
  KIND_NEEDS,
  authoredKeys,
} from '../../templates/starters/kb/module/scripts/lib/record-schema.mjs';
import { parseModelYaml } from '../../templates/starters/kb/module/scripts/lib/model-yaml.mjs';
import { KIND_GROUPS, KNOWN_CONFIDENCE } from '../../templates/starters/kb/module/views/knowledge/lib/kinds.ts';

const script = fileURLToPath(new URL('../../templates/starters/kb/module/scripts/kb-graph.mjs', import.meta.url));

function vault(t) {
  const root = mkdtempSync(join(tmpdir(), 'kb-schema-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  for (const dir of ['sources/_raw', 'model']) mkdirSync(join(root, dir), { recursive: true });
  writeFileSync(join(root, 'sources/_raw/intake.md'), Array.from({ length: 9 }, (_, i) => `Line ${i + 1}.\n`).join(''));
  writeFileSync(join(root, 'sources/src-intake-interview.md'), '---\nid: src-intake-interview\nlocator_scheme: line\npath: sources/_raw/intake.md\nproducts: [core]\n---\n');
  return root;
}
const apply = (root, payload) => applyModelBatch(root, { file: 'model/all.yaml', payload });
const without = (record, path) => {
  const copy = structuredClone(record);
  const keys = path.split('.');
  delete keys.slice(0, -1).reduce((value, key) => value[key], copy)[keys.at(-1)];
  return copy;
};

test('kb-graph.mjs schema prints every collection, its fields and its needs from the tables apply checks', () => {
  const out = execFileSync(process.execPath, [script, 'schema'], { encoding: 'utf8' });
  for (const [collection, fields] of Object.entries(FIELD_SCHEMAS_BY_COLLECTION)) {
    const section = out.split(`\n## ${collection} (`)[1].split('\n## ')[0];
    for (const name of [...fields.string, ...fields.stringArray, ...fields.integer, ...fields.boolean]) {
      if (name !== 'id') assert.match(section, new RegExp(`\\b${name}\\b`), `${collection}.${name}`);
    }
    for (const kind of Object.keys(KIND_NEEDS[collection])) assert.match(section, new RegExp(`^kind ${kind} (needs|should have) `, 'm'));
  }
  assert.match(out, /sourceDate or meetingDate or date -> recordedDate/);
  assert.ok(out.length < 12_000, 'an agent reads it in one call');
});

test('every schema example applies cleanly, and each stated need is real', async (t) => {
  const root = vault(t);
  const clean = await apply(root, structuredClone(EXAMPLES));
  assert.deepEqual(clean.warnings, []);
  for (const [collection, kinds] of Object.entries(KIND_NEEDS)) {
    for (const [kind, { required = [], oneOf = [], expected = [] }] of Object.entries(kinds)) {
      const example = EXAMPLES[collection].find((record) => record.kind === kind);
      assert.ok(example, `an example of ${kind}`);
      for (const field of required) await assert.rejects(apply(root, { [collection]: [without(example, field)] }), /kb_invalid/, `${kind} without ${field}`);
      if (oneOf.length) await assert.rejects(apply(root, { [collection]: [oneOf.reduce(without, example)] }), /kb_invalid/);
      for (const field of expected) assert.equal((await apply(root, { [collection]: [without(example, field)] })).warnings.length, 1, `${kind} without ${field}`);
    }
  }
});

test('the Assertion part of the schema matches the ontology and the Knowledge view', () => {
  const written = parseModelYaml(ASSERTION_EXAMPLE.split('---\n')[1]);
  const names = Object.entries(written).flatMap(([key, value]) =>
    value && typeof value === 'object' && !Array.isArray(value) ? Object.keys(value).map((sub) => `${key}.${sub}`) : [key]);
  const keys = authoredKeys('Assertion');
  for (const name of [...names, ...ALLOWED_CONNECTION_PREDICATES.map((name) => `connections.${name}`)]) assert.ok(keys.has(name), name);
  assert.deepEqual([...ASSERTION_KINDS].sort(), KIND_GROUPS.flatMap(({ kinds }) => kinds).sort());
  assert.deepEqual([...ASSERTION_CONFIDENCE], KNOWN_CONFIDENCE);
});

test('every KB script answers --help, -h and help with its commands, and does nothing else', (t) => {
  const dir = new URL('../../templates/starters/kb/module/scripts/', import.meta.url);
  const cwd = vault(t);
  const before = readdirSync(cwd, { recursive: true });
  const scripts = readdirSync(dir).filter((name) => name.endsWith('.mjs'));
  assert.ok(scripts.length >= 11);
  for (const name of scripts) {
    const [out, ...same] = ['--help', '-h', 'help'].map((arg) =>
      execFileSync(process.execPath, [fileURLToPath(new URL(name, dir)), arg], { cwd, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] }));
    assert.match(out, new RegExp(`(^|\\| | )${name.replace('.', '\\.')}( |$)`, 'm'), name);
    assert.deepEqual(same, [out, out], name);
  }
  assert.deepEqual(readdirSync(cwd, { recursive: true }), before);
});
