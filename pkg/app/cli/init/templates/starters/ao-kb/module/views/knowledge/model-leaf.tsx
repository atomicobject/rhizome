// A model record as a leaf: what it is, what is missing from it, its facts, and its parts, each one
// a link. Every list of model records opens this; the record's own page opens it for whatever one
// of its parts names.
import type { ReactNode } from "react";
import { Ask, Leaf, LeafAction, LeafItem, NodeLink, Section } from "@rhizome/kit";
import type { LeafFact, ViewNodeRef } from "@rhizome/kit";
import { ArrowUpRight } from "lucide-react";
import { TraceAction } from "./leaves.tsx";
import { POSITIONAL, isPositional, refKey } from "./lib/knowledge.ts";
import type { Ref } from "./lib/knowledge.ts";
import { inWords } from "./lib/lenses.ts";
import { kindOf } from "./lib/model.ts";
import { shortDate } from "./lib/replacements.ts";
import type { Root } from "./lib/site.ts";
import { ModelMark, useModelRecord } from "./model-record.tsx";
import type { Description } from "./model-record.tsx";
import type { Line, Part } from "./record/kind-parts.tsx";

const LIST_MAX = 8;

/** What stands out about it, in its own words first. */
export const Says = ({ d }: { d: Description }) => (
  <>
    {d.lead && <p>{d.lead}</p>}
    {d.note && <p className={d.lead ? "ak-note" : undefined}>{d.note}</p>}
    {d.quote && (
      <blockquote className="ak-quote ak-said">
        <p>“{d.quote.text}”</p>
        {(d.quote.by || d.quote.on) && (
          <footer>{[d.quote.by, shortDate(d.quote.on)].filter(Boolean).join(", ")}</footer>
        )}
      </blockquote>
    )}
    {d.missing.length > 0 && (
      <p className="ak-missing">
        <b>{d.missing[0]}</b> {d.missing.slice(1).join(" ")}
      </p>
    )}
  </>
);
export const KindLine = ({ d }: { d: Pick<Description, "mark" | "kind" | "key"> }) => (
  <>
    {d.mark} {d.kind}
    <code className="ak-key">{d.key}</code>
  </>
);
export const lineRef = (r: Line) => r.rec?.ref ?? r.ref;
export const lineMark = (r: Line) => r.mark ?? (r.rec && <ModelMark kind={r.rec.kind} />);

function PartItems({ part, node }: { part: Part; node: Ref }) {
  const shown = part.rows.slice(0, LIST_MAX);
  const more = part.rows.length - shown.length;
  return (
    <>
      <ul>
        {shown.map((r) => (
          <LeafItem key={r.id} mark={lineMark(r)} note={r.state ?? r.what} detail={r.detail}>
            {lineRef(r) ? <NodeLink node={lineRef(r) as ViewNodeRef}>{r.title}</NodeLink> : r.title}
          </LeafItem>
        ))}
      </ul>
      {more > 0 && (
        <p>
          <NodeLink node={node as ViewNodeRef}>and {more} more</NodeLink>
        </p>
      )}
    </>
  );
}

export function ModelLeaf({
  node,
  title,
  aside,
  facts = [],
  ask,
  keys = true,
  children,
}: {
  node: Ref;
  /** What the list calls it, shown while the record is read. */
  title: string;
  aside?: ReactNode;
  /** What this list knows of it, ahead of the record's own facts. */
  facts?: LeafFact[];
  /** The request this list offers, in place of the plain "Ask". */
  ask?: ReactNode;
  /** Off where another record on the page has the keys. */
  keys?: boolean;
  children?: ReactNode;
}) {
  const read = useModelRecord(node);
  const d = read.description;
  const kind = node.typeName ? kindOf(node.typeName) : "";
  return (
    <Leaf
      kind={
        d ? (
          <KindLine d={d} />
        ) : (
          <>
            <ModelMark kind={kind} /> {read.kind}
          </>
        )
      }
      aside={aside}
      title={d?.title ?? inWords(title)}
      sentence={d?.isSentence}
      status={read.missing ? undefined : read.status}
      what="this record"
      lead={d && <Says d={d} />}
      facts={[
        ...facts,
        ...(d?.facts ?? []),
        { label: "Link", value: isPositional(node) && `${POSITIONAL}.` },
      ]}
      actions={
        <>
          <LeafAction
            icon={<ArrowUpRight />}
            shortcut={keys ? "Enter" : undefined}
            node={node as ViewNodeRef}
          >
            Open
          </LeafAction>
          {!ask && (
            <TraceAction record={{ ref: node, path: refKey(node), title } as Root} keys={keys} />
          )}
          {ask ?? (
            <Ask
              text={`Using the ao-kb-rhizome skill, help me with "${d?.title ?? title}" (${node.notePath}): `}
              shortcut={keys ? "A" : null}
            />
          )}
        </>
      }
    >
      {children}
      {read.missing && (
        <Section title="In the model" empty="The model no longer has this record." />
      )}
      {d?.parts
        // The words it was said in are above, with who said them.
        .filter((p) => p.id !== "drawn")
        .map((p) => (
          <Section key={p.id} title={p.title} count={p.rows.length}>
            <PartItems part={p} node={node} />
          </Section>
        ))}
    </Leaf>
  );
}
