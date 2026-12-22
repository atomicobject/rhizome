import { ArrowUpRight, FileText } from "lucide-react";
import { useMemo } from "react";

import { isJsonObject, isJsonValue, type JsonValue } from "../api/parse";
import type { FileView, GraphResponse } from "../api/types";
import { convertWikilinks, resolveLinkTarget, stripFrontmatter } from "../lib/content";
import { explorerHref, openNoteWorkspace } from "./explorerNavigation";
import { FILE_NOTE_RELATIONS } from "./fileFocusGraph";
import { FileLeaf, fileName } from "./FileLeaf";
import { graphNodeNavigationTarget } from "./graphViewShared";
import { LeafAction, LeafItem, Section } from "./ledger";
import { Markdown } from "./markdown/Markdown";
import { PathText } from "./PathText";
import { SourceCode } from "./SourceCode";

/** A frontmatter value in words: a list by its items, and anything nested as it is written. */
function propertyText(value: JsonValue): string {
  if (Array.isArray(value)) return value.map(propertyText).join(", ");

  return isJsonObject(value) ? JSON.stringify(value) : String(value ?? "");
}

export function FilePanel({
  file,
  graph,
  line,
  onClose,
  onSelectFile,
}: {
  file: FileView | null;
  graph?: GraphResponse;
  line?: number;
  onClose: () => void;
  onSelectFile: (path: string, kind?: string) => void;
}) {
  const textFile =
    file?.kind === "code" || file?.kind === "file" || (file?.kind === "note" && line !== undefined);

  const markdown = useMemo(() => {
    if (file?.kind !== "note") return "";

    return convertWikilinks(stripFrontmatter(file.content || ""));
  }, [file]);

  const linkGroups = useMemo(() => {
    if (!file) return [];
    const groups = new Map<string, Map<string, { label: string; path: string; count: number }>>();

    const add = (relation: string, path: string, label: string) => {
      const rows = groups.get(relation) ?? new Map();
      const previous = rows.get(path);
      rows.set(path, { path, label: previous?.label ?? label, count: (previous?.count ?? 0) + 1 });
      groups.set(relation, rows);
    };

    if (file.kind === "code") {
      for (const note of file.relatedNotes ?? [])
        add(
          note.reason === "coderef"
            ? "Documented by"
            : note.reason === "codeanchor"
              ? "Mentioned in"
              : "Related in graph",
          note.path,
          note.title || fileName(note.path),
        );
      const known = new Set((file.relatedNotes ?? []).map((note) => note.path));

      for (const node of graph?.nodes ?? []) {
        const path = graphNodeNavigationTarget(node);

        if ((node.kind === "note" || node.kind === "embedded") && path && !known.has(path)) {
          add("Related in graph", path, node.label || fileName(path));
          known.add(path);
        }
      }
    } else {
      for (const link of file.links ?? []) {
        const target = resolveLinkTarget(link.target, file);

        // A link with no words of its own has its address for text; the name reads better.
        const text = /^\S*(?:\/|\.md)\S*$/.test(link.text ?? "") ? "" : link.text;

        if (target) add("Links to", target, text || fileName(target));
      }
    }

    return [...groups]
      .sort(([a], [b]) => FILE_NOTE_RELATIONS.indexOf(a) - FILE_NOTE_RELATIONS.indexOf(b))
      .map(([relation, rows]) => ({ relation, rows: [...rows.values()] }));
  }, [file, graph]);

  if (!file) return null;

  const { path, kind } = file;
  const content = file.content ?? "";
  // The view reads every file as text, and only a binary one holds a zero byte.
  const binary = content.includes("\0");
  const lineCount = content ? content.replace(/\n$/, "").split("\n").length : 0;
  const targetLine = !binary && line && line <= lineCount ? line : undefined;

  return (
    <FileLeaf
      className="explorer-file"
      path={path}
      onClose={onClose}
      kind={kind === "note" ? "Note" : kind === "code" ? "Code" : "File"}
      facts={[
        { label: "Path", value: <PathText path={path} /> },
        {
          label: "Links to",
          value: file.resolvedPath && <PathText path={file.resolvedPath} />,
        },
        {
          label: "Lines",
          value:
            textFile &&
            !binary &&
            `${lineCount.toLocaleString("en-US")}${targetLine ? `, open at line ${targetLine}` : ""}`,
        },
        ...(textFile ? [] : Object.entries(file.frontmatter ?? {})).map(([label, value]) => ({
          label,
          value: isJsonValue(value) && propertyText(value),
        })),
      ]}
      actions={
        kind === "note" && (
          <LeafAction
            icon={<ArrowUpRight />}
            href={explorerHref(path)}
            onOpen={({ beside }) =>
              beside
                ? window.open(explorerHref(path), "_blank", "noopener,noreferrer")
                : openNoteWorkspace(path)
            }
          >
            Open note
          </LeafAction>
        )
      }
    >
      {linkGroups.map(({ relation, rows }) => (
        <Section key={relation} title={relation} count={rows.length}>
          <ul>
            {rows.map((note) => {
              const target = kind === "code" ? "note" : undefined;

              return (
                <LeafItem
                  key={note.path}
                  mark={<FileText strokeWidth={1.5} aria-hidden="true" />}
                  detail={<PathText path={note.path} />}
                  note={
                    note.count > 1 && (
                      <span title={`${note.count} mentions`} aria-label={`${note.count} mentions`}>
                        ×{note.count}
                      </span>
                    )
                  }
                >
                  <a
                    href={explorerHref(note.path, target)}
                    onClick={(event) => {
                      if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
                      event.preventDefault();
                      onSelectFile(note.path, target);
                    }}
                  >
                    {note.label}
                  </a>
                </LeafItem>
              );
            })}
          </ul>
        </Section>
      ))}
      {textFile ? (
        <Section
          title="Source"
          className="explorer-pane__code"
          empty={
            binary
              ? "This file is not text, so it cannot be shown here."
              : !content && "This file is empty."
          }
        >
          <SourceCode content={content} lang={path.split(".").at(-1)} line={targetLine} />
        </Section>
      ) : (
        <div className="rz-section task-prose explorer-pane__markdown">
          <Markdown
            components={{
              a: ({ href, children }) => {
                const target = resolveLinkTarget(href, file);

                if (target) {
                  return (
                    <button
                      type="button"
                      className="markdown-link"
                      onClick={(e) => {
                        e.preventDefault();
                        onSelectFile(target);
                      }}
                    >
                      {children}
                    </button>
                  );
                }

                return (
                  <a href={href} target="_blank" rel="noreferrer">
                    {children}
                  </a>
                );
              },
            }}
          >
            {markdown}
          </Markdown>
        </div>
      )}
    </FileLeaf>
  );
}
