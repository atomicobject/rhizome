import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { expect, it, vi } from "vitest";

import type {
  ModifiedNotesResponse,
  OntologyEditOp,
  OntologyEditSessionResponse,
} from "../api/types";
import { deferredReply, jsonReply, withFakeFetch } from "../test/fakeFetch";
import { NotesModifiedHome } from "./NotesModifiedHome";

const http = withFakeFetch();

const DIFF_PATH = "/api/v1/edit-sessions/session-1/diff";

const ops: OntologyEditOp[] = [
  { id: "op-title", kind: "setField", path: "notes/alpha.md", field: "title", value: "Alpha" },
  { id: "op-tags", kind: "setLinkField", path: "notes/alpha.md", field: "tags", values: ["x"] },
  { id: "op-body", kind: "setNarrative", path: "notes/beta.md", markdown: "new body" },
];

function session(sessionOps: OntologyEditOp[]): OntologyEditSessionResponse {
  return {
    sessionId: "session-1",
    revision: 4,
    status: "dirty",
    ops: sessionOps,
    hasUncommittedChanges: sessionOps.length > 0,
    createdAt: "2026-09-14T00:00:00Z",
    updatedAt: "2026-09-14T00:00:00Z",
  };
}

const twoNotes: ModifiedNotesResponse = {
  sessionId: "session-1",
  totals: { notes: 2, ops: 3, setField: 1, setLinkField: 1, setNarrative: 1 },
  notes: [
    {
      path: "notes/alpha.md",
      title: "Alpha",
      resolvedType: "Note",
      hasMaterialChange: true,
      ops: [
        {
          id: "op-title",
          kind: "setField",
          nodeRef: { notePath: "notes/alpha.md", kind: "note" },
          field: "title",
          previousValue: "Old",
          value: "Alpha",
        },
        {
          id: "op-tags",
          kind: "setLinkField",
          nodeRef: { notePath: "notes/alpha.md", kind: "note" },
          field: "tags",
          previousValues: [],
          values: ["x"],
        },
      ],
    },
    {
      path: "notes/beta.md",
      title: "Beta",
      hasMaterialChange: true,
      ops: [
        {
          id: "op-body",
          kind: "setNarrative",
          nodeRef: { notePath: "notes/beta.md", kind: "note" },
          markdown: "new body",
        },
      ],
    },
  ],
  updatedAt: "2026-09-14T00:00:00Z",
};

const emptyDiff: ModifiedNotesResponse = {
  sessionId: "session-1",
  totals: { notes: 0, ops: 0 },
  notes: [],
  updatedAt: "2026-09-14T00:00:00Z",
};

it("summarizes staged notes and changes in the status line", async () => {
  http.on("POST", DIFF_PATH, () => jsonReply(twoNotes));
  render(<NotesModifiedHome session={session(ops)} onOpenNote={vi.fn()} onReplaceOps={vi.fn()} />);

  await screen.findByText("2 notes · 3 changes · 1 narrative · 2 fields");
  expect(screen.getByRole("heading", { name: "Changes" })).toBeTruthy();
});

it("discarding one op replaces the session ops without that op id", async () => {
  http.on("POST", DIFF_PATH, () => jsonReply(twoNotes));
  const onReplaceOps = vi.fn();
  render(
    <NotesModifiedHome session={session(ops)} onOpenNote={vi.fn()} onReplaceOps={onReplaceOps} />,
  );

  const discards = await screen.findAllByRole("button", { name: "Discard this change" });
  fireEvent.click(discards[1]);

  expect(onReplaceOps).toHaveBeenCalledTimes(1);
  expect(onReplaceOps.mock.calls[0][0].map((op: OntologyEditOp) => op.id)).toEqual([
    "op-title",
    "op-body",
  ]);
});

it("names the item an in-note change targets", async () => {
  const itemOp: OntologyEditOp = {
    id: "op-item",
    kind: "setField",
    path: "notes/alpha.md#item-12856",
    field: "done",
    value: "true",
  };

  http.on("POST", DIFF_PATH, () =>
    jsonReply({
      ...twoNotes,
      totals: { notes: 1, ops: 1, setField: 1 },
      notes: [
        {
          path: "notes/alpha.md",
          title: "Alpha",
          hasMaterialChange: true,
          ops: [
            {
              id: "op-item",
              kind: "setField",
              nodeRef: { notePath: "notes/alpha.md", fragment: "item-12856", kind: "embedded" },
              nodeTitle: "Send the renewal quote",
              field: "done",
              previousValue: "false",
              value: "true",
            },
          ],
        },
      ],
    }),
  );
  render(
    <NotesModifiedHome session={session([itemOp])} onOpenNote={vi.fn()} onReplaceOps={vi.fn()} />,
  );

  expect(await screen.findByText("in Send the renewal quote")).toBeTruthy();
});

it("reports an empty session as nothing staged", async () => {
  const pending = deferredReply<ModifiedNotesResponse>();
  http.on("POST", DIFF_PATH, () => pending.promise);
  render(<NotesModifiedHome session={session([])} onOpenNote={vi.fn()} onReplaceOps={vi.fn()} />);

  await waitFor(() => expect(http.calls).toHaveLength(1));
  expect(screen.getByRole("status")).toHaveTextContent("Loading staged changes…");
  await act(async () => pending.resolve(emptyDiff));
  await screen.findByText("Nothing staged");
  expect(screen.queryByRole("status")).toBeNull();
});

it("ignores a diff that resolves after the session is discarded", async () => {
  const pending = deferredReply<ModifiedNotesResponse>();
  http.on("POST", DIFF_PATH, () => pending.promise);

  const { rerender } = render(
    <NotesModifiedHome session={session(ops)} onOpenNote={vi.fn()} onReplaceOps={vi.fn()} />,
  );

  await waitFor(() => expect(http.calls).toHaveLength(1));
  expect(screen.getByRole("status")).toHaveTextContent("Loading staged changes…");

  rerender(<NotesModifiedHome session={null} onOpenNote={vi.fn()} onReplaceOps={vi.fn()} />);
  await act(async () => pending.resolve(twoNotes));

  expect(screen.getByText("Nothing staged")).toBeTruthy();
  expect(screen.queryByRole("status")).toBeNull();
});

it("opens the first note and discards every edit in it", async () => {
  http.on("POST", DIFF_PATH, () => jsonReply(twoNotes));
  const onReplaceOps = vi.fn();
  render(
    <NotesModifiedHome session={session(ops)} onOpenNote={vi.fn()} onReplaceOps={onReplaceOps} />,
  );

  const leaf = await screen.findByRole("article", { name: "Alpha" });
  fireEvent.click(within(leaf).getByRole("button", { name: "Discard all in this note" }));

  expect(onReplaceOps.mock.calls[0][0].map((op: OntologyEditOp) => op.id)).toEqual(["op-body"]);
});

it("puts a conflict first and settles it in the leaf", async () => {
  http.on("POST", DIFF_PATH, () =>
    jsonReply({
      ...twoNotes,
      conflicts: [
        {
          kind: "FIELD_CHANGED",
          notePath: "notes/beta.md",
          operationId: "op-body",
          field: "owner",
          message: "owner changed",
          currentValue: "Theirs",
          proposedValue: "Mine",
        },
      ],
    }),
  );
  const onReplaceOps = vi.fn();
  render(
    <NotesModifiedHome session={session(ops)} onOpenNote={vi.fn()} onReplaceOps={onReplaceOps} />,
  );

  const leaf = await screen.findByRole("article", { name: "Beta" });
  expect(leaf).toHaveTextContent("On diskTheirsYoursMine");
  expect(await screen.findByRole("heading", { name: "Needs a choice 1" })).toBeVisible();
  expect(screen.getByRole("heading", { name: "Ready to save 1" })).toBeVisible();
  fireEvent.click(within(leaf).getByRole("button", { name: "Keep current" }));
  expect(onReplaceOps.mock.calls[0][0].map((op: OntologyEditOp) => op.id)).toEqual([
    "op-title",
    "op-tags",
  ]);
});

it("keeps the last diff on screen and offers a retry when a read fails", async () => {
  let reads = 0;
  http.on("POST", DIFF_PATH, () =>
    (reads += 1) === 1 ? jsonReply(twoNotes) : jsonReply({ error: "Index busy" }, 503),
  );

  const { rerender } = render(
    <NotesModifiedHome session={session(ops)} onOpenNote={vi.fn()} onReplaceOps={vi.fn()} />,
  );

  await screen.findByRole("article", { name: "Alpha" });
  rerender(
    <NotesModifiedHome
      session={{ ...session(ops), revision: 5 }}
      onOpenNote={vi.fn()}
      onReplaceOps={vi.fn()}
    />,
  );
  expect(await screen.findByText(/Index busy/)).toBeVisible();
  expect(screen.getByRole("article", { name: "Alpha" })).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: /Retry|Try again/ }));
  await waitFor(() => expect(reads).toBe(3));
});

it("sends only accepted edits to diff while a newer local edit is pending", async () => {
  http.json("POST", DIFF_PATH, emptyDiff);
  const draft = session(ops);
  const readSnapshot = { version: 3, sessionId: draft.sessionId, revision: 4, ops: [ops[0]] };

  const { rerender } = render(
    <NotesModifiedHome
      session={{ ...draft, revision: undefined }}
      onOpenNote={vi.fn()}
      onReplaceOps={vi.fn()}
    />,
  );

  expect(http.count("POST", DIFF_PATH)).toBe(0);
  expect(screen.getByText("Waiting for the server to confirm your edits")).toBeTruthy();
  expect(screen.queryByText("Nothing staged")).toBeNull();
  rerender(
    <NotesModifiedHome
      session={{ ...draft, readSnapshot }}
      onOpenNote={vi.fn()}
      onReplaceOps={vi.fn()}
    />,
  );
  await waitFor(() => expect(http.count("POST", DIFF_PATH)).toBe(1));
  expect(JSON.parse(http.requests("POST", DIFF_PATH)[0].body || "{}").snapshot).toEqual(
    readSnapshot,
  );
});

it("lets the user remove an unreadable note when the first diff fails", async () => {
  http.on("POST", DIFF_PATH, () => jsonReply({ error: "Note not found" }, 400));
  const onReplaceOps = vi.fn();
  render(
    <NotesModifiedHome session={session(ops)} onOpenNote={vi.fn()} onReplaceOps={onReplaceOps} />,
  );
  expect(await screen.findByText(/Note not found/)).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Discard all changes to notes/alpha.md" }));
  expect(onReplaceOps).toHaveBeenCalledWith([ops[2]]);
});
