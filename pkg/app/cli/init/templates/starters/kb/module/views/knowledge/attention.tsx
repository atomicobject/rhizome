// What is out of step in the knowledge base: artifacts and model files older than the claims they
// cite, links that lead nowhere, claims with no source link, and superseded or expired claims.
// Curation's Gaps & drift lists these after the model's checks; this page lists them alone.
// Contradictions and open questions live in Decisions.
import { Fragment, useMemo } from "react";
import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Answer,
  Empty,
  Leaf,
  LeafAction,
  LeafItem,
  NodeLink,
  Mark,
  Section,
  graphql,
  readNodes,
  sectionStatus,
  typedRootCoverage,
  useGraphQL,
} from "@rhizome/kit";
import type { LeafFact, ViewNodeRef } from "@rhizome/kit";
import { ArrowUpRight } from "lucide-react";
import { observations } from "./lib/knowledge.ts";
import type { Knowledge, Observation, RecordLink } from "./lib/knowledge.ts";
import { modelObservations } from "./lib/model.ts";
import type { ModelSync } from "./lib/model.ts";
import {
  MODEL_CEILING,
  useBindingFreshness,
  useModelBindings,
  useModelIndex,
} from "./data.tsx";
import {
  DRIFT_SECTIONS,
  DRIFT_QUERY,
  DRIFT_ROOTS,
  sectionRefs,
  driftKnowledge,
} from "./lib/drift.ts";
import type { DriftSections, DriftRead } from "./lib/drift.ts";
import { plural } from "./lib/labels.ts";
import { makeResolver } from "./lib/relations.ts";
import { artifactName, folderNote, notWritten as placeholder } from "./lib/artifact-name.ts";
import type { OAssertion, Site } from "./lib/site.ts";
import { DateValue, today, useFreshnessNote } from "./parts.tsx";
import { KindMark, LeafLink, PageLink, RecordLeaf, TypeMark } from "./leaves.tsx";
import { listed } from "./model-record.tsx";
import type { Task } from "./model-record.tsx";
import { Problems } from "./problems.tsx";
import type { Problem, ProblemGroup } from "./problems.tsx";
import { SheetPage } from "./sheet.tsx";
import { incompleteNote, label, useSite } from "./site/data.tsx";

const list = (lines: string[]) => lines.map((l) => `- ${l}`).join("\n");
const fileName = (path: string) => path.split("/").pop() ?? path;
const curate = (text: string) => `Using the kb skill (references/curate.md), ${text}`;

/** A record's leaf with the problem first. A record the note lists lack, such as one in a model
 * file, says what its own reference holds. */
function DriftLeaf({
  record,
  site,
  kind,
  facts,
  ask,
  children,
}: {
  record: RecordLink;
  site: Site;
  kind?: ReactNode;
  facts: LeafFact[];
  ask?: ReactNode;
  children?: ReactNode;
}) {
  if (site.byPath.has(record.path))
    return (
      <RecordLeaf path={record.path} site={site} facts={facts} ask={ask}>
        {children}
      </RecordLeaf>
    );
  return (
    <Leaf
      kind={kind}
      title={record.headline || record.name || record.title}
      facts={[
        ...facts,
        { label: "File", value: <span className="ak-key">{record.ref.notePath}</span> },
      ]}
      actions={
        <>
          <LeafAction
            icon={<ArrowUpRight />}
            shortcut="Enter"
            node={record.ref as unknown as ViewNodeRef}
          >
            Open
          </LeafAction>
          {ask}
        </>
      }
    >
      {children}
    </Leaf>
  );
}

/** Claims as leaf lines, each with the date it changed. */
const Changed = ({ claims }: { claims: RecordLink[] }) => (
  <ul>
    {claims.map((c) => (
      <LeafItem
        key={c.path}
        note={<DateValue value={(c as { updatedAt?: string | null }).updatedAt} />}
      >
        <LeafLink record={c} />
      </LeafItem>
    ))}
  </ul>
);

/** The groups `observations` finds, worded for a list and joined with the model's own. */
function driftGroups(
  site: Site,
  data: Knowledge,
  model: ReturnType<typeof modelObservations> | undefined,
  resolvesElsewhere: (raw: string) => boolean,
) {
  const found = observations(data, today(), resolvesElsewhere);
  const claim = (path: string) => site.byPath.get(path) as OAssertion | undefined;
  const type = (r: RecordLink) => (r.ref as { typeName?: string | null }).typeName;
  const markOf = (r: RecordLink) =>
    type(r) === "Assertion" ? (
      <KindMark kind={claim(r.path)?.kind} />
    ) : type(r) === "Artifact" ? (
      <TypeMark type="Artifact" />
    ) : (
      <Mark kind="type" label="Model record" />
    );
  const seen = new Map<string, number>();
  const id = (group: string, path: string) => {
    const key = `${group}:${path}`;
    const n = seen.get(key) ?? 0;
    seen.set(key, n + 1);
    return n ? `${key}:${n}` : key;
  };
  const row = (
    group: string,
    o: Observation,
    over: Partial<Problem> & { task?: Task },
  ): Problem => ({
    id: id(group, o.record.path),
    name: type(o.record) === "Artifact" ? artifactName(o.record) : label(o.record),
    mark: markOf(o.record),
    detail: o.reason,
    said: o.basis,
    leaf: (about) => <DriftLeaf record={o.record} site={site} {...about} />,
    ...over,
  });
  /** One model file: its leaf names every row that is behind. */
  const file = (group: string, g: ModelSync, open: boolean, task: Task): Problem => {
    const cited = (r: ModelSync["rows"][number]) => (open ? r.unknown : r.changed);
    return {
      id: id(group, g.file.notePath),
      name: fileName(g.file.notePath),
      mark: <Mark kind="type" label="Model file" />,
      detail: open
        ? `${plural(g.rows.length, "record")} cannot be compared`
        : `${plural(g.rows.length, "record")} ${g.rows.length === 1 ? "cites" : "cite"} claims updated since`,
      task,
      leaf: ({ facts, ask }) => (
        <Leaf
          kind={
            <>
              <Mark kind="type" label="" /> Model file
            </>
          }
          title={fileName(g.file.notePath)}
          facts={[
            ...facts,
            { label: "Synced", value: <DateValue value={g.file.synced} /> },
            { label: "File", value: <span className="ak-key">{g.file.notePath}</span> },
          ]}
          actions={ask}
        >
          <Section title="Records in it" count={g.rows.length}>
            <ul>
              {g.rows.map((r) => (
                <LeafItem
                  key={r.record.key}
                  detail={cited(r).map((c, i) => (
                    <Fragment key={c.path}>
                      {i ? ", " : open ? "Cites, with no date to compare, " : "Cites "}
                      <LeafLink record={c} />
                      {!open && (
                        <>
                          , updated{" "}
                          <DateValue value={(c as { updatedAt?: string | null }).updatedAt} />
                        </>
                      )}
                    </Fragment>
                  ))}
                >
                  <NodeLink node={r.record.ref as ViewNodeRef}>{r.record.title}</NodeLink>
                </LeafItem>
              ))}
            </ul>
          </Section>
        </Leaf>
      ),
    };
  };

  // A deliverable not written yet has nothing to sync: the foot counts them.
  const notWritten = new Set<string>();
  const written = (o: Observation) => {
    if (folderNote(o.record)) return false;
    if (placeholder(o.record)) notWritten.add(o.record.path);
    return !placeholder(o.record);
  };
  const syncedOn = (path: string) => data.artifact.find((a) => a.path === path)?.graphSyncedAt;
  const updated = found["Knowledge updated since sync"].filter(written);
  const unknown = found["Sync date unknown"].filter(written);
  const missing = found["Missing Sources links"];
  const dangling: Observation[] = [
    ...found["Dangling declared references"],
    ...(model?.dangling ?? []).map((d) => ({
      record: { ref: d.record.ref, path: d.record.key, title: d.record.title },
      reason: `${d.field} names ${d.id}, which no claim has`,
      basis: `${fileName(d.record.ref.notePath)} › ${d.record.aoValue} › ${d.field}: ${d.id} names no claim in the selected product. It may be missing, ambiguous, or in another product.`,
    })),
    ...(model?.incomplete ?? []).map((r) => ({
      record: { ref: r.ref, path: r.key, title: r.title },
      reason: "Its evidence was not fully read",
      basis: `${fileName(r.ref.notePath)} › ${r.aoValue} has more evidence than one read returns, so what is out of step with it may be missing here. Its declared evidence is still checked value by value.`,
    })),
  ];
  const behind = (o: Observation) =>
    `${o.record.path} (changed: ${(o.related ?? []).map((r) => r.path).join(", ")})`;
  const fileRows = (g: ModelSync) =>
    `${g.file.notePath} (rows ${g.rows.map((r) => r.record.aoValue ?? r.record.title).join(", ")})`;
  const writeBack = (lines: string[]): Task => ({
    label: "Write back",
    prompt: curate(
      `write back these artifacts and model files because claims they cite changed after their recorded sync date (gap: knowledge updated since sync):\n${list(lines)}`,
    ),
  });
  const addDates = (lines: string[]): Task => ({
    label: "Add a sync date",
    prompt: curate(
      `check each record below against the claims it cites and record its sync date (graphSyncedAt, or synced for a model file) (gap: sync date unknown):\n${list(lines)}`,
    ),
  });
  const fix = (lines: string[]): Task => ({
    label: "Fix",
    prompt: curate(
      `fix these unresolved references: point each at the record it means, or remove it (gap: dangling declared references):\n${list(lines)}`,
    ),
  });
  const addSources = (lines: string[]): Task => ({
    label: "Add a source link",
    prompt: curate(
      `add a Sources link to each of these assertions, citing the source its provenance names (gap: missing Sources links):\n${list(lines)}`,
    ),
  });
  const all = (label: string, task: Task) => ({ label, text: task.prompt });
  const updatedFiles = model?.sync ?? [];
  const unknownFiles = model?.unknown ?? [];

  // The model is read after the notes, so its files go last: nothing moves the open record down.
  const groups: ProblemGroup[] = [
    {
      id: "updated",
      title: "Older than what they cite",
      why: "Its recorded sync date is earlier than a claim it cites.",
      ask: all(
        "Write all back",
        writeBack([...updated.map(behind), ...updatedFiles.map(fileRows)]),
      ),
      rows: [
        ...updated.map((o) =>
          row("updated", o, {
            detail: `Cites ${plural(o.related?.length ?? 0, "claim")} updated since`,
            said: (
              <>
                Last synced <DateValue value={syncedOn(o.record.path)} />.
              </>
            ),
            task: writeBack([behind(o)]),
            leaf: ({ facts, ask }) => (
              <DriftLeaf
                record={o.record}
                site={site}
                ask={ask}
                facts={[
                  ...facts,
                  {
                    label: "Changed",
                    count: o.related?.length,
                    value: <Changed claims={o.related ?? []} />,
                  },
                ]}
              />
            ),
          }),
        ),
        ...updatedFiles.map((g) => file("updated", g, false, writeBack([fileRows(g)]))),
      ],
    },
    {
      id: "unknown",
      title: "No sync date to compare",
      why: "Without a sync date, or a date on every claim it cites, there is nothing to compare.",
      ask: all(
        "Add all the dates",
        addDates([
          ...unknown.map((o) => o.record.path),
          ...unknownFiles.map((g) => g.file.notePath),
        ]),
      ),
      rows: [
        ...unknown.map((o) =>
          row("unknown", o, {
            detail: syncedOn(o.record.path)
              ? "Some cited claims have no date to compare"
              : "Never synced with the graph",
            task: addDates([o.record.path]),
          }),
        ),
        ...unknownFiles.map((g) => file("unknown", g, true, addDates([g.file.notePath]))),
      ],
    },
    {
      id: "dangling",
      title: "Links that lead nowhere",
      why: "It names a record that is not here.",
      ask: all("Fix them all", fix(dangling.map((o) => `${o.record.path}: ${o.basis}`))),
      rows: dangling.map((o) =>
        row("dangling", o, {
          detail: o.risk ? o.basis.replace(/ is unresolved or ambiguous.*$/, "") : o.reason,
          task: fix([`${o.record.path}: ${o.basis}`]),
        }),
      ),
    },
    {
      id: "missing",
      title: "Claims with no source link",
      why: "Its Sources section cites nothing.",
      ask: all("Add all the links", addSources(missing.map((o) => o.record.path))),
      rows: missing.map((o) =>
        row("missing", o, { detail: undefined, task: addSources([o.record.path]) }),
      ),
    },
    {
      id: "retired",
      title: "Superseded, expired or archived",
      why: "Kept for reference; nothing is asked.",
      settled: true,
      rows: found["Superseded, expired, or archived"].map((o) => row("retired", o, {})),
    },
  ];
  return { groups, notWritten: notWritten.size };
}

/** Every model record ID, built-in and project-defined types, in every product. */
const MODEL_IDS_QUERY = `{ kbGraphRecord(first: 5000) { kbId } }`;

async function readDrift() {
  const read = await graphql<DriftRead>(DRIFT_QUERY);
  const sections = await readNodes<DriftSections>(sectionRefs(read.assertion), DRIFT_SECTIONS);
  // `graphql` throws on a field error; `readNodes` reports it, so this read throws the same way.
  if (sections.errors.length)
    throw new Error(sections.errors.map((error) => error.message).join("\n"));
  const coverage = typedRootCoverage(read);
  return {
    knowledge: driftKnowledge(read, sections.nodes),
    /** What was not read whole; unknown coverage is never complete. */
    incomplete: [
      ...DRIFT_ROOTS.filter((root) => coverage?.[root]?.status !== "complete"),
      ...(sections.complete ? [] : ["Connections or Sources sections"]),
    ],
  };
}
/** One read for the drift groups and the saved-band list, without a claim or source body. */
export function useDriftRead(enabled = true) {
  return useQuery({ queryKey: ["kb", "drift"], queryFn: readDrift, enabled });
}

/** What is out of step, with what its reads could not cover. */
export function useDrift(site: Site | undefined) {
  const state = useDriftRead();
  // Declared links may name model records (rules, items, attributes), not only notes.
  const native = useGraphQL<{ kbGraphRecord: { kbId?: string | null }[] }>(MODEL_IDS_QUERY);
  const bindings = useModelBindings();
  const ready = !!bindings.data?.ready;
  const index = useModelIndex(ready);
  const binding = useBindingFreshness();
  const freshness = useFreshnessNote();
  const capped =
    !!native.data && typedRootCoverage(native.data)?.kbGraphRecord?.status !== "complete";
  const found = useMemo(() => {
    if (!site || !state.data || !native.data) return undefined;
    const resolve = makeResolver(
      native.data.kbGraphRecord.flatMap((r) =>
        r.kbId ? [{ key: r.kbId, kbId: r.kbId, notePath: r.kbId }] : [],
      ),
    );
    const model =
      index.data &&
      modelObservations(
        index.data.files,
        index.data.records,
        index.data.specs,
        state.data.knowledge.assertion,
      );
    return driftGroups(site, state.data.knowledge, model, (raw) => capped || !!resolve(raw));
  }, [site, state.data, native.data, index.data, capped]);
  const failed = ready ? index.error : null;
  const noModel = bindings.isSuccess && !ready;
  const read =
    !!found &&
    !state.error &&
    !native.error &&
    !state.data?.incomplete.length &&
    !site?.incomplete.length;
  const modelRead =
    noModel ||
    (bindings.isSuccess &&
      index.isSuccess &&
      !index.data.capped &&
      binding.isSuccess &&
      binding.data.state === "ready");
  const notes = [
    state.data?.incomplete.length &&
      `Not every ${state.data.incomplete.join(", ")} record was read, so this covers only the records read.`,
    capped && "Not every model record was read, so links that lead nowhere are not listed.",
    index.data?.capped &&
      `Only the first ${MODEL_CEILING.toLocaleString("en-US")} model records and 200 model files were compared.`,
    failed && `The product model could not be compared: ${failed.message}`,
    ready && freshness,
  ].filter((note) => typeof note === "string");
  return {
    groups: found?.groups ?? [],
    notWritten: found?.notWritten ?? 0,
    queries: [state, native],
    /** The product model is still being compared, so more may be listed. */
    reading: ready && (index.isPending || binding.isPending),
    /** There is no product model to compare. */
    noModel,
    notes,
    onRetry: failed ? () => void index.refetch() : undefined,
    /** Checks these reads left unfinished, so an empty list says nothing about them. */
    unverified: [
      !read && "artifact sync dates",
      (!read || capped) && "links",
      !modelRead && "model file sync dates",
      !modelRead && "model links",
    ],
  };
}

/** The line under the list: the deliverables that have nothing to sync yet. */
export const NotWritten = ({ n }: { n: number }) => (
  <>
    <PageLink view="kb.delivery" params={{ tab: "deliverables" }}>
      {plural(n, "deliverable")}
    </PageLink>{" "}
    {n === 1 ? "is" : "are"} not written yet, so there is nothing to sync.
  </>
);

/** An empty list: an all-clear only once every check behind it was finished. */
export function NothingFound({
  drift,
  title,
  unread = [],
  children,
}: {
  drift: ReturnType<typeof useDrift>;
  title: string;
  /** Checks of the page's own that its reads left unfinished. */
  unread?: (string | false)[];
  children?: ReactNode;
}) {
  const unverified = [...unread, ...drift.unverified].filter((check) => typeof check === "string");
  return unverified.length ? (
    <Empty title="Nothing found in what was read">Not verified: {listed(unverified)}.</Empty>
  ) : (
    <Empty title={title}>
      {children}
      Every artifact {drift.noModel ? "was" : "and model file was"} synced after the claims it
      cites, and every link leads somewhere.
    </Empty>
  );
}

export default function Attention() {
  const { query, site } = useSite();
  const drift = useDrift(site);
  const notes = [site && incompleteNote(site), ...drift.notes].filter(Boolean);
  const behind = drift.groups.reduce((n, g) => n + (g.settled ? 0 : g.rows.length), 0);
  return (
    <SheetPage title="Attention" about="What is out of step with the claims it rests on.">
      <Problems
        label="What is out of step"
        what="what is out of step"
        groups={drift.groups}
        status={sectionStatus(query, ...drift.queries)}
        partial={notes.length > 0 && notes.join(" ")}
        onRetry={drift.onRetry}
        answer={
          behind > 0 && (
            <Answer
              verdict={`${plural(behind, "record")} ${behind === 1 ? "is" : "are"} out of step.`}
            >
              {drift.reading && "Still comparing the product model."}
            </Answer>
          )
        }
        foot={drift.notWritten > 0 && <NotWritten n={drift.notWritten} />}
      >
        <NothingFound drift={drift} title="Nothing is out of step" />
      </Problems>
    </SheetPage>
  );
}
