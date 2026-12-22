// A source's page (SPEC-0135 US2, US3): its note, the original text with the passages the KB
// recorded from it, where it sits, and the claims that cite it, kept apart from the claims that
// were only extracted from it. "Open in source" lands here with the claim it came from.
import { useEffect, useMemo, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Leaf,
  LeafItem,
  Masthead,
  NodeLink,
  Section,
  embedded,
  sectionStatus,
  useGraphQL,
  useMarkReady,
  useViewContext,
  useViewParams,
} from "@rhizome/kit";
import type { LeafFact, ViewNodeRef } from "@rhizome/kit";
import type { MarkdownMark } from "@rhizome/kit/markdown";
import { MarkdownDocument } from "@rhizome/kit/markdown";
import { ScrollText } from "lucide-react";
import { inlineState, useCitationStates } from "./citations.tsx";
import { useFollowUps } from "./follow-ups.tsx";
import { DATE_BASIS, KindMark, TypeMark, opening } from "./leaves.tsx";
import { byOwed } from "./lib/follow-ups.ts";
import { name, physicalSourceLine, sourceText } from "./lib/knowledge.ts";
import type { Source } from "./lib/knowledge.ts";
import { plural, sentence } from "./lib/labels.ts";
import { noteBody } from "./lib/locators.ts";
import { noteRef, sourceScopeQuery } from "./lib/queries.ts";
import { sourceFollowUp, sourceScope } from "./lib/site.ts";
import type { CitationRead, Link, Site } from "./lib/site.ts";
import { sourceLines } from "./lib/source-document.ts";
import type { loadSourceDocument } from "./lib/source-document.ts";
import {
  NOTE,
  NotePage,
  NoteView,
  claimRow,
  followRow,
  noteRow,
  placeRow,
  unknownRow,
} from "./note-page.tsx";
import type { NotePart } from "./note-page.tsx";
import { DateValue, FileLink } from "./parts.tsx";
import { useAssertionEvidence, useSourceDocument, useUniverse } from "./record-data.tsx";
import {
  Body,
  citationsNote,
  incompleteNote,
  readCitations,
  useOwnRecord,
  useSite,
} from "./site/data.tsx";

type Own = Source;
const OWN_FIELDS =
  "... on Source { content kbId name headline kind frontmatter sourcePaths locatorScheme speakerRole ingestedAt extractedAssertionIds workspace { capabilities { readOnlyReason } } }";

// ---- The note, with the claim it was opened from

const LINKED_HERE = "This source links to the claim here";

/** The citation of `claim` that names this source. Only that claim and its sources are read. */
function useTarget(source: string, claim: string) {
  const evidence = useAssertionEvidence(claim);
  const states = useCitationStates(evidence.data, useUniverse());
  return {
    a: evidence.data?.a,
    missing: evidence.data === null,
    row: states.rows?.find((r) => r.citation.source?.path === source),
    status: evidence.data ? states.status : sectionStatus(evidence),
  };
}

/** What the KB records about the citation the reader came from. */
function CameFrom({ claim, target }: { claim: string; target: ReturnType<typeof useTarget> }) {
  const { a, row, missing, status } = target;
  if (missing) return <p role="status">Opened from {claim}, which is not a claim in this KB.</p>;
  if (status.status === "error")
    return (
      <p role="alert">
        Could not read the claim this was opened from.{" "}
        <button type="button" className="ak-clear" onClick={status.retry}>
          Retry
        </button>
      </p>
    );
  if (status.status === "loading" || !a)
    return (
      <p className="rz-loading" role="status">
        Reading the citation…
      </p>
    );
  const p = row?.passage;
  const at =
    p?.status === "resolved"
      ? physicalSourceLine(row!.citation.source, p.path, p.startLine)
      : undefined;
  return (
    <div role="status">
      <p>
        Opened from{" "}
        <NodeLink node={a.ref as ViewNodeRef} view="kb.assertion">
          {name(a)}
        </NodeLink>
        .{" "}
        {!row
          ? "The claim does not cite this source."
          : row.state === "linked"
            ? "The place the note links to it is marked below."
            : row.state === "not-linked"
              ? "This source does not link to the claim, and no passage is recorded."
              : row.state === "passage"
                ? "It cites these words:"
                : `${inlineState(row)}, so nothing is marked.`}
      </p>
      {p?.status === "resolved" && row?.state === "passage" && (
        <>
          <blockquote className="ak-quote">
            <MarkdownDocument className="ak-claim" source={p.lines.join("\n")} />
          </blockquote>
          <div className="ak-quote-at">
            <FileLink path={p.path} line={at}>
              Open the file at line {at}
            </FileLink>
          </div>
        </>
      )}
    </div>
  );
}

function NoteText({ own, site, claim }: { own: Own; site?: Site; claim: string }) {
  const target = useTarget(own.path, claim);
  const at = target.row?.state === "linked" ? target.row.at : undefined;
  // This page's own mark: another tab's retained source page holds one too.
  const marked = useRef<HTMLElement>(null);
  const mark: MarkdownMark | undefined =
    at === undefined ? undefined : { at, label: LINKED_HERE, ref: marked };
  // Scroll once per landing. Edits can move the mark while the reader is elsewhere.
  const landing = useRef<{ claim: string; scrolled: boolean } | null>(null);
  useEffect(() => {
    if (landing.current?.claim !== claim)
      landing.current = claim ? { claim, scrolled: false } : null;
    if (!landing.current || landing.current.scrolled || !marked.current) return;
    landing.current.scrolled = true;
    marked.current.scrollIntoView({ block: "center" });
  }, [claim, at, own.content]);
  return (
    <Leaf
      kind="From the source's note"
      title="What its note says"
      sentence
      lead={claim ? <CameFrom claim={claim} target={target} /> : undefined}
    >
      <Body text={noteBody(own.content ?? "")} site={site} mark={mark} from={own.path} />
    </Leaf>
  );
}

// ---- The original text

type Citer = Awaited<ReturnType<typeof loadSourceDocument>>["citers"][number];
const cites = (c: Citer) => (c.citation.origin ? "Origin" : "Also cited");
const ClaimItem = ({ c, detail }: { c: Citer; detail?: string }) => (
  <LeafItem mark={<KindMark kind={c.a.kind} />} note={cites(c)} detail={detail}>
    <NodeLink node={c.a.ref as ViewNodeRef} view="kb.assertion">
      {name(c.a)}
    </NodeLink>
  </LeafItem>
);
/** The claims that cite the lines below. */
function Citing({ rows }: { rows: Citer[] }) {
  const [open, setOpen] = useState(false);
  const shown = open ? rows : rows.slice(0, 3);
  return (
    <div className="ak-text-cites">
      <ul>
        {shown.map((c, i) => (
          <ClaimItem key={i} c={c} />
        ))}
      </ul>
      {rows.length > 3 && (
        <button type="button" className="ak-clear" onClick={() => setOpen(!open)}>
          {open ? "Show fewer" : `${rows.length - 3} more cite this passage`}
        </button>
      )}
    </div>
  );
}

const OUTSIDE: { title: string; is: (c: Citer) => boolean; why: (c: Citer) => string }[] = [
  {
    title: "Cite it as a whole",
    is: (c) => c.passage.status === "document-only",
    why: () => "No passage is recorded",
  },
  {
    title: "Cite a place that cannot be shown here",
    is: (c) => c.passage.status === "unsupported",
    why: (c) =>
      c.passage.status === "unsupported" ? `Recorded with a ${c.passage.scheme} locator` : "",
  },
  {
    title: "Cite a place that was not found",
    is: (c) => !["resolved", "document-only", "unsupported"].includes(c.passage.status),
    why: (c) =>
      c.passage.status === "unresolved"
        ? sentence(c.passage.reason)
        : "The recorded place cannot be read",
  },
];

/** The raw text and every claim's place in it. Nothing here is read until the row is opened. */
function OriginalText({ own }: { own: Own }) {
  const { orientation, document: doc } = useSourceDocument(own, true);
  const paths = sourceText(own).paths;
  const facts: LeafFact[] = [
    {
      label: "Files",
      count: paths.length,
      value: paths.length > 0 && (
        <ul>
          {paths.map((path, i) => (
            <LeafItem key={i} note={doc.data?.slots[i]?.status}>
              <span className="ak-key">{path || "(blank)"}</span>
            </LeafItem>
          ))}
        </ul>
      ),
    },
    { label: "Places given as", value: own.locatorScheme },
  ];
  return (
    <Leaf
      kind="The raw file"
      title="The original text"
      sentence
      facts={facts}
      partial={
        doc.data?.incomplete &&
        "Incomplete: not every claim that cites this source was read, so some passages may not be marked."
      }
    >
      <Section
        title="Text"
        status={sectionStatus(orientation, doc)}
        what="the source's text"
        className="ak-text-section"
      >
        {() =>
          doc.data?.files.length ? (
            doc.data.files.map((file) => (
              <div key={file.path} className="ak-text">
                <p className="ak-text-file">
                  <FileLink path={file.path}>{file.path}</FileLink>
                  {file.fallback && (
                    <span>The note's own words, since no raw file could be read</span>
                  )}
                </p>
                <div aria-label={`Text of ${file.path}`} role="group">
                  {sourceLines(file, doc.data?.citers ?? []).map(({ line, rows, recorded }, i) => (
                    <div key={i}>
                      {rows.length > 0 && <Citing rows={rows} />}
                      <div className="ak-text-line" data-recorded={recorded || undefined}>
                        <span>{i + 1}</span>
                        <span>{line || " "}</span>
                      </div>
                    </div>
                  ))}
                </div>
              </div>
            ))
          ) : (
            <p className="ak-note">
              The original text could not be read, so nothing is shown in its stead.
            </p>
          )
        }
      </Section>
      {OUTSIDE.map(({ title, is, why }) => {
        const rows = (doc.data?.citers ?? []).filter(is);
        return (
          rows.length > 0 && (
            <Section key={title} title={title} count={rows.length}>
              <ul>
                {rows.map((c, i) => (
                  <ClaimItem key={i} c={c} detail={why(c)} />
                ))}
              </ul>
            </Section>
          )
        );
      })}
    </Leaf>
  );
}

// ---- The page

function Page({ own, path, claim }: { own: Own; path: string; claim: string }) {
  const { query, site } = useSite();
  const followUps = useFollowUps();
  const read = useGraphQL<{ node: { linkingAssertions: (Link & CitationRead)[] } | null }>(
    sourceScopeQuery(path),
  );
  const linking = read.data?.node?.linkingAssertions;
  const extra = useMemo(
    () => (site && linking ? sourceFollowUp(site, path, linking) : []),
    [site, path, linking],
  );
  const provenance = useQuery({
    queryKey: ["kb", "source-provenance", path, extra],
    enabled: !!site && !!linking,
    queryFn: ({ signal }) => readCitations(extra, signal),
  });
  const markReady = useMarkReady();
  useEffect(() => {
    if (provenance.data) markReady();
  }, [provenance.data, markReady]);

  const scope =
    site && (read.error || !provenance.isPending)
      ? sourceScope(site, path, [...(linking ?? []), ...(provenance.data?.nodes ?? [])])
      : undefined;
  const extraction = site?.extraction.get(path) ?? { resolved: [], unresolved: [] };
  const citing = new Set(scope?.citing);
  const status = sectionStatus(query, read, provenance);
  // Only when every claim that may cite it was read can one be said not to.
  const whole =
    status.status === "ready" && !!provenance.data?.complete && !site?.incomplete.length;
  const uncited = whole ? extraction.resolved.filter((p) => !citing.has(p)) : [];
  const extracted = extraction.resolved.length + extraction.unresolved.length;
  const date = site?.dates.get(path);
  const title = own.name || own.headline || own.title;
  const lead = own.headline && own.headline !== title ? own.headline : opening(own.content);
  // A meeting's commitments come first: they are what it produced that someone must act on.
  const follow = (followUps.list ?? [])
    .filter((f) => f.meeting?.ref?.notePath === path || f.meeting?.path === path)
    .sort(byOwed(followUps.today));
  const parts: NotePart[] = [
    {
      id: "source",
      title: "The source",
      read: status,
      reading: "the claims that cite it",
      rows: [
        noteRow("What its note says", undefined, () => (
          <NoteText own={own} site={site} claim={claim} />
        )),
        {
          id: "text",
          mark: <ScrollText size={14} className="ak-faint" />,
          title: "The original text",
          detail: "With the passages claims cite from it",
          leaf: () => <OriginalText own={own} />,
        },
        ...(site && scope
          ? [
              placeRow({
                site,
                scope,
                read: status,
                ring: path,
                caption:
                  "In scope: the topics of the claims that cite this source. Ringed on the time axis: this source.",
              }),
            ]
          : []),
      ],
    },
    {
      id: "follow-ups",
      title: "Follow-ups from this meeting",
      rows: follow.map((f) => followRow(f, followUps.today)),
    },
    {
      id: "citing",
      title: "Claims that cite it",
      rows: site && scope ? scope.citing.map((p) => claimRow(site, p)) : [],
    },
    {
      id: "extracted",
      title: "Extracted from it, but not citing it",
      rows: site
        ? [
            ...uncited.map((p) => claimRow(site, p, { id: `extracted:${p}` })),
            ...(scope && !site.incomplete.length ? extraction.unresolved : []).map((id, i) =>
              unknownRow(id, i, "No claim has this id, or several do"),
            ),
          ]
        : [],
    },
  ];
  return (
    <NotePage
      // "Open in source" on a claim in this page's own pane arrives as a new claim to mark, so the
      // page opens at the note again.
      key={claim}
      record={own}
      name={title}
      heads={["Part", "Kind", "Confidence"]}
      first={NOTE}
      parts={parts}
      partial={
        [
          site?.incomplete.length &&
            `${incompleteNote(site)} Claims that cite this source may be missing.`,
          citationsNote(provenance.data, "claims that cite this source may be missing"),
        ]
          .filter(Boolean)
          .join(" ") || undefined
      }
      what="source"
      masthead={
        <Masthead
          kind={
            <>
              <TypeMark type="Source" /> {own.kind ? sentence(own.kind) : "Source"}
              {own.kbId && <code className="ak-key">{own.kbId}</code>}
            </>
          }
          title={title}
          facts={[
            {
              label: "Date",
              value: date && (
                <>
                  {date.date ? <DateValue value={date.date} /> : "None recorded"}
                  {date.basis === "file" && `, ${DATE_BASIS.file}`}
                  {date.unreadable && ". The one recorded is not a date"}
                </>
              ),
            },
            { label: "Speaker", value: own.speakerRole && sentence(own.speakerRole) },
            { label: "Ingested", value: own.ingestedAt && <DateValue value={own.ingestedAt} /> },
            {
              label: "Extracted",
              value:
                scope &&
                extracted > 0 &&
                `${plural(extracted, "claim")}${uncited.length ? `, ${uncited.length} not citing it` : ""}`,
            },
            { label: "File", wide: true, value: <FileLink path={path}>{path}</FileLink> },
          ]}
        >
          {whole && !scope?.citing.length && (
            <p>
              <b>No claim cites this source.</b>
            </p>
          )}
          {lead && <MarkdownDocument className="ak-claim" source={lead} />}
          {!embedded && own.workspace?.capabilities.readOnlyReason && (
            <p className="ak-note">{own.workspace.capabilities.readOnlyReason}</p>
          )}
        </Masthead>
      }
    />
  );
}

export default function SourcePage() {
  const context = useViewContext();
  const params = useViewParams();
  const path = context.kind === "node" ? context.ref.notePath : "";
  const claim = typeof params.assertion === "string" ? params.assertion : "";
  const own = useOwnRecord<Own>(noteRef(path), OWN_FIELDS);
  return (
    <NoteView own={own} path={path} what="source">
      {(node) => <Page key={path} own={node} path={path} claim={claim} />}
    </NoteView>
  );
}
