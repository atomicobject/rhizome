import type { GraphResponse } from "../api/types";
import { encodeURLFragment } from "../lib/noteDeepLink";
import { NOTES_ROOT_PATH } from "./notesRoute";

export function isNoteTarget(path: string, kind?: string): boolean {
  if (kind) return ["note", "section", "embedded"].includes(kind.toLowerCase());
  const barePath = path.split("#", 1)[0] || path;

  return /\.(?:md|html?)$/i.test(barePath);
}

function noteHref(path: string) {
  const hashIndex = path.indexOf("#");
  const notePath = hashIndex >= 0 ? path.slice(0, hashIndex) : path;
  const noteHash = hashIndex >= 0 ? path.slice(hashIndex) : "";

  return `${NOTES_ROOT_PATH}?${new URLSearchParams({ note: notePath })}${encodeURLFragment(noteHash)}`;
}

/** Where a file opens: a note in Notes, and anything else beside its graph. */
export const explorerHref = (path: string, kind?: string) =>
  isNoteTarget(path, kind) ? noteHref(path) : `/explorer?${new URLSearchParams({ file: path })}`;

export function openNoteWorkspace(path: string) {
  window.history.pushState({}, "", noteHref(path));
  window.dispatchEvent(new PopStateEvent("popstate"));
}

export function explorerFileFromLocation(search: string): { path: string; line?: number } | null {
  const params = new URLSearchParams(search);
  const path = params.get("file")?.trim();

  if (!path) return null;
  const parsedLine = Number(params.get("line"));

  return {
    path,
    line: Number.isInteger(parsedLine) && parsedLine > 0 ? parsedLine : undefined,
  };
}

/**
 * What the folder view's counts cover. The graph can hold only part of a large
 * vault, so its note counts can run below Overview's; say so when it does.
 */
export function folderCoverage(graph: GraphResponse) {
  const fmt = (count: number) => count.toLocaleString("en-US");
  const notes = graph.nodes.filter((node) => node.kind === "note").length;
  const files = graph.nodes.filter((node) => node.kind === "code").length;
  const counts = `Counts cover the ${fmt(notes)} notes and ${fmt(files)} code files in the graph`;

  return graph.truncated
    ? `${counts}, the best-connected part of the vault, so Overview can count more notes.`
    : `${counts}.`;
}
