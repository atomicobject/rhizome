// Run with: node --test lib/requests.test.mjs
import assert from "node:assert/strict";
import test from "node:test";
import {
  READ_GUARD,
  WRITE_GUARD,
  applyPreview,
  closeEffort,
  fixRecord,
  fixRecords,
  locator,
  modelRequest,
  openEffort,
  owedCheck,
  owedChecksOn,
  request,
  reviewChange,
  reviewStory,
  settleStories,
} from "../../templates/starters/agentic-engineering/module/views/delivery/lib/requests.mjs";

const effort = { id: "EFF-1", title: "Harbor", path: "docs/efforts/harbor.md" };

test("a locator names id, title, path and the ref of a branch-only record", () => {
  assert.equal(locator(effort), 'EFF-1 "Harbor" (docs/efforts/harbor.md)');
  assert.equal(
    locator({ path: "docs/efforts/x.md", ref: "feat/x" }),
    "(docs/efforts/x.md at feat/x)",
  );
  assert.equal(locator({}), "(unnamed record)");
});

test("every request names the skill route and a guard", () => {
  const text = request({ route: "status", ask: "Summarize." });
  assert.match(text, /^Use the agentic-engineering skill, route status\. Summarize\./);
  assert.ok(text.endsWith(`Guard: ${READ_GUARD}`));
});

test("record-changing requests carry the write guard and list every record", () => {
  const text = settleStories(
    [
      { id: "SPEC-1-US1", path: "docs/specs/a.md" },
      { id: "SPEC-1-US2", path: "docs/specs/a.md" },
    ],
    "SPEC-1",
    "EFF-1 froze both and is complete on main",
  );
  assert.match(text, /route settle/);
  assert.match(text, /these 2 stories/);
  assert.match(text, /- SPEC-1-US1 \(docs\/specs\/a\.md\)\n- SPEC-1-US2/);
  assert.match(text, /Scope: SPEC-1/);
  assert.ok(text.includes(WRITE_GUARD));
  assert.match(closeEffort(effort), /effort-close/);
});

test("a group's one request names every record or check in it, and one item asks as its row would", () => {
  const other = { id: "EFF-2", title: "Quay", path: "docs/efforts/quay.md" };
  const fix = fixRecords([effort, other], "record the pull request.", "close");
  assert.match(fix, /Fix these 2 records/);
  assert.match(fix, /- EFF-1 "Harbor" \(docs\/efforts\/harbor\.md\)\n- EFF-2 "Quay"/);
  assert.ok(fix.includes(WRITE_GUARD));
  assert.equal(fixRecords([effort], "x", "close"), fixRecord(effort, "x", "close"));
  const owed = owedChecksOn(effort, ["Click through setup", "Run the soak"]);
  assert.match(owed, /the 2 owed checks/);
  assert.match(owed, /"Click through setup"; "Run the soak"/);
  assert.equal(owedChecksOn(effort, ["Run the soak"]), owedCheck(effort, "Run the soak", null));
});

test("review requests stay read-only and name the pull request", () => {
  const text = reviewChange({ ...effort, ref: "feat/harbor" }, "#12");
  assert.match(text, /pull request #12/);
  assert.match(text, /do not merge/);
  assert.doesNotMatch(text, /plan-approved-by/);
});

test("open effort puts the spec before its stories", () => {
  const text = openEffort([{ id: "SPEC-1-US3" }], { id: "SPEC-1", path: "docs/specs/a.md" });
  assert.match(text, /Records:\n- SPEC-1 \(docs\/specs\/a\.md\)\n- SPEC-1-US3/);
});

test("a previewed write lists the exact edits and asks for dry-run false", () => {
  const text = applyPreview(
    "effort-close",
    { effort: "EFF-1" },
    [{ path: "docs/efforts/harbor.md", summary: "status planned → complete" }],
    "close",
  );
  assert.match(text, /effort-close with \{"effort":"EFF-1"\} and dry-run false/);
  assert.match(text, /these 1 edits:\n- docs\/efforts\/harbor\.md: status planned → complete/);
});

test("a preview's plan fingerprint travels with the apply request", () => {
  const text = applyPreview(
    "settle",
    { stories: ["SPEC-1-US1"] },
    [{ path: "docs/specs/a.md", summary: "US1 ready → satisfied" }],
    "settle",
    "abc123",
  );
  assert.match(
    text,
    /settle with \{"stories":\["SPEC-1-US1"\],"plan":"abc123"\} and dry-run false \(the plan fingerprint refuses/,
  );
  assert.match(text, /Guard: .*never write plan-approved-by/);
});

test("model requests keep the route and name their records", () => {
  const text = modelRequest({ route: "close", text: "Close EFF-2 on its branch." }, [
    { id: "EFF-2", path: "docs/efforts/b.md" },
  ]);
  assert.match(
    text,
    /^Use the agentic-engineering skill, route close\. Close EFF-2 on its branch\./,
  );
  assert.match(text, /\nRecord: EFF-2 \(docs\/efforts\/b\.md\)\n/);
  assert.match(text, /Guard: Preview every edit/);
});

test("a story review request names the story and its efforts, and changes nothing", () => {
  const text = reviewStory(
    { id: "SPEC-1-US2", title: "Install", path: "docs/specs/one.md" },
    [effort],
    "Deviation: Typed links deferred",
  );
  assert.match(text, /route settle\. Review this story before it is settled/);
  assert.match(text, /- SPEC-1-US2 "Install" \(docs\/specs\/one\.md\)/);
  assert.match(text, /- EFF-1 "Harbor"/);
  assert.match(text, /Evidence: Deviation: Typed links deferred/);
  assert.ok(text.endsWith(`Guard: ${READ_GUARD}`));
});
