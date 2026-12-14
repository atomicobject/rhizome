// One decision, three ways to read it. When a filtered assertion list holds a claim and the claim
// that replaced it (or the list's `compare` and `with` params name the pair), the list leads with:
// - Answer: the current position above the records, with the explicit replacement link;
// - Compare: both positions side by side, what the decision log records about them, and the
//   evidence they cite;
// - Trace: the replacement and the citations drawn as labelled arrows, with an inspector.
// Every word shown comes from the two records, their sources, the authored `supersedes` links and
// the decision log entry that links both records. When a later record replaced the newer one too,
// every mode says so first, so an obsolete position never reads as current.
import { useState } from "react";
import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  NodeLink,
  Segmented,
  usePageNavigation,
  useViewHeader,
  workspaceViewHref,
} from "@rhizome/kit";
import {
  ArrowDown,
  ArrowRight,
  ArrowUpRight,
  BookOpen,
  ChevronRight,
  FileText,
  Info,
  List,
  Network,
  Table2,
} from "lucide-react";
import {
  claimText,
  citations,
  name,
  objectKey,
  origin,
  refKey,
  sourceText,
} from "./lib/knowledge.ts";
import type { Assertion, Citation, Knowledge, RecordLink, Source } from "./lib/knowledge.ts";
import { makeResolver } from "./lib/relations.ts";
import type { Edge } from "./lib/relations.ts";
import { logEntryKey, loggedReplacement, parseLog, plain } from "./lib/decisions.ts";
import type { LoggedReplacement } from "./lib/decisions.ts";
import { plural, sentence } from "./lib/labels.ts";
import { contextOf } from "./lib/contexts.ts";
import { readPassage, readVaultText } from "./lib/passage.ts";
import {
  chainClaims,
  laterThan,
  monthOf,
  pairParams,
  passageName,
  replacements,
  replacementsOf,
  sharedEvidence,
  shortDate,
} from "./lib/replacements.ts";
import type { Replacement } from "./lib/replacements.ts";
import type { Site } from "./lib/site.ts";
import { DateValue, Record } from "./parts.tsx";
import { ListLink, productSlug } from "./site/data.tsx";
import { LOG } from "./decisions-parts.tsx";
import "./decision.css";

export const MODES = [
  { value: "answer", label: "Answer" },
  { value: "compare", label: "Compare" },
  { value: "trace", label: "Trace" },
] as const;
export type Mode = (typeof MODES)[number]["value"];
export const modeOf = (v: unknown): Mode | "table" =>
  v === "compare" || v === "trace" || v === "table" ? v : "answer";

/** The Answer / Compare / Trace switcher. Answer is the default, so it clears the param. */
export function ModeSwitch({ value }: { value: Mode | "table" }) {
  const { setViewParams } = usePageNavigation();
  return (
    <Segmented
      label="Read the decision as"
      value={value as Mode}
      options={MODES}
      onChange={(v) => setViewParams({ mode: v === "answer" ? null : v })}
      className="kb-modes"
    />
  );
}

/** Puts the switcher at the end of the workspace's tab row while `value` is set; false where the
 * workspace draws no header above the view, which then shows ModeSwitch itself. */
export function useModeHeader(value: Mode | "table" | undefined) {
  const { setViewParams } = usePageNavigation();
  return useViewHeader(
    value === undefined
      ? null
      : {
          switch: {
            id: "mode",
            label: "Read the decision as",
            value,
            options: [...MODES],
            onChange: (v) => setViewParams({ mode: v === "answer" ? null : v }),
          },
        },
  ).shown;
}

const VIEW_OF: Record<string, string> = {
  Assertion: "kb.assertion",
  Source: "kb.source",
  Concept: "kb.concept",
};
/** A teal action link that opens a record, with the outward arrow. */
function OpenLink({ record, children }: { record: RecordLink; children: ReactNode }) {
  return (
    <NodeLink className="kb-act" node={record.ref} view={VIEW_OF[record.ref.typeName ?? ""]}>
      {children}
      <ArrowUpRight size={14} aria-hidden />
    </NodeLink>
  );
}
/** A teal action that changes the mode. */
function ModeLink({
  mode,
  children,
  icon,
}: {
  mode: Mode | "table";
  children: ReactNode;
  icon: ReactNode;
}) {
  const { setViewParams } = usePageNavigation();
  return (
    <button
      type="button"
      className="kb-act"
      onClick={() => setViewParams({ mode: mode === "answer" ? null : mode })}
    >
      {children}
      {icon}
    </button>
  );
}

// ---- Replacement lines, for list rows and record pages.

/** A link that opens the assertion list on one replacement, naming both of its records. */
export const CompareLink = ({
  r,
  children = "Compare both",
  mode = "compare",
  className = "ak-quiet-link",
}: {
  r: Replacement<{ path: string }>;
  children?: ReactNode;
  mode?: Mode;
  className?: string;
}) => (
  <ListLink
    view="kb.assertions"
    params={{ ...pairParams(r), ...(mode === "answer" ? {} : { mode }) }}
    className={className}
  >
    {children}
  </ListLink>
);

/** One line under a claim's title naming what replaced it, or what it replaced. */
export function ReplacementLine({ path, all }: { path: string; all: Replacement[] }) {
  const mine = replacementsOf(path, all);
  if (!mine.length) return null;
  return (
    <span className="ak-meta kb-replaces">
      {mine.map((r, i) => (
        <span key={`${r.current.path}>${r.replaced.path}`}>
          {i > 0 && " · "}
          {r.current.path === path ? "Replaces " : "Replaced by "}
          <Record record={r.current.path === path ? r.replaced : r.current} />
          {r.current.path !== path && r.current.validFrom && (
            <>
              {" "}
              from <DateValue value={r.current.validFrom} />
            </>
          )}
          {" · "}
          <CompareLink r={r} />
        </span>
      ))}
    </span>
  );
}

/** For a record page: a reader who lands on a replaced claim sees its replacement first. */
export function ReplacementNote({
  a,
  data,
  edges,
}: {
  a: Assertion;
  data: Knowledge;
  edges: Edge[];
}) {
  const all = replacements(data.assertion, edges);
  const mine = replacementsOf(a.path, all);
  if (!mine.length) return null;
  const replaced = mine.some((r) => r.replaced.path === a.path);
  // The replacement was itself replaced: name the record that holds the position now.
  const chain = laterThan(a.path, all);
  const head = chain.length > 1 ? chain.at(-1) : undefined;
  return (
    <p className={replaced ? "kb-replaced-note is-replaced" : "kb-replaced-note"} role="note">
      {replaced ? "This is no longer the current position. " : ""}
      <ReplacementLine path={a.path} all={mine} />
      {head && (
        <span className="ak-meta kb-replaces">
          That was replaced in turn; <Record record={head.current} /> holds the position now
          {head.current.validFrom && (
            <>
              {" "}
              from <DateValue value={head.current.validFrom} />
            </>
          )}
          {" · "}
          <CompareLink r={head} />
        </span>
      )}
    </p>
  );
}

/** Above a comparison whose newer record was itself replaced: which record holds the position
 * now, and a link to the next step of the chain. */
function LaterNote({ r, later }: { r: Replacement; later: Replacement[] }) {
  if (!later.length) return null;
  const next = later[0],
    head = later.at(-1)!.current;
  return (
    <p className="kb-replaced-note is-replaced kb-laternote" role="note">
      Neither record is the current position. <Record record={next.current} /> replaced{" "}
      <Record record={r.current} />
      {next.current.validFrom && (
        <>
          {" "}
          on <DateValue value={next.current.validFrom} />
        </>
      )}
      {head !== next.current && (
        <>
          , and <Record record={head} /> holds the position now
        </>
      )}
      .{" "}
      <CompareLink r={next} className="kb-act">
        Compare those two
      </CompareLink>
    </p>
  );
}

// ---- Shared reads

type Side = { a: Assertion; origin?: Citation; lines?: { start: number; end: number } };
/** Both origin citations and, where the locator resolves, the passage's line range. */
function useSides(r: Replacement, data: Pick<Knowledge, "source">) {
  const sides = [r.current, r.replaced].map((a) => ({ a, origin: origin(a, data.source) }));
  const read = useQuery({
    queryKey: ["kb", "decision-passages", r.current.path, r.replaced.path, objectKey(data)],
    queryFn: () =>
      Promise.all(
        sides.map(async ({ origin: c }) => {
          if (!c?.source || !c.locator) return undefined;
          const p = await readPassage(sourceText(c.source), c.locator, c.raw);
          return p.status === "resolved" ? { start: p.startLine, end: p.endLine } : undefined;
        }),
      ),
  });
  const [current, replaced] = sides.map((s, i) => ({ ...s, lines: read.data?.[i] })) as [
    Side,
    Side,
  ];
  return { current, replaced };
}

type Logged = LoggedReplacement & { path: string; product?: string };
/** The decision log entry that links both records: the vault's log, then each of their products'
 * logs. Null when no entry names both. */
function useLogged(r: Replacement) {
  const products = [
    ...new Set([...(r.current.products ?? []), ...(r.replaced.products ?? [])]),
  ].filter(productSlug);
  return useQuery({
    queryKey: ["kb", "decision-log-entry", r.current.path, r.replaced.path, products.join(",")],
    queryFn: async (): Promise<Logged | null> => {
      const resolve = makeResolver(
        [r.current, r.replaced].map((a) => ({ key: a.path, kbId: a.kbId, notePath: a.path })),
      );
      const files = [
        { path: LOG, product: undefined },
        ...products.map((product) => ({ path: `products/${product}/${LOG}`, product })),
      ];
      for (const file of files) {
        const text = await readVaultText(file.path).catch(() => undefined);
        const found =
          text &&
          loggedReplacement(parseLog(text), (t) => resolve(t), r.current.path, r.replaced.path);
        if (found) return { ...found, ...file };
      }
      return null;
    },
    staleTime: 60_000,
  });
}

/** The Decisions page's log, opened at `logged`'s entry. */
function LogLink({
  logged,
  className = "kb-act",
  children,
}: {
  logged?: Logged | null;
  className?: string;
  children: ReactNode;
}) {
  return (
    <ListLink
      view="kb.decisions"
      params={{
        tab: "log",
        ...(logged ? { item: logEntryKey(logged.entry) } : {}),
        ...(logged?.product ? { product: logged.product } : {}),
      }}
      className={className}
    >
      {children}
    </ListLink>
  );
}

const linesText = (lines?: { start: number; end: number }) =>
  lines
    ? lines.start === lines.end
      ? `Line ${lines.start}`
      : `Lines ${lines.start} to ${lines.end}`
    : undefined;
const sourceDate = (site: Site, s?: Source) => (s ? site.dates.get(s.path)?.date : undefined);
const kindWord = (a: Assertion) => (a.kind ? a.kind.toLocaleLowerCase() : "record");
const shareOf = ({ current, replaced }: { current: Side; replaced: Side }) =>
  sharedEvidence(
    { origin: current.origin, hash: current.a.provenanceQuoteHash, lines: current.lines },
    { origin: replaced.origin, hash: replaced.a.provenanceQuoteHash, lines: replaced.lines },
  );

/** The passage both records cite, or each one's, and the hash caveat. Two passages of one source
 * are two rows: only matching cited ranges are called shared. */
function SharedEvidence({ sides, site }: { sides: { current: Side; replaced: Side }; site: Site }) {
  const { current, replaced } = sides;
  const shared = shareOf(sides);
  const cited = shared.samePassage
    ? [current]
    : [current, replaced].filter((s) => s.origin?.source);
  if (!cited.length)
    return (
      <div className="kb-block">
        <h2 className="kb-h2">Shared evidence</h2>
        <p className="kb-subtle">Neither record names the source it was taken from.</p>
      </div>
    );
  const first = cited[0].origin!.source!;
  return (
    <div className="kb-block">
      <div className="kb-heading">
        <h2 className="kb-h2">{shared.samePassage ? "Shared evidence" : "Evidence"}</h2>
        <OpenLink record={first}>
          {cited.length > 1 && !shared.sameSource ? "Open first source" : "Open source"}
        </OpenLink>
      </div>
      {cited.map((s) => {
        const src = s.origin!.source!;
        const date = sourceDate(site, src);
        const where = linesText(s.lines);
        return (
          <div key={s.a.path} className="kb-listrow kb-tight">
            <FileText size={16} className="kb-sym" aria-hidden />
            <div className="kb-grow">
              <div className="kb-rowname">
                <Record record={src} />
                {passageName(s.origin?.locator) && (
                  <span className="kb-passage">, {passageName(s.origin?.locator)}</span>
                )}
              </div>
              <div className="kb-detail">
                {[
                  date && <DateValue key="d" value={date} />,
                  where,
                  !shared.samePassage && `Cited by ${name(s.a)}`,
                ]
                  .filter(Boolean)
                  .map((part, i) => (
                    <span key={i}>
                      {i > 0 && <span className="kb-sep">·</span>}
                      {part}
                    </span>
                  ))}
              </div>
            </div>
          </div>
        );
      })}
      <p className="kb-subtle">
        {shared.samePassage
          ? "Both records cite this passage. The recorded link between the decisions tells us which one replaced the other."
          : shared.sameSource
            ? "Both records cite this source, at different passages. The recorded link between the decisions tells us which one replaced the other."
            : "The records cite different sources. The recorded link between them tells us which one replaced the other."}
      </p>
      <p className="kb-hash">
        <Info size={14} aria-hidden />
        Passage hash unverified
        {shared.hash === "same" ? " · both records store the same hash" : ""}
      </p>
    </div>
  );
}

// ---- Answer

function RecordsTable({
  rows,
  r,
  title,
  count,
}: {
  rows: Assertion[];
  r: Replacement;
  title: string;
  count?: number;
}) {
  const { openNode } = usePageNavigation();
  const relation = (a: Assertion) =>
    a.path === r.current.path
      ? `Replaces the ${shortDate(r.replaced.validFrom) ?? "earlier"} ${kindWord(r.replaced)}`
      : a.path === r.replaced.path
        ? `Replaced by the ${shortDate(r.current.validFrom) ?? "later"} ${kindWord(r.current)}`
        : a.concepts.map((c) => c.name || c.title).join(" · ");
  const sorted = [...rows].sort(
    (a, b) => (b.validFrom ?? "").localeCompare(a.validFrom ?? "") || a.path.localeCompare(b.path),
  );
  return (
    <div className="kb-block kb-cut">
      <div className="kb-heading">
        <h2 className="kb-h2">
          {title}
          {count !== undefined && <span className="kb-num">{count.toLocaleString("en-US")}</span>}
        </h2>
        <ModeLink mode="table" icon={<Table2 size={14} aria-hidden />}>
          Open as table
        </ModeLink>
      </div>
      <div className="kb-records" role="table" aria-label={title}>
        <div className="kb-tr kb-thead" role="row">
          <span role="columnheader">Assertion</span>
          <span role="columnheader" aria-sort="descending">
            Valid from <ArrowDown size={14} aria-hidden />
          </span>
          <span role="columnheader">Stored confidence</span>
          <span role="columnheader">Updated</span>
          <span />
        </div>
        {sorted.map((a) => (
          <div
            key={a.path}
            className="kb-tr"
            role="row"
            onClick={(e) => {
              if ((e.target as HTMLElement).closest("a,button")) return;
              openNode(a.ref, { view: "kb.assertion" });
            }}
          >
            <div role="cell">
              <div className="kb-rowname">
                <Record record={a} />
              </div>
              {relation(a) && <div className="kb-detail">{relation(a)}</div>}
            </div>
            <span role="cell">
              <DateValue value={a.validFrom} />
            </span>
            <span role="cell">{a.confidence ? sentence(a.confidence) : "Not recorded"}</span>
            <span role="cell">
              <DateValue value={a.updatedAt} />
            </span>
            <NodeLink
              className="kb-chev"
              node={a.ref}
              view="kb.assertion"
              aria-label={`Open ${name(a)}`}
            >
              <ChevronRight size={15} aria-hidden />
            </NodeLink>
          </div>
        ))}
      </div>
    </div>
  );
}

function Related({ r }: { r: Replacement }) {
  const seen = new Set<string>();
  const concepts = [...r.current.concepts, ...r.replaced.concepts].filter(
    (c) => !seen.has(c.path) && !!seen.add(c.path),
  );
  if (!concepts.length) return null;
  return (
    <div className="kb-block">
      <div className="kb-heading kb-ruled">
        <h2 className="kb-h2">Related to this {kindWord(r.current)}</h2>
      </div>
      <div className="kb-rowline">
        {concepts.map((c) => (
          <NodeLink key={c.path} className="kb-related" node={c.ref} view="kb.concept">
            <ArrowUpRight size={15} aria-hidden />
            {c.name || c.title}
          </NodeLink>
        ))}
      </div>
    </div>
  );
}

function Answer({
  r,
  sides,
  site,
  rows,
}: {
  r: Replacement;
  sides: { current: Side; replaced: Side };
  site: Site;
  rows: Assertion[];
}) {
  const pairOnly =
    rows.length === 2 && rows.every((a) => a.path === r.current.path || a.path === r.replaced.path);
  return (
    <div className="kb-answer">
      <div className="kb-grid">
        <section className="kb-reading">
          <h3>{name(r.current)}</h3>
          <p>
            {plain(claimText(r.current))} It replaces <Record record={r.replaced} />
            {r.replaced.validFrom && (
              <>
                , valid from <DateValue value={r.replaced.validFrom} />
              </>
            )}
            .
          </p>
          <div className="kb-actions">
            <OpenLink record={r.current}>Open {kindWord(r.current)}</OpenLink>
            <ModeLink mode="compare" icon={<ArrowRight size={14} aria-hidden />}>
              Compare the two records
            </ModeLink>
          </div>
          <div className="kb-kicker">
            <span className="kb-mark">
              <i aria-hidden />
              Recorded {kindWord(r.current)}
            </span>
            {r.current.validFrom && (
              <>
                <span className="kb-sep">·</span>Valid from&nbsp;
                <DateValue value={r.current.validFrom} />
              </>
            )}
            <span className="kb-sep">·</span>
            <ModeLink mode="trace" icon={null}>
              How we know
            </ModeLink>
          </div>
        </section>
        <section className="kb-side">
          <SharedEvidence sides={sides} site={site} />
        </section>
      </div>
      <RecordsTable
        rows={rows.length > 25 ? [r.current, r.replaced] : rows}
        r={r}
        title={pairOnly || rows.length > 25 ? "Both records" : "Matching records"}
        count={pairOnly || rows.length > 25 ? undefined : rows.length}
      />
      <Related r={r} />
    </div>
  );
}

// ---- Compare

/** A record's title in a comparison heading: ink, teal on hover, opening the record. */
const TitleLink = ({ a }: { a: Assertion }) => (
  <NodeLink className="link-title" node={a.ref} view="kb.assertion">
    {name(a)}
  </NodeLink>
);

/** A stored phrase ended with one full stop. */
const stop = (text: string) => `${text.trim().replace(/[.\s]+$/, "")}.`;

function Compare({
  r,
  sides,
  site,
  logged,
  later,
}: {
  r: Replacement;
  sides: { current: Side; replaced: Side };
  site: Site;
  logged?: Logged | null;
  later: Replacement[];
}) {
  const shared = r.current.concepts.find((c) => r.replaced.concepts.some((o) => o.path === c.path));
  const sameEdit = !!r.current.updatedAt && r.current.updatedAt === r.replaced.updatedAt;
  const row = (label: string, before: ReactNode, after: ReactNode) => (
    <div className="kb-ctr" role="row" key={label}>
      <span role="rowheader">{label}</span>
      <div role="cell">{before || "Not recorded"}</div>
      <div role="cell">{after || "Not recorded"}</div>
    </div>
  );
  const month = monthOf(r.current.validFrom);
  const logDate = logged ? shortDate(logged.entry.date) : undefined;
  const next = later[0];
  return (
    <div className="kb-compare">
      <div className="kb-block">
        <div className="kb-heading">
          <h2 className="kb-h2">
            {shared
              ? `What changed for ${shared.name || shared.title}`
              : "What changed between the two records"}
          </h2>
          <ModeLink mode="answer" icon={<List size={14} aria-hidden />}>
            Show both records
          </ModeLink>
        </div>
        {/* The consequence in stored words only: the newer record's headline, and the
            alternative the log's Rejected field names. Without a Rejected clause there is no
            recorded consequence, so nothing is said. */}
        {logged?.rejected && (
          <p className="kb-mild kb-consequence">
            {next ? null : (
              <>
                <b>Applies now:</b> {stop(name(r.current))}{" "}
              </>
            )}
            <b>Ruled out in the {logDate} log:</b> {stop(logged.rejected)}
          </p>
        )}
        <div className="kb-comparetbl" role="table" aria-label="Earlier and later position">
          <div className="kb-ctr kb-top" role="row">
            <span role="rowheader">{shared ? shared.name || shared.title : ""}</span>
            <div role="columnheader">
              <span className="kb-when">
                <DateValue value={r.replaced.validFrom} />
              </span>
              <h3>
                <TitleLink a={r.replaced} />
              </h3>
            </div>
            <div role="columnheader">
              <span className="kb-when">
                <DateValue value={r.current.validFrom} />
                {next ? " · later replaced" : ""}
              </span>
              <h3>
                <TitleLink a={r.current} />
              </h3>
            </div>
          </div>
          {/* The log's own words: what it rejected, and the entry that chose the newer position. */}
          {logged &&
            row(
              "Recorded position",
              logged.rejected
                ? `Rejected: ${logged.rejected}`
                : `Named in the ${logDate} log entry`,
              `Logged ${logDate}: ${logged.entry.title}`,
            )}
          {row("What it records", plain(claimText(r.replaced)), plain(claimText(r.current)))}
          {row(
            "Stored confidence",
            r.replaced.confidence && sentence(r.replaced.confidence),
            r.current.confidence && sentence(r.current.confidence),
          )}
          <div className="kb-ctr" role="row">
            <span role="rowheader">Record</span>
            <div role="cell">
              <OpenLink record={r.replaced}>Open earlier {kindWord(r.replaced)}</OpenLink>
            </div>
            <div role="cell">
              <OpenLink record={r.current}>Open replacement</OpenLink>
            </div>
          </div>
        </div>
      </div>
      <div className="kb-grid kb-equal">
        <section className="kb-block">
          <div className="kb-heading">
            <h2 className="kb-h2">
              {next
                ? "Which decision applies now"
                : `Why the ${month ? `${month} ` : "later "}${kindWord(r.current)} applies`}
            </h2>
          </div>
          <p className="kb-mild">
            The later record explicitly replaces the {monthOf(r.replaced.validFrom) ?? "earlier"}{" "}
            {kindWord(r.replaced)}.
            {logged &&
              (logged.rejected
                ? ` The ${logDate} decision log also records that the earlier position was rejected.`
                : ` The ${logDate} decision log entry names both records.`)}
            {next && (
              <>
                {" "}
                It no longer applies either: <Record record={next.current} /> replaced it
                {next.current.validFrom && (
                  <>
                    {" "}
                    on <DateValue value={next.current.validFrom} />
                  </>
                )}
                .
              </>
            )}
            {sameEdit
              ? " Both records were last edited at the same moment, so edit dates cannot tell them apart."
              : ""}
          </p>
          <div className="kb-actions">
            {next && (
              <CompareLink r={next} className="kb-act">
                Compare with the later {kindWord(next.current)}
                <ArrowRight size={14} aria-hidden />
              </CompareLink>
            )}
            <LogLink logged={logged}>
              {logged ? "Read the log entry" : "Read the decision log"}
              <ArrowUpRight size={14} aria-hidden />
            </LogLink>
          </div>
        </section>
        <section className="kb-side">
          <SharedEvidence sides={sides} site={site} />
        </section>
      </div>
    </div>
  );
}

// ---- Trace

type NodeId = "now" | "then" | "src" | "src:now" | "src:then";
function Trace({
  r,
  sides,
  site,
  data,
  logged,
  later,
}: {
  r: Replacement;
  sides: { current: Side; replaced: Side };
  site: Site;
  data: Pick<Knowledge, "source">;
  logged?: Logged | null;
  later: Replacement[];
}) {
  const { openView } = usePageNavigation();
  const [layout, setLayout] = useState<"diagram" | "rows">("diagram");
  const [picked, setPicked] = useState<NodeId>("now");
  const { current, replaced } = sides;
  const share = shareOf(sides);
  // One node for a passage both records cite; otherwise a node per cited passage, even in one file.
  const shared = share.samePassage;
  const cited = [current, replaced].filter((s) => s.origin?.source);
  const sourceCount = new Set(cited.map((s) => s.origin!.source!.path)).size;
  const sideOf = (id: NodeId) =>
    id === "src" || id === "src:now" ? current : id === "src:then" ? replaced : undefined;
  const selected = picked === "now" ? current : picked === "then" ? replaced : undefined;
  const selectedSource = sideOf(picked);
  const node = (id: NodeId, cls: string, meta: ReactNode, title: ReactNode, detail: ReactNode) => (
    <button
      key={id}
      type="button"
      className={`kb-tnode ${cls}`}
      aria-pressed={picked === id}
      onClick={() => setPicked(id)}
    >
      <span className="kb-when">{meta}</span>
      <span className="kb-rowname">{title}</span>
      <span className="kb-detail">{detail}</span>
    </button>
  );
  const sourceNode = (id: NodeId, s: Side, cls: string) => {
    const src = s.origin!.source!;
    const date = sourceDate(site, src);
    return node(
      id,
      cls,
      <>
        {date && shortDate(date)}
        {date && " · "}
        {shared ? "Shared source" : share.sameSource ? "Same source" : "Source"}
      </>,
      <>
        {name(src)}
        {passageName(s.origin?.locator) && `, ${passageName(s.origin?.locator)}`}
      </>,
      linesText(s.lines) ?? "Passage not located",
    );
  };
  const claimMeta = (a: Assertion, role: string) => (
    <>
      {shortDate(a.validFrom) && `${shortDate(a.validFrom)} · `}
      {role}
    </>
  );
  const edges: { from: Assertion | Source; rel: string; to: Assertion | Source; note?: string }[] =
    [
      ...later.map((l) => ({ from: l.current, rel: "replaces", to: l.replaced })).reverse(),
      { from: r.current, rel: "replaces", to: r.replaced },
      ...cited.map((s) => ({
        from: s.a,
        rel: "cites",
        to: s.origin!.source!,
        note: linesText(s.lines),
      })),
    ];
  const inspected = selected?.a;
  // The topic both claims share names the place, as the list's own filter does.
  const crumbs =
    inspected?.concepts.find((c) =>
      (inspected === r.current ? r.replaced : r.current).concepts.some((o) => o.path === c.path),
    ) ?? inspected?.concepts[0];
  // The full trace opens on what the inspector shows: a claim, or the selected source.
  const focus = refKey((selectedSource?.origin?.source ?? inspected ?? r.current).ref);
  const passages = shared ? 1 : cited.length;
  return (
    <div className="kb-grid kb-wide kb-trace">
      <section>
        <div className="kb-block">
          <div className="kb-heading">
            <h2 className="kb-h2">How the records connect</h2>
            <Segmented
              label="Show the connections as"
              value={layout}
              options={[
                { value: "diagram", label: "Diagram" },
                { value: "rows", label: "Rows" },
              ]}
              onChange={setLayout}
            />
          </div>
          {layout === "diagram" ? (
            <div className={`kb-relmap kb-src-${shared ? "shared" : cited.length}`}>
              <svg
                className="kb-tracelines"
                aria-hidden
                viewBox="0 0 640 395"
                fill="none"
                preserveAspectRatio="none"
              >
                <defs>
                  <marker
                    id="kb-tip"
                    viewBox="0 0 8 8"
                    refX="7"
                    refY="4"
                    markerWidth="6"
                    markerHeight="6"
                    orient="auto-start-reverse"
                  >
                    <path d="M0 0 L8 4 L0 8 Z" className="kb-tipfill" />
                  </marker>
                </defs>
                <g className="kb-lines" strokeWidth="1.5" markerEnd="url(#kb-tip)">
                  <path d="M408 62 H239" />
                  {shared ? (
                    <>
                      <path d="M126 114 V161 Q126 174 139 174 H216 Q230 174 230 188 V235" />
                      <path d="M516 114 V161 Q516 174 503 174 H424 Q410 174 410 188 V235" />
                    </>
                  ) : (
                    <>
                      {replaced.origin?.source && <path d="M126 114 V235" />}
                      {current.origin?.source && <path d="M516 114 V235" />}
                    </>
                  )}
                </g>
              </svg>
              {node(
                "then",
                "kb-then",
                claimMeta(r.replaced, picked === "then" ? "Selected" : "Replaced"),
                name(r.replaced),
                r.replaced.kind ? sentence(r.replaced.kind) : "Claim",
              )}
              {node(
                "now",
                "kb-now",
                claimMeta(
                  r.current,
                  picked === "now" ? "Selected" : later.length ? "Replaced later" : "Current",
                ),
                name(r.current),
                r.current.kind ? sentence(r.current.kind) : "Claim",
              )}
              {shared
                ? sourceNode("src", current, "kb-ref")
                : cited.map((s) =>
                    s === current
                      ? sourceNode("src:now", s, "kb-ref kb-ref-now")
                      : sourceNode("src:then", s, "kb-ref kb-ref-then"),
                  )}
              <span className="kb-caption kb-ct1">replaces</span>
              {(shared || replaced.origin?.source) && (
                <span className="kb-caption kb-ct2">cites</span>
              )}
              {(shared || current.origin?.source) && (
                <span className="kb-caption kb-ct3">cites</span>
              )}
            </div>
          ) : (
            <div
              className="kb-records kb-traceRows"
              role="table"
              aria-label="How the records connect"
            >
              <div className="kb-tr kb-thead" role="row">
                <span role="columnheader">From</span>
                <span role="columnheader">Relationship</span>
                <span role="columnheader">To</span>
              </div>
              {edges.map((e, i) => (
                <div className="kb-tr" role="row" key={i}>
                  <span role="cell" className="kb-rowname">
                    <Record record={e.from} />
                  </span>
                  <span role="cell" className="kb-rel">
                    {e.rel}
                    {e.note && <span className="kb-detail"> {e.note}</span>}
                  </span>
                  <span role="cell" className="kb-rowname">
                    <Record record={e.to} />
                  </span>
                </div>
              ))}
            </div>
          )}
          <p className="kb-subtle kb-tracefoot">
            {/* The stacked narrow diagram draws no arrows. */}
            <span className="kb-wideonly">Follow an arrow to read the relationship.</span>
            <span className="kb-narrowonly">Select a record or source to inspect it.</span>
            {shared
              ? " Both records point to one passage."
              : share.sameSource
                ? " Both records cite one source, at different passages."
                : ""}
          </p>
        </div>
        <div className="kb-block kb-cut kb-pair">
          <a
            className="kb-act"
            href={workspaceViewHref("kb.trace", contextOf("kb.trace"), { focus })}
            onClick={(e) => {
              if (e.metaKey || e.ctrlKey) return;
              e.preventDefault();
              openView("kb.trace", contextOf("kb.trace"), { focus });
            }}
          >
            Open in full Trace
            <Network size={14} aria-hidden />
          </a>
          <span className="kb-subtle">
            {plural(layout === "rows" ? chainClaims(r, later) : 2, "assertion")}
            <span className="kb-sep">·</span>
            {sourceCount === 1 ? "1 source" : `${sourceCount} sources`}
            {sourceCount === 1 && passages > 1 ? `, ${passages} passages` : ""}
          </span>
        </div>
      </section>
      <section className="kb-side">
        {inspected ? (
          <>
            <div className="kb-block">
              <p className="kb-crumbs">
                {crumbs ? crumbs.name || crumbs.title : "No topic"}
                <ChevronRight size={14} aria-hidden />
                {inspected.kind ? sentence(inspected.kind) : "Claim"}
              </p>
              <div className="kb-reading kb-small">
                <h3>{name(inspected)}</h3>
                <p>{plain(claimText(inspected))}</p>
                <div className="kb-actions">
                  <OpenLink record={inspected}>Open record</OpenLink>
                </div>
              </div>
            </div>
            <div className="kb-block">
              <h2 className="kb-h2">Recorded facts</h2>
              <Fact value={<DateValue value={inspected.validFrom} />} label="Valid from" />
              <Fact
                value={inspected.confidence ? sentence(inspected.confidence) : "Not recorded"}
                label="Confidence stored on the assertion"
              />
              <Fact
                value={<DateValue value={inspected.updatedAt} />}
                label={
                  r.current.updatedAt && r.current.updatedAt === r.replaced.updatedAt
                    ? `Last edited, same as the ${inspected === r.current ? "earlier" : "later"} ${kindWord(inspected === r.current ? r.replaced : r.current)}`
                    : "Last edited"
                }
              />
              {inspected === r.current && later[0] && (
                <Fact
                  value={<Record record={later[0].current} />}
                  label={
                    <>
                      Replaced this record
                      {later[0].current.validFrom && (
                        <>
                          {" "}
                          on <DateValue value={later[0].current.validFrom} />
                        </>
                      )}
                    </>
                  }
                />
              )}
            </div>
            <FollowEvidence a={inspected} data={data} side={selected} logged={logged} />
          </>
        ) : selectedSource ? (
          <div className="kb-block">
            <p className="kb-crumbs">Source</p>
            <div className="kb-reading kb-small">
              <h3>{name(selectedSource.origin!.source!)}</h3>
              <p>{selectedSource.origin?.locator ?? "No passage is recorded."}</p>
              <div className="kb-actions">
                <OpenLink record={selectedSource.origin!.source!}>Open source</OpenLink>
              </div>
            </div>
            <h2 className="kb-h2 kb-gap">Cited by</h2>
            {(shared ? cited : [selectedSource]).map((s) => (
              <Fact
                key={s.a.path}
                value={<Record record={s.a} />}
                label={linesText(s.lines) ?? "Passage not located"}
              />
            ))}
          </div>
        ) : null}
      </section>
    </div>
  );
}
const Fact = ({ value, label }: { value: ReactNode; label: ReactNode }) => (
  <div className="kb-listrow kb-fact">
    <div className="kb-grow">
      <div className="kb-rowname">{value}</div>
      <div className="kb-detail">{label}</div>
    </div>
  </div>
);

function FollowEvidence({
  a,
  data,
  side,
  logged,
}: {
  a: Assertion;
  data: Pick<Knowledge, "source">;
  side?: Side;
  logged?: Logged | null;
}) {
  const rows = citations(a, data.source).filter((c) => c.source);
  if (!rows.length && !logged) return null;
  return (
    <div className="kb-block">
      <h2 className="kb-h2">Follow the evidence</h2>
      {logged && (
        <LogLink logged={logged} className="kb-listrow kb-follow">
          <BookOpen size={16} className="kb-sym" aria-hidden />
          <span className="kb-grow">
            <span className="kb-rowname">{shortDate(logged.entry.date)} decision log</span>
            <span className="kb-detail">
              {logged.rejected ? "Records the earlier position as rejected" : "Names both records"}
              <span className="kb-sep">·</span>
              {logged.entry.title}
            </span>
          </span>
          <ChevronRight size={15} className="kb-chev" aria-hidden />
        </LogLink>
      )}
      {rows.map((c, i) => (
        <NodeLink
          key={`${c.source!.path}-${i}`}
          className="kb-listrow kb-follow"
          node={c.source!.ref}
          view="kb.source"
        >
          {c.origin ? (
            <FileText size={16} className="kb-sym" aria-hidden />
          ) : (
            <BookOpen size={16} className="kb-sym" aria-hidden />
          )}
          <span className="kb-grow">
            <span className="kb-rowname">{name(c.source!)}</span>
            <span className="kb-detail">
              {c.origin ? "Origin passage" : "Also cited"}
              {c.origin && side?.lines && (
                <>
                  <span className="kb-sep">·</span>
                  {linesText(side.lines)}
                </>
              )}
              {c.origin && (
                <>
                  <span className="kb-sep">·</span>Hash unverified
                </>
              )}
            </span>
          </span>
          <ChevronRight size={15} className="kb-chev" aria-hidden />
        </NodeLink>
      ))}
    </div>
  );
}

/** The decision panel above an assertion list. `all` holds every replacement, so a pair whose
 * newer record was itself replaced is shown as such. */
export function DecisionPanel({
  r,
  all,
  data,
  site,
  rows,
  mode,
}: {
  r: Replacement;
  all: Replacement[];
  data: Pick<Knowledge, "source">;
  site: Site;
  rows: Assertion[];
  mode: Mode;
}) {
  const sides = useSides(r, data);
  const logged = useLogged(r).data;
  const later = laterThan(r.current.path, all);
  return (
    <div className="kb-decision" data-mode={mode}>
      <LaterNote r={r} later={later} />
      {mode === "compare" ? (
        <Compare r={r} sides={sides} site={site} logged={logged} later={later} />
      ) : mode === "trace" ? (
        <Trace r={r} sides={sides} site={site} data={data} logged={logged} later={later} />
      ) : (
        <Answer r={r} sides={sides} site={site} rows={rows} />
      )}
    </div>
  );
}
