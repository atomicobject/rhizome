import assert from "node:assert/strict";
import test from "node:test";
import {
  ASSERTIONS_PAGE_SIZE,
  assertionScopeKey,
  assertionWindowState,
  canonicalEvidencePaths,
  evidenceRowsForTable,
  windowDisclosure,
} from "../../templates/starters/ao-kb/module/views/knowledge/lib/assertion-window.ts";

test("AO KB assertion window matches KB bounding, coverage sort, print, and disclosure rules", () => {
  const large = assertionWindowState(250, ASSERTIONS_PAGE_SIZE);
  assert.equal(large.visibleCount, 40);
  assert.equal(large.limited, true);
  assert.equal(large.canStepMore, true);
  assert.equal(large.nextLimit, 80);

  const printing = assertionWindowState(250, ASSERTIONS_PAGE_SIZE, true);
  assert.equal(printing.visibleCount, 250);
  assert.equal(printing.limited, false);
  assert.equal(printing.showPager, false);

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
  assert.match(windowDisclosure(250, 40, true), /Showing 40 of 250 assertions/);
  assert.equal(windowDisclosure(250, 250, false), "Showing all 250 assertions.");
});
