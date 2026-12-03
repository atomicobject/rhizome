import { useCallback } from "react";

import { buildNoteWebHref } from "../lib/content";
import type { NoteTarget } from "../lib/noteTarget";
import { HTMLNoteViewer } from "./HTMLNoteViewer";

/** The canonical note route with `bare` removed, so links leave bare mode. */
function applicationHrefFor(target: string | NoteTarget): string {
  const url = new URL(buildNoteWebHref(target), "http://rhizome.invalid");
  url.searchParams.delete("bare");

  return `${url.pathname}${url.search}${url.hash}`;
}

/**
 * Chrome-free HTML note page: the isolated viewer fills the window. Navigation
 * out of the document goes to the full Rhizome note route, so links and
 * generated downloads keep their parent-controlled behavior.
 */
export function BareHTMLNote({ path, query, fragment }: NoteTarget) {
  const onNavigate = useCallback((nextTarget: string, beside: boolean) => {
    const href = applicationHrefFor(nextTarget);

    if (beside) window.open(href, "_blank", "noopener,noreferrer");
    else window.location.assign(href);
  }, []);

  return (
    <main className="bare-html-note">
      <HTMLNoteViewer
        path={path}
        query={query}
        fragment={fragment}
        visible
        bare
        applicationHref={applicationHrefFor({ path, query, fragment })}
        onNavigate={onNavigate}
      />
    </main>
  );
}
