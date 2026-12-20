// @vitest-environment node

import { describe, expect, it } from "vitest";

import { noteCitationRoute } from "./noteCitationRoute";

describe("the source of a passage in a note pane", () => {
  it("uses the displayed child when another record in the same file is in the address bar", () => {
    const ref = {
      notePath: "notes/team.md",
      kind: "EMBEDDED",
      nodeId: "alice",
      fragment: "^alice",
    } as const;

    const active = new URL(
      "https://example.test/notes?note=notes%2Fteam.md&kind=EMBEDDED&nodeId=bob#%5Ebob",
    );

    const source = new URL(noteCitationRoute(ref, "builtin:read", undefined, active), active);
    expect(source.searchParams.get("nodeId")).toBe("alice");
    expect(source.searchParams.get("presentation")).toBe("builtin:read");
    expect(source.hash).toBe("#%5Ealice");
  });

  it("leaves a warning's line out of a passage quoted elsewhere in the same file", () => {
    const ref = { kind: "NOTE", notePath: "notes/review.md" } as const;

    const active = new URL(
      "https://example.test/notes/issues?note=notes%2Freview.md#issue:unit=line&start=11&end=11",
    );

    expect(noteCitationRoute(ref, undefined, undefined, active)).toBe(
      "/notes?note=notes%2Freview.md",
    );
  });
});
