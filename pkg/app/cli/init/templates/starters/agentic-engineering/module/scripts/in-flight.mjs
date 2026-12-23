// in-flight: efforts and specs that exist on local branches, worktrees, or open pull-request heads but
// not on the default branch. The comparison is by path and content, not ancestry, so squash and merge
// commits do not leave ghosts: a file version counts as in flight only when that exact content never
// appeared at that path on the default branch. Without an open pull request, a branch's older version of
// a file the default branch changed after the branch's last commit is counted under `stale`, not as work
// in flight; `stale` lists the newest ten unless the `stale` input asks for all of them. A pull request
// whose head commit is not fetched is reported `unread`, never read from another commit. Results for
// each tip are cached by tip and default tip. The answer itself is kept for the `last` input, so a page
// can show it while GitHub is read again.
//
//   node .rhizome/modules/agentic-engineering/scripts/in-flight.mjs < /dev/null

import { approvalStated, checklistCounts, parseFrontmatter, readFrozenScope, sectionText, sectionTexts } from '../views/delivery/lib/model.mjs';
import { EFFORTS_DIR, SPECS_DIR, cache, catFile, defaultBranch, git, isGitRepo, isMain, lastLine, parseTree, run, runAction } from './lib/git.mjs';

// Bump when parsing, the approval reading, or an answer's shape changes: parsed records are cached by blob,
// and this action's last answer and history's answer are kept whole.
export const CACHE_VERSION = 10;
const PR_LIMIT = 200;
const STALE_LIMIT = 10;
const FAILING = new Set(['FAILURE', 'ERROR', 'TIMED_OUT', 'CANCELLED', 'ACTION_REQUIRED', 'STARTUP_FAILURE']);

/** Whether a path under docs/ is an effort or spec record. */
export function recordKind(path) {
  if (path.startsWith(`${EFFORTS_DIR}/`)) {
    const rest = path.slice(EFFORTS_DIR.length + 1);
    if (/^[^/]+\.md$/.test(rest) && rest !== 'README.md') return 'effort';
    if (/^[^/]+\/[^/]+-effort\.html$/.test(rest)) return 'effort';
    return null;
  }
  if (path.startsWith(`${SPECS_DIR}/`) && path.endsWith('.md') && !path.endsWith('/README.md')) return 'spec';
  return null;
}

/** Record files under the two folders at each rev: Map<rev, Map<path, blob>>. Trees are read in batches. */
function recordFiles(root, revs) {
  const trees = new Map();
  /** @type {Map<string, Map<string, string>>} */
  const files = new Map(revs.map(r => [r, new Map()]));
  let frontier = [];
  const top = catFile(root, revs.flatMap(r => [`${r}:${EFFORTS_DIR}`, `${r}:${SPECS_DIR}`]));
  for (const rev of revs) {
    for (const dir of [EFFORTS_DIR, SPECS_DIR]) {
      const obj = top.get(`${rev}:${dir}`);
      if (obj?.type === 'tree') {
        trees.set(obj.sha, parseTree(obj.data));
        frontier.push({ rev, dir, sha: obj.sha, depth: 0 });
      }
    }
  }
  while (frontier.length) {
    const next = [];
    const need = new Set();
    for (const item of frontier) {
      for (const entry of trees.get(item.sha) ?? []) {
        const path = `${item.dir}/${entry.name}`;
        if (entry.mode === '40000') {
          // Effort workspaces sit one folder down; spec families may nest.
          if (item.dir.startsWith(EFFORTS_DIR) && item.depth >= 1) continue;
          next.push({ rev: item.rev, dir: path, sha: entry.sha, depth: item.depth + 1 });
          if (!trees.has(entry.sha)) need.add(entry.sha);
        } else if (recordKind(path)) {
          files.get(item.rev)?.set(path, entry.sha);
        }
      }
    }
    for (const [sha, obj] of catFile(root, [...need])) if (obj) trees.set(sha, parseTree(obj.data));
    frontier = next;
  }
  return files;
}

const landedKey = (path, blob) => `${path}\0${blob}`;

/** Each `:old new status\tpath` line of a `git log --raw` output, with the date of the commit block it is in. */
function rawLines(out, each) {
  let date = '';
  for (const line of out.split('\n')) {
    if (line.startsWith('\0')) {
      date = line.slice(1);
      continue;
    }
    const m = line.match(/^:\d+ \d+ ([0-9a-f]+) ([0-9a-f]+) \w+\t(.+)$/);
    if (m) each(m[3], [m[1], m[2]], date);
  }
}

/**
 * Every (path, blob) pair that appeared under the record folders in the default branch's history,
 * merge results included, and the date each path was last changed there. That date comes from
 * first-parent diffs only: a merge's diff against the branch it brought in lists files the default
 * branch changed, not files the merge changed. Cached by the default tip.
 */
function landedHistory(root, base, store) {
  if (store.landed?.tip === base.tip) return { blobs: new Set(store.landed.blobs), touched: new Map(Object.entries(store.landed.touched ?? {})) };
  const log = extra => git(root, ['-c', 'core.quotepath=false', 'log', ...extra, '-m', '--raw', '--root', '--no-abbrev', '--no-renames', '--format=%x00%cI', base.tip, '--', EFFORTS_DIR, SPECS_DIR]);
  const blobs = new Set();
  rawLines(log([]), (path, pair) => {
    for (const b of pair) if (!/^0+$/.test(b)) blobs.add(landedKey(path, b));
  });
  const touched = new Map();
  rawLines(log(['--first-parent']), (path, _, date) => {
    if (!touched.has(path)) touched.set(path, date);
  });
  return { blobs, touched };
}

/** Parse one record file's content into the summary the model reads. */
export function snapshot(path, text) {
  if (recordKind(path) === 'spec') {
    const fm = parseFrontmatter(text);
    return { id: fm.id ?? null, title: fm.title ?? text.match(/^# (.+)$/m)?.[1]?.trim() ?? null, specStatus: fm['spec-status'] ?? null };
  }
  const list = v => (Array.isArray(v) ? v : v ? [v] : []);
  const html = path.endsWith('.html');
  let fm;
  if (html) {
    const json = text.match(/<script[^>]*id=["']rhizome-metadata["'][^>]*>([\s\S]*?)<\/script>/)?.[1];
    try {
      fm = json ? JSON.parse(json) : {};
    } catch {
      fm = {};
    }
  } else {
    fm = parseFrontmatter(text);
  }
  const base = {
    id: fm.id ?? null, name: fm.name ?? null, status: fm.status ?? null, createdAt: fm['created-at'] ?? null,
    planApprovedBy: fm['plan-approved-by'] || null, governingSpecs: list(fm['governing-specs']).map(specRef), pullRequests: list(fm['pull-requests']).map(String),
  };
  // A workspace keeps its frozen scope and its closure checklist in the materials its entry selects, which this file does not contain.
  if (html) return { ...base, stories: null, closure: null, openActionItems: null, frozenScopePath: linkPath(fm['frozen-scope']), workLogPath: linkPath(fm['work-log']) };
  return { ...base, ...frozenSections(text), openActionItems: (text.match(/^\s*[-*] \[ \].*#action-item/gm) ?? []).length };
}

/**
 * The frozen sections of an effort note or a workspace's selected material: story ids (and which are
 * plain-text ids), story ranges, plan approval, the closure checklist, and the pull requests Actual
 * Delivered names. Two frozen story sections are ambiguous, so neither is read and `scopeUnread` says why.
 */
export function frozenSections(text) {
  const sections = sectionTexts(text, 'Stories In Scope (Frozen)');
  const scope = sections.length > 1 ? null : readFrozenScope(sections[0]);
  const closure = sectionText(text, 'Closure Checklist');
  return {
    stories: scope ? scope.stories.map(s => s.id) : [],
    textStories: scope ? scope.stories.filter(s => s.evidence === 'text').map(s => s.id) : [],
    scopeRanges: scope?.ranges ?? [],
    ...(scope ? {} : { scopeUnread: `${sections.length} Stories In Scope (Frozen) sections; neither is read` }),
    planApprovalSection: approvalStated(sectionText(text, 'Plan Approval')),
    closure: closure === null ? null : checklistCounts(closure),
    deliveredPullRequests: [...new Set([...String(sectionText(text, 'Actual Delivered') ?? '').matchAll(/(?:\/pull\/|(?<![\w/&#])#)(\d+)\b/g)].map(m => `#${m[1]}`))],
  };
}

/** `{ closure }` from the work-log blob a workspace entry selects, or `{}` when it selects none, so its frozen scope's checklist stands. */
export function workLogClosure(entry, obj) {
  if (!entry?.workLogPath) return {};
  const closure = obj?.type === 'blob' ? sectionText(obj.data.toString('utf8'), 'Closure Checklist') : null;
  return { closure: closure === null ? null : checklistCounts(closure) };
}

/** A governing-spec value as a spec id when the link names one (`[[path|SPEC-1]]`), else its note path. */
function specRef(value) {
  const [target, alias] = String(value ?? '').trim().replace(/^\[\[|\]\]$/g, '').split('|').map(x => x.trim());
  const id = [alias, target].find(x => /^[A-Z][A-Z0-9]*-\d+$/.test(x ?? ''));
  return id ?? linkPath(value) ?? String(value);
}

/** The repo-relative Markdown path a `[[wikilink]]` names, or null. */
function linkPath(value) {
  const target = String(value ?? '').trim().replace(/^\[\[|\]\]$/g, '').split('|')[0].split('#')[0].trim();
  if (!target) return null;
  return target.endsWith('.md') ? target : `${target}.md`;
}

/** Summarize a pull request's check rollup as passing, failing, pending, or none. */
export function checksOf(rollup) {
  const items = rollup ?? [];
  if (!items.length) return 'none';
  if (items.some(c => FAILING.has(c.conclusion) || FAILING.has(c.state))) return 'failing';
  if (items.some(c => (c.status && c.status !== 'COMPLETED') || c.state === 'PENDING' || c.state === 'EXPECTED')) return 'pending';
  return 'passing';
}

/** Open pull requests through gh, or the reason they were not read. */
async function pullRequests(root) {
  const fields = 'number,title,url,state,headRefName,headRefOid,isCrossRepository,headRepositoryOwner,isDraft,reviewDecision,mergeable,statusCheckRollup';
  const r = await run('gh', ['pr', 'list', '--state', 'open', '--limit', String(PR_LIMIT), '--json', fields], { cwd: root });
  if (r.missing) return { prs: [], reason: 'gh not found' };
  if (r.code !== 0) return { prs: [], reason: `gh: ${lastLine(r.err) || `exit ${r.code}`}` };
  try {
    return { prs: JSON.parse(r.out), reason: null };
  } catch {
    return { prs: [], reason: 'gh returned unreadable output' };
  }
}

function worktrees(root) {
  const out = [];
  for (const block of git(root, ['worktree', 'list', '--porcelain']).split(/\n\n+/)) {
    const path = block.match(/^worktree (.+)$/m)?.[1];
    const head = block.match(/^HEAD ([0-9a-f]+)$/m)?.[1];
    if (path && head) out.push({ path, head, branch: block.match(/^branch refs\/heads\/(.+)$/m)?.[1] ?? null });
  }
  return out;
}

/** What inFlight last answered here, or null. The next read replaces it; until then it may be out of date. */
export function lastInFlight(root) {
  const { data } = cache(root, 'in-flight-last');
  return data.version === CACHE_VERSION ? data.answer : null;
}

/** @param {string} root @param {{ refresh?: boolean, stale?: boolean }} [opts] */
export async function inFlight(root, opts = {}) {
  if (!isGitRepo(root)) return { read: { git: false, gh: false, reason: 'not a Git repository' }, defaultBranch: null, refs: [] };
  const prsRead = pullRequests(root);
  const base = defaultBranch(root);
  if (!base) {
    const { reason } = await prsRead;
    return { read: { git: false, gh: false, reason: `no default branch found${reason ? `; ${reason}` : ''}` }, defaultBranch: null, refs: [] };
  }
  const store = cache(root, 'in-flight');
  const old = opts.refresh || store.data.version !== CACHE_VERSION ? {} : store.data;

  // Candidate refs, grouped by branch name.
  /** @type {Map<string, { name: string, kinds: string[], tip: string, worktree: string | null, pr: any }>} */
  const refs = new Map();
  const add = (name, kind, tip, extra = {}) => {
    const entry = refs.get(name) ?? { name, kinds: [], tip, worktree: null, pr: null };
    if (!entry.kinds.includes(kind)) entry.kinds.push(kind);
    Object.assign(entry, extra);
    refs.set(name, entry);
  };
  for (const line of git(root, ['for-each-ref', '--format=%(objectname) %(refname:short)', 'refs/heads']).split('\n').filter(Boolean)) {
    const [tip, name] = [line.slice(0, line.indexOf(' ')), line.slice(line.indexOf(' ') + 1)];
    add(name, 'branch', tip);
  }
  for (const w of worktrees(root)) add(w.branch ?? `detached@${w.head.slice(0, 8)}`, 'worktree', w.head, { worktree: w.path, ...(w.branch ? {} : { tip: w.head }) });
  const { prs, reason: ghReason } = await prsRead;
  for (const p of prs) {
    const pr = { number: p.number, url: p.url, title: p.title, state: p.state ?? 'OPEN', isDraft: Boolean(p.isDraft), checks: checksOf(p.statusCheckRollup), reviewDecision: p.reviewDecision || null, mergeable: p.mergeable || null };
    // A fork's branch is not this repository's branch of the same name.
    const name = p.isCrossRepository ? `${p.headRepositoryOwner?.login ?? 'fork'}:${p.headRefName}` : p.headRefName;
    // A local branch at another commit than its pull request (closure committed, not yet pushed) keeps
    // its own tip; both are read under the same name, and status picks the checkout by HEAD.
    const local = refs.get(name);
    if (local && local.tip !== p.headRefOid) refs.set(`${name}\0pr`, { name, kinds: ['pr'], tip: p.headRefOid, worktree: null, pr, prHead: p.headRefOid });
    else add(name, 'pr', p.headRefOid, { pr, prHead: p.headRefOid });
  }

  // A pull request is read at its head commit only. A local branch or origin's copy of the same name may
  // be another commit, so an unfetched head is reported unread rather than read from either; the local
  // branch is still read as itself.
  const heads = catFile(root, [...refs.values()].flatMap(r => (r.prHead ? [r.prHead] : [])));
  for (const r of refs.values()) {
    if (!r.prHead) continue;
    if (heads.get(r.prHead)?.type === 'commit') r.tip = r.prHead;
    else r.unread = 'head commit not fetched';
  }
  // Only after pull-request heads resolve. A local default branch ahead of origin's stays: its unpushed
  // commits are not on the default branch yet.
  for (const [key, r] of refs) if (r.tip === base.tip && !r.unread && !r.pr) refs.delete(key);

  const landed = landedHistory(root, base, old);
  const tips = [...new Set([...refs.values()].filter(r => !r.unread).map(r => r.tip))];
  const cachedTips = old.tips ?? {};
  const fresh = tips.filter(t => !cachedTips[`${base.tip}:${t}`]);
  const read = recordFiles(root, [base.tip, ...fresh]);
  const onDefault = read.get(base.tip) ?? new Map();
  /** @type {Record<string, { path: string, blob: string, change: string }[]>} */
  const tipChanges = {};
  for (const t of tips) {
    const key = `${base.tip}:${t}`;
    if (cachedTips[key]) {
      tipChanges[key] = cachedTips[key];
      continue;
    }
    tipChanges[key] = [...(read.get(t) ?? new Map())].filter(([path, blob]) => onDefault.get(path) !== blob && !landed.blobs.has(landedKey(path, blob)))
      .map(([path, blob]) => ({ path, blob, change: onDefault.has(path) ? 'modified' : 'added' }));
  }

  // A squash merge lands only a branch's final version, so an older version of a file the default branch
  // changed after the branch's last commit is history, not work in flight.
  const dates = new Map();
  const dated = [...new Set(tips.filter(t => tipChanges[`${base.tip}:${t}`].length))];
  if (dated.length) {
    for (const line of git(root, ['log', '--no-walk=unsorted', '--format=%H %cI', ...dated]).split('\n').filter(Boolean)) {
      const [sha, date] = line.split(' ');
      dates.set(sha, date);
    }
  }
  // An open pull request is evidence of unmerged work, so its changes are never stale.
  const live = (r, c) => Boolean(r.pr) || c.change === 'added' || Date.parse(dates.get(r.tip) ?? '') > Date.parse(landed.touched.get(c.path) ?? '');
  const liveChanges = r => (tipChanges[`${base.tip}:${r.tip}`] ?? []).filter(c => live(r, c));
  const staleChanges = r => (tipChanges[`${base.tip}:${r.tip}`] ?? []).filter(c => !live(r, c));

  // Parse each changed blob once; blobs are content-addressed, so cached parses never go stale.
  const parsed = { ...(old.blobs ?? {}) };
  const changed = [...refs.values()].filter(r => r.unread || liveChanges(r).length);
  const used = changed.flatMap(r => (r.unread ? [] : liveChanges(r)));
  // A modified effort also reports its status on the default branch, which the index may not be serving.
  const bases = used.filter(c => c.change === 'modified' && recordKind(c.path) === 'effort').map(c => ({ path: c.path, blob: onDefault.get(c.path) }));
  const missing = [...new Set([...used, ...bases].map(c => c.blob))].filter(b => b && !parsed[b]);
  const blobs = catFile(root, missing);
  const pathOf = new Map([...used, ...bases].map(c => [c.blob, c.path]));
  for (const b of missing) parsed[b] = snapshot(pathOf.get(b) ?? '', blobs.get(b)?.data.toString('utf8') ?? '');
  // A workspace's frozen scope and work log are the materials its entry selects, read at the same commit.
  const material = (tip, c) => `${tip}:${parsed[c.blob]?.frozenScopePath}`;
  const workLog = (tip, c) => `${tip}:${parsed[c.blob]?.workLogPath}`;
  const materials = catFile(root, changed.flatMap(r => (r.unread ? [] : liveChanges(r).flatMap(c => [
    ...(parsed[c.blob]?.frozenScopePath ? [material(r.tip, c)] : []), ...(parsed[c.blob]?.workLogPath ? [workLog(r.tip, c)] : [])]))));
  const scopeAt = (tip, c) => {
    const p = parsed[c.blob];
    const obj = p?.frozenScopePath ? materials.get(material(tip, c)) : null;
    const scope = !p?.frozenScopePath ? {} : obj?.type === 'blob' ? frozenSections(obj.data.toString('utf8')) : { stories: [], scopeUnread: `selected material ${p.frozenScopePath} not found` };
    return { ...scope, ...workLogClosure(p, materials.get(workLog(tip, c))) };
  };
  // When each effort record last changed on its ref, which a later unrelated commit does not move.
  // Cached by tip and path, like the tip's changes.
  const changedAt = {};
  const lastChange = (tip, path) => {
    const key = `${tip}:${path}`;
    changedAt[key] = old.changedAt?.[key] ?? (git(root, ['log', '-1', '--format=%cI', tip, '--', path]).trim() || null);
    return changedAt[key];
  };
  const out = changed.map(r => {
    const changes = r.unread ? [] : liveChanges(r);
    const pick = kind => changes.filter(c => recordKind(c.path) === kind).map(c => ({ path: c.path, change: c.change, blob: c.blob, ...parsed[c.blob],
      ...(kind === 'effort' ? { ...scopeAt(r.tip, c), changedAt: lastChange(r.tip, c.path) } : {}),
      ...(kind === 'effort' && c.change === 'modified' ? { defaultStatus: parsed[onDefault.get(c.path)]?.status ?? null } : {}) }));
    return {
      name: r.name, kinds: r.kinds, tip: r.tip, tipDate: dates.get(r.tip) ?? null, worktree: r.worktree, pr: r.pr,
      ...(r.unread ? { unread: r.unread } : {}), efforts: pick('effort'), specs: pick('spec'),
    };
  }).sort((a, b) => String(b.tipDate ?? '').localeCompare(String(a.tipDate ?? '')));
  const stale = [...refs.values()].filter(r => !r.unread && staleChanges(r).length)
    .map(r => ({ name: r.name, tip: r.tip, tipDate: dates.get(r.tip) ?? null, paths: staleChanges(r).length, ...(opts.stale ? { changes: staleChanges(r).map(c => ({ path: c.path, change: c.change, blob: c.blob })) } : {}) }))
    .sort((a, b) => String(b.tipDate ?? '').localeCompare(String(a.tipDate ?? '')));

  store.save({
    version: CACHE_VERSION,
    landed: { tip: base.tip, blobs: [...landed.blobs], touched: Object.fromEntries(landed.touched) },
    tips: Object.fromEntries(Object.entries(tipChanges)),
    blobs: Object.fromEntries([...used, ...bases].filter(c => c.blob).map(c => [c.blob, parsed[c.blob]])),
    changedAt,
  });
  const answer = {
    read: { git: true, gh: !ghReason, reason: ghReason },
    defaultBranch: base.name, defaultRef: base.ref, defaultTip: base.tip,
    scanned: { refs: refs.size, tips: tips.length, read: fresh.length, pullRequests: prs.length },
    notRead: ['branches only on a remote', 'uncommitted changes in worktrees', ...(prs.length >= PR_LIMIT ? [`open pull requests past the first ${PR_LIMIT}`] : [])],
    refs: out,
    staleCount: stale.length,
    staleReason: `without an open pull request, the last commit predates ${base.name}'s newer change to these files; possibly squash-merged history, possibly unmerged work`,
    stale: opts.stale ? stale : stale.slice(0, STALE_LIMIT),
  };
  if (!opts.stale) cache(root, 'in-flight-last').save({ version: CACHE_VERSION, answer });
  return answer;
}

if (isMain(import.meta.url)) {
  runAction(input => input.last ? lastInFlight(process.cwd()) : inFlight(process.cwd(), { refresh: Boolean(input.refresh), stale: Boolean(input.stale) }));
}
