import { act, cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { queryKeys } from "../api/queryKeys";
import type { OntologySummaryResponse, ViewCatalog } from "../api/types";
import { deferredReply, graphQLRequestBody, jsonReply, withFakeFetch } from "../test/fakeFetch";
import { renderWithQueryClient } from "../test/renderWithQueryClient";
import { HomeTab } from "./HomeTab";
import { parseNotesLocation } from "./notesRoute";
import { MAX_PINS, type HomePins } from "./workspaceHomeModel";
import { homeHref } from "./workspaceHomeRoute";

const http = withFakeFetch();

const mixed: OntologySummaryResponse = {
  schemaPresent: true,
  totalNotes: 9,
  typedNotes: 6,
  untypedNotes: 3,
  ambiguousNotes: 0,
  issueNotes: 0,
  types: [
    { name: "Spec", pluralLabel: "Specs", displayGroup: "Delivery", count: 4 },
    { name: "Decision", pluralLabel: "Decisions", displayGroup: "Delivery", count: 2 },
  ],
  interfaces: [],
};

const plain: OntologySummaryResponse = {
  ...mixed,
  typedNotes: 0,
  untypedNotes: 9,
  types: [],
};

const areas: OntologySummaryResponse = {
  ...mixed,
  types: [{ name: "Area", pluralLabel: "Areas", displayGroup: "Map", count: 4 }, ...mixed.types!],
};

const catalog: ViewCatalog = {
  views: [],
  targets: [
    {
      kind: "workspace",
      name: "",
      choices: [{ id: "builtin:home", name: "Home", renderer: "home" }],
      defaultChoiceId: "builtin:home",
      panel: { kind: "none" },
    },
    {
      kind: "group",
      name: "Delivery",
      label: "Delivery & planning",
      choices: [],
      defaultChoiceId: "",
      panel: { kind: "none" },
    },
  ],
};

const README = `---
title: Readme
---
# Field guide

Notes from field visits and the dispatch desk. Start with the questions below.

## Who handles dispatch?

The dispatch desk routes every call. It keeps a log.
`;

const now = Date.now() / 1000;

const opened = (path: string, title: string, type?: string) => ({
  type,
  kind: "note",
  path,
  title,
  score: 0,
  titleMatches: [],
  pathMatches: [],
});

/** A row of the recent list: `updatedAt` in Unix seconds, as the server sends it. */
const saved = (path: string, title: string, updatedAt: number, resolvedType?: string) => ({
  ref: { notePath: path, kind: "NOTE" },
  path,
  title,
  resolvedType,
  hasIssues: false,
  updatedAt,
});

const MONDAY = saved("journal/monday.md", "Monday standup", now - 60);

const noNodes = () => jsonReply({ data: { nodes: { items: [] } } });

const serveRecent = (notes: ReturnType<typeof saved>[], count = notes.length) =>
  http.json("GET", "/api/v1/ontology/types/__all__", { count, notes });

/** A finished check of the whole vault. */
const checked = (issueCount: number, finishedAt = now - 3600) => ({
  status: issueCount ? "current_issues" : "current_clean",
  health: issueCount ? "current_issues" : "current_clean",
  generation: 1,
  publishedGeneration: 1,
  snapshot: {
    vaultIdentity: "vault",
    generation: 1,
    scope: "default",
    selectedChecks: ["broken_links"],
    startedAt: finishedAt - 5,
    finishedAt,
    durationMs: 4,
    completion: "complete",
    issueCount,
    errorCount: issueCount,
    affectedFileCount: issueCount ? 2 : 0,
    affectedNoteCount: issueCount ? 2 : 0,
    repairActionCount: 0,
    checks: [{ check: "broken_links", outcome: "completed", issueCount, durationMs: 4 }],
  },
});

function servePins(pins: HomePins) {
  http.on("GET", "/api/v1/view-preferences", (request) =>
    jsonReply({
      scope: JSON.parse(request.query.get("scope") ?? "{}"),
      revision: 1,
      values: { "home.pins": pins },
      migrationClosed: true,
    }),
  );
}

function registerReads(summary: OntologySummaryResponse, tree = ["README.md"]) {
  http
    .onGraphQL("HomeTitles", noNodes)
    .json("GET", "/api/v1/ontology/summary", summary)
    .json("GET", "/api/v2/validate", { status: "never_ran", generation: 0 })
    .json("GET", "/api/v1/views", catalog)
    .json("GET", "/api/v1/files/tree", {
      path: "",
      entries: tree.map((path) => ({ name: path, path, kind: "note", hasChildren: false })),
    })
    .on("GET", "/api/v1/files/view", (request) =>
      jsonReply({ path: request.query.get("path"), content: README }),
    )
    .json("GET", "/api/v1/nodes/preview", { error: "not found" }, 404)
    .json("GET", "/api/v1/ontology/shape", {
      rebuilding: false,
      totalNotes: 9,
      typedNotes: 6,
      untypedNotes: 3,
      ambiguousNotes: 0,
      folders: {
        rows: [
          { folder: "journal", total: 3, untyped: 3, typed: {}, untypedLinksTo: {} },
          { folder: "specs", total: 4, untyped: 0, typed: { Spec: 4 }, untypedLinksTo: {} },
        ],
      },
    })
    .json("GET", "/api/v1/find", {
      items: [opened("specs/search.md", "Search spec"), opened("specs/index.md", "Spec index")],
    })
    .on("POST", "/api/v1/find/opens", () => new Response(null, { status: 204 }));
  serveRecent([MONDAY], 9);
}

function renderHome(services: Partial<Parameters<typeof HomeTab>[0]> = {}) {
  const location = parseNotesLocation("/notes", "", "");

  const props = {
    onOpenNote: vi.fn(),
    onSelectCollection: vi.fn(),
    onSelectGroup: vi.fn(),
    onOpenSearch: vi.fn(),
    onOpenIssues: vi.fn(),
    ...services,
  };

  const tab = (active: boolean) => (
    <HomeTab
      active={active}
      summary={null}
      selection={location.selection}
      selectedType="__all__"
      location={location}
      editSession={{ session: null, replaceOps: async () => undefined, vaultKey: "vault" }}
      onStageOps={async () => undefined}
      {...props}
    />
  );

  const rendered = renderWithQueryClient(tab(true));

  act(() =>
    rendered.queryClient.setQueryData(queryKeys.status(), {
      vaultName: "/Users/someone/Field notes",
    }),
  );

  return { ...rendered, ...props, hide: () => rendered.rerender(tab(false)) };
}

const table = (name = "Home") => screen.findByRole("table", { name });

/** The titles of the list's rows, from the band with this heading to the next one. */
function rowsUnder(list: HTMLElement, heading: RegExp) {
  const titles: string[] = [];
  let inside = false;

  for (const row of within(list).getAllByRole("row")) {
    const band = within(row).queryByRole("heading", { level: 2 });

    if (band) inside = heading.test(band.textContent ?? "");
    else if (inside) titles.push(row.querySelector(".rz-row-title")?.textContent ?? "");
  }

  return titles.filter(Boolean);
}

const leaf = (name: string | RegExp) => screen.findByRole("article", { name });

const param = (name: string) => new URLSearchParams(window.location.search).get(name);

function goBackTo(url: string) {
  act(() => {
    window.history.replaceState(null, "", url);
    window.dispatchEvent(new PopStateEvent("popstate"));
  });
}

beforeEach(() => {
  window.history.replaceState(null, "", "/notes");
  window.localStorage.clear();
  window.HTMLElement.prototype.scrollIntoView = vi.fn();
});

describe("All notes Home", () => {
  it("opens on the notes to go back to, what changed, and the vault's groups", async () => {
    registerReads(mixed);
    const home = renderHome();
    const list = await table();

    expect(await screen.findByRole("heading", { name: "Field notes" })).toBeVisible();
    // The guide goes by its own heading, not its file name.
    expect(await within(list).findByRole("link", { name: "Field guide" })).toBeVisible();
    await within(list).findByRole("link", { name: "Search spec" });
    await waitFor(() =>
      expect(rowsUnder(list, /^Continue/)).toEqual(["Field guide", "Search spec", "Spec index"]),
    );
    await waitFor(() => expect(rowsUnder(list, /^Changed/)).toEqual(["Monday standup"]));

    const groups = screen.getByRole("navigation", { name: "In this vault" });
    fireEvent.click(within(groups).getByRole("button", { name: "Delivery & planning 6" }));
    expect(home.onSelectGroup).toHaveBeenCalledWith("Delivery");
    fireEvent.click(within(groups).getByRole("button", { name: "No type 3" }));
    expect(home.onSelectCollection).toHaveBeenCalledWith("__untyped__");

    expect(screen.getByRole("button", { name: "About this page" })).toHaveAccessibleDescription(
      /Counts come from the 9 notes Rhizome has indexed, 3 of them without a type\./,
    );
    expect(screen.getByRole("button", { name: "Find a note" })).toBeVisible();
  });

  it("shows the note opened last beside the list, and the guide where nothing was opened", async () => {
    registerReads(mixed);
    const home = renderHome();

    expect(await leaf("Search spec")).toBeVisible();
    fireEvent.click(await within(await table()).findByRole("link", { name: "Field guide" }));

    const guide = await leaf("Field guide");
    expect(within(guide).getByText(/Notes from field visits and the dispatch desk/)).toBeVisible();
    // The leaf's title already says the guide's name.
    expect(within(guide).getAllByRole("heading", { name: "Field guide" })).toHaveLength(1);
    expect(param("open")).toBe("README.md");
    fireEvent.click(within(guide).getByRole("link", { name: "Open" }));
    expect(home.onOpenNote).toHaveBeenCalledWith("README.md", "activate");

    cleanup();
    window.history.replaceState(null, "", "/notes");
    http.json("GET", "/api/v1/find", { items: [] });
    renderHome();
    expect(await leaf("Field guide")).toBeVisible();
  });

  it("leaves the address to the tab opened while its own waits to be written", async () => {
    registerReads(mixed);
    const home = renderHome();
    const list = await table();
    fireEvent.click(await within(list).findByRole("link", { name: "Field guide" }));
    fireEvent.click(await within(list).findByRole("link", { name: "Search spec" }));

    window.history.replaceState(null, "", "/notes?note=other.md");
    home.hide();
    await new Promise((resolve) => setTimeout(resolve, 300));
    expect(window.location.search).toBe("?note=other.md");
  });

  it("says where to type fields in a vault without types, and lists notes by folder", async () => {
    registerReads(plain);
    renderHome();
    const list = await table();

    expect(await screen.findByText("No note has a type yet.")).toBeVisible();
    expect(await within(list).findByRole("columnheader", { name: "Folder" })).toBeVisible();
    // The list holds 1 of 9 notes, so it says so and leads to the rest.
    expect(await within(list).findByText(/These are the newest 1 of 9 notes\./)).toBeVisible();
    fireEvent.click(await within(list).findByRole("button", { name: "Every note by folder" }));
    expect(param("home")).toBe("map");
    expect(param("map")).toBe("folders");
  });

  it("says what to do in an empty vault", async () => {
    registerReads({ ...plain, totalNotes: 0, untypedNotes: 0 });
    renderHome();

    expect(await screen.findByText("No notes yet")).toBeVisible();
  });

  it("keeps opened notes in view beside a long list of pins, and expands to all of them", async () => {
    registerReads(mixed);
    http.json("GET", "/api/v1/find", {
      items: ["f", "g", "h"].map((name) =>
        opened(`specs/${name}.md`, `Spec ${name.toUpperCase()}`),
      ),
    });
    servePins({
      intro: null,
      notes: ["a", "b", "c", "d", "e"].map((name) => ({
        path: `specs/${name}.md`,
        title: `Spec ${name.toUpperCase()}`,
      })),
    });
    renderHome();
    const list = await table();

    await waitFor(() =>
      expect(rowsUnder(list, /^Continue 9/)).toEqual([
        "Field guide",
        "Spec A",
        "Spec B",
        "Spec C",
        "Spec F",
        "Spec G",
      ]),
    );

    const find = http.requests("GET", "/api/v1/find")[0];
    expect(Object.fromEntries(find.query)).toMatchObject({ q: "", kind: "note", opened: "true" });

    fireEvent.click(await within(list).findByRole("button", { name: "3 more" }));
    await waitFor(() => expect(rowsUnder(list, /^Continue 9/)).toHaveLength(9));
    fireEvent.click(await within(list).findByRole("button", { name: "Show fewer" }));
    await waitFor(() => expect(rowsUnder(list, /^Continue 9/)).toHaveLength(6));

    // Back, or a link, may name a row past the first few.
    goBackTo(homeHref({ selected: "specs/h.md" }));
    expect(await leaf("Spec H")).toBeVisible();
    await waitFor(() => expect(rowsUnder(list, /^Continue 9/)).toHaveLength(9));
  });

  it("pins and unpins from a row and from the leaf", async () => {
    registerReads(mixed);
    renderHome();
    const list = await table();
    fireEvent.click(await within(list).findByRole("link", { name: "Monday standup" }));

    const note = await leaf("Monday standup");
    fireEvent.click(within(note).getByRole("button", { name: "Pin" }));
    await waitFor(() => expect(rowsUnder(list, /^Continue 4/)[1]).toBe("Monday standup"));
    expect(within(note).getByRole("button", { name: "Unpin" })).toBeVisible();

    fireEvent.click(await within(list).findByRole("button", { name: "Unpin Monday standup" }));
    await waitFor(() => expect(rowsUnder(list, /^Continue 3/)).not.toContain("Monday standup"));
  });

  it("says the pins are full instead of dropping one", async () => {
    registerReads(mixed);
    servePins({
      intro: null,
      notes: Array.from({ length: MAX_PINS }, (_, index) => ({
        path: `n${index}.md`,
        title: `Note ${index}`,
      })),
    });
    renderHome();

    const pin = await screen.findByRole("button", { name: "Pin Search spec" });
    await waitFor(() => expect(pin).toBeDisabled());
    expect(pin).toHaveAttribute("title", "12 notes are pinned. Unpin one to pin another.");
  });

  it("shows a new open even when the initial reading history is still loading", async () => {
    registerReads(plain, []);
    const first = deferredReply<{ items: [] }>();
    let initial = true;
    http.on("GET", "/api/v1/find", (request) => {
      if (request.query.get("opened") !== "true") return jsonReply({ items: [] });

      if (initial) {
        initial = false;

        return first.promise;
      }

      return jsonReply({ items: [opened("journal/monday.md", "Monday standup")] });
    });
    const home = renderHome();
    const list = await table();
    await waitFor(() => expect(initial).toBe(false));
    fireEvent.click(await within(list).findByRole("link", { name: "Monday standup" }), {
      metaKey: true,
    });
    expect(home.onOpenNote).toHaveBeenCalledWith("journal/monday.md", "beside");
    await waitFor(() => expect(http.count("POST", "/api/v1/find/opens")).toBe(1));
    await waitFor(() => expect(rowsUnder(list, /^Continue/)).toEqual(["Monday standup"]));
    first.resolve({ items: [] });
  });

  it("puts files saved within a minute on one row, whose leaf names every note", async () => {
    registerReads(mixed);
    serveRecent([
      MONDAY,
      saved("notes/loose.md", "Loose note", now - 600),
      saved("specs/a.md", "Spec A", now - 601, "Spec"),
      saved("specs/b.md", "Spec B", now - 602, "Spec"),
      saved("specs/c.md", "Decision C", now - 603, "Decision"),
      saved("old.md", "Old note", now - 3 * 24 * 3600),
    ]);
    const home = renderHome();
    const list = await table();

    // A note with a type stands for the rest.
    fireEvent.click(await within(list).findByRole("button", { name: "Spec A and 3 more" }));
    expect(await within(list).findByText("2 specs, 1 decision and 1 without a type")).toBeVisible();

    const event = await leaf("4 notes saved together");
    expect(within(event).getAllByRole("listitem")).toHaveLength(4);
    fireEvent.click(within(event).getByRole("link", { name: "Decision C" }));
    expect(home.onOpenNote).toHaveBeenCalledWith("specs/c.md", "activate");
  });

  it("lists a fresh copy by folder, where every file has one date", async () => {
    registerReads(plain, []);
    http.json("GET", "/api/v1/find", { items: [] }).json("GET", "/api/v2/validate", checked(0));
    serveRecent(
      ["readings/river.md", "log/one.md", "Everything.md", "log/two.md"].map((path) =>
        saved(path, path.split("/").at(-1)!.replace(".md", ""), now - 30),
      ),
    );
    renderHome();
    const list = await table();

    expect(await screen.findByText("4 notes in 2 folders,")).toBeVisible();
    await waitFor(() => expect(rowsUnder(list, /^Top folder 1/)).toEqual(["Everything"]));
    await waitFor(() => expect(rowsUnder(list, /^log 2/)).toEqual(["one", "two"]));
    await waitFor(() =>
      expect(within(list).queryByRole("heading", { name: /^Changed/ })).toBeNull(),
    );
    // Home has every note in hand, so it does not count folders.
    expect(http.count("GET", "/api/v1/ontology/shape")).toBe(0);
    expect(await leaf("Everything")).toBeVisible();
  });

  it("lists a large fresh copy's folders instead of a hundred notes with one date", async () => {
    registerReads(plain, []);
    http.json("GET", "/api/v1/find", { items: [] });
    serveRecent(
      Array.from({ length: 5 }, (_, index) =>
        saved(`log/${index}.md`, `Entry ${index}`, now - 30 - index),
      ),
      9,
    );
    renderHome();
    const list = await table();

    await within(list).findByRole("button", { name: "journal" });
    await waitFor(() => expect(rowsUnder(list, /^Folders/)).toEqual(["journal", "specs"]));
    await waitFor(() => expect(within(list).queryByRole("link", { name: "Entry 0" })).toBeNull());
    expect(await leaf("journal")).toBeVisible();
  });
});

describe("Home's answer", () => {
  it("says nothing needs fixing only after a complete, current check", async () => {
    registerReads(mixed);
    http.json("GET", "/api/v2/validate", checked(0));
    renderHome();

    expect(await screen.findByText("Nothing needs fixing.")).toBeVisible();
    expect(screen.queryByRole("heading", { name: /^Needs a look/ })).toBeNull();
    // A clean check has no kinds of problem to read.
    expect(http.count("POST", "/api/v1/validation/groups")).toBe(0);
  });

  it("lists the kinds of problem the last check found, dated from its Unix seconds", async () => {
    registerReads(mixed);
    // Ten days ago in seconds; read as milliseconds it would land in January 1970.
    const at = now - 10 * 24 * 3600;
    http.json("GET", "/api/v2/validate", checked(3, at)).json("POST", "/api/v1/validation/groups", {
      generation: 1,
      groups: [
        { check: "broken_links", issueCount: 3, affectedFileCount: 2, applicableRepairCount: 0 },
      ],
    });
    const home = renderHome();
    const list = await table();

    expect(await screen.findByText("3 problems in 2 notes.")).toBeVisible();

    const day = new Date(at * 1000).toLocaleDateString(undefined, {
      month: "short",
      day: "numeric",
    });

    expect(
      screen.getByText(new RegExp(`The other 7 have none\\. Checked on ${day}`)),
    ).toBeVisible();

    fireEvent.click(await within(list).findByRole("button", { name: "Broken links" }));
    const finding = await leaf("Broken links");
    expect(within(finding).getByText("2 files")).toBeVisible();
    fireEvent.click(within(finding).getByRole("button", { name: "Open in Problems" }));
    expect(home.onOpenIssues).toHaveBeenCalledWith({
      kind: "group",
      check: "broken_links",
      code: "",
      variant: "",
    });
  });

  it.each([
    ["never ran", { status: "never_ran", generation: 0 }, "This vault has not been checked yet."],
    [
      "is out of date",
      { ...checked(0), status: "stale", health: "stale" },
      "Notes changed since the last check.",
    ],
    [
      "failed",
      { ...checked(0), status: "failed", health: "failed", error: "Out of disk space." },
      "The last check failed.",
    ],
  ])("never reads a check that %s as all clear", async (_, reply, verdict) => {
    registerReads(mixed);
    http.json("GET", "/api/v2/validate", reply);
    renderHome();

    expect(await screen.findByText(verdict)).toBeVisible();
    expect(screen.queryByText("Nothing needs fixing.")).toBeNull();
  });

  it("calls a clean result the last one read once a later read fails, and retries that read", async () => {
    registerReads(mixed);
    http.json("GET", "/api/v2/validate", checked(0));
    const { queryClient } = renderHome();
    expect(await screen.findByText("Nothing needs fixing.")).toBeVisible();

    http.json("GET", "/api/v2/validate", { error: "boom" }, 500);
    await act(() => queryClient.refetchQueries({ queryKey: queryKeys.validation() }));
    expect(await screen.findByText("The last check could not be read.")).toBeVisible();
    expect(
      screen.getByText(/From the last successful read: The check .* found nothing/),
    ).toBeVisible();
    expect(screen.queryByText("Nothing needs fixing.")).toBeNull();

    http.json("GET", "/api/v2/validate", checked(0));
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByText("Nothing needs fixing.")).toBeVisible();
  });

  it("says when the check cannot be read, and keeps every other block", async () => {
    registerReads(mixed);
    http.json("GET", "/api/v2/validate", { error: "boom" }, 500);
    renderHome();
    const list = await table();

    expect(await screen.findByText("The last check could not be read.")).toBeVisible();
    expect(await within(list).findByRole("link", { name: "Monday standup" })).toBeVisible();
    expect(await within(list).findByRole("link", { name: "Search spec" })).toBeVisible();
  });
});

describe("Home's guide", () => {
  it("suggests a note named for the vault, and changes or drops the guide on request", async () => {
    registerReads(mixed, ["notes.md"]);
    const named = opened("concepts/field-notes-overview.md", "Field notes overview", "Concept");
    http
      .on("GET", "/api/v1/find", (request) =>
        jsonReply({
          items:
            request.query.get("opened") === "true"
              ? []
              : request.query.get("q") === "search"
                ? [opened("specs/search.md", "Search spec")]
                : [named],
        }),
      )
      .on("GET", "/api/v1/files/view", (request) =>
        jsonReply({
          path: request.query.get("path"),
          content: request.query.get("path")?.startsWith("concepts")
            ? "# Field notes overview\n\nWhat the vault holds and how to read it.\n"
            : "# Search spec\n",
        }),
      );
    renderHome();
    const list = await table();

    const guide = await leaf("Field notes overview");
    fireEvent.click(within(guide).getByRole("button", { name: "Use another guide" }));
    fireEvent.change(screen.getByRole("searchbox", { name: /introduce this vault/ }), {
      target: { value: "search" },
    });
    const matches = await screen.findByRole("list", { name: "Matching notes" });
    fireEvent.click(await within(matches).findByRole("button", { name: /Search spec/ }));
    await waitFor(() => expect(rowsUnder(list, /^Continue/)).toEqual(["Search spec"]));

    fireEvent.click(
      within(await leaf("Search spec")).getByRole("button", { name: "Use another guide" }),
    );
    fireEvent.click(screen.getByRole("button", { name: "Use no guide" }));
    // Neither the chosen guide nor the suggested one comes back.
    await waitFor(() =>
      expect(within(list).queryByRole("heading", { name: /^Continue/ })).toBeNull(),
    );

    // Any note can then be the guide.
    const note = await leaf("Monday standup");
    fireEvent.click(within(note).getByRole("button", { name: "Use as guide" }));
    await waitFor(() => expect(rowsUnder(list, /^Continue/)).toHaveLength(1));
  });

  const GUIDE_LINKS = {
    path: "README.md",
    content: [
      "# Field guide",
      "",
      "- [Where am I?](#context)",
      "- [[a-agent-reliable|Is an added agent reliable?]]",
      "- [Elsewhere](https://example.com/)",
      "",
      "## Context",
      "",
      "Notes from field visits.",
    ].join("\n"),
    links: [
      {
        target: "assertions/a-agent-reliable.md",
        resolvedNotePath: "assertions/a-agent-reliable.md",
        text: "a-agent-reliable",
        kind: "wikilink",
      },
    ],
  };

  it("opens the guide's links where the server resolved them, headings included", async () => {
    registerReads(mixed);
    http.json("GET", "/api/v1/find", { items: [] }).json("GET", "/api/v1/files/view", GUIDE_LINKS);
    const home = renderHome();
    const guide = await leaf("Field guide");

    fireEvent.click(await within(guide).findByRole("link", { name: "Where am I?" }));
    expect(home.onOpenNote).toHaveBeenCalledWith("README.md#context", "activate");
    fireEvent.click(within(guide).getByRole("link", { name: "Is an added agent reliable?" }));
    expect(home.onOpenNote).toHaveBeenLastCalledWith("assertions/a-agent-reliable.md", "activate");
    expect(within(guide).getByRole("link", { name: "Elsewhere" })).toHaveAttribute(
      "href",
      "https://example.com/",
    );
  });

  it("opens whole notes in a vault without a schema, where a heading would be an error", async () => {
    registerReads({ ...plain, schemaPresent: false });
    http.json("GET", "/api/v1/find", { items: [] }).json("GET", "/api/v1/files/view", GUIDE_LINKS);
    const home = renderHome();
    const guide = await leaf("Field guide");

    fireEvent.click(await within(guide).findByRole("link", { name: "Where am I?" }));
    expect(home.onOpenNote).toHaveBeenCalledWith("README.md", "activate");
  });
});

describe("Recently changed", () => {
  const TUESDAY = saved("journal/tuesday.md", "Tuesday standup", now - 30);

  const openRecent = () => {
    window.history.replaceState(null, "", homeHref({ mode: "recent" }));

    return renderHome();
  };

  it("catches up from a personal marker that only the reader moves", async () => {
    registerReads(plain);
    openRecent();
    const list = await table("Recently changed");

    expect(await screen.findByText(/changed today|last change was/)).toBeVisible();
    fireEvent.click(await screen.findByRole("button", { name: "Mark caught up" }));
    expect(await screen.findByText(/^Nothing changed since you caught up/)).toBeVisible();
    expect(
      await within(list).findByRole("heading", { name: "You were caught up here" }),
    ).toBeVisible();
    expect(screen.getByRole("button", { name: "Mark caught up" })).toBeDisabled();
    // The list is bounded, so it still says so.
    expect(await within(list).findByText(/These are the newest 1 of 9 notes\./)).toBeVisible();
  });

  it("moves the marker to a change in the middle, from its row and from the leaf", async () => {
    registerReads(plain);
    serveRecent([TUESDAY, MONDAY], 9);
    openRecent();
    const list = await table("Recently changed");

    fireEvent.click(await within(list).findByRole("link", { name: "Monday standup" }));
    fireEvent.click(
      within(await leaf("Monday standup")).getByRole("button", { name: "Caught up" }),
    );
    expect(await screen.findByText(/^1 note changed since you caught up/)).toBeVisible();
    await waitFor(() =>
      expect(rowsUnder(list, /^Since you caught up/)).toEqual(["Tuesday standup"]),
    );
    await waitFor(() =>
      expect(rowsUnder(list, /^You were caught up here/)).toEqual(["Monday standup"]),
    );
  });

  it("never reports a failed read as nothing changed, and retries it", async () => {
    registerReads(plain);
    http.json("GET", "/api/v1/ontology/types/__all__", { error: "boom" }, 500);
    openRecent();

    expect(await screen.findByRole("alert")).toHaveTextContent(/Could not load recent changes/);
    expect(screen.queryByText(/Nothing (has )?changed/)).toBeNull();
    expect(screen.queryByRole("button", { name: "Mark caught up" })).toBeNull();

    serveRecent([MONDAY]);
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(await screen.findByRole("button", { name: "Mark caught up" })).toBeEnabled();
  });

  it("withholds caught-up claims while a refresh runs or fails, and marks only what it showed", async () => {
    registerReads(plain);
    const { queryClient } = openRecent();
    const list = await table("Recently changed");
    const mark = await screen.findByRole("button", { name: "Mark caught up" });
    await waitFor(() => expect(mark).toBeEnabled());
    fireEvent.click(mark);
    await screen.findByText(/^Nothing changed since you caught up/);

    // A refresh is in flight: the cached list cannot vouch for what changed since.
    const refresh = deferredReply<unknown>();
    http.on("GET", "/api/v1/ontology/types/__all__", () => refresh.promise);
    void queryClient.invalidateQueries({ queryKey: queryKeys.ontology.recent(100) });
    expect(await screen.findByText("Checking for newer changes…")).toBeVisible();
    expect(screen.queryByText(/^Nothing changed/)).toBeNull();
    expect(screen.getByRole("button", { name: "Mark caught up" })).toBeDisabled();
    await waitFor(() =>
      expect(within(list).queryByRole("button", { name: "Caught up to here" })).toBeNull(),
    );

    refresh.resolve({ error: "boom" }, 500);
    expect(await screen.findByText(/Newer changes could not be loaded/)).toBeVisible();
    expect(screen.queryByText(/^Nothing changed/)).toBeNull();
    expect(screen.queryByRole("button", { name: "Mark caught up" })).toBeNull();

    // The marker sits at the newest change shown, so an edit made after it but
    // before the click still counts as new.
    serveRecent([TUESDAY, MONDAY]);
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(await screen.findByText(/^1 note changed since you caught up/)).toBeVisible();
    await waitFor(() =>
      expect(rowsUnder(list, /^Since you caught up/)).toEqual(["Tuesday standup"]),
    );
  });

  it("fails in its own block on Home, with the rest still there", async () => {
    registerReads(mixed);
    http.json("GET", "/api/v1/ontology/types/__all__", { error: "boom" }, 500);
    renderHome();
    const list = await table();

    expect(await within(list).findByRole("alert")).toHaveTextContent(/recent changes/);
    expect(await within(list).findByRole("link", { name: "Search spec" })).toBeVisible();
    await waitFor(() => expect(within(list).queryByText("Nothing has changed yet.")).toBeNull());
    expect(screen.getByRole("button", { name: "Mark caught up" })).toBeDisabled();
  });
});

const areaNodes = [
  { path: "areas/riders.md", title: "Rider experience", frontmatter: {}, content: "" },
  {
    path: "areas/booking.md",
    title: "Trip booking",
    frontmatter: { parent: "[[areas/riders]]" },
    content: "",
  },
  { path: "areas/platform.md", title: "Platform", frontmatter: {}, content: "" },
  {
    path: "areas/api.md",
    title: "API",
    frontmatter: { parent: "[[areas/platform]]" },
    content: "",
  },
];

describe("Browse all notes", () => {
  it("lists the vault by type and folder, opens each full list, and goes back", async () => {
    registerReads(mixed);
    const home = renderHome();

    fireEvent.click(await screen.findByRole("button", { name: "Browse all notes" }));
    expect(param("home")).toBe("map");
    const types = await table("All notes by type");
    expect(await screen.findByText(/6 have a type and 3 do not\./)).toBeVisible();
    await waitFor(() =>
      expect(rowsUnder(types, /^Delivery & planning 6/)).toEqual(["Specs", "Decisions"]),
    );

    fireEvent.click(await within(types).findByRole("button", { name: "Decisions" }));
    expect(param("area")).toBe("type:Decision");
    const decisions = await leaf("Decisions");
    fireEvent.click(within(decisions).getByRole("button", { name: "List them all" }));
    expect(home.onSelectCollection).toHaveBeenCalledWith("Decision");
    fireEvent.click(within(decisions).getByRole("button", { name: "Open group" }));
    expect(home.onSelectGroup).toHaveBeenCalledWith("Delivery");

    fireEvent.click(screen.getByRole("button", { name: "Folders" }));
    const folders = await table("All notes by folder");
    fireEvent.click(await within(folders).findByRole("button", { name: "specs" }));
    fireEvent.click(within(await leaf("specs")).getByRole("button", { name: "List every note" }));
    expect(home.onOpenSearch).toHaveBeenCalledWith({ folder: "specs" });

    goBackTo("/notes");
    expect(await table()).toBeVisible();
  });

  it("opens a group's named default view, not the reader's last layout there", async () => {
    registerReads(mixed);
    http.json("GET", "/api/v1/views", {
      ...catalog,
      targets: [
        catalog.targets[0],
        {
          ...catalog.targets[1],
          choices: [
            { id: 'view:["delivery.home","custom"]', name: "Home", renderer: "custom" },
            { id: 'view:["group.sections","custom"]', name: "Sections", renderer: "custom" },
          ],
          defaultChoiceId: 'view:["delivery.home","custom"]',
        },
      ],
    });
    const home = renderHome({ onOpenView: vi.fn() });
    const groups = await screen.findByRole("navigation", { name: "In this vault" });

    fireEvent.click(await within(groups).findByRole("button", { name: /^Delivery & planning/ }));
    expect(home.onOpenView).toHaveBeenCalledWith('view:["delivery.home","custom"]', {
      kind: "group",
      group: "Delivery",
    });
    expect(home.onSelectGroup).not.toHaveBeenCalled();
  });

  it("reads every area only here, nests them, and says when they are partial", async () => {
    registerReads(areas);
    const first: unknown[] = [];
    http.onGraphQL("HomeAreas", (request) => {
      first.push(graphQLRequestBody(request).variables?.first);

      return jsonReply({ data: { notes: { nodes: areaNodes, pageInfo: { truncated: true } } } });
    });
    renderHome();
    await within(await table()).findByRole("link", { name: "Search spec" });
    expect(first).toEqual([]);

    fireEvent.click(screen.getByRole("button", { name: "Browse all notes" }));
    const list = await table("All notes by type");
    expect(await within(list).findByText(/These are the first 4 areas of 4/)).toBeVisible();
    expect(first).toHaveLength(1);
    expect(first[0]).toBeGreaterThan(200);
    await waitFor(() =>
      expect(rowsUnder(list, /^Areas 4/)).toEqual([
        "Platform",
        "API",
        "Rider experience",
        "Trip booking",
      ]),
    );

    fireEvent.click(await within(list).findByRole("link", { name: "Rider experience" }));
    const area = await leaf("Rider experience");
    fireEvent.click(within(area).getByRole("button", { name: "Trip booking" }));
    expect(await leaf("Trip booking")).toBeVisible();
    await waitFor(() => expect(param("area")).toBe("areas/booking.md"));
  });

  it("lists folders in a vault without groups, whose notes go by their titles", async () => {
    registerReads(plain, ["journal/monday.md"]);
    renderHome();

    fireEvent.click(await screen.findByRole("button", { name: "Browse all notes" }));
    const list = await table("All notes by folder");
    expect(await screen.findByText("9 notes in 2 folders.")).toBeVisible();
    expect(await within(list).findByRole("button", { name: "journal" })).toBeVisible();
    const journal = await leaf("journal");
    expect(
      (await within(journal).findAllByRole("link", { name: "Monday standup" })).length,
    ).toBeGreaterThan(0);
  });

  it("keeps the folder sort in the URL, so Back returns to it", async () => {
    registerReads(plain);
    window.history.replaceState(null, "", homeHref({ mode: "map", map: "folders" }));
    renderHome();
    const list = await table("All notes by folder");

    fireEvent.click(await within(list).findByRole("button", { name: "Newest change" }));
    expect(param("sort")).toBe("latest");
    const sorted = window.location.href;

    goBackTo("/notes");
    await table();
    goBackTo(sorted);
    expect(
      within(await table("All notes by folder")).getByRole("columnheader", {
        name: "Newest change",
      }),
    ).toHaveAttribute("aria-sort", "descending");
  });
});

describe("Home's reads", () => {
  /** Records the notes each HomeTitles request asks about. */
  function recordTitles(titles: Record<string, string>) {
    const calls: string[][] = [];

    http.onGraphQL("HomeTitles", (request) => {
      const refs = graphQLRequestBody(request).variables?.refs;
      calls.push(Array.isArray(refs) ? refs.map(String) : []);

      return jsonReply({
        data: {
          nodes: {
            items: Object.entries(titles).map(([path, title]) => ({
              requestedRef: path,
              node: { path, title, resolvedType: "Spec" },
            })),
          },
        },
      });
    });

    return calls;
  }

  it("opens with bounded reads: no folder counts, area records or problem kinds", async () => {
    registerReads(areas);
    renderHome();
    await within(await table()).findByRole("link", { name: "Search spec" });
    await leaf("Search spec");

    expect(http.count("GET", "/api/v1/ontology/shape")).toBe(0);
    expect(http.count("POST", "/api/v1/validation/groups")).toBe(0);
    // The guide's text and the open note's, and no other note's.
    await waitFor(() =>
      expect(
        http
          .requests("GET", "/api/v1/files/view")
          .map((request) => request.query.get("path"))
          .sort(),
      ).toEqual(["README.md", "specs/search.md"]),
    );
  });

  it("takes the titles of recent notes from the recent list", async () => {
    registerReads(mixed);
    http.json("GET", "/api/v1/find", {
      items: [opened("assertions/a-dec-guide-gaps.md", "a-dec-guide-gaps", "Spec")],
    });
    serveRecent([
      saved("assertions/a-dec-guide-gaps.md", "Setup guide had gaps", now - 60, "Spec"),
    ]);
    const calls = recordTitles({});
    renderHome();
    const list = await table();

    await waitFor(() =>
      expect(rowsUnder(list, /^Continue/)).toEqual(["Field guide", "Setup guide had gaps"]),
    );
    expect(calls).toEqual([]);
  });

  it("looks up only opened and pinned notes outside the recent list, once it has arrived", async () => {
    registerReads(mixed);
    const recent = deferredReply<unknown>();
    servePins({ intro: null, notes: [{ path: "old/pinned.md", title: "pinned" }] });
    http
      .json("GET", "/api/v1/find", {
        items: [opened("recent/in-list.md", "in-list", "Spec"), opened("old/opened.md", "opened")],
      })
      .on("GET", "/api/v1/ontology/types/__all__", () => recent.promise);

    const calls = recordTitles({
      "old/opened.md": "Old Opened Title",
      "old/pinned.md": "Old Pinned Title",
    });

    const { queryClient } = renderHome();
    const list = await table();

    // Opened notes and pins are here while the recent list is not, so the lookup waits.
    await within(list).findByRole("link", { name: "in-list" });
    expect(calls).toEqual([]);
    // A type nobody has looked up yet is not "No type".
    expect(within(list).queryByText("No type")).toBeNull();

    const inList = saved("recent/in-list.md", "Recent Title", now - 60, "Spec");
    recent.resolve({ count: 120, notes: [inList] });
    await waitFor(() =>
      expect(rowsUnder(list, /^Continue/)).toEqual([
        "Field guide",
        "Old Pinned Title",
        "Recent Title",
        "Old Opened Title",
      ]),
    );
    expect(calls).toEqual([["old/opened.md", "old/pinned.md"]]);

    // When both notes change, the recent list's titles win, with no further lookup.
    serveRecent(
      [
        saved("old/pinned.md", "Fresh Pinned Title", now - 10, "Decision"),
        saved("old/opened.md", "Fresh Opened Title", now - 20, "Decision"),
        inList,
      ],
      120,
    );
    await act(async () => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.ontology.all() });
    });
    await waitFor(() =>
      expect(rowsUnder(list, /^Continue/)).toEqual([
        "Field guide",
        "Fresh Pinned Title",
        "Recent Title",
        "Fresh Opened Title",
      ]),
    );
    const settled = calls.length;
    await act(async () => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.ontology.all() });
    });
    expect(calls).toHaveLength(settled);
  });

  it("still finds opened titles when the recent list fails", async () => {
    registerReads(mixed);
    http
      .json("GET", "/api/v1/ontology/types/__all__", { error: "boom" }, 500)
      .json("GET", "/api/v1/find", { items: [opened("old/opened.md", "opened")] });
    const calls = recordTitles({ "old/opened.md": "Recovered Title" });
    renderHome();

    expect(
      await within(await table()).findByRole("link", { name: "Recovered Title" }),
    ).toBeVisible();
    expect(calls).toEqual([["old/opened.md"]]);
  });

  it("never asks the ontology for titles in a vault without a schema", async () => {
    registerReads({ ...plain, schemaPresent: false });
    const summary = deferredReply<OntologySummaryResponse>();
    http
      .on("GET", "/api/v1/ontology/summary", () => summary.promise)
      .json("GET", "/api/v1/find", { items: [opened("old/untyped.md", "Untyped Heading")] });
    const calls = recordTitles({});
    renderHome();
    const list = await table();

    // Recent and opened are here while the summary is not, so the lookup waits.
    await within(list).findByRole("link", { name: "Untyped Heading" });
    await within(list).findByRole("link", { name: "Monday standup" });
    expect(calls).toEqual([]);

    summary.resolve({ ...plain, schemaPresent: false });
    await screen.findByText("No note has a type yet.");
    expect(calls).toEqual([]);
  });
});
