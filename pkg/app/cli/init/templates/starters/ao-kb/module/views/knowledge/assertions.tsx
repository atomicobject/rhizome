import { useEffect, useMemo, useRef, useState } from "react";
import type { MouseEvent } from "react";
import { flushSync } from "react-dom";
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
import type { Assertion, Coverage, Knowledge } from "./lib/knowledge.ts";
import type { Edge } from "./lib/relations.ts";
import { GAPS, assertionFilter, gap } from "./lib/site.ts";
import type { OAssertion, Site } from "./lib/site.ts";
import { NO_KIND, STORED_LABEL, breakdown } from "./lib/kinds.ts";
import { inProduct, knowledgeProducts } from "./lib/decisions.ts";
import {
  ASSERTIONS_PAGE_SIZE,
  assertionScopeKey,
  assertionWindowState,
  evidenceRowsForTable,
  windowDisclosure,
} from "./lib/assertion-window.ts";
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

function sortValue(a: Assertion, key: string, coverage?: Map<string, Coverage>) {
  switch (key) {
    case "kind":
      return a.kind || "";
    case "confidence":
      return a.confidence || "";
    case "status":
      return a.status || "";
    case "sources":
      return coverage?.get(a.path) || "";
    case "updatedAt":
      return a.updatedAt || "";
    case "priority":
      return a.priority || "";
    case "horizon":
      return a.horizon || "";
    default:
      return name(a);
  }
}

function sortAssertions(
  list: readonly Assertion[],
  key: string,
  direction: string,
  coverage?: Map<string, Coverage>,
) {
  const factor = direction === "desc" ? -1 : 1;
  return [...list].sort(
    (a, b) =>
      String(sortValue(a, key, coverage)).localeCompare(String(sortValue(b, key, coverage))) *
        factor || a.path.localeCompare(b.path),
  );
}

type PendingFocus = { kind: "row"; path: string } | { kind: "pager" } | null;

function Table({ data, edges, site }: { data: Knowledge; edges: Edge[]; site: Site }) {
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
  const text = filters.find.toLocaleLowerCase().trim();
  const kept = useMemo(() => {
    // The site library's filter, so a matrix cell, a breakdown count, and a gap agree with this list.
    const match = assertionFilter(site, filters);
    const of = (a: Assertion) => site.byPath.get(a.path) as OAssertion | undefined;
    return data.assertion.filter((a) => {
      const o = of(a);
      return (
        !!o &&
        match(o) &&
        inProduct(knowledgeProducts(a.products, a.path, facts.data?.knowledgeOwners), product) &&
        (!text || `${name(a)} ${a.aoId ?? ""} ${claimText(a)}`.toLocaleLowerCase().includes(text))
      );
    });
  }, [
    data.assertion,
    site,
    filters.concept,
    filters.assertionKind,
    filters.confidence,
    filters.gap,
    facts.data?.knowledgeOwners,
    product,
    text,
  ]);
  const scopeKey = assertionScopeKey({
    find: filters.find,
    concept: filters.concept,
    assertionKind: filters.assertionKind,
    confidence: filters.confidence,
    gap: filters.gap,
    product,
    sortKey: key,
    sortDirection: direction,
  });
  const [windowState, setWindowState] = useState({ scope: scopeKey, limit: ASSERTIONS_PAGE_SIZE });
  // Forget the previous expansion even if clearing a filter later restores that scope.
  if (windowState.scope !== scopeKey) {
    setWindowState({ scope: scopeKey, limit: ASSERTIONS_PAGE_SIZE });
  }
  const limit = windowState.scope === scopeKey ? windowState.limit : ASSERTIONS_PAGE_SIZE;
  const [printing, setPrinting] = useState(false);
  useEffect(() => {
    if (typeof window === "undefined") return;
    const syncPrint = (next: boolean) => {
      try {
        flushSync(() => setPrinting(next));
      } catch {
        setPrinting(next);
      }
    };
    const onBeforePrint = () => syncPrint(true);
    const onAfterPrint = () => syncPrint(false);
    window.addEventListener("beforeprint", onBeforePrint);
    window.addEventListener("afterprint", onAfterPrint);
    const media = typeof window.matchMedia === "function" ? window.matchMedia("print") : undefined;
    const onMedia = (event: MediaQueryListEvent) => syncPrint(event.matches);
    media?.addEventListener?.("change", onMedia);
    return () => {
      window.removeEventListener("beforeprint", onBeforePrint);
      window.removeEventListener("afterprint", onAfterPrint);
      media?.removeEventListener?.("change", onMedia);
    };
  }, []);
  const preSorted = useMemo(
    () => (key === "sources" ? kept : sortAssertions(kept, key, direction)),
    [kept, key, direction],
  );
  const evidenceRows = useMemo(
    () => evidenceRowsForTable(preSorted, limit, key, false),
    [preSorted, limit, key],
  );
  const citations = useCoverage(data, evidenceRows, key !== "sources");
  const rows = useMemo(
    () => (key === "sources" ? sortAssertions(kept, key, direction, citations.data) : preSorted),
    [kept, key, direction, citations.data, preSorted],
  );
  const breakdownRows = useMemo(
    () => rows.map((a) => site.byPath.get(a.path) as OAssertion | undefined).filter((o): o is OAssertion => !!o),
    [rows, site],
  );
  // A column every row shown reads the same says nothing per row: name its value once instead.
  const same = useMemo(
    () =>
      Object.entries(SAME).flatMap(([field, cell]) => {
        const values = new Set(rows.map(cell));
        const [only] = values;
        return values.size === 1 && (rows.length > 1 || NOTHING.has(only))
          ? [[field, only] as const]
          : [];
      }),
    [rows],
  );
  const hidden = new Set(same.map(([field]) => field));
  const shown = columns.filter(([field]) => !hidden.has(field));
  const show = (field: string) => !hidden.has(field);
  const paging = assertionWindowState(rows.length, limit, printing);
  const visibleRows = paging.limited ? rows.slice(0, paging.effectiveLimit) : rows;
  const tbodyRef = useRef<HTMLTableSectionElement>(null);
  const pagerRef = useRef<HTMLDivElement>(null);
  const pendingFocusRef = useRef<PendingFocus>(null);
  useEffect(() => {
    const target = pendingFocusRef.current;
    if (!target) return;
    pendingFocusRef.current = null;
    if (target.kind === "row") {
      const tbody = tbodyRef.current;
      const row = tbody
        ? Array.from(tbody.rows).find((tr) => tr.dataset.rowPath === target.path)
        : undefined;
      row?.querySelector<HTMLElement>("a.link-title, a, button")?.focus();
    } else {
      pagerRef.current?.querySelector<HTMLButtonElement>("button")?.focus();
    }
  }, [visibleRows.length, paging.limited, paging.showPager]);
  const expandByStep = () => {
    const nextRow = rows[visibleRows.length];
    if (nextRow) pendingFocusRef.current = { kind: "row", path: nextRow.path };
    setWindowState({ scope: scopeKey, limit: paging.nextLimit });
  };
  const expandAll = () => {
    const nextRow = rows[visibleRows.length];
    if (nextRow) pendingFocusRef.current = { kind: "row", path: nextRow.path };
    setWindowState({ scope: scopeKey, limit: rows.length });
  };
  const collapseToFirstPage = () => {
    pendingFocusRef.current = { kind: "pager" };
    setWindowState({ scope: scopeKey, limit: ASSERTIONS_PAGE_SIZE });
  };
  return (
    <>
      <Filters data={data} products={options} />
      {product && !facts.isPending && (facts.isError || !registry) && (
        <p className="text-risk" role="alert">
          The product registry could not be read. The selected product filter is still active.
        </p>
      )}
      <ParamNote site={site} />
      <Breakdown rows={breakdownRows} />
      <Section
        title="Assertions"
        count={rows.length}
        caption="Stored AO facts. Locator coverage describes the origin citation, not truth or strength."
        status={key === "sources" || citations.error ? sectionStatus(citations) : undefined}
        what="citation states"
      >
        {() =>
          rows.length ? (
            <div className="ak-table-wrap">
              <table className="ak-table" role="table" aria-rowcount={rows.length + 1}>
                <thead role="rowgroup">
                  <tr role="row" aria-rowindex={1}>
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
                <tbody ref={tbodyRef} role="rowgroup">
                  {visibleRows.map((a, index) => (
                    <tr key={a.path} data-row-path={a.path} role="row" aria-rowindex={index + 2}>
                      <td role="cell">
                        <Record record={a} />
                        <StatusBadges a={a} edges={edges} />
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
                        <Count>{a.sourcesSection?.citations.length || 0}</Count>{" "}
                        {a.sourcesSection?.citations.length === 1 ? "source link" : "source links"}
                        <span className="ak-meta">
                          {citations.data?.get(a.path) ??
                            (printing
                              ? "Not loaded (use Show all before printing)"
                              : "Checking citation…")}
                        </span>
                      </td>
                      <td role="cell" data-label="Updated">
                        <DateValue value={a.updatedAt} />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
              {paging.showPager && (
                <div
                  ref={pagerRef}
                  className="ak-list-pager"
                  role="region"
                  aria-label="Assertion list pagination"
                >
                  <p className="ak-list-pager-status" role="status" aria-live="polite">
                    {windowDisclosure(rows.length, paging.visibleCount, paging.limited)}
                  </p>
                  <div className="ak-list-pager-actions">
                    {paging.canStepMore && (
                      <button type="button" className="ak-list-pager-btn" onClick={expandByStep}>
                        Show {paging.nextStepCount.toLocaleString("en-US")} more
                      </button>
                    )}
                    {paging.limited && (
                      <button type="button" className="ak-list-pager-btn" onClick={expandAll}>
                        Show all {rows.length.toLocaleString("en-US")} assertions
                      </button>
                    )}
                    {paging.expanded && (
                      <button
                        type="button"
                        className="ak-list-pager-btn"
                        onClick={collapseToFirstPage}
                      >
                        Show first {ASSERTIONS_PAGE_SIZE.toLocaleString("en-US")}
                      </button>
                    )}
                  </div>
                </div>
              )}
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
