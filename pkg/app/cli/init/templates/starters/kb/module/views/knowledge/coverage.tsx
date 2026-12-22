// Curation's Invariant coverage tab (SPEC-0144): every rule against the surfaces it applies to,
// computed from the authored rules, components, transitions, checks and claims. A row shows where
// the rule holds at a glance; its leaf names what enforces it on each surface.
import { Fragment, useEffect } from "react";
import type { ReactNode } from "react";
import {
  Answer,
  Band,
  Empty,
  LeafItem,
  Ledger,
  Mark,
  Row,
  Section,
  sectionStatus,
  useLedgerSelection,
  useMarkReady,
} from "@rhizome/kit";
import { incompleteNote } from "./site/data.tsx";
import { plural, severity, surfaceLabel } from "./lib/labels.ts";
import type {
  InvariantCoverageResult,
  InvariantCoverageRow,
  InvariantCoverageStatus,
  NativeModelSnapshotResult,
} from "./lib/modeling.ts";
import { idOf } from "./lib/records.ts";
import { AddAll } from "./chat-action.tsx";
import { Gathered, PickAction, Tasks } from "./asks.tsx";
import { ModelLeaf, RecordName } from "./model-leaf.tsx";
import type { Named, Task } from "./model-record.tsx";

/** A column's name; what a behavior enforces comes from its transitions. */
const columnLabel = (surface: string) =>
  surface === "behavior" ? "Transitions" : surfaceLabel(surface);

function coverageRequest(row: InvariantCoverageRow): string {
  const ruleLabel =
    row.title && row.title !== row.ruleId ? `${row.ruleId} (${row.title})` : row.ruleId;
  const asks: string[] = [];
  if (row.violatingClaims.length > 0) {
    const claims = row.violatingClaims.map(idOf).filter(Boolean);
    asks.push(`resolve active violation(s) (${claims.join(", ")})`);
  }
  if (row.missingSurfaces.length > 0) {
    asks.push(`add active enforcement on missing surface(s): ${row.missingSurfaces.join(", ")}`);
  } else if (row.coverageStatus === "planned_only") {
    asks.push("promote planned enforcement to active production enforcement");
  } else if (row.coverageStatus === "uncovered") {
    asks.push("add enforcement for this rule");
  }
  if (row.unverifiedByChecks) {
    asks.push("add a passing verification check");
  }
  const summary = asks.length > 0 ? asks.join(" and ") : "close the coverage gap";
  return `Using the kb skill (references/challenge.md), resolve the invariant coverage gap for rule ${ruleLabel}: propose how to ${summary}, citing the exact model/ records. Write nothing until I confirm.`;
}
const taskOf = (row: InvariantCoverageRow): Task | undefined =>
  row.coverageStatus === "covered"
    ? undefined
    : { label: "Add coverage", prompt: coverageRequest(row) };

/** How a rule stands on one surface, and what makes it so. */
function standing(row: InvariantCoverageRow, surface: string) {
  const cell = row.surfaces[surface];
  const find = (ids: string[] | undefined, records: Named[]) =>
    (ids ?? []).flatMap((id) => records.filter((r) => idOf(r) === id));
  if (cell?.covered) {
    const direct = [
      ...(surface === "behavior" ? [] : find(cell.componentIds, row.enforcingComponents)),
      ...find(cell.transitionIds, row.enforcingTransitions),
    ];
    return {
      state: "covered" as const,
      by: direct.length ? direct : find(cell.claimIds, row.enforcingClaims),
    };
  }
  if (cell?.plannedComponentIds?.length)
    return {
      state: "planned" as const,
      by: find(cell.plannedComponentIds, [...row.enforcingComponents, ...row.plannedEnforcers]),
    };
  return {
    state: row.requiredSurfaces.includes(surface) ? ("missing" as const) : undefined,
    by: [],
  };
}
const STATE = {
  covered: { fill: "solid", word: "Enforced", color: undefined },
  planned: { fill: "dashed", word: "Planned", color: undefined },
  missing: { fill: "ring", word: "Missing", color: "var(--accent-ink)" },
} as const;
const StateMark = ({ state, on }: { state?: keyof typeof STATE; on: string }) =>
  state ? (
    <span title={`${STATE[state].word} on ${on}`}>
      <Mark
        kind="outcome"
        fill={STATE[state].fill}
        color={STATE[state].color}
        label={`${STATE[state].word} on ${on}`}
      />
    </span>
  ) : (
    <span className="sr-only">Does not apply to {on}</span>
  );

const BANDS: [InvariantCoverageStatus, string][] = [
  ["violated", "Broken by a claim"],
  ["uncovered", "Enforced nowhere"],
  ["partial", "Missing somewhere"],
  ["planned_only", "Only planned"],
  ["covered", "Enforced everywhere it applies"],
];

function CoverageLeaf({
  row,
  surfaces,
  native,
}: {
  row: InvariantCoverageRow;
  surfaces: string[];
  native: NativeModelSnapshotResult;
}) {
  const task = taskOf(row);
  const applies = surfaces.filter((s) => standing(row, s).state);
  return (
    <ModelLeaf
      snap={native}
      record={row.rule}
      without={["enforced-by"]}
      facts={[
        {
          label: "Broken by",
          count: row.violatingClaims.length,
          value: row.violatingClaims.length > 0 && (
            <ul>
              {row.violatingClaims.map((c) => (
                <LeafItem key={idOf(c)}>
                  <RecordName record={c} />
                </LeafItem>
              ))}
            </ul>
          ),
        },
      ]}
      ask={task && <Tasks id={`coverage:${row.ruleId}`} title={row.title} tasks={[task]} pick />}
    >
      <Section title="Where it holds" count={applies.length}>
        {!row.rule.appliesToSurfaceKinds?.length && (
          <p className="ak-note">Surfaces not declared, so all are assumed.</p>
        )}
        <ul>
          {applies.map((surface) => {
            const { state, by } = standing(row, surface);
            return (
              <LeafItem
                key={surface}
                mark={<StateMark state={state} on={columnLabel(surface)} />}
                note={STATE[state!].word}
                detail={by.map((r, i) => (
                  <Fragment key={idOf(r)}>
                    {i > 0 && ", "}
                    <RecordName record={r} />
                  </Fragment>
                ))}
              >
                {columnLabel(surface)}
              </LeafItem>
            );
          })}
        </ul>
      </Section>
    </ModelLeaf>
  );
}

export function CoverageTab({
  coverage,
  native,
}: {
  coverage: InvariantCoverageResult;
  native: NativeModelSnapshotResult;
}) {
  const markReady = useMarkReady();
  useEffect(() => {
    if (!coverage.loading) markReady();
  }, [coverage.loading, markReady]);
  const rows = coverage.data?.rows ?? [];
  // Only surfaces some rule applies to, or that something enforces, get a column.
  const surfaces = (coverage.data?.surfaces ?? []).filter((s) =>
    rows.some((r) => standing(r, s).state),
  );
  const bands = BANDS.map(([status, title]) => ({
    status,
    title,
    rows: rows.filter((r) => r.coverageStatus === status),
  })).filter((b) => b.rows.length);
  const selection = useLedgerSelection({
    ids: bands.flatMap((b) => b.rows.map((r) => r.ruleId)),
    param: "item",
  });
  const open = rows.find((r) => r.ruleId === selection.selected);
  const whole = rows.filter((r) => r.coverageStatus === "covered").length;
  const unchecked = rows.filter((r) => r.unverifiedByChecks).length;
  const item = (row: InvariantCoverageRow) => {
    const task = taskOf(row);
    return (
      task && {
        id: `coverage:${row.ruleId}`,
        title: row.title || row.ruleId,
        task: task.label,
        prompt: task.prompt,
      }
    );
  };
  /** The state in words, for the end of the row and for a phone. */
  const word = (row: InvariantCoverageRow): ReactNode => {
    if (row.violatingClaims.length) return "Broken";
    const missing = row.missingSurfaces.length;
    if (missing) return `${missing} missing`;
    return row.coverageStatus === "planned_only" ? "Planned" : row.unverifiedByChecks && "No check";
  };
  return (
    <Ledger
      label="Invariant coverage"
      what="invariant coverage"
      status={sectionStatus(coverage.query)}
      partial={coverage.truncated ? incompleteNote(coverage) : undefined}
      selection={selection}
      columns={[
        { label: "Rule" },
        ...surfaces.map((s) => ({
          label: columnLabel(s),
          // Each row lays its own columns out, so a width comes from the name and not from the row.
          width: `${Math.max(44, Math.round(columnLabel(s).length * 8 + 4))}px`,
          narrow: "hide" as const,
        })),
        { label: "To do", width: "72px", align: "end" as const },
      ]}
      answer={
        rows.length > 0 && (
          <Answer
            verdict={`${whole} of ${plural(rows.length, "rule")} ${whole === 1 ? "is" : "are"} enforced everywhere ${rows.length === 1 ? "it applies" : "they apply"}.`}
            action={<AddAll items={rows.flatMap((r) => item(r) ?? [])} />}
          >
            {unchecked > 0 &&
              `${plural(unchecked, "rule")} ${unchecked === 1 ? "has" : "have"} no passing check.`}
          </Answer>
        )
      }
      foot={
        rows.length > 0 && (
          <span className="ak-cover-key">
            {(Object.keys(STATE) as (keyof typeof STATE)[]).map((s) => (
              <span key={s}>
                <Mark kind="outcome" fill={STATE[s].fill} color={STATE[s].color} label="" />{" "}
                {STATE[s].word}
              </span>
            ))}
          </span>
        )
      }
      leaf={
        open && <CoverageLeaf key={open.ruleId} row={open} surfaces={surfaces} native={native} />
      }
    >
      {bands.map((b) => (
        <Fragment key={b.status}>
          <Band title={b.title} count={b.rows.length} />
          {b.rows.map((row) => {
            const pick = item(row);
            return (
              <Row
                key={row.ruleId}
                id={row.ruleId}
                wrap
                title={
                  <>
                    {row.title || row.ruleId} <Gathered id={`coverage:${row.ruleId}`} />
                  </>
                }
                detail={[
                  row.severity && severity(row.severity).word,
                  row.unverifiedByChecks && row.missingSurfaces.length > 0 && "No passing check",
                ]
                  .filter(Boolean)
                  .join(", ")}
                actions={pick && <PickAction item={pick} />}
              >
                {[
                  ...surfaces.map((s) => (
                    <StateMark key={s} state={standing(row, s).state} on={columnLabel(s)} />
                  )),
                  word(row) || null,
                ]}
              </Row>
            );
          })}
        </Fragment>
      ))}
      {coverage.data && !rows.length && (
        <Empty title="No rules are modelled yet">
          Once the model has rules, each is listed here with the surfaces it holds on and the ones
          it is missing from.
        </Empty>
      )}
    </Ledger>
  );
}
