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
} from "../../templates/starters/kb/module/views/knowledge/lib/assertion-window.ts";

test("assertionWindowState keeps small lists untouched and bounds large lists with reachable expansion", () => {
  const small = assertionWindowState(12, ASSERTIONS_PAGE_SIZE);
  assert.deepEqual(small, {
    effectiveLimit: 12,
    visibleCount: 12,
    remaining: 0,
    limited: false,
    expanded: false,
    canStepMore: false,
    nextStepCount: 0,
    nextLimit: 12,
    showPager: false,
  });

  const medium = assertionWindowState(65, ASSERTIONS_PAGE_SIZE);
  assert.equal(medium.visibleCount, 40);
  assert.equal(medium.remaining, 25);
  assert.equal(medium.limited, true);
  assert.equal(medium.canStepMore, false, "avoid a redundant step button when Show all covers the remainder");
  assert.equal(medium.showPager, true);

  const large = assertionWindowState(3958, ASSERTIONS_PAGE_SIZE);
  assert.equal(large.visibleCount, 40);
  assert.equal(large.remaining, 3918);
  assert.equal(large.limited, true);
  assert.equal(large.canStepMore, true);
  assert.equal(large.nextStepCount, ASSERTIONS_PAGE_STEP);
  assert.equal(large.nextLimit, 80);
  assert.equal(large.showPager, true);

  const expanded = assertionWindowState(3958, 3958);
  assert.equal(expanded.visibleCount, 3958);
  assert.equal(expanded.limited, false);
  assert.equal(expanded.expanded, true);
  assert.equal(expanded.showPager, true);

  const printing = assertionWindowState(3958, ASSERTIONS_PAGE_SIZE, true);
  assert.equal(printing.visibleCount, 3958);
  assert.equal(printing.limited, false);
  assert.equal(printing.showPager, false);
});

test("evidenceRowsForTable bounds non-coverage sorts, keeps full coverage sort, and defers to panel pair reads", () => {
  const rows = Array.from({ length: 120 }, (_, i) => ({ path: `assertions/a-${i}.md` }));

  assert.equal(evidenceRowsForTable(rows, 40, "updatedAt", false).length, 40);
  assert.equal(evidenceRowsForTable(rows, 40, "title", false).length, 40);
  assert.equal(evidenceRowsForTable(rows, 80, "kind", false).length, 80);
  assert.equal(evidenceRowsForTable(rows, 40, "sources", false).length, 120);
  assert.deepEqual(evidenceRowsForTable(rows, 40, "updatedAt", true), []);
  assert.deepEqual(evidenceRowsForTable(rows, 40, "sources", true), []);
});

test("canonicalEvidencePaths and assertionScopeKey prevent cache collisions and reset window on filter or sort change", () => {
  assert.deepEqual(
    canonicalEvidencePaths(["assertions/b.md", "assertions/a.md", "assertions/b.md"]),
    ["assertions/a.md", "assertions/b.md"],
  );

  const base = {
    find: "",
    concept: "",
    assertionKind: "",
    confidence: "",
    gap: "",
    product: "",
    match: "",
    compare: "",
    other: "",
    sortKey: "updatedAt",
    sortDirection: "desc",
  };
  assert.equal(assertionScopeKey(base), assertionScopeKey({ ...base }));
  for (const patch of [
    { find: "retry" },
    { concept: "concepts/order-intake.md" },
    { assertionKind: "rule" },
    { confidence: "high" },
    { gap: "assertion-no-concept" },
    { product: "alpha" },
    { match: "name" },
    { compare: "assertions/a.md" },
    { other: "assertions/b.md" },
    { sortKey: "title" },
    { sortDirection: "asc" },
  ]) {
    assert.notEqual(assertionScopeKey(base), assertionScopeKey({ ...base, ...patch }), JSON.stringify(patch));
  }

  assert.match(
    windowDisclosure(3958, 40, true),
    /Showing 40 of 3,958 assertions\. Search and filters cover all 3,958\. Choose Show all to use browser Find or print every citation\./,
  );
  assert.equal(windowDisclosure(3958, 3958, false), "Showing all 3,958 assertions.");
});
