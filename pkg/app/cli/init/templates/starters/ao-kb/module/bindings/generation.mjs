import {mkdir, readFile, rename, rm, writeFile} from 'node:fs/promises';
import path from 'node:path';
import {randomUUID} from 'node:crypto';
import {hash, json, readJSON} from './runtime.mjs';

export async function atomic(file, bytes) {
  await mkdir(path.dirname(file), {recursive: true});
  const temp = `${file}.${randomUUID()}.tmp`;
  try { await writeFile(temp, bytes, {flag: 'wx'}); await rename(temp, file); }
  finally { await rm(temp, {force: true}); }
}
const GENERATED_VIEW = /^\.\.\/views\/knowledge\/AOKBModel_[A-Za-z0-9_]+\.yaml$/;
export const manifestPath = (directory, stage) => path.join(directory, stage === 'knowledge' ? 'knowledge-manifest.json' : 'manifest.json');
export async function failure(directory, stage, error) {
  const file = manifestPath(directory, stage);
  const previous = await readJSON(file);
  await atomic(file, json({...previous, formatVersion: 1, compilerVersion: '1', status: previous?.sdlHash ? 'stale' : 'error',
    diagnostics: error.diagnostics || [{code: error.message.split(':')[0], severity: 'error', message: error.message}]}));
}
/** Generated views someone edited since refresh wrote them, each with its baseline: the hash of
 * the bytes refresh last generated for it. A manifest from before hashes were recorded falls
 * back to `generate(name)`, the bytes this compiler writes for that name; a file refresh never
 * generated is the author's own unless it already matches. Unedited views are rewritten, or
 * removed with their kind. */
export async function editedViews(directory, views, previous, generate) {
  const listed = new Set(previous?.generatedFiles ?? []);
  const kept = {};
  const diagnostics = [];
  for (const name of new Set([...Object.keys(views), ...listed])) {
    if (!GENERATED_VIEW.test(name)) continue;
    let actual;
    try { actual = hash(await readFile(path.resolve(directory, name))); }
    catch (error) { if (error.code === 'ENOENT') continue; throw error; }
    const baseline = previous?.generatedHashes?.[name] ?? hash(listed.has(name) ? generate(name) : views[name]);
    if (actual === baseline || (Object.hasOwn(views, name) && actual === hash(views[name]))) continue;
    kept[name] = baseline;
    const file = path.posix.join('.rhizome/modules/ao-kb/bindings', name);
    diagnostics.push({code: 'ao_generated_view_kept', severity: 'warning', path: file, message: `ao_generated_view_kept: ${file} was edited after refresh generated it, so refresh kept it ${Object.hasOwn(views, name) ? 'instead of regenerating it' : 'although its model kind is gone'}. Delete it to return to the generated view`});
  }
  return {kept, diagnostics};
}
// Callers hold refresh.lock. Files and manifest form one recoverable generation;
// a crash between renames is always advertised as stale. `kept` maps generated files left as
// they are to their baselines; they stay in the inventory and are never rolled back or removed.
export async function publishSet(directory, stage, files, manifest, stagingDirectory, {renameFile = rename, kept = {}} = {}) {
  const file = manifestPath(directory, stage);
  const previous = await readJSON(file);
  const names = [...new Set([...Object.keys(files), ...Object.keys(kept), ...(previous?.generatedFiles || [])])];
  for (const name of names) {
    const allowed = stage === 'knowledge'
      ? ['../ontology/ao-knowledge.generated.graphql', 'selection.json'].includes(name)
      : name === '../ontology/ao-model.generated.graphql' || GENERATED_VIEW.test(name);
    if (!allowed) throw new Error(`ao_generated_path_invalid: ${name}`);
  }
  const old = new Map();
  for (const name of names.filter(name => !Object.hasOwn(kept, name))) {
    try { old.set(name, await readFile(path.resolve(directory, name))); }
    catch (error) { if (error.code !== 'ENOENT') throw error; old.set(name, null); }
  }
  const staged = [];
  manifest.generatedFiles = [...Object.keys(files), ...Object.keys(kept)].sort();
  manifest.generatedHashes = Object.fromEntries(manifest.generatedFiles.map(name => [name, kept[name] ?? hash(files[name])]));
  try {
    for (const [name, bytes] of Object.entries(files)) {
      const target = path.resolve(directory, name);
      await mkdir(path.dirname(target), {recursive: true});
      const temp = path.join(stagingDirectory, `${staged.length}.tmp`);
      await writeFile(temp, bytes);
      staged.push([temp, target]);
    }
    const meta = path.join(stagingDirectory, 'manifest.tmp');
    await writeFile(meta, json(manifest));
    await atomic(file, json({...manifest, status: 'stale', diagnostics: [{code: 'ao_publish_pending', severity: 'error', message: 'Publication interrupted; refresh bindings again'}]}));
    for (const [temp, target] of staged) await renameFile(temp, target);
    for (const name of old.keys()) if (!Object.hasOwn(files, name)) await rm(path.resolve(directory, name), {force: true});
    await renameFile(meta, file);
  } catch (error) {
    for (const [name, bytes] of old) {
      const target = path.resolve(directory, name);
      if (bytes === null) await rm(target, {force: true}); else await atomic(target, bytes);
    }
    if (previous) await atomic(file, json(previous)); else await rm(file, {force: true});
    throw error;
  }
  return manifest;
}
