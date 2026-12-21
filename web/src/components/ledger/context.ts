import { createContext, type ReactNode } from "react";

export type LedgerColumn = {
  /** The column's head. The first column is the title. */
  label?: ReactNode;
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

export type LedgerContextValue = {
  columns: readonly LedgerColumn[];
  selected: string | undefined;
  select: ((id: string) => void) | undefined;
};

export const LedgerContext = createContext<LedgerContextValue>({
  columns: [],
  selected: undefined,
  select: undefined,
});
