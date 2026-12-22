// @vitest-environment node

import { describe, expect, it } from "vitest";

import { messageTokens, repoPath } from "./messageTokens";

const named = (text: string) => messageTokens(text).filter((token) => token.kind !== "text");

describe("messageTokens", () => {
  it("finds the skill that leads a message and the files it names", () => {
    expect(named("/fix pkg/app/run.go:12, then web/src/app.ts.")).toEqual([
      { kind: "skill", name: "fix" },
      { kind: "file", path: "pkg/app/run.go", line: "12" },
      { kind: "file", path: "web/src/app.ts", line: undefined },
    ]);
  });

  it("finds a skill that leads a later line, and Codex's anywhere", () => {
    expect(named("Then this:\n/fix it with $tdd please")).toEqual([
      { kind: "skill", name: "fix" },
      { kind: "skill", name: "tdd" },
    ]);
  });

  it("leaves prose, folders, and web addresses alone", () => {
    expect(named("Look in /tmp and at https://example.com/a/b.html and/or 1/2")).toEqual([]);
  });

  it("loses no text", () => {
    const text = "Use /code-review on pkg/a/b.go now";

    const joined = messageTokens(text)
      .map((token) =>
        token.kind === "text"
          ? token.text
          : token.kind === "skill"
            ? `/${token.name}`
            : token.kind === "file"
              ? token.path
              : "",
      )
      .join("");

    expect(joined).toBe(text);
  });
});

describe("repoPath", () => {
  it("takes only a whole path", () => {
    expect(repoPath("web/src/app.ts:4")).toEqual({ path: "web/src/app.ts", line: "4" });
    expect(repoPath("go test ./pkg/a.go")).toBeNull();
  });
});
