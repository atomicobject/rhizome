import { contextOf } from "./lib/contexts.ts";
import {
  Count,
  Fact,
  Facts,
  NodeLink,
  Section,
  sectionStatus,
  usePageNavigation,
  workspaceViewHref,
} from "@rhizome/kit";
import { COVERAGE, filterAssertions } from "./lib/knowledge.ts";
import { useListEvidence, type ListData } from "./list-data.ts";
import type { RecordLink } from "./lib/knowledge.ts";
import { useSavedAnalysis } from "./data.tsx";
import { Empty, Filters, Fold, Page, useFilters, useMembership } from "./parts.tsx";
import "./records.css";

/** A concept by its title, as the topic map and its page name it; the headline is its meaning. */
const conceptTitle = (c: RecordLink) => c.name || c.title;
const meaning = (c: RecordLink) =>
  c.headline && c.headline !== conceptTitle(c) ? c.headline : undefined;

function ConceptLink({ c }: { c: RecordLink }) {
  return (
    <NodeLink className="link-title" node={c.ref} view="kb.concept">
      {conceptTitle(c)}
    </NodeLink>
  );
}

/** The one gap this list holds (its rule lives with the others in `lib/site.ts`). */
const NO_MEMBERS = "concept-no-members";

const COVERAGE_SERIES = ["link", 2, 3, 5, 6] as const;

/** A concept's member assertions, as the assertion list filtered to it. */
function AssertionsLink({ c, n }: { c: RecordLink; n: number }) {
  const { openView } = usePageNavigation();
  return (
    <a
      className="text-link hover:underline"
      href={workspaceViewHref("kb.assertions", contextOf("kb.assertions"), {
        concept: c.path,
      })}
      onClick={(e) => {
        if (e.ctrlKey || e.metaKey) return;
        e.preventDefault();
        openView("kb.assertions", contextOf("kb.assertions"), { concept: c.path });
      }}
      aria-label={`Browse ${n} ${n === 1 ? "assertion" : "assertions"} for ${conceptTitle(c)}`}
    >
      <Count>{n}</Count> {n === 1 ? "assertion" : "assertions"}
    </a>
  );
}

function ConceptsBody({ data }: { data: ListData }) {
  const filters = useFilters(),
    saved = useSavedAnalysis(),
    { members, conceptsOf } = useMembership(data);
  const assertions = filterAssertions(data.assertion, "", filters.concept, conceptsOf);
  const coverage = useListEvidence(data, assertions);
  const visible = data.concept.filter(
    (c) =>
      (!filters.concept || c.path === filters.concept) &&
      (!filters.gap || (filters.gap === NO_MEMBERS && !members.get(c.path)?.length)) &&
      (!filters.find ||
        `${conceptTitle(c)} ${c.headline ?? ""} ${c.kbId ?? ""}`
          .toLocaleLowerCase()
          .includes(filters.find.toLocaleLowerCase())),
  );
  const inScope = new Set(assertions.map((a) => a.path));
  const totals = COVERAGE.map((label) => ({
    label,
    count: assertions.filter((a) => coverage.data?.coverage?.get(a.path) === label).length,
  }));
  return (
    <>
      <Filters data={data} />
      {filters.gap && (
        <p className="ak-filter-note">
          {filters.gap === NO_MEMBERS
            ? "Showing concepts with no member assertions: no assertion links the concept, and the concept links no assertion."
            : `No concept gap is named ${filters.gap}.`}
        </p>
      )}
      <Facts note="A claim can belong to several concepts; the total counts it once.">
        <Fact value={assertions.length}>
          {assertions.length === 1 ? "assertion" : "assertions"} in scope
        </Fact>
        <Fact value={visible.length}>{visible.length === 1 ? "concept" : "concepts"} shown</Fact>
      </Facts>
      <Section title="Concepts" count={visible.length}>
        {visible.length ? (
          <ul className="akl-concepts">
            {visible.map((c) => {
              const n = (members.get(c.path) ?? []).filter((p) => inScope.has(p)).length;
              const related = c.relatedConceptsSection?.relatedConcepts.length || 0;
              return (
                <li key={c.path}>
                  <div>
                    <ConceptLink c={c} />
                    {meaning(c) && <p className="akl-meaning">{meaning(c)}</p>}
                  </div>
                  <span className="akl-counts">
                    <AssertionsLink c={c} n={n} /> · {related} related
                  </span>
                </li>
              );
            })}
          </ul>
        ) : (
          <Empty />
        )}
      </Section>
      <Section
        title="Origin-citation coverage by concept"
        caption="Locator coverage of one origin citation per assertion: where each claim's citation points, not whether the claim is true."
        status={sectionStatus(coverage)}
        what="locator coverage"
      >
        {() => (
          <>
            <div className="ak-coverage-legend flex flex-wrap gap-x-5 gap-y-2 text-sm">
              {totals.map(({ label, count }, i) => (
                <span key={label}>
                  <span
                    className="inline-block h-2 w-2 mr-1"
                    style={{ background: `var(--series-${COVERAGE_SERIES[i]})` }}
                    aria-hidden="true"
                  />
                  {label} <Count>{count}</Count>
                </span>
              ))}
            </div>
            <div className="ak-table-wrap">
              <table className="ak-table" role="table">
                <thead role="rowgroup">
                  <tr role="row">
                    <th role="columnheader" scope="col">
                      Concept
                    </th>
                    <th role="columnheader" scope="col">
                      Assertions
                    </th>
                    {COVERAGE.map((s) => (
                      <th role="columnheader" scope="col" key={s}>
                        {s}
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody role="rowgroup">
                  {visible.map((c) => {
                    const rows = (members.get(c.path) ?? []).filter((path) => inScope.has(path));
                    const counts = COVERAGE.map(
                      (label) => rows.filter((path) => coverage.data?.coverage?.get(path) === label).length,
                    );
                    return (
                      <tr key={c.path} role="row">
                        <td role="cell">
                          <ConceptLink c={c} />
                          {rows.length > 0 && (
                            <div
                              className="ak-coverage"
                              role="img"
                              aria-label={COVERAGE.map((s, i) => `${counts[i]} ${s}`).join(", ")}
                            >
                              {counts.map(
                                (n, i) =>
                                  n > 0 && (
                                    <span
                                      key={i}
                                      style={{
                                        flex: n,
                                        background: `var(--series-${COVERAGE_SERIES[i]})`,
                                      }}
                                    />
                                  ),
                              )}
                            </div>
                          )}
                        </td>
                        <td role="cell">
                          <AssertionsLink c={c} n={rows.length} />
                        </td>
                        {counts.map((n, i) => (
                          <td key={COVERAGE[i]} role="cell" data-label={COVERAGE[i]}>
                            <Count>{n}</Count>
                          </td>
                        ))}
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          </>
        )}
      </Section>
      <Fold title="Saved concept output" defaultOpen={false}>
        <p className="ak-footnote">
          Saved output only, with its date. This presentation does not calculate rollups.
        </p>
        {saved.data ? (
          <>
            <p className="text-sm">
              As of {saved.data.meta.asOf || "Not recorded"} ·{" "}
              {saved.data.meta.builder || "Builder not recorded"} · .kb/index/kb-weights.json
            </p>
            {visible.map((c) => {
              const entry = c.kbId && saved.data?.concepts[c.kbId];
              return (
                <div key={c.path} className="ak-observation">
                  <NodeLink node={c.ref}>{conceptTitle(c)}</NodeLink>
                  <pre className="whitespace-pre-wrap text-xs">
                    {entry ? JSON.stringify(entry, null, 2) : "Not in snapshot"}
                  </pre>
                </div>
              );
            })}
          </>
        ) : (
          <p>Unavailable: .kb/index/kb-weights.json. This is not a clean result.</p>
        )}
      </Fold>
    </>
  );
}
export default function Concepts() {
  return <Page concepts>{({ data }) => <ConceptsBody data={data} />}</Page>;
}
