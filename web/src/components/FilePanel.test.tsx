import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import type { FileView } from "../api/types";
import { FilePanel } from "./FilePanel";

describe("FilePanel", () => {
  it("closes details through the accessible shared pane icon", () => {
    const onClose = vi.fn();
    render(
      <FilePanel
        file={{ path: "src/main.go", kind: "code" }}
        onClose={onClose}
        onSelectFile={vi.fn()}
      />,
    );
    fireEvent.click(screen.getByRole("button", { name: "Close file details" }));
    expect(onClose).toHaveBeenCalledOnce();
  });

  it("groups relation kinds and collapses duplicate destinations within each relation", () => {
    const onSelectFile = vi.fn();
    render(
      <FilePanel
        onClose={vi.fn()}
        onSelectFile={onSelectFile}
        graph={{
          nodes: [{ id: "related", kind: "note", path: "docs/related.md", label: "Related" }],
          edges: [],
        }}
        file={{
          path: "src/main.go",
          kind: "code",
          relatedNotes: [
            { path: "docs/guide.md", title: "Guide", reason: "codeanchor", anchorLabel: "one" },
            { path: "docs/guide.md", title: "Guide", reason: "codeanchor", anchorLabel: "two" },
            { path: "docs/design.md", title: "Design", reason: "coderef" },
          ],
        }}
      />,
    );
    expect(
      screen.getAllByRole("heading", { level: 3 }).map((heading) => heading.textContent),
    ).toEqual(["Documented by1", "Mentioned in1", "Related in graph1", "Source"]);
    expect(screen.getByTitle("2 mentions")).toHaveAttribute("aria-label", "2 mentions");
    const link = screen.getByRole("link", { name: /Guide/ });
    expect(link.closest("li")).toHaveTextContent("Guidedocs/guide.md×2");
    fireEvent.click(link);
    expect(onSelectFile).toHaveBeenCalledWith("docs/guide.md", "note");
  });

  it("keeps graph items in the same note distinct and opens their full targets", () => {
    const onSelectFile = vi.fn();
    render(
      <FilePanel
        file={{ path: "src/main.go", kind: "code", relatedNotes: [] }}
        graph={{
          nodes: [
            {
              id: "one",
              kind: "embedded",
              notePath: "docs/guide.md",
              label: "First item",
              sourceLocator: "docs/guide.md#^one",
            },
            {
              id: "two",
              kind: "embedded",
              notePath: "docs/guide.md",
              label: "Second item",
              nodeRef: { kind: "EMBEDDED", notePath: "docs/guide.md", fragment: "^two" },
            },
          ],
          edges: [],
        }}
        onClose={vi.fn()}
        onSelectFile={onSelectFile}
      />,
    );
    fireEvent.click(screen.getByRole("link", { name: /First item/ }));
    expect(onSelectFile).toHaveBeenLastCalledWith("docs/guide.md#^one", "note");
    fireEvent.click(screen.getByRole("link", { name: /Second item/ }));
    expect(onSelectFile).toHaveBeenLastCalledWith("docs/guide.md#^two", "note");
  });

  it("renders code HTML as text instead of injecting markup", () => {
    const file: FileView = {
      path: "src/example.ts",
      kind: "code",
      lang: "typescript",
      content: 'const html = "<img src=x onerror=alert(1)>";',
    };

    const { container } = render(
      <FilePanel file={file} onClose={vi.fn()} onSelectFile={vi.fn()} />,
    );

    expect(screen.getByText(/onerror=alert/)).toBeInTheDocument();
    expect(container.querySelector("img")).toBeNull();
  });

  it("marks a valid deep-linked source line and ignores an unavailable line", () => {
    const file: FileView = {
      path: "src/example.ts",
      kind: "code",
      lang: "typescript",
      content: "const first = 1;\nconst selected = 2;\n",
    };

    const props = {
      file,
      onClose: vi.fn(),
      onSelectFile: vi.fn(),
    };

    const { container, rerender } = render(<FilePanel {...props} line={2} />);

    expect(container.querySelector('[data-line="2"]')).toHaveAttribute("aria-current", "location");
    expect(screen.getByText(/line 2/)).toBeVisible();

    rerender(<FilePanel {...props} line={99} />);
    expect(container.querySelector('[aria-current="location"]')).toBeNull();
    expect(screen.queryByText(/line 99/)).toBeNull();
  });

  it("reads unindexed raw files and marks their requested source line", () => {
    const file: FileView = {
      path: "sources/_raw/meeting.txt",
      kind: "file",
      content: "First line\nRecorded passage\nLast line\n",
    };

    const { container } = render(
      <FilePanel file={file} line={2} onClose={vi.fn()} onSelectFile={vi.fn()} />,
    );

    expect(screen.getByText("File", { exact: true })).toBeVisible();
    expect(container.querySelector('[data-line="2"]')).toHaveTextContent("Recorded passage");
    expect(container.querySelector('[data-line="2"]')).toHaveAttribute("aria-current", "location");
    expect(container.querySelector('[data-line="1"]')).toHaveTextContent("First line");
  });

  it("opens a note line target in raw source with its physical line numbers", () => {
    const file: FileView = {
      path: "sources/policy.md",
      kind: "note",
      content: "---\nid: source\n---\n\n# Policy\nRecorded passage\n",
    };

    const { container, rerender } = render(
      <FilePanel file={file} line={6} onClose={vi.fn()} onSelectFile={vi.fn()} />,
    );

    expect(container.querySelector('[data-line="6"]')).toHaveTextContent("Recorded passage");
    expect(container.querySelector('[data-line="6"]')).toHaveAttribute("aria-current", "location");
    expect(container.querySelector('[data-line="2"]')).toHaveTextContent("id: source");

    rerender(<FilePanel file={file} onClose={vi.fn()} onSelectFile={vi.fn()} />);
    expect(screen.getByRole("heading", { name: "Policy" })).toBeVisible();
  });

  it("lets authored links resolve source targets while identifying related notes", () => {
    const onSelectFile = vi.fn();

    const props = {
      onClose: vi.fn(),
      onSelectFile,
    };

    const { rerender } = render(
      <FilePanel
        {...props}
        file={{
          path: "docs/guide.md",
          kind: "note",
          content: "[implementation](src/main.go)",
          links: [{ target: "src/main.go", text: "implementation", kind: "markdown" }],
        }}
      />,
    );

    // Once among the note's links, and once in its text.
    fireEvent.click(screen.getByRole("link", { name: /implementation/ }));
    fireEvent.click(screen.getByRole("button", { name: /implementation/ }));
    expect(onSelectFile.mock.calls).toEqual([["src/main.go", undefined], ["src/main.go"]]);

    rerender(
      <FilePanel
        {...props}
        file={{
          path: "src/main.go",
          kind: "code",
          relatedNotes: [{ path: "docs/guide.md", title: "Guide" }],
        }}
      />,
    );
    const guide = screen.getByRole("link", { name: /Guide/ });

    expect(guide.closest("li")?.querySelector("svg.lucide-file-text")).not.toBeNull();
    fireEvent.click(guide);
    expect(onSelectFile).toHaveBeenLastCalledWith("docs/guide.md", "note");
  });

  it.each([
    ["a binary file", "PNG\0\0\uFFFD", "This file is not text, so it cannot be shown here."],
    ["an empty file", "", "This file is empty."],
  ])("says so instead of showing %s", (_, content, message) => {
    const { container } = render(
      <FilePanel
        file={{ path: "assets/logo.bin", kind: "file", content }}
        onClose={vi.fn()}
        onSelectFile={vi.fn()}
      />,
    );

    expect(screen.getByText(message)).toBeVisible();
    expect(container.querySelector("[data-line]")).toBeNull();
  });

  it("highlights every line once, across a comment that spans several", async () => {
    const { container } = render(
      <FilePanel
        file={{ path: "src/a.go", kind: "code", content: "/* one\n<two> */\nfunc main() {}\n" }}
        line={2}
        onClose={vi.fn()}
        onSelectFile={vi.fn()}
      />,
    );

    await waitFor(() => expect(container.querySelectorAll(".hljs-comment")).toHaveLength(2));
    expect([...container.querySelectorAll("[data-line]")].map((line) => line.textContent)).toEqual([
      "/* one\n",
      "<two> */\n",
      "func main() {}\n",
    ]);
    expect(container.querySelector('[data-line="2"]')).toHaveAttribute("aria-current", "location");
  });

  it("shows a note's properties as facts, and names a link that has no words", () => {
    render(
      <FilePanel
        file={{
          path: "docs/guide.md",
          kind: "note",
          content: "Text",
          frontmatter: { tags: ["a", "b"], owner: { name: "Ada" } },
          links: [{ target: "../src/plan.md", text: "../src/plan.md", kind: "markdown" }],
        }}
        onClose={vi.fn()}
        onSelectFile={vi.fn()}
      />,
    );

    expect(screen.getByText("a, b")).toBeVisible();
    expect(screen.getByText('{"name":"Ada"}')).toBeVisible();
    expect(screen.getByRole("link", { name: "plan" })).toBeVisible();
    expect(screen.getByRole("link", { name: "Open note" })).toHaveAttribute(
      "href",
      "/notes?note=docs%2Fguide.md",
    );
  });
});
