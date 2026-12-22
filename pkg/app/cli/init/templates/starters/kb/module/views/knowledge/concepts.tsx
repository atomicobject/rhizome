// Every topic, with how many claims it holds and how they are cited. The open topic's leaf has its
// claims by kind; `kb.concept` is the whole record.
import { useMemo } from "react";
import {
  Empty,
  Ledger,
  Row,
  Section,
  sectionStatus,
  useLedgerSelection,
  usePageNavigation,
  useViewParams,
} from "@rhizome/kit";
import { COVERAGE } from "./lib/knowledge.ts";
import type { Coverage, RecordLink } from "./lib/knowledge.ts";
import { conceptCite } from "./lib/cite.ts";
import type { OConcept } from "./lib/site.ts";
import { useListEvidence, type ListData } from "./list-data.ts";
import { useSavedAnalysis } from "./data.tsx";
import { Filters, NoMatch, Page, useFilters, useMembership } from "./parts.tsx";
import { CoverageBar, TopicLeaf } from "./leaves.tsx";
import { Rule } from "./sheet.tsx";
import { plural, useSite } from "./site/data.tsx";

/** A concept by its title, as the topic map and its page name it; the headline is its meaning. */
const conceptTitle = (c: RecordLink) => c.name || c.title;
const meaning = (c: RecordLink) =>
  c.headline && c.headline !== conceptTitle(c) ? c.headline : undefined;

/** The one gap this list holds (its rule lives with the others in `lib/site.ts`). */
const NO_MEMBERS = "concept-no-members";

const PASSAGE: Coverage = "Recorded passage";
/** How many of a topic's claims cite recorded words, quiet when they all do. */
const Cited = ({ n, of }: { n: number; of: number }) =>
  n === of ? <span className="ak-none">All</span> : <span>{`${n} of ${of}`}</span>;

/** What the kb scripts last saved for a topic, as they wrote it. Nothing here recalculates it. */
function SavedOutput({ id }: { id?: string | null }) {
  const saved = useSavedAnalysis();
  const entry = id ? saved.data?.concepts[id] : undefined;
  if (entry == null) return null;
  const meta = saved.data?.meta;
  return (
    <Section title="Saved analysis">
      <dl className="ak-saved">
        {Object.entries(typeof entry === "object" ? entry : { Value: entry }).map(([k, v]) => (
          <div key={k}>
            <dt>{k}</dt>
            <dd>{typeof v === "object" ? JSON.stringify(v) : String(v)}</dd>
          </div>
        ))}
      </dl>
      <p className="ak-state">
        As of {meta?.asOf || "a date it does not record"}
        {meta?.builder && `, by ${meta.builder}`}
      </p>
    </Section>
  );
}

/** How the foot says how many claims cite which way. */
const CITED: Record<Coverage, string> = {
  "Recorded passage": "with a recorded passage",
  "Unsupported locator": "with a passage that cannot be shown",
  "Document only": "naming only a document",
  "Unresolved source/locator": "with a passage that was not found",
  "No source": "with no source",
};

function List({ data, partial }: { data: ListData; partial?: string }) {
  const filters = useFilters(),
    { sort } = useViewParams(),
    { setViewParams } = usePageNavigation(),
    { site } = useSite(),
    { members } = useMembership(data);
  const [key, direction] = (typeof sort === "string" && sort ? sort : "title-asc").split("-");
  const evidence = useListEvidence(data, data.assertion);
  const coverageOf = evidence.data?.coverage;
  const count = (paths: readonly string[]) => {
    const counts = new Map<Coverage, number>();
    if (coverageOf)
      for (const path of paths) {
        const state = coverageOf.get(path);
        if (state) counts.set(state, (counts.get(state) ?? 0) + 1);
      }
    return counts;
  };
  const claims = (c: RecordLink) => members.get(c.path) ?? [];
  const rows = useMemo(() => {
    const find = filters.find.toLocaleLowerCase().trim();
    const factor = direction === "desc" ? -1 : 1;
    return data.concept
      .filter(
        (c) =>
          (!filters.concept || c.path === filters.concept) &&
          (!filters.gap || (filters.gap === NO_MEMBERS && !members.get(c.path)?.length)) &&
          `${conceptTitle(c)} ${c.headline ?? ""} ${c.kbId ?? ""}`
            .toLocaleLowerCase()
            .includes(find),
      )
      .sort(
        (a, b) =>
          (key === "claims"
            ? (claims(a).length - claims(b).length) * factor
            : conceptTitle(a).localeCompare(conceptTitle(b)) * factor) ||
          conceptTitle(a).localeCompare(conceptTitle(b)) ||
          a.path.localeCompare(b.path),
      );
  }, [data.concept, members, filters.find, filters.concept, filters.gap, key, direction]);
  const selection = useLedgerSelection({ ids: rows.map((c) => c.path), param: "record" });
  const open = rows.find((c) => c.path === selection.selected);
  const totals = count(data.assertion.map((a) => a.path));
  const head = (field: string, first: string) => ({
    sort:
      key === field
        ? direction === "desc"
          ? ("descending" as const)
          : ("ascending" as const)
        : undefined,
    onSort: () =>
      setViewParams({
        sort: `${field}-${key === field ? (direction === "desc" ? "asc" : "desc") : first}`,
      }),
  });
  return (
    <Ledger
      label="Concepts"
      what="concepts"
      partial={
        partial ?? (evidence.error ? "How the claims are cited could not be read." : undefined)
      }
      onRetry={evidence.error ? () => void evidence.refetch() : undefined}
      answer={
        <>
          <Filters data={data} topics={false} count={rows.length} unit="concept" />
          {filters.gap && (
            <Rule>
              {filters.gap === NO_MEMBERS
                ? "No claim links these concepts, and they link no claim."
                : `No concept gap is named ${filters.gap}.`}
            </Rule>
          )}
        </>
      }
      columns={[
        { label: "Concept", ...head("title", "asc") },
        { label: "With a passage", width: "104px", align: "end", narrow: "hide" },
        { label: "Related", width: "66px", align: "end", narrow: "hide" },
        { label: "Claims", width: "66px", align: "end", ...head("claims", "desc") },
      ]}
      markWidth={0}
      selection={selection}
      foot={
        coverageOf &&
        data.assertion.length > 0 && (
          <>
            {plural(data.assertion.length, "claim")} in all:{" "}
            {COVERAGE.filter((c) => totals.get(c))
              .map((c) => `${totals.get(c)!.toLocaleString("en-US")} ${CITED[c]}`)
              .join(", ")}
            . A claim can belong to several concepts.
          </>
        )
      }
      leaf={
        open &&
        site && (
          <TopicLeaf
            key={open.path}
            topic={site.byPath.get(open.path) as OConcept}
            site={site}
            cited={
              claims(open).length > 0 && (
                <Section
                  title="How its claims are cited"
                  info="What each claim's origin citation points at, not whether the claim is true."
                  status={sectionStatus(evidence)}
                  what="its citations"
                >
                  {() => <CoverageBar counts={count(claims(open))} />}
                </Section>
              )
            }
          >
            <SavedOutput id={open.kbId} />
          </TopicLeaf>
        )
      }
    >
      {rows.map((c) => {
        const paths = claims(c);
        const related = site?.related.get(c.path)?.length;
        return (
          <Row
            key={c.path}
            id={c.path}
            node={c.ref}
            view="kb.concept"
            title={conceptTitle(c)}
            detail={meaning(c)}
            {...conceptCite(
              { id: c.path, title: conceptTitle(c), headline: c.headline, members: paths.length },
              { claims: paths },
            )}
          >
            {coverageOf && paths.length > 0 ? (
              <Cited n={count(paths).get(PASSAGE) ?? 0} of={paths.length} />
            ) : null}
            {related || null}
            {paths.length || <span className="ak-none">None</span>}
          </Row>
        );
      })}
      {rows.length === 0 &&
        (data.concept.length ? (
          <NoMatch what="concepts" />
        ) : (
          <Empty title="No concepts yet">
            A concept groups the claims about one topic. The kb skill adds them as it ingests
            sources.
          </Empty>
        ))}
    </Ledger>
  );
}
const ABOUT = "Each topic the KB keeps, its claims, and what their origin citations point at.";
export default function Concepts() {
  return (
    <Page title="Concepts" about={ABOUT} concepts>
      {(state) => <List {...state} />}
    </Page>
  );
}
