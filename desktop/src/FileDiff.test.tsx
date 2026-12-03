import { render, screen } from "@testing-library/react";
import { expect, it } from "vitest";
import { FileDiff } from "./FileDiff";

it("keeps a changed word's syntax color while marking it", () => {
  render(
    <FileDiff path="settings.json" diff={'@@ -1 +1 @@\n-  "mode": "old",\n+  "mode": "new",\n'} />,
  );
  const marked = screen.getByText("new");
  expect(marked.tagName).toBe("MARK");
  expect(marked.closest(".hljs-string")).not.toBeNull();
  expect(screen.getByText("old").closest(".hljs-string")).not.toBeNull();
});

it("says which side lacks a final newline when that is the only change", () => {
  render(
    <FileDiff path="notes.md" diff={"@@ -1 +1 @@\n-done\n\\ No newline at end of file\n+done\n"} />,
  );
  expect(screen.getByText("No newline at the end of your file")).toBeVisible();
});

it("still marks the changed words when the edited last line had no final newline", () => {
  render(
    <FileDiff
      path="notes.md"
      diff={"@@ -1 +1 @@\n-ship it Friday\n\\ No newline at end of file\n+ship it Monday\n"}
    />,
  );
  expect(screen.getByText("Friday").tagName).toBe("MARK");
  expect(screen.getByText("Monday").tagName).toBe("MARK");
});
