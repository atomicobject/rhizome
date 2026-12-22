import { act, renderHook, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { VaultInvalidationBridge } from "../query/VaultInvalidationBridge";
import { StrictMode, startTransition, useState, type ReactNode } from "react";
import { flushSync } from "react-dom";
import { describe, expect, it } from "vitest";
import { publicWorkspaceRef } from "../api/client";
import { nodeWorkspaceFromPublicGraphQL } from "../api/nodeWorkspaceAdapter";
import { isJsonObject, isString } from "../api/parse";
import type {
  PublicGraphQLResult,
  PublicNode,
  PublicNodeDetailData,
} from "../api/publicGraphQLTypes";
import type { NodeEvent, NodeRef, NodeWorkspace, OntologyEditSessionResponse } from "../api/types";
import {
  decodeJSONBody,
  type FakeFetchRequest,
  deferredReply,
  graphQLRequestBody,
  jsonReply,
  withFakeFetch,
} from "../test/fakeFetch";
import { withFakeEventSource } from "../test/fakeEventSource";
import { withOtherPage } from "../test/otherPage";
import { advanceVaultIndexRevision } from "../query/vaultIndexRevision";
import { publishVaultEvent, STREAM_RECONNECTED_EVENT } from "../query/vaultEvents";
import { targetRefForNode, usePaneStack } from "./usePaneStack";

type NodeDetailReply = PublicGraphQLResult<PublicNodeDetailData>;

/**
 * Build the public GraphQL node the server would answer with for `ref`,
 * which is the workspace locator the client sends: `path`, `path#fragment`,
 * or `path#node:<nodeId>`.
 */
function publicNode(ref: string): PublicNode {
  const hash = ref.indexOf("#");
  const notePath = hash >= 0 ? ref.slice(0, hash) : ref;
  const suffix = hash >= 0 ? ref.slice(hash + 1) : "";
  const nodeId = suffix.startsWith("node:") ? suffix.slice("node:".length) : "";
  const fragment = nodeId ? "" : suffix;
  const kind = nodeId ? "EMBEDDED" : fragment ? "SECTION" : "NOTE";

  return {
    ref: {
      ref,
      kind,
      notePath,
      path: notePath,
      fragment: fragment || null,
      nodeId: nodeId || null,
    },
    nodeId: nodeId || `note:${notePath}`,
    nodeKind: kind,
    path: notePath,
    title: notePath,
    content: "",
    locator: {
      sourceLocator: ref,
      status: "linkable",
      exists: true,
      requiresFix: false,
    },
  };
}

function nodeDetailReply(ref: string): NodeDetailReply {
  return { data: { node: publicNode(ref) } };
}

function workspaceFor(ref: string): NodeWorkspace {
  return nodeWorkspaceFromPublicGraphQL({ node: publicNode(ref) }, ref);
}

function requestedRef(request: FakeFetchRequest): string {
  const ref = graphQLRequestBody(request).variables?.ref;

  return isString(ref) ? ref : "";
}

type EditSessionRequestBody = { editSession?: { sessionId: string } };

function isEditSessionRequestBody(value: unknown): value is EditSessionRequestBody {
  if (!isJsonObject(value)) return false;
  const session = value.editSession;

  return session === undefined || (isJsonObject(session) && isString(session.sessionId));
}

function editSessionOf(request: FakeFetchRequest): string | undefined {
  return decodeJSONBody(request, isEditSessionRequestBody).editSession?.sessionId;
}

function noSession(): OntologyEditSessionResponse | null {
  return null;
}

function noWorkspaces(): NodeWorkspace[] {
  return [];
}

function editSession(sessionId: string): OntologyEditSessionResponse {
  return {
    sessionId,
    status: "dirty",
    revision: 1,
    hasUncommittedChanges: true,
    createdAt: "2026-09-05T00:00:00Z",
    updatedAt: "2026-09-05T00:00:01Z",
  };
}

function nodeChangedEvent(ref: NodeRef): NodeEvent {
  return { id: `event-${ref.notePath}`, kind: "node.changed", ref };
}

/** The server re-resolved the node at `ref` to `canonicalRef`. */
function movedEvent(ref: NodeRef, canonicalRef: NodeRef): NodeEvent {
  return { ...nodeChangedEvent(ref), canonicalRef };
}

describe("usePaneStack", () => {
  const http = withFakeFetch();
  const sources = withFakeEventSource();
  const page = withOtherPage();

  it.each([
    [
      "reports/status.html?filter=active#results?detail",
      "reports/status.html?filter=active",
      "results?detail",
    ],
    ["reports/status.html?#results", "reports/status.html?", "results"],
  ])("retains the authored document query in pending pane %s", async (target, path, anchor) => {
    const reply = deferredReply<NodeDetailReply>();
    http.onGraphQL("PublicNodeDetail", () => reply.promise);
    const { result } = renderHook(() => usePaneStack());

    act(() => {
      void result.current.openRootPane(target);
    });

    expect(result.current.paneStack[0]).toMatchObject({
      path,
      anchor,
      loading: true,
    });
    await waitFor(() => expect(workspaceReads()).toHaveLength(1));
    expect(requestedRef(workspaceReads()[0])).toBe(target);

    await act(async () => {
      reply.resolve(nodeDetailReply(target));
    });
    expect(result.current.paneStack[0]).toMatchObject({
      path,
      anchor,
      loading: false,
    });
  });

  it("opens Markdown in a vault without a schema using the rendered file", async () => {
    const client = new QueryClient();
    http.json("GET", "/api/v1/ontology/summary", { schemaPresent: false });

    const wrapper = ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    );

    http.json("GET", "/api/v1/files/rendered", {
      path: "A note.md",
      title: "A note",
      rendered: "Read this.",
    });
    const { result } = renderHook(() => usePaneStack(), { wrapper });
    await act(async () => result.current.openRootPane("A note.md"));
    expect(result.current.paneStack[0]?.workspace?.content.markdown).toBe("Read this.");
    expect(workspaceReads()).toHaveLength(0);
  });

  it.each(["before failure", "after failure"])(
    "recovers a failed pane when indexing finishes %s",
    async (timing) => {
      const first = deferredReply<NodeDetailReply>();
      let requests = 0;
      http.onGraphQL("PublicNodeDetail", (request) => {
        requests += 1;

        return requests === 1 ? first.promise : jsonReply(nodeDetailReply(requestedRef(request)));
      });
      const client = new QueryClient();

      const wrapper = ({ children }: { children: ReactNode }) => (
        <QueryClientProvider client={client}>
          <VaultInvalidationBridge />
          {children}
        </QueryClientProvider>
      );

      const { result } = renderHook(() => usePaneStack(), { wrapper });
      act(() => {
        void result.current.openRootPane("notes/new.md#^story");
      });
      await waitFor(() => expect(requests).toBe(1));
      const events = sources.instances.find((source) => source.url.includes("/api/v1/events"));
      expect(events).toBeDefined();

      if (timing === "before failure") {
        act(() => events?.emitJSON({}, "index.changed"));
      }

      await act(async () => first.resolve({ data: { node: null } }));

      if (timing === "after failure") {
        await waitFor(() => expect(result.current.paneStack[0]?.error).toBeTruthy());
        act(() => events?.emitJSON({}, "index.changed"));
      }

      await waitFor(() => expect(result.current.paneStack[0]?.workspace).toBeTruthy());
      expect(requests).toBe(2);
      expect(result.current.paneStack[0]?.error).toBeNull();
      expect(result.current.paneStack[0]?.anchor).toBe("^story");
    },
  );

  /** Every workspace read answers from the requested ref, like the real server. */
  function serveWorkspaces() {
    http.onGraphQL("PublicNodeDetail", (request) =>
      jsonReply(nodeDetailReply(requestedRef(request))),
    );
  }

  /** Hold the workspace read for `ref` open so the test can order completions. */
  function deferWorkspace(ref: string) {
    const reply = deferredReply<NodeDetailReply>();
    http.on("POST", "/api/v1/graphql", () => reply.promise, {
      when: (request) => requestedRef(request) === ref,
    });

    return reply;
  }

  function workspaceReads(): FakeFetchRequest[] {
    return http.requests("POST", "/api/v1/graphql");
  }

  function readCount(): number {
    return workspaceReads().length;
  }

  it.each(["", "#section"])("fails a pane that names no note (%j) without reading", (target) => {
    serveWorkspaces();
    const { result } = renderHook(() => usePaneStack());

    act(() => {
      void result.current.openRootPane(target);
    });

    expect(result.current.paneStack[0]).toMatchObject({
      loading: false,
      error: "Failed to load note",
      workspace: null,
    });
    expect(readCount()).toBe(0);
  });

  it("preserves structural fingerprints when opening structural nodes", () => {
    expect(
      targetRefForNode({
        nodeId: "docs/spec.md#item-11146",
        fragment: "item-11146",
        title: "Criterion",
        locator: "EMBEDDED",
        notePath: "docs/spec.md",
        structuralFingerprint: "criterion-fingerprint",
      }),
    ).toEqual({
      notePath: "docs/spec.md",
      fragment: "item-11146",
      nodeId: "docs/spec.md#item-11146",
      structuralFingerprint: "criterion-fingerprint",
      kind: "EMBEDDED",
    });
  });

  it.each([
    [{ notePath: "notes/foo.md", fragment: "section-a", kind: "SECTION" }, "section-a"],
    ["notes/foo.md#^story-a", "^story-a"],
  ])("pushes a pane for a section of the root note the URL names", async (want, anchor) => {
    serveWorkspaces();
    const { result } = renderHook(() => usePaneStack());

    await act(async () => {
      await result.current.openRootPane("notes/foo.md");
    });
    // Path-only matching would find the root pane; the fragment makes it a new one.
    act(() => result.current.followUrl(want));

    expect(result.current.paneStack.map((pane) => pane.anchor)).toEqual([null, anchor]);
    await waitFor(() => expect(result.current.paneStack[1]?.workspace).toBeTruthy());
  });

  it("returns to a pane the URL named before instead of pushing it again", async () => {
    serveWorkspaces();
    const { result } = renderHook(() => usePaneStack());

    const section = (fragment: string): NodeRef => ({
      notePath: "notes/foo.md",
      fragment,
      kind: "SECTION",
    });

    await act(async () => {
      await result.current.openRootPane("notes/foo.md");
    });
    act(() => result.current.followUrl(section("a")));
    // A node ref names the node a pane shows, so the pane must have shown it.
    await waitFor(() => expect(result.current.paneStack[1]?.workspace).toBeTruthy());
    act(() => result.current.followUrl(section("b")));
    expect(result.current.paneStack.map((pane) => pane.anchor)).toEqual([null, "a", "b"]);

    act(() => result.current.followUrl(section("a")));

    expect(result.current.paneStack.map((pane) => pane.anchor)).toEqual([null, "a"]);
    expect(readCount()).toBe(3);
  });

  it("follows a node ref back to the pane a string locator opened", async () => {
    serveWorkspaces();
    const { result } = renderHook(() => usePaneStack());

    await act(async () => {
      await result.current.openRootPane("notes/source.md");
    });
    act(() => result.current.followUrl("notes/source.md#target"));
    act(() => result.current.followUrl("notes/source.md#later"));
    await waitFor(() => expect(result.current.paneStack[2]?.workspace).toBeTruthy());

    act(() =>
      result.current.followUrl({
        notePath: "notes/source.md",
        fragment: "target",
        kind: "SECTION",
      }),
    );

    expect(result.current.paneStack.map((pane) => pane.anchor)).toEqual([null, "target"]);
    expect(readCount()).toBe(3);
  });

  it("keeps one node subscription while the canonical ref set is unchanged", async () => {
    serveWorkspaces();
    const { result } = renderHook(() => usePaneStack());

    await act(async () => {
      await result.current.openRootPane("notes/foo.md");
    });
    await waitFor(() => expect(sources.instances).toHaveLength(1));

    const refresh = deferWorkspace("notes/foo.md");
    act(() => {
      sources.latest().emitJSON(nodeChangedEvent({ notePath: "notes/foo.md", kind: "NOTE" }));
    });

    expect(sources.instances).toHaveLength(1);
    expect(sources.instances[0]?.closed).toBe(false);

    await act(async () => {
      refresh.resolve(nodeDetailReply("notes/foo.md"));
      await refresh.promise;
    });
    expect(sources.instances).toHaveLength(1);
    expect(sources.instances[0]?.closed).toBe(false);
  });

  it("shows a deleted note as gone and stops following it instead of re-reading", async () => {
    serveWorkspaces();
    const { result } = renderHook(() => usePaneStack());

    await act(async () => {
      await result.current.openRootPane("notes/foo.md");
    });
    await waitFor(() => expect(sources.instances).toHaveLength(1));

    act(() => {
      sources.latest().emitJSON({
        id: "deleted",
        kind: "node.deleted",
        ref: { notePath: "notes/foo.md", kind: "NOTE", structuralFingerprint: "fp-old" },
      });
    });

    expect(result.current.paneStack[0]?.error).toBe("notes/foo.md was deleted or moved on disk.");
    expect(result.current.paneStack[0]?.workspace).toBeNull();
    expect(readCount()).toBe(1);
    expect(sources.latest().closed).toBe(true);
  });

  it("keeps following the other notes when one was deleted while the page was hidden", async () => {
    serveWorkspaces();
    const gone = renderHook(() => usePaneStack());
    const kept = renderHook(() => usePaneStack());

    await act(async () => {
      await gone.result.current.openRootPane("notes/foo.md");
      await kept.result.current.openRootPane("notes/kept.md");
    });
    await act(page.hide);
    http.onGraphQL("PublicNodeDetail", (request) =>
      requestedRef(request) === "notes/foo.md"
        ? jsonReply({ data: { node: null }, errors: [{ message: "node not found" }] })
        : jsonReply(nodeDetailReply(requestedRef(request))),
    );
    await act(page.show);
    // The server answers 400 for a stream that names a missing node.
    await act(async () => sources.latest().fail());

    await waitFor(() => expect(gone.result.current.paneStack[0]?.error).toBeTruthy());
    const followed = new URL(sources.latest().url, "http://localhost").searchParams.getAll("ref");
    expect(followed).toEqual(["notes/kept.md"]);
    expect(sources.latest().closed).toBe(false);

    const reads = readCount();
    act(() =>
      sources.latest().emitJSON(nodeChangedEvent({ notePath: "notes/kept.md", kind: "NOTE" })),
    );
    await waitFor(() => expect(readCount()).toBe(reads + 1));

    // The next index revision reads the missing note again, beside that stream.
    const streams = sources.instances.length;
    const retry = deferredReply<NodeDetailReply>();
    http.onGraphQL("PublicNodeDetail", () => retry.promise);
    act(() => advanceVaultIndexRevision());
    await waitFor(() => expect(gone.result.current.paneStack[0]?.loading).toBe(true));
    expect(sources.instances).toHaveLength(streams);

    await act(async () => retry.resolve(nodeDetailReply("notes/foo.md")));
    expect(
      new URL(sources.latest().url, "http://localhost").searchParams.getAll("ref").sort(),
    ).toEqual(["notes/foo.md", "notes/kept.md"]);
  });

  it("starts a first read over when the page's streams resume, since it may be out of date", async () => {
    const replies = [deferredReply<NodeDetailReply>(), deferredReply<NodeDetailReply>()];
    let read = 0;
    http.onGraphQL("PublicNodeDetail", () => replies[read++].promise);
    const { result } = renderHook(() => usePaneStack());
    act(() => void result.current.openRootPane("notes/foo.md"));
    await waitFor(() => expect(readCount()).toBe(1));

    act(() => publishVaultEvent({ event: STREAM_RECONNECTED_EVENT }));
    await waitFor(() => expect(readCount()).toBe(2));
    await act(async () => replies[1].resolve(nodeDetailReply("notes/foo.md")));
    expect(result.current.paneStack[0]?.workspace).toBeTruthy();
  });

  it("reads a note again when the streams resume before React follows its first read", async () => {
    serveWorkspaces();
    const { result } = renderHook(() => usePaneStack());

    // Nothing renders, so no effect runs, until the act ends.
    await act(async () => {
      void result.current.openRootPane("notes/foo.md");
      await new Promise((resolve) => setTimeout(resolve, 20));
      expect(readCount()).toBe(1);
      publishVaultEvent({ event: STREAM_RECONNECTED_EVENT });
    });
    await waitFor(() => expect(readCount()).toBe(2));
    await waitFor(() => expect(result.current.paneStack[0]?.workspace).toBeTruthy());

    // A note the page already follows is caught up by its own stream.
    act(() => publishVaultEvent({ event: STREAM_RECONNECTED_EVENT }));
    expect(readCount()).toBe(2);
  });

  it("uses the current edit session when an existing subscription refreshes", async () => {
    serveWorkspaces();
    const firstSession = editSession("session-1");
    const currentSession = editSession("session-2");

    const { result, rerender } = renderHook(({ session }) => usePaneStack(session), {
      initialProps: { session: firstSession },
    });

    await act(async () => {
      await result.current.openRootPane("notes/foo.md");
    });
    await waitFor(() => expect(sources.instances).toHaveLength(1));

    rerender({ session: currentSession });
    act(() => {
      sources.latest().emitJSON(nodeChangedEvent({ notePath: "notes/foo.md", kind: "NOTE" }));
    });
    await waitFor(() => expect(readCount()).toBe(2));

    const refreshRead = workspaceReads()[1];
    expect(refreshRead && editSessionOf(refreshRead)).toBe("session-2");
    expect(sources.instances).toHaveLength(1);
  });

  it("reloads a pane from the canonical ref when a subscribed ref is renumbered", async () => {
    serveWorkspaces();
    const { result } = renderHook(() => usePaneStack());

    await act(async () => {
      await result.current.openRootPane("notes/foo.md#item-10");
    });
    await waitFor(() => expect(sources.instances).toHaveLength(1));

    act(() => {
      sources.latest().emitJSON({
        ...nodeChangedEvent({
          notePath: "notes/foo.md",
          fragment: "item-10",
          kind: "SECTION",
        }),
        canonicalRef: {
          notePath: "notes/foo.md",
          fragment: "item-42",
          kind: "SECTION",
        },
      });
    });

    await waitFor(() => expect(readCount()).toBe(2));
    const canonicalRead = workspaceReads()[1];
    expect(canonicalRead).toBeDefined();

    if (!canonicalRead) throw new Error("expected canonical workspace read");
    expect(requestedRef(canonicalRead)).toBe("notes/foo.md#item-42");
  });

  it("replaces the node subscription when canonical identity changes", async () => {
    serveWorkspaces();
    const { result } = renderHook(() => usePaneStack());

    await act(async () => {
      await result.current.openRootPane("notes/foo.md#item-10");
    });
    await waitFor(() => expect(sources.instances).toHaveLength(1));

    act(() => {
      sources
        .latest()
        .emitJSON(
          movedEvent(
            { notePath: "notes/foo.md", fragment: "item-10", kind: "SECTION" },
            { notePath: "notes/foo.md", fragment: "item-42", kind: "SECTION" },
          ),
        );
    });
    await waitFor(() => expect(sources.instances).toHaveLength(2));

    expect(sources.instances[0]?.closed).toBe(true);
    expect(sources.instances[1]?.closed).toBe(false);
  });

  it("aborts a superseded request and ignores its stale result", async () => {
    serveWorkspaces();
    const first = deferWorkspace("notes/first.md");
    const second = deferWorkspace("notes/second.md");
    const { result } = renderHook(() => usePaneStack());

    act(() => {
      void result.current.openRootPane("notes/first.md");
    });
    await waitFor(() => expect(readCount()).toBe(1));
    const firstSignal = workspaceReads()[0]?.signal;

    act(() => {
      void result.current.openRootPane("notes/second.md");
    });
    expect(firstSignal?.aborted).toBe(true);

    await act(async () => {
      second.resolve(nodeDetailReply("notes/second.md"));
      await second.promise;
    });
    await act(async () => {
      first.resolve(nodeDetailReply("notes/first.md"));
      await first.promise;
    });

    await waitFor(() => expect(result.current.paneStack[0]?.path).toBe("notes/second.md"));
  });

  it("applies the workspaces a save returns instead of re-reading a lagging index", async () => {
    serveWorkspaces();

    const { result, rerender } = renderHook(({ session, saved }) => usePaneStack(session, saved), {
      initialProps: { session: noSession(), saved: noWorkspaces() },
    });

    await act(async () => {
      await result.current.openRootPane("notes/a.md");
    });

    const dirty = { ...editSession("session-1"), touchedPaths: ["notes/a.md"], workspaces: [] };
    act(() => rerender({ session: dirty, saved: noWorkspaces() }));
    await waitFor(() => expect(readCount()).toBe(2));

    const saved = workspaceFor("notes/a.md");
    saved.content = { ...saved.content, title: "Saved title" };
    act(() => rerender({ session: noSession(), saved: [saved] }));

    await waitFor(() =>
      expect(result.current.paneStack[0]?.workspace?.content.title).toBe("Saved title"),
    );
    expect(readCount()).toBe(2);
  });

  it("shows an error when a session refresh replaces the first load and fails", async () => {
    const first = deferredReply<NodeDetailReply>();
    let requests = 0;
    http.onGraphQL("PublicNodeDetail", () => {
      requests += 1;

      return requests === 1 ? first.promise : jsonReply({ error: "session lost" }, 400);
    });

    const { result, rerender } = renderHook(({ session }) => usePaneStack(session), {
      initialProps: { session: noSession() },
    });

    act(() => {
      void result.current.openRootPane("notes/a.md");
    });
    await waitFor(() => expect(requests).toBe(1));

    act(() => {
      rerender({ session: { ...editSession("session-1"), touchedPaths: ["notes/a.md"] } });
    });

    await waitFor(() => expect(result.current.paneStack[0]?.error).toBeTruthy());
    expect(result.current.paneStack[0]?.loading).toBe(false);
  });

  /** Open `from`, then announce that its node moved to `to`, whose read stays open. */
  async function moveRoot(from: NodeRef, to: NodeRef) {
    serveWorkspaces();
    const moved = deferWorkspace(publicWorkspaceRef(to));

    const hook = renderHook(({ session }) => usePaneStack(session), {
      initialProps: { session: noSession() },
    });

    await act(async () => {
      await hook.result.current.openRootPane(from);
    });
    await waitFor(() => expect(sources.instances).toHaveLength(1));
    act(() => sources.latest().emitJSON(movedEvent(from, to)));
    await waitFor(() => expect(readCount()).toBe(2));
    expect(hook.result.current.paneStack[0]?.resolvedRef).toBeUndefined();

    return { ...hook, moved, signal: workspaceReads()[1]?.signal };
  }

  it("does not let a stale edit-session workspace cancel the read of a moved node", async () => {
    const a: NodeRef = { notePath: "notes/a.md", kind: "NOTE" };
    const { result, rerender, moved, signal } = await moveRoot(a, { ...a, notePath: "notes/b.md" });

    act(() => {
      rerender({
        session: {
          ...editSession("session-1"),
          touchedNodes: [],
          touchedPaths: ["notes/a.md"],
          touchedNodeRefs: [a],
          workspaces: [workspaceFor("notes/a.md")],
        },
      });
    });

    expect(signal?.aborted).toBe(false);
    await act(async () => {
      moved.resolve(nodeDetailReply("notes/b.md"));
      await moved.promise;
    });
    await waitFor(() => expect(result.current.paneStack[0]?.path).toBe("notes/b.md"));
  });

  it("does not let an old-ref SSE event restart the read of a moved node", async () => {
    const a: NodeRef = { notePath: "notes/a.md", kind: "NOTE" };
    const { result, moved, signal } = await moveRoot(a, { ...a, notePath: "notes/b.md" });

    act(() => {
      sources.latest().emitJSON(nodeChangedEvent(a));
    });

    expect(readCount()).toBe(2);
    expect(signal?.aborted).toBe(false);
    await act(async () => {
      moved.resolve(nodeDetailReply("notes/b.md"));
      await moved.promise;
    });
    await waitFor(() => expect(result.current.paneStack[0]?.path).toBe("notes/b.md"));
  });

  it("does not let stale child updates cancel the read of a renumbered child", async () => {
    const child: NodeRef = { notePath: "notes/a.md", nodeId: "child-1", kind: "EMBEDDED" };

    const { result, rerender, moved, signal } = await moveRoot(child, {
      ...child,
      nodeId: "child-2",
    });

    act(() => {
      sources.latest().emitJSON(nodeChangedEvent(child));
    });
    expect(readCount()).toBe(2);

    act(() => {
      rerender({
        session: {
          ...editSession("session-child"),
          touchedNodes: [],
          touchedPaths: [],
          touchedNodeRefs: [child],
          workspaces: [workspaceFor("notes/a.md#node:child-1")],
        },
      });
    });

    expect(signal?.aborted).toBe(false);
    await act(async () => {
      moved.resolve(nodeDetailReply("notes/a.md#node:child-2"));
      await moved.promise;
    });
    await waitFor(() =>
      expect(result.current.paneStack[0]?.resolvedRef).toMatchObject({
        nodeId: "child-2",
        kind: "EMBEDDED",
      }),
    );
  });

  /** Item `n` of notes/a.md, as a node event names it. */
  const item = (n: number): NodeRef => ({
    notePath: "notes/a.md",
    fragment: `item-${n}`,
    kind: "SECTION",
  });

  const shownItems = (stack: { resolvedRef?: NodeRef }[]) =>
    stack.map((pane) => pane.resolvedRef?.fragment);

  it("opens the item that now holds a locator, not the pane whose item moved away from it", async () => {
    serveWorkspaces();
    const { result } = renderHook(() => usePaneStack());

    await act(async () => {
      await result.current.openRootPane("notes/a.md");
    });
    act(() => result.current.followUrl("notes/a.md#item-42"));
    act(() => result.current.followUrl("notes/a.md#item-41"));
    await waitFor(() => expect(result.current.paneStack[2]?.workspace).toBeTruthy());
    // An edit moves item A from #item-42 to #item-74 and item B from #item-41 into #item-42.
    act(() => sources.latest().emitJSON(movedEvent(item(42), item(74))));
    act(() => sources.latest().emitJSON(movedEvent(item(41), item(42))));
    await waitFor(() =>
      expect(shownItems(result.current.paneStack)).toEqual([undefined, "item-74", "item-42"]),
    );

    // A link to #item-42 names item B now.
    act(() => result.current.followUrl("notes/a.md#item-42"));

    expect(shownItems(result.current.paneStack)).toEqual([undefined, "item-74", "item-42"]);
  });

  // Item A (fingerprint fp-a) sits at #item-42 until an edit moves it to
  // #item-74 and another item (fp-b) takes #item-42.
  it.each([
    ["a node event says where it went", () => movedEvent(item(42), item(74))],
    [
      "a refresh finds it there",
      () => nodeChangedEvent({ ...item(42), structuralFingerprint: "fp-a" }),
    ],
  ])(
    "reads a locator again after the item its pane showed moved away and %s",
    async (_how, edit) => {
      let edited = false;

      const itemReply = (n: number, structural: string): NodeDetailReply => {
        const node = publicNode(`notes/a.md#item-${n}`);

        return { data: { node: { ...node, ref: { ...node.ref, structural } } } };
      };

      http.onGraphQL("PublicNodeDetail", (request) => {
        const answers = new Map([
          ["notes/a.md#struct:fp-a", itemReply(edited ? 74 : 42, "fp-a")],
          ["notes/a.md#item-42", itemReply(42, edited ? "fp-b" : "fp-a")],
          ["notes/a.md#item-74", itemReply(74, "fp-a")],
        ]);

        const ref = requestedRef(request);

        return jsonReply(answers.get(ref) ?? nodeDetailReply(ref));
      });
      const { result } = renderHook(() => usePaneStack());

      await act(async () => {
        await result.current.openRootPane("notes/a.md");
      });
      act(() => result.current.followUrl("notes/a.md#item-42"));
      await waitFor(() =>
        expect(shownItems(result.current.paneStack)).toEqual([undefined, "item-42"]),
      );
      edited = true;
      act(() => sources.latest().emitJSON(edit()));
      await waitFor(() =>
        expect(shownItems(result.current.paneStack)).toEqual([undefined, "item-74"]),
      );
      // The address follows item A.
      act(() => result.current.followUrl("notes/a.md#item-74"));

      // A link to #item-42 names item B now.
      act(() => result.current.followUrl("notes/a.md#item-42"));

      expect(requestedRef(workspaceReads()[workspaceReads().length - 1])).toBe(
        "notes/a.md#item-42",
      );
      await waitFor(() =>
        expect(shownItems(result.current.paneStack)).toEqual([undefined, "item-74", "item-42"]),
      );
      expect(result.current.paneStack[2]?.resolvedRef?.structuralFingerprint).toBe("fp-b");
    },
  );

  /**
   * Item A is linked by its structural fingerprint until an edit gives it the
   * block id ^abc. It reads as #^abc from then on, and #struct:fp-a still
   * names it, so the edit respells the item without moving it.
   */
  function serveBlockIdEdit() {
    const edit = { given: false };

    const itemReply = (fragment: string, structural: string): NodeDetailReply => {
      const node = publicNode(`notes/a.md#${fragment}`);

      return { data: { node: { ...node, ref: { ...node.ref, structural } } } };
    };

    http.onGraphQL("PublicNodeDetail", (request) => {
      const ref = requestedRef(request);

      if (ref !== "notes/a.md#struct:fp-a") return jsonReply(nodeDetailReply(ref));

      return jsonReply(edit.given ? itemReply("^abc", "block:abc") : itemReply("item-42", "fp-a"));
    });

    return edit;
  }

  const stagedEdit = { ...editSession("session-1"), touchedPaths: ["notes/a.md"], workspaces: [] };

  it("keeps naming a pane by its locator after a staged edit gives its item a block id", async () => {
    const edit = serveBlockIdEdit();

    const { result, rerender } = renderHook(({ session }) => usePaneStack(session), {
      initialProps: { session: noSession() },
    });

    await act(async () => {
      await result.current.openRootPane("notes/a.md");
    });
    act(() => result.current.followUrl("notes/a.md#struct:fp-a"));
    await waitFor(() =>
      expect(shownItems(result.current.paneStack)).toEqual([undefined, "item-42"]),
    );

    edit.given = true;
    act(() => rerender({ session: stagedEdit }));
    await waitFor(() => expect(shownItems(result.current.paneStack)).toEqual([undefined, "^abc"]));

    // NoteTab moves the address to the block id while the URL's locator names the pane.
    expect(result.current.paneStack[1]?.requestedRef).toBe("notes/a.md#struct:fp-a");
  });

  it("goes back to an item's pane by the locator it had before a staged edit gave it a block id", async () => {
    const edit = serveBlockIdEdit();

    const { result, rerender } = renderHook(({ session }) => usePaneStack(session), {
      initialProps: { session: noSession() },
    });

    await act(async () => {
      await result.current.openRootPane("notes/a.md");
    });
    act(() => result.current.followUrl("notes/a.md#struct:fp-a"));
    act(() => result.current.followUrl("notes/a.md#later"));
    await waitFor(() =>
      expect(shownItems(result.current.paneStack)).toEqual([undefined, "item-42", "later"]),
    );

    // The edit refreshes the item's pane under the top one.
    edit.given = true;
    act(() => rerender({ session: stagedEdit }));
    await waitFor(() =>
      expect(shownItems(result.current.paneStack)).toEqual([undefined, "^abc", "later"]),
    );
    const reads = readCount();

    // You press Back to the item's old address.
    act(() => result.current.followUrl("notes/a.md#struct:fp-a"));

    expect(shownItems(result.current.paneStack)).toEqual([undefined, "^abc"]);
    expect(readCount()).toBe(reads);
  });

  /** The vault reports that notes/a.md changed on disk. */
  function noteFileChanged() {
    act(() =>
      publishVaultEvent({
        event: "node.changed",
        data: JSON.stringify({ data: { paths: ["notes/a.md"] } }),
      }),
    );
  }

  // After the block id, an edit to the item's text changes its fingerprint,
  // so #struct:fp-a may no longer name it. A file change re-reads the pane by
  // its block id, and a link to the old fingerprint reads that locator again.
  it("reads an item's old fingerprint again once a file change re-read the item by its block id", async () => {
    const edit = serveBlockIdEdit();

    const { result, rerender } = renderHook(({ session }) => usePaneStack(session), {
      initialProps: { session: noSession() },
    });

    await act(async () => {
      await result.current.openRootPane("notes/a.md");
    });
    act(() => result.current.followUrl("notes/a.md#struct:fp-a"));
    await waitFor(() =>
      expect(shownItems(result.current.paneStack)).toEqual([undefined, "item-42"]),
    );
    edit.given = true;
    act(() => rerender({ session: stagedEdit }));
    await waitFor(() => expect(shownItems(result.current.paneStack)).toEqual([undefined, "^abc"]));

    noteFileChanged();
    await waitFor(() =>
      expect(requestedRef(workspaceReads()[workspaceReads().length - 1])).toBe("notes/a.md#^abc"),
    );
    await waitFor(() => expect(result.current.paneStack[1]?.loading).toBe(false));
    act(() => result.current.followUrl("notes/a.md#later"));
    const reads = readCount();

    act(() => result.current.followUrl("notes/a.md#struct:fp-a"));

    expect(readCount()).toBe(reads + 1);
    expect(requestedRef(workspaceReads()[reads])).toBe("notes/a.md#struct:fp-a");
    expect(result.current.paneStack).toHaveLength(4);
  });

  /** Item A at #item-3 has fingerprint fp-a, so it reads as #struct:fp-a. */
  function serveItemA() {
    const item = (fragment: string): NodeDetailReply => {
      const node = publicNode(`notes/a.md#${fragment}`);

      return { data: { node: { ...node, ref: { ...node.ref, structural: "fp-a" } } } };
    };

    const answers = new Map([
      ["notes/a.md#item-3", item("item-3")],
      ["notes/a.md#struct:fp-a", item("item-3")],
    ]);

    http.onGraphQL("PublicNodeDetail", (request) => {
      const ref = requestedRef(request);

      return jsonReply(answers.get(ref) ?? nodeDetailReply(ref));
    });
  }

  // A pane whose item sits at #item-3 is found by that fragment too, whatever
  // spelling opened it, as 128679924 found it; that code then left the newer
  // pane on top, and the tab now goes back to the item's pane.
  it("goes back to the pane whose item sits at the fragment the URL names", async () => {
    serveItemA();
    const { result } = renderHook(() => usePaneStack());

    await act(async () => {
      await result.current.openRootPane("notes/a.md");
    });
    act(() => result.current.followUrl("notes/a.md#struct:fp-a"));
    act(() => result.current.followUrl("notes/a.md#later"));
    await waitFor(() =>
      expect(shownItems(result.current.paneStack)).toEqual([undefined, "item-3", "later"]),
    );

    act(() => result.current.followUrl("notes/a.md#item-3"));

    expect(shownItems(result.current.paneStack)).toEqual([undefined, "item-3"]);
    expect(readCount()).toBe(3);
  });

  // A move event sends the pane to read the item where it went. Before that
  // read answers, a file change reads the pane again by its requestedRef, the
  // locator string, as 128679924 did.
  it("re-reads a pane that has not shown its moved item by its requestedRef", async () => {
    serveItemA();
    const moved = deferWorkspace("notes/a.md#struct:fp-a");
    const { result } = renderHook(() => usePaneStack());

    await act(async () => {
      await result.current.openRootPane("notes/a.md");
    });
    act(() => result.current.followUrl("notes/a.md#item-3"));
    await waitFor(() =>
      expect(shownItems(result.current.paneStack)).toEqual([undefined, "item-3"]),
    );
    const shown = result.current.paneStack[1]?.resolvedRef;

    if (!shown) throw new Error("expected item A on screen");
    act(() => sources.latest().emitJSON(movedEvent(shown, { ...shown, fragment: "item-4" })));
    expect(result.current.paneStack[1]?.anchor).toBe("item-4");
    noteFileChanged();

    expect(requestedRef(workspaceReads()[workspaceReads().length - 1])).toBe(
      "notes/a.md#struct:fp-a",
    );
    expect(result.current.paneStack[1]?.anchor).toBe("struct:fp-a");
    await act(async () => moved.resolve(nodeDetailReply("notes/a.md#item-4")));
  });

  // The tab follows a URL it has not followed yet. Under a deleted note it
  // cannot open #s, so coming back to the address it last followed changes
  // nothing, even with two panes on the stack that the address names.
  it("keeps the stack when the URL comes back to the address it last followed", async () => {
    const edit = serveBlockIdEdit();

    const { result, rerender } = renderHook(({ session }) => usePaneStack(session), {
      initialProps: { session: noSession() },
    });

    await act(async () => {
      await result.current.openRootPane("notes/a.md");
    });
    act(() => result.current.followUrl("notes/a.md#struct:fp-a"));
    act(() => result.current.followUrl("notes/a.md#^abc"));
    await waitFor(() => expect(result.current.paneStack[2]?.loading).toBe(false));
    // The block id makes both panes the item's: the first by its shown ref.
    edit.given = true;
    act(() => rerender({ session: stagedEdit }));
    await waitFor(() =>
      expect(shownItems(result.current.paneStack)).toEqual([undefined, "^abc", "^abc"]),
    );
    act(() => {
      sources.latest().emitJSON({
        id: "deleted",
        kind: "node.deleted",
        ref: { notePath: "notes/a.md", kind: "NOTE" },
      });
    });

    act(() => result.current.followUrl("notes/a.md#s"));
    act(() => result.current.followUrl("notes/a.md#^abc"));

    expect(shownItems(result.current.paneStack)).toEqual([undefined, "^abc", "^abc"]);
  });

  it("retries a deleted item at the item it last showed after a refresh renumbered it", async () => {
    // The structural fingerprint finds the item wherever it is numbered now.
    const reply = (fragment: string, structural: string): NodeDetailReply => {
      const node = publicNode(`notes/a.md#${fragment}`);

      return { data: { node: { ...node, ref: { ...node.ref, structural } } } };
    };

    let renumbered = false;
    http.onGraphQL("PublicNodeDetail", (request) => {
      const ref = requestedRef(request);

      if (ref === "notes/a.md#struct:fp-item") return jsonReply(reply("item-42", "fp-item"));

      // After the renumber, #item-10 names a different item.
      if (ref === "notes/a.md#item-10") {
        return jsonReply(reply("item-10", renumbered ? "fp-other" : "fp-item"));
      }

      return jsonReply(nodeDetailReply(ref));
    });
    const { result } = renderHook(() => usePaneStack());
    const shown = (): NodeRef | undefined => result.current.paneStack[1]?.resolvedRef;

    const item: NodeRef = {
      notePath: "notes/a.md",
      fragment: "item-10",
      kind: "SECTION",
      structuralFingerprint: "fp-item",
    };

    await act(async () => {
      await result.current.openRootPane("notes/a.md");
    });
    act(() => result.current.followUrl("notes/a.md#item-10"));
    await waitFor(() => expect(shown()?.structuralFingerprint).toBe("fp-item"));

    // Item 10 becomes item 42; the refresh finds it by its fingerprint.
    renumbered = true;
    act(() => sources.latest().emitJSON(nodeChangedEvent(item)));
    await waitFor(() => expect(shown()?.fragment).toBe("item-42"));

    act(() => {
      sources
        .latest()
        .emitJSON({ id: "deleted", kind: "node.deleted", ref: { ...item, fragment: "item-42" } });
    });
    const pane = result.current.paneStack[1];
    expect(pane?.error).toBeTruthy();
    act(() => result.current.retryPane(pane?.id ?? ""));
    await waitFor(() => expect(shown()?.fragment).toBe("item-42"));

    expect(requestedRef(workspaceReads()[workspaceReads().length - 1])).toBe(
      "notes/a.md#struct:fp-item",
    );
    expect(shown()?.structuralFingerprint).toBe("fp-item");
  });

  // The URL closed a failed pane before a Retry press on it landed. 128679924
  // read that pane anyway and dropped the answer; PaneStack.tla's NoOrphanReads
  // keeps every read on a pane the stack still has.
  it("ignores Retry on a pane the URL already closed", async () => {
    serveWorkspaces();
    const section = deferWorkspace("notes/a.md#s");
    const { result } = renderHook(() => usePaneStack());

    await act(async () => {
      await result.current.openRootPane("notes/a.md");
    });
    act(() => result.current.followUrl("notes/a.md#s"));
    act(() => section.reject(new Error("read failed")));
    await waitFor(() => expect(result.current.paneStack[1]?.error).toBeTruthy());
    const closed = result.current.paneStack[1]?.id ?? "";
    const reads = readCount();

    act(() => {
      result.current.followUrl(null);
      result.current.retryPane(closed);
    });

    expect(result.current.paneStack).toHaveLength(1);
    expect(readCount()).toBe(reads);
  });

  // A file change started reading a failed pane again before a Retry press on
  // it landed. 128679924 aborted that read and asked again; PaneStack.tla's
  // UserRetries only takes a pane that is not loading.
  it("ignores Retry on a failed pane a file change is already reading", async () => {
    serveWorkspaces();
    const note = deferWorkspace("notes/a.md");
    const { result } = renderHook(() => usePaneStack());

    act(() => {
      void result.current.openRootPane("notes/a.md");
    });
    act(() => note.reject(new Error("read failed")));
    await waitFor(() => expect(result.current.paneStack[0]?.error).toBeTruthy());
    const failed = result.current.paneStack[0]?.id ?? "";
    const reads = readCount();

    noteFileChanged();
    act(() => result.current.retryPane(failed));

    expect(readCount()).toBe(reads + 1);
    expect(result.current.paneStack[0]?.loading).toBe(true);
  });

  it("aborts obsolete requests on close and unmount", async () => {
    serveWorkspaces();
    deferWorkspace("notes/replaced.md");
    deferWorkspace("notes/close.md");
    deferWorkspace("notes/unmount.md");
    const { result, unmount } = renderHook(() => usePaneStack());

    act(() => {
      void result.current.openRootPane("notes/replaced.md");
    });
    await waitFor(() => expect(readCount()).toBe(1));
    const replacedSignal = workspaceReads()[0]?.signal;
    act(() => {
      void result.current.openRootPane("notes/close.md");
    });
    expect(replacedSignal?.aborted).toBe(true);
    await waitFor(() => expect(readCount()).toBe(2));
    const closeSignal = workspaceReads()[1]?.signal;
    act(() => result.current.closePaneAt(0));
    expect(closeSignal?.aborted).toBe(true);
    expect(result.current.paneStack).toEqual([]);

    act(() => {
      void result.current.openRootPane("notes/unmount.md");
    });
    await waitFor(() => expect(readCount()).toBe(3));
    const unmountSignal = workspaceReads()[2]?.signal;
    unmount();
    expect(unmountSignal?.aborted).toBe(true);
  });

  it("preserves rapid same-turn pane transitions and cancels every obsolete request", async () => {
    serveWorkspaces();
    deferWorkspace("notes/root.md");
    deferWorkspace("notes/replacement.md");

    const { result } = renderHook(() => usePaneStack(), {
      wrapper: StrictMode,
    });

    act(() => {
      void result.current.openRootPane("notes/root.md");
      void result.current.openRootPane("notes/replacement.md");
      result.current.followUrl("notes/replacement.md#child");
      result.current.closePaneAt(0);
    });

    expect(workspaceReads().map(requestedRef)).toEqual(["notes/root.md", "notes/replacement.md"]);
    expect(result.current.paneStack).toEqual([]);

    for (const read of workspaceReads()) {
      expect(read.signal).toBeInstanceOf(AbortSignal);
      expect(read.signal).toMatchObject({ aborted: true });
    }
  });

  it("retains a queued drill across a higher-priority parent render", async () => {
    serveWorkspaces();
    const drillA = deferWorkspace("notes/root.md#a");
    const drillB = deferWorkspace("notes/root.md#b");

    const { result } = renderHook(() => {
      const [tick, setTick] = useState(0);

      return { ...usePaneStack(), tick, setTick };
    });

    await act(async () => {
      await result.current.openRootPane("notes/root.md");
    });
    await act(async () => {
      startTransition(() => {
        result.current.followUrl("notes/root.md#a");
      });
      flushSync(() => result.current.setTick(1));
      result.current.followUrl("notes/root.md#b");
    });

    expect(workspaceReads().map(requestedRef)).toEqual([
      "notes/root.md",
      "notes/root.md#a",
      "notes/root.md#b",
    ]);
    await act(async () => {
      drillB.resolve(nodeDetailReply("notes/root.md#b"));
      await drillB.promise;
    });
    await act(async () => {
      drillA.resolve(nodeDetailReply("notes/root.md#a"));
      await drillA.promise;
    });

    await waitFor(() =>
      expect(result.current.paneStack.map((pane) => pane.workspace?.node?.ref.fragment)).toEqual([
        undefined,
        "a",
        "b",
      ]),
    );
  });
});
