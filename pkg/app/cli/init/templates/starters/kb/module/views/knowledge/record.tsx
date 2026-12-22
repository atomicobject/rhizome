// The page of every native model record (KbItem, KbClaim, KbRule, KbCheck, KbAttribute,
// KbTransition): what it is and what stands out about it, over the parts the model gives it, with
// the open part beside them. A step opens its workflow at that step.
import { Fragment, useEffect, useMemo } from "react";
import {
  Band,
  Empty,
  Leaf,
  LeafAction,
  Masthead,
  RecordLedger,
  Row,
  sectionStatus,
  useLedgerSelection,
  useMarkReady,
  useViewContext,
} from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { FileText, ListTree } from "lucide-react";
import { ChatTray } from "./chat-action.tsx";
import { SourceLeaf } from "./leaves.tsx";
import { plural, sentence } from "./lib/labels.ts";
import { useNativeModelSnapshot } from "./lib/modeling.ts";
import type { KbClaimRow } from "./lib/modeling.ts";
import type { Snapshot } from "./lib/records.ts";
import type { Root } from "./lib/site.ts";
import {
  KindLine,
  ModelLeaf,
  Passage,
  Said,
  resolveSource,
  rowMark,
  sourceName,
  useDescription,
  useFields,
  useSourceNotes,
} from "./model-leaf.tsx";
import { OtherTasks, Tasks } from "./asks.tsx";
import { pageRecord, shapeOf } from "./model-record.tsx";
import type { Description, Field, Named, Part } from "./model-record.tsx";
import { useSite } from "./site/data.tsx";
import "./sheet.css";

const SOURCE = "source:";
const FIELDS = "fields:";

/** Which parts of a workflow trouble someone, a segment for each step. */
const Steps = ({ steps }: { steps: NonNullable<Description["steps"]> }) => {
  const trouble = steps.filter((s) => s.trouble).length;
  return (
    <div className="ak-steps">
      <div aria-hidden="true">
        {steps.map((s) => (
          <i key={s.key} data-trouble={s.trouble || undefined} title={s.label} />
        ))}
      </div>
      <p>
        {trouble > 0 && (
          <span>
            <i data-trouble aria-hidden="true" />
            <b>{trouble}</b> with a gap or a risk
          </span>
        )}
        {trouble < steps.length && (
          <span>
            <i aria-hidden="true" />
            <b>{steps.length - trouble}</b> clear
          </span>
        )}
      </p>
    </div>
  );
};

/** The name of a field as its author would say it: "handledBy" is "Handled by". */
const fieldName = (name: string) =>
  sentence(
    name.replace(/([a-z0-9])([A-Z])/g, (_, a: string, b: string) => `${a} ${b.toLowerCase()}`),
  ).replace(/^Kb id$/, "KB id");
/** An `…Ids` field repeats the relationship beside it. */
const shownFields = (fields: Field[]) =>
  fields.filter(
    (f) =>
      f.values.some(Boolean) &&
      !(
        /Ids$/.test(f.name) &&
        fields.some(
          (g) => g.name === f.name.replace(/Ids$/, "") || g.name === f.name.replace(/Ids$/, "s"),
        )
      ),
  );
function FieldsLeaf({ d, fields }: { d: Description; fields: Field[] }) {
  return (
    <Leaf
      kind="Everything recorded"
      title={d.title}
      sentence={d.sentence}
      facts={fields.map((f) => ({
        label: fieldName(f.name),
        value: f.values.filter(Boolean).join(", "),
      }))}
      actions={
        d.record.ref?.notePath && (
          <LeafAction
            icon={<FileText />}
            node={{ notePath: d.record.ref.notePath, kind: "NOTE" } as ViewNodeRef}
          >
            Open its file
          </LeafAction>
        )
      }
    />
  );
}

function CitedLeaf({
  claim,
  note,
  promised,
}: {
  claim: KbClaimRow;
  note: Root | undefined;
  promised: boolean;
}) {
  const { site } = useSite();
  const passage = (
    <Passage claim={claim} title={promised ? "What was promised" : "The words it cites"} />
  );
  if (site && note)
    return (
      <SourceLeaf source={site.byPath.get(note.path) ?? note} site={site}>
        {passage}
      </SourceLeaf>
    );
  return (
    <Leaf kind="Source" title={claim.provenanceSource ?? "Source"} sentence>
      {passage}
    </Leaf>
  );
}

function Page({ snap, record, at }: { snap: Snapshot; record: Named; at?: string }) {
  const d = useDescription(snap, record);
  const fields = shownFields(useFields(record.ref).data ?? []);
  const sources = useSourceNotes().data;
  const claim = shapeOf(snap, record) === "claim" ? (record as KbClaimRow) : undefined;
  const promised = claim?.kind === "follow-up";
  const cited =
    claim?.provenanceSource && sources
      ? resolveSource(sources, claim.provenanceSource).note
      : undefined;
  const parts: Part[] = [
    ...(claim?.provenanceSource
      ? [
          {
            id: "source",
            title: promised ? "Where it was promised" : "Where it comes from",
            rows: [
              {
                key: SOURCE,
                title: cited ? sourceName(cited) : claim.provenanceSource,
                what: "Source",
                state: claim.provenanceSpeaker,
              },
            ],
          },
        ]
      : []),
    ...(d?.parts ?? []),
  ];
  const rows = parts.flatMap((p) =>
    p.rows.map((r) => ({ id: r.key === SOURCE ? SOURCE : `${p.id}:${r.key}`, part: p, row: r })),
  );
  const list = [...rows.map((r) => r.id), ...(fields.length ? [FIELDS] : [])];
  // A workflow opens at the first step that needs a look.
  const start = at ?? d?.steps?.flatMap((s) => (s.trouble ? [`steps:${s.key}`] : []))[0];
  const sel = useLedgerSelection({
    ids: list,
    first: start && list.includes(start) ? start : undefined,
    param: "record",
  });
  if (!d) return null;
  const open = rows.find((r) => r.id === sel.selected);
  const leaf =
    sel.selected === FIELDS ? (
      <FieldsLeaf d={d} fields={fields} />
    ) : open?.id === SOURCE ? (
      <CitedLeaf claim={claim!} note={cited as Root | undefined} promised={promised} />
    ) : open?.row.record ? (
      <ModelLeaf snap={snap} record={open.row.record} />
    ) : null;
  return (
    <RecordLedger
      masthead={
        <Masthead
          kind={<KindLine d={d} />}
          title={d.title}
          sentence={d.sentence}
          facts={d.facts}
          figure={d.steps && d.steps.length > 1 ? <Steps steps={d.steps} /> : undefined}
        >
          <Said d={d} />
          {d.text && <p>{d.text}</p>}
        </Masthead>
      }
      label={d.title}
      columns={[
        { label: "Part" },
        { label: "What it is", width: "164px", narrow: "hide" },
        { label: "How it stands", width: "128px", align: "end" },
      ]}
      selection={sel}
      leaf={leaf}
      foot={
        <span className="ak-page-asks">
          <OtherTasks tasks={d.tasks} />
          <Tasks id={d.id} title={d.title} tasks={d.tasks} keys={false} pick />
        </span>
      }
    >
      {parts.map((p) => (
        <Fragment key={p.id}>
          <Band title={p.title} count={p.rows.length} />
          {p.rows.map((r) => {
            const id = r.key === SOURCE ? SOURCE : `${p.id}:${r.key}`;
            return (
              <Row
                key={id}
                id={id}
                node={
                  r.record?.ref?.kind
                    ? (r.record.ref as ViewNodeRef)
                    : (cited?.ref as ViewNodeRef | undefined)
                }
                view={r.key === SOURCE ? "kb.source" : undefined}
                mark={
                  r.key === SOURCE ? <FileText size={14} className="ak-faint" /> : rowMark(snap, r)
                }
                title={r.title ?? <RecordTitle record={r.record} />}
                detail={r.detail}
                wrap
              >
                {r.what}
                {r.state}
              </Row>
            );
          })}
        </Fragment>
      ))}
      {fields.length > 0 && (
        <>
          <Band title="The record itself" />
          <Row
            id={FIELDS}
            mark={<ListTree size={14} className="ak-faint" />}
            title="Everything recorded"
            detail={fields.map((f) => fieldName(f.name)).join(", ")}
          >
            {plural(fields.length, "field")}
            {null}
          </Row>
        </>
      )}
    </RecordLedger>
  );
}
const RecordTitle = ({ record }: { record?: Named }) => (
  <>{String(record?.name || record?.headline || record?.title || record?.kbId || "")}</>
);

export default function RecordView() {
  const context = useViewContext();
  const nodeId = context.kind === "node" ? (context.ref.nodeId ?? undefined) : undefined;
  const snap = useNativeModelSnapshot();
  const markReady = useMarkReady();
  const found = useMemo(() => pageRecord(snap, nodeId), [snap, nodeId]);
  useEffect(() => {
    if (!snap.loading) markReady();
  }, [snap.loading, markReady]);
  return (
    <main className="ak-sheet">
      {found ? (
        <Page key={nodeId} snap={snap} record={found.record} at={found.at} />
      ) : (
        <Leaf
          title={context.kind === "node" ? context.type : "Record"}
          status={sectionStatus(snap.query)}
          what="the model"
        >
          <Empty title="This record is not in the model">
            {snap.truncated
              ? "The model was cut off before every record was read."
              : "Its file changed, or it was removed."}
          </Empty>
        </Leaf>
      )}
      <ChatTray />
    </main>
  );
}
