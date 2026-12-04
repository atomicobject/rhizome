// show: one file under docs/ as it is at a Git ref, for records that exist only on a branch and so are
// not indexed. Accepts the `detached@<sha>` names in-flight gives detached worktrees. Refuses paths
// outside docs/ and refs that do not name a commit.
//
//   echo '{"ref": "feature/x", "path": "docs/efforts/2026-01-01-10-00-x.md"}' | node .rhizome/modules/agentic-engineering/scripts/show.mjs

import { posix } from 'node:path';
import { pathToFileURL } from 'node:url';
import { Refused, catFile, git, isGitRepo, runAction } from './lib/git.mjs';

const MAX_BYTES = 512 * 1024;

/** @param {string} root @param {{ ref?: string, path?: string }} input */
export function show(root, input) {
  const ref = String(input.ref ?? '').trim();
  const raw = String(input.path ?? '').trim();
  const path = posix.normalize(raw.replace(/\\/g, '/'));
  if (!ref || !raw) throw new Refused('give both ref and path');
  if (ref.startsWith('-')) throw new Refused(`not a ref: ${ref}`);
  if (path !== raw || !path.startsWith('docs/') || path.split('/').includes('..') || /[\0-\x1f]/.test(path)) throw new Refused(`only paths under docs/ can be read: ${raw}`);
  if (!isGitRepo(root)) throw new Refused('not a Git repository');
  // A pull-request branch may exist only as origin's copy.
  const resolve = name => {
    try {
      return git(root, ['rev-parse', '--verify', '--quiet', '--end-of-options', `${name}^{commit}`]).trim();
    } catch {
      return null;
    }
  };
  const sha = resolve(ref.replace(/^detached@(?=[0-9a-f]{7,40}$)/, '')) ?? resolve(`refs/remotes/origin/${ref}`);
  if (!sha) throw new Refused(`no commit named ${ref}`);
  const obj = catFile(root, [`${sha}:${path}`]).get(`${sha}:${path}`);
  if (!obj || obj.type !== 'blob') throw new Refused(`${path} does not exist at ${ref}`);
  const truncated = obj.data.length > MAX_BYTES;
  return { ref, sha, path, blob: obj.sha, truncated, text: obj.data.subarray(0, MAX_BYTES).toString('utf8') };
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? '').href) {
  runAction(input => show(process.cwd(), input));
}
