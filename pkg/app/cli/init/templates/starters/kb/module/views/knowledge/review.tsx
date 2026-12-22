// Curation's queues: the files waiting in the inbox, the ranked list of doubts to check first, and
// the submissions with the curation registries (SPEC-0135 US5). Every request names its records
// and goes to chat; nothing here writes.
import { useEffect } from "react";
import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Answer,
  Ask,
  Band,
  Empty,
  Leaf,
  LeafAction,
  Ledger,
  Row,
  Section,
  sectionStatus,
  typedRootCoverage,
  useGraphQL,
  useLedgerSelection,
  useMarkReady,
} from "@rhizome/kit";
import type { LeafFact, ViewNodeRef } from "@rhizome/kit";
import { MarkdownDocument } from "@rhizome/kit/markdown";
import { ArrowUpRight, File, FileText, MessageSquare } from "lucide-react";
import type { OAssertion, Root, Site } from "./lib/site.ts";
import { STORED_CONFIDENCE, cmp } from "./lib/kinds.ts";
import { artifactName } from "./lib/artifact-name.ts";
import { inboxNotice, readInbox } from "./lib/inbox.ts";
import { capital, plural, sentence } from "./lib/labels.ts";
import { TEXT_FILE_EXT, noteBody } from "./lib/locators.ts";
import { readVaultText } from "./lib/passage.ts";
import { REVIEW_DOCUMENTS_QUERY } from "./lib/queries.ts";
import { savedAssertion } from "./lib/saved-analysis.ts";
import {
  Body,
  incompleteNote,
  label,
  useOwnRecord,
  usePlainNote,
  useResolve,
  useSite,
} from "./site/data.tsx";
import { useDriftRead } from "./attention.tsx";
import { Gathered, PickAction, Tasks } from "./asks.tsx";
import { useSavedAnalysis } from "./data.tsx";
import { KindMark, LeafLink, PageLink, RecordLeaf, TypeMark } from "./leaves.tsx";
import type { Task } from "./model-record.tsx";
import { shortDate } from "./lib/replacements.ts";
import { DateValue } from "./parts.tsx";
import { useFold } from "./sheet.tsx";

const list = (lines: string[]) => lines.map((l) => `- ${l}`).join("\n");
const fileName = (path: string) => path.split("/").pop() ?? path;

function useReady(ready: boolean) {
  const markReady = useMarkReady();
  useEffect(() => {
    if (ready) markReady();
  }, [ready, markReady]);
}

/** One request for the whole list, on its answer. */
const AskAll = ({ label, text }: { label: string; text: string }) => (
  <Ask text={text} label={label} icon={<MessageSquare />} shortcut={null} end={false} />
);

// ---- Inbox: files waiting in _inbox/, one folder deep (no type holds them)

export function useInbox() {
  const query = useQuery({
    queryKey: ["kb", "curation-inbox"],
    queryFn: readInbox,
  });
  return {
    ...query,
    data: query.data?.files,
    truncated: query.data?.truncated,
    omitted: query.data?.omitted ?? 0,
  };
}
type InboxFile = { path: string; note: boolean };

const ingest = (files: InboxFile[]) =>
  `Using the kb skill (references/ingest.md), ingest these files from _inbox/ with verified quote hashes, curate the affected records and refresh their Neighborhood and Area summaries now:\n${list(files.map((f) => f.path))}`;
const INGEST_ALL =
  "Using the kb skill (references/ingest.md), inspect _inbox/ on disk and ingest waiting files with verified quote hashes, curate the affected records and refresh their Neighborhood and Area summaries now. The view only read part of _inbox/.";

/** A preview reads this much of a waiting file; a transcript can be very long. */
const PREVIEW = 6000;
function InboxLeaf({ file }: { file: InboxFile }) {
  const readable = TEXT_FILE_EXT.test(file.path);
  const read = useQuery({
    queryKey: ["kb", "inbox-file", file.path],
    enabled: readable,
    queryFn: async () => (await readVaultText(file.path)) ?? "",
  });
  const text = noteBody(read.data ?? "").trim();
  const start = text.slice(0, PREVIEW);
  const node: ViewNodeRef = { notePath: file.path, kind: "NOTE" };
  return (
    <Leaf
      kind="Waiting file"
      title={fileName(file.path)}
      facts={[{ label: "File", value: <span className="ak-key">{file.path}</span> }]}
      actions={
        <>
          {file.note && (
            <LeafAction icon={<ArrowUpRight />} shortcut="Enter" node={node}>
              Open
            </LeafAction>
          )}
          <Tasks
            id={file.path}
            title={fileName(file.path)}
            tasks={[{ label: "Process", prompt: ingest([file]) }]}
            pick
          />
        </>
      }
    >
      <Section
        title="What it says"
        status={readable ? sectionStatus(read) : undefined}
        what="the file"
        empty={
          !readable
            ? "This kind of file has no preview here."
            : read.data !== undefined && !text
              ? "The file is empty."
              : undefined
        }
      >
        {() => (
          <>
            {file.note ? (
              <MarkdownDocument className="ak-claim" source={start} />
            ) : (
              <p className="ak-raw">{start}</p>
            )}
            {text.length > PREVIEW && <p className="ak-note">The rest of the file is not shown.</p>}
          </>
        )}
      </Section>
    </Leaf>
  );
}

export function InboxTab() {
  const inbox = useInbox();
  const files = inbox.data ?? [];
  useReady(!!inbox.data);
  const selection = useLedgerSelection({ ids: files.map((f) => f.path), param: "item" });
  const open = files.find((f) => f.path === selection.selected);
  const folder = (path: string) => path.split("/").slice(1, -1).join("/");
  const foldered = files.some((f) => folder(f.path));
  return (
    <Ledger
      label="Files waiting in the inbox"
      what="the inbox"
      status={sectionStatus(inbox)}
      partial={inbox.truncated ? inboxNotice(inbox.omitted) : undefined}
      selection={selection}
      columns={[
        { label: "File" },
        ...(foldered ? [{ label: "Folder", width: "minmax(90px, 0.5fr)" }] : []),
      ]}
      answer={
        (files.length > 0 || inbox.truncated) && (
          <Answer
            verdict={
              inbox.truncated
                ? "Files are waiting in _inbox/."
                : `${plural(files.length, "file")} ${files.length === 1 ? "is" : "are"} waiting in _inbox/.`
            }
            action={
              (inbox.truncated || files.length > 1) && (
                <AskAll
                  label={inbox.truncated ? "Process them all" : `Process all ${files.length}`}
                  text={inbox.truncated ? INGEST_ALL : ingest(files)}
                />
              )
            }
          >
            Processing one files it as a source and draws out its claims and topics.
          </Answer>
        )
      }
      leaf={open && <InboxLeaf key={open.path} file={open} />}
    >
      {files.map((f) => (
        <Row
          key={f.path}
          id={f.path}
          mark={
            f.note ? (
              <FileText size={14} className="ak-faint" />
            ) : (
              <File size={14} className="ak-faint" />
            )
          }
          title={
            <>
              {fileName(f.path)} <Gathered id={f.path} />
            </>
          }
          actions={
            <PickAction
              item={{
                id: f.path,
                title: fileName(f.path),
                task: "Process",
                prompt: ingest([f]),
              }}
            />
          }
        >
          {foldered ? [folder(f.path) || null] : []}
        </Row>
      ))}
      {inbox.data && !files.length && !inbox.truncated && (
        <Empty title="The inbox is empty">
          Files put in _inbox/ wait here until an agent has filed them as sources and drawn out
          their claims.
        </Empty>
      )}
    </Ledger>
  );
}

// ---- Check first: a ranked list in .kb/curation/_check_first.md

type CheckItem = {
  rank: number;
  kind: string;
  target: string;
  otherTarget?: string;
  dependents: number;
  layers?: string;
  reason: string;
  band?: string;
  detail: string[];
  conflict?: { id: string; impact: string };
};
const ITEM =
  /^\s*(\d+)\.\s+\*\*([^*]+)\*\*\s+\[\[([^\]|#]+)[^\]]*\]\](?:\s+↔\s+\[\[([^\]|#]+)[^\]]*\]\])?\s+—\s+dependents\s+(\d+)(?:\s+\(([^)]*)\))?\s+—\s+(.+?)\s*$/;
/** "↓4 ↑3" in words; nothing when the vault has no layers or nothing sits on another one. */
function layerWords(layers?: string) {
  const [, concrete, abstract] = /↓(\d+)\s*↑(\d+)/.exec(layers ?? "") ?? [];
  return [
    Number(concrete) > 0 && `${concrete} more concrete`,
    Number(abstract) > 0 && `${abstract} more abstract`,
  ]
    .filter(Boolean)
    .join(", ");
}
/** The registry's numbered items, as conflicts.py writes them, and its "Showing N of M" note. */
function parseCheckFirst(content: string) {
  const items: CheckItem[] = [];
  let total: number | undefined;
  for (const line of content.split("\n")) {
    const m = ITEM.exec(line);
    if (m) {
      const [, rank, kind, target, otherTarget, count, layers, explanation] = m;
      const dependents = Number(count);
      const [reason, ...notes] = explanation.split(" — ");
      const detail = notes
        .join(" — ")
        .split(" · ")
        .map((s) => s.trim())
        .filter(Boolean);
      const cf = detail.map((d) => /^(cf-\d+)\s+([\w-]+)$/.exec(d)).find(Boolean);
      const band =
        kind.trim() === "assertion"
          ? (detail.find((value) => /^(thin|contested|hypothesis|guess)$/.test(value)) ??
            /^(thin|contested|hypothesis|guess)\b/.exec(reason)?.[0])
          : undefined;
      items.push({
        rank: Number(rank),
        kind: kind.trim(),
        target: target.trim(),
        otherTarget: otherTarget?.trim(),
        dependents,
        layers: layerWords(layers),
        reason: reason.replace(/thing\(s\)/g, dependents === 1 ? "thing" : "things"),
        band,
        detail: detail.filter((d) => d !== band && d !== cf?.[0]),
        conflict: cf ? { id: cf[1], impact: cf[2] } : undefined,
      });
      continue;
    }
    const shown = /Showing\s+(\d+)\s+of\s+(\d+)/i.exec(line);
    if (shown) total = Number(shown[2]);
  }
  return { items, total: total ?? items.length };
}

const CHECK_FIRST = ".kb/curation/_check_first.md";
export function useCheckFirst() {
  const query = useGraphQL<{ node: { content?: string | null } | null }>(
    `{ node(ref: ".kb/curation/_check_first.md") { ... on CurationDocument { content } } }`,
  );
  const content = query.data?.node?.content;
  return {
    query,
    parsed: content == null ? undefined : parseCheckFirst(content),
    found: !!query.data?.node,
  };
}

function checkRequest(item: CheckItem, paths: string[]) {
  const conflict = item.conflict ? `, ${item.conflict.id} ${item.conflict.impact}` : "";
  const fix = item.conflict
    ? `firm it up with a second source or a review, or settle ${item.conflict.id} in .kb/curation/_conflicts.md`
    : item.kind === "conflict"
      ? "review both claims and settle the conflict in .kb/curation/_conflicts.md"
      : item.kind === "artifact"
        ? "re-sync it with the claims it cites"
        : "firm it up with a second source or a review, or lower what rests on it";
  return `Using the kb skill (references/curate.md), check item ${item.rank}: ${paths.join(" ↔ ")} (${item.kind}${item.band ? `, ${item.band}` : ""}, ${item.dependents} dependents${conflict}). ${capital(item.reason)}. Please ${fix}. Write nothing until I confirm.`;
}

/** A list item, with its records found in the notes. */
type Doubt = CheckItem & {
  id: string;
  name: string;
  /** `reason` in plain words; the request keeps what the script wrote. */
  why: string;
  paths: string[];
  records: Root[];
  task: Task;
};
const typeOf = (r: Root | undefined) => (r?.ref as { typeName?: string } | undefined)?.typeName;
const nameOf = (r: Root) => (typeOf(r) === "Artifact" ? artifactName(r) : label(r));
const markOf = (r: Root | undefined): ReactNode => {
  const type = typeOf(r);
  if (type === "Assertion") return <KindMark kind={(r as OAssertion).kind} />;
  return type === "Concept" || type === "Source" || type === "Artifact" ? (
    <TypeMark type={type} />
  ) : undefined;
};

function DoubtLeaf({ doubt, site }: { doubt: Doubt; site: Site }) {
  const ask = <Tasks id={doubt.id} title={doubt.name} tasks={[doubt.task]} pick />;
  const facts: LeafFact[] = [
    {
      label: "In doubt",
      value: (
        <>
          <b>{capital(doubt.why)}.</b> {doubt.detail.map((d) => `${capital(d)}.`).join(" ")}
        </>
      ),
    },
    {
      label: "Conflict",
      value: doubt.conflict && `${doubt.conflict.id}, ${doubt.conflict.impact}`,
    },
    {
      label: "Rests on it",
      value: (
        <>
          {plural(doubt.dependents, "record")}
          {doubt.layers && ` (${doubt.layers})`}
        </>
      ),
    },
    {
      label: "Against",
      value: doubt.records.length > 1 && <LeafLink record={doubt.records[1]} />,
    },
  ];
  const first = doubt.records.at(0);
  return first ? (
    <RecordLeaf path={first.path} site={site} facts={facts} ask={ask} />
  ) : (
    <Leaf title={doubt.name} facts={facts} actions={ask}>
      <p className="ak-note">No record here has this name. The list may be older than the notes.</p>
    </Leaf>
  );
}

/** Every claim's saved band, read only once its band is opened. */
function useSavedBands(site: Site | undefined, open: boolean) {
  const saved = useSavedAnalysis();
  const drift = useDriftRead(open);
  const claims = drift.data?.knowledge.assertion;
  const rows =
    open && saved.data && claims && site
      ? claims.flatMap((a) => {
          const s = savedAssertion(saved.data, a.kbId || "", a.updatedAt || undefined);
          return s.status === "available" && site.byPath.has(a.path) ? [{ path: a.path, s }] : [];
        })
      : [];
  return {
    count: saved.data ? Object.keys(saved.data.assertions).length : 0,
    meta: saved.data?.meta,
    rows,
    missing: claims ? claims.length - rows.length : 0,
    error: drift.error,
    pending: drift.isPending,
  };
}

export function CheckFirstTab() {
  const { query: siteQuery, site } = useSite();
  const resolve = useResolve(site);
  const plain = usePlainNote(site);
  const { query, parsed, found } = useCheckFirst();
  useReady(!!site && !!query.data);
  const total = parsed?.total ?? 0;
  const doubts = (site ? (parsed?.items ?? []) : []).map((item): Doubt => {
    const slugs = [item.target, ...(item.otherTarget ? [item.otherTarget] : [])];
    const records = slugs.flatMap((slug) => site!.byPath.get(resolve?.(slug) ?? "") ?? []);
    const paths = slugs.map((slug) => resolve?.(slug) ?? `[[${slug}]]`);
    return {
      ...item,
      why: plain(item.reason),
      id: `check:${item.rank}`,
      name: slugs
        .map((slug) => {
          const r = site!.byPath.get(resolve?.(slug) ?? "");
          return r ? nameOf(r) : slug;
        })
        .join(" against "),
      paths,
      records,
      task: { label: "Check it", prompt: checkRequest(item, paths) },
    };
  });
  const fold = useFold("item", (id) => id.startsWith("saved:"), false);
  const saved = useSavedBands(site, fold.open);
  const selection = useLedgerSelection({
    ids: [...doubts.map((d) => d.id), ...saved.rows.map((r) => `saved:${r.path}`)],
    param: "item",
  });
  const doubt = doubts.find((d) => d.id === selection.selected);
  const band = saved.rows.find((r) => `saved:${r.path}` === selection.selected);
  const weak = STORED_CONFIDENCE.map((value) => ({
    value,
    n: site?.assertions.filter((a) => a.confidence === value).length ?? 0,
  })).filter((c) => c.n > 0);
  const refresh = `Using the kb skill (references/curate.md), refresh the check-first list (${CHECK_FIRST}) for open doubts with dependents${total > doubts.length ? ` (ensure all ${total} items are covered; the file currently shows ${doubts.length})` : ""}.`;
  return (
    <Ledger
      label="Check first"
      what="the check-first list"
      status={sectionStatus(query, siteQuery)}
      partial={site && incompleteNote(site)}
      selection={selection}
      markWidth={22}
      columns={[
        { label: "In doubt" },
        { label: "Standing", width: "92px", narrow: "hide" },
        { label: "Rests on it", width: "78px", align: "end" },
      ]}
      answer={
        parsed && (
          <Answer
            verdict={
              doubts.length
                ? `${plural(total, "record")} in doubt ${total === 1 ? "has" : "have"} others resting on ${total === 1 ? "it" : "them"}.`
                : "Nothing in doubt has other records resting on it."
            }
            action={<AskAll label="Refresh the list" text={refresh} />}
          >
            {total > doubts.length
              ? `These are the top ${doubts.length}; the rest rank lower.`
              : doubts.length > 1 && "The ones with the most resting on them come first."}
          </Answer>
        )
      }
      foot={
        weak.length > 0 && (
          <span>
            By the confidence recorded when they were extracted, which is no verdict:{" "}
            {weak.map(({ value, n }, i) => (
              <span key={value}>
                {i > 0 && ", "}
                <PageLink view="kb.assertions" params={{ confidence: value }}>
                  {n.toLocaleString("en-US")} {value}
                </PageLink>
              </span>
            ))}
            .
          </span>
        )
      }
      leaf={
        site &&
        (doubt ? (
          <DoubtLeaf key={doubt.id} doubt={doubt} site={site} />
        ) : (
          band && (
            <RecordLeaf
              key={band.path}
              path={band.path}
              site={site}
              facts={[
                {
                  label: "Saved band",
                  value: (
                    <>
                      <b>{sentence(band.s.band)}.</b> {plain(band.s.basis)}
                    </>
                  ),
                },
                {
                  label: "Saved on",
                  value: (
                    <>
                      <DateValue value={saved.meta?.asOf} />
                      {band.s.mayBeStale && ", before the claim last changed, so it may be stale"}
                    </>
                  ),
                },
              ]}
            />
          )
        ))
      }
    >
      {doubts.map((d) => (
        <Row
          key={d.id}
          id={d.id}
          mark={<span className="ak-rank">{d.rank}</span>}
          title={
            <>
              {d.name} <Gathered id={d.id} />
            </>
          }
          wrap
          detail={`${capital(d.why)}${d.conflict ? ` · ${d.conflict.id} ${d.conflict.impact}` : ""}`}
          actions={
            <PickAction
              item={{ id: d.id, title: d.name, task: d.task.label, prompt: d.task.prompt }}
            />
          }
        >
          {sentence(d.band ?? d.kind)}
          {d.dependents}
        </Row>
      ))}
      {query.data && !doubts.length && (
        <Empty title={found ? "Nothing to check first" : "No check-first list yet"}>
          {found
            ? "Open conflicts, soft claims and artifacts older than their claims are listed here once other records rest on them."
            : `An agent writes the list to ${CHECK_FIRST}: what other records rest on and is still in doubt.`}
        </Empty>
      )}
      {saved.count > 0 && (
        <Band
          title="Saved band for every claim"
          count={saved.count}
          note={
            fold.open && saved.meta
              ? [
                  `${saved.meta.builder ?? "Builder not recorded"}, ${shortDate(saved.meta.asOf) ?? "no date"}`,
                  saved.missing > 0 && `${plural(saved.missing, "claim")} not in it`,
                ]
                  .filter(Boolean)
                  .join(", ")
              : undefined
          }
          open={fold.open}
          onToggle={fold.toggle}
        />
      )}
      {fold.open && saved.count > 0 && saved.pending && <Empty title="Reading the claims…" />}
      {fold.open && saved.error && (
        <Empty title="The claims could not be read">{saved.error.message}</Empty>
      )}
      {saved.rows.map(({ path, s }) => (
        <Row
          key={path}
          id={`saved:${path}`}
          mark={markOf(site?.byPath.get(path))}
          title={label(site!.byPath.get(path)!)}
          detail={s.mayBeStale && "The claim changed after this was saved"}
        >
          {sentence(s.band)}
          {null}
        </Row>
      ))}
    </Ledger>
  );
}

// ---- Suggestions & findings, and the curation registries

type Doc = Root & {
  status?: string | null;
  recordType?: string | null;
  recordedUpdatedAt?: string | null;
};
type Documents = { submission: Doc[]; curationDocument: Doc[]; conflictRegistry: Doc[] };
export function useReviewDocuments() {
  const query = useGraphQL<Documents>(REVIEW_DOCUMENTS_QUERY);
  const subs = query.data?.submission ?? [];
  const suggestions = subs.filter((s) => s.recordType !== "finding");
  return {
    query,
    suggestions,
    findings: subs.filter((s) => s.recordType === "finding"),
    pending: suggestions.filter((s) => s.status === "pending"),
  };
}

/** A band per recorded status, pending first; each status is shown as recorded. */
function byStatus(docs: Doc[], what: string) {
  const groups = new Map<string, Doc[]>();
  for (const d of docs) groups.set(d.status ?? "", [...(groups.get(d.status ?? "") ?? []), d]);
  return [...groups]
    .sort(([a], [b]) => +(b === "pending") - +(a === "pending") || cmp(a, b))
    .map(([status, rows]) => ({
      id: `${what}:${status}`,
      title: status ? `${capital(status)} ${what}` : `${capital(what)} with no status`,
      pending: status === "pending",
      rows: rows.sort((a, b) => cmp(a.title, b.title) || cmp(a.path, b.path)),
    }));
}

/** The earliest recorded source date, to say when a curation date comes before any source. */
function earliestSource(site?: Site) {
  let first: string | undefined;
  for (const d of site?.dates.values() ?? [])
    if (d.basis === "recorded" && d.date && (!first || d.date < first)) first = d.date;
  return first;
}

const reviewOf = (docs: Doc[]) =>
  `Using the kb skill (references/curate.md), review the ${docs.length} pending ${docs.length === 1 ? "suggestion" : "suggestions"} under _improvements/:\n${list(docs.map((s) => s.path))}`;

function DocLeaf({ doc, kind, site }: { doc: Doc; kind: string; site?: Site }) {
  const own = useOwnRecord<Root & { content?: string | null }>(
    doc.path,
    "... on Submission { content } ... on CurationDocument { content } ... on ConflictRegistry { content }",
  );
  const pending = kind === "Suggestion" && doc.status === "pending";
  return (
    <Leaf
      kind={kind}
      aside={sentence(doc.status)}
      title={doc.title}
      facts={[
        {
          label: "Updated",
          value: doc.recordedUpdatedAt && <DateValue value={doc.recordedUpdatedAt} />,
        },
        { label: "File", value: <span className="ak-key">{doc.path}</span> },
      ]}
      actions={
        <>
          <LeafAction icon={<ArrowUpRight />} shortcut="Enter" node={doc.ref as ViewNodeRef}>
            Open
          </LeafAction>
          <Ask
            text={
              pending
                ? reviewOf([doc])
                : `Using the kb skill (references/curate.md), help me with "${doc.title}" (${doc.path}): `
            }
            label={pending ? "Review" : undefined}
          />
        </>
      }
    >
      <Section title="What it says" status={sectionStatus(own)} what="the document">
        {() =>
          site && (
            <Body text={noteBody(own.data?.node?.content ?? "")} site={site} from={doc.path} />
          )
        }
      </Section>
    </Leaf>
  );
}

export function SuggestionsTab() {
  const { query, suggestions, findings, pending } = useReviewDocuments();
  const { site } = useSite();
  useReady(!!query.data);
  const coverage = typedRootCoverage(query.data);
  const incomplete = (["submission", "curationDocument", "conflictRegistry"] as const).flatMap(
    (root) => {
      const c = coverage?.[root];
      return c?.status === "complete"
        ? []
        : [
            {
              root,
              status: c?.status ?? "not reported",
              returned: c?.returnedCount ?? query.data?.[root].length ?? 0,
            },
          ];
    },
  );
  const registries = [
    ...(query.data?.conflictRegistry ?? []),
    ...(query.data?.curationDocument ?? []),
  ].sort((a, b) => cmp(a.path, b.path));
  const bands = [
    ...byStatus(suggestions, "suggestions"),
    ...byStatus(findings, "findings"),
    ...(registries.length
      ? [{ id: "registries", title: "Registries and reports", pending: false, rows: registries }]
      : []),
  ];
  const all = bands.flatMap((b) => b.rows);
  const selection = useLedgerSelection({ ids: all.map((d) => d.path), param: "item" });
  const open = all.find((d) => d.path === selection.selected);
  const first = earliestSource(site);
  const none = query.data && !suggestions.length && !findings.length;
  const early = (d: Doc) => {
    const date = d.recordedUpdatedAt?.slice(0, 10);
    return !!date && !!first && date < first;
  };
  return (
    <Ledger
      label="Suggestions and findings"
      what="suggestions"
      status={sectionStatus(query)}
      partial={query.data && incompleteNote({ incomplete })}
      selection={selection}
      columns={[{ label: "Document" }, { label: "Updated", width: "96px", align: "end" }]}
      answer={
        query.data &&
        all.length > 0 && (
          <Answer
            verdict={
              pending.length
                ? `${plural(pending.length, "suggestion")} ${pending.length === 1 ? "waits" : "wait"} on a review.`
                : none
                  ? "No suggestions or findings are recorded."
                  : "No suggestion is pending."
            }
            action={
              pending.length > 1 && (
                <AskAll label={`Review all ${pending.length}`} text={reviewOf(pending)} />
              )
            }
          >
            {findings.length > 0 &&
              `${plural(findings.length, "finding")} ${findings.length === 1 ? "is" : "are"} recorded.`}
          </Answer>
        )
      }
      foot={!none && "Archived suggestions, in _improvements/_archive/, are not listed."}
      leaf={
        open && (
          <DocLeaf
            key={open.path}
            doc={open}
            kind={
              suggestions.includes(open)
                ? "Suggestion"
                : findings.includes(open)
                  ? "Finding"
                  : "Registry or report"
            }
            site={site}
          />
        )
      }
    >
      {bands.map((b) => [
        <Band key={b.id} title={b.title} count={b.rows.length} />,
        ...b.rows.map((d) => (
          <Row
            key={d.path}
            id={d.path}
            mark={<FileText size={14} className="ak-faint" />}
            title={d.title}
            detail={early(d) ? "Dated before every source here" : undefined}
          >
            {d.recordedUpdatedAt ? <DateValue value={d.recordedUpdatedAt} short /> : null}
          </Row>
        )),
      ])}
      {query.data && !all.length && (
        <Empty title="No suggestions or findings yet">
          Suggestions and findings recorded under _improvements/, and the registries under
          .kb/curation/, are listed here.
        </Empty>
      )}
    </Ledger>
  );
}
