import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { isString } from "../api/parse";
import type { PublicGraphQLResult, PublicNodeDetailData } from "../api/publicGraphQLTypes";
import type { NodeEvent } from "../api/types";
import { graphQLRequestBody, jsonReply, withFakeFetch } from "../test/fakeFetch";
import { withFakeEventSource } from "../test/fakeEventSource";
import { NoteTab } from "./NoteTab";

// Bug paths from the TLA+ model of usePaneStack driven by NoteTab
// (PaneStack.tla), replayed one step per model action.

const NOTE = "notes/a.md";

function nodeReply(locator: string): PublicGraphQLResult<PublicNodeDetailData> {
  const fragment = locator.split("#")[1] ?? "";
  const kind = fragment ? "SECTION" : "NOTE";
  const ref = { ref: locator, kind, notePath: NOTE, path: NOTE, fragment: fragment || null };
  const title = fragment ? `Section ${fragment.toUpperCase()}` : "Alpha";
  const content = `${title} body`;

  return {
    data: {
      node: {
        ref,
        nodeId: fragment ? locator : `note:${NOTE}`,
        nodeKind: kind,
        path: NOTE,
        title,
        resolvedType: fragment ? "_FallbackSection" : "_FallbackNote",
        content,
        locator: { sourceLocator: locator, status: "linkable", exists: true, requiresFix: false },
        workspace: {
          fields: [],
          collections: [],
          structure: [],
          relationGroups: [],
          capabilities: {
            canEdit: false,
            canEditFields: false,
            canEditCollections: false,
            canNavigateChildren: true,
            canSubscribe: true,
          },
          status: {
            dirty: false,
            validation: { issueCount: 0 },
            freshness: {},
            session: {},
            hasWarnings: false,
          },
          version: "v1",
          loaded: { rendered: true, assessment: false, structure: true, relations: false },
          bodies: [
            {
              ref,
              title,
              locator: fragment ? "SECTION" : "FILE",
              markdown: content,
              fields: [],
              collections: [],
              blocks: [
                {
                  kind: "narrative",
                  markdown: content,
                  range: { start: 0, end: content.length },
                  childRefs: [],
                },
              ],
            },
          ],
        },
      },
    },
  };
}

const noop = () => {};

const stage = async () => {};

/** The tab as NotesShell mounts it; `anchor` is the URL fragment. */
function Tab({ anchor }: { anchor: string | null }) {
  return (
    <NoteTab
      tab={{ id: `note:${NOTE}`, kind: "note", path: NOTE, dirty: false, fragment: anchor }}
      active
      anchor={anchor}
      editSession={null}
      editing={false}
      onOpen={noop}
      onTitle={noop}
      registerContext={noop}
      onStageOps={stage}
    />
  );
}

function deleted(fragment: string): NodeEvent {
  return {
    id: `deleted-${fragment}`,
    kind: "node.deleted",
    ref: { kind: "SECTION", notePath: NOTE, fragment },
  };
}

describe("usePaneStack model bug paths", () => {
  const http = withFakeFetch();
  const sources = withFakeEventSource();

  function serveNote(): string[] {
    const reads: string[] = [];
    http.onGraphQL("PublicNodeDetail", (request) => {
      const value = graphQLRequestBody(request).variables?.ref;
      const locator = isString(value) ? value : "";
      reads.push(locator);

      return jsonReply(nodeReply(locator));
    });

    return reads;
  }

  // TopMatchesUrl and NoDuplicatePanes, NavRetry.cfg path. A deleted pane keeps
  // path/anchor but loses requestedRef and resolvedRef, so NoteTab's Retry falls
  // back to tab.path and loads the whole note into the section pane.
  it.fails("retries a deleted section pane with that section, not the whole note", async () => {
    const reads = serveNote();
    // 0-1. The root note opens and its read returns.
    const view = render(<Tab anchor={null} />);
    await screen.findByText("Alpha body");
    // 2-3. The URL names #s; the tab opens it and the read returns.
    view.rerender(<Tab anchor="s" />);
    await screen.findByText("Section S body");
    // 4. The section is deleted on disk.
    act(() => sources.latest().emitJSON(deleted("s")));
    await screen.findByText(`${NOTE} was deleted or moved on disk.`);
    // 5. You press Retry.
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(reads).toHaveLength(3));

    expect(reads.at(-1)).toBe(`${NOTE}#s`);
  });

  // TopMatchesUrl, NavBack.cfg path. NoteTab's matcher misses the deleted pane,
  // focusOrPushNodeFromIndex's path#anchor matcher hits it and returns
  // {pushed: false}, and nothing moves: the URL says #s while #t stays on top.
  it.fails("shows a section you go back to after it was deleted on disk", async () => {
    serveNote();
    // The root note opens; #s and then #t open on top of it.
    const view = render(<Tab anchor={null} />);
    await screen.findByText("Alpha body");
    view.rerender(<Tab anchor="s" />);
    await screen.findByText("Section S body");
    view.rerender(<Tab anchor="t" />);
    await screen.findByText("Section T body");
    // #s, now under #t, is deleted on disk.
    act(() => sources.latest().emitJSON(deleted("s")));
    // You press Back to #s and the tab follows the URL.
    view.rerender(<Tab anchor="s" />);
    await act(async () => {});

    expect(screen.queryByText("Section T body")).not.toBeInTheDocument();
  });
});
