import ReactMarkdown, { type Components } from "react-markdown";
import remarkGfm from "remark-gfm";

import { decodeURLFragment } from "../../lib/noteDeepLink";
import { notifyLocationChange } from "../locationStore";
import { buildNotesLocation } from "../notesRoute";

function chatFileHref(href: string) {
  if (!href || /^(?:[a-z][a-z0-9+.-]*:|\/\/)/i.test(href)) return null;

  try {
    const url = new URL(href, window.location.origin);

    if (url.origin !== window.location.origin) return null;

    const path = decodeURIComponent(url.pathname.slice(1));
    const fragment = decodeURLFragment(url.hash);
    const line = /^#L([1-9]\d*)(?:-L?\d+)?$/.exec(fragment)?.[1];

    if (line && !url.search && path)
      return `/explorer?${new URLSearchParams({ file: path, line })}`;

    if (!/\.md$/i.test(path)) return null;

    return buildNotesLocation({
      selection: { kind: "all" },
      note: path,
      query: url.search.slice(1),
      fragment,
    });
  } catch {
    return null;
  }
}

const REMARK_PLUGINS = [remarkGfm];

const COMPONENTS: Components = {
  a: ({ node: _node, href, ...props }) => {
    const target = chatFileHref(href ?? "");

    if (!target) return <a {...props} href={href} />;

    return (
      <a
        {...props}
        href={target}
        onClick={(event) => {
          if (
            event.button !== 0 ||
            event.metaKey ||
            event.ctrlKey ||
            event.shiftKey ||
            event.altKey
          )
            return;

          event.preventDefault();
          window.history.pushState({}, "", target);
          notifyLocationChange();
        }}
      />
    );
  },
  table: ({ node: _node, ...props }) => (
    <div className="assistant-table">
      <table {...props} />
    </div>
  ),
};

/** An agent's Markdown answer, with GitHub tables, in the chat pane or on the Agent page. */
export function AssistantMarkdown({ children }: { children: string }) {
  return (
    <ReactMarkdown remarkPlugins={REMARK_PLUGINS} components={COMPONENTS}>
      {children}
    </ReactMarkdown>
  );
}
