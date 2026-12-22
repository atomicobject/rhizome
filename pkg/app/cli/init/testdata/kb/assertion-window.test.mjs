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
  assert.deepEqual(assertionWindowState(12, ASSERTIONS_PAGE_SIZE), {
    effectiveLimit: 12,
    limited: false,
    nextLimit: 12,
  });
  // The step after the first page never runs past the end.
  assert.deepEqual(assertionWindowState(65, ASSERTIONS_PAGE_SIZE), {
    effectiveLimit: 40,
    limited: true,
    nextLimit: 65,
  });
  assert.deepEqual(assertionWindowState(3958, ASSERTIONS_PAGE_SIZE), {
    effectiveLimit: 40,
    limited: true,
    nextLimit: 40 + ASSERTIONS_PAGE_STEP,
  });
  assert.deepEqual(assertionWindowState(3958, 3958), {
    effectiveLimit: 3958,
    limited: false,
    nextLimit: 3958,
  });
  // Printing takes every row, whatever has been scrolled to.
  assert.deepEqual(assertionWindowState(3958, ASSERTIONS_PAGE_SIZE, true), {
    effectiveLimit: 3958,
    limited: false,
    nextLimit: 3958,
  });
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

  assert.equal(
    windowDisclosure(3958, 40, true),
    "Showing 40 of 3,958 assertions. The rest load as you scroll.",
  );
  assert.equal(windowDisclosure(3958, 3958, false), "3,958 assertions.");
  assert.equal(windowDisclosure(1, 1, false), "1 assertion.");
});
