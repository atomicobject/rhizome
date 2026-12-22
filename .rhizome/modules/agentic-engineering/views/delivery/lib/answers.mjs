// @ts-check
// What a page says first, and how it groups what follows: the sentence a spec or an effort opens
// with, the bands its stories fall into, an effort's eight stages, and the items its prose holds.
// Every sentence is composed from recorded counts; a source that was not read is named, never guessed.
import { humanOnly, leadOf, proseLines } from "./model.mjs";

const DAY = 24 * 60 * 60 * 1000;
const NUMBER = ["No", "One", "Two", "Three", "Four", "Five", "Six", "Seven", "Eight", "Nine"];

/** A count as a sentence opens with it: "Two", or "14" past nine. @param {number} n */
export const opening = (n) => NUMBER[n] ?? String(n);
/** A count inside a sentence: "one", else digits. @param {number} n */
export const inline = (n) => (n < 10 ? NUMBER[n].toLowerCase() : String(n));
/** @param {number} n @param {string} word @param {string} [many] */
export const plural = (n, word, many = `${word}s`) => `${n} ${n === 1 ? word : many}`;
/** @param {string[]} xs */
export const listed = (xs) =>
  xs.length > 1 ? `${xs.slice(0, -1).join(", ")} and ${xs[xs.length - 1]}` : (xs[0] ?? "");
/** @param {string} s */
export const cap = (s) => s.replace(/^./, (c) => c.toUpperCase());

/** "today", "yesterday" or "12 days ago"; null without a date. @param {string | null | undefined} iso @param {Date} now */
export function ago(iso, now) {
  const t = Date.parse(iso ?? "");
  if (Number.isNaN(t)) return null;
  const n = Math.floor((now.getTime() - t) / DAY);
  return n <= 0 ? "today" : n === 1 ? "yesterday" : `${n} days ago`;
}

// ---------- Stories ----------

/** A spec's bands, in the order a reader acts on them. */
export const STORY_BANDS = [
  { key: "delivered", title: "Landed, to settle" },
  { key: "in-flight", title: "In flight" },
  { key: "ready", title: "Ready, no effort yet" },
  { key: "draft", title: "Draft" },
  { key: "satisfied", title: "Satisfied" },
];

/**
 * Stories by their derived state, empty bands left out.
 * @template T @param {T[]} stories @param {(story: T) => string} stateOf
 */
export function storyBands(stories, stateOf) {
  return STORY_BANDS.map((band) => ({
    ...band,
    stories: stories.filter((s) => stateOf(s) === band.key),
  })).filter((band) => band.stories.length);
}

/** How a state reads after a count that is not the sentence's subject. @type {Record<string, (n: number, read: boolean) => string>} */
const REST = {
  delivered: (n) => `${inline(n)} ${n === 1 ? "waits" : "wait"} for you to settle`,
  "in-flight": (n) => `${inline(n)} ${n === 1 ? "is" : "are"} in flight`,
  ready: (n, read) => `${inline(n)} ${n === 1 ? "is" : "are"} ready${read ? " with no effort" : ""}`,
  draft: (n) => `${inline(n)} ${n === 1 ? "is a draft" : "are drafts"}`,
  satisfied: (n) => `${inline(n)} ${n === 1 ? "is" : "are"} satisfied`,
};

/**
 * Why an action did not run, in a few words: the folder `rzm trust` runs in is this repository, so its
 * path is left out. @param {{ reason?: string, message?: string } | null | undefined} error
 */
export const reasonOf = (error) =>
  String(error?.reason ?? error?.message ?? "the action failed")
    .replace(/(`rzm trust`) in .+? to let/, "$1 to let")
    .replace(/\.\s*$/, "");

/** @type {Record<string, (n: number, all: boolean, read: boolean) => string>} */
const VERDICT = {
  delivered: (n) =>
    n === 1 ? "has landed and waits for you to settle it" : "have landed and wait for you to settle them",
  "in-flight": (n) => `${n === 1 ? "is" : "are"} in flight`,
  ready: (n, _, read) =>
    `${n === 1 ? "is" : "are"} ready${read ? `, and no effort has taken ${n === 1 ? "it" : "them"}` : ""}`,
  draft: (n, all) => `${n === 1 ? "is" : "are"} still ${n === 1 ? "a draft" : "drafts"}${all ? ", so nothing is ready to build" : ""}`,
  satisfied: (n) => `${n === 1 ? "is" : "are"} satisfied`,
};

/**
 * A spec's answer: how far its stories have come, or, with none, what its contract holds and what is
 * still open. Null when nothing recorded gives one.
 * @param {{
 *   states: string[], questions?: number, efforts?: { position: string | null }[] | null,
 *   status?: string | null, successor?: string | null,
 *   contract?: { goals: number, rules: number, groups: number } | null,
 * }} spec `states` holds one derived state for each story; `efforts` is null when they were not read
 * @returns {{ verdict: string, rest: string } | null}
 */
export function specAnswer({ states, questions = 0, efforts = [], status, successor, contract }) {
  const total = states.length;
  const count = (/** @type {string} */ key) => states.filter((s) => s === key).length;
  const open = questions
    ? `${opening(questions)} ${questions === 1 ? "question is" : "questions are"} still open.`
    : "";
  if (status === "superseded" || status === "archived") {
    const kept = total
      ? `Its ${plural(total, "story", "stories")} ${total === 1 ? "stays" : "stay"} as written.`
      : "Its text stays as written.";
    return {
      verdict:
        status === "archived"
          ? "This spec is archived."
          : successor
            ? `Replaced by ${successor}.`
            : "This spec was replaced.",
      rest: kept,
    };
  }
  if (total) {
    const order = STORY_BANDS.map((b) => b.key).filter(count);
    const lead = order[0];
    const n = count(lead);
    const subject =
      n === total
        ? total === 1
          ? "Its one story"
          : `All ${total} stories`
        : `${n} of ${total} stories`;
    const rest = order.slice(1).map((key) => REST[key](count(key), efforts !== null));
    return {
      verdict: `${subject} ${VERDICT[lead](n, n === total, efforts !== null)}.`,
      rest: [rest.length ? `${cap(listed(rest))}.` : "", open].filter(Boolean).join(" "),
    };
  }
  const done = (efforts ?? []).filter((e) =>
    ["done", "to-settle", "checks-owed"].includes(e.position ?? ""),
  );
  const working = (efforts ?? []).length - done.length;
  const landed = !efforts
    ? ""
    : !efforts.length
      ? "no effort has worked on it"
      : working
        ? `${inline(working)} of its ${plural(efforts.length, "effort")} ${working === 1 ? "is" : "are"} still open`
        : efforts.length === 1
          ? "its one effort is done"
          : `its ${efforts.length} efforts are done`;
  const holds =
    contract && (contract.goals || contract.rules)
      ? `The contract holds ${listed(
          [
            contract.goals ? plural(contract.goals, "goal") : "",
            contract.rules
              ? `${plural(contract.rules, "rule")}${contract.groups > 1 ? ` in ${contract.groups} groups` : ""}`
              : "",
          ].filter(Boolean),
        )}${landed && `, and ${landed}`}.`
      : landed && `${cap(landed)}.`;
  return open
    ? { verdict: open, rest: holds }
    : { verdict: "No question is open.", rest: holds };
}

// ---------- Contract and prose ----------

const ITEM = /^ ?(?:[-*+]|\d+[.)])\s+/;

/** Top-level list items in Markdown, outside code and comments. @param {string | null | undefined} text */
export const itemCount = (text) => proseLines(text).filter((l) => ITEM.test(l)).length;

/**
 * A section split at its `###` headings, each with its own text and item count. Text before the first
 * heading, or a section with none, keeps the section's own name.
 * @param {string | null | undefined} text @param {string} name
 */
export function groupsOf(text, name) {
  const lines = String(text ?? "").split("\n");
  const prose = proseLines(lines);
  /** @type {{ title: string, lines: string[] }[]} */
  const out = [{ title: name, lines: [] }];
  lines.forEach((line, i) => {
    const heading = /^###\s+(.+?)\s*#*\s*$/.exec(prose[i]);
    if (heading) out.push({ title: heading[1].replace(/\s+\^[\w-]+$/, ""), lines: [] });
    else out[out.length - 1].lines.push(line);
  });
  return out
    .map((g) => ({ title: g.title, body: g.lines.join("\n").trim() }))
    .filter((g) => g.body && !/^##\s[^\n]*$/.test(g.body))
    .map((g) => ({ ...g, count: itemCount(g.body) }));
}

/**
 * A whole note split at its `##` headings; text before the first is its opening.
 * @param {string | null | undefined} text
 */
export function sectionsOf(text) {
  const lines = String(text ?? "").split("\n");
  const prose = proseLines(lines);
  /** @type {{ title: string, lines: string[] }[]} */
  const out = [{ title: "Opening", lines: [] }];
  lines.forEach((line, i) => {
    const heading = /^##\s+(.+?)\s*#*\s*$/.exec(prose[i]);
    if (heading) out.push({ title: heading[1].replace(/\s+\^[\w-]+$/, ""), lines: [] });
    else if (!/^#\s/.test(prose[i])) out[out.length - 1].lines.push(line);
  });
  return out
    .map((s) => ({ title: s.title, body: s.lines.join("\n").trim() }))
    .filter((s) => s.body);
}

const TABLE_ROW = /^\s*\|.*\|\s*$/;
const TABLE_RULE = /^\s*\|[\s:|-]+\|\s*$/;
/** A table row as one item: its first cell is the name, after any row number. @param {string} line */
const tableItem = (line) => {
  const [name, ...rest] = line
    .trim()
    .slice(1, -1)
    .split(/(?<!\\)\|/)
    .map((cell) => cell.trim().replaceAll("\\|", "|"))
    .filter((cell, i) => cell && !(i === 0 && /^[\d\s,.–-]+$/.test(cell)));
  return name ? [`**${name.replaceAll("**", "")}.**`, rest.join(". ")].join(" ") : "";
};

/**
 * What a section reports, as rows: each top-level list item, table row or paragraph with a short name,
 * what follows it, and its whole text. Headings are left out, and "None." is nothing.
 * @param {string | null | undefined} text
 */
export function reportItems(text) {
  /** @type {string[][]} */
  const blocks = [];
  const lines = String(text ?? "").split("\n");
  const prose = proseLines(lines);
  let open = false;
  lines.forEach((line, i) => {
    if (/^\s*#{1,6}\s/.test(prose[i]) || (!prose[i].trim() && !line.trim())) {
      // A blank line ends a paragraph, but an indented one still belongs to the item before it.
      open = open && Boolean(lines[i + 1]) && /^\s{2,}\S/.test(lines[i + 1]);
      if (open) blocks[blocks.length - 1].push("");
      return;
    }
    if (TABLE_ROW.test(prose[i])) {
      // A table's head and the rule under it name its columns; every row after them is an item.
      if (!TABLE_RULE.test(line) && !TABLE_RULE.test(lines[i + 1] ?? "")) blocks.push([tableItem(line)]);
      open = false;
      return;
    }
    if (!open || ITEM.test(prose[i])) blocks.push([line]);
    else blocks[blocks.length - 1].push(line);
    open = true;
  });
  return blocks
    .map((block) => {
      const marker = ITEM.exec(block[0])?.[0].length ?? 0;
      const body = [
        block[0].slice(marker).replace(/^\[[ xX]\]\s+/, ""),
        ...block.slice(1).map((l) => l.replace(new RegExp(`^ {0,${marker}}`), "")),
      ]
        .join("\n")
        .trim();
      const { lead, rest } = leadOf(body.replace(/<!--[\s\S]*?-->/g, "").replace(/\s+\^[\w-]+\s*$/, ""));
      return { lead: lead.replace(/[.:]$/, ""), rest, body };
    })
    .filter((item) => item.lead && !/^(none|n\/a|nothing|pending|tbd)( (so far|yet|to report))?[^a-z]*$/i.test(item.lead));
}

// ---------- Stages ----------

/** @type {Record<string, string>} */
const STAGE = {
  scope: "Scope",
  approval: "Approved",
  closed: "Closed",
  pr: "Pull request",
  checks: "Checks",
  review: "Review",
  landed: "Landed",
  owed: "Owed checks",
};
/** @type {Record<string, string>} */
const STEP = {
  scope: "freeze the scope",
  approval: "record the plan approval",
  closed: "close the effort",
  pr: "open a pull request",
  checks: "pass checks",
  review: "settle review",
  landed: "land it",
  owed: "settle owed checks",
};

/**
 * An effort's eight stages from its gates: `done`, `next` (the first still open), `open` after it, or
 * `unread` when the source was not read. Once the work has landed, a change stage left open is history,
 * so only closing it and its owed checks can be next. A plan approval nobody recorded does not hold up a
 * change that is ready to merge, and nor does a `clear` stage, such as checks nobody set up. An archived effort was stopped, so nothing is next.
 * @param {{ key: string, label: string, state: string, detail: string, next?: string, stopped?: boolean, clear?: boolean }[]} gates
 */
export function stages(gates) {
  const landed = gates.some((g) => g.key === "landed" && g.state === "filled");
  const ready = ["closed", "pr", "checks", "review"].every((key) =>
    gates.some((g) => g.key === key && (g.state === "filled" || g.clear)),
  );
  const first = gates.some((g) => g.stopped)
    ? undefined
    : landed
      ? gates.find((g) => (g.key === "closed" || g.key === "owed") && g.state === "hollow")
      : ready
        ? gates.find((g) => g.key === "landed")
        : gates.find((g) => g.state === "hollow" || (g.state === "unknown" && Boolean(g.next)));
  return gates.map((g) => ({
    key: g.key,
    label: STAGE[g.key] ?? g.label,
    detail: g.detail,
    step: g.next ?? STEP[g.key] ?? g.label.toLowerCase(),
    state: g === first ? "next" : g.state === "filled" ? "done" : g.state === "unknown" ? "unread" : "open",
  }));
}

/** "5 of 8 stages done, 2 not read", and the next step in words. @param {ReturnType<typeof stages>} list */
export function stageSummary(list) {
  const done = list.filter((s) => s.state === "done").length;
  const unread = list.filter((s) => s.state === "unread").length;
  return {
    done,
    text: `${done} of ${list.length} stages done${unread ? `, ${unread} not read` : ""}`,
    next: list.find((s) => s.state === "next")?.step ?? null,
  };
}

// ---------- Efforts ----------

/** What kinds of check are owed, in words. @param {{ kind: string }[]} checks */
function kinds(checks) {
  const of = (/** @type {string} */ kind) => checks.filter((c) => c.kind.toLowerCase() === kind).length;
  const walk = of("click-through");
  const decide = of("decision");
  return listed(
    [
      walk ? `${inline(walk)} ${walk === 1 ? "is a walkthrough" : "are walkthroughs"}` : "",
      decide ? `${inline(decide)} ${decide === 1 ? "is a decision" : "are decisions"}` : "",
    ].filter(Boolean),
  );
}

/**
 * An effort's answer: where it is, and what that leaves for you.
 * @param {{
 *   position: string, quiet?: boolean, status?: string | null, now: Date,
 *   pr?: { number: number, isDraft?: boolean, checks?: string } | null, blockers?: string[],
 *   ghRead?: boolean, owedRead?: boolean, tipDate?: string | null, landedAt?: string | null,
 *   checks?: { kind: string }[], unsettled?: number, stories?: number, unchecked?: number,
 *   gitRead?: boolean,
 * }} e
 * @returns {{ verdict: string, rest: string }}
 */
export function effortAnswer(e) {
  const last = ago(e.tipDate, e.now);
  const landed = ago(e.landedAt, e.now);
  const checks = e.checks ?? [];
  const stories = e.unsettled
    ? `${opening(e.unsettled)} of its ${plural(e.stories ?? e.unsettled, "story", "stories")} ${e.unsettled === 1 ? "is" : "are"} still to settle.`
    : "";
  const items = e.unchecked
    ? `${opening(e.unchecked)} closure ${e.unchecked === 1 ? "item is" : "items are"} unchecked.`
    : "";
  const rest = (/** @type {(string | false | null | undefined)[]} */ ...parts) => parts.filter(Boolean).join(" ");
  const commit = last && `Its last commit was ${last}.`;
  switch (e.position) {
    case "in-review": {
      const pr = e.pr ? `#${e.pr.number}` : "Its pull request";
      if (e.pr && !e.blockers?.length)
        return { verdict: "Ready to land.", rest: rest(`${pr} closes this effort, and ${e.pr.checks === "none" ? "no checks were reported" : "its checks pass"}.`, commit) };
      return {
        verdict: "Not ready to land yet.",
        rest: rest(
          e.blockers?.length ? `${pr} is open, but ${listed(e.blockers)}.` : `${pr} is open.`,
          commit,
        ),
      };
    }
    case "on-branch":
      return {
        verdict: e.quiet && last ? `Quiet on its branch since a commit ${last}.` : "In progress on a branch.",
        rest: rest(
          e.ghRead === false ? "Pull requests were not read." : "No pull request is open.",
          !e.quiet && commit,
        ),
      };
    case "landed-open":
      return e.status === "planned"
        ? e.gitRead === false
          ? { verdict: "Planned.", rest: "Branches were not read, so work on it may have begun." }
          : { verdict: "Planned, and not started.", rest: "No branch has work on it." }
        : {
            verdict: `Landed${landed ? ` ${landed}` : ""}, but still marked ${e.status || "open"}.`,
            rest: "Closing it records what it delivered.",
          };
    case "archived":
      return { verdict: "Archived.", rest: "It was stopped before it finished." };
    case "checks-owed": {
      const you = checks.some((c) => humanOnly(c.kind));
      const said = kinds(checks);
      return {
        verdict: `Landed${landed ? ` ${landed}` : ""}, and ${plural(checks.length, "check")} still ${checks.length === 1 ? "waits" : "wait"}${you ? " for you" : ""}.`,
        rest: rest(said && `${cap(said)}.`, stories, items),
      };
    }
    case "to-settle":
      return {
        verdict: `Landed${landed ? ` ${landed}` : ""}, with ${listed(
          [
            e.unsettled ? `${plural(e.unsettled, "story", "stories")} to settle` : "",
            e.unchecked ? `${plural(e.unchecked, "closure item")} unchecked` : "",
          ].filter(Boolean),
        )}.`,
        rest: e.owedRead === false ? "" : "No check is owed.",
      };
    default:
      // The page says once that owed checks were not read; here they are only not claimed.
      return e.owedRead === false
        ? { verdict: `Landed${landed ? ` ${landed}` : ""}, and its record is closed.`, rest: "Every story is settled." }
        : {
            verdict: `Landed${landed ? ` ${landed}` : ""}, and nothing is left.`,
            rest: "Every story is settled, and no check is owed.",
          };
  }
}
