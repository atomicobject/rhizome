// A model record as a leaf: what stands out about it, its facts, and the parts `describe` reads
// from the model, each one a link. Lists of model records open this; the record's own page opens
// it for whatever one of its parts names.
import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Ask,
  Leaf,
  LeafAction,
  LeafItem,
  NodeLink,
  RowAction,
  Section,
  readNodes,
  sectionStatus,
  graphql,
} from "@rhizome/kit";
import type { LeafFact, ViewNodeRef } from "@rhizome/kit";
import { MarkdownDocument } from "@rhizome/kit/markdown";
import { ArrowUpRight, Check, ListChecks, ListPlus, ListX, MessageSquare } from "lucide-react";
import { TEXT_FILE_EXT, noteBody } from "./lib/locators.ts";
import type { SourceText } from "./lib/locators.ts";
import type { KbClaimRow, NodeRef } from "./lib/modeling.ts";
import { readPassage, readVaultText } from "./lib/passage.ts";
import { idOf, nameOf } from "./lib/records.ts";
import type { Snapshot } from "./lib/records.ts";
import { makeResolver } from "./lib/relations.ts";
import { selection, useSelection, useSent } from "./lib/selection.ts";
import type { ChatItem } from "./lib/selection.ts";
import { plural } from "./lib/labels.ts";
import { useFollowUps } from "./follow-ups.tsx";
import { RecordLeaf } from "./leaves.tsx";
import { RecordMark, describe, kindOfRecord, shapeOf } from "./model-record.tsx";
import type { Description, Field, Named, Part, PartRow, Task } from "./model-record.tsx";
import { useSite } from "./site/data.tsx";

/** The record's authored fields, for values the snapshot does not read. */
export function useFields(ref: NodeRef | null | undefined) {
  const key = ref?.notePath && ref.fragment ? `${ref.notePath}#${ref.fragment}` : undefined;
  return useQuery({
    queryKey: ["kb", "record-fields", key],
    enabled: !!key && !!ref?.typeName,
    queryFn: async () => {
      const read = await readNodes<{ workspace?: { fields?: Field[] } }>(
        [key!],
        `... on ${ref!.typeName} { workspace { fields { name values } } }`,
      );
      return read.nodes[0]?.workspace?.fields ?? [];
    },
  });
}

/** Everything a record's leaf or page says, or undefined for a note or an id the model lacks. */
export function useDescription(snap: Snapshot, record: Named | undefined): Description | undefined {
  const fields = useFields(record?.ref).data;
  const { list, today } = useFollowUps();
  return record && describe(snap, record, { fields, followUps: list, today });
}

// ---- Where a claim comes from

export type SourceNote = {
  ref: ViewNodeRef;
  path: string;
  kbId?: string | null;
  title?: string | null;
  name?: string | null;
  frontmatter?: Record<string, unknown> | null;
  sourcePaths?: string[] | null;
  locatorScheme?: string | null;
};
const SOURCES = `{ source(first: 5000) { ref { notePath kind fragment nodeId typeName } path kbId title name frontmatter sourcePaths locatorScheme } }`;
export const useSourceNotes = () =>
  useQuery({
    queryKey: ["kb", "record-sources"],
    queryFn: async () => (await graphql<{ source: SourceNote[] }>(SOURCES)).source,
    staleTime: 60_000,
  });

/** The source note a claim's provenance names, or the raw file when it names one directly. */
export function resolveSource(sources: SourceNote[], raw: string) {
  const path = makeResolver(sources.map((s) => ({ key: s.path, kbId: s.kbId, notePath: s.path })))(
    raw,
  );
  const note = sources.find((s) => s.path === path);
  if (note) return { note };
  const direct = sources.find((s) => {
    const p = s.frontmatter?.path;
    return (Array.isArray(p) ? p : [p]).includes(raw) || s.sourcePaths?.includes(raw);
  });
  return { note: direct, rawPath: TEXT_FILE_EXT.test(raw) ? raw : undefined };
}
export const sourceName = (s: SourceNote) =>
  String(s.frontmatter?.headline || s.title || s.name || s.path.split("/").pop());

type Cited = Pick<KbClaimRow, "provenanceSource" | "passageLocator">;
function usePassage(claim: Cited, sources: SourceNote[] | undefined) {
  const raw = claim.provenanceSource ?? "";
  const locator = claim.passageLocator ?? "";
  return useQuery({
    queryKey: ["kb", "record-passage", raw, locator],
    enabled: !!sources && !!raw,
    queryFn: async () => {
      const { note, rawPath } = resolveSource(sources ?? [], raw);
      let text: SourceText | undefined;
      if (note) {
        const p = note.frontmatter?.path;
        const paths = Array.isArray(p)
          ? p.map(String)
          : typeof p === "string"
            ? [p]
            : (note.sourcePaths ?? []);
        const content = await readVaultText(note.path).catch(() => undefined);
        text = {
          path: note.path,
          paths: rawPath && !paths.includes(rawPath) ? [rawPath, ...paths] : paths,
          body: noteBody(content ?? ""),
          scheme: note.locatorScheme || undefined,
        };
      } else if (rawPath) text = { path: rawPath, paths: [rawPath], body: "" };
      return { note, passage: await readPassage(text, locator || undefined, raw) };
    },
  });
}

/** The words a claim cites, with the source that recorded them and where they are in it. */
export function Passage({
  claim,
  title = "Where it comes from",
  name,
}: {
  claim: Cited;
  title?: string;
  name?: ReactNode;
}) {
  const sources = useSourceNotes();
  const read = usePassage(claim, sources.data);
  const p = read.data?.passage;
  const note = read.data?.note;
  if (!claim.provenanceSource) return null;
  return (
    <Section title={title} status={sectionStatus(sources, read)} what="the cited passage">
      {() => (
        <ul className="ak-cited">
          <li>
            <div className="ak-cited-head">
              {note ? (
                <NodeLink node={note.ref} view="kb.source">
                  {name ?? sourceName(note)}
                </NodeLink>
              ) : (
                <span className="ak-key">{claim.provenanceSource}</span>
              )}
            </div>
            {p?.status === "resolved" && p.lines.some((line) => line.trim()) && (
              <blockquote className="ak-quote">
                <MarkdownDocument className="ak-claim" source={p.lines.join("\n")} />
              </blockquote>
            )}
            <div className="ak-quote-at">
              <span className="ak-state" data-tone={p?.status === "malformed" ? "risk" : undefined}>
                {p?.status === "resolved"
                  ? p.startLine === p.endLine
                    ? `Line ${p.startLine}`
                    : `Lines ${p.startLine} to ${p.endLine}`
                  : p?.status === "document-only"
                    ? "The whole document"
                    : `The passage could not be shown (${claim.passageLocator || "no place recorded"})`}
              </span>
            </div>
          </li>
        </ul>
      )}
    </Section>
  );
}

// ---- Asking an agent

/** Adds a record to the request being gathered, from its row. */
export function PickAction({ item }: { item: ChatItem }) {
  const picked = useSelection().items.some((i) => i.id === item.id);
  return (
    <RowAction
      icon={picked ? <ListX /> : <ListPlus />}
      label={picked ? "Remove from the request" : "Add to a request"}
      onClick={() => (picked ? selection.remove([item.id]) : selection.add([item]))}
    />
  );
}

/** Every request after a record's first. */
export const OtherTasks = ({ tasks }: { tasks: Task[] }) =>
  tasks
    .slice(1)
    .map((t) => (
      <Ask
        key={t.label}
        text={t.prompt}
        label={t.label}
        shortcut={null}
        icon={<MessageSquare />}
        end={false}
      />
    ));
/** What else an agent can do with the record, after its parts. The foot has the first request. */
export const MoreTasks = ({ tasks }: { tasks: Task[] }) =>
  tasks.length > 1 ? (
    <Section title="Also ask an agent to">
      <div className="ak-also">
        <OtherTasks tasks={tasks} />
      </div>
    </Section>
  ) : null;

/** A record's first request, the foot's one "Ask" under its own verb. `pick` adds it to the
 * request being gathered; `keys` is off where another record on the page has the keys. */
export function Tasks({
  id,
  title,
  tasks,
  keys = true,
  pick = false,
}: {
  id: string;
  title: string;
  tasks: Task[];
  keys?: boolean;
  pick?: boolean;
}) {
  const picked = useSelection().items.some((i) => i.id === id);
  const first = tasks.at(0);
  if (!first) return null;
  const item = { id, title, task: first.label, prompt: first.prompt };
  return (
    <>
      {pick && (
        <LeafAction
          icon={picked ? <ListX /> : <ListPlus />}
          shortcut={keys ? "G" : undefined}
          title={picked ? "Take it out of the request" : "Ask about several records in one request"}
          onClick={() => (picked ? selection.remove([id]) : selection.add([item]))}
        >
          {picked ? "Remove from request" : "Add to request"}
        </LeafAction>
      )}
      <Ask text={first.prompt} label={first.label} shortcut={keys ? "A" : null} />
    </>
  );
}

// ---- The leaf

const LIST_MAX = 8;
export function PartItems({ part, record, snap }: { part: Part; record: Named; snap: Snapshot }) {
  const shown = part.rows.slice(0, LIST_MAX);
  const more = part.rows.length - shown.length;
  return (
    <>
      <ul>
        {shown.map((r) => (
          <LeafItem
            key={r.key}
            mark={r.mark ?? (r.record && <RecordMark snap={snap} record={r.record} />)}
            note={r.state}
            detail={r.detail}
          >
            <RecordName record={r.record}>{r.title}</RecordName>
          </LeafItem>
        ))}
      </ul>
      {more > 0 && (
        <p>
          <RecordName record={record}>and {plural(more, "more")}</RecordName>
        </p>
      )}
    </>
  );
}

/** A record's name as a link to its page, or plain words when it has none. */
export function RecordName({ record, children }: { record?: Named | null; children?: ReactNode }) {
  const text = children ?? nameOf(record);
  return record?.ref?.notePath && record.ref.kind ? (
    <NodeLink node={record.ref as ViewNodeRef}>{text}</NodeLink>
  ) : (
    <span title={idOf(record) || undefined}>{text}</span>
  );
}

export const KindLine = ({ d }: { d: Pick<Description, "mark" | "kind" | "id"> }) => (
  <>
    {d.mark} {d.kind}
    {d.id && <code className="ak-key">{d.id}</code>}
  </>
);
export const Said = ({ d }: { d: Description }) =>
  d.verdict || d.after ? (
    <p>
      {d.verdict && <b>{d.verdict}</b>} {d.after}
    </p>
  ) : null;

export const OpenRecord = ({ record }: { record: Named }) =>
  record.ref?.notePath && record.ref.kind ? (
    <LeafAction icon={<ArrowUpRight />} shortcut="Enter" node={record.ref as ViewNodeRef}>
      Open
    </LeafAction>
  ) : null;

/** A Markdown note the model names, on the leaf its own lists use. */
function NoteLeaf({ record }: { record: Named }) {
  const { site, query } = useSite();
  const path = String(record.path ?? record.ref?.notePath ?? "");
  return site?.byPath.has(path) ? (
    <RecordLeaf path={path} site={site} />
  ) : (
    <Leaf title={nameOf(record)} status={site ? undefined : sectionStatus(query)} what="this note">
      {site && (
        <p className="ak-note">The knowledge base has no note at {path || "this address"}.</p>
      )}
    </Leaf>
  );
}

export function ModelLeaf({
  snap,
  record,
  state,
  facts = [],
  actions,
  tasks,
  pick,
  children,
}: {
  snap: Snapshot;
  record: Named;
  /** What the list says of it, at the right of the leaf's first line. */
  state?: ReactNode;
  facts?: LeafFact[];
  actions?: ReactNode;
  /** The requests this list offers, in place of the record's own. */
  tasks?: Task[];
  /** The list gathers records into one request. */
  pick?: boolean;
  children?: ReactNode;
}) {
  const d = useDescription(snap, record);
  if (!d) {
    const shape = shapeOf(snap, record);
    if (shape === "assertion" || shape === "concept") return <NoteLeaf record={record} />;
    return (
      <Leaf kind={kindOfRecord(snap, record)} title={nameOf(record)} sentence>
        <p className="ak-note">
          Another record names this id, and the model has no record with it.
        </p>
      </Leaf>
    );
  }
  const claim = shapeOf(snap, record) === "claim" ? (record as KbClaimRow) : undefined;
  return (
    <Leaf
      kind={<KindLine d={d} />}
      aside={state}
      title={d.title}
      sentence={d.sentence}
      lead={
        (d.verdict || d.after || d.text) && (
          <>
            <Said d={d} />
            {d.text && <p>{d.text}</p>}
          </>
        )
      }
      facts={[...facts, ...d.facts]}
      actions={
        <>
          <OpenRecord record={record} />
          {actions}
          <Tasks id={d.id} title={d.title} tasks={tasks ?? d.tasks} pick={pick} />
        </>
      }
    >
      {children}
      {claim && (
        <Passage
          claim={claim}
          title={d.kind === "Follow-up" ? "Where it was promised" : undefined}
        />
      )}
      {d.parts.map((p) => (
        <Section key={p.id} title={p.title} count={p.rows.length}>
          <PartItems part={p} record={record} snap={snap} />
        </Section>
      ))}
      <MoreTasks tasks={tasks ?? d.tasks} />
    </Leaf>
  );
}

/** Marks a row whose record is in the request being gathered, or already went to chat. */
export function Gathered({ id }: { id: string }) {
  const picked = useSelection().items.some((i) => i.id === id);
  const sent = useSent().has(id);
  if (!picked && !sent) return null;
  const Icon = picked ? ListChecks : Check;
  return (
    <Icon
      className="ak-gathered"
      size={14}
      aria-label={picked ? "In the request" : "Sent to chat"}
    />
  );
}

/** The mark a part's row shows. */
export const rowMark = (snap: Snapshot, r: PartRow) =>
  r.mark ?? (r.record && <RecordMark snap={snap} record={r.record} />);
