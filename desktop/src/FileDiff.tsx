import { memo } from "react";
import hljs from "highlight.js/lib/core";
import bash from "highlight.js/lib/languages/bash";
import css from "highlight.js/lib/languages/css";
import go from "highlight.js/lib/languages/go";
import graphql from "highlight.js/lib/languages/graphql";
import ini from "highlight.js/lib/languages/ini";
import javascript from "highlight.js/lib/languages/javascript";
import json from "highlight.js/lib/languages/json";
import markdown from "highlight.js/lib/languages/markdown";
import plaintext from "highlight.js/lib/languages/plaintext";
import python from "highlight.js/lib/languages/python";
import typescript from "highlight.js/lib/languages/typescript";
import xml from "highlight.js/lib/languages/xml";
import yaml from "highlight.js/lib/languages/yaml";

for (const [name, language] of Object.entries({
  bash,
  css,
  go,
  graphql,
  ini,
  javascript,
  json,
  markdown,
  plaintext,
  python,
  typescript,
  xml,
  yaml,
})) {
  hljs.registerLanguage(name, language);
}
const byExtension: Record<string, string> = {
  sh: "bash",
  css: "css",
  go: "go",
  graphql: "graphql",
  gql: "graphql",
  toml: "ini",
  js: "javascript",
  mjs: "javascript",
  cjs: "javascript",
  jsx: "javascript",
  json: "json",
  md: "markdown",
  py: "python",
  ts: "typescript",
  tsx: "typescript",
  html: "xml",
  xml: "xml",
  yml: "yaml",
  yaml: "yaml",
};

type Side = "removed" | "added";
type Line = { kind: "context" | Side; old?: number; new?: number; text: string; changed?: Span };
type Row = { kind: "gap" } | { kind: "note"; text: string } | Line;
/** The differing middle of a line paired with its counterpart on the other side. */
type Span = { start: number; end: number };

/** Reads a unified diff that runs from the current file to Rhizome's version. */
function parse(diff: string): Row[] {
  const rows: Row[] = [];
  let oldLine = 0;
  let newLine = 0;
  let inHunk = false;
  for (const line of diff.split("\n")) {
    const hunk = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(line);
    if (hunk) {
      if (inHunk) rows.push({ kind: "gap" });
      oldLine = Number(hunk[1]);
      newLine = Number(hunk[2]);
      inHunk = true;
    } else if (!inHunk && (line.startsWith("--- ") || line.startsWith("+++ "))) {
      continue;
    } else if (line.startsWith("-")) {
      rows.push({ kind: "removed", old: oldLine++, text: line.slice(1) });
    } else if (line.startsWith("+")) {
      rows.push({ kind: "added", new: newLine++, text: line.slice(1) });
    } else if (line.startsWith(" ")) {
      rows.push({ kind: "context", old: oldLine++, new: newLine++, text: line.slice(1) });
    } else if (line.startsWith("\\")) {
      const side = rows.at(-1)?.kind;
      if (side === "removed" || side === "added" || side === "context") {
        rows.push({ kind: "note", text: `No newline at the end of ${noNewline[side]}` });
      }
    } else if (line.trim()) {
      rows.push({ kind: "note", text: line.replace(/^\[|\]$/g, "") });
    }
  }
  // A note sits between paired lines (a missing final newline), not in a run.
  markChangedWords(rows.filter((row) => row.kind !== "note"));
  return rows;
}

const noNewline = { removed: "your file", added: "Rhizome's version", context: "either version" };

/** Pairs each run of removed lines with the added lines after it and marks
 * the words that differ, so a small edit in a long line stands out. */
function markChangedWords(rows: Row[]) {
  for (let i = 0; i < rows.length;) {
    let removedEnd = i;
    while (rows[removedEnd]?.kind === "removed") removedEnd++;
    let addedEnd = removedEnd;
    while (rows[addedEnd]?.kind === "added") addedEnd++;
    const pairs = Math.min(removedEnd - i, addedEnd - removedEnd);
    for (let k = 0; k < pairs; k++) {
      const before = rows[i + k] as Line;
      const after = rows[removedEnd + k] as Line;
      [before.changed, after.changed] = changedSpans(before.text, after.text);
    }
    i = Math.max(addedEnd, i + 1);
  }
}

function changedSpans(before: string, after: string): [Span, Span] {
  const a = before.match(/\w+|\s+|[^\w\s]/g) ?? [];
  const b = after.match(/\w+|\s+|[^\w\s]/g) ?? [];
  let prefix = 0;
  while (prefix < a.length && prefix < b.length && a[prefix] === b[prefix]) prefix++;
  let suffix = 0;
  while (
    suffix < a.length - prefix &&
    suffix < b.length - prefix &&
    a[a.length - 1 - suffix] === b[b.length - 1 - suffix]
  ) {
    suffix++;
  }
  const span = (tokens: string[]): Span => ({
    start: tokens.slice(0, prefix).join("").length,
    end: tokens.slice(0, tokens.length - suffix).join("").length,
  });
  return [span(a), span(b)];
}

// ponytail: highlights each line on its own, so a construct that spans lines
// (a fenced block, a block comment) colors only its marker lines; highlight
// whole hunks and split the HTML if that matters.
function highlight(text: string, language = "plaintext"): string {
  return hljs.highlight(text, { language, ignoreIllegals: true }).value;
}

/** Wraps characters `start` to `end` of highlighted HTML in <mark>, inside
 * the syntax spans, so a marked word keeps its color. */
function markRange(html: string, { start, end }: Span): string {
  const box = document.createElement("template");
  box.innerHTML = html;
  const walker = document.createTreeWalker(box.content, NodeFilter.SHOW_TEXT);
  const texts: Text[] = [];
  while (walker.nextNode()) texts.push(walker.currentNode as Text);
  let offset = 0;
  for (const text of texts) {
    const from = Math.max(start - offset, 0);
    const to = Math.min(end - offset, text.length);
    offset += text.length;
    if (from >= to) continue;
    const marked = text.splitText(from);
    marked.splitText(to - from);
    const mark = document.createElement("mark");
    marked.replaceWith(mark);
    mark.append(marked);
  }
  return box.innerHTML;
}

function Code({ row, language }: { row: Line; language?: string }) {
  const html = highlight(row.text, language);
  const { changed } = row;
  return (
    <code
      dangerouslySetInnerHTML={{
        __html: changed && changed.start < changed.end ? markRange(html, changed) : html,
      }}
    />
  );
}

const signs = { context: " ", removed: "−", added: "+" };

export const FileDiff = memo(function FileDiff({ path, diff }: { path: string; diff: string }) {
  const language = byExtension[path.slice(path.lastIndexOf(".") + 1).toLowerCase()];
  const rows = parse(diff);
  return (
    <div className="file-diff">
      <p className="file-diff-legend">
        <span className="file-diff-key" data-kind="removed">
          − In your file now
        </span>
        <span className="file-diff-key" data-kind="added">
          + In Rhizome's version
        </span>
      </p>
      <table>
        <thead>
          <tr>
            <th scope="col">Yours</th>
            <th scope="col">Rhizome</th>
            <th scope="col" aria-label="Change" />
            <th scope="col" aria-label="Line" />
          </tr>
        </thead>
        <tbody>
          {rows.map((row, index) =>
            row.kind === "gap" ? (
              <tr key={index} className="file-diff-gap">
                <td colSpan={4}>⋯</td>
              </tr>
            ) : row.kind === "note" ? (
              <tr key={index} className="file-diff-gap">
                <td colSpan={4}>{row.text}</td>
              </tr>
            ) : (
              <tr key={index} data-kind={row.kind}>
                <td className="file-diff-number">{row.old}</td>
                <td className="file-diff-number">{row.new}</td>
                <td
                  className="file-diff-sign"
                  aria-label={
                    row.kind === "context"
                      ? undefined
                      : row.kind === "removed"
                        ? "In your file now"
                        : "In Rhizome's version"
                  }
                >
                  {signs[row.kind]}
                </td>
                <td className="file-diff-code">
                  <Code row={row} language={language} />
                </td>
              </tr>
            ),
          )}
        </tbody>
      </table>
    </div>
  );
});
