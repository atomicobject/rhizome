// drift: where the authored record disagrees with what Git, pull requests, and the graph show. With an
// `effort` input (id or path) it compares one effort and its frozen stories; without one it covers the
// whole corpus: the story drift grid, Upkeep rows with fix requests, and authored effort status against
// derived position.
//
//   echo '{"effort": "EFF-2026-01-01-10-00"}' | node .rhizome/modules/agentic-engineering/scripts/drift.mjs

import { pathToFileURL } from 'node:url';
import { driftGrid, gateTrack, statusOnDefault, storyState, upkeep } from '../views/delivery/lib/model.mjs';
import { Refused, runAction } from './lib/git.mjs';
import { loadContext } from './status.mjs';

/** @param {string} root @param {{ effort?: string, refresh?: boolean, now?: string }} [opts] */
export async function drift(root, opts = {}) {
  const { ctx, read } = await loadContext(root, opts);
  const rows = upkeep(ctx);
  const name = String(opts.effort ?? '').trim();
  if (name) {
    const effort = ctx.effortsById.get(name) ?? ctx.effortsByPath.get(name);
    if (!effort) throw new Refused(`no effort with id or path ${name}${read.graph ? '' : ` (graph not read: ${read.graphReason})`}`);
    const branch = (ctx.liveByPath.get(effort.path) ?? []).map(x => ({ ref: x.ref.name, status: x.snapshot.status, change: x.snapshot.change, pr: x.ref.pr?.number ?? null }));
    const stories = [...ctx.frozenBy].filter(([, efforts]) => efforts.includes(effort)).map(([id]) => {
      const story = ctx.storiesById.get(id);
      if (!story) return { id, authored: null, derived: null, agrees: null, reason: 'Frozen into this effort but not in the graph; it may exist only on a branch (read it with show).' };
      const derived = storyState(story, ctx);
      return { id, title: story.title, authored: story.status, derived: derived.key, agrees: derived.key !== 'delivered', reason: derived.reason };
    });
    const mine = r => r.path === effort.path;
    return {
      read,
      effort: { id: effort.id, name: effort.name, path: effort.path, onDefault: effort.onDefault },
      authored: { status: statusOnDefault(effort, ctx), branch, planApprovedBy: effort.planApprovedBy, closure: effort.closure, pullRequests: effort.pullRequests },
      derived: { position: ctx.positions.get(effort.path), gates: gateTrack(effort, ctx) },
      stories,
      owed: (ctx.owedByEffort.get(effort.path) ?? []).map(a => ({ title: a.title, kind: a.kind, due: a.due, ref: a.ref })),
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
  return { read, grid: driftGrid(ctx), statusByPosition, upkeep: rows };
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? '').href) {
  runAction(input => drift(process.cwd(), { effort: input.effort, refresh: Boolean(input.refresh) }));
}
