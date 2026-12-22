import { useQuery } from "@tanstack/react-query";
import { ArrowUpRight } from "lucide-react";

import { getFileView } from "../../api/client";
import { queryKeys } from "../../api/queryKeys";
import type { WorkspaceSearchMatch } from "../../api/types";
import { sendToChatPane } from "../ChatDrawer";
import { sourceMarkdown } from "../FilePanel";
import { Ask, Leaf, LeafAction, LeafItem, Section, sectionStatus } from "../ledger";
import { Markdown } from "../markdown/Markdown";
import type { SearchWorkspaceProps } from "../SearchWorkspace";
import { kindLabel, matchLine, openCodeSource, resultLabel } from "./matches";

/** Lines shown of a long symbol; the rest is where Open goes. */
const SHOWN = 40;

const COMMENT = /^\s*(?:\/\/|\/?\*|#|"""|<!--)/;

/** The symbol's own lines, with the comment written above it. */
export function symbolLines(content: string, startLine = 1, endLine = Infinity) {
  const lines = content.split("\n");
  let start = Math.min(startLine, lines.length);

  while (start > 1 && COMMENT.test(lines[start - 2])) start -= 1;
  const end = Math.min(Math.max(endLine, startLine), lines.length);
  const last = Math.min(end, start + SHOWN - 1);

  return {
    text: lines
      .slice(start - 1, last)
      .join("\n")
      .trimEnd(),
    more: end - last,
  };
}

/** A code result: its source as it is on disk, and the notes that explain it. */
export function CodeLeaf({
  match,
  onOpenNote,
}: {
  match: WorkspaceSearchMatch;
  onOpenNote: SearchWorkspaceProps["onOpenNote"];
}) {
  const path = match.path ?? "";
  const line = matchLine(match);
  const title = resultLabel(match);
  const place = line ? `${path}:${line}` : path;

  const file = useQuery({
    queryKey: queryKeys.files.detail(path),
    queryFn: ({ signal }) => getFileView(path, { signal }),
    enabled: path !== "",
  });

  const source = file.data && symbolLines(file.data.content ?? "", line, match.endLine);
  const notes = file.data?.relatedNotes ?? [];

  return (
    <Leaf
      kind={kindLabel(match)}
      title={<code>{title}</code>}
      sentence
      facts={[
        { label: "File", value: place },
        { label: "Full name", value: match.fqn && match.fqn !== title && <code>{match.fqn}</code> },
      ]}
      actions={
        <>
          <LeafAction
            icon={<ArrowUpRight size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />}
            shortcut="Enter"
            onClick={() => openCodeSource(path, line)}
          >
            Open source
          </LeafAction>
          <Ask text={`Explain ${title} in ${place}.`} send={sendToChatPane} />
        </>
      }
    >
      <Section title="Source" status={sectionStatus(file)} what="the source">
        {source && (
          <div className="search-source">
            <Markdown>{sourceMarkdown(source.text, file.data?.lang)}</Markdown>
            {source.more > 0 && (
              <p className="search-quiet">
                {source.more.toLocaleString()} more {source.more === 1 ? "line" : "lines"} in the
                file.
              </p>
            )}
          </div>
        )}
      </Section>
      {notes.length > 0 && (
        <Section title="Notes about this file" count={notes.length}>
          <ul>
            {notes.map((note) => (
              <LeafItem key={note.path} detail={note.path}>
                <button
                  type="button"
                  className="leaf-link"
                  onClick={(event) =>
                    onOpenNote(note.path, event.metaKey || event.ctrlKey ? "beside" : "activate")
                  }
                >
                  {note.title || note.path}
                </button>
              </LeafItem>
            ))}
          </ul>
        </Section>
      )}
    </Leaf>
  );
}
