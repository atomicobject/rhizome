// Knowledge: what the KB holds, one tab per question. Topics files every topic under its area, Map
// shows how they connect, Holdings counts each topic's claims by kind, and Sources puts the evidence
// on one time axis, all from the orientation query. Every tab can be narrowed to one product: its
// claims, the topics holding them, and its sources.
import { Fragment, useEffect, useMemo } from "react";
import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Answer,
  Empty,
  Section,
  SectionBody,
  graphql,
  sectionStatus,
  useMarkReady,
  usePageNavigation,
  useViewParams,
} from "@rhizome/kit";
import {
  MIN_CONCEPTS,
  MIN_DATED,
  ROOTS,
  buildSite,
  drawable,
  layout,
  matrix,
  timeAxis,
  timeline,
} from "./lib/site.ts";
import type { OConcept, Site } from "./lib/site.ts";
import {
  inProduct,
  knowledgeProductOwner,
  knowledgeProducts,
  productLabel,
} from "./lib/decisions.ts";
import { topicChanges } from "./lib/directory.ts";
import { GapLink, NotEnough, RecordTitle, incompleteNote } from "./site/data.tsx";
import { allOf } from "./lib/labels.ts";
import { label, plural, useDecisionScope, useKbFacts, useSite } from "./site/data.tsx";
import { useDirectory } from "./site/directory.ts";
import { TopicMap } from "./site/map.tsx";
import { MarkLegend, Timeline } from "./site/timeline.tsx";
import { Matrix } from "./site/matrix.tsx";
import { DateValue } from "./parts.tsx";
import { PageLink } from "./leaves.tsx";
import { ProductPick, useProductLabels } from "./products.tsx";
import { Rule, SheetPage, Tools } from "./sheet.tsx";
import { SourceLedger } from "./sources.tsx";
import { KindKey, TopicLedger } from "./topics.tsx";
import "./overview.css";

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

/** What the product filter leaves on the page. */
function Narrowed({ product, what, left }: { product: string; what: string; left?: ReactNode }) {
  const labels = useProductLabels();
  return product ? (
    <Rule>
      {productLabel(labels, product)}'s {what}, and those tagged for every product.{left}
    </Rule>
  ) : null;
}

/** How the topics connect, over the list of them; the open topic is ringed. */
function MapChart({
  site,
  chosen,
  choose,
}: {
  site: Site;
  chosen?: string;
  choose: (path: string) => void;
}) {
  const n = site.concepts.length;
  // With no topic at all, the list under the map says so.
  if (!n) return null;
  if (!drawable(site).map)
    return (
      <NotEnough>
        The map needs at least {MIN_CONCEPTS} topics, and there {n === 1 ? "is" : "are"}{" "}
        {n || "none"} here.
      </NotEnough>
    );
  const { unlabelled } = layout(site);
  const hollow = site.concepts.filter((c) => !site.members.get(c.path)!.length).length;
  return (
    <figure className="ak-figure">
      <div className="ak-map-room">
        <TopicMap
          site={site}
          mark={chosen}
          onOpen={choose}
          label={`Topic map, ${plural(n, "topic")}`}
        />
      </div>
      <figcaption>
        <p className="ak-kinds-key">
          <KindKey />
        </p>
        Each circle is a topic, as large as it holds many claims, ringed by their kinds once it
        holds enough.{" "}
        {site.edges.length
          ? `Lines join topics recorded as related (${plural(site.edges.length, "pair")}).`
          : "No two topics are recorded as related, so there are no lines."}
        {hollow > 0 &&
          ` ${plural(hollow, "hollow circle")} ${hollow === 1 ? "holds" : "hold"} none.`}
        {unlabelled > 0 &&
          ` ${plural(unlabelled, "name")} would overlap: point at a circle to read its name.`}
      </figcaption>
    </figure>
  );
}

/** When the evidence was gathered, over the list of it; the open source is ringed. */
function DateChart({
  site,
  product,
  chosen,
  choose,
}: {
  site: Site;
  product: string;
  chosen?: string;
  choose: (path: string) => void;
}) {
  const { counts } = timeline(site);
  // The gap lists hold every product's sources, so a narrowed count is not linked to them.
  const gapped = (id: string, text: ReactNode) =>
    product ? text : <GapLink id={id}>{text}</GapLink>;
  const basis = [
    counts.recorded && `${counts.recorded} ${counts.recorded === 1 ? "records" : "record"} a date`,
    counts.file &&
      gapped("source-file-name-date", `${counts.file} dated by a date in the file name`),
    counts.none && gapped("source-undated", `${counts.none} with no date`),
    counts.unreadable &&
      gapped("source-unreadable-date", `${counts.unreadable} with an unreadable recorded date`),
  ]
    .filter(Boolean)
    .map((part, i) => (
      <Fragment key={i}>
        {i > 0 && ", "}
        {part}
      </Fragment>
    ));
  if (!site.sources.length) return null;
  if (!drawable(site).timeline)
    return (
      <NotEnough>
        Sources by date needs at least {MIN_DATED} dated sources. {basis}
        {basis.length > 0 && "."}
      </NotEnough>
    );
  const dateOf = (path: string) => site.dates.get(path)!.date;
  return (
    <>
      <Answer verdict={`${plural(site.dated.length, "dated source")}.`}>
        The first is from <DateValue value={dateOf(site.dated[0])} />, the latest from{" "}
        <DateValue value={dateOf(site.dated.at(-1)!)} />. {basis}.
      </Answer>
      <figure className="ak-figure">
        <Timeline site={site} mark={chosen} onOpen={choose} />
        <figcaption>
          <MarkLegend />
          {timeAxis(site)!.segments.length > 1 && "A shaded gap is a stretch with no sources."}
        </figcaption>
      </figure>
    </>
  );
}

/** Positions among a topic's claims that replaced an earlier one, each opening the comparison. */
function TopicChanges({ site, topic, product }: { site: Site; topic: OConcept; product: string }) {
  const members = site.members.get(topic.path) ?? [];
  const { query, all } = useDecisionScope(members, site);
  const changes = topicChanges(topic.path, members, all, product);
  if (query.isPending || (!query.error && !changes.length)) return null;
  return (
    <Section
      title="Positions that changed"
      count={changes.length}
      status={sectionStatus(query)}
      what="positions that changed"
    >
      {() => (
        <ul>
          {changes.map((c) => (
            <li key={c.key}>
              <PageLink view="kb.assertions" params={c.params}>
                {c.title}
              </PageLink>
            </li>
          ))}
        </ul>
      )}
    </Section>
  );
}

function Holdings({ site, product }: { site: Site; product: string }) {
  if (!drawable(site).matrix)
    return (
      <div className="ak-bare">
        <Empty title="No topic holds a claim yet">
          {site.assertions.length > 0 ? (
            <GapLink id="assertion-no-concept">See the claims in no topic</GapLink>
          ) : (
            "Each topic's claims are counted here by kind, once an ingested source has some."
          )}
        </Empty>
      </div>
    );
  const m = matrix(site);
  return (
    <div className="ak-holdings">
      <Matrix site={site} product={product} />
      <p>
        A cell counts the topic's claims of one kind, darker as it holds more (the most is {m.max}),
        and opens that list. Under each kind is its count in all, each claim once, because a claim
        can belong to several topics.
        {m.emptyConcepts.length > 0 && (
          <>
            {" "}
            Topics with no claims are left out:{" "}
            {m.emptyConcepts.map((c, i) => (
              <span key={c}>
                {i > 0 && ", "}
                <RecordTitle site={site} path={c} className="ak-prose-link" />
              </span>
            ))}
            .
          </>
        )}
      </p>
    </div>
  );
}

const TABS = [
  { value: "topics", label: "Topics" },
  { value: "map", label: "Map" },
  { value: "holdings", label: "Holdings by topic" },
  { value: "sources", label: "Sources by date" },
];

const text = (v: unknown) => (typeof v === "string" ? v : "");

export default function Overview() {
  const { query, site: whole } = useSite();
  const params = useViewParams();
  const { setViewParams } = usePageNavigation();
  const markReady = useMarkReady();
  useEffect(() => {
    if (whole) markReady();
  }, [whole, markReady]);
  const facts = useKbFacts();
  const owners = facts.data?.knowledgeOwners;
  // The map was the Topics tab's second layout, and links still name it that way.
  const wanted = params.layout === "map" ? "map" : params.tab;
  const tab = TABS.find((t) => t.value === wanted)?.value ?? "topics";
  const product = text(params.product);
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
  const tags = sectionStatus(claims, facts);
  // Never show the whole KB under one product's name while its tags are unread.
  const unread = !!product && tags.status !== "ready";
  const site = useMemo(
    () => (whole && !unread && product ? productSite(whole, productsOf, product, owners) : whole),
    [whole, productsOf, product, unread, owners],
  );
  const read = {
    site: unread ? undefined : site,
    query: unread
      ? {
          isPending: tags.status === "loading",
          error:
            tags.status === "error"
              ? new Error(
                  `The product tags could not be read, so nothing is shown for this product: ${tags.error.message}`,
                )
              : null,
          refetch: () => {
            if (tags.status === "error") tags.retry();
          },
        }
      : query,
  };
  const areas = useDirectory(read.site, text(params.find));
  const picks = (
    <ProductPick
      products={products}
      value={product}
      onChange={(value) => setViewParams({ product: value })}
    />
  );
  const dropped = whole && read.site ? whole.concepts.length - read.site.concepts.length : 0;
  const narrowed = product && read.site && (
    <Narrowed
      product={product}
      what={tab === "sources" ? "sources" : "claims"}
      left={
        tab !== "sources" &&
        dropped > 0 &&
        ` ${plural(dropped, "topic")} with none of them ${dropped === 1 ? "is" : "are"} left out.`
      }
    />
  );
  const inTopics = read.site?.assertions.filter((a) => read.site!.conceptsOf.get(a.path)?.length);
  const stray = read.site ? read.site.assertions.length - inTopics!.length : 0;
  const answer = read.site && read.site.assertions.length > 0 && (
    <Answer
      verdict={
        stray
          ? `${stray.toLocaleString("en-US")} of ${plural(read.site.assertions.length, "claim")} ${stray === 1 ? "is" : "are"} in no topic.`
          : "Every claim has a topic."
      }
      action={
        stray > 0 && (
          <PageLink
            view="kb.assertions"
            params={{ gap: "assertion-no-concept", ...(product ? { product } : {}) }}
          >
            See {stray === 1 ? "it" : "them"}
          </PageLink>
        )
      }
    >
      {plural(read.site.concepts.length, "topic")}
      {read.site.concepts.length > 1 &&
        `, with ${plural(read.site.edges.length, "recorded link")} between them`}
      .
    </Answer>
  );
  const topics = {
    read,
    areas,
    product,
    picks,
    foot: <PageLink view="kb.review">Gaps and findings</PageLink>,
  };

  return (
    <SheetPage
      title="Knowledge"
      about="The topics this KB holds, how they connect, and the evidence behind them."
      tabs={{
        label: "Knowledge perspective",
        value: tab,
        options: TABS,
        onChange: (value) =>
          setViewParams({
            tab: value === "topics" ? null : value,
            layout: null,
            find: null,
            area: null,
            record: null,
            recordFolder: null,
          }),
      }}
    >
      {tab === "topics" && (
        <TopicLedger
          key="topics"
          {...topics}
          answer={narrowed || answer}
          links={
            whole && (
              <>
                {whole.assertions.length > 0 && (
                  <PageLink view="kb.assertions">
                    {allOf(whole.assertions.length, "claim")}
                  </PageLink>
                )}
                {whole.sources.length > 0 && (
                  <PageLink view="kb.sources">{allOf(whole.sources.length, "source")}</PageLink>
                )}
              </>
            )
          }
          leaf={(topic) => <TopicChanges site={read.site!} topic={topic} product={product} />}
        />
      )}
      {tab === "map" && (
        <TopicLedger
          key="map"
          {...topics}
          answer={narrowed}
          chart={(chosen, choose) => <MapChart site={read.site!} chosen={chosen} choose={choose} />}
          leaf={(topic) => <TopicChanges site={read.site!} topic={topic} product={product} />}
        />
      )}
      {tab === "holdings" && (
        <>
          {(products.length > 1 || product) && <Tools>{picks}</Tools>}
          {narrowed}
          {read.site && incompleteNote(read.site) && <Rule alert>{incompleteNote(read.site)}</Rule>}
          <SectionBody status={sectionStatus(read.query)} what="what each topic holds">
            {() => read.site && <Holdings site={read.site} product={product} />}
          </SectionBody>
        </>
      )}
      {tab === "sources" && (
        <SourceLedger
          read={read}
          picks={picks}
          chart={(chosen, choose) => (
            <>
              {narrowed}
              <DateChart site={read.site!} product={product} chosen={chosen} choose={choose} />
            </>
          )}
        />
      )}
    </SheetPage>
  );
}
