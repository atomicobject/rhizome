import {
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";

import { QueryClientContext, type QueryClient } from "@tanstack/react-query";
import { queryKeys } from "../api/queryKeys";
import * as ontologyApi from "../api/client";
import { decodeJson, isJsonObject, isString, isStringArray } from "../api/parse";
import { splitNoteTarget } from "../lib/noteTarget";
import type {
  NodeRef,
  NodeWorkspace,
  OntologyEditSessionResponse,
  StructuralNode,
} from "../api/types";
import { NOTE_READ, holdIndexRead } from "../query/indexHold";
import { getVaultIndexRevision, subscribeVaultIndexRevision } from "../query/vaultIndexRevision";
import { STREAM_RECONNECTED_EVENT, subscribeVaultEvents } from "../query/vaultEvents";
import { editSessionFingerprint } from "../staging/stagedQuery";
import { canonicalNodeRefKey, nodeRefMatches } from "./nodeRef";
import { subscribeNodeEvents } from "./nodeEventHub";
import {
  initialState,
  isUnconfirmed,
  paneState,
  step,
  workspaceOf,
  type Command,
  type Event,
  type Pane,
  type PaneState,
  type ReadId,
  type Session,
  type State,
  type Target,
} from "./paneStackMachine";

export type { PaneState } from "./paneStackMachine";

export function targetRefForNode(node: StructuralNode): string | NodeRef {
  if (node.locator === "FILE") return node.notePath;

  return {
    notePath: node.notePath,
    fragment: node.fragment || undefined,
    nodeId: node.nodeId || undefined,
    structuralFingerprint: node.structuralFingerprint || undefined,
    kind: node.locator === "EMBEDDED" ? "EMBEDDED" : "SECTION",
  };
}

type PaneStackHandle = {
  paneStack: PaneState[];
  /** Open the root pane; reopening the target it already shows does nothing. */
  openRootPane: (target: Target) => Promise<void>;
  /** Read a failed or deleted pane's own node again. */
  retryPane: (paneID: string) => void;
  /**
   * Follow the browser URL: show the pane for `want`, closing the panes above
   * it or pushing it on top. `null` names the bare note. A push waits for the
   * root's content, so call it again after every render that changes the stack.
   * It decides by the runner's own stack; the `url` argument decides by the
   * stack React rendered.
   */
  followUrl: (want: Target | null) => void;
  closePaneAt: (index: number) => void;
};

type ReadErrorKind = "missing_child" | "schema_unavailable" | null;

type WorkspaceFetcher = (
  target: Target,
  session: Session,
  signal: AbortSignal,
) => Promise<NodeWorkspace>;

type Runner = Omit<PaneStackHandle, "paneStack"> & {
  dispatch: (event: Event) => Promise<void>;
  getState: () => State;
  getFailureKind: () => ReadErrorKind;
  subscribe: (listener: () => void) => () => void;
  /** Abort every read; `resume` starts them again. */
  suspend: () => void;
  resume: () => void;
};

// 128679924 awaited reads through this async wrapper, which settles a
// microtask after the read does; a location change in that microtask renders
// before the read. The runner reads through it too, so its reads settle in the
// same microtask as 128679924's.
async function fetchPaneWorkspace(
  client: QueryClient | undefined,
  target: Target,
  session: Session,
  signal: AbortSignal,
) {
  // A plain Markdown vault has no GraphQL schema. Read whole notes from the
  // rendered-file endpoint, keeping section reads and staged edits on GraphQL.
  const path = isString(target) ? target : target.kind === "NOTE" ? target.notePath : null;

  if (client && !session && path && /\.(md|markdown)$/i.test(path)) {
    const summary = await client.ensureQueryData({
      queryKey: queryKeys.ontology.summary(),
      queryFn: ({ signal }) => ontologyApi.getOntologySummary({ signal }),
    });

    if (summary.schemaPresent === false) return ontologyApi.getPlainNoteWorkspace(path, { signal });
  }

  return ontologyApi.getNodeWorkspace(target, { editSession: session, signal });
}

async function fetchNodeIdentity(
  target: Target,
  session: Session,
  signal: AbortSignal,
): Promise<NodeWorkspace> {
  const notePath = isString(target) ? splitNoteTarget(target).path : target.notePath;

  return ontologyApi.getNodeIdentityWorkspace(target, notePath, { editSession: session, signal });
}

// Holds the one current state, executes the machine's commands, and turns
// read completions into events.
function createRunner(fetcher: WorkspaceFetcher): Runner {
  let state = initialState;
  let failureKind: ReadErrorKind = null;
  let suspended = false;
  const listeners = new Set<() => void>();
  const reads = new Map<ReadId, AbortController>();
  const errorKinds = new Map<ReadId, ReadErrorKind>();

  const read = async ({ read: id, target, session }: Extract<Command, { type: "read" }>) => {
    const controller = new AbortController();
    reads.set(id, controller);
    let settled: Event;

    try {
      const workspace = await holdIndexRead(
        () => fetcher(target, session, controller.signal),
        NOTE_READ,
        () => controller.signal,
      );

      settled = { type: "readSucceeded", read: id, workspace };
    } catch (error) {
      const message = error instanceof Error ? error.message : "Failed to load note";

      const kind: ReadErrorKind =
        error instanceof ontologyApi.MissingChildNodeError
          ? "missing_child"
          : error instanceof ontologyApi.SchemaUnavailableError
            ? "schema_unavailable"
            : null;

      if (kind) errorKinds.set(id, kind);
      settled = { type: "readFailed", read: id, error: message };
    }

    if (controller.signal.aborted) {
      errorKinds.delete(id);

      return;
    }

    reads.delete(id);
    void dispatch(settled);
  };

  const dispatch = (event: Event): Promise<void> => {
    const [next, commands] = step(state, event);
    const settled: Promise<void>[] = [];
    const changed = next !== state;
    const prevFailureKind = failureKind;
    state = next;

    if (event.type === "readFailed") {
      const kind = errorKinds.get(event.read) ?? null;
      errorKinds.delete(event.read);

      if (next.panes[0]?.view.status === "failed") failureKind = kind;
    } else if (next.panes[0]?.view.status !== "failed") {
      failureKind = null;
    }

    for (const command of commands) {
      if (command.type === "read") {
        settled.push(read(command));
      } else {
        reads.get(command.read)?.abort();
        reads.delete(command.read);
        errorKinds.delete(command.read);
      }
    }

    if (changed || failureKind !== prevFailureKind) listeners.forEach((listener) => listener());

    return Promise.all(settled).then(() => {});
  };

  return {
    dispatch,
    getState: () => state,
    getFailureKind: () => failureKind,
    subscribe: (listener) => {
      listeners.add(listener);

      return () => listeners.delete(listener);
    },
    suspend: () => {
      suspended = true;
      reads.forEach((controller) => controller.abort());
      reads.clear();
      errorKinds.clear();
    },
    resume: () => {
      if (!suspended) return;
      suspended = false;
      void dispatch({ type: "resumed" });
    },
    openRootPane: (target) => dispatch({ type: "opened", target }),
    retryPane: (pane) => void dispatch({ type: "retryPressed", pane }),
    followUrl: (want) => void dispatch({ type: "urlChanged", want, shown: state.panes }),
    closePaneAt: (from) => void dispatch({ type: "closed", from }),
  };
}

// Readers compare panes by identity, so an unchanged pane keeps its PaneState.
const PANE_STATES = new WeakMap<Pane, PaneState>();

function describe(pane: Pane): PaneState {
  let described = PANE_STATES.get(pane);

  if (!described) {
    described = paneState(pane);
    PANE_STATES.set(pane, described);
  }

  return described;
}

function subscribedRefs(panes: readonly Pane[]): NodeRef[] {
  const refs = new Map<string, NodeRef>();

  for (const pane of panes) {
    // The server refuses the whole stream for one node it cannot find. A failed
    // pane retries when the index moves on, so it needs no subscription until a
    // read finds its node again.
    if (isUnconfirmed(pane.view)) continue;
    const ref = workspaceOf(pane.view)?.node?.ref;

    if (ref) refs.set(canonicalNodeRefKey(ref), ref);
  }

  return [...refs.values()];
}

function usePaneStackRunner(
  fetcher: WorkspaceFetcher,
  editSession?: OntologyEditSessionResponse | null,
  savedWorkspaces: NodeWorkspace[] = NO_WORKSPACES,
  url?: Target | null,
) {
  const [runner] = useState(() => createRunner(fetcher));
  // React state rather than useSyncExternalStore, so a read that settles asks
  // for the same render priority 128679924's setState did and batches with
  // what else lands before React renders.

  const [snapshot, setSnapshot] = useState(() => ({
    state: runner.getState(),
    failureKind: runner.getFailureKind(),
  }));

  const { state, failureKind } = snapshot;

  useEffect(() => {
    const sync = () =>
      setSnapshot({ state: runner.getState(), failureKind: runner.getFailureKind() });

    sync();

    return runner.subscribe(sync);
  }, [runner]);

  const paneStack = useMemo(() => state.panes.map(describe), [state.panes]);

  const subscriptionKey = useMemo(
    () => JSON.stringify(subscribedRefs(state.panes).map(canonicalNodeRefKey).sort()),
    [state.panes],
  );

  const fingerprint = editSessionFingerprint(editSession ?? null);

  useEffect(() => {
    void runner.dispatch({
      type: "sessionChanged",
      fingerprint,
      session: editSession ?? null,
      savedWorkspaces,
    });
  }, [editSession, fingerprint, runner, savedWorkspaces]);

  // These effects decide by the stack this render shows, as 128679924's
  // effects saw it, not by the runner's, which a read may have moved past
  // before React rendered it. 128679924 ran the edit session's effect, then
  // its index retry, then NoteTab's URL follow; the URL goes before the retry
  // here, so the retry skips a pane the URL closed.
  useEffect(() => {
    if (url !== undefined)
      void runner.dispatch({ type: "urlChanged", want: url, shown: state.panes });
  }, [runner, url, state.panes]);

  useEffect(() => {
    void runner.dispatch({ type: "rendered", shown: state.panes });
  }, [runner, state]);

  useEffect(
    () =>
      subscribeVaultIndexRevision(() => {
        void runner.dispatch({ type: "indexAdvanced" });
      }),
    [runner],
  );
  // 128679924 read the revision with useSyncExternalStore, so an index bump
  // renders in a microtask and its retry decides before a read that lands
  // later; this render takes the runner's update with it.
  useSyncExternalStore(subscribeVaultIndexRevision, getVaultIndexRevision);

  // The nodes the page follows, so the shown ones that it does not follow yet are known.
  const followed = useRef<readonly NodeRef[]>([]);

  useEffect(
    () =>
      subscribeVaultEvents((event) => {
        // A first read may predate a change this page did not hear of, whether it is under way
        // or its node is shown and React has yet to follow it.
        if (event.event === STREAM_RECONNECTED_EVENT) {
          void runner.dispatch({ type: "resumed" });

          for (const ref of subscribedRefs(runner.getState().panes))
            if (!followed.current.some((other) => nodeRefMatches(other, ref)))
              void runner.dispatch({ type: "nodeChanged", ref });
        }

        if (event.event === "schema.invalidated") void runner.dispatch({ type: "schemaPublished" });

        if (event.event !== "node.changed") return;
        const data = decodeJson(event.data, isJsonObject)?.data;

        if (!isJsonObject(data) || !isStringArray(data.paths)) return;
        void runner.dispatch({ type: "noteFilesChanged", paths: data.paths });
      }),
    [runner],
  );

  useEffect(() => {
    const refs = subscribedRefs(runner.getState().panes);
    followed.current = refs;

    if (refs.length === 0) return;

    return subscribeNodeEvents(refs, (event) => {
      void runner.dispatch(
        event.kind === "node.deleted"
          ? { type: "nodeDeleted", ref: event.ref }
          : { type: "nodeChanged", ref: event.ref, canonicalRef: event.canonicalRef },
      );
    });
  }, [runner, subscriptionKey]);

  // StrictMode and Activity tear effects down and set them up again; the
  // teardown aborts every read and the setup starts them over.
  useEffect(() => {
    runner.resume();

    return runner.suspend;
  }, [runner]);

  return {
    state,
    failureKind,
    paneStack,
    openRootPane: runner.openRootPane,
    retryPane: runner.retryPane,
    followUrl: runner.followUrl,
    closePaneAt: runner.closePaneAt,
  };
}

/**
 * `savedWorkspaces` are the workspaces the last save returned; after a save the
 * session clears and touched panes take these instead of re-reading an index
 * that has not caught up with the written files. The stack follows `url`, the
 * target the browser URL names (null for the bare note), after every render;
 * leave it undefined to call `followUrl` instead.
 */
export function usePaneStack(
  editSession?: OntologyEditSessionResponse | null,
  savedWorkspaces: NodeWorkspace[] = NO_WORKSPACES,
  url?: Target | null,
): PaneStackHandle {
  const client = useContext(QueryClientContext);

  const { paneStack, openRootPane, retryPane, followUrl, closePaneAt } = usePaneStackRunner(
    (target, session, signal) => fetchPaneWorkspace(client, target, session, signal),
    editSession,
    savedWorkspaces,
    url,
  );

  return { paneStack, openRootPane, retryPane, followUrl, closePaneAt };
}

export type NodeIdentityHandle = {
  pane: PaneState | null;
  matchesTarget: boolean;
  deleted: boolean;
  missingChild: boolean;
  schemaUnavailable: boolean;
  retry: () => void;
  clear: () => void;
};

function identityTargetKey(target: Target): string {
  return isString(target) ? `target:${target}` : `ref:${canonicalNodeRefKey(target)}`;
}

/**
 * Loads lightweight canonical node identity, capabilities, and locator for
 * custom record navigation without paying for a full `PublicNodeDetail` read.
 * Reuses `paneStackMachine` so node deletion, relocation, file-watch refreshes,
 * index-advance retries, and staged/saved edit sessions behave identically.
 */
export function useNodeIdentity(
  editSession: OntologyEditSessionResponse | null | undefined,
  savedWorkspaces: NodeWorkspace[] = NO_WORKSPACES,
  target: Target,
  enabled: boolean,
): NodeIdentityHandle {
  const { state, failureKind, paneStack, openRootPane, retryPane, closePaneAt } =
    usePaneStackRunner(fetchNodeIdentity, editSession, savedWorkspaces);

  useEffect(() => {
    if (!enabled) return;
    void openRootPane(target);
  }, [enabled, openRootPane, target]);

  const pane = paneStack[0] ?? null;
  const paneId = pane?.id;

  const retry = useCallback(() => {
    if (paneId) retryPane(paneId);
  }, [paneId, retryPane]);

  const clear = useCallback(() => {
    closePaneAt(0);
  }, [closePaneAt]);

  return {
    pane,
    matchesTarget: pane !== null && state.opened === identityTargetKey(target),
    deleted: state.panes[0]?.view.status === "deleted",
    missingChild: failureKind === "missing_child",
    schemaUnavailable: failureKind === "schema_unavailable",
    retry,
    clear,
  };
}

const NO_WORKSPACES: NodeWorkspace[] = [];
