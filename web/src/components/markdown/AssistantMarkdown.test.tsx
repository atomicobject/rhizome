import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";

import { AssistantMarkdown } from "./AssistantMarkdown";

it.each(["/sources/a%20b.md#L108", "sources/a%20b.md#L108"])(
  "opens %s in Notes without leaving the app",
  (href) => {
    window.history.replaceState({}, "", "/agent?session=abc");
    render(<AssistantMarkdown>{`[Source](${href})`}</AssistantMarkdown>);
    const link = screen.getByRole("link");
    expect(link).toHaveAttribute("href", "/notes?note=sources%2Fa+b.md#L108");
    const changed = vi.fn();
    window.addEventListener("popstate", changed, { once: true });
    fireEvent.click(link);
    expect(changed).toHaveBeenCalledOnce();
    expect(location.hash).toBe("#L108");
    expect(location.pathname).toBe("/notes");
  },
);

it.each([
  "https://example.org/a.md",
  "//example.org/a.md",
  "/notes?note=a.md",
  "#part",
  "/api/a.json",
])("preserves %s", (href) => {
  render(<AssistantMarkdown>{`[Link](${href})`}</AssistantMarkdown>);
  expect(screen.getByRole("link")).toHaveAttribute("href", href);
});
