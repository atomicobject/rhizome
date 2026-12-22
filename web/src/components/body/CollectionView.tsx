import { recordTarget } from "../nativeCitation";
import { useContext, useMemo, useState } from "react";
import { isContentNode, type NodeBodyBlock, type NodeRef } from "../../api/types";
import { publicWorkspaceRef } from "../../api/client";
import { displayTitle, humanizeName } from "../../lib/labels";
import { useTypePalette } from "../../lib/typeAccent";
import { typeColor } from "../../lib/typePalette";
import { RecordMark } from "../RecordMark";
import { withoutIdPrefix } from "../noteText";
import { useNotePreviewTrigger } from "../notePreview/NoteLinkPreview";
import { useTypeLabel } from "../typeLabels";
import { NoteReadingStateContext } from "../noteReadingState";
import { extractChildIdentity, structuralNodeFromWorkspace } from "./childIdentity";
import type { BodyRendererProps } from "./registry";

const SEARCH_THRESHOLD = 3;

/**
 * The records a note holds in one list, as rows that say each once: its mark,
 * its name in full, its id, and its summary. A row opens its record. A longer
 * list has a filter.
 */
type Props = Omit<BodyRendererProps, "block"> & {
  block: Pick<NodeBodyBlock, "fieldName" | "childRefs">;
};

export function CollectionView({ block, context, node, kindOrdinal }: Props) {
  const reading = useContext(NoteReadingStateContext);
  const filterKey = JSON.stringify([node.ref.nodeId || node.id, block.fieldName ?? kindOrdinal]);
  const [filter, setFilter] = useState(() => reading?.collectionFilters.get(filterKey) ?? "");

  const rows = useMemo(() => {
    const refs = block.childRefs || [];

    return refs.flatMap((ref) => {
      const row = buildRow(ref, context);

      return row ? [row] : [];
    });
  }, [block.childRefs, context]);

  const filtered = useMemo(() => {
    const needle = filter.trim().toLowerCase();

    if (!needle) return rows;

    return rows.filter((row) => row.haystack.includes(needle));
  }, [filter, rows]);

  const missingCount = context.workspace.content.source
    ? (block.childRefs?.length || 0) - rows.length
    : 0;

  const total = rows.length + missingCount;

  if (total === 0) return null;
  // A section's heading already names its list, and the filter counts it.
  const named = node.kind !== "section";
  const searchable = rows.length > SEARCH_THRESHOLD;
  const cut = Boolean(filter.trim()) && filtered.length !== total;

  const count = (
    <span className="body-collection__count">{cut ? `${filtered.length} of ${total}` : total}</span>
  );

  return (
    <section className="body-collection" data-field={block.fieldName}>
      {(named || searchable) && (
        <header className="body-collection__header">
          {named && (
            <span className="body-collection__label">
              {block.fieldName ? humanizeName(block.fieldName) : "Included"}
            </span>
          )}
          {named && count}
          {searchable && (
            <input
              type="search"
              className="body-collection__search"
              placeholder={`Filter ${rows.length} items`}
              value={filter}
              onChange={(event) => {
                const value = event.target.value;
                reading?.collectionFilters.set(filterKey, value);
                setFilter(value);
              }}
              aria-label={`Filter ${block.fieldName ? humanizeName(block.fieldName) : "items"}`}
            />
          )}
          {!named && cut && count}
        </header>
      )}
      {filtered.length === 0 ? (
        filter.trim() ? (
          <div className="body-collection__empty">
            {missingCount > 0 ? "No matching loaded items." : "No matching items."}
          </div>
        ) : null
      ) : (
        <ul className="body-collection__rows">
          {filtered.map((row) => (
            <li
              key={row.key}
              data-rhizome-cite={
                context.mode === "view"
                  ? JSON.stringify(
                      recordTarget(row.title, row.ref, {
                        title: row.title,
                        id: row.id,
                        status: row.status,
                        summary: row.summary,
                      }),
                    )
                  : undefined
              }
            >
              <CollectionItem row={row} context={context} />
            </li>
          ))}
        </ul>
      )}
      {missingCount > 0 && (
        <p className="body-collection__empty" role="status">
          {missingCount} more not loaded. View the complete collection in Source.
          {filter.trim() ? " Filtering covers loaded items only." : ""}
        </p>
      )}
    </section>
  );
}

function CollectionItem({
  row,
  context,
}: {
  row: CollectionRow;
  context: BodyRendererProps["context"];
}) {
  const typeLabel = useTypeLabel();
  const palette = useTypePalette();

  const previewTrigger = useNotePreviewTrigger<HTMLButtonElement>({
    target: row.refKey,
    from: context.workspace.node.notePath,
    open: (path, mode) => context.onOpen?.(path, mode),
  });

  return (
    <>
      <button
        {...previewTrigger.triggerProps}
        type="button"
        className="body-collection__row"
        onClick={(event) => {
          previewTrigger.close();

          if ((event.metaKey || event.ctrlKey) && context.onOpen) {
            context.onOpen(row.refKey, "beside");
          } else {
            row.open();
          }
        }}
      >
        {row.typeName || row.status ? (
          <RecordMark
            entry={{ status: row.status }}
            color={typeColor(palette, row.typeName)}
            typeLabel={typeLabel(row.typeName)}
          />
        ) : (
          <span />
        )}
        <span className="body-collection__title">
          {displayTitle(withoutIdPrefix(row.title, row.id))}
        </span>
        {row.id && (!row.native || row.id !== row.title) && (
          <span className="body-collection__id">{row.id}</span>
        )}
        {row.summary && <span className="body-collection__summary">{row.summary}</span>}
      </button>
      {previewTrigger.preview}
    </>
  );
}

type CollectionRow = {
  key: string;
  ref: NodeRef;
  refKey: string;
  title: string;
  typeName: string;
  id: string;
  status: string;
  summary: string;
  native: boolean;
  haystack: string;
  open: () => void;
};

function buildRow(ref: NodeRef, context: BodyRendererProps["context"]): CollectionRow | null {
  const child = context.workspace.nodes?.find(
    (node) => isContentNode(node) && node.ref.nodeId === ref.nodeId,
  );

  if (!child) return null;
  const identity = extractChildIdentity(child, context.workspace);

  const haystack = [
    identity.title,
    identity.id,
    identity.status,
    identity.summary,
    identity.typeName,
  ]
    .join(" ")
    .toLowerCase();

  return {
    key: child.id,
    ref: child.ref,
    refKey: publicWorkspaceRef(child.ref),
    title: identity.title || "Untitled",
    typeName: identity.typeName,
    id: identity.id,
    status: identity.status,
    summary: identity.summary,
    native: isContentNode(child) && Boolean(child.data.source),
    haystack,
    open: () => {
      const structural = structuralNodeFromWorkspace(child);

      if (structural) context.onOpenNode?.(structural);
    },
  };
}
