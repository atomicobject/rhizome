import { createContext, type ReactNode } from "react";

export type LedgerColumn = {
  /** The column's head. The first column is the title. */
  label?: ReactNode;
  /** The head's accessible name, for a `label` that holds controls. */
  name?: string;
  /** A CSS grid track, such as `minmax(140px, .5fr)` or `58px`. The title takes what is left. */
  width?: string;
  /** `end` for dates and numbers. */
  align?: "end";
  /** `hide` drops the column when the list is too narrow for it; the leaf still has the value. */
  narrow?: "hide";
  /** With `onSort`, the head is a button that sorts by this column. */
  sort?: "ascending" | "descending";
  onSort?: () => void;
};

/** Which record is open. Rows subscribe to it, so a move renders two rows and not the list. */
export type SelectedStore = {
  get: () => string | undefined;
  set: (id: string | undefined) => void;
  subscribe: (listener: () => void) => () => void;
};

export function createSelectedStore(initial: string | undefined): SelectedStore {
  const listeners = new Set<() => void>();
  let selected = initial;

  return {
    get: () => selected,
    set: (id) => {
      if (id === selected) return;
      selected = id;

      for (const listener of listeners) listener();
    },
    subscribe: (listener) => {
      listeners.add(listener);

      return () => listeners.delete(listener);
    },
  };
}

export type LedgerContextValue = {
  columns: readonly LedgerColumn[];
  selected: SelectedStore;
  select: ((id: string) => void) | undefined;
  /** The records are cards and not rows of a table, so bands and cards are not table rows. */
  cards?: boolean;
};

export const LedgerContext = createContext<LedgerContextValue>({
  columns: [],
  selected: createSelectedStore(undefined),
  select: undefined,
});
