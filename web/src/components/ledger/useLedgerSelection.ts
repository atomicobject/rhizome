import { useEffect, useRef, useState } from "react";

export type LedgerSelection = {
  /** The list's order, as J and K move through it. */
  ids: readonly string[];
  /** The open record, or undefined when the list is empty. */
  selected: string | undefined;
  /** The reader chose the open record. On a narrow page it is then shown over the list. */
  reading: boolean;
  /** `push` adds a history entry, as when a narrow page opens a record over its list. */
  select: (id: string, options?: { push?: boolean }) => void;
  /** Back to the list, which matters only on a narrow page. */
  close: () => void;
};

/** Browsers refuse history changes that come too fast, as when J is held down. */
const REPORT_MS = 250;

/** The record last open, or its nearest neighbour still in the list, the next one first. */
function successor(
  { id, ids }: { id?: string; ids: readonly string[] },
  present: ReadonlySet<string>,
): string | undefined {
  if (id === undefined || present.has(id)) return id;

  const at = ids.indexOf(id);
  const stays = (other: string) => present.has(other);

  return ids.slice(at + 1).find(stays) ?? ids.slice(0, Math.max(at, 0)).reverse().find(stays);
}

/**
 * Which record of a list is open. Until the reader chooses, it is `first`, or
 * the first in the list, and it stays open while the list changes around it. A
 * chosen record that leaves the list, such as one marked done, gives way to
 * the one that takes its place.
 *
 * Without `onChange` the hook keeps the choice itself. With it, `value` is the
 * choice as the caller stores it, usually on the URL. The hook moves at once,
 * reports the change, and follows `value` when it changes from outside, as on
 * Back.
 */
export function useLedgerSelection({
  ids,
  first,
  value = null,
  onChange,
}: {
  ids: readonly string[];
  first?: string;
  value?: string | null;
  onChange?: (id: string | null, options: { replace: boolean }) => void;
}): LedgerSelection {
  const [state, setState] = useState({ chosen: value, value });
  // What the hook last reported, until it comes back as `value`.
  const reported = useRef<string | null | undefined>(undefined);
  const report = useRef<{ at: number; timer?: number }>({ at: 0 });
  // The record last open, the list it was in, and the last choice found in a list.
  const last = useRef<{ id?: string; ids: readonly string[]; chosen?: string }>({ ids: [] });

  let chosen = state.chosen;

  if (value !== state.value) {
    // An echo of the hook's own change must not undo a later one.
    if (value !== reported.current) chosen = value;
    setState({ chosen, value });
  }

  const present = new Set(ids);
  const known = chosen !== null && present.has(chosen);

  const selected =
    chosen !== null && known
      ? chosen
      : (successor(last.current, present) ??
        (first !== undefined && present.has(first) ? first : ids.at(0)));

  const reading =
    selected !== undefined && (known || (chosen !== null && last.current.chosen === chosen));

  useEffect(() => {
    if (selected === undefined) return;
    last.current = { id: selected, ids, chosen: known ? selected : last.current.chosen };
  });

  useEffect(() => {
    // The echo has arrived, or a choice from outside overrides a waiting report.
    if (value === reported.current) reported.current = undefined;
    else window.clearTimeout(report.current.timer);
  }, [value]);

  useEffect(() => {
    const pending = report.current;

    return () => window.clearTimeout(pending.timer);
  }, []);

  const change = (id: string | null, replace: boolean) => {
    setState((previous) => ({ ...previous, chosen: id }));

    if (!onChange) return;

    const pending = report.current;

    const send = () => {
      pending.at = Date.now();
      reported.current = id;
      onChange(id, { replace });
    };

    window.clearTimeout(pending.timer);
    const wait = replace ? pending.at + REPORT_MS - Date.now() : 0;

    if (wait > 0) pending.timer = window.setTimeout(send, wait);
    else send();
  };

  return {
    ids,
    selected,
    reading,
    select: (id, options) => change(id, !options?.push),
    close: () => change(null, true),
  };
}
