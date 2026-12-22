// What a spec and its stories say, and what the efforts that delivered a story report about it:
// the spec read the spec page and Settle share, and the effort reports a story is weighed against.
import { useGraphQL } from "@rhizome/kit";
import { bareId, deliveredWith, effortReports, pullRequestUrl } from "./lib/model.mjs";
import type { Context, Effort } from "./data.tsx";
import { refArg, type DecisionItem } from "./record-parts.tsx";
import { noteRef } from "./parts.tsx";

export const SPEC_TYPES = [
  "ProcessSpec",
  "ProductSpec",
  "TechnicalSpec",
  "ExperienceSpec",
  "OperationsSpec",
];
export const STORY_TYPES = SPEC_TYPES.filter((t) => t !== "ProcessSpec");

export type Criterion = { summary: string; content?: string | null; verification?: string | null };
export type StoryRead = {
  id: string;
  title: string;
  summary?: string | null;
  status: string;
  acceptanceCriteria?: { criteria?: Criterion[] | null } | null;
};
export type Body = { content?: string | null } | null;
export type SpecRead = {
  title: string;
  ref: { notePath: string; typeName?: string | null };
  id?: string;
  summary?: string;
  specStatus?: string;
  lastUpdated?: string | null;
  successor?: { id: string; title?: string; ref?: { notePath: string } } | null;
  goals?: Body;
  nonGoals?: Body;
  requirements?: Body;
  openQuestions?: Body;
  decisions?: { decisions?: DecisionItem[] | null } | null;
  userStories?: { stories?: StoryRead[] | null } | null;
};

// A section can be required in one spec type and optional in another, and GraphQL rejects
// same-named fields of different nullability across fragments, so each type's fields are aliased
// `<Type>_<field>` and `unalias` folds them back.
const SECTIONS: Record<string, string> = {
  goals: "{ content }",
  nonGoals: "{ content }",
  requirements: "{ content }",
  openQuestions: "{ content }",
  decisions:
    "{ decisions { title status decided question why supersedes by { displayName } ref { ref } } }",
  userStories:
    "{ stories { id title summary status acceptanceCriteria { criteria { summary content verification } } } }",
};
const typed = (t: string) =>
  `... on ${t} { ${Object.entries(SECTIONS)
    .filter(([f]) => f !== "userStories" || STORY_TYPES.includes(t))
    .map(([f, sel]) => `${t}_${f}: ${f} ${sel}`)
    .join(" ")} }`;

export const SPEC_QUERY = `query AgenticEngineeringSpec($ref: String!) {
  node(ref: $ref) {
    title ref { notePath typeName }
    ... on SpecLike { id summary specStatus lastUpdated successor { id ... on Node { title ref { notePath } } } }
    ${SPEC_TYPES.map(typed).join("\n    ")}
  }
}`;

export function unalias(node: Record<string, unknown> | null): SpecRead | null {
  if (!node) return null;
  const out: Record<string, unknown> = { ...node };
  for (const t of SPEC_TYPES)
    for (const f of Object.keys(SECTIONS))
      if (node[`${t}_${f}`] != null) out[f] = node[`${t}_${f}`];
  // Section items carry their block anchor (`^SPEC-1-US2`); the model keys stories by the bare id.
  const stories = (out.userStories as SpecRead["userStories"])?.stories;
  if (stories) out.userStories = { stories: stories.map((st) => ({ ...st, id: bareId(st.id) })) };
  return out as SpecRead;
}

/** One story as its spec holds it, with its criteria: one read of the spec, only while it is open. */
export function useSpecStory(path: string | null | undefined, id: string | undefined) {
  const read = useGraphQL<{ node: Record<string, unknown> | null }>(
    SPEC_QUERY,
    { ref: refArg(noteRef(path ?? "")) },
    { enabled: Boolean(path), partial: true },
  );
  const spec = unalias(read.data?.node ?? null);
  return { read, story: spec?.userStories?.stories?.find((s) => s.id === id) ?? null };
}

/** A criterion's whole list item as Markdown: marker dropped, continuation lines dedented, and
 * the `verification::` hint and, unless `anchors` (for matching by id), block anchors (`^id`) left
 * out. The `summary` field is cut short. */
export function criterionText(content: string, anchors = false) {
  const [first, ...rest] = content.split("\n");
  const indent = first.match(/^\s*[-*+]\s+/)?.[0].length ?? 0;
  return [first.slice(indent), ...rest.map((l) => l.replace(new RegExp(`^ {0,${indent}}`), ""))]
    .filter((l) => !/^\s*verification::/.test(l))
    .map((l) => (anchors ? l : l.replace(/\s+\^[\w-]+\s*$/, "")))
    .join("\n");
}

const REPORT = "actualDelivered { content } deviations { content }";
export type Report = { actualDelivered?: Body; deviations?: Body };
export type EffortReportRead = Report & {
  workLog?: Report | null;
  implementationPlan?: Report | null;
};

/**
 * What the efforts that delivered a story report about it, from their Actual Delivered and
 * Deviations: one aliased read for all of them. A workspace's sections live in its work log or plan.
 */
export function useStoryEvidence(efforts: Effort[], storyId: string) {
  // With no effort the read is disabled; its text still parses.
  const query = !efforts.length
    ? "query AgenticEngineeringStoryEvidence { __typename }"
    : `query AgenticEngineeringStoryEvidence(${efforts.map((_, i) => `$r${i}: String!`).join(", ")}) {
  ${efforts
    .map(
      (_, i) =>
        `e${i}: node(ref: $r${i}) { ... on EffortNote { ${REPORT} } ... on EffortWorkspace { workLog { ${REPORT} } implementationPlan { ${REPORT} } } }`,
    )
    .join("\n  ")}
}`;
  const read = useGraphQL<Record<string, EffortReportRead | null>>(
    query,
    Object.fromEntries(efforts.map((e, i) => [`r${i}`, refArg(noteRef(e.path))])),
    { enabled: efforts.length > 0, partial: true },
  );
  // A failed read, or an effort it could not reach, is unknown: never "the report does not name it".
  // A disabled read stays pending, so with no effort there is nothing to wait for.
  const pending = efforts.length > 0 && read.isPending;
  const reports = pending
    ? []
    : effortReports(read.isError ? null : read.data, efforts, storyId, read.partialErrors);
  return { read, pending, reports, retry: () => void read.refetch() };
}

export type Evidence = ReturnType<typeof useStoryEvidence>;

/** The first pull request that delivered an effort ("#201"), or null when none is on record. */
export function deliveryPr(effort: Effort, ctx: Context): string | null {
  const raw: string | undefined = deliveredWith(effort, ctx).pullRequests[0];
  const n = raw ? /(\d+)\D*$/.exec(raw)?.[1] : null;
  return n ? `#${n}` : (raw ?? null);
}

/** The first pull request that delivered an effort as a link, or null when no URL can be known. */
export function deliveryPrUrl(effort: Effort, ctx: Context): string | null {
  return pullRequestUrl(deliveredWith(effort, ctx).pullRequests[0], ctx);
}

/**
 * Every exception the efforts record for a story, whether any reports a partial delivery, and whether
 * any report could not be read. When `unavailable`, absent exceptions mean nothing.
 */
export function reported(evidence: Evidence) {
  return {
    exceptions: evidence.reports.flatMap((r) =>
      r.deviations.map((text: string) => ({ effort: r.effort as Effort, text })),
    ),
    partial: evidence.reports.some((r) => r.partial),
    unavailable: evidence.reports.some((r) => r.unavailable),
  };
}

const SUMMARY_QUERY = `query AgenticEngineeringOpenRecord($ref: String!) {
  node(ref: $ref) {
    ... on SpecLike { summary }
    ... on Effort { summary }
    ... on EffortNote { ${REPORT} }
    ... on EffortWorkspace { workLog { ${REPORT} } implementationPlan { ${REPORT} } }
  }
}`;
type Opened = EffortReportRead & { summary?: string | null };

/** The open record's own words, its summary and what it delivered: one read, only while it is open. */
export function useOpenRecordRead(path: string | null | undefined) {
  const read = useGraphQL<{ node: Opened | null }>(
    SUMMARY_QUERY,
    { ref: refArg(noteRef(path ?? "")) },
    { enabled: Boolean(path), partial: true },
  );
  const node = read.data?.node ?? null;
  const from =
    node?.actualDelivered || node?.deviations ? node : (node?.workLog ?? node?.implementationPlan);
  return {
    read,
    summary: node?.summary ?? null,
    delivered: from?.actualDelivered?.content ?? null,
    deviations: from?.deviations?.content ?? null,
  };
}
