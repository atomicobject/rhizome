import {access, mkdir, readFile, rename, rm, writeFile} from 'node:fs/promises';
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
/** For each generated view, the hashes of bytes that count as unedited: the bytes refresh last
 * generated for it, then the bytes this refresh generates. A manifest from before hashes were
 * recorded falls back to `generate(name)`, the bytes this compiler writes for that name; a file
 * refresh never generated is the author's own unless it already matches. */
export function viewBaselines(views, previous, generate) {
  const listed = new Set(previous?.generatedFiles ?? []);
  const baselines = {};
  for (const name of new Set([...Object.keys(views), ...listed])) {
    if (!GENERATED_VIEW.test(name)) continue;
    baselines[name] = [previous?.generatedHashes?.[name] ?? hash(listed.has(name) ? generate(name) : views[name]),
      ...(Object.hasOwn(views, name) ? [hash(views[name])] : [])];
  }
  return baselines;
}
const MODULE = '.rhizome/modules/ao-kb/bindings';
// `kept-views/<stem>.yaml`, then `<stem>.2.yaml`, and so on: the last copy there and the first free path.
async function keptPaths(directory, name) {
  const base = path.basename(name, '.yaml');
  let last = null;
  for (let n = 1; ; n++) {
    const candidate = path.join(directory, 'kept-views', `${base}${n === 1 ? '' : `.${n}`}.yaml`);
    try { await access(candidate); last = candidate; } catch (error) { if (error.code === 'ENOENT') return {last, free: candidate}; throw error; }
  }
}
// Callers hold refresh.lock. Files and manifest form one recoverable generation; a crash between
// renames is always advertised as stale. Refresh judges each generated view against `baselines`
// (from `viewBaselines`) immediately before it renames new bytes over it or removes it; a save
// landing between that read and the rename is replaced. An edited view whose kind remains stays
// in place, in the inventory under its first baseline. One whose kind is gone moves to
// `kept-views/`, outside view discovery, only after the new manifest is written, so a failed
// publication never archives a view the restored schema still mounts. Rollback never replaces a
// file that changed after this publish wrote it.
export async function publishSet(directory, stage, files, manifest, stagingDirectory, {renameFile = rename, baselines = {}} = {}) {
  const file = manifestPath(directory, stage);
  const previous = await readJSON(file);
  const names = [...new Set([...Object.keys(files), ...Object.keys(baselines), ...(previous?.generatedFiles || [])])].sort();
  for (const name of names) {
    const allowed = stage === 'knowledge'
      ? ['../ontology/ao-knowledge.generated.graphql', 'selection.json'].includes(name)
      : name === '../ontology/ao-model.generated.graphql' || GENERATED_VIEW.test(name);
    if (!allowed) throw new Error(`ao_generated_path_invalid: ${name}`);
  }
  const target = name => path.resolve(directory, name);
  const read = async name => {
    try { return await readFile(target(name)); } catch (error) { if (error.code === 'ENOENT') return null; throw error; }
  };
  const generated = name => Object.hasOwn(files, name) ? hash(files[name]) : previous?.generatedHashes?.[name] ?? baselines[name]?.[0];
  const old = new Map();
  const kept = {};
  const diagnostics = [];
  const view = name => path.posix.join(MODULE, name);
  const report = (at, message) => diagnostics.push({code: 'ao_generated_view_kept', severity: 'warning', path: at, message: `ao_generated_view_kept: ${message}`});
  const orphan = (name, to) => {
    const at = path.posix.join(MODULE, path.relative(directory, to).split(path.sep).join('/'));
    report(at, `${view(name)} was edited after refresh generated it, and its model kind is gone, so refresh moves it to ${at}, outside view discovery (a refresh that stops first moves it next time). Move it back to views/knowledge if the kind returns, or delete it`);
  };
  const staged = new Map();
  const orphans = [];
  try {
    for (const [name, bytes] of Object.entries(files)) {
      await mkdir(path.dirname(target(name)), {recursive: true});
      const temp = path.join(stagingDirectory, `${staged.size}.tmp`);
      await writeFile(temp, bytes);
      staged.set(name, temp);
    }
    await atomic(file, json({...manifest, generatedFiles: names, generatedHashes: Object.fromEntries(names.map(name => [name, generated(name)])),
      status: 'stale', diagnostics: [{code: 'ao_publish_pending', severity: 'error', message: 'Publication interrupted; refresh bindings again'}]}));
    for (const name of names) {
      const current = await read(name);
      if (current !== null && Object.hasOwn(baselines, name) && !baselines[name].includes(hash(current))) {
        if (staged.has(name)) {
          kept[name] = baselines[name][0];
          report(view(name), `${view(name)} was edited after refresh generated it, so refresh kept it instead of regenerating it. Delete it to return to the generated view`);
        } else {
          const {free} = await keptPaths(directory, name);
          orphans.push([name, free]);
          orphan(name, free);
        }
        continue;
      }
      if (current === null && !staged.has(name)) {
        // A failed or interrupted refresh may already have moved this orphaned edit.
        const {last} = Object.hasOwn(baselines, name) ? await keptPaths(directory, name) : {};
        if (last) orphan(name, last);
        continue;
      }
      old.set(name, current);
      if (staged.has(name)) await renameFile(staged.get(name), target(name));
      else await rm(target(name), {force: true});
    }
    // An orphan stays in the inventory under its baseline until a refresh finds it moved, so a
    // refresh that stops before the move judges it again and retries.
    for (const [name] of orphans) kept[name] = baselines[name][0];
    const published = [...Object.keys(files), ...orphans.map(([name]) => name)].sort();
    const result = {...manifest, generatedFiles: published, generatedHashes: Object.fromEntries(published.map(name => [name, kept[name] ?? hash(files[name])])),
      diagnostics: [...(manifest.diagnostics ?? []), ...diagnostics]};
    const meta = path.join(stagingDirectory, 'manifest.tmp');
    await writeFile(meta, json(result));
    await renameFile(meta, file);
    for (const [name, to] of orphans) {
      try { await mkdir(path.dirname(to), {recursive: true}); await renameFile(target(name), to); }
      catch (error) { result.diagnostics.push({code: 'ao_generated_view_kept', severity: 'warning', path: view(name), message: `ao_generated_view_kept: refresh could not move ${view(name)} out of view discovery (${error.message}); its model kind is gone, so move or delete it`}); }
    }
    return result;
  } catch (error) {
    for (const [name, bytes] of old) {
      const now = await read(name);
      if ((now && hash(now)) !== (staged.has(name) ? hash(files[name]) : null)) {
        report(view(name), `${view(name)} changed after refresh wrote it, so the failed refresh left it as it is. Delete it to return to the generated view`);
        continue;
      }
      if (bytes === null) await rm(target(name), {force: true}); else await atomic(target(name), bytes);
    }
    if (previous) await atomic(file, json(previous)); else await rm(file, {force: true});
    if (diagnostics.length) {
      error.diagnostics = [...(error.diagnostics ?? [{code: error.message.split(':')[0], severity: 'error', message: error.message}]), ...diagnostics];
    }
    throw error;
  }
}
