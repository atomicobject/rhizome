// Curation's Gaps & drift tab: what is out of step, and what the notes leave out, as one list of
// records to fix. Every request names its records and goes to chat.
import { useEffect } from "react";
import type { ReactNode } from "react";
import { Answer, Empty, sectionStatus, useMarkReady } from "@rhizome/kit";
import { capital, plural, words } from "./lib/labels.ts";
import { GAPS, gap } from "./lib/site.ts";
import type { OAssertion, OSource, Root, Site } from "./lib/site.ts";
import { cmp } from "./lib/kinds.ts";
import { incompleteNote, label, useSite } from "./site/data.tsx";
import { driftFoot, useDrift } from "./attention.tsx";
import { KindMark, PageLink, RecordLeaf, TypeMark } from "./leaves.tsx";
import { Problems } from "./problems.tsx";
import type { Problem, ProblemGroup } from "./problems.tsx";

const list = (lines: string[]) => lines.map((l) => `- ${l}`).join("\n");
// ---- What the notes leave out

/** What each gap asks for, in the words a request sends. */
const GAP_ASK: Record<string, string> = {
  "assertion-no-concept":
    "Link each of these assertions to the concept it belongs to, or say why none fits",
  "concept-no-members": "Link member assertions to each of these concepts, or propose retiring it",
  "source-no-recorded-date":
    "Record an ISO sourceDate on each of these sources, from its file name or its text",
  "source-no-extraction":
    "Extract assertions from each of these sources and record extractedAssertionIds",
  "extraction-unresolved":
    "Fix the extractedAssertionIds in these sources that resolve to no assertion, or to several",
  "confidence-other":
    "Set the stored confidence on each of these assertions to validated, hypothesis, or guess",
  "kind-conflict": "Make kind and assertionKind agree on each of these assertions",
};
type Gap = NonNullable<ReturnType<typeof gap>>;
const gapRequest = (def: Gap, items: string[]) =>
  `${def.command ? `${def.command} ` : ""}${GAP_ASK[def.id] ?? `Close the gap "${def.label}"`} (gap: ${def.label}; rule: ${def.rule})\n${list(items)}`;
const LIST_NAME = { assertions: "Claims", concepts: "Topics", sources: "Sources" };

/** What one record's gap is, where records in the same band differ. */
function gapDetail(site: Site, id: string, r: Root) {
  const a = r as OAssertion;
  switch (id) {
    case "source-no-recorded-date": {
      const d = site.dates.get(r.path);
      return d?.unreadable
        ? "Records a date that cannot be read"
        : d?.basis === "file"
          ? "Dated only by its file name"
          : "No date at all";
    }
    case "extraction-unresolved": {
      const n = site.extraction.get(r.path)?.unresolved.length ?? 0;
      return `${n} of ${plural((r as OSource).extractedAssertionIds?.length ?? n, "extracted claim")} ${n === 1 ? "matches" : "match"} nothing`;
    }
    case "confidence-other":
      return a.confidence ? `Recorded as “${a.confidence}”` : "None recorded";
    case "kind-conflict":
      return `Recorded as ${words(a.kind)} and as ${words(a.legacyKind)}`;
  }
}

function gapGroups(site: Site): ProblemGroup[] {
  const all = GAPS.map((def) => gap(site, def.id)!).filter((g) => g.count > 0);
  return all
    .filter((g) => !g.sub)
    .map((g) => {
      const page = `ao-kb.${g.list}`;
      // The kinds of undated source each have their own list.
      const parts = g.id === "source-no-recorded-date" ? all.filter((s) => s.sub) : [];
      const values = "values" in g && g.values ? Object.entries(g.values) : [];
      const why: ReactNode = (
        <>
          {g.rule}
          {parts.length > 0 && " All of them: "}
          {parts.map((s, i) => (
            <span key={s.id}>
              {i > 0 && ", "}
              <PageLink view={page} params={{ gap: s.id }}>
                {s.label}
              </PageLink>{" "}
              {s.count}
            </span>
          ))}
          {parts.length > 0 && "."}
          {values.length > 0 &&
            ` Recorded values: ${values
              .sort((a, b) => b[1] - a[1] || cmp(a[0], b[0]))
              .map(([v, n]) => `${v} ${n}`)
              .join(", ")}.`}
        </>
      );
      return {
        id: g.id,
        title: g.label,
        why,
        link: (
          <PageLink view={page} params={{ gap: g.id }}>
            {LIST_NAME[g.list]}
          </PageLink>
        ),
        ask: { label: `Fix all ${g.items.length}`, text: gapRequest(g, g.items) },
        rows: g.items.map((path): Problem => {
          const r = site.byPath.get(path)!;
          return {
            id: `${g.id}:${path}`,
            name: label(r),
            mark:
              g.list === "assertions" ? (
                <KindMark kind={(r as OAssertion).kind} />
              ) : (
                <TypeMark type={g.list === "concepts" ? "Concept" : "Source"} />
              ),
            detail: gapDetail(site, g.id, r),
            task: { label: "Fix", prompt: gapRequest(g, [path]) },
            leaf: (about) => <RecordLeaf path={path} site={site} {...about} />,
          };
        }),
      };
    });
}

export function GapsTab() {
  const { query, site } = useSite();
  const drift = useDrift(site);
  const markReady = useMarkReady();
  // One list, so it waits for both reads; a drift read that failed leaves out its own rows and
  // says so.
  const settled = !drift.query.isPending;
  const status = settled
    ? sectionStatus(query)
    : sectionStatus(query, { ...query, isPending: true });
  useEffect(() => {
    if (site && settled) markReady();
  }, [site, settled, markReady]);
  const gaps = site ? gapGroups(site) : [];
  const steps = drift.groups.filter((g) => !g.settled);
  const count = (groups: ProblemGroup[]) => groups.reduce((n, g) => n + g.rows.length, 0);
  const failed = drift.query.error;
  const notes = [
    site && incompleteNote(site),
    failed && `What is out of step could not be read: ${failed.message}`,
    ...drift.notes,
  ].filter((note) => typeof note === "string");
  const [first, ...rest] = [
    count(steps) > 0 &&
      `${plural(count(steps), "record")} ${count(steps) === 1 ? "is" : "are"} out of step`,
    count(gaps) > 0 &&
      `${plural(count(gaps), "gap")} ${count(gaps) === 1 ? "is" : "are"} left in the notes`,
  ].filter((part) => typeof part === "string");
  return (
    <Problems
      label="Gaps and drift"
      what="gaps and drift"
      groups={[...steps, ...gaps, ...drift.groups.filter((g) => g.settled)]}
      status={status}
      partial={notes.length > 0 && notes.join(" ")}
      onRetry={failed ? () => void drift.query.refetch() : drift.onRetry}
      answer={
        settled &&
        first && (
          <Answer verdict={`${first}.`}>
            {rest.length > 0 && `${capital(rest.join(", and "))}.`}
            {drift.reading && " Still comparing the product model."}
          </Answer>
        )
      }
      foot={driftFoot(drift)}
    >
      <Empty
        title={drift.whole && !notes.length ? "Nothing to fix" : "Nothing found in what was read"}
      >
        Every artifact and model file was synced after the claims it cites, and every link leads
        somewhere.
      </Empty>
    </Problems>
  );
}
