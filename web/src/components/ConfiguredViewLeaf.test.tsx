import { fireEvent, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { NodeWorkspace, ViewTableRow } from "../api/types";
import { withFakeFetch } from "../test/fakeFetch";
import { workspaceWithEmbeddedRelation } from "./body/noteInfoFixtures.test-support";
import { noteLinkGroups } from "./ConfiguredViewLeafLinks";
import {
  firstRow,
  holdRecordRead,
  inLeaf,
  inSheet,
  leaf,
  renderView,
  rowTitle,
  secondRow,
} from "./ConfiguredView.testFixtures";
import { summaryRow, typeExecution } from "./ConfiguredView.typeFixtures";

const http = withFakeFetch();

beforeEach(() => {
  holdRecordRead(http);
});

const inNote = (fragment: string, title: string, notePath = "meetings/plan.md"): ViewTableRow => ({
  ...secondRow,
  ref: { notePath, fragment, nodeId: fragment, kind: "EMBEDDED" },
  path: `${notePath}#${fragment}`,
  title,
});

describe("the open record", () => {
  it("shows the whole summary, dates in words, and what is not recorded", () => {
    const summary = `Alpha defines the first contract. ${"It says a good deal more. ".repeat(20)}`;
    const base = typeExecution({ groups: [] }, [summaryRow(firstRow, summary)]);

    renderView({
      execution: {
        ...base,
        rows: [{ ...base.rows[0], fields: { ...base.rows[0].fields, reviewed: "2026-04-12" } }],
        columns: [...(base.columns ?? []), { field: "reviewed", label: "Reviewed" }],
        capabilities: [
          ...(base.capabilities ?? []),
          {
            key: "reviewed",
            label: "Reviewed",
            valueKind: "date",
            sortable: true,
            groupable: true,
          },
          { key: "owner", label: "Owner", valueKind: "text", sortable: true, groupable: true },
          { key: "due", label: "Due", valueKind: "date", sortable: true, groupable: true },
        ],
        profile: { ...base.profile!, keyTextFields: ["owner"], primaryDateField: "due" },
      },
    });

    expect(leaf()).toHaveTextContent(summary.trim());
    expect(inLeaf().getByText("Apr 12, 2026")).toBeVisible();
    // Nothing here can be edited, so the note offers no way to add a value.
    expect(inLeaf().getByText("Not recorded: Owner and Due.")).toBeVisible();
    expect(inLeaf().queryByRole("button", { name: "Add" })).toBeNull();
    expect(inLeaf().queryByRole("button", { name: /^Edit/ })).toBeNull();
  });

  it("offers no editor for a record that cannot be written, and says why", () => {
    renderView({
      execution: typeExecution({ groups: [] }, [
        { ...firstRow, readOnlyReason: "A script writes this record." },
      ]),
      onStageOps: vi.fn(),
    });

    expect(inLeaf().getByText("A script writes this record.")).toBeVisible();
    expect(inLeaf().queryByRole("button", { name: /^Edit/ })).toBeNull();
    expect(inSheet().queryByRole("button", { name: /^Edit/ })).toBeNull();
  });

  it("lists the other records written in the same note, and opens one in place", () => {
    const rows = [
      inNote("^a", "Send the draft"),
      inNote("^b", "Book the room"),
      inNote("^c", "Somewhere else", "meetings/other.md"),
    ];

    const onOpenRow = vi.fn();
    renderView({ execution: typeExecution({ groups: [] }, rows), onOpenRow });

    const siblings = inLeaf().getByRole("region", { name: /Also in this note/ });
    expect(siblings).toHaveTextContent("Book the room");
    expect(siblings).not.toHaveTextContent("Somewhere else");

    fireEvent.click(inLeaf().getByRole("button", { name: "Book the room" }));
    expect(rowTitle("Book the room")).toHaveAttribute("aria-current", "true");
    expect(inLeaf().getByRole("heading", { name: "Book the room" })).toBeVisible();
    expect(onOpenRow).not.toHaveBeenCalled();
  });

  it("lists them in the note's own order, not the list's", () => {
    const at = (row: ViewTableRow, startByte: number) => ({
      ...row,
      ref: { ...row.ref, startByte },
    });

    renderView({
      execution: typeExecution({ groups: [] }, [
        at(inNote("^a", "Alpha"), 30),
        at(inNote("^c", "Bravo"), 20),
        at(inNote("^b", "Charlie"), 10),
      ]),
    });

    const siblings = inLeaf().getByRole("region", { name: /Also in this note/ });
    expect(
      within(siblings)
        .getAllByRole("button")
        .map((item) => item.textContent),
    ).toEqual(["Charlie", "Bravo"]);
  });

  it("copies the record's path", () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText } });
    renderView({ execution: typeExecution() });

    fireEvent.click(inLeaf().getByRole("button", { name: "Copy path docs/specs/alpha.md" }));
    expect(writeText).toHaveBeenCalledWith("docs/specs/alpha.md");
  });

  it("says when the linked notes could not be read, and reads them again", async () => {
    http.on("POST", "/api/v1/graphql", () => new Response(null, { status: 503 }));
    renderView({ execution: typeExecution() });

    expect(await inLeaf().findByText(/Could not load the linked notes/)).toBeVisible();
    expect(screen.queryByText(/No other note links/)).toBeNull();
    const reads = http.count("POST", "/api/v1/graphql");
    fireEvent.click(inLeaf().getByRole("button", { name: "Retry" }));
    await vi.waitFor(() => expect(http.count("POST", "/api/v1/graphql")).toBeGreaterThan(reads));
  });
});

describe("noteLinkGroups", () => {
  const typeLabel = (name: string | null | undefined, plural = false) =>
    `${name ?? ""}${plural ? "s" : ""}`;

  const color = () => "gray";

  function workspace(items: NonNullable<NodeWorkspace["relations"]>[number]["items"]) {
    return {
      ...workspaceWithEmbeddedRelation(),
      relations: [{ key: "all", label: "All", items }],
    };
  }

  it("puts records that point here first and leaves out links the fields already show", () => {
    const row: ViewTableRow = {
      ...firstRow,
      fields: { owner: "[[people/ann|Ann]]" },
      relationValues: {
        spec: [{ value: "[[specs/one]]", ref: { notePath: "specs/one.md", kind: "NOTE" } }],
      },
    };

    const groups = noteLinkGroups(
      workspace([
        { kind: "note", path: "notes/mention.md", title: "A mention", provenance: "backlink" },
        { kind: "note", path: "people/ann.md", title: "Ann", provenance: "link" },
        {
          kind: "note",
          path: "specs/one.md",
          title: "Spec one",
          structural: true,
          relationName: "spec",
          provenance: "field",
          direction: "outgoing",
        },
        {
          kind: "note",
          path: "efforts/one.md",
          title: "Effort one",
          structural: true,
          resolvedType: "Effort",
          direction: "incoming",
        },
      ]),
      row,
      typeLabel,
      color,
    );

    expect(
      groups.map(({ label, records }) => [label, records.map((record) => record.title)]),
    ).toEqual([
      ["Efforts", ["Effort one"]],
      ["Linked notes", ["A mention"]],
    ]);
  });

  it("names the folders of two notes with one title", () => {
    const groups = noteLinkGroups(
      workspace([
        { kind: "note", path: "docs/specs/sync.md", title: "Sync", provenance: "link" },
        { kind: "note", path: "docs/efforts/sync.md", title: "Sync", provenance: "link" },
        { kind: "note", path: "docs/other.md", title: "Other", provenance: "link" },
      ]),
      firstRow,
      typeLabel,
      color,
    );

    expect(groups[0].records.map(({ title, note }) => [title, note])).toEqual([
      ["Sync", "specs"],
      ["Sync", "efforts"],
      ["Other", undefined],
    ]);
  });
});
