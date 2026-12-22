// @ts-check
/**
 * Delivery model for the Agentic Engineering starter. Views import it from their own folder
 * (`./lib/model.mjs`) and module scripts from `../views/delivery/lib/model.mjs`. It has no
 * dependencies and never reads the network, Git, or the graph itself: callers pass data in.
 *
 * Exported API (names are stable):
 *
 *   PORTFOLIO_QUERY, PORTFOLIO_ROOTS    GraphQL for specs, stories, efforts, and decisions (summaries only), and its
 *                                       typed roots, whose coverage callers check (each caps at 5000 rows).
 *   ACTION_ITEMS_QUERY, ACTION_ITEMS_ROOTS
 *                                       Owed checks, read separately because the action-items add-on is optional: run it
 *                                       beside PORTFOLIO_QUERY, tolerate its failure, and pass `{ ...portfolio, actionItem }`.
 *   QUIET_BRANCH_DAYS, OWED_OVERDUE_DAYS, NEEDS_YOU_LIMIT, NEEDS_YOU_PER_SIGNAL, RELEASE_WINDOW_DAYS, CADENCE_MIN_EFFORTS
 *   normalizePortfolio(data)            GraphQL `data` → { specs, stories, efforts, decisions, actionItems, owedRead }; owedRead
 *                                       is false when `data.actionItem` is absent (owed checks unread, not zero).
 *   buildContext(portfolio, live?, history?, { now?, owedReason? })
 *                                       Indexes the durable plane (portfolio) with the live plane (`in-flight`
 *                                       action result) and Git history (`history` action result). Either may be null.
 *   effortPosition(effort, ctx, entry?) { key, label, reason }: in-review | on-branch | landed-open | checks-owed |
 *                                       to-settle | done | archived. First match wins. `entry` ({ ref, snapshot }) reads
 *                                       one branch's copy instead of the open-PR-or-newest one.
 *   storyState(story, ctx)              { key, label, reason }: satisfied | delivered | in-flight | ready | draft.
 *   needsYou(ctx, { user? })            { rows ≤ NEEDS_YOU_LIMIT of { signal, key, title, reason, target, request, count? },
 *                                         owed checks one row per effort, and a signal with more than NEEDS_YOU_PER_SIGNAL
 *                                         rows rolled into one row whose target is its list ({ list }),
 *                                         checkedSignals, hidden }.
 *   readyBySpec(ctx)                    Ready stories in no effort, grouped by spec; retired specs left out.
 *   ledgerRows(ctx)  driftGrid(ctx)  gateTrack(effort, ctx, entry?)  cadence(ctx)  upkeep(ctx)  releaseWindow(ctx)
 *   statusOnDefault(effort, ctx)        Authored status on the default branch, or null when the effort is only on a branch.
 *   deliveryPullRequests(e)  deliveredWith(effort, ctx)  commitPr(commit)
 *                                       The pull requests that delivered an effort and their source; never the adding commit's,
 *                                       nor a bulk commit's (commitPr).
 *   owedChecks(ctx, { user?, path? })   Open checks in landed effort notes (or one effort's, by path), overdue first:
 *                                       { item, effort, kind, inferred, text, overdue, ... }.
 *   reviewRounds(markdown)              { rounds, scored } from a Review Ledger table; scored when ≥ 2 rounds have a score.
 *   liveEntry(effort, ctx)              The effort's newest branch snapshot and its ref, or null; a branch copy older than
 *                                       the default branch's closure of the effort is not work on it.
 *   defaultCopy(effort, ctx)            The effort as committed on the default branch (status, frozen stories), or null.
 *                                       One landed-delivery rule: a story is delivered by an effort whose default copy is
 *                                       complete and freezes it, whatever a branch or the served checkout says.
 *   Helpers: readFrozenScope(text), frozenStoryIds(text), checklistItems(text), checklistCounts(text), owedKind(title), owedKindOf(title), decisionHeading(title),
 *            approvalStated(text), parseFrontmatter(text), sectionText(markdown, heading), sectionTexts(markdown, heading),
 *            personMatches(person, user), retiredSpec(spec), humanOnly(kind) (HUMAN_ONLY_KINDS: owed checks no agent can do).
 *
 * A `request` is { route, text }: a draft for a chat agent using the agentic-engineering skill's route.
 */

export const QUIET_BRANCH_DAYS = 7;
export const OWED_OVERDUE_DAYS = 14;
export const NEEDS_YOU_LIMIT = 7;
/** A Needs-you signal with more rows than this rolls up into one row that opens its list. */
export const NEEDS_YOU_PER_SIGNAL = 2;
export const RELEASE_WINDOW_DAYS = 14;
export const CADENCE_MIN_EFFORTS = 3;

const DAY = 24 * 60 * 60 * 1000;
const NODE = "ref { ref notePath typeName }";

/** Typed roots PORTFOLIO_QUERY reads; each returns at most 5000 rows, so check its coverage before presenting totals. */
export const PORTFOLIO_ROOTS = ["specLike", "userStory", "effort", "decision"];
export const ACTION_ITEMS_ROOTS = ["actionItem"];

export const PORTFOLIO_QUERY = `query AgenticEngineeringPortfolio {
  specLike(first: 5000) { id specStatus lastUpdated ... on Node { title ${NODE} } }
  userStory(first: 5000) { id status ... on Node { title ${NODE} } }
  effort(first: 5000) {
    id name status createdAt planApprovedBy pullRequests closedAt
    owner { displayName ... on Node { ${NODE} } }
    followsUp { id }
    governingSpecs { id }
    ... on Node { title ${NODE} }
    ... on EffortNote { storiesInScopeFrozen { content } closureChecklist { content } planApproval { content } }
    ... on EffortWorkspace { workLog { closureChecklist { content } ... on Node { ${NODE} } } frozenScope { storiesInScopeFrozen { content } closureChecklist { content } planApproval { content } ... on Node { ${NODE} } } }
  }
  decision(first: 5000) { status decided question by { displayName ... on Node { ${NODE} } } ... on Node { title ${NODE} } }
}`;

/** Owed checks need the optional action-items add-on; without it this query fails and the portfolio still reads. */
export const ACTION_ITEMS_QUERY = `query AgenticEngineeringActionItems {
  actionItem(first: 5000) { done due content assignee { displayName ... on Node { ${NODE} } } ... on Node { title ${NODE} } }
}`;

/**
 * @typedef {{ name: string, path: string | null }} Person
 * @typedef {{ id: string, title: string, path: string, kind: string, status: string, lastUpdated: string | null }} Spec
 * @typedef {{ id: string, specId: string, n: number, title: string, status: string, path: string }} Story
 * @typedef {{ checked: number, unchecked: number }} Checklist
 * @typedef {{ id: string, name: string, path: string, form: 'note' | 'workspace', status: string, createdAt: string | null,
 *   planApprovedBy: string | null, planApprovalSection: boolean, pullRequests: string[], closedAt: string | null,
 *   owner: Person | null, followsUp: string | null, governingSpecs: string[], frozenStories: string[],
 *   frozenTextOnly?: string[], frozenRanges?: string[], closure: Checklist | null, onDefault: boolean, materials?: string[] }} Effort
 * @typedef {{ ref: string, path: string, title: string, heading: string, status: string, authoredStatus: string | null,
 *   decided: string | null, by: Person | null, question: string | null }} Decision
 * @typedef {{ ref: string, path: string, title: string, done: boolean, due: string | null, assignee: Person | null, kind: string }} ActionItem
 * @typedef {{ specs: Spec[], stories: Story[], efforts: Effort[], decisions: Decision[], actionItems: ActionItem[], owedRead?: boolean }} Portfolio
 * @typedef {{ number: number, url: string, title?: string, state?: string, isDraft: boolean, checks: string,
 *   reviewDecision: string | null, mergeable: string | null, headTip?: string }} PullRequest
 *   `headTip` is set when the pull request was read at another commit than the checkout it is shown for.
 * @typedef {{ path: string, change: string, id: string | null, name: string | null, status: string | null,
 *   defaultStatus?: string | null, createdAt?: string | null, stories?: string[] | null, governingSpecs?: string[], closure?: Checklist | null,
 *   openActionItems?: number | null, planApprovedBy?: string | null, planApprovalSection?: boolean,
 *   textStories?: string[], scopeRanges?: string[], scopeUnread?: string, changedAt?: string | null }} RefEffort
 * @typedef {{ name: string, kinds: string[], tip: string, tipDate: string | null, worktree: string | null,
 *   pr: PullRequest | null, efforts: RefEffort[], specs: object[], unread?: string }} LiveRef
 * @typedef {{ read: { git: boolean, gh: boolean, reason: string | null }, defaultBranch: string | null, refs: LiveRef[],
 *   staleCount?: number }} Live
 * @typedef {{ status: string | null, stories: string[], textStories?: string[], scopeRanges?: string[], scopeUnread?: string,
 *   closure?: Checklist | null, pullRequests?: string[], deliveredPullRequests?: string[] }} DefaultCopy
 * @typedef {{ sha: string, date: string | null, pr: number | null, subject?: string, committed?: string, bulk?: string }} Commit
 *   A null date with `bulk` set means the commit was the root or added many records at once, so its date says nothing.
 * @typedef {{ read: { git: boolean, reason: string | null }, defaultBranch?: string | null, github?: string | null,
 *   efforts: Record<string, Commit>, closures?: Record<string, Commit>,
 *   onDefault?: Record<string, DefaultCopy>, tags: { name: string, date: string, release: boolean }[] }} History
 */

// ---------- Markdown helpers ----------

const EXCLUSION = /^\s*[-*]?\s*(\*\*)?(explicitly\s+)?(excluded|out of scope|not in scope)\b/i;
const LINK = /\[\[([^\]|]+)(?:\|[^\]]*)?\]\]|\[[^\]]*\]\(([^)\s]+)\)/g;
/** A list item whose content is a story id, optionally in backticks or bold and followed by a title. */
const ID_ENTRY =
  /^\s*(?:[-*+]|\d+[.)])\s+(?:\*\*|`)?\^?([A-Z][A-Z0-9]*-\d+)[.-]US(\d+)(?:\*\*|`)?(?=\s*$|\s*[:\u2013\u2014]|\s+-\s)/;
const RANGE =
  /\bUS\d+`?\s*(?:through|thru|to|\u2013|\u2014|-|\.\.)\s*`?\^?(?:[A-Z][A-Z0-9]*-\d+[.-])?US\d+\b/i;

/** The story a link target names (`spec#^SPEC-1-US2`), or null; a criterion target (`…-US2-AC1`) is not a story. */
function storyTarget(target) {
  let fragment = String(target ?? "")
    .split("#")
    .slice(1)
    .join("#");
  try {
    fragment = decodeURIComponent(fragment);
  } catch {}
  const m = fragment
    .replace(/^\^/, "")
    .trim()
    .match(/^([A-Z][A-Z0-9]*-\d+)[.-]US(\d+)$/);
  return m ? `${m[1]}-US${m[2]}` : null;
}

/**
 * Frozen scope in a section, stopping at an exclusion line: story ids from link targets
 * (`[[spec#^SPEC-1-US2|label]]`, `[label](spec.md#^SPEC-1-US2)`), as `link` evidence, and from list items
 * whose content is the id (`- SPEC-1.US2`, `` - `SPEC-1.US2` - title ``), as `text` evidence. Link labels,
 * prose mentions, HTML comments, and fenced examples are not scope. `ranges` holds lines that name a story
 * range ("US1 through US11"), whose members are not read.
 * @returns {{ stories: { id: string, evidence: 'link' | 'text' }[], ranges: string[] }}
 */
export function readFrozenScope(text) {
  /** @type {Map<string, 'link' | 'text'>} */
  const found = new Map();
  const ranges = [];
  /** @type {string | null} */ let fence = null;
  for (const line of String(text ?? "")
    .replace(/<!--[\s\S]*?-->/g, "")
    .split("\n")) {
    const f = line.match(/^\s*(`{3,}|~{3,})/);
    if (f) {
      fence = !fence ? f[1][0] : f[1][0] === fence ? null : fence;
      continue;
    }
    if (fence) continue;
    if (EXCLUSION.test(line)) break;
    for (const m of line.matchAll(LINK)) {
      const id = storyTarget(m[1] ?? m[2]);
      if (id) found.set(id, "link");
    }
    const entry = line.match(ID_ENTRY);
    if (entry && !found.has(`${entry[1]}-US${entry[2]}`))
      found.set(`${entry[1]}-US${entry[2]}`, "text");
    if (RANGE.test(line.replace(LINK, ""))) ranges.push(line.trim());
  }
  return { stories: [...found].map(([id, evidence]) => ({ id, evidence })), ranges };
}

/** Story ids frozen in a section, from links and plain-id entries (see readFrozenScope). */
export function frozenStoryIds(text) {
  return readFrozenScope(text).stories.map((s) => s.id);
}

/** A story id without the block-anchor caret (`^SPEC-1-US2`) a section item may carry. @param {string} id */
export const bareId = (id) => id.replace(/^\^/, "");

/**
 * Markdown lines (text, or lines already split) with fenced code blocks, their fences, and HTML comments
 * blanked, index for index, so headings, list items, and fields in examples are never read as records.
 * @param {string | string[] | null | undefined} text @returns {string[]}
 */
export function proseLines(text) {
  /** @type {string | null} */ let fence = null;
  let comment = false;
  return (Array.isArray(text) ? text : String(text ?? "").split("\n")).map((line) => {
    const f = comment ? null : line.match(/^\s*(`{3,}|~{3,})/);
    if (f) fence = !fence ? f[1][0] : f[1][0] === fence ? null : fence;
    if (f || fence) return "";
    let out = "";
    for (let rest = line; rest;) {
      // An opener inside an inline code span is text; the span is masked at equal length.
      const at = comment
        ? rest.indexOf("-->")
        : rest
            .replace(/(?<!`)(`+)(?!`)[\s\S]*?(?<!`)\1(?!`)/g, (m) => " ".repeat(m.length))
            .indexOf("<!--");
      if (at < 0) return comment ? out : out + rest;
      if (!comment) out += rest.slice(0, at);
      rest = rest.slice(at + (comment ? 3 : 4));
      comment = !comment;
    }
    return out;
  });
}

/** Task-list items in Markdown text (`-`, `*`, `+`, `1.`, or `1)` markers), outside fenced code blocks and HTML comments. */
export function checklistItems(text) {
  const lines = String(text ?? "").split("\n");
  return proseLines(lines).flatMap((prose, i) => {
    const m = prose.match(/^\s*(?:[-*+]|\d+[.)])\s+\[([ xX])\]/);
    return m ? [{ line: lines[i], checked: m[1] !== " " }] : [];
  });
}

/** Checkbox counts in Markdown text, read as checklistItems reads them. */
export function checklistCounts(text) {
  const items = checklistItems(text);
  const checked = items.filter((i) => i.checked).length;
  return { checked, unchecked: items.length - checked };
}

/** Kind of an owed check: its bold prefix (`**Click-through**: …`), else "check". */
/**
 * An action item's words from its checkbox line: the indexed title of an item that opens with a bold
 * label ("**Click-through**: Walk…") is only the label, which loses both the check and its kind.
 */
export function itemLine(content) {
  return String(content ?? "")
    .split("\n")[0]
    .replace(/^\s*(?:[-*+]|\d+[.)])\s+\[[^\]]\]\s*/, "")
    .replace(/\s+[\w-]+::.*$/, "")
    .replace(/\s*#action-item\b/g, "")
    .trim();
}

export function owedKind(title) {
  const m = String(title ?? "").match(/^\s*\*\*([^*]+?)\*\*\s*:?/);
  return m?.[1].replace(/:$/, "").trim() || "check";
}

// The act of approving. "An approved plan" only describes one, and "approval" alone may still be asked for.
const APPROVES =
  /(?<!\b(?:an?|the|any|each|every|no)\s|['’]s\s)\b(?:approve[ds]|authori[sz](?:ed|es|ing)|accepted|signed[- ]off|green-?lit|lgtm)\b|\bapproval (?:(?:is|was|has been) )?(?:granted|given|received|covers)\b|\b(?:gave|given|granted)\b[^,]*?\b(?:approval|sign-?off|go[- ]ahead)\b|\bgo[- ]ahead (?:from|by|counts)\b|\bexplicit approval (?:in|from|by)\b/gi;
// Before the act in its sentence, these make it a condition, a request, or a denial.
const NOT_YET =
  /\b(?:if|until|unless|once|whether|without|not|never|nobody)\b|n['’]t\b|\b(?:awaiting|waiting|pending|needs?|requires?|requested|requesting|seeking|please)\b[^,]*$|\b(?:when(?:ever)?|before|after|to|must|should|will|would|can|may|could|no)(?: [\w'’]+){0,3} $/i;
// Right after the act, these make it conditional.
const ONLY_IF = /^(?:,? [\w'’-]+){0,6},? (?:if|once|unless|until|provided|pending|subject to)\b/i;
/** The inline field holding a link or a name, alone or before a date or a note: "Ada Lovelace, 2026-12-01". */
const NAMED_APPROVER =
  /plan-approved-by::[ \t]*(?=\[\[|[A-Z][\w.'’-]*(?: [A-Z][\w.'’-]*)*(?:[ \t]*(?:[,.;(]|$)| (?:on|in|at|via|\d)))/gm;
/** "No further approval needed", "without another approval stop": the approval already given is enough. */
const NO_MORE =
  /(?<!(?:\b(?:not|never|no|nobody|cannot)\b|n['’]t\b)[^.;!?]*)\b(?:no (?:further|another|additional|more|separate) (?:approvals?|sign-?offs?|go[- ]ahead) (?:(?:is|are) )?(?:needed|required|necessary)|without (?:any )?(?:further|another|additional|more|separate) (?:approval|sign-?off) (?:stop|pause)s?)\b/gi;
/** Anywhere in the section, a refusal or an approval still owed outweighs an approval of something else. */
const NOT_APPROVED = new RegExp(
  [
    "\\b(declin|reject|denie|deny|withdr[ae]w|revok|rescind|veto|disapprov|unapprov)\\w*",
    "\\bchanges requested|\\brequested changes",
    "\\b(asked|asks|asking) for (a |an )?(new|revised|different|another) plan",
    "(\\b(not|never|no longer)|n['’]t)( yet)?( been)? (approv(e|ed|ing)|authori[sz](e|ed|ing)|signed off|the plan)\\b",
    "\\bno (approval|approver|sign-?off)",
    "\\b(awaiting|waiting|pending|needs?|requires?|until|without)\\b[^.;]*\\b(approv|authori[sz]|sign-?off|go[- ]ahead)",
    "\\bapproval( is| was| still| remains)* (pending|requested|outstanding|needed|required)\\b",
    "(\\b(not|never)|n['’]t)( yet)? (grant|giv)(e|ed|en|ing)?\\b[^.;]*\\b(approv|sign-?off|go[- ]ahead)",
    "\\bapproved by (<|_|(tb[acd]|todo|to be|ask|no one|nobody|none|not|requested|awaiting|waiting|pending|unset|unknown)\\b)",
  ].join("|"),
  "i",
);

/**
 * Whether a Plan Approval section states an approval in its own words: a sentence that says someone
 * approved ("Approved by Ada", "the request authorizes this plan", "approval granted"), with no
 * condition or refusal. Quoted words and code do not count, since they may be an example or a request.
 * Unclear prose is not an approval; an agent reads the section.
 */
export function approvalStated(text) {
  const t = proseLines(text)
    .join("\n")
    .replace(/(?<!`)(`+)(?!`)(?!plan-approved-by)[\s\S]*?(?<!`)\1(?!`)/g, "")
    // The field name is not an approval; the field with a name in it is.
    .replace(NAMED_APPROVER, "Approved by ")
    .replace(/plan-approved-by/gi, "");
  if (NOT_APPROVED.test(t.replace(/\s+/g, " ").replace(NO_MORE, ""))) return false;
  return t
    .replace(/^\s*>.*$/gm, "")
    .replace(/"[^"]*"|“[^”]*”/g, "")
    .split(/(?<=[.!?;])\s+|\n\s*\n|\n(?=\s*(?:[-*+]|\d+[.)])\s)/)
    .map((s) => s.replace(/[*_\s]+/g, " "))
    .some(
      (s) =>
        !/\?\s*$/.test(s) &&
        [...s.matchAll(APPROVES)].some(
          (m) =>
            !NOT_YET.test(s.slice(0, m.index)) && !ONLY_IF.test(s.slice(m.index + m[0].length)),
        ),
    );
}

/** A decision item's bold title when it has one, else its first sentence. */
export function decisionHeading(title) {
  const t = String(title ?? "").trim();
  const m = t.match(/^\*\*(.+?)\*\*/);
  if (m) return m[1].replace(/[.:,;]$/, "").trim();
  const s = t.match(/^(.{1,140}?[.!?])(\s|$)/);
  return (s ? s[1] : t.slice(0, 140)).trim();
}

/** Minimal frontmatter reader: scalars, inline lists, and block lists at the top level. */
export function parseFrontmatter(text) {
  const m = String(text ?? "").match(/^---\r?\n([\s\S]*?)\r?\n---/);
  /** @type {Record<string, any>} */
  const out = {};
  if (!m) return out;
  /** @type {string | null} */ let key = null;
  for (const line of m[1].split(/\r?\n/)) {
    const item = line.match(/^\s+-\s+(.*)$/);
    if (item && key) {
      (out[key] = Array.isArray(out[key]) ? out[key] : []).push(unquote(item[1]));
      continue;
    }
    const kv = line.match(/^([A-Za-z0-9_-]+):\s*(.*)$/);
    if (!kv) continue;
    key = kv[1];
    const v = kv[2].trim();
    if (v.startsWith("[") && v.endsWith("]"))
      out[key] = v
        .slice(1, -1)
        .split(",")
        .map((s) => unquote(s.trim()))
        .filter(Boolean);
    else out[key] = v === "" ? [] : unquote(v);
  }
  for (const [k, v] of Object.entries(out)) if (Array.isArray(v) && v.length === 0) out[k] = null;
  return out;
}

function unquote(s) {
  return s.replace(/^(["'])(.*)\1$/, "$2");
}

/** Body of one `## Heading` section, or null. */
export function sectionText(markdown, heading) {
  return sectionTexts(markdown, heading)[0] ?? null;
}

/** Bodies of every `## Heading` section with this heading, in order; more than one is an ambiguous record. Headings in fenced code or HTML comments are not sections. */
export function sectionTexts(markdown, heading) {
  const lines = String(markdown ?? "").split("\n");
  const prose = proseLines(lines);
  const out = [];
  prose.forEach((l, at) => {
    if (l.trim().toLowerCase() !== `## ${heading}`.toLowerCase()) return;
    const end = prose.findIndex((x, i) => i > at && /^#{1,2} /.test(x));
    out.push(lines.slice(at + 1, end < 0 ? undefined : end).join("\n"));
  });
  return out;
}

/** An archived or superseded spec: its stories are history, not backlog. */
export function retiredSpec(spec) {
  return spec?.status === "archived" || spec?.status === "superseded";
}

/** A check that asks for a decision, however its note writes the kind. @param {string} kind */
export const isDecision = (kind) => kind.toLowerCase() === "decision";

/** Owed-check kinds only a person can do: a click-through at the app, or a decision only they can make. */
export const HUMAN_ONLY_KINDS = ["click-through", "decision"];
export const humanOnly = (kind) => HUMAN_ONLY_KINDS.includes(String(kind ?? "").toLowerCase());

/** True when no user filter is given, the person is unnamed, or names match by display name or path. */
export function personMatches(person, user) {
  if (!user) return true;
  if (!person) return true;
  const u = String(user).toLowerCase();
  return person.name?.toLowerCase() === u || person.path?.toLowerCase() === u;
}

// ---------- Normalization ----------

const person = (p) =>
  p ? { name: p.displayName ?? p.title ?? "", path: p.ref?.notePath ?? null } : null;

/** @returns {Portfolio} */
export function normalizePortfolio(data) {
  const d = data ?? {};
  const specs = (d.specLike ?? []).map((s) => ({
    id: s.id,
    title: s.title ?? s.id,
    path: s.ref?.notePath ?? "",
    kind: s.ref?.typeName ?? "Spec",
    status: s.specStatus ?? "",
    lastUpdated: s.lastUpdated ?? null,
  }));
  const stories = (d.userStory ?? []).map((s) => {
    const id = bareId(String(s.id ?? ""));
    const m = id.match(/^(.*)-US(\d+)$/);
    return {
      id,
      specId: m ? m[1] : "",
      n: m ? Number(m[2]) : 0,
      title: s.title ?? id,
      status: s.status ?? "",
      path: s.ref?.notePath ?? "",
    };
  });
  // A workspace's frozen sections live in the material its entry selects as frozen scope; its closure checklist in its work log.
  const efforts = (d.effort ?? [])
    .map((e) => ({
      e,
      scope: e.frozenScope ?? e,
      log: e.workLog ?? e.frozenScope ?? e,
      frozen: readFrozenScope((e.frozenScope ?? e).storiesInScopeFrozen?.content),
    }))
    .map(({ e, scope, log, frozen }) => ({
      id: e.id,
      name: e.name ?? e.title ?? e.id,
      path: e.ref?.notePath ?? "",
      form: /** @type {'note' | 'workspace'} */ (
        e.ref?.typeName === "EffortWorkspace" ? "workspace" : "note"
      ),
      status: e.status ?? "",
      createdAt: e.createdAt ?? null,
      planApprovedBy: e.planApprovedBy || null,
      planApprovalSection: approvalStated(scope.planApproval?.content),
      pullRequests: e.pullRequests ?? [],
      closedAt: e.closedAt ?? null,
      owner: person(e.owner),
      followsUp: e.followsUp?.id ?? null,
      governingSpecs: (e.governingSpecs ?? []).map((s) => s.id),
      frozenStories: frozen.stories.map((x) => x.id),
      frozenTextOnly: frozen.stories.filter((x) => x.evidence === "text").map((x) => x.id),
      frozenRanges: frozen.ranges,
      closure: log.closureChecklist ? checklistCounts(log.closureChecklist.content) : null,
      onDefault: true,
      // A workspace's owed checks live in the materials its entry links explicitly, never in folder neighbours.
      materials: [e.workLog, e.frozenScope].map((x) => x?.ref?.notePath).filter(Boolean),
    }));
  const decisions = (d.decision ?? []).map((x) => ({
    ref: x.ref?.ref ?? "",
    path: x.ref?.notePath ?? "",
    title: x.title ?? "",
    heading: decisionHeading(x.title),
    status: x.status ?? "accepted",
    authoredStatus: x.status ?? null,
    decided: x.decided ?? null,
    by: person(x.by),
    question: x.question ?? null,
  }));
  const actionItems = (d.actionItem ?? []).map((a) => {
    const title = itemLine(a.content) || a.title || "";
    return {
      ref: a.ref?.ref ?? "",
      path: a.ref?.notePath ?? "",
      title,
      done: Boolean(a.done),
      due: a.due ?? null,
      assignee: person(a.assignee),
      kind: owedKind(title),
    };
  });
  return { specs, stories, efforts, decisions, actionItems, owedRead: Array.isArray(d.actionItem) };
}

// ---------- Context ----------

/**
 * @param {Portfolio} portfolio
 * @param {Live | null} [live]
 * @param {History | null} [history]
 * @param {{ now?: Date | string | number, owedReason?: string | null }} [opts]
 */
export function buildContext(portfolio, live = null, history = null, opts = {}) {
  const now = new Date(opts.now ?? Date.now());
  const efforts = portfolio.efforts.map((e) => ({ ...e }));
  const effortsByPath = new Map(efforts.map((e) => [e.path, e]));
  // A branch snapshot names governing specs by id, by note path, or by a bare `[[basename]]` link; the index names them by id.
  const specIdByPath = new Map(portfolio.specs.map((s) => [s.path, s.id]));
  const baseNames = portfolio.specs.map((s) => s.path.split("/").pop() ?? s.path);
  portfolio.specs.forEach((s, i) => {
    if (baseNames.indexOf(baseNames[i]) === baseNames.lastIndexOf(baseNames[i]))
      specIdByPath.set(baseNames[i], s.id);
  });
  /** @type {Map<string, { ref: LiveRef, snapshot: RefEffort }[]>} */
  const liveByPath = new Map();
  for (const ref of live?.refs ?? []) {
    for (const snapshot of ref.efforts ?? []) {
      if (!liveByPath.has(snapshot.path)) liveByPath.set(snapshot.path, []);
      liveByPath.get(snapshot.path)?.push({ ref, snapshot });
      if (!effortsByPath.has(snapshot.path)) {
        const e = {
          id: snapshot.id ?? snapshot.path,
          name: snapshot.name ?? snapshot.path,
          path: snapshot.path,
          form: /** @type {'note' | 'workspace'} */ (
            snapshot.path.endsWith(".html") ? "workspace" : "note"
          ),
          status: snapshot.status ?? "",
          createdAt: snapshot.createdAt ?? null,
          planApprovedBy: snapshot.planApprovedBy ?? null,
          planApprovalSection: Boolean(snapshot.planApprovalSection),
          pullRequests: [],
          closedAt: null,
          owner: null,
          followsUp: null,
          governingSpecs: (snapshot.governingSpecs ?? []).map((g) => specIdByPath.get(g) ?? g),
          frozenStories: snapshot.stories ?? [],
          frozenTextOnly: snapshot.textStories ?? [],
          frozenRanges: snapshot.scopeRanges ?? [],
          closure: snapshot.closure ?? null,
          onDefault: false,
        };
        efforts.push(e);
        effortsByPath.set(e.path, e);
      }
    }
  }
  // The index reads the serving checkout, so an indexed effort is on the default branch only when Git agrees:
  // `in-flight` reports its path as added on a branch, or `history` does not find it on the default tip.
  for (const e of efforts) {
    if (!e.onDefault) continue;
    const added = (liveByPath.get(e.path) ?? []).some((x) => x.snapshot.change === "added");
    const neverLanded =
      Boolean(history?.read?.git) &&
      isEffortRecord(e.path) &&
      !(history?.onDefault ? history.onDefault[e.path] : history?.efforts?.[e.path]);
    if (added || neverLanded) e.onDefault = false;
  }
  const storiesBySpec = new Map();
  for (const s of [...portfolio.stories].sort((a, b) => a.n - b.n)) {
    if (!storiesBySpec.has(s.specId)) storiesBySpec.set(s.specId, []);
    storiesBySpec.get(s.specId).push(s);
  }
  const effortPathOf = new Map(
    efforts.flatMap((e) => [...(e.materials ?? []).map((p) => [p, e.path]), [e.path, e.path]]),
  );
  const owedByEffort = new Map();
  for (const a of portfolio.actionItems) {
    const path = effortPathOf.get(a.path);
    if (a.done || !path) continue;
    if (!owedByEffort.has(path)) owedByEffort.set(path, []);
    owedByEffort.get(path).push(a);
  }
  const ctx = {
    now,
    portfolio,
    live,
    history,
    efforts,
    effortsByPath,
    liveByPath,
    storiesBySpec,
    owedByEffort,
    specsById: new Map(portfolio.specs.map((s) => [s.id, s])),
    storiesById: new Map(portfolio.stories.map((s) => [s.id, s])),
    effortsById: new Map(efforts.map((e) => [e.id, e])),
    defaultBranch: live?.defaultBranch ?? history?.defaultBranch ?? null,
    reads: {
      git: Boolean(live?.read?.git || history?.read?.git),
      gh: Boolean(live?.read?.gh),
      liveReason: live ? (live.read?.reason ?? null) : "branch state not read",
      historyReason: history ? (history.read?.reason ?? null) : "Git history not read",
      owed: portfolio.owedRead !== false,
      owedReason: portfolio.owedRead !== false ? null : (opts.owedReason ?? "owed checks not read"),
    },
    /** @type {Map<string, Effort[]>} */
    frozenBy: new Map(),
    /** Efforts whose default-branch copy is complete and freezes the story: the one landed-delivery rule. */
    /** @type {Map<string, Effort[]>} */
    deliveredBy: new Map(),
    /** @type {Map<string, { key: string, label: string, reason: string }>} */
    positions: new Map(),
  };
  for (const e of efforts) {
    for (const id of frozenScope(e, ctx)) {
      if (!ctx.frozenBy.has(id)) ctx.frozenBy.set(id, []);
      ctx.frozenBy.get(id)?.push(e);
    }
    const copy = defaultCopy(e, ctx);
    if (copy?.status !== "complete") continue;
    for (const id of copy.stories) {
      if (!ctx.deliveredBy.has(id)) ctx.deliveredBy.set(id, []);
      ctx.deliveredBy.get(id)?.push(e);
    }
  }
  for (const e of efforts) ctx.positions.set(e.path, effortPosition(e, ctx));
  return ctx;
}

/** @typedef {ReturnType<typeof buildContext>} Context */

/**
 * Whether a branch copy is the note as it was before the default branch closed the effort, not a
 * reopening: the default branch has it complete, the branch copy is not, and the branch's last change to
 * the record (its tip when that is not reported) predates that closure. With no dates to compare, the
 * closure stands.
 * @param {Effort} effort @param {Context} ctx @param {{ ref: LiveRef, snapshot: RefEffort }} entry
 */
export function staleCopy(effort, ctx, entry) {
  if (entry.snapshot.status === "complete" || defaultCopy(effort, ctx)?.status !== "complete")
    return false;
  const closure = closureOf(effort, ctx);
  const closed = Date.parse(closure?.date ?? closure?.committed ?? effort.closedAt ?? "");
  return !(Date.parse(entry.snapshot.changedAt ?? entry.ref.tipDate ?? "") > closed);
}

/** The branch copies of an effort that are work on it: every one but a stale copy. */
function liveEntries(effort, ctx) {
  return (ctx.liveByPath.get(effort.path) ?? []).filter((x) => !staleCopy(effort, ctx, x));
}

/** The live ref entry that decides an effort's branch position: an open PR first, then the newest tip. */
export function liveEntry(effort, ctx) {
  const entries = liveEntries(effort, ctx);
  return (
    entries.find((x) => x.ref.pr && (x.ref.pr.state ?? "OPEN") === "OPEN") ??
    [...entries].sort((a, b) =>
      String(b.ref.tipDate ?? "").localeCompare(String(a.ref.tipDate ?? "")),
    )[0] ??
    null
  );
}

/**
 * The live entry a branch reader may show gates and pull-request actions for: the one read at this
 * commit under this ref's name. Once the branch moves on, its newer commit is another snapshot, so null.
 * @param {Context} ctx @param {string} path @param {string} sha @param {string} name
 */
export function snapshotEntry(ctx, path, sha, name) {
  return (
    (ctx.liveByPath.get(path) ?? []).find((x) => x.ref.tip === sha && x.ref.name === name) ?? null
  );
}

/**
 * The efforts behind a story: those that delivered it on the default branch, as Settle and Upkeep
 * cite them, else those carrying it now.
 * @param {Context} ctx @param {string} storyId
 */
export function storyEfforts(ctx, storyId) {
  const delivered = ctx.deliveredBy.get(storyId) ?? [];
  return delivered.length ? delivered : (ctx.frozenBy.get(storyId) ?? []);
}

/**
 * The efforts to name once for all of these stories, or null: only when every story has the same
 * efforts with the same delivery evidence (each delivered it on the default branch, or each carries it).
 * @param {Context} ctx @param {string[]} storyIds
 */
export function sharedStoryEfforts(ctx, storyIds) {
  const key = (id) =>
    storyEfforts(ctx, id)
      .map((e) => `${e.path}:${(ctx.deliveredBy.get(id) ?? []).includes(e)}`)
      .join();
  const first = storyIds.length > 1 ? key(storyIds[0]) : "";
  return first && storyIds.every((id) => key(id) === first) ? storyEfforts(ctx, storyIds[0]) : null;
}

/** Frozen story ids for an effort: its branch snapshot's when it is on a branch, else its default-branch copy's. */
function frozenScope(effort, ctx) {
  const entry = liveEntry(effort, ctx);
  return entry?.snapshot.stories ?? defaultCopy(effort, ctx)?.stories ?? effort.frozenStories ?? [];
}

export const landingOf = (effort, ctx) => ctx.history?.efforts?.[effort.path] ?? null;
/** The default-branch commit that set a complete effort's status to complete, when `history` found it. */
const closureOf = (effort, ctx) =>
  statusOnDefault(effort, ctx) === "complete"
    ? (ctx.history?.closures?.[effort.path] ?? null)
    : null;

/** Paths `history` records landings for: Markdown notes directly in docs/efforts and workspace entries. */
const isEffortRecord = (path) =>
  /^docs\/efforts\/(?!README\.md$)[^/]+\.md$/.test(path) ||
  /^docs\/efforts\/[^/]+\/[^/]+-effort\.html$/.test(path);

/**
 * The effort as committed on the default branch, or null when it is not there. `history` reads that copy from
 * Git; without it, a branch that changed the file reports the default status, and otherwise the index's copy
 * stands in. The index may serve a branch or uncommitted edits, so it is the last resort.
 * @returns {DefaultCopy | null}
 */
export function defaultCopy(effort, ctx) {
  if (!effort.onDefault) return null;
  const fromGit = ctx.history?.onDefault?.[effort.path];
  if (fromGit) return fromGit;
  const changed = (ctx.liveByPath.get(effort.path) ?? []).find(
    (x) => x.snapshot.defaultStatus !== undefined,
  );
  return {
    status: changed ? (changed.snapshot.defaultStatus ?? null) : effort.status,
    stories: effort.frozenStories,
    textStories: effort.frozenTextOnly ?? [],
    closure: effort.closure,
  };
}

/** Authored status on the default branch, or null when the effort is not there. */
export function statusOnDefault(effort, ctx) {
  return defaultCopy(effort, ctx)?.status ?? null;
}

/**
 * The pull requests that delivered an effort, and where that came from: recorded in the note, named in
 * its Actual Delivered, or the one whose commit closed it; never the commit that only added it, which
 * is often a planning pull request. Settle and the views share this lookup.
 * @param {{ pullRequests?: string[] | null, deliveredPullRequests?: string[] | null, closingPr?: number | null }} e
 */
export function deliveryPullRequests(e) {
  const number = (v) =>
    /^#?\d+$/.test(String(v).trim()) ? `#${String(v).trim().replace(/^#/, "")}` : String(v);
  if (e.pullRequests?.length)
    return { pullRequests: e.pullRequests.map(number), prSource: "recorded" };
  if (e.deliveredPullRequests?.length)
    return { pullRequests: e.deliveredPullRequests, prSource: "actual-delivered" };
  if (e.closingPr) return { pullRequests: [`#${e.closingPr}`], prSource: "closure" };
  return { pullRequests: [], prSource: "unknown" };
}

/**
 * The pull request a landing or closing commit names, or null for a root, import, or batch-closing commit
 * (`bulk`): such a commit closed or added many records at once and delivered none of them.
 * @param {Commit | null | undefined} commit
 */
/** Orders pull request labels ("#12", "owner/repo#7") by their trailing number. @param {string} a @param {string} b */
export const byPrNumber = (a, b) =>
  Number(/(\d+)\D*$/.exec(a)?.[1] ?? 0) - Number(/(\d+)\D*$/.exec(b)?.[1] ?? 0);
export const commitPr = (commit) => (commit && !commit.bulk ? (commit.pr ?? null) : null);

/** `deliveryPullRequests` for an effort in a context: its default-branch copy and the commit that closed it. */
export function deliveredWith(effort, ctx) {
  const copy = defaultCopy(effort, ctx);
  return deliveryPullRequests({
    pullRequests: copy?.pullRequests ?? effort.pullRequests,
    deliveredPullRequests: copy?.deliveredPullRequests,
    closingPr: commitPr(closureOf(effort, ctx)),
  });
}
/**
 * A recorded pull request as a link: a full URL as recorded, else a number on origin's GitHub page
 * when the history action found one. Null when neither is known, so nothing links to a guess.
 * @param {string | number | null | undefined} raw @param {{ history?: History | null }} ctx
 */
export function pullRequestUrl(raw, ctx) {
  const text = String(raw ?? "").trim();
  if (/^https?:\/\//.test(text)) return text;
  const n = /^#?(\d+)$/.exec(text)?.[1];
  return n && ctx.history?.github ? `${ctx.history.github}/pull/${n}` : null;
}
const days = (from, to) => Math.floor((to - new Date(from).getTime()) / DAY);
const plural = (n, word, many = `${word}s`) => `${n} ${n === 1 ? word : many}`;

// ---------- Positions and states ----------

/** @param {Effort} effort @param {Context} ctx @param {{ ref: LiveRef, snapshot: RefEffort } | null} [entry] */
export function effortPosition(effort, ctx, entry = liveEntry(effort, ctx)) {
  const base = ctx.defaultBranch ?? "the default branch";
  if (entry) {
    const where =
      entry.snapshot.change === "added" || !effort.onDefault
        ? `not on ${base}`
        : `different on ${base}`;
    const pr = entry.ref.pr;
    if (entry.snapshot.status === "archived")
      return {
        key: "archived",
        label: "Archived",
        reason: `Archived on ${entry.ref.name}, ${where}${pr ? `; PR #${pr.number}` : ""}.`,
      };
    if (pr && (pr.state ?? "OPEN") === "OPEN") {
      return {
        key: "in-review",
        label: "In review",
        reason: `Changed on ${entry.ref.name}, ${where}; PR #${pr.number} is open${pr.isDraft ? " as a draft" : ""}.`,
      };
    }
    const age = entry.ref.tipDate ? days(entry.ref.tipDate, ctx.now.getTime()) : null;
    const quiet = age !== null && age >= QUIET_BRANCH_DAYS;
    const prFact = ctx.reads.gh
      ? "no open pull request"
      : `pull request state not read${ctx.live?.read?.reason ? ` (${ctx.live.read.reason})` : ""}`;
    return {
      key: "on-branch",
      label: quiet ? "On a branch, quiet" : "On a branch",
      reason: `Changed on ${entry.ref.name}, ${where}; ${prFact}${age === null ? "" : age <= 0 ? "; last commit today" : `; last commit ${plural(age, "day")} ago`}.`,
    };
  }
  if (!effort.onDefault)
    return {
      key: "on-branch",
      label: "On a branch",
      reason: `Not on ${base}, and no branch that was read has it (uncommitted, or its ref was not reported).`,
    };
  const copy = /** @type {DefaultCopy} */ (defaultCopy(effort, ctx));
  if (copy.status === "archived")
    return { key: "archived", label: "Archived", reason: "Authored status archived." };
  if (copy.status !== "complete") {
    return {
      key: "landed-open",
      label: copy.status === "planned" ? "Planned" : "Landed, still open",
      reason: copy.status ? `Still marked ${copy.status} on ${base}.` : `No status recorded on ${base}.`,
    };
  }
  const owed = ctx.owedByEffort.get(effort.path) ?? [];
  if (owed.length)
    return {
      key: "checks-owed",
      label: "Landed, checks owed",
      reason: `Complete; ${plural(owed.length, "open action item")} in the note.`,
    };
  const open = copy.stories.filter((id) => {
    const s = ctx.storiesById.get(id);
    return s && s.status !== "satisfied";
  });
  const unchecked = (copy.closure ?? effort.closure)?.unchecked ?? 0;
  if (open.length || unchecked) {
    const parts = [
      open.length && `${plural(open.length, "frozen story", "frozen stories")} not satisfied`,
      unchecked && `${plural(unchecked, "closure item")} unchecked`,
    ].filter(Boolean);
    return {
      key: "to-settle",
      label: "Landed, to settle",
      reason: `Complete; ${parts.join(", ")}.`,
    };
  }
  return {
    key: "done",
    label: "Done",
    reason: `Complete; nothing open${ctx.reads.owed ? "" : ` (${ctx.reads.owedReason})`}.`,
  };
}

const IN_FLIGHT = new Set(["in-review", "on-branch", "landed-open"]);
/** Whether a position is a change on a branch or pull request, not landed work: Home's Waiting on you and its Work list. @param {string} key */
export const isChange = (key) => key === "in-review" || key === "on-branch";

/**
 * Efforts that delivered a story (complete and freezing it on the default branch, whatever a branch is
 * changing) and efforts carrying it in flight.
 */
function deliveryOf(story, ctx) {
  const efforts = ctx.frozenBy.get(story.id) ?? [];
  const pos = (e) => ctx.positions.get(e.path) ?? effortPosition(e, ctx);
  const delivered = ctx.deliveredBy.get(story.id) ?? [];
  return {
    efforts: [...new Set([...delivered, ...efforts])],
    pos,
    delivered,
    flying: efforts.filter((e) => IN_FLIGHT.has(pos(e).key)),
  };
}

/** @param {Story} story @param {Context} ctx */
export function storyState(story, ctx) {
  const { efforts, pos, delivered, flying } = deliveryOf(story, ctx);
  if (story.status === "satisfied") {
    const by = delivered[0] ?? efforts[0];
    return {
      key: "satisfied",
      label: "Satisfied",
      reason: by
        ? `Authored satisfied; delivered by ${by.id}.`
        : "Authored satisfied; no effort recorded.",
    };
  }
  if (delivered.length) {
    const text = delivered.every((e) => defaultCopy(e, ctx)?.textStories?.includes(story.id))
      ? " as a plain-text id"
      : "";
    return {
      key: "delivered",
      label: "Landed, to settle",
      reason: `Authored ${story.status}; frozen into ${delivered[0].id}${text}, which landed complete.`,
    };
  }
  if (flying.length) {
    return {
      key: "in-flight",
      label: "In flight",
      reason: `Frozen into ${flying[0].id}, ${pos(flying[0]).label.toLowerCase()}.`,
    };
  }
  const label = story.status === "ready" ? "Ready" : "Draft";
  return {
    key: story.status === "ready" ? "ready" : "draft",
    label,
    reason: `Authored ${story.status || "draft"}; in no open or delivered effort's frozen scope.`,
  };
}

/** Ready stories no effort has frozen, by spec in spec order; archived and superseded specs hold none. */
export function readyBySpec(ctx) {
  return ctx.portfolio.specs
    .filter((spec) => !retiredSpec(spec))
    .map((spec) => ({
      spec,
      stories: (ctx.storiesBySpec.get(spec.id) ?? []).filter(
        (s) => storyState(s, ctx).key === "ready",
      ),
    }))
    .filter((g) => g.stories.length);
}

// ---------- Home: needs you ----------

/** Authored statuses that leave an effort nothing to close. */
const CLOSED = new Set(["complete", "archived"]);

const prOf = (effort, ctx) => liveEntry(effort, ctx)?.ref.pr ?? null;

/**
 * An effort's pull request with what blocks it from merging; null when no pull request is read.
 * `entry` names the live ref to read, as on a branch's page; by default the one liveEntry picks.
 * `sibling` is another effort the same pull request would land open, when this one is closed.
 */
export function reviewState(effort, ctx, entry = liveEntry(effort, ctx)) {
  const pr = entry?.ref.pr;
  if (!pr) return null;
  // The pull request's copy only: an unset status there is open, whatever the index says.
  const status = entry.snapshot.status ?? "";
  const blockers = prBlockers(pr, status);
  const closed = CLOSED.has(status);
  const sibling = closed
    ? (entry.ref.efforts ?? []).find((s) => {
        const e = ctx.effortsByPath.get(s.path);
        return (
          s.path !== effort.path &&
          !CLOSED.has(s.status ?? "") &&
          !(e && staleCopy(e, ctx, { ref: entry.ref, snapshot: s }))
        );
      })
    : undefined;
  if (sibling)
    blockers.push(
      `${sibling.path} is not closed on the branch (status ${sibling.status || "unset"})`,
    );
  return { pr, entry, blockers, closed, sibling };
}

export function prBlockers(pr, snapshotStatus) {
  const out = [];
  if (pr.isDraft) out.push("it is a draft");
  if (pr.checks === "failing") out.push("checks are failing");
  if (pr.checks === "pending") out.push("checks are running");
  if (pr.reviewDecision === "CHANGES_REQUESTED") out.push("changes are requested");
  else if (pr.reviewDecision === "REVIEW_REQUIRED") out.push("review is required");
  if (pr.mergeable === "CONFLICTING") out.push("it has conflicts");
  // GitHub reports UNKNOWN until it has computed mergeability; that is not yet a yes.
  else if (pr.mergeable !== "MERGEABLE") out.push("mergeability is not checked yet");
  if (!CLOSED.has(snapshotStatus))
    out.push(`the effort is not closed on the branch (status ${snapshotStatus || "unset"})`);
  return out;
}

/**
 * What to ask about an effort's pull request, alike on Home, In flight, and the effort pages: close
 * the effort on its branch first, clear what blocks the pull request, or confirm it is ready.
 * `ask` names the action for the control that sends it, and `record` the effort it is about when that
 * is not this one. Null when no live pull request was read.
 * @param {Effort} e
 * @param {Context} ctx
 * @param {{ ref: LiveRef, snapshot: RefEffort } | null} [entry]
 */
export function changeRequest(e, ctx, entry = liveEntry(e, ctx)) {
  const read = reviewState(e, ctx, entry);
  if (!read) return null;
  const { pr, blockers, closed, sibling } = read;
  const on = read.entry.ref.name;
  if (!blockers.length)
    return {
      route: "review",
      ask: "Check it can merge",
      blocked: false,
      text: `Confirm PR #${pr.number} (${e.path} on ${on}) is ready to merge, then report what is left for me.`,
    };
  return !closed || sibling
    ? {
        route: "close",
        ask: "Close it on the branch",
        blocked: true,
        text: `Close ${sibling?.path ?? e.path} on ${on} before PR #${pr.number} merges.`,
        ...(sibling && {
          record: { id: sibling.id, title: sibling.name, path: sibling.path, ref: on },
        }),
      }
    : {
        route: "review",
        ask: "Unblock it",
        blocked: true,
        text: `Unblock PR #${pr.number} for ${e.path}: ${blockers.join(", ")}.`,
      };
}

/** Whether an effort sits on a branch without a commit for QUIET_BRANCH_DAYS: Home's quiet-branch rows and Work's quiet list. */
export function quietBranch(effort, ctx) {
  const p = ctx.positions.get(effort.path);
  return p?.key === "on-branch" && p.label.endsWith("quiet");
}

/**
 * @param {Context} ctx
 * @param {{ user?: string | null }} [opts]
 */
export function needsYou(ctx, opts = {}) {
  const user = opts.user ?? null;
  const all = [];
  const mine = (e) => personMatches(e.owner, user);
  const positioned = (key) =>
    ctx.efforts.filter((e) => ctx.positions.get(e.path)?.key === key && mine(e));
  const route = (r, text) => ({ route: r, text });

  const review = positioned("in-review");
  const ready = [],
    blocked = [];
  for (const e of review) {
    const read = reviewState(e, ctx);
    if (read) (read.blockers.length ? blocked : ready).push({ e, ...read });
  }
  for (const { e, pr, entry } of ready) {
    all.push({
      signal: "merge-ready",
      key: `merge-ready:${e.path}`,
      title: e.name,
      reason: `PR #${pr.number} on ${entry.ref.name}: checks ${pr.checks}, review ${(pr.reviewDecision ?? "not required").toLowerCase().replace("_", " ")}, effort closed on the branch.`,
      short: `#${pr.number}`,
      unchecked: pr.checks !== "passing",
      target: { path: e.path, ref: entry.ref.name, tip: entry.ref.tip, url: pr.url },
      request: changeRequest(e, ctx),
    });
  }
  const waiting = ctx.portfolio.decisions.filter(
    (d) => d.status === "proposed" && personMatches(d.by, user),
  );
  for (const d of waiting) {
    all.push({
      signal: "decision",
      key: `decision:${d.ref}`,
      title: d.heading,
      reason: `Proposed in ${d.path}${d.by ? `, waiting on ${d.by.name}` : ", no one named"}${d.question ? `: ${d.question}` : ""}.`,
      short: `"${d.heading}"`,
      target: { path: d.path, ref: d.ref },
      request: route(
        "decide",
        `Help me decide "${d.heading}" in ${d.path}. Show the options and the decisions it touches; record only what I choose.`,
      ),
    });
  }
  // Owed checks: the rows owedChecks lists, so every page counts, dates, and kinds them alike; one row
  // per effort, overdue efforts first; a lone check keeps its own words.
  const owedItems = owedChecks(ctx, { user });
  const owedGroups = new Map();
  for (const x of owedItems)
    owedGroups.set(x.effort.path, [...(owedGroups.get(x.effort.path) ?? []), x]);
  for (const [path, mineHere] of owedGroups) {
    const e = mineHere[0].effort;
    const overdue = mineHere.filter((x) => x.overdue).length;
    const route1 = route(
      "settle",
      mineHere.length === 1
        ? `Help me settle the owed ${mineHere[0].kind} "${mineHere[0].text}" in ${path}; I will confirm it is done.`
        : `Help me settle the ${mineHere.length} owed checks in ${path}, one at a time; I will confirm each one that is done.`,
    );
    const { item: a, kind } = mineHere[0];
    all.push(
      mineHere.length === 1
        ? {
            signal: "owed",
            key: `owed:${a.ref}`,
            title: mineHere[0].text,
            reason: `${kind[0].toUpperCase()}${kind.slice(1)} owed for ${e.id}${a.assignee ? `, assigned to ${a.assignee.name}` : ""}${a.due ? `, due ${a.due}` : ""}${overdue ? " (overdue)" : ""}.`,
            target: { path, ref: a.ref },
            request: route1,
            count: 1,
            short: e.name,
          }
        : {
            signal: "owed",
            key: `owed:${path}`,
            title: e.name,
            reason: `${plural(mineHere.length, "check")} owed for ${e.id}${overdue ? `, ${overdue} overdue` : ""}: ${kindsOf(mineHere.map((x) => x.kind))}.`,
            target: { path },
            request: route1,
            count: mineHere.length,
            short: e.name,
          },
    );
  }
  for (const { e, pr, entry, blockers } of blocked) {
    all.push({
      signal: "pr-blocked",
      key: `pr-blocked:${e.path}`,
      title: e.name,
      reason: `PR #${pr.number} on ${entry.ref.name}: ${blockers.join(", ")}.`,
      short: `#${pr.number} (${blockers[0]})`,
      target: { path: e.path, ref: entry.ref.name, tip: entry.ref.tip, url: pr.url },
      request: changeRequest(e, ctx),
    });
  }
  for (const e of positioned("landed-open")) {
    all.push({
      signal: "landed-open",
      key: `landed-open:${e.path}`,
      title: e.name,
      reason: ctx.positions.get(e.path)?.reason ?? "",
      short: e.id,
      target: { path: e.path },
      request: route(
        "close",
        `${e.path} is on ${ctx.defaultBranch ?? "the default branch"} but still ${statusOnDefault(e, ctx) || "unset"}. Close it or tell me what remains.`,
      ),
    });
  }
  for (const e of ctx.efforts.filter((e) => quietBranch(e, ctx) && mine(e))) {
    const entry = liveEntry(e, ctx);
    all.push({
      signal: "quiet-branch",
      key: `quiet-branch:${e.path}`,
      title: e.name,
      reason: ctx.positions.get(e.path)?.reason ?? "",
      short: entry?.ref.name ?? e.id,
      target: { path: e.path, ref: entry?.ref.name ?? null, tip: entry?.ref.tip ?? null },
      request: route(
        "status",
        `Report where ${e.path} on ${entry?.ref.name} stands and what it needs to finish or stop.`,
      ),
    });
  }
  const settle = ctx.portfolio.stories.filter((s) => storyState(s, ctx).key === "delivered");
  if (settle.length) {
    all.push({
      signal: "settle",
      key: "settle",
      title: `${plural(settle.length, "story", "stories")} to settle`,
      reason: `Frozen into efforts that landed complete while still authored draft or ready.`,
      count: settle.length,
      target: { list: "delivered" },
      request: route(
        "settle",
        `Run settle --full true (it previews by default) for the ${settle.length} delivered stories and show me the flips before applying any.`,
      ),
    });
  }
  const count = (signal) =>
    signal === "owed" ? owedItems.length : all.filter((r) => r.signal === signal).length;
  const prCount = (signal) => perPr(all.filter((r) => r.signal === signal)).length;
  const ghRead = ctx.reads.gh;
  const checkedSignals = [
    {
      signal: "merge-ready",
      label: "Pull requests ready to merge",
      count: prCount("merge-ready"),
      read: ghRead,
      reason: ghRead ? null : "PR state not read",
    },
    {
      signal: "decision",
      label: "Decisions waiting on you",
      count: count("decision"),
      read: true,
      reason: null,
    },
    {
      signal: "owed",
      label: "Owed checks",
      count: count("owed"),
      read: ctx.reads.owed,
      reason: ctx.reads.owedReason,
    },
    {
      signal: "pr-blocked",
      label: "Pull requests not ready",
      count: prCount("pr-blocked"),
      read: ghRead,
      reason: ghRead ? null : "PR state not read",
    },
    {
      signal: "landed-open",
      label: "Landed efforts still open",
      count: count("landed-open"),
      read: true,
      reason: null,
    },
    {
      signal: "quiet-branch",
      label: `Branches quiet for ${QUIET_BRANCH_DAYS} days`,
      count: count("quiet-branch"),
      read: ctx.reads.git,
      reason: ctx.reads.git ? null : ctx.reads.liveReason,
    },
    {
      signal: "settle",
      label: "Stories to settle",
      count: settle.length,
      read: true,
      reason: null,
    },
  ];
  const rolled = rollUp(all, owedItems, ctx);
  return {
    rows: rolled.slice(0, NEEDS_YOU_LIMIT).map(({ short, ...r }) => r),
    checkedSignals,
    hidden: Math.max(0, rolled.length - NEEDS_YOU_LIMIT),
  };
}

/** One row for each pull request, which can carry several efforts. */
const perPr = (rows) => [...new Map(rows.map((r) => [r.target.url, r])).values()];
const listOf = (shorts) =>
  shorts.length > 3
    ? `${shorts.slice(0, 3).join(", ")}, and ${shorts.length - 3} more`
    : shorts.join(", ");
const kindsOf = (kinds) => {
  const n = new Map();
  for (const k of kinds) n.set(k.toLowerCase(), (n.get(k.toLowerCase()) ?? 0) + 1);
  return [...n]
    .sort((a, b) => b[1] - a[1])
    .map(([k, c]) =>
      c > 1 ? `${c} ${k === "check" ? "unlabelled" : k}` : `1 ${k === "check" ? "unlabelled" : k}`,
    )
    .join(", ");
};

/** Rolls each signal with more than NEEDS_YOU_PER_SIGNAL rows into one row that opens its list, keeping signal order. */
function rollUp(all, owedItems, ctx) {
  const order = [...new Set(all.map((r) => r.signal))];
  const route = (r, text) => ({ route: r, text });
  const ROLL = {
    "merge-ready": (rows) => ({
      count: perPr(rows).length,
      title: `${plural(perPr(rows).length, "pull request")} ready to merge`,
      reason: `${listOf(perPr(rows).map((r) => r.short))}: ${rows.some((r) => r.unchecked) ? "some report no checks" : "checks pass"}, review is settled, and each effort is closed on its branch.`,
      target: { list: "merge-ready" },
      request: route(
        "review",
        `Confirm which of ${perPr(rows)
          .map((r) => r.short)
          .join(", ")} are ready to merge, then report what is left for me.`,
      ),
    }),
    decision: (rows) => ({
      title: `${rows.length} decisions waiting on you`,
      reason: `Proposed and not yet decided: ${listOf(rows.map((r) => r.short))}.`,
      target: { list: "decisions" },
      request: route(
        "decide",
        `Walk me through the ${rows.length} proposed decisions waiting on me, one at a time. Show the options; record only what I choose.`,
      ),
    }),
    owed: (rows) => {
      const overdue = owedItems.filter((x) => x.overdue).length;
      const human = owedItems.filter((x) => humanOnly(x.kind)).length;
      return {
        title: `${plural(owedItems.length, "check")} owed on ${rows.length} efforts`,
        reason: `${overdue ? `${overdue} overdue. ` : ""}${human ? `${human} need a person (click-throughs and decisions). ` : ""}Oldest first: ${listOf(rows.map((r) => r.short))}.`,
        target: { list: "owed" },
        request: route(
          "settle",
          `Walk me through the ${owedItems.length} owed checks, oldest first. Run what an agent can and list what only I can do; I will confirm each one that is done.`,
        ),
      };
    },
    "pr-blocked": (rows) => ({
      count: perPr(rows).length,
      title: `${plural(perPr(rows).length, "pull request")} not ready`,
      reason: `${listOf(perPr(rows).map((r) => r.short))}.`,
      target: { list: "pr-blocked" },
      request: route(
        "review",
        `Report what blocks each of ${perPr(rows)
          .map((r) => r.short.split(" ")[0])
          .join(", ")} and the next step for each.`,
      ),
    }),
    "landed-open": (rows) => ({
      title: `${rows.length} landed efforts still open`,
      reason: `Not marked complete on ${ctx.defaultBranch ?? "the default branch"}: ${listOf(rows.map((r) => r.short))}.`,
      target: { list: "landed-open" },
      request: route(
        "close",
        `Close the ${rows.length} landed efforts that are still open, one at a time; show me what each still needs before changing it.`,
      ),
    }),
    "quiet-branch": (rows) => ({
      title: `${rows.length} branches quiet for ${QUIET_BRANCH_DAYS} days or more`,
      reason: `${listOf(rows.map((r) => r.short))}.`,
      target: { list: "quiet-branch" },
      request: route(
        "status",
        `Report where each of the ${rows.length} quiet branches stands and what it needs to finish or stop.`,
      ),
    }),
  };
  return order.flatMap((signal) => {
    const rows = all.filter((r) => r.signal === signal);
    if (rows.length <= NEEDS_YOU_PER_SIGNAL || !ROLL[signal]) return rows;
    return [
      {
        signal,
        key: `${signal}:all`,
        count: signal === "owed" ? owedItems.length : rows.length,
        ...ROLL[signal](rows),
      },
    ];
  });
}

// ---------- Owed checks ----------

/** @type {[RegExp, string][]} */
const INFERRED_KINDS = [
  [/click[- ]?through|walk through|in the (packaged |desktop )?app\b/i, "click-through"],
  [/\bsoak\b|for (two|three|four|\d+) days/i, "soak"],
  [/\blive (run|check|test)\b|\breal (agent|machine|harness)\b/i, "live run"],
  [/\binstall/i, "install"],
  [/\bdecide\b|\bdecision\b/i, "decision"],
];

/** An owed check's kind: its bold prefix when authored, else inferred from wording and labelled so. */
export function owedKindOf(title) {
  if (/^\s*\*\*[^*]+\*\*/.test(String(title ?? "")))
    return { kind: owedKind(title), inferred: false };
  for (const [re, kind] of INFERRED_KINDS)
    if (re.test(String(title ?? ""))) return { kind, inferred: true };
  return { kind: "check", inferred: false };
}

/**
 * Open action items inside landed effort notes, overdue first, then oldest. Checks are owed on landed
 * work, so an effort on a branch, in review, landed and still open, or being archived on a branch is
 * left out; `path` reads one effort's checks whatever its position, as its own page does. Overdue means past its due date, or,
 * without one, landed more than OWED_OVERDUE_DAYS ago.
 * @param {Context} ctx
 * @param {{ user?: string | null, path?: string | null }} [opts]
 */
export function owedChecks(ctx, opts = {}) {
  const rows = [];
  for (const [path, items] of ctx.owedByEffort) {
    const effort = ctx.effortsByPath.get(path);
    const key = ctx.positions.get(path)?.key ?? "";
    if (
      !effort ||
      (opts.path
        ? path !== opts.path
        : !effort.onDefault ||
          IN_FLIGHT.has(key) ||
          (key === "archived" && statusOnDefault(effort, ctx) !== "archived"))
    )
      continue;
    const landedAt = effort.onDefault
      ? (landingOf(effort, ctx)?.date ?? effort.closedAt ?? null)
      : null;
    const pr = commitPr(landingOf(effort, ctx));
    for (const item of items) {
      if (!personMatches(item.assignee, opts.user ?? null)) continue;
      const since = item.due ?? landedAt;
      // A due date is a calendar day: overdue from the day after it.
      const overdue = item.due
        ? String(item.due).slice(0, 10) < ctx.now.toISOString().slice(0, 10)
        : landedAt
          ? days(landedAt, ctx.now.getTime()) > OWED_OVERDUE_DAYS
          : false;
      rows.push({
        item,
        effort,
        ...owedKindOf(item.title),
        text: item.title.replace(/^\s*\*\*[^*]+\*\*\s*:?\s*/, ""),
        overdue,
        landedAt,
        pr: pr ? `#${pr}` : (effort.pullRequests[0] ?? null),
        since,
      });
    }
  }
  return rows.sort(
    (a, b) =>
      Number(b.overdue) - Number(a.overdue) ||
      String(a.since ?? "~").localeCompare(String(b.since ?? "~")),
  );
}

// ---------- Review ledger ----------

/**
 * Rounds from a `## Review Ledger` Markdown table, read leniently: the first table whose header
 * names a round; columns found by header words. `score` is the first number in the score or
 * verdict cell (`4/5`, `7.9`, `8.2/10` → 4, 7.9, 8.2) and `max` its denominator when given.
 * `scored` is true when at least two rounds carry a score.
 */
export function reviewRounds(markdown) {
  const lines = String(markdown ?? "")
    .split("\n")
    .map((l) => l.trim())
    .filter((l) => l.startsWith("|"));
  const cells = (l) =>
    l
      .replace(/^\||\|$/g, "")
      .split("|")
      .map((c) => c.trim());
  const head = lines.length ? cells(lines[0]).map((c) => c.toLowerCase()) : [];
  const col = (...words) => head.findIndex((h) => words.some((w) => h.includes(w)));
  const at = {
    round: col("round", "#"),
    reviewer: col("reviewer", "by", "who"),
    score: col("score"),
    verdict: col("verdict", "result"),
    findings: col("finding", "open"),
    head: col("head", "commit", "sha"),
  };
  if (at.round < 0) return { rounds: [], scored: false };
  const rounds = lines
    .slice(1)
    .filter((l) => !/^\|[\s:|-]+\|?$/.test(l))
    .map(cells)
    .map((c, i) => {
      const scoreText =
        (at.score >= 0 ? c[at.score] : "") || (at.verdict >= 0 ? c[at.verdict] : "") || "";
      const m = scoreText.match(/(-?\d+(?:\.\d+)?)(?:\s*\/\s*(\d+(?:\.\d+)?))?/);
      return {
        round: c[at.round] || String(i + 1),
        reviewer: at.reviewer >= 0 ? (c[at.reviewer] ?? "") : "",
        verdict: at.verdict >= 0 ? (c[at.verdict] ?? "") : "",
        findings: at.findings >= 0 ? (c[at.findings] ?? "") : "",
        head: at.head >= 0 ? (c[at.head] ?? "") : "",
        score: m ? Number(m[1]) : null,
        max: m?.[2] ? Number(m[2]) : null,
      };
    });
  return { rounds, scored: rounds.filter((r) => r.score !== null).length >= 2 };
}

// ---------- Story evidence ----------

const PARTIAL = /\b(partly|partial(ly)?|in part|not (fully|yet)|deferred|short)\b/i;

/**
 * What an effort's Actual Delivered and Deviations say about one story: each top-level list item or
 * paragraph that names it, as authored. The full id counts however it is joined (`SPEC-1-US2`,
 * `SPEC-1.US2`, `SPEC-1 US2-AC3`). A short id (`US2`) belongs to the spec named last before it in the
 * same item, so `SPEC-9 US2` never counts for SPEC-1's US2; with no spec named before it, it counts
 * only when no other spec's US2 is in the effort's frozen scope. `partial` is a delivered item whose
 * words say it shipped in part.
 * @param {{ delivered?: string | null, deviations?: string | null }} sections
 * @param {string} storyId @param {string[]} [frozen] the effort's frozen story ids
 */
export function storyMentions(sections, storyId, frozen = []) {
  const m = /^(.*)-US(\d+)$/.exec(storyId);
  if (!m) return { delivered: [], deviations: [], partial: false };
  const [, spec, n] = m;
  const esc = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const short = !frozen.some((id) => id !== storyId && new RegExp(`-US0*${Number(n)}$`).test(id));
  // Spec ids share a prefix (`SPEC-0038`); with one, every spec named in the text is found, else only this one.
  const prefix = /^([A-Za-z]+)-\d+$/.exec(spec)?.[1];
  const specToken = prefix
    ? `\\b${esc(prefix)}-\\d+(?:\\.\\d+)?(?![\\w])`
    : `\\b${esc(spec)}(?![\\w])`;
  const tokens = new RegExp(`(${specToken})|\\bUS0*(\\d+)\\b`, "g");
  const names = (block) => {
    let current = null;
    for (const t of block.matchAll(tokens)) {
      if (t[1]) current = t[1];
      else if (Number(t[2]) === Number(n) && (current ? current === spec : short)) return true;
    }
    return false;
  };
  const blocks = (text) => {
    const out = [];
    for (const line of proseLines(text)) {
      if (!line.trim()) {
        out.push("");
        continue;
      }
      if (/^ ?(?:[-*+]|\d+[.)])\s/.test(line) || !out.length || out[out.length - 1] === "")
        out.push(line);
      else out[out.length - 1] += `\n${line}`;
    }
    return out
      .filter((b) => b.trim() && !/^\s*#/.test(b) && names(b))
      .map((b) =>
        b
          .replace(/^ ?(?:[-*+]|\d+[.)])\s+/, "")
          .replace(/\n\s+/g, "\n")
          .trim(),
      );
  };
  const delivered = blocks(sections.delivered);
  return {
    delivered,
    deviations: blocks(sections.deviations),
    partial: delivered.some((b) => PARTIAL.test(b)),
  };
}

/**
 * Each delivering effort's report on one story, from an aliased read (`e0`, `e1`, …). An effort whose
 * node is missing or whose read failed is `unavailable`: nothing it says is known, so it never reads as
 * "not mentioned". A workspace's sections live in its work log or plan.
 * @template {{ frozenStories?: string[] }} E
 * @param {Record<string, any> | null | undefined} data the read's data, or null when the whole read failed
 * @param {E[]} efforts @param {string} storyId
 * @param {readonly { path?: readonly (string | number)[] }[]} [errors] errors a partial read tolerated
 */
export function effortReports(data, efforts, storyId, errors = []) {
  return efforts.map((effort, i) => {
    const node = data?.[`e${i}`] ?? null;
    if (!node || errors.some((e) => e.path?.[0] === `e${i}`))
      return { effort, unavailable: true, delivered: [], deviations: [], partial: false };
    const from =
      node.actualDelivered || node.deviations ? node : (node.workLog ?? node.implementationPlan);
    return {
      effort,
      unavailable: false,
      ...storyMentions(
        { delivered: from?.actualDelivered?.content, deviations: from?.deviations?.content },
        storyId,
        effort.frozenStories,
      ),
    };
  });
}

const plain = (text) =>
  String(text ?? "")
    .replace(/\*\*|__|`/g, "")
    .replace(/\[\[([^\]|]+\|)?([^\]]+)\]\]/g, "$2")
    .replace(/\s+/g, " ")
    .trim();
const sentences = (text) =>
  plain(text)
    .split(/(?<=[.!?])\s+(?=[A-Z`*(\[])/)
    .filter(Boolean);

/**
 * A reported item as a short name and what follows it: the bold lead when it opens with one, else
 * the first sentence, with any parenthetical that only names a story ("(US11 criterion)") dropped.
 * @param {string} text
 */
export function leadOf(text) {
  const raw = String(text ?? "").trim();
  const bold = /^\*\*([^*]+)\*\*\s*/.exec(raw);
  const lead = bold ? plain(bold[1]) : (sentences(raw)[0] ?? "");
  const rest = bold ? sentences(raw.slice(bold[0].length)) : sentences(raw).slice(1);
  return {
    lead: lead
      .replace(/\s*\([^()]*\bUS\d+\b[^()]*\)/g, "")
      .replace(/\s+([.,;:])/g, "$1")
      .trim(),
    rest: rest.join(" "),
  };
}

const STOP = new Set([
  "the",
  "and",
  "for",
  "are",
  "not",
  "was",
  "has",
  "its",
  "one",
  "two",
  "but",
  "can",
  "any",
  "per",
  "via",
  "out",
  "all",
  "new",
  "that",
  "this",
  "with",
  "from",
  "have",
  "they",
  "their",
  "there",
  "when",
  "where",
  "which",
  "while",
  "into",
  "each",
  "every",
  "only",
  "still",
  "also",
  "were",
  "been",
  "being",
  "will",
  "would",
  "than",
  "then",
  "them",
  "these",
  "those",
  "what",
  "about",
  "after",
  "before",
  "over",
  "under",
  "once",
  "same",
  "other",
  "some",
  "such",
  "must",
  "should",
  "does",
  "done",
  "made",
  "make",
  "more",
  "most",
  "none",
  "story",
  "stories",
  "criterion",
  "criteria",
  "effort",
]);
const terms = (text) =>
  new Set(
    plain(text)
      .toLowerCase()
      .split(/[^a-z0-9]+/)
      .filter((w) => w.length >= 3 && !STOP.has(w) && !/^(us)?\d+$/.test(w))
      .map((w) => (w.length > 4 ? w.replace(/(?<!s)s$/, "") : w)),
  );
const overlap = (a, b) => [...a].filter((w) => b.has(w)).length;

/**
 * Which reported item speaks to which acceptance criterion. An item that names exactly one of the
 * story's criteria by id (`US3-AC3`, `AC3`) goes to the criterion whose block anchor
 * (`^SPEC-0038-US3-AC3`) carries that id: numbering can have gaps, so never by position. Otherwise
 * each exception (a Deviations item) and each reported clause of Actual Delivered goes to the
 * criterion it shares the most distinctive words with, when it shares at least two. This places what
 * the effort wrote beside the criterion it names; it never decides whether a criterion is met.
 * Exceptions that fit no criterion come back in `loose`.
 * @param {string[]} criteria each criterion's text, with its block anchor when it has one
 * @param {{ delivered?: string[], deviations?: string[] }} report
 * @param {string} [story] the story's id (`SPEC-0038-US3`), so ids of other stories are not read as its own
 */
export function criteriaEvidence(criteria, report, story) {
  const ids = criteria.map((c) => Number(/\^(?:\S*-)?AC(\d+)\s*$/im.exec(c)?.[1] ?? NaN));
  const crit = criteria.map((c) => terms(c.replace(/\s+\^[\w-]+\s*$/gm, "")));
  const [, spec, us] = /^(?:(.*)-)?(US\d+)$/i.exec(story ?? "") ?? [];
  const named = (text) => {
    const at = new Set();
    for (const m of plain(text).matchAll(
      /\b(?:(SPEC-\d+)[\s-]+)?(?:(US\d+)[\s-]+)?(AC\d+(?:\s*\/\s*(?:AC)?\d+)*)\b/gi,
    )) {
      if (m[1] && spec && m[1].toUpperCase() !== spec.toUpperCase()) continue;
      if (m[2] && us && m[2].toUpperCase() !== us.toUpperCase()) continue;
      for (const n of m[3].match(/\d+/g) ?? []) {
        if (ids.includes(Number(n))) at.add(ids.indexOf(Number(n)));
      }
    }
    return at.size === 1 ? [...at][0] : -1;
  };
  const best = (text) => {
    const explicit = named(text);
    if (explicit >= 0) return explicit;
    const t = terms(text);
    let at = -1,
      score = 1;
    crit.forEach((c, i) => {
      const n = overlap(t, c);
      if (n > score) {
        at = i;
        score = n;
      }
    });
    return at;
  };
  /** @type {{ exceptions: string[], reported: string[] }[]} */
  const out = criteria.map(() => ({ exceptions: [], reported: [] }));
  const loose = [];
  for (const d of report.deviations ?? []) {
    const at = best(d);
    if (at < 0) loose.push(d);
    else out[at].exceptions.push(d);
  }
  for (const block of report.delivered ?? []) {
    for (const clause of plain(block)
      .replace(/[()]/g, "")
      .split(/;\s+|,\s+(?:and\s+)?|(?<=\.)\s+/)) {
      const at = best(clause);
      if (at >= 0 && !out[at].exceptions.length)
        out[at].reported.push(clause.replace(/[.;,]\s*$/, ""));
    }
  }
  return { criteria: out, loose };
}

/**
 * A criterion's verdict from what the effort wrote beside it, worded no stronger than the text:
 * `Deferred` when an exception's lead says so, `Partial` when it says part shipped (or contrasts what
 * works with what does not), `No increase` when a reported clause says a count stayed unchanged, and
 * otherwise the plain `Exception` or `Reported`. `null` when the effort says nothing about it.
 * @param {{ exceptions: string[], reported: string[] }} placed
 */
export function criterionVerdict(placed) {
  const x = placed.exceptions[0];
  if (x) {
    const { lead, rest } = leadOf(x);
    if (/\b(deferred|postponed)\b/i.test(lead)) return "Deferred";
    if (/\b(partly|partial(ly)?|in part)\b/i.test(x) || /[,;]\s+but\b/i.test(rest))
      return "Partial";
    if (/\b(deferred|postponed)\b/i.test(rest)) return "Deferred";
    return "Exception";
  }
  const said = placed.reported[0];
  if (!said) return null;
  return /\b(unchanged|no (new|more|increase)|did not (grow|increase|rise))\b/i.test(said)
    ? "No increase"
    : "Reported";
}

/**
 * The frontmatter line most likely to stop a note from indexing: an unquoted value holding `: `,
 * which YAML reads as a second key. A hint for a person, not a parser's diagnosis.
 * @param {string} content the note's text
 * @returns {{ line: number, key: string, text: string } | null} line is 1-based
 */
export function frontmatterSuspect(content) {
  const lines = String(content ?? "").split("\n");
  if (lines[0]?.trim() !== "---") return null;
  for (let i = 1; i < lines.length && lines[i].trim() !== "---"; i++) {
    const m = /^([A-Za-z_][\w-]*):\s+(.*)$/.exec(lines[i]);
    if (m && !/^["'|>[{&*!#]/.test(m[2]) && /:\s/.test(m[2]))
      return { line: i + 1, key: m[1], text: lines[i] };
  }
  return null;
}

/**
 * Two lists of the same stories compared by id: the review list (the index's stories to settle) and
 * a Git preview's candidates. Only the preview's edits count as its list; a candidate it names only as
 * plain text is one it skips, so it is on neither list unless Settle has it. Differences are grouped
 * by spec with each direction and every effort behind it kept apart; `effortsOf` maps each differing
 * story to the paths of the efforts the preview names for it.
 * @param {string[]} review
 * @param {{ story: string, spec?: string, evidence?: string, efforts?: { id?: string, path: string }[] }[]} preview
 * @param {(id: string) => string} specOf the spec id a story belongs to
 */
export function compareLists(review, preview, specOf) {
  const inReview = new Set(review);
  const edits = preview.filter((r) => r.evidence !== "text");
  const inPreview = new Set(edits.map((r) => r.story));
  const both = review.filter((id) => inPreview.has(id));
  const reviewOnly = review.filter((id) => !inPreview.has(id));
  const previewOnly = [...inPreview].filter((id) => !inReview.has(id));
  const byId = new Map(preview.map((r) => [r.story, r]));
  const groups = new Map();
  for (const [ids, side] of [
    [reviewOnly, "review"],
    [previewOnly, "preview"],
  ]) {
    for (const id of ids) {
      const spec = specOf(id);
      /** @type {{ spec: string, review: string[], preview: string[], efforts: Record<'review' | 'preview', Map<string, { id?: string, path: string }>>, text: string[], effortsOf: Record<string, string[]> }} */
      const g = groups.get(spec) ?? {
        spec,
        review: [],
        preview: [],
        efforts: { review: new Map(), preview: new Map() },
        text: [],
        effortsOf: {},
      };
      g[side].push(id);
      for (const e of byId.get(id)?.efforts ?? []) g.efforts[side].set(e.path, e);
      g.effortsOf[id] = (byId.get(id)?.efforts ?? []).map((e) => e.path);
      if (byId.get(id)?.evidence === "text") g.text.push(id);
      groups.set(spec, g);
    }
  }
  return {
    both,
    reviewOnly,
    previewOnly,
    all: [...new Set([...review, ...inPreview])],
    groups: [...groups.values()].map((g) => ({
      ...g,
      efforts: { review: [...g.efforts.review.values()], preview: [...g.efforts.preview.values()] },
    })),
    reviewCount: review.length,
    previewCount: inPreview.size,
  };
}

// ---------- Whole-corpus reads ----------

/** When an effort landed, and what says so; before that, its branch's last commit or the day it was opened. */
export function effortDate(e, ctx) {
  // A complete effort shipped when its closure landed, which is often later than the commit that added it.
  const closure = closureOf(e, ctx);
  if (closure?.date) return { date: closure.date, source: "git" };
  const landing = landingOf(e, ctx);
  // An effort added while planned and closed later landed complete no earlier than its closure.
  if (landing?.date && e.closedAt && Date.parse(e.closedAt) > Date.parse(landing.date))
    return { date: e.closedAt, source: "closed-at" };
  if (landing?.date) return { date: landing.date, source: "git" };
  if (e.closedAt) return { date: e.closedAt, source: "closed-at" };
  const tip = liveEntry(e, ctx)?.ref.tipDate;
  if (tip) return { date: tip, source: "branch" };
  return { date: e.createdAt, source: "created-at" };
}

/** One row per spec: stories in authored order with their derived states, and efforts on a shared time axis. */
export function ledgerRows(ctx) {
  const effortsBySpec = new Map();
  for (const e of ctx.efforts) {
    // A story new on a branch is not in the index yet; its id names its spec.
    const specs = new Set([
      ...e.governingSpecs,
      ...frozenScope(e, ctx)
        .map((id) => ctx.storiesById.get(id)?.specId ?? id.match(/^(.*)-US\d+$/)?.[1])
        .filter(Boolean),
    ]);
    for (const id of specs) {
      if (!effortsBySpec.has(id)) effortsBySpec.set(id, []);
      effortsBySpec.get(id).push(e);
    }
  }
  return ctx.portfolio.specs.map((spec) => {
    const stories = (ctx.storiesBySpec.get(spec.id) ?? []).map((s) => ({
      id: s.id,
      title: s.title,
      status: s.status,
      state: storyState(s, ctx),
    }));
    const efforts = (effortsBySpec.get(spec.id) ?? [])
      .map((e) => ({
        id: e.id,
        name: e.name,
        path: e.path,
        position: ctx.positions.get(e.path)?.key ?? null,
        ...effortDate(e, ctx),
      }))
      .sort((a, b) => String(a.date ?? "\uffff").localeCompare(String(b.date ?? "\uffff")));
    const open = stories.filter((s) => s.state.key !== "satisfied").length;
    return {
      id: spec.id,
      title: spec.title,
      path: spec.path,
      kind: spec.kind,
      status: spec.status,
      lastUpdated: spec.lastUpdated,
      stories,
      efforts,
      open,
    };
  });
}

const GRID_ROWS = ["draft", "ready", "satisfied"];
const GRID_COLS = ["open", "in-flight", "delivered"];

/** Authored story status × derived delivery, with the exact story ids in each cell. */
export function driftGrid(ctx) {
  /** @type {Record<string, Record<string, string[]>>} */
  const cells = Object.fromEntries(
    GRID_ROWS.map((r) => [r, Object.fromEntries(GRID_COLS.map((c) => [c, []]))]),
  );
  for (const s of ctx.portfolio.stories) {
    const row = GRID_ROWS.includes(s.status) ? s.status : "draft";
    // Same precedence as storyState, so the grid's delivered cells are exactly the stories to settle.
    const { delivered, flying } = deliveryOf(s, ctx);
    const col = delivered.length ? "delivered" : flying.length ? "in-flight" : "open";
    cells[row][col].push(s.id);
  }
  const drift = REVIEW_CELLS.filter(([r, c]) => cells[r][c].length);
  return { rows: GRID_ROWS, cols: GRID_COLS, cells, drift, total: ctx.portfolio.stories.length };
}

/** The Drift cells whose stories Settle reviews: written draft or ready, in a completed effort. */
export const REVIEW_CELLS = [
  ["draft", "delivered"],
  ["ready", "delivered"],
];

/**
 * The Drift cell a page carries (`ready:delivered`), when it names a real one, with its exact story
 * ids. An empty cell is still a selection: it stays empty and never widens to every story.
 * @param {Context} ctx @param {unknown} cell
 */
export function pickedCell(ctx, cell) {
  const grid = driftGrid(ctx);
  const [row, col] = typeof cell === "string" ? cell.split(":") : [];
  const ids = row && col ? grid.cells[row]?.[col] : undefined;
  if (!ids) return null;
  return {
    cell: `${row}:${col}`,
    row,
    col,
    ids,
    review: REVIEW_CELLS.some(([r, c]) => r === row && c === col),
  };
}

/**
 * The stories Settle shows: the Drift selection when the page carries one, else every story to settle.
 * @param {Context} ctx @param {string[]} settle every story to settle, in order @param {unknown} cell
 */
export function settleSet(ctx, settle, cell) {
  const selection = pickedCell(ctx, cell);
  const keep = new Set(settle);
  return { selection, ids: selection ? selection.ids.filter((id) => keep.has(id)) : settle };
}

/**
 * Gate marks for one effort: filled when evidenced, hollow when not, unknown when the source was not read.
 * On a branch, plan approval comes from that branch's copy only, never the index's or another ref's.
 * @param {Effort} effort @param {Context} ctx @param {{ ref: LiveRef, snapshot: RefEffort } | null} [entry]
 */
/** "passing" as "Passing". @param {string | undefined} words */
const sentence = (words) => (words ?? "").replace(/^./, (c) => c.toUpperCase());

export function gateTrack(effort, ctx, entry = liveEntry(effort, ctx)) {
  const pr = entry?.ref.pr ?? null;
  const landing = landingOf(effort, ctx);
  const status = entry ? entry.snapshot.status : (statusOnDefault(effort, ctx) ?? effort.status);
  const sibling = reviewState(effort, ctx, entry)?.sibling;
  const approval = entry ? entry.snapshot.planApprovedBy : effort.planApprovedBy;
  const approvalSection = entry
    ? Boolean(entry.snapshot.planApprovalSection)
    : effort.planApprovalSection;
  const owed =
    ctx.owedByEffort.get(effort.path)?.length ??
    entry?.snapshot.openActionItems ??
    (ctx.reads.owed ? 0 : null);
  const mark = (key, label, state, detail) => ({ key, label, state, detail });
  const prNumber = pr?.number ?? commitPr(landing) ?? effort.pullRequests[0] ?? null;
  const prLabel =
    prNumber === null ? null : /^\d+$/.test(String(prNumber)) ? `#${prNumber}` : String(prNumber);
  const ghUnknown = !ctx.reads.gh && !landing;
  // A planned effort's note is on the default branch from the start; its work is not.
  const here = effort.onDefault && !entry;
  const landedHere = here && status !== "planned";
  // With gh read and no open pull request, checks and review are absent, not unknown.
  const prGate = (filled) =>
    pr ? (filled ? "filled" : "hollow") : landedHere || !ctx.reads.gh ? "unknown" : "hollow";
  // Checks and review belong to the commit GitHub ran them on, not to a checkout at another one.
  const elsewhere = pr?.headTip ? `Read at ${pr.headTip.slice(0, 8)}, not this commit` : null;
  const prDetail = (value) =>
    pr
      ? value
      : landedHere
        ? "Not read after merge"
        : ctx.reads.gh
          ? "No pull request"
          : "Not read";
  return [
    mark(
      "scope",
      "Scope frozen",
      frozenScope(effort, ctx).length || effort.governingSpecs.length ? "filled" : "hollow",
      `${plural(frozenScope(effort, ctx).length, "story", "stories")}, ${plural(effort.governingSpecs.length, "spec")}`,
    ),
    mark(
      "approval",
      "Plan approval recorded",
      approval || approvalSection ? "filled" : "hollow",
      approval
        ? "Recorded"
        : approvalSection
          ? "In the note"
          : "Not recorded",
    ),
    {
      ...mark(
        "closed",
        "Closed",
        status === "complete" ? "filled" : "hollow",
        status === "complete"
          ? "Marked complete"
          : status === "archived"
            ? "Archived"
            : status
              ? `Still ${status}`
              : "No status",
      ),
      ...(status === "archived" && { stopped: true }),
      ...(status === "planned" && { next: "start the work" }),
    },
    mark(
      "pr",
      "Pull request",
      prLabel ? "filled" : ghUnknown ? "unknown" : "hollow",
      prLabel ?? (ghUnknown ? "Not read" : "None found"),
    ),
    // A pull request with conflicts cannot merge whatever its checks say, so its next step is to resolve them;
    // one whose mergeability GitHub has not computed (UNKNOWN) is pending, not ready to land.
    elsewhere
      ? mark("checks", "Checks", "unknown", elsewhere)
      : pr?.mergeable === "CONFLICTING"
        ? {
            ...mark("checks", "Checks", "hollow", "It has conflicts"),
            next: "resolve conflicts",
          }
        : pr && pr.mergeable !== "MERGEABLE" && (pr.checks === "passing" || pr.checks === "none")
          ? {
              ...mark("checks", "Checks", "unknown", "Conflicts not checked"),
              next: "verify mergeability",
            }
          : pr?.checks === "none"
            ? { ...mark("checks", "Checks", "unknown", "None reported"), clear: true }
            : mark(
                "checks",
                "Checks",
                prGate(pr?.checks === "passing"),
                prDetail(sentence(pr?.checks)),
              ),
    // No review decision means the repository requires none, as needsYou reads it. A draft cannot merge.
    pr?.isDraft
      ? {
          ...mark("review", "Review", "hollow", "Still a draft"),
          next: "mark it ready for review",
        }
      : elsewhere
        ? mark("review", "Review", "unknown", elsewhere)
        : mark(
            "review",
            "Review",
            prGate(!pr?.reviewDecision || pr.reviewDecision === "APPROVED"),
            prDetail(
              sentence((pr?.reviewDecision ?? "not required").toLowerCase().replace("_", " ")),
            ),
          ),
    {
      ...mark(
        "landed",
        "Landed",
        landedHere ? "filled" : "hollow",
        landedHere
          ? landing?.date
            ? landing.date.slice(0, 10)
            : `On ${ctx.defaultBranch ?? "the default branch"}`
          : "Not yet",
      ),
      ...(sibling && { next: `close ${sibling.id ?? sibling.path}` }),
    },
    mark(
      "owed",
      "Owed checks settled",
      owed === null ? "unknown" : owed ? "hollow" : "filled",
      owed === null ? "Not read" : owed ? `${owed} open` : "None open",
    ),
  ];
}

const mondayOf = (iso) => {
  const d = new Date(iso);
  const day = (d.getUTCDay() + 6) % 7;
  return new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate() - day))
    .toISOString()
    .slice(0, 10);
};

/** Landed efforts per week (Monday, UTC) with release tags; `enough` is false below CADENCE_MIN_EFFORTS. */
export function cadence(ctx) {
  const landed = ctx.efforts
    .filter((e) => statusOnDefault(e, ctx) === "complete")
    .map((e) => ({ e, ...effortDate(e, ctx) }))
    .filter((x) => x.date);
  const byWeek = new Map();
  for (const x of landed) {
    const w = mondayOf(x.date);
    if (!byWeek.has(w)) byWeek.set(w, []);
    byWeek
      .get(w)
      .push({ id: x.e.id, name: x.e.name, path: x.e.path, date: x.date, source: x.source });
  }
  const starts = [...byWeek.keys()].sort();
  const weeks = [];
  if (starts.length) {
    for (
      let t = new Date(starts[0]).getTime();
      t <= new Date(starts[starts.length - 1]).getTime();
      t += 7 * DAY
    ) {
      const w = new Date(t).toISOString().slice(0, 10);
      weeks.push({ start: w, efforts: byWeek.get(w) ?? [] });
    }
  }
  const tags = (ctx.history?.tags ?? [])
    .filter((t) => t.release && weeks.length && t.date >= weeks[0].start)
    .map((t) => ({ name: t.name, date: t.date }));
  return {
    weeks,
    tags,
    landed: landed.length,
    enough: landed.length >= CADENCE_MIN_EFFORTS,
    needs: `Draws when ${CADENCE_MIN_EFFORTS} efforts have landed.`,
  };
}

/** Where the record disagrees with the evidence, each row with a fix request. */
export function upkeep(ctx) {
  const fix = (r, text) => ({ route: r, text });
  const drift = ctx.portfolio.stories
    .map((s) => ({ s, st: storyState(s, ctx) }))
    .filter((x) => x.st.key === "delivered")
    .map(({ s, st }) => ({
      kind: "story-not-settled",
      key: s.id,
      title: s.title,
      path: s.path,
      reason: st.reason,
      fix: fix("settle", `Settle ${s.id}: confirm it is delivered and set it to satisfied.`),
    }));
  const unclosed = [];
  const gaps = [];
  for (const e of ctx.efforts.filter((x) => x.onDefault)) {
    const pos = ctx.positions.get(e.path);
    const status = statusOnDefault(e, ctx);
    // A branch changing the note may be closing it; its checklist is that branch's, not the default branch's.
    const changing = liveEntries(e, ctx).length > 0;
    if (pos?.key === "landed-open")
      unclosed.push({
        kind: "landed-open",
        key: e.path,
        title: e.name,
        path: e.path,
        reason: pos.reason,
        fix: fix("close", `Close ${e.path} or record why it stays ${status || "unset"}.`),
      });
    else if (status === "complete" && !changing && (e.closure?.unchecked ?? 0) > 0) {
      unclosed.push({
        kind: "closure-unchecked",
        key: e.path,
        title: e.name,
        path: e.path,
        reason: `Complete with ${plural(e.closure?.unchecked ?? 0, "closure item")} unchecked.`,
        fix: fix("close", `Finish or carry forward the unchecked closure items in ${e.path}.`),
      });
    }
    if (status === "archived") continue;
    if (!e.governingSpecs.length && !e.frozenStories.length) {
      gaps.push({
        kind: "no-frozen-scope",
        key: e.path,
        title: e.name,
        path: e.path,
        reason: "No governing specs or frozen stories recorded.",
        fix: fix("effort", `Record the frozen scope ${e.path} delivered, labelled as retroactive.`),
      });
    }
    if (e.frozenRanges?.length) {
      gaps.push({
        kind: "scope-range",
        key: `${e.path}#range`,
        title: e.name,
        path: e.path,
        reason: `Scope as written: ${e.frozenRanges[0].replace(/^\s*[-*]\s+/, "")}`,
        fix: fix(
          "effort",
          `List each story in the frozen range in ${e.path} as its own link, labelled as retroactive.`,
        ),
      });
    }
    for (const a of ctx.owedByEffort.get(e.path) ?? []) {
      if (!a.assignee)
        gaps.push({
          kind: "owed-no-assignee",
          key: a.ref,
          title: a.title,
          path: e.path,
          reason: `Open check in ${e.id} with no assignee.`,
          fix: fix("settle", `Name who owes "${a.title}" in ${e.path} with assignee::.`),
        });
    }
    // The commit that added the effort may be a planning pull request; the one that closed it delivered it,
    // unless it closed many at once. Numbers Actual Delivered names in prose are not a record.
    const closingPr = commitPr(ctx.history?.closures ? closureOf(e, ctx) : landingOf(e, ctx));
    if (status === "complete" && !changing && !e.pullRequests.length && !closingPr && ctx.history) {
      const named = [...(defaultCopy(e, ctx)?.deliveredPullRequests ?? [])].sort(byPrNumber);
      gaps.push({
        kind: "no-pull-request",
        key: `${e.path}#pr`,
        title: e.name,
        path: e.path,
        reason: named.length
          ? `Only named in Actual Delivered: ${named.slice(0, 3).join(" ")}${named.length > 3 ? ` and ${named.length - 3} more` : ""}.`
          : "No pull request in the note or the commit that closed it.",
        fix: fix("close", `Record the pull request that delivered ${e.path} in pull-requests.`),
      });
    }
  }
  return { drift, unclosed, recordGaps: gaps };
}

/** Efforts landed since the newest release tag, or in the last RELEASE_WINDOW_DAYS when no tag exists. */
export function releaseWindow(ctx) {
  const tag =
    (ctx.history?.tags ?? [])
      .filter((t) => t.release)
      .sort((a, b) => b.date.localeCompare(a.date))[0] ?? null;
  const since = tag
    ? tag.date
    : new Date(ctx.now.getTime() - RELEASE_WINDOW_DAYS * DAY).toISOString();
  const efforts = ctx.efforts
    .filter((e) => e.onDefault && statusOnDefault(e, ctx) !== "archived")
    .map((e) => ({ e, ...effortDate(e, ctx) }))
    .filter((x) => x.date && new Date(x.date).getTime() > new Date(since).getTime())
    .sort((a, b) => b.date.localeCompare(a.date))
    .map((x) => ({
      id: x.e.id,
      name: x.e.name,
      path: x.e.path,
      date: x.date,
      source: x.source,
      position: ctx.positions.get(x.e.path)?.key ?? null,
    }));
  return { basis: tag ? "tag" : "days", tag: tag?.name ?? null, since, efforts };
}
