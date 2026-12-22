// System: how the product is put together, from the model under model/. Workflows come first, then
// the components by where each runs, the data, the behaviors and the rules, with the open record
// beside them.
import { Fragment, useEffect } from "react";
import type { ReactNode } from "react";
import {
  Answer,
  Ask,
  Band,
  Empty,
  Ledger,
  Row,
  sectionStatus,
  useLedgerSelection,
  useMarkReady,
  usePageNavigation,
  useViewParams,
} from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { plural, surfaceLabel, words } from "./lib/labels.ts";
import { useNativeModelSnapshot } from "./lib/modeling.ts";
import type { KbItemRow, NativeModelSnapshotResult } from "./lib/modeling.ts";
import {
  idOf,
  nameOf,
  openRisksFor,
  ruleGaps,
  rulesWithFailingCheck,
  stepsHandledBy,
  workflowScope,
  workflowsOf,
} from "./lib/records.ts";
import { ChatTray } from "./chat-action.tsx";
import { ModelLeaf } from "./model-leaf.tsx";
import { RecordMark, listed, stateOf } from "./model-record.tsx";
import type { Named } from "./model-record.tsx";
import { NoMatch } from "./parts.tsx";
import { PageLink } from "./leaves.tsx";
import { ProductPick } from "./products.tsx";
import { Count, Find, SheetPage, Tools } from "./sheet.tsx";
import { incompleteNote } from "./site/data.tsx";

/** Surfaces outside the product (mail, spreadsheets, manual work) share one group. */
const OUTSIDE = new Set(["email", "manual", "spreadsheet", "external", "saas", "desktop"]);
const surfaceOf = (surface: string) =>
  OUTSIDE.has(surface) ? "Outside tools" : surfaceLabel(surface);
const upper = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
const low = (v: string | null | undefined) => (v ?? "").trim().toLowerCase();
/** Where a part stands, unless it is what every part is: running today. */
const standing = (item: KbItemRow) =>
  [
    low(item.mode).replace("_", "-") === "as-is" ? "" : item.mode,
    low(item.status) === "active" ? "" : item.status,
  ]
    .filter(Boolean)
    .map((v) => words(v))
    .join(", ");

type Line = {
  record: Named;
  detail?: ReactNode;
  steps?: number;
  risks?: number;
  state?: ReactNode;
};
type Group = { title: string; lines: Line[]; under?: string };

/** The model's parts, in the order they are listed. */
function groupsOf(native: NativeModelSnapshotResult): Group[] {
  const part = (item: KbItemRow, over: Partial<Line> = {}): Line => ({
    record: item,
    detail: item.summary,
    state: standing(item),
    risks: openRisksFor(native, idOf(item)).length,
    ...over,
  });
  const surfaces = new Map<string, Line[]>();
  for (const c of native.systemMap?.components ?? []) {
    const surface = surfaceOf(c.surfaceKind || "unassigned");
    const steps = stepsHandledBy(native, c.id).reduce((n, g) => n + g.steps.length, 0);
    surfaces.set(surface, [...(surfaces.get(surface) ?? []), part(c.item, { steps })]);
  }
  return [
    {
      title: "Workflows",
      lines: workflowsOf(native).map((wf) =>
        part(wf.item, {
          steps: wf.steps.length,
          risks: openRisksFor(native, workflowScope(wf)).length,
        }),
      ),
    },
    ...[...surfaces]
      .sort(([a, x], [b, y]) => y.length - x.length || a.localeCompare(b))
      .map(([title, lines]) => ({ title, lines, under: "Components" })),
    {
      title: "Data",
      lines: (native.logicalDataModel?.entities ?? []).flatMap((e) =>
        e.record ? [{ record: e.record as Named, detail: (e.record as KbItemRow).summary }] : [],
      ),
    },
    { title: "Behaviors", lines: (native.behaviors?.behaviors ?? []).map((b) => part(b.item)) },
    {
      title: "Rules",
      lines: native.rules.map((rule) => ({ record: rule, state: stateOf(native, rule) })),
    },
  ].filter((g) => g.lines.length);
}

const EMPTY = (
  <Empty title="No system is modelled yet">
    <p>
      Workflows, the components that carry them out, the data they keep and the rules they follow
      are listed here once an agent has modelled them.
    </p>
    <Ask
      text="Using the kb skill (references/model.md), model this system from what the knowledge base already says: its main workflows, the components that carry them out, the data they keep and the rules they follow. Show me the plan before writing anything."
      label="Model the system"
      shortcut={null}
    />
  </Empty>
);

export default function System() {
  const params = useViewParams();
  const { setViewParams } = usePageNavigation();
  const product = typeof params.product === "string" ? params.product : "";
  const find = typeof params.find === "string" ? params.find.trim().toLowerCase() : "";
  const native = useNativeModelSnapshot(product ? { selectedProduct: product } : undefined);
  const markReady = useMarkReady();
  useEffect(() => {
    if (!native.loading) markReady();
  }, [native.loading, markReady]);

  const all = groupsOf(native);
  const groups = all
    .map((g) => ({
      ...g,
      lines: g.lines.filter((l) =>
        `${nameOf(l.record)} ${idOf(l.record)}`.toLowerCase().includes(find),
      ),
    }))
    .filter((g) => g.lines.length);
  const lines = groups.flatMap((g) => g.lines);
  const selection = useLedgerSelection({ ids: lines.map((l) => idOf(l.record)), param: "record" });
  const open = lines.find((l) => idOf(l.record) === selection.selected);

  // An authored summary on the system's root record, when the model has one.
  const root = native.items.find(
    (i) => ["system", "product"].includes(low(i.kind)) && i.summary?.trim(),
  );
  const failing = rulesWithFailingCheck(native).length;
  const troubled = new Set(
    [...rulesWithFailingCheck(native), ...ruleGaps(native).map((g) => g.rule)].map(idOf),
  ).size;
  const have = (n: number) => (n === 1 ? "has" : "have");
  const trouble = [
    failing && `${plural(failing, "rule")} ${have(failing)} a failing check`,
    troubled > failing &&
      `${failing ? `${troubled - failing} more` : plural(troubled, "rule")} ${have(troubled - failing)} a gap`,
  ].filter((part) => typeof part === "string");
  const components = all.filter((g) => g.under).flatMap((g) => g.lines);
  const modelled = [
    workflowsOf(native).length && plural(workflowsOf(native).length, "workflow"),
    components.length && plural(components.length, "component"),
    native.rules.length && plural(native.rules.length, "rule"),
  ].filter((part) => typeof part === "string");
  const stands = lines.some((l) => l.state);

  return (
    <SheetPage
      title="System"
      about="How the product is put together: workflows, components, data and rules."
    >
      <Ledger
        label="Parts of the system"
        what="the system model"
        status={sectionStatus(native.query)}
        partial={native.truncated ? incompleteNote(native) : undefined}
        selection={selection}
        columns={[
          { label: "Part" },
          ...(stands ? [{ label: "How it stands", width: "minmax(96px, 0.3fr)" }] : []),
          { label: "Steps", width: "46px", align: "end", narrow: "hide" },
          { label: "Open risks", width: "72px", align: "end" },
        ]}
        answer={
          <>
            {all.length > 0 && !find && (
              <Answer
                verdict={root?.summary ?? `${upper(listed(trouble) || "every rule holds up")}.`}
                action={
                  troubled > 0 && (
                    <PageLink view="kb.review" params={{ tab: "coverage" }}>
                      {root ? `Look at ${plural(troubled, "rule")}` : "See the rules"}
                    </PageLink>
                  )
                }
              >
                {listed(modelled)} {lines.length === 1 ? "is" : "are"} modelled.
              </Answer>
            )}
            {all.length > 0 && (
              <Tools>
                <Find
                  value={find}
                  placeholder="Find a part of the system"
                  onChange={(v) => setViewParams({ find: v || null })}
                />
                <ProductPick
                  products={[]}
                  value={product}
                  onChange={(value) => setViewParams({ product: value })}
                />
                {find && <Count n={lines.length} one="part" />}
              </Tools>
            )}
          </>
        }
        leaf={open && <ModelLeaf snap={native} record={open.record} />}
      >
        {groups.map((g, i) => (
          <Fragment key={g.title}>
            {g.under && g.under !== groups[i - 1]?.under && (
              <Band
                title={g.under}
                count={groups
                  .filter((o) => o.under === g.under)
                  .reduce((n, o) => n + o.lines.length, 0)}
              />
            )}
            <Band title={g.title} count={g.lines.length} depth={g.under ? 1 : 0} />
            {g.lines.map((l) => (
              <Row
                key={idOf(l.record)}
                id={idOf(l.record)}
                node={l.record.ref?.kind ? (l.record.ref as ViewNodeRef) : undefined}
                mark={<RecordMark snap={native} record={l.record} />}
                title={nameOf(l.record)}
                detail={l.detail}
              >
                {[...(stands ? [l.state || null] : []), l.steps || null, l.risks || null]}
              </Row>
            ))}
          </Fragment>
        ))}
        {!native.loading &&
          !native.query.error &&
          !lines.length &&
          (all.length ? <NoMatch what="parts" /> : EMPTY)}
      </Ledger>
      <ChatTray />
    </SheetPage>
  );
}
