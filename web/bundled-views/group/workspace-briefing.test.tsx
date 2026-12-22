import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, it } from "vitest";

import {
  OPEN_COLLECTION_MESSAGE,
  OPEN_ISSUES_MESSAGE,
  OPEN_NODE_MESSAGE,
} from "../../src/lib/customViewMessages";
import { jsonReply, type FakeFetchRequest } from "../../src/test/fakeFetch";
import {
  AGGREGATE,
  AGGREGATE_MEMBERS,
  AGGREGATE_PARTS,
  VALIDATION_ENVELOPE,
} from "./__fixtures__/aggregate.ts";
import { NOW, TYPE_DOCS } from "./__fixtures__/groups.ts";
import {
  answer,
  detail,
  leaf,
  listed,
  open,
  renderGroupView,
  row,
  scopeRoutes,
  under,
} from "./__fixtures__/harness.tsx";
import { isJsonObject, type JsonObject } from "./api.ts";
import {
  MOTION_READ,
  RECENT_NOTES,
  activeRecordsQuery,
  motionNote,
  motionTypes,
  parseIssueGroups,
  parseRecentNotes,
} from "./workspace-activity.ts";

const loadBriefing = () => import("./workspace-briefing.tsx");

const WORKSPACE = { kind: "workspace" } as const;

const opened = (posted: readonly { type: string }[]) =>
  posted.filter((message) => message.type.startsWith("rhizome:open-"));

const sentence = () => {
  const found = document.querySelector<HTMLElement>(".rz-answer");

  if (!found) throw new Error("no answer above the list");

  return within(found);
};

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

const finding = (issueKey: string, primaryPath: string, line: number): JsonObject => ({
  issueKey,
  check: "types",
  code: "type_ambiguous",
  message: "matches Meeting and Person",
  primaryPath,
  location: { unit: "line", start: line, end: line },
});

/** Two notes behind the open row, one of them with two findings. */
const CASE = [
  finding("1", "log/kickoff.md", 3),
  finding("2", "log/retro.md", 3),
  finding("3", "log/retro.md", 9),
];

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

/** Active records as the server filters them: six stories and one release. */
function activeRecords(request: FakeFetchRequest) {
  const query = request.body ?? "";

  if (!query.includes("op: in"))
    return jsonReply({ errors: [{ message: "expected a filtered query" }] });

  return jsonReply({
    data: {
      Story: Array.from({ length: 6 }, (_, index) =>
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
    "POST /api/v1/graphql": (request) =>
      request.body?.includes("ActiveRecords")
        ? activeRecords(request)
        : jsonReply({ data: { node: null } }),
    "GET /api/v1/validation/diagnostics": () => jsonReply({ diagnostics: CASE }),
    "GET /api/v1/ontology/types/__all__": (request) =>
      request.query.get("limit") === String(RECENT_NOTES)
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

it("reads only active-stage records, up to a cap per type, with what each says about itself", () => {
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
  // Each record's next step and summary come with it, so its row needs no read of its own.
  expect(query).toContain("path title updatedAt issueCount stage nextStep summary");
  expect(query).toContain("path title updatedAt issueCount releaseStatus");
  expect(activeRecordsQuery([])).toBe("");
});

it("says an active record's next step, else its summary, else nothing", () => {
  const [story] = motionTypes(AGGREGATE.members!, TYPE_DOCS);

  if (!story) throw new Error("no Story lifecycle in the fixture");

  const note = (values: Record<string, string>) =>
    motionNote(story, new Map(Object.entries(values)));

  expect(note({ nextStep: "Review it", summary: "Rebuild checkout." })).toEqual({
    label: "Next step",
    text: "Review it",
  });
  expect(note({ nextStep: " ", summary: "Rebuild checkout." })).toEqual({
    label: null,
    text: "Rebuild checkout.",
  });
  expect(note({})).toBeNull();
});

it("briefs All notes: named findings that open their exact set, active work, recent notes", async () => {
  const { posted } = await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    routes: routes(),
    embedded: true,
  });

  expect(answer()).toContain("5 validation issues");
  expect(answer()).toContain(
    "Most of the findings concern the same case, Matches Meeting and Person.",
  );
  expect(listed()).toEqual([
    ["Type ambiguous 3", "3 findings: Matches Meeting and Person"],
    ["Missing required 2", expect.stringMatching(/^2 /)],
    ["Active 7", "Story 1", "Release 1", "Story 2", "Story 3", "Story 4", "Story 5", "Story 6"],
    ["Recently changed 2", "Loose thought", "Checkout redesign"],
    ["No change time recorded 1"],
  ]);
  // An untyped note is placed by its folder.
  expect(detail(row("Loose thought"))).toBe("inbox");

  // The first case is open, with the notes behind it.
  await waitFor(() => expect(leaf()).toHaveTextContent("kickoff"));
  expect(leaf()).toHaveTextContent("kickofflog/kickoff.mdline 3");
  expect(leaf()).toHaveTextContent("retrolog/retro.md2 findings");
  fireEvent.click(within(leaf()).getByRole("button", { name: /^Open 3 in Problems/ }));

  open(under("Missing required")?.[0] ?? "");
  fireEvent.click(within(leaf()).getByRole("button", { name: /^Open 2 in Problems/ }));
  fireEvent.click(sentence().getByRole("button", { name: "See all 5 in Problems" }));

  open("Loose thought");
  fireEvent.click(within(leaf()).getByRole("link", { name: "Loose thought" }));

  expect(opened(posted)).toEqual([
    {
      type: OPEN_ISSUES_MESSAGE,
      scope: { kind: "group", check: "types", code: "type_ambiguous", variant: "Meeting|Person" },
    },
    {
      type: OPEN_ISSUES_MESSAGE,
      scope: { kind: "group", check: "schema", code: "missing_required", variant: "" },
    },
    { type: OPEN_ISSUES_MESSAGE },
    {
      type: OPEN_NODE_MESSAGE,
      ref: { notePath: "inbox/loose-thought.md", kind: "NOTE" },
      beside: false,
    },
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

  expect(answer()).toContain("30 validation issues");
  expect(under("Unknown types")).toEqual([
    expect.stringContaining("field-log"),
    expect.stringContaining("sketch-notes"),
    "3 other type names",
  ]);
  expect(detail(row("3 other type names"))).toBe("a, b, c");

  open("3 other type names");
  fireEvent.click(within(leaf()).getByRole("button", { name: "b" }));
  open(under("Unknown types")?.[0] ?? "");
  // One case of the check, then the whole of it.
  fireEvent.click(within(leaf()).getByRole("button", { name: /^Open 25 in Problems/ }));
  fireEvent.click(within(leaf()).getByRole("button", { name: /^All 30/ }));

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
    {
      type: OPEN_ISSUES_MESSAGE,
      scope: { kind: "group", check: "types", code: "unknown_declared_type", variant: "" },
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

  open("4 other type names");
  // The roll-up has no key to filter by, so its line opens nothing.
  expect(within(leaf()).getByText("4 more names")).toBeVisible();
  expect(within(leaf()).queryByRole("button", { name: /^4 more/ })).toBeNull();
  fireEvent.click(within(leaf()).getByRole("button", { name: /^All 29 in Problems/ }));

  expect(posted.filter((message) => message.type === OPEN_ISSUES_MESSAGE)).toEqual([
    {
      type: OPEN_ISSUES_MESSAGE,
      scope: { kind: "group", check: "types", code: "unknown_declared_type", variant: "" },
    },
  ]);
});

it("gives the first three checks a band each and the rest one row each", async () => {
  await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    routes: routes({
      "POST /api/v1/validation/groups": () =>
        jsonReply({
          generation: 3,
          groups: [9, 7, 5, 3, 1].map((issueCount, index) => ({
            check: "schema",
            code: `code_${index}`,
            issueCount,
            affectedFileCount: issueCount,
          })),
        }),
    }),
  });

  expect(
    listed()
      .slice(0, 4)
      .map(([title]) => title),
  ).toEqual(["Code 0 9", "Code 1 7", "Code 2 5", "Other checks 4"]);
  expect(under("Other checks")).toHaveLength(2);
});

it("lists each part as it loads, from the top, and keeps the row the address names", async () => {
  let release = () => {};

  const active = new Promise<void>((resolve) => {
    release = resolve;
  });

  window.history.replaceState(null, "", "/?record=active:release/1.md");

  await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    settle: false,
    routes: routes({
      "POST /api/v1/graphql": async (request: FakeFetchRequest) => {
        if (!request.body?.includes("ActiveRecords")) return jsonReply({ data: { node: null } });
        await active;

        return activeRecords(request);
      },
    }),
  });

  await waitFor(() => expect(under("Type ambiguous")).toHaveLength(1));
  // Changes wait for active work, which would push them down.
  expect(listed().slice(-2)).toEqual([["Active"], ["Recently changed"]]);
  expect(screen.getAllByText("Reading…")).toHaveLength(2);
  expect(screen.queryByRole("region", { name: "Open record" })).toBeNull();

  release();
  await waitFor(() => expect(under("Active")).toHaveLength(7));
  await waitFor(() => expect(leaf()).toHaveTextContent("Release 1"));
  expect(screen.queryByText("Reading…")).toBeNull();
});

it("names a failed read above what did load, and retries only that", async () => {
  let fail = true;

  await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    routes: routes({
      "GET /api/v1/ontology/types/__all__": () =>
        fail ? jsonReply({ error: "down" }, 500) : jsonReply(RECENT),
    }),
  });

  await waitFor(() =>
    expect(document.querySelector("main")).toHaveTextContent("Could not load recent changes."),
  );
  expect(under("Active")).toHaveLength(7);
  expect(under("Type ambiguous")).toHaveLength(1);
  expect(under("Recently changed")).toBeUndefined();

  fail = false;
  fireEvent.click(screen.getByRole("button", { name: "Retry" }));

  await waitFor(() => expect(under("Recently changed")).toContain("Loose thought"));
  expect(document.querySelector("main")).not.toHaveTextContent("Could not load");
});

it("says a failed read of the notes behind a case, and retries it", async () => {
  let fail = true;

  await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    routes: routes({
      "GET /api/v1/validation/diagnostics": () =>
        fail ? jsonReply({ error: "down" }, 500) : jsonReply({ diagnostics: CASE }),
    }),
  });

  const alert = await within(leaf()).findByRole("alert");
  expect(alert).toHaveTextContent("Could not read these notes.");
  fail = false;
  fireEvent.click(within(alert).getByRole("button", { name: "Retry" }));
  await waitFor(() => expect(leaf()).toHaveTextContent("kickoff"));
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

  await waitFor(() => expect(answer()).toContain("5 validation issues"));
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

  await waitFor(() => expect(answer()).toContain("Could not read the last validation run."));
  expect(answer()).not.toContain("No validation issues");

  served = 3;
  fireEvent.click(sentence().getByRole("button", { name: "Retry" }));

  await waitFor(() => expect(answer()).toContain("5 validation issues"));
});

it("says when validation has not published results, and leaves out an empty Active band", async () => {
  await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    routes: routes({
      "GET /api/v2/validate": () =>
        jsonReply({ status: "running", health: "running", generation: 1, publishedGeneration: 0 }),
      "POST /api/v1/graphql": () => jsonReply({ data: { Story: [], Bug: [], Release: [] } }),
    }),
  });

  expect(answer()).toContain("Validation has not finished a run yet.");
  expect(under("Active")).toBeUndefined();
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
    expect(answer()).toContain("No validation issues. 49 notes pass the vault's checks.");
    expect(answer()).toContain("Checked 2 hours ago.");
  } else {
    expect(answer()).toContain("Validation is out of date.");
    expect(answer()).not.toContain("No validation issues");
  }

  // With nothing to fix, the page leads with the work itself.
  expect(listed()[0]?.[0]).toBe("Active 7");
});

it("claims nothing about a vault with no notes", async () => {
  await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    routes: routes({
      "GET /api/v2/validate": () => jsonReply({ ...VALIDATION_ENVELOPE, health: "current_clean" }),
      "POST /api/v1/validation/groups": () => jsonReply({ generation: 3, groups: [] }),
      "GET /api/v1/ontology/types/__all__": () => jsonReply({ count: 0, notes: [] }),
      "POST /api/v1/graphql": () => jsonReply({ data: { Story: [], Bug: [], Release: [] } }),
    }),
  });

  expect(answer()).toContain("No notes yet.");
  expect(answer()).not.toContain("No validation issues");
});

it("runs validation again from the answer, and says when that fails", async () => {
  const view = await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    routes: routes({
      "POST /api/v2/validate/refresh": () => jsonReply({ error: "down" }, 503),
    }),
  });

  fireEvent.click(sentence().getByRole("button", { name: "Check again" }));
  expect(await sentence().findByRole("alert")).toHaveTextContent("Could not check again");
  expect(view.http.count("POST", "/api/v2/validate/refresh")).toBe(1);
});

it("retries the type documentation active work failed to read", async () => {
  let fail = true;

  await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    settle: false,
    routes: routes({
      "GET /api/v1/ontology/types/Release": () =>
        fail ? jsonReply({ error: "down" }, 500) : jsonReply({ type: TYPE_DOCS.Release, count: 0 }),
    }),
  });

  await waitFor(() =>
    expect(document.querySelector("main")).toHaveTextContent("Could not load active work."),
  );

  fail = false;
  fireEvent.click(screen.getByRole("button", { name: "Retry" }));

  await waitFor(() => expect(under("Active")).toHaveLength(7));
});

it("says active work waits while the index rebuilds, reading no records", async () => {
  const view = await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    routes: routes({
      "GET /api/v1/ontology/shape": () =>
        jsonReply({ ...AGGREGATE_PARTS.members, rebuilding: true }),
    }),
  });

  expect(document.querySelector("main")).toHaveTextContent("The index is rebuilding.");
  expect(under("Active")).toBeUndefined();
  expect(view.http.count("GET", "/api/v1/ontology/types/Story")).toBe(0);
});

it("counts notes saved together as one row, and says when the read may have cut the save short", async () => {
  const saved = Array.from({ length: RECENT_NOTES }, (_, index) => ({
    ref: { notePath: `log/${index}.md`, kind: "NOTE", typeName: "Meeting" },
    path: `log/${index}.md`,
    title: `Entry ${index}`,
    resolvedType: "Meeting",
    hasIssues: false,
    updatedAt: seconds(5),
  }));

  const { posted } = await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    routes: routes({
      "GET /api/v1/ontology/types/__all__": () => jsonReply({ count: 900, notes: saved }),
    }),
    embedded: true,
  });

  expect(under("Recently changed")).toEqual([`At least ${RECENT_NOTES} notes saved together`]);
  open(`At least ${RECENT_NOTES} notes saved together`);
  expect(within(leaf()).getByRole("link", { name: "Entry 0" })).toBeVisible();

  // What is older than the read is one press away.
  expect(under("Before these")).toEqual(["Everything changed recently"]);
  open("Everything changed recently");
  fireEvent.click(within(leaf()).getByRole("button", { name: /^Open/ }));
  expect(posted.at(-1)).toMatchObject({ params: { home: "recent" } });
});

it("lists eight active records, then one row for the rest", async () => {
  await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    routes: routes({
      "POST /api/v1/graphql": () =>
        jsonReply({
          data: {
            Story: Array.from({ length: 23 }, (_, index) =>
              record("Story", index + 1, { stage: "doing" }),
            ),
            Bug: [],
            Release: [],
          },
        }),
    }),
  });

  expect(listed().some(([title]) => title === "Active 23")).toBe(true);
  expect(under("Active")).toHaveLength(9);
  expect(under("Active")?.at(-1)).toBe("15 more active records");
  open("15 more active records");
  expect(within(leaf()).getAllByRole("listitem")).toHaveLength(15);
});

it("opens a type's own page for active records past the read's limit", async () => {
  const members = {
    ...AGGREGATE_MEMBERS,
    types: (Array.isArray(AGGREGATE_MEMBERS.types) ? AGGREGATE_MEMBERS.types : []).map((type) =>
      isJsonObject(type) && type.name === "Story"
        ? { ...type, lifecycle: { field: "stage", values: [{ name: "doing", count: 80 }] } }
        : type,
    ),
  };

  const { posted } = await renderGroupView(loadBriefing, {
    context: WORKSPACE,
    routes: routes({
      "GET /api/v1/ontology/shape": () => jsonReply({ ...AGGREGATE_PARTS.members, members }),
      "POST /api/v1/graphql": () =>
        jsonReply({
          data: {
            Story: Array.from({ length: MOTION_READ }, (_, index) =>
              record("Story", index + 1, { stage: "doing" }),
            ),
            Bug: [],
            Release: [],
          },
        }),
    }),
    embedded: true,
  });

  open("72 more active records");
  fireEvent.click(within(leaf()).getByRole("button", { name: "Open stories" }));
  expect(posted.at(-1)).toMatchObject({ type: OPEN_COLLECTION_MESSAGE, name: "Story" });
});
