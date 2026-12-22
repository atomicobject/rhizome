// A list of stories under the specs that hold them. Specs lists the ready ones and any one state,
// Upkeep the ones to settle and any one Drift cell; each opens with its criteria beside the evidence.
import { useState, type ReactNode } from "react";
import { Ledger, Band, Row, type LedgerProps, type LedgerSelection } from "@rhizome/kit";
import { effortDate, storyEfforts, storyState } from "./lib/model.mjs";
import type { Context } from "./data.tsx";
import { ListedStory } from "./leaves.tsx";
import {
  RecordLink,
  StoryMark,
  StoryName,
  day,
  shortId,
  useOpenRecord,
  useOpenRow,
} from "./parts.tsx";

/** Stories grouped by spec, in the order their ids first appear. */
export function bySpec(ctx: Context, ids: string[]) {
  const out = new Map<string, string[]>();
  for (const id of ids) {
    const spec = ctx.storiesById.get(id)?.specId ?? "";
    out.set(spec, [...(out.get(spec) ?? []), id]);
  }
  return [...out];
}

/** The efforts behind a story in one cell: the first by name, then how many more. */
export function StoryEfforts({ ctx, id }: { ctx: Context; id: string }) {
  const efforts = storyEfforts(ctx, id);
  return efforts.length ? (
    <span title={efforts.map((e) => e.name).join(", ")}>
      {efforts[0].name}
      {efforts.length > 1 && ` +${efforts.length - 1}`}
    </span>
  ) : null;
}

/** When the work behind a story landed, or its branch last moved. */
export function storyDate(ctx: Context, id: string) {
  const latest = storyEfforts(ctx, id)[0];
  return latest ? effortDate(latest, ctx).date : null;
}

/**
 * Keeping an open story as it is written: nothing is edited, and the next one to settle opens. The
 * leaf says so once, on the story it leads to.
 */
export function useLeave(ctx: Context | null, settle: string[], selection: LedgerSelection) {
  const [last, setLast] = useState<string | null>(null);
  const id = selection.selected ?? "";
  const at = settle.indexOf(id);
  if (at < 0) return {};
  const next = settle[at + 1];
  const status = ctx?.storiesById.get(id)?.status || "draft";
  return {
    leave: {
      label: `Leave ${status}`,
      run: () => {
        setLast(id);
        if (next) selection.select(next);
      },
    },
    note:
      last === id && !next
        ? `Left ${shortId(id)} as it was. It is the last story in this list; nothing was written.`
        : last && last === settle[at - 1]
          ? `${shortId(last)} stays as it was. Nothing was written.`
          : undefined,
  };
}

/** The stories in the order the list shows them, and the one that is open. */
export function useStorySelection(ctx: Context, ids: string[]) {
  const order = bySpec(ctx, ids).flatMap(([, list]) => list);
  return useOpenRow({ ids: order, param: "story" });
}

export function StoryList({
  ctx,
  ids,
  selection,
  what,
  head,
  leaf,
  children,
  ...ledger
}: {
  ctx: Context;
  ids: string[];
  selection: LedgerSelection;
  /** The count in words, at the head of the title column. */
  head: ReactNode;
  /** What this list adds to the open story, such as the way on to the next one. */
  leaf?: Omit<Parameters<typeof ListedStory>[0], "ctx" | "id">;
} & Pick<LedgerProps, "label" | "answer" | "partial" | "what" | "children">) {
  const openRecord = useOpenRecord();
  // Most ready stories have no effort yet, and an empty column would only cut their titles short.
  const worked = ids.some((id) => storyEfforts(ctx, id).length > 0);
  return (
    <Ledger
      {...ledger}
      what={what ?? "stories"}
      columns={[
        { label: head },
        ...(worked
          ? [{ label: "Effort", width: "minmax(0, 0.42fr)", narrow: "hide" as const }]
          : []),
        { label: "Changed", width: "72px", align: "end" },
      ]}
      selection={selection}
      leaf={selection.selected && <ListedStory ctx={ctx} id={selection.selected} {...leaf} />}
    >
      {bySpec(ctx, ids).flatMap(([specId, list]) => {
        const spec = ctx.specsById.get(specId);
        return [
          <Band
            key={specId}
            record
            count={list.length}
            title={spec ? <RecordLink path={spec.path}>{spec.title}</RecordLink> : specId}
          />,
          ...list.map((id) => {
            const story = ctx.storiesById.get(id);
            if (!story) return null;
            return (
              <Row
                key={id}
                id={id}
                mark={<StoryMark state={storyState(story, ctx).key} />}
                title={<StoryName id={id} title={story.title} />}
                {...openRecord({
                  path: story.path,
                  kind: spec?.kind,
                  params: { ...leaf?.params, story: id },
                })}
              >
                {worked && <StoryEfforts ctx={ctx} id={id} />}
                {day(storyDate(ctx, id) ?? spec?.lastUpdated)}
              </Row>
            );
          }),
        ];
      })}
      {children}
    </Ledger>
  );
}
