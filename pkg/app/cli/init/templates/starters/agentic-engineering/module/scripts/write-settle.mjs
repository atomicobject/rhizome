// @ts-check
// settle: find stories that are delivered but not settled (frozen into an
// effort that is complete on the default branch, while the story is still
// draft or ready) and, with dry-run false, flip them to satisfied. Frozen
// scope, status, and pull requests come from the files committed on the
// default branch, read with the shared model's extractors, so unmerged edits
// never count; the working copy's specs are only the edit target. Without Git
// there is no landing evidence and settle refuses. Optional `stories` and
// `effort` inputs narrow the set. A story frozen only as a plain-text id (no
// link) is listed with `evidence: "text"` but flipped only when `stories`
// names it; a frozen story range or an ambiguous frozen section is noted,
// never read.
import { history } from './history.mjs';
import { frozenSections, recordKind, snapshot } from './in-flight.mjs';
import { EFFORTS_DIR, catFile, defaultBranch, git, isGitRepo } from './lib/git.mjs';
import { Plan, list, run, setStoryStatus, storyIndex, storyKey } from './write-lib.mjs';

const UNSETTLED = new Set(['draft', 'ready']);

run((input) => {
  const plan = new Plan(process.cwd(), input);
  const landed = landedEfforts(plan.root);
  if (!landed.read) {
    plan.refused.push(`landing evidence not read (${landed.reason}); settle needs the default branch to know what shipped`);
    return plan.finish(input, { read: { git: false, reason: landed.reason } });
  }
  const want = String(input.effort ?? '').trim().replace(/^\.\//, '');
  const efforts = want ? landed.efforts.filter((e) => [e.id, e.path, e.path.replace(/\.(md|html)$/, '')].includes(want)) : landed.efforts;
  if (want && !efforts.length) {
    plan.refused.push(`no effort on ${landed.branch} matches ${want}`);
    return plan.finish(input);
  }
  const stories = storyIndex(plan);
  const onlyStories = new Set(list(input.stories).map(storyKey));

  /** @type {Map<string, { story: string, spec: string, status: string, evidence: 'link' | 'text', efforts: { id?: string, path: string, pullRequests: string[], landed?: string }[] }>} */
  const rows = new Map();
  for (const effort of efforts) {
    if (effort.status !== 'complete') continue;
    const name = effort.id ?? effort.path;
    if (effort.scopeUnread) plan.notes.push(`${name}: frozen scope not read (${effort.scopeUnread})`);
    for (const range of effort.scopeRanges ?? []) plan.notes.push(`${name} names a story range, whose stories are not read: "${range}"; list them to settle them`);
    const pullRequests = effort.pullRequests.length ? effort.pullRequests : effort.landing?.pr ? [`#${effort.landing.pr}`] : [];
    for (const id of effort.stories) {
      const story = stories.get(id);
      if (!story || !UNSETTLED.has(String(story.status)) || (onlyStories.size && !onlyStories.has(id))) continue;
      const evidence = effort.textStories?.includes(id) ? 'text' : 'link';
      const row = rows.get(id) ?? { story: id, spec: story.spec, status: String(story.status), evidence, efforts: [] };
      if (evidence === 'link') row.evidence = 'link';
      row.efforts.push({ id: effort.id ?? undefined, path: effort.path, pullRequests, ...(effort.landing ? { landed: effort.landing.sha.slice(0, 12) } : {}) });
      rows.set(id, row);
    }
  }
  for (const id of onlyStories) if (!rows.has(id)) plan.notes.push(`${id} is not delivered-not-settled; nothing to do`);

  const textOnly = [];
  for (const row of rows.values()) {
    // A plain-text id is not a link the graph checks, so it is flipped only when named.
    if (row.evidence === 'text' && !onlyStories.has(row.story)) { textOnly.push(row.story); continue; }
    const by = row.efforts.map((e) => [e.id ?? e.path, ...e.pullRequests].join(' ')).join('; ');
    setStoryStatus(plan, stories.get(row.story), 'satisfied', `delivered by ${by}`);
  }
  if (textOnly.length) plan.notes.push(`${textOnly.length} ${textOnly.length === 1 ? 'story is' : 'stories are'} frozen only as plain-text ids and not flipped; name them in stories to settle them: ${textOnly.join(', ')}`);
  plan.finish(input, { read: { git: true, defaultBranch: landed.branch }, stories: [...rows.values()] });
});

/**
 * Every effort record committed on the default branch, parsed as `in-flight` parses a branch: status,
 * pull requests, and frozen story ids (from the selected frozen-scope material for a workspace), with the
 * commit that landed it from `history`.
 */
function landedEfforts(root) {
  if (!isGitRepo(root)) return { read: false, reason: 'not a Git repository' };
  const base = defaultBranch(root);
  if (!base) return { read: false, reason: 'no default branch found' };
  const landings = history(root).efforts;
  const paths = git(root, ['-c', 'core.quotepath=false', 'ls-tree', '-r', '--name-only', base.tip, '--', EFFORTS_DIR])
    .split('\n').filter((p) => recordKind(p) === 'effort');
  const at = (p) => `${base.tip}:${p}`;
  const blobs = catFile(root, paths.map(at));
  const efforts = paths.map((path) => ({ path, ...snapshot(path, blobs.get(at(path))?.data.toString('utf8') ?? ''), landing: landings[path] ?? null }));
  const materials = catFile(root, efforts.flatMap((e) => (e.frozenScopePath ? [at(e.frozenScopePath)] : [])));
  for (const e of efforts) {
    if (e.stories) continue;
    const text = e.frozenScopePath ? materials.get(at(e.frozenScopePath))?.data.toString('utf8') : null;
    Object.assign(e, text ? frozenSections(text) : { stories: [], scopeUnread: e.frozenScopePath ? `selected material ${e.frozenScopePath} not found` : 'no frozen-scope material selected' });
  }
  return { read: true, branch: base.name, efforts };
}
