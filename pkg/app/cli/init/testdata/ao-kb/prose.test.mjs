import assert from "node:assert/strict";
import test from "node:test";
import { inlineText } from "../../templates/starters/ao-kb/module/views/knowledge/lib/prose.ts";
import {
  collapseContradictions,
  makeResolver,
} from "../../templates/starters/ao-kb/module/views/knowledge/lib/relations.ts";
import { manyOf, plainNote } from "../../templates/starters/ao-kb/module/views/knowledge/lib/labels.ts";

const resolve = makeResolver([
  { key: "concepts/cancellation.md", notePath: "concepts/cancellation.md", aoId: "cpt-1" },
  { key: "assertions/fee.md", notePath: "assertions/fee.md", aoId: "a-1" },
]);

test("inline field values preserve prose and only interpret AO wikilinks", () => {
  const text =
    "Context: [[cancellation|cancellation policy]], [[a-1]] and [[missing|guardian policy]].";
  assert.deepEqual(inlineText(text, resolve), [
    { kind: "text", text: "Context: " },
    { kind: "link", label: "cancellation policy", path: "concepts/cancellation.md" },
    { kind: "text", text: ", " },
    { kind: "link", label: "a-1", path: "assertions/fee.md" },
    { kind: "text", text: " and " },
    { kind: "unresolved", label: "guardian policy", target: "missing" },
    { kind: "text", text: "." },
  ]);
  const literal = "<script>literal</script> **literal**";
  assert.deepEqual(inlineText(literal, resolve), [{ kind: "text", text: literal }]);
  assert.deepEqual(inlineText("[[not closed", resolve), [{ kind: "text", text: "[[not closed" }]);
});

test("record display collapses a symmetric contradiction without losing other directions", () => {
  const edge = (from, rel, to) => ({ from, rel, to, declaredBy: [] });
  const first = edge("fee", "contradicts", "free");
  assert.deepEqual(
    collapseContradictions([
      first,
      edge("free", "contradicts", "fee"),
      edge("fee", "supports", "free"),
      edge("free", "supports", "fee"),
    ]),
    [
      { edge: first, bothEnds: true },
      { edge: edge("fee", "supports", "free"), bothEnds: false },
      { edge: edge("free", "supports", "fee"), bothEnds: false },
    ],
  );
  assert.deepEqual(collapseContradictions([first]), [{ edge: first, bothEnds: false }]);
});

test("a line a script wrote reads as words: record names, days, and no field names", () => {
  const nameOf = (target) => ({ "same-day-free": "Same-day cancellation is free" })[target];
  assert.equal(
    plainNote(
      "graphSyncedAt 2026-10-21T10:00:00Z is older than [[same-day-free]] updatedAt 2026-11-03T09:00:00Z",
      nameOf,
    ),
    "synced Oct 21, before “Same-day cancellation is free” changed on Nov 3",
  );
  assert.equal(
    plainNote("one source, and [[claims/late-fee]] disputes it since 2026-11-03T09:00:00Z", nameOf),
    "one source, and “late fee” disputes it since Nov 3",
  );
  assert.equal(plainNote("tied on authority and date", nameOf), "tied on authority and date");
});

test("a band of one kind is named in the plural", () => {
  assert.deepEqual(["Agent", "Boundary", "Status", "Survey", "Non user"].map(manyOf), [
    "Agents",
    "Boundaries",
    "Statuses",
    "Surveys",
    "Non users",
  ]);
});
