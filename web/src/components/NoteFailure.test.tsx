import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";

import { conflictWords, NoteFailure } from "./NoteFailure";

it.each([
  ["ambiguous source span identity: structural fingerprint 1f", "a.md#item-9", "more than one"],
  ["node did not resolve", "a.md#^us-1", "This record is not here"],
  ["Section not found", "a.md#Goals", "This section is not here"],
  ["note not found", "a.md", "This note is not here"],
  ["connection reset", "a.md", "This note could not be opened"],
])("puts %s in the reader's words", (error, target, words) => {
  render(<NoteFailure error={error} target={target} />);

  expect(screen.getByRole("heading")).toHaveTextContent(words);
  expect(screen.getByText(target)).toBeVisible();
  // The server's own words wait behind Details.
  expect(screen.getByText(error)).not.toBeVisible();
});

it("offers Retry, and the note a record is in", () => {
  const onRetry = vi.fn();
  const onOpenNote = vi.fn();
  render(
    <NoteFailure
      error="connection reset"
      target="a.md#item-9"
      onRetry={onRetry}
      onOpenNote={onOpenNote}
    />,
  );

  fireEvent.click(screen.getByRole("button", { name: "Retry" }));
  fireEvent.click(screen.getByRole("button", { name: "Open the note" }));
  expect(onRetry).toHaveBeenCalledOnce();
  expect(onOpenNote).toHaveBeenCalledOnce();
});

it("says why an edit was not saved, and leaves words that already do", () => {
  expect(conflictWords("structural fingerprint did not resolve an embedded item in a.md")).toMatch(
    /^This record changed in the file/,
  );
  expect(conflictWords("This effort is closed.")).toBe("This effort is closed.");
});
