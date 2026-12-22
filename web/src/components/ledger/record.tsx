import { useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode } from "react";

import { Ledger, type LedgerProps } from "./Ledger";
import { isBlank, type LeafFact } from "./Leaf";
import { useLeafWidth } from "./leafWidth";
import { isNarrow } from "./ledgerKeys";

export type MastheadProps = {
  /** What the record is, in one quiet line: a type dot, its type, its id. */
  kind?: ReactNode;
  title: ReactNode;
  /** The title is a sentence, such as a question, not a note's name. */
  sentence?: boolean;
  /** The record's few facts, two to a line, on the leaf's left edge. `wide` gives one a whole line. */
  facts?: readonly (LeafFact & { wide?: boolean })[];
  /** Across the whole page, under the rest, such as an effort's stages. */
  figure?: ReactNode;
  /** The record's answer: the verdict in bold, then the fact that qualifies it. */
  children?: ReactNode;
};

/** The head of a record's page: what it is, its name, its answer, and its facts. */
export function Masthead({
  kind,
  title,
  sentence = false,
  facts = [],
  figure,
  children,
}: MastheadProps) {
  const width = useLeafWidth();
  const style: CSSProperties & Record<`--${string}`, string> = { "--leaf-width": `${width}px` };
  const shown = facts.filter((fact) => !isBlank(fact.value));

  return (
    <header className="rz-masthead" style={style}>
      <div className="rz-masthead-say">
        {kind && <div className="rz-masthead-kind">{kind}</div>}
        <h1 className="rz-masthead-title" data-sentence={sentence || undefined}>
          {title}
        </h1>
        {children}
      </div>
      {shown.length > 0 && (
        <dl className="rz-masthead-facts">
          {shown.map(({ label, value, wide }, index) => (
            <div key={index} data-wide={wide || undefined}>
              <dt>{label}</dt>
              <dd>{value}</dd>
            </div>
          ))}
        </dl>
      )}
      {figure && <div className="rz-masthead-figure">{figure}</div>}
    </header>
  );
}

/**
 * A record's page: its `Masthead` over a `Ledger` of its parts, with the open part on the leaf.
 * Where the leaf becomes a page of its own, the masthead scrolls away with the list.
 */
export function RecordLedger({
  masthead,
  answer,
  ...ledger
}: LedgerProps & { masthead: ReactNode }) {
  const root = useRef<HTMLDivElement>(null);
  const [narrow, setNarrow] = useState(false);

  useLayoutEffect(() => {
    const measure = () => setNarrow(isNarrow(root.current));

    measure();

    if (!root.current || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);

    observer.observe(root.current);

    return () => observer.disconnect();
  }, []);

  return (
    <div ref={root} className="rz-record">
      {!narrow && masthead}
      <Ledger
        {...ledger}
        answer={
          narrow ? (
            <>
              {masthead}
              {answer}
            </>
          ) : (
            answer
          )
        }
      />
    </div>
  );
}
