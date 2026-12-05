import { cmp } from "./kinds.ts";

type TreeEntry = { name: string; path: string; kind: string };
type Tree = { entries: TreeEntry[] | null; truncated?: boolean; omitted?: number };

async function readTree(path: string): Promise<Tree> {
  const response = await fetch(`/api/v1/files/tree?path=${encodeURIComponent(path)}`);
  if (response.status === 404) return { entries: [] };
  if (!response.ok) throw new Error(`Could not list ${path}: HTTP ${response.status}`);
  return response.json();
}

/** Files waiting in the inbox, one folder deep, excluding hidden files and the README. */
export async function readInbox() {
  const top = await readTree("_inbox");
  const nested = await Promise.all(
    (top.entries ?? []).filter((entry) => entry.kind === "dir").map((entry) => readTree(entry.path)),
  );
  const trees = [top, ...nested];
  const files = trees
    .flatMap((tree) => tree.entries ?? [])
    .filter((entry) => entry.kind !== "dir" && entry.name !== "README.md" && !entry.name.startsWith("."))
    .map((entry) => ({ path: entry.path, note: entry.kind === "note" }))
    .sort((a, b) => cmp(a.path, b.path));
  const omitted = trees.reduce((sum, tree) => sum + (tree.omitted ?? 0), 0);
  const truncated = omitted > 0 || trees.some((tree) => tree.truncated);
  return { files, omitted, truncated };
}

export function inboxNotice(omitted: number) {
  return omitted
    ? `Inbox list incomplete. At least ${omitted} ${omitted === 1 ? "entry was" : "entries were"} omitted.`
    : "Inbox list incomplete.";
}
