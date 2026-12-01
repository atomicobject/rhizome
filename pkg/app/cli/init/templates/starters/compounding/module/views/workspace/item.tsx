// One compounding recommendation, named by the identity param `item`, with
// its quick actions. Health links here.
import { useRef, useState } from "react";
import {
  SendToChatButton,
  openView,
  useActionCommand,
  useActionQuery,
  useViewParams,
} from "@rhizome/kit";
import { Button } from "@rhizome/ui";
import {
  ItemDetail,
  RESPONSE_LABEL,
  RemoveControl,
  type Recommendation,
} from "./parts.tsx";

export default function CompoundingItem() {
  const { item } = useViewParams() as { item?: string };
  if (!item)
    return <p className="p-4 text-faint">Open a recommendation from the compounding workspace.</p>;
  return <Item itemRef={item} />;
}

function Item({ itemRef }: { itemRef: string }) {
  const query = useActionQuery("compounding/item", { ref: itemRef });
  const promptCommand = useActionCommand("compounding/prompt");
  const [removed, setRemoved] = useState(false);
  const x = query.data as (Recommendation & { current?: boolean }) | undefined;
  // The revision first shown; a poll that brings a redraft is refused at copy and remove time.
  const shown = useRef<string>();
  if (!shown.current && x?.revision) shown.current = x.revision;
  const toWorkspace = () =>
    openView(
      "compounding-workspace",
      { kind: "standalone" },
      { tab: "recommendations", item: itemRef },
    );

  const buildPrompt = async () => {
    const { prompt } = (await promptCommand.mutateAsync({
      items: [shown.current ? `${itemRef}@${shown.current}` : itemRef],
    })) as { prompt: string };
    return prompt;
  };

  return (
    <main className="px-5 py-3 text-base">
      <div className="mb-2 flex items-baseline gap-2">
        <h1 className="min-w-0 flex-1 truncate text-xl font-bold">{x?.title ?? itemRef}</h1>
        {x ? (
          <span className="shrink-0 text-sm text-muted-foreground">
            {RESPONSE_LABEL[x.response ?? "none"]} {x.kind}
          </span>
        ) : null}
      </div>
      {removed ? (
        <p className="text-sm text-muted-foreground" role="status">
          Removed from your review.{" "}
          <button className="text-link" onClick={toWorkspace}>
            Back to the workspace
          </button>
        </p>
      ) : (
        <>
          <div className="mb-2 flex flex-wrap items-center gap-1">
            <SendToChatButton
              variant="primary"
              size="sm"
              disabled={!x?.current}
              text={buildPrompt}
            />
            <Button size="sm" variant="ghost" onClick={toWorkspace}>
              Open in the workspace
            </Button>
            {x?.current ? (
              <RemoveControl item={x} revision={shown.current} onRemoved={() => setRemoved(true)} />
            ) : null}
          </div>
          <ItemDetail itemRef={itemRef} />
        </>
      )}
    </main>
  );
}
