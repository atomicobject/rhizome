import { describe, expect, it } from "vitest";

import { symbolLines } from "./CodeLeaf";
import { excerptParts, fromMatch, pathTail, plainText } from "./matches";

describe("fromMatch", () => {
  it("leaves an excerpt alone when its first match is already in sight", () => {
    expect(fromMatch("Ranking keeps evidence.", "ranking")).toBe("Ranking keeps evidence.");
    expect(fromMatch("No such word here.", "ranking")).toBe("No such word here.");
    expect(fromMatch("An empty query marks nothing.", " ")).toBe("An empty query marks nothing.");
  });

  it("starts a long excerpt on a whole word shortly before its first match", () => {
    const text = `${"word ".repeat(30)}then ranking results.`;

    expect(fromMatch(text, "ranking")).toMatch(/^…(word )+then ranking results\.$/);
    expect(fromMatch(text, "ranking").length).toBeLessThan(60);
    // With no space to cut at, it starts on the match itself.
    expect(fromMatch(`${"x".repeat(200)}ranking`, "ranking")).toBe("…ranking");
  });
});

describe("symbolLines", () => {
  const file = [
    "package a",
    "",
    "// Rank orders",
    "// results.",
    "func Rank() {",
    "}",
    "",
    "var b",
  ];

  it("takes the symbol with the comment above it, and nothing around it", () => {
    expect(symbolLines(file.join("\n"), 5, 6)).toEqual({
      first: 3,
      text: "// Rank orders\n// results.\nfunc Rank() {\n}",
      more: 0,
    });
  });

  it("counts the lines it leaves out of a long symbol, and survives a range past the end", () => {
    const long = Array.from({ length: 100 }, (_, index) => `line ${index + 1}`).join("\n");

    expect(symbolLines(long, 11, 90)).toMatchObject({ more: 40 });
    expect(symbolLines(long, 11, 90).text.split("\n")).toHaveLength(40);
    expect(symbolLines("one\ntwo", 9, 12)).toEqual({ first: 2, text: "two", more: 0 });
  });
});

it("reads a code excerpt as one line, without the line number it starts with", () => {
  const parts = excerptParts({
    type: "code",
    path: "a.go",
    snippetStatus: "available",
    snippet: "L44 func Rank(\n\tctx context.Context,\n)",
  });

  expect(plainText(parts!)).toBe("func Rank( ctx context.Context, )");
  expect(excerptParts({ type: "code", path: "a.go", snippetStatus: "unavailable" })).toBeNull();
});

it("keeps a file's name when a path is cut, but not all of a long one", () => {
  expect(pathTail("docs/search.md")).toBe(9);
  expect(pathTail("README.md")).toBe(9);
  expect(pathTail(`docs/${"long-".repeat(12)}name.md`)).toBe(24);
});
