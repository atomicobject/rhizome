import assert from "node:assert/strict";
import test from "node:test";
import {
  ASSERTIONS_PAGE_SIZE,
  ASSERTIONS_PAGE_STEP,
  assertionScopeKey,
  assertionWindowState,
  canonicalEvidencePaths,
  evidenceRowsForTable,
  windowDisclosure,
} from "../../templates/starters/ao-kb/module/views/knowledge/lib/assertion-window.ts";

test("AO KB assertion window matches KB bounding, coverage sort, print, and disclosure rules", () => {
  assert.deepEqual(assertionWindowState(250, ASSERTIONS_PAGE_SIZE), {
    effectiveLimit: 40,
    limited: true,
    nextLimit: 40 + ASSERTIONS_PAGE_STEP,
  });
  // Printing takes every row, whatever has been scrolled to.
  assert.deepEqual(assertionWindowState(250, ASSERTIONS_PAGE_SIZE, true), {
    effectiveLimit: 250,
    limited: false,
    nextLimit: 250,
  });

  const rows = Array.from({ length: 100 }, (_, i) => ({ path: `assertions/a-${i}.md` }));
  assert.equal(evidenceRowsForTable(rows, 40, "updatedAt", false).length, 40);
  assert.equal(evidenceRowsForTable(rows, 40, "sources", false).length, 100);
  assert.deepEqual(canonicalEvidencePaths(["b", "a", "b"]), ["a", "b"]);
  assert.notEqual(
    assertionScopeKey({
      find: "",
      concept: "",
      assertionKind: "",
      confidence: "",
      gap: "",
      product: "",
      sortKey: "updatedAt",
      sortDirection: "desc",
    }),
    assertionScopeKey({
      find: "",
      concept: "concepts/timetable.md",
      assertionKind: "",
      confidence: "",
      gap: "",
      product: "",
      sortKey: "updatedAt",
      sortDirection: "desc",
    }),
  );
  assert.equal(
    windowDisclosure(250, 40, true),
    "Showing 40 of 250 assertions. The rest load as you scroll.",
  );
  assert.equal(windowDisclosure(250, 250, false), "250 assertions.");
});
