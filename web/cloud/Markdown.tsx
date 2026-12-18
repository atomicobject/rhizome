import { useMemo } from "react";
import type { Components } from "react-markdown";
import type { PluggableList } from "unified";
import { visit } from "unist-util-visit";
import type { Root, PhrasingContent } from "mdast";
import { Markdown } from "../src/components/markdown/Markdown";
import { type Entry, type Open, type OutlineHeading } from "./Browse";

function stripFrontmatter(text: string): string {
  const clean = text.replace(/^\uFEFF/, "");

  if (!clean.startsWith("---\n") && !clean.startsWith("---\r\n")) return clean;
  const close = clean.search(/\r?\n---(?:\r?\n|$)/);

  return close > 0 ? clean.slice(close).replace(/^\r?\n---(?:\r?\n|$)/, "") : clean;
}

/** Extract ATX headings from Markdown (skipping frontmatter and fenced code) for the Outline tab. */
export function extractHeadings(text: string): OutlineHeading[] {
  const body = stripFrontmatter(text);
  const headings: OutlineHeading[] = [];
  let fence: string | null = null;

  for (const line of body.split(/\r?\n/)) {
    const fenceMatch = /^[ \t]*(`{3,}|~{3,})/.exec(line);

    if (fenceMatch) {
      const marker = fenceMatch[1][0];

      if (!fence) fence = marker;
      else if (fence === marker) fence = null;
      continue;
    }

    if (fence) continue;
    const match = /^(#{1,6})\s+(.+?)\s*#*\s*$/.exec(line);

    if (!match) continue;
    const title = match[2].trim();

    if (!title) continue;
    headings.push({
      id: `cloud-heading-${headings.length}`,
      level: match[1].length,
      title,
    });
  }

  return headings;
}

function wikiLinks() {
  return (root: Root) => {
    visit(root, "text", (node, index, parent) => {
      if (
        !parent ||
        index === undefined ||
        parent.type === "link" ||
        parent.type === "linkReference"
      )
        return;
      const parts: PhrasingContent[] = [];
      let start = 0;

      for (const item of node.value.matchAll(/\[\[([^\]\n|]+)(?:\|([^\]\n]+))?\]\]/g)) {
        parts.push(
          { type: "text", value: node.value.slice(start, item.index) },
          { type: "link", url: item[1], children: [{ type: "text", value: item[2] || item[0] }] },
        );
        start = item.index + item[0].length;
      }

      if (!start) return;
      parts.push({ type: "text", value: node.value.slice(start) });
      parent.children.splice(index, 1, ...parts);

      return index + parts.length;
    });
  };
}

function headingIds() {
  return (root: Root) => {
    let index = 0;

    visit(root, "heading", (node) => {
      node.data = {
        ...node.data,
        hProperties: {
          ...node.data?.hProperties,
          id: `cloud-heading-${index++}`,
        },
      };
    });
  };
}

const CLOUD_REMARK_PLUGINS: PluggableList = [wikiLinks, headingIds];

// Keep href intact so internal wikilinks/relative paths reach the custom `a` resolver;
// the custom `a` renderer never emits an <a> element and rejects all external/script URLs.
const keepUrl = (url: string) => url;

export function Document({
  notes,
  handle,
  body,
  open,
}: {
  notes: Entry[];
  handle: string;
  body: string;
  open: Open;
}) {
  const source = useMemo(() => notes.find((n) => n.handle === handle), [notes, handle]);

  const targets = useMemo(() => {
    const linked = new Set(source?.links);

    return notes.filter((n) => linked.has(n.handle));
  }, [notes, source]);

  const markdownBody = useMemo(() => stripFrontmatter(body), [body]);

  const components = useMemo<Components>(() => {
    function resolve(href: string) {
      if (!source || !href || /^(?:[a-z]+:|\/\/)/i.test(href)) return;
      let path: string;
      let name: string;

      try {
        path = decodeURIComponent(
          new URL(href, "https://vault.invalid/" + source.path).pathname.slice(1),
        );
        name = decodeURIComponent(href.split("#")[0]);
      } catch {
        return;
      }

      const exact = targets.find((n) => n.path === path || n.path === path + ".md");

      if (exact) return exact;

      const matches = targets.filter(
        (n) =>
          n.title === name ||
          n.path === name ||
          n.path === name + ".md" ||
          n.path.endsWith("/" + name + ".md"),
      );

      return matches.length === 1 ? matches[0] : undefined;
    }

    return {
      a: ({ href, children }) => {
        const target = resolve(href ?? "");

        return target ? (
          <button
            type="button"
            className="note-link"
            onClick={(event) => open(target, { beside: event.metaKey || event.ctrlKey })}
          >
            {children}
          </button>
        ) : (
          <>{children}</>
        );
      },
      // Keep untrusted repository content strictly inert: no external images, no raw SVG HTML.
      img: ({ alt }) => <>{alt}</>,
      code: ({ node: _node, className, children, ...props }) => (
        <code className={className} {...props}>
          {children}
        </code>
      ),
      pre: ({ node: _node, children, ...props }) => <pre {...props}>{children}</pre>,
      input: ({ checked }) => <span>{checked ? "☑" : "☐"}</span>,
    };
  }, [source, targets, open]);

  return (
    <div className="ontology-markdown markdown cloud-prose">
      <Markdown urlTransform={keepUrl} remarkPlugins={CLOUD_REMARK_PLUGINS} components={components}>
        {markdownBody}
      </Markdown>
    </div>
  );
}
