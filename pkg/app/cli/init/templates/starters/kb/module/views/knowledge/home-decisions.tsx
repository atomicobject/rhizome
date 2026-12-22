// Decision check's search: the decisions a name or a topic finds, the ones that hold now first, then
// the ones not known to hold, and the ones replaced since below them. The search matches decision
// names in the orientation query; the decisions it matched then get the decision scope read (status,
// dates and supersedes links, no bodies; SPEC-0135 R5).
import { Fragment, useMemo } from "react";
import type { ReactNode } from "react";
import { Answer, Band, Empty, Mark, Row, sectionStatus } from "@rhizome/kit";
import type { LedgerProps } from "@rhizome/kit";
import { claimCite } from "./lib/cite.ts";
import { doubt, nameMatches, nameSearchParams } from "./lib/decisions.ts";
import { plural } from "./lib/labels.ts";
import { laterThan, monthOf, replacementsOf, shortDate } from "./lib/replacements.ts";
import type { OAssertion, OConcept, Site } from "./lib/site.ts";
import { ClaimLeaf, PageLink } from "./leaves.tsx";
import { DateValue, today } from "./parts.tsx";
import { useFold } from "./sheet.tsx";
import { label, useDecisionScope, useSite } from "./site/data.tsx";
import type { DecisionRecord } from "./site/data.tsx";

export const isDecision = (a: { kind?: string | null }) => a.kind === "decision";
const kindWord = (a: DecisionRecord) => (a.kind ? a.kind.toLocaleLowerCase() : "record");

/** Where a decision was recorded: its provenance source's name, from the orientation query. */
function origin(site: Site, path: string) {
  const raw = (site.byPath.get(path) as OAssertion | undefined)?.provenanceSource;
  const source = raw ? site.byPath.get(site.resolveSource(raw) ?? "") : undefined;
  return source && label(source);
}

/** What the page's one Ledger shows: its props, the rows a reader can open, and their leaves. */
export type Listing = Omit<LedgerProps, "selection" | "leaf"> & {
  ids: string[];
  leafOf: (id: string) => ReactNode;
};

export function useFoundDecisions(term: string, concept: string): Listing {
  const { site, query } = useSite();
  const topic = concept ? (site?.byPath.get(concept) as OConcept | undefined) : undefined;
  // Names and IDs from the orientation query, the predicate the assertion list runs under
  // `match=name`, so the count here is the count there.
  const named = useMemo(
    () =>
      site && (term || concept)
        ? site.assertions.filter(
            (a) =>
              isDecision(a) &&
              (!concept || !!site.conceptsOf.get(a.path)?.includes(concept)) &&
              nameMatches(a, term),
          )
        : [],
    [site, term, concept],
  );
  const scoped = useDecisionScope(
    named.map((a) => a.path),
    site,
  );
  const { all } = scoped;
  const short = !!query.error || scoped.short;
  // A replacement that was not read could be the one that ends it.
  const why = (a: DecisionRecord) =>
    doubt(a, today()) ?? (short ? "May have been replaced" : undefined);
  const { unreplaced, replaced } = useMemo(() => {
    const byPath = new Map((scoped.records ?? []).map((a) => [a.path, a]));
    const gone = new Set(all.map((r) => r.replaced.path));
    const found = named
      .flatMap((a) => byPath.get(a.path) ?? [])
      .sort((a, b) => (b.validFrom ?? "").localeCompare(a.validFrom ?? ""));
    return {
      unreplaced: found.filter((a) => !gone.has(a.path)),
      replaced: found.filter((a) => gone.has(a.path)),
    };
  }, [named, scoped.records, all]);
  const holding = unreplaced.filter((a) => !why(a));
  const unsettled = unreplaced.filter(why);
  const fold = useFold("item", (id) => replaced.some((a) => a.path === id), true);
  const n = named.length;
  const about = [
    topic && `on ${topic.name || topic.title}`,
    term && `${n === 1 ? "names" : "name"} “${term}”`,
  ]
    .filter(Boolean)
    .join(" ");

  const row = (a: DecisionRecord) => {
    const by = replacementsOf(a.path, all).find((r) => r.replaced.path === a.path)?.current;
    const last = by && laterThan(by.path, all).at(-1)?.current;
    const head = last && !why(last) ? last : undefined;
    const open = by ? undefined : why(a);
    return (
      <Row
        key={a.path}
        id={a.path}
        node={a.ref}
        view="kb.assertion"
        mark={
          <Mark
            kind="decision"
            fill={by ? "dashed" : open ? "ring" : "done"}
            label={by ? "Replaced" : (open ?? "Holds now")}
          />
        }
        title={label(a)}
        wrap
        detail={
          by
            ? [
                `Replaced by the ${monthOf(by.validFrom) ?? "later"} ${kindWord(by)}`,
                head && `the ${monthOf(head.validFrom) ?? "later"} ${kindWord(head)} holds now`,
              ]
                .filter(Boolean)
                .join("; ")
            : open
        }
        {...claimCite({ ...a, title: label(a) })}
      >
        {site && origin(site, a.path)}
        {shortDate(a.validFrom) && <DateValue value={a.validFrom} short />}
      </Row>
    );
  };
  return {
    label: "Decisions found",
    what: "decisions",
    ids: [...holding, ...unsettled, ...(fold.open ? replaced : [])].map((a) => a.path),
    status: sectionStatus(query, ...(n ? [scoped.query] : [])),
    partial: short
      ? "Not every decision was read in full, so one may be missing or already replaced."
      : undefined,
    columns: [
      { label: "Decision" },
      { label: "Recorded from", width: "180px", narrow: "hide" },
      { label: "Holds from", width: "84px", align: "end" },
    ],
    answer: n > 0 && (
      <Answer
        mark={<Mark kind="decision" fill="done" label="Decisions" />}
        verdict={`${plural(n, "decision")} ${about}.`}
        after={
          replaced.length === n && !short
            ? `${n === 1 ? "It has" : "All have"} been replaced by a decision this search does not name.`
            : unreplaced.length + replaced.length > 0 &&
              holding.length < n &&
              `${[
                holding.length &&
                  `${holding.length} ${holding.length === 1 ? "holds" : "hold"} now`,
                unsettled.length &&
                  `${unsettled.length} ${unsettled.length === 1 ? "is" : "are"} not known to hold`,
                replaced.length &&
                  `${replaced.length} ${replaced.length === 1 ? "has" : "have"} been replaced`,
              ]
                .filter(Boolean)
                .join("; ")}.`
        }
        action={
          <PageLink view="kb.assertions" params={nameSearchParams(term, concept)}>
            Open in the claims list
          </PageLink>
        }
      />
    ),
    leafOf: (path) => {
      const claim = site?.byPath.get(path) as OAssertion | undefined;
      const read = scoped.records?.find((a) => a.path === path);
      const open = read && why(read);
      return (
        claim &&
        site && (
          <ClaimLeaf
            claim={{
              ...claim,
              status: read?.status,
              validFrom: read?.validFrom,
              validUntil: read?.validUntil,
            }}
            site={site}
            all={all as never}
            states={replaced.some((a) => a.path === path) ? ["Replaced"] : open ? [open] : []}
          />
        )
      );
    },
    children: (
      <>
        {holding.length > 0 && holding.length < n && (
          <Band title="Holds now" count={holding.length} />
        )}
        {holding.map(row)}
        {unsettled.length > 0 && <Band title="Not known to hold" count={unsettled.length} />}
        {unsettled.map(row)}
        {replaced.length > 0 && (
          <Fragment key="replaced">
            <Band
              title="Replaced since"
              count={replaced.length}
              open={fold.open}
              onToggle={fold.toggle}
            />
            {fold.open && replaced.map(row)}
          </Fragment>
        )}
        {site && !n && (
          <Empty
            title={
              short
                ? "Nothing found in what was read"
                : term
                  ? `No decision ${topic ? "on this topic " : ""}is named “${term}”`
                  : "No decision is recorded on this topic"
            }
          >
            <PageLink
              view="kb.assertions"
              params={{ ...(term ? { find: term } : {}), ...(concept ? { concept } : {}) }}
            >
              {term ? "Search every claim’s text instead" : "See its claims instead"}
            </PageLink>
          </Empty>
        )}
      </>
    ),
  };
}
