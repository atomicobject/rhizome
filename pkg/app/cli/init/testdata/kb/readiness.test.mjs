import test from 'node:test';
import assert from 'node:assert/strict';
import { mkdtemp, realpath, mkdir, writeFile, rm, cp } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { assess } from '../../templates/starters/kb/module/scripts/readiness.mjs';

async function fixture(t) {
  const root = await realpath(await mkdtemp(path.join(os.tmpdir(), 'kb-ready-')));
  t.after(() => rm(root, { recursive: true, force: true }));
  await cp(
    new URL('../../templates/starters/kb/module', import.meta.url),
    path.join(root, '.rhizome/modules/kb'),
    { recursive: true },
  );
  const write = async (name, text) => {
    await mkdir(path.dirname(path.join(root, name)), { recursive: true });
    await writeFile(path.join(root, name), text);
  };
  await write('.rhizome/config.yml', 'notes:\n  links: wikilinks\n');
  return { root, write };
}

// The installed module includes the Area ontology and the kb/areas task; a KB with no areas/
// folder is still ready (SPEC-0145 US2).
test('standalone kb vault without selection.json, .kb/config/vault.md, or areas/ is ready immediately', async (t) => {
  const { root } = await fixture(t);
  const result = await assess(root);
  assert.equal(result.next, 'ready', JSON.stringify(result));
  assert.deepEqual(result.includes, []);
  assert.match(result.reason, /Standalone Knowledge Base is ready/);
});

test('missing starter installation blocks readiness', async (t) => {
  const root = await realpath(await mkdtemp(path.join(os.tmpdir(), 'kb-ready-empty-')));
  t.after(() => rm(root, { recursive: true, force: true }));
  const result = await assess(root);
  assert.equal(result.next, 'blocked', JSON.stringify(result));
  assert.match(result.reason, /not installed/i);
  assert.equal(result.recovery[0].kind, 'review');
});

test('colliding local ontology type blocks readiness with review paths', async (t) => {
  const { root, write } = await fixture(t);
  await write('.rhizome/ontology/custom.graphql', 'type Assertion @node { title: String }\n');
  const collided = await assess(root);
  assert.equal(collided.next, 'blocked', JSON.stringify(collided));
  assert.match(collided.reason, /collide/i);
  assert.equal(collided.recovery[0].kind, 'review');
  assert.ok(collided.recovery[0].paths.includes('.rhizome/modules/kb/ontology'));
});

test('malformed model YAML blocks readiness and points to the broken file', async (t) => {
  const { root, write } = await fixture(t);
  await write('model/broken.yaml', 'items:\n  - id: bad\n    tags: [unclosed\n');
  const broken = await assess(root);
  assert.equal(broken.next, 'blocked', JSON.stringify(broken));
  assert.match(broken.reason, /model\/broken\.yaml/);
  assert.equal(broken.recovery[0].kind, 'review');
  assert.ok(broken.recovery[0].paths.includes('model/broken.yaml'));
});

test('unmigrated ao-kb module blocks readiness and points to migrate-from-ao-kb.mjs', async (t) => {
  const { root, write } = await fixture(t);
  await write('.rhizome/modules/ao-kb/ontology/assertions.graphql', 'type Assertion @node { title: String }\n');
  const blocked = await assess(root);
  assert.equal(blocked.next, 'blocked', JSON.stringify(blocked));
  assert.match(blocked.reason, /migrate-from-ao-kb\.mjs/);
  assert.equal(blocked.recovery[0].kind, 'review');
  assert.ok(blocked.recovery[0].paths.includes('.rhizome/modules/ao-kb'));
});

test('residual ao-kb skills or legacy _model YAML still return ready with an explicit migration warning', async (t) => {
  const { root, write } = await fixture(t);
  await write('.agents/skills/ao-kb-rhizome/SKILL.md', '# Legacy skill\n');
  const warnedSkill = await assess(root);
  assert.equal(warnedSkill.next, 'ready', JSON.stringify(warnedSkill));
  assert.match(warnedSkill.reason, /Warning:/);
  assert.match(warnedSkill.reason, /migrate-from-ao-kb\.mjs/);

  await rm(path.join(root, '.agents'), { recursive: true, force: true });
  await write('artifacts/_assets/_model/features.yaml', 'features:\n  - id: f1\n');
  const warnedLegacyModel = await assess(root);
  assert.equal(warnedLegacyModel.next, 'ready', JSON.stringify(warnedLegacyModel));
  assert.match(warnedLegacyModel.reason, /Warning:/);
  assert.match(warnedLegacyModel.reason, /artifacts\/_assets\/_model\/features\.yaml/);
});
