// Knowledge's topics on the Ledger, the ones holding the most claims first, with the open topic
// beside them. The Map tab draws them above the same rows.
import type { ReactNode } from "react";
import {
  Empty,
  Ledger,
  Row,
  sectionStatus,
  useLedgerSelection,
  usePageNavigation,
  useViewParams,
} from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { KIND_GROUPS, cmp } from "./lib/kinds.ts";
import { plural } from "./lib/labels.ts";
import { byKindGroup } from "./lib/site.ts";
import type { OAssertion, OConcept, Site } from "./lib/site.ts";
import { DateValue, NoMatch } from "./parts.tsx";
import { TopicLeaf } from "./leaves.tsx";
import { Count, Find, Tools } from "./sheet.tsx";
import { incompleteNote, label, useSite } from "./site/data.tsx";

/** What chat is handed for a topic: the counts on its row and the records behind them. The live
 * lookup reads the topic's full relations, which can hold records outside a product filter. */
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

/** The newest dated source any of these claims was drawn from. */
function latestSource(site: Site, claims: readonly string[]) {
  let latest = "";
  for (const path of claims) {
    const raw = (site.byPath.get(path) as OAssertion | undefined)?.provenanceSource;
    const date = raw ? site.dates.get(site.resolveSource(raw) ?? "")?.date : undefined;
    if (date && date > latest) latest = date;
  }
  return latest;
}

/** What kinds of claim a topic holds, as long as it holds many. */
function Holds({ site, claims, most }: { site: Site; claims: string[]; most: number }) {
  const groups = byKindGroup(site, claims);
  const words = groups.map((g) => `${g.items.length} ${g.label.toLocaleLowerCase()}`).join(", ");
  return (
    <span className="ak-holds" role="img" aria-label={words} title={words}>
      {groups.map((g) => (
        <i
          key={g.id}
          style={{
            width: `${(g.items.length / most) * 100}%`,
            background: `var(--kind-${g.id})`,
          }}
        />
      ))}
    </span>
  );
}

/** The kind colours every bar and circle on these pages uses. */
export const KindKey = () =>
  KIND_GROUPS.map((g) => (
    <span key={g.id} className="ak-kinds">
      <i style={{ background: `var(--kind-${g.id})` }} aria-hidden="true" />
      {g.label}
    </span>
  ));

const none = <span className="ak-none">None</span>;

export function TopicLedger({
  read: { site, query },
  product = "",
  picks,
  links,
  answer,
  chart,
  foot,
}: {
  read: { site: Site | undefined; query: ReturnType<typeof useSite>["query"] };
  product?: string;
  picks?: ReactNode;
  links?: ReactNode;
  /** The sentence above the list, while nothing narrows it. */
  answer?: ReactNode;
  /** Draws the topics above their rows. */
  chart?: (chosen: string | undefined, choose: (path: string) => void) => ReactNode;
  foot?: ReactNode;
}) {
  const params = useViewParams();
  const { setViewParams } = usePageNavigation();
  const find = typeof params.find === "string" ? params.find : "";
  const members = (path: string) => site?.members.get(path) ?? [];
  const wanted = find.trim().toLocaleLowerCase();
  const rows = (site?.concepts ?? [])
    .filter((c) =>
      `${label(c)} ${c.headline ?? ""} ${c.aoId ?? ""}`.toLocaleLowerCase().includes(wanted),
    )
    .sort(
      (a, b) =>
        members(b.path).length - members(a.path).length ||
        cmp(label(a), label(b)) ||
        cmp(a.path, b.path),
    );
  const selection = useLedgerSelection({ ids: rows.map((c) => c.path), param: "concept" });
  const open = rows.find((c) => c.path === selection.selected);
  const most = Math.max(1, ...rows.map((c) => members(c.path).length));
  return (
    <Ledger
      label="Topics by number of claims"
      what="the topics"
      status={sectionStatus(query)}
      partial={site && incompleteNote(site)}
      markWidth={0}
      selection={selection}
      columns={[
        { label: "Topic" },
        { label: "What it holds", width: "minmax(80px, 0.3fr)", narrow: "hide" },
        { label: "Related", width: "56px", align: "end", narrow: "hide" },
        { label: "Latest source", width: "92px", align: "end", narrow: "hide" },
        { label: "Claims", width: "54px", align: "end" },
      ]}
      answer={
        <>
          {!find && answer}
          {site && chart?.(open?.path, (path) => selection.select(path, { push: true }))}
          <Tools>
            <Find
              label="Find a topic"
              placeholder={
                site?.concepts.length
                  ? `Find one of ${plural(site.concepts.length, "topic")}`
                  : "Find a topic"
              }
              value={find}
              onChange={(value) => setViewParams({ find: value || null }, { replace: true })}
            />
            {picks}
            {find ? (
              <Count n={rows.length} one="topic" />
            ) : (
              links && <span className="ak-tools-end">{links}</span>
            )}
          </Tools>
        </>
      }
      foot={
        site &&
        site.assertions.length + site.concepts.length > 0 && (
          <>
            {/* The map says the colours under itself. */}
            {!chart && (
              <span className="ak-kinds-wide">
                <KindKey />
              </span>
            )}
            {foot && <span className="ak-foot-end">{foot}</span>}
          </>
        )
      }
      leaf={
        open && site && <TopicLeaf key={open.path} topic={open} site={site} product={product} />
      }
    >
      {site &&
        rows.map((c) => {
          const claims = members(c.path);
          const latest = latestSource(site, claims);
          return (
            <Row
              key={c.path}
              id={c.path}
              node={c.ref as ViewNodeRef}
              view="ao-kb.concept"
              title={label(c)}
              detail={c.headline !== label(c) && c.headline}
              data-rhizome-cite={topicTarget(site, c, product)}
            >
              {claims.length > 0 ? <Holds site={site} claims={claims} most={most} /> : null}
              {site.related.get(c.path)?.length || none}
              {latest ? <DateValue value={latest} short /> : null}
              {claims.length || none}
            </Row>
          );
        })}
      {site &&
        !rows.length &&
        (site.concepts.length ? (
          <NoMatch what="topics" />
        ) : product ? (
          <Empty title="No topic has a claim for this product">
            The claims themselves are in the list of all claims.
          </Empty>
        ) : (
          <Empty title="No topics yet">
            Ask an agent to process a source. Its claims are filed under topics, which show here.
          </Empty>
        ))}
    </Ledger>
  );
}
