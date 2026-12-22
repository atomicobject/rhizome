// Definition & delivery's Deliverables tab: what each phase expects to be written, what exists,
// and the request that writes a missing one or brings a written one back in step.
import { Fragment, useMemo } from "react";
import {
  Answer,
  Band,
  Empty,
  Flag,
  Leaf,
  Ledger,
  Mark,
  Row,
  useLedgerSelection,
} from "@rhizome/kit";
import { inProduct } from "./lib/decisions.ts";
import { REQUESTS, deliverables, phaseLabel } from "./lib/delivery.ts";
import type { Deliverable } from "./lib/delivery.ts";
import { capital, plural, sentence } from "./lib/labels.ts";
import { Gathered, PickAction, Tasks } from "./asks.tsx";
import { AddAll } from "./chat-action.tsx";
import type { ChatItem } from "./chat-action.tsx";
import type { K } from "./delivery-parts.tsx";
import { ArtifactLeaf } from "./leaves.tsx";
import { DateValue } from "./parts.tsx";
import { Tools } from "./sheet.tsx";

const DONE = /^(final|approved|complete|published|validated)/i;
const stateOf = (r: Deliverable) =>
  r.state === "unknown"
    ? "Not verified"
    : r.state === "missing"
      ? "Not started"
      : r.state === "placeholder"
        ? "Placeholder"
        : sentence(r.artifact?.status) || "Written";
const StateMark = ({ r }: { r: Deliverable }) => (
  <Mark
    kind="outcome"
    fill={
      r.state !== "present"
        ? r.state === "placeholder"
          ? "dashed"
          : "ring"
        : DONE.test(r.artifact?.status ?? "")
          ? "done"
          : "half"
    }
    label={stateOf(r)}
  />
);

export function DeliverablesTab({ k }: { k: K }) {
  const { d, product } = k;
  // One name can be expected of two products, or in two phases, and each is its own request.
  const idOf = (r: Deliverable, phase: string) =>
    r.artifact?.path ?? [product, phase, r.name].join(":");
  const groups = useMemo(
    () =>
      deliverables(
        d.expected ?? [],
        d.arts.filter((a) => inProduct(a.products, product)),
        d.state?.lastIngestion,
        d.artifactsComplete,
      ).filter((g) => g.rows.length),
    [d, product],
  );
  const rows = groups.flatMap((g) => g.rows.map((r) => ({ r, phase: g.phase })));
  const selection = useLedgerSelection({
    ids: rows.map(({ r, phase }) => idOf(r, phase)),
    param: "item",
  });
  const selected = rows.find(({ r, phase }) => idOf(r, phase) === selection.selected);
  const count = (state: Deliverable["state"]) => rows.filter(({ r }) => r.state === state).length;
  const written = count("present");
  // The one request a row offers, if any: write what is missing, or bring a written one in step.
  const task = (r: Deliverable, phase: string): ChatItem | undefined => {
    if (r.state === "missing" || r.state === "placeholder")
      return {
        id: idOf(r, phase),
        title: r.label,
        task: "Write it",
        prompt: REQUESTS.generate(r, phase, product),
      };
    if (r.state === "present" && r.sync !== "current")
      return {
        id: idOf(r, phase),
        title: r.label,
        task: "Bring it in step",
        prompt: REQUESTS.syncArtifact(r),
      };
  };
  const stale = rows.filter(({ r }) => r.sync === "stale").length;
  // A column that says the same thing on every row says nothing.
  const syncs = new Set(
    rows.flatMap(({ r }) => (r.artifact ? [`${r.sync} ${r.artifact.graphSyncedAt ?? ""}`] : [])),
  );
  const showSync = syncs.size > 1;
  const syncCell = (r: Deliverable) => {
    if (!r.artifact) return null;
    if (r.sync === "never") return <span className="ak-none">Never</span>;
    const date = <DateValue value={r.artifact.graphSyncedAt} short />;
    // Flagged only while it singles rows out.
    return r.sync === "stale" && stale * 2 <= written ? (
      <Flag tone="warning" label="Sources were added after it was last brought in step">
        {date}
      </Flag>
    ) : (
      date
    );
  };
  const left = [
    count("placeholder") &&
      `${count("placeholder")} ${count("placeholder") === 1 ? "is" : "are"} still a placeholder`,
    count("missing") && `${count("missing")} ${count("missing") === 1 ? "is" : "are"} not started`,
    count("unknown") && `${count("unknown")} could not be verified`,
  ].filter(Boolean);
  return (
    <Ledger
      label="Deliverables"
      what="deliverables"
      partial={k.partial}
      selection={selection}
      columns={[
        { label: "Deliverable" },
        { label: "State", width: "112px" },
        ...(showSync
          ? [{ label: "In step", width: "92px", align: "end" as const, narrow: "hide" as const }]
          : []),
      ]}
      answer={
        <>
          {rows.length > 0 && (
            <Answer
              mark={
                <Mark
                  kind="outcome"
                  fill={written === rows.length ? "done" : written ? "half" : "ring"}
                  label="Deliverables"
                />
              }
              verdict={`${written} of ${plural(rows.length, "deliverable")} ${written === 1 ? "is" : "are"} written.`}
              after={
                [
                  left.length > 0 && `${capital(left.join(", "))}.`,
                  stale > 0 &&
                    `${stale} written ${stale === 1 ? "one predates" : "ones predate"} the latest sources.`,
                ]
                  .filter(Boolean)
                  .join(" ") || undefined
              }
              action={<AddAll items={rows.flatMap(({ r, phase }) => task(r, phase) ?? [])} />}
            />
          )}
          {k.products && <Tools>{k.products}</Tools>}
        </>
      }
      leaf={
        selected && (
          <DeliverableLeaf
            key={idOf(selected.r, selected.phase)}
            k={k}
            r={selected.r}
            phase={selected.phase}
            task={task(selected.r, selected.phase)}
          />
        )
      }
    >
      {groups.map((g) => (
        <Fragment key={g.phase}>
          <Band
            title={phaseLabel(g.phase)}
            count={`${g.rows.filter((r) => r.state === "present").length} of ${g.rows.length}`}
          />
          {g.rows.map((r) => {
            const item = task(r, g.phase);
            return (
              <Row
                key={idOf(r, g.phase)}
                id={idOf(r, g.phase)}
                node={r.artifact?.ref as never}
                mark={<StateMark r={r} />}
                title={
                  <>
                    {r.label} <Gathered id={idOf(r, g.phase)} />
                  </>
                }
                detail={
                  r.state === "placeholder" && r.artifact!.claimRefs > 0
                    ? `Cites ${plural(r.artifact!.claimRefs, "claim")}, but is still marked a placeholder`
                    : !r.expected && d.expected
                      ? "Not on the list of expected deliverables"
                      : undefined
                }
                actions={item && <PickAction item={item} />}
              >
                {[stateOf(r), ...(showSync ? [syncCell(r)] : [])]}
              </Row>
            );
          })}
        </Fragment>
      ))}
      {!rows.length && (
        <Empty
          title={product ? "No deliverable is recorded for this product" : "No deliverables yet"}
        >
          What each phase expects shows here once .kb/config/expected-artifacts.yaml lists it,
          beside the artifacts that exist.
        </Empty>
      )}
    </Ledger>
  );
}

function DeliverableLeaf({
  k,
  r,
  phase,
  task,
}: {
  k: K;
  r: Deliverable;
  phase: string;
  task?: ChatItem;
}) {
  const facts = [
    { label: "State", value: stateOf(r) },
    { label: "Phase", value: phaseLabel(phase) },
    {
      label: "In step",
      value:
        r.sync === "never" ? (
          "Never brought in step with the claims"
        ) : r.artifact ? (
          <>
            <DateValue value={r.artifact.graphSyncedAt} />
            {r.sync === "stale" && (
              <>
                , before sources were added <DateValue value={k.d.state?.lastIngestion} />
              </>
            )}
          </>
        ) : undefined,
    },
  ];
  const ask = task && (
    <Tasks
      id={task.id}
      title={task.title}
      tasks={[{ label: task.task, prompt: task.prompt }]}
      pick
    />
  );
  const artifact = r.artifact && k.site.byPath.get(r.artifact.path);
  if (artifact) return <ArtifactLeaf artifact={artifact} site={k.site} facts={facts} ask={ask} />;
  return (
    <Leaf
      kind={
        <>
          <StateMark r={r} /> Deliverable <code className="ak-key">{r.name}</code>
        </>
      }
      title={r.label}
      lead={
        r.state === "unknown"
          ? "Not every artifact could be read, so this may already be written."
          : `${phaseLabel(phase)} expects it, and no artifact has been written for it.`
      }
      facts={facts.slice(1)}
      actions={ask}
    />
  );
}
