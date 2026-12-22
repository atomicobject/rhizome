// Approved knowledge to check again: its files changed, or it has gone old.
import {
  Ask,
  Leaf,
  LeafAction,
  Mark,
  Row,
  citeTarget,
  sectionStatus,
  useGraphQL,
} from "@rhizome/kit";
import { ArrowUpRight, RefreshCw } from "lucide-react";
import { NoteSections, Prose, codes, sentences, shortDay } from "./parts.tsx";

export type Stale = {
  path: string;
  kind?: string;
  statement: string;
  reasons: string[];
  verifiedOn?: string;
  matched?: string[];
};

export const staleId = (stale: Stale) => `verify:${stale.path}`;

const capital = (text: string) => text.charAt(0).toUpperCase() + text.slice(1);
const nodeOf = (stale: Stale) => ({ notePath: stale.path, kind: "note" });
const cite = (stale: Stale) =>
  citeTarget({ label: sentences(stale.statement)[0], inspection: { primary: nodeOf(stale) } });

export function StaleRow({ stale }: { stale: Stale }) {
  return (
    <Row
      id={staleId(stale)}
      {...cite(stale)}
      mark={<Mark fill="dashed" label="To verify again" />}
      title={<Prose>{sentences(stale.statement)[0]}</Prose>}
      detail={capital(stale.reasons.join("; "))}
    />
  );
}

const NOTE = `query StaleNote($ref: String!) { node(ref: $ref) { ... on Note { content } } }`;

export function StaleLeaf({ stale }: { stale: Stale }) {
  const query = useGraphQL<{ node: { content?: string } | null }>(NOTE, { ref: stale.path });
  const content = query.data?.node?.content;
  const [title, lead] = sentences(stale.statement);
  return (
    <Leaf
      {...cite(stale)}
      kind={stale.path.includes("/agent-findings/") ? "Guard rule" : "Context shard"}
      aside={stale.verifiedOn && `Verified ${shortDay(stale.verifiedOn)}`}
      title={<Prose>{title}</Prose>}
      sentence
      lead={lead && <Prose>{lead}</Prose>}
      what="its note"
      status={sectionStatus(query)}
      facts={[
        {
          label: "Why now",
          value: stale.reasons.map((reason) => <div key={reason}>{capital(reason)}.</div>),
        },
        { label: "Applies to", value: codes(stale.matched) },
      ]}
      actions={
        <>
          <Ask
            mode="send"
            end={false}
            icon={<RefreshCw />}
            label="Verify again"
            shortcut="Y"
            text={`Use the compounding skill to verify \`${stale.path}\` again. It needs attention: ${stale.reasons.join("; ")}. Tell me what you find before you renew, revise, or retire it.`}
          />
          <LeafAction icon={<ArrowUpRight />} shortcut="Enter" node={nodeOf(stale)}>
            Open
          </LeafAction>
        </>
      }
    >
      {content && <NoteSections note={content} />}
    </Leaf>
  );
}
