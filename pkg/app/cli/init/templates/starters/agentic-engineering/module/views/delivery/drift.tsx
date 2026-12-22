// Upkeep › Drift: every story by its written status against the work that included it. A cell is a
// set; picking one lists its stories, and Review these carries exactly that set into Settle.
import type { ReactNode } from "react";
import { Empty, usePageNavigation, useViewParams } from "@rhizome/kit";
import { driftGrid, pickedCell } from "./lib/model.mjs";
import type { Context } from "./data.tsx";
import { StoryList, bySpec, useStorySelection } from "./stories.tsx";
import { StoryMark, plural } from "./parts.tsx";

export const STATUS_LABEL: Record<string, string> = {
  draft: "Draft",
  ready: "Ready",
  satisfied: "Satisfied",
};
const HISTORY_LABEL: Record<string, string> = {
  open: "No effort",
  "in-flight": "In flight",
  delivered: "Completed effort",
};

/** A cell's name in a sentence: "Ready in a completed effort", "Draft with no effort". */
export const cellName = (row: string, col: string) =>
  `${STATUS_LABEL[row] ?? row} ${col === "open" ? "with no effort" : col === "in-flight" ? "in flight" : "in a completed effort"}`;

/** The counts as a table. The cells to settle are ruled, since those disagree with the evidence. */
function Matrix({ ctx, cell }: { ctx: Context; cell: string | null }) {
  const nav = usePageNavigation();
  const grid = driftGrid(ctx);
  const review = (r: string, c: string) => grid.drift.some(([dr, dc]) => dr === r && dc === c);
  return (
    <table className="aed-matrix">
      <caption>
        <b>{plural(grid.total, "story", "stories")}</b> by their written status and the work that
        included them. The outlined counts are the ones to settle.
      </caption>
      <thead>
        <tr>
          <th scope="col">Written status</th>
          {grid.cols.map((c) => (
            <th key={c} scope="col">
              {HISTORY_LABEL[c]}
            </th>
          ))}
        </tr>
      </thead>
      <tbody>
        {grid.rows.map((r) => (
          <tr key={r}>
            <th scope="row">
              <StoryMark state={r} /> {STATUS_LABEL[r]}
            </th>
            {grid.cols.map((c) => {
              const n = grid.cells[r][c].length;
              return (
                <td key={c}>
                  <button
                    type="button"
                    data-review={(review(r, c) && n > 0) || undefined}
                    aria-pressed={cell === `${r}:${c}`}
                    aria-label={`${n} ${cellName(r, c).toLowerCase()}`}
                    disabled={!n}
                    onClick={() => nav.setViewParams({ cell: `${r}:${c}`, story: null })}
                  >
                    {n}
                  </button>
                </td>
              );
            })}
          </tr>
        ))}
      </tbody>
    </table>
  );
}

export function DriftTab({ ctx, partial }: { ctx: Context; partial?: ReactNode }) {
  const params = useViewParams();
  const nav = usePageNavigation();
  const grid = driftGrid(ctx);
  // With no cell chosen, the largest set to review is open, so the page lists stories rather than
  // ending at the matrix.
  const largest = [...grid.drift].sort(
    ([r1, c1], [r2, c2]) => grid.cells[r2][c2].length - grid.cells[r1][c1].length,
  )[0];
  const picked = pickedCell(ctx, params.cell ?? (largest ? largest.join(":") : null));
  const ids = picked?.ids ?? [];
  const selection = useStorySelection(ctx, ids);
  const name = picked ? cellName(picked.row, picked.col).toLowerCase() : "";
  return (
    <StoryList
      ctx={ctx}
      label={picked ? cellName(picked.row, picked.col) : "Stories"}
      ids={ids}
      selection={selection}
      partial={partial}
      answer={
        <>
          <Matrix ctx={ctx} cell={picked?.cell ?? null} />
          {picked?.review && ids.length > 0 && (
            <p className="aed-under">
              {ids.length === 1 ? "It landed, but its" : "These landed, but their"} spec still says{" "}
              {STATUS_LABEL[picked.row].toLowerCase()}.{" "}
              <button
                type="button"
                className="aed-text-button"
                onClick={() =>
                  nav.setViewParams({
                    tab: "settle",
                    cell: picked.cell,
                    story: selection.selected || null,
                  })
                }
              >
                {ids.length === 1 ? "Review it" : `Review these ${ids.length}`}
              </button>
            </p>
          )}
        </>
      }
      leaf={{ params: picked?.review ? { cell: picked.cell } : undefined }}
      head={
        picked ? (
          <>
            <b>{ids.length}</b> {name}, in {plural(bySpec(ctx, ids).length, "spec")}
          </>
        ) : (
          "Pick a count above to list its stories"
        )
      }
    >
      {!ids.length && (
        <Empty title={picked ? `No story is ${name}` : "Every story agrees with its efforts"}>
          Pick any count above to list the stories behind it.
        </Empty>
      )}
    </StoryList>
  );
}
