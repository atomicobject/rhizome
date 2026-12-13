// How the All notes Briefing lays out validation findings and recent notes. Pure.
//
// - issueSections(groups): issue groups by check and code, most findings
//   first, each split into the variants worth naming and the rest folded.
// - issueLead(sections, total): the sentence that names the largest case, and
//   the case a reader should review first.
// - recentGroups(notes, labels): the newest notes by type, with small types
//   folded into one "other notes" row.
import { issueKind } from "./issue-text.ts";
import type { IssueGroup, RecentNote } from "./workspace-activity.ts";

/** Variants named before the rest fold into one row. */
export const LEADERS = 3;

/** One check and code's findings, as the All notes Briefing lists them. */
export type IssueSection = {
  key: string;
  check: string;
  code: string | null;
  issueCount: number;
  /** Variants that stand out: each holds more findings than every variant after it. */
  leaders: IssueGroup[];
  /** The remaining variants and the code's roll-up row, behind one "Show" row. */
  folded: IssueGroup[];
  /** The code's variant-free findings, when it has any. */
  rest: IssueGroup | null;
};

/**
 * Issue groups by check and code, most findings first. Leading variants stay
 * named while each holds more findings than the next; the rest fold, unless
 * two or fewer would, which then stay rows of their own.
 */
export function issueSections(groups: readonly IssueGroup[]): IssueSection[] {
  const sections = new Map<string, IssueSection & { variants: IssueGroup[] }>();

  for (const group of groups) {
    const key = `${group.check}\u0000${group.code ?? ""}`;

    const section = sections.get(key) ?? {
      key,
      check: group.check,
      code: group.code,
      issueCount: 0,
      leaders: [],
      folded: [],
      rest: null,
      variants: [],
    };

    section.issueCount += group.issueCount;

    if (group.variant !== null || group.otherVariants > 0) section.variants.push(group);
    else section.rest = group;
    sections.set(key, section);
  }

  return [...sections.values()]
    .map(({ variants, ...section }) => {
      // The roll-up row of a code with over 25 variants always folds.
      const named = variants
        .filter((group) => group.variant !== null)
        .sort((a, b) => b.issueCount - a.issueCount);

      const rollups = variants.filter((group) => group.variant === null);
      let lead = 0;

      while (
        lead < Math.min(LEADERS, named.length) &&
        named[lead].issueCount > (named[lead + 1]?.issueCount ?? 0)
      )
        lead += 1;

      const folded = [...named.slice(lead), ...rollups];

      if (folded.length <= 2 && rollups.length === 0) lead = named.length;

      return {
        ...section,
        leaders: named.slice(0, lead),
        folded: lead === named.length ? rollups : folded,
      };
    })
    .sort((a, b) => b.issueCount - a.issueCount);
}

/** How many findings and variants the folded rows hold. */
export function foldedCounts(section: IssueSection) {
  const issues = section.folded.reduce((sum, group) => sum + group.issueCount, 0);

  const variants = section.folded.reduce(
    (sum, group) => sum + (group.variant === null ? group.otherVariants : 1),
    0,
  );

  // A roll-up holds several names in one count, each with at least one finding.
  const most = (group: IssueGroup) =>
    group.variant === null ? group.issueCount - group.otherVariants + 1 : group.issueCount;

  const singles = section.folded.every((group) => most(group) === 1);

  /** The most findings any one folded name can hold. */
  const perName = Math.max(0, ...section.folded.map(most));

  return { issues, variants, singles, perName };
}

export type IssueLead = {
  /** "Half of the findings", "Most of the findings", "12 of the 40 findings". */
  share: string;
  /** What the case's variant names: "type". */
  noun: string;
  /** The case to review first, when one holds a large share. */
  focus: IssueGroup | null;
  /** The sentence after the case: what to check before changing all of it. */
  advice: string;
  /** With no single large case: the checks that found issues, as a sentence. */
  summary: string;
};

/** A quarter of everything in one case of several findings is worth naming. */
const FOCUS_SHARE = 0.25;

export function issueLead(sections: readonly IssueSection[], total: number): IssueLead {
  const top = sections[0];
  const focus = top?.leaders[0];
  const kind = top ? issueKind(top.check, top.code) : null;

  const summary =
    sections.length === 1 && kind
      ? `Every finding is one kind: ${kind.title.toLowerCase()}. ${kind.about}`
      : `${sections.length} checks found issues: ${listWords(
          sections.map((section) => {
            const each = issueKind(section.check, section.code);

            return `${section.issueCount} ${(section.issueCount === 1 ? each.one : each.title).toLowerCase()}`;
          }),
        )}.`;

  if (!kind || !focus || focus.issueCount < 2 || focus.issueCount < total * FOCUS_SHARE)
    return { share: "", noun: "", focus: null, advice: "", summary };

  const ratio = focus.issueCount / total;

  const share =
    ratio >= 0.45 && ratio <= 0.55
      ? "Half of the findings"
      : ratio > 0.55
        ? "Most of the findings"
        : `${focus.issueCount} of the ${total} findings`;

  return {
    share,
    noun: kind.variantNoun[0].replace(/ name$/, ""),
    focus,
    advice: kind.advice(focus.issueCount),
    summary,
  };
}

/** "a, b and c". */
export function listWords(words: readonly string[]) {
  return words.length > 1 ? `${words.slice(0, -1).join(", ")} and ${words.at(-1)}` : words[0];
}

export type RecentGroup = {
  key: string;
  /** The type the notes share; null for the row of other notes. */
  type: string | null;
  notes: RecentNote[];
};

/** Notes of one type this many or more among the newest get their own row. */
export const RECENT_TYPE_ROW = 3;

/**
 * The newest notes by type, in order of each type's newest note; types with
 * fewer than `RECENT_TYPE_ROW` notes share one row at the end. With no type
 * large enough, returns null and the notes list one by one.
 */
export function recentGroups(notes: readonly RecentNote[]): RecentGroup[] | null {
  const byType = new Map<string, RecentNote[]>();

  for (const note of notes) {
    const key = note.type ?? "";
    byType.set(key, [...(byType.get(key) ?? []), note]);
  }

  const rows: RecentGroup[] = [];
  const other: RecentNote[] = [];

  for (const [type, list] of byType) {
    if (type && list.length >= RECENT_TYPE_ROW) rows.push({ key: type, type, notes: list });
    else other.push(...list);
  }

  if (!rows.length) return null;

  if (other.length)
    rows.push({
      key: "",
      type: null,
      notes: other.sort((a, b) => (b.updatedAt ?? 0) - (a.updatedAt ?? 0)),
    });

  return rows;
}
