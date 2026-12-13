import test from "node:test";
import assert from "node:assert/strict";
import { changeMode } from "../../templates/starters/kb/module/views/knowledge/lib/explore.ts";
import { joinPath, step } from "../../templates/starters/kb/module/views/knowledge/boards/model.ts";

function switchTo(params, mode) {
  const next = { ...params, ...changeMode(params, mode, outline) };
  return Object.fromEntries(Object.entries(next).filter(([, value]) => value !== null));
}

const area = "areas/Orders.md";
const concept = "concepts/Order status.md";
const common = { product: "shop", dots: 150 };
const outline = {
  areas: [{ id: area, childIds: [], conceptIds: [concept] }],
  concepts: [{ id: concept, byKind: { question: 1 } }],
};

test("Explore carries the deepest board place through every mode and clears local filters", () => {
  const board = joinPath([step.area(area), step.concept(concept), step.kind("question")]);
  const atlas = switchTo({ mode: "boards", ...common, board }, "atlas");
  assert.deepEqual(atlas, { mode: "atlas", ...common, concept });
  const strata = switchTo(
    { ...atlas, from: "2026-02", nbhd: "active", quarters: "kind" },
    "strata",
  );
  assert.deepEqual(strata, { mode: "strata", ...common, concept });
  const structure = switchTo(
    { ...strata, to: "2026-02-18", compressed: true, source: "receipt" },
    "structure",
  );
  assert.deepEqual(structure, { mode: "structure", ...common, concept });
  assert.deepEqual(switchTo({ ...structure, focus: "assertions/Sent.md" }, "boards"), {
    mode: "boards",
    ...common,
    board: step.concept(concept),
  });
});

test("an area stays selected across modes and a top-level board clears it", () => {
  const boards = switchTo({ ...common, mode: "strata", area }, "boards");
  assert.equal(boards.board, step.area(area));
  const path = joinPath([boards.board, step.group("concepts", "A")]);
  assert.deepEqual(switchTo({ ...boards, board: path }, "structure"), {
    ...common,
    mode: "structure",
    area,
  });
  assert.deepEqual(switchTo({ ...boards, board: "" }, "atlas"), { ...common, mode: "atlas" });
});
