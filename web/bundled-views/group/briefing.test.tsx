import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, it } from "vitest";

import {
  OPEN_COLLECTION_MESSAGE,
  OPEN_ISSUES_MESSAGE,
  OPEN_NODE_MESSAGE,
} from "../../src/lib/customViewMessages";
import { jsonReply } from "../../src/test/fakeFetch";
import type { JsonObject } from "./api.ts";
import { DISPLAY_GROUPS, NOW, PATHS, RECORDS_DATA, TYPE_DOCS } from "./__fixtures__/groups.ts";
import { VALIDATION_ENVELOPE } from "./__fixtures__/aggregate.ts";
import {
  RECORD_DIAGNOSTICS,
  answer,
  detail,
  groupRoutes,
  leaf,
  listed,
  open,
  renderGroupView,
  row,
  under,
} from "./__fixtures__/harness.tsx";

const loadBriefing = () => import("./briefing.tsx");

const opened = (posted: readonly { type: string }[]) =>
  posted.filter((message) => message.type.startsWith("rhizome:open-"));

const sentence = () => {
  const found = document.querySelector<HTMLElement>(".rz-answer");

  if (!found) throw new Error("no answer above the list");

  return found;
};

/** What the open record's leaf says is wrong with it. */
const found = () =>
  [...leaf().querySelectorAll(".gv-leaf-findings b")].map((title) => title.textContent);

/** The fixture's records with one of a type's records changed. */
const withRecord = (type: string, path: string, change: JsonObject): JsonObject => ({
  ...RECORDS_DATA,
  // SAFETY: each fixture type holds an array of record objects.
  [type]: (RECORDS_DATA[type] as JsonObject[]).map((record) =>
    record.path === path ? { ...record, ...change } : record,
  ),
});

it("lists each flagged record once, most findings first, and explains it on the leaf", async () => {
  await renderGroupView(loadBriefing);

  expect(answer()).toContain("6 findings on 4 records.");
  expect(answer()).toContain(
    "Gift cards has two validation issues. Three other records hold a value the schema flags.",
  );
  expect(under("Needs a look")).toEqual([
    "Gift cards",
    "Fall release",
    "Checkout redesign",
    "Tax rounding",
  ]);
  expect(detail(row("Gift cards", "Needs a look"))).toBe("2 validation issues");
  // Danger and risk values; required, conditionally required, and optional fields are not findings.
  expect(detail(row("Fall release", "Needs a look"))).toBe("Health is degraded, stage is at risk");

  // The first record is open, with its own issues read.
  await waitFor(() => expect(found()).toEqual(["Notes is missing", "Broken note link"]));
  open("Fall release");
  expect(found()).toEqual(["Health is degraded", "Stage is at risk"]);
  expect(open("Tax rounding", "Needs a look")).toHaveTextContent(
    "The schema marks this value as a warning, and still counts the work as active. The record leaves this list when the value changes.",
  );
  expect(document.querySelector("main")).not.toHaveTextContent("Tax rounding has no next step");
});

it("keeps a Checks view for maintainers", async () => {
  await renderGroupView(loadBriefing);
  fireEvent.click(screen.getByRole("radio", { name: "Checks" }));

  expect(screen.getByRole("radio", { name: "Checks" })).toBeChecked();
  expect(under("Needs a look, by check")).toEqual([
    "1 record has validation issues",
    "Health is degraded on 2 records",
    "Release status is at risk on 1 record",
    "Stage is blocked on 1 record",
  ]);
  // The first check opens, whatever row was open before.
  expect(leaf()).toHaveTextContent("1 record has validation issues");
  expect(open("Health is degraded on 2 records")).toHaveTextContent("Checkout redesign");
  expect(leaf()).toHaveTextContent("Fall release");
});

it("lists optional checks after the changes, each reaching exactly its records", async () => {
  const { posted } = await renderGroupView(loadBriefing, { embedded: true });

  expect(under("When you have time")).toEqual([
    "3 work items have no next step",
    "1 work item has no area",
    "1 area has no category",
    "1 release has no date",
    "2 records link to nothing else in Planning",
  ]);
  // One quiet active record says so on its own row, in gold, and on its leaf.
  expect(
    within(row("Saved carts", "Active")).getByTitle("unchanged for over 30 days"),
  ).toBeVisible();
  expect(open("Saved carts", "Active")).toHaveTextContent(
    "Its file last changed on August 24, 2026.",
  );

  // No view opens just these three, so the leaf lists them, never the whole collection.
  const blank = open("3 work items have no next step");
  const items = within(blank).getAllByRole("listitem");
  expect(items).toHaveLength(3);
  fireEvent.click(within(items[0]).getByRole("link"));

  fireEvent.click(
    within(open("1 work item has no area")).getByRole("link", { name: "Gift cards" }),
  );
  expect(
    within(open("2 records link to nothing else in Planning")).getAllByRole("listitem"),
  ).toHaveLength(2);

  expect(opened(posted)).toEqual([
    expect.objectContaining({ type: OPEN_NODE_MESSAGE }),
    {
      type: OPEN_NODE_MESSAGE,
      ref: { notePath: PATHS.gifts, kind: "NOTE", typeName: "Story" },
      beside: false,
    },
  ]);
  expect(opened(posted).some((message) => message.type === OPEN_COLLECTION_MESSAGE)).toBe(false);
});

it("says nothing needs attention in a clean group, and leads with what changed", async () => {
  await renderGroupView(loadBriefing, { group: "Library" });

  expect(answer()).toContain("Nothing needs attention. 5 records checked 2 hours ago.");
  expect(answer()).toContain("Worth a look when you have time: 1 glossary has no term");
  // Nothing is flagged or active, so neither band shows; what changed comes first.
  expect(listed().map(([title]) => title)).toEqual([
    "Recently changed 5",
    "When you have time",
    "About Library",
  ]);
  expect(leaf()).toHaveTextContent("Style memo");

  // The answer's own words open that check.
  fireEvent.click(within(sentence()).getByRole("button", { name: "1 glossary has no term" }));
  expect(within(leaf()).getByRole("heading", { level: 2 })).toHaveTextContent(
    "1 glossary has no term",
  );

  // SPEC-0111: a lifecycle without an active stage is named, with the setup hint.
  expect(open("Memos have no Active list")).toHaveTextContent("@view(stage: active)");
});

it("lists active work newest first, with its next step or summary", async () => {
  await renderGroupView(loadBriefing);

  expect(under("Active")).toEqual(["Checkout redesign", "Tax rounding", "Saved carts"]);
  expect(detail(row("Checkout redesign", "Active"))).toBe("Next step: Review the payment step");
  expect(detail(row("Saved carts", "Active"))).toBe("Keep carts across sessions.");
  expect(row("Tax rounding", "Active").querySelector("[title=Blocked]")).not.toBeNull();
});

it("lists what else changed newest first, folding records saved together", async () => {
  // With Fall release unflagged, all four records of the burst are left for this band.
  const data = withRecord("Release", PATHS.fall, { health: "ok", releaseStatus: "planned" });

  await renderGroupView(loadBriefing, {
    routes: groupRoutes({ "POST /api/v1/graphql": () => jsonReply({ data }) }),
  });

  const changed = under("Recently changed");
  expect(changed?.slice(0, 2)).toEqual(["4 notes saved together", "Fall checklist"]);
  // A record flagged or active above is not listed a second time.
  expect(changed).not.toContain("Checkout redesign");
  expect(changed).not.toContain("Loop A");
  expect(detail(row("4 notes saved together"))).toBe("Loop B, Loop A and 2 more");
  expect(row("4 notes saved together")).toHaveTextContent("2 types");

  const burst = open("4 notes saved together");
  expect(within(burst).getAllByRole("listitem")).toHaveLength(4);
  expect(within(burst).getByRole("link", { name: "Loop A" })).toBeVisible();
});

it("does not call an out-of-date validation run clean", async () => {
  await renderGroupView(loadBriefing, {
    group: "People",
    routes: groupRoutes({
      "GET /api/v2/validate": () => jsonReply({ ...VALIDATION_ENVELOPE, health: "stale" }),
    }),
  });

  await waitFor(() => expect(answer()).toContain("Validation is out of date."));
  expect(answer()).not.toContain("Nothing needs attention");
});

it("does not call a validation run it could not read clean", async () => {
  await renderGroupView(loadBriefing, {
    group: "People",
    routes: groupRoutes({ "GET /api/v2/validate": () => jsonReply({ error: "down" }, 500) }),
  });

  await waitFor(() => expect(answer()).toContain("Could not read the last validation run."));
  expect(answer()).not.toContain("Nothing needs attention");
});

it("shows only what a group without lifecycles or checks has: recent changes", async () => {
  await renderGroupView(loadBriefing, { group: "People" });

  expect(answer()).toContain("Nothing needs attention.");
  expect(listed()).toEqual([["Recently changed 2", "Ada Lovelace", "Grace Hopper"]]);
});

it("claims nothing about a group with no records", async () => {
  await renderGroupView(loadBriefing, {
    group: "People",
    routes: groupRoutes({ "POST /api/v1/graphql": () => jsonReply({ data: { Person: [] } }) }),
  });

  expect(answer()).toBe(
    "No records yet. Nothing has been written in People. Its types are below, with what each one is for.",
  );
  expect(document.querySelector("main")).not.toHaveTextContent("Nothing needs attention");
  expect(listed()).toEqual([["What goes here 1", "People"]]);
});

it("shows the list's shape until the records arrive, and claims nothing before they do", async () => {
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

  expect(await screen.findByRole("status")).toHaveTextContent("Loading this briefing");
  expect(document.querySelector("main")).not.toHaveTextContent("Nothing needs attention");

  release();

  await waitFor(() => expect(under("Active")).toContain("Checkout redesign"));
});

it("says a failed read instead of a verdict, and retries it", async () => {
  let fail = true;

  await renderGroupView(loadBriefing, {
    settle: false,
    routes: groupRoutes({
      "POST /api/v1/graphql": () =>
        fail ? jsonReply({ error: "unavailable" }, 503) : jsonReply({ data: RECORDS_DATA }),
    }),
  });

  const alert = await screen.findByRole("alert");
  expect(alert).toHaveTextContent("Could not load this briefing");
  expect(document.querySelector("main")).not.toHaveTextContent("Nothing needs attention");

  fail = false;
  fireEvent.click(within(alert).getByRole("button", { name: "Retry" }));

  await waitFor(() => expect(answer()).toContain("6 findings on 4 records."));
  expect(screen.queryByRole("alert")).toBeNull();
});

it("lists records with no change time in a band of their own", async () => {
  const people = [{ path: PATHS.ada, title: "Ada Lovelace" }];

  await renderGroupView(loadBriefing, {
    group: "People",
    routes: groupRoutes({ "POST /api/v1/graphql": () => jsonReply({ data: { Person: people } }) }),
  });

  expect(listed()).toEqual([["No change time recorded 1", "Ada Lovelace"]]);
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

  expect(under("Recently changed")).toEqual(["Ada Lovelace"]);
  expect(screen.queryByRole("alert")).toBeNull();
});

it("opens a record and its issues through the workspace", async () => {
  const { posted } = await renderGroupView(loadBriefing, { embedded: true });

  // The record's findings share one action, since Problems opens its whole set.
  fireEvent.click(within(leaf()).getByRole("button", { name: /^Problems/ }));
  fireEvent.click(within(leaf()).getByRole("link", { name: "Gift cards" }));
  expect(
    within(open("Tax rounding", "Needs a look")).queryByRole("button", { name: /^Problems/ }),
  ).toBeNull();

  expect(opened(posted)).toEqual([
    { type: OPEN_ISSUES_MESSAGE, scope: { kind: "note", key: PATHS.gifts } },
    {
      type: OPEN_NODE_MESSAGE,
      ref: { notePath: PATHS.gifts, kind: "NOTE", typeName: "Story" },
      beside: false,
    },
  ]);
});

it("reads the open record only, and says when part of it could not be read", async () => {
  let fail = true;
  const read: string[] = [];

  await renderGroupView(loadBriefing, {
    routes: groupRoutes({
      "GET /api/v1/nodes/preview": (request) => {
        const path = request.query.get("ref") ?? "";
        read.push(path);

        return fail
          ? jsonReply({ error: "down" }, 500)
          : jsonReply({
              ref: path,
              path,
              title: "Gift cards",
              format: "markdown",
              fragmentResolved: true,
              hasIssues: true,
              fields: [
                {
                  name: "stage",
                  label: "Stage",
                  kind: "scalar",
                  importance: "KEY",
                  values: [{ text: "Backlog" }],
                },
              ],
            });
      },
    }),
  });

  const partial = await within(leaf()).findByText(/^Could not read its summary and fields\./);
  expect(new Set(read)).toEqual(new Set([PATHS.gifts]));

  fail = false;
  fireEvent.click(within(leaf()).getByRole("button", { name: "Retry" }));
  await waitFor(() => expect(leaf()).toHaveTextContent("StageBacklog"));
  expect(partial).not.toBeInTheDocument();
});

it("refreshes when records change", async () => {
  let data = RECORDS_DATA;

  const view = await renderGroupView(loadBriefing, {
    routes: groupRoutes({ "POST /api/v1/graphql": () => jsonReply({ data }) }),
  });

  expect(answer()).toContain("6 findings on 4 records.");
  data = { ...RECORDS_DATA, Story: [], Bug: [] };
  await view.emit("node.changed");

  // Gift cards, Checkout redesign, and Tax rounding leave with their stories and bugs.
  await waitFor(() => expect(under("Needs a look")).toEqual(["Fall release"]));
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

  expect(under("Needs a look")).toHaveLength(4);

  for (const title of under("Needs a look") ?? [])
    expect(detail(row(title, "Needs a look"))).not.toMatch(/priority/i);
  expect(under("When you have time")).toContain("6 work items have no priority");
  expect(open("6 work items have no priority")).toHaveTextContent(`“${reason}”`);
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

  const alert = await screen.findByRole("alert");

  fail = false;
  fireEvent.click(within(alert).getByRole("button", { name: "Retry" }));

  await waitFor(() => expect(under("Active")).toContain("Checkout redesign"));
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

  await waitFor(() => expect(found()).toEqual(["Notes is missing", "Broken note link"]));

  // The record's issueCount counts its node, so its findings come from the node.
  expect(scopes).toEqual(["node:gift-cards"]);
  fireEvent.click(within(leaf()).getByRole("button", { name: /^Problems in this note/ }));
  expect(opened(posted).at(-1)).toEqual({
    type: OPEN_ISSUES_MESSAGE,
    scope: { kind: "note", key: PATHS.gifts },
  });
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

  expect(answer()).toContain("205 findings on 4 records.");
  open("Checkout redesign", "Needs a look");
  await waitFor(() => expect(found()).toEqual(["Kind is missing", "Health is degraded"]));

  // Problems opens the whole note, so the action says so.
  fireEvent.click(within(leaf()).getByRole("button", { name: /^Problems in this note/ }));
  expect(opened(posted).at(-1)).toEqual({
    type: OPEN_ISSUES_MESSAGE,
    scope: { kind: "note", key: PATHS.checkout },
  });
});

/** Planning with one more area than a read takes, saved an hour apart, and `data` for the rest. */
function manyAreas(data: JsonObject = RECORDS_DATA, issueCount = 0) {
  const groups = structuredClone(DISPLAY_GROUPS);
  const area = groups.groups[2]?.members.find((member) => member.name === "Area");

  if (!area) throw new Error("no Area member");
  area.count = 700;
  area.issueCount = issueCount;

  const areas = Array.from({ length: 501 }, (_, index) => ({
    ref: { notePath: `areas/${index}.md`, kind: "NOTE", typeName: "Area" },
    path: `areas/${index}.md`,
    title: `Area ${index}`,
    updatedAt: new Date(NOW - index * 3_600_000).toISOString(),
  }));

  return groupRoutes({
    "GET /api/v1/display-groups": () => jsonReply(groups),
    "POST /api/v1/graphql": () => jsonReply({ data: { ...data, Area: areas } }),
  });
}

it("does not call a group clean while an older record it did not read has an issue", async () => {
  const none = { Story: [], Bug: [], Release: [], ReleaseChecklist: [] };

  const { posted, unmount } = await renderGroupView(loadBriefing, {
    routes: manyAreas(none, 1),
    embedded: true,
  });

  expect(answer()).toContain("Older areas have validation issues.");
  fireEvent.click(screen.getByRole("button", { name: "See them in Problems" }));
  expect(posted.at(-1)).toEqual({
    type: OPEN_ISSUES_MESSAGE,
    scope: { kind: "type", key: "Area" },
  });
  unmount();

  await renderGroupView(loadBriefing, { routes: manyAreas(none) });
  expect(answer()).toContain(
    "Nothing recent needs attention. Most recently changed 500 records checked",
  );
});

it("opens the closed band that holds the record a link names", async () => {
  window.history.replaceState(null, "", "/?record=areas/300.md");
  await renderGroupView(loadBriefing, { routes: manyAreas() });

  expect(within(leaf()).getByRole("heading", { level: 2 })).toHaveTextContent("Area 300");
  const earlier = screen.getByRole("button", { name: /^Earlier/ });
  expect(earlier).toHaveAttribute("aria-expanded", "true");
  fireEvent.click(earlier);
  expect(earlier).toHaveAttribute("aria-expanded", "false");
});

it("says when a type holds more records than it read", async () => {
  await renderGroupView(loadBriefing, { routes: manyAreas() });

  expect(document.querySelector("main")).toHaveTextContent(
    "Showing the 500 most recently changed records of each type; Areas have more.",
  );
  // The older changes wait under one closed band, so they never bury what follows.
  const earlier = screen.getByRole("button", { name: /^Earlier/ });
  expect(earlier).toHaveAttribute("aria-expanded", "false");
  expect(under("Earlier")).toEqual([]);
  fireEvent.click(earlier);
  await waitFor(() => expect(under("Earlier")?.length).toBeGreaterThan(50));
});
