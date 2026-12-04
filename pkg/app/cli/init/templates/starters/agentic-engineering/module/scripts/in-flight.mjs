// in-flight: efforts and specs that exist on local branches, worktrees, or open pull-request heads but
// not on the default branch. The comparison is by path and content, not ancestry, so squash and merge
// commits do not leave ghosts: a file version counts as in flight only when that exact content never
// appeared at that path on the default branch. A branch's older version of a file the default branch
// changed after the branch's last commit is reported under `stale`, not as work in flight. Results for
// each tip are cached by tip and default tip.
//
//   node .rhizome/modules/agentic-engineering/scripts/in-flight.mjs < /dev/null

import { pathToFileURL } from 'node:url';
import { approvalStated, checklistCounts, frozenStoryIds, parseFrontmatter, sectionText } from '../views/delivery/lib/model.mjs';
import { EFFORTS_DIR, SPECS_DIR, cache, catFile, defaultBranch, git, isGitRepo, lastLine, parseTree, run, runAction } from './lib/git.mjs';

const CACHE_VERSION = 4;
const PR_LIMIT = 200;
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

/**
 * Every (path, blob) pair that appeared under the record folders in the default branch's history,
 * merge results included, and the date each path was last changed there. Cached by the default tip.
 */
function landedHistory(root, base, store) {
  if (store.landed?.tip === base.tip) return { blobs: new Set(store.landed.blobs), touched: new Map(Object.entries(store.landed.touched ?? {})) };
  const out = git(root, ['-c', 'core.quotepath=false', 'log', '-m', '--raw', '--root', '--no-abbrev', '--no-renames', '--format=%x00%cI', base.tip, '--', EFFORTS_DIR, SPECS_DIR]);
  const blobs = new Set();
  const touched = new Map();
  let date = '';
  for (const line of out.split('\n')) {
    if (line.startsWith('\0')) {
      date = line.slice(1);
      continue;
    }
    const m = line.match(/^:\d+ \d+ ([0-9a-f]+) ([0-9a-f]+) \w+\t(.+)$/);
    if (!m) continue;
    for (const b of [m[1], m[2]]) if (!/^0+$/.test(b)) blobs.add(landedKey(m[3], b));
    if (!touched.has(m[3])) touched.set(m[3], date);
  }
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
  // A workspace keeps its frozen scope in the material its entry selects, which this file does not contain.
  if (html) return { ...base, stories: null, closure: null, openActionItems: null, frozenScopePath: linkPath(fm['frozen-scope']) };
  return {
    ...base,
    stories: frozenStoryIds(sectionText(text, 'Stories In Scope (Frozen)')),
    planApprovalSection: approvalStated(sectionText(text, 'Plan Approval')),
    closure: sectionText(text, 'Closure Checklist') === null ? null : checklistCounts(sectionText(text, 'Closure Checklist')),
    openActionItems: (text.match(/^\s*[-*] \[ \].*#action-item/gm) ?? []).length,
  };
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

/** @param {string} root @param {{ refresh?: boolean }} [opts] */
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
    add(name, 'pr', p.headRefOid, { pr, prHead: p.headRefOid });
  }
  refs.delete(base.name);

  // A PR head that is not fetched falls back to the local branch, then origin's copy of it.
  const heads = catFile(root, [...refs.values()].flatMap(r => (r.prHead ? [r.prHead, `refs/remotes/origin/${r.name}`] : [])));
  for (const r of refs.values()) {
    if (!r.prHead) continue;
    if (heads.get(r.prHead)) r.tip = r.prHead;
    else if (!r.kinds.includes('branch') && !r.kinds.includes('worktree')) {
      const origin = heads.get(`refs/remotes/origin/${r.name}`);
      if (origin) r.tip = origin.sha;
      else r.unread = 'head commit not fetched';
    }
  }
  // Only after pull-request heads resolve: a local branch at the default tip may have a newer PR head.
  for (const [name, r] of refs) if (r.tip === base.tip) refs.delete(name);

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
  const live = (tip, c) => c.change === 'added' || Date.parse(dates.get(tip) ?? '') > Date.parse(landed.touched.get(c.path) ?? '');
  const liveChanges = tip => (tipChanges[`${base.tip}:${tip}`] ?? []).filter(c => live(tip, c));
  const staleChanges = tip => (tipChanges[`${base.tip}:${tip}`] ?? []).filter(c => !live(tip, c));

  // Parse each changed blob once; blobs are content-addressed, so cached parses never go stale.
  const parsed = { ...(old.blobs ?? {}) };
  const changed = [...refs.values()].filter(r => r.unread || liveChanges(r.tip).length);
  const used = changed.flatMap(r => (r.unread ? [] : liveChanges(r.tip)));
  // A modified effort also reports its status on the default branch, which the index may not be serving.
  const bases = used.filter(c => c.change === 'modified' && recordKind(c.path) === 'effort').map(c => ({ path: c.path, blob: onDefault.get(c.path) }));
  const missing = [...new Set([...used, ...bases].map(c => c.blob))].filter(b => b && !parsed[b]);
  const blobs = catFile(root, missing);
  const pathOf = new Map([...used, ...bases].map(c => [c.blob, c.path]));
  for (const b of missing) parsed[b] = snapshot(pathOf.get(b) ?? '', blobs.get(b)?.data.toString('utf8') ?? '');
  const out = changed.map(r => {
    const changes = r.unread ? [] : liveChanges(r.tip);
    const pick = kind => changes.filter(c => recordKind(c.path) === kind).map(c => ({ path: c.path, change: c.change, blob: c.blob, ...parsed[c.blob],
      ...(kind === 'effort' && c.change === 'modified' ? { defaultStatus: parsed[onDefault.get(c.path)]?.status ?? null } : {}) }));
    return {
      name: r.name, kinds: r.kinds, tip: r.tip, tipDate: dates.get(r.tip) ?? null, worktree: r.worktree, pr: r.pr,
      ...(r.unread ? { unread: r.unread } : {}), efforts: pick('effort'), specs: pick('spec'),
    };
  }).sort((a, b) => String(b.tipDate ?? '').localeCompare(String(a.tipDate ?? '')));
  const stale = [...refs.values()].filter(r => !r.unread && staleChanges(r.tip).length).map(r => ({
    name: r.name, tip: r.tip, tipDate: dates.get(r.tip) ?? null, pr: r.pr,
    reason: `last commit predates ${base.name}'s newer change to these files; possibly squash-merged history, possibly unmerged work`,
    changes: staleChanges(r.tip).map(c => ({ path: c.path, change: c.change, blob: c.blob })),
  }));

  store.save({
    version: CACHE_VERSION,
    landed: { tip: base.tip, blobs: [...landed.blobs], touched: Object.fromEntries(landed.touched) },
    tips: Object.fromEntries(Object.entries(tipChanges)),
    blobs: Object.fromEntries([...used, ...bases].filter(c => c.blob).map(c => [c.blob, parsed[c.blob]])),
  });
  return {
    read: { git: true, gh: !ghReason, reason: ghReason },
    defaultBranch: base.name, defaultRef: base.ref, defaultTip: base.tip,
    scanned: { refs: refs.size, tips: tips.length, read: fresh.length, pullRequests: prs.length },
    notRead: ['branches only on a remote', 'uncommitted changes in worktrees', ...(prs.length >= PR_LIMIT ? [`open pull requests past the first ${PR_LIMIT}`] : [])],
    refs: out,
    stale,
  };
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? '').href) {
  runAction(input => inFlight(process.cwd(), { refresh: Boolean(input.refresh) }));
}
