import { ArrowUpRight } from "lucide-react";
import type { ReactNode } from "react";

import type { NodePreviewField } from "../../api/types";
import { displayTitle } from "../../lib/labels";
import { sendToChatPane } from "../ChatDrawer";
import { Ask, Leaf, LeafAction, Section } from "../ledger";
import { useNodePreviewQuery, type OpenNote } from "../notePreview/NoteLinkPreview";
import { FieldValues } from "../notePreview/NotePreviewCard";
import { shortDate } from "../workspaceHomeModel";
import type { SearchWorkspaceProps } from "../SearchWorkspace";
import { Highlighted } from "./matches";

/** How much of an excerpt a summary has to open with to be the same text. */
const SAME_TEXT = 60;

const isTags = (field: NodePreviewField) => field.name.toLowerCase() === "tags";

/** A note from a list: what matched, what it is about and its fields, read for the open one only. */
export function NoteLeaf({
  target,
  title,
  path,
  kind,
  excerpt,
  query = "",
  onOpenNote,
}: {
  target: string;
  title: string;
  path: string;
  /** What it is: a type, or a section of one. */
  kind: string;
  /** The matching text: its words, and how it is drawn. Null when the index has none. */
  excerpt?: { text: string; content: ReactNode } | null;
  query?: string;
  onOpenNote: SearchWorkspaceProps["onOpenNote"];
}) {
  const preview = useNodePreviewQuery(target);
  const note = preview.data;
  const noteTitle = note && displayTitle(note.title);
  const summary = note?.summary ?? "";
  const summaryMatched = Boolean(excerpt) && summary.startsWith(excerpt!.text.slice(0, SAME_TEXT));
  const open: OpenNote = (next, mode) => onOpenNote(next, mode === "beside" ? mode : "activate");

  const fields = [...(note?.fields ?? [])]
    .sort((a, b) => Number(b.importance === "KEY") - Number(a.importance === "KEY"))
    .map((field) => ({
      label: field.label,
      value: isTags(field) ? null : (
        <FieldValues field={field} from={note?.path ?? path} open={open} />
      ),
    }));

  const lead = () => {
    if (excerpt === undefined) return summary;

    if (excerpt === null) return <span className="search-quiet">Excerpt unavailable.</span>;

    return summaryMatched ? <Highlighted text={summary} query={query} /> : excerpt.content;
  };

  return (
    <Leaf
      kind={kind}
      aside={note?.updatedAt && `Changed ${shortDate(note.updatedAt * 1000, Date.now())}`}
      title={title}
      lead={lead()}
      partial={preview.isError && "The rest of this note could not be read."}
      onRetry={preview.isError ? () => void preview.refetch() : undefined}
      facts={[
        { label: "Note", value: noteTitle !== title && noteTitle },
        { label: "File", value: path },
        { label: "Id", value: note?.identifier },
        ...fields,
        { label: "Tags", value: note?.tags?.length ? note.tags.join(", ") : null },
        { label: "Problems", value: note?.hasIssues && "Validation found issues in this note" },
      ]}
      actions={
        <>
          <LeafAction
            icon={<ArrowUpRight size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />}
            shortcut="Enter"
            onOpen={({ beside }) => onOpenNote(target, beside ? "beside" : "activate")}
          >
            Open note
          </LeafAction>
          <Ask text={`Tell me about “${title}” (${path}).`} send={sendToChatPane} />
        </>
      }
    >
      {excerpt !== undefined && summary && !summaryMatched && (
        <Section title="What the note is about">
          <p>{summary}</p>
        </Section>
      )}
    </Leaf>
  );
}
