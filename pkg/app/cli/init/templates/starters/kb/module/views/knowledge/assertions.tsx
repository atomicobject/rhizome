import { useMemo } from "react";
import type { MouseEvent } from "react";
import {
  Count,
  Section,
  SectionBody,
  StatusMark,
  sectionStatus,
  usePageNavigation,
  useViewParams,
  workspaceViewHref,
} from "@rhizome/kit";
import { COVERAGE, claimText, name } from "./lib/knowledge.ts";
import { useListEvidence, type ListData } from "./list-data.ts";
import type { Assertion } from "./lib/knowledge.ts";
import type { Edge } from "./lib/relations.ts";
import { GAPS, assertionFilter, gap } from "./lib/site.ts";
import type { OAssertion, Site } from "./lib/site.ts";
import { NO_KIND, breakdown } from "./lib/kinds.ts";
import { inProduct, knowledgeProducts, nameMatches } from "./lib/decisions.ts";
import { DateValue, Empty, Filters, Page, Record, StatusBadges, useFilters } from "./parts.tsx";
import { contextOf, useKbFacts, useSite } from "./site/data.tsx";
import { comparisonRows, pairFor, replacements, shortDate } from "./lib/replacements.ts";
import { DecisionPanel, ModeSwitch, ReplacementLine, modeOf, useModeHeader } from "./decision.tsx";

/** US4: one line of counts for the rows shown. Each raw kind and stored-confidence count sets
 * its param and keeps the list's other filters, so the list it opens has that count. */
function Breakdown({ rows }: { rows: OAssertion[] }) {
  const { setViewParams } = usePageNavigation();
  const params = useViewParams();
  const b = breakdown(rows);
  if (!rows.length) return null;
  const link = (patch: Record<string, string>) => ({
    href: workspaceViewHref("kb.assertions", contextOf("kb.assertions"), {
      ...params,
      ...patch,
    }),
    onClick: (e: MouseEvent) => {
      if (e.metaKey || e.ctrlKey || e.shiftKey) return;
      e.preventDefault();
      setViewParams(patch);
    },
  });
  return (
    <p className="ak-breakdown">
      {b.groups.map((g) => (
        <span key={g.id} className="ak-breakdown-group">
          <i
            className="ak-swatch"
            style={{ background: `var(--kind-${g.id})` }}
            aria-hidden="true"
          />
          <b>
            {g.label} {g.count.toLocaleString("en-US")}
          </b>
          :{" "}
          {g.kinds.map((k, i) => (
            <span key={k.kind ?? ""}>
              {i > 0 && ", "}
              {k.kind ? (
                <a className="ak-breakdown-link" {...link({ assertionKind: k.kind })}>
                  {k.kind} {k.count.toLocaleString("en-US")}
                </a>
              ) : (
                `${NO_KIND} ${k.count}`
              )}
            </span>
          ))}
        </span>
      ))}
      <span className="ak-breakdown-group">
        <b>Stored confidence</b>:{" "}
        {b.confidence.map((c, i) => (
          <span key={c.value}>
            {i > 0 && ", "}
            {c.count ? (
              <a className="ak-breakdown-link" {...link({ confidence: c.value })}>
                {c.value} {c.count.toLocaleString("en-US")}
              </a>
            ) : (
              `${c.value} 0`
            )}
          </span>
        ))}
      </span>
    </p>
  );
}

/** What the R2a params other than find and concept narrow the list to. */
function ParamNote({ site }: { site: Site }) {
  const f = useFilters();
  const g = f.gap ? gap(site, f.gap) : undefined;
  // Kind and confidence show as chips in the filter bar; a gap also states its rule here.
  const parts = [
    f.gap &&
      (g && GAPS.find((d) => d.id === f.gap)?.list === "assertions"
        ? `${g.label}: ${g.rule}`
        : `no assertion gap is named ${f.gap}`),
  ].filter(Boolean);
  return parts.length ? <p className="ak-filter-note">Showing {parts.join(" · ")}</p> : null;
}

const columns = [
  ["title", "Assertion"],
  ["kind", "Kind"],
  ["confidence", "Stored confidence"],
  ["sources", "Sources / citation state"],
  ["updatedAt", "Updated"],
];
/** Columns hidden when every row shown reads the same, with the text each cell would show. */
const SAME: Record<string, (a: Assertion) => string> = {
  kind: (a) => a.kind || "Not recorded",
  confidence: (a) => a.confidence || "Not recorded",
};
/** Status, priority and horizon are rarely recorded, so a row names them only when they are. */
function Recorded({ a }: { a: Assertion }) {
  const priority = a.priority && a.priority !== "unset" ? a.priority : undefined;
  if (!a.status && !priority && !a.horizon) return null;
  return (
    <span className="ak-meta">
      {a.status && <StatusMark value={a.status} values={[]} />}
      {[priority && `Priority ${priority}`, a.horizon && `Horizon ${a.horizon}`]
        .filter(Boolean)
        .map((t, i) => (i || a.status ? ` · ${t}` : t))}
    </span>
  );
}
/** A concept by its title, as the topic map and the concept list name it. */
const conceptTitle = (c: { name?: string | null; title: string }) => c.name || c.title;
const NOTHING = new Set(["Not recorded", "unset"]);
/** Newest first unless the list's link names a sort. */
const DEFAULT_SORT = "updatedAt-desc";

function Table({
  data,
  edges,
  site,
  searching,
}: {
  data: ListData;
  edges: Edge[];
  site: Site;
  searching: boolean;
}) {
  const filters = useFilters(),
    { setViewParams } = usePageNavigation(),
    params = useViewParams();
  const conceptNames = useMemo(
    () => new Map(data.concept.map((c) => [c.path, conceptTitle(c)])),
    [data.concept],
  );
  const facts = useKbFacts();
  const registry = facts.data?.products;
  const product = filters.product;
  const products = registry ?? [];
  const options = product && !products.includes(product) ? [...products, product] : products;
  const [key, direction] = (
    typeof params.sort === "string" && params.sort ? params.sort : DEFAULT_SORT
  ).split("-");
  // The site library's filter, so a matrix cell, a breakdown count, and a gap agree with this list.
  const match = assertionFilter(site, filters),
    text = filters.find.toLocaleLowerCase().trim();
  // `match=name` (Home's topic search) narrows the search to names and IDs, as Home counts it.
  const namesOnly = params.match === "name";
  const of = (a: Assertion) => site.byPath.get(a.path) as OAssertion | undefined;
  const all = useMemo(() => replacements(data.assertion, edges), [data, edges]);
  const compare = typeof params.compare === "string" ? params.compare : "";
  const other = typeof params.with === "string" ? params.with : "";
  const filtered = !!(
    text ||
    filters.concept ||
    filters.assertionKind ||
    filters.confidence ||
    filters.gap ||
    product
  );
  // A named comparison lists its two claims when nothing else filters the list. Any other filter
  // decides alone: the comparison never adds a row the filters leave out.
  const named = pairFor(all, [], compare, other);
  const { rows: kept, hidden: pairHidden } = comparisonRows(
    data.assertion,
    (a) => {
      const o = of(a);
      return (
        !!o &&
        match(o) &&
        inProduct(knowledgeProducts(a.products, a.path, facts.data?.knowledgeOwners), product) &&
        (namesOnly
          ? nameMatches(a, text)
          : !text ||
            `${name(a)} ${a.kbId ?? ""} ${claimText(a)}`.toLocaleLowerCase().includes(text))
      );
    },
    filtered,
    named,
  );
  // A filtered list that holds a claim and its replacement leads with the decision, read as an
  // answer, a comparison or a trace; `mode=table` keeps the plain list.
  const pair = named ? (pairHidden ? undefined : named) : filtered ? pairFor(all, kept) : undefined;
  const mode = modeOf(params.mode);
  const panel = pair && mode !== "table" ? mode : undefined;
  const citations = useListEvidence(data, kept, panel ? pair : undefined, !searching);
  const value = (a: Assertion) => {
    switch (key) {
      case "kind":
        return a.kind || "";
      case "confidence":
        return a.confidence || "";
      case "status":
        return a.status || "";
      case "sources":
        return citations.data?.coverage?.get(a.path) || "";
      case "updatedAt":
        return a.updatedAt || "";
      case "priority":
        return a.priority || "";
      case "horizon":
        return a.horizon || "";
      default:
        return name(a);
    }
  };
  const rows = [...kept].sort(
    (a, b) =>
      String(value(a)).localeCompare(String(value(b))) * (direction === "desc" ? -1 : 1) ||
      a.path.localeCompare(b.path),
  );
  // A column every row shown reads the same says nothing per row: name its value once instead.
  const same = Object.entries(SAME).flatMap(([field, cell]) => {
    const values = new Set(rows.map(cell));
    const [only] = values;
    return values.size === 1 && (rows.length > 1 || NOTHING.has(only))
      ? [[field, only] as const]
      : [];
  });
  const hidden = new Set(same.map(([field]) => field));
  const shown = columns.filter(([field]) => !hidden.has(field));
  const show = (field: string) => !hidden.has(field);
  const switchInHeader = useModeHeader(!searching && pair ? mode : undefined);
  if (searching)
    return (
      <>
        <Filters data={data} products={options} />
        <p role="status">Searching assertions…</p>
      </>
    );
  return (
    <>
      <Filters
        data={data}
        products={options}
        count={rows.length}
        trailing={pair && !switchInHeader ? <ModeSwitch value={mode} /> : undefined}
        pinned={
          named || compare
            ? {
                label: named
                  ? `Comparing ${shortDate(named.replaced.validFrom) ?? "earlier"} and ${shortDate(named.current.validFrom) ?? "later"}`
                  : "Comparison not found",
                clear: { compare: null, with: null, mode: null },
              }
            : undefined
        }
      />
      {compare && !named && (
        <p className="ak-filter-note" role="status">
          No recorded replacement links the records this comparison names.
        </p>
      )}
      {named && pairHidden && (
        <p className="ak-filter-note" role="status">
          The current filters leave out{" "}
          {rows.some((a) => a.path === named.current.path || a.path === named.replaced.path)
            ? "one of the compared records"
            : "both compared records"}
          , so the comparison is not shown.
        </p>
      )}
      {product && !facts.isPending && (facts.isError || !registry) && (
        <p className="text-risk" role="alert">
          The product registry could not be read. The selected product filter is still active.
        </p>
      )}
      <ParamNote site={site} />
      {namesOnly && text && (
        <p className="ak-filter-note">
          Matching “{filters.find.trim()}” in names and IDs only.{" "}
          <button type="button" className="kb-act" onClick={() => setViewParams({ match: null })}>
            Search assertion text too
          </button>
        </p>
      )}
      {pair && panel && (
        <SectionBody status={sectionStatus(citations)} what="comparison evidence">
          {() =>
            citations.data?.pair && (
              <DecisionPanel
                r={citations.data.pair}
                all={all}
                data={citations.data}
                site={site}
                rows={rows}
                mode={panel}
              />
            )
          }
        </SectionBody>
      )}
      {!panel && <Breakdown rows={rows.map(of).filter((o): o is OAssertion => !!o)} />}
      {!panel && (
        <Section
          title="Assertions"
          count={rows.length}
          caption="Stored facts. Locator coverage describes the origin citation, not truth or strength."
          status={key === "sources" || citations.error ? sectionStatus(citations) : undefined}
          what="citation states"
        >
          {() =>
            rows.length ? (
              <div className="ak-table-wrap">
                <table className="ak-table" role="table">
                  <thead role="rowgroup">
                    <tr role="row">
                      {shown.map(([field, label]) => (
                        <th
                          key={field}
                          role="columnheader"
                          scope="col"
                          aria-sort={
                            key === field
                              ? direction === "desc"
                                ? "descending"
                                : "ascending"
                              : "none"
                          }
                        >
                          <button
                            onClick={() =>
                              setViewParams({
                                sort: `${field}-${key === field && direction !== "desc" ? "desc" : "asc"}`,
                              })
                            }
                          >
                            {label}
                            {key === field ? (direction === "desc" ? " ↓" : " ↑") : ""}
                          </button>
                        </th>
                      ))}
                    </tr>
                  </thead>
                  <tbody role="rowgroup">
                    {rows.map((a) => (
                      <tr key={a.path} role="row">
                        <td role="cell">
                          <Record record={a} />
                          <StatusBadges a={a} edges={edges} />
                          <ReplacementLine path={a.path} all={all} />
                          <span className="ak-meta">
                            {(site.conceptsOf.get(a.path) ?? [])
                              .map((c) => conceptNames.get(c) ?? c)
                              .join(" · ") || "In no concept"}
                          </span>
                          <Recorded a={a} />
                        </td>
                        {show("kind") && (
                          <td role="cell" data-label="Kind">
                            {a.kind || "Not recorded"}
                          </td>
                        )}
                        {show("confidence") && (
                          <td role="cell" data-label="Stored confidence">
                            {a.confidence || "Not recorded"}
                          </td>
                        )}
                        <td role="cell">
                          {citations.data?.counts && (
                            <>
                              <Count>{citations.data.counts.get(a.path)}</Count>{" "}
                              {citations.data.counts.get(a.path) === 1
                                ? "source link"
                                : "source links"}
                            </>
                          )}
                          <span className="ak-meta">
                            {citations.data?.coverage?.get(a.path) ?? "Checking citation…"}
                          </span>
                        </td>
                        <td role="cell" data-label="Updated">
                          <DateValue value={a.updatedAt} />
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
                {same.length > 0 && (
                  <p className="ak-footnote">
                    Same on every row shown:{" "}
                    {same
                      .map(([field, value]) => `${columns.find(([f]) => f === field)![1]} ${value}`)
                      .join(" · ")}
                    .
                  </p>
                )}
              </div>
            ) : (
              <Empty />
            )
          }
        </Section>
      )}
      {!panel && (
        <p className="ak-footnote">
          Coverage states: {COVERAGE.join(" · ")}. Stored confidence is starting confidence set at
          extraction; not a verdict. Status, priority and horizon show on a row only where recorded.
        </p>
      )}
    </>
  );
}
export default function Assertions() {
  const { query, site } = useSite();
  return (
    <Page>
      {({ data, edges, searching }) => (
        <SectionBody status={sectionStatus(query)} what="kinds and membership">
          {() => site && <Table data={data} edges={edges} site={site} searching={searching} />}
        </SectionBody>
      )}
    </Page>
  );
}
