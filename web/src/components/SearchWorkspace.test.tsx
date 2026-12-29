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
