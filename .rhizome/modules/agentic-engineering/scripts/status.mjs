// status: one JSON desk for an agent starting or resuming delivery work. It reads the graph (one
// code-mode call), branch state (`in-flight`), and landing history (`history`), then reports this
// branch's efforts, the cross-branch picture (open pull requests and a count of stale refs), what needs
// the current user, owed and drift counts, setup gaps in the team's quality-gates policy, and a suggested
// skill route. Every source that was not read says why.
//
//   node .rhizome/modules/agentic-engineering/scripts/status.mjs < /dev/null

import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { ACTION_ITEMS_QUERY, ACTION_ITEMS_ROOTS, PORTFOLIO_QUERY, PORTFOLIO_ROOTS, buildContext, driftGrid, effortPosition, gateTrack, needsYou, normalizePortfolio, owedChecks, staleCopy, upkeep } from '../views/delivery/lib/model.mjs';
import { history } from './history.mjs';
import { inFlight } from './in-flight.mjs';
import { git, graphRead, isGitRepo, isMain, runAction } from './lib/git.mjs';

/** Team policy files whose bracketed placeholders are setup gaps until the team fills them in. */
const POLICY_FILES = {
  'docs/engineering/quality-gates.md': 'quality-gate commands are not recorded',
  'docs/engineering/review-and-approval.md': 'the review stack, authorization phrases, and owed-check kinds are not recorded',
};
/** Needs-you signals that come from the graph rather than Git or pull requests. */
const GRAPH_SIGNALS = new Set(['decision', 'owed', 'landed-open', 'settle']);

/**
 * Read every plane once and build the model context. `fallback` gives graph-shaped data read from the
 * files, used only when the graph was not read.
 * @param {string} root @param {{ refresh?: boolean, now?: string, fallback?: () => any }} [opts]
 */
export async function loadContext(root, opts = {}) {
  const graphP = graphRead(root, PORTFOLIO_QUERY, [ACTION_ITEMS_QUERY]);
  const live = await inFlight(root, { refresh: opts.refresh });
  const hist = history(root);
  const graph = await graphP;
  // Owed checks come from the optional action-items add-on; their failure leaves the portfolio intact.
  const [owed] = graph.extra;
  const owedReason = owed.reason && `owed checks not read (${owed.reason})${/cannot query field/i.test(owed.reason) ? '; the action-items add-on may be off' : ''}`;
  const partial = [...PORTFOLIO_ROOTS.filter(r => graph.typedRoots[r]?.hasMore), ...ACTION_ITEMS_ROOTS.filter(r => owed.typedRoots[r]?.hasMore)];
  const data = graph.data && owed.data ? { ...graph.data, ...owed.data } : graph.data;
  const ctx = buildContext(normalizePortfolio(data ?? opts.fallback?.()), live, hist, { now: opts.now, owedReason });
  const read = {
    graph: !graph.reason, graphReason: graph.reason ?? (partial.length ? `more than 5000 rows in ${partial.join(', ')}; totals are partial` : graph.incomplete),
    owed: !graph.reason && ctx.reads.owed, owedReason: graph.reason ?? ctx.reads.owedReason ?? owed.incomplete,
    git: ctx.reads.git, gh: ctx.reads.gh, liveReason: ctx.reads.liveReason, historyReason: ctx.reads.historyReason,
  };
  return { ctx, user: graph.user, read };
}

/** Bracketed placeholders the team has not filled in yet, in each policy file. */
export function setupGaps(root) {
  return Object.entries(POLICY_FILES).flatMap(([file, unset]) => {
    let text;
    try {
      text = readFileSync(join(root, file), 'utf8');
    } catch {
      return [{ file, line: null, text: `missing; ${unset}` }];
    }
    return text.split('\n').flatMap((line, i) => [...line.matchAll(/`(\[[^\]`]+\])`/g)].map(m => ({ file, line: i + 1, text: m[1] })));
  });
}

/** The checked-out branch and commit; head is null on an unborn branch (a repository with no commits). */
function currentBranch(root) {
  if (!isGitRepo(root)) return null;
  let head = null;
  try {
    head = git(root, ['rev-parse', '--verify', '--quiet', 'HEAD']).trim() || null;
  } catch {}
  try {
    return { name: git(root, ['symbolic-ref', '--quiet', '--short', 'HEAD']).trim(), head };
  } catch {
    return head ? { name: `detached@${head.slice(0, 8)}`, head } : null;
  }
}

const marks = gates => Object.fromEntries(gates.map(g => [g.key, g.state === 'filled' ? true : g.state === 'hollow' ? false : null]));

/** The route an agent should take next on this branch, else the first thing waiting on the user. */
function suggestRoute(changed, waiting, gaps, read) {
  // An archived effort is history: it neither asks for work nor authorizes any.
  const branchEfforts = changed.filter(e => e.branchStatus !== 'archived');
  // This branch's own new effort first, then one still open, before an older effort it touched.
  const order = e => (e.change === 'added' ? 0 : 2) + (e.branchStatus === 'complete' ? 1 : 0);
  for (const e of [...branchEfforts].sort((a, b) => order(a) - order(b))) {
    const done = e.branchStatus === 'complete';
    if (e.pr && !done) return { route: 'close', reason: `${e.path} has PR #${e.pr.number} open but is ${e.branchStatus || 'unset'} on this branch.` };
    if (e.pr) return { route: 'review', reason: `${e.path} is closed on this branch; PR #${e.pr.number} is open${e.pr.headTip ? ` at ${e.pr.headTip.slice(0, 8)}, not this checkout's commit, so its checks and review do not cover this work` : ''}.` };
    if (done) return { route: 'review', reason: `${e.path} is closed on this branch with no open pull request.` };
    if (!e.gates.approval) return { route: 'plan', reason: `${e.path} has no affirmative plan approval on this branch; read its Plan Approval section before implementing.` };
    return { route: 'implement', reason: `${e.path} is ${e.branchStatus || 'unset'} with an approved plan.` };
  }
  const first = waiting.rows[0];
  if (first) return { route: first.request.route, reason: `${first.title}: ${first.reason}`, request: first.request.text };
  if (!read.graph) {
    return { route: null, reason: `No effort changes on this branch. What is waiting is unknown: the graph was not read (${read.graphReason}). Run rzm index and then status again, or classify the request.` };
  }
  return {
    route: null,
    reason: `No effort changes on this branch and nothing waiting${gaps.length ? `; ${gaps.length} setup ${gaps.length === 1 ? 'gap' : 'gaps'} in ${[...new Set(gaps.map(g => g.file))].join(' and ')}` : ''}. Classify the request.`,
  };
}

/** @param {string} root @param {{ refresh?: boolean, now?: string }} [opts] */
export async function status(root, opts = {}) {
  const { ctx, user, read } = await loadContext(root, opts);
  const branch = currentBranch(root);
  const isDefault = branch?.name === ctx.defaultBranch;
  // A pull request and the local branch it came from share a name and may sit at different commits.
  // This checkout's records are the ref at HEAD only (none when HEAD changes no record); its branch's
  // pull request is attached separately, never read in place of the checkout.
  const named = (ctx.live?.refs ?? []).filter(r => r.name === branch?.name);
  const local = named.find(r => r.tip === branch?.head) ?? null;
  const remote = named.find(r => r.pr);
  // headTip marks a pull request read at another commit, so its checks and review are not this checkout's.
  const pr = local?.pr ?? (remote ? { ...remote.pr, headTip: remote.tip } : null);
  const here = local && pr && !local.pr ? { ...local, pr } : local;
  // A stale copy of an effort the default branch closed is not work on this branch, as the positions read it.
  const branchEfforts = (here?.efforts ?? []).filter(s => {
    const effort = ctx.effortsByPath.get(s.path);
    return !(here && effort && staleCopy(effort, ctx, { ref: here, snapshot: s }));
  }).map(s => {
    const effort = ctx.effortsByPath.get(s.path);
    // This branch's copy, not the open-PR-or-newest one another branch may hold.
    const entry = here ? { ref: here, snapshot: s } : null;
    const gates = effort ? gateTrack(effort, ctx, entry) : [];
    return {
      id: s.id, name: s.name, path: s.path, change: s.change, branchStatus: s.status, defaultStatus: s.change === 'added' ? null : s.defaultStatus ?? effort?.status ?? null,
      position: effort ? effortPosition(effort, ctx, entry) : null, pr: here?.pr ?? null, stories: s.stories, closure: s.closure, openActionItems: s.openActionItems,
      gates: marks(gates),
    };
  });
  // A ref can resolve to a note that is not a Person: found, with an errorCode.
  const who = user?.found && !user.errorCode ? { name: user.title, path: user.path } : null;
  const waiting = needsYou(ctx, { user: who?.path ?? null });
  const positions = {};
  for (const p of ctx.positions.values()) positions[p.key] = (positions[p.key] ?? 0) + 1;
  const grid = driftGrid(ctx);
  const upkeepRows = upkeep(ctx);
  const gaps = setupGaps(root);
  const signals = waiting.checkedSignals.map(s => (read.graph || !GRAPH_SIGNALS.has(s.signal) ? s : { ...s, read: false, reason: read.graphReason }));
  const elsewhere = ctx.efforts.filter(e => ['in-review', 'on-branch'].includes(ctx.positions.get(e.path)?.key ?? '') && !branchEfforts.some(b => b.path === e.path))
    .map(e => ({ id: e.id, name: e.name, path: e.path, position: ctx.positions.get(e.path) }));
  return {
    read,
    user: who ? { ...who, filtered: true } : { name: null, path: null, filtered: false, reason: user?.error ?? 'current user not read' },
    branch: branch && { name: branch.name, head: branch.head, isDefault, defaultBranch: ctx.defaultBranch, pr, efforts: branchEfforts, specs: (here?.specs ?? []).map(s => ({ id: s.id, title: s.title, path: s.path, change: s.change, specStatus: s.specStatus })) },
    elsewhere,
    // Open pull requests with record changes, including heads that were not fetched and so not read.
    inFlight: ctx.live?.read?.git ? {
      refs: ctx.live.refs.length, staleRefs: ctx.live.staleCount ?? 0,
      pullRequests: ctx.live.refs.filter(r => r.pr).map(r => ({ number: r.pr.number, url: r.pr.url, ref: r.name, efforts: r.efforts.map(e => e.path), ...(r.unread ? { unread: r.unread } : {}) })),
    } : null,
    // Counts read from the graph are null, not zero, when it was not read.
    counts: read.graph ? {
      efforts: ctx.efforts.length, positions,
      // Owed on landed work, as Home and Work count them.
      owed: read.owed ? owedChecks(ctx).length : null,
      drift: Object.fromEntries(grid.drift.map(([r, c]) => [`${r}→${c}`, grid.cells[r][c].length])),
      upkeep: { drift: upkeepRows.drift.length, unclosed: upkeepRows.unclosed.length, recordGaps: upkeepRows.recordGaps.length },
    } : { efforts: null, positions: null, owed: null, drift: null, upkeep: null },
    needsYou: {
      rows: waiting.rows.map(r => ({ signal: r.signal, title: r.title, reason: r.reason, target: r.target, request: r.request })), hidden: waiting.hidden,
      counts: Object.fromEntries(signals.map(s => [s.signal, s.read ? s.count : null])),
      unread: signals.filter(s => !s.read).map(s => ({ signal: s.signal, reason: s.reason })),
    },
    setupGaps: gaps,
    suggested: suggestRoute(branchEfforts, waiting, gaps, read),
  };
}

if (isMain(import.meta.url)) {
  runAction(input => status(process.cwd(), { refresh: Boolean(input.refresh) }));
}
