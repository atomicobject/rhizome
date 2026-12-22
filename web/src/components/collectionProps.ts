import type { ReactNode } from "react";

import type {
  OntologyEditOp,
  OntologyEditSessionResponse,
  TypeProfile,
  ValidationScope,
  ViewExecuteRequest,
  ViewExecuteResponse,
  ViewFieldCapability,
  ViewTableColumn,
  ViewTableRow,
} from "../api/types";
import type { ViewPreferenceScope } from "../viewPreferences/types";
import type { RecordLocation } from "./useCollectionSelection";
import type { OpenMode } from "./useNoteTabs";

/** What a table, a board, and a set of cards all take from the view's page. */
export type CollectionProps = {
  execution: ViewExecuteResponse;
  rows: ViewTableRow[];
  columns: ViewTableColumn[];
  /** Every column the view can show. The open record draws on all of them. */
  allColumns?: ViewTableColumn[];
  capabilities: ViewFieldCapability[];
  state: ViewExecuteRequest;
  viewID: string;
  /** Names the list for assistive technology. */
  label?: string;
  loading: boolean;
  /** Renderers show staged values and placements while this is true. */
  showStagedEdits?: boolean;
  editSession?: OntologyEditSessionResponse | null;
  vaultKey?: string | null;
  onStageOps?: (ops: OntologyEditOp[]) => Promise<void> | undefined;
  onOpenRow: (row: ViewTableRow, mode?: OpenMode) => void;
  issueCounts?: ReadonlyMap<string, number>;
  onOpenIssues?: (scope: ValidationScope) => void;
  profile?: TypeProfile;
  /** Loads the next rows; set only while more remain and nothing is loading. */
  onLoadMore?: () => void;
  /** Only the active view answers a citation. */
  active?: boolean;
  /** The view instance whose expansion choices this layout remembers. */
  preferenceScope?: ViewPreferenceScope | null;
  /** What follows the rows of a very short list. */
  about?: ReactNode;
  /** Where the open record is kept; without it the layout keeps it itself. */
  location?: RecordLocation;
};
