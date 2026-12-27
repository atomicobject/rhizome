import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { StrictMode, useSyncExternalStore } from "react";
import { describe, expect, it, onTestFinished, vi } from "vitest";

import * as api from "../api/client";
import { nodeWorkspaceFromPublicGraphQL } from "../api/nodeWorkspaceAdapter";
import { isString } from "../api/parse";
import type { PublicGraphQLResult, PublicNodeDetailData } from "../api/publicGraphQLTypes";
import type { NodeEvent, NodeWorkspace, OntologyEditSessionResponse } from "../api/types";
import { graphQLRequestBody, jsonReply, withFakeFetch } from "../test/fakeFetch";
import { withFakeEventSource } from "../test/fakeEventSource";
import { publishVaultEvent } from "../query/vaultEvents";
import { advanceVaultIndexRevision } from "../query/vaultIndexRevision";
import { notifyLocationChange, useLocationSnapshot } from "./locationStore";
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

/** The tab as NotesShell mounts it from the browser location, whose hash is the anchor. */
function LocatedTab() {
  const { hash } = useLocationSnapshot();

  return <Tab anchor={hash ? hash.slice(1) : null} />;
}

declare global {
  // React batches a test's updates into act() while this is true.
  var IS_REACT_ACT_ENVIRONMENT: boolean | undefined;
}

/** A link as NotesShell follows it: push the address, then tell the location store. */
function visit(fragment: string) {
  window.history.pushState({}, "", `#${fragment}`);
  notifyLocationChange();
}

/**
 * Run `steps` as the browser would, outside act(): a location change commits
 * its render in a microtask, while a read's render waits for a later task.
 */
async function withoutAct(steps: () => Promise<void>) {
  const actEnvironment = globalThis.IS_REACT_ACT_ENVIRONMENT;
  globalThis.IS_REACT_ACT_ENVIRONMENT = false;

  try {
    await steps();
  } finally {
    globalThis.IS_REACT_ACT_ENVIRONMENT = actEnvironment;
  }
}

async function microtasks(count = 20) {
  for (let tick = 0; tick < count; tick += 1) await Promise.resolve();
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

  // React can render a section before the event stream subscribes to it.
  function waitForSectionStream(fragment: string) {
    return waitFor(() => {
      const source = sources.latest();
      const refs = new URL(source.url, window.location.href).searchParams.getAll("ref");
      expect(source.closed).toBe(false);
      expect(refs).toContain(`${NOTE}#${fragment}`);

      return source;
    });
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
    const stream = await waitForSectionStream("s");
    act(() => stream.emitJSON(nodeEvent("node.deleted", "s")));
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
    const stream = await waitForSectionStream("s");
    act(() =>
      stream.emitJSON({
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

    await waitFor(() =>
      expect(focused).toHaveBeenLastCalledWith(
        `note:${NOTE}`,
        `${NOTE}#^abc`,
        `${NOTE}#struct:fp-a`,
      ),
    );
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

  // A note whose path holds `#` opens by reference, since a locator would end
  // at the `#`. StrictMode aborts that read, and the read it starts again must
  // send the same reference, not the locator `notes/report#draft.md`.
  it("reads a note whose path holds # by reference again after StrictMode restarts the read", async () => {
    http.onGraphQL("PublicNodeDetail", () => jsonReply(nodeReply(NOTE)));
    const path = "notes/report#draft.md";
    render(
      <StrictMode>
        <Tab path={path} anchor={null} />
      </StrictMode>,
    );
    await screen.findByText("Alpha body");

    const sent = http
      .requests("POST", "/api/v1/graphql")
      .map((request) => graphQLRequestBody(request).variables?.ref);

    expect(sent).toEqual([
      JSON.stringify({ notePath: path, kind: "NOTE" }),
      JSON.stringify({ notePath: path, kind: "NOTE" }),
    ]);
  });

  // A read the vault index outdated fails in the same React batch as an edit
  // session that touches its pane. 128679924 retried it in an effect after
  // that render, where the session's reread had already begun: the error
  // stays up while the reread runs, and no read without the session goes out.
  it("lets an edit session's reread stand in for retrying a read the index outdated", async () => {
    serveNote();
    const answer = api.getNodeWorkspace;
    let failRoot: (error: Error) => void = noop;

    const read = vi.spyOn(api, "getNodeWorkspace").mockImplementation((target, options) =>
      target !== NOTE
        ? answer(target, options)
        : new Promise((_resolve, reject) => {
            if (!options?.editSession) failRoot = reject;
          }),
    );

    onTestFinished(() => read.mockRestore());
    const view = render(<Tab anchor={null} />);
    act(() => advanceVaultIndexRevision());

    await act(async () => {
      failRoot(new Error("read failed"));

      // The failure lands; the session comes before React renders that.
      for (let tick = 0; tick < 3; tick += 1) await Promise.resolve();

      view.rerender(<Tab anchor={null} editSession={STAGED_EDIT} />);
    });

    expect(
      read.mock.calls.map(([target, options]) => [target, options?.editSession?.sessionId ?? null]),
    ).toEqual([
      [NOTE, null],
      [NOTE, "session-1"],
    ]);
    expect(screen.getByText("read failed")).toBeInTheDocument();
  });

  // The root's read settles in the same React batch as a link to #t, while the
  // tab still waits to open #s. 128679924 followed the URL in NoteTab's effect
  // after that render, so it read only #t.
  it("opens only the URL the tab names when the root loads in the same batch as a link", async () => {
    serveNote();
    const answer = api.getNodeWorkspace;
    let settleRoot: (workspace: NodeWorkspace) => void = noop;

    const read = vi
      .spyOn(api, "getNodeWorkspace")
      .mockImplementation((target, options) =>
        target === NOTE
          ? new Promise((resolve) => (settleRoot = resolve))
          : answer(target, options),
      );

    onTestFinished(() => read.mockRestore());
    const { data } = nodeReply(NOTE);
    const bar = addressBar();
    bar.link("s");
    render(<AddressedTab bar={bar} />);

    await act(async () => {
      if (data) settleRoot(nodeWorkspaceFromPublicGraphQL(data, NOTE));
      // The read settles; the link lands before React renders that.
      await Promise.resolve();
      bar.link("t");
    });
    await screen.findByText("Section T body");

    expect(read.mock.calls.map(([target]) => target)).toEqual([NOTE, `${NOTE}#t`]);
    const crumbs = within(screen.getByRole("navigation", { name: "Node path" }));
    expect(crumbs.getAllByRole("button")).toHaveLength(1);
  });

  // An edit session rereads the pane `#item-3` opened (it shows ^abc) and the
  // vault index outdates that reread. Its failure lands in the same React
  // batch as a link back to `#item-3`. 128679924's index retry re-spelled the
  // pane `#^abc` in an effect, but its URL follow matched the stack as
  // rendered, so the link went back to the pane instead of pushing another.
  it("follows a link by the stack as rendered when an index retry re-spells a pane", async () => {
    http.onGraphQL("PublicNodeDetail", (request) => {
      const value = graphQLRequestBody(request).variables?.ref;
      const locator = isString(value) ? value : "";

      return jsonReply(
        locator === `${NOTE}#item-3` ? nodeReply(`${NOTE}#^abc`, "block:abc") : nodeReply(locator),
      );
    });
    const answer = api.getNodeWorkspace;
    let failBlock: ((error: Error) => void) | null = null;

    const read = vi.spyOn(api, "getNodeWorkspace").mockImplementation((target, options) => {
      const block = !isString(target) && target.fragment === "^abc";

      if (!block || !options?.editSession || failBlock) return answer(target, options);

      return new Promise((_resolve, reject) => (failBlock = reject));
    });

    onTestFinished(() => read.mockRestore());
    const bar = addressBar();
    const view = render(<AddressedTab bar={bar} />);
    await screen.findByText("Alpha body");
    act(() => bar.link("item-3"));
    await screen.findByText("Section ^ABC body");
    act(() => bar.link("t"));
    await screen.findByText("Section T body");
    // An edit session rereads every pane; ^abc's reread hangs, and the index moves on.
    view.rerender(<AddressedTab bar={bar} editSession={STAGED_EDIT} />);
    await waitFor(() => expect(failBlock).not.toBeNull());
    await act(async () => {});
    act(() => advanceVaultIndexRevision());
    const before = read.mock.calls.length;

    await act(async () => {
      failBlock?.(new Error("read failed"));
      await Promise.resolve();
      bar.link("item-3");
    });
    await screen.findByText("Section ^ABC body");

    expect(read.mock.calls.slice(before).map(([target]) => target)).toEqual([
      expect.objectContaining({ fragment: "^abc" }),
    ]);
  });

  // Two links commit while the root's read settles, both before React renders
  // the root: the first in the microtask after the read returns, while the
  // hook has yet to take the result. 128679924 took it a microtask later,
  // through an async wrapper, so its URL follow saw the root still loading,
  // skipped #t, and opened only the last link.
  it("opens only the last of two links that commit before the root renders", async () => {
    serveNote();
    const answer = api.getNodeWorkspace;
    let settleRoot: (workspace: NodeWorkspace) => void = noop;

    const read = vi
      .spyOn(api, "getNodeWorkspace")
      .mockImplementation((target, options) =>
        target === NOTE
          ? new Promise((resolve) => (settleRoot = resolve))
          : answer(target, options),
      );

    onTestFinished(() => read.mockRestore());
    onTestFinished(() => window.history.replaceState({}, "", "/"));
    const { data } = nodeReply(NOTE);
    render(<LocatedTab />);

    await withoutAct(async () => {
      // The first link commits in the microtask after the read returns.
      queueMicrotask(() => visit("t"));

      if (data) settleRoot(nodeWorkspaceFromPublicGraphQL(data, NOTE));
      await microtasks();
      // The second commits before React renders the root.
      visit("u");
      await microtasks();
    });
    await screen.findByText("Section U body");

    expect(read.mock.calls.map(([target]) => target)).toEqual([NOTE, `${NOTE}#u`]);
    const crumbs = within(screen.getByRole("navigation", { name: "Node path" }));
    expect(crumbs.getAllByRole("button")).toHaveLength(1);
  });

  // The root shows a failed reread when a second session rereads it, and the
  // vault index moves on as that reread returns. 128679924 read the index
  // revision with useSyncExternalStore, so the bump rendered in a microtask and
  // its index retry read the root again before the reread landed.
  it("retries a failed pane when the index moves on as its session reread returns", async () => {
    serveNote();
    const answer = api.getNodeWorkspace;
    let settleReread: (workspace: NodeWorkspace) => void = noop;

    const read = vi.spyOn(api, "getNodeWorkspace").mockImplementation((target, options) => {
      const session = options?.editSession?.sessionId;

      if (session === "session-1") return Promise.reject(new Error("read failed"));

      if (session === "session-2" && settleReread === noop) {
        return new Promise((resolve) => (settleReread = resolve));
      }

      return answer(target, options);
    });

    onTestFinished(() => read.mockRestore());
    const view = render(<Tab anchor={null} />);
    await screen.findByText("Alpha body");
    view.rerender(<Tab anchor={null} editSession={STAGED_EDIT} />);
    await screen.findByTitle("read failed");
    view.rerender(
      <Tab anchor={null} editSession={{ ...STAGED_EDIT, sessionId: "session-2", revision: 2 }} />,
    );
    await waitFor(() => expect(settleReread).not.toBe(noop));
    const { data } = nodeReply(NOTE);

    await withoutAct(async () => {
      if (data) settleReread(nodeWorkspaceFromPublicGraphQL(data, NOTE));
      advanceVaultIndexRevision();
      await microtasks();
    });
    await waitFor(() => expect(screen.queryByText("read failed")).toBeNull());

    expect(
      read.mock.calls.map(([target, options]) => [
        isString(target) ? target : target.notePath,
        options?.editSession?.sessionId ?? null,
      ]),
    ).toEqual([
      [NOTE, null],
      [NOTE, "session-1"],
      [NOTE, "session-2"],
      [NOTE, "session-2"],
    ]);
  });
});
