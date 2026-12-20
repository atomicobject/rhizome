// @vitest-environment node

import { describe, expect, it } from "vitest";

import type { OntologySummaryResponse } from "../api/types";
import {
  MAX_PINS,
  NO_PINS,
  exploreGroups,
  areaTree,
  areaType,
  folderEntries,
  introContent,
  isHomePins,
  noteDescription,
  questionTarget,
  recentBatches,
  rootIntroduction,
  shortAge,
  shortDate,
  sortFolders,
  splitAtMarker,
  togglePin,
  resolveQuestions,
  latestChange,
  typeNames,
  vaultNamedNote,
  vaultSlug,
  withTitles,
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
  it("includes the vault root and counts the notes the folder opens", () => {
    expect(
      folderEntries([
        { folder: "notes", total: 4, untyped: 3, typed: { Spec: 1 }, untypedLinksTo: {} },
        { folder: "", total: 2, untyped: 2, typed: {}, untypedLinksTo: {} },
        { folder: "specs", total: 5, untyped: 0, typed: { Spec: 5 }, untypedLinksTo: {} },
        { folder: "archive", total: 1, untyped: 1, typed: {}, untypedLinksTo: {} },
      ]),
    ).toEqual([
      { folder: "archive", count: 1 },
      { folder: "notes", count: 4 },
      { folder: "specs", count: 5 },
      { folder: "/", count: 2 },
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
  it("replaces file-name titles with the index's titles and says what a note is about", () => {
    const notes: RecentNote[] = [
      {
        path: "a/a-dec-guide-gaps.md",
        title: "a-dec-guide-gaps",
        updatedAt: 1,
        type: "A",
        folder: "a",
      },
    ];

    expect(
      withTitles(notes, new Map([["a/a-dec-guide-gaps.md", { title: "Setup guide had gaps" }]]))[0]
        .title,
    ).toBe("Setup guide had gaps");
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

describe("recentBatches", () => {
  const at = (day: number, hour: number) => new Date(2026, 11, day, hour).getTime();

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

  it("groups each day's changes by note type, else by folder, newest group first", () => {
    const batches = recentBatches(
      [
        note("n/a.md", at(12, 9), "Neighborhood"),
        note("docs/x.md", at(12, 8)),
        note("n/b.md", at(12, 7), "Neighborhood"),
        note("n/c.md", at(12, 6), "Neighborhood"),
        note("n/d.md", at(12, 5), "Neighborhood"),
        note("docs/y.md", at(12, 4)),
        note("areas/p.md", at(11, 9), "KbArea"),
        note("README.md", at(11, 8)),
      ],
      names,
    );

    expect(batches.map(({ label, detail, notes }) => [label, detail, notes.length])).toEqual([
      ["4 neighborhoods", "Including a and b", 4],
      ["2 notes in docs", "x and y", 2],
      ["p", "kb area", 1],
      ["README", "Vault root", 1],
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

  it("gives short ages, then dates", () => {
    const now = at(12, 12);

    expect(shortAge(now - 30_000, now)).toBe("now");
    expect(shortAge(now - 5 * 60_000, now)).toBe("5m");
    expect(shortAge(at(12, 7), now)).toBe("5h");
    expect(shortAge(at(8, 12), now)).toBe("4d");
    expect(shortAge(at(1, 12), now)).toBe(shortDate(at(1, 12), now));
    expect(shortAge(null, now)).toBe("");
  });
});

describe("introContent", () => {
  it("reads the heading, a lead paragraph, and the questions an introduction offers", () => {
    const markdown = [
      "---",
      "title: Ignored",
      "---",
      '<p align="center"><img src="logo.svg"></p>',
      "",
      "# Field notes",
      "",
      "**Rides, riders and dispatch.**",
      "",
      "We collect what [riders](people/riders.md) tell us. Then we sort it.",
      "",
      "```",
      "# not a heading?",
      "```",
      "",
      "## How do riders change a pickup?",
      "",
      "They call dispatch. Then they wait.",
      "",
      "## Glossary",
      "",
      "- [Where do vans wait?](../stops/waiting.md) - Stops without shelter",
      "- [[notes/late|What happens when a van is late?]]",
      "- [Outside?](https://example.com)",
    ].join("\n");

    expect(introContent(markdown, "guide/README.md")).toEqual({
      heading: "Field notes",
      summary: "Rides, riders and dispatch. We collect what riders tell us. Then we sort it.",
      questions: [
        {
          text: "How do riders change a pickup?",
          detail: "They call dispatch.",
          path: "guide/README.md",
          fragment: "How do riders change a pickup?",
          link: null,
          wiki: false,
        },
        {
          text: "Where do vans wait?",
          detail: "Stops without shelter",
          path: "stops/waiting.md",
          fragment: null,
          link: "../stops/waiting.md",
          wiki: false,
        },
        {
          text: "What happens when a van is late?",
          detail: null,
          path: "notes/late",
          fragment: null,
          link: "notes/late",
          wiki: true,
        },
      ],
    });
  });

  it("points questions where the server resolved their links, and drops links to nothing", () => {
    const { questions } = introContent(
      [
        "## Who drives?",
        "",
        "- [Where do vans wait?](../stops/waiting.md#shelter)",
        "- [[late|What happens when a van is late?]]",
        "- [[gone|Who wrote this?]]",
        "- [[unknown|Is this known?]]",
      ].join("\n"),
      "guide/README.md",
    );

    const links = [
      { text: "late", resolvedNotePath: "notes/late.md" },
      { text: "gone" },
      { text: "../stops/waiting.md#shelter", resolvedNotePath: "stops/waiting.md" },
    ];

    expect(
      resolveQuestions(questions, links, false).map((question) => questionTarget(question)),
    ).toEqual(["guide/README.md#Who drives?", "stops/waiting.md#shelter", "notes/late.md"]);
    // Whole notes only: the same notes, without headings.
    expect(
      resolveQuestions(questions, links, true).map((question) => questionTarget(question)),
    ).toEqual(["guide/README.md", "stops/waiting.md", "notes/late.md"]);
  });

  it("keeps a question's heading, and points a fragment-only link into the introduction", () => {
    const { questions } = introContent(
      [
        "- [Where am I?](#context)",
        "- [Who decides?](../people/roles.md#Decision%20makers)",
        "- [[a-agent-reliable|Is an added agent reliable?]]",
        "- [[notes/late#Delays|Why are vans late?]]",
      ].join("\n"),
      "guide/README.md",
    );

    expect(questions.map(questionTarget)).toEqual([
      "guide/README.md#context",
      "people/roles.md#Decision makers",
      "a-agent-reliable",
      "notes/late#Delays",
    ]);
  });

  it("offers nothing it cannot read", () => {
    expect(introContent("", "a.md")).toEqual({ heading: null, summary: null, questions: [] });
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
