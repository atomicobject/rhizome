// history: when each effort note landed on the default branch (commit, date, and the pull request
// number a squash subject's `(#N)` or a merge subject's `Merge pull request #N` carries), the
// first-parent commit that last set each effort's status to complete (`closures`), each effort record
// as it is on the default tip (`onDefault`: status, pull requests, and frozen scope, a workspace's from
// its selected material), plus release tags. Nothing is authored. A root commit, or one that touches
// more than BULK_EFFORTS effort records at once (an import or a history rewrite), says nothing about
// when those efforts landed or closed: their entries keep the commit but carry `date: null`, the commit
// date as `committed`, and a `bulk` reason. `github` is origin's GitHub repository page, when origin is
// on GitHub, so a view can link a recorded pull request number. The answer is a function of the default
// tip, the tags, replaced objects, and origin, so it is kept until one of them changes.
//
//   node .rhizome/modules/agentic-engineering/scripts/history.mjs < /dev/null

import { CACHE_VERSION, frozenSections, recordKind, snapshot, workLogClosure } from './in-flight.mjs';
import { EFFORTS_DIR, cache, catFile, defaultBranch, git, isGitRepo, isMain, runAction } from './lib/git.mjs';

const TAG_LIMIT = 50;
/** Tags that name a release: v1.2.3 or 1.2.3, without a pre-release suffix. */
const RELEASE_TAG = /^v?\d+\.\d+\.\d+$/;
/** More effort records than this in one commit make it an import, not a landing. */
export const BULK_EFFORTS = 5;

/** @param {string} root */
export function history(root) {
  if (!isGitRepo(root)) return { read: { git: false, reason: 'not a Git repository' }, defaultBranch: null, efforts: {}, closures: {}, onDefault: {}, tags: [] };
  const base = defaultBranch(root);
  if (!base) return { read: { git: false, reason: 'no default branch found' }, defaultBranch: null, efforts: {}, closures: {}, onDefault: {}, tags: [] };
  const tagLines = git(root, ['for-each-ref', '--sort=-creatordate', `--count=${TAG_LIMIT}`, '--format=%(refname:short)%09%(creatordate:iso-strict)%09%(*objectname)%(objectname)', 'refs/tags']);
  const github = githubOrigin(root);
  // Deepening a shallow clone adds history under the same tip, so its answer is never kept.
  const store = git(root, ['rev-parse', '--is-shallow-repository']).trim() === 'false' ? cache(root, 'history') : null;
  const key = JSON.stringify([CACHE_VERSION, base.name, base.tip, github, tagLines, git(root, ['for-each-ref', 'refs/replace'])]);
  if (store?.data.key === key) return store.data.answer;
  // `-m` with `--first-parent` diffs a merge against its first parent on every Git version.
  const log = extra => git(root, ['-c', 'core.quotepath=false', 'log', '--first-parent', '-m', '--no-renames', '--name-only', ...extra, '--format=%x00%H%x09%P%x09%cI%x09%s', base.tip, '--', EFFORTS_DIR]);
  // Newest commit first, so the first one seen for a path is the one the current file descends from.
  /** @type {Record<string, { sha: string, date: string, pr: number | null, subject: string }>} */
  const efforts = newestPerEffort(log(['--diff-filter=A']), 'added');
  // The commit that last turned an effort's parsed status complete: the closure, which is not always the landing.
  // `-G` only finds candidates; re-quoting the value or editing another field on a one-line JSON entry matches it too.
  const closures = newestPerEffort(log(['-G', '^status:[[:space:]]*["\']?complete|"status":[[:space:]]*"complete"']), 'closed', commits => {
    const blobs = catFile(root, commits.flatMap(c => c.paths.flatMap(p => [`${c.sha}:${p}`, `${c.sha}^:${p}`])));
    const status = name => { const obj = blobs.get(name); return obj?.type === 'blob' ? snapshot(name.slice(name.indexOf(':') + 1), obj.data.toString('utf8')).status : null; };
    return commits.map(c => ({ ...c, paths: c.paths.filter(p => status(`${c.sha}:${p}`) === 'complete' && status(`${c.sha}^:${p}`) !== 'complete') }));
  });
  const tags = tagLines.split('\n').filter(Boolean).map(line => {
    const [name, date, sha] = line.split('\t');
    return { name, date, sha: sha.slice(0, 40), release: RELEASE_TAG.test(name) };
  });
  const onDefault = defaultEfforts(root, base.tip);
  for (const path of Object.keys(closures)) if (onDefault[path]?.status !== 'complete') delete closures[path];
  const answer = { read: { git: true, reason: null }, defaultBranch: base.name, defaultTip: base.tip, github, efforts, closures, onDefault, tags };
  store?.save({ key, answer });
  return answer;
}

/** origin's repository page (`https://github.com/owner/repo`) when origin is on GitHub, else null. */
export function githubOrigin(root) {
  let url;
  try {
    url = git(root, ['remote', 'get-url', 'origin']).trim();
  } catch {
    return null;
  }
  const m = /^(?:https:\/\/(?:[^@/]+@)?github\.com\/|git@github\.com:|ssh:\/\/git@github\.com\/)([\w.-]+)\/([\w.-]+?)(?:\.git)?\/?$/.exec(url);
  return m ? `https://github.com/${m[1]}/${m[2]}` : null;
}

/**
 * The newest commit naming each effort record in a `--name-only` log, with the pull request its subject
 * names. A root or bulk commit keeps its sha but loses its date (see the header).
 * @param {string} out @param {string} verb what the log's commits did to a record, for the bulk reason
 * @param {(commits: { sha: string, paths: string[] }[]) => any[]} [keep] drops paths a commit did not really change that way
 */
function newestPerEffort(out, verb, keep = commits => commits) {
  /** @type {{ sha: string, date: string, pr: number | null, subject: string, root: boolean, paths: string[] }[]} */
  const commits = [];
  for (const line of out.split('\n')) {
    if (line.startsWith('\0')) {
      const [sha, parents, date, ...subject] = line.slice(1).split('\t');
      const s = subject.join('\t');
      // A squash or rebase subject ends `(#N)`; a merge commit says `Merge pull request #N from …`.
      commits.push({ sha, date, pr: Number(s.match(/\(#(\d+)\)\s*$/)?.[1] ?? s.match(/^Merge pull request #(\d+)\b/)?.[1]) || null, subject: s, root: !parents.trim(), paths: [] });
    } else if (commits.length && line && recordKind(line) === 'effort') {
      commits[commits.length - 1].paths.push(line);
    }
  }
  /** @type {Record<string, { sha: string, date: string | null, pr: number | null, subject: string, committed?: string, bulk?: string }>} */
  const found = {};
  for (const { paths, root, ...c } of keep(commits)) {
    const bulk = root ? 'the root commit' : paths.length > BULK_EFFORTS ? `a commit that ${verb} ${paths.length} effort records` : null;
    for (const path of paths) if (!found[path]) found[path] = bulk ? { ...c, date: null, committed: c.date, bulk } : c;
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
  const materials = catFile(root, Object.values(out).flatMap(e => [e.frozenScopePath, e.workLogPath].filter(Boolean).map(at)));
  for (const e of Object.values(out)) {
    if (e.stories) continue;
    const obj = e.frozenScopePath ? materials.get(at(e.frozenScopePath)) : null;
    Object.assign(e, obj?.type === 'blob' ? frozenSections(obj.data.toString('utf8'))
      : { stories: [], scopeUnread: e.frozenScopePath ? `selected material ${e.frozenScopePath} not found` : 'no frozen-scope material selected' },
    workLogClosure(e, materials.get(at(e.workLogPath))));
  }
  return out;
}

if (isMain(import.meta.url)) {
  runAction(() => history(process.cwd()));
}
