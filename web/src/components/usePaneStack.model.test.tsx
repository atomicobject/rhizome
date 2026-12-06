import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { StrictMode, useSyncExternalStore } from "react";
import { describe, expect, it, vi } from "vitest";

import { isString } from "../api/parse";
import type { PublicGraphQLResult, PublicNodeDetailData } from "../api/publicGraphQLTypes";
import type { NodeEvent, OntologyEditSessionResponse } from "../api/types";
import { graphQLRequestBody, jsonReply, withFakeFetch } from "../test/fakeFetch";
import { withFakeEventSource } from "../test/fakeEventSource";
import { publishVaultEvent } from "../query/vaultEvents";
import { NoteTab } from "./NoteTab";

// Bug paths in usePaneStack driven by NoteTab, most from its TLA+ model
// (PaneStack.tla), replayed one step per model action.

const NOTE = "notes/a.md";

// Where the note lives after it moves on disk.
const MOVED = "notes/b.md";

// The server answers any spelling of the note with its path, or MOVED once moved.
function nodeReply(
  locator: string,
  structural: string | null = null,
): PublicGraphQLResult<PublicNodeDetailData> {
  const fragment = locator.split("#")[1] ?? "";
  const kind = fragment ? "SECTION" : "NOTE";
  const notePath = locator.startsWith(MOVED) ? MOVED : NOTE;

  const ref = {
    ref: locator,
    kind,
    notePath,
    path: notePath,
    fragment: fragment || null,
    structural,
  };

  const title = fragment ? `Section ${fragment.toUpperCase()}` : "Alpha";
  const content = `${title} body`;

  return {
    data: {
      node: {
        ref,
        nodeId: fragment ? locator : `note:${notePath}`,
        nodeKind: kind,
        path: notePath,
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
function Tab({
  anchor,
  path = NOTE,
  active = true,
  onOpen = noop,
  onFocusedTarget,
  editSession = null,
}: {
  anchor: string | null;
  path?: string;
  active?: boolean;
  onOpen?: (target: string, mode: string) => void;
  onFocusedTarget?: (tabId: string, target: string, requestedTarget: string) => void;
  editSession?: OntologyEditSessionResponse | null;
}) {
  return (
    <NoteTab
      tab={{ id: `note:${path}`, kind: "note", path, dirty: false, fragment: anchor }}
      active={active}
      anchor={anchor}
      editSession={editSession}
      editing={false}
      onOpen={onOpen}
      onFocusedTarget={onFocusedTarget}
      onTitle={noop}
      registerContext={noop}
      onStageOps={stage}
    />
  );
}

type Address = { readonly entries: readonly (string | null)[]; readonly pos: number };

/**
 * The tab's address as NotesShell keeps it: a link pushes a fragment, Back
 * returns to the one before, and a focused target replaces the fragment that
 * names the pane.
 */
function addressBar() {
  let address: Address = { entries: [null], pos: 0 };
  const listeners = new Set<() => void>();

  const set = (next: Address) => {
    address = next;
    listeners.forEach((listener) => listener());
  };

  const anchor = () => address.entries[address.pos] ?? null;

  return {
    anchor,
    get: () => address,
    subscribe: (listener: () => void) => {
      listeners.add(listener);

      return () => listeners.delete(listener);
    },
    link: (fragment: string) =>
      set({
        entries: [...address.entries.slice(0, address.pos + 1), fragment],
        pos: address.pos + 1,
      }),
    back: () => set({ ...address, pos: address.pos - 1 }),
    focused: (_tabId: string, target: string, requestedTarget: string) => {
      const at = anchor();

      if ((at ? `${NOTE}#${at}` : NOTE) !== requestedTarget) return;
      const entries = [...address.entries];
      entries[address.pos] = target.split("#")[1] ?? null;
      set({ ...address, entries });
    },
  };
}

function AddressedTab({
  bar,
  editSession = null,
}: {
  bar: ReturnType<typeof addressBar>;
  editSession?: OntologyEditSessionResponse | null;
}) {
  const address = useSyncExternalStore(bar.subscribe, bar.get);

  return (
    <Tab
      anchor={address.entries[address.pos] ?? null}
      onFocusedTarget={bar.focused}
      editSession={editSession}
    />
  );
}

const STAGED_EDIT: OntologyEditSessionResponse = {
  sessionId: "session-1",
  status: "dirty",
  revision: 1,
  hasUncommittedChanges: true,
  createdAt: "2026-12-06T00:00:00Z",
  updatedAt: "2026-12-06T00:00:01Z",
  touchedPaths: [NOTE],
  workspaces: [],
};

/** A node event about the note, or about one of its sections. */
function nodeEvent(kind: "node.changed" | "node.deleted", fragment?: string): NodeEvent {
  return {
    id: `${kind}-${fragment ?? "note"}`,
    kind,
    ref: fragment
      ? { kind: "SECTION", notePath: NOTE, fragment }
      : { kind: "NOTE", notePath: NOTE },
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

  // TopMatchesUrl and NoDuplicatePanes, NavRetry.cfg path.
  it("retries a deleted section pane with that section, not the whole note", async () => {
    const reads = serveNote();
    // 0-1. The root note opens and its read returns.
    const view = render(<Tab anchor={null} />);
    await screen.findByText("Alpha body");
    // 2-3. The URL names #s; the tab opens it and the read returns.
    view.rerender(<Tab anchor="s" />);
    await screen.findByText("Section S body");
    // 4. The section is deleted on disk.
    act(() => sources.latest().emitJSON(nodeEvent("node.deleted", "s")));
    await screen.findByText(`${NOTE} was deleted or moved on disk.`);
    // 5. You press Retry.
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(reads).toHaveLength(3));

    expect(reads.at(-1)).toBe(`${NOTE}#s`);
  });

  // TopMatchesUrl, NavBack.cfg path.
  it("shows a section you go back to after it was deleted on disk", async () => {
    serveNote();
    // The root note opens; #s and then #t open on top of it.
    const view = render(<Tab anchor={null} />);
    await screen.findByText("Alpha body");
    view.rerender(<Tab anchor="s" />);
    await screen.findByText("Section S body");
    view.rerender(<Tab anchor="t" />);
    await screen.findByText("Section T body");
    // #s, now under #t, is deleted on disk.
    act(() => sources.latest().emitJSON(nodeEvent("node.deleted", "s")));
    // You press Back to #s and the tab follows the URL.
    view.rerender(<Tab anchor="s" />);
    await act(async () => {});

    expect(screen.queryByText("Section T body")).not.toBeInTheDocument();
  });

  // TopMatchesUrl, FollowsUrlOnStack. With the note itself deleted the root
  // has no content, and the tab used to wait for it before following the URL.
  it("shows a section you go back to after its note was deleted on disk", async () => {
    serveNote();
    const view = render(<Tab anchor={null} />);
    await screen.findByText("Alpha body");
    view.rerender(<Tab anchor="s" />);
    await screen.findByText("Section S body");
    view.rerender(<Tab anchor="t" />);
    await screen.findByText("Section T body");
    // The note under both sections is deleted on disk.
    act(() => sources.latest().emitJSON(nodeEvent("node.deleted")));
    // You press Back to #s.
    view.rerender(<Tab anchor="s" />);
    await act(async () => {});

    expect(screen.queryByText("Section T body")).not.toBeInTheDocument();
    expect(screen.getByText("Section S body")).toBeInTheDocument();
  });

  // The server answers notes/A.md with notes/a.md. A refresh used to replace
  // the root's target with the answer, so coming back to the tab no longer
  // matched the path it opened with and reopened it.
  it("keeps the panes of a tab whose path the server respells when you come back to it", async () => {
    const reads = serveNote();
    const path = "notes/A.md";
    const view = render(<Tab path={path} anchor={null} />);
    await screen.findByText("Alpha body");
    view.rerender(<Tab path={path} anchor="s" />);
    await screen.findByText("Section S body");
    view.rerender(<Tab path={path} anchor="t" />);
    await screen.findByText("Section T body");
    // The note changes on disk and the root reads it again.
    act(() => sources.latest().emitJSON(nodeEvent("node.changed")));
    await waitFor(() => expect(reads).toHaveLength(4));
    // You switch to another tab and back.
    view.rerender(<Tab path={path} anchor="t" active={false} />);
    view.rerender(<Tab path={path} anchor="t" />);
    await screen.findByText("Section T body");

    expect(reads).toHaveLength(4);
    expect(screen.getByRole("button", { name: "Section S" })).toBeInTheDocument();
  });

  // A node event says the note moved. The tab keeps the path it opened with,
  // and coming back to it used to reopen that path and drop the panes above.
  it("keeps the panes of a tab whose note moved on disk when you come back to it", async () => {
    const reads = serveNote();
    const view = render(<Tab anchor={null} />);
    await screen.findByText("Alpha body");
    view.rerender(<Tab anchor="s" />);
    await screen.findByText("Section S body");
    // The note moves to notes/b.md and the root reads it there.
    act(() =>
      sources.latest().emitJSON({
        ...nodeEvent("node.changed"),
        canonicalRef: { kind: "NOTE", notePath: MOVED },
      }),
    );
    await waitFor(() => expect(reads).toHaveLength(3));
    await act(async () => {});
    // You switch to another tab and back.
    view.rerender(<Tab anchor="s" active={false} />);
    view.rerender(<Tab anchor="s" />);
    await act(async () => {});

    expect(reads).toEqual([NOTE, `${NOTE}#s`, MOVED]);
    expect(screen.getByText("Section S body")).toBeInTheDocument();
  });

  // A section moves within its note and the address follows it. A link to the
  // section's old locator then names whatever holds it now: the tab must read
  // it, not show the moved pane and rewrite the address back to it.
  it("opens what a section link names now, not a section that moved away from it", async () => {
    const reads = serveNote();
    const focused = vi.fn();
    const view = render(<Tab anchor={null} onFocusedTarget={focused} />);
    await screen.findByText("Alpha body");
    view.rerender(<Tab anchor="s" onFocusedTarget={focused} />);
    await screen.findByText("Section S body");
    // Section s is renumbered to #u in the same note.
    act(() =>
      sources.latest().emitJSON({
        ...nodeEvent("node.changed", "s"),
        canonicalRef: { kind: "SECTION", notePath: NOTE, fragment: "u" },
      }),
    );
    await screen.findByText("Section U body");
    view.rerender(<Tab anchor="u" onFocusedTarget={focused} />);
    await act(async () => {});
    focused.mockClear();

    // You follow a link to #s.
    view.rerender(<Tab anchor="s" onFocusedTarget={focused} />);
    await screen.findByText("Section S body");

    expect(reads.at(-1)).toBe(`${NOTE}#s`);
    expect(focused).not.toHaveBeenCalledWith(expect.anything(), `${NOTE}#u`, `${NOTE}#s`);
  });

  // Item A is linked by its structural fingerprint. A staged edit gives it a
  // block id, and #struct:fp-a still names it, so the address moves to the
  // block id as it did before the pane stack machine.
  it("moves the address to the block id a staged edit gives the item it names", async () => {
    let edited = false;
    http.onGraphQL("PublicNodeDetail", (request) => {
      const value = graphQLRequestBody(request).variables?.ref;
      const locator = isString(value) ? value : "";

      if (locator !== `${NOTE}#struct:fp-a`) return jsonReply(nodeReply(locator));

      return jsonReply(
        edited ? nodeReply(`${NOTE}#^abc`, "block:abc") : nodeReply(`${NOTE}#item-42`, "fp-a"),
      );
    });
    const focused = vi.fn();
    const view = render(<Tab anchor={null} onFocusedTarget={focused} />);
    await screen.findByText("Alpha body");
    view.rerender(<Tab anchor="struct:fp-a" onFocusedTarget={focused} />);
    await screen.findByText("Section ITEM-42 body");

    edited = true;
    view.rerender(
      <Tab
        anchor="struct:fp-a"
        onFocusedTarget={focused}
        editSession={{
          sessionId: "session-1",
          status: "dirty",
          revision: 1,
          hasUncommittedChanges: true,
          createdAt: "2026-12-06T00:00:00Z",
          updatedAt: "2026-12-06T00:00:01Z",
          touchedPaths: [NOTE],
          workspaces: [],
        }}
      />,
    );
    await screen.findByText("Section ^ABC body");

    expect(focused).toHaveBeenLastCalledWith(`note:${NOTE}`, `${NOTE}#^abc`, `${NOTE}#struct:fp-a`);
  });

  // A #item-3 link opens item A, and the address moves to its fingerprint. A
  // file change reads it again by that fingerprint, then a staged edit gives
  // it a block id and the address moves to the block id. Back to it from
  // another section returns to its pane without reading it again.
  it("goes back to an item a file change re-read before a staged edit gave it a block id", async () => {
    let edited = false;
    const reads: string[] = [];
    http.onGraphQL("PublicNodeDetail", (request) => {
      const value = graphQLRequestBody(request).variables?.ref;
      const locator = isString(value) ? value : "";
      reads.push(locator);

      if (![`${NOTE}#item-3`, `${NOTE}#struct:fp-a`, `${NOTE}#^abc`].includes(locator)) {
        return jsonReply(nodeReply(locator));
      }

      return jsonReply(
        edited ? nodeReply(`${NOTE}#^abc`, "block:abc") : nodeReply(`${NOTE}#item-3`, "fp-a"),
      );
    });
    const bar = addressBar();
    const view = render(<AddressedTab bar={bar} />);
    await screen.findByText("Alpha body");
    act(() => bar.link("item-3"));
    await screen.findByText("Section ITEM-3 body");
    await waitFor(() => expect(bar.anchor()).toBe("struct:fp-a"));
    // The note changes on disk.
    act(() =>
      publishVaultEvent({
        event: "node.changed",
        data: JSON.stringify({ data: { paths: [NOTE] } }),
      }),
    );
    await waitFor(() =>
      expect(reads).toEqual([NOTE, `${NOTE}#item-3`, NOTE, `${NOTE}#struct:fp-a`]),
    );
    await act(async () => {});
    edited = true;
    view.rerender(<AddressedTab bar={bar} editSession={STAGED_EDIT} />);
    await screen.findByText("Section ^ABC body");
    act(() => bar.link("t"));
    await screen.findByText("Section T body");
    const before = reads.length;

    act(() => bar.back());
    await screen.findByText("Section ^ABC body");

    expect(bar.anchor()).toBe("^abc");
    expect(reads).toHaveLength(before);
    const crumbs = within(screen.getByRole("navigation", { name: "Node path" }));
    expect(crumbs.getAllByRole("button")).toHaveLength(1);
  });

  // A breadcrumb opens the node its pane reads. A section that moved to
  // another file opens there, even before or without its read there answering.
  it.each([
    ["while its read there is pending", () => new Promise<Response>(() => {})],
    ["after its read there fails", () => jsonReply({ data: { node: null } })],
  ])("opens a moved section's breadcrumb at its new file %s", async (_when, movedReply) => {
    http.onGraphQL("PublicNodeDetail", (request) => {
      const value = graphQLRequestBody(request).variables?.ref;
      const locator = isString(value) ? value : "";

      return locator === `${MOVED}#s` ? movedReply() : jsonReply(nodeReply(locator));
    });
    const opened = vi.fn();
    const view = render(<Tab anchor={null} onOpen={opened} />);
    await screen.findByText("Alpha body");
    view.rerender(<Tab anchor="s" onOpen={opened} />);
    await screen.findByText("Section S body");
    view.rerender(<Tab anchor="t" onOpen={opened} />);
    await screen.findByText("Section T body");
    // Section s moves to notes/b.md.
    act(() =>
      sources.latest().emitJSON({
        ...nodeEvent("node.changed", "s"),
        canonicalRef: { kind: "SECTION", notePath: MOVED, fragment: "s" },
      }),
    );
    await act(async () => {});

    const crumbs = within(screen.getByRole("navigation", { name: "Node path" }));
    fireEvent.click(crumbs.getAllByRole("button")[1]);

    expect(opened).toHaveBeenCalledWith(`${MOVED}#s`, "activate");
  });

  // StrictMode tears effects down once and sets them up again. The teardown
  // aborts the root read, and reopening the same note is a no-op.
  it("loads the note under StrictMode", async () => {
    serveNote();
    render(
      <StrictMode>
        <Tab anchor={null} />
      </StrictMode>,
    );

    expect(await screen.findByText("Alpha body")).toBeInTheDocument();
  });
});
