// @ts-check
// Requests the Delivery views hand to an agent through SendToChatButton. Each is a pure function
// of records already on screen: it names the agentic-engineering skill route, the exact record
// locators, the scope, the evidence the view showed, and a guard. Views never write records; a
// request that changes records asks the agent to preview with the write action's dry run first.

const SKILL = "agentic-engineering";

/** The guard every record-changing request carries. */
export const WRITE_GUARD =
  "Preview every edit with the action's dry run first and show it to me before applying. Edit records on a branch, never write plan-approved-by, and do not merge.";
/** The guard for a request that only reads. */
export const READ_GUARD = "Read only; change no files.";

/**
 * @typedef {{ path?: string | null, id?: string | null, title?: string | null, ref?: string | null }} Locator
 * @typedef {{
 *   route: string, ask: string, records?: Locator[], scope?: string | null,
 *   evidence?: string | null, guard?: string | null, write?: boolean
 * }} RequestParts
 */

/** One record as the agent should find it: id, title, path, and the Git ref when not indexed. */
export function locator(/** @type {Locator} */ r) {
  const head = [r.id, r.title && `"${r.title}"`].filter(Boolean).join(" ");
  const where = [r.path, r.ref && `at ${r.ref}`].filter(Boolean).join(" ");
  return [head, where && `(${where})`].filter(Boolean).join(" ") || "(unnamed record)";
}

/** The request text: route, ask, records, scope, evidence, and guard on their own lines. */
export function request(/** @type {RequestParts} */ parts) {
  const lines = [`Use the ${SKILL} skill, route ${parts.route}. ${parts.ask.trim()}`];
  const records = parts.records ?? [];
  if (records.length === 1) lines.push(`Record: ${locator(records[0])}`);
  else if (records.length > 1) lines.push("Records:", ...records.map((r) => `- ${locator(r)}`));
  if (parts.scope) lines.push(`Scope: ${parts.scope}`);
  if (parts.evidence) lines.push(`Evidence: ${parts.evidence}`);
  lines.push(`Guard: ${parts.guard ?? (parts.write ? WRITE_GUARD : READ_GUARD)}`);
  return lines.join("\n");
}

/** Routes whose work changes records, so their requests carry the write guard. */
const WRITE_ROUTES = new Set(["close", "settle", "decide", "effort", "specify"]);

/**
 * A request from a model row (`{ route, text }`), with the records it names.
 * @param {{ route: string, text: string }} r
 * @param {Locator[]} [records]
 */
export const modelRequest = (r, records = []) =>
  request({
    route: r.route,
    ask: r.text,
    records,
    write: WRITE_ROUTES.has(r.route),
    guard: r.route === "review" ? "Read only; do not merge or push." : undefined,
  });

/** Resume an effort where its note left off. */
export const resumeEffort = (
  /** @type {Locator} */ effort,
  /** @type {string | undefined} */ evidence = undefined,
) =>
  request({
    route: "implement",
    ask: "Resume this effort from its plan and execution notes, and tell me the next step before you change code.",
    records: [effort],
    evidence,
    guard: "Stay inside the effort's frozen scope; do not merge.",
  });

/** Start an effort that is planned on the default branch and that no branch works on yet. */
export const startEffort = (
  /** @type {Locator} */ effort,
  /** @type {string | undefined} */ evidence = undefined,
) =>
  request({
    route: "implement",
    ask: "Check that this planned effort has not begun or shipped already, then tell me what its plan still needs and the first step before you change code.",
    records: [effort],
    evidence,
    guard: "Stay inside the effort's frozen scope; do not merge.",
  });

/** Review a change that is in review or ready to merge. */
export const reviewChange = (
  /** @type {Locator} */ effort,
  /** @type {string | null | undefined} */ pr,
  /** @type {string | undefined} */ evidence = undefined,
) =>
  request({
    route: "review",
    ask: `Tell me whether ${pr ? `pull request ${pr}` : "this branch"} is ready to merge: checks, review state, closure on the branch, and anything owed.`,
    records: [effort],
    scope: pr ? `pull request ${pr}` : (effort.ref ?? null),
    evidence,
    guard: "Read only; do not merge or push.",
  });

/** Close an effort on its branch through effort-close. */
export const closeEffort = (
  /** @type {Locator} */ effort,
  /** @type {string | undefined} */ evidence = undefined,
) =>
  request({
    route: "close",
    ask: "Close this effort with the effort-close action: fill Actual Delivered, check or carry forward the closure items, give every owed check an assignee, and name the stories it satisfies.",
    records: [effort],
    evidence,
    write: true,
  });

/** Settle delivered stories whose authored status still reads draft or ready. */
export const settleStories = (
  /** @type {Locator[]} */ stories,
  /** @type {string | null | undefined} */ scope,
  /** @type {string | undefined} */ evidence = undefined,
) =>
  request({
    route: "settle",
    ask: `Settle ${stories.length === 1 ? "this story" : `these ${stories.length} stories`} with the settle action: mark each satisfied only where a landed, complete effort froze it.`,
    records: stories,
    scope,
    evidence,
    write: true,
  });

/** Check one delivered story against its criteria before anyone settles it; changes nothing. */
export const reviewStory = (
  /** @type {Locator} */ story,
  /** @type {Locator[]} */ efforts,
  /** @type {string | undefined} */ evidence = undefined,
) =>
  request({
    route: "settle",
    ask: "Review this story before it is settled: compare each acceptance criterion with what its effort reports and any later work, then say which criteria are met and what still needs verification.",
    records: [story, ...efforts],
    evidence,
  });

/** Work through one owed check, or prepare it for the person who must do it. */
export const owedCheck = (
  /** @type {Locator} */ effort,
  /** @type {string} */ text,
  /** @type {string | null | undefined} */ kind,
) =>
  request({
    route: "close",
    ask: `Help me finish this owed ${kind ?? "check"}: give me the exact steps, then, once I confirm it is done, check it off in the effort note.`,
    records: [effort],
    scope: `the open action item "${text}"`,
    write: true,
  });

/** Work through one effort's owed checks together, one at a time. */
export const owedChecksOn = (/** @type {Locator} */ effort, /** @type {string[]} */ texts) =>
  texts.length === 1
    ? owedCheck(effort, texts[0], null)
    : request({
        route: "close",
        ask: `Help me finish the ${texts.length} owed checks on this effort, one at a time: give me the exact steps for each, then check off the ones I confirm in the effort note.`,
        records: [effort],
        scope: texts.map((t) => `"${t}"`).join("; "),
        write: true,
      });

/** Ask for a decision to be recorded in the human's words. */
export const recordDecision = (
  /** @type {Locator} */ target,
  /** @type {string | null | undefined} */ question,
) =>
  request({
    route: "decide",
    ask: `Record a decision${question ? ` on "${question}"` : ""} with the decision-record action, in my words. Ask me who decided and why; never invent either.`,
    records: [target],
    write: true,
  });

/** Settle a proposed decision: accept it or replace it. */
export const settleDecision = (/** @type {Locator} */ owner, /** @type {string} */ title) =>
  request({
    route: "decide",
    ask: `The decision "${title}" is still proposed. Walk me through it so I can accept, change, or drop it, then record what I decide.`,
    records: [owner],
    write: true,
  });

/** Open an effort for ready stories no effort has frozen. */
export const openEffort = (/** @type {Locator[]} */ stories, /** @type {Locator | null} */ spec) =>
  request({
    route: "effort",
    ask: `Open an effort for ${stories.length === 1 ? "this ready story" : `these ${stories.length} ready stories`} with the effort-new action, freeze them as its scope, and draft a plan for my approval.`,
    records: spec ? [spec, ...stories] : stories,
    write: true,
  });

/** Start specifying when the repository has no specs yet. */
export const startSpecifying = () =>
  request({
    route: "specify",
    ask: "Help me write the first spec for this repository: ask me what outcome we want, then draft user stories with acceptance criteria.",
    write: true,
  });

/** Fix one row of record drift or one record gap. */
export const fixRecord = (
  /** @type {Locator} */ record,
  /** @type {string} */ problem,
  /** @type {string} */ route,
) =>
  request({
    route,
    ask: `Fix this record: ${problem}`,
    records: [record],
    write: true,
  });

/** Fix several records that share one problem, one at a time. */
export const fixRecords = (
  /** @type {Locator[]} */ records,
  /** @type {string} */ problem,
  /** @type {string} */ route,
) =>
  records.length === 1
    ? fixRecord(records[0], problem, route)
    : request({
        route,
        ask: `Fix these ${records.length} records, one at a time: ${problem}`,
        records,
        write: true,
      });

/**
 * Hand a previewed write to an agent: the action, its input, and the edits the dry run listed.
 * @param {string} action
 * @param {Record<string, unknown>} input
 * @param {{ path: string, summary: string }[]} edits
 * @param {string} route
 * @param {string | null} [plan]
 */
export function applyPreview(action, input, edits, route, plan = null) {
  const lines = edits.map((e) => `- ${e.path}: ${e.summary}`);
  const args = plan ? { ...input, plan } : input;
  return request({
    route,
    ask: `Apply this previewed change on a branch: run ${action} with ${JSON.stringify(args)} and dry-run false${plan ? " (the plan fingerprint refuses if the files changed since this preview)" : ""}, and confirm the result matches these ${edits.length} edits:\n${lines.join("\n")}`,
    write: true,
  });
}
