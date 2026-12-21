// Knowledge: how the KB's topics connect, what it holds on each topic, and when its sources are
// dated, one perspective per tab, all from the orientation query. Home (home.tsx) orients. Every
// tab can be narrowed to one product: its claims, the concepts holding them, and its sources.
import { useEffect, useMemo } from "react";
import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Section,
  SectionBody,
  Segmented,
  graphql,
  sectionStatus,
  useMarkReady,
  usePageNavigation,
  useViewParams,
  useViewHeader,
} from "@rhizome/kit";
import {
  ROOTS,
  buildSite,
  drawable,
  layout,
  matrix,
  timeline,
  MIN_CONCEPTS,
  MIN_DATED,
} from "./lib/site.ts";
import type { OConcept, Site } from "./lib/site.ts";
import { cmp } from "./lib/kinds.ts";
import {
  inProduct,
  knowledgeProductOwner,
  knowledgeProducts,
  productLabel,
} from "./lib/decisions.ts";
import {
  GapLink,
  Incomplete,
  ListLink,
  NotEnough,
  RecordTitle,
  label,
  plural,
  useKbFacts,
  useSite,
} from "./site/data.tsx";
import { KindLegend, TopicMap } from "./site/map.tsx";
import { MarkLegend, Timeline } from "./site/timeline.tsx";
import { Matrix } from "./site/matrix.tsx";
import "./knowledge.css";
import { AreaTabs, ProductFilter, useProductLabels } from "./area-tabs.tsx";
import { TopicDirectory } from "./directory.tsx";
import { List } from "lucide-react";

// Use the site's displayed counts and contributors. The live lookup reads the
// concept's full relations, which can include records outside a product filter.
function topicTarget(site: Site, concept: OConcept, product: string) {
  const members = site.members.get(concept.path) ?? [];
  const neighbors = site.related.get(concept.path) ?? [];
  const inputs = [
    ...members.map((path) => ({ role: "member assertion", path })),
    ...neighbors.map((path) => ({ role: "related concept", path })),
  ];
  const related = inputs.slice(0, 8).flatMap(({ role, path }) => {
    const ref = site.byPath.get(path)?.ref;
    return ref ? [{ role, ref }] : [];
  });
  return JSON.stringify({
    v: 1,
    label: label(concept),
    inspection: {
      primary: concept.ref,
      related,
      coverage:
        inputs.length === related.length && !site.incomplete.length ? "complete" : "partial",
      values: {
        members: members.length,
        relatedConcepts: neighbors.length,
        ...(product ? { product, lookupScope: "All products" } : {}),
      },
      lookups: [
        {
          tool: "ontology_query",
          arguments: {
            query: `query TopicInputs($ref: String!) {
              node(ref: $ref) { ... on Concept {
                linkedAssertions { path } linkingAssertions { path }
                relatedConceptsSection { relatedConcepts { path } }
              } }
            }`,
            variables: { ref: concept.path },
          },
        },
      ],
    },
  });
}

type Tagged = { path: string; products: string[] | null };
/** The site narrowed to one product's claims and sources (and those tagged for every product), with
 * only the concepts that hold any of the claims. Artifacts and maps of content stay whole. */
function productSite(
  site: Site,
  productsOf: Map<string, string[]>,
  product: string,
  owners: readonly string[] = [],
): Site {
  const tagged = (path: string) => inProduct(productsOf.get(path) ?? [], product);
  const assertion = site.assertions.filter((a) => tagged(a.path));
  const keep = new Set(assertion.map((a) => a.path));
  const concept = site.concepts.filter((c) => {
    const owner = knowledgeProductOwner(c.path, owners);
    return (
      (!owner || owner === product) &&
      [...(c.linkedAssertions ?? []), ...(c.linkingAssertions ?? [])].some((l) => keep.has(l.path))
    );
  });
  const coverage = Object.fromEntries(
    ROOTS.map((root) => {
      const short = site.incomplete.find((r) => r.root === root);
      return [
        root,
        short ? { status: short.status, returnedCount: short.returned } : { status: "complete" },
      ];
    }),
  );
  const source = site.sources.filter((s) => tagged(s.path));
  return buildSite(
    { assertion, concept, source, artifact: site.artifacts, mapOfContent: site.mocs },
    coverage,
  );
}

function Topics({
  site,
  product,
  dropped,
  focus,
}: {
  site: Site;
  product: string;
  dropped: number;
  focus: string;
}) {
  const labels = useProductLabels();
  const { setViewParams } = usePageNavigation();
  // A topic chosen in the directory, with recorded relationships, centres the map on its
  // neighbourhood; "Show every topic" returns to the whole map.
  const near = focus ? site.related.get(focus) : undefined;
  const scope = near?.length ? new Set([focus, ...near]) : undefined;
  const n = site.concepts.length,
    members = (c: string) => site.members.get(c)!.length;
  if (!drawable(site).map)
    return (
      <Section title="Topics and how they connect" count={n}>
        <NotEnough>
          The topic map needs at least {MIN_CONCEPTS} concepts;{" "}
          {product ? `${productLabel(labels, product)}'s claims fall in ${n}` : `this KB has ${n}`}.{" "}
          <ListLink view="kb.concepts">List the concepts</ListLink>.
        </NotEnough>
      </Section>
    );
  const l = layout(site),
    hollow = site.concepts.filter((c) => !members(c.path)).length;
  const inAny = site.assertions.filter((a) => site.conceptsOf.get(a.path)?.length).length,
    rest = site.assertions.length - inAny;
  const list = [...site.concepts].sort(
    (a, b) => members(b.path) - members(a.path) || cmp(label(a), label(b)) || cmp(a.path, b.path),
  );
  return (
    <Section
      title="Topics and how they connect"
      count={n}
      caption={
        <>
          {product
            ? `Showing ${productLabel(labels, product)}'s claims and the claims tagged for every product${dropped ? `; ${plural(dropped, "concept")} with none of them ${dropped === 1 ? "is" : "are"} left off` : ""}. `
            : ""}
          Each circle is a concept, its area set by its member assertions: assertions it links, or
          that link it.{" "}
          {site.edges.length
            ? `Lines are the Related Concepts people recorded (${plural(site.edges.length, "pair")}).`
            : "No Related Concepts are recorded, so the map has no lines."}
          {hollow
            ? ` ${plural(hollow, "hollow circle")} ${hollow === 1 ? "has" : "have"} no members.`
            : ""}{" "}
          Rings show the kind-group mix on concepts large enough to read it; a solid grey circle is
          too small for rings, not a concept of Other kinds.
          {l.unlabelled
            ? ` ${plural(l.unlabelled, "concept")} ${l.unlabelled === 1 ? "is" : "are"} left unlabelled where a name would overlap; hover or focus a circle for its name, or use the list beside the map.`
            : ""}
        </>
      }
    >
      <KindLegend site={site} />
      <div className="ak-overmap">
        {scope ? (
          <div>
            <p className="ak-coverage-line">
              <RecordTitle site={site} path={focus} /> and its{" "}
              {plural(near!.length, "connected topic")}.{" "}
              <button
                type="button"
                className="kb-act"
                onClick={() => setViewParams({ concept: null })}
              >
                Show every topic
              </button>
            </p>
            <TopicMap
              site={site}
              scope={scope}
              mark={focus}
              label={`Topics connected to ${label(site.byPath.get(focus)!)}`}
            />
          </div>
        ) : (
          <TopicMap site={site} label={`Topic map, ${plural(n, "concept")}`} />
        )}
        <div>
          <p className="ak-coverage-line">
            <b>{inAny.toLocaleString("en-US")}</b> of {plural(site.assertions.length, "assertion")}{" "}
            belong to at least one concept.
            {rest > 0 && (
              <>
                {" "}
                <ListLink
                  view="kb.assertions"
                  params={{ gap: "assertion-no-concept", ...(product ? { product } : {}) }}
                >
                  {rest.toLocaleString("en-US")} {rest === 1 ? "belongs" : "belong"} to none
                </ListLink>
                .
              </>
            )}
          </p>
          <div
            className="ak-concept-list"
            role="table"
            aria-label="Concepts with member and Related Concepts counts"
          >
            <div role="row" className="ak-concept-row ak-concept-head">
              <span role="columnheader">Concept</span>
              <span role="columnheader">Members · Related</span>
            </div>
            {list.map((c) => (
              <div
                role="row"
                key={c.path}
                className="ak-concept-row"
                data-rhizome-cite={topicTarget(site, c, product)}
              >
                <span role="cell">
                  <RecordTitle site={site} path={c.path} />
                </span>
                <span role="cell" className="ak-num">
                  {members(c.path)} · {site.related.get(c.path)?.length ?? 0}
                </span>
              </div>
            ))}
          </div>
        </div>
      </div>
    </Section>
  );
}

/** "Showing Alpha's claims and those tagged for every product. ", or nothing for All. */
function Narrowed({ product, what }: { product: string; what: string }) {
  const labels = useProductLabels();
  return product ? (
    <>
      Showing {productLabel(labels, product)}'s {what} and those tagged for every product.{" "}
    </>
  ) : null;
}

function SourcesByDate({ site, product }: { site: Site; product: string }) {
  const { counts } = timeline(site);
  // The gap lists hold every product's sources, so a narrowed count is not linked to them.
  const gapped = (id: string, text: ReactNode) =>
    product ? text : <GapLink id={id}>{text}</GapLink>;
  const summary = (
    <>
      {plural(counts.recorded, "source")} with a recorded date,{" "}
      {counts.file
        ? gapped("source-file-name-date", `${counts.file} dated by a date in the file name`)
        : "none dated by a date in the file name"}
      ,{" "}
      {counts.none ? gapped("source-undated", `${counts.none} with no date`) : "none with no date"}
      {counts.unreadable ? (
        <>
          , and{" "}
          {gapped(
            "source-unreadable-date",
            `${counts.unreadable} with an unreadable recorded date`,
          )}
        </>
      ) : null}
      .
    </>
  );
  if (!drawable(site).timeline)
    return (
      <Section title="Sources by date" count={site.dated.length}>
        <NotEnough>
          <Narrowed product={product} what="sources" />
          Sources by date needs at least {MIN_DATED} dated sources. {summary}
        </NotEnough>
      </Section>
    );
  return (
    <Section
      title="Sources by date"
      count={site.dated.length}
      caption={
        <>
          <Narrowed product={product} what="sources" />
          One row per source folder. {summary}{" "}
          {counts.recorded === 0
            ? "No source in this KB records a date, so every mark comes from a file name. "
            : ""}
          Dates from titles are not used, and long stretches with no sources are drawn as axis
          breaks, so no dated source is trimmed.
        </>
      }
    >
      <MarkLegend />
      <Timeline site={site} />
    </Section>
  );
}

function Holdings({ site, product }: { site: Site; product: string }) {
  if (!drawable(site).matrix)
    return (
      <Section title="What the KB holds on each topic" count={0}>
        <NotEnough>
          <Narrowed product={product} what="claims" />
          No concept has member assertions.{" "}
          <GapLink id="assertion-no-concept">See the assertions in no concept</GapLink>.
        </NotEnough>
      </Section>
    );
  const m = matrix(site);
  return (
    <Section
      title="What the KB holds on each topic"
      count={m.rows.length}
      caption={
        <>
          <Narrowed product={product} what="claims" />
          Rows are concepts with members; columns are the raw kinds this KB records, under their
          kind groups, then stored confidence. The number under each column counts every assertion
          once; rows can share assertions, because an assertion can belong to several concepts.
          Activate a cell to list exactly those assertions.
        </>
      }
    >
      <Matrix site={site} product={product} />
      <p className="ak-legend">
        Tint grows with the count, from a faint floor at one to the cap at the table's largest cell
        ({m.max}), in the column's kind-group colour.
      </p>
      {m.emptyConcepts.length > 0 && (
        <p className="rz-caption">
          Concepts with no members, not shown as rows:{" "}
          {m.emptyConcepts.map((c, i) => (
            <span key={c}>
              {i > 0 && ", "}
              <RecordTitle site={site} path={c} className="ak-prose-link" />
            </span>
          ))}
          .
        </p>
      )}
    </Section>
  );
}

const LAYOUTS = [
  { value: "directory", label: "Directory" },
  { value: "map", label: "Map" },
] as const;

const TABS = [
  { value: "topics", label: "Topics" },
  { value: "holdings", label: "Holdings by topic" },
  { value: "sources", label: "Sources by date" },
] as const;

function OverviewBody({ site }: { site: Site }) {
  const params = useViewParams(),
    { setViewParams } = usePageNavigation();
  const facts = useKbFacts();
  const owners = facts.data?.knowledgeOwners;
  const tab = TABS.some((t) => t.value === params.tab) ? (params.tab as string) : "topics";
  const layout = params.layout === "map" ? "map" : "directory";
  const product = typeof params.product === "string" ? params.product : "";
  // Claims and sources each carry products:; one read tags both by path.
  const claims = useQuery({
    queryKey: ["kb", "knowledge-product-tags"],
    queryFn: () =>
      graphql<{ assertion: Tagged[]; source: Tagged[] }>(`
        {
          assertion(first: 5000) {
            path
            products
          }
          source(first: 5000) {
            path
            products
          }
        }
      `),
  });
  const productsOf = useMemo(
    () =>
      new Map(
        [...(claims.data?.assertion ?? []), ...(claims.data?.source ?? [])].map((a) => [
          a.path,
          knowledgeProducts(a.products, a.path, owners),
        ]),
      ),
    [claims.data, owners],
  );
  const products = useMemo(
    () =>
      [
        ...new Set([
          ...(owners ?? []),
          ...(claims.data?.assertion ?? []).flatMap((a) => a.products ?? []),
          ...[...productsOf.values()].flat(),
        ]),
      ]
        .filter((p) => p !== "*")
        .sort(),
    [productsOf, owners, claims.data],
  );
  const productRead = sectionStatus(claims, facts);
  const shown = useMemo(
    () => (product && claims.data ? productSite(site, productsOf, product, owners) : site),
    [site, productsOf, product, claims.data, owners],
  );
  const { shown: titled } = useViewHeader(null);
  return (
    <>
      <header className="kb-viewhead">
        <h1 className={titled ? "sr-only" : undefined}>Knowledge</h1>
        <span className="kb-subtitle">{plural(site.concepts.length, "topic")}</span>
        <span className="kb-headlinks">
          <ListLink view="kb.concepts" className="kb-act">
            Concepts
          </ListLink>
          <ListLink view="kb.sources" className="kb-act">
            {plural(site.sources.length, "source")}
          </ListLink>
        </span>
        <ListLink view="kb.assertions" className="kb-btn">
          <List size={15} aria-hidden />
          Browse all {plural(site.assertions.length, "assertion")}
        </ListLink>
      </header>
      <div className="kb-tabsrow">
        <AreaTabs
          label="Knowledge perspective"
          value={tab}
          onChange={(value: string) =>
            setViewParams({
              tab: value === "topics" ? null : value,
              layout: null,
              find: null,
              open: null,
            })
          }
          options={TABS.map((t) => ({ value: t.value, label: t.label }))}
        />
        {tab === "topics" && (
          <Segmented
            label="Show topics as"
            value={layout}
            options={LAYOUTS}
            onChange={(v) => setViewParams({ layout: v === "directory" ? null : v })}
          />
        )}
      </div>
      <Incomplete site={site} />
      <ProductFilter
        products={products}
        value={product}
        onChange={(v) => setViewParams({ product: v || null })}
      />
      {product && productRead.status !== "ready" ? (
        // Never show the whole KB under one product's name while its tags are unread.
        productRead.status === "error" ? (
          <p role="alert" className="ak-footnote">
            Could not read product tags, so nothing is shown for this product:{" "}
            {productRead.error.message}
          </p>
        ) : (
          <p role="status" className="ak-footnote">
            Reading product tags…
          </p>
        )
      ) : null}
      {(!product || productRead.status === "ready") &&
        tab === "topics" &&
        layout === "directory" && <TopicDirectory site={shown} product={product} />}
      {(!product || productRead.status === "ready") && tab === "topics" && layout === "map" && (
        <Topics
          site={shown}
          product={product}
          dropped={site.concepts.length - shown.concepts.length}
          focus={typeof params.concept === "string" ? params.concept : ""}
        />
      )}
      {(!product || productRead.status === "ready") && tab === "holdings" && (
        <Holdings site={shown} product={product} />
      )}
      {(!product || productRead.status === "ready") && tab === "sources" && (
        <SourcesByDate site={shown} product={product} />
      )}
      <p className="ak-footnote">
        Gaps, submissions, findings, and curation documents are on{" "}
        <ListLink view="kb.review">Curation</ListLink>.
      </p>
    </>
  );
}

export default function Overview() {
  const { query, site } = useSite(),
    markReady = useMarkReady();
  useEffect(() => {
    if (site) markReady();
  }, [site, markReady]);
  return (
    <main className="ak-page ak-site">
      <SectionBody status={sectionStatus(query)} what="the knowledge map">
        {() => site && <OverviewBody site={site} />}
      </SectionBody>
    </main>
  );
}
