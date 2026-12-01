import {createHash} from 'node:crypto';
import {readFile} from 'node:fs/promises';
import path from 'node:path';

const SOURCES = ['git+https://github.com/atomicobject/atomic-ai-prompt-toolkit', 'git+ssh://git@github.com/atomicobject/atomic-ai-prompt-toolkit'];

/** Every kb-site revision Rhizome reads. The top-level entry is the baseline reader for a KB that pins no site engine. */
export async function trustedEngines(directory) {
  const {trusted = {}, ...baseline} = JSON.parse(await readFile(path.join(directory, 'toolkit-pin.json'), 'utf8'));
  return [baseline, ...Object.entries(trusted).map(([version, entry]) => ({...entry, version, source: baseline.source}))];
}

/** The trusted engine the account manifest and, with a product selected, the product manifest pin. */
export async function resolveEngine(root, directory, product = null) {
  if (product !== null && !/^[A-Za-z0-9_-]+$/.test(product)) throw new Error(`ao_product_invalid: ${JSON.stringify(product)} is not a simple product slug`);
  const engines = await trustedEngines(directory);
  const names = engines.map(e => `kb-site@${e.version} (${e.revision})`).join(' or ');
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
    const engine = pinned && SOURCES.includes(source) && engines.find(e => [e.version, e.revision].includes(String(pinned.version)));
    if (!engine) throw new Error(`ao_toolkit_pin: ${name} must pin a trusted site engine, ${names}, from ${SOURCES[0]}; it records ${pinned ? `${pinned.version ?? 'no version'}${source === SOURCES[0] ? '' : ` from ${source}`}` : 'no siteEngine'}. Rhizome never fetches another revision: update Rhizome to a release whose AO KB starter supports it, or pin a listed revision with AO`);
    if (chosen && chosen !== engine) throw new Error(`ao_toolkit_pin: .kb/config/manifest.json pins kb-site@${chosen.version} but ${name} pins kb-site@${engine.version}; the account and product must pin one engine`);
    chosen = engine;
  }
  return {pin: chosen || engines[0], pinned: Boolean(chosen), inputs};
}
