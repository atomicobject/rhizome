import { type CSSProperties, type KeyboardEvent, type ReactNode, useMemo, useState } from "react";

import type { ViewTableRow } from "../api/types";
import { moveByPlace } from "./cardPlaces";
import { doubleClicked, reorderHandlers } from "./collectionHandlers";
import type { CollectionProps } from "./collectionProps";
import { configuredTableRowKey } from "./ConfiguredTableCell";
import { fieldValue } from "./ConfiguredTableCellHelpers";
import { type CardContext, ConfiguredViewCard } from "./ConfiguredViewCard";
import { ConfiguredViewLeaf } from "./ConfiguredViewLeaf";
import { coveredGroupField } from "./ConfiguredViewModel";
import { groupHeading } from "./ConfiguredViewTable";
import { type ConfiguredTableGroup, UNGROUPED } from "./ConfiguredViewTableModel";
import { Band, Ledger } from "./ledger";
import { identifierField } from "./recordFields";
import { useTypeColor } from "./CollectionMark";
import { useCollectionGroups } from "./useCollectionGroups";
import { mostCommon } from "./useViewLayout";

/** About what one card adds to the page's height, three to a line. */
const CARD_ROOM = 56;

/** A collection as cards of one size, with the open record beside them. */
export function ConfiguredViewCards(props: CollectionProps) {
  const { execution, capabilities } = props;
  const typeColor = useTypeColor();
  const [editing, setEditing] = useState<string | null>(null);

  const list = useCollectionGroups(props, {
    titleFor: (row) => fieldValue(row, execution.card?.title.field ?? "title"),
    axis: "horizontal",
    preference: "native.cardGroups",
    rowHeight: CARD_ROOM,
  });

  const { root, groups, reorder, isOpen, toggle, rowsOf, entries, selection } = list;
  const { entry } = selection;
  const { card, style } = useCardContext(props, "cards", typeColor);
  const move = reorderHandlers({ entries, reorder, flows: true });
  const { moveByKey, ...drag } = move;

  const renderCards = (groupId: string, grouped: string[]) =>
    rowsOf(groupId).map(({ id, row }) => {
      const key = configuredTableRowKey(row);

      return (
        <ConfiguredViewCard
          key={id}
          id={id}
          row={row}
          omitFields={coveredFields(row, grouped, capabilities)}
          busy={reorder.pendingKeys.has(key)}
          draggable={reorder.dragSource(row).draggable}
          dragging={reorder.dragKey === key}
          dropClass={reorder.dropClass(groupId, row)}
          {...card}
        />
      );
    });

  const renderGroup = (group: ConfiguredTableGroup, above: string[] = []): ReactNode[] => {
    const open = isOpen(group);
    const grouped = [...above, group.field];

    return [
      <Band
        key={`band:${group.key}`}
        id={group.key}
        {...groupHeading(group, capabilities, execution.profile)}
        count={group.count}
        depth={group.depth}
        open={open}
        onToggle={() => toggle(group)}
      />,
      ...(!open
        ? []
        : group.children.length > 0
          ? group.children.flatMap((child) => renderGroup(child, grouped))
          : renderCards(group.key, grouped)),
    ];
  };

  return (
    <div
      ref={root}
      className="configured-view__list configured-view__cards"
      style={style}
      {...drag}
      onDoubleClick={(event) => {
        const at = doubleClicked(entries, event);

        if (at) props.onOpenRow(at.row);
      }}
      onKeyDown={(event: KeyboardEvent<HTMLElement>) => {
        if (!moveByKey(event)) moveByPlace(event, selection.select);
      }}
    >
      {reorder.error && (
        <div className="configured-view__status configured-view__status--error" role="alert">
          {reorder.error}
        </div>
      )}
      <Ledger
        cards
        label={props.label ?? "Records"}
        columns={NO_COLUMNS}
        selection={selection}
        onLoadMore={props.onLoadMore}
        leaf={
          entry && (
            <ConfiguredViewLeaf
              {...props}
              row={entry.row}
              columns={props.allColumns ?? props.columns}
              source={execution.view.source}
              complete={!execution.pageInfo.hasMore}
              onSelectRow={selection.selectRow}
              typeColor={typeColor}
              editing={editing === entry.id}
              onEditingChange={(next) => setEditing(next ? entry.id : null)}
            />
          )
        }
      >
        {groups.length > 0
          ? groups.flatMap((group) => renderGroup(group))
          : renderCards(UNGROUPED, [])}
      </Ledger>
      <div className="sr-only" aria-live="polite">
        {reorder.announcement}
      </div>
    </div>
  );
}

const NO_COLUMNS = [{}];

/** Card facts that fewer records than this fill are left to the open record. */
const CARD_SHARE = 0.1;

/** About how many characters of a title fit on two lines of a card. */
const TWO_LINES = 62;

/** The title and the summary share these lines, so every card is one height. */
const linesOf = (lines: number): CSSProperties & Record<"--card-lines", number> => ({
  "--card-lines": lines,
});

/** The fields a card's headings already state. A list or a date keeps its own value on the card. */
export function coveredFields(
  row: ViewTableRow,
  fields: string[],
  capabilities: CollectionProps["capabilities"],
) {
  return fields.flatMap((field) => coveredGroupField(row, field, capabilities) ?? []).join(" ");
}

/** What every card of a layout shares, steady while only the selection moves. */
export function useCardContext(
  props: CollectionProps,
  mode: CardContext["mode"],
  typeColor: CardContext["typeColor"],
) {
  const { execution, capabilities, viewID, vaultKey, editSession, onStageOps } = props;
  const { onOpenRow, issueCounts, onOpenIssues, rows } = props;
  const { profile, stats, view } = execution;
  const authored = mode === "board" ? view.variants.kanban?.card : view.variants.card;
  // A generated view's card comes from its type's profile, which says more.
  const layout = !profile || (authored && !view.generated) ? execution.card : undefined;
  const summary = layout ? layout.preview?.field : profile?.summaryField;
  const commonType = useMemo(() => mostCommon(rows.map((row) => row.resolvedType)), [rows]);
  const embedded = rows.some((row) => row.ref.kind === "EMBEDDED");
  const mixed = rows.some((row) => row.resolvedType !== commonType);
  const group = execution.state.group;
  const headings = group?.fields ?? [group?.field];

  /** Whether enough records fill `field` for every card to keep a line for it. */
  const common = (field: string) => {
    const filled = stats?.fields?.find((item) => item.field === field)?.filled;

    return filled === undefined || filled > (stats?.total ?? 0) * CARD_SHARE;
  };

  // Room for a summary, or for a third line of the title, only where the records use it.
  const lines = useMemo(() => {
    if (summary !== undefined && rows.some((row) => fieldValue(row, summary) !== "")) return 4;

    const long = rows.filter((row) => (row.title ?? "").length > TWO_LINES).length;

    return long * 8 > rows.length ? 3 : 2;
  }, [rows, summary]);

  const lifecycle = profile?.lifecycleField;

  const topped =
    Boolean(layout?.eyebrow) ||
    (mode === "cards" &&
      Boolean(
        identifierField(capabilities) ||
        (!layout && lifecycle && !headings.includes(lifecycle) && common(lifecycle)),
      ));

  const footed =
    (embedded ? !headings.includes("notePath") || (mixed && !topped) : !topped) ||
    layout !== undefined ||
    rows.some((row) => issueCounts?.get(row.ref.notePath)) ||
    [profile?.orderedFields, profile?.relationFields, profile?.reverseFields, profile?.peopleFields]
      .flatMap((fields) => fields ?? [])
      .some(common);

  const card = useMemo(
    () => ({
      layout,
      mode,
      commonType,
      topped,
      footed,
      typeColor,
      capabilities,
      profile,
      viewID,
      vaultKey,
      editSession,
      onStageOps,
      onOpenRow,
      issueCounts,
      onOpenIssues,
    }),
    [
      capabilities,
      commonType,
      editSession,
      footed,
      issueCounts,
      layout,
      mode,
      onOpenIssues,
      onOpenRow,
      onStageOps,
      profile,
      topped,
      typeColor,
      vaultKey,
      viewID,
    ],
  );

  return { card, style: linesOf(lines) };
}
