import { useEffect, useMemo, useRef, useState, type CSSProperties } from "react";

// shortcut: a longer file stays plain, since highlighting blocks the page; use a worker if people miss it.
const HIGHLIGHT_LIMIT = 300_000;

const highlighter = () => import("highlight.js/lib/common").then((module) => module.default);

/** Highlighted markup cut into lines. A span open at a line's end closes there and opens on the next. */
export function splitHighlighted(html: string): string[] {
  const open: string[] = [];

  return html.split("\n").map((line) => {
    const before = open.join("");

    for (const [tag] of line.matchAll(/<\/?span[^>]*>/g)) {
      if (tag === "</span>") open.pop();
      else open.push(tag);
    }

    return before + line + "</span>".repeat(open.length);
  });
}

/** Each line of a file, highlighted once the grammars have loaded and one knows `lang`. */
function useHighlighted(content: string, lang?: string) {
  const [html, setHTML] = useState<{ content: string; lines: string[] }>();

  useEffect(() => {
    if (!lang || content.length > HIGHLIGHT_LIMIT) return;
    let live = true;

    // Without a grammar the plain lines stay.
    void highlighter().then(
      (hljs) => {
        if (!live || !hljs.getLanguage(lang)) return;
        // highlight.js escapes the source it marks up.
        setHTML({
          content,
          lines: splitHighlighted(hljs.highlight(content, { language: lang }).value),
        });
      },
      () => {},
    );

    return () => {
      live = false;
    };
  }, [content, lang]);

  return html?.content === content ? html.lines : undefined;
}

/** How far a line is indented, in characters, with the tab width set in explorer.css. */
function indentOf(line: string) {
  const [space = ""] = /^[ \t]*/.exec(line) ?? [];

  return [...space].reduce((width, char) => width + (char === "\t" ? 4 : 1), 0);
}

type LineStyle = CSSProperties & Record<`--${string}`, number>;

/** A file's text with its line numbers. A long line wraps under its own indent. */
export function SourceCode({
  content,
  lang,
  first = 1,
  line,
}: {
  content: string;
  /** A language's name or its file extension. */
  lang?: string;
  /** The file's number for the first line shown. */
  first?: number;
  /** The line a link asked for. */
  line?: number;
}) {
  const target = useRef<HTMLSpanElement>(null);
  const lines = useMemo(() => content.replace(/\n$/, "").split("\n"), [content]);
  const highlighted = useHighlighted(content, lang);
  const digits: LineStyle = { "--digits": String(first + lines.length - 1).length };

  useEffect(() => {
    target.current?.scrollIntoView?.({ block: "center" });
  }, [content, line]);

  return (
    <pre className="source-code" style={digits}>
      <code>
        {lines.map((text, index) => {
          const number = first + index;
          const current = number === line;
          const indent: LineStyle = { "--indent": indentOf(text) };

          const shared = {
            ref: current ? target : undefined,
            "data-line": number,
            "aria-current": current ? ("location" as const) : undefined,
            style: indent,
          };

          return highlighted ? (
            <span
              key={index}
              {...shared}
              dangerouslySetInnerHTML={{ __html: `${highlighted[index] ?? ""}\n` }}
            />
          ) : (
            <span key={index} {...shared}>
              {`${text}\n`}
            </span>
          );
        })}
      </code>
    </pre>
  );
}
