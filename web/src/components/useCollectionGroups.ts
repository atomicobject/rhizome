import { useLayoutEffect, useMemo, useRef, useState } from "react";

import type { ViewTableRow } from "../api/types";
import type { NATIVE_EXPANSION_KEYS } from "../viewPreferences/native";
import type { CollectionProps } from "./collectionProps";
import {
  type CollectionEntry,
  collectionEntries,
  groupsHolding,
  openGroups,
  recordId,
} from "./collectionRows";
import { groupIdentity } from "./ConfiguredViewSave";
import {
  type ConfiguredTableGroup,
  leafReorderGroups,
  normalizeTableGroups,
  UNGROUPED,
  useSheetSize,
} from "./ConfiguredViewTableModel";
import { useCollectionSelection } from "./useCollectionSelection";
import { useRememberedExpansion } from "./useRememberedExpansion";
import { useViewReorder } from "./useViewReorder";

/**
 * What a table and a set of cards share: the groups and which are open, the
 * rows on screen in order, the open record, and moving a record by hand.
 */
export function useCollectionGroups(
  props: CollectionProps,
  {
    titleFor,
    axis,
    preference,
    rowHeight,
  }: {
    titleFor: (row: ViewTableRow) => string;
    axis: "vertical" | "horizontal";
    /** Where the reader's open and closed groups are remembered. */
    preference: (typeof NATIVE_EXPANSION_KEYS)[number];
    /** The room one record takes, which says how many groups fill the window. */
    rowHeight?: number;
  },
) {
  const { execution, rows, capabilities, location, active = true } = props;
  const root = useRef<HTMLDivElement>(null);
  const { width, height } = useSheetSize(root);

  const groups = useMemo(
    () => normalizeTableGroups(execution.groups ?? [], rows),
    [execution.groups, rows],
  );

  const reorderGroups = useMemo(
    () => leafReorderGroups(groups, rows, capabilities),
    [capabilities, groups, rows],
  );

  const reorder = useViewReorder({
    execution,
    rows,
    capabilities,
    onStageOps: props.onStageOps,
    groups: reorderGroups,
    showStagedEdits: props.showStagedEdits,
    titleFor,
    axis,
  });

  const expansion = useRememberedExpansion(
    props.preferenceScope,
    props.vaultKey,
    preference,
    groupIdentity(execution.state.group),
  );

  const openAtFirst = useMemo(
    () => openGroups(groups, height, rowHeight),
    [groups, height, rowHeight],
  );

  // Open for now, over the reader's saved choice, because they hold a record that a link, Back, or
  // a citation named.
  const [revealed, setRevealed] = useState<ReadonlySet<string>>(() => new Set());

  const reveal = (record: string) => {
    const holding = groupsHolding(groups, rows, record);

    if (holding.length > 0)
      setRevealed((keys) => new Set([...keys, ...holding.map((group) => group.key)]));
  };

  const isOpen = (group: ConfiguredTableGroup) =>
    revealed.has(group.key) || expansion.isExpanded(group.key, openAtFirst.has(group.key));

  const toggle = (group: ConfiguredTableGroup) => {
    setRevealed((keys) => new Set([...keys].filter((key) => key !== group.key)));
    expansion.setExpanded(group.key, !isOpen(group));
  };

  // The rows on screen in order, so J, ranges, and "select all" follow what the
  // reader sees and never reach into a closed group.
  const shownKey =
    groups.length > 0
      ? shownLeaves(groups, isOpen)
          .map((group) => group.key)
          .join("\n")
      : UNGROUPED;

  const entries = useMemo(() => {
    const open = new Set(shownKey.split("\n"));

    return new Map(
      collectionEntries(reorder.groups.filter((group) => open.has(group.id))).map((entry) => [
        entry.id,
        entry,
      ]),
    );
  }, [reorder.groups, shownKey]);

  const byGroup = useMemo(() => {
    const lists = new Map<string, CollectionEntry[]>();

    for (const entry of entries.values()) {
      const list = lists.get(entry.groupId);

      if (list) list.push(entry);
      else lists.set(entry.groupId, [entry]);
    }

    return lists;
  }, [entries]);

  const ids = useMemo(() => [...entries.keys()], [entries]);

  const record = location?.record ?? null;
  const shown = useRef<string | null>(null);

  // Once for each record the URL names, when its row has been read, so the reader can close the
  // group again.
  useLayoutEffect(() => {
    if (record === shown.current) return;

    if (record === null || entries.has(record)) shown.current = record;
    else if (rows.some((row) => recordId(row) === record)) {
      shown.current = record;
      reveal(record);
    }
  });

  const selection = useCollectionSelection({
    entries,
    ids,
    location,
    root,
    active,
    settled: !props.showStagedEdits,
    rows,
    reveal,
  });

  return {
    root,
    width,
    groups,
    reorder,
    isOpen,
    toggle,
    entries,
    /** The rows of one group, in order. */
    rowsOf: (groupId: string) => byGroup.get(groupId) ?? [],
    ids,
    selection,
  };
}

/** The groups whose rows show, in order. */
function shownLeaves(
  groups: readonly ConfiguredTableGroup[],
  isOpen: (group: ConfiguredTableGroup) => boolean,
): ConfiguredTableGroup[] {
  return groups.flatMap((group) =>
    !isOpen(group) ? [] : group.children.length > 0 ? shownLeaves(group.children, isOpen) : [group],
  );
}
