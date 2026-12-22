// Upkeep › Settle: the stories a completed effort included that are still draft or ready. The list
// keeps the set chosen in Drift or on a spec; the open story proposes exactly one edit, with a preview
// apart from any change. Leaving a story as it is writes nothing and goes on to the next one.
import type { ReactNode } from "react";
import { Empty, usePageNavigation } from "@rhizome/kit";
import { settleSet } from "./lib/model.mjs";
import { settleStories } from "./lib/requests.mjs";
import type { Context } from "./data.tsx";
import { cellName } from "./drift.tsx";
import { StoryList, bySpec, useLeave, useStorySelection } from "./stories.tsx";
import { plural, type WriteProps } from "./parts.tsx";

/** The stories Settle lists, and what narrowed them: a Drift cell, one spec, or nothing. */
export function settleScope(
  ctx: Context,
  every: string[],
  params: Record<string, unknown>,
): { ids: string[]; cell: string | null; words: string | null } {
  const { selection, ids } = settleSet(ctx, every, params.cell);
  if (selection)
    return {
      ids,
      cell: selection.cell,
      words: cellName(selection.row, selection.col).toLowerCase(),
    };
  const spec = typeof params.spec === "string" ? ctx.specsById.get(params.spec) : undefined;
  return spec
    ? {
        ids: ids.filter((id) => ctx.storiesById.get(id)?.specId === spec.id),
        cell: null,
        words: `in ${spec.title}`,
      }
    : { ids, cell: null, words: null };
}

/** The dry run over every story in the list as it is now. */
export function settleAll(
  ctx: Context,
  { ids, cell, words }: ReturnType<typeof settleScope>,
): WriteProps {
  const scope = words ? `${words}${cell ? ", picked in Drift" : ""}` : "every story to settle";
  return {
    action: "settle",
    input: { stories: ids },
    route: "settle",
    label: `Preview settling all ${ids.length}`,
    scope,
    fallback: settleStories(
      ids.map((id) => ({ id, path: ctx.storiesById.get(id)?.path })),
      scope,
    ),
  };
}

export function SettleTab({
  ctx,
  every,
  scope,
  partial,
}: {
  ctx: Context;
  /** How many stories there are to settle before any narrowing. */
  every: number;
  scope: ReturnType<typeof settleScope>;
  partial?: ReactNode;
}) {
  const nav = usePageNavigation();
  const selection = useStorySelection(ctx, scope.ids);
  const leaving = useLeave(ctx, selection.ids as string[], selection);
  const showAll = (
    <button
      type="button"
      className="aed-text-button"
      onClick={() => nav.setViewParams({ cell: null, spec: null })}
    >
      Show all {every}
    </button>
  );
  return (
    <StoryList
      ctx={ctx}
      label="Stories to settle"
      ids={scope.ids}
      selection={selection}
      partial={partial}
      head={
        <>
          <b>{plural(scope.ids.length, "story", "stories")}</b>{" "}
          {scope.words ? (
            <>
              {scope.words}. {showAll}
            </>
          ) : (
            `landed and not settled, in ${plural(bySpec(ctx, scope.ids).length, "spec")}`
          )}
        </>
      }
      leaf={{
        params: scope.cell ? { cell: scope.cell } : undefined,
        ...leaving,
      }}
    >
      {!scope.ids.length && (
        <Empty title={every ? "Nothing here is left to settle" : "Nothing to settle"}>
          {scope.cell
            ? "The stories picked in Drift are not waiting to be settled."
            : scope.words
              ? "Every story in this spec that landed is settled."
              : "Every story a completed effort included is marked satisfied."}
        </Empty>
      )}
    </StoryList>
  );
}
