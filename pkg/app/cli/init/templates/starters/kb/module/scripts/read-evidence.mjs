/**
 * Reads one archived raw evidence file. Read-only.
 *
 *   echo '{"path": "sources/_raw/notes.txt", "product": "core"}' | read-evidence.mjs
 *
 * Prints {content}. `product` is optional. Run it from the vault root. Only archived KB raw evidence
 * text (and the optional legacy saved-analysis file) is allowed.
 */
import { readFile, realpath } from 'node:fs/promises';
import { relative, resolve, sep } from 'node:path';
import { pathToFileURL } from 'node:url';
import { askedForHelp } from './lib/help.mjs';
import { RAW_EVIDENCE_PATH } from './lib/locators-core.mjs';

export async function readEvidence(root, path, { product = null } = {}) {
  if (
    typeof path !== 'string' ||
    !path ||
    /^(?:[\\/]|[a-z][a-z\d+.-]*:)/i.test(path) ||
    path.split(/[\\/]/).includes('..') ||
    path.includes('\0')
  ) {
    throw new Error('Invalid local path');
  }
  const rawMatch = RAW_EVIDENCE_PATH.exec(path);
  if (path !== '.kb/index/kb-weights.json' && !rawMatch) {
    throw new Error('Path is outside KB evidence');
  }
  const base = await realpath(root);
  if (rawMatch?.[1] && typeof product === 'string' && product.trim() && product.trim() !== '*') {
    if (product.trim() !== rawMatch[1]) {
      throw new Error('Path is outside selected product KB evidence');
    }
  }
  const target = await realpath(resolve(base, path));
  const rel = relative(base, target);
  if (rel === '..' || rel.startsWith(`..${sep}`) || resolve(base, rel) !== target) {
    throw new Error('Path is outside vault root');
  }
  // A symlink may not turn an allowed name into a read of another vault file.
  if (rel.split(sep).join('/') !== path) {
    throw new Error('Evidence symlinks are not supported');
  }
  return { content: await readFile(target, 'utf8') };
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href && !askedForHelp(import.meta.url)) {
  try {
    let input = '';
    for await (const chunk of process.stdin) input += chunk;
    const { path, product = null } = JSON.parse(input);
    console.log(JSON.stringify(await readEvidence(process.cwd(), path, { product })));
  } catch (error) {
    console.error(error instanceof Error ? error.message : 'Evidence read failed');
    process.exitCode = 2;
  }
}
