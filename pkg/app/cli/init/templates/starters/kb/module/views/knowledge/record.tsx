// The default page for every native model record (KbItem, KbClaim, KbRule, KbCheck, KbAttribute,
// KbTransition). Finds the record in the model snapshot by the page's node id and renders the body
// for its kind; a step opens its workflow with the step highlighted.
import { useEffect, useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import { RecordPage, readNodes, sectionStatus, useMarkReady, useViewContext } from "@rhizome/kit";
import { useNativeModelSnapshot } from "./lib/modeling.ts";
import type { KbItemRow, NodeRef } from "./lib/modeling.ts";
import { findRecord, ids, idOf, stepById, workflowsOf } from "./lib/records.ts";
import type { FoundRecord, Snapshot } from "./lib/records.ts";
import type { Field } from "./record-ui.tsx";
import { WorkflowRecord } from "./record-workflow.tsx";
import { ComponentRecord } from "./record-component.tsx";
import { RuleRecord } from "./record-rule.tsx";
import { ClaimRecord } from "./record-claim.tsx";
import { FollowUpRecord } from "./record-follow-up.tsx";
import { GenericRecord } from "./record-generic.tsx";
import "./knowledge.css";

/** The record's authored fields, for "All fields" and values the snapshot does not read. */
function useFields(ref: NodeRef | null | undefined) {
  const key = ref?.notePath && ref.fragment ? `${ref.notePath}#${ref.fragment}` : undefined;
  return useQuery({
    queryKey: ["kb", "record-fields", key],
    enabled: !!key && !!ref?.typeName,
    queryFn: async () => {
      const read = await readNodes<{ workspace?: { fields?: Field[] } }>(
        [key!],
        `... on ${ref!.typeName} { workspace { fields { name values } } }`,
      );
      return read.nodes[0]?.workspace?.fields ?? [];
    },
  });
}

const isComponentLike = (s: Snapshot, i: KbItemRow) =>
  i.kind === "component" ||
  ids(i.enforcesIds).length > 0 ||
  ids(i.dependsOnIds).length > 0 ||
  workflowsOf(s).some((w) => w.steps.some((st) => st.handledByIds.includes(idOf(i))));

function Body({ snap, found }: { snap: Snapshot; found: FoundRecord }) {
  const step = found.type === "item" && found.row.kind === "step" ? stepById(snap, idOf(found.row)) : undefined;
  const workflow =
    found.type === "item" && found.row.kind === "workflow"
      ? workflowsOf(snap).find((w) => w.id === idOf(found.row))
      : step?.workflow;
  const fields = useFields(workflow ? workflow.item.ref : found.row.ref).data;
  if (workflow) return <WorkflowRecord snap={snap} wf={workflow} fields={fields} linkedStepId={step?.step.id} />;
  switch (found.type) {
    case "rule":
      return <RuleRecord snap={snap} found={found} fields={fields} />;
    case "claim":
      if (found.row.kind === "follow-up") return <FollowUpRecord snap={snap} found={found} />;
      return <ClaimRecord snap={snap} found={found} fields={fields} />;
    case "item":
      if (found.row.kind !== "step" && isComponentLike(snap, found.row))
        return <ComponentRecord snap={snap} found={found} fields={fields} />;
  }
  return <GenericRecord snap={snap} found={found} fields={fields} />;
}

export default function RecordView() {
  const context = useViewContext();
  const nodeId = context.kind === "node" ? (context.ref.nodeId ?? undefined) : undefined;
  const snap = useNativeModelSnapshot();
  const markReady = useMarkReady();
  const found = useMemo(() => findRecord(snap, nodeId), [snap, nodeId]);
  useEffect(() => {
    if (!snap.loading) markReady();
  }, [snap.loading, markReady]);
  if (found) return <Body snap={snap} found={found} />;
  return (
    <main className="ak-page">
      <RecordPage title={context.kind === "node" ? context.type : "Record"} status={sectionStatus(snap.query)} what="the model">
        {() => <p>This record is not in the model snapshot{snap.truncated ? ", which was cut off before reading every record" : ""}.</p>}
      </RecordPage>
    </main>
  );
}
