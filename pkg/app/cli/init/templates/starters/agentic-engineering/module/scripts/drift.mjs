// drift: where the authored record disagrees with what Git, pull requests, and the graph show. With an
// `effort` input (id or path) it compares one effort and its frozen stories; without one it covers the
// whole corpus: the story drift grid, Upkeep rows with fix requests, and authored effort status against
// derived position. The whole-corpus answer gives the grid's counts, the drift cells' ids, and the first
// LIMIT Upkeep rows of each kind; `full` gives every cell and row. When the graph was not read, one effort
// and its stories are read from their files instead, and the whole-corpus parts are null, never empty.
//
//   echo '{"effort": "EFF-2026-01-01-10-00"}' | node .rhizome/modules/agentic-engineering/scripts/drift.mjs

import { driftGrid, gateTrack, sectionTexts, statusOnDefault, storyState, upkeep } from '../views/delivery/lib/model.mjs';
import { snapshot } from './in-flight.mjs';
import { Refused, isMain, runAction } from './lib/git.mjs';
import { loadContext } from './status.mjs';
import { Plan, ROOTS, fmValue, resolveNote, storyIndex } from './write-lib.mjs';

const LIMIT = 10;

/** The Markdown effort a name matches and every story, as their files have them, in the shape the graph returns. */
function fromFiles(root, name) {
  const plan = new Plan(root);
  const note = resolveNote(plan, name, [ROOTS.efforts]);
  const userStory = [...storyIndex(plan).values()].map(s => ({ id: s.id, title: s.summary, status: s.status, ref: { notePath: s.spec, typeName: 'UserStory' } }));
  if (note?.type !== 'EffortNote') return { effort: [], userStory };
  const text = plan.text(note.path);
  // Two sections with one name are ambiguous, so neither is read, as elsewhere.
  const section = heading => (([content, ...more]) => (content === undefined || more.length ? null : { content }))(sectionTexts(text, heading));
  const field = key => fmValue(note.lines, key) || null;
  return {
    effort: [{
      id: note.id ?? note.path, name: field('name'), status: field('status'), createdAt: field('created-at'), closedAt: field('closed-at'),
      planApprovedBy: field('plan-approved-by'), pullRequests: [field('pull-requests') ?? []].flat(),
      governingSpecs: snapshot(note.path, text).governingSpecs.map(id => ({ id })), ref: { notePath: note.path, typeName: note.type },
      storiesInScopeFrozen: section('Stories In Scope (Frozen)'), closureChecklist: section('Closure Checklist'), planApproval: section('Plan Approval'),
    }],
    userStory,
  };
}

/** @param {string} root @param {{ effort?: string, refresh?: boolean, full?: boolean, now?: string }} [opts] */
export async function drift(root, opts = {}) {
  const name = String(opts.effort ?? '').trim();
  let files = null;
  const fromDisk = () => (name ? (files ??= fromFiles(root, name)) : null);
  const { ctx, read } = await loadContext(root, { ...opts, fallback: fromDisk });
  if (!name && !read.graph) return { read, grid: null, statusByPosition: null, upkeep: null };
  const rows = upkeep(ctx);
  if (name) {
    // Reading every spec file is slow, so only a name the context does not have needs them.
    const onDisk = () => fromDisk()?.effort[0]?.ref.notePath;
    const effort = ctx.effortsById.get(name) ?? ctx.effortsByPath.get(name) ?? ctx.effortsByPath.get(onDisk());
    if (!effort && !read.graph) throw new Refused(`the graph was not read (${read.graphReason}), and no Markdown effort under ${ROOTS.efforts} has the id or path ${name}; run rzm index and try again`);
    if (!effort) throw new Refused(onDisk() ? `${onDisk()} is on disk but not in the graph yet; run rzm index and try again` : `no effort with id or path ${name}`);
    const branch = (ctx.liveByPath.get(effort.path) ?? []).map(x => ({ ref: x.ref.name, status: x.snapshot.status, change: x.snapshot.change, pr: x.ref.pr?.number ?? null }));
    const stories = [...ctx.frozenBy].filter(([, efforts]) => efforts.includes(effort)).map(([id]) => {
      const story = ctx.storiesById.get(id);
      if (!story) return { id, authored: null, derived: null, agrees: null, reason: `Frozen into this effort but not in ${read.graph ? 'the graph' : 'the spec files'}; it may exist only on a branch (read it with show).` };
      const derived = storyState(story, ctx);
      return { id, title: story.title, authored: story.status, derived: derived.key, agrees: derived.key !== 'delivered', reason: derived.reason };
    });
    const mine = r => r.path === effort.path;
    return {
      read: read.graph ? read : { ...read, source: 'files: the graph was not read, so this effort and its stories come from their notes' },
      effort: { id: effort.id, name: effort.name, path: effort.path, onDefault: effort.onDefault },
      authored: { status: statusOnDefault(effort, ctx), branch, planApprovedBy: effort.planApprovedBy, closure: effort.closure, pullRequests: effort.pullRequests },
      derived: { position: ctx.positions.get(effort.path), gates: gateTrack(effort, ctx) },
      stories,
      // Null, not none, when owed checks were not read.
      owed: read.owed ? (ctx.owedByEffort.get(effort.path) ?? []).map(a => ({ title: a.title, kind: a.kind, due: a.due, ref: a.ref })) : null,
      upkeep: [...rows.drift.filter(r => stories.some(s => s.id === r.key)), ...rows.unclosed.filter(mine), ...rows.recordGaps.filter(mine)],
    };
  }
  /** @type {Record<string, Record<string, number>>} */
  const statusByPosition = {};
  for (const e of ctx.efforts) {
    const s = e.onDefault ? statusOnDefault(e, ctx) || 'unset' : 'branch only';
    const p = ctx.positions.get(e.path)?.key ?? 'unknown';
    statusByPosition[s] ??= {};
    statusByPosition[s][p] = (statusByPosition[s][p] ?? 0) + 1;
  }
  const result = { read, grid: driftGrid(ctx), statusByPosition, upkeep: rows };
  return opts.full ? result : summarize(result);
}

/**
 * The whole-corpus answer without its long lists: each grid cell's count, the drift cells' ids, and the
 * first `limit` Upkeep rows of each kind beside their counts.
 * @param {{ grid: ReturnType<typeof driftGrid>, upkeep: ReturnType<typeof upkeep> } & Record<string, any>} result
 */
export function summarize({ grid, upkeep: rows, ...rest }, limit = LIMIT) {
  const { cells, ...shape } = grid;
  const counts = Object.fromEntries(Object.entries(cells).map(([r, cols]) => [r, Object.fromEntries(Object.entries(cols).map(([c, ids]) => [c, ids.length]))]));
  const lists = /** @type {const} */ (['drift', 'unclosed', 'recordGaps']);
  const cut = lists.some(k => rows[k].length > limit);
  return {
    ...rest,
    grid: { ...shape, counts, driftIds: Object.fromEntries(grid.drift.map(([r, c]) => [`${r}→${c}`, cells[r][c]])) },
    upkeep: {
      counts: Object.fromEntries(lists.map(k => [k, rows[k].length])),
      ...Object.fromEntries(lists.map(k => [k, rows[k].slice(0, limit)])),
      ...(cut ? { more: `showing the first ${limit} rows of each kind; pass full: true for every row` } : {}),
    },
  };
}

if (isMain(import.meta.url)) {
  runAction(input => drift(process.cwd(), { effort: input.effort, refresh: Boolean(input.refresh), full: Boolean(input.full) }));
}
