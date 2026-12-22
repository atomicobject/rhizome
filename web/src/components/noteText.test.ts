import { describe, expect, it } from "vitest";

import {
  fieldNames,
  itemText,
  proseOf,
  repeatedIn,
  splitHeadline,
  splitSentence,
  withoutIdPrefix,
} from "./noteText";

describe("repeatedIn", () => {
  const says = repeatedIn(
    "---\nsummary: A long account of what the front matter alone says here.\n---\n# Plan\n\nMove **every** note to [the new store](a.md) before [[Ada Lovelace|Ada]] ships it.\n\nstatus:: a value that only an inline field line says\n",
  );

  it("finds a sentence the body says, whatever its marks", () => {
    expect(says("Move every note to the new store before Ada ships it")).toBe(true);
  });

  it("does not count front matter or field lines as body text", () => {
    expect(says("A long account of what the front matter alone says here.")).toBe(false);
    expect(says("a value that only an inline field line says")).toBe(false);
  });

  it("never drops a short value, which the body may say by chance", () => {
    expect(says("the new store")).toBe(false);
  });
});

it("keeps prose lines that only look like fields", () => {
  expect(proseOf("std::vector is a type\nowner:: [[Ada]]\nText")).toBe(
    "std::vector is a type\n\nText",
  );
});

describe("itemText", () => {
  const known = fieldNames(["assignee", "due", "nextStep"]);

  it("hides the checkbox, tags, fields, and block id of an item", () => {
    expect(
      itemText(
        "- [ ] Confirm the restart keeps #1 in [[Scope]] #action-item ^a1\n  assignee:: [[Ada Lovelace]]\n  next-step:: Call them",
        known,
      ),
    ).toEqual({ headline: "Confirm the restart keeps #1 in [[Scope]]", rest: "" });
    expect(
      itemText("- [x] Ship it #action-item assignee:: [[Ada]] due:: 2026-01-02", known),
    ).toEqual({ headline: "Ship it", rest: "" });
  });

  it("keeps a field that no fact shows, and the nested lines", () => {
    expect(
      itemText("- Use one store\n  owner:: Ada\n\n  - It is small\n    - and fast", known),
    ).toEqual({ headline: "Use one store owner:: Ada", rest: "- It is small\n  - and fast" });
  });
});

describe("titles", () => {
  it("takes the first sentence as the title and leaves the rest as the lead", () => {
    expect(splitSentence("Use `a.b` for v1.2 reads. Retire the rest; it is old.")).toEqual({
      first: "Use `a.b` for v1.2 reads.",
      rest: "Retire the rest; it is old.",
    });
    expect(splitSentence("`/v1` is the route. `/old` is retired.")).toEqual({
      first: "`/v1` is the route.",
      rest: "`/old` is retired.",
    });
    expect(splitSentence("Run one check, e.g. `make test`")).toEqual({
      first: "Run one check, e.g. `make test`",
      rest: "",
    });
    expect(splitSentence("One sentence, e.g. this one")).toEqual({
      first: "One sentence, e.g. this one",
      rest: "",
    });
    expect(splitHeadline("**One store**: every read goes there. It is small.")).toEqual({
      title: "One store",
      rest: "every read goes there. It is small.",
    });
    expect(splitHeadline("**P1 Build it.** Follow the steps.")).toEqual({
      title: "P1 Build it",
      rest: "Follow the steps.",
    });
    expect(splitHeadline("**Click-through:** open the page. Then close it.")).toEqual({
      title: "**Click-through:** open the page.",
      rest: "Then close it.",
    });
  });

  it("drops a story's id prefix only where that id is shown", () => {
    expect(withoutIdPrefix("US5 - Resize panels", "SPEC-0126-US5")).toBe("Resize panels");
    expect(withoutIdPrefix("US5 - Resize panels", undefined)).toBe("US5 - Resize panels");
    expect(withoutIdPrefix("US5 - Resize panels", "SPEC-0126-US15")).toBe("US5 - Resize panels");
    expect(withoutIdPrefix("Read-only mode", "SPEC-1")).toBe("Read-only mode");
  });
});
