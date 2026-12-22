// Every claim the KB records, with where each comes from. A list that holds a claim and what
// replaced it says so, and `compare` with `with` opens the two side by side (`comparison.tsx`).
import { Fragment, useEffect, useMemo, useState } from "react";
import { flushSync } from "react-dom";
import {
  Band,
  Empty,
  Flag,
  Ledger,
  Row,
  sectionStatus,
  useLedgerSelection,
  usePageNavigation,
  useViewParams,
} from "@rhizome/kit";
import { COVERAGE_LABEL, badges, claimText, name } from "./lib/knowledge.ts";
import { useListEvidence, type ListData } from "./list-data.ts";
import type { Assertion, Coverage } from "./lib/knowledge.ts";
import type { Edge } from "./lib/relations.ts";
import { claimCite } from "./lib/cite.ts";
import { GAPS, assertionFilter, gap } from "./lib/site.ts";
import type { OAssertion, Site } from "./lib/site.ts";
import { NO_KIND, isOpen } from "./lib/kinds.ts";
import { sentence } from "./lib/labels.ts";
import { inProduct, knowledgeProducts, nameMatches } from "./lib/decisions.ts";
import {
  ASSERTIONS_PAGE_SIZE,
  assertionScopeKey,
  assertionWindowState,
  evidenceRowsForTable,
  windowDisclosure,
} from "./lib/assertion-window.ts";
import { DateValue, Filters, NoMatch, Page, today, useFilters } from "./parts.tsx";
import { Rule } from "./sheet.tsx";
import { ClaimLeaf, KindMark, LeafLink, PageLink } from "./leaves.tsx";
import { useKbFacts, useSite } from "./site/data.tsx";
import {
  comparisonRows,
  pairFor,
  pairParams,
  replacements,
  replacementsOf,
  shortDate,
} from "./lib/replacements.ts";
import { Comparison } from "./comparison.tsx";

const NOT_RECORDED = "Not recorded";
const columns = [
  { field: "title", label: "Assertion" },
  { field: "kind", label: "Kind", width: "82px" },
  {
    field: "confidence",
    label: "Confidence",
    name: "Stored confidence",
    width: "82px",
    narrow: "hide" as const,
  },
  { field: "sources", label: "Citation", width: "120px" },
  { field: "updatedAt", label: "Updated", width: "78px", align: "end" as const },
];
/** Columns left out when every row shown reads the same, with the text each cell would show. */
const SAME: Record<string, (a: Assertion) => string> = {
  kind: (a) => (a.kind ? sentence(a.kind) : NO_KIND),
  confidence: (a) => (a.confidence ? sentence(a.confidence) : NOT_RECORDED),
};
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

const MONTH = new Intl.DateTimeFormat("en-US", { month: "long", year: "numeric", timeZone: "UTC" });
/** What the rows are grouped by, which is what they are sorted by. A list by title has no groups. */
function bandOf(a: Assertion, key: string, coverage?: Map<string, Coverage>) {
  switch (key) {
    case "kind":
    case "confidence":
      return SAME[key](a);
    case "sources": {
      const found = coverage?.get(a.path);
      return found ? COVERAGE_LABEL[found] : "";
    }
    case "updatedAt": {
      const at = Date.parse(a.updatedAt ?? "");
      return Number.isFinite(at) ? MONTH.format(at) : "No date";
    }
    default:
      return "";
  }
}

function List({
  data,
  edges,
  site,
  searching,
  partial,
}: {
  data: ListData;
  edges: Edge[];
  site: Site;
  searching: boolean;
  partial?: string;
}) {
  const filters = useFilters(),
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
  const text = filters.find.toLocaleLowerCase().trim();
  // `match=name` (Home's topic search) narrows the search to names and IDs, as Home counts it.
  const namesOnly = params.match === "name";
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
  const named = useMemo(() => pairFor(all, [], compare, other), [all, compare, other]);
  const { rows: kept, hidden: pairHidden } = useMemo(() => {
    // The site library's filter, so a matrix cell, a breakdown count, and a gap agree with this list.
    const match = assertionFilter(site, filters);
    const of = (a: Assertion) => site.byPath.get(a.path) as OAssertion | undefined;
    return comparisonRows(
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
  }, [
    data.assertion,
    site,
    filters.concept,
    filters.assertionKind,
    filters.confidence,
    filters.gap,
    facts.data?.knowledgeOwners,
    product,
    namesOnly,
    text,
    filtered,
    named,
  ]);
  // A filtered list that holds a claim and its replacement says which holds and links the two.
  const pair = useMemo(
    () => (named ? (pairHidden ? undefined : named) : filtered ? pairFor(all, kept) : undefined),
    [named, pairHidden, filtered, all, kept],
  );
  // `mode=table`, from older links, keeps a named pair as a plain list.
  const comparing = !!named && pair === named && params.mode !== "table";
  const scopeKey = assertionScopeKey({
    find: filters.find,
    concept: filters.concept,
    assertionKind: filters.assertionKind,
    confidence: filters.confidence,
    gap: filters.gap,
    product,
    match: typeof params.match === "string" ? params.match : "",
    compare,
    other,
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
  const [pin, setPin] = useState<string>();
  const evidenceRows = useMemo(
    () => [
      ...evidenceRowsForTable(preSorted, limit, key, comparing),
      ...preSorted.filter((a) => a.path === pin),
    ],
    [preSorted, limit, key, comparing, pin],
  );
  const citations = useListEvidence(
    data,
    evidenceRows,
    !searching && !comparing,
    key !== "sources",
  );
  const rows = useMemo(
    () =>
      key === "sources"
        ? sortAssertions(kept, key, direction, citations.data?.coverage)
        : preSorted,
    [kept, key, direction, citations.data?.coverage, preSorted],
  );
  const claims = useMemo(
    () =>
      rows
        .map((a) => site.byPath.get(a.path) as OAssertion | undefined)
        .filter((o): o is OAssertion => !!o),
    [rows, site],
  );
  const paging = assertionWindowState(rows.length, limit, printing);
  // The tools line counts a list that fits on one page.
  const long = rows.length > ASSERTIONS_PAGE_SIZE;
  const visibleRows = paging.limited ? rows.slice(0, paging.effectiveLimit) : rows;
  // A column every row shown reads the same says nothing per row: the foot names its value once.
  const same = useMemo(
    () =>
      rows.length > 1
        ? Object.entries(SAME).flatMap(([field, cell]) => {
            const values = new Set(rows.map(cell));
            return values.size === 1 ? [{ field, value: [...values][0] }] : [];
          })
        : [],
    [rows],
  );
  const shown = columns.filter((c) => !same.some(({ field }) => field === c.field));
  const show = (field: string) => shown.some((c) => c.field === field);
  const selection = useLedgerSelection({ ids: rows.map((a) => a.path), param: "record" });
  const at = rows.findIndex((a) => a.path === selection.selected);
  const open = at < 0 ? undefined : rows[at];
  // A chosen record past the rows loaded so far is listed first, so it has a row to return to
  // without loading every row before it, and keeps that row once it is closed.
  const away =
    at >= visibleRows.length && (selection.reading || pin === open?.path) ? open : undefined;
  if (pin !== away?.path) setPin(away?.path);
  const listed = away ? [away, ...visibleRows] : visibleRows;
  // What the links and dates say, then a closed status they do not already say.
  const states = (a: Assertion) => {
    const said = badges(a, edges, today());
    const status = isOpen(a) ? "" : sentence(a.status);
    return status && !said.includes(status) ? [...said, status] : said;
  };
  const became = (a: Assertion) => {
    const by = replacementsOf(a.path, all).find((r) => r.replaced.path === a.path)?.current;
    const text = states(a).join(", ");
    return text && (by ? `${text} by ${name(by)}` : text);
  };
  const g = filters.gap ? gap(site, filters.gap) : undefined;
  const tools = (
    <>
      <Filters
        data={data}
        products={options}
        rows={claims}
        count={searching ? undefined : rows.length}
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
      {pair && !named && (
        <Rule>
          <LeafLink record={pair.current} /> replaced <LeafLink record={pair.replaced} />
          {pair.current.validFrom && ` on ${shortDate(pair.current.validFrom)}`}.{" "}
          <PageLink view="kb.assertions" params={{ ...pairParams(pair), mode: "compare" }}>
            Compare the two
          </PageLink>
        </Rule>
      )}
      {compare && !named && (
        <Rule>No recorded replacement links the records this comparison names.</Rule>
      )}
      {named && pairHidden && (
        <Rule>
          The current filters leave out{" "}
          {rows.some((a) => a.path === named.current.path || a.path === named.replaced.path)
            ? "one of the compared records"
            : "both compared records"}
          , so the comparison is not shown.
        </Rule>
      )}
      {product && !facts.isPending && (facts.isError || !registry) && (
        <Rule alert>
          The product registry could not be read. The selected product filter is still active.
        </Rule>
      )}
      {filters.confidence && (
        <Rule>
          Stored confidence is set when a claim is extracted. It is not a verdict on the claim.
        </Rule>
      )}
      {filters.gap && (
        <Rule>
          {g && GAPS.find((d) => d.id === filters.gap)?.list === "assertions"
            ? g.rule
            : `No assertion gap is named ${filters.gap}.`}
        </Rule>
      )}
      {namesOnly && text && (
        <Rule>
          Matching “{filters.find.trim()}” in names and IDs only.{" "}
          <button type="button" className="ak-clear" onClick={() => setViewParams({ match: null })}>
            Search assertion text too
          </button>
        </Rule>
      )}
    </>
  );
  if (comparing && !searching)
    return (
      <div className="ak-comparing">
        {tools}
        <Comparison
          key={`${named.current.path}>${named.replaced.path}`}
          r={named}
          all={all}
          site={site}
        />
      </div>
    );
  const status = searching
    ? ({ status: "loading" } as const)
    : key === "sources" || citations.error
      ? sectionStatus(citations)
      : undefined;
  const totals = new Map<string, number>();
  for (const a of rows) {
    const band = bandOf(a, key, citations.data?.coverage);
    totals.set(band, (totals.get(band) ?? 0) + 1);
  }
  const row = (a: Assertion) => {
    const count = citations.data?.counts?.get(a.path);
    const coverage = citations.data?.coverage?.get(a.path);
    return (
      <Row
        id={a.path}
        node={a.ref}
        view="kb.assertion"
        mark={<KindMark kind={a.kind} />}
        title={name(a)}
        wrap
        detail={became(a)}
        {...claimCite({ ...a, title: name(a), products: a.products ?? undefined })}
      >
        {show("kind") && <span>{a.kind ? sentence(a.kind) : NO_KIND}</span>}
        {show("confidence") && <span>{a.confidence ? sentence(a.confidence) : NOT_RECORDED}</span>}
        <CitationCell count={count} coverage={coverage} printing={printing} />
        <DateValue value={a.updatedAt} short />
      </Row>
    );
  };
  return (
    <Ledger
      label="Assertions"
      what={searching ? "assertions" : "citation states"}
      answer={tools}
      partial={partial}
      status={status}
      selection={{ ...selection, ids: listed.map((a) => a.path) }}
      columns={shown.map(({ field, label, ...c }) => ({
        ...c,
        label,
        sort: key === field ? (direction === "desc" ? "descending" : "ascending") : undefined,
        onSort: () =>
          setViewParams({
            sort: `${field}-${key === field && direction !== "desc" ? "desc" : "asc"}`,
          }),
      }))}
      onLoadMore={
        paging.limited
          ? () => setWindowState({ scope: scopeKey, limit: paging.nextLimit })
          : undefined
      }
      foot={
        (long || same.length > 0) && (
          <>
            {long && windowDisclosure(rows.length, listed.length, paging.limited)}{" "}
            {paging.limited && (
              <button
                type="button"
                className="ak-clear"
                onClick={({ currentTarget, detail }) => {
                  // The button goes with its click, so a key press goes on from the last row shown.
                  if (!detail)
                    [
                      ...currentTarget
                        .closest(".rz-ledger")!
                        .querySelectorAll<HTMLElement>("[data-row] .rz-row-title"),
                    ]
                      .at(-1)
                      ?.focus();
                  setWindowState({ scope: scopeKey, limit: rows.length });
                }}
              >
                Show all {rows.length.toLocaleString("en-US")}
              </button>
            )}
            {same.map(({ field, value }) => (
              <span key={field}>
                {" "}
                {columns.find((c) => c.field === field)!.label} is {value.toLocaleLowerCase()} on
                every one.
              </span>
            ))}
          </>
        )
      }
      leaf={
        open && (
          <ClaimLeaf
            key={open.path}
            claim={{ ...(site.byPath.get(open.path) as OAssertion | undefined), ...open }}
            site={site}
            all={all}
            states={states(open)}
          />
        )
      }
    >
      {away && (
        <>
          <Band title="Further down the list" />
          {row(away)}
        </>
      )}
      {visibleRows.map((a, i) => {
        const band = bandOf(a, key, citations.data?.coverage);
        const title = band || (away && i === 0 && "From the top");
        return (
          <Fragment key={a.path}>
            {title &&
              (i === 0 || band !== bandOf(visibleRows[i - 1], key, citations.data?.coverage)) && (
                <Band
                  title={title}
                  count={band ? totals.get(band)?.toLocaleString("en-US") : undefined}
                />
              )}
            {row(a)}
          </Fragment>
        );
      })}
      {rows.length === 0 &&
        (filtered ? (
          <NoMatch what="assertions" />
        ) : (
          <Empty title="No assertions yet">
            Ask Rhizome chat to ingest a source. Each fact it finds becomes an assertion here, with
            the passage it came from.
          </Empty>
        ))}
    </Ledger>
  );
}

/** What a claim's origin citation points at. */
function CitationCell({
  count,
  coverage,
  printing,
}: {
  count?: number;
  coverage?: Coverage;
  printing: boolean;
}) {
  if (!coverage)
    return (
      <span>{printing ? "Not loaded (use Show all before printing)" : "Checking citation…"}</span>
    );
  return coverage === "Unresolved source/locator" ? (
    <Flag tone="risk" label="its citation leads nowhere">
      {COVERAGE_LABEL[coverage]}
    </Flag>
  ) : (
    <span
      className={coverage === "Recorded passage" ? "ak-cite-plain" : undefined}
      title={count ? `${count} source ${count === 1 ? "link" : "links"}` : undefined}
    >
      {COVERAGE_LABEL[coverage]}
    </span>
  );
}

const ABOUT = "Stored facts, and what each one's origin citation points at.";
export default function Assertions() {
  const { query, site } = useSite();
  return (
    <Page title="Assertions" about={ABOUT}>
      {(state) =>
        site ? (
          <List {...state} site={site} />
        ) : (
          <Ledger
            label="Assertions"
            what="kinds and membership"
            columns={[{ label: "Assertion" }]}
            status={sectionStatus(query)}
          />
        )
      }
    </Page>
  );
}
