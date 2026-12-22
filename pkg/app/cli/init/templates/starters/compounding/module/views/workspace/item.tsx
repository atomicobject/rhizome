// One compounding recommendation as a page, named by the identity param
// `item`. The workspace opens it with Enter.
import { useState } from "react";
import { Empty, Ledger, openView, useViewHeader, useViewParams } from "@rhizome/kit";
import { ItemLeaf } from "./parts.tsx";

const toWorkspace = () => openView("compounding-workspace", { kind: "standalone" });

export default function CompoundingItem() {
  const { item } = useViewParams() as { item?: string };
  const [revision, setRevision] = useState<string>();
  const [removed, setRemoved] = useState(false);
  useViewHeader({
    actions: [
      { id: "list", label: "All recommendations", icon: "arrow-up-left", onSelect: toWorkspace },
    ],
  });

  if (!item || removed)
    return (
      <Ledger label="Recommendation" markWidth={0} columns={[{ label: "" }]}>
        <Empty title={removed ? "It is out of your review" : "No recommendation is named here"}>
          <button type="button" className="rz-text-button" onClick={toWorkspace}>
            {removed ? "Back to Compounding" : "Choose one in Compounding"}
          </button>
        </Empty>
      </Ledger>
    );

  return (
    <main className="rz-leaf-page h-dvh">
      <ItemLeaf
        key={item}
        page
        itemRef={item}
        revision={revision}
        onRead={setRevision}
        onRemoved={() => setRemoved(true)}
      />
    </main>
  );
}
