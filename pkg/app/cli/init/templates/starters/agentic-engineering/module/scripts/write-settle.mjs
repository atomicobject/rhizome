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
// never read. Each row cites the effort's recorded pull requests, else those
// its Actual Delivered names, else the pull request of the commit that closed
// it ("closed in"), else says the pull request is unknown; the commit that
// added the effort is reported as `landed` only, since an effort often lands
// planned and is delivered later. A whole-corpus run lists the first
// LIMIT rows and edits beside `counts`; `full`, `stories`, or `effort` lists
// every one. The plan always covers every edit.
import { history } from './history.mjs';
import { Plan, list, run, setStoryStatus, storyIndex, storyKey } from './write-lib.mjs';

const UNSETTLED = new Set(['draft', 'ready']);
const LIMIT = 20;

run((input) => {
  const plan = new Plan(process.cwd(), input);
  const landed = landedEfforts(plan.root);
  if (!landed.read) {
    plan.refused.push(`landing evidence not read (${landed.reason}); settle needs the default branch to know what shipped`);
    return plan.finish(input, { read: { git: false, reason: landed.reason } });
  }
  // An id, a path, or a `[[wikilink|alias]]` to either, as effort-close accepts.
  const want = String(input.effort ?? '').trim().replace(/^\[\[|\]\]$/g, '').split('|')[0].trim().replace(/^\.\//, '');
  const efforts = want ? landed.efforts.filter((e) => [e.id, e.path, e.path.replace(/\.(md|html)$/, '')].includes(want)) : landed.efforts;
  if (want && !efforts.length) {
    plan.refused.push(`no effort on ${landed.branch} matches ${want}`);
    return plan.finish(input);
  }
  const stories = storyIndex(plan);
  const onlyStories = new Set(list(input.stories).map(storyKey));

  /** @type {Map<string, { story: string, spec: string, status: string, evidence: 'link' | 'text', efforts: { id?: string, path: string, pullRequests: string[], prSource: string, landed?: string, closed?: string }[] }>} */
  const rows = new Map();
  for (const effort of efforts) {
    if (effort.status !== 'complete') continue;
    const name = effort.id ?? effort.path;
    if (effort.scopeUnread) plan.notes.push(`${name}: frozen scope not read (${effort.scopeUnread})`);
    for (const range of effort.scopeRanges ?? []) plan.notes.push(`${name} names a story range, whose stories are not read: "${range}"; list them to settle them`);
    const { pullRequests, prSource } = deliveryPullRequests(effort);
    for (const id of effort.stories) {
      const story = stories.get(id);
      if (!story || !UNSETTLED.has(String(story.status)) || (onlyStories.size && !onlyStories.has(id))) continue;
      const evidence = effort.textStories?.includes(id) ? 'text' : 'link';
      const row = rows.get(id) ?? { story: id, spec: story.spec, status: String(story.status), evidence, efforts: [] };
      if (evidence === 'link') row.evidence = 'link';
      row.efforts.push({ id: effort.id ?? undefined, path: effort.path, pullRequests, prSource,
        ...(effort.landing ? { landed: effort.landing.sha.slice(0, 12) } : {}), ...(effort.closure ? { closed: effort.closure.sha.slice(0, 12) } : {}) });
      rows.set(id, row);
    }
  }
  for (const id of onlyStories) if (!rows.has(id)) plan.notes.push(`${id} is not delivered-not-settled; nothing to do`);

  const textOnly = [];
  for (const row of rows.values()) {
    // A plain-text id is not a link the graph checks, so it is flipped only when named.
    if (row.evidence === 'text' && !onlyStories.has(row.story)) { textOnly.push(row.story); continue; }
    const by = row.efforts.map((e) => `${e.id ?? e.path} ${e.prSource === 'closure' ? `(closed in ${e.pullRequests[0]})` : e.pullRequests.length ? e.pullRequests.join(' ') : '(pull request unknown)'}`).join('; ');
    setStoryStatus(plan, stories.get(row.story), 'satisfied', `delivered by ${by}`);
  }
  if (textOnly.length) plan.notes.push(`${textOnly.length} ${textOnly.length === 1 ? 'story is' : 'stories are'} frozen only as plain-text ids and not flipped; name them in stories to settle them: ${textOnly.join(', ')}`);
  const all = [...rows.values()];
  const limit = input.full === true || String(input.full) === 'true' || want || onlyStories.size ? Infinity : LIMIT;
  /** @type {Record<string, number>} */
  const bySpec = {};
  for (const row of all) bySpec[row.spec] = (bySpec[row.spec] ?? 0) + 1;
  const counts = { stories: all.length, link: all.length - all.filter((r) => r.evidence === 'text').length, text: all.filter((r) => r.evidence === 'text').length, edits: plan.edits.length, bySpec };
  if (all.length > limit || plan.edits.length > limit) plan.notes.push(`showing ${Math.min(limit, all.length)} of ${all.length} stories and ${Math.min(limit, plan.edits.length)} of ${plan.edits.length} edits; pass full: true, stories, or effort to list them all (the plan covers every edit)`);
  plan.finish(input, { read: { git: true, defaultBranch: landed.branch }, counts, stories: all.slice(0, limit) }, limit);
});

/** Every effort record committed on the default branch, as `history` reads it, with the commits that landed and closed it. */
function landedEfforts(root) {
  const h = history(root);
  if (!h.read.git) return { read: false, reason: h.read.reason };
  return { read: true, branch: h.defaultBranch, efforts: Object.entries(h.onDefault).map(([path, e]) => ({ path, ...e, landing: h.efforts[path] ?? null, closure: h.closures[path] ?? null })) };
}

/** The pull requests that delivered an effort, and where that came from; never the commit that only added it. */
export function deliveryPullRequests(effort) {
  const number = (v) => (/^#?\d+$/.test(String(v).trim()) ? `#${String(v).trim().replace(/^#/, '')}` : String(v));
  if (effort.pullRequests?.length) return { pullRequests: effort.pullRequests.map(number), prSource: 'recorded' };
  if (effort.deliveredPullRequests?.length) return { pullRequests: effort.deliveredPullRequests, prSource: 'actual-delivered' };
  if (effort.closure?.pr) return { pullRequests: [`#${effort.closure.pr}`], prSource: 'closure' };
  return { pullRequests: [], prSource: 'unknown' };
}
