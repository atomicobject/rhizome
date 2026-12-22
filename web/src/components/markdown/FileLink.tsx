import type { ComponentProps } from "react";

import { InlineChip } from "../chat/InlineChip";
import { notifyLocationChange } from "../locationStore";
import { buildNotesLocation } from "../notesRoute";

/** Opens an address of this app in place; a modified click keeps the browser's own way. */
export function AppLink({ href, ...props }: ComponentProps<"a"> & { href: string }) {
  return (
    <a
      {...props}
      href={href}
      onClick={(event) => {
        if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey)
          return;

        event.preventDefault();
        window.history.pushState({}, "", href);
        notifyLocationChange();
      }}
    />
  );
}

/** Where a repository file opens: a note in Notes, anything else in the code explorer. */
export function fileHref(path: string, line?: string) {
  return /\.md$/i.test(path) && !line
    ? buildNotesLocation({ selection: { kind: "all" }, note: path })
    : `/explorer?${new URLSearchParams({ file: path, ...(line && { line }) })}`;
}

/** A repository file named in a message, as a link that reads as part of the sentence. */
export function FileLink({ path, line, href }: { path: string; line?: string; href?: string }) {
  const name = path.split("/").pop() || path;

  return (
    <AppLink href={href ?? fileHref(path, line)} className="inline-chip-link" title={path}>
      <InlineChip kind="file" label={line ? `${name}:${line}` : name} />
    </AppLink>
  );
}
