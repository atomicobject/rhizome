// What Home counts, and the leaves only Home has: a next move with the records it is about, a
// product with its share of everything, an area with what it holds, and a run in its own words.
import type { ReactNode } from "react";
import { Ask, Leaf, LeafItem, Section } from "@rhizome/kit";
import type { LeafFact, ViewParamValue } from "@rhizome/kit";
import { ArrowUpRight, Boxes, History, Layers } from "lucide-react";
import type { Data } from "./decisions.tsx";
import { inProduct, loggedClaimPaths, openQuestion } from "./lib/decisions.ts";
import { capital, plural } from "./lib/labels.ts";
import { lensOf } from "./lib/lenses.ts";
import type { ModelRow } from "./lib/lenses.ts";
import { PageAction, PageLink } from "./leaves.tsx";
import { isOpen } from "./model-rows.tsx";
import { DateValue } from "./parts.tsx";

/** Entries in phase-state.md read "2026-12-08 — what the run did". */
export const dateOf = (value?: string) => value?.split(" — ")[0];
export const detailOf = (value?: string) => value?.split(" — ").slice(1).join(" — ");

export const isFollowUp = (r: ModelRow) => r.kind === "follow-up";
// The counting rule every area shares: model records are every product model record but follow-ups.
// System shows all but the scope lens, and Definition & delivery shows the scope records.
export const isScope = (r: ModelRow) => lensOf(r.kind).id === "scope";
export const inSystem = (r: ModelRow) => !isFollowUp(r) && !isScope(r);
/** Decision claims that no decisions.md entry links, as the Decision log tab counts them. */
export const unloggedOf = (d: Data) => {
  const logged = loggedClaimPaths(d.log ?? [], d.claimOf);
  return d.claims.filter((c) => c.kind === "decision" && !logged.has(c.path));
};

/** A page of this knowledge base, and the part of it a row is about. */
export type Place = { view: string; name: string; params?: Record<string, ViewParamValue> };
const OpenPlace = ({ place }: { place: Place }) => (
  <PageAction view={place.view} params={place.params} icon={<ArrowUpRight />} shortcut="Enter">
    Open {place.name}
  </PageAction>
);

export type Move = {
  id: string;
  title: string;
  /** How the sentence above the list names it. */
  said: string;
  why: string;
  place: Place;
  request?: string;
  mark: ReactNode;
  items: ReactNode[];
  /** How many records it is about, when the leaf does not list them all. */
  count: number;
};

export function MoveLeaf({ move }: { move: Move }) {
  return (
    <Leaf
      kind={<>{move.mark} Next up</>}
      title={move.title}
      sentence
      lead={move.why}
      actions={
        <>
          <OpenPlace place={move.place} />
          {move.request && <Ask text={move.request} />}
        </>
      }
    >
      <Section title="What it is about" count={move.count || undefined}>
        <ul>{move.items}</ul>
        {move.count > move.items.length && <p>and {move.count - move.items.length} more</p>}
      </Section>
    </Leaf>
  );
}

const CONFIDENCE = ["validated", "hypothesis", "guess"] as const;
export type ProductRow = {
  slug: string;
  label: string;
  claims: number;
  by: { confidence: string; n: number }[];
  system: number;
  scope: number;
  questions: number;
  followUps?: number;
};
/** Each product's share: its own records and those tagged for every product. */
export function productRows(d: Data, model: ModelRow[], label: (slug: string) => string) {
  const slugs = [...new Set(d.claims.flatMap((c) => c.products).filter((p) => p !== "*"))].sort();
  const tagged = model.some((r) => isFollowUp(r) && r.products.length);
  if (slugs.length < 2) return [];
  return slugs.map((slug): ProductRow => {
    const claims = d.claims.filter((c) => inProduct(c.products, slug));
    const own = model.filter((r) => inProduct(r.products, slug));
    return {
      slug,
      label: label(slug),
      claims: claims.length,
      by: CONFIDENCE.map((confidence) => ({
        confidence,
        n: claims.filter((c) => c.confidence === confidence).length,
      })),
      system: own.filter(inSystem).length,
      scope: own.filter(isScope).length,
      questions: claims.filter(openQuestion).length,
      followUps: tagged ? own.filter((r) => isFollowUp(r) && isOpen(r)).length : undefined,
    };
  });
}
/** How sure the knowledge base is of a product's claims, in words. */
export const sureness = (p: ProductRow) =>
  p.by
    .filter((c) => c.n)
    .map((c) => `${c.n} ${c.confidence}`)
    .join(", ");

export const ProductMark = () => <Boxes size={15} aria-label="Product" />;

export function ProductLeaf({ product: p }: { product: ProductRow }) {
  const link = (n: number, view: string, what: string, params?: Record<string, ViewParamValue>) =>
    n > 0 && (
      <PageLink view={view} params={{ ...params, product: p.slug }}>
        {what}
      </PageLink>
    );
  return (
    <Leaf
      kind={
        <>
          <ProductMark /> Product <code className="ak-key">{p.slug}</code>
        </>
      }
      title={p.label}
      facts={[
        { label: "Claims", value: link(p.claims, "ao-kb.assertions", plural(p.claims, "claim")) },
        {
          label: "Model",
          value:
            p.system || p.scope ? (
              <ul>
                {p.system > 0 && (
                  <LeafItem>
                    {link(p.system, "ao-kb.system", `${plural(p.system, "record")} in System`)}
                  </LeafItem>
                )}
                {p.scope > 0 && (
                  <LeafItem>
                    {link(p.scope, "ao-kb.delivery", plural(p.scope, "scope record"))}
                  </LeafItem>
                )}
              </ul>
            ) : (
              "Nothing is modelled yet"
            ),
        },
        {
          label: "Open questions",
          value:
            link(p.questions, "ao-kb.decisions", plural(p.questions, "question"), {
              tab: "questions",
            }) || "None",
        },
        {
          label: "Follow-ups",
          value:
            p.followUps !== undefined &&
            (link(p.followUps, "ao-kb.delivery", plural(p.followUps, "open follow-up"), {
              tab: "followups",
            }) ||
              "None open"),
        },
      ]}
      actions={
        <OpenPlace
          place={{ view: "ao-kb.overview", name: "Knowledge", params: { product: p.slug } }}
        />
      }
    >
      <Section title="How sure its claims are">
        <span className="ak-share" role="img" aria-label={sureness(p)} title={sureness(p)}>
          {p.by
            .filter((c) => c.n)
            .map((c) => (
              <i key={c.confidence} data-confidence={c.confidence} style={{ flexGrow: c.n }} />
            ))}
        </span>
        <p className="ak-share-key">
          {p.by
            .filter((c) => c.n)
            .map((c) => (
              <span key={c.confidence}>
                <i data-confidence={c.confidence} aria-hidden="true" />
                <span>
                  <b>{c.n}</b> {c.confidence}
                </span>
              </span>
            ))}
        </p>
      </Section>
      <Section title="What counts here">
        <p>Its own records and those tagged for every product.</p>
      </Section>
    </Leaf>
  );
}

/** One of the knowledge base's pages: what it answers, and what it holds now. */
export type Area = Place & {
  about: string;
  /** The count the list ends the row with. */
  holds: string;
  /** `held` marks the line that count already says. */
  lines: { text: string; place: Place; held?: boolean }[];
};

export const AreaMark = () => <Layers size={15} aria-label="Page" />;

export function AreaLeaf({ area }: { area: Area }) {
  return (
    <Leaf
      kind={
        <>
          <AreaMark /> Page
        </>
      }
      title={area.name}
      lead={area.about}
      actions={<OpenPlace place={area} />}
    >
      {area.lines.length > 0 && (
        <Section title="What it holds now">
          <ul>
            {area.lines.map(({ text, place }) => (
              <LeafItem key={text}>
                <PageLink view={place.view} params={place.params}>
                  {capital(text)}
                </PageLink>
              </LeafItem>
            ))}
          </ul>
        </Section>
      )}
    </Leaf>
  );
}

export type Run = { id: string; title: string; date?: string; text: string };
export const RunMark = () => <History size={15} aria-label="A run" />;
export function RunLeaf({ run, facts }: { run: Run; facts: LeafFact[] }) {
  return (
    <Leaf
      kind={
        <>
          <RunMark /> Recorded by the run
        </>
      }
      aside={<DateValue value={run.date} />}
      title={run.title}
      lead={run.text || "The run left no note of what it did."}
      facts={facts}
    />
  );
}
