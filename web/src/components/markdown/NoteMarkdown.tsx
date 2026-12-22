import { memo, useMemo } from "react";
import type { Components } from "react-markdown";

import { MarkGlyph } from "../ledger/marks";
import { Markdown } from "./Markdown";
import { noteSyntax } from "./noteSyntax";

// Rhizome resolves note links itself, so a URL stays as authored.
const keepUrl = (url: string) => url;

const PLUGINS = [noteSyntax];

/** A task's box, drawn as the lists of records draw it. */
const TaskMark: Components["input"] = ({ checked }) => (
  <span className="note-task" role="img" aria-label={checked ? "Done" : "Open"}>
    <MarkGlyph kind="commitment" fill={checked ? "done" : "ring"} color="var(--text-muted)" />
  </span>
);

/** A note's own Markdown, as a reader sees it. Pass stable `components`. */
export const NoteMarkdown = memo(function NoteMarkdown({
  components,
  children,
}: {
  components?: Components;
  children: string;
}) {
  const merged = useMemo(() => ({ input: TaskMark, ...components }), [components]);

  return (
    <Markdown urlTransform={keepUrl} remarkPlugins={PLUGINS} components={merged}>
      {children}
    </Markdown>
  );
});
