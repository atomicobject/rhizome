// history: when each effort note landed on the default branch (commit, date, and the pull request
// number a squash subject's `(#N)` or a merge subject's `Merge pull request #N` carries), plus release
// tags. One `git log` and one `git for-each-ref`; nothing is authored.
//
//   node .rhizome/modules/agentic-engineering/scripts/history.mjs < /dev/null

import { pathToFileURL } from 'node:url';
import { recordKind } from './in-flight.mjs';
import { EFFORTS_DIR, defaultBranch, git, isGitRepo, runAction } from './lib/git.mjs';

const TAG_LIMIT = 50;
/** Tags that name a release: v1.2.3 or 1.2.3, without a pre-release suffix. */
const RELEASE_TAG = /^v?\d+\.\d+\.\d+$/;

/** @param {string} root */
export function history(root) {
  if (!isGitRepo(root)) return { read: { git: false, reason: 'not a Git repository' }, defaultBranch: null, efforts: {}, tags: [] };
  const base = defaultBranch(root);
  if (!base) return { read: { git: false, reason: 'no default branch found' }, defaultBranch: null, efforts: {}, tags: [] };
  /** @type {Record<string, { sha: string, date: string, pr: number | null, subject: string }>} */
  const efforts = {};
  const out = git(root, ['-c', 'core.quotepath=false', 'log', '--first-parent', '--diff-filter=A', '--no-renames', '--name-only', '--format=%x00%H%x09%cI%x09%s', base.tip, '--', EFFORTS_DIR]);
  let commit = null;
  for (const line of out.split('\n')) {
    if (line.startsWith('\0')) {
      const [sha, date, ...subject] = line.slice(1).split('\t');
      const s = subject.join('\t');
      // A squash or rebase subject ends `(#N)`; a merge commit says `Merge pull request #N from …`.
      commit = { sha, date, pr: Number(s.match(/\(#(\d+)\)\s*$/)?.[1] ?? s.match(/^Merge pull request #(\d+)\b/)?.[1]) || null, subject: s };
    } else if (commit && line && recordKind(line) === 'effort' && !efforts[line]) {
      // Newest addition wins: it is the one the current file descends from.
      efforts[line] = commit;
    }
  }
  const tags = git(root, ['for-each-ref', '--sort=-creatordate', `--count=${TAG_LIMIT}`, '--format=%(refname:short)%09%(creatordate:iso-strict)%09%(*objectname)%(objectname)', 'refs/tags'])
    .split('\n').filter(Boolean).map(line => {
      const [name, date, sha] = line.split('\t');
      return { name, date, sha: sha.slice(0, 40), release: RELEASE_TAG.test(name) };
    });
  return { read: { git: true, reason: null }, defaultBranch: base.name, defaultTip: base.tip, efforts, tags };
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? '').href) {
  runAction(() => history(process.cwd()));
}
