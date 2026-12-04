// @ts-check
// settle: find stories that are delivered but not settled (frozen into a
// complete effort that has landed on the default branch, while the story is
// still draft or ready) and, with dry-run false, flip them to satisfied.
// Optional `stories` and `effort` inputs narrow the set.
import { Plan, ROOTS, fmValue, frontmatterRange, frozenStories, git, list, markdownFiles, note, resolveNote, run, setStoryStatus, splitLines, storyIndex, storyKey } from './write-lib.mjs';

const UNSETTLED = new Set(['draft', 'ready']);

run((input) => {
  const plan = new Plan(process.cwd(), input);
  const stories = storyIndex(plan);
  const landed = landedEfforts(plan.root);
  const onlyStories = new Set(list(input.stories).map(storyKey));
  let onlyEffort = null;
  if (input.effort) {
    onlyEffort = resolveNote(plan, input.effort, [ROOTS.efforts]);
    if (!onlyEffort) { plan.refused.push(`no effort found for ${input.effort}`); return plan.finish(input); }
  }

  /** @type {Map<string, { story: string, spec: string, status: string, efforts: { id?: string, path: string, pullRequests: string[], landed?: string }[] }>} */
  const rows = new Map();
  for (const path of markdownFiles(plan.root, ROOTS.efforts)) {
    if (onlyEffort && onlyEffort.path !== path) continue;
    const effort = note(plan, path);
    if (effort.type !== 'EffortNote' || fmValue(effort.lines, 'status') !== 'complete') continue;
    const landing = landed.read ? landed.efforts.get(path) : { sha: undefined, pr: undefined };
    if (!landing) continue;
    const prs = fmValue(effort.lines, 'pull-requests');
    const pullRequests = Array.isArray(prs) ? prs : prs ? [prs] : landing.pr ? [landing.pr] : [];
    for (const id of frozenStories(effort.lines, stories)) {
      const story = stories.get(id);
      if (!story || !UNSETTLED.has(String(story.status)) || (onlyStories.size && !onlyStories.has(id))) continue;
      const row = rows.get(id) ?? { story: id, spec: story.spec, status: String(story.status), efforts: [] };
      row.efforts.push({ id: effort.id, path, pullRequests, ...(landing.sha ? { landed: landing.sha } : {}) });
      rows.set(id, row);
    }
  }
  for (const id of onlyStories) if (!rows.has(id)) plan.notes.push(`${id} is not delivered-not-settled; nothing to do`);

  for (const row of rows.values()) {
    const by = row.efforts.map((e) => [e.id ?? e.path, ...e.pullRequests].join(' ')).join('; ');
    setStoryStatus(plan, stories.get(row.story), 'satisfied', `delivered by ${by}`);
  }
  plan.finish(input, { read: landed.read ? { git: true, defaultBranch: landed.branch } : { git: false, reason: landed.reason }, stories: [...rows.values()] });
});

/**
 * Efforts whose file is complete on the default branch, with the commit that
 * added the file and its `(#N)` pull request when the subject names one.
 */
function landedEfforts(root) {
  const branch = defaultBranch(root);
  if (!branch) {
    return { read: false, reason: 'no default branch found (not a git repository, or no origin/HEAD, main, or master); treating complete efforts in this checkout as landed' };
  }
  const paths = (git(root, ['ls-tree', '-r', '--name-only', branch, '--', ROOTS.efforts]) ?? '').split('\n').filter((p) => p.endsWith('.md'));
  const efforts = new Map();
  if (!paths.length) return { read: true, branch, efforts };
  // One cat-file process reads every effort at the branch; sizes are bytes.
  const batch = git(root, ['cat-file', '--batch'], paths.map((p) => `${branch}:${p}`).join('\n') + '\n', 'buffer') ?? Buffer.alloc(0);
  let offset = 0;
  for (const path of paths) {
    const newline = batch.indexOf(10, offset);
    if (newline < 0) break;
    const size = Number(batch.subarray(offset, newline).toString('utf8').split(' ')[2]);
    offset = newline + 1;
    if (!Number.isFinite(size)) continue;
    const lines = splitLines(batch.subarray(offset, offset + size).toString('utf8'));
    offset += size + 1;
    if (frontmatterRange(lines) && fmValue(lines, 'status') === 'complete') efforts.set(path, {});
  }
  const log = git(root, ['log', branch, '--diff-filter=A', '--format=%x1e%H%x1f%s', '--name-only', '--', ROOTS.efforts]) ?? '';
  for (const record of log.split('\x1e').slice(1)) {
    const [head, ...files] = record.split('\n');
    const [sha, subject] = head.split('\x1f');
    const pr = subject?.match(/\(#(\d+)\)\s*$/)?.[1];
    for (const file of files.map((f) => f.trim()).filter(Boolean)) {
      const entry = efforts.get(file);
      if (entry && !entry.sha) Object.assign(entry, { sha: sha.slice(0, 12), ...(pr ? { pr: `#${pr}` } : {}) });
    }
  }
  return { read: true, branch, efforts };
}

function defaultBranch(root) {
  const remote = git(root, ['symbolic-ref', '--quiet', '--short', 'refs/remotes/origin/HEAD'])?.trim();
  if (remote) return remote;
  for (const name of ['main', 'master']) if (git(root, ['rev-parse', '--verify', '--quiet', `refs/heads/${name}`]) !== null) return name;
  return null;
}
