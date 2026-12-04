// The AO site engines Rhizome reads (any official release, with verified and denied entries), the uv package each pin selects, and the engine-compatibility report.
import test from 'node:test';
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { chmod, cp, mkdir, mkdtemp, readFile, readdir, realpath, rm, symlink, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { engineRevision, resolveEngine, trustedEngines } from '../../templates/starters/ao-kb/module/bindings/engine.mjs';
import { adapter } from '../../templates/starters/ao-kb/module/bindings/runtime.mjs';
import { compareGraph, compatibility } from '../../templates/starters/ao-kb/module/scripts/engine-compatibility.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, '../../../../../..');
const bindings = path.resolve(here, '../../templates/starters/ao-kb/module/bindings');
const BASE = 'e9dce951ab4cd6aa9ccc734df96590bde25ccde9';
const NEXT = 'e0686bcc64e471600bf450e6dfec31d1503558ec';
const SOURCE = 'git+https://github.com/atomicobject/atomic-ai-prompt-toolkit';
const unix = { skip: process.platform === 'win32' && 'the fake uv is a shell script' };
const manifest = (version, source) => JSON.stringify({ siteEngine: { version, ...(source ? { source } : {}) } });

async function temp(t, prefix) {
  const dir = await realpath(await mkdtemp(path.join(tmpdir(), prefix)));
  t.after(() => rm(dir, { recursive: true, force: true }));
  return dir;
}
async function write(root, files) {
  for (const [name, text] of Object.entries(files)) {
    await mkdir(path.dirname(path.join(root, name)), { recursive: true });
    await writeFile(path.join(root, name), text);
  }
  return root;
}
// A PATH whose uv records its arguments and answers with `script`; null leaves nothing on PATH.
async function fakeUv(t, script) {
  const bin = await temp(t, 'ao-kb-uv-');
  if (script !== null) {
    await writeFile(path.join(bin, 'uv'), `#!/bin/sh\nprintf '%s\\n' "$@" > "${bin}/argv"\n${script}\n`);
    await chmod(path.join(bin, 'uv'), 0o755);
  }
  const saved = process.env.PATH;
  process.env.PATH = script === null ? bin : `${bin}${path.delimiter}${saved}`;
  t.after(() => { process.env.PATH = saved; });
  return { argv: async () => (await readFile(path.join(bin, 'argv'), 'utf8')).split('\n') };
}
async function snapshot(root) {
  const files = {};
  for (const entry of await readdir(root, { recursive: true, withFileTypes: true })) {
    if (entry.isFile()) files[path.relative(root, path.join(entry.parentPath, entry.name))] = createHash('sha256').update(await readFile(path.join(entry.parentPath, entry.name))).digest('hex');
  }
  return files;
}
async function productKB(t) {
  const root = await temp(t, 'ao-kb-engine-');
  await cp(path.join(repo, 'testdata/ao-kb-product/account'), root, { recursive: true });
  return write(root, { '.rhizome/modules/ao-kb/bindings/selection.json': JSON.stringify({ formatVersion: 1, accountRoot: '.', product: 'alpha', toolkit: null }) });
}

test('the pin file keeps its 3.137.0 baseline and adds only exact, hashed revisions', async () => {
  const engines = await trustedEngines(bindings);
  assert.deepEqual(engines.map(e => [e.version, e.revision, e.source]), [['3.137.0', BASE, SOURCE], ['3.158.0', NEXT, SOURCE], ['3.167.0', '45a499e5aa453f27b904744cd890ebe4853bf11a', SOURCE], ['3.172.0', '6f03db3d54fd84747f9382f8c9787d77214b34f2', SOURCE]]);
  for (const engine of engines) {
    assert.ok(engine.files['kits/core/_build/metamodel.py']);
    assert.ok(Object.values(engine.files).every(value => /^sha256:[0-9a-f]{64}$/.test(value)));
  }
});

test('a KB that pins no engine reads with the baseline; a pinned version or revision selects its entry', async t => {
  const root = await temp(t, 'ao-kb-engine-');
  assert.deepEqual(await resolveEngine(root, bindings), { pin: (await trustedEngines(bindings))[0], pinned: false, inputs: [{ path: '.kb/config/manifest.json', hash: null }] });
  await write(root, { '.kb/config/manifest.json': '{}' });
  const scaffold = await resolveEngine(root, bindings);
  assert.equal(scaffold.pinned, false);
  assert.match(scaffold.inputs[0].hash, /^sha256:/);
  for (const [version, source, revision] of [['3.158.0', `${SOURCE}.git`, NEXT], [NEXT, undefined, NEXT], ['3.137.0', undefined, BASE], [BASE, 'git+ssh://git@github.com/atomicobject/atomic-ai-prompt-toolkit', BASE]]) {
    await write(root, { '.kb/config/manifest.json': manifest(version, source) });
    const { pin, pinned } = await resolveEngine(root, bindings);
    assert.equal(pin.revision, revision, version);
    assert.equal(pinned, true);
  }
});

test('any official release reads unverified; non-release spellings, other sources, and disagreeing manifests are refused', async t => {
  const root = await temp(t, 'ao-kb-engine-');
  for (const source of [undefined, 'git+ssh://git@github.com/atomicobject/atomic-ai-prompt-toolkit.git']) {
    await write(root, { '.kb/config/manifest.json': manifest('9.9.9', source) });
    assert.deepEqual(await resolveEngine(root, bindings).then(r => [r.pin, r.pinned]), [{ version: '9.9.9', revision: null, source: SOURCE, files: null }, true]);
  }
  await write(root, { '.kb/config/manifest.json': manifest('latest') });
  await assert.rejects(resolveEngine(root, bindings), /^Error: ao_toolkit_pin: \.kb\/config\/manifest\.json must pin a kb-site release version such as 3\.172\.0, or a revision Rhizome lists \(kb-site@3\.137\.0 \(e9dce95\w+\), kb-site@3\.158\.0 \(e0686bc\w+\), kb-site@3\.167\.0 \(45a499e\w+\), kb-site@3\.172\.0 \(6f03db3\w+\)\); it records latest$/);
  const fork = 'git+https://example.com/fork';
  await write(root, { '.kb/config/manifest.json': manifest('3.158.0', fork) });
  await assert.rejects(resolveEngine(root, bindings), /pins kb-site from git\+https:\/\/example\.com\/fork, which is not AO's toolkit repository .* RZM_AO_KB_ENGINE_SOURCES=git\+https:\/\/example\.com\/fork/);
  // A source the user opts into is fetched as it is spelled, never as a verified revision.
  process.env.RZM_AO_KB_ENGINE_SOURCES = `${fork}.git`;
  t.after(() => { delete process.env.RZM_AO_KB_ENGINE_SOURCES; });
  assert.deepEqual((await resolveEngine(root, bindings)).pin, { version: '3.158.0', revision: null, source: fork, files: null });
  // The account and a product must pin one engine: the same release from another source is another engine.
  await write(root, { 'products/alpha/.kb/config/manifest.json': manifest('3.158.0') });
  await assert.rejects(resolveEngine(root, bindings, 'alpha'), /pins kb-site@3\.158\.0 from git\+https:\/\/example\.com\/fork but products\/alpha\/\.kb\/config\/manifest\.json pins kb-site@3\.158\.0 from git\+https:\/\/github\.com\/atomicobject/);
  delete process.env.RZM_AO_KB_ENGINE_SOURCES;
  // A selected product needs both manifests to pin one engine.
  await write(root, { '.kb/config/manifest.json': '{}', 'products/alpha/.kb/config/manifest.json': manifest('3.158.0') });
  await assert.rejects(resolveEngine(root, bindings, 'alpha'), /ao_toolkit_pin: \.kb\/config\/manifest\.json records no siteEngine/);
  await write(root, { '.kb/config/manifest.json': manifest('3.137.0') });
  await assert.rejects(resolveEngine(root, bindings, 'alpha'), /\.kb\/config\/manifest\.json pins kb-site@3\.137\.0 from \S+ but products\/alpha\/\.kb\/config\/manifest\.json pins kb-site@3\.158\.0/);
  await write(root, { '.kb/config/manifest.json': manifest(NEXT) });
  const both = await resolveEngine(root, bindings, 'alpha');
  assert.equal(both.pin.version, '3.158.0');
  assert.deepEqual(both.inputs.map(i => i.path), ['.kb/config/manifest.json', 'products/alpha/.kb/config/manifest.json']);
  await assert.rejects(resolveEngine(root, bindings, '../alpha'), /ao_product_invalid/);
});

test('only a release listed as denied is refused, with its reason', async t => {
  const directory = await temp(t, 'ao-kb-bindings-');
  const pins = JSON.parse(await readFile(path.join(bindings, 'toolkit-pin.json'), 'utf8'));
  assert.deepEqual(pins.denied, {}, 'no kb-site release is known to break Rhizome today');
  await writeFile(path.join(directory, 'toolkit-pin.json'), JSON.stringify({ ...pins, denied: { '3.170.0': 'it drops product rows' } }));
  const root = await write(await temp(t, 'ao-kb-engine-'), { '.kb/config/manifest.json': manifest('3.170.0') });
  await assert.rejects(resolveEngine(root, directory), /^Error: ao_toolkit_denied: \.kb\/config\/manifest\.json pins kb-site@3\.170\.0, which is known to break Rhizome: it drops product rows\. Pin another kb-site release/);
  await write(root, { '.kb/config/manifest.json': manifest('3.170.1') });
  assert.equal((await resolveEngine(root, directory)).pin.version, '3.170.1');
});

test('an unverified release is fetched by its AO tag once, then offline by the commit uv reported', unix, async t => {
  const SHA = '0123456789abcdef0123456789abcdef01234567';
  const saved = process.env.XDG_CACHE_HOME;
  process.env.XDG_CACHE_HOME = await temp(t, 'ao-kb-cache-');
  t.after(() => { if (saved === undefined) delete process.env.XDG_CACHE_HOME; else process.env.XDG_CACHE_HOME = saved; });
  const uv = await fakeUv(t, `echo '{"formatVersion":1,"toolkit":{"version":"3.173.0","revision":"${SHA}"}}'`);
  const root = await write(await temp(t, 'ao-kb-engine-'), { '.kb/config/manifest.json': manifest('3.173.0') });
  const { pin } = await resolveEngine(root, bindings);
  await assert.rejects(adapter(root, bindings, { product: null }, { offline: true }), /ao_dependency_unavailable: kb-site@3\.173\.0 has not been fetched yet.*prepare fetches AO's kb-site@3\.173\.0 release/);
  await adapter(root, bindings, { product: null });
  assert.ok((await uv.argv()).includes(`${SOURCE}@kb-site%403.173.0#subdirectory=packages/kb-site`));
  assert.equal(await engineRevision(pin), SHA);
  await adapter(root, bindings, { product: null }, { offline: true });
  const argv = await uv.argv();
  assert.ok(argv.includes(`${SOURCE}@${SHA}#subdirectory=packages/kb-site`) && argv.includes('--offline'), argv.join(' '));
});

test('the model export asks uv for exactly the pinned revision, and a local toolkit must be at it', unix, async t => {
  const uv = await fakeUv(t, `echo '{"formatVersion":1}'`);
  const root = await write(await temp(t, 'ao-kb-engine-'), { '.kb/config/manifest.json': manifest('3.158.0') });
  await adapter(root, bindings, { product: null }, { offline: true });
  const argv = await uv.argv();
  assert.ok(argv.includes(`${SOURCE}@${NEXT}#subdirectory=packages/kb-site`), argv.join(' '));
  assert.ok(argv.includes('--offline'));
  const toolkit = await temp(t, 'ao-kb-toolkit-');
  const git = args => spawnSync('git', ['-C', toolkit, ...args]);
  git(['init', '-q']);
  git(['-c', 'user.email=fixture@example.com', '-c', 'user.name=fixture', 'commit', '-q', '--allow-empty', '-m', 'fixture']);
  await assert.rejects(adapter(root, bindings, { product: null, toolkit }), new RegExp(`ao_toolkit_revision: expected ${NEXT} \\(kb-site@3\\.158\\.0\\)`));
});

test('AO identities and links must each match one indexed record and link', () => {
  const kind = (name, selector) => ({ name, selector, container: null, declaration: { key: 'id' } });
  const ir = {
    kinds: [kind('feature', 'features'), kind('capability', 'capabilities'), kind('map', 'mapped{}')],
    sources: [{ kind: 'feature', path: 'f.yaml', compositionOrigin: 'single' }, { kind: 'capability', path: 'c.yaml', compositionOrigin: 'single' }, { kind: 'map', path: 'f.yaml', compositionOrigin: 'single' }],
    records: [{ kind: 'feature', key: 'F1', path: 'f.yaml' }, { kind: 'capability', key: 'C1', path: 'c.yaml' }, { kind: 'map', key: 'entry', path: 'f.yaml' }],
    oracle: { edges: [{ from: 'feature:F1', rel: 'serves', to: 'capability:C1' }] },
  };
  const node = (type, notePath, aoValue, fragment, edges = []) => ({ type, notePath, aoValue, id: `${notePath}#${fragment}`,
    out: { edges: edges.map(([relation, target, at]) => ({ relation, target: { notePath: target, fragment: at } })) } });
  const feature = node('AOKBModel_feature_single', 'f.yaml', 'F1', 'record:v1:a', [['serves', 'c.yaml', 'record:v1:b']]);
  const capability = node('AOKBModel_capability_single', 'c.yaml', 'C1', 'record:v1:b');
  // A mapping-keyed kind has no `id` to read back, so it is left to the projection count check.
  assert.deepEqual(compareGraph(ir, [feature, capability]), { identities: 2, links: 1 });
  assert.throws(() => compareGraph(ir, [feature]), /ao_compat_identity_mismatch: capability:C1 has no indexed record/);
  assert.throws(() => compareGraph(ir, [feature, capability, { ...feature, id: 'f.yaml#record:v1:c' }]), /feature:F1 is indexed twice/);
  assert.throws(() => compareGraph({ ...ir, oracle: { edges: [] } }, [feature, capability]), /ao_compat_link_mismatch: unexpected feature:F1 serves capability:C1/);
  assert.throws(() => compareGraph(ir, [{ ...feature, out: { edges: [] } }, capability]), /ao_compat_link_mismatch: missing feature:F1 serves capability:C1/);
});

test('the compatibility report names the outcome to act on and leaves the KB unchanged', unix, async t => {
  const root = await productKB(t);
  const before = await snapshot(root);
  const offline = await fakeUv(t, 'echo "error: Remote Git fetches are not allowed because network connectivity is disabled" >&2\nexit 2');
  const uncached = await compatibility(root);
  assert.deepEqual({ ...uncached, message: undefined, checks: undefined },
    { status: 'dependency-missing', reason: 'ao_dependency_unavailable', stage: 'dependency', canPrepare: true, engine: { version: '3.137.0', revision: BASE, pinned: true, verified: true }, message: undefined, checks: undefined });
  assert.match(uncached.message, /kb-site@3\.137\.0 .* Rerun with prepare/);
  assert.ok((await offline.argv()).includes('--offline'));
  const prepared = await compatibility(root, { prepare: true });
  assert.equal(prepared.canPrepare, false, 'a failed prepare is not offered again');
  assert.ok(!(await offline.argv()).includes('--offline'));

  await fakeUv(t, null);
  const missing = await compatibility(root);
  assert.deepEqual([missing.status, missing.reason, missing.canPrepare], ['dependency-missing', 'ao_dependency_missing', false]);
  assert.match(missing.message, /Install the reported dependency/);
  assert.deepEqual(await snapshot(root), before);

  await write(root, { 'products/alpha/.kb/config/manifest.json': manifest('9.9.9') });
  const pinned = await compatibility(root);
  assert.deepEqual([pinned.status, pinned.reason, pinned.stage, pinned.engine, pinned.canPrepare], ['incompatible', 'ao_toolkit_pin', 'resolve', null, false]);
  assert.match(pinned.message, /pins kb-site@3\.137\.0 from \S+ but products\/alpha\/\.kb\/config\/manifest\.json pins kb-site@9\.9\.9/);

  await write(root, { 'products/alpha/.kb/config/manifest.json': manifest(BASE) });
  await symlink(path.join(root, 'assertions'), path.join(root, 'concepts/linked'));
  const linked = await compatibility(root);
  assert.deepEqual([linked.status, linked.reason, linked.stage], ['failed', 'ao_compat_link_unsupported', 'scope']);
  assert.match(linked.message, /concepts\/linked is a symbolic link/);
});

test('a KB below schemaVersion 8 has no model for the engine to read', unix, async t => {
  const root = await temp(t, 'ao-kb-engine-');
  await cp(path.join(repo, 'testdata/ao-kb-legacy'), root, { recursive: true });
  await fakeUv(t, null);
  const report = await compatibility(root);
  assert.deepEqual([report.status, report.reason, report.stage], ['failed', 'ao_model_not_applicable', 'knowledge']);
});

test('the scratch exporter reads declared model files outside the standard folders', unix, async t => {
  const root = await productKB(t);
  await write(root, { 'outside/model.yaml': 'rows: [{id: F1}]\n' });
  const before = await snapshot(root);
  await fakeUv(t, `
while [ "$#" -gt 1 ] && [ "$1" != "--root" ]; do shift; done
if [ -f "$2/outside/model.yaml" ]; then
  echo '{"diagnostics":[{"severity":"error","code":"test_source_read","message":"test_source_read: the configured file was read in scratch"}]}'
  exit 1
fi
echo '{"sources":[{"path":"outside/model.yaml","revision":null}],"records":[]}'`);
  const report = await compatibility(root);
  assert.equal(report.reason, 'test_source_read');
  assert.deepEqual(await snapshot(root), before);
});
