import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, it } from "vitest";

import {
  OPEN_COLLECTION_MESSAGE,
  OPEN_ISSUES_MESSAGE,
  OPEN_NODE_MESSAGE,
  OPEN_VIEW_MESSAGE,
} from "../../src/lib/customViewMessages";
import { jsonReply } from "../../src/test/fakeFetch";
import type { JsonObject } from "./api.ts";
import { DISPLAY_GROUPS, NOW, PATHS, RECORDS_DATA, TYPE_DOCS } from "./__fixtures__/groups.ts";
import { VALIDATION_ENVELOPE } from "./__fixtures__/aggregate.ts";
import { RECORD_DIAGNOSTICS, groupRoutes, renderGroupView } from "./__fixtures__/harness.tsx";

const loadBriefing = () => import("./briefing.tsx");

const region = (name: string) => screen.getByRole("region", { name });

/** The rows of a block, each with its title and detail. */
const rows = (block: HTMLElement) =>
  [...block.querySelectorAll<HTMLElement>(".gv-row")].map((row) => ({
    row,
    title: row.querySelector(".gv-row-name")?.textContent ?? "",
    detail: row.querySelector(".gv-row-detail")?.textContent ?? "",
  }));

const row = (block: HTMLElement, text: string) => {
  const found = rows(block).find((entry) => entry.title.includes(text));

  if (!found) throw new Error(`no row titled ${text}`);

  return within(found.row);
};

/** Each record's findings: its title, then its rows' titles. */
const findings = () =>
  [...region("Findings by record").querySelectorAll<HTMLElement>(".gv-finding")].map((finding) => [
    finding.querySelector("h3")?.textContent,
    ...[...finding.querySelectorAll(".gv-row-name")].map((name) => name.textContent),
  ]);

const opened = (posted: readonly { type: string }[]) =>
  posted.filter((message) => message.type.startsWith("rhizome:open-"));

it("explains each record's findings once, most findings first", async () => {
  await renderGroupView(loadBriefing);
  await screen.findByRole("region", { name: "Findings by record" });

  expect(screen.getByRole("heading", { name: "6 findings on 4 records" })).toBeVisible();
  expect(document.querySelector(".gv-reading p")).toHaveTextContent(
    "Gift cards has two validation issues. Three other records hold a value the schema flags.",
  );
  await waitFor(() =>
    expect(findings()).toEqual([
      ["Gift cards", "Notes is missing", "Broken note link"],
      // Danger and risk values; required, conditionally required, and optional fields are not findings.
      ["Fall release", "Health is degraded", "Stage is at risk"],
      ["Checkout redesign", "Health is degraded"],
      ["Tax rounding", "Stage is blocked"],
    ]),
  );
  expect(
    row(region("Findings by record"), "Stage is blocked").getByText(
      "The lifecycle counts blocked work as active.",
    ),
  ).toBeVisible();
  expect(region("Findings by record")).not.toHaveTextContent("next step");
});

it("keeps a Checks view for maintainers", async () => {
  await renderGroupView(loadBriefing);
  const block = await screen.findByRole("region", { name: "Findings by record" });

  fireEvent.click(within(block).getByRole("button", { name: "Checks" }));

  const checks = region("Findings by check");
  expect(within(checks).getByRole("button", { name: "Checks" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  expect(checks).toHaveTextContent("Validation issues on 1 record");
  expect(checks).toHaveTextContent("Degraded health: 1 work item, 1 release");
  expect(checks).toHaveTextContent("Blocked stage: 1 work item");
});

it("lists optional checks apart from findings, each reaching exactly its records", async () => {
  const { posted } = await renderGroupView(loadBriefing, { embedded: true });
  const checks = await screen.findByRole("region", { name: "Optional checks" });

  expect(rows(checks).map((entry) => entry.title)).toEqual([
    "1 active item last changed over 30 days ago",
    "3 work items have no next step",
    "1 work item has no area",
    "1 area has no category",
    "1 release has no date",
    "2 records link to nothing else in Planning",
  ]);
  expect(row(checks, "last changed").getByText("Last change on Aug 24")).toBeVisible();

  // Three records: no view opens just those, so the row lists them, never the whole collection.
  const blank = row(checks, "no next step");
  expect(blank.queryByRole("button", { name: "Gift cards" })).toBeNull();
  fireEvent.click(blank.getByRole("button", { name: "Show 3" }));
  const listed = [...blank.getByRole("list").querySelectorAll("button")].map((b) => b.textContent);
  expect(listed).toHaveLength(3);
  fireEvent.click(blank.getByRole("button", { name: listed[0] ?? "" }));
  fireEvent.click(row(checks, "no area").getByRole("button", { name: "View work item" }));
  fireEvent.click(row(checks, "link to nothing").getByRole("button", { name: "Open 2" }));

  expect(opened(posted)).toEqual([
    expect.objectContaining({ type: OPEN_NODE_MESSAGE }),
    { type: OPEN_NODE_MESSAGE, ref: { notePath: PATHS.gifts, kind: "NOTE", typeName: "Story" } },
    // Two tabs: the first beside, so the frame stays to send the second.
    expect.objectContaining({ type: OPEN_NODE_MESSAGE, beside: true }),
    expect.objectContaining({ type: OPEN_NODE_MESSAGE }),
  ]);
  expect(opened(posted).some((message) => message.type === OPEN_COLLECTION_MESSAGE)).toBe(false);
  expect(opened(posted).at(-1)).not.toHaveProperty("beside", true);
});

it("says nothing needs attention in a clean group with no active work", async () => {
  await renderGroupView(loadBriefing, { group: "Library" });

  expect(await screen.findByRole("heading", { name: "Nothing needs attention" })).toBeVisible();
  expect(document.querySelector(".gv-reading p")).toHaveTextContent(
    /no issues on these 5 records.*Checked 2 hours ago\./,
  );
  expect(rows(region("Optional checks")).map((entry) => entry.title)).toEqual([
    "1 glossary has no term",
  ]);
  // SPEC-0111: a lifecycle without an active stage is named, with the setup hint.
  const active = region("Active work");
  expect(active).toHaveTextContent("Nothing in an active stage.");
  expect(active).toHaveTextContent("with @view(stage: active) in the schema.");
});

it("lists active work newest first, a flagged stage in gold", async () => {
  const { posted } = await renderGroupView(loadBriefing, { embedded: true });
  const active = await screen.findByRole("region", { name: "Active work" });

  expect(rows(active).map((entry) => [entry.title, entry.detail])).toEqual([
    ["Checkout redesign", "Story · Doing"],
    ["Tax rounding", "Bug · Blocked"],
    ["Saved carts", "Story · Doing"],
  ]);
  expect(row(active, "Tax rounding").getByText("Blocked")).toHaveClass("gv-warn");
  expect(active).toHaveTextContent("A blocked item may be waiting on someone else.");

  fireEvent.click(within(active).getByRole("button", { name: "Open work items" }));
  expect(opened(posted)).toEqual([{ type: OPEN_COLLECTION_MESSAGE, name: "Work" }]);
});

it("lists recent changes newest first, folding a burst", async () => {
  const { posted } = await renderGroupView(loadBriefing, { embedded: true });
  const changes = await screen.findByRole("region", { name: "Recent changes" });

  expect(rows(changes).map((entry) => entry.title)).toEqual([
    "Checkout redesign",
    "Tax rounding",
    "4 notes changed together",
    "Fall checklist",
  ]);
  expect(row(changes, "together").getByText("2 areas and 2 releases")).toBeVisible();

  const fold = within(changes).getByRole("button", { name: "Show the 4 notes" });
  expect(within(changes).queryByRole("button", { name: "Loop A" })).toBeNull();
  fireEvent.click(fold);
  expect(fold).toHaveAttribute("aria-expanded", "true");
  expect(within(changes).getByRole("button", { name: "Loop A" })).toBeVisible();

  fireEvent.click(within(changes).getByRole("button", { name: "See all 15 records" }));
  expect(opened(posted)).toEqual([
    expect.objectContaining({ type: OPEN_VIEW_MESSAGE, id: "group.sections" }),
  ]);
});

it("does not call an out-of-date validation run clean", async () => {
  await renderGroupView(loadBriefing, {
    group: "People",
    routes: groupRoutes({
      "GET /api/v2/validate": () => jsonReply({ ...VALIDATION_ENVELOPE, health: "stale" }),
    }),
  });

  expect(await screen.findByRole("heading", { name: "Validation out of date" })).toBeVisible();
  expect(screen.queryByText(/Validation found no issues/)).toBeNull();
});

it("shows only what a group without lifecycles or checks has: recent changes", async () => {
  await renderGroupView(loadBriefing, { group: "People" });

  expect(await screen.findByRole("heading", { name: "Nothing needs attention" })).toBeVisible();
  expect(
    screen.getAllByRole("region").map((block) => block.querySelector("h2 span")?.textContent),
  ).toEqual(["Recent changes"]);
  expect(
    within(region("Recent changes")).getByRole("button", { name: /Ada Lovelace/ }),
  ).toBeVisible();
});

it("paints every block's heading at once and fills each in when the records arrive", async () => {
  let release = () => {};

  const held = new Promise<void>((resolve) => {
    release = resolve;
  });

  await renderGroupView(loadBriefing, {
    settle: false,
    routes: groupRoutes({
      "POST /api/v1/graphql": async () => {
        await held;

        return jsonReply({ data: RECORDS_DATA });
      },
    }),
  });

  for (const name of ["Findings", "Active work", "Recent changes"])
    expect(within(region(name)).getByRole("status")).toHaveTextContent("Loading");

  release();

  await waitFor(() =>
    expect(within(region("Active work")).getByText("Checkout redesign")).toBeVisible(),
  );
});

it("fails one block's read without the others and retries it", async () => {
  let fail = true;

  // Only the findings and optional checks read link fields without neighbors.
  const isAttention = (body: string) =>
    body.includes("blockedBy") && !body.includes("neighborhood");

  const view = await renderGroupView(loadBriefing, {
    settle: false,
    routes: groupRoutes({
      "POST /api/v1/graphql": (request) =>
        fail && isAttention(request.body ?? "")
          ? jsonReply({ error: "unavailable" }, 503)
          : jsonReply({ data: RECORDS_DATA }),
    }),
  });

  const attention = await within(region("Findings")).findByRole("alert");
  expect(attention).toHaveTextContent("Could not load what needs attention");
  await waitFor(() =>
    expect(within(region("Active work")).getByText("Checkout redesign")).toBeVisible(),
  );
  expect(within(region("Recent changes")).queryByRole("alert")).toBeNull();
  expect(screen.queryByText("Loading the group…")).toBeNull();
  // The frame, findings, active work, and recent changes each read on their own.
  expect(view.http.count("POST", "/api/v1/graphql")).toBeGreaterThanOrEqual(4);

  fail = false;
  fireEvent.click(within(attention).getByRole("button", { name: "Retry" }));

  await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
  expect(await screen.findByRole("heading", { name: "6 findings on 4 records" })).toBeVisible();
});

it("says when no record has a change time", async () => {
  const people = [{ path: PATHS.ada, title: "Ada Lovelace" }];

  await renderGroupView(loadBriefing, {
    group: "People",
    routes: groupRoutes({ "POST /api/v1/graphql": () => jsonReply({ data: { Person: people } }) }),
  });

  expect(await screen.findByText("No change times recorded.")).toBeVisible();
});

it("keeps records that arrive with field errors, such as a missing required field", async () => {
  const people = [
    { path: PATHS.ada, title: "Ada Lovelace", updatedAt: new Date(NOW - 60_000).toISOString() },
  ];

  await renderGroupView(loadBriefing, {
    group: "People",
    routes: groupRoutes({
      "POST /api/v1/graphql": () =>
        jsonReply({
          data: { Person: people },
          errors: [
            { message: "required field displayName is missing", path: ["Person", "displayName"] },
          ],
        }),
    }),
  });

  const changes = await screen.findByRole("region", { name: "Recent changes" });
  expect(within(changes).getByRole("button", { name: /Ada Lovelace/ })).toBeVisible();
  expect(screen.queryByRole("alert")).toBeNull();
});

it("opens a record, its issues, and its flagged values through the workspace", async () => {
  const { posted } = await renderGroupView(loadBriefing, { embedded: true, now: NOW });
  const block = await screen.findByRole("region", { name: "Findings by record" });
  await within(block).findByText("Notes is missing");

  // Problems opens a record's whole set, so its two findings share one action.
  expect(row(block, "Notes is missing").queryByRole("button")).toBeNull();
  fireEvent.click(row(block, "Broken note link").getByRole("button", { name: "Inspect all 2" }));
  fireEvent.click(within(block).getByRole("button", { name: "Gift cards" }));
  fireEvent.click(row(block, "Stage is blocked").getByRole("button", { name: "View stage" }));

  expect(opened(posted)).toEqual([
    { type: OPEN_ISSUES_MESSAGE, scope: { kind: "note", key: PATHS.gifts } },
    { type: OPEN_NODE_MESSAGE, ref: { notePath: PATHS.gifts, kind: "NOTE", typeName: "Story" } },
    expect.objectContaining({ type: OPEN_NODE_MESSAGE }),
  ]);
});

it("refreshes when records change", async () => {
  let data = RECORDS_DATA;

  const view = await renderGroupView(loadBriefing, {
    routes: groupRoutes({ "POST /api/v1/graphql": () => jsonReply({ data }) }),
  });

  expect(await screen.findByRole("heading", { name: "6 findings on 4 records" })).toBeVisible();
  data = { ...RECORDS_DATA, Story: [], Bug: [] };
  await view.emit("node.changed");

  // Gift cards, Checkout redesign, and Tax rounding leave with their stories and bugs.
  await waitFor(() => expect(findings().map(([title]) => title)).toEqual(["Fall release"]));
});

it("keeps an optional priority with a user-only policy out of the findings", async () => {
  const reason = "Drew sets this; leave unset unless he states it.";

  const routes = Object.fromEntries(
    (["Work", "Story", "Bug"] as const).map((name) => {
      const doc = TYPE_DOCS[name];

      const priority = {
        name: "priority",
        kind: "scalar",
        typeName: "String",
        list: false,
        display: { importance: "KEY" },
        policy: { reason },
      };

      return [
        `GET /api/v1/ontology/types/${name}`,
        () =>
          jsonReply({
            type: {
              ...doc,
              fields: [...doc.fields, priority],
              profile: {
                ...doc.profile,
                gapFields: [...(doc.profile?.gapFields ?? []), "priority"],
              },
            },
            count: 0,
          }),
      ];
    }),
  );

  await renderGroupView(loadBriefing, { routes: groupRoutes(routes) });
  const block = await screen.findByRole("region", { name: "Findings by record" });

  expect(block).not.toHaveTextContent(/priority/i);
  expect(row(region("Optional checks"), "no priority").getByText(`“${reason}”`)).toBeVisible();
});

it("retries type documentation that failed to load", async () => {
  let fail = true;

  await renderGroupView(loadBriefing, {
    settle: false,
    routes: groupRoutes({
      "GET /api/v1/ontology/types/Area": () =>
        fail ? jsonReply({ error: "down" }, 500) : jsonReply({ type: TYPE_DOCS.Area, count: 0 }),
    }),
  });

  const alert = await within(region("Active work")).findByRole("alert");

  fail = false;
  fireEvent.click(within(alert).getByRole("button", { name: "Retry" }));

  await waitFor(() =>
    expect(within(region("Active work")).getByText("Checkout redesign")).toBeVisible(),
  );
});

it("reads an embedded record's own issues, and says its action opens the note", async () => {
  // SAFETY: the fixture's Story list is an array of record objects.
  const stories = (RECORDS_DATA.Story as JsonObject[]).map((story) =>
    story.path === PATHS.gifts
      ? {
          ...story,
          // As GraphQL answers: the record's path carries the fragment, its ref the note.
          path: `${PATHS.gifts}#^gift-cards`,
          ref: { notePath: PATHS.gifts, kind: "EMBEDDED", nodeId: "gift-cards", typeName: "Story" },
        }
      : story,
  );

  const scopes: string[] = [];

  const { posted } = await renderGroupView(loadBriefing, {
    embedded: true,
    routes: groupRoutes({
      "POST /api/v1/graphql": () => jsonReply({ data: { ...RECORDS_DATA, Story: stories } }),
      "GET /api/v1/validation/diagnostics": (request) => {
        scopes.push(`${request.query.get("scopeKind")}:${request.query.get("scopeKey")}`);

        return jsonReply({ diagnostics: RECORD_DIAGNOSTICS });
      },
    }),
  });

  const block = await screen.findByRole("region", { name: "Findings by record" });
  await within(block).findByText("Notes is missing");

  // The record's issueCount counts its node, so its findings come from the node.
  expect(scopes).toEqual(["node:gift-cards"]);
  fireEvent.click(within(block).getByRole("button", { name: "Inspect in note" }));
  expect(opened(posted).at(-1)).toEqual({
    type: OPEN_ISSUES_MESSAGE,
    scope: { kind: "note", key: PATHS.gifts },
  });
});

it("counts every record for See all, not just the newest it read", async () => {
  const groups = structuredClone(DISPLAY_GROUPS);
  const area = groups.groups[2]?.members.find((member) => member.name === "Area");

  if (!area) throw new Error("no Area member");
  area.count = 120;

  await renderGroupView(loadBriefing, {
    routes: groupRoutes({ "GET /api/v1/display-groups": () => jsonReply(groups) }),
  });

  const changes = await screen.findByRole("region", { name: "Recent changes" });
  expect(await within(changes).findByRole("button", { name: "See all 129 records" })).toBeVisible();
});

it("finds a note's own issue after a full page of embedded issues without counting them twice", async () => {
  const node = `${PATHS.checkout}#^gift-cards`;

  // SAFETY: the fixture's Story list is an array of record objects.
  const stories = (RECORDS_DATA.Story as JsonObject[]).map((story) =>
    story.path === PATHS.checkout
      ? // The note's count holds its own finding and 200 on the embedded record.
        { ...story, issueCount: 201 }
      : story.path === PATHS.gifts
        ? {
            ...story,
            path: node,
            issueCount: 200,
            ref: { notePath: PATHS.checkout, kind: "EMBEDDED", nodeId: node, typeName: "Story" },
          }
        : story,
  );

  const nested = Array.from({ length: 200 }, (_, index) => ({
    issueKey: `nested-${index}`,
    check: "links",
    code: "broken_note_link",
    affectedNodeIds: [node],
  }));

  const own = {
    issueKey: "checkout-own",
    check: "schema",
    code: "missing_required_field",
    field: "kind",
    message: "required field kind is missing",
  };

  const { posted } = await renderGroupView(loadBriefing, {
    embedded: true,
    routes: groupRoutes({
      "POST /api/v1/graphql": () => jsonReply({ data: { ...RECORDS_DATA, Story: stories } }),
      "GET /api/v1/validation/diagnostics": ({ query }) => {
        const limit = Number(query.get("limit"));

        if (limit > 200) return jsonReply({}, 400);

        const issues = query.get("scopeKind") === "node" ? nested : [...nested, own];
        const start = Number(query.get("cursor"));

        return jsonReply({
          diagnostics: issues.slice(start, start + limit),
          nextCursor: start + limit < issues.length ? String(start + limit) : undefined,
        });
      },
    }),
  });

  await screen.findByRole("region", { name: "Findings by record" });

  expect(screen.getByRole("heading", { name: "205 findings on 4 records" })).toBeVisible();
  await waitFor(() =>
    expect(findings().find((entry) => entry[0] === "Checkout redesign")).toEqual([
      "Checkout redesign",
      "Kind is missing",
      "Health is degraded",
    ]),
  );

  const checkout = [
    ...region("Findings by record").querySelectorAll<HTMLElement>(".gv-finding"),
  ].find((finding) => finding.querySelector("h3")?.textContent === "Checkout redesign");

  if (!checkout) throw new Error("no Checkout redesign finding");
  // Problems opens the whole note, so the action counts what it opens.
  fireEvent.click(within(checkout).getByRole("button", { name: "Inspect all 201 in note" }));
  expect(opened(posted).at(-1)).toEqual({
    type: OPEN_ISSUES_MESSAGE,
    scope: { kind: "note", key: PATHS.checkout },
  });
});

it("counts records shared by two interfaces once for See all", async () => {
  const groups = structuredClone(DISPLAY_GROUPS);
  const planning = groups.groups[2];

  if (!planning) throw new Error("no Planning group");
  // Tracked shares Story with Work; its count of 6 holds Story's 4 again.
  planning.members.push({
    ...planning.members[0],
    name: "Tracked",
    label: "Tracked item",
    pluralLabel: "Tracked items",
    count: 6,
    issueCount: 0,
    implementors: ["Story", "Memo"],
    children: [],
  });

  await renderGroupView(loadBriefing, {
    routes: groupRoutes({
      "GET /api/v1/display-groups": () => jsonReply(groups),
      "GET /api/v1/ontology/types/Tracked": () =>
        jsonReply({ type: { ...TYPE_DOCS.Work, name: "Tracked" }, count: 0 }),
    }),
  });

  const changes = await screen.findByRole("region", { name: "Recent changes" });
  // 15 Planning records and the 2 memos only Tracked holds.
  expect(await within(changes).findByRole("button", { name: "See all 17 records" })).toBeVisible();
});
