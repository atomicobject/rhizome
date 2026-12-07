import assert from "node:assert/strict";
import test from "node:test";
import { observations } from "../../templates/starters/kb/module/views/knowledge/lib/knowledge.ts";

const assertion = (path, extra = {}) => ({
  path,
  kbId: path,
  title: path,
  ref: { notePath: path, kind: "NOTE" },
  content: "A claim.",
  concepts: [],
  sourcesSection: { citations: [{ recordedLink: "[[s]]", sources: [{ path: "s.md" }] }] },
  ...extra,
});
const data = {
  assertion: [assertion("a.md", { frontmatterSupports: ["rule-42", "missing-id"] })],
  source: [{ path: "s.md", kbId: "s", title: "s", ref: { notePath: "s.md", kind: "NOTE" }, content: "", extractedAssertionIds: [] }],
  concept: [],
  artifact: [],
  conflictRegistry: [],
};
const dangling = (groups) =>
  groups["Dangling declared references"].map((o) => o.basis.match(/: (\S+) is unresolved/)[1]);

test("observations leaves out declared targets that resolve outside the Markdown roots", () => {
  assert.deepEqual(dangling(observations(data, "2026-12-06")), ["rule-42", "missing-id"]);
  assert.deepEqual(
    dangling(observations(data, "2026-12-06", (raw) => raw === "rule-42")),
    ["missing-id"],
  );
});
