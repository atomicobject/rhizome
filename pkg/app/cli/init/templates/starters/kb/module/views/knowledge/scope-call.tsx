// One scope call beside any list of them: why it matters, its options, what it touches, and the
// requests that prepare or record the answer.
import { Leaf, LeafAction, LeafItem, Mark, Section } from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { ArrowUpRight } from "lucide-react";
import { REQUESTS } from "./lib/decision-requests.ts";
import type { ScopeCall } from "./lib/decisions.ts";
import { MoreTasks, Tasks } from "./asks.tsx";
import { listed } from "./model-record.tsx";
import { ClaimName, GateItem, callState } from "./names.tsx";
import type { Names } from "./names.tsx";

/** A scope call's options, the one the model suggests or the call chose named beside it. */
export const Options = ({ call }: { call: ScopeCall }) => (
  <ul>
    {call.options.map((o) => (
      <LeafItem
        key={o.id}
        note={
          o.id === call.decision
            ? "Chosen"
            : o.id === call.suggest
              ? "The model suggests"
              : undefined
        }
      >
        {o.t}
      </LeafItem>
    ))}
  </ul>
);

export function CallLeaf({ k, s }: { k: Names & { product: string }; s: ScopeCall }) {
  const tasks = [
    { label: "Prepare the ask", prompt: REQUESTS.scopeAsk(s, k.product) },
    { label: "Record the call", prompt: REQUESTS.scopeRecord(s, k.product) },
  ];
  return (
    <Leaf
      kind={
        <>
          <Mark kind="decision" fill={s.decision ? "done" : "ring"} label={callState(s)} /> Scope
          call <code className="ak-key">{s.id}</code>
        </>
      }
      aside={callState(s)}
      title={s.q}
      sentence
      lead={s.why}
      facts={[
        {
          label: "Decided",
          value: s.decision && (s.options.find((o) => o.id === s.decision)?.t ?? s.decision),
        },
        { label: "Today", value: s.note },
        { label: "In conflict", value: listed(s.conflicts) },
        {
          label: "Rests on",
          count: s.supportedBy.length,
          value: s.supportedBy.length > 0 && (
            <ul>
              {s.supportedBy.map((c) => (
                <LeafItem key={c}>
                  <ClaimName k={k} slug={c} />
                </LeafItem>
              ))}
            </ul>
          ),
        },
      ]}
      actions={
        <>
          {s.ref != null && (
            <LeafAction icon={<ArrowUpRight />} shortcut="Enter" node={s.ref as ViewNodeRef}>
              Open
            </LeafAction>
          )}
          <Tasks id={s.id} title={s.q} tasks={tasks} pick={!s.decision} />
        </>
      }
    >
      <Section
        title="Options"
        count={s.options.length || undefined}
        empty={s.options.length ? undefined : "None are recorded for this call."}
      >
        <Options call={s} />
      </Section>
      {s.touches.length > 0 && (
        <Section title="What it touches" count={s.touches.length}>
          <ul>
            {s.touches.map((g) => (
              <GateItem key={g} k={k} gate={g} />
            ))}
          </ul>
        </Section>
      )}
      {s.settles.length > 0 && (
        <Section title="Questions it settles" count={s.settles.length}>
          <ul>
            {s.settles.map((q) => (
              <LeafItem key={q}>
                <ClaimName k={k} slug={q} />
              </LeafItem>
            ))}
          </ul>
        </Section>
      )}
      <MoreTasks tasks={tasks} />
    </Leaf>
  );
}
