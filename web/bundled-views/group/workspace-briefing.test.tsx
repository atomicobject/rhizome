import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, it } from "vitest";

import { OPEN_ISSUES_MESSAGE, OPEN_NODE_MESSAGE } from "../../src/lib/customViewMessages";
import { jsonReply, type FakeFetchRequest } from "../../src/test/fakeFetch";
import { AGGREGATE, AGGREGATE_PARTS, VALIDATION_ENVELOPE } from "./__fixtures__/aggregate.ts";
import { NOW, TYPE_DOCS } from "./__fixtures__/groups.ts";
import { renderGroupView, scopeRoutes } from "./__fixtures__/harness.tsx";
import type { JsonObject } from "./api.ts";
import {
  MOTION_PER_TYPE,
  MOTION_READ,
  activeRecordsQuery,
  motionTypes,
  parseIssueGroups,
  parseRecentNotes,
} from "./workspace-activity.ts";

const loadBriefing = () => import("./workspace-briefing.tsx");

const WORKSPACE = { kind: "workspace" } as const;

const region = (name: string) => screen.getByRole("region", { name });

const ISSUE_GROUPS: JsonObject = {
  generation: 3,
  groups: [
    {
      check: "types",
      code: "type_ambiguous",
      variant: { key: "Meeting|Person", label: "Matches Meeting and Person" },
      issueCount: 3,
      affectedFileCount: 3,
      applicableRepairCount: 0,
    },
    {
      check: "schema",
      code: "missing_required",
      issueCount: 2,
      affectedFileCount: 1,
      applicableRepairCount: 0,
    },
  ],
};

const seconds = (minutesAgo: number) => Math.floor((NOW - minutesAgo * 60_000) / 1000);

const RECENT: JsonObject = {
  count: 49,
  notes: [
    {
      ref: { notePath: "inbox/loose-thought.md", kind: "NOTE" },
      path: "inbox/loose-thought.md",
      title: "Loose thought",
      hasIssues: false,
      updatedAt: seconds(5),
    },
    {
      ref: { notePath: "work/checkout-redesign.md", kind: "NOTE", typeName: "Story" },
      path: "work/checkout-redesign.md",
      title: "Checkout redesign",
      resolvedType: "Story",
      hasIssues: true,
      updatedAt: seconds(30),
    },
    {
      ref: { notePath: "Top.md", kind: "NOTE" },
      path: "Top.md",
      title: "Top",
      resolvedType: "_untyped",
      hasIssues: false,
    },
  ],
};

const record = (type: string, index: number, fields: JsonObject): JsonObject => ({
  ref: { notePath: `${type.toLowerCase()}/${index}.md`, kind: "NOTE", typeName: type },
  path: `${type.toLowerCase()}/${index}.md`,
  title: `${type} ${index}`,
  updatedAt: new Date(NOW - index * 3_600_000).toISOString(),
  issueCount: 0,
  ...fields,
});

/** Active records as the server filters them: six stories (one past the cap) and one release. */
function activeRecords(request: FakeFetchRequest) {
  const query = request.body ?? "";

  if (!query.includes("op: in"))
    return jsonReply({ errors: [{ message: "expected a filtered query" }] });

  return jsonReply({
    data: {
      Story: Array.from({ length: MOTION_PER_TYPE + 1 }, (_, index) =>
        record("Story", index + 1, { stage: "doing" }),
      ),
      Bug: [],
      Release: [record("Release", 1, { releaseStatus: "shipping" })],
    },
  });
}

function routes(overrides = {}) {
  return scopeRoutes({
    "POST /api/v1/validation/groups": () => jsonReply(ISSUE_GROUPS),
    "POST /api/v1/graphql": activeRecords,
    "GET /api/v1/ontology/types/__all__": (request) =>
      request.query.get("limit") === "12"
        ? jsonReply(RECENT)
        : jsonReply({ error: "no limit" }, 400),
    ...overrides,
  });
}

it("decodes issue groups by variant and recent notes, untyped included", () => {
  expect(parseIssueGroups(ISSUE_GROUPS).map((group) => [group.label, group.issueCount])).toEqual([
    ["Matches Meeting and Person", 3],
    ["missing_required", 2],
  ]);
  expect(
    parseRecentNotes(RECENT).map((note) => [note.title, note.type, note.folder, note.updatedAt]),
  ).toEqual([
    ["Loose thought", null, "inbox", seconds(5) * 1000],
    ["Checkout redesign", "Story", "work", seconds(30) * 1000],
    ["Top", null, "", null],
  ]);
});

it("reads only active-stage records, up to a cap per type", () => {
  const types = motionTypes(AGGREGATE.members!, TYPE_DOCS);

  expect(types.map((entry) => [entry.type, entry.field, entry.active])).toEqual([
    ["Story", "stage", ["doing", "blocked"]],
    ["Bug", "stage", ["doing", "blocked"]],
    ["Release", "releaseStatus", ["shipping"]],
  ]);

  const query = activeRecordsQuery(types);
  expect(query).toContain(
    `Story: story(first: ${MOTION_READ}, filters: [{ field: "stage", op: in, values: ["doing","blocked"] }]`,
  );
  expect(query).toContain("path title updatedAt issueCount releaseStatus");
  expect(activeRecordsQuery([])).toBe("");
});

it("briefs All notes: named findings that open their exact set, work in motion, recent notes", async () => {
  const { posted } = await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    routes: routes(),
    embedded: true,
  });

  expect(screen.getByRole("heading", { name: "5 validation issues" })).toBeVisible();
  expect(document.querySelector(".gv-reading p")).toHaveTextContent(
    "Most of the findings concern the same case, Matches Meeting and Person.",
  );

  const ambiguous = region("Type ambiguous");
  expect(ambiguous).toHaveTextContent("3 findings: Matches Meeting and Person");
  // One row needs no "Review all".
  expect(within(ambiguous).queryByRole("button", { name: /Review all/ })).toBeNull();
  expect(region("Missing required")).toHaveTextContent("2 findings without a specific case");

  const motion = region("In motion");
  expect(within(motion).getByText("Last changed")).toBeVisible();
  expect(motion.querySelector(".rz-count")).toHaveTextContent("5");
  expect(motion.querySelectorAll(".gv-change-meta")).toHaveLength(1);
  // Doing and Shipping mix in this list, so each row carries its status.
  expect(motion.querySelector(".gv-mark")).not.toBeNull();
  expect(within(motion).queryByText(`Story ${MOTION_PER_TYPE + 1}`)).toBeNull();
  fireEvent.click(within(motion).getByRole("button", { name: "Show 2 more" }));
  expect(await within(motion).findByText(`Story ${MOTION_PER_TYPE + 1}`)).toBeVisible();

  // No type has three recent notes, so each note gets its own row.
  const recent = region("Recently changed");
  expect(within(recent).getByText("Latest 3 notes")).toBeVisible();
  expect([...recent.querySelectorAll(".gv-row-name")].map((entry) => entry.textContent)).toEqual([
    "Loose thought",
    "Checkout redesign",
    "Top",
  ]);

  expect(region("What these checks cover")).toHaveTextContent("Type ambiguousMissing required");

  fireEvent.click(screen.getByRole("button", { name: "Review these 3 findings" }));
  fireEvent.click(
    within(region("Missing required")).getByRole("button", { name: "Inspect 2 findings" }),
  );
  fireEvent.click(screen.getByRole("button", { name: "All 5 issues" }));
  fireEvent.click(within(recent).getByRole("button", { name: "Loose thought" }));

  expect(posted.filter((message) => message.type.startsWith("rhizome:open-"))).toEqual([
    {
      type: OPEN_ISSUES_MESSAGE,
      scope: { kind: "group", check: "types", code: "type_ambiguous", variant: "Meeting|Person" },
    },
    {
      type: OPEN_ISSUES_MESSAGE,
      scope: { kind: "group", check: "schema", code: "missing_required", variant: "" },
    },
    { type: OPEN_ISSUES_MESSAGE },
    { type: OPEN_NODE_MESSAGE, ref: { notePath: "inbox/loose-thought.md", kind: "NOTE" } },
  ]);
});

it("names the leading cases and folds the long tail behind one row", async () => {
  const group = (label: string, issueCount: number): JsonObject => ({
    check: "types",
    code: "unknown_declared_type",
    variant: { key: label, label },
    issueCount,
    affectedFileCount: issueCount,
    applicableRepairCount: 0,
  });

  const { posted } = await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    routes: routes({
      "POST /api/v1/validation/groups": () =>
        jsonReply({
          generation: 3,
          groups: [
            group("field-log", 25),
            group("sketch-notes", 2),
            group("a", 1),
            group("b", 1),
            group("c", 1),
          ],
        }),
    }),
    embedded: true,
  });

  expect(screen.getByRole("heading", { name: "30 validation issues" })).toBeVisible();
  const tags = region("Unknown types");
  expect(
    [...tags.querySelectorAll(":scope > ul > li > .gv-row-main .gv-row-name")].map(
      (entry) => entry.textContent,
    ),
  ).toEqual([
    expect.stringContaining("field-log"),
    expect.stringContaining("sketch-notes"),
    "3 other type names",
  ]);

  fireEvent.click(within(tags).getByRole("button", { name: "Show 3 names" }));
  fireEvent.click(await within(tags).findByRole("button", { name: "b" }));
  // The type name comes from the issue data.
  fireEvent.click(screen.getByRole("button", { name: "Review 25 field-log files" }));

  expect(posted.filter((message) => message.type === OPEN_ISSUES_MESSAGE)).toEqual([
    {
      type: OPEN_ISSUES_MESSAGE,
      scope: { kind: "group", check: "types", code: "unknown_declared_type", variant: "b" },
    },
    {
      type: OPEN_ISSUES_MESSAGE,
      scope: {
        kind: "group",
        check: "types",
        code: "unknown_declared_type",
        variant: "field-log",
      },
    },
  ]);
});

it("says the roll-up of names past the API's limit opens the whole check", async () => {
  const { posted } = await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    routes: routes({
      "POST /api/v1/validation/groups": () =>
        jsonReply({
          generation: 3,
          groups: [
            {
              check: "types",
              code: "unknown_declared_type",
              variant: { key: "field-log", label: "field-log" },
              issueCount: 25,
              affectedFileCount: 25,
            },
            // Past 25 variants the API rolls the rest into one row with no key.
            { check: "types", code: "unknown_declared_type", issueCount: 4, otherVariants: 4 },
          ],
        }),
    }),
    embedded: true,
  });

  const tags = await screen.findByRole("region", { name: "Unknown types" });
  fireEvent.click(within(tags).getByRole("button", { name: "Show 4 names" }));
  expect(within(tags).queryByRole("button", { name: /^4 more/ })).toBeNull();
  expect(within(tags).getByText("4 more names")).toBeVisible();
  fireEvent.click(within(tags).getByRole("button", { name: "Open all 29" }));

  expect(posted.filter((message) => message.type === OPEN_ISSUES_MESSAGE)).toEqual([
    {
      type: OPEN_ISSUES_MESSAGE,
      scope: { kind: "group", check: "types", code: "unknown_declared_type", variant: "" },
    },
  ]);
});

it("fails one block without the others", async () => {
  let fail = true;

  await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    settle: false,
    routes: routes({
      "GET /api/v1/ontology/types/__all__": () =>
        fail ? jsonReply({ error: "down" }, 500) : jsonReply(RECENT),
    }),
  });

  const alert = await within(region("Recently changed")).findByRole("alert");
  expect(alert).toHaveTextContent("Could not load recent changes");
  await waitFor(() =>
    expect(region("In motion").querySelectorAll(".gv-change")).toHaveLength(MOTION_PER_TYPE),
  );
  expect(within(region("Type ambiguous")).queryByRole("alert")).toBeNull();

  fail = false;
  fireEvent.click(within(alert).getByRole("button", { name: "Retry" }));

  await waitFor(() =>
    expect(within(region("Recently changed")).getByText("Loose thought")).toBeVisible(),
  );
});

const envelopeAt = (generation: number) =>
  jsonReply({ ...VALIDATION_ENVELOPE, generation: generation + 1, snapshot: { generation } });

const groupsAt = (current: () => number) => (request: FakeFetchRequest) =>
  // SAFETY: the view posts a ValidationIssueGroupRequest.
  (JSON.parse(request.body ?? "{}") as { generation: number }).generation === current()
    ? jsonReply(ISSUE_GROUPS)
    : jsonReply({ error: "validation generation expired" }, 410);

it("reads issues at the published generation and rereads it when a read expires", async () => {
  // The envelope's own generation is a run in progress; only the snapshot's
  // generation is readable. Generation 2 expires as the server publishes 3.
  let published = 2;
  const groups = groupsAt(() => 3);

  const view = await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    settle: false,
    routes: routes({
      "GET /api/v2/validate": () => envelopeAt(published),
      "POST /api/v1/validation/groups": (request: FakeFetchRequest) => {
        published = 3;

        return groups(request);
      },
    }),
  });

  expect(await screen.findByRole("heading", { name: "5 validation issues" })).toBeVisible();
  expect(view.http.count("POST", "/api/v1/validation/groups")).toBe(2);
  expect(screen.queryByText(/Could not load/)).toBeNull();
});

it("shows a Retry when the published generation stays unreadable", async () => {
  let served = 4;

  await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    settle: false,
    routes: routes({
      "GET /api/v2/validate": () => envelopeAt(3),
      "POST /api/v1/validation/groups": groupsAt(() => served),
    }),
  });

  const alert = await within(region("Validation")).findByRole("alert");
  expect(alert).toHaveTextContent("Could not load validation results");

  served = 3;
  fireEvent.click(within(alert).getByRole("button", { name: "Retry" }));

  expect(await screen.findByRole("heading", { name: "5 validation issues" })).toBeVisible();
});

it("says when validation has not published results, and leaves out an empty In motion", async () => {
  await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    routes: routes({
      "GET /api/v2/validate": () =>
        jsonReply({ status: "running", health: "running", generation: 1, publishedGeneration: 0 }),
      "POST /api/v1/graphql": () => jsonReply({ data: { Story: [], Bug: [], Release: [] } }),
    }),
  });

  expect(
    within(region("Validation")).getByText("Validation has not published results yet."),
  ).toBeVisible();
  expect(screen.queryByRole("region", { name: "In motion" })).toBeNull();
  expect(
    within(region("Last validation")).getByText(/Validation has not run yet|Checked/),
  ).toBeVisible();
});

it.each([
  ["current_clean", true],
  ["stale", false],
] as const)("shows the clean state for a %s run: %s", async (health, clean) => {
  await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    routes: routes({
      "GET /api/v2/validate": () => jsonReply({ ...VALIDATION_ENVELOPE, health }),
      "POST /api/v1/validation/summaries": () =>
        jsonReply({
          generation: 3,
          summaries: [
            {
              scope: { kind: "global" },
              issueCount: 0,
              affectedFileCount: 0,
              affectedNoteCount: 0,
              repairActionCount: 0,
            },
          ],
        }),
      "POST /api/v1/validation/groups": () => jsonReply({ generation: 3, groups: [] }),
    }),
  });

  if (clean) {
    const cleanState = region("No validation issues");
    expect(cleanState).toHaveTextContent("Nothing needs fixing.");
    expect(cleanState).toHaveTextContent("Checked");
    expect(screen.queryByRole("region", { name: "Validation" })).toBeNull();
    expect(screen.queryByRole("region", { name: "What these checks cover" })).toBeNull();
  } else {
    expect(
      await screen.findByText("The last validation run is out of date or unfinished."),
    ).toBeVisible();
    expect(screen.queryByText("No validation issues")).toBeNull();
  }
});

it("retries the type documentation In motion failed to read", async () => {
  let fail = true;

  await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    settle: false,
    routes: routes({
      "GET /api/v1/ontology/types/Release": () =>
        fail ? jsonReply({ error: "down" }, 500) : jsonReply({ type: TYPE_DOCS.Release, count: 0 }),
    }),
  });

  const alert = await within(region("In motion")).findByRole("alert");

  fail = false;
  fireEvent.click(within(alert).getByRole("button", { name: "Retry" }));

  await waitFor(() =>
    expect(region("In motion").querySelectorAll(".gv-change")).toHaveLength(MOTION_PER_TYPE),
  );
});

it("says In motion waits while the index rebuilds, reading no records", async () => {
  const view = await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    routes: routes({
      "GET /api/v1/ontology/shape": () =>
        jsonReply({ ...AGGREGATE_PARTS.members, rebuilding: true }),
    }),
  });

  expect(within(region("In motion")).getByText(/The index is rebuilding/)).toBeVisible();
  expect(view.http.count("POST", "/api/v1/graphql")).toBe(0);
  expect(view.http.count("GET", "/api/v1/ontology/types/Story")).toBe(0);
});

it("states shared motion metadata once and keeps Recent changes metadata", async () => {
  await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    routes: routes({
      "POST /api/v1/graphql": () =>
        jsonReply({
          data: {
            Story: [record("Story", 1, { stage: "doing" }), record("Story", 2, { stage: "doing" })],
            Bug: [],
            Release: [],
          },
        }),
    }),
  });
  const motion = region("In motion");
  expect(motion.querySelectorAll(".gv-change-compact")).toHaveLength(2);
  expect(motion.querySelector(".gv-change-meta")).toBeNull();
  expect(motion.querySelector(".gv-motion-metadata")).toHaveTextContent("Story · story/");
  expect(region("Recently changed").querySelectorAll(".gv-row")).toHaveLength(3);
});

it("restores row metadata when expanding reveals another folder", async () => {
  await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    routes: routes({
      "POST /api/v1/graphql": () =>
        jsonReply({
          data: {
            Story: Array.from({ length: MOTION_PER_TYPE + 1 }, (_, index) =>
              record("Story", index + 1, {
                stage: "doing",
                path: index === MOTION_PER_TYPE ? "archive/last.md" : `story/${index + 1}.md`,
              }),
            ),
            Bug: [],
            Release: [],
          },
        }),
    }),
  });
  const motion = region("In motion");
  expect(motion.querySelectorAll(".gv-change-compact")).toHaveLength(MOTION_PER_TYPE);
  fireEvent.click(within(motion).getByRole("button", { name: "Show 1 more" }));
  expect(motion.querySelector(".gv-motion-metadata")).toHaveTextContent("Story · story/");
  expect(motion.querySelectorAll(".gv-change-meta")).toHaveLength(1);
});

it.each([14, 20, 23])("shows up to twenty motion rows when alone (%i records)", async (count) => {
  await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    routes: routes({
      "GET /api/v2/validate": () => jsonReply({ ...VALIDATION_ENVELOPE, health: "current_clean" }),
      "POST /api/v1/validation/groups": () => jsonReply({ generation: 3, groups: [] }),
      "POST /api/v1/graphql": () =>
        jsonReply({
          data: {
            Story: Array.from({ length: count }, (_, index) =>
              record("Story", index + 1, { stage: "doing" }),
            ),
            Bug: [],
            Release: [],
          },
        }),
    }),
  });
  const motion = region("In motion");

  expect(screen.getByRole("region", { name: "No validation issues" })).toBeVisible();
  expect(motion.querySelectorAll(".gv-change")).toHaveLength(Math.min(count, 20));

  if (count > 20) {
    fireEvent.click(within(motion).getByRole("button", { name: `Show ${count - 20} more` }));
    expect(motion.querySelectorAll(".gv-change")).toHaveLength(count);
  } else expect(within(motion).queryByRole("button", { name: /Show .* more/ })).toBeNull();
});
