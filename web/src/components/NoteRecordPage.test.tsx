import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { nodeWorkspaceFromPublicGraphQL } from "../api/nodeWorkspaceAdapter";
import type { NodeRef } from "../api/types";
import { jsonReply, withFakeFetch } from "../test/fakeFetch";
import { nativeRecordNode } from "../test/nativeRecordFixture";
import { renderWithQueryClient } from "../test/renderWithQueryClient";
import { NoteRecordPage, type OpenRecord } from "./NoteRecordPage";

describe("NoteRecordPage", () => {
  const http = withFakeFetch();
  const ref: NodeRef = { notePath: "plan.md", fragment: "^book", kind: "EMBEDDED" };

  const record: OpenRecord = {
    source: { ref, title: "Book the room", content: "", item: true, done: false },
    typeName: "ActionItem",
    fields: { checkbox: "done" },
    known: new Set(),
  };

  const show = () =>
    renderWithQueryClient(
      <NoteRecordPage
        note={{
          workspace: nodeWorkspaceFromPublicGraphQL(
            { node: nativeRecordNode("plan.md") },
            "plan.md",
          ),
          requested: ref,
          title: "Book the room",
          onSelect: () => {},
          onOpen: () => {},
        }}
        record={record}
        session={null}
      >
        <p>Leaf</p>
      </NoteRecordPage>,
    );

  it("counts the records of the note", async () => {
    http.onGraphQL("NoteRecords", () =>
      jsonReply({
        data: {
          records: [
            { title: "Book the room", content: "", done: false, ref },
            {
              title: "Send the invite",
              content: "",
              done: false,
              ref: { ...ref, fragment: "^send" },
            },
          ],
        },
      }),
    );
    show();

    expect(await screen.findByText("Send the invite")).toBeVisible();
    expect(screen.getByText("2 open")).toBeVisible();
  });

  it("says the other records could not be read, and counts nothing", async () => {
    // GraphQL reports a refused read with status 200.
    http.onGraphQL("NoteRecords", () => jsonReply({ errors: [{ message: "index is closed" }] }));
    show();

    expect(await screen.findByText(/other records could not be read/)).toBeVisible();
    expect(screen.getByText("Book the room")).toBeVisible();
    expect(screen.queryByText(/\d open/)).toBeNull();
  });
});
