// Test helpers for the group views, over the synthetic fixtures in groups.ts.
//
// - fixtureModel(group, docs?): the GroupModel the loader would build.
// - collectionModel(name): the model of a type or interface collection, over
//   the collection fixtures in collections.ts.
// - groupRoutes(overrides?), collectionRoutes(overrides?), scopeRoutes(overrides?):
//   fake HTTP routes answering every request the loader or the scope pages
//   make, for the kit's `renderView` harness.
// - renderGroupView(load, options): renders a view module for a group, or for
//   another `context`, as the workspace frames it when `embedded`, and records
//   what it posts to the host, and waits for every block to load.
// - listed(), under(band), row(title), open(title), leaf(), answer(): what a
//   Briefing's list, its open record, and the sentence above it say.
// - seenText(element), ledgerLines(), ledgerRow(title): what a page's Ledger shows.
import type { DisplayGroup, TypeDoc, ViewContext, ViewModuleProps } from "@rhizome/kit";
import type { ComponentType } from "react";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, onTestFinished, vi } from "vitest";

import { PARAMS_CHANGED_MESSAGE, VIEW_PARAMS_MESSAGE } from "../../../src/lib/customViewMessages";
import { jsonReply, type FakeFetch } from "../../../src/test/fakeFetch";
import type { ViewRoutes } from "../../../kit/testing.tsx";
import {
  parseRecords,
  parseTableChoice,
  parseTargetViews,
  parseTypeLabels,
  type JsonObject,
  type JsonValue,
} from "../api.ts";
import { buildGroupModel, collectionGroup, planMembers, type GroupModel } from "../model.ts";
import {
  AGGREGATE_PARTS,
  SCOPE_DOCS,
  SCOPE_GROUPS,
  SUMMARIES_JSON,
  VALIDATION_ENVELOPE,
} from "./aggregate.ts";
import {
  COLLECTION_CATALOG,
  COLLECTION_DATA,
  COLLECTION_DOCS,
  COLLECTION_GROUPS,
  COLLECTION_SUMMARIES,
} from "./collections.ts";
import {
  DISPLAY_GROUPS,
  NOW,
  PATHS,
  PLANNING_GUIDE,
  RECORDS_DATA,
  TYPE_DOCS,
  TYPE_SUMMARIES,
  VIEW_CATALOG,
} from "./groups.ts";

/**
 * The model for a fixture group. `docs` replaces type documentation (to drop a
 * parent role, say), `group` replaces the group's membership, `groups` adds
 * other display groups, and `data` replaces the GraphQL records data.
 */
export function fixtureModel(
  name: string,
  options: {
    docs?: Record<string, TypeDoc>;
    group?: DisplayGroup;
    groups?: readonly DisplayGroup[];
    data?: JsonObject;
  } = {},
): GroupModel {
  const docs = new Map<string, TypeDoc>(Object.entries(options.docs ?? TYPE_DOCS));
  const group = options.group ?? DISPLAY_GROUPS.groups.find((candidate) => candidate.name === name);

  if (!group) throw new Error(`No fixture group ${name}`);
  const types = planMembers(group).flatMap((plan) => plan.concreteTypes);

  return buildGroupModel({
    group,
    groups: [
      ...(options.groups ?? []),
      ...DISPLAY_GROUPS.groups.filter((candidate) => candidate.name !== name),
      group,
    ],
    docs: Object.fromEntries(docs),
    records: parseRecords(
      options.data ?? RECORDS_DATA,
      types.flatMap((type) => docs.get(type) ?? []),
    ),
    views: parseTargetViews(VIEW_CATALOG, "group", name),
    typeLabels: parseTypeLabels(TYPE_SUMMARIES),
  });
}

/** The model of a fixture type or interface collection, as `useCollectionModel` builds it. */
export function collectionModel(
  name: string,
  options: { docs?: Record<string, TypeDoc>; data?: JsonObject } = {},
): GroupModel {
  const docs = new Map<string, TypeDoc>(Object.entries(options.docs ?? COLLECTION_DOCS));
  const group = collectionGroup(COLLECTION_GROUPS.groups, name);

  if (!group) throw new Error(`No fixture collection ${name}`);
  const kind = group.members[0].kind;
  const types = planMembers(group).flatMap((plan) => plan.concreteTypes);

  return buildGroupModel({
    group,
    groups: COLLECTION_GROUPS.groups,
    docs: Object.fromEntries(docs),
    records: parseRecords(
      options.data ?? COLLECTION_DATA,
      types.flatMap((type) => docs.get(type) ?? []),
    ),
    views: parseTargetViews(COLLECTION_CATALOG, kind, name),
    tableChoice: parseTableChoice(COLLECTION_CATALOG, kind, name),
    boardChoice: parseTableChoice(COLLECTION_CATALOG, kind, name, "kanban"),
    typeLabels: parseTypeLabels(COLLECTION_SUMMARIES),
  });
}

/** The open record's own read, which a Briefing's leaf shows beside what the model holds. */
const PREVIEW: ViewRoutes = {
  "GET /api/v1/nodes/preview": (request) => {
    const path = request.query.get("ref") ?? "";

    return jsonReply({
      ref: path,
      path,
      title: path,
      format: "markdown",
      fragmentResolved: true,
      fields: [],
      hasIssues: false,
    });
  },
};

/** The Overview's read for one type: its newest notes and its guide's title. */
const TYPE_DETAIL: JsonObject = {
  newest: [
    {
      ref: { notePath: PATHS.checkout, kind: "NOTE", typeName: "Story" },
      path: PATHS.checkout,
      title: "Checkout redesign",
      updatedAt: new Date(NOW - 3_600_000).toISOString(),
    },
  ],
  guide: { path: PLANNING_GUIDE, title: "Planning guide" },
};

/** `GET /api/v1/ontology/summary`, which type colors follow; names fall back to a stable hash. */
const ONTOLOGY_SUMMARY = { types: [], interfaces: [] };

/** Routes answering a collection loader's requests from the collection fixtures. */
export function collectionRoutes(overrides: ViewRoutes = {}): ViewRoutes {
  const routes: ViewRoutes = {
    ...PREVIEW,
    "GET /api/v2/validate": () => jsonReply(VALIDATION_ENVELOPE),
    "GET /api/v1/display-groups": () => jsonReply(COLLECTION_GROUPS),
    "GET /api/v1/views": () => jsonReply(COLLECTION_CATALOG),
    "GET /api/v1/ontology/types": () => jsonReply(COLLECTION_SUMMARIES),
    "GET /api/v1/ontology/summary": () => jsonReply(ONTOLOGY_SUMMARY),
    "POST /api/v1/graphql": () => jsonReply({ data: COLLECTION_DATA }),
    "GET /api/v1/validation/diagnostics": () => jsonReply({ diagnostics: RECORD_DIAGNOSTICS }),
  };

  for (const [name, doc] of Object.entries(COLLECTION_DOCS)) {
    routes[`GET /api/v1/ontology/types/${name}`] = () => jsonReply({ type: doc, count: 0 });
  }

  return { ...routes, ...overrides };
}

/**
 * Routes answering the scope pages' reads: one aggregate part per request,
 * every display group including `Other`, type summaries with roles, and a
 * global issue count, plus the group model's reads.
 */
export function scopeRoutes(overrides: ViewRoutes = {}): ViewRoutes {
  const routes: ViewRoutes = {
    "GET /api/v2/validate": () => jsonReply(VALIDATION_ENVELOPE),
    ...groupRoutes(),
    "POST /api/v1/graphql": (request) =>
      jsonReply({ data: request.body?.includes("OverviewType") ? TYPE_DETAIL : RECORDS_DATA }),
    "GET /api/v1/display-groups": () => jsonReply(SCOPE_GROUPS),
    "GET /api/v1/ontology/types": () => jsonReply(SUMMARIES_JSON),
    "GET /api/v1/ontology/shape": (request) => {
      const part = request.query.get("parts");

      return part === "members" || part === "links" || part === "folders"
        ? jsonReply(AGGREGATE_PARTS[part])
        : jsonReply({ error: `unexpected parts ${part}` }, 400);
    },
    "POST /api/v1/validation/summaries": (request) =>
      jsonReply({
        generation: 3,
        summaries: [
          {
            scope: { kind: "global" },
            issueCount: request.body?.includes("global") ? 5 : 0,
            affectedFileCount: 0,
            affectedNoteCount: 0,
            repairActionCount: 0,
          },
        ],
      }),
  };

  for (const [name, doc] of Object.entries(SCOPE_DOCS)) {
    routes[`GET /api/v1/ontology/types/${name}`] = () => jsonReply({ type: doc, count: 0 });
  }

  return { ...routes, ...overrides };
}

/** Routes answering the loader's requests from the fixtures; `overrides` replace any of them. */
/** The two issues on Gift cards, the one Delivery record with any. */
export const RECORD_DIAGNOSTICS: JsonValue[] = [
  {
    issueKey: "gifts-notes",
    check: "schema",
    code: "missing_required_field",
    field: "notes",
    message: "required field notes is missing",
  },
  {
    issueKey: "gifts-link",
    check: "links",
    code: "broken_note_link",
    message: "link target Payments plan does not exist",
  },
];

export function groupRoutes(overrides: ViewRoutes = {}): ViewRoutes {
  const routes: ViewRoutes = {
    ...PREVIEW,
    "GET /api/v2/validate": () => jsonReply(VALIDATION_ENVELOPE),
    "GET /api/v1/display-groups": () => jsonReply(DISPLAY_GROUPS),
    "GET /api/v1/views": () => jsonReply(VIEW_CATALOG),
    "GET /api/v1/ontology/types": () => jsonReply(TYPE_SUMMARIES),
    "GET /api/v1/ontology/summary": () => jsonReply(ONTOLOGY_SUMMARY),
    "POST /api/v1/graphql": () => jsonReply({ data: RECORDS_DATA }),
    "GET /api/v1/validation/diagnostics": () => jsonReply({ diagnostics: RECORD_DIAGNOSTICS }),
  };

  for (const [name, doc] of Object.entries(TYPE_DOCS)) {
    routes[`GET /api/v1/ontology/types/${name}`] = () => jsonReply({ type: doc, count: 0 });
  }

  return { ...routes, ...overrides };
}

type ViewModule = { default: ComponentType<ViewModuleProps> };

/** A message a framed view posted to the workspace, such as `rhizome:open-node`. */
export type PostedMessage = {
  type: string;
  ref?: JsonValue;
  name?: string;
  path?: string;
  scope?: JsonValue;
  id?: string;
  context?: JsonValue;
  folder?: string;
  beside?: boolean;
  params?: Record<string, JsonValue>;
};

/**
 * Render a view module for `group` through the kit's harness, with `Date` set
 * to `now` (the fixtures' NOW by default). With `embedded`, the view runs
 * framed by a workspace whose `postMessage` is recorded in `posted`, so
 * navigation can be asserted. Modules are reloaded so the kit sees the frame.
 */
export async function renderGroupView(
  load: () => Promise<ViewModule>,
  options: {
    group?: string;
    /** Replaces the group context, to open the view for a type or interface. */
    context?: ViewContext;
    routes?: ViewRoutes;
    embedded?: boolean;
    now?: number;
    /** A fake shared across mounts, such as one holding remembered preferences. */
    http?: FakeFetch;
    /** Wait until no block shows its loading line; true by default. */
    settle?: boolean;
  } = {},
) {
  const posted: PostedMessage[] = [];

  // Relative times and staleness read the clock; timers stay real.
  vi.useFakeTimers({ toFake: ["Date"], now: options.now ?? NOW });
  onTestFinished(() => {
    vi.useRealTimers();
    // A page that is not framed keeps its open row on the URL.
    window.history.replaceState(null, "", "/");
  });

  if (options.embedded) {
    const frame = document.createElement("iframe");
    document.body.append(frame);
    const parent = frame.contentWindow;
    const descriptor = Object.getOwnPropertyDescriptor(window, "parent");

    if (!parent || !descriptor) throw new Error("renderGroupView needs a frame window");
    Object.defineProperty(window, "parent", { configurable: true, value: parent });
    const params: Record<string, JsonValue> = {};

    vi.spyOn(parent, "postMessage").mockImplementation((message: PostedMessage) => {
      posted.push(message);

      if (message.type !== PARAMS_CHANGED_MESSAGE) return;
      // The workspace answers a changed param with the new values.
      Object.assign(params, message.params);
      window.dispatchEvent(
        new MessageEvent("message", {
          data: { type: VIEW_PARAMS_MESSAGE, params },
          origin: window.location.origin,
          source: parent,
        }),
      );
    });

    onTestFinished(() => {
      Object.defineProperty(window, "parent", descriptor);
      frame.remove();
    });
  }

  vi.resetModules();
  const { renderView } = await import("../../../kit/testing.tsx");

  const view = await renderView(load, {
    context: options.context ?? { kind: "group", group: options.group ?? "Planning" },
    view: { id: "group.test", name: "Group test", origin: "bundled" },
    // Every view with a Ledger keeps its open row in the URL; its YAML names the parameter.
    params: [
      { name: "record", kind: "string" },
      { name: "open", kind: "string" },
    ],
    routes: options.routes ?? groupRoutes(),
    http: options.http,
  });

  // Blocks that load on their own show a spinner, and a list its bars, until their reads arrive.
  // After resetModules each block re-evaluates the kit and its view modules,
  // which can outlast waitFor's 1s default while the suite's parallel workers
  // share the CPU. 3s stays inside vitest's 5s test timeout.
  if (options.settle ?? true)
    await waitFor(
      () => {
        expect(document.querySelector(".rz-loading, .rz-loading-rows")).toBeNull();
        expect(screen.queryAllByText(/^Reading(…| the last validation run)/)).toEqual([]);
      },
      { timeout: 3_000 },
    );

  return { ...view, posted };
}

/** A Briefing's list as a reader sees it: each band's heading, then its rows' titles. */
export function listed() {
  const bands: [heading: string, ...titles: string[]][] = [];

  for (const row of document.querySelectorAll(".rz-band, .rz-row")) {
    const text = (selector: string) => row.querySelector(selector)?.textContent ?? "";

    if (row.classList.contains("rz-band"))
      bands.push([[text(".rz-band-title"), text(".rz-band-count")].filter(Boolean).join(" ")]);
    else bands.at(-1)?.push(text(".rz-row-title"));
  }

  return bands;
}

/** What a row says about its record, on its second line. */
export const detail = (row: HTMLElement) => row.querySelector(".rz-row-detail")?.textContent ?? "";

/** The titles under one band; undefined when the page leaves the band out. */
export const under = (heading: string) =>
  listed()
    .find(([title]) => title === heading || title.startsWith(`${heading} `))
    ?.slice(1);

/** A row by its title, under `heading` when the title is on the page more than once. */
export function row(title: string, heading?: string) {
  let band = "";

  for (const element of document.querySelectorAll<HTMLElement>(".rz-band, .rz-row")) {
    if (element.classList.contains("rz-band"))
      band = element.querySelector(".rz-band-title")?.textContent ?? "";
    else if (
      element.querySelector(".rz-row-title")?.textContent === title &&
      (heading === undefined || heading === band)
    )
      return element;
  }

  throw new Error(`no row titled ${title}${heading ? ` under ${heading}` : ""}`);
}

/** Opens a row and returns the leaf it opens. */
export function open(title: string, heading?: string) {
  const control = row(title, heading).querySelector(".rz-row-title");

  if (control) fireEvent.click(control);

  return leaf();
}

/** The sentence above the list. */
export const answer = () => document.querySelector(".rz-answer")?.textContent ?? "";

/** An element's text without what only a screen reader gets. */
export function seenText(element: Element) {
  const copy = document.createElement("div");
  copy.innerHTML = element.innerHTML;

  for (const unseen of copy.querySelectorAll(".sr-only, [hidden]")) unseen.remove();

  return copy.textContent.trim();
}

const ledger = () => document.querySelector<HTMLElement>(".rz-sheet [role=table]")!;

/** The Ledger's lines, in order: each band as its text, each row as its cells. */
export const ledgerLines = () =>
  within(ledger())
    .getAllByRole("row")
    .slice(1)
    .map((row) =>
      row.hasAttribute("data-row")
        ? [...row.querySelectorAll(":scope > [role=cell]")].slice(1).map(seenText)
        : seenText(row),
    );

export const ledgerHeads = () =>
  within(ledger())
    .getAllByRole("columnheader")
    .map((head) => head.textContent);

/** The Ledger's row with this title. */
export function ledgerRow(title: string) {
  const row = within(ledger())
    .getAllByRole("button")
    .find((button) => button.matches(".rz-row-title") && seenText(button) === title)
    ?.closest<HTMLElement>("[role=row]");

  if (!row) throw new Error(`no row for ${title}`);

  return row;
}

/** Open a row in the leaf. */
export const openRow = (title: string) =>
  fireEvent.click(ledgerRow(title).querySelector(".rz-row-title")!);

/** The open record's leaf. */
export const leaf = () => screen.getByRole("region", { name: "Open record" });

/** The value beside a fact's label in the leaf. */
export const leafFact = (label: string) =>
  within(leaf())
    .getAllByRole("term")
    .find((term) => term.textContent === label)?.nextElementSibling?.textContent;
