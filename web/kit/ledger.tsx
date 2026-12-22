// The Ledger for views: the host's own list, leaf, and panel parts, with
// records that open in the workspace and a selection that can sit on the URL.
// Styling is src/ledger.css, the same file the host loads.
import { isString } from "../src/api/parse";
import {
  Ask as BaseAsk,
  LeafAction as BaseLeafAction,
  PanelRow as BasePanelRow,
  Row as BaseRow,
  useLedgerSelection as useBaseSelection,
  type AskProps,
  type LeafActionProps as BaseLeafActionProps,
  type PanelRowProps as BasePanelRowProps,
  type RowProps as BaseRowProps,
} from "../src/components/ledger";
import { nodeHref, type ViewNodeRef } from "../src/views/context";
import { usePageNavigation } from "./navigation";
import { useViewParams } from "./viewParams";

export {
  Answer,
  Band,
  DayTile,
  Empty,
  Flag,
  Initials,
  Leaf,
  LeafItem,
  Ledger,
  Mark,
  Masthead,
  Names,
  Panel,
  PanelFind,
  PanelFooter,
  PanelGroup,
  PanelMessage,
  PanelSection,
  RecordLedger,
  RowAction,
  type LeafFact,
  type LeafProps,
  type LedgerColumn,
  type LedgerProps,
  type LedgerSelection,
  type MarkFill,
  type MarkKind,
  type MastheadProps,
} from "../src/components/ledger";

/** What a row, an action, or a panel row opens: a record, optionally in a named presentation. */
type Opens = { node?: ViewNodeRef; view?: string };

function useOpens<Props extends { href?: string; onOpen?: BaseRowProps["onOpen"] }>({
  node,
  view,
  ...props
}: Props & Opens) {
  const { openNode } = usePageNavigation();

  if (!node) return props;

  return {
    ...props,
    href: nodeHref(node, { view }),
    onOpen: ({ beside }: { beside: boolean }) => openNode(node, { view, beside }),
  };
}

export type RowProps = BaseRowProps & Opens;

/** One record in the list. With `node`, its title links to the record. */
export function Row(props: RowProps) {
  return <BaseRow {...useOpens(props)} />;
}

export type LeafActionProps = BaseLeafActionProps & Opens;

/** An action in the leaf's foot. With `node` it opens the record; give that one `shortcut="Enter"`. */
export function LeafAction(props: LeafActionProps) {
  return <BaseLeafAction {...useOpens(props)} />;
}

export type PanelRowProps = BasePanelRowProps & Opens;

/** One record in a panel. With `node`, it links to the record. */
export function PanelRow(props: PanelRowProps) {
  return <BasePanelRow {...useOpens(props)} />;
}

/** Takes the open record to Rhizome chat, or copies the request where there is no chat. */
export function Ask(props: AskProps) {
  const { sendToChat } = usePageNavigation();

  return <BaseAsk {...props} send={(text, mode) => sendToChat(text, { mode })} />;
}

/**
 * Which record of a list is open. It is `first`, or the first in the list,
 * until the reader chooses. Name a declared string `param` to keep the choice
 * on the URL; moving through the list then adds no history entries.
 */
export function useLedgerSelection({
  ids,
  first,
  param,
}: {
  ids: readonly string[];
  first?: string;
  param?: string;
}) {
  const params = useViewParams();
  const { setViewParams } = usePageNavigation();
  const value = param === undefined ? undefined : params[param];

  return useBaseSelection({
    ids,
    first,
    value: isString(value) && value !== "" ? value : null,
    onChange:
      param === undefined ? undefined : (id, options) => setViewParams({ [param]: id }, options),
  });
}
