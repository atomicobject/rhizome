// @vitest-environment node

import { expect, it } from "vitest";

import { plainWords, noteOpening } from "./note-text.ts";

const paragraph = (word: string, count: number) => Array(count).fill(word).join(" ");

it("shows a short note whole, without its frontmatter and title", () => {
  expect(noteOpening("---\ntype: Memo\n---\n\n# Style memo\n\nHouse style.\n")).toEqual({
    text: "House style.",
    more: false,
  });
  expect(noteOpening("---\ntype: Memo\n---\n")).toEqual({ text: "", more: false });
  // A rule is not frontmatter, and a second-level heading is not the title.
  expect(noteOpening("Intro\n\n---\n\n## Next\n\nText")).toMatchObject({
    text: "Intro\n\n---\n\n## Next\n\nText",
  });
});

it("stops between blocks, and never on a heading with nothing under it", () => {
  const first = paragraph("one", 20);

  expect(noteOpening(`${first}\n\n## Details\n\n${paragraph("two", 40)}`, 100)).toEqual({
    text: first,
    more: true,
  });
});

it("never stops inside a code fence", () => {
  const fence = `\`\`\`ts\n${paragraph("a", 20)}\n\n${paragraph("b", 20)}\n\`\`\``;

  expect(noteOpening(`Intro\n\n${fence}\n\n${paragraph("after", 60)}`, 60).text).toBe("Intro");
  expect(noteOpening(`${fence}\n\n${paragraph("after", 60)}`, 60).text).toBe(fence);
});

it("cuts a first block too long for the leaf at a word", () => {
  const { text, more } = noteOpening(paragraph("word", 400), 100);

  expect(text).toMatch(/word…$/);
  expect(text.length).toBeLessThanOrEqual(101);
  expect(more).toBe(true);
});

it("prints a wiki link and inline code as the words they show", () => {
  expect(plainWords("See [[plans/rollout.md]] and [[plans/retro|the retro]].")).toBe(
    "See rollout and the retro.",
  );
  expect(plainWords("matrix[[1, 2]")).toBe("matrix[[1, 2]");
  expect(plainWords("Ships the `kb` starter, not a ` alone")).toBe(
    "Ships the kb starter, not a ` alone",
  );
});
