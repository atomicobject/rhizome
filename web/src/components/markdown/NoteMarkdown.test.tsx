import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { NoteMarkdown } from "./NoteMarkdown";

const textOf = (markdown: string) => {
  const { container } = render(<NoteMarkdown>{markdown}</NoteMarkdown>);

  return container.textContent.replace(/\s+/g, " ").trim();
};

describe("NoteMarkdown", () => {
  it("says a list item's fields in words, without its tag and block id", () => {
    expect(
      textOf(
        "- [ ] Borrow *chairs* #action-item\n  assignee:: [Bob Baker](a.md)\n  due:: 2026-05-31\n  next-step:: ^chairs",
      ),
    ).toBe("Borrow chairs Assignee Bob Baker Due May 31, 2026");
    expect(screen.getByRole("img", { name: "Open" })).toBeVisible();
    expect(screen.getByRole("link", { name: "Bob Baker" })).toBeVisible();
  });

  it("says a line that is only a field, in a list and on its own", () => {
    expect(textOf("- next-step:: call `them:: now`")).toBe("Next step call them:: now");
    expect(textOf("summary:: One store ^one")).toBe("Summary One store");
  });

  it("leaves words, tags and code that are not a record's alone", () => {
    expect(textOf("Use std::map and a:: b")).toBe("Use std::map and a:: b");
    expect(textOf("- A thought #idea")).toBe("A thought #idea");
    expect(textOf("- `status:: ready` is written so")).toBe("status:: ready is written so");
    expect(textOf("```\nstatus:: ready ^x\n```")).toBe("status:: ready ^x");
  });
});
