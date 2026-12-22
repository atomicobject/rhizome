// The page of a Markdown record (a claim, a topic, a source, an artifact): its masthead over the
// parts it has, a band for each, with the open one on the leaf. A part that is still being read,
// or could not be, says so on its own band, so the rest of the page never waits for it.
import { Fragment } from "react";
import type { ReactNode } from "react";
import {
  Band,
  Ask,
  Leaf,
  RecordLedger,
  Row,
  Section,
  sectionStatus,
  useLedgerSelection,
} from "@rhizome/kit";
import type { LeafFact, SectionStatus, ViewNodeRef } from "@rhizome/kit";
import { FileText, Map as MapIcon, MessageSquare } from "lucide-react";
import { KindMark, RecordLeaf, TraceAction, TypeMark } from "./leaves.tsx";
import { plural, sentence } from "./lib/labels.ts";
import { useNativeModelSnapshot } from "./lib/modeling.ts";
import { NO_KIND } from "./lib/kinds.ts";
import type { FollowUp } from "./lib/follow-ups.ts";
import { lookup } from "./lib/records.ts";
import type { Ref } from "./lib/knowledge.ts";
import type { OAssertion, Root, Scope, Site } from "./lib/site.ts";
import { ModelLeaf } from "./model-leaf.tsx";
import { FollowUpMark, Owed } from "./model-record.tsx";
import type { Named } from "./model-record.tsx";
import { VIEW_OF, label, useSite } from "./site/data.tsx";
import { ScopedPair } from "./site/scoped.tsx";
import "./sheet.css";

export type NoteRow = {
  id: string;
  record?: Root;
  mark?: ReactNode;
  title: ReactNode;
  detail?: ReactNode;
  what?: ReactNode;
  state?: ReactNode;
  leaf: () => ReactNode;
};
export type NotePart = {
  id: string;
  title: string;
  rows: NoteRow[];
  /** The part's own reads, for one that arrives after the page. */
  read?: SectionStatus;
  /** Names what the read is for: "Could not read {reading}". */
  reading?: string;
};

export function NotePage({
  record,
  name,
  masthead,
  parts,
  first,
  settling = false,
  heads,
  partial,
  what,
  foot,
}: {
  record: Root;
  name: string;
  masthead: ReactNode;
  parts: NotePart[];
  /** The row the page opens at. */
  first?: string;
  /** Its read is still on the way, so the page waits for it and opens nothing else. */
  settling?: boolean;
  /** The labels over the title, what a row is, and how it stands. */
  heads: [string, string, string];
  partial?: ReactNode;
  /** "claim", "topic", "source", "artifact", for the requests an agent can take about it. */
  what: string;
  foot?: ReactNode;
}) {
  const all: NotePart[] = [
    ...parts,
    ...(parts.some((p) => p.id === OWN) ? [] : [{ id: OWN, title: "The record itself", rows: [] }]),
  ].map((p) => (p.id === OWN ? { ...p, rows: [...p.rows, requestsRow(what, record.path)] } : p));
  const rows = all.flatMap((p) => p.rows);
  const known = rows.map((r) => r.id);
  const ids = first && settling && !known.includes(first) ? [first, ...known] : known;
  const sel = useLedgerSelection({ ids, first, param: "record" });
  return (
    <RecordLedger
      masthead={masthead}
      label={name}
      columns={[
        { label: heads[0] },
        { label: heads[1], width: "150px", narrow: "hide" },
        { label: heads[2], width: "124px", align: "end" },
      ]}
      selection={sel}
      leaf={
        rows.find((r) => r.id === sel.selected)?.leaf() ?? (
          <Leaf title={name} status={{ status: "loading" }} />
        )
      }
      partial={partial}
      foot={
        <span className="ak-page-asks">
          <TraceAction record={record} keys={false} />
          {foot}
          <Ask
            text={`Using the kb skill, help me with the ${what} "${name}" (${record.path}): `}
            shortcut={null}
          />
        </span>
      }
    >
      {all.map((p) =>
        p.rows.length || (p.read && p.read.status !== "ready") ? (
          <Fragment key={p.id}>
            <Band
              title={p.title}
              count={p.rows.length || undefined}
              note={p.read && <Reading read={p.read} what={p.reading} />}
            />
            {p.rows.map((r) => (
              <Row
                key={r.id}
                id={r.id}
                node={r.record?.ref as ViewNodeRef | undefined}
                view={VIEW_OF[(r.record?.ref as Ref | undefined)?.typeName ?? ""]}
                mark={r.mark}
                title={r.title}
                detail={r.detail}
                wrap
              >
                {r.what}
                {r.state}
              </Row>
            ))}
          </Fragment>
        ) : null,
      )}
    </RecordLedger>
  );
}
const Reading = ({ read, what = "it" }: { read: SectionStatus; what?: string }) =>
  read.status === "loading" ? (
    <span role="status">Reading…</span>
  ) : read.status === "error" ? (
    <span role="alert" className="ak-band-failed">
      Could not read {what}.{" "}
      <button type="button" className="ak-clear" onClick={read.retry}>
        Retry
      </button>
    </span>
  ) : null;

// ---- Rows

/** A claim as a row: its kind, and how sure the KB is of it. */
export function claimRow(site: Site, path: string, over: Partial<NoteRow> = {}): NoteRow {
  const a = site.byPath.get(path) as OAssertion | undefined;
  return {
    id: path,
    record: a,
    mark: <KindMark kind={a?.kind} />,
    title: a ? label(a) : path,
    what: a?.kind ? sentence(a.kind) : NO_KIND,
    state: a?.confidence ? sentence(a.confidence) : undefined,
    leaf: () => <RecordLeaf path={path} site={site} />,
    ...over,
  };
}
export function topicRow(site: Site, path: string, over: Partial<NoteRow> = {}): NoteRow {
  const c = site.byPath.get(path);
  const members = site.members.get(path)?.length ?? 0;
  return {
    id: path,
    record: c,
    mark: <TypeMark type="Concept" />,
    title: c ? label(c) : path,
    what: "Topic",
    state: members > 0 && plural(members, "claim"),
    leaf: () => <RecordLeaf path={path} site={site} />,
    ...over,
  };
}
/** An authored id that names nothing, shown as written. */
export const unknownRow = (id: string, i: number, why: string): NoteRow => ({
  id: `unknown:${i}:${id}`,
  title: <span className="ak-key">{id}</span>,
  detail: why,
  leaf: () => (
    <Leaf title={id} sentence>
      <p className="ak-note">{why}. The note names it as written here.</p>
    </Leaf>
  ),
});

/** The part that holds the record's own fields and the requests about it. */
export const OWN = "record";
export const NOTE = "note";
export const PLACE = "place";
export const noteRow = (title: string, detail: ReactNode, leaf: () => ReactNode): NoteRow => ({
  id: NOTE,
  mark: <FileText size={14} className="ak-faint" />,
  title,
  detail,
  leaf,
});

/** Where the record sits in the whole KB: on its topic map, and among its dated sources. `read` is
 * how the citations behind `scope` stand. */
export function placeRow({
  site,
  scope,
  read,
  caption,
  ring,
}: {
  site: Site;
  scope: Scope;
  read: SectionStatus;
  caption: string;
  ring?: string;
}): NoteRow {
  const near = [
    scope.topics.size > 0 && plural(scope.topics.size, "topic"),
    scope.sources.size > 0 && plural(scope.sources.size, "source"),
  ]
    .filter(Boolean)
    .join(" and ");
  return {
    id: PLACE,
    mark: <MapIcon size={14} className="ak-faint" />,
    title: "Where it sits",
    detail:
      read.status === "error"
        ? `${near || "No topic"}; some citations could not be read`
        : near || (read.status === "loading" ? undefined : "No topic and no source"),
    leaf: () => (
      <Leaf kind="In the whole knowledge base" title="Where it sits" sentence>
        <ScopedPair site={site} scope={scope} read={read} mapCaption={caption} ring={ring} />
      </Leaf>
    ),
  };
}

/** The record as its file has it, field by field. */
export const FieldsLeaf = ({
  title,
  facts,
  children,
}: {
  title: string;
  facts: LeafFact[];
  children?: ReactNode;
}) => (
  <Leaf kind="Everything recorded" title={title} sentence facts={facts}>
    {children}
  </Leaf>
);

/** What the kb skill can do with one note. The person finishes each request in chat. */
const REQUESTS = [
  {
    label: "Challenge",
    about:
      "Check the evidence for it, and look for what speaks against it. Nothing is written until you confirm.",
    prompt: (path: string) =>
      `Using the kb skill (references/challenge.md), challenge and verify the evidence for ${path}. Write nothing until I confirm.`,
  },
  {
    label: "Add evidence",
    about: "Take in a new source or passage that bears on it.",
    prompt: (path: string) =>
      `Using the kb skill (references/ingest.md), ingest new evidence related to ${path}: `,
  },
  {
    label: "Curate",
    about: "Review what it records and bring it up to date.",
    prompt: (path: string) =>
      `Using the kb skill (references/curate.md), review and update ${path}: `,
  },
];
const requestsRow = (what: string, path: string): NoteRow => ({
  id: "requests",
  mark: <MessageSquare size={14} className="ak-faint" />,
  title: "Hand it to an agent",
  detail: "Challenge it, add evidence, or bring it up to date",
  leaf: () => (
    <Leaf
      kind="Requests"
      title="Hand it to an agent"
      sentence
      lead="Each request opens in the chat composer for you to finish. Nothing runs until you send it."
    >
      <ul className="ak-requests">
        {REQUESTS.map((r) => (
          <li key={r.label}>
            <p>{r.about}</p>
            <Ask
              text={r.prompt(`the ${what} at ${path}`)}
              label={r.label}
              mode="draft"
              shortcut={null}
              end={false}
            />
          </li>
        ))}
      </ul>
    </Leaf>
  ),
});

// ---- Leaves that need a read the page does not make

/** A Markdown record's leaf, once the site that names it is read. */
export function NoteLeaf({ path, children }: { path: string; children?: ReactNode }) {
  const { site, query } = useSite();
  return site ? (
    <RecordLeaf path={path} site={site}>
      {children}
    </RecordLeaf>
  ) : (
    <Leaf title={path.split("/").pop()?.replace(/\.md$/, "")} status={sectionStatus(query)} />
  );
}

/** A model record's leaf by its id. The model is read when the leaf opens, not with the page. */
export function ModelRecordLeaf({
  id,
  title,
  record,
}: {
  id: string;
  title: string;
  record?: Named;
}) {
  const snap = useNativeModelSnapshot();
  const found = snap.loading ? undefined : (lookup(snap, id) ?? record);
  return found ? (
    <ModelLeaf snap={snap} record={found} />
  ) : (
    <Leaf title={title} sentence status={sectionStatus(snap.query)} what="the model">
      <Section title="In the model" empty="The model has no record with this id." />
    </Leaf>
  );
}

/** A follow-up as a row: who owes it, and when. */
export const followRow = (f: FollowUp, today: string): NoteRow => ({
  id: `follow-up:${f.id}`,
  record: f.ref && ({ ref: f.ref, path: f.id, title: f.headline } as Root),
  mark: <FollowUpMark f={f} />,
  title: f.headline,
  what: f.owners.map((o) => o.name).join(" and "),
  state: <Owed f={f} today={today} short />,
  leaf: () => (
    <ModelRecordLeaf
      id={f.id}
      title={f.headline}
      record={{ kbId: f.id, headline: f.headline, ref: f.ref } as Named}
    />
  ),
});

/** The page around a note: its own read first, then what it is missing if there is no such note. */
export function NoteView<T>({
  own,
  path,
  what,
  children,
}: {
  own: { data?: { node: T | null }; isPending: boolean; error: Error | null; refetch: () => void };
  path: string;
  /** "claim", "topic", "source", "artifact". */
  what: string;
  children: (node: T) => ReactNode;
}) {
  return (
    <main className="ak-sheet">
      {own.data?.node ? (
        children(own.data.node)
      ) : (
        <Leaf
          title={path.split("/").pop()?.replace(/\.md$/, "") || sentence(what)}
          status={sectionStatus(own)}
          what={`this ${what}`}
        >
          <Section
            title="In the knowledge base"
            empty={`There is no ${what} at ${path || "this address"}.`}
          />
        </Leaf>
      )}
    </main>
  );
}
