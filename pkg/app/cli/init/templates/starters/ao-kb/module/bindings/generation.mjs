import {access, link, mkdir, readFile, rename, rm, writeFile} from 'node:fs/promises';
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
// The first free `kept-views/<name>`, then `<stem>.2.yaml`, and so on: a move never replaces an earlier one.
async function keptPath(directory, name) {
  const base = path.basename(name, '.yaml');
  for (let n = 1; ; n++) {
    const candidate = path.join(directory, 'kept-views', `${base}${n === 1 ? '' : `.${n}`}.yaml`);
    try { await access(candidate); } catch (error) { if (error.code === 'ENOENT') return candidate; throw error; }
  }
}
// Links `from` at `to` and drops `from`. It returns false, changing nothing, when `to` exists:
// an editor saved there after refresh moved the live view aside, and that save wins.
async function place(from, to) {
  try { await link(from, to); } catch (error) { if (error.code === 'EEXIST') return false; throw error; }
  await rm(from, {force: true});
  return true;
}
// Callers hold refresh.lock. Files and manifest form one recoverable generation; a crash between
// renames is always advertised as stale. Refresh first moves each live generated view aside to
// `kept-views/`, outside view discovery, and judges the moved bytes against `baselines` (from
// `viewBaselines`). A save before the move is judged as an edit; one after it lands on a path
// that placement, which never replaces a file, leaves alone. An edited view whose kind remains
// moves back, in the inventory under its first baseline; one whose kind is gone stays in
// `kept-views/`, since its mount would no longer validate. Neither is rolled back.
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
  const generated = name => Object.hasOwn(files, name) ? hash(files[name]) : previous?.generatedHashes?.[name] ?? baselines[name]?.[0];
  const old = new Map();
  const moved = [];
  const kept = {};
  const diagnostics = [];
  const staged = new Map();
  let pending = null;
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
      const view = path.posix.join(MODULE, name);
      if (!Object.hasOwn(baselines, name)) {
        let current;
        try { current = await readFile(target(name)); }
        catch (error) { if (error.code !== 'ENOENT') throw error; current = null; }
        old.set(name, current);
        if (staged.has(name)) await renameFile(staged.get(name), target(name));
        else await rm(target(name), {force: true});
        continue;
      }
      const aside = await keptPath(directory, name);
      await mkdir(path.dirname(aside), {recursive: true});
      try { await renameFile(target(name), aside); pending = [target(name), aside]; }
      catch (error) { if (error.code !== 'ENOENT') throw error; }
      const current = pending && await readFile(aside);
      const at = path.posix.join(MODULE, path.relative(directory, aside).split(path.sep).join('/'));
      if (current && !baselines[name].includes(hash(current))) {
        if (!staged.has(name)) {
          moved.push(pending);
          diagnostics.push({code: 'ao_generated_view_kept', severity: 'warning', path: at, message: `ao_generated_view_kept: ${view} was edited after refresh generated it, and its model kind is gone, so refresh moved it to ${at}, outside view discovery. Move it back to views/knowledge if the kind returns, or delete it`});
        } else {
          kept[name] = baselines[name][0];
          const later = !(await place(aside, target(name)));
          diagnostics.push({code: 'ao_generated_view_kept', severity: 'warning', path: view, message: `ao_generated_view_kept: ${view} was edited after refresh generated it, so refresh kept it instead of regenerating it${later ? `; an earlier save is at ${at}` : ''}. Delete it to return to the generated view`});
        }
        pending = null;
        continue;
      }
      if (staged.has(name) && !(await place(staged.get(name), target(name)))) {
        kept[name] = baselines[name][0];
        diagnostics.push({code: 'ao_generated_view_kept', severity: 'warning', path: view, message: `ao_generated_view_kept: ${view} was saved while refresh regenerated it, so refresh kept the save. Delete it to return to the generated view`});
      } else if (staged.has(name) || pending) old.set(name, current);
      if (pending) await rm(aside);
      pending = null;
    }
    const published = Object.keys(files).sort();
    const result = {...manifest, generatedFiles: published, generatedHashes: Object.fromEntries(published.map(name => [name, kept[name] ?? hash(files[name])])),
      diagnostics: [...(manifest.diagnostics ?? []), ...diagnostics]};
    const meta = path.join(stagingDirectory, 'manifest.tmp');
    await writeFile(meta, json(result));
    await renameFile(meta, file);
    return result;
  } catch (error) {
    for (const [from, to] of [...(pending ? [pending] : []), ...moved.reverse()]) await place(to, from);
    for (const [name, bytes] of old) {
      if (bytes === null) await rm(target(name), {force: true}); else await atomic(target(name), bytes);
    }
    if (previous) await atomic(file, json(previous)); else await rm(file, {force: true});
    throw error;
  }
}
