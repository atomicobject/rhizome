// @vitest-environment node

import { describe, expect, it } from "vitest";

import type { OntologySummaryResponse } from "../api/types";
import {
  MAX_PINS,
  NO_PINS,
  areaTree,
  areaType,
  byFolder,
  changeSentence,
  clockTime,
  composition,
  exploreGroups,
  folderEntries,
  isFreshCopy,
  isHomePins,
  latestChange,
  noteDescription,
  noteHeading,
  noteText,
  rootIntroduction,
  savedEvents,
  shortDate,
  sortFolders,
  splitAtMarker,
  togglePin,
  typeNames,
  vaultNamedNote,
  vaultSlug,
  type RecentNote,
} from "./workspaceHomeModel";

const summary: OntologySummaryResponse = {
  schemaPresent: true,
  totalNotes: 20,
  typedNotes: 14,
  untypedNotes: 6,
  ambiguousNotes: 0,
  issueNotes: 0,
  types: [
    { name: "Spec", pluralLabel: "Specs", displayGroup: "Delivery", count: 5 },
    { name: "Story", pluralLabel: "Stories", count: 4 },
    { name: "Effort", pluralLabel: "Efforts", displayGroup: "Delivery", count: 3 },
    { name: "Person", pluralLabel: "People", count: 2 },
  ],
  interfaces: [
    {
      name: "Work",
      label: "Work",
      displayGroup: "Delivery",
      count: 7,
      implementors: ["Story", "Effort"],
    },
  ],
};

describe("exploreGroups", () => {
  it("lists each group by its label with notes counted once and its most common note types", () => {
    const groups = exploreGroups(summary, new Map([["Delivery", "Delivery & planning"]]));

    expect(groups.map((group) => group.label)).toEqual(["Delivery & planning", "Other"]);
    // Spec 5 + Story 4 + Effort 3; the Work interface's 7 repeats its implementors.
    expect(groups[0].count).toBe(12);
    expect(groups[0].members.map((member) => member.label)).toEqual([
      "Specs",
      "Stories",
      "Efforts",
    ]);
    expect(groups[1]).toMatchObject({ name: "Other", count: 2 });
  });

  it("lists a vault's one named group", () => {
    const one: OntologySummaryResponse = {
      ...summary,
      types: [{ name: "Meeting", pluralLabel: "Meetings", displayGroup: "Team", count: 3 }],
      interfaces: [],
    };

    expect(exploreGroups(one, new Map())).toEqual([
      {
        name: "Team",
        label: "Team",
        count: 3,
        members: [
          { name: "Meeting", label: "Meetings", count: 3, issueCount: 0, description: null },
        ],
      },
    ]);
  });

  it("keeps every populated type, so a group with eight types counts eight", () => {
    const eight: OntologySummaryResponse = {
      ...summary,
      types: Array.from({ length: 8 }, (_, index) => ({
        name: `Kind${index}`,
        displayGroup: "Engineering",
        count: 10 - index,
        issueCount: index === 7 ? 4 : 0,
      })),
      interfaces: [],
    };

    const [group] = exploreGroups(eight, new Map());

    expect(group.members).toHaveLength(8);
    expect(group.count).toBe(52);
    expect(group.members.at(-1)).toMatchObject({ name: "Kind7", issueCount: 4 });
  });

  it("leaves out groups without notes and vaults without types", () => {
    const empty = { ...summary, types: [{ name: "Spec", displayGroup: "Delivery", count: 0 }] };

    expect(exploreGroups(empty, new Map())).toEqual([]);
    expect(exploreGroups(null, new Map())).toEqual([]);
  });
});

describe("folderEntries", () => {
  it("puts the vault root first and counts the notes the folder opens", () => {
    expect(
      folderEntries([
        { folder: "notes", total: 4, untyped: 3, typed: { Spec: 1 }, untypedLinksTo: {} },
        { folder: "", total: 2, untyped: 2, typed: {}, untypedLinksTo: {} },
        { folder: "specs", total: 5, untyped: 0, typed: { Spec: 5 }, untypedLinksTo: {} },
        { folder: "archive", total: 1, untyped: 1, typed: {}, untypedLinksTo: {} },
      ]),
    ).toEqual([
      { folder: "/", count: 2 },
      { folder: "archive", count: 1 },
      { folder: "notes", count: 4 },
      { folder: "specs", count: 5 },
    ]);
  });
});

describe("rootIntroduction", () => {
  it("finds a root README note before other introductions", () => {
    expect(
      rootIntroduction([
        { name: "docs", path: "docs", kind: "dir", hasChildren: true },
        { name: "index.md", path: "index.md", kind: "note", hasChildren: false },
        { name: "README.md", path: "README.md", kind: "note", hasChildren: false },
      ]),
    ).toEqual({ path: "README.md", title: "README" });
    expect(
      rootIntroduction([{ name: "readme", path: "readme", kind: "dir", hasChildren: true }]),
    ).toBeNull();
  });
});

describe("suggested introduction", () => {
  it("names the vault from its folder, without a leading number", () => {
    expect(vaultSlug("/Users/me/Vaults/02-Harborview")).toBe("harborview");
    expect(vaultSlug("Field notes/")).toBe("field-notes");
    expect(vaultSlug(undefined)).toBe("");
  });

  it("suggests a note named for the vault, outside inbox and hidden folders", () => {
    const items = [
      { path: "_inbox/harborview-call.md", title: "Inbox" },
      { path: "assertions/a-harborview-api.md", title: "A claim" },
      { path: "concepts/harborview-overview.md", title: "Harborview overview" },
    ];

    expect(vaultNamedNote(items, "/x/02-Harborview")).toEqual(items[2]);
    expect(vaultNamedNote(items, "/x/field-notes")).toBeNull();
  });

  it("lets the reader turn the suggestion off", () => {
    expect(isHomePins({ intro: null, notes: [], skipIntro: true })).toBe(true);
    expect(isHomePins({ intro: null, notes: [], skipIntro: "yes" })).toBe(false);
  });
});

describe("folders by last change", () => {
  const note = (folder: string, updatedAt: number): RecentNote => ({
    path: `${folder}/n.md`,
    title: folder,
    updatedAt,
    type: null,
    folder,
  });

  it("puts folders with no note in the recent window last, by name, instead of guessing", () => {
    const folders = [
      { folder: "Archive", count: 1 },
      { folder: "Fresh", count: 108 },
      { folder: "Old", count: 1 },
      { folder: "Work", count: 1 },
    ];

    const latest = new Map([
      ["Fresh", note("Fresh", 300)],
      ["Work", note("Work", 200)],
    ]);

    expect(sortFolders(folders, latest, true).map((entry) => entry.folder)).toEqual([
      "Fresh",
      "Work",
      "Archive",
      "Old",
    ]);
    expect(sortFolders(folders, latest, false)).toEqual(folders);
  });
});

describe("readable titles", () => {
  it("says what a note is about without repeating its headline", () => {
    expect(
      noteDescription(
        { headline: "Setup guide had gaps" },
        "---\nid: x\n---\n\nA tester reported gaps. Then more.",
        "Setup guide had gaps",
      ),
    ).toBe("A tester reported gaps.");
    expect(noteDescription({ summary: "Short" }, undefined, "Title")).toBe("Short");
  });
});

describe("what changed", () => {
  const at = (day: number, hour: number, minute = 0, second = 0) =>
    new Date(2026, 11, day, hour, minute, second).getTime();

  const note = (path: string, updatedAt: number | null, type: string | null = null) => ({
    path,
    title: path.split("/").at(-1)!.replace(".md", ""),
    updatedAt,
    type,
    folder: path.includes("/") ? path.split("/")[0] : "",
  });

  const names = typeNames({
    ...summary,
    types: [
      { name: "Neighborhood", label: "Neighborhood", pluralLabel: "Neighborhoods", count: 9 },
      { name: "KbArea", count: 3 },
    ],
  });

  /** Notes saved one second apart, the newest at 9:00. */
  const burst = (count: number, day = 12) =>
    Array.from({ length: count }, (_, index) => note(`n/${index}.md`, at(day, 8, 59, 60 - index)));

  it("joins four or more notes saved within a minute, and leaves fewer as rows", () => {
    const events = savedEvents([
      ...burst(4),
      note("a.md", at(12, 7, 0, 30)),
      note("b.md", at(12, 7, 0, 20)),
      note("c.md", at(12, 7, 0, 10)),
      note("d.md", at(12, 6, 59, 20)),
      note("undated.md", null),
    ]);

    expect(events.map((event) => [event.key, event.notes.length])).toEqual([
      [`together:${at(12, 9)}`, 4],
      ["changed:a.md", 1],
      ["changed:b.md", 1],
      ["changed:c.md", 1],
      ["changed:d.md", 1],
      ["changed:undated.md", 1],
    ]);
  });

  it("says how many moved since the marker, else today, else when the last one did", () => {
    const now = at(12, 12);
    const notes = [...burst(5), note("old.md", at(10, 9))];

    const say = (marker: number | null, total = 6, list = notes) =>
      changeSentence(list, { marker, total, now });

    expect(say(null)).toBe("5 notes changed today, all of them together.");
    expect(say(null, 7, [note("a.md", at(12, 11)), ...notes])).toBe(
      "6 notes changed today, 5 of them together.",
    );
    expect(say(at(11, 0))).toBe(
      `5 notes changed since you caught up on ${shortDate(at(11, 0), now)}.`,
    );
    expect(say(at(12, 9))).toBe(`Nothing changed since you caught up at ${clockTime(at(12, 9))}.`);
    expect(say(null, 6, [notes[5]])).toBe(`The last change was on ${shortDate(at(10, 9), now)}.`);
    // Every note in a bounded list is new, so there may be more.
    expect(say(at(1, 0), 900)).toMatch(/^At least 6 notes changed since/);
    expect(say(null, 0, [])).toBe("");
  });

  it("calls a vault a fresh copy when its first and last dates are minutes apart", () => {
    expect(isFreshCopy(burst(9))).toBe(true);
    expect(isFreshCopy([...burst(9), note("old.md", at(11, 9))])).toBe(false);
    // Too few to tell.
    expect(isFreshCopy(burst(3))).toBe(false);
    expect(isFreshCopy([])).toBe(false);
  });

  it("names an event by its types, or by its titles when no note has one", () => {
    expect(
      composition(
        [
          note("areas/p.md", 1, "KbArea"),
          note("n/a.md", 1, "Neighborhood"),
          note("loose.md", 1),
          note("n/b.md", 1, "Neighborhood"),
        ],
        names,
      ),
    ).toBe("2 neighborhoods, 1 kb area and 1 without a type");
    expect(composition([note("a.md", 1), note("b.md", 1)], names)).toBe("a and b");
  });

  it("lists a copy by folder, the vault root first", () => {
    expect(
      byFolder([
        note("log/b.md", 1),
        note("z.md", 1),
        note("log/a.md", 1),
        note("areas/p.md", 1),
      ]).map(([folder, notes]) => [folder, notes.map((each) => each.title)]),
    ).toEqual([
      ["", ["z"]],
      ["areas", ["p"]],
      ["log", ["a", "b"]],
    ]);
  });

  it("splits at the reader's marker, counting undated notes as earlier", () => {
    const notes = [note("a.md", at(12, 9)), note("b.md", at(10, 9)), note("c.md", null)];

    expect(splitAtMarker(notes, at(11, 0)).after.map((item) => item.path)).toEqual(["a.md"]);
    expect(splitAtMarker(notes, at(11, 0)).before.map((item) => item.path)).toEqual([
      "b.md",
      "c.md",
    ]);
    expect(splitAtMarker(notes, null).after).toHaveLength(3);
  });

  it("catches up to the newest change a read showed, never past it", () => {
    const notes = [note("b.md", at(10, 9)), note("a.md", at(12, 9)), note("c.md", null)];

    expect(latestChange(notes, null)).toBe(at(12, 9));
    expect(latestChange(notes, at(13, 0))).toBe(at(13, 0));
    expect(latestChange([note("c.md", null)], null)).toBeNull();
  });
});

describe("a note's text in the leaf", () => {
  it("leaves out the frontmatter, the title, block ids and id fields, and labels other fields", () => {
    const markdown = [
      "---",
      "title: Ignored",
      "---",
      "# Field notes",
      "",
      "We collect what [riders](people/riders.md) tell us. ^intro",
      "",
      "## Status",
      "",
      "- id:: ^s-1",
      "- reviewState:: ready",
      "",
      "```",
      "# not a heading",
      "kept:: as written ^here",
      "```",
    ].join("\n");

    expect(noteText(markdown)).toEqual({
      cut: false,
      text: [
        "We collect what [riders](people/riders.md) tell us.",
        "",
        "## Status",
        "",
        "- **Review state** ready",
        "",
        "```",
        "# not a heading",
        "kept:: as written ^here",
        "```",
      ].join("\n"),
    });
    expect(noteHeading(markdown)).toBe("Field notes");
    expect(noteHeading("No heading here.")).toBeNull();
  });

  it("cuts a long note between paragraphs, never inside a code block", () => {
    const paragraph = "word ".repeat(400).trim();

    const code = [
      "```",
      ...Array.from({ length: 300 }, () => "line of code that goes on\n"),
      "```",
    ];

    const long = noteText(Array.from({ length: 40 }, () => paragraph).join("\n\n"));

    expect(long.cut).toBe(true);
    expect(long.text.length).toBeLessThan(14_000);
    expect(long.text.endsWith("word")).toBe(true);
    expect(noteText([...code, "", "After."].join("\n")).text.match(/```/g)).toHaveLength(2);
  });
});

describe("areaTree", () => {
  it("nests areas under the same-type record their parent link names", () => {
    const tree = areaTree([
      { path: "areas/area-ui.md", title: "UI", frontmatter: { parent: "[[areas/area-rider]]" } },
      {
        path: "areas/area-rider.md",
        title: "Rider",
        content: "---\nid: x\n---\n\n## Summary\n\nHow riders travel. More detail follows.",
      },
      {
        path: "areas/area-intake.md",
        title: "Intake",
        frontmatter: { description: "Articles in" },
      },
      { path: "areas/area-trust.md", title: "Trust", frontmatter: { Parent: "[[area-rider]]" } },
    ]);

    expect(
      tree.map((area) => [area.title, area.description, area.children.map((c) => c.title)]),
    ).toEqual([
      ["Rider", "How riders travel.", ["Trust", "UI"]],
      ["Intake", "Articles in", []],
    ]);
  });

  it("keeps every record of a parent cycle, breaking the cycle at its first record", () => {
    const tree = areaTree([
      { path: "areas/a.md", title: "A", frontmatter: { parent: "[[areas/b]]" } },
      { path: "areas/b.md", title: "B", frontmatter: { parent: "[[areas/a]]" } },
      { path: "areas/c.md", title: "C", frontmatter: { parent: "[[areas/c]]" } },
      { path: "areas/d.md", title: "D", frontmatter: { parent: "[[areas/missing]]" } },
    ]);

    expect(tree.map((area) => [area.title, area.children.map((child) => child.title)])).toEqual([
      ["A", ["B"]],
      ["C", []],
      ["D", []],
    ]);
  });

  it("finds an area-like note type", () => {
    expect(areaType({ ...summary, types: [{ name: "Area", count: 19 }] })?.name).toBe("Area");
    expect(
      areaType({ ...summary, types: [{ name: "Topic", role: "embedded", count: 9 }] }),
    ).toBeNull();
    expect(areaType(summary)).toBeNull();
  });
});

describe("pins", () => {
  it("pins newest first, unpins, and never drops a pin to make room", () => {
    const a = { path: "a.md", title: "A" };
    const pinned = togglePin(NO_PINS, a);

    expect(pinned.notes).toEqual([a]);
    expect(togglePin(pinned, a).notes).toEqual([]);

    let many = NO_PINS;

    for (let index = 0; index <= MAX_PINS; index += 1)
      many = togglePin(many, { path: `${index}.md`, title: String(index) });
    expect(many.notes).toHaveLength(MAX_PINS);
    expect(many.notes[0].path).toBe(`${MAX_PINS - 1}.md`);
    expect(many.notes.at(-1)?.path).toBe("0.md");
    // Removing one makes room again.
    expect(togglePin(togglePin(many, { path: "0.md", title: "0" }), a).notes[0]).toEqual(a);
  });

  it("accepts only well-formed saved pins", () => {
    expect(isHomePins({ intro: { path: "a.md", title: "A" }, notes: [] })).toBe(true);
    expect(isHomePins({ intro: null, notes: [{ path: "", title: "x" }] })).toBe(false);
    expect(isHomePins({ notes: [] })).toBe(false);
    expect(isHomePins(["a.md"])).toBe(false);
  });
});
