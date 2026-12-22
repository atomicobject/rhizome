import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";

import { AssistantMarkdown } from "./AssistantMarkdown";

it.each(["/sources/a%20b.md#L108", "sources/a%20b.md#L108"])(
  "opens %s at the source line without leaving the app",
  (href) => {
    window.history.replaceState({}, "", "/agent?session=abc");
    render(<AssistantMarkdown>{`[Source](${href})`}</AssistantMarkdown>);
    const link = screen.getByRole("link");
    expect(link).toHaveAttribute("href", "/explorer?file=sources%2Fa+b.md&line=108");
    const changed = vi.fn();
    window.addEventListener("popstate", changed, { once: true });
    fireEvent.click(link);
    expect(changed).toHaveBeenCalledOnce();
    expect(location.search).toContain("line=108");
    expect(location.pathname).toBe("/explorer");
  },
);

it.each([
  "https://example.org/a.md",
  "//example.org/a.md",
  "/notes?note=a.md",
  "/notes?note=a.md#L108",
  "#part",
  "/api/a.json",
  "/openapi.yaml#L108",
])("preserves %s", (href) => {
  render(<AssistantMarkdown>{`[Link](${href})`}</AssistantMarkdown>);
  expect(screen.getByRole("link")).toHaveAttribute("href", href);
});

it("keeps heading links in Notes", () => {
  render(<AssistantMarkdown>{"[Note](docs/example.md#A%20heading)"}</AssistantMarkdown>);
  expect(screen.getByRole("link")).toHaveAttribute(
    "href",
    "/notes?note=docs%2Fexample.md#A%20heading",
  );
});

it.each([
  ["https://example.org/review", "https://example.org/review"],
  ["docs/other.md", "/notes?note=docs%2Fother.md"],
])("keeps a file named inside a link to %s as part of that link", (to, href) => {
  render(<AssistantMarkdown>{`[\`docs/example.md\`](${to})`}</AssistantMarkdown>);
  const link = screen.getByRole("link", { name: "docs/example.md" });
  expect(link).toHaveAttribute("href", href);
});
