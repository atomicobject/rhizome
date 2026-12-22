// The list Trace and the branch reader offer when their address names nothing: the efforts and specs
// each can open, so neither is ever a dead end.
import { Ledger, Band, Empty, Row, sectionStatus, type LedgerProps } from "@rhizome/kit";
import { effortDate, liveEntry } from "./lib/model.mjs";
import type { Context, Effort, Spec } from "./data.tsx";
import { EffortLeaf, SpecLeaf } from "./leaves.tsx";
import { EffortMark, RECORD, SpecMark, day, kindLabel, useOpenRow } from "./parts.tsx";

export type PickBand = { title: string; efforts?: Effort[]; specs?: Spec[] };

export function PickList({
  ctx,
  head,
  bands,
  open,
  empty,
  ...ledger
}: {
  ctx: Context | null;
  head: string;
  bands: PickBand[];
  /** Where a record in the list opens: its trace, or its branch copy. */
  open: (path: string) => { href: string; onOpen: (options: { beside: boolean }) => unknown };
  empty: string;
} & Pick<LedgerProps, "label" | "what" | "partial"> & {
    query: Parameters<typeof sectionStatus>[0];
  }) {
  const { query, ...rest } = ledger;
  const shown = bands.filter((b) => (b.efforts?.length ?? 0) + (b.specs?.length ?? 0) > 0);
  const selection = useOpenRow({
    ids: shown.flatMap((b) => [...(b.efforts ?? []), ...(b.specs ?? [])].map((r) => r.path)),
    param: RECORD,
  });
  const effort = ctx?.effortsByPath.get(selection.selected ?? "");
  const spec = ctx?.portfolio.specs.find((s) => s.path === selection.selected);
  return (
    <Ledger
      {...rest}
      status={ctx ? undefined : sectionStatus(query)}
      columns={[
        { label: head },
        { label: "Kind", width: "120px", narrow: "hide" },
        { label: "Changed", width: "76px", align: "end" },
      ]}
      selection={selection}
      leaf={
        ctx &&
        (effort ? (
          <EffortLeaf ctx={ctx} effort={effort} />
        ) : (
          spec && <SpecLeaf ctx={ctx} spec={spec} />
        ))
      }
    >
      {ctx &&
        shown.flatMap((b) => [
          <Band
            key={b.title}
            title={b.title}
            count={(b.efforts?.length ?? 0) + (b.specs?.length ?? 0)}
          />,
          ...(b.efforts ?? []).map((e) => (
            <Row
              key={e.path}
              id={e.path}
              title={e.name}
              mark={<EffortMark position={ctx.positions.get(e.path)} />}
              {...open(e.path)}
            >
              Effort
              {day(liveEntry(e, ctx)?.ref.tipDate ?? effortDate(e, ctx).date)}
            </Row>
          )),
          ...(b.specs ?? []).map((s) => (
            <Row
              key={s.path}
              id={s.path}
              title={s.title}
              mark={<SpecMark spec={s} />}
              {...open(s.path)}
            >
              {`${kindLabel(s.kind)} spec`}
              {day(s.lastUpdated)}
            </Row>
          )),
        ])}
      {ctx && !shown.length && <Empty title="Nothing to choose from yet">{empty}</Empty>}
    </Ledger>
  );
}
