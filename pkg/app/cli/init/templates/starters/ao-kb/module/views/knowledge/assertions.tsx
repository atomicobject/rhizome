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
import type { Assertion, Knowledge } from "./lib/knowledge.ts";
import type { Edge } from "./lib/relations.ts";
import { GAPS, assertionFilter, gap } from "./lib/site.ts";
import type { OAssertion, Site } from "./lib/site.ts";
import { NO_KIND, STORED_LABEL, breakdown } from "./lib/kinds.ts";
import { inProduct, knowledgeProductOwner } from "./lib/decisions.ts";
import { useCoverage } from "./data.tsx";
import { DateValue, Empty, Filters, Page, Record, StatusBadges, useFilters } from "./parts.tsx";
import { contextOf, useKbFacts, useSite } from "./site/data.tsx";

/** US4: one line of counts for the rows shown. Each raw kind and stored-confidence count sets
 * its param and keeps the list's other filters, so the list it opens has that count. */
function Breakdown({ rows }: { rows: OAssertion[] }) {
  const { setViewParams } = usePageNavigation();
  const params = useViewParams();
  const b = breakdown(rows);
  if (!rows.length) return null;
  const link = (patch: Record<string, string>) => ({
    href: workspaceViewHref("ao-kb.assertions", contextOf("ao-kb.assertions"), {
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
  const parts = [
    f.assertionKind && `kind ${f.assertionKind}`,
    f.confidence &&
      (f.confidence === "hypothesis,guess"
        ? STORED_LABEL
        : `stored confidence ${f.confidence.split(",").join(" or ")}`),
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

function Table({ data, edges, site }: { data: Knowledge; edges: Edge[]; site: Site }) {
  const filters = useFilters(),
    citations = useCoverage(data),
    { setViewParams } = usePageNavigation(),
    params = useViewParams();
  const facts = useKbFacts();
  const registry = facts.data?.products;
  const product = filters.product;
  const products = registry ?? [];
  const options = product && !products.includes(product) ? [...products, product] : products;
  const [key, direction] = (
    typeof params.sort === "string" && params.sort ? params.sort : DEFAULT_SORT
  ).split("-");
  const value = (a: Assertion) => {
    switch (key) {
      case "kind":
        return a.kind || "";
      case "confidence":
        return a.confidence || "";
      case "status":
        return a.status || "";
      case "sources":
        return citations.data?.get(a.path) || "";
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
  // The site library's filter, so a matrix cell, a breakdown count, and a gap agree with this list.
  const match = assertionFilter(site, filters),
    text = filters.find.toLocaleLowerCase().trim();
  const of = (a: Assertion) => site.byPath.get(a.path) as OAssertion | undefined;
  const rows = data.assertion
    .filter((a) => {
      const o = of(a);
      const owner = knowledgeProductOwner(a.path, facts.data?.knowledgeOwners ?? []);
      return (
        !!o &&
        match(o) &&
        inProduct(owner ? [owner] : a.products ?? undefined, product) &&
        (!text || `${name(a)} ${a.aoId ?? ""} ${claimText(a)}`.toLocaleLowerCase().includes(text))
      );
    })
    .sort(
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
  return (
    <>
      <Filters data={data} products={options} />
      {product && !facts.isPending && (facts.isError || !registry) && (
        <p className="text-risk" role="alert">
          The product registry could not be read. The selected product filter is still active.
        </p>
      )}
      <ParamNote site={site} />
      <Breakdown rows={rows.map(of).filter((o): o is OAssertion => !!o)} />
      <Section
        title="Assertions"
        count={rows.length}
        caption="Stored AO facts. Locator coverage describes the origin citation, not truth or strength."
        status={sectionStatus(citations)}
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
                        <span className="ak-meta">
                          {(site.conceptsOf.get(a.path) ?? [])
                            .map((c) =>
                              conceptTitle(
                                data.concept.find((v) => v.path === c) ?? {
                                  path: c,
                                  title: c,
                                  ref: { notePath: c, kind: "NOTE" },
                                },
                              ),
                            )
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
                        <Count>{a.sourcesSection?.citations.length || 0}</Count>{" "}
                        {a.sourcesSection?.citations.length === 1 ? "source link" : "source links"}
                        <span className="ak-meta">
                          {citations.data?.get(a.path) || "Not recorded"}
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
      <p className="ak-footnote">
        Coverage states: {COVERAGE.join(" · ")}. Stored confidence is starting confidence set at
        extraction; not a verdict. Status, priority and horizon show on a row only where recorded.
      </p>
    </>
  );
}
export default function Assertions() {
  const { query, site } = useSite();
  return (
    <Page>
      {({ data, graph }) => (
        <SectionBody status={sectionStatus(query)} what="kinds and membership">
          {() => site && <Table data={data} edges={graph?.edges || []} site={site} />}
        </SectionBody>
      )}
    </Page>
  );
}
