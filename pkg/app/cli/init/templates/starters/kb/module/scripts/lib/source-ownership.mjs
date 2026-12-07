/**
 * Shared `.rhizome/source-ownership.yml` enforcement for kb starter writers (`kb-graph.mjs`,
 * `areas.mjs`), matching Rhizome's native writer contract (`pkg/sourceownership`).
 */
import { existsSync, readFileSync, realpathSync } from 'node:fs';
import { dirname, join, posix, relative, sep } from 'node:path';

export const SOURCE_OWNERSHIP_PATH = '.rhizome/source-ownership.yml';

/**
 * Reads `.rhizome/source-ownership.yml` using the same contract as Rhizome's native
 * writers (`pkg/sourceownership` and `agentic-engineering/write-lib.mjs`).
 * Returns `[]` if absent; throws on malformed/unreadable declarations (fail closed).
 */
export function readSourceOwnership(root) {
  let text;
  try {
    text = readFileSync(join(root, SOURCE_OWNERSHIP_PATH), 'utf8');
  } catch (err) {
    if (err && err.code === 'ENOENT') return [];
    throw err;
  }
  const sources = [];
  let source = null;
  let inPaths = false;
  const scalar = (v) =>
    v
      .replace(/\s+#.*$/, '')
      .trim()
      .replace(/^(["'])(.*)\1$/, '$2');
  for (const [i, line] of text.split(/\r?\n/).entries()) {
    if (/^\s*(#.*)?$/.test(line) || /^sources:\s*(\[\s*\])?\s*(#.*)?$/.test(line)) continue;
    const entry = line.match(/^(\s*)(- +)?(owner|reason|paths):\s*(.*)$/);
    const item = line.match(/^\s+- +(.*)$/);
    if (entry && (entry[2] || source)) {
      if (entry[2]) sources.push((source = { owner: '', reason: '', paths: [] }));
      const value = scalar(entry[4]);
      inPaths = entry[3] === 'paths' && value === '';
      if (entry[3] !== 'paths') {
        source[entry[3]] = value;
      } else if (value.startsWith('[') && value.endsWith(']')) {
        source.paths.push(...value.slice(1, -1).split(',').map(scalar).filter(Boolean));
      } else if (value) {
        throw new Error(`${SOURCE_OWNERSHIP_PATH} line ${i + 1}: paths must be a list`);
      }
    } else if (item && inPaths) {
      source.paths.push(scalar(item[1]));
    } else {
      throw new Error(`${SOURCE_OWNERSHIP_PATH} line ${i + 1} is not a source owner, reason, or path`);
    }
  }
  for (const [i, s] of sources.entries()) {
    if (!s.owner || !s.reason || !s.paths.length) {
      throw new Error(`${SOURCE_OWNERSHIP_PATH} entry ${i + 1} needs owner, reason, and paths`);
    }
  }
  return sources;
}

/**
 * Refuses writes to paths reserved by `.rhizome/source-ownership.yml`, matching both
 * the vault-relative path and its realpath-resolved physical location.
 */
export function assertWritableBySourceOwnership(base, relFile) {
  const normalizedRel = relFile.split(sep).join('/');
  const caseInsensitive = process.platform === 'darwin' || process.platform === 'win32';
  const eqPath = (a, b) => (caseInsensitive ? a.toLowerCase() === b.toLowerCase() : a === b);
  const realRoot = realpathSync(base);
  const fullPath = join(base, relFile);
  let physicalAbs;
  if (existsSync(fullPath)) {
    physicalAbs = realpathSync(fullPath);
  } else {
    let parent = dirname(fullPath);
    while (!existsSync(parent)) {
      const nextParent = dirname(parent);
      if (nextParent === parent) break;
      parent = nextParent;
    }
    physicalAbs = join(realpathSync(parent), relative(parent, fullPath));
  }
  const physical = relative(realRoot, physicalAbs).split(sep).join('/');
  if (eqPath(normalizedRel, SOURCE_OWNERSHIP_PATH) || eqPath(physical, SOURCE_OWNERSHIP_PATH)) {
    const err = new Error(
      `kb_source_owned: ${normalizedRel} is read-only (source ownership configuration): Change source ownership explicitly in repository configuration.`,
    );
    err.code = 'kb_source_owned';
    throw err;
  }

  let sources;
  try {
    sources = readSourceOwnership(base);
  } catch (cause) {
    const err = new Error(
      `kb_source_ownership_invalid: cannot read ${SOURCE_OWNERSHIP_PATH} (${cause instanceof Error ? cause.message : cause}); nothing was written`,
    );
    err.code = 'kb_source_ownership_invalid';
    throw err;
  }
  if (!sources.length) return;
  const matchesGlob = posix.matchesGlob;
  if (typeof matchesGlob !== 'function') {
    const err = new Error(
      `kb_source_ownership_unsupported: checking ${SOURCE_OWNERSHIP_PATH} needs Node 20.17 or later; nothing was written`,
    );
    err.code = 'kb_source_ownership_unsupported';
    throw err;
  }
  const matchesPattern = (candidate, pattern) =>
    matchesGlob(candidate, pattern) ||
    (caseInsensitive && matchesGlob(candidate.toLowerCase(), pattern.toLowerCase()));
  const owner = sources.find((s) =>
    s.paths.some((pattern) => matchesPattern(normalizedRel, pattern) || matchesPattern(physical, pattern)),
  );
  if (owner) {
    const err = new Error(
      `kb_source_owned: ${normalizedRel} is read-only (${owner.owner}): ${owner.reason}`,
    );
    err.code = 'kb_source_owned';
    throw err;
  }
}
