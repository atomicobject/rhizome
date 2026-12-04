import {createHash} from 'node:crypto';
import {mkdir, readFile, rename, writeFile} from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';

const SOURCES = ['git+https://github.com/atomicobject/atomic-ai-prompt-toolkit', 'git+ssh://git@github.com/atomicobject/atomic-ai-prompt-toolkit'];
const VERSION = /^\d+\.\d+\.\d+$/;

/** Sources the user opted into with RZM_AO_KB_ENGINE_SOURCES (comma-separated), beside AO's own repository. */
function sources() {
  return [...SOURCES, ...(process.env.RZM_AO_KB_ENGINE_SOURCES || '').split(',').map(s => s.trim().replace(/\.git$/, '')).filter(Boolean)];
}

/** Every kb-site revision Rhizome has verified. The top-level entry is the baseline reader for a KB that pins no site engine. */
export async function trustedEngines(directory) {
  const {trusted = {}, denied, ...baseline} = await pinFile(directory);
  return [baseline, ...Object.entries(trusted).map(([version, entry]) => ({...entry, version, source: baseline.source}))];
}

async function pinFile(directory) {
  return JSON.parse(await readFile(path.join(directory, 'toolkit-pin.json'), 'utf8'));
}

/** The engine the account manifest and, with a product selected, the product manifest pin. Any released kb-site version
 * from an accepted source is read; only a version listed under `denied` in toolkit-pin.json is refused. A version Rhizome
 * has not verified has no `revision` or `files` until uv fetches its release tag (see `engineRevision`). */
export async function resolveEngine(root, directory, product = null) {
  if (product !== null && !/^[A-Za-z0-9_-]+$/.test(product)) throw new Error(`ao_product_invalid: ${JSON.stringify(product)} is not a simple product slug`);
  const engines = await trustedEngines(directory);
  const denied = (await pinFile(directory)).denied || {};
  const accepted = sources();
  const inputs = [];
  let chosen = null;
  for (const name of new Set(['.kb/config/manifest.json', product ? `products/${product}/.kb/config/manifest.json` : '.kb/config/manifest.json'])) {
    let text = null;
    try { text = await readFile(path.join(root, name), 'utf8'); }
    catch (error) { if (error.code !== 'ENOENT') throw error; }
    inputs.push({path: name, hash: text === null ? null : 'sha256:' + createHash('sha256').update(text).digest('hex')});
    const pinned = text === null ? null : JSON.parse(text).siteEngine;
    // A KB that never enabled AO's site engine has no other reader pinned.
    if (!pinned && !product) continue;
    const source = String(pinned?.source || SOURCES[0]).replace(/\.git$/, '');
    const version = String(pinned?.version ?? '');
    if (!pinned) throw new Error(`ao_toolkit_pin: ${name} records no siteEngine; a selected product needs its site engine pinned. Pin it with AO's normal workflow`);
    if (!accepted.includes(source)) throw new Error(`ao_toolkit_pin: ${name} pins kb-site from ${source}, which is not AO's toolkit repository (${SOURCES[0]}). Pin AO's release with AO, or opt into this source with RZM_AO_KB_ENGINE_SOURCES=${source}`);
    if (denied[version]) throw new Error(`ao_toolkit_denied: ${name} pins kb-site@${version}, which is known to break Rhizome: ${denied[version]}. Pin another kb-site release with AO, or update Rhizome to a release that supports it`);
    const listed = SOURCES.includes(source) && engines.find(e => [e.version, e.revision].includes(version));
    const engine = listed || (VERSION.test(version) && {version, revision: null, source: SOURCES.includes(source) ? SOURCES[0] : source, files: null});
    if (!engine) throw new Error(`ao_toolkit_pin: ${name} must pin a kb-site release version such as 3.172.0, or a revision Rhizome lists (${engines.map(e => `kb-site@${e.version} (${e.revision})`).join(', ')}); it records ${version || 'no version'}`);
    if (chosen && (chosen.version !== engine.version || chosen.source !== engine.source)) throw new Error(`ao_toolkit_pin: .kb/config/manifest.json pins kb-site@${chosen.version} from ${chosen.source} but ${name} pins kb-site@${engine.version} from ${engine.source}; the account and product must pin one engine`);
    chosen ||= engine;
  }
  return {pin: chosen || engines[0], pinned: Boolean(chosen), inputs};
}

// Release tags do not move, so a version's commit is recorded once uv has fetched it and reused when uv runs offline.
const cacheFile = () => path.join(process.env.XDG_CACHE_HOME || path.join(os.homedir(), '.cache'), 'rhizome', 'ao-kb-engines.json');
const cacheKey = pin => `${pin.source}#kb-site@${pin.version}`;
async function readCache() {
  try { return JSON.parse(await readFile(cacheFile(), 'utf8')); }
  catch (error) { if (error.code === 'ENOENT' || error instanceof SyntaxError) return {}; throw error; }
}

/** The commit an unverified pin's release tag named when uv last fetched it, or null before the first fetch. */
export async function engineRevision(pin) {
  if (pin.revision) return pin.revision;
  const revision = (await readCache())[cacheKey(pin)];
  return /^[0-9a-f]{40}$/.test(revision ?? '') ? revision : null;
}

export async function rememberRevision(pin, revision) {
  if (pin.revision || !/^[0-9a-f]{40}$/.test(revision ?? '')) return;
  const file = cacheFile();
  const cache = await readCache();
  if (cache[cacheKey(pin)] === revision) return;
  cache[cacheKey(pin)] = revision;
  await mkdir(path.dirname(file), {recursive: true});
  const temporary = `${file}.${process.pid}.tmp`;
  await writeFile(temporary, JSON.stringify(cache, null, 2) + '\n');
  await rename(temporary, file);
}
