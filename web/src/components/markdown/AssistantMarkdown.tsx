import { type ComponentProps, createContext, memo, useContext } from "react";
import ReactMarkdown, { type Components } from "react-markdown";
import remarkGfm from "remark-gfm";

import { isString } from "../../api/parse";
import { decodeURLFragment } from "../../lib/noteDeepLink";
import { repoPath } from "../chat/messageTokens";
import { buildNotesLocation } from "../notesRoute";
import { AppLink, fileHref, FileLink } from "./FileLink";

type FileTarget = { href: string; path: string; line?: string };

/** The repository file a link names, and where this app opens it. */
function fileTarget(href: string): FileTarget | null {
  if (!href || /^(?:[a-z][a-z0-9+.-]*:|\/\/)/i.test(href)) return null;

  try {
    const url = new URL(href, window.location.origin);

    if (url.origin !== window.location.origin) return null;
    const path = decodeURIComponent(url.pathname.slice(1));

    if (!/\.md$/i.test(path)) {
      // A rooted address is this app's own, such as /api/export.json.
      const file = href.startsWith("/") ? null : repoPath(path);

      return file && !url.search && !url.hash
        ? { ...file, href: fileHref(file.path, file.line) }
        : null;
    }

    const fragment = decodeURLFragment(url.hash);
    const line = /^#L([1-9]\d*)(?:-L?\d+)?$/.exec(fragment)?.[1];

    if (line && !url.search)
      return { path, line, href: `/explorer?${new URLSearchParams({ file: path, line })}` };

    return {
      path,
      href: buildNotesLocation({
        selection: { kind: "all" },
        note: path,
        query: url.search.slice(1),
        fragment,
      }),
    };
  } catch {
    return null;
  }
}

const REMARK_PLUGINS = [remarkGfm];

/** Whether the text is already inside a link, which cannot hold another. */
const InLink = createContext(false);

function Code({ children, ...props }: ComponentProps<"code">) {
  const linked = useContext(InLink);
  const file = !linked && isString(children) && !props.className ? repoPath(children) : null;

  return file ? <FileLink {...file} /> : <code {...props}>{children}</code>;
}

const COMPONENTS: Components = {
  a: ({ node: _node, href, children, ...props }) => {
    const target = fileTarget(href ?? "");

    if (!target)
      return (
        <a {...props} href={href}>
          <InLink value={true}>{children}</InLink>
        </a>
      );

    // A link that only names its file reads as that file; other text keeps its words.
    const name = target.path.split("/").pop();
    const names = isString(children) && [target.path, name].includes(children);

    return names ? (
      <FileLink {...target} />
    ) : (
      <AppLink {...props} href={target.href}>
        <InLink value={true}>{children}</InLink>
      </AppLink>
    );
  },
  code: ({ node: _node, ...props }) => <Code {...props} />,
  table: ({ node: _node, ...props }) => (
    <div className="assistant-table">
      <table {...props} />
    </div>
  ),
};

/** An agent's Markdown, with GitHub tables, and the files it names as links. */
export const AssistantMarkdown = memo(function AssistantMarkdown({
  children,
}: {
  children: string;
}) {
  return (
    <ReactMarkdown remarkPlugins={REMARK_PLUGINS} components={COMPONENTS}>
      {children}
    </ReactMarkdown>
  );
});
