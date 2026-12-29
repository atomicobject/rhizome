// @vitest-environment node

import { describe, expect, it } from "vitest";

import type { OntologyEditOp } from "../../api/types";
import { compactOperations, consolidateSourceOperations, operationKey } from "./editSessionState";

describe("editSessionState batch compaction", () => {
  it("preserves distinct ID-less setFrontmatter ops on the same note in order", () => {
    const ops: OntologyEditOp[] = [
      { kind: "setFrontmatter", path: "p.md", property: "status", value: "draft" },
      { kind: "setFrontmatter", path: "p.md", property: "color", value: "red" },
    ];

    const { current, incoming } = consolidateSourceOperations([], ops, []);
    const batch = compactOperations(current, incoming);

    expect(batch).toHaveLength(2);
    expect(batch.map((op) => [op.property, op.value])).toEqual([
      ["status", "draft"],
      ["color", "red"],
    ]);
    expect(new Set(batch.map(operationKey)).size).toBe(2);
  });

  it("preserves two different ID-less addEmbeddedNode ops on one collection in order", () => {
    const ops: OntologyEditOp[] = [
      {
        kind: "addEmbeddedNode",
        path: "specs/spec.md#Stories",
        collection: "stories",
        heading: "Story A",
        body: "status:: TODO",
        blockId: "story-a",
      },
      {
        kind: "addEmbeddedNode",
        path: "specs/spec.md#Stories",
        collection: "stories",
        heading: "Story B",
        body: "status:: TODO",
        blockId: "story-b",
      },
    ];

    const { current, incoming } = consolidateSourceOperations([], ops, []);
    const batch = compactOperations(current, incoming);

    expect(batch).toHaveLength(2);
    expect(batch.map((op) => [op.heading, op.blockId])).toEqual([
      ["Story A", "story-a"],
      ["Story B", "story-b"],
    ]);
    expect(new Set(batch.map(operationKey)).size).toBe(2);
  });

  it("does not conflate ID-less non-field ops across distinct batches or direct compaction", () => {
    const first: OntologyEditOp = {
      kind: "setFrontmatter",
      path: "p.md",
      property: "status",
      value: "draft",
      expected: { sourceHash: "h1", sourceContent: "---\nstatus: open\n---\n" },
    };

    const second: OntologyEditOp = {
      kind: "setFrontmatter",
      path: "p.md",
      property: "color",
      value: "red",
      expected: { sourceHash: "h2", sourceContent: "---\nstatus: draft\n---\n" },
    };

    const step1 = consolidateSourceOperations([], [first], []);
    const staged1 = compactOperations(step1.current, step1.incoming);
    const step2 = consolidateSourceOperations(staged1, [second], []);
    const staged2 = compactOperations(step2.current, step2.incoming);

    expect(staged2).toHaveLength(2);
    expect(staged2[0]).toMatchObject({
      property: "status",
      value: "draft",
      expected: first.expected,
    });
    expect(staged2[1]).toMatchObject({
      property: "color",
      value: "red",
      expected: second.expected,
    });

    const direct = compactOperations(
      [{ kind: "appendAlias", path: "p.md", value: "alpha" }],
      [
        { kind: "appendAlias", path: "p.md", value: "beta" },
        { kind: "rewriteBrokenLink", path: "p.md", oldTarget: "a", newTarget: "b" },
        { kind: "rewriteBrokenLink", path: "p.md", oldTarget: "c", newTarget: "d" },
      ],
    );

    expect(direct.map((op) => op.value ?? op.oldTarget)).toEqual(["alpha", "beta", "a", "c"]);
  });

  it("does not silently reorder a replaced field edit ahead of an intervening edit on the same note", () => {
    const ops: OntologyEditOp[] = [
      { kind: "setField", path: "p.md", field: "state", value: "one" },
      { kind: "setFrontmatter", path: "p.md", property: "state", value: "two" },
      { kind: "setField", path: "p.md", field: "state", value: "three" },
    ];

    const { current, incoming } = consolidateSourceOperations([], ops, []);
    const batch = compactOperations(current, incoming);

    expect(batch.map((op) => [op.kind, op.value])).toEqual([
      ["setFrontmatter", "two"],
      ["setField", "three"],
    ]);
  });

  it("retains valid same-field replacement, explicit-ID replacement, and stale-target protection", () => {
    const first: OntologyEditOp = {
      kind: "setField",
      path: "p.md#item-120",
      nodeId: "p.md#item-120",
      structuralFingerprint: "C",
      field: "status",
      value: "active",
      expected: { field: { kind: "scalar", scalar: "open" } },
    };

    const replaceSame: OntologyEditOp = {
      kind: "setField",
      path: "p.md#item-120",
      nodeId: "p.md#item-120",
      structuralFingerprint: "C",
      field: "status",
      value: "done",
    };

    const differentSibling: OntologyEditOp = {
      kind: "setField",
      path: "p.md#item-120",
      nodeId: "p.md#item-120",
      structuralFingerprint: "B",
      field: "status",
      value: "blocked",
      expected: { field: { kind: "scalar", scalar: "queued" } },
    };

    const step1 = consolidateSourceOperations([], [first, replaceSame, differentSibling], []);
    const compacted = compactOperations(step1.current, step1.incoming);

    expect(compacted).toHaveLength(2);
    expect(compacted[0]).toMatchObject({
      structuralFingerprint: "C",
      value: "done",
      expected: first.expected,
    });
    expect(compacted[1]).toMatchObject({
      structuralFingerprint: "B",
      value: "blocked",
      expected: differentSibling.expected,
    });
    expect(compacted[0].id).not.toBe(compacted[1].id);

    const explicit1: OntologyEditOp = {
      id: "frontmatter:p.md:type",
      kind: "setFrontmatter",
      path: "p.md",
      property: "type",
      value: "Task",
    };

    const explicit2: OntologyEditOp = {
      id: "frontmatter:p.md:type",
      kind: "setFrontmatter",
      path: "p.md",
      property: "type",
      value: "Project",
    };

    const explicit = consolidateSourceOperations([explicit1], [explicit2], []);
    expect(compactOperations(explicit.current, explicit.incoming)).toEqual([explicit2]);
  });

  it("reuses the staged ID for repeated ID-less setNarrative, deleteNode, and ensureBlockID on the same target", () => {
    const firstNarrative: OntologyEditOp = {
      kind: "setNarrative",
      path: "p.md#Story",
      rangeStart: 10,
      rangeEnd: 18,
      previousMarkdown: "Original",
      markdown: "First draft",
    };

    const revisedNarrative: OntologyEditOp = {
      kind: "setNarrative",
      path: "p.md#Story",
      rangeStart: 10,
      rangeEnd: 18,
      previousMarkdown: "Original",
      markdown: "Second draft",
    };

    const otherBlockNarrative: OntologyEditOp = {
      kind: "setNarrative",
      path: "p.md#Story",
      rangeStart: 30,
      rangeEnd: 40,
      previousMarkdown: "Other paragraph",
      markdown: "Updated other",
    };

    const n1 = consolidateSourceOperations([], [firstNarrative], []);

    const serverNarrative: OntologyEditOp = {
      ...n1.incoming[0],
      nodeId: "p.md#Story",
      structuralFingerprint: "fp-story",
    };

    const n2 = consolidateSourceOperations(
      [serverNarrative],
      [revisedNarrative, otherBlockNarrative],
      [],
    );

    const compactedNarratives = compactOperations(n2.current, n2.incoming);
    expect(compactedNarratives).toHaveLength(2);
    expect(compactedNarratives[0]).toMatchObject({
      id: serverNarrative.id,
      markdown: "Second draft",
      previousMarkdown: "Original",
    });
    expect(compactedNarratives[1]).toMatchObject({ markdown: "Updated other" });
    expect(compactedNarratives[1].id).not.toBe(serverNarrative.id);

    const del1 = consolidateSourceOperations(
      [],
      [{ kind: "deleteNode", path: "specs/spec.md#^story-a" }],
      [],
    );

    const serverDelete: OntologyEditOp = {
      ...del1.incoming[0],
      nodeId: "specs/spec.md#^story-a",
      structuralFingerprint: "fp-a",
    };

    const del2 = consolidateSourceOperations(
      [serverDelete],
      [
        { kind: "deleteNode", path: "specs/spec.md#^story-a" },
        { kind: "deleteNode", path: "specs/spec.md#^story-b" },
      ],
      [],
    );

    const compactedDeletes = compactOperations(del2.current, del2.incoming);
    expect(compactedDeletes).toHaveLength(2);
    expect(compactedDeletes[0].id).toBe(serverDelete.id);
    expect(compactedDeletes[1].path).toBe("specs/spec.md#^story-b");
    expect(compactedDeletes[1].id).not.toBe(serverDelete.id);

    const blockOp: OntologyEditOp = {
      kind: "ensureBlockID",
      path: "specs/api.md",
      nodeId: "story-a",
      structuralFingerprint: "fp-a",
      blockId: "story-a",
    };

    const b1 = consolidateSourceOperations([], [blockOp], []);
    const b2 = consolidateSourceOperations(b1.incoming, [blockOp], []);
    const compactedBlocks = compactOperations(b2.current, b2.incoming);
    expect(compactedBlocks).toHaveLength(1);
    expect(compactedBlocks[0].id).toBe(b1.incoming[0].id);

    const deleteWithCollection = consolidateSourceOperations(
      [],
      [{ kind: "deleteNode", path: "specs/spec.md#^story-a", collection: "stories" }],
      [],
    );

    const deleteWithoutCollection = consolidateSourceOperations(
      deleteWithCollection.incoming,
      [
        { kind: "deleteNode", path: "specs/spec.md#^story-b" },
        { kind: "deleteNode", path: "specs/spec.md#^story-a" },
      ],
      [],
    );

    const afterRepeatDelete = compactOperations(
      deleteWithoutCollection.current,
      deleteWithoutCollection.incoming,
    );

    expect(afterRepeatDelete).toHaveLength(2);
    expect(afterRepeatDelete[0]).toMatchObject({
      id: deleteWithCollection.incoming[0].id,
      collection: "stories",
    });

    const addStoryA: OntologyEditOp = {
      kind: "addEmbeddedNode",
      path: "specs/spec.md#Stories",
      collection: "stories",
      heading: "Story A",
      body: "status:: TODO",
      blockId: "story-a",
    };

    const add1 = consolidateSourceOperations([], [addStoryA], []);

    const canonicalAdd: OntologyEditOp = {
      ...add1.incoming[0],
      nodeId: "specs/spec.md#Stories",
      structuralFingerprint: "fp-stories",
    };

    const add2 = consolidateSourceOperations([canonicalAdd], [addStoryA], []);
    const afterRepeatAdd = compactOperations(add2.current, add2.incoming);

    expect(afterRepeatAdd).toHaveLength(1);
    expect(afterRepeatAdd[0]).toMatchObject({
      id: canonicalAdd.id,
      nodeId: canonicalAdd.nodeId,
      structuralFingerprint: canonicalAdd.structuralFingerprint,
    });
  });

  it("does not fold a repeated ID-less op into an earlier match across a reversing edit", () => {
    const stageAll = (ops: OntologyEditOp[]) => {
      const next = consolidateSourceOperations([], ops, []);

      return compactOperations(next.current, next.incoming);
    };

    const reorders = stageAll([
      {
        kind: "reorderCollection",
        path: "p.md#Stories",
        collection: "stories",
        orderedFragments: ["a", "b"],
      },
      {
        kind: "reorderCollection",
        path: "p.md#Stories",
        collection: "stories",
        orderedFragments: ["b", "a"],
      },
      {
        kind: "reorderCollection",
        path: "p.md#Stories",
        collection: "stories",
        orderedFragments: ["a", "b"],
      },
    ]);

    expect(reorders.map((op) => op.orderedFragments)).toEqual([
      ["a", "b"],
      ["b", "a"],
      ["a", "b"],
    ]);

    const addA: OntologyEditOp = {
      kind: "addEmbeddedNode",
      path: "p.md#Stories",
      collection: "stories",
      heading: "Story A",
      body: "status:: TODO",
      blockId: "story-a",
    };

    const deleteA: OntologyEditOp = { kind: "deleteNode", path: "p.md#^story-a" };

    expect(stageAll([addA, deleteA, addA]).map((op) => op.kind)).toEqual([
      "addEmbeddedNode",
      "deleteNode",
      "addEmbeddedNode",
    ]);

    expect(stageAll([deleteA, addA, deleteA]).map((op) => op.kind)).toEqual([
      "deleteNode",
      "addEmbeddedNode",
      "deleteNode",
    ]);

    const rewrites = stageAll([
      { kind: "rewriteBrokenLink", path: "p.md", oldTarget: "a", newTarget: "b" },
      { kind: "rewriteBrokenLink", path: "p.md", oldTarget: "b", newTarget: "a" },
      { kind: "rewriteBrokenLink", path: "p.md", oldTarget: "a", newTarget: "b" },
    ]);

    expect(rewrites.map((op) => [op.oldTarget, op.newTarget])).toEqual([
      ["a", "b"],
      ["b", "a"],
      ["a", "b"],
    ]);

    const aliasesFm: OntologyEditOp = {
      kind: "setFrontmatter",
      path: "p.md",
      property: "aliases",
      values: ["a"],
    };

    expect(
      stageAll([aliasesFm, { kind: "appendAlias", path: "p.md", value: "b" }, aliasesFm]).map(
        (op) => op.kind,
      ),
    ).toEqual(["setFrontmatter", "appendAlias", "setFrontmatter"]);

    const relatedFm: OntologyEditOp = {
      kind: "setFrontmatter",
      path: "p.md",
      property: "related",
      value: "[[a]]",
    };

    const rewriteAB: OntologyEditOp = {
      kind: "rewriteBrokenLink",
      path: "p.md",
      oldTarget: "a",
      newTarget: "b",
    };

    expect(stageAll([relatedFm, rewriteAB, relatedFm]).map((op) => op.kind)).toEqual([
      "setFrontmatter",
      "rewriteBrokenLink",
      "setFrontmatter",
    ]);

    expect(stageAll([rewriteAB, relatedFm, rewriteAB]).map((op) => op.kind)).toEqual([
      "rewriteBrokenLink",
      "setFrontmatter",
      "rewriteBrokenLink",
    ]);

    expect(
      stageAll([
        rewriteAB,
        { kind: "setLinkField", path: "p.md", field: "related", values: ["[[a]]"] },
        rewriteAB,
      ]).map((op) => op.kind),
    ).toEqual(["rewriteBrokenLink", "setLinkField", "rewriteBrokenLink"]);

    expect(
      stageAll([
        rewriteAB,
        {
          kind: "setNarrative",
          path: "p.md",
          rangeStart: 0,
          rangeEnd: 5,
          previousMarkdown: "old",
          markdown: "[[a]]",
        },
        rewriteAB,
      ]).map((op) => op.kind),
    ).toEqual(["rewriteBrokenLink", "setNarrative", "rewriteBrokenLink"]);

    const reorderAB: OntologyEditOp = {
      kind: "reorderCollection",
      path: "p.md#Stories",
      collection: "stories",
      orderedFragments: ["a", "b"],
    };

    expect(stageAll([reorderAB, deleteA, addA, reorderAB]).map((op) => op.kind)).toEqual([
      "reorderCollection",
      "deleteNode",
      "addEmbeddedNode",
      "reorderCollection",
    ]);

    const setBlockBToA: OntologyEditOp = {
      kind: "setBlockID",
      path: "p.md#^b",
      blockId: "a",
    };

    expect(stageAll([deleteA, setBlockBToA, deleteA]).map((op) => op.kind)).toEqual([
      "deleteNode",
      "setBlockID",
      "deleteNode",
    ]);

    expect(
      stageAll([addA, { kind: "setBlockID", path: "p.md#^story-a", blockId: "story-b" }, addA]).map(
        (op) => op.kind,
      ),
    ).toEqual(["addEmbeddedNode", "setBlockID", "addEmbeddedNode"]);

    expect(
      stageAll([
        {
          kind: "setNarrative",
          path: "p.md",
          rangeStart: 0,
          rangeEnd: 5,
          previousMarkdown: "Zero.",
          markdown: "Nada.",
        },
        rewriteAB,
        {
          kind: "setNarrative",
          path: "p.md",
          rangeStart: 0,
          rangeEnd: 5,
          previousMarkdown: "Nada.",
          markdown: "See [[a]].",
        },
      ]).map((op) => [op.kind, op.markdown ?? op.newTarget]),
    ).toEqual([
      ["setNarrative", "Nada."],
      ["rewriteBrokenLink", "b"],
      ["setNarrative", "See [[a]]."],
    ]);

    // Non-reversing pairs still deduplicate across a repeated batch.
    const statusFm: OntologyEditOp = {
      kind: "setFrontmatter",
      path: "p.md",
      property: "status",
      value: "draft",
    };

    expect(stageAll([statusFm, addA, statusFm, addA]).map((op) => op.kind)).toEqual([
      "setFrontmatter",
      "addEmbeddedNode",
    ]);
  });
});
