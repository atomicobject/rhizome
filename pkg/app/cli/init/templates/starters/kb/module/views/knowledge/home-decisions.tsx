// Home's way into decisions: look up the current position on a topic, see what it replaced and
// open the comparison; then the ways into the evidence. The search matches decision names in the
// orientation query; the decisions it matched then get the decision scope read (dates and
// supersedes links, no bodies; SPEC-0135 R5). Each link opens the list it counts with the same
// params, so the numbers agree.
import { useEffect, useImperativeHandle, useMemo, useRef, useState } from "react";
import type { ReactNode, RefObject } from "react";
import type { ViewNodeRef } from "@rhizome/kit";
import {
  NodeLink,
  SectionBody,
  sectionStatus,
  usePageNavigation,
  useViewParams,
} from "@rhizome/kit";
import {
  ArrowRight,
  ArrowUpRight,
  BookOpen,
  CalendarDays,
  ChevronDown,
  FileCheck2,
  GitCompareArrows,
  Network,
  NotebookText,
  Search,
  X,
} from "lucide-react";
import { nameMatches, nameSearchParams } from "./lib/decisions.ts";
import { showsChip, termStart, termStep } from "./lib/term-field.ts";
import type { TermEvent } from "./lib/term-field.ts";
import { plural } from "./lib/labels.ts";
import { laterThan, monthOf, pairParams, replacementsOf, shortDate } from "./lib/replacements.ts";
import type { Replacement } from "./lib/replacements.ts";
import type { OAssertion, OConcept, Site } from "./lib/site.ts";
import { ListLink, label, useDecisionScope, useSite } from "./site/data.tsx";
import type { DecisionRecord } from "./site/data.tsx";
import "./decision.css";

const SHOWN = 5;
type Pair = Replacement<DecisionRecord>;
const isDecision = (a: { kind?: string | null }) => a.kind === "decision";
const kindWord = (a: DecisionRecord) => (a.kind ? a.kind.toLocaleLowerCase() : "record");
const recordName = (a: DecisionRecord) => a.headline || a.title;
const topicName = (c: OConcept) => c.headline || c.name || c.title;

/** A list row with a square glyph, a title and a line of detail, and an action at the right. */
function Row({
  glyph,
  title,
  detail,
  action,
}: {
  glyph: ReactNode;
  title: ReactNode;
  detail?: ReactNode;
  action?: ReactNode;
}) {
  return (
    <li className="kb-listrow kb-lg">
      <span className="kb-glyph" aria-hidden>
        {glyph}
      </span>
      <span className="kb-grow">
        <span className="kb-rowname">{title}</span>
        {detail && <span className="kb-detail kb-clamp">{detail}</span>}
      </span>
      {action && <span className="kb-edge">{action}</span>}
    </li>
  );
}

const dated = (a: DecisionRecord) => (
  <>
    {shortDate(a.validFrom) && <span className="kb-date">{shortDate(a.validFrom)} · </span>}
    <NodeLink className="link-title" node={a.ref} view="kb.assertion">
      {recordName(a)}
    </NodeLink>
  </>
);

/** The params that open one replacement: the search's own filters only when both records match
 * them, so the filtered list still holds the pair and leads with it. */
const pairLink = (r: Pair, scope: Record<string, string>, matched: Set<string>) => ({
  ...(matched.has(r.current.path) && matched.has(r.replaced.path) ? scope : {}),
  ...pairParams(r),
});

function DecisionRow({
  a,
  all,
  complete,
  scope,
  matched,
  text,
}: {
  a: DecisionRecord;
  all: Pair[];
  complete: boolean;
  scope: Record<string, string>;
  matched: Set<string>;
  text?: string;
}) {
  const mine = replacementsOf(a.path, all);
  const replacedBy = mine.find((r) => r.replaced.path === a.path);
  if (replacedBy) {
    const next = replacedBy.current;
    const head = complete && laterThan(next.path, all).at(-1)?.current;
    return (
      <Row
        glyph={<GitCompareArrows size={17} />}
        title={dated(a)}
        detail={
          `The ${monthOf(next.validFrom) ?? "later"} ${kindWord(next)} replaced this one.` +
          (head
            ? ` The ${monthOf(head.validFrom) ?? "later"} ${kindWord(head)} holds the position now.`
            : "")
        }
        action={
          <ListLink
            view="kb.assertions"
            params={{ ...pairLink(replacedBy, scope, matched), mode: "compare" }}
            className="kb-act"
          >
            Compare both
          </ListLink>
        }
      />
    );
  }
  const replaces = mine.find((r) => r.current.path === a.path);
  return (
    <Row
      glyph={<FileCheck2 size={17} />}
      title={dated(a)}
      detail={text}
      action={
        replaces ? (
          <ListLink
            view="kb.assertions"
            params={pairLink(replaces, scope, matched)}
            className="kb-act"
          >
            Open {kindWord(a)}
          </ListLink>
        ) : (
          <NodeLink className="kb-act" node={a.ref} view="kb.assertion">
            Open {kindWord(a)}
          </NodeLink>
        )
      }
    />
  );
}

/** What the header's Search the KB calls: open the search for editing and focus it. */
export type SearchHandle = { focus(): void };

/** The search term field; `lib/term-field.ts` holds its transitions. */
function TermField({ handle }: { handle?: RefObject<SearchHandle | null> }) {
  const params = useViewParams();
  const { setViewParams } = usePageNavigation();
  const find = typeof params.find === "string" ? params.find : "";
  const [state, setState] = useState(() => termStart(find));
  const live = useRef(state);
  const input = useRef<HTMLInputElement>(null);
  const chip = useRef<HTMLButtonElement>(null);
  const backToChip = useRef(false);
  const send = (e: TermEvent) => {
    const r = termStep(live.current, e);
    live.current = r.state;
    setState(r.state);
    if (r.commit !== undefined) setViewParams({ find: r.commit });
  };
  useEffect(() => {
    if (find !== live.current.find) send({ type: "external", find });
  }, [find]);
  useEffect(() => {
    if (state.editing) {
      input.current?.scrollIntoView({ block: "center" });
      input.current?.focus();
    } else if (backToChip.current) {
      backToChip.current = false;
      chip.current?.focus();
    }
  }, [state.editing]);
  useImperativeHandle(handle, () => ({ focus: () => send({ type: "open" }) }), []);
  if (showsChip(state))
    return (
      <span className="kb-chip kb-termchip">
        <button
          ref={chip}
          type="button"
          className="kb-chiptext"
          aria-label={`Edit the search “${state.find}”`}
          onClick={() => send({ type: "open" })}
        >
          {state.find}
        </button>
        <button type="button" aria-label="Clear the search" onClick={() => send({ type: "clear" })}>
          <X size={13} aria-hidden />
        </button>
      </span>
    );
  return (
    <label className="kb-term kb-term-sm">
      <Search size={14} aria-hidden />
      <input
        ref={input}
        type="search"
        aria-label="Find a decision by name"
        value={state.draft}
        placeholder="A screen, feature or customer"
        onChange={(e) => send({ type: "input", text: e.target.value })}
        onFocus={() => send({ type: "open" })}
        onBlur={() => send({ type: "blur" })}
        onKeyDown={(e) => {
          if (e.key === "Enter") {
            // Focus moves to the chip; without this the same keypress would click it open again.
            e.preventDefault();
            backToChip.current = !!state.draft.trim();
            send({ type: "enter" });
          }
        }}
      />
      {state.draft && (
        <button
          type="button"
          aria-label="Clear the search"
          // Keep focus in the field, so clearing does not commit the old text on blur.
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => send({ type: "clear" })}
        >
          <X size={13} aria-hidden />
        </button>
      )}
    </label>
  );
}

/** Where a decision was recorded: its provenance source's name, from the orientation query. */
function origin(site: Site, path: string) {
  const raw = (site.byPath.get(path) as OAssertion | undefined)?.provenanceSource;
  const source = raw ? site.byPath.get(site.resolveSource(raw) ?? "") : undefined;
  return source ? `Recorded from ${label(source)}.` : undefined;
}

function TopicSearch({ handle }: { handle?: RefObject<SearchHandle | null> }) {
  const { site, query: orientation } = useSite();
  const params = useViewParams();
  const { setViewParams } = usePageNavigation();
  const concept = typeof params.concept === "string" ? params.concept : "";
  const find = typeof params.find === "string" ? params.find : "";
  const term = find.trim();
  const topic = concept ? (site?.byPath.get(concept) as OConcept | undefined) : undefined;
  const topics = useMemo(
    () =>
      [...(site?.concepts ?? [])].sort((a, b) =>
        (a.name || a.title).localeCompare(b.name || b.title),
      ),
    [site],
  );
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
  const matches = useMemo(() => {
    const byPath = new Map((scoped.records ?? []).map((a) => [a.path, a]));
    const replaced = new Set(all.map((r) => r.replaced.path));
    return named
      .flatMap((a) => byPath.get(a.path) ?? [])
      .sort(
        (a, b) =>
          Number(replaced.has(a.path)) - Number(replaced.has(b.path)) ||
          (b.validFrom ?? "").localeCompare(a.validFrom ?? ""),
      );
  }, [named, scoped.records, all]);
  const matched = useMemo(() => new Set(named.map((a) => a.path)), [named]);
  const count = named.length;
  const shown = matches.slice(0, SHOWN);
  const members = concept ? (site?.members.get(concept)?.length ?? 0) : 0;
  const scope = nameSearchParams(term, concept);
  return (
    <div className="kb-block kb-topicsearch">
      <div className="kb-heading">
        <h2 className="kb-h2">Topic search</h2>
        <TermField handle={handle} />
        <span className="kb-pick kb-pick-btn">
          <ChevronDown size={15} aria-hidden />
          <select
            aria-label="Topic"
            value={concept}
            onChange={(e) => setViewParams({ concept: e.target.value || null })}
          >
            <option value="">All topics</option>
            {topics.map((c) => (
              <option key={c.path} value={c.path}>
                {c.name || c.title}
              </option>
            ))}
          </select>
        </span>
      </div>
      {scoped.short && (
        <p className="ak-incomplete" role="status">
          Some of these decisions could not be read in full, so a replacement may be missing.
        </p>
      )}
      <SectionBody
        status={sectionStatus(orientation, ...(count ? [scoped.query] : []))}
        what="decisions"
      >
        {() =>
          term || concept ? (
            <>
              <ul className="kb-rows">
                {topic && (
                  <Row
                    glyph={<NotebookText size={17} />}
                    title={
                      topic.ref ? (
                        <NodeLink
                          className="link-title"
                          node={topic.ref as ViewNodeRef}
                          view="kb.concept"
                        >
                          {topicName(topic)}
                        </NodeLink>
                      ) : (
                        topicName(topic)
                      )
                    }
                    detail={
                      term
                        ? `${count ? plural(count, "decision record") : "No decision record"} ${count === 1 ? "names" : "name"} “${term}” in this topic.`
                        : `${plural(count, "decision record")} in this topic.`
                    }
                    action={
                      <ListLink view="kb.assertions" params={{ concept }} className="kb-act">
                        All {plural(members, "assertion")}
                      </ListLink>
                    }
                  />
                )}
                {shown.map((a) => (
                  <DecisionRow
                    key={a.path}
                    a={a}
                    all={all}
                    complete={!scoped.short}
                    scope={scope}
                    matched={matched}
                    text={site ? origin(site, a.path) : undefined}
                  />
                ))}
              </ul>
              {count > SHOWN && (
                <p className="kb-more">
                  <ListLink view="kb.assertions" params={scope} className="kb-act">
                    All {plural(count, "decision")}
                    {term ? ` named “${term}”` : ""}
                    <ArrowRight size={14} aria-hidden />
                  </ListLink>
                </p>
              )}
              {!count && (
                <p className="kb-more kb-subtle">
                  No decision {topic ? "in this topic " : ""}
                  {term ? `is named “${term}”. ` : "is recorded. "}
                  <ListLink
                    view="kb.assertions"
                    params={{
                      ...(term ? { find: term } : {}),
                      ...(concept ? { concept } : {}),
                    }}
                    className="kb-act"
                  >
                    Search every assertion's text instead
                  </ListLink>
                </p>
              )}
            </>
          ) : (
            <p className="kb-subtle">
              Search a decision's name or pick a topic to find the decisions recorded on it.
            </p>
          )
        }
      </SectionBody>
    </div>
  );
}

/** "Check a product decision": what the page is for, the two ways in, then the topic search.
 * `searchRef` takes the topic search's handle, which the header's Search the KB calls. */
export function DecisionCheck({ searchRef }: { searchRef?: RefObject<SearchHandle | null> }) {
  const { site } = useSite();
  const decisions = site ? site.assertions.filter(isDecision).length : 0;
  return (
    <>
      <div className="kb-block">
        <div className="kb-reading">
          <h3>Check a product decision</h3>
          <p>
            Look up the current position, see what it replaced and inspect the sources behind both
            records.
          </p>
          <div className="kb-actions">
            <ListLink
              view="kb.assertions"
              params={{ assertionKind: "decision" }}
              className="kb-act"
              label={decisions ? `Browse ${plural(decisions, "decision")}` : undefined}
            >
              Browse decisions
              <ArrowRight size={14} aria-hidden />
            </ListLink>
            <ListLink view="kb.decisions" params={{ tab: "log" }} className="kb-act">
              Open decision log
              <BookOpen size={14} aria-hidden />
            </ListLink>
          </div>
        </div>
      </div>
      <TopicSearch handle={searchRef} />
    </>
  );
}

/** Ways into the evidence, each opening the full list it counts. */
export function BrowseEvidence() {
  const { site } = useSite();
  if (!site) return null;
  return (
    <div className="kb-block">
      <div className="kb-heading">
        <h2 className="kb-h2">Browse the evidence</h2>
        <ListLink view="kb.overview" className="kb-act">
          {plural(site.concepts.length, "topic")}
        </ListLink>
        <ListLink view="kb.assertions" className="kb-act">
          {plural(site.assertions.length, "assertion")}
        </ListLink>
      </div>
      <ul className="kb-rows">
        <li>
          <ListLink
            view="kb.overview"
            params={{ tab: "sources" }}
            className="kb-listrow kb-linkrow"
          >
            <CalendarDays size={16} className="kb-sym" aria-hidden />
            <span className="kb-grow">
              {/* The dated count, as Sources by date heads its own page. */}
              <span className="kb-rowname">{plural(site.dated.length, "source")} by date</span>
              <span className="kb-detail">Find the record of a meeting or a decision.</span>
            </span>
            <ArrowUpRight size={16} className="kb-chev" aria-hidden />
          </ListLink>
        </li>
        <li>
          <ListLink view="kb.trace" className="kb-listrow kb-linkrow">
            <Network size={16} className="kb-sym" aria-hidden />
            <span className="kb-grow">
              <span className="kb-rowname">Trace a claim</span>
              <span className="kb-detail">Inspect the source and see which topics use it.</span>
            </span>
            <ArrowUpRight size={16} className="kb-chev" aria-hidden />
          </ListLink>
        </li>
      </ul>
    </div>
  );
}
