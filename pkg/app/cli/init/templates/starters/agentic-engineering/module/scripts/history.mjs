// history: when each effort note landed on the default branch (commit, date, and the pull request
// number a squash subject's `(#N)` or a merge subject's `Merge pull request #N` carries), the
// first-parent commit that last set each effort's status to complete (`closures`), each effort record
// as it is on the default tip (`onDefault`: status, pull requests, and frozen scope, a workspace's from
// its selected material), plus release tags. Nothing is authored.
//
//   node .rhizome/modules/agentic-engineering/scripts/history.mjs < /dev/null

import { frozenSections, recordKind, snapshot } from './in-flight.mjs';
import { EFFORTS_DIR, catFile, defaultBranch, git, isGitRepo, isMain, runAction } from './lib/git.mjs';

const TAG_LIMIT = 50;
/** Tags that name a release: v1.2.3 or 1.2.3, without a pre-release suffix. */
const RELEASE_TAG = /^v?\d+\.\d+\.\d+$/;

/** @param {string} root */
export function history(root) {
  if (!isGitRepo(root)) return { read: { git: false, reason: 'not a Git repository' }, defaultBranch: null, efforts: {}, closures: {}, onDefault: {}, tags: [] };
  const base = defaultBranch(root);
  if (!base) return { read: { git: false, reason: 'no default branch found' }, defaultBranch: null, efforts: {}, closures: {}, onDefault: {}, tags: [] };
  // `-m` with `--first-parent` diffs a merge against its first parent on every Git version.
  const log = extra => git(root, ['-c', 'core.quotepath=false', 'log', '--first-parent', '-m', '--no-renames', '--name-only', ...extra, '--format=%x00%H%x09%cI%x09%s', base.tip, '--', EFFORTS_DIR]);
  // Newest commit first, so the first one seen for a path is the one the current file descends from.
  /** @type {Record<string, { sha: string, date: string, pr: number | null, subject: string }>} */
  const efforts = newestPerEffort(log(['--diff-filter=A']));
  // The commit that last added a complete status line: the closure, which is not always the landing.
  const closures = newestPerEffort(log(['-G', '^status:[[:space:]]*["\']?complete|"status":[[:space:]]*"complete"']));
  const tags = git(root, ['for-each-ref', '--sort=-creatordate', `--count=${TAG_LIMIT}`, '--format=%(refname:short)%09%(creatordate:iso-strict)%09%(*objectname)%(objectname)', 'refs/tags'])
    .split('\n').filter(Boolean).map(line => {
      const [name, date, sha] = line.split('\t');
      return { name, date, sha: sha.slice(0, 40), release: RELEASE_TAG.test(name) };
    });
  const onDefault = defaultEfforts(root, base.tip);
  for (const path of Object.keys(closures)) if (onDefault[path]?.status !== 'complete') delete closures[path];
  return { read: { git: true, reason: null }, defaultBranch: base.name, defaultTip: base.tip, efforts, closures, onDefault, tags };
}

/** The newest commit naming each effort record in a `--name-only` log, with the pull request its subject names. */
function newestPerEffort(out) {
  /** @type {Record<string, { sha: string, date: string, pr: number | null, subject: string }>} */
  const found = {};
  let commit = null;
  for (const line of out.split('\n')) {
    if (line.startsWith('\0')) {
      const [sha, date, ...subject] = line.slice(1).split('\t');
      const s = subject.join('\t');
      // A squash or rebase subject ends `(#N)`; a merge commit says `Merge pull request #N from …`.
      commit = { sha, date, pr: Number(s.match(/\(#(\d+)\)\s*$/)?.[1] ?? s.match(/^Merge pull request #(\d+)\b/)?.[1]) || null, subject: s };
    } else if (commit && line && recordKind(line) === 'effort' && !found[line]) {
      found[line] = commit;
    }
  }
  return found;
}

/**
 * Every effort record committed at the default tip, parsed as in-flight parses a branch: status, pull
 * requests, and frozen scope, a workspace's from the material its entry selects at the same commit.
 * Status, drift, and settle all read delivery from this copy, never from a branch or the working tree.
 */
function defaultEfforts(root, tip) {
  const paths = git(root, ['-c', 'core.quotepath=false', 'ls-tree', '-r', '--name-only', tip, '--', EFFORTS_DIR]).split('\n').filter(p => recordKind(p) === 'effort');
  const at = p => `${tip}:${p}`;
  const blobs = catFile(root, paths.map(at));
  /** @type {Record<string, ReturnType<typeof snapshot>>} */
  const out = Object.fromEntries(paths.map(path => [path, snapshot(path, blobs.get(at(path))?.data.toString('utf8') ?? '')]));
  const materials = catFile(root, Object.values(out).flatMap(e => (e.frozenScopePath ? [at(e.frozenScopePath)] : [])));
  for (const e of Object.values(out)) {
    if (e.stories) continue;
    const obj = e.frozenScopePath ? materials.get(at(e.frozenScopePath)) : null;
    Object.assign(e, obj?.type === 'blob' ? frozenSections(obj.data.toString('utf8'))
      : { stories: [], scopeUnread: e.frozenScopePath ? `selected material ${e.frozenScopePath} not found` : 'no frozen-scope material selected' });
  }
  return out;
}

if (isMain(import.meta.url)) {
  runAction(() => history(process.cwd()));
}
