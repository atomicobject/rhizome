// Drift for Curation's "Gaps & drift" tab: artifacts and model files out of step with the claims
// they cite, unresolved references, claims with no Sources link, and superseded or expired claims.
// Contradictions and open questions live in Decisions. Each group with records carries a request
// that names the gap and its records; nothing here writes.
import { Children, useMemo, useState } from "react";
import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  NodeLink,
  Section,
  SectionBody,
  graphql,
  readNodes,
  sectionStatus,
  typedRootCoverage,
  useGraphQL,
} from "@rhizome/kit";
import { Button } from "@rhizome/ui";
import { observations } from "./lib/knowledge.ts";
import type { Knowledge, Observation, RecordLink } from "./lib/knowledge.ts";
import { modelObservations } from "./lib/model.ts";
import type { ModelSync } from "./lib/model.ts";
import { MODEL_CEILING, useModelBindings, useModelIndex, useSavedAnalysis } from "./data.tsx";
import {
  DRIFT_CONNECTIONS,
  DRIFT_QUERY,
  DRIFT_ROOTS,
  connectionRefs,
  driftKnowledge,
} from "./lib/drift.ts";
import type { DriftConnections, DriftRead } from "./lib/drift.ts";
import { savedAssertion } from "./lib/saved-analysis.ts";
import { Basis, DateValue, Fold, ModelFreshness, Record, today } from "./parts.tsx";
import { ChatAction } from "./chat-action.tsx";
import { ListLink } from "./site/data.tsx";
import { makeResolver } from "./lib/relations.ts";
import { artifactName, folderNote, notWritten as placeholder } from "./lib/artifact-name.ts";
import "./knowledge.css";
import "./curation.css";

const list = (lines: string[]) => lines.map((l) => `- ${l}`).join("\n");
const fileName = (path: string) => path.split("/").pop();

/** An artifact by its authored name: AO writes "Not written yet" as a placeholder's headline. */
function ArtifactRow({ record }: { record: RecordLink }) {
  return (
    <NodeLink className="link-title" node={record.ref} view="kb.artifact">
      {artifactName(record)}
    </NodeLink>
  );
}

/** One model file's sync observation: the file names its affected rows, never a first row. */
function ModelFile({ group, unknown }: { group: ModelSync; unknown?: boolean }) {
  return (
    <li className="ak-observation">
      <div className="ak-observation-head">
        <span className="ak-key">{fileName(group.file.notePath)}</span>
        <span className="text-muted-foreground text-sm">
          Model file, synced <DateValue value={group.file.synced} /> ·{" "}
          {unknown
            ? `comparison unknown for ${group.rows.length} ${group.rows.length === 1 ? "row" : "rows"}`
            : `${group.rows.length} ${group.rows.length === 1 ? "row cites" : "rows cite"} claims updated later`}
        </span>
      </div>
      <ul className="ak-file-rows">
        {group.rows.map(({ record, changed, unknown: open }) => (
          <li key={record.key}>
            <Record record={{ ref: record.ref, path: record.key, title: record.title }} />{" "}
            {record.aoValue !== record.title && <span className="ak-key">{record.aoValue}</span>}{" "}
            cites{" "}
            {(unknown ? open : changed).map((a, i) => (
              <span key={a.path}>
                {i > 0 && ", "}
                <Record record={a} />,{" "}
                {unknown ? (
                  a.updatedAt ? (
                    `updated ${a.updatedAt}`
                  ) : (
                    "no updated date"
                  )
                ) : (
                  <>
                    updated <DateValue value={a.updatedAt} />
                  </>
                )}
              </span>
            ))}
          </li>
        ))}
      </ul>
    </li>
  );
}

/** One `<li>` per observation, returned as an array so `Group` can count and cap them. */
function rowItems({
  rows,
  artifacts,
  group,
}: {
  rows: Observation[];
  artifacts?: boolean;
  group: string;
}) {
  return rows.map((o, i) => (
    <li key={`${o.record.path}-${i}`} className="ak-observation">
      <div className="ak-observation-head">
        {artifacts ? <ArtifactRow record={o.record} /> : <Record record={o.record} />}
        {o.related?.map((r) => (
          <span key={r.path}>
            {" "}
            · <Record record={r} />
          </span>
        ))}
        <span className={o.risk ? "text-risk text-sm" : "text-muted-foreground text-sm"}>
          {o.reason}
        </span>
        <Basis id={`basis-${group}-${i}`}>{o.basis}</Basis>
      </div>
    </li>
  ));
}

/** Rows a drift group shows before "Show more": a large KB can have thousands. */
const SHOWN = 20;
function Group({
  title,
  count,
  caption,
  request,
  children,
}: {
  title: string;
  count: number;
  caption: string;
  request?: { label: string; text: string };
  children: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  if (!count) return null;
  const rows = Children.toArray(children);
  return (
    <Section
      title={title}
      count={count}
      caption={caption}
      controls={request && <ChatAction label={request.label} prompt={request.text} />}
    >
      <ul className="ak-list">{open ? rows : rows.slice(0, SHOWN)}</ul>
      {rows.length > SHOWN && (
        <button type="button" className="akc-more" onClick={() => setOpen(!open)}>
          {open ? "Show fewer" : `Show ${(rows.length - SHOWN).toLocaleString("en-US")} more`}
        </button>
      )}
    </Section>
  );
}

function DriftBody({
  data,
  resolvesElsewhere,
  partial,
}: {
  data: Knowledge;
  resolvesElsewhere: (raw: string) => boolean;
  /** Some declared links went unchecked, so there is no all-clear to give. */
  partial: boolean;
}) {
  const bindings = useModelBindings(),
    ready = !!bindings.data?.ready,
    index = useModelIndex(ready);
  const model = index.data
    ? modelObservations(index.data.files, index.data.records, index.data.specs, data.assertion)
    : undefined;
  const groups = observations(data, today(), resolvesElsewhere);
  const artifactOf = (path: string) => data.artifact.find((a) => a.path === path);

  // A deliverable not written yet has nothing to sync: one line that counts them stands for them all.
  const notWritten = new Set<string>();
  const written = (o: Observation) => {
    if (folderNote(o.record)) return false;
    if (placeholder(o.record)) notWritten.add(o.record.path);
    return !placeholder(o.record);
  };
  const updated = groups["Knowledge updated since sync"].filter(written);
  const modelUpdated = model?.sync ?? [];
  const unknown = groups["Sync date unknown"].filter(written).map((o) => ({
    ...o,
    reason: artifactOf(o.record.path)?.graphSyncedAt
      ? "Some cited claims have no comparable date"
      : "Never synced with the graph",
  }));
  const modelUnknown = model?.unknown ?? [];
  const dangling: Observation[] = [
    ...groups["Dangling declared references"],
    ...(model?.dangling ?? []).map((d) => ({
      record: { ref: d.record.ref, path: d.record.key, title: d.record.title },
      reason: "Unresolved declared evidence",
      basis: `${fileName(d.record.ref.notePath)} › ${d.record.aoValue} › ${d.field}: ${d.id} names no assertion in the selected product. It may be missing, ambiguous, or in another product.`,
      risk: true,
    })),
    ...(model?.incomplete ?? []).map((r) => ({
      record: { ref: r.ref, path: r.key, title: r.title },
      reason: "Evidence not fully read",
      basis: `${fileName(r.ref.notePath)} › ${r.aoValue} has more evidence relationships than one read returns, so its sync observations may be incomplete. Its declared evidence is still checked value by value.`,
    })),
  ];
  const missing = groups["Missing Sources links"];
  const retired = groups["Superseded, expired, or archived"];
  const none =
    !updated.length &&
    !modelUpdated.length &&
    !unknown.length &&
    !modelUnknown.length &&
    !dangling.length &&
    !missing.length &&
    !retired.length &&
    !notWritten.size;

  return (
    <>
      {none && !partial && (!ready || index.data) && (
        <p className="ak-empty">
          No drift in the records read: every artifact and model file is synced after the claims it
          cites, and every reference resolves.
        </p>
      )}
      <Group
        title="Knowledge updated since sync"
        count={updated.length + modelUpdated.length}
        caption="Artifacts and model files whose recorded sync date is earlier than a claim they cite."
        request={{
          label: "Write back",
          text: `Using the kb skill (references/curate.md), write back these artifacts and model files because claims they cite changed after their recorded sync date (gap: knowledge updated since sync):\n${list(
            [
              ...updated.map(
                (o) =>
                  `${o.record.path} (changed: ${(o.related ?? []).map((r) => r.path).join(", ")})`,
              ),
              ...modelUpdated.map(
                (g) =>
                  `${g.file.notePath} (rows ${g.rows.map((r) => r.record.aoValue ?? r.record.title).join(", ")})`,
              ),
            ],
          )}`,
        }}
      >
        {modelUpdated.map((g) => (
          <ModelFile key={g.file.notePath} group={g} />
        ))}
        {rowItems({ rows: updated, artifacts: true, group: "updated" })}
      </Group>
      <Group
        title="Sync date unknown"
        count={unknown.length + modelUnknown.length}
        caption="No recorded sync date, or a cited claim with no comparable date, so drift cannot be checked."
        request={
          unknown.length + modelUnknown.length > 0
            ? {
                label: "Add sync dates",
                text: `Using the kb skill (references/curate.md), check each record below against the claims it cites and record its sync date (graphSyncedAt, or synced for a model file) (gap: sync date unknown):\n${list(
                  [
                    ...unknown.map((o) => o.record.path),
                    ...modelUnknown.map((g) => g.file.notePath),
                  ],
                )}`,
              }
            : undefined
        }
      >
        {modelUnknown.map((g) => (
          <ModelFile key={g.file.notePath} group={g} unknown />
        ))}
        {rowItems({ rows: unknown, artifacts: true, group: "unknown" })}
      </Group>
      {notWritten.size > 0 && (
        <p className="akc-summary">
          <ListLink view="kb.delivery" params={{ tab: "deliverables" }} className="link-title">
            {notWritten.size} {notWritten.size === 1 ? "deliverable is" : "deliverables are"} still
            a placeholder
          </ListLink>
          <span className="text-muted-foreground text-sm"> · nothing to sync until written</span>
        </p>
      )}
      <Group
        title="Dangling declared references"
        count={dangling.length}
        caption="Declared links and model evidence that name no record in the loaded scope."
        request={{
          label: "Fix",
          text: `Using the kb skill (references/curate.md), fix these unresolved references: point each at the record it means, or remove it (gap: dangling declared references):\n${list(
            dangling.map((o) => `${o.record.path}: ${o.basis}`),
          )}`,
        }}
      >
        {rowItems({ rows: dangling, group: "dangling" })}
      </Group>
      <Group
        title="Missing Sources links"
        count={missing.length}
        caption="Assertions with no citation in their Sources section."
        request={{
          label: "Add source links",
          text: `Using the kb skill (references/curate.md), add a Sources link to each of these assertions, citing the source its provenance names (gap: missing Sources links):\n${list(
            missing.map((o) => o.record.path),
          )}`,
        }}
      >
        {rowItems({ rows: missing, group: "missing" })}
      </Group>
      {retired.length > 0 && (
        <Fold title="Superseded, expired, or archived" count={retired.length} defaultOpen={false}>
          <p className="ak-footnote">
            Claims another claim supersedes, whose validity has ended, or that were archived. Shown
            for reference; nothing is asked.
          </p>
          <ul className="ak-list">
            {rowItems({ rows: retired, group: "retired" })}
          </ul>
        </Fold>
      )}
      {ready && <ModelFreshness />}
      {ready && index.isPending && <p className="ak-footnote">Reading product-model records…</p>}
      {index.error && (
        <p role="alert" className="text-risk text-sm">
          Product-model observations could not be read: {index.error.message}{" "}
          <Button size="sm" onClick={() => void index.refetch()}>
            Retry
          </Button>
        </p>
      )}
      {index.data?.capped && (
        <p role="alert" className="text-risk text-sm">
          Incomplete: model observations cover the first {MODEL_CEILING} model records and 200 model
          files.
        </p>
      )}
    </>
  );
}

/** Every model record ID, built-in and project-defined types, in every product. */
const MODEL_IDS_QUERY = `{ kbGraphRecord(first: 5000) { kbId } }`;

async function readDrift() {
  const read = await graphql<DriftRead>(DRIFT_QUERY);
  const sections = await readNodes<DriftConnections>(connectionRefs(read.assertion), DRIFT_CONNECTIONS);
  // `graphql` throws on a field error; `readNodes` reports it, so this read throws the same way.
  if (sections.errors.length)
    throw new Error(sections.errors.map((error) => error.message).join("\n"));
  const coverage = typedRootCoverage(read);
  return {
    knowledge: driftKnowledge(read, sections.nodes),
    /** What was not read whole; unknown coverage is never complete. */
    incomplete: [
      ...DRIFT_ROOTS.filter((root) => coverage?.[root]?.status !== "complete"),
      ...(sections.complete ? [] : ["Connections section"]),
    ],
  };
}
/** One read for the drift groups and the saved-band list, without a claim or source body. */
function useDrift() {
  return useQuery({ queryKey: ["kb", "drift"], queryFn: readDrift });
}

export function Drift() {
  const state = useDrift();
  // Declared links may name model records (rules, items, attributes), not only notes.
  const native = useGraphQL<{ kbGraphRecord: { kbId?: string | null }[] }>(MODEL_IDS_QUERY);
  const resolveNative = useMemo(
    () =>
      makeResolver(
        (native.data?.kbGraphRecord ?? []).flatMap((r) =>
          r.kbId ? [{ key: r.kbId, kbId: r.kbId, notePath: r.kbId }] : [],
        ),
      ),
    [native.data],
  );
  const modelCapped =
    !!native.data && typedRootCoverage(native.data)?.kbGraphRecord?.status !== "complete";
  return (
    <SectionBody status={sectionStatus(state, native)} what="sync drift">
      {() =>
        state.data ? (
          <>
            {state.data.incomplete.length > 0 && (
              <p role="alert" className="text-risk">
                Incomplete: not every {state.data.incomplete.join(", ")} record was read, so drift
                covers only the records read.
              </p>
            )}
            {modelCapped && (
              <p role="alert" className="text-risk">
                Incomplete: not every model record was read, so declared links are not checked
                for dangling targets.
              </p>
            )}
            <DriftBody
              data={state.data.knowledge}
              resolvesElsewhere={(raw) => modelCapped || !!resolveNative(raw)}
              partial={modelCapped}
            />
          </>
        ) : null
      }
    </SectionBody>
  );
}

function SavedBandsBody() {
  const saved = useSavedAnalysis(),
    drift = useDrift(),
    claims = drift.data?.knowledge.assertion;
  if (saved.isPending || drift.isPending)
    return <p className="ak-footnote">Reading the saved analysis…</p>;
  if (!saved.data || !claims)
    return (
      <p className="ak-footnote">
        The saved analysis could not be read. This is not a clean
        result.
      </p>
    );
  const meta = saved.data.meta;
  const rows = claims.flatMap((a) => {
    const s = savedAssertion(saved.data, a.kbId || "", a.updatedAt || undefined);
    return s.status === "available" ? [{ a, s }] : [];
  });
  const missing = claims.length - rows.length;
  const stale = rows.filter((r) => r.s.mayBeStale).length;
  return (
    <>
      <p className="ak-footnote">
        As of {meta.asOf || "an unrecorded date"} · {meta.builder || "builder not recorded"} ·
        .kb/index/kb-weights.json.{" "}
        {stale
          ? `${stale === 1 ? "1 claim was" : `${stale} claims were`} updated after that date, so ${stale === 1 ? "its band" : "their bands"} may be stale.`
          : ""}{" "}
        {missing
          ? `${missing === 1 ? "1 claim is" : `${missing} claims are`} not in the snapshot.`
          : ""}
      </p>
      <ul className="ak-list">
        {rows.map(({ a, s }) => (
          <li key={a.path}>
            <Record record={a} />
            {s.status === "available" && (
              <>
                <span className="ak-status">{s.band}</span>
                {s.mayBeStale && (
                  <span className="ak-meta">May be stale: claim updated after the as-of date</span>
                )}
                <p className="text-sm whitespace-pre-wrap">{s.basis}</p>
              </>
            )}
          </li>
        ))}
      </ul>
    </>
  );
}

/** Every claim's saved band and basis, read only once the fold is opened. */
export function SavedBands() {
  const saved = useSavedAnalysis();
  return (
    <Fold
      title="Saved band for every claim"
      defaultOpen={false}
      count={saved.data ? Object.keys(saved.data.assertions).length : undefined}
    >
      <SavedBandsBody />
    </Fold>
  );
}

export default function Attention() {
  return (
    <main className="ak-page ak-site akc-tab">
      <Drift />
    </main>
  );
}
