import { useMemo, useState } from "react";

import { diffLines, UnifiedDiff } from "./UnifiedDiff";

/** Lines drawn at first. One change can rewrite a whole file, and moving between files stays quick. */
const SHOWN = 400;

/** How many lines a file gains and loses, such as "+12 −3". */
export function DiffStat({ diff }: { diff?: string }) {
  const { added, removed } = useMemo(() => {
    const kinds = diffLines(diff ?? "").map((line) => line.kind);

    return {
      added: kinds.filter((kind) => kind === " is-add").length,
      removed: kinds.filter((kind) => kind === " is-remove").length,
    };
  }, [diff]);

  if (!added && !removed) return null;

  return (
    <span className="diff-stat">
      <span aria-hidden="true">
        {added > 0 && `+${added}`} {removed > 0 && `−${removed}`}
      </span>
      <span className="sr-only">
        {added} added, {removed} removed
      </span>
    </span>
  );
}

/** One file's diff in a leaf: long lines wrap, and a very long diff shows its start first. */
export function FileDiff({ diff }: { diff: string }) {
  const [all, setAll] = useState(false);
  const lines = useMemo(() => diff.split("\n"), [diff]);
  const cut = !all && lines.length > SHOWN;

  return (
    <div className="file-diff">
      <UnifiedDiff
        className="unified-diff--wrap"
        diff={cut ? lines.slice(0, SHOWN).join("\n") : diff}
      />
      {cut && (
        <button type="button" className="rz-text-button" onClick={() => setAll(true)}>
          Show all {lines.length.toLocaleString()} lines
        </button>
      )}
    </div>
  );
}
