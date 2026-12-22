// The page of every product-model record: what it is and what is missing from it, over the parts
// its kind and the model give it, with the open part beside them.
import { Fragment, useEffect } from "react";
import {
  Ask,
  Band,
  Leaf,
  Masthead,
  RecordLedger,
  Row,
  Section,
  embedded,
  useLedgerSelection,
  useMarkReady,
  useViewContext,
} from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { TraceAction } from "./leaves.tsx";
import { refKey } from "./lib/knowledge.ts";
import type { Ref } from "./lib/knowledge.ts";
import type { Root } from "./lib/site.ts";
import { KindLine, ModelLeaf, Says, lineMark, lineRef } from "./model-leaf.tsx";
import { recordPart, useCodePart, useModelRecord } from "./model-record.tsx";
import type { Description } from "./model-record.tsx";
import type { Line } from "./record/kind-parts.tsx";
import "./sheet.css";

function Page({ read, d }: { read: ReturnType<typeof useModelRecord>; d: Description }) {
  const { own } = d;
  const code = useCodePart(own);
  const parts = [...d.parts, ...(code ? [code] : []), recordPart(d, read.spec)];
  const rows = parts.flatMap((p) => p.rows.map((row) => ({ id: `${p.id}:${row.id}`, row })));
  // A row that stands for the record's fields or a request is not where a page should open.
  const sel = useLedgerSelection({
    ids: read.settled ? rows.map((r) => r.id) : [],
    param: "record",
  });
  const open = rows.find((r) => r.id === sel.selected)?.row;
  const stands = rows.some((r) => r.row.state);
  return (
    <RecordLedger
      masthead={
        <Masthead kind={<KindLine d={d} />} title={d.title} sentence={d.isSentence} facts={d.facts}>
          <Says d={d} />
          {/* The reader shows the server's reason above the pane; a standalone page shows it here. */}
          {!embedded && own.readOnlyReason && <p className="ak-note">{own.readOnlyReason}</p>}
        </Masthead>
      }
      label={d.title}
      columns={[
        { label: "Part" },
        stands
          ? { label: "What it is", width: "164px", narrow: "hide" as const }
          : { label: "What it is", width: "164px", align: "end" as const },
        ...(stands ? [{ label: "How it stands", width: "128px", align: "end" as const }] : []),
      ]}
      selection={sel}
      partial={read.notes.length ? read.notes.join(" ") : undefined}
      leaf={open && <LineLeaf key={sel.selected} row={open} />}
      foot={
        <span className="ak-page-asks">
          <TraceAction
            record={{ ref: own.ref, path: own.key, title: d.title } as Root}
            keys={false}
          />
          <Ask
            text={`Using the ao-kb-rhizome skill, help me with "${d.title}" (${own.ref.notePath}): `}
            shortcut={null}
          />
        </span>
      }
    >
      {parts.map((p) => (
        <Fragment key={p.id}>
          <Band title={p.title} count={p.rows.length} note={p.note} />
          {p.rows.map((r) => (
            <Row
              key={r.id}
              id={`${p.id}:${r.id}`}
              node={lineRef(r) as ViewNodeRef | undefined}
              mark={lineMark(r)}
              title={r.title}
              detail={r.detail}
              wrap
            >
              {r.what}
              {stands && r.state}
            </Row>
          ))}
        </Fragment>
      ))}
      {read.claims.status !== "ready" && (
        <Band
          title="What it rests on"
          note={
            read.claims.status === "loading" ? (
              <span role="status">Reading…</span>
            ) : (
              <span role="alert" className="ak-band-failed">
                Could not read its claims.{" "}
                <button type="button" className="ak-clear" onClick={read.claims.retry}>
                  Retry
                </button>
              </span>
            )
          }
        />
      )}
    </RecordLedger>
  );
}
const LineLeaf = ({ row }: { row: Line }) =>
  row.leaf ? (
    row.leaf()
  ) : row.rec ? (
    <ModelLeaf node={row.rec.ref} title={row.rec.title} />
  ) : (
    <Leaf title={row.title} sentence>
      {row.detail && <p className="ak-note">{row.detail}.</p>}
    </Leaf>
  );

export default function ModelRecordPage() {
  const context = useViewContext();
  const node =
    context.kind === "node"
      ? ({ ...context.ref, typeName: context.ref.typeName ?? context.type } as Ref)
      : undefined;
  const read = useModelRecord(node);
  const markReady = useMarkReady();
  useEffect(() => {
    if (read.settled || read.missing) markReady();
  }, [read.settled, read.missing, markReady]);
  const key = node ? refKey(node) : "";
  return (
    <main className="ak-sheet">
      {read.description ? (
        <Page key={key} read={read} d={read.description} />
      ) : (
        <Leaf
          title={read.missing ? "This record is not in the model" : read.kind}
          sentence={read.missing}
          status={read.missing ? undefined : read.status}
          what="this record"
        >
          {read.missing && (
            <Section title="In the model" empty={`No model record at ${key || "this location"}.`} />
          )}
        </Leaf>
      )}
    </main>
  );
}
