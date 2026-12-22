import { X } from "lucide-react";

import { Leaf, type LeafProps } from "./ledger";

/** "planner.go", and a note's name without its extension. */
export const fileName = (path: string) => (path.split("/").at(-1) ?? "").replace(/\.md(?=#|$)/, "");

/** A file beside the graph, in any state: its name, a way to close it, and what is known of it. */
export function FileLeaf({
  path,
  onClose,
  ...leaf
}: { path: string; onClose: () => void } & Omit<LeafProps, "title" | "aside" | "what">) {
  return (
    <Leaf
      {...leaf}
      what="this file"
      title={fileName(path)}
      // A file's name is not a note's, so it keeps the interface face.
      sentence={!path.endsWith(".md")}
      aside={
        <button
          type="button"
          className="notes-right-rail__close"
          aria-label="Close file details"
          title="Close file details"
          onClick={onClose}
        >
          <X size={16} strokeWidth={1.5} aria-hidden="true" />
        </button>
      }
    />
  );
}
