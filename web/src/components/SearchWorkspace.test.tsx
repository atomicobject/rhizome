import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { WorkspaceSearchResponse } from "../api/types";
import { queryKeys } from "../api/queryKeys";
import { deferredReply, jsonReply, withFakeFetch } from "../test/fakeFetch";
import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { SearchWorkspace } from "./SearchWorkspace";
import type { SearchTab } from "./useNoteTabs";

const PREVIEW = {
  ref: "docs/spec.md#requirements-1234",
  path: "docs/spec.md",
  title: "Identifier contract",
  format: "markdown",
  summary: "How a record keeps its name when its note moves.",
  fragmentResolved: true,
  fields: [],
  hasIssues: false,
};

/** The open result, beside the list. */
const leaf = () => screen.getByRole("article");

const openFilter = () => fireEvent.click(screen.getByRole("button", { name: /^Filter/ }));

const tab: SearchTab = {
  id: "search-tab:1",
  kind: "search",
  query: "embedded identifiers",
  filters: { scope: "all", noteType: null, folder: null },
  scrollTop: 0,
};

describe("search tab scroll restoration", () => {
  const http = withFakeFetch();

  beforeEach(() => {
    http.json("GET", "/api/v1/ontology/summary", { types: [], interfaces: [] });
  });

  it.each(["ranked", "folder"])("does not rewind live scrolling in a %s tab", async (kind) => {
    http.json("GET", "/api/v1/search", { count: 0, matches: [] });
    http.json("GET", "/api/v1/ontology/types/__all__", { count: 0, notes: [] });
    const searchTab = { ...tab, query: kind === "folder" ? "" : tab.query, scrollTop: 80 };
    const onScrollPosition = vi.fn();

    const workspace = (scrollTop: number, active = true, restoreReady = true) => (
      <SearchWorkspace
        tab={{ ...searchTab, scrollTop }}
        active={active}
        restoreReady={restoreReady}
        types={[]}
        onRefineSearch={vi.fn()}
        onOpenNote={vi.fn()}
        onScrollPosition={onScrollPosition}
      />
    );

    const { rerender } = render(workspace(80, true, false));
    await screen.findByText(kind === "folder" ? "No notes" : "No matches");
    const container = screen.getByRole("main").querySelector(".rz-sheet")!;
    expect(container.scrollTop).toBe(0);
    rerender(workspace(80));
    await waitFor(() => expect(container.scrollTop).toBe(80));

    container.scrollTop = 120;
    fireEvent.scroll(container);
    expect(onScrollPosition).toHaveBeenLastCalledWith(tab.id, 120);
    // Native scrolling can advance before React commits the previous scroll event.
    container.scrollTop = 160;
    rerender(workspace(120));
    expect(container.scrollTop).toBe(160);

    rerender(workspace(160, false));
    container.scrollTop = 0;
    rerender(workspace(160));
    expect(container.scrollTop).toBe(160);

    rerender(workspace(0));
    expect(container.scrollTop).toBe(160);
    rerender(
      <SearchWorkspace
        tab={{ ...searchTab, scrollTop: 0, filters: { ...tab.filters, folder: "Notes" } }}
        active
        types={[]}
        onRefineSearch={vi.fn()}
        onOpenNote={vi.fn()}
        onScrollPosition={onScrollPosition}
      />,
    );
    await waitFor(() => expect(container.scrollTop).toBe(0));
  });
});

describe("SearchWorkspace", () => {
  const http = withFakeFetch();

  beforeEach(() => {
    http.json("GET", "/api/v1/ontology/summary", { types: [], interfaces: [] });
  });

  beforeEach(() => {
    window.history.replaceState({}, "", "/notes?search=embedded+identifiers");
    http.json("GET", "/api/v1/nodes/preview", PREVIEW);
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  function renderSearch(
    response?: WorkspaceSearchResponse | null,
    query = tab.query,
    viewParams?: string,
  ) {
    if (response !== null) {
      http.json(
        "GET",
        "/api/v1/search",
        response ?? {
          count: 1,
          total: 1,
          matches: [
            {
              type: "note",
              path: "docs/spec.md",
              title: "Embedded identifiers",
              snippetStatus: "available",
              snippet: "Durable embedded identifiers keep links stable.",
              nodeRef: {
                notePath: "docs/spec.md",
                fragment: "requirements-1234",
                kind: "structural",
              },
            },
          ],
        },
      );
    }

    const onRefineSearch = vi.fn();
    const onOpenNote = vi.fn();
    const onScrollPosition = vi.fn();

    const workspace = (viewParams?: string) => (
      <SearchWorkspace
        tab={{ ...tab, query, viewParams }}
        active
        types={[
          { name: "Spec", label: "Spec", count: 1, role: "note" },
          {
            name: "AcceptanceCriterion",
            label: "Acceptance criterion",
            count: 4,
            role: "embedded",
          },
        ]}
        onRefineSearch={onRefineSearch}
        onOpenNote={onOpenNote}
        onScrollPosition={onScrollPosition}
      />
    );

    const rendered = render(workspace(viewParams));

    /** Gives the tab the record now on the URL, as the shell does. */
    const followURL = () => rendered.rerender(workspace(window.location.search));

    return { ...rendered, followURL, onRefineSearch, onOpenNote, onScrollPosition };
  }

  it.each(["_FallbackNote", "_FallbackSection"])(
    "hides internal search type %s",
    async (noteType) => {
      renderSearch({
        count: 1,
        total: 1,
        matches: [{ type: "note", noteType, title: "Plain section", path: "plain.md" }],
      });
      expect(await screen.findByRole("button", { name: "Plain section" })).toBeVisible();
      expect(screen.queryByText(new RegExp(noteType))).toBeNull();
    },
  );

  it("renders genuine excerpts and opens canonical note targets", async () => {
    const { onOpenNote } = renderSearch();

    expect(await screen.findByRole("heading", { name: "Search results" })).toBeVisible();
    expect(screen.getByText("for “embedded identifiers”")).toBeVisible();
    const result = await screen.findByRole("button", { name: "Embedded identifiers" });
    expect(leaf()).toHaveTextContent("Durable embedded identifiers keep links stable.");

    // A click selects. Opening is the leaf's action, or a click that asks for a second pane.
    fireEvent.click(result);
    expect(onOpenNote).not.toHaveBeenCalled();
    fireEvent.click(result, { metaKey: true });
    expect(onOpenNote).toHaveBeenLastCalledWith("docs/spec.md#requirements-1234", "beside");
    fireEvent.click(within(leaf()).getByRole("button", { name: /^Open note/ }));
    expect(onOpenNote).toHaveBeenLastCalledWith("docs/spec.md#requirements-1234", "activate");
  });

  it("offers only the types a whole note can have", async () => {
    const { onRefineSearch } = renderSearch();

    openFilter();
    const type = screen.getByLabelText("Search note type");
    expect(
      within(type)
        .getAllByRole("option")
        .map((option) => option.textContent),
    ).toEqual(["Any type", "Spec"]);
    fireEvent.change(type, { target: { value: "Spec" } });
    expect(onRefineSearch).toHaveBeenCalledWith("search-tab:1", {
      scope: "all",
      noteType: "Spec",
      folder: null,
    });
  });

  it("applies a folder on Enter or when the filter closes, and only when it changed", () => {
    const { onRefineSearch } = renderSearch();

    openFilter();
    const folder = screen.getByRole("textbox", { name: "Search folder" });
    fireEvent.keyDown(folder, { key: "Enter" });
    expect(onRefineSearch).not.toHaveBeenCalled();
    fireEvent.change(folder, { target: { value: "docs" } });
    expect(onRefineSearch).not.toHaveBeenCalled();
    fireEvent.keyDown(folder, { key: "Enter" });
    expect(onRefineSearch).toHaveBeenLastCalledWith("search-tab:1", {
      scope: "all",
      noteType: null,
      folder: "docs",
    });

    // Leaving the filter applies the field; Escape gives the change up.
    fireEvent.change(folder, { target: { value: "pkg/" } });
    fireEvent.mouseDown(document.body);
    expect(screen.queryByRole("textbox", { name: "Search folder" })).toBeNull();
    expect(onRefineSearch).toHaveBeenCalledTimes(2);

    openFilter();
    const again = screen.getByRole("textbox", { name: "Search folder" });
    fireEvent.change(again, { target: { value: "web" } });
    fireEvent.keyDown(again, { key: "Escape" });
    expect(screen.queryByRole("textbox", { name: "Search folder" })).toBeNull();
    expect(onRefineSearch).toHaveBeenCalledTimes(2);
  });

  it("rejects root-only folder values in ranked search and preserves the active folder", () => {
    const unfiltered = renderSearch();

    openFilter();
    const unfilteredInput = screen.getByRole("textbox", { name: "Search folder" });

    for (const value of ["/", "///", " / "]) {
      fireEvent.change(unfilteredInput, { target: { value } });
      fireEvent.keyDown(unfilteredInput, { key: "Enter" });
      expect(unfilteredInput).toHaveValue("");
    }

    fireEvent.change(unfilteredInput, { target: { value: "///" } });
    fireEvent.mouseDown(document.body);
    expect(unfiltered.onRefineSearch).not.toHaveBeenCalled();

    // Leading/trailing slashes around a vault-relative folder still apply.
    openFilter();
    const validInput = screen.getByRole("textbox", { name: "Search folder" });
    fireEvent.change(validInput, { target: { value: "/docs/" } });
    fireEvent.keyDown(validInput, { key: "Enter" });
    expect(unfiltered.onRefineSearch).toHaveBeenCalledWith("search-tab:1", {
      scope: "all",
      noteType: null,
      folder: "/docs/",
    });
    unfiltered.unmount();

    // A ranked tab already narrowed to a folder keeps that selection instead of broadening or submitting "/".
    const onRefineSearch = vi.fn();
    render(
      <SearchWorkspace
        tab={{ ...tab, filters: { scope: "all", noteType: null, folder: "docs" } }}
        active
        types={[]}
        onRefineSearch={onRefineSearch}
        onOpenNote={vi.fn()}
        onScrollPosition={vi.fn()}
      />,
    );

    openFilter();
    const scopedInput = screen.getByRole("textbox", { name: "Search folder" });
    expect(scopedInput).toHaveValue("docs");
    fireEvent.change(scopedInput, { target: { value: "/" } });
    fireEvent.blur(scopedInput);
    expect(scopedInput).toHaveValue("docs");
    fireEvent.change(scopedInput, { target: { value: "///" } });
    fireEvent.keyDown(scopedInput, { key: "Enter" });
    expect(scopedInput).toHaveValue("docs");
    expect(onRefineSearch).not.toHaveBeenCalled();

    // Intentionally clearing the folder still works.
    fireEvent.change(scopedInput, { target: { value: "" } });
    fireEvent.blur(scopedInput);
    expect(onRefineSearch).toHaveBeenCalledWith("search-tab:1", {
      scope: "all",
      noteType: null,
      folder: "",
    });
  });

  it("reads the open note at its canonical target, for its summary and its note's name", async () => {
    renderSearch();
    await screen.findByRole("button", { name: "Embedded identifiers" });

    await waitFor(() =>
      expect(http.requests("GET", "/api/v1/nodes/preview")[0]?.query.get("ref")).toBe(
        "docs/spec.md#requirements-1234",
      ),
    );
    expect(await screen.findByText(PREVIEW.summary)).toBeVisible();
    expect(leaf()).toHaveTextContent("Identifier contract");
    expect(http.count("GET", "/api/v1/nodes/preview")).toBe(1);
  });

  it.each([
    {
      query: "  embedded\tidentifiers  ",
      text: "Embedded identifiers stay EMBEDDED.",
      marks: ["Embedded", "identifiers", "EMBEDDED"],
    },
    {
      query: "C++ [x] a.b (go) $5 ^end? foo|bar path\\name {2} *",
      text: "C++ [x] a.b (go) $5 ^end? foo|bar path\\name {2} * axb foo bar",
      marks: ["C++", "[x]", "a.b", "(go)", "$5", "^end?", "foo|bar", "path\\name", "{2}", "*"],
    },
    { query: "ab abc", text: "abcABab", marks: ["ab", "AB", "ab"] },
    { query: "abc ab", text: "abcABab", marks: ["abc", "AB", "ab"] },
    { query: "café 東京 😀", text: "CAFÉ東京😀 café", marks: ["CAFÉ", "東京", "😀", "café"] },
    { query: "absent", text: "Original text stays intact.", marks: [] },
    { query: " \t ", text: "Original text stays intact.", marks: [] },
  ])("preserves literal highlight markup for $query", async ({ query, text, marks }) => {
    renderSearch(
      {
        count: 1,
        total: 1,
        matches: [
          {
            type: "note",
            path: "docs/spec.md",
            title: text,
            snippetStatus: "available",
            snippet: text,
          },
        ],
      },
      query,
    );

    const title = await screen.findByRole("button", { name: text });

    const excerpt = within(leaf()).getByText(
      (_, element) => element?.className === "rz-leaf-lead" && element.textContent === text,
    );

    for (const element of [title, excerpt]) {
      expect(element?.textContent).toBe(text);
      expect(
        Array.from(element?.querySelectorAll("mark") ?? [], (mark) => mark.textContent),
      ).toEqual(marks);
    }
  });

  it("keeps missing excerpts honest and refines the current stable tab", async () => {
    const { onRefineSearch } = renderSearch({
      count: 1,
      total: 1,
      matches: [
        {
          type: "note",
          path: "docs/spec.md",
          title: "Embedded identifiers",
          snippetStatus: "unavailable",
        },
      ],
    });

    expect(await screen.findByText("Excerpt unavailable.")).toBeVisible();
    fireEvent.click(screen.getByRole("tab", { name: "Notes" }));
    expect(onRefineSearch).toHaveBeenCalledWith("search-tab:1", {
      scope: "notes",
      noteType: null,
      folder: null,
    });
  });

  it("appends continuation pages and navigates code to an available line", async () => {
    http.on("GET", "/api/v1/search", (request) => {
      const token = request.query.get("continuationToken");

      return jsonReply<WorkspaceSearchResponse>(
        token
          ? {
              count: 1,
              total: 2,
              matches: [
                {
                  type: "code",
                  path: "pkg/search/service.go",
                  title: "Service.Search",
                  startLine: 81,
                  snippetStatus: "available",
                  snippet: "func (s *Service) Search()",
                },
              ],
            }
          : {
              count: 1,
              total: 2,
              continuationToken: "page-two",
              matches: [
                {
                  type: "note",
                  path: "docs/spec.md",
                  title: "Search contract",
                  snippetStatus: "available",
                  snippet: "Search preserves ranked evidence.",
                },
              ],
            },
      );
    });
    http.json("GET", "/api/v1/files/view", {
      path: "pkg/search/service.go",
      lang: "go",
      content: Array.from({ length: 90 }, (_, line) => `line ${line + 1}`).join("\n"),
      relatedNotes: [{ path: "docs/spec.md", title: "Search contract" }],
    });
    const { onOpenNote } = renderSearch(null);

    await screen.findByRole("button", { name: "Search contract" });
    fireEvent.click(screen.getByRole("button", { name: "Load more results" }));
    const code = await screen.findByRole("button", { name: "Service.Search" });
    expect(screen.getByRole("button", { name: "Search contract" })).toBeVisible();
    expect(http.requests("GET", "/api/v1/search").at(-1)?.query.get("continuationToken")).toBe(
      "page-two",
    );

    // The source is read for the open result only, from the line the symbol starts on.
    expect(http.count("GET", "/api/v1/files/view")).toBe(0);
    fireEvent.click(code);
    expect(await screen.findByText(/^line 81/)).toBeVisible();
    fireEvent.click(within(leaf()).getByRole("button", { name: "Search contract" }));
    expect(onOpenNote).toHaveBeenCalledWith("docs/spec.md", "activate");

    fireEvent.click(within(leaf()).getByRole("button", { name: /^Open source/ }));
    await waitFor(() =>
      expect(window.location.href).toContain("/explorer?file=pkg%2Fsearch%2Fservice.go&line=81"),
    );
  });

  it("opens the result its URL names from a later page, and nothing else before it", async () => {
    const code = { type: "code", path: "pkg/service.go", fqn: "service.Search", title: "Search" };

    http.on("GET", "/api/v1/search", (request) =>
      jsonReply<WorkspaceSearchResponse>(
        request.query.get("continuationToken")
          ? { count: 1, total: 2, matches: [code] }
          : {
              count: 1,
              total: 2,
              continuationToken: "page-two",
              matches: [{ type: "note", path: "docs/spec.md", title: "Search contract" }],
            },
      ),
    );
    http.json("GET", "/api/v1/files/view", { path: code.path, lang: "go", content: "" });
    renderSearch(null, tab.query, "record=pkg%2Fservice.go%23service.Search");

    await waitFor(() => expect(leaf()).toHaveAccessibleName("Search"));
    // Reading the note's preview would mean it had been opened on the way.
    expect(http.count("GET", "/api/v1/nodes/preview")).toBe(0);

    fireEvent.click(await screen.findByRole("button", { name: "Search contract" }));
    expect(new URLSearchParams(window.location.search).get("record")).toBe("docs/spec.md#");
  });

  const codeMatch = (
    path: string,
    title: string,
    extra: Partial<NonNullable<WorkspaceSearchResponse["matches"]>[number]> = {},
  ) => ({ type: "code", path, title, symbol: title, ...extra });

  it("distinguishes same-path code anchors with equal or missing FQN across selection, keyboard navigation, open source, and refresh", async () => {
    const matches = [
      codeMatch("src/parser.rs", "Parser", {
        kind: "type",
        fqn: "crate::parser::Parser",
        anchorID: "anc-struct",
        startLine: 10,
        endLine: 16,
        score: 0.95,
      }),
      codeMatch("src/parser.rs", "parse", {
        kind: "method",
        fqn: "crate::parser::Parser",
        anchorID: "anc-method",
        startLine: 40,
        endLine: 52,
        score: 0.85,
      }),
      codeMatch("src/parser.rs", "parser.rs", {
        kind: "module",
        fqn: "",
        anchorID: "anc-module",
        startLine: 1,
        endLine: 1,
        score: 0.75,
      }),
      codeMatch("src/parser.rs", "helper", {
        kind: "function",
        fqn: "",
        anchorID: "anc-helper",
        startLine: 70,
        endLine: 75,
        score: 0.65,
      }),
    ];

    let refreshed = false;
    http.on("GET", "/api/v1/search", () =>
      jsonReply<WorkspaceSearchResponse>({
        count: matches.length,
        total: matches.length,
        matches: refreshed
          ? [...matches].reverse().map((match, index) => ({ ...match, score: 0.99 - index * 0.1 }))
          : matches,
      }),
    );
    http.json("GET", "/api/v1/files/view", {
      path: "src/parser.rs",
      lang: "rust",
      content: Array.from({ length: 80 }, (_, index) => `line ${index + 1}`).join("\n"),
    });

    const { followURL, queryClient } = renderSearch(null);

    // Clicking the second match sharing FQN opens line 40, not line 10.
    fireEvent.click(await screen.findByRole("button", { name: "parse" }));
    followURL();
    await waitFor(() => expect(leaf().querySelector("pre")).toHaveTextContent(/^line 40\b/));
    expect(leaf()).toHaveTextContent("src/parser.rs:40");
    const methodRecord = new URLSearchParams(window.location.search).get("record");
    expect(methodRecord).toBe("src/parser.rs#anchor:anc-method:crate%3A%3Aparser%3A%3AParser");

    // Refreshing with re-sorted scores preserves the selected method and its Open source target.
    refreshed = true;
    await act(() => queryClient.invalidateQueries({ queryKey: queryKeys.search.all() }));
    await waitFor(() =>
      expect(within(screen.getByRole("table")).getAllByRole("button")[0]).toHaveAccessibleName(
        "helper",
      ),
    );
    expect(leaf()).toHaveTextContent("src/parser.rs:40");
    expect(leaf().querySelector("pre")).toHaveTextContent(/^line 40\b/);

    fireEvent.click(within(leaf()).getByRole("button", { name: /^Open source/ }));
    expect(window.location.search).toBe("?file=src%2Fparser.rs&line=40");

    // Keyboard navigation moves cleanly across same-path anchors without sticking.
    window.history.replaceState(
      {},
      "",
      `/notes?search=embedded+identifiers&record=${encodeURIComponent(methodRecord!)}`,
    );
    followURL();
    fireEvent.keyDown(document.body, { key: "k" });
    followURL();
    expect(leaf()).toHaveAccessibleName("parser.rs");
    await waitFor(() => expect(leaf().querySelector("pre")).toHaveTextContent(/^line 1\b/));

    // Selecting a second FQN-less anchor on the same path opens line 70, not line 1.
    fireEvent.click(screen.getByRole("button", { name: "helper" }));
    await waitFor(() =>
      expect(new URLSearchParams(window.location.search).get("record")).toBe(
        "src/parser.rs#anchor:anc-helper",
      ),
    );
    followURL();
    expect(leaf()).toHaveTextContent("src/parser.rs:70");
    await waitFor(() => expect(leaf().querySelector("pre")).toHaveTextContent(/^line 70\b/));
    fireEvent.click(within(leaf()).getByRole("button", { name: /^Open source/ }));
    expect(window.location.search).toBe("?file=src%2Fparser.rs&line=70");
  });

  it("uses source identity instead of ordinal IDs for same-path code results without anchorID", async () => {
    const matches = [
      codeMatch("src/parser.rs", "parse", {
        kind: "function",
        startLine: 10,
        endLine: 14,
        score: 0.9,
      }),
      codeMatch("src/parser.rs", "parse", {
        kind: "function",
        startLine: 40,
        endLine: 44,
        score: 0.85,
      }),
      codeMatch("src/parser.rs", "new", {
        kind: "method",
        fqn: "crate::Parser",
        score: 0.8,
      }),
      codeMatch("src/parser.rs", "run", {
        kind: "method",
        fqn: "crate::Parser",
        score: 0.75,
      }),
      codeMatch("src/parser.rs", "parser.rs", {
        kind: "module",
        score: 0.7,
      }),
    ];

    let refreshed = false;
    http.on("GET", "/api/v1/search", () =>
      jsonReply<WorkspaceSearchResponse>({
        count: matches.length,
        total: matches.length,
        matches: refreshed ? [...matches].reverse() : matches,
      }),
    );
    http.json("GET", "/api/v1/files/view", {
      path: "src/parser.rs",
      lang: "rust",
      content: Array.from({ length: 50 }, (_, index) => `line ${index + 1}`).join("\n"),
    });

    const { followURL, queryClient } = renderSearch(null);

    const parseRows = await screen.findAllByRole("button", { name: "parse" });
    expect(parseRows).toHaveLength(2);
    fireEvent.click(parseRows[1]!);
    followURL();
    await waitFor(() => expect(leaf().querySelector("pre")).toHaveTextContent(/^line 40\b/));
    const line40Record = new URLSearchParams(window.location.search).get("record");
    expect(line40Record).toBeTruthy();
    expect(line40Record).not.toMatch(/#2$/);

    // Reordering on refresh keeps the line 40 match open.
    refreshed = true;
    await act(() => queryClient.invalidateQueries({ queryKey: queryKeys.search.all() }));
    await waitFor(() =>
      expect(within(screen.getByRole("table")).getAllByRole("button")[0]).toHaveAccessibleName(
        "parser.rs",
      ),
    );
    expect(leaf()).toHaveTextContent("src/parser.rs:40");
    fireEvent.click(within(leaf()).getByRole("button", { name: /^Open source/ }));
    expect(window.location.search).toBe("?file=src%2Fparser.rs&line=40");

    // Equal FQN + equal kind without startLine still distinguishes by symbol without ordinal suffix.
    fireEvent.click(screen.getByRole("button", { name: "run" }));
    await waitFor(() =>
      expect(new URLSearchParams(window.location.search).get("record")).toBeTruthy(),
    );
    followURL();
    expect(leaf()).toHaveAccessibleName("run");
    expect(new URLSearchParams(window.location.search).get("record")).not.toMatch(/#2$/);

    // Whole-file result opens without a line parameter.
    fireEvent.click(screen.getByRole("button", { name: "parser.rs" }));
    followURL();
    expect(leaf()).toHaveAccessibleName("parser.rs");
    await waitFor(() => expect(leaf().querySelector("pre")).toHaveTextContent(/^line 1\b/));
    fireEvent.click(within(leaf()).getByRole("button", { name: /^Open source/ }));
    expect(window.location.search).toBe("?file=src%2Fparser.rs");
  });

  it("preserves unambiguous legacy code deep links for real anchored payloads across pagination and refresh", async () => {
    const anchored = codeMatch("pkg/service.go", "Search", {
      kind: "method",
      fqn: "service.Search",
      anchorID: "anc-service-search",
      startLine: 81,
      endLine: 95,
      score: 0.8,
    });

    const note = { type: "note", path: "docs/spec.md", title: "Search contract", score: 0.9 };

    let refreshed = false;
    http.on("GET", "/api/v1/search", (request) =>
      jsonReply<WorkspaceSearchResponse>(
        refreshed
          ? { count: 2, total: 2, matches: [anchored, note] }
          : request.query.get("continuationToken")
            ? { count: 1, total: 2, matches: [anchored] }
            : { count: 1, total: 2, continuationToken: "page-two", matches: [note] },
      ),
    );
    http.json("GET", "/api/v1/files/view", {
      path: "pkg/service.go",
      lang: "go",
      content: Array.from({ length: 95 }, (_, index) => `line ${index + 1}`).join("\n"),
    });

    const { queryClient } = renderSearch(
      null,
      tab.query,
      "record=pkg%2Fservice.go%23service.Search",
    );

    await waitFor(() => expect(leaf()).toHaveAccessibleName("Search"));
    expect(await screen.findByText(/^line 81$/)).toBeVisible();
    expect(http.count("GET", "/api/v1/nodes/preview")).toBe(0);

    // Refreshing and reordering still keeps the legacy-linked result open.
    refreshed = true;
    await act(() => queryClient.invalidateQueries({ queryKey: queryKeys.search.all() }));
    await waitFor(() => expect(leaf()).toHaveAccessibleName("Search"));
    expect(leaf()).toHaveTextContent("pkg/service.go:81");

    fireEvent.click(within(leaf()).getByRole("button", { name: /^Open source/ }));
    expect(window.location.search).toBe("?file=pkg%2Fservice.go&line=81");
  });

  it("preserves an unambiguous legacy empty-FQN deep link and does not collapse an ambiguous one", async () => {
    http.json("GET", "/api/v1/files/view", {
      path: "src/main.py",
      lang: "python",
      content: Array.from({ length: 30 }, (_, index) => `line ${index + 1}`).join("\n"),
    });

    const single = renderSearch(
      {
        count: 2,
        total: 2,
        matches: [
          { type: "note", path: "docs/spec.md", title: "Spec" },
          codeMatch("src/main.py", "main", {
            kind: "function",
            anchorID: "anc-main",
            startLine: 12,
            endLine: 18,
          }),
        ],
      },
      tab.query,
      "record=src%2Fmain.py%23",
    );

    await waitFor(() => expect(leaf()).toHaveAccessibleName("main"));
    expect(await screen.findByText(/^line 12$/)).toBeVisible();
    single.unmount();

    // When two results share the legacy `src/main.py#`, it is ambiguous and selecting the second
    // result still opens its own line and writes its canonical identity.
    const { followURL } = renderSearch(
      {
        count: 2,
        total: 2,
        matches: [
          codeMatch("src/main.py", "main.py", {
            kind: "module",
            anchorID: "anc-mod",
            startLine: 1,
            endLine: 1,
          }),
          codeMatch("src/main.py", "main", {
            kind: "function",
            anchorID: "anc-main",
            startLine: 12,
            endLine: 18,
          }),
        ],
      },
      tab.query,
      "record=src%2Fmain.py%23",
    );

    await screen.findByRole("button", { name: "main" });
    fireEvent.click(screen.getByRole("button", { name: "main" }));
    followURL();
    expect(await screen.findByText(/^line 12$/)).toBeVisible();
    expect(new URLSearchParams(window.location.search).get("record")).toBe(
      "src/main.py#anchor:anc-main",
    );
  });

  it("keeps a clicked preview anchor selected when the full search adds another same-path same-FQN anchor", async () => {
    const fn = codeMatch("a.go", "A", {
      kind: "function",
      fqn: "p.A",
      anchorID: "fn",
      startLine: 20,
      endLine: 25,
      score: 0.9,
    });

    const mod = codeMatch("a.go", "a.go", {
      kind: "module",
      fqn: "p.A",
      anchorID: "mod",
      startLine: 1,
      endLine: 1,
      score: 0.85,
    });

    const unrelated = codeMatch("b.go", "Other", {
      kind: "function",
      fqn: "p.Other",
      anchorID: "other",
      startLine: 5,
      endLine: 8,
      score: 0.99,
    });

    const full = deferredReply<WorkspaceSearchResponse>();
    http.on("GET", "/api/v1/search", (request) =>
      request.query.get("preview")
        ? jsonReply<WorkspaceSearchResponse>({ count: 1, total: 1, matches: [fn] })
        : full.promise,
    );
    http.json("GET", "/api/v1/files/view", {
      path: "a.go",
      lang: "go",
      content: Array.from({ length: 30 }, (_, index) => `line ${index + 1}`).join("\n"),
    });

    const { followURL } = renderSearch(null);
    fireEvent.click(await screen.findByRole("button", { name: "A" }));
    followURL();
    await waitFor(() => expect(leaf()).toHaveAccessibleName("A"));
    expect(new URLSearchParams(window.location.search).get("record")).toBe("a.go#anchor:fn:p.A");

    full.resolve({ count: 3, total: 3, matches: [unrelated, mod, fn] });
    await screen.findByRole("button", { name: "Other" });
    expect(leaf()).toHaveAccessibleName("A");
    expect(leaf()).toHaveTextContent("a.go:20");
    await waitFor(() => expect(leaf().querySelector("pre")).toHaveTextContent(/^line 20\b/));

    fireEvent.click(within(leaf()).getByRole("button", { name: /^Open source/ }));
    expect(window.location.search).toBe("?file=a.go&line=20");
  });

  it("keeps a clicked preview symbol open when full search rolls it up into a unique same-FQN module anchor", async () => {
    const fn = codeMatch("a.go", "A", {
      kind: "function",
      fqn: "p.A",
      anchorID: "fn",
      startLine: 20,
      endLine: 25,
      score: 0.9,
    });

    const mod = codeMatch("a.go", "a.go", {
      kind: "module",
      fqn: "p.A",
      anchorID: "mod",
      startLine: 1,
      endLine: 1,
      score: 0.85,
    });

    const unrelated = codeMatch("b.go", "Other", {
      kind: "function",
      fqn: "p.Other",
      anchorID: "other",
      startLine: 5,
      endLine: 8,
      score: 0.99,
    });

    const full = deferredReply<WorkspaceSearchResponse>();
    http.on("GET", "/api/v1/search", (request) =>
      request.query.get("preview")
        ? jsonReply<WorkspaceSearchResponse>({ count: 1, total: 1, matches: [fn] })
        : full.promise,
    );
    http.on("GET", "/api/v1/files/view", (request) =>
      jsonReply({
        path: request.query.get("path") ?? "a.go",
        lang: "go",
        content: Array.from({ length: 30 }, (_, index) => `line ${index + 1}`).join("\n"),
      }),
    );

    const { followURL, queryClient, unmount } = renderSearch(null);
    const previewButton = await screen.findByRole("button", { name: "A" });
    // Clicking the open row twice (past the URL throttle) must not disable reconciliation.
    fireEvent.click(previewButton);
    followURL();
    await act(() => new Promise((resolve) => setTimeout(resolve, 300)));
    fireEvent.click(previewButton);
    followURL();
    await waitFor(() => expect(leaf()).toHaveAccessibleName("A"));
    const saved = new URLSearchParams(window.location.search).get("record");
    expect(saved).toBe("a.go#anchor:fn:p.A");

    // Full search replaces fn with the rolled-up module anchor carrying the same path and FQN.
    full.resolve({ count: 2, total: 2, matches: [unrelated, mod] });
    await screen.findByRole("button", { name: "Other" });
    expect(leaf()).toHaveAccessibleName("a.go");
    expect(leaf()).toHaveTextContent("a.go:1");
    await waitFor(() =>
      expect(new URLSearchParams(window.location.search).get("record")).toBe("a.go#anchor:mod:p.A"),
    );
    followURL();

    // A third-stage refresh keeps the module anchor but changes its rolled-up FQN (p.A -> p.B):
    // because the reconciled mod:p.A identity was saved, selection stays on a.go.
    http.on("GET", "/api/v1/search", () =>
      jsonReply<WorkspaceSearchResponse>({
        count: 2,
        total: 2,
        matches: [unrelated, { ...mod, fqn: "p.B" }],
      }),
    );
    await act(() => queryClient.invalidateQueries({ queryKey: queryKeys.search.all() }));
    await waitFor(() =>
      expect(new URLSearchParams(window.location.search).get("record")).toBe("a.go#anchor:mod:p.B"),
    );
    followURL();
    expect(leaf()).toHaveAccessibleName("a.go");
    expect(leaf()).toHaveTextContent("a.go:1");

    // A newer user choice replaces the reconciled record and is not overwritten.
    fireEvent.click(screen.getByRole("button", { name: "Other" }));
    await waitFor(() =>
      expect(new URLSearchParams(window.location.search).get("record")).toBe(
        "b.go#anchor:other:p.Other",
      ),
    );
    followURL();
    expect(leaf()).toHaveAccessibleName("Other");
    unmount();

    // If multiple distinct anchors share the same path and FQN while fn is absent, stay conservative.
    const second = codeMatch("a.go", "A", {
      kind: "interface",
      fqn: "p.A",
      anchorID: "iface",
      startLine: 10,
      endLine: 15,
      score: 0.8,
    });

    renderSearch(
      { count: 3, total: 3, matches: [unrelated, mod, second] },
      tab.query,
      `record=${encodeURIComponent(saved!)}`,
    );
    await waitFor(() => expect(leaf()).toHaveAccessibleName("Other"));
  });

  it("keeps an unchanged anchorID open when its rolled-up FQN changes and follows unique FQN-less rollups", async () => {
    const previewMod = codeMatch("a.go", "a.go", {
      kind: "module",
      fqn: "p.A",
      anchorID: "mod",
      startLine: 1,
      endLine: 1,
      score: 0.9,
    });

    const fullMod = codeMatch("a.go", "a.go", {
      kind: "module",
      fqn: "p.B",
      anchorID: "mod",
      startLine: 1,
      endLine: 1,
      score: 0.85,
    });

    const unrelated = codeMatch("b.go", "Other", {
      kind: "function",
      fqn: "p.Other",
      anchorID: "other",
      startLine: 5,
      endLine: 8,
      score: 0.99,
    });

    const full = deferredReply<WorkspaceSearchResponse>();
    http.on("GET", "/api/v1/search", (request) =>
      request.query.get("preview")
        ? jsonReply<WorkspaceSearchResponse>({ count: 1, total: 1, matches: [previewMod] })
        : full.promise,
    );
    http.on("GET", "/api/v1/files/view", (request) =>
      jsonReply({
        path: request.query.get("path") ?? "a.go",
        lang: "go",
        content: Array.from({ length: 20 }, (_, index) => `line ${index + 1}`).join("\n"),
      }),
    );

    const { followURL, unmount } = renderSearch(null);
    fireEvent.click(await screen.findByRole("button", { name: "a.go" }));
    followURL();
    await waitFor(() => expect(leaf()).toHaveAccessibleName("a.go"));
    expect(new URLSearchParams(window.location.search).get("record")).toBe("a.go#anchor:mod:p.A");

    // Same anchorID returns with a different rolled-up FQN (p.A -> p.B): stays open on a.go.
    full.resolve({ count: 2, total: 2, matches: [unrelated, fullMod] });
    await screen.findByRole("button", { name: "Other" });
    expect(leaf()).toHaveAccessibleName("a.go");
    expect(leaf()).toHaveTextContent("a.go:1");
    unmount();

    // FQN-less anchor follows a unique same-path FQN-less rollup once all pages are read.
    renderSearch(
      {
        count: 2,
        total: 2,
        matches: [
          unrelated,
          codeMatch("a.go", "a.go", {
            kind: "module",
            fqn: "",
            anchorID: "mod",
            startLine: 1,
            endLine: 1,
          }),
        ],
      },
      tab.query,
      "record=a.go%23anchor%3Afn",
    );
    await waitFor(() => expect(leaf()).toHaveAccessibleName("a.go"));
    expect(leaf()).toHaveTextContent("a.go:1");
  });

  it("does not overwrite a saved anchored FQN link with a provisional FQN-less preview match", async () => {
    const previewMod = codeMatch("a.go", "a.go", {
      kind: "module",
      fqn: "",
      anchorID: "mod",
      startLine: 1,
      endLine: 1,
      score: 0.9,
    });

    const fullFn = codeMatch("a.go", "A", {
      kind: "function",
      fqn: "p.A",
      anchorID: "fn",
      startLine: 20,
      endLine: 25,
      score: 0.85,
    });

    const unrelated = codeMatch("b.go", "Other", {
      kind: "function",
      fqn: "p.Other",
      anchorID: "other",
      startLine: 5,
      endLine: 8,
      score: 0.99,
    });

    const full = deferredReply<WorkspaceSearchResponse>();
    http.on("GET", "/api/v1/search", (request) =>
      request.query.get("preview")
        ? jsonReply<WorkspaceSearchResponse>({ count: 1, total: 1, matches: [previewMod] })
        : full.promise,
    );
    http.on("GET", "/api/v1/files/view", (request) =>
      jsonReply({
        path: request.query.get("path") ?? "a.go",
        lang: "go",
        content: Array.from({ length: 30 }, (_, index) => `line ${index + 1}`).join("\n"),
      }),
    );

    window.history.replaceState(
      {},
      "",
      "/notes?search=embedded+identifiers&record=a.go%23anchor%3Amod%3Ap.A",
    );
    const { followURL } = renderSearch(null, tab.query, window.location.search);

    await waitFor(() => expect(leaf()).toHaveAccessibleName("a.go"));
    // Preview keeps the saved link intact so the FQN stays available for the full search.
    expect(new URLSearchParams(window.location.search).get("record")).toBe("a.go#anchor:mod:p.A");

    full.resolve({ count: 2, total: 2, matches: [unrelated, fullFn] });
    await screen.findByRole("button", { name: "Other" });
    await waitFor(() => expect(leaf()).toHaveAccessibleName("A"));
    await waitFor(() =>
      expect(new URLSearchParams(window.location.search).get("record")).toBe("a.go#anchor:fn:p.A"),
    );
    followURL();
    expect(leaf()).toHaveTextContent("a.go:20");
  });

  it("keeps a quick second preview click when full search rolls up the first preview result", async () => {
    const fn = codeMatch("a.go", "A", {
      kind: "function",
      fqn: "p.A",
      anchorID: "fn",
      startLine: 20,
      endLine: 25,
      score: 0.9,
    });

    const mod = codeMatch("a.go", "a.go", {
      kind: "module",
      fqn: "p.A",
      anchorID: "mod",
      startLine: 1,
      endLine: 1,
      score: 0.85,
    });

    const other = codeMatch("b.go", "Other", {
      kind: "function",
      fqn: "p.Other",
      anchorID: "other",
      startLine: 5,
      endLine: 8,
      score: 0.8,
    });

    const full = deferredReply<WorkspaceSearchResponse>();
    http.on("GET", "/api/v1/search", (request) =>
      request.query.get("preview")
        ? jsonReply<WorkspaceSearchResponse>({ count: 2, total: 2, matches: [fn, other] })
        : full.promise,
    );
    http.on("GET", "/api/v1/files/view", (request) =>
      jsonReply({
        path: request.query.get("path") ?? "b.go",
        lang: "",
        content: Array.from({ length: 30 }, (_, index) => `line ${index + 1}`).join("\n"),
      }),
    );

    const { followURL } = renderSearch(null);
    const first = await screen.findByRole("button", { name: "A" });
    const second = screen.getByRole("button", { name: "Other" });
    vi.useFakeTimers();

    try {
      fireEvent.click(first);
      followURL();
      fireEvent.click(second);

      // Full search rolls fn -> mod while the second click's URL update is still throttled.
      full.resolve({ count: 2, total: 2, matches: [mod, other] });
      await act(() => vi.advanceTimersByTimeAsync(100));
      expect(leaf()).toHaveAccessibleName("Other");
      expect(new URLSearchParams(window.location.search).get("record")).toBe("a.go#anchor:fn:p.A");

      await act(() => vi.advanceTimersByTimeAsync(250));
    } finally {
      vi.useRealTimers();
    }

    expect(new URLSearchParams(window.location.search).get("record")).toBe(
      "b.go#anchor:other:p.Other",
    );
    followURL();
    expect(leaf()).toHaveAccessibleName("Other");
  });

  it("reconciles a quick second preview click when the second result itself rolls up and drops stale pending state on external navigation", async () => {
    const firstFn = codeMatch("a.go", "A", {
      kind: "function",
      fqn: "p.A",
      anchorID: "a-fn",
      startLine: 20,
      endLine: 25,
      score: 0.9,
    });

    const firstMod = codeMatch("a.go", "a.go", {
      kind: "module",
      fqn: "p.A",
      anchorID: "a-mod",
      startLine: 1,
      endLine: 1,
      score: 0.85,
    });

    const secondFn = codeMatch("b.go", "Other", {
      kind: "function",
      fqn: "p.Other",
      anchorID: "b-fn",
      startLine: 10,
      endLine: 14,
      score: 0.8,
    });

    const secondMod = codeMatch("b.go", "b.go", {
      kind: "module",
      fqn: "p.Other",
      anchorID: "b-mod",
      startLine: 1,
      endLine: 1,
      score: 0.75,
    });

    const third = codeMatch("c.go", "Third", {
      kind: "function",
      fqn: "p.Third",
      anchorID: "c-fn",
      startLine: 5,
      endLine: 8,
      score: 0.99,
    });

    const full = deferredReply<WorkspaceSearchResponse>();
    http.on("GET", "/api/v1/search", (request) =>
      request.query.get("preview")
        ? jsonReply<WorkspaceSearchResponse>({
            count: 2,
            total: 2,
            matches: [firstFn, secondFn],
          })
        : full.promise,
    );
    http.on("GET", "/api/v1/files/view", (request) =>
      jsonReply({
        path: request.query.get("path") ?? "b.go",
        lang: "",
        content: Array.from({ length: 30 }, (_, index) => `line ${index + 1}`).join("\n"),
      }),
    );

    const { followURL, unmount } = renderSearch(null);
    const first = await screen.findByRole("button", { name: "A" });
    const second = screen.getByRole("button", { name: "Other" });
    vi.useFakeTimers();

    try {
      fireEvent.click(first);
      followURL();
      fireEvent.click(second);

      // Both A and Other roll up before the 250 ms throttle fires: Other's rolled-up module wins.
      full.resolve({ count: 3, total: 3, matches: [third, firstMod, secondMod] });
      await act(() => vi.advanceTimersByTimeAsync(100));
      expect(leaf()).toHaveAccessibleName("b.go");
      expect(new URLSearchParams(window.location.search).get("record")).toBe(
        "b.go#anchor:b-mod:p.Other",
      );
      followURL();

      await act(() => vi.advanceTimersByTimeAsync(250));
    } finally {
      vi.useRealTimers();
    }

    expect(new URLSearchParams(window.location.search).get("record")).toBe(
      "b.go#anchor:b-mod:p.Other",
    );
    expect(leaf()).toHaveAccessibleName("b.go");
    unmount();

    // R6-1: external URL navigation during the throttle clears pendingSelect so returning to A
    // still reconciles A -> a-mod on refresh instead of reopening Other.
    let rolled = false;
    http.on("GET", "/api/v1/search", () =>
      jsonReply<WorkspaceSearchResponse>({
        count: 3,
        total: 3,
        matches: rolled ? [third, firstMod, secondFn] : [firstFn, secondFn, third],
      }),
    );
    window.history.replaceState({}, "", "/notes?search=embedded+identifiers");
    const secondRun = renderSearch(null);
    const aBtn = await screen.findByRole("button", { name: "A" });
    const otherBtn = screen.getByRole("button", { name: "Other" });
    vi.useFakeTimers();

    try {
      fireEvent.click(aBtn);
      secondRun.followURL();
      fireEvent.click(otherBtn);

      // External navigation moves to Third before the throttle fires, then back to A.
      window.history.replaceState(
        {},
        "",
        "/notes?search=embedded+identifiers&record=c.go%23anchor%3Ac-fn%3Ap.Third",
      );
      secondRun.followURL();
      window.history.replaceState(
        {},
        "",
        "/notes?search=embedded+identifiers&record=a.go%23anchor%3Aa-fn%3Ap.A",
      );
      secondRun.followURL();
      await act(() => vi.advanceTimersByTimeAsync(300));
    } finally {
      vi.useRealTimers();
    }

    expect(leaf()).toHaveAccessibleName("A");
    rolled = true;
    await act(() => secondRun.queryClient.invalidateQueries({ queryKey: queryKeys.search.all() }));
    await waitFor(() =>
      expect(new URLSearchParams(window.location.search).get("record")).toBe(
        "a.go#anchor:a-mod:p.A",
      ),
    );
    secondRun.followURL();
    expect(leaf()).toHaveAccessibleName("a.go");
  });

  it("waits for all pages before treating a legacy link as unambiguous", async () => {
    const first = codeMatch("src/parser.rs", "parser.rs", {
      kind: "module",
      fqn: "",
      anchorID: "anc-mod",
      startLine: 1,
      endLine: 1,
    });

    const second = codeMatch("src/parser.rs", "parse", {
      kind: "function",
      fqn: "",
      anchorID: "anc-fn",
      startLine: 40,
      endLine: 45,
    });

    const note = { type: "note", path: "docs/spec.md", title: "Spec" };

    http.on("GET", "/api/v1/search", (request) =>
      jsonReply<WorkspaceSearchResponse>(
        request.query.get("continuationToken")
          ? { count: 1, total: 3, matches: [second] }
          : { count: 2, total: 3, continuationToken: "page-two", matches: [note, first] },
      ),
    );
    http.json("GET", "/api/v1/files/view", {
      path: "src/parser.rs",
      lang: "rust",
      content: Array.from({ length: 50 }, (_, index) => `line ${index + 1}`).join("\n"),
    });

    window.history.replaceState(
      {},
      "",
      "/notes?search=embedded+identifiers&record=src%2Fparser.rs%23",
    );
    renderSearch(null, tab.query, window.location.search);

    // Must read page 2, discover both same-path matches share src/parser.rs#, and refuse to
    // rewrite the ambiguous legacy URL to page 1's module match.
    await screen.findByRole("button", { name: "parse" });
    expect(
      http
        .requests("GET", "/api/v1/search")
        .some((request) => request.query.get("continuationToken") === "page-two"),
    ).toBe(true);
    expect(new URLSearchParams(window.location.search).get("record")).toBe("src/parser.rs#");
    expect(leaf()).toHaveAccessibleName("Spec");
  });

  it("keeps a selected anchorless same-name match across reorder and a 40->41 line shift", async () => {
    const firstParse = codeMatch("src/parser.rs", "parse", {
      kind: "function",
      startLine: 10,
      endLine: 14,
      score: 0.9,
    });

    const secondParse = codeMatch("src/parser.rs", "parse", {
      kind: "function",
      startLine: 40,
      endLine: 44,
      score: 0.85,
    });

    const unrelated = codeMatch("src/other.rs", "other", {
      kind: "function",
      startLine: 5,
      endLine: 8,
      score: 0.7,
    });

    let phase: "initial" | "shifted" | "tied" = "initial";
    http.on("GET", "/api/v1/search", () => {
      if (phase === "shifted") {
        return jsonReply<WorkspaceSearchResponse>({
          count: 3,
          total: 3,
          matches: [
            { ...unrelated, score: 0.99 },
            { ...secondParse, startLine: 41, endLine: 45, score: 0.8 },
            { ...firstParse, score: 0.75 },
          ],
        });
      }

      if (phase === "tied") {
        return jsonReply<WorkspaceSearchResponse>({
          count: 3,
          total: 3,
          matches: [
            { ...unrelated, score: 0.99 },
            { ...firstParse, startLine: 39, endLine: 40, score: 0.8 },
            { ...secondParse, startLine: 41, endLine: 45, score: 0.75 },
          ],
        });
      }

      return jsonReply<WorkspaceSearchResponse>({
        count: 3,
        total: 3,
        matches: [firstParse, secondParse, unrelated],
      });
    });
    http.on("GET", "/api/v1/files/view", (request) =>
      jsonReply({
        path: request.query.get("path") ?? "src/parser.rs",
        lang: "rust",
        content: Array.from({ length: 50 }, (_, index) => `line ${index + 1}`).join("\n"),
      }),
    );

    const { followURL, queryClient, unmount } = renderSearch(null);
    const rows = await screen.findAllByRole("button", { name: "parse" });
    fireEvent.click(rows[1]!);
    followURL();
    const savedRecord = new URLSearchParams(window.location.search).get("record");
    expect(savedRecord).toBeTruthy();
    expect(leaf()).toHaveTextContent("src/parser.rs:40");
    await waitFor(() => expect(leaf().querySelector("pre")).toHaveTextContent(/^line 40\b/));

    // Reorder (unrelated becomes first) + shift 40 -> 41: stays on the shifted parse at line 41.
    phase = "shifted";
    await act(() => queryClient.invalidateQueries({ queryKey: queryKeys.search.all() }));
    await waitFor(() =>
      expect(within(screen.getByRole("table")).getAllByRole("button")[0]).toHaveAccessibleName(
        "other",
      ),
    );
    expect(leaf()).toHaveTextContent("src/parser.rs:41");
    await waitFor(() => expect(leaf().querySelector("pre")).toHaveTextContent(/^line 41\b/));

    fireEvent.click(within(leaf()).getByRole("button", { name: /^Open source/ }));
    expect(window.location.search).toBe("?file=src%2Fparser.rs&line=41");
    unmount();

    // Equidistant candidates (39 and 41 for saved 40) are ambiguous and handled conservatively
    // on restore rather than guessing between them.
    phase = "tied";
    renderSearch(null, tab.query, `record=${encodeURIComponent(savedRecord!)}`);
    await waitFor(() => expect(leaf()).toHaveTextContent("src/other.rs:5"));
  });

  describe("while the full search runs", () => {
    const early = { type: "note", path: "docs/early.md", title: "Early match" };
    const best = { type: "note", path: "docs/spec.md", title: "Best match" };

    /** Answers the preview at once and the full search when the test says so. */
    function searchInTwoSteps(preview: WorkspaceSearchResponse) {
      const full = deferredReply<WorkspaceSearchResponse>();
      http.on("GET", "/api/v1/search", (request) =>
        request.query.get("preview") ? jsonReply(preview) : full.promise,
      );

      return full;
    }

    it("shows early matches without opening one, then the full results in their order", async () => {
      const full = searchInTwoSteps({ count: 1, matches: [early] });
      renderSearch(null);

      expect(await screen.findByRole("button", { name: "Early match" })).toBeVisible();
      expect(screen.getByRole("group", { name: "Search status" })).toHaveTextContent(
        "Still searching in notes and code.",
      );
      expect(screen.queryByRole("article")).toBeNull();
      expect(http.count("GET", "/api/v1/nodes/preview")).toBe(0);
      fireEvent.keyDown(document.body, { key: "j" });
      expect(new URLSearchParams(window.location.search).get("record")).toBeNull();

      full.resolve({ count: 2, total: 2, matches: [best, early] });
      await waitFor(() => expect(leaf()).toHaveAccessibleName("Best match"));
      expect(screen.getByRole("group", { name: "Search status" })).toHaveTextContent("2 results");
      // The Ledger draws its rows in a later pass than the open result.
      await waitFor(() =>
        expect(
          screen.getAllByRole("button", { name: /match$/ }).map((row) => row.textContent),
        ).toEqual(["Best match", "Early match"]),
      );
    });

    it("keeps an early match the reader opened", async () => {
      const full = searchInTwoSteps({ count: 1, matches: [early] });
      const { followURL } = renderSearch(null);
      fireEvent.click(await screen.findByRole("button", { name: "Early match" }));
      followURL();
      await waitFor(() => expect(leaf()).toHaveAccessibleName("Early match"));

      full.resolve({ count: 2, total: 2, matches: [best, early] });
      await screen.findByRole("button", { name: "Best match" });
      expect(leaf()).toHaveAccessibleName("Early match");
    });

    it.each([
      { where: "on a later page", next: "page-two", record: "docs/spec.md#", title: "Best match" },
      { where: "nowhere", next: undefined, record: "docs/early.md#", title: "Early match" },
    ])(
      "settles the second of two quick clicks when the full results hold it $where",
      async ({ next, record, title }) => {
        const full = searchInTwoSteps({ count: 2, matches: [early, best] });
        const { followURL } = renderSearch(null);
        const recordOnURL = () => new URLSearchParams(window.location.search).get("record");
        const first = await screen.findByRole("button", { name: "Early match" });
        const second = screen.getByRole("button", { name: "Best match" });
        vi.useFakeTimers();

        try {
          fireEvent.click(first);
          followURL();
          fireEvent.click(second);
          http.on("GET", "/api/v1/search", () =>
            jsonReply({ count: 1, total: 2, matches: [best] }),
          );
          full.resolve({ count: 1, total: 2, continuationToken: next, matches: [early] });
          await act(() => vi.advanceTimersByTimeAsync(100));
          expect(screen.getByRole("group", { name: "Search status" })).toHaveTextContent(
            "2 results",
          );
          expect(recordOnURL()).toBe("docs/early.md#");
          await act(() => vi.advanceTimersByTimeAsync(250));
        } finally {
          vi.useRealTimers();
        }

        expect(recordOnURL()).toBe(record);
        followURL();
        await waitFor(() => expect(leaf()).toHaveAccessibleName(title));
      },
    );

    it("opens nothing in place of a linked result the early matches lack", async () => {
      const full = searchInTwoSteps({ count: 1, matches: [early] });
      renderSearch(null, tab.query, "record=docs%2Fspec.md%23");
      await waitFor(() => expect(http.count("GET", "/api/v1/search")).toBe(2));
      await act(async () => {});
      expect(screen.queryByRole("article")).toBeNull();
      fireEvent.keyDown(document.body, { key: "j" });
      expect(new URLSearchParams(window.location.search).get("record")).toBeNull();

      full.resolve({ count: 2, total: 2, matches: [early, best] });
      await waitFor(() => expect(leaf()).toHaveAccessibleName("Best match"));
    });

    it.each(["empty", "failed"])("keeps loading when the preview is %s", async (kind) => {
      const full = deferredReply<WorkspaceSearchResponse>();
      http.on("GET", "/api/v1/search", (request) => {
        if (!request.query.get("preview")) return full.promise;

        return kind === "empty" ? jsonReply({ count: 0 }) : jsonReply({ error: "busy" }, 503);
      });
      renderSearch(null);
      await waitFor(() => expect(http.count("GET", "/api/v1/search")).toBe(2));
      await act(async () => {});
      expect(screen.queryByText("No matches")).toBeNull();
      expect(screen.queryByRole("alert")).toBeNull();

      full.resolve({ count: 1, total: 1, matches: [best] });
      await waitFor(() => expect(leaf()).toHaveAccessibleName("Best match"));
    });

    it("does not bring back early matches from before the index changed", async () => {
      const refreshed = deferredReply<WorkspaceSearchResponse>();
      let changed = false;
      http.on("GET", "/api/v1/search", (request) => {
        if (request.query.get("continuationToken")) {
          changed = true;

          return jsonReply({ error: "index changed", code: "CONTINUATION_STALE" }, 409);
        }

        if (request.query.get("preview")) {
          return changed ? new Promise(() => {}) : jsonReply({ count: 1, matches: [early] });
        }

        return changed
          ? refreshed.promise
          : jsonReply({ count: 1, total: 2, continuationToken: "two", matches: [best] });
      });
      renderSearch(null);
      fireEvent.click(await screen.findByRole("button", { name: "Load more results" }));
      fireEvent.click(await screen.findByRole("button", { name: /Refresh search/ }));
      await waitFor(() => expect(screen.queryByRole("button", { name: "Best match" })).toBeNull());
      expect(screen.queryByRole("button", { name: "Early match" })).toBeNull();

      refreshed.resolve({ count: 1, total: 1, matches: [best] });
      expect(await screen.findByRole("button", { name: "Best match" })).toBeVisible();
    });

    it("recovers cleanly when the index changes during the first page without claiming a stale continuation", async () => {
      const firstFull = deferredReply<{ error: string; code: string }>();
      const refreshed = deferredReply<WorkspaceSearchResponse>();
      let fullCalls = 0;
      let previewCalls = 0;
      http.on("GET", "/api/v1/search", (request) => {
        if (request.query.get("preview")) {
          previewCalls += 1;

          return previewCalls === 1
            ? jsonReply({ count: 1, matches: [early] })
            : new Promise(() => {});
        }

        fullCalls += 1;

        return fullCalls === 1 ? firstFull.promise : refreshed.promise;
      });
      renderSearch(null);
      await screen.findByRole("button", { name: "Early match" });

      firstFull.resolve({ error: "index changed during search", code: "INDEX_CHANGED" }, 409);

      expect(await screen.findByText("Index changed during search")).toBeVisible();
      expect(screen.getByRole("status")).toHaveTextContent(
        /The index updated while this search was running\./,
      );
      expect(screen.queryByRole("alert")).toBeNull();
      expect(screen.queryByText(/stale search continuation/i)).toBeNull();
      expect(screen.queryByRole("button", { name: "Early match" })).toBeNull();
      expect(fullCalls).toBe(1);

      fireEvent.click(screen.getByRole("button", { name: "Refresh search" }));
      await waitFor(() => expect(fullCalls).toBe(2));
      expect(screen.queryByRole("button", { name: "Early match" })).toBeNull();

      refreshed.resolve({ count: 1, total: 1, matches: [best] });
      expect(await screen.findByRole("button", { name: "Best match" })).toBeVisible();
    });

    it("shows the failure instead of the early matches when the full search fails", async () => {
      const full = searchInTwoSteps({ count: 1, matches: [early] });
      renderSearch(null);
      await screen.findByRole("button", { name: "Early match" });

      full.reject(new Error("offline"));
      expect(await screen.findByRole("button", { name: /Try again|Retry/ })).toBeVisible();
      expect(screen.queryByRole("button", { name: "Early match" })).toBeNull();
    });
  });

  it("still moves through the results it has when the page with the linked one fails", async () => {
    http.on("GET", "/api/v1/search", (request) => {
      if (request.query.get("continuationToken")) throw new Error("offline");

      return jsonReply<WorkspaceSearchResponse>({
        count: 1,
        total: 2,
        continuationToken: "page-two",
        matches: [{ type: "note", path: "docs/spec.md", title: "Search contract" }],
      });
    });
    renderSearch(null, tab.query, "record=pkg%2Fservice.go%23service.Search");
    await screen.findByRole("button", { name: "Retry loading more" });
    expect(http.count("GET", "/api/v1/nodes/preview")).toBe(0);

    fireEvent.keyDown(document.body, { key: "j" });
    expect(new URLSearchParams(window.location.search).get("record")).toBe("docs/spec.md#");
  });

  it("states ranked counts, target resolution, confidence, and coverage gaps", async () => {
    renderSearch({
      count: 1,
      total: 3,
      policy: { candidateWindow: 3 },
      targetStatus: "inferred_symbol",
      confidence: { level: "medium", reason: "one strong source" },
      coverage: { missing: ["tests"] },
      matches: [
        {
          type: "note",
          path: "docs/spec.md",
          title: "Embedded identifiers",
          snippetStatus: "available",
          snippet: "Durable embedded identifiers keep links stable.",
        },
      ],
    });

    const status = await screen.findByLabelText("Search status");
    expect(status).toHaveTextContent("3 results in notes and code, the most one search returns.");
    expect(status).toHaveTextContent("Exact symbol");
    expect(status).toHaveTextContent("Medium confidence");
    expect(status).toHaveTextContent("Missing: tests");
    expect(
      screen.getByRole("button", { name: "About search confidence" }),
    ).toHaveAccessibleDescription(/Here: one strong source\./);
  });

  it("shows only the ranked counts when retrieval reports no status signals", async () => {
    renderSearch();

    const status = await screen.findByLabelText("Search status");
    expect(status.textContent).toBe("1 result in notes and code.");
  });

  it.each([0, 1])(
    "does not report unavailable sources for interpretation notices with %s matches",
    async (count) => {
      renderSearch({
        count,
        total: count,
        matches: count ? [{ type: "note", path: "search.md", title: "Search" }] : [],
        warnings: [
          {
            code: "typo_fallback",
            kind: "query_interpretation",
            message: 'Included close title matches for "search".',
          },
        ],
      });
      expect(await screen.findByText('Included close title matches for "search".')).toBeVisible();
      expect(screen.queryByText(/Some search sources/)).toBeNull();
      expect(screen.queryByText("Search incomplete")).toBeNull();

      if (!count) expect(await screen.findByText("No matches")).toBeVisible();
    },
  );

  it("reports availability warnings when no results are usable", async () => {
    renderSearch({
      count: 0,
      total: 0,
      matches: [],
      warnings: [
        {
          code: "indexed-context-missing",
          kind: "retrieval_config",
          message: "Indexed context is unavailable; run `rzm index` to build it.",
        },
      ],
    });

    expect(await screen.findByText("Search incomplete")).toBeVisible();
    expect(screen.getByText(/^Indexed context is unavailable\./)).toBeVisible();
    expect(screen.getByText("rzm index")).not.toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Details" }));
    expect(screen.getByText("rzm index")).toBeVisible();
    expect(screen.queryByText("No matches")).toBeNull();
  });

  it("explains lane-only degradation while retaining usable results", async () => {
    renderSearch({
      count: 1,
      total: 1,
      matches: [
        {
          type: "note",
          path: "docs/spec.md",
          title: "Search contract",
          snippetStatus: "available",
          snippet: "Usable lexical evidence remains available.",
        },
      ],
      lanes: [{ lane: "semantic", status: "timed_out" }],
      warnings: [],
    });

    expect(
      await screen.findByText("Some search sources are unavailable. Showing the usable results."),
    ).toBeVisible();
  });

  it("names a single missing source in the banner and keeps its message behind Details", async () => {
    renderSearch({
      count: 1,
      total: 1,
      matches: [
        {
          type: "note",
          path: "docs/spec.md",
          title: "Search contract",
          snippetStatus: "available",
          snippet: "- Use `rzm index` first.\n- Then search.",
        },
      ],
      warnings: [
        {
          code: "code_vector_off",
          kind: "retrieval_config",
          message: "Code embeddings are unavailable; code recall is limited to lexical evidence.",
        },
      ],
    });

    expect(
      await screen.findByText("Code embeddings are unavailable. Showing the usable results."),
    ).toBeVisible();
    expect(within(leaf()).getByText("rzm index").tagName).toBe("CODE");
    expect(within(leaf()).getByText(/Use\s*first\. · Then search\./)).toBeVisible();
  });

  it("keeps cached rows visible and offers retry after a background refresh failure", async () => {
    let requests = 0;
    http.on("GET", "/api/v1/search", () => {
      requests += 1;

      if (requests > 1) throw new Error("refresh offline");

      return jsonReply<WorkspaceSearchResponse>({
        count: 1,
        total: 1,
        matches: [
          {
            type: "note",
            path: "docs/spec.md",
            title: "Cached contract",
            snippetStatus: "available",
            snippet: "Previously loaded evidence.",
          },
        ],
      });
    });
    const { queryClient } = renderSearch(null);
    expect(await screen.findByRole("button", { name: "Cached contract" })).toBeVisible();

    await act(async () => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.search.all() });
    });

    expect(
      await screen.findByText(/^Search refresh failed\. The previous results remain visible\./),
    ).toBeVisible();
    expect(screen.getByRole("button", { name: "Retry" })).toBeVisible();
    expect(screen.getByRole("button", { name: "Cached contract" })).toBeVisible();
  });

  it("explains when the index changes during a refresh while keeping previous results visible", async () => {
    let calls = 0;
    http.on("GET", "/api/v1/search", (request) => {
      if (request.query.get("preview")) return jsonReply({ count: 0, matches: [] });
      calls += 1;

      if (calls === 2) {
        return jsonReply({ error: "index changed during search", code: "INDEX_CHANGED" }, 409);
      }

      return jsonReply<WorkspaceSearchResponse>({
        count: 1,
        total: 1,
        matches: [
          {
            type: "note",
            path: "docs/spec.md",
            title: calls === 1 ? "Cached contract" : "Updated contract",
            snippetStatus: "available",
            snippet: "Previously loaded evidence.",
          },
        ],
      });
    });
    const { queryClient } = renderSearch(null);
    expect(await screen.findByRole("button", { name: "Cached contract" })).toBeVisible();

    await act(async () => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.search.all() });
    });

    expect(
      await screen.findByText(
        /^The index changed while refreshing\. The previous results remain visible\./,
      ),
    ).toBeVisible();
    expect(screen.getByRole("button", { name: "Cached contract" })).toBeVisible();

    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(await screen.findByRole("button", { name: "Updated contract" })).toBeVisible();
  });
});

describe("SearchWorkspace folder listing", () => {
  const http = withFakeFetch();

  beforeEach(() => {
    http.json("GET", "/api/v1/ontology/summary", { types: [], interfaces: [] });
  });
  beforeEach(() => {
    http.json("GET", "/api/v1/nodes/preview", { ...PREVIEW, title: "Old note", summary: "" });
  });

  const folderTab: SearchTab = { ...tab, query: "", filters: { ...tab.filters, folder: "Notes" } };

  function note(path: string, title: string, updatedAt: number, resolvedType?: string) {
    return { ref: { notePath: path }, path, title, updatedAt, resolvedType, hasIssues: false };
  }

  function renderFolder(
    notes = [
      note("Notes/old.md", "Old note", 1, "Spec"),
      note("Notes2/other.md", "Sibling folder note", 9),
      note("Notes/deep/new.md", "New note", 5),
      note("Archive/Notes/elsewhere.md", "Nested elsewhere", 7),
    ],
  ) {
    http.json("GET", "/api/v1/ontology/types/__all__", { count: notes.length, notes });
    const onRefineSearch = vi.fn();
    const onOpenNote = vi.fn();

    render(
      <SearchWorkspace
        tab={folderTab}
        active
        types={[]}
        onRefineSearch={onRefineSearch}
        onOpenNote={onOpenNote}
        onScrollPosition={vi.fn()}
      />,
    );

    return { onRefineSearch, onOpenNote };
  }

  it("lists the folder's notes newest first without running ranked search", async () => {
    const { onOpenNote } = renderFolder();

    expect(screen.getByRole("heading", { name: "Notes in Notes/" })).toBeVisible();
    expect(await screen.findByText("2 notes")).toBeVisible();
    const links = await screen.findAllByRole("button", { name: /^(New|Old) note$/ });
    expect(links.map((link) => link.textContent)).toEqual(["New note", "Old note"]);
    expect(within(screen.getByRole("table")).getAllByText("Untyped")).not.toHaveLength(0);
    expect(screen.getByTitle("Notes/old.md")).toHaveTextContent("Notes/old.md");
    expect(screen.queryByText("Sibling folder note")).toBeNull();
    expect(http.count("GET", "/api/v1/search")).toBe(0);

    fireEvent.click(links[1]!);
    expect(onOpenNote).not.toHaveBeenCalled();
    fireEvent.click(within(leaf()).getByRole("button", { name: /^Open note/ }));
    expect(onOpenNote).toHaveBeenCalledWith("Notes/old.md", "activate");
  });

  it("states an empty folder", async () => {
    renderFolder([note("Notes2/other.md", "Sibling folder note", 9)]);

    expect(await screen.findByText("No notes in Notes/")).toBeVisible();
  });

  it("lists only the notes in no folder for the vault root, without a ranked search field", async () => {
    http.json("GET", "/api/v1/ontology/types/__all__", {
      count: 2,
      notes: [note("Top.md", "Top note", 3), note("Notes/old.md", "Old note", 1)],
    });
    render(
      <SearchWorkspace
        tab={{ ...folderTab, filters: { ...folderTab.filters, folder: "/" } }}
        active
        types={[]}
        onRefineSearch={vi.fn()}
        onOpenNote={vi.fn()}
        onScrollPosition={vi.fn()}
      />,
    );

    expect(screen.getByRole("heading", { name: "Notes in /" })).toBeVisible();
    expect(await screen.findByText("1 note")).toBeVisible();
    expect(await screen.findByRole("button", { name: "Top note" })).toBeVisible();
    expect(within(screen.getByRole("table")).queryByText("Old note")).toBeNull();
    expect(screen.queryByRole("searchbox", { name: "Search this folder" })).toBeNull();
  });

  it("lists the untyped notes across the vault, or in a folder, without a ranked search field", async () => {
    http.json("GET", "/api/v1/ontology/types/__untyped__", {
      count: 2,
      notes: [note("Top.md", "Top note", 3), note("Notes/plain.md", "Plain note", 1)],
    });
    const onRefineSearch = vi.fn();

    const untypedTab: SearchTab = {
      ...tab,
      query: "",
      filters: { scope: "notes", noteType: "__untyped__", folder: null },
    };

    const { rerender } = render(
      <SearchWorkspace
        tab={untypedTab}
        active
        types={[]}
        onRefineSearch={onRefineSearch}
        onOpenNote={vi.fn()}
        onScrollPosition={vi.fn()}
      />,
    );

    expect(screen.getByRole("heading", { name: "Untyped notes" })).toBeVisible();
    expect(await screen.findByText("2 notes")).toBeVisible();
    expect(screen.queryByRole("searchbox", { name: "Search this folder" })).toBeNull();
    expect(http.count("GET", "/api/v1/ontology/types/__all__")).toBe(0);

    rerender(
      <SearchWorkspace
        tab={{ ...untypedTab, filters: { ...untypedTab.filters, folder: "Notes" } }}
        active
        types={[]}
        onRefineSearch={onRefineSearch}
        onOpenNote={vi.fn()}
        onScrollPosition={vi.fn()}
      />,
    );
    expect(screen.getByRole("heading", { name: "Untyped notes in Notes/" })).toBeVisible();
    expect(await screen.findByText("1 note")).toBeVisible();

    // Clearing the folder still lists something: every untyped note.
    openFilter();
    const folder = screen.getByRole("textbox", { name: "Search folder" });
    fireEvent.change(folder, { target: { value: "" } });
    fireEvent.blur(folder);
    expect(onRefineSearch).toHaveBeenCalledWith(untypedTab.id, {
      scope: "notes",
      noteType: "__untyped__",
      folder: "",
    });
  });

  it("offers retry when the note list fails", async () => {
    http.on("GET", "/api/v1/ontology/types/__all__", () => jsonReply({ error: "down" }, 500));
    render(
      <SearchWorkspace
        tab={folderTab}
        active
        types={[]}
        onRefineSearch={vi.fn()}
        onOpenNote={vi.fn()}
        onScrollPosition={vi.fn()}
      />,
    );

    expect(await screen.findByRole("alert")).toHaveTextContent("Could not load notes");
  });

  it("turns into a ranked search when a query is entered and keeps the folder", async () => {
    const { onRefineSearch } = renderFolder();
    const input = screen.getByRole("searchbox", { name: "Search this folder" });

    fireEvent.change(input, { target: { value: "plan" } });
    fireEvent.keyDown(input, { key: "Enter" });
    expect(onRefineSearch).toHaveBeenCalledWith("search-tab:1", folderTab.filters, "plan");

    openFilter();
    const folder = screen.getByRole("textbox", { name: "Search folder" });
    fireEvent.change(folder, { target: { value: "" } });
    fireEvent.blur(folder);
    expect(folder).toHaveValue("Notes");
    expect(onRefineSearch).toHaveBeenCalledTimes(1);

    // Navigating to the vault root stays valid in FolderNotes.
    fireEvent.change(folder, { target: { value: "/" } });
    fireEvent.keyDown(folder, { key: "Enter" });
    expect(onRefineSearch).toHaveBeenLastCalledWith("search-tab:1", {
      ...folderTab.filters,
      folder: "/",
    });
  });
});
